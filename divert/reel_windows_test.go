// Copyright (C) 2026 Les auteurs de Vanne
// SPDX-License-Identifier: GPL-3.0-only

package divert

import (
	"io"
	"net"
	"net/http"
	"os"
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
	if r, err := client().Get(url); err == nil {
		r.Body.Close()
		t.Error("connexion bloquée acceptée")
	} else {
		t.Log("refus : ", err)
	}

	cfg.Rules = nil
	e.SetConfig(cfg)
	time.Sleep(3 * time.Second)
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
