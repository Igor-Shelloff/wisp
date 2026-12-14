from hashlib import sha256
from pathlib import Path
import json
import re
import shutil
import zipfile


def digest(path):
    return sha256(path.read_bytes()).hexdigest()


def build():
    root = Path(__file__).resolve().parents[1]
    version = json.loads((root / "frontend/package.json").read_text(encoding="utf-8"))["version"]
    if not re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+(?:-[a-z0-9.]+)?", version):
        raise ValueError("invalid version")
    bin_dir = root / "build/bin"
    base = "Wisp-" + version
    client = bin_dir / (base + ".exe")
    setup = bin_dir / (base + "-setup.exe")
    recovery = bin_dir / ("Wisp-Recovery-" + version + ".exe")
    manifest = bin_dir / (base + "-SHA256.txt")
    executables = (client, recovery, setup)
    expected = {path.name: digest(path) for path in executables}
    lines = manifest.read_text(encoding="ascii").splitlines()
    actual = {name: checksum for checksum, name in (line.split() for line in lines)}
    if len(lines) != len(expected) or actual != expected:
        raise ValueError("release manifest or executable checksum mismatch")

    entries = {name: root / name for name in (
        "LICENSE", "THIRD_PARTY_NOTICES.txt", "RECOVERY.md", "RECOVERY.ru.md",
        "scripts/server_recovery.py"
    )}
    entries.update({path.name: path for path in (client, recovery, manifest)})
    bundle = bin_dir / (base + "-windows-x64.zip")
    with zipfile.ZipFile(bundle, "w", zipfile.ZIP_DEFLATED) as archive:
        for name, path in entries.items():
            archive.write(path, name)
    with zipfile.ZipFile(bundle) as archive:
        if archive.testzip() is not None or archive.namelist() != list(entries):
            raise ValueError("damaged archive")
        for name, path in entries.items():
            if archive.read(name) != path.read_bytes():
                raise ValueError("bundle entry mismatch: " + name)
    checksum = bundle.with_suffix(".zip.sha256")
    checksum.write_text(digest(bundle) + "  " + bundle.name + "\n", encoding="ascii")

    release = root / "build/public/release"
    release.mkdir(parents=True, exist_ok=True)
    for path in (client, setup, bundle, manifest, checksum):
        target = release / path.name
        shutil.copyfile(path, target)
        if digest(target) != digest(path):
            raise ValueError("release copy mismatch: " + target.name)
        print(target.relative_to(root), target.stat().st_size)


if __name__ == "__main__":
    build()
