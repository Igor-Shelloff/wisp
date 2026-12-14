package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"wisp/internal/autostart"
	"wisp/internal/tray"
	"wisp/internal/vpn"
)

const (
	reconnectAfterLost = 90 * time.Second
	firstRetryDelay    = 15 * time.Second
	maxRetryDelay      = 5 * time.Minute
)

var trayTexts = map[string]map[string]string{
	"ru": {
		"chat": "Новый диалог", "test": "Уведомления Wisp работают", "one": "Новое сообщение", "many": "новых сообщений",
		"show": "Показать Wisp", "connect": "Подключиться", "disconnect": "Отключиться", "quit": "Выход",
		"off": "Не подключено", "ok": "Подключено", "connecting": "Подключаюсь…",
		"lost": "Связь потеряна, пробую снова", "reconnecting": "Подключаюсь снова…",
		"online": "в сети: %d", "unread": "новых: %d",
	},
	"en": {
		"chat": "New conversation", "test": "Wisp notifications are working", "one": "New message", "many": "new messages",
		"show": "Show Wisp", "connect": "Connect", "disconnect": "Disconnect", "quit": "Quit",
		"off": "Not connected", "ok": "Connected", "connecting": "Connecting…",
		"lost": "Connection lost, retrying", "reconnecting": "Reconnecting…",
		"online": "online: %d", "unread": "new: %d",
	},
	"de": {
		"chat": "Neuer Chat", "test": "Wisp-Benachrichtigungen funktionieren", "one": "Neue Nachricht", "many": "neue Nachrichten",
		"show": "Wisp anzeigen", "connect": "Verbinden", "disconnect": "Trennen", "quit": "Beenden",
		"off": "Nicht verbunden", "ok": "Verbunden", "connecting": "Verbindungsaufbau…",
		"lost": "Verbindung verloren, neuer Versuch", "reconnecting": "Erneuter Verbindungsaufbau…",
		"online": "online: %d", "unread": "neu: %d",
	},
	"es": {
		"chat": "Nueva conversación", "test": "Las notificaciones de Wisp funcionan", "one": "Nuevo mensaje", "many": "mensajes nuevos",
		"show": "Mostrar Wisp", "connect": "Conectar", "disconnect": "Desconectar", "quit": "Salir",
		"off": "Sin conexión", "ok": "Conectado", "connecting": "Conectando…",
		"lost": "Conexión perdida, reintentando", "reconnecting": "Reconectando…",
		"online": "en línea: %d", "unread": "nuevos: %d",
	},
	"fr": {
		"chat": "Nouvelle discussion", "test": "Les notifications Wisp fonctionnent", "one": "Nouveau message", "many": "nouveaux messages",
		"show": "Afficher Wisp", "connect": "Connexion", "disconnect": "Déconnexion", "quit": "Quitter",
		"off": "Hors ligne", "ok": "Connecté", "connecting": "Connexion…",
		"lost": "Connexion perdue, nouvel essai", "reconnecting": "Reconnexion…",
		"online": "en ligne : %d", "unread": "nouveaux : %d",
	},
	"pt-BR": {
		"chat": "Nova conversa", "test": "As notificações do Wisp funcionam", "one": "Nova mensagem", "many": "novas mensagens",
		"show": "Mostrar Wisp", "connect": "Conectar", "disconnect": "Desconectar", "quit": "Sair",
		"off": "Desconectado", "ok": "Conectado", "connecting": "Conectando…",
		"lost": "Conexão perdida, tentando novamente", "reconnecting": "Reconectando…",
		"online": "online: %d", "unread": "novas: %d",
	},
}

func (a *App) tr(key string) string {
	a.mu.Lock()
	lang := a.lang
	a.mu.Unlock()
	if m, ok := trayTexts[lang]; ok {
		if s, ok := m[key]; ok {
			return s
		}
	}
	return trayTexts["ru"][key]
}

func (a *App) SetLanguage(lang string) {
	if _, ok := trayTexts[lang]; !ok {
		lang = "ru"
	}
	a.mu.Lock()
	a.lang = lang
	a.mu.Unlock()
	a.refreshTray()
}

func (a *App) trayState() tray.State {
	a.mu.Lock()
	connected, want, health := a.connected, a.wantConnected, a.health
	online := len(a.peersByID)
	configured := a.clientConf != nil
	st := a.store
	a.mu.Unlock()

	unread := 0
	if st != nil {
		for _, c := range st.Conversations() {
			unread += c.Unread
		}
	}

	status := a.tr("off")
	switch {
	case connected && health == string(vpn.HealthLost):
		status = a.tr("lost")
	case connected && health == string(vpn.HealthConnecting):
		status = a.tr("connecting")
	case connected:
		status = a.tr("ok")
	case want:
		status = a.tr("reconnecting")
	}

	tooltip := "Wisp: " + status
	if connected && health != string(vpn.HealthLost) {
		tooltip += " · " + fmt.Sprintf(a.tr("online"), online)
	}
	if unread > 0 {
		tooltip += " · " + fmt.Sprintf(a.tr("unread"), unread)
	}

	toggle := a.tr("connect")
	if connected || want {
		toggle = a.tr("disconnect")
	}
	return tray.State{
		Tooltip:       tooltip,
		Unread:        unread > 0,
		ShowLabel:     a.tr("show"),
		StatusLine:    status,
		ToggleLabel:   toggle,
		ToggleEnabled: configured,
		QuitLabel:     a.tr("quit"),
	}
}

func (a *App) startTray() {
	t, err := tray.Start(tray.Callbacks{
		OnShow:         a.showWindow,
		OnNotification: a.openNotification,
		OnToggle:       a.trayToggleConnection,
		OnQuit:         a.quitFromTray,
	}, a.trayState())
	if err != nil {
		log.Printf("tray unavailable: %v", err)
		return
	}
	a.tray = t
	a.trayOK.Store(true)
}

func (a *App) refreshTray() {
	if a.tray != nil {
		a.tray.SetState(a.trayState())
	}
}

func (a *App) trayToggleConnection() {
	a.mu.Lock()
	connected, want := a.connected, a.wantConnected
	a.mu.Unlock()
	if connected || want {
		_ = a.Disconnect()
	} else if err := a.Connect(); err != nil {
		a.log("connect failed: " + err.Error())
		if a.ctx != nil {
			runtime.EventsEmit(a.ctx, "vpn:error", err.Error())
		}
		a.showWindow()
	}
	a.refreshTray()
}

func (a *App) showWindow() {
	if a.ctx == nil {
		return
	}
	runtime.WindowShow(a.ctx)
	runtime.WindowUnminimise(a.ctx)

	runtime.WindowSetAlwaysOnTop(a.ctx, true)
	runtime.WindowSetAlwaysOnTop(a.ctx, false)
	a.hidden.Store(false)
	runtime.EventsEmit(a.ctx, "window:visible", true)
}

func (a *App) windowHidden() bool {
	return a.hidden.Load() || a.unfocused.Load() || (a.ctx != nil && runtime.WindowIsMinimised(a.ctx))
}

func (a *App) SetWindowFocused(focused bool) { a.unfocused.Store(!focused) }

func (a *App) beforeClose(ctx context.Context) (prevent bool) {
	if a.quitting.Load() || !a.trayOK.Load() || !a.GetAppSettings().CloseToTray {
		return false
	}
	a.hidden.Store(true)
	runtime.WindowHide(ctx)
	runtime.EventsEmit(ctx, "window:visible", false)
	return true
}

func (a *App) domReady(ctx context.Context) {
	if a.startHidden && !a.trayOK.Load() {
		a.showWindow()
	}
}

func (a *App) quitFromTray() {
	a.quitting.Store(true)
	if a.ctx != nil {
		runtime.Quit(a.ctx)
		return
	}
	os.Exit(0)
}

func (a *App) GetAutoStart() bool { return autostart.Enabled() }

func (a *App) SetAutoStart(enabled bool) error {
	if !enabled {
		return autostart.Disable()
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return autostart.Enable(exe)
}

func (a *App) monitorLoop(stop <-chan struct{}) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			a.checkHealth()
		}
	}
}

func (a *App) checkHealth() {
	a.mu.Lock()
	connected, want := a.connected, a.wantConnected
	vc := a.vpnClient
	connectedAt := a.connectedAt
	a.mu.Unlock()

	if !connected {
		a.setHealth("off", 0)
		if want {
			a.maybeReconnect(false)
		}
		return
	}

	now := time.Now()
	var last time.Time
	has := false
	if vc != nil {
		if st, ok := vc.Stats(); ok {
			if st.HasHandshake {
				last, has = st.Handshake, true
			}
			if st.HasRx {
				a.mu.Lock()
				if a.rxSeen && st.RxBytes != a.lastRx {
					a.lastRxChange = now
				}
				a.lastRx, a.rxSeen = st.RxBytes, true
				rxAt := a.lastRxChange
				a.mu.Unlock()
				if !rxAt.IsZero() && (!has || rxAt.After(last)) {
					last, has = rxAt, true
				}
			}
			if !st.HasHandshake && !st.HasRx {
				last, has = now, true
			}
		}
	}
	state, age := vpn.EvaluateHealth(now, connectedAt, last, has)
	a.setHealth(string(state), age)

	a.mu.Lock()
	if state == vpn.HealthLost {
		if a.lostSince.IsZero() {
			a.lostSince = time.Now()
		}
	} else {
		a.lostSince = time.Time{}
		a.retryDelay = 0
	}
	lostFor := time.Duration(0)
	if !a.lostSince.IsZero() {
		lostFor = time.Since(a.lostSince)
	}
	a.mu.Unlock()

	if state == vpn.HealthLost && lostFor > reconnectAfterLost {
		a.maybeReconnect(true)
	}
}

func (a *App) setHealth(state string, age time.Duration) {
	a.mu.Lock()
	changed := a.health != state
	a.health = state
	a.mu.Unlock()
	if changed {
		switch state {
		case string(vpn.HealthOK):
			a.log("Connection to the server is established")
		case string(vpn.HealthLost):
			a.log(fmt.Sprintf("Lost connection to the server (no fresh handshake for %d s)", int(age.Seconds())))
		}
		if a.ctx != nil {
			runtime.EventsEmit(a.ctx, "vpn:health", state)
		}
		a.refreshTray()
	}
}

func (a *App) maybeReconnect(force bool) {
	a.mu.Lock()
	if time.Now().Before(a.nextRetry) || !a.wantConnected {
		a.mu.Unlock()
		return
	}
	delay := a.retryDelay * 2
	if delay < firstRetryDelay {
		delay = firstRetryDelay
	}
	if delay > maxRetryDelay {
		delay = maxRetryDelay
	}
	a.retryDelay = delay
	a.nextRetry = time.Now().Add(delay)
	a.mu.Unlock()

	if !a.reconnecting.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer a.reconnecting.Store(false)
		a.log("Connection lost: reconnecting")
		a.refreshTray()
		if err := a.connect(force, true); err != nil {
			a.log("Reconnect failed: " + strings.TrimSpace(err.Error()))
		}
	}()
}

func (a *App) watchHandshake(c *vpn.Client, endpoint string, stop <-chan struct{}) {
	start := time.Now()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			if _, ok := c.LastHandshake(); ok {
				a.log(fmt.Sprintf("Handshake with the server OK after %.1f s", time.Since(start).Seconds()))
				return
			}
			if time.Since(start) > 20*time.Second {
				a.log("No handshake with the server after 20 s: packets do not reach " + endpoint +
					". Check that the AmneziaWG UDP port is open at your hosting provider and the server is running")
				return
			}
		}
	}
}
