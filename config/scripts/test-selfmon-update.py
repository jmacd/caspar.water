#!/usr/bin/env python3
"""Exercise native package policy with Debian version comparison and no actual install."""

import unittest

from deployment_fixture import DeploymentFixture


class SelfmonUpdate(DeploymentFixture):
    scripts = ("update-selfmon.sh",)
    package = "watertown_1.10.0_amd64.deb"
    registry = "ghcr.io/jmacd/watertown/pond-deb"

    def setUp(self):
        super().setUp()
        self.executable(self.bin / "uname", "#!/bin/sh\necho x86_64\n")
        self.executable(self.bin / "pond", '#!/bin/sh\ntest "$1" = --version\n')
        self.executable(self.bin / "dpkg-query", '#!/bin/sh\necho "$INSTALLED_VERSION"\n')
        self.executable(self.bin / "oras", """#!/bin/sh
set -eu
test "$1" = pull
test "$3" = --output
echo "$2" >> /fixture/pulls
test "${FAIL_PULL:-0}" = 0
cp /fixture/*.deb "$4/"
""")
        self.executable(self.bin / "sudo", """#!/bin/sh
set -eu
test "$1" = dpkg
test "$2" = -i
test -f "$3"
basename "$3" >> /fixture/installs
exit "${INSTALL_EXIT:-0}"
""")

    def build_artifact(self):
        debian = self.root / "pkg/DEBIAN"
        debian.mkdir(parents=True)
        (debian / "control").write_text(
            "Package: watertown\nVersion: 1.10.0\nArchitecture: amd64\n"
            "Maintainer: Test <test@example.invalid>\nDescription: updater fixture\n"
        )
        result = self.run_in_image("/usr/bin/dpkg-deb", "--build", "--root-owner-group",
                                   "/fixture/pkg", f"/fixture/{self.package}")
        self.assertEqual(result.returncode, 0, result.stderr)

    def update(self, installed, **env):
        return self.run_in_image("/bin/bash", "config/scripts/update-selfmon.sh", "selfmon",
                                 INSTALLED_VERSION=installed, **env)

    def test_promoted_channel_installs_only_a_strictly_newer_package(self):
        self.instance_env("selfmon", DEB_CHANNEL="prod")
        self.build_artifact()
        installs = self.root / "installs"
        for installed in ("1.10.0", "1.11.0"):
            result = self.update(installed)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertFalse(installs.exists(), f"must not reinstall or downgrade {installed}")
        result = self.update("1.9.9")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(installs.read_text().splitlines(), [self.package])
        self.assertEqual((self.root / "pulls").read_text().splitlines(), [f"{self.registry}:prod-amd64"] * 3)

    def test_failed_pull_or_install_warns_without_failing_the_timer(self):
        result = self.update("1.9.9", FAIL_PULL="1")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("oras pull failed", result.stderr)
        self.assertFalse((self.root / "installs").exists())
        self.assertEqual((self.root / "pulls").read_text().splitlines(), [f"{self.registry}:latest-amd64"])

        self.build_artifact()
        result = self.update("1.9.9", INSTALL_EXIT="1")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("dpkg -i failed", result.stderr)
        self.assertEqual((self.root / "installs").read_text().splitlines(), [self.package])


if __name__ == "__main__":
    unittest.main()
