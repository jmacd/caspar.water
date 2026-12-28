#!/usr/bin/env python3
"""Exercise the published pond CLI and the probe failure/append contract without host services."""

import json
import os
import unittest

from deployment_fixture import DeploymentFixture


class PondMeasurements(DeploymentFixture):
    scripts = ("measure-pond.sh", "pond-lock.sh")

    def setUp(self):
        super().setUp()
        self.instance_env("selfmon", POND="/unused-container-path", POND_VOLUME="probe-volume")
        self.executable(self.bin / "podman", """#!/bin/sh
[ "$*" = 'volume inspect probe-volume --format {{.Mountpoint}}' ] || exit 1
echo /fixture/store
""")
        self.executable(self.bin / "pond", """#!/bin/sh
if [ -n "$CHECK_READ_LOCK" ]; then
    flock -n -E 42 "$CHECK_READ_LOCK" true
    [ "$?" = 42 ] || { echo "probe without a shared lock: $1" >&2; exit 1; }
fi
case "${FAIL_PROBE:-}:$1" in
    unparseable:log) echo 'no transaction number'; exit 0 ;;
    list:list|log:log|limits:limits) echo "fixture failure: $1" >&2; exit 23 ;;
esac
exec /usr/local/bin/pond "$@"
""")
        self.executable(self.bin / "journalctl", """#!/bin/sh
echo 'Peak memory usage: 2.50 MB'
echo 'Run summary path=/job elapsed_s=3.250 outcome=ok'
""")
        self.executable(self.bin / "systemctl", """#!/bin/sh
unit=pond@selfmon
if [ "$SELFMON_INSTANCE" = selfmon ]; then
    unit=pond-selfmon@selfmon
fi
case "$*" in
    "--user is-active $unit.timer") echo active ;;
    "--user show $unit.timer -p TimersMonotonic --value") echo '{ OnUnitActiveUSec=30min ; }' ;;
    "--user show $unit.service -p ExecMainExitTimestamp --value") echo '2025-01-01 00:00:07 UTC' ;;
    "--user show $unit.service -p ExecMainStartTimestamp --value") echo '2025-01-01 00:00:00 UTC' ;;
    *) exit 1 ;;
esac
""")
        self.metrics = self.root / "metrics/selfmon.jsonl"

    def create_pond(self):
        for args in [("init", "--birthplace", "probe"), ("mkdir", "/reading")]:
            result = self.run_in_image("/usr/local/bin/pond", *args, POND="/fixture/store")
            self.assertEqual(result.returncode, 0, result.stderr)

    def measure(self, **env):
        env.setdefault("SELFMON_INSTANCE", "selfmon")
        return self.run_in_image("/bin/bash", "config/scripts/measure-pond.sh", "selfmon",
                                 MEASURE_OUT_DIR="/fixture/metrics", **env)

    def test_probes_of_another_pond_exclude_maintenance(self):
        self.create_pond()
        result = self.measure(SELFMON_INSTANCE="other", XDG_RUNTIME_DIR="/fixture",
                              CHECK_READ_LOCK=f"/fixture/watertown-{os.getuid()}-selfmon.lock")
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_unbootstrapped_volume_gets_a_baseline_then_real_probes_measure_the_volume(self):
        result = self.measure()
        self.assertEqual(result.returncode, 0, result.stderr)
        baseline = json.loads(self.metrics.read_text())
        self.assertEqual((baseline["committed.txn_ids"], baseline["size.bytes"],
                          baseline["last_run.seconds_ago"]), (0, 0, -1))

        self.create_pond()
        result = self.measure()
        self.assertEqual(result.returncode, 0, result.stderr)
        first, row = map(json.loads, self.metrics.read_text().splitlines())
        self.assertEqual(first, baseline)
        self.assertEqual(row["committed.txn_ids"], 2)
        store = self.root / "store"
        self.assertGreater(row["parquet.files"], 0)
        self.assertEqual(row["parquet.files"], len(list(store.rglob("*.parquet"))))
        self.assertGreater(row["size.bytes"], 0)
        self.assertEqual((row["timer.active"], row["timer.interval_s"], row["run.wall_s"]), (1, 1800, 7))
        self.assertEqual((row["peak_rss.bytes"], row["run.seconds"]), (2621440, 3.25))

    def test_failed_probe_does_not_append_an_ordinary_row(self):
        self.create_pond()
        self.metrics.parent.mkdir()
        prior = b'{"committed.txn_ids":1}\n'
        self.metrics.write_bytes(prior)
        for failure, diagnostic in [("list", "fixture failure: list"), ("log", "fixture failure: log"),
                                    ("unparseable", "no transaction in 'pond log' output")]:
            with self.subTest(failure=failure):
                result = self.measure(FAIL_PROBE=failure)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn(diagnostic, result.stderr)
                self.assertEqual(self.metrics.read_bytes(), prior)

        result = self.measure(FAIL_PROBE="limits")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("fixture failure: limits", result.stderr)
        first, last = self.metrics.read_bytes().splitlines(keepends=True)
        self.assertEqual(first, prior)
        self.assertEqual(json.loads(last)["committed.txn_ids"], 2,
                         "the performance row is already durable when the limiter probe runs")


if __name__ == "__main__":
    unittest.main()
