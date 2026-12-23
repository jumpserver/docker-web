"""Read the checksum-pinned Docker save archive without loading it into a daemon."""
import json
import os
from pathlib import Path
import tarfile


def extract(archive, output, arch, tag, revision):
    with tarfile.open(archive) as image:
        manifest, = json.load(image.extractfile("manifest.json"))
        config = json.load(image.extractfile(manifest["Config"]))
        labels = config["config"]["Labels"]
        if (config["os"] != "linux" or config["architecture"] != arch
                or labels["org.opencontainers.image.version"] != tag.removeprefix("v")
                or labels["org.opencontainers.image.revision"] != revision
                or labels["org.jumpserver.gateway.tlcp"] != "1"):
            raise ValueError("JumpGate release platform, version, revision or TLCP mismatch")

        # Never unpack the base OS, image links or device files into the build stage.
        for blob in manifest["Layers"]:
            with tarfile.open(fileobj=image.extractfile(blob), mode="r|*") as layer:
                for entry in layer:
                    if not (entry.name == "usr/local/bin/jumpgate" or
                            entry.name.startswith(("usr/share/jumpgate/", "usr/share/doc/jumpgate/"))):
                        continue
                    if entry.isdir():
                        continue
                    if not entry.isfile() or "/.wh." in entry.name or ".." in Path(entry.name).parts:
                        raise ValueError(f"Unexpected JumpGate layer entry: {entry.name}")
                    layer.extract(entry, output, filter="data")

    for path in ("usr/local/bin/jumpgate", "usr/share/jumpgate/web/index.html",
                 "usr/share/jumpgate/tlcp/lib/libcrypto.so.3", "usr/share/jumpgate/tlcp/lib/libssl.so.3",
                 "usr/share/doc/jumpgate/licenses/tongsuo"):
        if not (output / path).is_file():
            raise ValueError(f"JumpGate release missing {path}")


if __name__ == "__main__":
    extract("/tmp/gate.tar.gz", Path("/out"), os.environ["TARGETARCH"],
            os.environ["JUMPGATE_RELEASE"], os.environ["JUMPGATE_REVISION"])
