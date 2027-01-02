"""Read systemd job evidence on Watershop or its cloud host over SSH."""

from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys


os.environ.update(LC_ALL="C", TZ="UTC")
root = Path.home() / "watertown"
role = sys.argv[1]
config_only = sys.argv[2:3] == ["config"]


def output(*args):
    return subprocess.check_output(args, text=True).strip()


def timestamp(usec):
    if not usec:
        return ""
    return datetime.fromtimestamp(int(usec) / 1e6, timezone.utc).strftime("%Y-%m-%d %H:%M:%S")


def journal(*matches, fields, limit=None):
    args = ["journalctl", "--user", "--no-pager", "-o", "json", "--output-fields=" + fields]
    if limit:
        args.extend(["-n", str(limit)])
    return [json.loads(line) for line in output(*args, *matches).splitlines()]


def builds(unit, invocation):
    # A single site run can start many containers. Keep only Watertown's
    # version labels for this invocation, never a tag's current resolution.
    if not invocation or role not in ("staging", "production"):
        return []
    entries = journal("_SYSTEMD_USER_UNIT=" + unit, "_SYSTEMD_INVOCATION_ID=" + invocation,
                      "PODMAN_TYPE=container", "PODMAN_EVENT=start",
                      fields="PODMAN_IMAGE,PODMAN_LABELS")
    versions = set()
    for row in entries:
        if not row.get("PODMAN_IMAGE", "").startswith(("ghcr.io/jmacd/watertown/watertown:",
                                                       "ghcr.io/jmacd/watertown/watertown@")):
            continue
        version = json.loads(row.get("PODMAN_LABELS") or "{}").get("org.opencontainers.image.version")
        if not version:
            return []
        if not re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+", version):
            raise ValueError("invalid Watertown version for " + unit)
        versions.add(version)
    return sorted(versions)


def job(name, prefix):
    unit = prefix + name + ".service"
    timer = prefix + name + ".timer"
    text = output("systemctl", "--user", "show", unit, timer,
                  "--property=Id,LoadState,UnitFileState,ActiveState,Result,InvocationID,"
                  "ExecMainStartTimestamp,ExecMainExitTimestamp")
    states = {}
    for block in text.split("\n\n"):
        props = dict(line.split("=", 1) for line in block.splitlines())
        states[props["Id"]] = props
    service, schedule = states[unit], states[timer]
    if service["LoadState"] != "loaded" or schedule["LoadState"] != "loaded":
        raise ValueError("missing unit or timer for " + name)
    # SD_MESSAGE_UNIT_STARTED with JOB_RESULT=done is the completion event
    # for our Type=oneshot services, including before a later failed run.
    success = journal("USER_UNIT=" + unit, "MESSAGE_ID=39f53479d3a045ac8e11786248231fbf",
                      "JOB_RESULT=done", fields="USER_UNIT", limit=1)
    return dict(active=service["ActiveState"], result=service["Result"],
                timer=schedule["ActiveState"], enabled=schedule["UnitFileState"],
                start=service["ExecMainStartTimestamp"], end=service["ExecMainExitTimestamp"],
                lastOK=timestamp(success[0]["__REALTIME_TIMESTAMP"]) if success else "",
                next=timestamp(upcoming.get(timer)), versions=builds(unit, service.get("InvocationID")))


def fingerprint(path):
    try:
        return dict(file=path.name, sha256=hashlib.sha256(path.read_bytes()).hexdigest())
    except OSError as exc:
        return dict(file=path.name, error=str(exc))


def launchers(specs):
    scripts = ["pond-lock.sh"]
    if role == "selfmon":
        scripts += ["run-selfmon.sh", "measure-pond.sh", "sync-selfmon-templates.sh"]
    else:
        scripts.append("run.sh")
        scripts += ["pond-native.sh"] if role == "cloud" else ["pond.sh", "record-run.py"]
        if any(name.startswith("analytics-") for name, _, _ in specs):
            scripts.append("run-analytics.sh")
    files = [fingerprint(root / "config/scripts" / script) for script in scripts]
    units = Path.home() / ".config/systemd/user"
    files.append(fingerprint(units / (specs[0][2] + ".service")))
    for name, _, prefix in specs:
        timer = prefix + ("" if role == "cloud" and name == "site-prod" else name) + ".timer"
        files.append(fingerprint(units / timer))
    return files


report = {"jobs": []}
if not config_only:
    upcoming = {item["unit"]: item["next"] for item in json.loads(output(
        "systemctl", "--user", "list-timers", "--all", "--output=json", "pond*"))}
    report["arch"] = output("dpkg", "--print-architecture")
if not config_only and role in ("selfmon", "cloud"):
    report["package"] = output("dpkg-query", "-W", "-f=${db:Status-Status} ${Version}", "watertown")
    report["binary"] = output("/usr/bin/pond", "--version")
    channel_file = "site-prod.env" if role == "cloud" else "watershop-selfmon.env"
    with (root / "env" / channel_file).open() as env:
        for line in env:
            if line.startswith("DEB_CHANNEL="):
                match = re.fullmatch(r"DEB_CHANNEL=(latest|prod)", line.strip())
                report["channel"] = match.group(1) if match else ""
if role == "selfmon":
    specs = [("watershop-selfmon", "watershop-selfmon.yaml", "pond-selfmon@")]
elif role == "cloud":
    specs = [("site-prod", "site.yaml", "pond-native@"),
             ("analytics-prod", "analytics-prod.yaml", "pond-native@")]
elif role in ("staging", "production"):
    suffix = "-staging" if role == "staging" else "-prod"
    specs = []
    for env in sorted((root / "env").glob("*" + suffix + ".env")):
        name = env.stem
        kind = name.removesuffix(suffix)
        config = kind if kind in ("water", "septic") else name
        specs.append((name, config + ".yaml", "pond@"))
else:
    raise ValueError("unknown deployment role")
for name, config, prefix in specs:
    entry = dict(name=name, **fingerprint(root / "config" / config))
    if not config_only and "error" not in entry:
        try:
            entry.update(job(name, prefix))
        except (OSError, ValueError, KeyError, subprocess.CalledProcessError) as exc:
            entry["error"] = str(exc)
    report["jobs"].append(entry)
if specs and sys.argv[2:] == ["config", "launchers"]:
    report["launchers"] = launchers(specs)
print(json.dumps(report))
