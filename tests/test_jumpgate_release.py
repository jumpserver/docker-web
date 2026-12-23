"""Offline tests for the Docker save subset used by JumpGate releases."""
import io
import json
from pathlib import Path
import runpy
import tarfile
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[1]
extract = runpy.run_path(str(ROOT / "jumpgate/extract-release.py"))["extract"]
TAG, REV = "v1.2.3-rc.1", "a" * 40
FILES = ("usr/local/bin/jumpgate", "usr/share/jumpgate/web/index.html",
         "usr/share/jumpgate/tlcp/lib/libssl.so.3", "usr/share/jumpgate/tlcp/lib/libcrypto.so.3",
         "usr/share/doc/jumpgate/licenses/tongsuo")


def pack(archive, name, data):
    entry = tarfile.TarInfo(name)
    entry.size = len(data)
    archive.addfile(entry, io.BytesIO(data))


class JumpGateReleaseTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.image = self.root / "gate.tar.gz"
        self.output = self.root / "output"

    def build(self, files=FILES, tlcp="1"):
        config = {"os": "linux", "architecture": "arm64", "config": {"Labels": {
            "org.opencontainers.image.version": TAG[1:],
            "org.opencontainers.image.revision": REV,
            "org.jumpserver.gateway.tlcp": tlcp}}}
        layer = io.BytesIO()
        with tarfile.open(fileobj=layer, mode="w:gz") as data:
            for path in files:
                pack(data, path, b"fixture")
        with tarfile.open(self.image, "w:gz") as archive:
            pack(archive, "manifest.json", b'[{"Config":"config","Layers":["layer"]}]')
            pack(archive, "config", json.dumps(config).encode())
            pack(archive, "layer", layer.getvalue())

    def test_extracts_only_runtime(self):
        self.build(FILES + ("etc/passwd", "usr/local/bin/unrelated"))
        extract(self.image, self.output, "arm64", TAG, REV)
        paths = [str(p.relative_to(self.output)) for p in self.output.rglob("*") if p.is_file()]
        self.assertCountEqual(paths, FILES)

    def test_rejects_wrong_build(self):
        self.build()
        for args in (("amd64", TAG, REV), ("arm64", "v2", REV), ("arm64", TAG, "b" * 40)):
            with self.assertRaises(ValueError):
                extract(self.image, self.output, *args)
        self.build(tlcp="0")
        with self.assertRaises(ValueError):
            extract(self.image, self.output, "arm64", TAG, REV)

    def test_rejects_incomplete_or_unsafe_layers(self):
        for files in (FILES[:-1], FILES + ("usr/share/jumpgate/../../../other",),
                      FILES + ("usr/share/jumpgate/.wh.web",)):
            self.build(files)
            with self.assertRaises(ValueError):
                extract(self.image, self.output, "arm64", TAG, REV)
        self.assertFalse((self.output / "other").exists())
