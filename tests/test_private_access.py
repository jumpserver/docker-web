"""Build the public download tree offline, without fetching client releases."""
import hashlib
from html.parser import HTMLParser
import json
from pathlib import Path
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]
STAGE = ROOT / "private-access/stage.sh"


class GuideMarkup(HTMLParser):
    def __init__(self):
        super().__init__()
        self.links = {}
        self.translations = set()

    def handle_starttag(self, tag, attrs):
        fields = dict(attrs)
        if "data-text" in fields:
            self.translations.add(fields["data-text"])
        if tag == "a":
            self.links[fields.get("id")] = fields.get("href")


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

    def test_offline_guide_can_open_the_client_even_without_a_download(self):
        self.assertEqual(self.stage()["clients"], [])
        markup = GuideMarkup()
        markup.feed((self.site / "guide/index.html").read_text())
        self.assertEqual(markup.links["launch"], "jms2://open")
        self.assertEqual(markup.links["reopen"], "jms2://open")
        self.assertIsNone(markup.links["download"])
        catalog = (self.site / "download/languages.js").read_text()
        messages = json.loads(catalog.partition("=")[2].strip().rstrip(";"))
        self.assertEqual(messages["zh"]["title"], "安全连接到 JumpServer")
        for locale, translations in messages.items():
            with self.subTest(locale=locale):
                for key in markup.translations:
                    self.assertTrue(translations.get(key), key)

    def test_unapproved_clients_are_not_advertised(self):
        self.assertNotIn("private-access", (ROOT / "Dockerfile").read_text())
        self.assertIn('org.jumpserver.private-access.guide="1"', (ROOT / "Dockerfile-ee").read_text())
        self.assertEqual(self.stage()["clients"], [])
        self.assertEqual(list((self.site / "download/client").iterdir()), [])
        for name in ("guide.js", "guide.css", "mark.svg", "network.svg", "languages.js"):
            self.assertGreater((self.site / "download" / name).stat().st_size, 0)
        # A second run must not publish stale files from an earlier selection.
        self.stage(f"macos-arm64={self.package}", ok=False)

    def test_launch_and_retry_only_forward_the_https_origin(self):
        self.stage()
        # Run the shipped script, including its initialization of both links.
        subprocess.run(["node", "-e", r"""
            const assert = require("node:assert/strict");
            const vm = require("node:vm");
            const fs = require("node:fs");
            const script = ["languages.js", "guide.js"].map(name => fs.readFileSync(name, "utf8")).join("\n");
            for (const origin of ["https://gateway.example:8443", "https://[2001:db8::1]", "http://example.test"]) {
                const location = new URL(origin + "/path?site=https://other.example&token=secret#session");
                const elements = new Map();
                const document = {
                    cookie: "", documentElement: {}, querySelectorAll: () => [], addEventListener() {},
                    getElementById(id) {
                        if (!elements.has(id)) elements.set(id, { href: "jms2://open", add() {}, setAttribute() {} });
                        return elements.get(id);
                    }
                };
                vm.runInNewContext(script, {
                    document, location, navigator: { language: "en" }, Option: function() {},
                    history: { replaceState() {} }, window: { addEventListener() {} }
                });
                const expected = location.protocol === "https:" ? "?site=" + encodeURIComponent(origin) : "";
                for (const id of ["launch", "reopen"]) assert.equal(elements.get(id).href, "jms2://open" + expected);
                assert.equal(elements.get("address").value, origin);
            }
        """], cwd=self.site / "download", check=True)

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
