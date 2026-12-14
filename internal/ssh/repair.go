package ssh

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const repairScriptTemplate = `set -u
SUDO=""
if [ "$(id -u)" -ne 0 ]; then SUDO="sudo"; fi
echo "=== AmneziaWG: clients and handshakes ==="
$SUDO awg show {{IFACE}} 2>&1 | head -80
echo
echo "=== IP forwarding (must be 1) ==="
cat /proc/sys/net/ipv4/ip_forward
echo
echo "=== Firewall: ufw ==="
if command -v ufw >/dev/null 2>&1; then $SUDO ufw status verbose 2>&1 | head -40; else echo "ufw is not installed"; fi
echo
echo "=== Firewall: FORWARD chain (before repair) ==="
$SUDO iptables -S FORWARD 2>&1 | head -30
echo
echo "=== Mailbox service ==="
systemctl is-active wisp-relay 2>&1 || true
(ss -ltn 2>/dev/null | grep ":{{PORT}} ") || echo "port {{PORT}} is not listening"
echo
echo "=== Repair ==="
$SUDO sysctl -w net.ipv4.ip_forward=1 >/dev/null 2>&1 && echo "ip_forward = 1"
echo "net.ipv4.ip_forward=1" | $SUDO tee /etc/sysctl.d/99-wisp.conf >/dev/null
if $SUDO iptables -C FORWARD -i {{IFACE}} -o {{IFACE}} -j ACCEPT 2>/dev/null; then
  echo "FORWARD {{IFACE}} to {{IFACE}}: rule already present"
else
  $SUDO iptables -I FORWARD 1 -i {{IFACE}} -o {{IFACE}} -j ACCEPT && echo "FORWARD {{IFACE}} to {{IFACE}}: rule added"
fi
if command -v ufw >/dev/null 2>&1 && $SUDO ufw status 2>/dev/null | grep -q "Status: active"; then
  $SUDO ufw route allow in on {{IFACE}} out on {{IFACE}} >/dev/null 2>&1 && echo "ufw: routed traffic {{IFACE}} to {{IFACE}} allowed"
  $SUDO ufw allow in on {{IFACE}} to any port {{PORT}} proto tcp >/dev/null 2>&1 && echo "ufw: mailbox port {{PORT}} allowed on {{IFACE}}"
fi
if $SUDO iptables -C INPUT -i {{IFACE}} -p tcp --dport {{PORT}} -j ACCEPT 2>/dev/null; then
  echo "INPUT {{PORT}}: rule already present"
else
  $SUDO iptables -I INPUT 1 -i {{IFACE}} -p tcp --dport {{PORT}} -j ACCEPT && echo "INPUT {{PORT}}: rule added"
fi
if command -v netfilter-persistent >/dev/null 2>&1; then $SUDO netfilter-persistent save >/dev/null 2>&1 && echo "firewall rules saved"; fi
echo
echo "=== FORWARD chain (after repair) ==="
$SUDO iptables -S FORWARD 2>&1 | head -30
echo "=== DONE ==="
`

func repairScript(iface string, port int) (string, error) {
	if !ifaceRe.MatchString(iface) {
		return "", fmt.Errorf("bad interface name %q", iface)
	}
	if port < 1024 || port > 65535 {
		return "", fmt.Errorf("bad port %d", port)
	}
	return strings.NewReplacer("{{IFACE}}", iface, "{{PORT}}", strconv.Itoa(port)).Replace(repairScriptTemplate), nil
}

func (d *Deployer) RepairNetwork(ctx context.Context, port int) (string, error) {
	iface := d.detectAwgInterface(ctx)
	if iface == "" {
		iface = "awg0"
	}
	script, err := repairScript(iface, port)
	if err != nil {
		return "", err
	}
	out, err := d.run(ctx, script, 2*time.Minute)
	if err != nil {
		return out, fmt.Errorf("server check failed: %w", err)
	}

	if perr := d.ensurePostUpRule(ctx, iface); perr != nil {
		out += "\nPostUp: " + perr.Error()
	} else {
		out += "\nPostUp: checked"
	}
	return out, nil
}
