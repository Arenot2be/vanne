// Copyright (C) 2026 Les auteurs de Vanne
// SPDX-License-Identifier: GPL-3.0-only

package win

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// L'icône accepte ses textes, même trop longs, et le menu se construit avant de se fermer.
func TestTray(t *testing.T) {
	tray := NewTray()
	asked := make(chan bool, 1)
	tray.Open = func() {}
	tray.Menu = func() []MenuItem {
		asked <- true
		go func() { // referme le menu
			time.Sleep(300 * time.Millisecond)
			user32.NewProc("PostMessageW").Call(tray.hwnd, 0x1f, 0, 0)
		}()
		return []MenuItem{{Label: "Profil", Off: true}, {Label: "Jeu & nuit", Checked: true, Radio: true, Do: func() {}}, {}, {Label: "Quitter", Do: tray.Quit}}
	}
	done := make(chan bool)
	go func() { tray.Run(); close(done) }()
	for _, s := range []string{"Vanne\n↓ 1,0 Mo/s   ↑ 20 Ko/s\nProfil : Jeu", strings.Repeat("é", 400), ""} {
		tray.Tip(s)
	}
	if got := windows.UTF16ToString(tray.data(4).tip[:]); got != "" {
		t.Error(got)
	}
	tray.Tip(strings.Repeat("é", 400))
	if n := len([]rune(windows.UTF16ToString(tray.data(4).tip[:]))); n != 127 {
		t.Error("texte mal coupé", n)
	}
	pPostMessage.Call(tray.hwnd, wmTray, 0, 0x205)
	select {
	case <-asked:
	case <-time.After(5 * time.Second):
		t.Error("menu non ouvert")
	}
	time.Sleep(600 * time.Millisecond)
	tray.Quit()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Error("l'icône ne se ferme pas")
	}
}

func TestProcesses(t *testing.T) {
	self, _ := os.Executable()
	n, found := 0, false
	t0 := time.Now()
	for name, path := range Processes {
		n++
		if strings.EqualFold(name, filepath.Base(self)) && strings.EqualFold(filepath.Base(path()), name) {
			found = true
		}
	}
	t.Logf("%d processus en %v", n, time.Since(t0))
	if !found {
		t.Error("processus courant introuvable")
	}
}
