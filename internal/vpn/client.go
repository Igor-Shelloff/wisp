package vpn

import (
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/netip"

	"strings"

	"github.com/amnezia-vpn/amneziawg-go/v3/conn"
	"github.com/amnezia-vpn/amneziawg-go/v3/device"
	"github.com/amnezia-vpn/amneziawg-go/v3/tun/netstack"

	"wisp/internal/wgconfig"
)

type Client struct {
	Network *netstack.Net
	Cfg     *wgconfig.ClientConfig

	dev *device.Device
}

func (c *Client) Start() error {
	privHex, err := b64ToHex(c.Cfg.PrivateKey)
	if err != nil {
		return fmt.Errorf("private key: %w", err)
	}
	pubHex, err := b64ToHex(c.Cfg.ServerPublicKey)
	if err != nil {
		return fmt.Errorf("server public key: %w", err)
	}

	mtu := c.Cfg.MTU
	if mtu == 0 {
		mtu = 1280
	}

	addr, err := netip.ParseAddr(c.Cfg.ClientIP())
	if err != nil || !addr.Is4() {
		return fmt.Errorf("invalid tunnel IPv4 address")
	}
	tunDev, network, err := netstack.CreateNetTUN([]netip.Addr{addr}, nil, mtu)
	if err != nil {
		return fmt.Errorf("create application tunnel: %w", err)
	}
	c.Network = network

	logger := device.NewLogger(device.LogLevelError, "[awg] ")
	dev := device.NewDevice(tunDev, conn.NewDefaultBind(), logger)
	c.dev = dev

	uapi := c.Cfg.UAPI(privHex, pubHex)
	if err := dev.IpcSet(uapi); err != nil {
		dev.Close()
		return fmt.Errorf("IpcSet: %w", err)
	}
	if err := dev.Up(); err != nil {
		dev.Close()
		return fmt.Errorf("device up: %w", err)
	}

	return nil
}

func (c *Client) Stop() error {
	if c.dev != nil {
		c.dev.Close()
	}
	return nil
}

func b64ToHex(s string) (string, error) {
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
