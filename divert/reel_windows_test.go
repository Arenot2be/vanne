// Copyright (C) 2026 Les auteurs de Vanne
// SPDX-License-Identifier: GPL-3.0-only

package divert

import (
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"vanne/core"
	"vanne/win"
)

// TestVraiPilote charge le vrai pilote et bride un vrai téléchargement.
// Il faut les droits administrateur et Internet ; lancer avec VANNE_PILOTE=1.
func TestVraiPilote(t *testing.T) {
	if os.Getenv("VANNE_PILOTE") == "" {
		t.Skip("VANNE_PILOTE absent")
	}
	d, err := Load(tmp())
	if err != nil {
		t.Fatal(err)
	}
	e := core.New(win.NewResolver(), sink{})
	cfg := core.DefaultConfig()
	e.SetConfig(cfg)
	if err := d.Start(e); err != nil {
		t.Fatal("pilote : ", err)
	}
	stopped := false
	defer func() {
		if !stopped {
			d.Stop()
		}
	}()
	e.Run()

	const url = "https://dl.google.com/go/go1.27.5.windows-amd64.zip"
	client := func() *http.Client {
		return &http.Client{Transport: &http.Transport{DisableKeepAlives: true, DialContext: (&net.Dialer{Timeout: 8 * time.Second}).DialContext}}
	}
	var n atomic.Int64
	var broken atomic.Bool
	download := func() io.Closer {
		r, err := client().Get(url)
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			b := make([]byte, 64<<10)
			for {
				k, err := r.Body.Read(b)
				n.Add(int64(k))
				if err != nil {
					broken.Store(err != io.EOF)
					return
				}
			}
		}()
		return r.Body
	}
	rate := func(s time.Duration) float64 {
		a, t0 := n.Load(), time.Now()
		time.Sleep(s)
		return float64(n.Load()-a) / time.Since(t0).Seconds()
	}
	me := core.Target{Kind: "filter", ID: "test"}
	cfg.Filters = append(cfg.Filters, &core.Filter{ID: "test", Name: "test", Match: "all", Conds: []core.Cond{{Field: "app", Value: "*.test.exe"}}})
	limit := &core.Rule{ID: "l", Kind: "limit", Enabled: true, Target: me, Dir: "down", Rate: 1e6, Scope: "shared"}

	cfg.Rules = []*core.Rule{limit}
	e.SetConfig(cfg)
	time.Sleep(500 * time.Millisecond)
	c := download()
	time.Sleep(2 * time.Second)
	r := rate(5 * time.Second)
	t.Logf("limite 1 Mo/s : %.2f Mo/s", r/1e6)
	if r < 0.7e6 || r > 1.2e6 {
		t.Error("limite non tenue")
	}
	found := false
	for _, f := range e.Snapshot().Flows {
		if f.PID == uint32(os.Getpid()) && f.Port == 443 {
			found = true
			t.Logf("connexion : %s vers %s (%s)", f.App, f.Domain, f.IP)
			if f.Domain != "dl.google.com" {
				t.Error("domaine non reconnu : ", f.Domain)
			}
		}
	}
	if !found {
		t.Error("processus non reconnu")
	}

	cfg.Rules = []*core.Rule{{ID: "b", Kind: "block", Enabled: true, Target: me, Dir: "both", Action: "deny"}}
	e.SetConfig(cfg)
	time.Sleep(2 * time.Second)
	if !broken.Load() {
		t.Error("la connexion ouverte devrait être coupée")
	}
	c.Close()
	dial := func(addr string) (time.Duration, error) {
		t0 := time.Now()
		c, err := net.DialTimeout("tcp", addr, 20*time.Second)
		if c != nil {
			c.Close()
		}
		return time.Since(t0), err
	}
	ips, err := net.LookupIP("dl.google.com")
	if err != nil {
		t.Fatal(err)
	}
	// Règle par filtre : la demande part, puis Windows la ferme aussitôt.
	quick := func(what, addr string) {
		t.Helper()
		el, err := dial(addr)
		t.Logf("%s : %v, %v", what, el, err)
		if err == nil || el > 500*time.Millisecond {
			t.Error("le refus devrait être immédiat")
		}
	}
	for range 5 {
		quick("règle par filtre", net.JoinHostPort(ips[0].String(), "443"))
	}
	if os.Getenv("VANNE_IPV6") != "" { // route factice posée par le test automatique
		quick("règle par filtre, IPv6", "[2001:db8:2::1]:443")
	}

	// Question : l'application attend la réponse, puis elle est prévenue aussitôt.
	cfg.Rules[0].Action = "ask"
	e.SetConfig(cfg)
	answered := make(chan time.Time, 1)
	go func() {
		for range 500 {
			if p := e.Snapshot().Pending; len(p) > 0 {
				time.Sleep(300 * time.Millisecond)
				answered <- time.Now()
				e.Answer(p[0].ID, false, false)
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		answered <- time.Time{}
	}()
	_, err = dial(net.JoinHostPort(ips[0].String(), "443"))
	el := time.Since(<-answered)
	t.Logf("question refusée : %v après la réponse, %v", el, err)
	if err == nil || el > 500*time.Millisecond {
		t.Error("le refus devrait suivre la réponse")
	}
	quick("nouvel essai sans nouvelle question", net.JoinHostPort(ips[0].String(), "443"))
	cfg.Rules[0].Action = "deny"

	// Règle par application : refus immédiat, sans toucher au trafic interne.
	key := ""
	for _, f := range e.Snapshot().Flows {
		if f.PID == uint32(os.Getpid()) {
			key = f.App
		}
	}
	cfg.Rules = []*core.Rule{{ID: "a", Name: "test", Kind: "block", Enabled: true, Target: core.Target{Kind: "app", ID: key}, Dir: "both", Action: "deny"}}
	e.SetConfig(cfg)
	time.Sleep(500 * time.Millisecond)
	el, err = dial("dl.google.com:443")
	t.Logf("règle par application, %d adresses : %v, %v", len(ips), el, err)
	if err == nil || el > time.Second {
		t.Error("le refus devrait être immédiat")
	}
	// Chaque refus doit s'afficher. Le pilote l'annonce après coup : on laisse une seconde.
	late, worst := 0, time.Duration(0)
	for i := range 40 {
		port := uint16(9000 + i)
		if _, err := dial(net.JoinHostPort(ips[0].String(), strconv.Itoa(int(port)))); err == nil {
			t.Error("connexion bloquée acceptée")
		}
		t0, seen := time.Now(), false
		for n := 0; !seen && time.Since(t0) < time.Second; n++ {
			for _, f := range e.Snapshot().Flows {
				seen = seen || f.Port == port && f.State == 1 && f.Why == "Règle « test »"
			}
			if !seen {
				if n == 0 {
					late++
				}
				time.Sleep(time.Millisecond)
			}
		}
		worst = max(worst, time.Since(t0))
		if !seen {
			t.Error("refus jamais affiché, port ", port)
		}
	}
	t.Logf("affichage de 40 refus : %d pas encore là au premier regard, %v au pire", late, worst)
	for _, a := range []string{"127.0.0.1:0", "[::1]:0"} {
		ln, err := net.Listen("tcp", a)
		if err != nil {
			t.Log("écoute locale : ", err)
			continue
		}
		if _, err := dial(ln.Addr().String()); err != nil {
			t.Error("trafic interne coupé : ", err)
		}
		ln.Close()
	}

	// Un autre programme : la garde doit suivre son lancement, puis disparaître avec lui.
	self, _ := os.Executable()
	other := filepath.Join(tmp(), "autre.exe")
	b, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(other, b, 0o755)
	cfg.Rules[0].Target.ID = strings.ToLower(other)
	e.SetConfig(cfg)
	cmd := exec.Command(other, "-test.run", "^TestEnfant$", "-test.v")
	cmd.Env = append(os.Environ(), "VANNE_ENFANT="+net.JoinHostPort(ips[0].String(), "443"))
	out, err := cmd.CombinedOutput()
	t.Logf("autre programme :\n%s", out)
	if err != nil {
		t.Error("autre programme : ", err)
	}
	if _, err := dial("dl.google.com:443"); err != nil {
		t.Error("application non visée bloquée : ", err)
	}
	time.Sleep(400 * time.Millisecond)
	if n := len(e.BlockedPIDs()); n != 0 {
		t.Error("processus terminé encore suivi : ", n)
	}

	cfg.Rules = nil
	e.SetConfig(cfg)
	time.Sleep(3 * time.Second)
	// Couper une connexion, sans aucune règle (simple observation).
	conn, err := net.DialTimeout("tcp", "dl.google.com:443", 8*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	id := uint64(0)
	for _, f := range e.Snapshot().Flows {
		if f.Local == conn.LocalAddr().String() {
			id = f.ID
		}
	}
	go func() { time.Sleep(200 * time.Millisecond); t.Log("connexions coupées : ", e.Cut(id, "")) }()
	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, err = conn.Read(make([]byte, 1))
	t.Log("connexion coupée : ", err)
	if ne, ok := err.(net.Error); err == nil || ok && ne.Timeout() {
		t.Error("la connexion devrait être coupée")
	}
	c = download()
	r = rate(3 * time.Second)
	t.Logf("sans règle : %.1f Mo/s", r/1e6)
	c.Close()
	if r < 1.5e6 {
		t.Error("encore bridé une fois la règle retirée")
	}
	stopped = true
	d.Stop()
	e.Close()
	if resp, err := client().Get(url); err != nil {
		t.Error("réseau coupé après l'arrêt : ", err)
	} else {
		resp.Body.Close()
	}
}

// TestEnfant est lancé par TestVraiPilote dans une copie du programme.
func TestEnfant(t *testing.T) {
	addr := os.Getenv("VANNE_ENFANT")
	if addr == "" {
		t.Skip("lancé par TestVraiPilote")
	}
	for i := range 3 {
		t0 := time.Now()
		c, err := net.DialTimeout("tcp", addr, 20*time.Second)
		el := time.Since(t0)
		t.Logf("essai %d : %v, %v", i+1, el, err)
		if c != nil {
			c.Close()
			t.Error("connexion bloquée acceptée")
		}
		if el > 500*time.Millisecond { // y compris la toute première connexion du programme
			t.Error("le refus devrait être immédiat")
		}
	}
}
