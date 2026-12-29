"""Exercise the packaged Watermon with synthetic station inputs and private queues."""

from contextlib import ExitStack, contextmanager
import json
import os
from pathlib import Path
import socket
from string import Template
import subprocess
import sys
import tempfile
import time
import urllib.request

import yaml


STATIONS = Path(__file__).resolve().parents[1] / "terraform/station"
WATERMON = Path(sys.argv[1]).resolve()


@contextmanager
def running(config, port, *, interrupt=False):
    with subprocess.Popen([WATERMON, "--config", config]) as process:
        try:
            for _ in range(100):
                if process.poll() is not None:
                    raise RuntimeError(f"{config} exited with {process.returncode}")
                try:
                    with socket.create_connection(("127.0.0.1", port), timeout=1):
                        break
                except OSError:
                    time.sleep(0.1)
            else:
                raise TimeoutError(f"{config} never opened port {port}")
            yield
        finally:
            if process.poll() is not None:
                raise RuntimeError(f"{config} exited early with {process.returncode}")
            if interrupt:
                # Simulate power loss after the sender acknowledged the input.
                process.kill()
            else:
                process.terminate()
            try:
                status = process.wait(timeout=20)
            except subprocess.TimeoutExpired:
                process.kill()
                raise
            if not interrupt and status != 0:
                raise RuntimeError(f"{config} shutdown failed: {status}")


def enqueue(name, port):
    point = {"timeUnixNano": str(time.time_ns()), "asInt": "42"}
    metric = {"name": name, "gauge": {"dataPoints": [point]}}
    payload = {"resourceMetrics": [{"scopeMetrics": [{"metrics": [metric]}]}]}
    request = urllib.request.Request(
        f"http://127.0.0.1:{port}/v1/metrics",
        data=json.dumps(payload).encode(),
        headers={"Content-Type": "application/json"},
    )
    with urllib.request.urlopen(request, timeout=10) as response:
        if response.status != 200:
            raise RuntimeError(f"{name} input returned HTTP {response.status}")


def check(work):
    template = Template((STATIONS / "watershop/collector.yaml.tftpl").read_text())
    receiver = yaml.safe_load(template.substitute(
        archive_dir=work / "water", septic_archive_dir=work / "septic"
    ))
    for cfg in receiver["receivers"].values():
        grpc = cfg["protocols"]["grpc"]
        grpc["endpoint"] = "127.0.0.1:" + grpc["endpoint"].split(":")[-1]
    receiver["exporters"]["influxdb"]["endpoint"] = "http://127.0.0.1:8086"
    hub = work / "watershop.yaml"
    hub.write_text(yaml.safe_dump(receiver))
    subprocess.run([WATERMON, "validate", "--config", hub], check=True,
                   env={**os.environ, "INFLUXD_TOKEN": "fixture"})
    del receiver["exporters"]["influxdb"]
    receiver["service"]["pipelines"]["metrics"]["exporters"].remove("influxdb")
    hub.write_text(yaml.safe_dump(receiver))

    archives = {
        "pumphouse": work / "water/casparwater.json",
        "septicstation": work / "septic/septicstation.json",
    }
    senders = []
    for port, station in enumerate(archives, start=14318):
        cfg = yaml.safe_load((STATIONS / station / "config.yaml").read_text())
        # Keep the station's Arrow exporter and storage; replace hardware and LAN endpoints.
        storage = cfg["extensions"]["file_storage"]
        storage["directory"] = str(work / station)
        storage["compaction"]["directory"] = str(work / station / "compaction")
        arrow = cfg["exporters"]["otelarrow"]
        arrow["endpoint"] = "127.0.0.1:" + arrow["endpoint"].split(":")[-1]
        cfg["receivers"] = {"otlp": {"protocols": {"http": {"endpoint": f"127.0.0.1:{port}"}}}}
        cfg["exporters"] = {"otelarrow": arrow}
        cfg["service"]["pipelines"] = {"metrics": {"receivers": ["otlp"], "exporters": ["otelarrow"]}}
        sender = work / f"{station}.yaml"
        sender.write_text(yaml.safe_dump(cfg))
        with running(sender, port, interrupt=True):
            enqueue(station, port)
        senders.append((sender, port))

    with ExitStack() as stack:
        stack.enter_context(running(hub, 4317))
        for sender, port in senders:
            stack.enter_context(running(sender, port))
        for _ in range(150):
            if all(path.exists() and path.stat().st_size for path in archives.values()):
                break
            time.sleep(0.2)
        else:
            raise TimeoutError("Both station queues did not replay into separate archives")

    for station, path in archives.items():
        names = {
            metric["name"]
            for line in path.read_text().splitlines()
            for resource in json.loads(line)["resourceMetrics"]
            for scope in resource["scopeMetrics"]
            for metric in scope["metrics"]
        }
        if names != {station}:
            raise RuntimeError(f"{path}: expected only {station}, got {names}")


with tempfile.TemporaryDirectory() as directory:
    check(Path(directory))
