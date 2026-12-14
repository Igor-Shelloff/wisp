import argparse
import os
from pathlib import Path, PurePosixPath
import shutil
import stat
import subprocess
import tarfile
import tempfile

VPN = "etc/amnezia/amneziawg/awg0.conf"
UNIT = "etc/systemd/system/wisp-relay.service"
ROOTS = [VPN, UNIT, UNIT + ".d", "root/awg", "var/lib/wisp-devices", "var/lib/wisp-relay"]


def allowed(name):
    parts = PurePosixPath(name).parts
    if not parts or ".." in parts or "\\" in name or ":" in name or "/".join(parts) != name:
        return False
    if name.startswith("var/lib/wisp-relay/prekeys/") or name == "var/lib/wisp-relay/prekeys":
        return False
    return any(name == r or name.startswith(r + "/") for r in ROOTS)


def pack(root, stream):
    with tarfile.open(fileobj=stream, mode="w|", dereference=False) as archive:
        def include(info):
            if not allowed(info.name):
                return None
            if not (info.isfile() or info.isdir()):
                raise ValueError("unexpected link or special file: " + info.name)
            return info
        for name in ROOTS:
            path = root / name
            if name == VPN and not path.is_file():
                raise FileNotFoundError(path)
            if path.exists():
                if path.resolve() != path:
                    raise ValueError("unexpected symlink: " + name)
                archive.add(path, arcname=name, filter=include)


def unpack(stream, stage):
    with tarfile.open(fileobj=stream, mode="r|") as archive:
        for entry in archive:
            if not allowed(entry.name) or not (entry.isfile() or entry.isdir()):
                raise ValueError("unexpected entry")
            path = stage / entry.name
            if entry.isdir():
                path.mkdir(mode=0o700, parents=True, exist_ok=True)
            else:
                path.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
                with archive.extractfile(entry) as src, open(path, "xb") as dst:
                    shutil.copyfileobj(src, dst)
    if not (stage / VPN).is_file():
        raise ValueError("missing VPN configuration")


def backup(dest):
    import fcntl
    if subprocess.run(["systemctl", "is-active", "--quiet", "wisp-relay"]).returncode not in (3, 4):
        raise SystemExit("Stop wisp-relay first and suspend device changes")
    with open(Path("/") / Path(VPN).parent / ".wisp-devices.lock", "a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        with tempfile.NamedTemporaryFile(dir=dest.parent) as tmp:
            with subprocess.Popen(["gpg", "--no-symkey-cache", "--symmetric", "--cipher-algo", "AES256",
                                   "--output", "-"], stdin=subprocess.PIPE, stdout=tmp) as proc:
                with proc.stdin:
                    pack(Path("/"), proc.stdin)
                if proc.wait():
                    raise RuntimeError("encryption failed")
            os.fsync(tmp.fileno())
            os.link(tmp.name, dest)


def restore(archive, dest):
    if dest.exists() or dest.is_symlink():
        raise FileExistsError(dest)
    with tempfile.TemporaryDirectory(dir=dest.parent) as tmp:
        stage = Path(tmp) / "snapshot"
        stage.mkdir(mode=0o700)
        with subprocess.Popen(["gpg", "--no-symkey-cache", "--decrypt", str(archive.absolute())],
                              stdout=subprocess.PIPE) as proc:
            with proc.stdout:
                unpack(proc.stdout, stage)
                while proc.stdout.read(65536):
                    pass
            if proc.wait():
                raise RuntimeError("decryption or integrity verification failed")
        stage.rename(dest)


if __name__ == "__main__":
    args = argparse.ArgumentParser(description=__doc__)
    args.add_argument("command", choices=["backup", "restore"])
    args.add_argument("archive", type=Path)
    args.add_argument("stage", type=Path, nargs="?")
    opt = args.parse_args()
    if os.name != "posix" or os.geteuid() != 0:
        args.error("run as root on the Linux server")
    os.umask(0o077)
    if opt.command == "backup" and opt.stage is None:
        backup(opt.archive)
    elif opt.command == "restore" and opt.stage:
        restore(opt.archive, opt.stage)
    else:
        args.error("use backup FILE or restore FILE NEW_DIRECTORY")
