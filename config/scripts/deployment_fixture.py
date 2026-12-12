"""Temporary deployment layout for exercising the host shell scripts in CI."""

import os
from pathlib import Path
import shlex
import shutil
import subprocess
import tempfile
import unittest


class DeploymentFixture(unittest.TestCase):
    scripts = ()

    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name).resolve()
        self.script_dir = self.root / "config/scripts"
        self.bin = self.root / "bin"
        self.env_dir = self.root / "env"
        for directory in (self.script_dir, self.bin, self.env_dir):
            directory.mkdir(parents=True)
        for script in self.scripts:
            shutil.copy2(Path(__file__).with_name(script), self.script_dir / script)

    def instance_env(self, instance, **values):
        path = self.env_dir / f"{instance}.env"
        path.write_text("".join(f"{key}={shlex.quote(str(value))}\n" for key, value in values.items()))
        return path

    def executable(self, path, source):
        path.write_text(source)
        path.chmod(0o755)

    def run_host(self, script, *args, **env):
        return subprocess.run(
            ["bash", self.script_dir / script, *args], cwd=self.root, capture_output=True,
            text=True, timeout=30,
            env={"HOME": str(self.root), "PATH": f"{self.bin}:{os.defpath}", "LC_ALL": "C", **env},
        )

    def run_in_image(self, command, *args, **env):
        """Use CI's pre-pulled IMAGE; /usr/bin/pond and the deployment are private to the container."""
        variables = {"HOME": "/fixture", "PATH": "/fixture/bin:/usr/local/bin:/usr/bin:/bin",
                     "LC_ALL": "C", **env}
        return subprocess.run([
            "docker", "run", "--rm", "--pull=never", "--network=none",
            "--user", f"{os.getuid()}:{os.getgid()}", "--workdir", "/fixture",
            "--mount", f"type=bind,src={self.root},dst=/fixture",
            "--mount", f"type=bind,src={self.bin / 'pond'},dst=/usr/bin/pond,readonly",
            *(arg for item in variables.items() for arg in ("--env", "=".join(item))),
            "--entrypoint", command, os.environ["IMAGE"], *args,
        ], capture_output=True, text=True, timeout=120)
