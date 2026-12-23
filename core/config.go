// Copyright (C) 2026 Les auteurs de Vanne
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"vanne/tr"
)

const (
	Down = 0
	Up   = 1
)

type Target struct {
	Kind string `json:"kind"` // all, app, filter, tag
	ID   string `json:"id,omitempty"`
}

type Slot struct {
	Days []int  `json:"days"` // 1=lundi … 7=dimanche
	From string `json:"from"`
	To   string `json:"to"`
}

type Rule struct {
	ID       string     `json:"id"`
	Name     string     `json:"name,omitempty"`
	Kind     string     `json:"kind"` // limit, priority, block, quota
	Enabled  bool       `json:"enabled"`
	Target   Target     `json:"target"`
	Dir      string     `json:"dir,omitempty"`   // limit/quota : down, up, both ; block : in, out, both
	Rate     int64      `json:"rate,omitempty"`  // octets/s
	Scope    string     `json:"scope,omitempty"` // shared, app, conn
	Level    int        `json:"level"`           // 0 critique … 4 arrière-plan
	Action   string     `json:"action,omitempty"`
	Bytes    int64      `json:"bytes,omitempty"`
	Period   string     `json:"period,omitempty"` // hour, day, week, month, once
	StartDay int        `json:"startDay,omitempty"`
	OnReach  string     `json:"onReach,omitempty"` // notify, block, limit
	Schedule []Slot     `json:"schedule,omitempty"`
	Expires  *time.Time `json:"expires,omitempty"`
	OnQuota  string     `json:"onQuota,omitempty"`  // active seulement une fois ce quota atteint
	Profiles []string   `json:"profiles,omitempty"` // vide : dans tous les profils ; sinon remplace la même règle générale
	Temp     bool       `json:"temp,omitempty"`     // réglage temporaire : remplace les autres, puis disparaît
}

// Profile regroupe des règles qui n'agissent que lorsqu'il est choisi (Settings.Profile).
type Profile struct {
	ID   string   `json:"id"`
	Name string   `json:"name"`
	Apps []string `json:"apps,omitempty"` // applications qui choisissent ce profil en démarrant
}

// MatchProcess compare un processus à une entrée de Profile.Apps : nom de fichier (jeu.exe) ou
// chemin complet, * admis.
func MatchProcess(pat, name string, path func() string) bool {
	pat, name = strings.ToLower(strings.TrimSpace(pat)), strings.ToLower(name)
	base := pat[strings.LastIndexAny(pat, `\/`)+1:]
	if pat == "" || !wild(base, name) {
		return false
	}
	if base == pat {
		return true
	}
	p := strings.ToLower(path())
	return p == "" || wild(pat, p) // chemin refusé par Windows : le nom suffit
}

type Cond struct {
	Field string `json:"field"`
	Value string `json:"value"`
	Not   bool   `json:"not,omitempty"`
}

type Filter struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Match string `json:"match"` // all, any
	Conds []Cond `json:"conds"`
}

type User struct {
	Name string `json:"name"`
	Hash string `json:"hash,omitempty"`
	Role string `json:"role"` // admin, viewer
}

type Settings struct {
	Paused        bool   `json:"paused"`
	DefaultAction string `json:"defaultAction"` // allow, ask, deny
	AskIncoming   bool   `json:"askIncoming"`
	AskTimeout    int    `json:"askTimeout"`
	AskFallback   string `json:"askFallback"` // allow, deny
	CapDown       int64  `json:"capDown"`     // octets/s, 0 = estimation automatique
	CapUp         int64  `json:"capUp"`
	Units         string `json:"units"` // bytes, bits
	StatsDays     int    `json:"statsDays"`
	LogDays       int    `json:"logDays"`
	Language      string `json:"language"` // "" (celle de Windows), fr, en
	Remote        bool   `json:"remote"`
	RemotePort    int    `json:"remotePort"`
	Profile       string `json:"profile"`              // profil choisi, "" = aucun
	Updates       string `json:"updates"`              // recherche de mise à jour : "" (pas encore demandé), on, off
	UpdateSkip    string `json:"updateSkip,omitempty"` // version que l'utilisateur a écartée
	UpdateTold    string `json:"updateTold,omitempty"` // version déjà annoncée par une notification
}

type Config struct {
	Rules    []*Rule             `json:"rules"`
	Filters  []*Filter           `json:"filters"`
	Profiles []Profile           `json:"profiles"`
	Tags     map[string][]string `json:"tags"`
	Users    []User              `json:"users"`
	Settings Settings            `json:"settings"`
}

func DefaultConfig() *Config {
	return &Config{Rules: []*Rule{}, Users: []User{}, Profiles: []Profile{}, Tags: map[string][]string{},
		Filters: []*Filter{
			{ID: "internet", Name: "Internet", Match: "all", Conds: []Cond{{Field: "zone", Value: "internet"}}},
			{ID: "lan", Name: tr.T("Réseau local"), Match: "all", Conds: []Cond{{Field: "zone", Value: "lan"}}},
		},
		Settings: Settings{DefaultAction: "allow", AskTimeout: 20, AskFallback: "allow", Units: "bytes",
			StatsDays: 90, LogDays: 30, RemotePort: 47811}}
}

func NewID() string {
	b := make([]byte, 6)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func oneOf(s string, l ...string) bool {
	for _, x := range l {
		if s == x {
			return true
		}
	}
	return false
}

func hhmm(s string) (int, error) {
	t, err := time.Parse("15:04", s)
	return t.Hour()*60 + t.Minute(), err
}

func (r *Rule) Validate() error {
	if !oneOf(r.Target.Kind, "all", "app", "filter", "tag") || r.Target.Kind != "all" && r.Target.ID == "" {
		return errors.New(tr.T("cible de règle invalide"))
	}
	switch r.Kind {
	case "limit":
		if r.Scope == "" {
			r.Scope = "shared"
		}
		if r.Rate < 100 || !oneOf(r.Dir, "down", "up", "both") || !oneOf(r.Scope, "shared", "app", "conn") {
			return errors.New(tr.T("limite invalide : le débit minimal est de 100 octets/s"))
		}
	case "priority":
		if r.Level < 0 || r.Level > 4 {
			return errors.New(tr.T("niveau de priorité invalide"))
		}
	case "block":
		if !oneOf(r.Dir, "in", "out", "both") || !oneOf(r.Action, "allow", "deny", "ask") {
			return errors.New(tr.T("règle de pare-feu invalide"))
		}
	case "quota":
		if r.Bytes <= 0 || !oneOf(r.Dir, "down", "up", "both") || !oneOf(r.Period, "hour", "day", "week", "month", "once") ||
			!oneOf(r.OnReach, "notify", "block", "limit") || r.OnReach == "limit" && r.Rate < 100 {
			return errors.New(tr.T("quota invalide"))
		}
	default:
		return errors.New(tr.T("type de règle inconnu"))
	}
	if r.Temp && (r.Expires == nil || r.Kind == "quota") {
		return errors.New(tr.T("un réglage temporaire doit avoir une fin"))
	}
	for _, s := range r.Schedule {
		if _, err := hhmm(s.From); err != nil {
			return errors.New(tr.T("heure de début invalide"))
		}
		if _, err := hhmm(s.To); err != nil {
			return errors.New(tr.T("heure de fin invalide"))
		}
	}
	return nil
}

// CheckProfiles refuse une règle liée à un profil disparu : elle ne s'activerait plus jamais.
func (c *Config) CheckProfiles() error {
	have := map[string]bool{"": true}
	for _, p := range c.Profiles {
		if p.ID == "" || strings.TrimSpace(p.Name) == "" {
			return errors.New(tr.T("donnez un nom au profil"))
		}
		have[p.ID] = true
	}
	for _, r := range c.Rules {
		for _, id := range r.Profiles {
			if id == "" || !have[id] {
				return fmt.Errorf(tr.T("la règle « %s » dépend d'un profil qui n'existe plus"), r.Name)
			}
		}
	}
	if !have[c.Settings.Profile] {
		return errors.New(tr.T("ce profil n'existe plus"))
	}
	return nil
}

func (r *Rule) inProfile(id string) bool { return len(r.Profiles) == 0 || oneOf(id, r.Profiles...) }

// scheduled dit si la règle est active à cet instant. Une plage qui finit avant de
// commencer (22:00 → 06:00) se poursuit le lendemain matin.
func (r *Rule) scheduled(now time.Time) bool {
	if r.Expires != nil && now.After(*r.Expires) {
		return false
	}
	if len(r.Schedule) == 0 {
		return true
	}
	day := func(t time.Time) int { return (int(t.Weekday())+6)%7 + 1 }
	has := func(l []int, d int) bool {
		for _, x := range l {
			if x == d {
				return true
			}
		}
		return len(l) == 0
	}
	m, today, yest := now.Hour()*60+now.Minute(), day(now), day(now.AddDate(0, 0, -1))
	for _, s := range r.Schedule {
		f, _ := hhmm(s.From)
		t, _ := hhmm(s.To)
		if f < t && has(s.Days, today) && m >= f && m < t {
			return true
		}
		if f >= t && (has(s.Days, today) && m >= f || has(s.Days, yest) && m < t) {
			return true
		}
	}
	return false
}

// periodStart renvoie le début de la période de quota en cours.
func (r *Rule) periodStart(now time.Time) time.Time {
	y, m, d := now.Date()
	l := now.Location()
	switch r.Period {
	case "hour":
		return time.Date(y, m, d, now.Hour(), 0, 0, 0, l)
	case "day":
		return time.Date(y, m, d, 0, 0, 0, 0, l)
	case "week":
		return time.Date(y, m, d-(int(now.Weekday())+6)%7, 0, 0, 0, 0, l)
	case "month":
		at := func(y int, m time.Month) time.Time {
			last := time.Date(y, m+1, 0, 0, 0, 0, 0, l).Day()
			return time.Date(y, m, min(max(r.StartDay, 1), last), 0, 0, 0, 0, l)
		}
		s := at(y, m)
		if now.Before(s) {
			p := time.Date(y, m-1, 1, 0, 0, 0, 0, l)
			s = at(p.Year(), p.Month())
		}
		return s
	}
	return time.Time{}
}

type matcher func(*Flow) bool

func wild(pat, s string) bool {
	// Étoiles seulement, insensible à la casse.
	parts := strings.Split(pat, "*")
	if len(parts) == 1 {
		return pat == s
	}
	if !strings.HasPrefix(s, parts[0]) {
		return false
	}
	s = s[len(parts[0]):]
	for _, p := range parts[1 : len(parts)-1] {
		i := strings.Index(s, p)
		if i < 0 {
			return false
		}
		s = s[i+len(p):]
	}
	return strings.HasSuffix(s, parts[len(parts)-1])
}

func matchDomain(pat, d string) bool {
	if d == "" {
		return false
	}
	return wild(pat, d) || !strings.Contains(pat, "*") && strings.HasSuffix(d, "."+pat)
}

func compileCond(c Cond, tags map[string][]string) (matcher, error) {
	var vals []string
	for _, v := range strings.Split(c.Value, ",") {
		if v = strings.ToLower(strings.TrimSpace(v)); v != "" {
			vals = append(vals, v)
		}
	}
	if len(vals) == 0 {
		return nil, fmt.Errorf(tr.T("condition « %s » vide"), c.Field)
	}
	any := func(f func(v string, fl *Flow) bool) matcher {
		return func(fl *Flow) bool {
			for _, v := range vals {
				if f(v, fl) {
					return true
				}
			}
			return false
		}
	}
	var m matcher
	switch c.Field {
	case "app":
		m = any(func(v string, f *Flow) bool {
			a := f.App
			return wild(v, strings.ToLower(a.Name)) || wild(v, strings.ToLower(a.Path)) || wild(v, strings.ToLower(a.File())) || v == a.Key
		})
	case "service":
		m = any(func(v string, f *Flow) bool { return wild(v, strings.ToLower(f.App.Service)) })
	case "user":
		m = any(func(v string, f *Flow) bool {
			u := strings.ToLower(f.User)
			return wild(v, u) || strings.HasSuffix(u, `\`+v)
		})
	case "domain":
		m = any(func(v string, f *Flow) bool { return matchDomain(v, f.Domain) })
	case "tag":
		m = any(func(v string, f *Flow) bool { return hasTag(tags, f.App.Key, v) })
	case "proto", "dir", "zone":
		ok := map[string][]string{"proto": {"tcp", "udp"}, "dir": {"in", "out"}, "zone": {"lan", "internet"}}[c.Field]
		for _, v := range vals {
			if !oneOf(v, ok...) {
				return nil, fmt.Errorf(tr.T("valeur « %s » invalide (attendu : %s)"), v, strings.Join(ok, tr.T(" ou ")))
			}
		}
		field := c.Field
		m = any(func(v string, f *Flow) bool {
			switch field {
			case "proto":
				return v == f.ProtoName()
			case "dir":
				return (v == "in") == f.Incoming
			}
			return v == f.Zone
		})
	case "ip":
		var pre []netip.Prefix
		var rng [][2]netip.Addr
		for _, v := range vals {
			if a, b, ok := strings.Cut(v, "-"); ok {
				x, e1 := netip.ParseAddr(strings.TrimSpace(a))
				y, e2 := netip.ParseAddr(strings.TrimSpace(b))
				if e1 != nil || e2 != nil {
					return nil, fmt.Errorf(tr.T("plage d'adresses « %s » invalide"), v)
				}
				rng = append(rng, [2]netip.Addr{x, y})
			} else if p, err := netip.ParsePrefix(v); err == nil {
				pre = append(pre, p)
			} else if a, err := netip.ParseAddr(v); err == nil {
				pre = append(pre, netip.PrefixFrom(a, a.BitLen()))
			} else {
				return nil, fmt.Errorf(tr.T("adresse « %s » invalide"), v)
			}
		}
		m = func(f *Flow) bool {
			a := f.Key.Remote.Addr()
			for _, p := range pre {
				if p.Contains(a) {
					return true
				}
			}
			for _, r := range rng {
				if a.BitLen() == r[0].BitLen() && a.Compare(r[0]) >= 0 && a.Compare(r[1]) <= 0 {
					return true
				}
			}
			return false
		}
	case "lport", "rport", "pid":
		var rng [][2]uint64
		for _, v := range vals {
			a, b, two := strings.Cut(v, "-")
			if !two {
				b = a
			}
			x, e1 := strconv.ParseUint(strings.TrimSpace(a), 10, 32)
			y, e2 := strconv.ParseUint(strings.TrimSpace(b), 10, 32)
			if e1 != nil || e2 != nil {
				return nil, fmt.Errorf(tr.T("nombre « %s » invalide"), v)
			}
			rng = append(rng, [2]uint64{x, y})
		}
		field := c.Field
		m = func(f *Flow) bool {
			n := uint64(f.PID)
			if field == "lport" {
				n = uint64(f.Key.Local.Port())
			} else if field == "rport" {
				n = uint64(f.Key.Remote.Port())
			}
			for _, r := range rng {
				if n >= r[0] && n <= r[1] {
					return true
				}
			}
			return false
		}
	default:
		return nil, fmt.Errorf(tr.T("champ « %s » inconnu"), c.Field)
	}
	if c.Not {
		in := m
		m = func(f *Flow) bool { return !in(f) }
	}
	return m, nil
}

func hasTag(tags map[string][]string, app, tag string) bool {
	for _, t := range tags[app] {
		if strings.EqualFold(t, tag) {
			return true
		}
	}
	return false
}

func (f *Filter) compile(tags map[string][]string) (matcher, error) {
	if len(f.Conds) == 0 {
		return nil, errors.New(tr.T("un filtre doit avoir au moins une condition"))
	}
	var ms []matcher
	for _, c := range f.Conds {
		m, err := compileCond(c, tags)
		if err != nil {
			return nil, err
		}
		ms = append(ms, m)
	}
	anyOf := f.Match == "any"
	return func(fl *Flow) bool {
		for _, m := range ms {
			if m(fl) == anyOf {
				return anyOf
			}
		}
		return !anyOf
	}, nil
}

func (f *Filter) Validate() error {
	if strings.TrimSpace(f.Name) == "" {
		return errors.New(tr.T("donnez un nom au filtre"))
	}
	_, err := f.compile(nil)
	return err
}
