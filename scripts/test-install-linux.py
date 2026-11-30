#!/usr/bin/env python3
"""Verify that installing a bare app update keeps the Linux video runtime."""
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest


class InstallLinuxTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="croc-install-test-")
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        scripts = self.root / "scripts"
        scripts.mkdir()
        self.installer = scripts / "install-linux.sh"
        shutil.copy2(Path(__file__).with_name("install-linux.sh"), self.installer)
        self.bundle = self.root / "app/build/linux/x64/release/bundle"
        (self.bundle / "lib").mkdir(parents=True)
        (self.bundle / "lib/libcroc_engine.so").touch()
        app = self.bundle / "croc_nearby_app"
        app.write_text("#!/bin/sh\nexit 0\n")
        app.chmod(0o755)
        self.destination = self.root / "installed/app"

    def runtime(self, path, value):
        (path / "plugins").mkdir(parents=True)
        (path / "plugins/codec.so").write_text(value)
        (path / "libcodec.so").write_text(value)
        return path

    def install(self, explicit=None):
        env = dict(os.environ, CROC_INSTALL_DIR=str(self.destination))
        env.pop("CROC_MEDIA_DIR", None)
        if explicit is not None:
            env["CROC_MEDIA_DIR"] = str(explicit)
        subprocess.run(["bash", str(self.installer)], env=env, check=True,
                       capture_output=True, text=True)

    def assert_runtime(self, value):
        for file in ["plugins/codec.so", "libcodec.so"]:
            self.assertEqual((self.destination / "media" / file).read_text(), value)

    def test_update_preserves_installed_runtime(self):
        self.runtime(self.destination / "media", "installed")
        self.install()
        self.assert_runtime("installed")
        self.install()
        self.assert_runtime("installed")

    def test_recovers_runtime_stored_beside_app(self):
        self.runtime(self.destination.parent / "media", "shared")
        self.install()
        self.assert_runtime("shared")

    def test_explicit_runtime_overrides_existing(self):
        self.runtime(self.destination / "media", "old")
        supplied = self.runtime(self.root / "supplied", "new")
        self.install(supplied)
        self.assert_runtime("new")

    def test_packaged_runtime_takes_precedence(self):
        self.runtime(self.destination / "media", "old")
        self.runtime(self.bundle / "media", "packaged")
        self.install()
        self.assert_runtime("packaged")

    def test_missing_explicit_runtime_preserves_current_install(self):
        self.runtime(self.destination / "media", "old")
        with self.assertRaises(subprocess.CalledProcessError):
            self.install(self.root / "missing")
        self.assert_runtime("old")
        self.assertEqual(list(self.destination.parent.glob("app.stage.*")), [])


if __name__ == "__main__":
    unittest.main()
