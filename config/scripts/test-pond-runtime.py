#!/usr/bin/env python3
"""Check monitor dispatch and the Podman arguments used by timer ticks."""

import json
import os
import unittest

from deployment_fixture import DeploymentFixture


RECORDER = """#!/usr/bin/python3
import json, os, sys
print(json.dumps(sys.argv[1:]))
sys.exit(int(os.environ.get("WRAPPER_EXIT", 0)))
"""


class PondRuntime(DeploymentFixture):
    scripts = ("pond.sh", "run-monitor.sh", "pond-lock.sh", "run.sh")

    def setUp(self):
        super().setUp()
        self.executable(self.bin / "podman", RECORDER)
        self.executable(self.bin / "uname", '#!/bin/sh\necho "$MACHINE"\n')
        self.executable(self.script_dir / "pond-native.sh", RECORDER)

    def test_native_monitor_is_read_only_and_propagates_failure(self):
        self.instance_env("water-prod", POND_RUNTIME="native")
        result = self.run_host("run-monitor.sh", "water-prod", WRAPPER_EXIT="7")
        self.assertEqual(result.returncode, 7, result.stderr)
        self.assertEqual(json.loads(result.stdout),
                         ["water-prod", "run", "--read-only", "/system/run/00-monitor", "push"])

    def test_monitor_shares_reader_lock_and_excludes_writer(self):
        self.instance_env("water-prod", POND_RUNTIME="native")
        lock = self.root / f"watertown-{os.getuid()}-water-prod.lock"
        self.executable(self.script_dir / "pond-native.sh", """#!/bin/bash
flock -n -s "$LOCK" true || exit 1
flock -n -E 42 "$LOCK" true
test "$?" = 42
""")
        result = self.run_host("run-monitor.sh", "water-prod", XDG_RUNTIME_DIR=str(self.root),
                               LOCK=str(lock))
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_container_monitor_publishes_to_the_configured_host_directory(self):
        monitor = self.root / "monitor output"
        env_file = self.instance_env("water-staging", MONITOR_OUTPUT_DIR=monitor, POND_VOLUME="water-vol")
        result = self.run_host("run-monitor.sh", "water-staging", MACHINE="aarch64")
        self.assertEqual(result.returncode, 0, result.stderr)
        args = json.loads(result.stdout)
        self.assertEqual(args[0], "run")
        self.assertIn("--pull=missing", args)
        self.assertEqual(args[args.index("--env-file") + 1], str(env_file))
        mounts = [value for flag, value in zip(args, args[1:]) if flag == "-v"]
        self.assertCountEqual(mounts, ["water-vol:/pond", f"{self.root}/config:/config:ro",
                                       f"{monitor}:/monitor"])
        self.assertIn("MONITOR_OUTPUT_DIR=/monitor", args)
        self.assertNotIn("POND_IGNORE_LIMITS=1", args)
        self.assertEqual(args[-5:], ["ghcr.io/jmacd/watertown/watertown:latest-arm64",
                                     "run", "--read-only", "/system/run/00-monitor", "push"])

    def test_refresh_pulls_only_the_selected_channel(self):
        for instance, machine, tag in [
            ("water-prod", "x86_64", "prod-amd64"), ("water-staging", "arm64", "latest-arm64"),
        ]:
            with self.subTest(instance=instance):
                self.instance_env(instance)
                result = self.run_host("pond.sh", instance, "--pull-image", MACHINE=machine)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(json.loads(result.stdout), ["pull", f"ghcr.io/jmacd/watertown/watertown:{tag}"])

    def test_only_opted_in_water_staging_splits_ingest_from_upkeep(self):
        self.executable(self.script_dir / "pond.sh", """#!/bin/bash
shift
flock -n -s -E 42 "$LOCK" true
test "$?" = 42 || exit 1
echo "$*"
""")
        ingest = "run /etc/ingest"
        upkeep = ["--pull-image", "maintain --compact --collapse-versions 100"]
        for instance, enabled in [("water-staging", "false"), ("water-prod", "true"),
                                  ("water-staging", "true")]:
            with self.subTest(instance=instance, enabled=enabled):
                self.instance_env(instance, WATER_STAGING_FIVE_MINUTE_INGEST=enabled)
                env = dict(XDG_RUNTIME_DIR=str(self.root),
                           LOCK=str(self.root / f"watertown-{os.getuid()}-{instance}.lock"))
                split = instance == "water-staging" and enabled == "true"
                result = self.run_host("run.sh", instance, **env)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(result.stdout.splitlines(),
                                 [ingest] if split else [upkeep[0], ingest, upkeep[1]])
                result = self.run_host("run.sh", instance, "upkeep", **env)
                self.assertEqual(result.returncode, 0 if split else 2, result.stderr)
                self.assertEqual(result.stdout.splitlines(), upkeep if split else [])

    def test_prod_command_preserves_arguments_and_resolves_read_only_mounts(self):
        build = self.root / "build-1"
        build.mkdir()
        current = self.root / "current"
        current.symlink_to(build)
        data = self.root / "data feed"
        self.instance_env("site-prod", DATA_DIR=data, ANALYTICS_SITE_ROOT=current)
        result = self.run_host("pond.sh", "site-prod", "list", "/two words",
                               MACHINE="x86_64", POND_IGNORE_LIMITS="1")
        self.assertEqual(result.returncode, 0, result.stderr)
        args = json.loads(result.stdout)
        self.assertIn(f"{build}:/published:ro", args)
        self.assertIn(f"{data}:/data:ro", args)
        self.assertIn("pond-site-prod:/pond", args)
        self.assertIn("POND_IGNORE_LIMITS=1", args)
        self.assertEqual(args[-3:], ["ghcr.io/jmacd/watertown/watertown:prod-amd64", "list", "/two words"])


if __name__ == "__main__":
    unittest.main()
