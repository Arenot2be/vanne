// Copyright (C) 2026 Les auteurs de Vanne
// SPDX-License-Identifier: GPL-3.0-only

package win

import (
	"bytes"
	"image"
	"image/png"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shell32  = windows.NewLazySystemDLL("shell32.dll")
	user32   = windows.NewLazySystemDLL("user32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	pExtractIconEx = shell32.NewProc("ExtractIconExW")
	pNotifyIcon    = shell32.NewProc("Shell_NotifyIconW")
	pGetIconInfo   = user32.NewProc("GetIconInfo")
	pDestroyIcon   = user32.NewProc("DestroyIcon")
	pGetDC         = user32.NewProc("GetDC")
	pReleaseDC     = user32.NewProc("ReleaseDC")
	pGetDIBits     = gdi32.NewProc("GetDIBits")
	pDeleteObject  = gdi32.NewProc("DeleteObject")
	pRegisterClass = user32.NewProc("RegisterClassExW")
	pCreateWindow  = user32.NewProc("CreateWindowExW")
	pDefWindowProc = user32.NewProc("DefWindowProcW")
	pGetMessage    = user32.NewProc("GetMessageW")
	pTranslate     = user32.NewProc("TranslateMessage")
	pDispatch      = user32.NewProc("DispatchMessageW")
	pPostMessage   = user32.NewProc("PostMessageW")
	pPostQuit      = user32.NewProc("PostQuitMessage")
	pLoadImage     = user32.NewProc("LoadImageW")
	pCreateMenu    = user32.NewProc("CreatePopupMenu")
	pAppendMenu    = user32.NewProc("AppendMenuW")
	pCheckRadio    = user32.NewProc("CheckMenuRadioItem")
	pTrackMenu     = user32.NewProc("TrackPopupMenu")
	pDestroyMenu   = user32.NewProc("DestroyMenu")
	pCursorPos     = user32.NewProc("GetCursorPos")
	pForeground    = user32.NewProc("SetForegroundWindow")
	pRegisterMsg   = user32.NewProc("RegisterWindowMessageW")
	pModule        = kernel32.NewProc("GetModuleHandleW")
)

func utf(s string) uintptr {
	p, _ := windows.UTF16PtrFromString(s)
	return uintptr(unsafe.Pointer(p))
}

// Icon renvoie l'icône 32×32 d'un exécutable en PNG, ou nil.
func Icon(path string) []byte {
	var hi windows.Handle
	pp, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil
	}
	if n, _, _ := pExtractIconEx.Call(uintptr(unsafe.Pointer(pp)), 0, uintptr(unsafe.Pointer(&hi)), 0, 1); hi == 0 || n == 0 {
		return nil
	}
	defer pDestroyIcon.Call(uintptr(hi))
	var ii struct {
		icon        int32
		x, y        uint32
		mask, color windows.Handle
	}
	if r, _, _ := pGetIconInfo.Call(uintptr(hi), uintptr(unsafe.Pointer(&ii))); r == 0 {
		return nil
	}
	defer pDeleteObject.Call(uintptr(ii.mask))
	if ii.color == 0 {
		return nil
	}
	defer pDeleteObject.Call(uintptr(ii.color))
	const n = 32
	read := func(bm windows.Handle) []byte {
		hdr := struct {
			size          uint32
			w, h          int32
			planes, bits  uint16
			comp, sz      uint32
			px, py        int32
			used, import_ uint32
			pal           [4]uint32
		}{size: 40, w: n, h: -n, planes: 1, bits: 32}
		b := make([]byte, n*n*4)
		dc, _, _ := pGetDC.Call(0)
		defer pReleaseDC.Call(0, dc)
		if r, _, _ := pGetDIBits.Call(dc, uintptr(bm), 0, n, uintptr(unsafe.Pointer(&b[0])), uintptr(unsafe.Pointer(&hdr)), 0); r == 0 {
			return nil
		}
		return b
	}
	c, m := read(ii.color), read(ii.mask)
	if c == nil {
		return nil
	}
	alpha := false
	for i := 3; i < len(c); i += 4 {
		alpha = alpha || c[i] != 0
	}
	img := image.NewNRGBA(image.Rect(0, 0, n, n))
	for i := 0; i < len(c); i += 4 {
		a := c[i+3]
		if !alpha && (m == nil || m[i] == 0) {
			a = 255
		}
		copy(img.Pix[i:], []byte{c[i+2], c[i+1], c[i], a})
	}
	var out bytes.Buffer
	if png.Encode(&out, img) != nil {
		return nil
	}
	return out.Bytes()
}

// ---- Icône de la zone de notification ----

type notifyData struct {
	size                uint32
	hwnd                uintptr
	id, flags, callback uint32
	icon                uintptr
	tip                 [128]uint16
	state, stateMask    uint32
	info                [256]uint16
	version             uint32
	title               [64]uint16
	infoFlags           uint32
	guid                [16]byte
	balloon             uintptr
}

type MenuItem struct {
	Label   string // vide : séparateur
	Checked bool
	Radio   bool // coche ronde : un seul choix possible
	Off     bool // titre, non cliquable
	Do      func()
}

type Tray struct {
	Open    func()
	Menu    func() []MenuItem
	hwnd    uintptr
	icon    uintptr
	taskbar uint32
	ready   chan struct{}
	mu      sync.Mutex
	tip     string
}

const (
	wmTray = 0x8001
	wmQuit = 0x8002
)

func put(dst []uint16, s string) {
	u, _ := windows.UTF16FromString(s)
	if len(u) > len(dst) {
		u = append(u[:len(dst)-1:len(dst)-1], 0)
	}
	copy(dst, u)
}

func NewTray() *Tray { return &Tray{ready: make(chan struct{}), tip: "Vanne"} }

func (t *Tray) data(flags uint32) *notifyData {
	d := &notifyData{hwnd: t.hwnd, id: 1, flags: flags, callback: wmTray, icon: t.icon}
	d.size = uint32(unsafe.Sizeof(*d))
	t.mu.Lock()
	put(d.tip[:], t.tip)
	t.mu.Unlock()
	return d
}

func (t *Tray) add() { pNotifyIcon.Call(0, uintptr(unsafe.Pointer(t.data(7)))) }

// Balloon affiche une notification Windows.
func (t *Tray) Balloon(title, text string) {
	<-t.ready
	d := t.data(0x10)
	put(d.title[:], title)
	put(d.info[:], text)
	d.infoFlags = 1
	pNotifyIcon.Call(1, uintptr(unsafe.Pointer(d)))
}

// Tip change le texte affiché au survol de l'icône.
func (t *Tray) Tip(s string) {
	<-t.ready
	t.mu.Lock()
	same := t.tip == s
	t.tip = s
	t.mu.Unlock()
	if !same {
		pNotifyIcon.Call(1, uintptr(unsafe.Pointer(t.data(4))))
	}
}

func (t *Tray) Quit() { <-t.ready; pPostMessage.Call(t.hwnd, wmQuit, 0, 0) }

// Run tient la boucle de messages jusqu'à Quit.
func (t *Tray) Run() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	inst, _, _ := pModule.Call(0)
	m, _, _ := pRegisterMsg.Call(utf("TaskbarCreated"))
	t.taskbar = uint32(m)
	t.icon, _, _ = pLoadImage.Call(inst, 1, 1, 0, 0, 0x40)
	proc := windows.NewCallback(func(hwnd uintptr, msg uint32, w, l uintptr) uintptr {
		switch {
		case msg == wmTray && (uint32(l)&0xffff == 0x202 || uint32(l)&0xffff == 0x405): // clic gauche, ou clic sur une notification
			go t.Open()
			return 0
		case msg == wmTray && uint32(l)&0xffff == 0x205: // clic droit
			t.popup()
			return 0
		case msg == wmQuit:
			pNotifyIcon.Call(2, uintptr(unsafe.Pointer(t.data(0))))
			pPostQuit.Call(0)
			return 0
		case msg == t.taskbar && msg != 0: // l'Explorateur a redémarré
			t.add()
		}
		r, _, _ := pDefWindowProc.Call(hwnd, uintptr(msg), w, l)
		return r
	})
	wc := struct {
		size, style     uint32
		proc            uintptr
		a, b            int32
		inst, icon, cur uintptr
		bg, menu, name  uintptr
		small           uintptr
	}{proc: proc, inst: inst, name: utf("VanneTray")}
	wc.size = uint32(unsafe.Sizeof(wc))
	pRegisterClass.Call(uintptr(unsafe.Pointer(&wc)))
	t.hwnd, _, _ = pCreateWindow.Call(0, utf("VanneTray"), utf("Vanne"), 0, 0, 0, 0, 0, 0, 0, inst, 0)
	t.add()
	close(t.ready)
	var msg [64]byte
	for {
		r, _, _ := pGetMessage.Call(uintptr(unsafe.Pointer(&msg[0])), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		pTranslate.Call(uintptr(unsafe.Pointer(&msg[0])))
		pDispatch.Call(uintptr(unsafe.Pointer(&msg[0])))
	}
}

func (t *Tray) popup() {
	menu, _, _ := pCreateMenu.Call()
	defer pDestroyMenu.Call(menu)
	items := t.Menu()
	for i, it := range items {
		if it.Label == "" {
			pAppendMenu.Call(menu, 0x800, 0, 0)
			continue
		}
		f := uintptr(0)
		if it.Checked {
			f = 8
		}
		if it.Off {
			f |= 1
		}
		pAppendMenu.Call(menu, f, uintptr(i+1), utf(strings.ReplaceAll(it.Label, "&", "&&")))
		if it.Checked && it.Radio {
			pCheckRadio.Call(menu, uintptr(i+1), uintptr(i+1), uintptr(i+1), 0)
		}
	}
	var pt [2]int32
	pCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	pForeground.Call(t.hwnd)
	r, _, _ := pTrackMenu.Call(menu, 0x100|0x2, uintptr(pt[0]), uintptr(pt[1]), 0, t.hwnd, 0)
	if r > 0 && int(r) <= len(items) && items[r-1].Do != nil {
		go items[r-1].Do()
	}
}

var (
	pEnumWindows = user32.NewProc("EnumWindows")
	pWindowPID   = user32.NewProc("GetWindowThreadProcessId")
	pVisible     = user32.NewProc("IsWindowVisible")
	pShowWindow  = user32.NewProc("ShowWindow")
	pIconic      = user32.NewProc("IsIconic")
	pSetPos      = user32.NewProc("SetWindowPos")

	focusPID uint32
	focusCB  = windows.NewCallback(func(h, _ uintptr) uintptr {
		var pid uint32
		pWindowPID.Call(h, uintptr(unsafe.Pointer(&pid)))
		if v, _, _ := pVisible.Call(h); pid != focusPID || v == 0 {
			return 1
		}
		if i, _, _ := pIconic.Call(h); i != 0 {
			pShowWindow.Call(h, 9)
		}
		// Devant toutes les fenêtres un instant, puis comportement normal.
		pSetPos.Call(h, ^uintptr(0), 0, 0, 0, 0, 0x43)
		pSetPos.Call(h, ^uintptr(1), 0, 0, 0, 0, 0x43)
		pForeground.Call(h)
		return 0
	})
)

// OpenURL ouvre une page dans le navigateur. Passer par l'Explorateur évite de lancer le
// navigateur avec les droits administrateur de Vanne.
func OpenURL(u string) {
	dir, err := windows.GetSystemWindowsDirectory()
	if err != nil || !strings.HasPrefix(u, "https://") {
		return
	}
	c := exec.Command(filepath.Join(dir, "explorer.exe"), u)
	if c.Start() == nil {
		go c.Wait()
	}
}

// Focus ramène au premier plan la fenêtre d'un processus.
func Focus(pid int) {
	focusPID = uint32(pid)
	pEnumWindows.Call(focusCB, 0)
}
