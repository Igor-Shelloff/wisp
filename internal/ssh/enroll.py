import base64
import ipaddress
import json
import os
import re
import subprocess
import sys
import tempfile
import time
from pathlib import Path


def transition(config, req, live_routes, now):
    key, slot = req["key"], req["id"]
    if len(base64.b64decode(key, validate=True)) != 32 or not re.fullmatch(r"[a-f0-9]{32}", slot):
        raise ValueError("invalid device identity")
    start = "# Wisp device " + slot + "\n"
    end = "# End Wisp device " + slot + "\n"
    tomb = "# Revoked Wisp device " + slot + " " + key + "\n"
    operation = req["op"]
    if operation not in ("approve", "revoke", "recover"):
        raise ValueError("invalid operation")
    if operation == "approve" and not now < req["expires"] <= now + 15 * 60 + 30:
        raise ValueError("registration request expired")
    if tomb in config:
        if operation == "revoke":
            return config, None
        raise ValueError("device revoked")
    if start in config:
        a = config.index(start)
        b = config.index(end, a) + len(end)
        block = config[a:b]
        found = re.fullmatch(re.escape(start) + r"\[Peer\]\nPublicKey = (\S+)\nAllowedIPs = ([0-9.]+)/32\n" + re.escape(end), block)
        if not found or found[1] != key:
            raise ValueError("device record mismatch")
        if operation == "revoke":
            remaining = config[:a] + tomb + config[b:]
            if any(key in line for line in remaining.splitlines() if not line.startswith("#")):
                raise ValueError("duplicate device key")
            return remaining, None
        ip = str(ipaddress.IPv4Address(found[2]))
        if any(ip + "/32" in line.split() for other, line in live_routes.items() if other != key):
            raise ValueError("device address conflict")
        if operation == "recover" and live_routes.get(key) != ip + "/32":
            raise ValueError("device registration incomplete")
        return config, ip
    if operation == "recover":
        raise ValueError("registration request expired")
    if operation == "revoke":
        if key in config or key in live_routes:
            raise ValueError("unmanaged peer with this key")
        return config.rstrip() + "\n" + tomb, None
    if key in config or key in live_routes:
        raise ValueError("device key already registered")
    address = re.search(r"(?mi)^\s*Address\s*=\s*([^,\s]+)", config)
    if not address:
        raise ValueError("missing interface address")
    interface = ipaddress.IPv4Interface(address[1])
    if interface.network.prefixlen != 24:
        raise ValueError("Wisp requires a /24 VPN")
    ranges = re.findall(r"(?mi)^\s*AllowedIPs\s*=\s*([^#\n]+)", config)
    ranges.extend(live_routes.values())
    used = [ipaddress.ip_network(c, strict=False) for line in ranges for c in re.split(r"[,\s]+", line.strip()) if c and c != "(none)"]
    ip = next((h for h in interface.network.hosts() if h != interface.ip and not any(h in n for n in used)), None)
    if ip is None:
        raise ValueError("VPN subnet is full")
    return config.rstrip() + "\n\n" + start + "[Peer]\nPublicKey = " + key + "\nAllowedIPs = " + str(ip) + "/32\n" + end, str(ip)


def write_atomic(target, value, mode):
    tmp = tempfile.NamedTemporaryFile(mode="w", encoding="utf-8", newline="\n",
                                      dir=target.parent, delete=False)
    try:
        with tmp:
            tmp.write(value)
            tmp.flush()
            os.fchmod(tmp.fileno(), mode)
            os.fsync(tmp.fileno())
        os.replace(tmp.name, target)
    finally:
        if os.path.exists(tmp.name):
            os.unlink(tmp.name)
    fd = os.open(target.parent, os.O_DIRECTORY)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)


def main(req):
    import fcntl
    path = Path("/etc/amnezia/amneziawg/awg0.conf")
    def awg(*args):
        return subprocess.check_output(["awg", *args], text=True, timeout=15).strip()
    with open(path.parent / ".wisp-devices.lock", "a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        if awg("show", "awg0", "public-key") != req["server"]:
            raise ValueError("wrong VPN server")
        def routes():
            return dict(line.split(None, 1) for line in awg("show", "awg0", "allowed-ips").splitlines())
        directory = Path("/var/lib/wisp-devices")
        directory.mkdir(mode=0o755, exist_ok=True)
        def entry(field):
            name = req[field]
            if not re.fullmatch(r"[a-f0-9]{32}", name):
                raise ValueError("invalid mailbox identity")
            return directory / name
        device = entry("mailbox")
        admin = entry("admin")
        if device == admin:
            raise ValueError("administrator key cannot be enrolled or revoked")
        current = device.read_text() if device.exists() else ""
        if current and current not in ("active " + req["id"], "revoked " + req["id"]):
            raise ValueError("identity is bound to another device")
        if req["op"] == "approve" and current.startswith("revoked"):
            raise ValueError("device revoked")
        old = path.read_text()
        new, ip = transition(old, req, routes(), int(time.time()))


        if req["op"] == "recover":
            if current != "active " + req["id"] or not admin.is_file() or admin.read_text() != "active administrator":
                raise ValueError("device registration incomplete")
            print(ip)
            return
        if req["op"] == "revoke":
            write_atomic(device, "revoked " + req["id"], 0o644)
        if new != old:
            write_atomic(path, new, 0o600)
        key = req["key"]
        if ip:
            awg("set", "awg0", "peer", key, "allowed-ips", ip + "/32")
            if routes().get(key) != ip + "/32":
                raise ValueError("could not verify device registration")
        else:
            awg("set", "awg0", "peer", key, "remove")
            if key in routes():
                raise ValueError("could not verify device removal")
        if ip:
            write_atomic(device, "active " + req["id"], 0o644)
            write_atomic(admin, "active administrator", 0o644)
        print(ip or "revoked")


if __name__ == "__main__":
    main(json.loads(base64.b64decode(sys.argv[1])))
