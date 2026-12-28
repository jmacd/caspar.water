#!/usr/bin/env python3
"""Verify that pruning retired systemd instances leaves the other deployment tier alone."""

import json
import unittest

from deployment_fixture import DeploymentFixture


SYSTEMCTL = """#!/usr/bin/python3
import fnmatch, json, os, sys
from pathlib import Path
args = sys.argv[1:]
with (Path.home() / "systemctl.jsonl").open("a") as calls:
    print(json.dumps(args), file=calls)
if args[:2] == ["--user", "list-units"]:
    patterns = [arg for arg in args[2:] if not arg.startswith("-")]
    for timer in json.loads(os.environ["LOADED_TIMERS"]):
        if any(fnmatch.fnmatchcase(timer, pattern) for pattern in patterns):
            print(timer, "loaded active waiting")
"""


class StaleUnits(DeploymentFixture):
    scripts = ("cleanup-stale-pond-units.sh",)

    def test_only_retired_instances_are_disabled_and_removed(self):
        self.executable(self.bin / "systemctl", SYSTEMCTL)
        units = self.root / ".config/systemd/user"
        units.mkdir(parents=True)
        families = ["pond", "pond-monitor", "pond-selfmon", "pond-selfmon-update", "pond-selfmon-fsck"]
        kept_names = ["water-staging", "water-prod"]
        retired = "water-prod-old"
        templates = {"pond@.service", "pond-selfmon@.service",
                     "pond-monitor@.service", "pond-monitor@.timer",
                     "pond-selfmon-fsck@.service", "pond-selfmon-fsck@.timer",
                     "pond-selfmon-update@.service", "pond-selfmon-update@.timer"}
        kept = {f"{family}@{name}.{kind}" for family in families for name in kept_names
                for kind in ("timer", "service")}
        stale = {f"{family}@{retired}.{kind}" for family in families for kind in ("timer", "service")}
        unrelated = {"backup@water-prod-old.timer", "pond-prod-status.service"}
        for name in kept | stale | templates | unrelated:
            (units / name).touch()
        loaded = sorted(name for name in kept | stale | unrelated if name.endswith(".timer"))
        result = self.run_host("cleanup-stale-pond-units.sh", *kept_names, LOADED_TIMERS=json.dumps(loaded))
        self.assertEqual(result.returncode, 0, result.stderr)
        calls = [json.loads(line) for line in (self.root / "systemctl.jsonl").read_text().splitlines()]
        self.assertCountEqual(calls[1:-1], [
            ["--user", "disable", "--now", f"{family}@{retired}.timer"] for family in families
        ])
        self.assertEqual(calls[-1], ["--user", "daemon-reload"])
        self.assertEqual({f.name for f in units.iterdir()}, kept | templates | unrelated)


if __name__ == "__main__":
    unittest.main()
