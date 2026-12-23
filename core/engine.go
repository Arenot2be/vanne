// Copyright (C) 2026 Les auteurs de Vanne
// SPDX-License-Identifier: GPL-3.0-only

// Package core : moteur de Vanne. Identifie les flux, applique les règles, mesure le trafic.
package core

import (
	"fmt"
	"net/netip"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"vanne/tr"
)

type App struct {
	Key     string `json:"key"`
	Name    string `json:"name"`
	Path    string `json:"path"`
	Service string `json:"service,omitempty"`

	essential bool
	cur       [2]int64
	Rate      [2]float64 `json:"rate"`
	Sess      [2]int64   `json:"sess"`
	hist      [][2]float32
	last      time.Time
}

func (a *App) File() string { return path.Base(strings.ReplaceAll(a.Path, `\`, "/")) }

type ProcInfo struct {
	Path, Name, Service, User string
	Essential                 bool // DNS, DHCP, Vanne : jamais bloqués par l'action par défaut
}

// Resolver relie sockets et processus ; fourni par la couche système.
type Resolver interface {
	Owner(proto uint8, local, remote netip.AddrPort) (pid uint32, ok bool)
	Proc(pid uint32) ProcInfo
}

type FlowKey struct {
	Proto         uint8
	Local, Remote netip.AddrPort
}

const (
	vAllow = iota
	vDeny
	vAsk
)

type Flow struct {
	Key      FlowKey
	ID       uint64
	App      *App
	PID      uint32
	User     string
	Domain   string
	Zone     string
	Incoming bool
	Start    time.Time

	last     time.Time
	bytes    [2]int64
	cur      [2]int64
	rate     [2]float64
	ver      uint64
	verdict  int
	override int // -1 : aucun
	why      string
	class    int
	lims     [2][]*limiter
	quotas   [2][]*rt
	held     []*Packet
	hello    []byte
	sniTries int
	tries    int
	nextTry  time.Time
	closing  bool
	logged   bool
	lastOut  [2]time.Time
	waiting  [2]int // paquets retenus, pas encore remis au pilote
	drops    int64

	scale [2]int // option « window scale » vue dans le SYN de chaque sens
	syns  [2]bool
	grace time.Time // laisse arriver ce qui était en route quand la limite est posée
}

// scaled donne le facteur de la fenêtre TCP annoncée dans le sens d, connu si les deux SYN
// ont été vus.
func (f *Flow) scaled(d int) (int, bool) {
	if !f.syns[0] || !f.syns[1] {
		return 0, false
	}
	if f.scale[0] < 0 || f.scale[1] < 0 {
		return 0, true
	}
	return f.scale[d], true
}

func (f *Flow) ProtoName() string {
	if f.Key.Proto == TCP {
		return "tcp"
	}
	return "udp"
}

func (f *Flow) host() string {
	if f.Domain != "" {
		return f.Domain
	}
	return f.Key.Remote.Addr().String()
}

type rt struct {
	*Rule
	match   matcher
	lims    map[string]*limiter
	active  bool
	used    int64
	start   time.Time
	reached bool
}

func (r *rt) limiterFor(f *Flow) *limiter {
	k := ""
	switch r.Scope {
	case "app":
		k = f.App.Key
	case "conn":
		k = "#" + f.Key.Local.String() + f.Key.Remote.String() + f.ProtoName()
	}
	l := r.lims[k]
	if l == nil {
		l = &limiter{}
		r.lims[k] = l
	}
	l.rate = float64(r.Rate)
	return l
}

type Pending struct {
	ID     string    `json:"id"`
	App    string    `json:"app"`
	Name   string    `json:"name"`
	Path   string    `json:"path"`
	Host   string    `json:"host"`
	IP     string    `json:"ip"`
	Port   uint16    `json:"port"`
	Proto  string    `json:"proto"`
	In     bool      `json:"in"`
	Since  time.Time `json:"since"`
	Expire time.Time `json:"expire"`
	key    string
	flows  []*Flow
}

type LogEntry struct {
	Time   int64  `json:"time"`
	App    string `json:"app"`
	Name   string `json:"name"`
	Host   string `json:"host"`
	Remote string `json:"remote"`
	Proto  string `json:"proto"`
	In     bool   `json:"in"`
	Denied bool   `json:"denied"`
	Why    string `json:"why"`
	Down   int64  `json:"down"`
	Up     int64  `json:"up"`
	Secs   int64  `json:"secs"`
}

type UseKey struct{ App, Zone, Host string }

// Sink reçoit ce qui doit être conservé sur disque.
type Sink interface {
	Usage(t time.Time, m map[UseKey][2]int64, apps map[string]App)
	Conns([]LogEntry)
	SaveQuota(id string, start time.Time, used int64)
	LoadQuota(id string) (start time.Time, used int64)
}

type Action uint8

const (
	Pass Action = iota
	Hold        // retenu : le moteur l'enverra plus tard par Send
	Drop
)

type portKey struct {
	proto uint8
	port  uint16
}

const maxHist = 300

type Engine struct {
	Send   func([]*Packet)
	Notify func(title, text string)
	OnAsk  func()
	Abort  func(local, remote netip.AddrPort) bool // ferme une connexion TCP dans Windows
	OnProc func()                                  // un processus d'une application bloquée vient d'apparaître
	res    Resolver
	sink   Sink

	mu       sync.Mutex
	flows    map[FlowKey]*Flow
	apps     map[string]*App
	exact    map[FlowKey]uint32
	ports    map[portKey]uint32
	pids     map[uint32]*App
	refused  map[string]time.Time
	declined map[string]time.Time // réponses « refuser » ponctuelles, voir declinedFor
	names    names
	rules    []*rt
	set      Settings
	tags     map[string][]string
	ver      uint64
	nextID   uint64
	hasPrio  bool
	need     bool
	prio     prio
	pending  []*Pending
	sessions map[string]int
	queue    pq
	seq      uint64
	wake     chan struct{}
	stop     chan struct{}
	stopOnce sync.Once
	usage    map[UseKey][2]int64
	logs     []LogEntry
	total    [2]float64
	hist     [][2]float32
	lastTick time.Time
	flushed  time.Time
	sniffing bool
	err      string
}

func New(res Resolver, sink Sink) *Engine {
	e := &Engine{res: res, sink: sink, flows: map[FlowKey]*Flow{}, apps: map[string]*App{}, exact: map[FlowKey]uint32{},
		ports: map[portKey]uint32{}, names: names{map[netip.Addr]nameEntry{}}, sessions: map[string]int{},
		wake: make(chan struct{}, 1), stop: make(chan struct{}), usage: map[UseKey][2]int64{},
		Send: func([]*Packet) {}, Notify: func(string, string) {}, OnAsk: func() {}, OnProc: func() {},
		pids: map[uint32]*App{}, refused: map[string]time.Time{}, declined: map[string]time.Time{}, ver: 1}
	e.lastTick, e.flushed = time.Now(), time.Now()
	return e
}

func (e *Engine) Run() {
	go e.releaseLoop()
	go func() {
		t := time.NewTicker(100 * time.Millisecond)
		defer t.Stop()
		n := 0
		for {
			select {
			case <-e.stop:
				return
			case <-t.C:
			}
			e.mu.Lock()
			if e.hasPrio {
				e.prio.adjust([2]int64{e.set.CapDown, e.set.CapUp}, 0.1)
			}
			e.mu.Unlock()
			if n++; n%10 == 0 {
				e.tick(time.Now())
			}
		}
	}()
}

func (e *Engine) Close() {
	e.stopOnce.Do(func() { close(e.stop) })
	e.Drain()
	e.mu.Lock()
	for _, f := range e.flows {
		e.logFlow(f)
	}
	fl := e.takeFlush(time.Now())
	e.mu.Unlock()
	fl()
}

// SetConfig remplace les règles en conservant l'état des limites et quotas inchangés.
func (e *Engine) SetConfig(c *Config) error {
	filters := map[string]matcher{}
	for _, f := range c.Filters {
		m, err := f.compile(c.Tags)
		if err != nil {
			return fmt.Errorf(tr.T("filtre « %s » : %w"), f.Name, err)
		}
		filters[f.ID] = m
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	old := map[string]*rt{}
	for _, r := range e.rules {
		old[r.ID] = r
	}
	e.rules = nil
	for _, r := range c.Rules {
		cp := *r
		n := &rt{Rule: &cp, lims: map[string]*limiter{}}
		id, tags := r.Target.ID, c.Tags
		switch r.Target.Kind {
		case "all":
			n.match = func(*Flow) bool { return true }
		case "app":
			n.match = func(f *Flow) bool { return f.App.Key == id }
		case "tag":
			n.match = func(f *Flow) bool { return hasTag(tags, f.App.Key, id) }
		default:
			if n.match = filters[id]; n.match == nil {
				n.match = func(*Flow) bool { return false }
			}
		}
		if o := old[r.ID]; o != nil && o.Kind == r.Kind {
			n.used, n.start, n.reached = o.used, o.start, o.reached
			if o.Scope == r.Scope {
				n.lims = o.lims
			}
		} else if r.Kind == "quota" {
			n.start, n.used = e.sink.LoadQuota(r.ID)
		}
		e.rules = append(e.rules, n)
	}
	e.set, e.tags = c.Settings, c.Tags
	e.refresh(time.Now(), true)
	return nil
}

// refresh recalcule quelles règles sont actives (horaires, échéances, quotas).
func (e *Engine) refresh(now time.Time, force bool) (notes []string) {
	changed := force
	reached := map[string]bool{}
	for _, r := range e.rules {
		if r.Kind != "quota" {
			continue
		}
		if s := r.periodStart(now); r.start.Before(s) || r.start.IsZero() {
			if r.start = s; s.IsZero() {
				r.start = now
			}
			r.used = 0
		}
		on := r.Enabled && r.scheduled(now) && r.inProfile(e.set.Profile)
		hit := on && r.used >= r.Bytes
		if hit && !r.reached {
			notes = append(notes, r.Rule.Name)
		}
		if hit != r.reached || on != r.active {
			changed = true
		}
		r.reached, r.active = hit, on
		reached[r.ID] = hit
	}
	e.hasPrio = false
	need := e.set.DefaultAction != "allow"
	on := map[*rt]bool{}
	type same struct {
		kind, dir string
		target    Target
	}
	// Un réglage temporaire remplace le même réglage du profil, qui remplace le réglage général.
	rank := func(r *rt) int {
		if r.Temp {
			return 2
		}
		return min(len(r.Profiles), 1)
	}
	top := map[same]int{}
	id := func(r *rt) same {
		if r.Kind == "priority" {
			return same{r.Kind, "", r.Target}
		}
		return same{r.Kind, r.Dir, r.Target}
	}
	for _, r := range e.rules {
		if r.Kind != "quota" {
			on[r] = r.Enabled && r.scheduled(now) && r.inProfile(e.set.Profile) && (r.OnQuota == "" || reached[r.OnQuota])
			if on[r] {
				top[id(r)] = max(top[id(r)], rank(r))
			}
		}
	}
	for _, r := range e.rules {
		if r.Kind == "quota" {
			need = need || r.reached && r.OnReach != "notify"
			continue
		}
		on := on[r] && rank(r) == top[id(r)]
		if on != r.active {
			r.active, changed = on, true
		}
		if on {
			need = true
			e.hasPrio = e.hasPrio || r.Kind == "priority"
		}
	}
	e.need = need && !e.set.Paused
	if changed {
		e.ver++
	}
	return
}

// NeedIntercept : faux tant qu'aucune règle n'agit. Le pilote se contente alors de copier
// les paquets, sans jamais les retarder.
func (e *Engine) NeedIntercept() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.need
}

func (e *Engine) SetMode(sniffing bool, err string) {
	e.mu.Lock()
	e.sniffing, e.err = sniffing, err
	e.mu.Unlock()
}

// SocketOpen et SocketClose sont alimentés par les événements du pilote.
func (e *Engine) SocketOpen(proto uint8, local, remote netip.AddrPort, pid uint32) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if a, _ := e.appOf(pid); e.pids[pid] != a {
		e.pids[pid] = a
		if e.appBlocked(a) {
			e.OnProc()
		}
	}
	if remote.Port() != 0 {
		e.exact[FlowKey{proto, local, remote}] = pid
		if f := e.flows[FlowKey{proto, local, remote}]; f != nil && f.PID != pid {
			if f.App.Path == "" || f.closing {
				e.attach(f, pid)
			}
		}
	}
	if proto == UDP || remote.Port() == 0 {
		e.ports[portKey{proto, local.Port()}] = pid
	}
}

func (e *Engine) SocketClose(proto uint8, local, remote netip.AddrPort, pid uint32) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if remote.Port() != 0 {
		delete(e.exact, FlowKey{proto, local, remote})
	}
	if k := (portKey{proto, local.Port()}); e.ports[k] == pid && remote.Port() == 0 {
		delete(e.ports, k)
	}
}

func (e *Engine) attach(f *Flow, pid uint32) {
	a, pi := e.appOf(pid)
	f.PID, f.App, f.User, f.ver = pid, a, pi.User, 0
	e.pids[pid] = a
}

func (e *Engine) appOf(pid uint32) (*App, ProcInfo) {
	pi := e.res.Proc(pid)
	key := strings.ToLower(pi.Path)
	if key == "" {
		key = strings.ToLower(pi.Name)
	}
	if pi.Service != "" {
		key += "|" + strings.ToLower(pi.Service)
	}
	a := e.apps[key]
	if a == nil {
		a = &App{Key: key, Name: pi.Name, Path: pi.Path, Service: pi.Service, essential: pi.Essential}
		e.apps[key] = a
	}
	return a, pi
}

func (e *Engine) identify(f *Flow, now time.Time) {
	pid, ok := e.exact[f.Key]
	if !ok {
		pid, ok = e.ports[portKey{f.Key.Proto, f.Key.Local.Port()}]
	}
	if !ok {
		pid, ok = e.res.Owner(f.Key.Proto, f.Key.Local, f.Key.Remote)
	}
	if ok {
		e.attach(f, pid)
		return
	}
	f.tries++
	f.nextTry = now.Add(time.Duration(f.tries) * 100 * time.Millisecond)
	if f.App == nil {
		if e.apps["?"] == nil {
			e.apps["?"] = &App{Key: "?", Name: tr.T("Processus inconnu")}
		}
		f.App = e.apps["?"]
	}
}

func zoneOf(a netip.Addr) string {
	if a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsMulticast() || a.IsLoopback() || a.IsUnspecified() ||
		a == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
		return "lan"
	}
	return "internet"
}

// evaluate fixe la décision, les limites, la classe et les quotas du flux.
func (e *Engine) evaluate(f *Flow) {
	f.ver, f.class = e.ver, 2
	f.lims, f.quotas = [2][]*limiter{}, [2][]*rt{}
	verdict, why := -1, ""
	gotPrio := false
	add := func(r *rt, l *limiter) {
		if r.Dir != "up" {
			f.lims[Down] = append(f.lims[Down], l)
		}
		if r.Dir != "down" {
			f.lims[Up] = append(f.lims[Up], l)
		}
	}
	quotaBlock := ""
	for _, r := range e.rules {
		if !r.active || !r.match(f) {
			continue
		}
		switch r.Kind {
		case "limit":
			add(r, r.limiterFor(f))
		case "priority":
			if !gotPrio {
				f.class, gotPrio = r.Level, true
			}
		case "block":
			if verdict < 0 && (r.Dir == "both" || (r.Dir == "in") == f.Incoming) {
				verdict = map[string]int{"allow": vAllow, "deny": vDeny, "ask": vAsk}[r.Action]
				why = tr.T("Règle")
				if r.Rule.Name != "" {
					why = fmt.Sprintf(tr.T("Règle « %s »"), r.Rule.Name)
				}
			}
		case "quota":
			if r.Dir != "up" {
				f.quotas[Down] = append(f.quotas[Down], r)
			}
			if r.Dir != "down" {
				f.quotas[Up] = append(f.quotas[Up], r)
			}
			if r.reached && r.OnReach == "block" {
				quotaBlock = fmt.Sprintf(tr.T("Quota « %s » atteint"), r.Rule.Name)
			} else if r.reached && r.OnReach == "limit" {
				add(r, r.limiterFor(f))
			}
		}
	}
	if verdict < 0 {
		verdict, why = vAllow, ""
		if !f.App.essential && f.Zone == "internet" && (!f.Incoming || e.set.AskIncoming || e.set.DefaultAction == "deny") {
			switch e.set.DefaultAction {
			case "deny":
				verdict, why = vDeny, tr.T("Action par défaut")
			case "ask":
				verdict = vAsk
			}
		}
	}
	if verdict == vAsk {
		if s, ok := e.sessions[f.App.Key]; ok {
			verdict, why = s, tr.T("Réponse pour cette session")
		} else if f.override >= 0 {
			verdict, why = f.override, tr.T("Réponse ponctuelle")
		} else if time.Since(e.declined[f.askKey()]) < declinedFor {
			verdict, why = vDeny, tr.T("Réponse ponctuelle")
		}
	}
	if quotaBlock != "" {
		verdict, why = vDeny, quotaBlock
	}
	if verdict == vDeny && f.verdict != vDeny {
		f.logged = false
	}
	f.verdict, f.why = verdict, why
}

// Handle traite un paquet. En observation (sniff), il est seulement compté.
// reply, s'il existe, doit être injecté vers l'application locale.
func (e *Engine) Handle(p *Packet, sniff bool, now time.Time) (act Action, reply *Packet) {
	h, ok := parse(p.Data)
	if !ok {
		return Pass, nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	d, k := Down, FlowKey{h.proto, h.dst, h.src}
	if p.Outbound {
		d, k = Up, FlowKey{h.proto, h.src, h.dst}
	}
	size := len(p.Data)
	syn := h.proto == TCP && h.flags&(fSYN|fACK) == fSYN
	f := e.flows[k]
	if f != nil && syn && f.closing { // port réutilisé
		e.drop(f)
		f = nil
	}
	if f == nil {
		e.nextID++
		f = &Flow{Key: k, ID: e.nextID, Start: now, override: -1, Zone: zoneOf(k.Remote.Addr()), Domain: e.names.get(k.Remote.Addr())}
		if syn || h.proto == UDP {
			f.Incoming = d == Down
		} else {
			f.Incoming = k.Local.Port() < 1024 && k.Remote.Port() >= 1024
		}
		if h.proto == UDP && f.Incoming && k.Remote.Port() < 1024 {
			f.Incoming = false
		}
		e.flows[k] = f
		e.identify(f, now)
	} else if f.App.Key == "?" && f.tries < 12 && now.After(f.nextTry) {
		e.identify(f, now)
	}
	f.last = now

	body := p.Data[h.payload:]
	if h.proto == UDP && k.Remote.Port() == 53 && d == Down {
		e.names.learn(body, now)
	}
	if h.proto == TCP && d == Up && f.sniTries < 6 && len(body) > 0 && !f.Incoming {
		f.sniTries++
		f.hello = append(f.hello, body...)
		if n, more := sni(f.hello); !more || len(f.hello) > 20000 {
			f.sniTries, f.hello = 99, nil
			if n != "" && n != f.Domain {
				f.Domain, f.ver = n, 0
			}
		} else if f.sniTries >= 6 {
			f.hello = nil
		}
	}
	if h.proto == TCP && h.flags&(fFIN|fRST) != 0 {
		f.closing = true
	}

	if h.proto == TCP && h.flags&fSYN != 0 {
		f.syns[d], f.scale[d] = true, wscale(p, h)
	}
	if f.ver != e.ver {
		free := len(f.lims[Down]) == 0
		e.evaluate(f)
		if free && len(f.lims[Down]) > 0 && f.bytes[Down] > 1<<20 {
			f.grace = now.Add(300 * time.Millisecond)
		}
	}
	if !sniff && !e.set.Paused {
		if f.verdict == vAsk {
			if len(f.held) < 32 {
				f.held = append(f.held, p.clone())
			}
			e.ask(f, now)
			return Hold, nil
		}
		if f.verdict == vDeny {
			f.drops++
			if !f.logged {
				e.logFlow(f)
			}
			if h.proto == TCP && h.flags&fRST == 0 && (d == Up || h.flags&(fSYN|fACK) == fACK) {
				reply = makeRST(p, h)
			}
			return Drop, reply
		}
		ls := f.lims[d]
		if e.hasPrio {
			var buf [8]*limiter
			ls = append(append(buf[:0], ls...), &e.prio.lim[d][f.class])
		}
		scale, soft := f.scaled(d)
		if soft && h.flags&(fSYN|fRST) == 0 && size <= 1500 {
			if w := e.window(f, 1-d, now); w > 0 {
				clampWindow(p, h, scale, w)
			}
		}
		if soft && d == Down && now.Before(f.grace) || h.proto == TCP && h.flags&fSYN != 0 { // une demande de connexion n'attend pas
			ls = nil
		}
		at, ok := reserve(ls, size, now, soft)
		if !ok {
			f.drops++
			return Drop, nil
		}
		if f.waiting[d] > 0 && at.Before(f.lastOut[d]) {
			at = f.lastOut[d]
		}
		e.count(f, d, size)
		// Même en retard, un paquet ne double pas ceux qui attendent : TCP croirait à une perte.
		if at.After(now) || f.waiting[d] > 0 {
			e.enqueue(p.clone(), f, d, at)
			return Hold, nil
		}
		return Pass, nil
	}
	e.count(f, d, size)
	return Pass, nil
}

// window donne la plus petite fenêtre TCP permise par les limites du flux dans le sens d,
// 0 si aucune ne s'applique.
func (e *Engine) window(f *Flow, d int, now time.Time) float64 {
	w := 0.0
	low := func(l *limiter) {
		if l.rate <= 0 {
			return
		}
		if x := l.window(now); w == 0 || x < w {
			w = x
		}
	}
	for _, l := range f.lims[d] {
		low(l)
	}
	if e.hasPrio {
		low(&e.prio.lim[d][f.class])
	}
	return w
}

func (e *Engine) count(f *Flow, d, n int) {
	b := int64(n)
	f.bytes[d] += b
	f.cur[d] += b
	f.App.cur[d] += b
	e.prio.bytes[d][f.class] += b
	for _, q := range f.quotas[d] {
		q.used += b
	}
}

func (e *Engine) logFlow(f *Flow) {
	if f.logged {
		return
	}
	f.logged = true
	if len(e.logs) > 20000 {
		return
	}
	e.logs = append(e.logs, LogEntry{Time: f.Start.Unix(), App: f.App.Key, Name: f.App.Name, Host: f.host(),
		Remote: f.Key.Remote.String(), Proto: f.ProtoName(), In: f.Incoming, Denied: f.verdict == vDeny, Why: f.why,
		Down: f.bytes[Down], Up: f.bytes[Up], Secs: int64(f.last.Sub(f.Start).Seconds())})
}

// credit verse les octets du flux dans les statistiques à conserver.
func (e *Engine) credit(f *Flow) {
	if f.cur[0]+f.cur[1] == 0 {
		return
	}
	k := UseKey{f.App.Key, f.Zone, f.host()}
	u := e.usage[k]
	u[0] += f.cur[0]
	u[1] += f.cur[1]
	e.usage[k] = u
}

func (e *Engine) drop(f *Flow) {
	e.credit(f)
	e.logFlow(f)
	for _, r := range e.rules {
		if r.Scope == "conn" {
			delete(r.lims, "#"+f.Key.Local.String()+f.Key.Remote.String()+f.ProtoName())
		}
	}
	delete(e.flows, f.Key)
	delete(e.exact, f.Key)
}

func (e *Engine) takeFlush(now time.Time) func() {
	u, l := e.usage, e.logs
	apps := map[string]App{}
	for k := range u {
		if a := e.apps[k.App]; a != nil {
			apps[k.App] = App{Key: a.Key, Name: a.Name, Path: a.Path, Service: a.Service}
		}
	}
	type q struct {
		id string
		t  time.Time
		n  int64
	}
	var qs []q
	for _, r := range e.rules {
		if r.Kind == "quota" {
			qs = append(qs, q{r.ID, r.start, r.used})
		}
	}
	e.usage, e.logs, e.flushed = map[UseKey][2]int64{}, nil, now
	return func() {
		if len(u) > 0 {
			e.sink.Usage(now, u, apps)
		}
		if len(l) > 0 {
			e.sink.Conns(l)
		}
		for _, x := range qs {
			e.sink.SaveQuota(x.id, x.t, x.n)
		}
	}
}

// Flush écrit tout de suite les compteurs en attente (avant de consulter les statistiques).
func (e *Engine) Flush() {
	e.mu.Lock()
	fl := e.takeFlush(time.Now())
	e.mu.Unlock()
	fl()
}

func push(h [][2]float32, v [2]float64) [][2]float32 {
	if len(h) >= maxHist {
		copy(h, h[1:])
		h = h[:maxHist-1]
	}
	return append(h, [2]float32{float32(v[0]), float32(v[1])})
}

func (e *Engine) tick(now time.Time) {
	e.mu.Lock()
	dt := max(now.Sub(e.lastTick).Seconds(), 0.2)
	e.lastTick = now
	e.total = [2]float64{}
	for _, f := range e.flows {
		e.credit(f)
		for d := range f.cur {
			f.rate[d] = float64(f.cur[d]) / dt
			f.cur[d] = 0
		}
		idle := now.Sub(f.last)
		if f.closing && idle > 3*time.Second || f.verdict == vDeny && idle > 15*time.Second ||
			f.Key.Proto == UDP && idle > 60*time.Second || idle > 20*time.Minute {
			e.drop(f)
		}
	}
	for _, a := range e.apps {
		for d := range a.cur {
			a.Rate[d] = float64(a.cur[d]) / dt
			a.Sess[d] += a.cur[d]
			e.total[d] += a.Rate[d]
			if a.cur[d] > 0 {
				a.last = now
			}
			a.cur[d] = 0
		}
		a.hist = push(a.hist, a.Rate)
	}
	e.hist = push(e.hist, e.total)
	for d := range e.prio.peak {
		e.prio.peak[d] = max(e.prio.peak[d]*0.9999, e.total[d])
	}
	notes := e.refresh(now, false)
	for k, t := range e.refused {
		if now.Sub(t) > refusedEvery {
			delete(e.refused, k)
		}
	}
	for k, t := range e.declined {
		if now.Sub(t) > declinedFor {
			delete(e.declined, k)
		}
	}
	if len(e.pids) > 5000 {
		e.pids = map[uint32]*App{}
	}
	var expired []string
	for _, p := range e.pending {
		if now.After(p.Expire) {
			expired = append(expired, p.ID)
		}
	}
	fallback := e.set.AskFallback == "allow"
	fl := func() {}
	if now.Sub(e.flushed) > 30*time.Second {
		fl = e.takeFlush(now)
		e.names.gc(now)
	}
	e.mu.Unlock()
	fl()
	for _, id := range expired {
		e.Answer(id, fallback, false)
	}
	for _, n := range notes {
		e.Notify(tr.T("Quota atteint"), n)
	}
}

// declinedFor : une application refusée réessaie souvent aussitôt ; sans ce délai, la même
// question reviendrait en boucle.
const declinedFor = 5 * time.Second

func (f *Flow) askKey() string {
	return f.App.Key + "|" + f.host() + "|" + f.Key.Remote.String() + f.ProtoName()
}

func (e *Engine) ask(f *Flow, now time.Time) {
	key := f.askKey()
	for _, p := range e.pending {
		if p.key == key {
			for _, x := range p.flows {
				if x == f {
					return
				}
			}
			p.flows = append(p.flows, f)
			return
		}
	}
	e.pending = append(e.pending, &Pending{ID: NewID(), App: f.App.Key, Name: f.App.Name, Path: f.App.Path, Host: f.host(),
		IP: f.Key.Remote.Addr().String(), Port: f.Key.Remote.Port(), Proto: f.ProtoName(), In: f.Incoming, Since: now,
		Expire: now.Add(time.Duration(max(e.set.AskTimeout, 5)) * time.Second), key: key, flows: []*Flow{f}})
	go e.OnAsk()
}

// Answer règle une demande en attente. session : vaut pour l'application jusqu'à l'arrêt de Vanne.
func (e *Engine) Answer(id string, allow, session bool) bool {
	v := vDeny
	if allow {
		v = vAllow
	}
	e.mu.Lock()
	var hit *Pending
	for _, p := range e.pending {
		if p.ID == id {
			hit = p
		}
	}
	if hit == nil {
		e.mu.Unlock()
		return false
	}
	if session {
		e.sessions[hit.App] = v
	}
	var out []*Packet
	keep := e.pending[:0]
	for _, p := range e.pending {
		if p != hit && !(session && p.App == hit.App) {
			keep = append(keep, p)
			continue
		}
		if !allow {
			e.declined[p.key] = time.Now()
		}
		for _, f := range p.flows {
			f.override = v
			f.ver = 0
			if allow {
				for _, x := range f.held {
					d := Down
					if x.Outbound {
						d = Up
					}
					e.count(f, d, len(x.Data))
				}
				out = append(out, f.held...)
			} else {
				for _, x := range f.held {
					if h, ok := parse(x.Data); ok && h.proto == TCP && x.Outbound {
						out = append(out, makeRST(x, h))
						break
					}
				}
			}
			f.held = nil
		}
	}
	e.pending = append([]*Pending(nil), keep...)
	e.mu.Unlock()
	if len(out) > 0 {
		e.Send(out)
	}
	return true
}

func (e *Engine) PendingByID(id string) (Pending, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, p := range e.pending {
		if p.ID == id {
			return *p, true
		}
	}
	return Pending{}, false
}

func (e *Engine) ResetQuota(id string) {
	e.mu.Lock()
	for _, r := range e.rules {
		if r.ID == id {
			r.used, r.start = 0, time.Now()
		}
	}
	e.refresh(time.Now(), true)
	e.mu.Unlock()
}

// Cut ferme des connexions TCP en cours : celle d'identifiant id, ou toutes celles de l'application.
func (e *Engine) Cut(id uint64, app string) (n int) {
	e.mu.Lock()
	var fs []*Flow
	for _, f := range e.flows {
		if f.Key.Proto == TCP && !f.closing && f.verdict != vDeny && (id != 0 && f.ID == id || app != "" && f.App.Key == app) {
			fs = append(fs, f)
		}
	}
	e.mu.Unlock()
	if e.Abort == nil {
		return 0
	}
	for _, f := range fs {
		if e.Abort(f.Key.Local, f.Key.Remote) {
			e.mu.Lock()
			f.closing = true
			e.mu.Unlock()
			n++
		}
	}
	return
}

// ---- Vue pour l'interface ----

type FlowView struct {
	ID      uint64     `json:"id"`
	App     string     `json:"app"`
	PID     uint32     `json:"pid"`
	User    string     `json:"user"`
	Proto   string     `json:"proto"`
	Local   string     `json:"local"`
	IP      string     `json:"ip"`
	Port    uint16     `json:"port"`
	Domain  string     `json:"domain"`
	Zone    string     `json:"zone"`
	In      bool       `json:"in"`
	State   int        `json:"state"`
	Why     string     `json:"why,omitempty"`
	Class   int        `json:"class"`
	Rate    [2]float64 `json:"rate"`
	Bytes   [2]int64   `json:"bytes"`
	Limited [2]bool    `json:"limited"`
	Since   int64      `json:"since"`
}

type RuleView struct {
	ID      string `json:"id"`
	Active  bool   `json:"active"`
	Used    int64  `json:"used"`
	Start   int64  `json:"start"`
	Reached bool   `json:"reached"`
}

type Snapshot struct {
	Time     int64      `json:"time"`
	Total    [2]float64 `json:"total"`
	Peak     [2]float64 `json:"peak"`
	Apps     []App      `json:"apps"`
	Flows    []FlowView `json:"flows"`
	Rules    []RuleView `json:"rules"`
	Pending  []*Pending `json:"pending"`
	Sniffing bool       `json:"sniffing"`
	Error    string     `json:"error,omitempty"`
}

func (e *Engine) Snapshot() *Snapshot {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := &Snapshot{Time: time.Now().Unix(), Total: e.total, Peak: e.prio.peak, Sniffing: e.sniffing, Error: e.err,
		Apps: []App{}, Flows: []FlowView{}, Rules: []RuleView{}, Pending: []*Pending{}}
	for _, a := range e.apps {
		s.Apps = append(s.Apps, App{Key: a.Key, Name: a.Name, Path: a.Path, Service: a.Service, Rate: a.Rate, Sess: a.Sess})
	}
	sort.Slice(s.Apps, func(i, j int) bool { return s.Apps[i].Key < s.Apps[j].Key })
	for _, f := range e.flows {
		s.Flows = append(s.Flows, FlowView{ID: f.ID, App: f.App.Key, PID: f.PID, User: f.User, Proto: f.ProtoName(),
			Local: f.Key.Local.String(), IP: f.Key.Remote.Addr().String(), Port: f.Key.Remote.Port(), Domain: f.Domain, Zone: f.Zone,
			In: f.Incoming, State: f.verdict, Why: f.why, Class: f.class, Rate: f.rate, Bytes: f.bytes,
			Limited: [2]bool{len(f.lims[0]) > 0, len(f.lims[1]) > 0}, Since: f.Start.Unix()})
	}
	sort.Slice(s.Flows, func(i, j int) bool { return s.Flows[i].ID < s.Flows[j].ID })
	for _, r := range e.rules {
		v := RuleView{ID: r.ID, Active: r.active, Used: r.used, Reached: r.reached}
		if !r.start.IsZero() {
			v.Start = r.start.Unix()
		}
		s.Rules = append(s.Rules, v)
	}
	for _, p := range e.pending {
		c := *p
		s.Pending = append(s.Pending, &c)
	}
	return s
}

// Rates donne le débit total de la dernière seconde.
func (e *Engine) Rates() [2]float64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.total
}

func (e *Engine) History(app string) [][2]float32 {
	e.mu.Lock()
	defer e.mu.Unlock()
	h := e.hist
	if app != "" {
		h = nil
		if a := e.apps[app]; a != nil {
			h = a.hist
		}
	}
	return append([][2]float32{}, h...)
}

func (e *Engine) AppPath(key string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if a := e.apps[key]; a != nil {
		return a.Path
	}
	return ""
}
