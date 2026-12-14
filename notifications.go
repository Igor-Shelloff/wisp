package main

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

type alert struct {
	peer, message string
	generation    uint64
	test          chan error
}
type notificationCenter struct {
	queue      chan alert
	stop, done chan struct{}
	mu         sync.Mutex
	generation uint64

	targets map[string]string
	order   []string
}

func (n *notificationCenter) reset() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.generation++
	n.order = nil
	n.targets = nil
}

func (n *notificationCenter) remember(peer string, generation uint64) string {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.generation != generation {
		return ""
	}
	if n.targets == nil {
		n.targets = make(map[string]string)
	}
	token := newUUID()
	n.targets[token] = peer
	n.order = append(n.order, token)
	if len(n.order) > 128 {
		delete(n.targets, n.order[0])
		n.order = n.order[1:]
	}
	return token
}

func (a *App) openNotification(token string) {
	if a.quitting.Load() {
		return
	}
	n := &a.alerts
	n.mu.Lock()
	peer := n.targets[token]
	delete(n.targets, token)
	n.mu.Unlock()
	if peer != "" {
		runtime.EventsEmit(a.ctx, "notification:open", peer)
	}
	a.showWindow()
}

func (a *App) startNotifications() {
	n := &a.alerts
	n.queue = make(chan alert, 256)
	n.stop = make(chan struct{})
	n.done = make(chan struct{})
	go a.runNotifications()
}
func (a *App) stopNotifications() {
	if a.alerts.stop == nil {
		return
	}
	close(a.alerts.stop)
	<-a.alerts.done
}
func (a *App) queueAlert(peer, id string) {
	n := &a.alerts
	n.mu.Lock()
	generation := n.generation
	n.mu.Unlock()
	select {
	case n.queue <- alert{peer: peer, message: id, generation: generation}:
	default:
		a.log("Notification queue full")
	}
}
func (a *App) notifyPrivate(peer string) { a.queueAlert(peer, "") }

func (a *App) TestNotification() error {
	req := alert{test: make(chan error, 1)}
	select {
	case a.alerts.queue <- req:
	default:
		return errors.New("notification service unavailable")
	}
	select {
	case err := <-req.test:
		return err
	case <-time.After(8 * time.Second):
		return errors.New("notification timeout")
	}
}

func (a *App) alertBody(list []alert, settings AppSettings) string {
	req := list[0]
	if settings.DisableNotifications {
		return ""
	}
	a.mu.Lock()
	active := a.activeChat == req.peer
	st, name := a.store, a.myName
	a.mu.Unlock()
	if active && !a.windowHidden() {
		return ""
	}
	prefs, err := st.Preferences(req.peer)
	if err != nil || prefs.Notifications == "mute" {
		return ""
	}
	seen := make(map[string]bool)
	count := 0
	preview := ""
	for _, item := range list {
		if seen[item.message] || item.peer != req.peer || item.generation != req.generation {
			continue
		}
		seen[item.message] = true
		if item.message == "" {
			if prefs.Notifications == "" {
				count++
			}
			continue
		}
		m, ok := st.GetMessage(item.message)
		if !ok || m.Read || m.PeerID != req.peer || m.FromMe || prefs.Notifications == "mentions" && !mentioned(m.Text, name) {
			continue
		}
		count++
		if settings.NotificationPreview {
			preview = m.Text
			if m.IsFile {
				preview = m.FileName
			}
		}
	}
	if count == 0 {
		return ""
	}
	body := a.notificationText(count, preview)
	if req.message == "" && count == 1 {
		body = a.tr("chat")
	}
	return body
}

func (a *App) runNotifications() {
	n := &a.alerts
	defer close(n.done)
	release, initErr := prepareNotificationThread()
	defer release()
	if initErr == nil {
		initErr = runtime.InitializeNotifications(a.ctx)
	}
	if initErr == nil {
		defer runtime.CleanupNotifications(a.ctx)
		runtime.OnNotificationResponse(a.ctx, func(result runtime.NotificationResult) {
			if result.Error == nil {
				a.openNotification(result.Response.ID)
			}
		})
	}
	batches := map[string][]alert{}
	var flush <-chan time.Time
	send := func(list []alert) error {
		if a.quitting.Load() {
			return nil
		}
		req := list[0]
		settings := a.GetAppSettings()
		body := a.tr("test")
		if req.test == nil {
			body = a.alertBody(list, settings)
			if body == "" {
				return nil
			}
		} else {
			n.mu.Lock()
			req.generation = n.generation
			n.mu.Unlock()
		}
		token := n.remember(req.peer, req.generation)
		if token == "" {
			return nil
		}
		err := initErr
		if err == nil {
			if req.test != nil {
				authorized, authErr := runtime.RequestNotificationAuthorization(a.ctx)
				if authErr != nil {
					return authErr
				}
				if !authorized {
					return errors.New("notifications disabled by system")
				}
			}
			err = runtime.SendNotification(a.ctx, runtime.NotificationOptions{ID: token, Title: "Wisp", Body: body})
		}
		if err != nil && a.tray != nil {
			a.log("Desktop notification failed, using tray: " + err.Error())
			err = a.tray.Notify(token, body)
		}
		return err
	}
	deliver := func(list []alert) {
		if err := send(list); err != nil {
			a.log("Notification failed: " + err.Error())
			runtime.EventsEmit(a.ctx, "notification:error")
		}
	}
	for {
		select {
		case <-n.stop:
			return
		case req := <-n.queue:
			if req.test != nil {
				req.test <- send([]alert{req})
				continue
			}
			settings := a.GetAppSettings()
			if settings.DisableNotifications {
				continue
			}
			if settings.SeparateNotifications {
				deliver([]alert{req})
				continue
			}
			batches[req.peer] = append(batches[req.peer], req)
			if flush == nil {
				flush = time.After(900 * time.Millisecond)
			}
		case <-flush:
			for _, list := range batches {
				deliver(list)
			}
			clear(batches)
			flush = nil
		}
	}
}

func (a *App) notificationText(count int, preview string) string {
	if count == 1 {
		text := strings.Join(strings.FieldsFunc(preview, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) || unicode.Is(unicode.Cf, r) }), " ")
		if text != "" {
			if r := []rune(text); len(r) > 100 {
				return string(r[:100]) + "…"
			}
			return text
		}
		return a.tr("one")
	}
	ru := "новых сообщений"
	if count%100 < 11 || count%100 > 14 {
		switch count % 10 {
		case 1:
			ru = "новое сообщение"
		case 2, 3, 4:
			ru = "новых сообщения"
		}
	}
	return fmt.Sprintf("%d %s", count, a.dt(ru, a.tr("many")))
}
