#!/usr/bin/env python3
"""Check Selfmon wiring (PyYAML); IMAGE enables the tick fixture, POND_BIN the sync test."""

import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
import unittest

import yaml

from deployment_fixture import DeploymentFixture


ROOT = Path(__file__).resolve().parents[2]
DEFAULT_POND = ROOT / "watertown/target/debug/pond"


class SelfmonConfiguration(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        terraform = (ROOT / "terraform/station/watershop/watershop.tf").read_text()
        # Read the literal, terraform-fmt-formatted instance map, not credentials.
        block = re.search(r"(?ms)^  instances = \{\n(.*?)^  \}", terraform)
        if block is None:
            raise AssertionError("Cannot locate Terraform's literal local.instances map")
        cls.instances = set(re.findall(r"(?m)^    ([\w-]+)\s*=\s*\{", block[1]))
        if not cls.instances:
            raise AssertionError("Terraform instance inventory is empty")
        documents = list(yaml.safe_load_all(
            (ROOT / "config/watershop-selfmon.yaml").read_text()
        ))
        nodes = [doc for doc in documents if doc.get("kind") == "mknod"]
        cls.nodes = {doc["metadata"]["path"]: doc["spec"] for doc in nodes}
        if len(cls.nodes) != len(nodes):
            raise AssertionError("Duplicate mknod paths")
        entries = cls.nodes["/derived"]["config"]["entries"]
        cls.derived = {entry["name"]: entry for entry in entries}
        if len(cls.derived) != len(entries):
            raise AssertionError("Duplicate derived node names")
        cls.inputs = cls.derived["perf"]["config"]["inputs"]
        cls.sitegen = cls.nodes["/system/etc/sitegen"]["config"]

    def test_every_configured_instance_has_a_complete_perf_path(self):
        scopes = {item["scope"]: item["pattern"] for item in self.inputs}
        self.assertEqual(len(scopes), len(self.inputs), "Duplicate perf join scopes")
        for name in sorted(self.instances | set(scopes) | {"_self"}):
            with self.subTest(instance=name):
                ingest_path = f"/system/etc/measure/{name}"
                self.assertIn(ingest_path, set(self.nodes), "Discovered pond has no ingest node")
                ingest = self.nodes[ingest_path]
                self.assertEqual(ingest["factory"], "logfile-ingest")
                config = ingest["config"]
                self.assertEqual(config["pond_path"], "/measure")
                self.assertEqual(config["active_pattern"],
                                 f"${{env:SELFMON_METRICS_DIR}}/{name}.jsonl")
                self.assertEqual(config["archived_pattern"],
                                 f"${{env:SELFMON_METRICS_DIR}}/{name}.jsonl.*")
                self.assertEqual((config["timestamp_field"], config["timestamp_unit"]),
                                 ("ts", "rfc3339"))

                projection_name = f"p-{name}"
                self.assertIn(projection_name, set(self.derived), "Missing typed perf projection")
                projection = self.derived[projection_name]
                self.assertEqual(projection["factory"], "sql-derived-series")
                self.assertEqual(projection["config"]["patterns"],
                                 {"m": f"jsonlogs:///measure/{name}.jsonl"})
                self.assertEqual(projection["config"]["locality"],
                                 {"type": "timestamp-local", "event_time": "timestamp",
                                  "input_event_time": "ts"})
                if name != "_self":
                    self.assertEqual(
                        projection["config"]["query"],
                        self.derived["p-noyo-staging"]["config"]["query"],
                        "Regular ponds must use the shared measurement schema",
                    )
                expected = f"series:///derived/{projection_name}"
                self.assertEqual(scopes.get(name), expected, "Missing or miswired join input")
                self.assertEqual(
                    self.sitegen["status_grid"]["perf_pattern"].format(pond=name),
                    expected,
                    "Status cards must resolve the same per-pond projection",
                )

    def test_perf_membership_has_no_missing_or_orphaned_stages(self):
        expected = self.instances | {"_self"}
        ingested = {
            path.removeprefix("/system/etc/measure/")
            for path, node in self.nodes.items()
            if path.startswith("/system/etc/measure/")
            and node.get("factory") == "logfile-ingest"
        } - {"limits"}
        projected = {name.removeprefix("p-") for name in self.derived if name.startswith("p-")}
        joined = {item["scope"] for item in self.inputs}
        # Fully wired entries may precede deployment or retain retired history.
        self.assertTrue(expected <= ingested, f"Missing configured ponds: {expected - ingested}")
        self.assertEqual(projected, ingested, "Ingest and projection inventories differ")
        self.assertEqual(joined, ingested, "Ingest and join inventories differ")


@unittest.skipUnless("IMAGE" in os.environ, "set IMAGE to the pre-pulled Watertown image")
class SelfmonTick(DeploymentFixture):
    scripts = ("run-selfmon.sh", "sync-selfmon-templates.sh")

    def test_ingest_resumes_from_cursor_without_reading_journal_history(self):
        (self.root / "state").mkdir()
        metrics = self.root / "metrics"
        metrics.mkdir()
        (metrics / ".tick-status.json").write_text('{"failures":2}\n')
        (metrics / ".sitegen-last.json").write_text('{"seconds":3.5,"peak_rss_mb":2}\n')
        self.instance_env("selfmon", POND="/fixture/pond", SELFMON_METRICS_DIR="/fixture/metrics")
        self.executable(self.script_dir / "measure-pond.sh", "#!/bin/sh\nexit 0\n")
        self.executable(self.bin / "pond", """#!/bin/sh
echo "$*" >> /fixture/calls
case "$1 $2" in
    'cat /logs/journal/.journal-cursor') echo cursor ;;
    'run /system/etc/sitegen') echo 'Peak memory usage: 1.25 MB' ;;
    'maintain '*|'run '*) ;;
    *) exit 23 ;;
esac
""")
        result = self.run_in_image("/bin/bash", "config/scripts/run-selfmon.sh", "selfmon")
        self.assertEqual(result.returncode, 0, result.stderr)
        calls = (self.root / "calls").read_text().splitlines()
        self.assertEqual([call for call in calls if call.startswith("cat ")],
                         ["cat /logs/journal/.journal-cursor"])
        self.assertIn("run /system/etc/journal push", calls)
        self.assertIn("run /system/etc/measure/_self push", calls)
        row = json.loads((metrics / "_self.jsonl").read_text())
        self.assertIsNone(row["read.seconds"])
        self.assertIsNone(row["read.ok"])
        self.assertEqual((row["tick.failures"], row["sitegen.seconds"], row["sitegen_peak_rss.bytes"]),
                         (2, 3.5, 2097152))


class SelfmonAudit(DeploymentFixture):
    scripts = ("run-selfmon-fsck.sh",)

    def setUp(self):
        super().setUp()
        self.hold = self.root / "state/selfmon.fsck-hold"
        self.calls = self.root / "calls"
        self.executable(self.bin / "systemctl", """#!/bin/bash
set -eu
test "$1" = --user
echo "$2 $3" >> calls
case "$2 $3" in
    'show pond-selfmon@selfmon.timer') echo "$PREVIOUS" ;;
    'show pond-selfmon@selfmon.service')
        if [ -e drained ]; then echo inactive; else echo activating; fi ;;
    'stop pond-selfmon@selfmon.timer'|'start pond-selfmon@selfmon.timer') ;;
    *) exit 20 ;;
esac
""")
        self.executable(self.bin / "sleep", "#!/bin/sh\ntouch drained\n")
        self.executable(self.script_dir / "pond-native.sh", """#!/bin/bash
set -eu
test -d state/selfmon.fsck-hold
test -e drained
echo "$*" >> calls
exit "$AUDIT_EXIT"
""")

    def audit(self, previous="active", status=0):
        return self.run_host("run-selfmon-fsck.sh", "selfmon",
                             PREVIOUS=previous, AUDIT_EXIT=str(status))

    def test_waits_for_tick_then_runs_full_audit_and_resumes(self):
        result = self.audit()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse(self.hold.exists())
        self.assertEqual(self.calls.read_text().splitlines(), [
            "show pond-selfmon@selfmon.timer", "stop pond-selfmon@selfmon.timer",
            "show pond-selfmon@selfmon.service", "show pond-selfmon@selfmon.service",
            "selfmon fsck --verbose", "start pond-selfmon@selfmon.timer",
        ])

    def test_baseline_does_not_start_stopped_timer(self):
        result = self.audit(previous="inactive")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn("start ", self.calls.read_text())
        self.assertFalse(self.hold.exists())

    def test_failure_holds_across_next_trigger(self):
        failed = self.audit(status=9)
        self.assertEqual(failed.returncode, 9, failed.stderr)
        self.assertTrue(self.hold.is_dir())
        before = self.calls.read_text()
        self.assertNotIn("start ", before)
        self.assertNotEqual(self.audit().returncode, 0)
        self.assertEqual(self.calls.read_text(), before + "stop pond-selfmon@selfmon.timer\n")
        self.assertTrue(self.hold.is_dir())


class SelfmonTemplates(unittest.TestCase):
    @unittest.skipUnless("POND_BIN" in os.environ or DEFAULT_POND.is_file(), "build pond or set POND_BIN")
    def test_sync_writes_only_missing_or_changed_bytes(self):
        pond = os.environ.get("POND_BIN", str(DEFAULT_POND))
        helper = ROOT / "config/scripts/sync-selfmon-templates.sh"
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp)
            env = {**os.environ, "POND": str(path / "pond"), "RUST_LOG": "warn"}

            def run(*args):
                return subprocess.run(args, env=env, check=True, stdout=subprocess.PIPE).stdout

            def sync():
                run("bash", helper, pond, tmp)

            def listing(name):
                return run(pond, "list", f"/system/site/{name}")

            run(pond, "init", "--birthplace", "selfmon-template-test")
            run(pond, "mkdir", "-p", "/system/site")
            checkpoint = path / "pond/tlog/checkpoint"
            a, b = path / "first.md", path / "second.md"
            a.write_bytes(b"first\n")
            sync()  # Newly initialized pond with an empty template directory.
            self.assertEqual(run(pond, "cat", "/system/site/first.md"), a.read_bytes())
            first_version = listing(a.name)
            b.write_bytes(b"second\n")
            sync()  # One destination missing, the other already correct.
            self.assertEqual(listing(a.name), first_version)
            self.assertEqual(run(pond, "cat", "/system/site/second.md"), b.read_bytes())
            tip = checkpoint.read_bytes()
            sync()
            self.assertEqual(checkpoint.read_bytes(), tip, "unchanged templates must not commit")

            # Simulate a restore or out-of-band edit without touching the host source.
            old = path / "old"
            old.write_bytes(b"SECOND\n")
            run(pond, "copy", f"host://{old}", "/system/site/second.md")
            sync()
            self.assertEqual(listing(a.name), first_version)
            self.assertEqual(run(pond, "cat", "/system/site/second.md"), b.read_bytes())


if __name__ == "__main__":
    unittest.main()
