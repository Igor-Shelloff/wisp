import base64
import contextlib
import io
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import MagicMock, patch

import enroll
from enroll import transition


class EnrollmentTest(unittest.TestCase):
    def test_lost_reply_and_read_only_recovery(self):


        with tempfile.TemporaryDirectory() as work:
            config = Path(work) / "awg0.conf"
            directory = Path(work) / "devices"
            paths = {"/etc/amnezia/amneziawg/awg0.conf": config,
                     "/var/lib/wisp-devices": directory}
            config.write_text("[Interface]\nAddress = 10.9.9.1/24\n")
            req = dict(id="1"*32, key=base64.b64encode(bytes([1])*32).decode(),
                       server="test", mailbox="2"*32, admin="3"*32, op="approve", expires=1900)
            live = {"legacy": "10.9.9.2/31,10.9.9.4/32"}
            changes = []

            def awg(command, **_):
                self.assertEqual(command[0], "awg")
                if command[1:] == ["show", "awg0", "public-key"]:
                    return "test"
                if command[1:] == ["show", "awg0", "allowed-ips"]:
                    return "\n".join(f"{key} {ip}" for key, ip in live.items())
                self.assertEqual(command[1:5], ["set", "awg0", "peer", req["key"]])
                changes.append(command)
                if command[5] == "remove":
                    live.pop(req["key"], None)
                else:
                    live[req["key"]] = command[6]
                return ""

            def run(op, now):
                out = io.StringIO()
                with contextlib.redirect_stdout(out), patch("enroll.time.time", return_value=now):
                    enroll.main(dict(req, op=op))
                return out.getvalue().strip()


            fake_os = MagicMock(wraps=os)
            fake_os.O_DIRECTORY = 0
            fake_os.open.return_value = -1
            fake_os.close.return_value = None
            fake_os.fsync.return_value = None
            fake_os.fchmod = MagicMock()
            with patch.dict("sys.modules", {"fcntl": MagicMock()}), \
                    patch("enroll.Path", side_effect=paths.__getitem__), \
                    patch("enroll.os", fake_os), \
                    patch("enroll.subprocess.check_output", side_effect=awg):
                self.assertEqual(run("approve", 1000), "10.9.9.5")
                initial = config.read_bytes()
                self.assertEqual(run("recover", 2000), "10.9.9.5")
                self.assertEqual(len(changes), 1)
                self.assertEqual(config.read_bytes(), initial)
                self.assertEqual(run("approve", 1010), "10.9.9.5")
                self.assertEqual(config.read_bytes(), initial)
                self.assertEqual(run("revoke", 2001), "revoked")
                with self.assertRaises(ValueError):
                    run("recover", 2002)
                self.assertNotIn(req["key"], live)

    def test_expiry_retry_restore_and_sibling(self):
        baseline = "[Interface]\nAddress = 10.77.0.1/24\n"
        def request(slot):
            return dict(id=str(slot)*32, key=base64.b64encode(bytes([slot])*32).decode(),
                        op="approve", expires=1900)
        a, b = request(1), request(2)
        with self.assertRaises(ValueError):
            transition(baseline, a, {}, 1901)
        first, ip = transition(baseline, a, {"legacy": "10.77.0.2/32"}, 1000)
        self.assertEqual(ip, "10.77.0.3")
        self.assertEqual(transition(first, a, {}, 1000), (first, ip))
        backup, ip2 = transition(first, b, {"legacy": "10.77.0.2/32"}, 1000)
        saved = dict(a, op="recover")
        self.assertEqual(transition(backup, saved, {a["key"]: ip + "/32"}, 2000), (backup, ip))
        for config, routes in [(baseline, {}), (backup, {}), (backup, {a["key"]: ip2 + "/32"})]:
            with self.assertRaises(ValueError):
                transition(config, saved, routes, 2000)
        a["op"] = "revoke"
        restored, _ = transition(backup, a, {}, 1902)
        self.assertNotIn("PublicKey = " + a["key"], restored)
        self.assertEqual(transition(restored, a, {}, 1903)[0], restored)
        self.assertEqual(transition(restored, b, {}, 1000), (restored, ip2))
        with self.assertRaises(ValueError):
            transition(restored, saved, {a["key"]: ip + "/32"}, 2000)
        a["op"] = "approve"
        with self.assertRaises(ValueError):
            transition(restored, a, {}, 1000)

if __name__ == "__main__":
    unittest.main()
