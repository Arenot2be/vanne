// Copyright (C) 2026 Les auteurs de Vanne
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"vanne/core"
	"vanne/maj"
	"vanne/store"
	"vanne/tr"
)

type nores struct{ core.Resolver }

func setup(t *testing.T) (*Server, func(method, path string, in any) (int, map[string]any)) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(core.New(nores{}, st), st, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := httptest.NewServer(s.Handler(true))
	t.Cleanup(func() { h.Close(); st.Close() })
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	if _, err := c.Get(h.URL + "/auth?t=" + s.Token); err != nil {
		t.Fatal(err)
	}
	return s, func(method, path string, in any) (int, map[string]any) {
		t.Helper()
		b, _ := json.Marshal(in)
		r, _ := http.NewRequest(method, h.URL+path, bytes.NewReader(b))
		r.Header.Set("X-Vanne", "1")
		res, err := c.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out := map[string]any{}
		json.NewDecoder(res.Body).Decode(&out)
		return res.StatusCode, out
	}
}

func TestProfiles(t *testing.T) {
	s, call := setup(t)
	must := func(method, path string, in any) map[string]any {
		t.Helper()
		code, out := call(method, path, in)
		if code != 200 {
			t.Fatal(path, code, out)
		}
		return out
	}
	refuse := func(method, path string, in any) {
		t.Helper()
		if code, _ := call(method, path, in); code != 400 {
			t.Error(method, path, in, "accepté", code)
		}
	}
	active := func() (n string) {
		for _, r := range s.Eng.Snapshot().Rules {
			if r.Active {
				n += r.ID
			}
		}
		return
	}
	jeu := must("POST", "/api/profile", map[string]string{"name": " Jeu "})["id"].(string)
	nuit := must("POST", "/api/profile", map[string]string{"name": "Nuit"})["id"].(string)
	refuse("POST", "/api/profile", map[string]string{"name": "JEU"})
	refuse("POST", "/api/profile", map[string]string{"name": "  "})
	refuse("POST", "/api/profile", map[string]string{"id": "inconnu", "name": "x"})
	rule := func(id string, ps ...string) *core.Rule {
		return &core.Rule{ID: id, Name: id, Kind: "limit", Enabled: true, Target: core.Target{Kind: "app", ID: id}, Dir: "down", Rate: 1000, Profiles: ps}
	}
	must("POST", "/api/rule", rule("a"))
	must("POST", "/api/rule", rule("b", jeu))
	must("POST", "/api/rule", rule("c", jeu, nuit))
	refuse("POST", "/api/rule", rule("d", "inconnu"))
	refuse("POST", "/api/settings", map[string]string{"profile": "inconnu"})
	for id, want := range map[string]string{"": "a", jeu: "abc", nuit: "ac"} {
		must("POST", "/api/settings", map[string]string{"profile": id})
		if got := active(); got != want {
			t.Errorf("profil %q : règles actives %q au lieu de %q", id, got, want)
		}
	}
	if err := s.SetProfile(jeu); err != nil || !strings.HasSuffix(s.Tip(), "\nProfil : Jeu") {
		t.Error(err, s.Tip())
	}
	// Une règle du profil remplace la même règle générale, et elle seule.
	x := rule("x", jeu)
	x.Target.ID = "a"
	must("POST", "/api/rule", x)
	if got := active(); got != "bcx" {
		t.Error("remplacement :", got)
	}
	x.Enabled = false
	must("POST", "/api/rule", x)
	if got := active(); got != "abc" {
		t.Error("règle de profil désactivée :", got)
	}
	x.Enabled, x.Dir = true, "up"
	must("POST", "/api/rule", x)
	if got := active(); got != "abcx" {
		t.Error("autre sens :", got)
	}
	must("DELETE", "/api/rule/x", nil)
	// Un export se réimporte tel quel, profils compris.
	exp := must("GET", "/api/export", nil)
	must("DELETE", "/api/profile/"+jeu, nil)
	if got := active(); got != "a" {
		t.Error("après suppression du profil choisi :", got)
	}
	ps, cur := s.Profiles()
	if len(ps) != 1 || cur != "" || len(s.cfg.Rules) != 2 || len(s.cfg.Rules[1].Profiles) != 1 {
		t.Error("suppression", ps, cur, len(s.cfg.Rules))
	}
	must("POST", "/api/import", exp)
	if ps, _ := s.Profiles(); len(ps) != 2 || len(s.cfg.Rules) != 3 {
		t.Error("import", ps, len(s.cfg.Rules))
	}
	// Les réglages d'une version précédente n'ont pas de profils.
	must("POST", "/api/import", map[string]any{"rules": []any{rule("a")}})
	if got := active(); got != "a" {
		t.Error("ancien fichier", got)
	}
}

func TestUpdates(t *testing.T) {
	asked, tag := 0, "v1.3.0"
	g := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		w.Write([]byte(`{"tag_name":"` + tag + `"}`))
	}))
	defer g.Close()
	defer func(x string) { maj.Source = x }(maj.Source)
	maj.Source = g.URL
	s, call := setup(t)
	s.Version = "1.2.0"
	told := make(chan string, 9)
	go s.WatchUpdates(0, 10*time.Millisecond, func(v string) { told <- v })
	time.Sleep(200 * time.Millisecond)
	if asked != 0 {
		t.Fatal("GitHub interrogé sans accord")
	}
	call("POST", "/api/settings", map[string]string{"updates": "on"})
	select {
	case v := <-told:
		if v != "1.3.0" || s.Latest() != v {
			t.Error(v, s.Latest())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("nouvelle version non annoncée")
	}
	time.Sleep(200 * time.Millisecond)
	if asked != 1 || len(told) != 0 {
		t.Error("une seule recherche par jour", asked, len(told))
	}
	opened := ""
	s.OpenURL = func(u string) { opened = u }
	call("POST", "/api/update/open", nil)
	if opened != "https://github.com/Arenot2be/vanne/releases/tag/v1.3.0" {
		t.Error(opened)
	}
	call("POST", "/api/settings", map[string]string{"updateSkip": "1.3.0"})
	if s.Latest() != "" {
		t.Error("version écartée encore proposée")
	}
	tag = "v1.2.0"
	if _, out := call("POST", "/api/update/check", nil); out["latest"] != "" {
		t.Error(out)
	}
	if _, out := call("GET", "/api/config", nil); out["latest"] != nil {
		t.Error("bandeau resté", out["latest"])
	}
}

func TestRate(t *testing.T) {
	defer tr.Apply("fr")
	for _, c := range []struct {
		v    float64
		bits bool
		lang string
		want string
	}{{0, false, "fr", "0 Ko/s"}, {48200, false, "fr", "48 Ko/s"}, {2.94e6, false, "fr", "2,9 Mo/s"}, {2.94e6, false, "en", "2.9 MB/s"},
		{125e6, true, "fr", "1,0 Gbit/s"}, {9.99e6, false, "fr", "10 Mo/s"}, {5e12, false, "fr", "5000 Go/s"}} {
		tr.Apply(c.lang)
		if got := rate(c.v, c.bits); got != c.want {
			t.Error(c, got)
		}
	}
}

func TestAutoProfile(t *testing.T) {
	s, call := setup(t)
	var mu sync.Mutex
	run := []string{}
	s.Running = func(yield func(string, func() string) bool) {
		mu.Lock()
		l := run
		mu.Unlock()
		for _, p := range l {
			if !yield(p[strings.LastIndex(p, `\`)+1:], func() string { return p }) {
				return
			}
		}
	}
	start := func(l ...string) { mu.Lock(); run = l; mu.Unlock(); time.Sleep(80 * time.Millisecond) }
	add := func(name string, apps ...string) string {
		_, out := call("POST", "/api/profile", map[string]any{"name": name, "apps": apps})
		return out["id"].(string)
	}
	jeu, nuit := add("Jeu", "jeu.exe", `d:\jeux\*`), add("Nuit", "film.exe")
	go s.Watch(5 * time.Millisecond)
	want := func(what, id string, auto bool) {
		t.Helper()
		_, out := call("GET", "/api/config", nil)
		got := out["config"].(map[string]any)["settings"].(map[string]any)["profile"]
		if _, cur := s.Profiles(); got != id || cur != id || out["auto"] != auto {
			t.Error(what, ":", got, cur, out["auto"])
		}
	}
	want("rien", "", false)
	start(`C:\Autre\jeu.exe`)
	want("jeu lancé", jeu, true)
	start(`C:\film.exe`, `C:\jeu.exe`)
	want("deux profils : le premier", jeu, true)
	start(`C:\film.exe`)
	want("il reste le film", nuit, true)
	start()
	want("tout fermé", "", false)
	start(`D:\Jeux\Arene\x.exe`)
	want("dossier de jeux", jeu, true)
	call("POST", "/api/settings", map[string]string{"profile": ""})
	want("choix à la main", "", false)
	call("POST", "/api/settings", map[string]bool{"askIncoming": true})
	want("autre réglage", "", false)
	start()
	start(`C:\jeu.exe`)
	want("jeu relancé", jeu, true)
	call("DELETE", "/api/profile/"+jeu, nil)
	time.Sleep(50 * time.Millisecond)
	want("profil supprimé", "", false)
}

func TestTemporary(t *testing.T) {
	s, call := setup(t)
	rule := func(id string, end time.Duration) (int, map[string]any) {
		r := core.Rule{ID: id, Name: id, Kind: "limit", Enabled: true, Target: core.Target{Kind: "app", ID: "a"}, Dir: "down", Rate: 1000}
		if end != 0 {
			x := time.Now().Add(end)
			r.Temp, r.Expires = true, &x
		}
		return call("POST", "/api/rule", r)
	}
	active := func() (n string) {
		for _, r := range s.Eng.Snapshot().Rules {
			if r.Active {
				n += r.ID
			}
		}
		return
	}
	rule("a", 0)
	rule("t", 300*time.Millisecond)
	if active() != "t" || s.cfg.Rules[0].ID != "t" {
		t.Error("le réglage temporaire devrait remplacer l'autre", active())
	}
	if code, _ := call("POST", "/api/rule", map[string]any{"kind": "limit", "dir": "down", "rate": 1000, "temp": true, "target": map[string]string{"kind": "all"}}); code != 400 {
		t.Error("réglage temporaire sans fin accepté")
	}
	time.Sleep(350 * time.Millisecond)
	s.dropExpired(time.Now())
	if active() != "a" || len(s.cfg.Rules) != 1 {
		t.Error("le réglage habituel devrait revenir", active(), len(s.cfg.Rules))
	}
}
