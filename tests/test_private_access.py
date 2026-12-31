"""Build the public download tree offline, without fetching client releases."""
import hashlib
import json
from pathlib import Path
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]
STAGE = ROOT / "private-access/stage.sh"


class PrivateDownloadsTest(unittest.TestCase):
    def setUp(self):
        work = tempfile.TemporaryDirectory()
        self.addCleanup(work.cleanup)
        self.root = Path(work.name)
        self.site = self.root / "site"
        self.package = self.root / "JumpServer-Client.pkg"
        self.package.write_bytes(b"private access test binary")
        (self.root / "ssh-tool.exe").write_bytes(b"unrelated")

    def stage(self, *packages, version="5.4.0", channel="release", ok=True):
        proc = subprocess.run(["sh", str(STAGE), str(self.site), version, channel, *packages],
                              capture_output=True, text=True)
        self.assertEqual(proc.returncode == 0, ok, proc.stderr)
        if ok:
            return json.loads((self.site / "download/manifest.json").read_text())

    def test_preview_has_only_selected_packages_and_correct_digest(self):
        manifest = self.stage(f"macos-arm64={self.package}", channel="preview")
        self.assertEqual(manifest, {
            "schema": 1, "version": "5.4.0", "channel": "preview",
            "clients": [{"platform": "macos-arm64", "file": self.package.name,
                         "bytes": self.package.stat().st_size,
                         "sha256": hashlib.sha256(self.package.read_bytes()).hexdigest()}],
        })
        downloads = self.site / "download/client"
        self.assertEqual([p.name for p in downloads.iterdir()], [self.package.name])
        self.assertTrue((downloads / self.package.name).samefile(self.package))
        self.assertEqual([p.name for p in (self.site / "guide").iterdir()], ["index.html"])
        self.assertFalse(any(p.is_symlink() for p in self.site.rglob("*")))

    def test_unapproved_clients_are_not_advertised(self):
        self.assertNotIn("private-access", (ROOT / "Dockerfile").read_text())
        self.assertIn('org.jumpserver.private-access.guide="1"', (ROOT / "Dockerfile-ee").read_text())
        self.assertEqual(self.stage()["clients"], [])
        self.assertEqual(list((self.site / "download/client").iterdir()), [])
        for name in ("guide.js", "guide.css", "mark.svg", "network.svg", "languages.js"):
            self.assertGreater((self.site / "download" / name).stat().st_size, 0)
        # A second run must not publish stale files from an earlier selection.
        self.stage(f"macos-arm64={self.package}", ok=False)

    def test_reject_unknown_or_unsafe_artifacts(self):
        alias = self.root / "alias.pkg"
        alias.symlink_to(self.package)
        for filename in ("bad name.pkg", ".hidden.pkg", "wrong.exe", "empty.pkg"):
            (self.root / filename).write_bytes(b"" if filename.startswith("empty") else b"test")
        for entry in ("alias.pkg", "bad name.pkg", ".hidden.pkg", "wrong.exe", "empty.pkg", "missing.pkg"):
            with self.subTest(entry=entry):
                self.site = self.root / ("site-" + entry)
                self.stage(f"macos-arm64={self.root / entry}", ok=False)
        self.site = self.root / "duplicates"
        self.stage(*[f"macos-arm64={self.package}"] * 2, ok=False)
        self.site = self.root / "bad-version"
        self.stage(version='evil"version', ok=False)
        self.stage(channel="unknown", ok=False)
