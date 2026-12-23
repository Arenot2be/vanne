// Copyright (C) 2026 Les auteurs de Vanne
// SPDX-License-Identifier: GPL-3.0-only

// Package api expose le moteur à l'interface, en local et (sur demande) à distance.
package api

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"embed"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"vanne/core"
	"vanne/maj"
	"vanne/store"
	"vanne/tr"
)

//go:embed web
var webFS embed.FS

type Server struct {
	Eng   *core.Engine
	St    *store.Store
	Dir   string
	Token string
	Icon  func(path string) []byte
	Info  map[string]any
	// Autostart lit (nil) ou change le démarrage avec Windows.
	Autostart func(set *bool) (bool, error)
	Changed   func()
	Version   string
	// Running parcourt les processus en cours.
	Running func(yield func(name string, path func() string) bool)
	OpenURL func(string) // ouvre le navigateur du PC ; nil : l'interface affiche un lien

	mu     sync.Mutex
	cfg    *core.Config
	ver    int
	sess   map[string]session
	fails  map[string]fail
	remote *http.Server
	remErr string
	icons  sync.Map
	auto   string // profil demandé par une application en cours
	held   bool   // choix fait à la main depuis : il l'emporte
	latest string // version plus récente que la nôtre, vide sinon
}

type session struct {
	user, role string
	local      bool
	exp        time.Time
}

type fail struct {
	n     int
	until time.Time
}

func New(e *core.Engine, st *store.Store, dir string) (*Server, error) {
	s := &Server{Eng: e, St: st, Dir: dir, Token: rnd(), sess: map[string]session{}, fails: map[string]fail{}, ver: 1,
		Icon: func(string) []byte { return nil }, Changed: func() {}, Info: map[string]any{}}
	c, err := st.LoadConfig()
	if err != nil {
		s.remErr = fmt.Sprintf(tr.T("Réglages illisibles, remis à zéro : %v"), err)
	}
	s.cfg = c
	tr.Apply(c.Settings.Language)
	if err := s.apply(c); err != nil {
		return nil, err
	}
	return s, nil
}

func rnd() string {
	b := make([]byte, 24)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func hash(pw, salt string) string {
	k, _ := pbkdf2.Key(sha256.New, pw, []byte(salt), 300000, 32)
	return salt + "$" + hex.EncodeToString(k)
}

func check(pw, h string) bool {
	salt, _, _ := strings.Cut(h, "$")
	return subtle.ConstantTimeCompare([]byte(hash(pw, salt)), []byte(h)) == 1
}

// update modifie une copie des réglages, la valide, puis l'applique et l'enregistre.
func (s *Server) update(f func(c *core.Config) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, _ := json.Marshal(s.cfg)
	n := &core.Config{}
	json.Unmarshal(b, n)
	held := s.held
	if err := f(n); err != nil {
		s.held = held
		return err
	}
	if n.Tags == nil {
		n.Tags = map[string][]string{}
	}
	if err := n.CheckProfiles(); err != nil {
		s.held = held
		return err
	}
	if err := s.apply(n); err != nil {
		s.apply(s.cfg)
		return err
	}
	if err := s.St.SaveConfig(n); err != nil {
		s.apply(s.cfg)
		return fmt.Errorf(tr.T("enregistrement impossible : %w"), err)
	}
	s.cfg = n
	tr.Apply(n.Settings.Language)
	s.ver++
	go s.Changed()
	return nil
}

func (s *Server) SetPaused(p bool) error {
	return s.update(func(c *core.Config) error { c.Settings.Paused = p; return nil })
}

func (s *Server) Settings() core.Settings { s.mu.Lock(); defer s.mu.Unlock(); return s.cfg.Settings }

func jsonError(w http.ResponseWriter, msg string, code int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func fail400(w http.ResponseWriter, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(400)
	json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

func send(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}

const (
	viewer = "viewer"
	admin  = "admin"
)

func (s *Server) newSession(w http.ResponseWriter, user, role string, local bool) {
	id := rnd()
	s.mu.Lock()
	for k, x := range s.sess {
		if time.Now().After(x.exp) {
			delete(s.sess, k)
		}
	}
	s.sess[id] = session{user, role, local, time.Now().Add(7 * 24 * time.Hour)}
	s.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: "vanne", Value: id, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: !local, MaxAge: 7 * 86400})
}

func (s *Server) who(r *http.Request, local bool) (session, bool) {
	c, err := r.Cookie("vanne")
	if err != nil {
		return session{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	x, ok := s.sess[c.Value]
	return x, ok && x.local == local && time.Now().Before(x.exp)
}

func (s *Server) Handler(local bool) http.Handler {
	mux := http.NewServeMux()
	web, _ := fs.Sub(webFS, "web")
	files := http.FileServerFS(web)
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		if r.URL.Path == "/" { // la page naît dans la bonne langue
			b, _ := fs.ReadFile(web, "index.html")
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write(bytes.Replace(b, []byte(`lang="fr"`), []byte(`lang="`+tr.Lang()+`"`), 1))
			return
		}
		files.ServeHTTP(w, r)
	})
	if local {
		mux.HandleFunc("GET /auth", func(w http.ResponseWriter, r *http.Request) {
			if subtle.ConstantTimeCompare([]byte(r.FormValue("t")), []byte(s.Token)) != 1 {
				http.Error(w, tr.T("Jeton invalide. Ouvrez Vanne depuis son icône."), 403)
				return
			}
			s.newSession(w, "local", admin, true)
			to := "/"
			if r.FormValue("ask") != "" {
				to = "/?ask=1"
			}
			http.Redirect(w, r, to, 303)
		})
	} else {
		mux.HandleFunc("POST /api/login", s.login)
	}
	h := func(pat, role string, f func(w http.ResponseWriter, r *http.Request) error) {
		mux.HandleFunc(pat, func(w http.ResponseWriter, r *http.Request) {
			x, ok := s.who(r, local)
			if !ok {
				jsonError(w, tr.T("Session expirée"), 401)
				return
			}
			if role == admin && x.role != admin {
				jsonError(w, tr.T("Votre compte permet seulement de consulter."), 403)
				return
			}
			if r.Method != "GET" && r.Header.Get("X-Vanne") == "" {
				jsonError(w, tr.T("Requête refusée"), 403)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
			if err := f(w, r); err != nil {
				fail400(w, err)
			}
		})
	}
	h("GET /api/config", viewer, func(w http.ResponseWriter, r *http.Request) error {
		x, _ := s.who(r, local)
		s.mu.Lock()
		c := *s.cfg
		c.Users = nil
		for _, u := range s.cfg.Users {
			c.Users = append(c.Users, core.User{Name: u.Name, Role: u.Role})
		}
		c.Settings.Profile = s.profile(s.cfg)
		out := map[string]any{"auto": s.auto != "" && !s.held, "config": c, "ver": s.ver, "role": x.role, "user": x.user, "local": local, "info": s.Info, "remoteError": s.remErr, "canOpen": local && s.OpenURL != nil}
		if s.latest != "" {
			out["latest"], out["latestURL"] = s.latest, maj.Page(s.latest)
		}
		s.mu.Unlock()
		if s.Autostart != nil {
			on, _ := s.Autostart(nil)
			out["autostart"] = on
		}
		apps, _ := s.St.Apps()
		out["apps"] = apps
		send(w, out)
		return nil
	})
	h("GET /api/events", viewer, s.events)
	h("GET /api/history", viewer, func(w http.ResponseWriter, r *http.Request) error {
		send(w, s.Eng.History(r.FormValue("app")))
		return nil
	})
	h("GET /api/icon", viewer, func(w http.ResponseWriter, r *http.Request) error {
		k := r.FormValue("app")
		v, ok := s.icons.Load(k)
		if !ok {
			b := []byte(nil)
			if p := s.Eng.AppPath(k); p != "" {
				b = s.Icon(p)
			}
			if b == nil {
				http.NotFound(w, r)
				return nil
			}
			s.icons.Store(k, b)
			v = b
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "max-age=86400")
		w.Write(v.([]byte))
		return nil
	})
	h("GET /api/stats", viewer, func(w http.ResponseWriter, r *http.Request) error {
		from, e1 := strconv.ParseInt(r.FormValue("from"), 10, 64)
		to, e2 := strconv.ParseInt(r.FormValue("to"), 10, 64)
		if e1 != nil || e2 != nil || to <= from {
			return errors.New(tr.T("période invalide"))
		}
		s.Eng.Flush()
		v, err := s.St.Stats(time.Unix(from, 0), time.Unix(to, 0), r.FormValue("app"), r.FormValue("zone"))
		if err == nil {
			send(w, v)
		}
		return err
	})
	h("GET /api/log", viewer, func(w http.ResponseWriter, r *http.Request) error {
		s.Eng.Flush()
		before, _ := strconv.ParseInt(r.FormValue("before"), 10, 64)
		v, err := s.St.Log(r.FormValue("q"), r.FormValue("denied") == "1", before, 200)
		if err == nil {
			send(w, v)
		}
		return err
	})
	h("GET /api/whois", admin, whois)
	h("GET /api/export", admin, func(w http.ResponseWriter, r *http.Request) error {
		s.mu.Lock()
		c := *s.cfg
		s.mu.Unlock()
		c.Users = nil
		w.Header().Set("Content-Disposition", `attachment; filename="vanne-regles.json"`)
		send(w, c)
		return nil
	})
	// --- modifications ---
	ok := func(w http.ResponseWriter, err error) error {
		if err == nil {
			send(w, map[string]bool{"ok": true})
		}
		return err
	}
	h("POST /api/rule", admin, func(w http.ResponseWriter, r *http.Request) error {
		var n core.Rule
		if err := json.NewDecoder(r.Body).Decode(&n); err != nil {
			return err
		}
		if err := n.Validate(); err != nil {
			return err
		}
		if n.ID == "" {
			n.ID = core.NewID()
		}
		err := s.update(func(c *core.Config) error {
			for i := range c.Rules {
				if c.Rules[i].ID == n.ID {
					c.Rules[i] = &n
					return nil
				}
			}
			// Une règle pour une application passe avant les règles plus générales.
			i := len(c.Rules)
			if n.Temp {
				i = 0
			} else if n.Target.Kind == "app" {
				for j, x := range c.Rules {
					if x.Target.Kind == "all" {
						i = j
						break
					}
				}
			}
			c.Rules = append(c.Rules[:i], append([]*core.Rule{&n}, c.Rules[i:]...)...)
			return nil
		})
		if err == nil {
			send(w, n)
		}
		return err
	})
	drop := func(ids ...string) error {
		s.Eng.Flush() // enregistre l'état des quotas, au cas où la suppression serait annulée
		return s.update(func(c *core.Config) error {
			gone := map[string]bool{}
			for _, id := range ids {
				gone[id] = true
			}
			keep := []*core.Rule{}
			for _, x := range c.Rules {
				if gone[x.ID] {
					continue
				}
				if x.OnQuota != "" && gone[x.OnQuota] {
					return fmt.Errorf(tr.T("la règle « %s » dépend de ce quota : modifiez-la ou supprimez-la d'abord"), x.Name)
				}
				keep = append(keep, x)
			}
			c.Rules = keep
			return nil
		})
	}
	h("DELETE /api/rule/{id}", admin, func(w http.ResponseWriter, r *http.Request) error {
		return ok(w, drop(r.PathValue("id")))
	})
	h("POST /api/rules/delete", admin, func(w http.ResponseWriter, r *http.Request) error {
		var ids []string
		if err := json.NewDecoder(r.Body).Decode(&ids); err != nil {
			return err
		}
		return ok(w, drop(ids...))
	})
	// Annulation d'une suppression : les règles reprennent leur place d'origine.
	h("POST /api/rules/restore", admin, func(w http.ResponseWriter, r *http.Request) error {
		var b struct {
			Rules []*core.Rule
			Order []string
		}
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
			return err
		}
		for _, x := range b.Rules {
			if x == nil || x.ID == "" {
				return errors.New(tr.T("règle sans identifiant"))
			}
			if err := x.Validate(); err != nil {
				return err
			}
		}
		return ok(w, s.update(func(c *core.Config) error {
			rank, have := map[string]int{}, map[string]bool{}
			for i, id := range b.Order {
				rank[id] = i + 1
			}
			for _, x := range c.Rules {
				have[x.ID] = true
			}
			for _, x := range b.Rules {
				if !have[x.ID] {
					have[x.ID] = true
					c.Rules = append(c.Rules, x)
				}
			}
			at := func(x *core.Rule) int { // une règle créée entre-temps va à la fin
				if n := rank[x.ID]; n > 0 {
					return n
				}
				return len(b.Order) + 1
			}
			sort.SliceStable(c.Rules, func(i, j int) bool { return at(c.Rules[i]) < at(c.Rules[j]) })
			return nil
		}))
	})
	h("POST /api/order", admin, func(w http.ResponseWriter, r *http.Request) error {
		var ids []string
		if err := json.NewDecoder(r.Body).Decode(&ids); err != nil {
			return err
		}
		return ok(w, s.update(func(c *core.Config) error {
			m := map[string]*core.Rule{}
			for _, x := range c.Rules {
				m[x.ID] = x
			}
			var out []*core.Rule
			for _, id := range ids {
				if m[id] != nil {
					out = append(out, m[id])
					delete(m, id)
				}
			}
			for _, x := range c.Rules {
				if m[x.ID] != nil {
					out = append(out, x)
				}
			}
			c.Rules = out
			return nil
		}))
	})
	h("POST /api/filter", admin, func(w http.ResponseWriter, r *http.Request) error {
		var n core.Filter
		if err := json.NewDecoder(r.Body).Decode(&n); err != nil {
			return err
		}
		if err := n.Validate(); err != nil {
			return err
		}
		if n.ID == "" {
			n.ID = core.NewID()
		}
		err := s.update(func(c *core.Config) error {
			for i := range c.Filters {
				if c.Filters[i].ID == n.ID {
					c.Filters[i] = &n
					return nil
				}
			}
			c.Filters = append(c.Filters, &n)
			return nil
		})
		if err == nil {
			send(w, n)
		}
		return err
	})
	h("DELETE /api/filter/{id}", admin, func(w http.ResponseWriter, r *http.Request) error {
		id := r.PathValue("id")
		return ok(w, s.update(func(c *core.Config) error {
			for _, x := range c.Rules {
				if x.Target.Kind == "filter" && x.Target.ID == id {
					return errors.New(tr.T("ce filtre est utilisé par une règle : supprimez-la d'abord"))
				}
			}
			keep := []*core.Filter{}
			for _, x := range c.Filters {
				if x.ID != id {
					keep = append(keep, x)
				}
			}
			c.Filters = keep
			return nil
		}))
	})
	h("POST /api/profile", admin, func(w http.ResponseWriter, r *http.Request) error {
		var n core.Profile
		if err := json.NewDecoder(r.Body).Decode(&n); err != nil {
			return err
		}
		if n.Name = strings.TrimSpace(n.Name); len([]rune(n.Name)) > 40 {
			return errors.New(tr.T("nom de profil trop long (40 caractères au plus)"))
		}
		apps := []string{}
		for _, a := range n.Apps {
			if a = strings.TrimSpace(a); a != "" && len(a) < 1000 && len(apps) < 50 {
				apps = append(apps, a)
			}
		}
		n.Apps = apps
		created := n.ID == ""
		if created {
			n.ID = core.NewID()
		}
		err := s.update(func(c *core.Config) error {
			at := -1
			for i, p := range c.Profiles {
				if p.ID == n.ID {
					at = i
				} else if strings.EqualFold(p.Name, n.Name) {
					return errors.New(tr.T("un profil porte déjà ce nom"))
				}
			}
			switch {
			case at >= 0:
				c.Profiles[at] = n
			case created:
				c.Profiles = append(c.Profiles, n)
			default:
				return errors.New(tr.T("ce profil n'existe plus"))
			}
			return nil
		})
		if err == nil {
			send(w, n)
		}
		return err
	})
	// Les règles propres au profil partent avec lui : sans profil, elles agiraient tout le temps.
	h("DELETE /api/profile/{id}", admin, func(w http.ResponseWriter, r *http.Request) error {
		id := r.PathValue("id")
		return ok(w, s.update(func(c *core.Config) error {
			keep, gone := []*core.Rule{}, map[string]bool{}
			for _, x := range c.Rules {
				left := []string{}
				for _, p := range x.Profiles {
					if p != id {
						left = append(left, p)
					}
				}
				if len(x.Profiles) > 0 && len(left) == 0 {
					gone[x.ID] = true
					continue
				}
				x.Profiles = left
				keep = append(keep, x)
			}
			for _, x := range keep {
				if x.OnQuota != "" && gone[x.OnQuota] {
					return fmt.Errorf(tr.T("la règle « %s » dépend de ce quota : modifiez-la ou supprimez-la d'abord"), x.Name)
				}
			}
			ps := []core.Profile{}
			for _, p := range c.Profiles {
				if p.ID != id {
					ps = append(ps, p)
				}
			}
			c.Rules, c.Profiles = keep, ps
			if c.Settings.Profile == id {
				c.Settings.Profile = ""
			}
			return nil
		}))
	})
	h("POST /api/update/check", admin, func(w http.ResponseWriter, r *http.Request) error {
		v, err := s.checkUpdate(r.Context())
		if err != nil {
			return err
		}
		if v != "" { // vue dans l'interface : inutile de la notifier ensuite
			s.update(func(c *core.Config) error { c.Settings.UpdateTold, c.Settings.UpdateSkip = v, ""; return nil })
		}
		send(w, map[string]string{"latest": v})
		return nil
	})
	h("POST /api/update/open", admin, func(w http.ResponseWriter, r *http.Request) error {
		s.OpenUpdate()
		return ok(w, nil)
	})
	h("POST /api/tags", admin, func(w http.ResponseWriter, r *http.Request) error {
		var b struct {
			App  string
			Tags []string
		}
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
			return err
		}
		return ok(w, s.update(func(c *core.Config) error {
			if len(b.Tags) == 0 {
				delete(c.Tags, b.App)
			} else {
				c.Tags[b.App] = b.Tags
			}
			return nil
		}))
	})
	h("POST /api/settings", admin, func(w http.ResponseWriter, r *http.Request) error {
		x, _ := s.who(r, local)
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return err
		}
		var auto struct{ Autostart *bool }
		json.Unmarshal(body, &auto)
		if auto.Autostart != nil && s.Autostart != nil && x.local {
			if _, err := s.Autostart(auto.Autostart); err != nil {
				return err
			}
		}
		var pick struct{ Profile *string }
		json.Unmarshal(body, &pick)
		err = s.update(func(c *core.Config) error {
			o := c.Settings
			if pick.Profile != nil {
				s.choose(c, *pick.Profile)
			}
			if err := json.Unmarshal(body, &c.Settings); err != nil {
				return err
			}
			n := c.Settings
			if !x.local && (n.Remote != o.Remote || n.RemotePort != o.RemotePort) {
				return errors.New(tr.T("l'accès à distance se règle depuis le PC lui-même"))
			}
			if n.Language != "" && n.Language != "fr" && n.Language != "en" {
				return errors.New(tr.T("langue inconnue"))
			}
			if n.Updates != "" && n.Updates != "on" && n.Updates != "off" {
				return errors.New(tr.T("réglage inconnu"))
			}
			if n.RemotePort < 1024 || n.RemotePort > 65535 {
				return errors.New(tr.T("le port doit être compris entre 1024 et 65535"))
			}
			if n.Remote && len(c.Users) == 0 {
				return errors.New(tr.T("créez d'abord un compte pour l'accès à distance"))
			}
			if n.AskTimeout < 5 || n.AskTimeout > 120 {
				return errors.New(tr.T("le délai de réponse doit être compris entre 5 et 120 secondes"))
			}
			return nil
		})
		if err == nil {
			s.ApplyRemote()
		}
		return ok(w, err)
	})
	h("POST /api/user", admin, func(w http.ResponseWriter, r *http.Request) error {
		x, _ := s.who(r, local)
		var b struct {
			Name, Password, Role string
			Delete               bool
		}
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
			return err
		}
		if !x.local {
			return errors.New(tr.T("les comptes se gèrent depuis le PC lui-même"))
		}
		b.Name = strings.TrimSpace(b.Name)
		if !b.Delete && (b.Name == "" || len(b.Password) < 8 || b.Role != admin && b.Role != viewer) {
			return errors.New(tr.T("il faut un nom et un mot de passe d'au moins 8 caractères"))
		}
		err := s.update(func(c *core.Config) error {
			keep := []core.User{}
			for _, u := range c.Users {
				if u.Name != b.Name {
					keep = append(keep, u)
				}
			}
			if !b.Delete {
				keep = append(keep, core.User{Name: b.Name, Role: b.Role, Hash: hash(b.Password, rnd()[:32])})
			}
			c.Users = keep
			if len(keep) == 0 {
				c.Settings.Remote = false
			}
			return nil
		})
		if err == nil {
			s.mu.Lock()
			for k, x := range s.sess {
				if !x.local && x.user == b.Name {
					delete(s.sess, k)
				}
			}
			s.mu.Unlock()
			s.ApplyRemote()
		}
		return ok(w, err)
	})
	h("POST /api/answer", admin, func(w http.ResponseWriter, r *http.Request) error {
		var b struct {
			ID, Scope string // once, session, always, host
			Allow     bool
		}
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
			return err
		}
		p, found := s.Eng.PendingByID(b.ID)
		if !found {
			return errors.New(tr.T("cette demande a expiré"))
		}
		if b.Scope == "always" || b.Scope == "host" {
			act := "deny"
			if b.Allow {
				act = "allow"
			}
			rule := &core.Rule{ID: core.NewID(), Kind: "block", Enabled: true, Dir: "both", Action: act, Name: p.Name, Target: core.Target{Kind: "app", ID: p.App}}
			err := s.update(func(c *core.Config) error {
				if b.Scope == "host" {
					cond := core.Cond{Field: "ip", Value: p.IP}
					if p.Host != p.IP {
						cond = core.Cond{Field: "domain", Value: p.Host}
					}
					f := &core.Filter{ID: core.NewID(), Name: fmt.Sprintf(tr.T("%s vers %s"), p.Name, p.Host), Match: "all", Conds: []core.Cond{{Field: "app", Value: p.App}, cond}}
					c.Filters = append(c.Filters, f)
					rule.Name, rule.Target = f.Name, core.Target{Kind: "filter", ID: f.ID}
				}
				c.Rules = append([]*core.Rule{rule}, c.Rules...)
				return nil
			})
			if err != nil {
				return err
			}
		}
		s.Eng.Answer(b.ID, b.Allow, b.Scope == "session" || b.Scope == "always")
		return ok(w, nil)
	})
	h("POST /api/cut", admin, func(w http.ResponseWriter, r *http.Request) error {
		var b struct {
			ID  uint64
			App string
		}
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
			return err
		}
		n := s.Eng.Cut(b.ID, b.App)
		if n == 0 {
			return errors.New(tr.T("aucune connexion n'a pu être coupée"))
		}
		send(w, map[string]int{"cut": n})
		return nil
	})
	h("POST /api/quota/{id}/reset", admin, func(w http.ResponseWriter, r *http.Request) error {
		s.Eng.ResetQuota(r.PathValue("id"))
		return ok(w, nil)
	})
	h("POST /api/clear", admin, func(w http.ResponseWriter, r *http.Request) error { return ok(w, s.St.Clear()) })
	h("POST /api/import", admin, func(w http.ResponseWriter, r *http.Request) error {
		var n core.Config
		if err := json.NewDecoder(r.Body).Decode(&n); err != nil {
			return errors.New(tr.T("ce fichier n'est pas un export de Vanne"))
		}
		for _, x := range n.Rules {
			if x == nil || x.ID == "" {
				return errors.New(tr.T("règle sans identifiant dans le fichier"))
			}
			if err := x.Validate(); err != nil {
				return err
			}
		}
		for _, x := range n.Filters {
			if x == nil || x.ID == "" {
				return errors.New(tr.T("filtre sans identifiant dans le fichier"))
			}
			if err := x.Validate(); err != nil {
				return err
			}
		}
		return ok(w, s.update(func(c *core.Config) error {
			c.Rules, c.Filters, c.Tags, c.Profiles, c.Settings.Profile = n.Rules, n.Filters, n.Tags, n.Profiles, ""
			if c.Profiles == nil {
				c.Profiles = []core.Profile{}
			}
			if c.Rules == nil {
				c.Rules = []*core.Rule{}
			}
			if c.Filters == nil {
				c.Filters = []*core.Filter{}
			}
			return nil
		}))
	})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if local { // barre la route au « DNS rebinding » depuis une page web
			host, _, _ := net.SplitHostPort(r.Host)
			if host != "127.0.0.1" {
				http.Error(w, tr.T("hôte refusé"), 403)
				return
			}
		}
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		mux.ServeHTTP(w, r)
	})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var b struct{ Name, Password string }
	json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b)
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	s.mu.Lock()
	f := s.fails[ip]
	users := s.cfg.Users
	if time.Now().Before(f.until) {
		s.mu.Unlock()
		jsonError(w, tr.T("Trop d'essais. Réessayez dans une minute."), 429)
		return
	}
	f.n++ // compté avant la vérification, pour que des essais simultanés comptent aussi
	if f.n >= 5 {
		f = fail{0, time.Now().Add(time.Minute)}
	}
	s.fails[ip] = f
	s.mu.Unlock()
	good := false
	role := ""
	h := "0$0"
	for _, u := range users {
		if u.Name == b.Name {
			h, role = u.Hash, u.Role
		}
	}
	good = check(b.Password, h) && role != ""
	if !good {
		jsonError(w, tr.T("Nom ou mot de passe incorrect."), 401)
		return
	}
	s.mu.Lock()
	delete(s.fails, ip)
	s.mu.Unlock()
	s.newSession(w, b.Name, role, false)
	send(w, map[string]bool{"ok": true})
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) error {
	fl, ok := w.(http.Flusher)
	if !ok {
		return errors.New(tr.T("flux non pris en charge"))
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		s.mu.Lock()
		v := s.ver
		s.mu.Unlock()
		b, _ := json.Marshal(struct {
			*core.Snapshot
			Ver int `json:"ver"`
		}{s.Eng.Snapshot(), v})
		if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
			return nil
		}
		fl.Flush()
		select {
		case <-r.Context().Done():
			return nil
		case <-t.C:
		}
	}
}

func whois(w http.ResponseWriter, r *http.Request) error {
	a, err := netip.ParseAddr(r.FormValue("ip"))
	if err != nil {
		return errors.New(tr.T("adresse invalide"))
	}
	out := map[string]any{}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	if n, _ := net.DefaultResolver.LookupAddr(ctx, a.String()); len(n) > 0 {
		out["reverse"] = strings.TrimSuffix(n[0], ".")
	}
	if a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsMulticast() || a.IsLoopback() {
		out["name"] = tr.T("Réseau local")
		send(w, out)
		return nil
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", "https://rdap.org/ip/"+a.String(), nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return errors.New(tr.T("annuaire RDAP injoignable"))
	}
	defer res.Body.Close()
	var d struct {
		Name, Country, StartAddress, EndAddress string
		Entities                                []struct {
			Roles      []string
			VcardArray []any
		}
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&d) != nil {
		return errors.New(tr.T("aucune fiche pour cette adresse"))
	}
	out["name"], out["country"], out["range"] = d.Name, d.Country, d.StartAddress+" – "+d.EndAddress
	for _, e := range d.Entities {
		if len(e.VcardArray) < 2 {
			continue
		}
		props, _ := e.VcardArray[1].([]any)
		for _, p := range props {
			if q, _ := p.([]any); len(q) > 3 && q[0] == "fn" && out["org"] == nil {
				out["org"] = q[3]
			}
		}
	}
	send(w, out)
	return nil
}

// ApplyRemote ouvre ou ferme l'accès à distance (HTTPS, certificat propre à ce PC).
func (s *Server) ApplyRemote() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.remote != nil {
		s.remote.Close()
		s.remote = nil
	}
	s.remErr = ""
	set := s.cfg.Settings
	if !set.Remote || len(s.cfg.Users) == 0 {
		return
	}
	cert, err := s.cert()
	if err == nil {
		var ln net.Listener
		ln, err = tls.Listen("tcp", ":"+strconv.Itoa(set.RemotePort), &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
		if err == nil {
			s.remote = &http.Server{Handler: s.Handler(false), ReadHeaderTimeout: 10 * time.Second}
			go s.remote.Serve(ln)
		}
	}
	if err != nil {
		s.remErr = fmt.Sprintf(tr.T("Accès à distance : %v"), err)
	}
}

func (s *Server) cert() (tls.Certificate, error) {
	cp, kp := filepath.Join(s.Dir, "cert.pem"), filepath.Join(s.Dir, "key.pem")
	if c, err := tls.LoadX509KeyPair(cp, kp); err == nil {
		return c, nil
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	host, _ := os.Hostname()
	n, _ := rand.Int(rand.Reader, big.NewInt(1<<62))
	t := &x509.Certificate{SerialNumber: n, Subject: pkix.Name{CommonName: "Vanne " + host}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().AddDate(10, 0, 0),
		DNSNames: []string{host}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, t, t, &k.PublicKey, k)
	if err != nil {
		return tls.Certificate{}, err
	}
	kb, _ := x509.MarshalPKCS8PrivateKey(k)
	c, kk := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kb})
	if err := os.WriteFile(kp, kk, 0o600); err != nil {
		return tls.Certificate{}, err
	}
	if err := os.WriteFile(cp, c, 0o600); err != nil {
		return tls.Certificate{}, err
	}
	return tls.X509KeyPair(c, kk)
}
