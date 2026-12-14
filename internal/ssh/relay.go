package ssh

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultRelayPort = 51822

	relayChunk = 80_000
)

var (
	ifaceRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,15}$`)
	shaRe   = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

const relayScriptTemplate = `set -eu
SUDO=""
if [ "$(id -u)" -ne 0 ]; then SUDO="sudo"; fi
base64 -d ./upload.b64 | gunzip > ./relay.bin
echo "{{SHA}}  ./relay.bin" | sha256sum -c - >/dev/null
$SUDO install -m 0755 ./relay.bin /usr/local/bin/wisp-relay
rm -f ./upload.b64 ./relay.bin
id wisp-relay >/dev/null 2>&1 || $SUDO useradd --system --no-create-home --shell /usr/sbin/nologin wisp-relay
$SUDO mkdir -p /var/lib/wisp-relay
$SUDO chown wisp-relay: /var/lib/wisp-relay
$SUDO chmod 700 /var/lib/wisp-relay
cat > ./relay.service <<'UNIT'
[Unit]
Description=Wisp mailbox relay (encrypted store-and-forward for the Wisp network)
After=network-online.target
Wants=network-online.target

[Service]
ExecStart=/usr/local/bin/wisp-relay --listen {{IP}}:{{PORT}} --data /var/lib/wisp-relay
User=wisp-relay
UMask=0077
Restart=always
RestartSec=3
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
ReadWritePaths=/var/lib/wisp-relay

[Install]
WantedBy=multi-user.target
UNIT
$SUDO install -m 0644 ./relay.service /etc/systemd/system/wisp-relay.service
rm -f ./relay.service
if command -v ufw >/dev/null 2>&1 && $SUDO ufw status 2>/dev/null | grep -q "Status: active"; then
  $SUDO ufw allow in on {{IFACE}} to any port {{PORT}} proto tcp >/dev/null
fi
if command -v iptables >/dev/null 2>&1; then
  $SUDO iptables -C INPUT -i {{IFACE}} -p tcp --dport {{PORT}} -j ACCEPT 2>/dev/null || $SUDO iptables -I INPUT 1 -i {{IFACE}} -p tcp --dport {{PORT}} -j ACCEPT
  if command -v netfilter-persistent >/dev/null 2>&1; then $SUDO netfilter-persistent save >/dev/null 2>&1 || true; fi
fi
$SUDO systemctl daemon-reload
$SUDO systemctl enable wisp-relay >/dev/null 2>&1
$SUDO systemctl restart wisp-relay
sleep 2
$SUDO systemctl is-active --quiet wisp-relay
echo RELAY_OK
`

func relayScript(sha, listenIP string, port int, iface string) (string, error) {
	if !shaRe.MatchString(sha) {
		return "", fmt.Errorf("bad checksum")
	}
	ip := net.ParseIP(listenIP)
	if ip == nil || ip.To4() == nil || strings.Contains(listenIP, ":") {
		return "", fmt.Errorf("bad VPN address %q", listenIP)
	}
	if port < 1024 || port > 65535 {
		return "", fmt.Errorf("bad port %d", port)
	}
	if !ifaceRe.MatchString(iface) {
		return "", fmt.Errorf("bad interface name %q", iface)
	}
	r := strings.NewReplacer("{{SHA}}", sha, "{{IP}}", ip.To4().String(), "{{PORT}}", strconv.Itoa(port), "{{IFACE}}", iface)
	return r.Replace(relayScriptTemplate), nil
}

func (d *Deployer) Arch(ctx context.Context) (string, error) {
	out, err := d.run(ctx, "uname -m", 15*time.Second)
	if err != nil {
		return "", fmt.Errorf("cannot detect server architecture: %w", err)
	}
	switch strings.TrimSpace(out) {
	case "x86_64", "amd64":
		return "amd64", nil
	case "aarch64", "arm64":
		return "arm64", nil
	}
	return "", fmt.Errorf("unsupported server architecture %q", strings.TrimSpace(out))
}

func (d *Deployer) vpnServerIP(ctx context.Context, iface string) (string, error) {
	if !ifaceRe.MatchString(iface) {
		return "", fmt.Errorf("bad interface name %q", iface)
	}
	out, err := d.run(ctx, fmt.Sprintf("ip -4 -o addr show dev %s | awk '{print $4}' | cut -d/ -f1 | head -1", iface), 15*time.Second)
	if err != nil {
		return "", err
	}
	ip := strings.TrimSpace(out)
	if p := net.ParseIP(ip); p == nil || p.To4() == nil {
		return "", fmt.Errorf("cannot find the VPN address of the server (interface %s)", iface)
	}
	return ip, nil
}

func gunzipAll(gz []byte) ([]byte, error) {
	r, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(r)
}

func (d *Deployer) InstallRelay(ctx context.Context, gz []byte, port int, progress func(step string, percent int)) (string, error) {
	report := func(step string, p int) {
		if progress != nil {
			progress(step, p)
		}
	}
	raw, err := gunzipAll(gz)
	if err != nil {
		return "", fmt.Errorf("embedded relay is damaged: %w", err)
	}
	sum := sha256.Sum256(raw)
	sha := hex.EncodeToString(sum[:])

	report("relay_step_probe", 8)
	iface := d.detectAwgInterface(ctx)
	if iface == "" {
		iface = "awg0"
	}
	ip, err := d.vpnServerIP(ctx, iface)
	if err != nil {
		return "", err
	}
	script, err := relayScript(sha, ip, port, iface)
	if err != nil {
		return "", err
	}

	dir, err := d.rawRun("mktemp -d /tmp/wisp-upload.XXXXXXXXXX", 15*time.Second)
	if err != nil {
		return "", err
	}
	dir = strings.TrimSpace(dir)
	if !regexp.MustCompile(`^/tmp/wisp-upload\.[A-Za-z0-9]{10}$`).MatchString(dir) {
		return "", fmt.Errorf("invalid temporary directory")
	}
	defer d.rawRun("rmdir "+dir, 15*time.Second)
	script = "cd " + dir + " || exit 1\n" + script
	b64 := base64.StdEncoding.EncodeToString(gz)
	total := (len(b64) + relayChunk - 1) / relayChunk
	for i := 0; i < total; i++ {
		end := (i + 1) * relayChunk
		if end > len(b64) {
			end = len(b64)
		}

		cmd := fmt.Sprintf("cd %s && printf '%%s' '%s' | dd of=upload.b64 bs=%d seek=%d conv=notrunc status=none", dir, b64[i*relayChunk:end], relayChunk, i)
		if _, err := d.run(ctx, cmd, 60*time.Second); err != nil {
			return "", fmt.Errorf("upload failed: %w", err)
		}
		report("relay_step_upload", 10+70*(i+1)/total)
	}

	report("relay_step_install", 85)
	out, err := d.run(ctx, script, 3*time.Minute)
	if err != nil {
		return "", fmt.Errorf("install failed: %w\n%s", err, out)
	}
	if !strings.Contains(out, "RELAY_OK") {
		return "", fmt.Errorf("the mailbox service did not start:\n%s", out)
	}
	report("relay_step_done", 100)
	return net.JoinHostPort(ip, strconv.Itoa(port)), nil
}
