//go:build windows

package tray

import (
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func TestStructSizesMatchWindows(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("проверка рассчитана на 64-разрядную систему")
	}
	if got := unsafe.Sizeof(wndClassEx{}); got != 80 {
		t.Errorf("wndClassEx = %d байт, ожидали 80", got)
	}
	if got := unsafe.Sizeof(msg{}); got != 48 {
		t.Errorf("msg = %d байт, ожидали 48", got)
	}
	if got := unsafe.Sizeof(notifyIconData{}); got != 976 {
		t.Errorf("notifyIconData = %d байт, ожидали 976", got)
	}
}

func TestCopyUTF16TruncatesAndTerminates(t *testing.T) {
	buf := make([]uint16, 8)
	copyUTF16(buf, strings.Repeat("я", 50))
	if buf[7] != 0 {
		t.Fatal("в конце буфера должен быть завершающий ноль")
	}
	if got := syscall.UTF16ToString(buf); got != strings.Repeat("я", 7) {
		t.Fatalf("получили %q", got)
	}
}

func TestEmbeddedIconIsValidICO(t *testing.T) {
	if len(iconData) < 6 || iconData[0] != 0 || iconData[1] != 0 || iconData[2] != 1 || iconData[3] != 0 {
		t.Fatal("tray.ico должен быть корректным файлом значка (ICO)")
	}
}
func TestUnreadBadge(t *testing.T) {
	if len(unreadPNG()) == 0 {
		t.Fatal("could not render unread badge")
	}
}

func TestNativeTrayNotification(t *testing.T) {
	if os.Getenv("WISP_TRAY_SMOKE") != "1" {
		t.Skip("requires an interactive Windows desktop")
	}
	clicked := make(chan string, 2)
	tr, err := Start(Callbacks{OnNotification: func(token string) { clicked <- token }}, State{Tooltip: "Wisp · Проверка уведомлений"})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Stop()
	if tr.unreadIcon == 0 {
		t.Fatal("Windows did not load the badge icon")
	}
	tr.SetState(State{Tooltip: "Wisp · Проверка уведомлений", Unread: true})
	if err := tr.Notify("test-token", "Wisp · Проверка уведомлений в трее"); err != nil {
		t.Fatal(err)
	}

	tr.mu.Lock()
	hwnd := tr.hwnd
	tr.mu.Unlock()
	pPostMessage.Call(hwnd, wmTray, 1, wmUser+5)
	select {
	case token := <-clicked:
		if token != "test-token" {
			t.Fatal("wrong activation token")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("missing tray activation")
	}
}
