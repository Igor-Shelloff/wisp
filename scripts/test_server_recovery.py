import io
from pathlib import Path
import tempfile
import tarfile
import unittest

from server_recovery import VPN, pack, unpack


class Snapshot(unittest.TestCase):
    def test_roundtrip(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp).resolve()
            records = [VPN, "var/lib/wisp-devices/abc", "var/lib/wisp-relay/abc/123.msg"]
            omitted = ["var/lib/wisp-relay/prekeys/key", "etc/shadow"]
            for name in records + omitted:
                (root / name).parent.mkdir(parents=True, exist_ok=True)
                (root / name).write_bytes(b"fixture")
            buf = io.BytesIO()
            pack(root, buf)
            buf.seek(0)
            stage = root / "restore"
            unpack(buf, stage)
            for name in records:
                self.assertEqual((stage / name).read_bytes(), b"fixture")
            for name in omitted:
                self.assertFalse((stage / name).exists())

    def test_reject_unsafe_paths(self):
        for name, kind in [("../../secret", tarfile.REGTYPE), ("/etc/passwd", tarfile.REGTYPE),
                           (VPN, tarfile.SYMTYPE), ("var/lib/wisp-relay/../secret", tarfile.REGTYPE)]:
            buf = io.BytesIO()
            with tarfile.open(fileobj=buf, mode="w") as archive:
                item = tarfile.TarInfo(name)
                item.type = kind
                archive.addfile(item)
            buf.seek(0)
            with tempfile.TemporaryDirectory() as tmp, self.assertRaises(ValueError):
                unpack(buf, Path(tmp))


if __name__ == "__main__":
    unittest.main()
