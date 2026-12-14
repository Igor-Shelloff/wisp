package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"wisp/internal/ssh"

	"wisp/internal/vpn"
)

type DiagItem struct {
	Key    string `json:"key"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

type Diagnostics struct {
	Items []DiagItem `json:"items"`
}

func (a *App) dt(ru, en string) string {
	a.mu.Lock()
	lang := a.lang
	a.mu.Unlock()
	if lang != "ru" && lang != "" {
		return en
	}
	return ru
}

func ageText(d time.Duration, a *App) string {
	if d < time.Minute {
		return fmt.Sprintf(a.dt("%d с назад", "%d s ago"), int(d.Seconds()))
	}
	return fmt.Sprintf(a.dt("%d мин назад", "%d min ago"), int(d.Minutes()))
}

func humanBytes(n uint64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

func (a *App) Diagnose() Diagnostics {
	a.mu.Lock()
	connected := a.connected
	ip := a.myIP
	vc := a.vpnClient
	disc := a.discovery
	cfg := a.clientConf
	connectedAt := a.connectedAt
	a.mu.Unlock()

	var items []DiagItem
	add := func(key string, ok bool, detail string) {
		items = append(items, DiagItem{Key: key, OK: ok, Detail: detail})
	}

	if cfg == nil {
		add("diag_app", false, a.dt("сервер не настроен", "server is not configured"))
		return Diagnostics{Items: items}
	}
	if connected {
		add("diag_app", true, fmt.Sprintf(a.dt("версия %s, адрес в сети %s, подключён %s", "version %s, address %s, connected %s"),
			appVersion, ip, ageText(time.Since(connectedAt), a)))
	} else {
		add("diag_app", false, fmt.Sprintf(a.dt("версия %s, не подключён", "version %s, not connected"), appVersion))
		return Diagnostics{Items: items}
	}

	if vc != nil {
		if st, ok := vc.Stats(); ok {
			if st.HasHandshake {
				age := time.Since(st.Handshake)
				add("diag_handshake", age < vpn.StaleAfter, fmt.Sprintf(a.dt("последнее рукопожатие с сервером %s", "last handshake with the server %s"), ageText(age, a)))
			} else {
				add("diag_handshake", false, fmt.Sprintf(a.dt("рукопожатия с сервером не было (%s после подключения). До сервера не доходят пакеты: проверьте, что порт AmneziaWG (UDP) открыт у хостинга", "no handshake with the server (%s since connecting). Packets do not reach the server: check that the AmneziaWG UDP port is open at your hosting provider"), ageText(time.Since(connectedAt), a)))
			}
			add("diag_traffic", st.HasRx && st.RxBytes > 0, fmt.Sprintf(a.dt("принято %s, отправлено %s", "received %s, sent %s"), humanBytes(st.RxBytes), humanBytes(st.TxBytes)))
		} else {
			add("diag_handshake", false, a.dt("туннель не отвечает на запрос состояния", "the tunnel does not answer a status request"))
		}
	}

	if cfg.RelayAddr == "" {
		add("diag_relay", true, a.dt("почтовый ящик не установлен (не проверяется)", "the mailbox is not installed (not checked)"))
	} else {
		start := time.Now()
		r := a.CheckRelay()
		if r.OK {
			add("diag_relay", true, fmt.Sprintf(a.dt("%s отвечает за %d мс", "%s answers in %d ms"), cfg.RelayAddr, time.Since(start).Milliseconds()))
		} else {
			add("diag_relay", false, fmt.Sprintf("%s: %s", cfg.RelayAddr, r.Error))
		}
	}

	if disc == nil {
		add("diag_discovery", false, a.dt("поиск участников не запущен", "peer discovery is not running"))
	} else {
		st := disc.Stats()
		heard := a.dt("пока никого не слышали", "nobody heard yet")
		if !st.LastHeard.IsZero() {
			heard = fmt.Sprintf(a.dt("последнее объявление %s", "last announcement %s"), ageText(time.Since(st.LastHeard), a))
		}
		add("diag_discovery", true, fmt.Sprintf(a.dt("отправлено %d, принято %d, ошибок чтения %d; %s", "sent %d, received %d, read errors %d; %s"),
			st.Sent, st.Received, st.ReadErrors, heard))
		add("diag_peers", st.Peers > 0, fmt.Sprintf(a.dt("участников в сети: %d", "peers online: %d"), st.Peers))
	}

	return Diagnostics{Items: items}
}

func (a *App) RepairServer(host, port, user, password string) (string, error) {
	if err := a.dataProblem(); err != nil {
		return "", err
	}
	host = strings.TrimSpace(host)
	if host == "" || password == "" {
		return "", fmt.Errorf("host and password required")
	}
	d, err := ssh.NewDeployer(host, port, user, password, a.promptHostKey, a.log)
	if err != nil {
		return "", err
	}
	defer d.Close()
	return d.RepairNetwork(context.Background(), ssh.DefaultRelayPort)
}
