#!/usr/bin/env python3
"""Run run.sh's site case against a stub pond and check what it publishes."""

from datetime import datetime, timezone
import io
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import time
import unittest
from unittest.mock import patch

import staging_startup


ROOT = Path(__file__).resolve().parents[2]
PONDS = ("noyo", "septic", "water", "site")
STATES = {"healthy", "alarm", "unknown"}
SITEGEN = "run /system/etc/90-sitegen build"
MAINTAIN = "maintain --compact --collapse-versions 100"
# run.sh and the stub read these; each test sets the ones it needs.
CONTROLLED_ENV = {"CLOUD_HOST", "FAIL_STEP", "SITE_BUILD_DIR", "SKIP_REMOTE_PULLS"}

# Stands in for pond-native.sh. It records each pond command and fails the one
# that starts with $FAIL_STEP, leaving partial output as a crashed sitegen
# does; otherwise sitegen writes a new page.
STUB_POND = """#!/usr/bin/env bash
set -euo pipefail
shift
echo "$*" >> "${STUB_CALLS}"
if [ -n "${FAIL_STEP:-}" ] && [[ "$*" == "${FAIL_STEP}"* ]]; then
    if [ -n "${SITE_BUILD_DIR:-}" ]; then
        echo partial > "${SITE_BUILD_DIR}/partial.html"
    fi
    exit 3
fi
if [[ "$*" == "run /system/etc/90-sitegen build "* ]]; then
    echo new > "${SITE_BUILD_DIR}/index.html"
fi
"""


def report(pond):
    checks = [] if pond == "site" else [
        {"label": "Level", "description": "Current.", "href": f"/{pond}.html", "state": "healthy"}
    ]
    return {
        "schema_version": 4,
        "pond": f"{pond}-staging",
        "title": f"{pond} status",
        "generated_at": "2026-12-04T03:54:35Z",
        "transaction_sequence": 7,
        "state": "healthy" if checks else "unknown",
        "checks": checks,
    }


class StagingStartup(unittest.TestCase):
    def test_waits_for_sample_then_for_push(self):
        boot = 1800000000
        finished = "ActiveState=inactive\nResult=success\nExecMainExitTimestampMonotonic=100\n"
        pushing = "ActiveState=activating\nResult=success\nExecMainExitTimestampMonotonic=0\n"

        def evidence(timestamp):
            latest = {"timestamp": datetime.fromtimestamp(timestamp, timezone.utc).isoformat()}
            freshness = {"column": "well_depth_value", "latest": latest}
            return json.dumps({"checks": [{"evidence": {"freshness": freshness}}]})

        with patch.object(Path, "read_text", side_effect=[
            evidence(boot - 1), evidence(boot + 1), evidence(boot + 1)
        ]), patch.object(subprocess, "check_output", side_effect=[
            finished, finished, finished, pushing, finished, finished, finished, finished, finished
        ]), patch.object(time, "time", return_value=boot + 60), patch.object(time, "sleep") as sleep:
            staging_startup.wait_for_producers(boot)
        self.assertEqual(sleep.call_count, 2)

    def test_timeout_warns_and_allows_publication(self):
        with patch.object(staging_startup, "pending", return_value=["missing sample"]), \
                patch.object(time, "monotonic", side_effect=[0, 900]), \
                patch("sys.stderr", new_callable=io.StringIO) as errors:
            staging_startup.wait_for_producers(0)
        self.assertIn("WARNING", errors.getvalue())
        self.assertIn("missing sample", errors.getvalue())


class SitePublication(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name).resolve()
        scripts = self.root / "watertown/config/scripts"
        scripts.mkdir(parents=True)
        self.run_sh = scripts / "run.sh"
        shutil.copy(ROOT / "config/scripts/run.sh", self.run_sh)
        shutil.copy(ROOT / "config/scripts/pond-lock.sh", scripts)
        stub = scripts / "pond-native.sh"
        stub.write_text(STUB_POND)
        stub.chmod(0o755)
        monitor = self.root / "monitor"
        self.www = self.root / "www"
        (self.root / "watertown/env").mkdir()
        (self.root / "watertown/env/site-staging.env").write_text(
            "POND_RUNTIME=native\n"
            f"MONITOR_OUTPUT_DIR={monitor}/site-staging\n"
            f"SITE_DEPLOY_BASE={self.www}\n"
        )
        for pond in PONDS:
            path = monitor / f"{pond}-staging/status.json"
            path.parent.mkdir(parents=True)
            path.write_text(json.dumps(report(pond)))
        # The last successful build, published with since-superseded statuses.
        self.previous = self.www / "build-20000101-000000"
        (self.previous / "data").mkdir(parents=True)
        (self.previous / "data/part.parquet").write_text("partition\n")
        (self.previous / "index.html").write_text("previous\n")
        for pond in PONDS:
            stale = self.previous / f"pond-status/{pond}/status.json"
            stale.parent.mkdir(parents=True)
            stale.write_text("stale\n")
        (self.www / "current").symlink_to(self.previous)

    def run_site(self, fail_step=None):
        calls = self.root / "calls"
        env = {key: value for key, value in os.environ.items() if key not in CONTROLLED_ENV}
        env.update(XDG_RUNTIME_DIR=str(self.root), STUB_CALLS=str(calls))
        if fail_step:
            env["FAIL_STEP"] = fail_step
        result = subprocess.run(
            ["bash", str(self.run_sh), "site-staging"], env=env, capture_output=True, text=True
        )
        logged = calls.read_text().splitlines() if calls.exists() else []
        return result, (self.www / "current").resolve(), logged

    def assert_renderable(self, status):
        """Check that the augmented site report preserves the Sitegen monitor contract."""
        self.assertEqual(status["schema_version"], 4)
        for key in ("pond", "title", "generated_at"):
            self.assertIsInstance(status[key], str)
        datetime.fromisoformat(status["generated_at"].replace("Z", "+00:00"))
        self.assertIsInstance(status["transaction_sequence"], int)
        self.assertIn(status["state"], STATES)
        for check in status["checks"]:
            for key in ("label", "description", "href"):
                self.assertIsInstance(check[key], str)
            self.assertTrue(check["href"].startswith("/"))
            self.assertFalse(check["href"].startswith("//"))
            self.assertIn(check["state"], STATES)

    def assert_published(self, current, state, detail):
        for pond in ("noyo", "septic", "water"):
            published = json.loads((current / f"pond-status/{pond}/status.json").read_text())
            self.assertEqual(published, report(pond))
        site = json.loads((current / "pond-status/site/status.json").read_text())
        self.assert_renderable(site)
        source = report("site")
        for key in ("pond", "title", "transaction_sequence"):
            self.assertEqual(site[key], source[key])
        [check] = site["checks"]
        self.assertEqual((check["label"], check["state"], site["state"]), ("Site build", state, state))
        self.assertIn(detail, check["description"])

    def test_build_publishes_new_pages_and_a_healthy_site_build_check(self):
        result, current, calls = self.run_site()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotEqual(current, self.previous)
        self.assertEqual((current / "index.html").read_text(), "new\n")
        self.assertTrue((current / "data/part.parquet").samefile(self.previous / "data/part.parquet"))
        self.assert_published(current, "healthy", "completed")
        self.assertEqual(calls[-1], MAINTAIN)

    def test_failed_sitegen_republishes_previous_pages_with_current_statuses(self):
        result, current, calls = self.run_site(SITEGEN)
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertIn("sitegen exited 3", result.stderr)
        self.assertNotEqual(current, self.previous)
        self.assertTrue((current / "index.html").samefile(self.previous / "index.html"))
        self.assertFalse((current / "partial.html").exists())
        self.assert_published(current, "alarm", "sitegen exited 3")
        for pond in PONDS:
            stale = self.previous / f"pond-status/{pond}/status.json"
            self.assertEqual(stale.read_text(), "stale\n", "the previous build must keep its bytes")
        self.assertEqual(calls[-1], MAINTAIN)

    def test_failed_pull_skips_the_remaining_steps_and_still_publishes(self):
        result, current, calls = self.run_site("pull water")
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertEqual(calls[-2:], ["pull water", MAINTAIN])
        self.assertTrue((current / "index.html").samefile(self.previous / "index.html"))
        self.assert_published(current, "alarm", "water pull exited 3")

    def test_republished_build_outlives_newer_partial_builds(self):
        # Failed runs once left partial builds that are newer than current.
        now = time.time()
        for hours in (1, 2, 3):
            partial = self.www / f"build-20000102-00000{hours}"
            partial.mkdir()
            os.utime(partial, (now - hours * 3600,) * 2)
        os.utime(self.previous, (now - 86400,) * 2)
        result, current, _ = self.run_site(SITEGEN)
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertEqual((current / "index.html").read_text(), "previous\n")
        self.assertEqual(len(list(self.www.glob("build-*"))), 3)

    def test_first_failure_and_recovery_leave_sensor_evidence_untouched(self):
        directory = self.root / "monitor/septic-staging"
        evidence = (directory / "status.json").read_bytes()
        for result, code, status, state in [
            ("exit-code", "exited", "3", "alarm"), ("success", "exited", "0", "healthy"),
            ("signal", "killed", "TERM", "alarm"),
        ]:
            subprocess.run(["python3", ROOT / "config/scripts/record-run.py", directory], env={
                **os.environ, "SERVICE_RESULT": result, "EXIT_CODE": code, "EXIT_STATUS": status,
            }, check=True)
            self.assertEqual(json.loads((directory / "run.json").read_text())["state"], state)
            self.assertEqual((directory / "status.json").read_bytes(), evidence)

    def test_prod_sync_replaces_live_files_without_a_build(self):
        monitor = self.root / "monitor"
        remote = self.root / "cloud-monitor"
        for pond in PONDS:
            directory = monitor / f"{pond}-prod"
            directory.mkdir()
            for name in ("status.json", "run.json", "private.log"):
                (directory / name).write_text(name)

        def sync():
            return subprocess.run(["bash", ROOT / "config/scripts/sync-prod-status.sh", remote],
                                  cwd=monitor, capture_output=True, text=True)

        result = sync()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse((remote / "site-prod/status.json").exists())
        self.assertFalse(any(remote.rglob("private.log")))
        self.assertFalse((remote / "water-staging").exists())
        (monitor / "water-prod/status.json").write_text("fresh")
        (monitor / "septic-prod/run.json").unlink()
        self.assertNotEqual(sync().returncode, 0)
        self.assertEqual((remote / "water-prod/status.json").read_text(), "fresh")
        self.assertFalse((remote / "septic-prod/run.json").exists())


if __name__ == "__main__":
    unittest.main()
