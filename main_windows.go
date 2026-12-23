// Copyright (C) 2026 Les auteurs de Vanne
// SPDX-License-Identifier: GPL-3.0-only

// Vanne : contrôle du trafic réseau par application pour Windows.
package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	webview2 "github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"

	"vanne/api"
	"vanne/core"
	"vanne/divert"
	"vanne/store"
	"vanne/tr"
	"vanne/win"
)

var version = "dev" // remplacé à la compilation : -X main.version=…

func main() {
	arg := ""
	if len(os.Args) > 1 {
		arg = os.Args[1]
	}
	tr.System = win.Language()
	tr.Apply("")
	switch arg {
	case "--fenetre":
		title := ""
		if len(os.Args) > 3 {
			title = os.Args[3]
		}
		window(os.Args[2], title)
	case "--desinstaller", "--uninstall":
		if win.Confirm("Vanne", tr.T("Retirer Vanne de ce PC (démarrage automatique, copie installée et pilote) ?\n\nQuittez d'abord Vanne depuis son icône près de l'horloge.")) {
			win.Uninstall(win.Confirm("Vanne", tr.T("Effacer aussi vos règles et vos statistiques ?")))
			win.Message("Vanne", tr.T("Vanne a été retiré. Les fichiers encore utilisés partiront au prochain redémarrage."))
		}
	default:
		agent(arg == "--discret")
	}
}

func die(text string) {
	win.Message(tr.T("Vanne ne peut pas démarrer"), text)
	os.Exit(1)
}

type running struct {
	URL string `json:"url"`
	PID uint32 `json:"pid"`
}

func agent(quiet bool) {
	dir, err := win.SecureDir()
	if err != nil {
		die(fmt.Sprintf(tr.T("Le dossier de données ne peut pas être préparé : %v"), err))
	}
	state := filepath.Join(dir, "session.json")
	name, _ := windows.UTF16PtrFromString(`Global\VanneAgent`)
	if _, err := windows.CreateMutex(nil, false, name); err != nil { // déjà lancé : ouvrir sa fenêtre
		var r running
		if b, e := os.ReadFile(state); e == nil && json.Unmarshal(b, &r) == nil && r.URL != "" {
			openWindow(r.URL, false).Wait()
			return
		}
		die(tr.T("Vanne tourne déjà."))
	}
	if f, err := os.OpenFile(filepath.Join(dir, "vanne.log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600); err == nil {
		log.SetOutput(f)
		debug.SetCrashOutput(f, debug.CrashOptions{})
	}
	st, err := store.Open(dir)
	if err != nil {
		die(fmt.Sprintf(tr.T("La base de statistiques ne s'ouvre pas : %v"), err))
	}
	eng := core.New(win.NewResolver(), st)
	srv, err := api.New(eng, st, dir)
	if err != nil {
		die(fmt.Sprintf(tr.T("Réglages invalides : %v"), err))
	}
	srv.Icon, srv.Autostart = win.Icon, win.Autostart
	host, _ := os.Hostname()
	srv.Info = map[string]any{"version": version, "host": host}
	srv.Version, srv.OpenURL, srv.Running = version, win.OpenURL, win.Processes

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		die(fmt.Sprintf(tr.T("Aucun port local disponible : %v"), err))
	}
	go (&http.Server{Handler: srv.Handler(true), ReadHeaderTimeout: 10 * time.Second}).Serve(ln)
	base := fmt.Sprintf("http://%s/auth?t=%s", ln.Addr(), srv.Token)
	b, _ := json.Marshal(running{base, uint32(os.Getpid())})
	os.WriteFile(state, b, 0o600)

	// Tous les paquets passent par Vanne : un jeu qui occupe tout le processeur ne doit pas la retarder.
	windows.SetPriorityClass(windows.CurrentProcess(), windows.HIGH_PRIORITY_CLASS)
	drv, err := divert.Load(dir)
	if err == nil {
		err = drv.Start(eng)
	}
	if err != nil {
		log.Println("pilote :", err)
		eng.SetMode(true, err.Error())
	}
	eng.Run()
	srv.ApplyRemote()
	go func() {
		for ; ; time.Sleep(6 * time.Hour) {
			st.Prune(srv.Settings())
		}
	}()

	tray := win.NewTray()
	var mu sync.Mutex
	var main_, ask *exec.Cmd
	show := func(slot **exec.Cmd, isAsk bool) {
		mu.Lock()
		defer mu.Unlock()
		if *slot != nil {
			win.Focus((*slot).Process.Pid)
			return
		}
		c := openWindow(base, isAsk)
		if c.Process == nil {
			return
		}
		*slot = c
		go func() { c.Wait(); mu.Lock(); *slot = nil; mu.Unlock() }()
	}
	eng.Notify = func(t, x string) { go tray.Balloon(t, x) }
	eng.OnAsk = func() { show(&ask, true) }
	tray.Open = func() { show(&main_, false) }
	tray.Menu = func() []win.MenuItem {
		p := srv.Settings().Paused
		m := []win.MenuItem{{Label: tr.T("Ouvrir Vanne"), Do: func() { show(&main_, false) }}}
		if v := srv.Latest(); v != "" {
			m = append(m, win.MenuItem{Label: fmt.Sprintf(tr.T("Télécharger Vanne %s"), v), Do: srv.OpenUpdate})
		}
		if ps, cur := srv.Profiles(); len(ps) > 0 {
			m = append(m, win.MenuItem{}, win.MenuItem{Label: tr.T("Profil"), Off: true})
			for _, x := range append([]core.Profile{{Name: tr.T("Normal")}}, ps...) {
				m = append(m, win.MenuItem{Label: x.Name, Checked: x.ID == cur, Radio: true, Do: func() { srv.SetProfile(x.ID) }})
			}
		}
		return append(m, win.MenuItem{},
			win.MenuItem{Label: tr.T("Suspendre toutes les règles"), Checked: p, Do: func() { srv.SetPaused(!p) }},
			win.MenuItem{Label: tr.T("Quitter"), Do: tray.Quit})
	}
	go func() {
		for ; ; time.Sleep(time.Second) {
			tray.Tip(srv.Tip())
		}
	}()
	go srv.Watch(2 * time.Second)
	go srv.WatchUpdates(30*time.Second, time.Hour, func(v string) {
		tray.Balloon(fmt.Sprintf(tr.T("Vanne %s est disponible"), v), tr.T("Cliquez ici pour ouvrir Vanne et la télécharger."))
	})
	if !quiet {
		go show(&main_, false)
	}
	tray.Run()

	mu.Lock()
	for _, c := range []*exec.Cmd{main_, ask} {
		if c != nil && c.Process != nil {
			c.Process.Kill()
		}
	}
	mu.Unlock()
	eng.Drain()
	if drv != nil && err == nil {
		drv.Stop()
	}
	eng.Close()
	st.Close()
	os.Remove(state)
}

func openWindow(u string, ask bool) *exec.Cmd {
	self, _ := os.Executable()
	args := []string{"--fenetre", u}
	if ask {
		args[1] += "&ask=1"
		args = append(args, tr.T("Vanne : demande de connexion"))
	}
	c := exec.Command(self, args...)
	if err := c.Start(); err != nil {
		log.Println("fenêtre :", err)
	}
	return c
}

// window affiche l'interface dans une fenêtre WebView2 ; sans WebView2, dans le navigateur.
func window(u, askTitle string) {
	ask := askTitle != ""
	if p, err := url.Parse(u); err != nil || !strings.HasPrefix(p.Host, "127.0.0.1:") {
		return
	}
	runtime.LockOSThread()
	o := webview2.WindowOptions{Title: "Vanne", Width: 1240, Height: 800, Center: true, IconId: 1}
	if ask {
		o.Title, o.Width, o.Height = askTitle, 520, 470
	}
	data := filepath.Join(os.Getenv("LOCALAPPDATA"), "Vanne", "WebView")
	w := webview2.NewWithOptions(webview2.WebViewOptions{AutoFocus: true, DataPath: data, WindowOptions: o})
	if w == nil {
		v, _ := windows.UTF16PtrFromString("open")
		t, _ := windows.UTF16PtrFromString(u)
		windows.ShellExecute(0, v, t, nil, nil, windows.SW_SHOWNORMAL)
		return
	}
	defer w.Destroy()
	if ask {
		w.Bind("fermer", func() { w.Terminate() })
		win.Focus(os.Getpid())
	}
	w.Navigate(u)
	w.Run()
}
