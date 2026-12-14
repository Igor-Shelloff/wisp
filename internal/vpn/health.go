package vpn

import (
	"strconv"
	"strings"
	"time"
)

type Health string

const (
	HealthConnecting Health = "connecting"
	HealthOK         Health = "ok"
	HealthLost       Health = "lost"
)

const (
	HandshakeGrace = 40 * time.Second

	StaleAfter = 3 * time.Minute
)

func EvaluateHealth(now, connectedAt, lastHandshake time.Time, hasHandshake bool) (Health, time.Duration) {
	if !hasHandshake {
		age := now.Sub(connectedAt)
		if age < HandshakeGrace {
			return HealthConnecting, age
		}
		return HealthLost, age
	}
	age := now.Sub(lastHandshake)
	if age < 0 {
		age = 0
	}
	if age < StaleAfter {
		return HealthOK, age
	}
	return HealthLost, age
}

type Stats struct {
	Handshake    time.Time
	HasHandshake bool
	RxBytes      uint64
	HasRx        bool
	TxBytes      uint64
}

func ParseStats(ipc string) Stats {
	var st Stats
	var bestHandshake int64
	for _, line := range strings.Split(ipc, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "last_handshake_time_sec="):
			if v, err := strconv.ParseInt(strings.TrimPrefix(line, "last_handshake_time_sec="), 10, 64); err == nil && v > bestHandshake {
				bestHandshake = v
			}
		case strings.HasPrefix(line, "tx_bytes="):
			if v, err := strconv.ParseUint(strings.TrimPrefix(line, "tx_bytes="), 10, 64); err == nil {
				st.TxBytes += v
			}
		case strings.HasPrefix(line, "rx_bytes="):
			if v, err := strconv.ParseUint(strings.TrimPrefix(line, "rx_bytes="), 10, 64); err == nil {
				st.RxBytes += v
				st.HasRx = true
			}
		}
	}
	if bestHandshake > 0 {
		st.Handshake = time.Unix(bestHandshake, 0)
		st.HasHandshake = true
	}
	return st
}

func parseLastHandshake(ipc string) (time.Time, bool) {
	st := ParseStats(ipc)
	return st.Handshake, st.HasHandshake
}

func (c *Client) Stats() (Stats, bool) {
	if c == nil || c.dev == nil {
		return Stats{}, false
	}
	out, err := c.dev.IpcGet()
	if err != nil {
		return Stats{}, false
	}
	return ParseStats(out), true
}

func (c *Client) LastHandshake() (time.Time, bool) {
	st, ok := c.Stats()
	if !ok {
		return time.Time{}, false
	}
	return st.Handshake, st.HasHandshake
}
