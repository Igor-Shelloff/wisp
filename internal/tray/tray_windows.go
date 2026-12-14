//go:build windows

package tray

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"
)

//go:embed tray.ico
var iconData []byte

const (
	wmUser          = 0x0400
	wmTray          = wmUser + 1
	wmUpdate        = wmUser + 2
	wmDestroy       = 0x0002
	wmClose         = 0x0010
	wmNull          = 0x0000
	wmLButtonUp     = 0x0202
	wmLButtonDblClk = 0x0203
	wmRButtonUp     = 0x0205

	nimAdd    = 0
	nimModify = 1
	nimDelete = 2

	nifMessage = 0x1
	nifIcon    = 0x2
	nifTip     = 0x4

	mfGrayed       = 0x1
	mfSeparator    = 0x800
	tpmRightButton = 0x2
	tpmReturnCmd   = 0x100

	imageIcon          = 1
	lrLoadFromFile     = 0x10
	smCxSmIcon         = 49
	idiApplication     = 32512
	wsOverlappedWindow = 0x00CF0000
	cwUseDefault       = 0x80000000

	idShow   = 1
	idStatus = 2
	idToggle = 3
	idQuit   = 4
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	pRegisterClassEx       = user32.NewProc("RegisterClassExW")
	pCreateWindowEx        = user32.NewProc("CreateWindowExW")
	pDefWindowProc         = user32.NewProc("DefWindowProcW")
	pGetMessage            = user32.NewProc("GetMessageW")
	pTranslateMessage      = user32.NewProc("TranslateMessage")
	pDispatchMessage       = user32.NewProc("DispatchMessageW")
	pPostMessage           = user32.NewProc("PostMessageW")
	pPostQuitMessage       = user32.NewProc("PostQuitMessage")
	pDestroyWindow         = user32.NewProc("DestroyWindow")
	pLoadImage             = user32.NewProc("LoadImageW")
	pLoadIcon              = user32.NewProc("LoadIconW")
	pCreatePopupMenu       = user32.NewProc("CreatePopupMenu")
	pAppendMenu            = user32.NewProc("AppendMenuW")
	pTrackPopupMenu        = user32.NewProc("TrackPopupMenu")
	pDestroyMenu           = user32.NewProc("DestroyMenu")
	pSetForegroundWindow   = user32.NewProc("SetForegroundWindow")
	pGetCursorPos          = user32.NewProc("GetCursorPos")
	pGetSystemMetrics      = user32.NewProc("GetSystemMetrics")
	pRegisterWindowMessage = user32.NewProc("RegisterWindowMessageW")
	pShellNotifyIcon       = shell32.NewProc("Shell_NotifyIconW")
	pGetModuleHandle       = kernel32.NewProc("GetModuleHandleW")
)

type wndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type point struct{ X, Y int32 }

type msg struct {
	HWnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
}

type notifyIconData struct {
	CbSize            uint32
	HWnd              uintptr
	UID               uint32
	UFlags            uint32
	UCallbackMessage  uint32
	HIcon             uintptr
	SzTip             [128]uint16
	DwState           uint32
	DwStateMask       uint32
	SzInfo            [256]uint16
	UTimeoutOrVersion uint32
	SzInfoTitle       [64]uint16
	DwInfoFlags       uint32
	GuidItem          [16]byte
	HBalloonIcon      uintptr
}

type Tray struct {
	cb             Callbacks
	mu             sync.Mutex
	st             State
	hwnd           uintptr
	hicon          uintptr
	unreadIcon     uintptr
	balloon        string
	taskbarCreated uint32
	done           chan struct{}
}

func Start(cb Callbacks, initial State) (*Tray, error) {
	t := &Tray{cb: cb, st: initial, done: make(chan struct{})}
	ready := make(chan error, 1)
	go t.run(ready)
	select {
	case err := <-ready:
		if err != nil {
			return nil, err
		}
		return t, nil
	case <-time.After(5 * time.Second):
		return nil, errors.New("tray did not start in time")
	}
}

func (t *Tray) SetState(s State) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.st = s
	hwnd := t.hwnd
	t.mu.Unlock()
	if hwnd != 0 {
		pPostMessage.Call(hwnd, wmUpdate, 0, 0)
	}
}

func (t *Tray) Stop() {
	if t == nil {
		return
	}
	t.mu.Lock()
	hwnd := t.hwnd
	t.mu.Unlock()
	if hwnd == 0 {
		return
	}
	pPostMessage.Call(hwnd, wmClose, 0, 0)
	select {
	case <-t.done:
	case <-time.After(2 * time.Second):
	}
}

func (t *Tray) run(ready chan<- error) {

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(t.done)

	inst, _, _ := pGetModuleHandle.Call(0)
	className, _ := syscall.UTF16PtrFromString("WispTrayWindow")
	wc := wndClassEx{
		WndProc:   syscall.NewCallback(t.wndProc),
		Instance:  inst,
		ClassName: className,
	}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if r, _, err := pRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		ready <- fmt.Errorf("RegisterClassEx: %v", err)
		return
	}

	title, _ := syscall.UTF16PtrFromString("Wisp")
	hwnd, _, err := pCreateWindowEx.Call(
		0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(title)),
		wsOverlappedWindow, cwUseDefault, cwUseDefault, cwUseDefault, cwUseDefault,
		0, 0, inst, 0)
	if hwnd == 0 {
		ready <- fmt.Errorf("CreateWindowEx: %v", err)
		return
	}

	tb, _ := syscall.UTF16PtrFromString("TaskbarCreated")
	r, _, _ := pRegisterWindowMessage.Call(uintptr(unsafe.Pointer(tb)))
	t.taskbarCreated = uint32(r)

	t.hicon = loadIcon()
	t.unreadIcon = loadUnreadIcon()
	if t.unreadIcon != 0 {
		defer user32.NewProc("DestroyIcon").Call(t.unreadIcon)
	}
	if err := t.notify(nimAdd, hwnd); err != nil {
		pDestroyWindow.Call(hwnd)
		ready <- err
		return
	}
	t.mu.Lock()
	t.hwnd = hwnd
	t.mu.Unlock()
	ready <- nil

	var m msg
	for {
		r, _, _ := pGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
	_ = t.notify(nimDelete, hwnd)
}

func (t *Tray) wndProc(hwnd, message, wParam, lParam uintptr) uintptr {
	switch uint32(message) {
	case wmTray:
		switch uint32(lParam) {
		case wmLButtonUp, wmLButtonDblClk:
			if t.cb.OnShow != nil {
				go t.cb.OnShow()
			}
		case wmUser + 5:
			t.mu.Lock()
			token := t.balloon
			t.mu.Unlock()
			if t.cb.OnNotification != nil {
				go t.cb.OnNotification(token)
			}
		case wmRButtonUp:
			t.showMenu(hwnd)
		}
		return 0
	case wmUpdate:
		_ = t.notify(nimModify, hwnd)
		return 0
	case wmClose:
		pDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		pPostQuitMessage.Call(0)
		return 0
	}
	if t.taskbarCreated != 0 && uint32(message) == t.taskbarCreated {
		_ = t.notify(nimAdd, hwnd)
		return 0
	}
	ret, _, _ := pDefWindowProc.Call(hwnd, message, wParam, lParam)
	return ret
}

func (t *Tray) showMenu(hwnd uintptr) {
	t.mu.Lock()
	st := t.st
	t.mu.Unlock()

	menu, _, _ := pCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer pDestroyMenu.Call(menu)

	add := func(id uintptr, flags uintptr, text string) {
		p, _ := syscall.UTF16PtrFromString(text)
		pAppendMenu.Call(menu, flags, id, uintptr(unsafe.Pointer(p)))
	}
	add(idShow, 0, orDefault(st.ShowLabel, "Show Wisp"))
	if st.StatusLine != "" {
		add(idStatus, mfGrayed, st.StatusLine)
	}
	pAppendMenu.Call(menu, mfSeparator, 0, 0)
	toggleFlags := uintptr(0)
	if !st.ToggleEnabled {
		toggleFlags = mfGrayed
	}
	add(idToggle, toggleFlags, orDefault(st.ToggleLabel, "Connect"))
	add(idQuit, 0, orDefault(st.QuitLabel, "Quit"))

	var pt point
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))

	pSetForegroundWindow.Call(hwnd)
	cmd, _, _ := pTrackPopupMenu.Call(menu, tpmReturnCmd|tpmRightButton, uintptr(pt.X), uintptr(pt.Y), 0, hwnd, 0)
	pPostMessage.Call(hwnd, wmNull, 0, 0)

	switch cmd {
	case idShow:
		if t.cb.OnShow != nil {
			go t.cb.OnShow()
		}
	case idToggle:
		if t.cb.OnToggle != nil {
			go t.cb.OnToggle()
		}
	case idQuit:
		if t.cb.OnQuit != nil {
			go t.cb.OnQuit()
		}
	}
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func copyUTF16(dst []uint16, s string) {
	u := utf16.Encode([]rune(s))
	n := copy(dst[:len(dst)-1], u)
	dst[n] = 0
}

func (t *Tray) notify(action uintptr, hwnd uintptr) error {
	var nid notifyIconData
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.HWnd = hwnd
	nid.UID = 1
	nid.UFlags = nifMessage | nifIcon | nifTip
	nid.UCallbackMessage = wmTray
	nid.HIcon = t.hicon
	t.mu.Lock()
	tip := t.st.Tooltip
	if t.st.Unread && t.unreadIcon != 0 {
		nid.HIcon = t.unreadIcon
	}
	t.mu.Unlock()
	copyUTF16(nid.SzTip[:], tip)
	r, _, err := pShellNotifyIcon.Call(action, uintptr(unsafe.Pointer(&nid)))
	if r == 0 && action != nimDelete {
		return fmt.Errorf("Shell_NotifyIcon: %v", err)
	}
	return nil
}

func (t *Tray) Notify(token, body string) error {
	t.mu.Lock()
	hwnd := t.hwnd
	t.balloon = token
	t.mu.Unlock()
	var nid notifyIconData
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.HWnd = hwnd
	nid.UID = 1
	nid.UFlags = 0x10
	nid.DwInfoFlags = 0x81
	copyUTF16(nid.SzInfoTitle[:], "Wisp")
	copyUTF16(nid.SzInfo[:], body)
	if r, _, err := pShellNotifyIcon.Call(nimModify, uintptr(unsafe.Pointer(&nid))); r == 0 {
		return fmt.Errorf("tray notification: %v", err)
	}
	return nil
}

func unreadPNG() []byte {
	if len(iconData) < 6 {
		return nil
	}
	for i := 0; i < int(binary.LittleEndian.Uint16(iconData[4:])); i++ {
		start := 6 + i*16
		if start+16 > len(iconData) {
			break
		}
		entry := iconData[start : start+16]
		if entry[0] != 0 {
			continue
		}
		offset := int(binary.LittleEndian.Uint32(entry[12:]))
		if offset < 0 || offset >= len(iconData) {
			break
		}
		base, err := png.Decode(bytes.NewReader(iconData[offset:]))
		if err != nil {
			break
		}
		dst := image.NewRGBA(base.Bounds())
		draw.Draw(dst, dst.Bounds(), base, image.Point{}, draw.Src)
		for y := 0; y < 124; y++ {
			for x := 132; x < 256; x++ {
				d := (x-194)*(x-194) + (y-62)*(y-62)
				if d < 61*61 {
					dst.SetRGBA(x, y, color.RGBA{16, 24, 42, 255})
				}
				if d < 48*48 {
					dst.SetRGBA(x, y, color.RGBA{255, 86, 120, 255})
				}
			}
		}
		var out bytes.Buffer
		if png.Encode(&out, dst) == nil {
			return out.Bytes()
		}
	}
	return nil
}

func loadUnreadIcon() uintptr {
	data := unreadPNG()
	if len(data) == 0 {
		return 0
	}
	size, _, _ := pGetSystemMetrics.Call(smCxSmIcon)
	h, _, _ := user32.NewProc("CreateIconFromResourceEx").Call(uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), 1, 0x30000, size, size, 0)
	runtime.KeepAlive(data)
	return h
}

func loadIcon() uintptr {
	if f, err := os.CreateTemp("", "wisp-tray-*.ico"); err == nil {
		name := f.Name()
		_, werr := f.Write(iconData)
		f.Close()
		defer os.Remove(name)
		if werr == nil {
			path, _ := syscall.UTF16PtrFromString(name)
			size, _, _ := pGetSystemMetrics.Call(smCxSmIcon)
			if h, _, _ := pLoadImage.Call(0, uintptr(unsafe.Pointer(path)), imageIcon, size, size, lrLoadFromFile); h != 0 {
				return h
			}
		}
	}
	h, _, _ := pLoadIcon.Call(0, idiApplication)
	return h
}
