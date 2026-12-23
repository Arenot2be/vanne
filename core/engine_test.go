// Copyright (C) 2026 Les auteurs de Vanne
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
)

// Ces tests font passer de vraies connexions TCP (deux piles réseau complètes) dans le moteur.

type memSink struct {
	mu   sync.Mutex
	logs []LogEntry
	use  map[string]int64
}

func (m *memSink) Usage(_ time.Time, u map[UseKey][2]int64, _ map[string]App) {
	m.mu.Lock()
	for k, v := range u {
		m.use[k.App] += v[0]
	}
	m.mu.Unlock()
}
func (m *memSink) Conns(l []LogEntry)                  { m.mu.Lock(); m.logs = append(m.logs, l...); m.mu.Unlock() }
func (m *memSink) SaveQuota(string, time.Time, int64)  {}
func (m *memSink) LoadQuota(string) (time.Time, int64) { return time.Time{}, 0 }

// Les ports distants désignent l'application : 80xx → app xx.
type portRes struct{}

func (portRes) Owner(_ uint8, _, r netip.AddrPort) (uint32, bool) { return uint32(r.Port()), true }
func (portRes) Proc(pid uint32) ProcInfo {
	n := map[uint32]string{8001: "jeu", 8002: "steam", 8003: "navigateur"}[pid]
	return ProcInfo{Name: n, Path: `C:\` + n + ".exe"}
}

type lab struct {
	e        *Engine
	sink     *memSink
	pc, srv  *stack.Stack
	pcL, svL *channel.Endpoint
	wireUp   atomic.Int64    // octets réellement partis du PC
	wire     [4]atomic.Int64 // octets réellement remis au PC, par port 800x
}

func newStack(t *testing.T, ip [4]byte) (*stack.Stack, *channel.Endpoint) {
	s := stack.New(stack.Options{NetworkProtocols: []stack.NetworkProtocolFactory{ipv4.NewProtocol}, TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol}})
	l := channel.New(4096, 1500, "")
	if err := s.CreateNIC(1, l); err != nil {
		t.Fatal(err)
	}
	s.AddProtocolAddress(1, tcpip.ProtocolAddress{Protocol: ipv4.ProtocolNumber, AddressWithPrefix: netip.PrefixFrom(netip.AddrFrom4(ip), 32)}, stack.AddressProperties{})
	s.SetRouteTable([]tcpip.Route{{Destination: header.IPv4EmptySubnet, NIC: 1}})
	sack := tcpip.TCPSACKEnabled(true)
	s.SetTransportProtocolOption(tcp.ProtocolNumber, &sack)
	return s, l
}

func inject(l *channel.Endpoint, b []byte) {
	pk := stack.NewPacketBuffer(stack.PacketBufferOptions{Payload: buffer.MakeWithData(append([]byte(nil), b...))})
	l.InjectInbound(ipv4.ProtocolNumber, pk)
	pk.DecRef()
}

// far allonge le trajet de d dans chaque sens, sans changer l'ordre des paquets.
func far(d time.Duration, to func([]byte)) func([]byte) {
	if d == 0 {
		return to
	}
	type item struct {
		at time.Time
		b  []byte
	}
	c := make(chan item, 1<<16)
	go func() {
		for x := range c {
			time.Sleep(time.Until(x.at))
			to(x.b)
		}
	}()
	return func(b []byte) { c <- item{time.Now().Add(d), append([]byte(nil), b...)} }
}

// newLab relie PC et serveur. link > 0 ajoute un goulot d'étranglement (octets/s) côté descente.
func newLab(t *testing.T, cfg *Config, link float64) *lab { return newFarLab(t, cfg, link, 0) }

func newFarLab(t *testing.T, cfg *Config, link float64, trip time.Duration) *lab {
	l := &lab{sink: &memSink{use: map[string]int64{}}}
	l.pc, l.pcL = newStack(t, [4]byte{192, 168, 1, 2})
	l.srv, l.svL = newStack(t, [4]byte{93, 184, 216, 34})
	l.e = New(portRes{}, l.sink)
	if err := l.e.SetConfig(cfg); err != nil {
		t.Fatal(err)
	}
	toSrv := far(trip, func(b []byte) { inject(l.svL, b) })
	l.e.Send = func(ps []*Packet) {
		for _, p := range ps {
			if p.Outbound {
				l.wireUp.Add(int64(len(p.Data)))
				toSrv(p.Data)
			} else {
				l.wire[(int(p.Data[20])<<8|int(p.Data[21]))&3].Add(int64(len(p.Data)))
				inject(l.pcL, p.Data)
			}
		}
	}
	l.e.Run()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); l.e.Close() })
	handle := func(b []byte, out bool) {
		p := &Packet{Data: b, Outbound: out}
		act, reply := l.e.Handle(p, false, time.Now())
		if act == Pass {
			l.e.Send([]*Packet{p})
		}
		if reply != nil {
			l.e.Send([]*Packet{reply})
		}
	}
	pump := func(from *channel.Endpoint, out bool, f func([]byte)) {
		for {
			pk := from.ReadContext(ctx)
			if pk == nil {
				return
			}
			b := pk.ToView().AsSlice()
			b = append([]byte(nil), b...)
			pk.DecRef()
			f(b)
		}
	}
	go pump(l.pcL, true, func(b []byte) { handle(b, true) })
	if link == 0 {
		go pump(l.svL, false, far(trip, func(b []byte) { handle(b, false) }))
		return l
	}
	wire := make(chan []byte, 200) // file du modem : ~300 Ko
	go pump(l.svL, false, func(b []byte) {
		select {
		case wire <- b:
		default:
		}
	})
	go func() {
		next := time.Now()
		for {
			select {
			case <-ctx.Done():
				return
			case b := <-wire:
				if n := time.Now(); next.Before(n.Add(-5 * time.Millisecond)) {
					next = n
				}
				next = next.Add(time.Duration(float64(len(b)) / link * 1e9))
				time.Sleep(time.Until(next))
				handle(b, false)
			}
		}
	}()
	return l
}

var srvIP = tcpip.AddrFrom4([4]byte{93, 184, 216, 34})

func (l *lab) serve(t *testing.T, port uint16) {
	ln, err := gonet.ListenTCP(l.srv, tcpip.FullAddress{NIC: 1, Port: port}, ipv4.ProtocolNumber)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go io.Copy(io.Discard, c)
			go func() {
				b := make([]byte, 32<<10)
				for {
					if _, err := c.Write(b); err != nil {
						return
					}
				}
			}()
		}
	}()
}

func (l *lab) dial(port uint16, d time.Duration) (net.Conn, error) {
	ctx, c := context.WithTimeout(context.Background(), d)
	defer c()
	return gonet.DialContextTCP(ctx, l.pc, tcpip.FullAddress{NIC: 1, Addr: srvIP, Port: port}, ipv4.ProtocolNumber)
}

func readRate(c net.Conn, warm, d time.Duration) float64 {
	b := make([]byte, 64<<10)
	for t := time.Now(); time.Since(t) < warm; {
		c.Read(b)
	}
	n, t := 0, time.Now()
	c.SetReadDeadline(t.Add(d))
	for time.Since(t) < d {
		k, err := c.Read(b)
		n += k
		if err != nil {
			break
		}
	}
	return float64(n) / time.Since(t).Seconds()
}

// wireRate mesure ce qui sort du moteur vers le PC pendant que l'application lit.
func (l *lab) wireRate(port uint16, warm, d time.Duration) float64 {
	time.Sleep(warm)
	w := &l.wire[port&3]
	n, t := w.Load(), time.Now()
	time.Sleep(d)
	return float64(w.Load()-n) / time.Since(t).Seconds()
}

func cfgWith(rs ...*Rule) *Config {
	c := DefaultConfig()
	for _, r := range rs {
		r.Enabled = true
		if err := r.Validate(); err != nil {
			panic(err)
		}
	}
	c.Rules = rs
	return c
}

func app(n string) Target { return Target{Kind: "app", ID: `c:\` + n + ".exe"} }

func near(t *testing.T, what string, got, want, tol float64) {
	t.Helper()
	t.Logf("%s : %.0f Ko/s (visé %.0f)", what, got/1e3, want/1e3)
	if got < want*(1-tol) || got > want*(1+tol) {
		t.Errorf("%s hors tolérance", what)
	}
}

func TestDownloadLimit(t *testing.T) {
	for _, rate := range []int64{50e3, 500e3, 5e6} {
		l := newLab(t, cfgWith(&Rule{ID: "a", Kind: "limit", Target: app("steam"), Dir: "down", Rate: rate}), 0)
		l.serve(t, 8002)
		c, err := l.dial(8002, 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		near(t, "descente", readRate(c, 2*time.Second, 4*time.Second), float64(rate), 0.12)
		c.Close()
	}
}

func TestUploadLimit(t *testing.T) {
	l := newLab(t, cfgWith(&Rule{ID: "a", Kind: "limit", Target: app("steam"), Dir: "up", Rate: 1e6}), 0)
	l.serve(t, 8002)
	c, err := l.dial(8002, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	near(t, "montée", l.push(c, 3*time.Second, 5*time.Second), 1e6, 0.08)
	c.Close()
}

// push envoie sans arrêt et rend ce qui sort réellement du PC.
func (l *lab) push(c net.Conn, warm, d time.Duration) float64 {
	go io.Copy(io.Discard, c)
	go func() {
		b := make([]byte, 16<<10)
		for {
			if _, err := c.Write(b); err != nil {
				return
			}
		}
	}()
	time.Sleep(warm)
	n, t0 := l.wireUp.Load(), time.Now()
	time.Sleep(d)
	return float64(l.wireUp.Load()-n) / time.Since(t0).Seconds()
}

// Un trajet long (200 ms aller-retour) ne doit pas empêcher d'atteindre la limite.
func TestFarServer(t *testing.T) {
	for _, dir := range []string{"down", "up"} {
		l := newFarLab(t, cfgWith(&Rule{ID: "a", Kind: "limit", Target: app("steam"), Dir: dir, Rate: 1e6}), 0, 100*time.Millisecond)
		l.serve(t, 8002)
		c, err := l.dial(8002, 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if dir == "down" {
			go io.Copy(io.Discard, c)
			near(t, "descente lointaine", l.wireRate(8002, 6*time.Second, 5*time.Second), 1e6, 0.1)
		} else {
			near(t, "montée lointaine", l.push(c, 6*time.Second, 5*time.Second), 1e6, 0.1)
		}
		c.Close()
	}
}

// Dix envois simultanés se partagent la limite sans que la file d'attente s'allonge.
func TestManyUploads(t *testing.T) {
	l := newLab(t, cfgWith(&Rule{ID: "a", Kind: "limit", Target: app("steam"), Dir: "up", Rate: 2e6}), 0)
	l.serve(t, 8002)
	for range 9 {
		c, err := l.dial(8002, 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		go l.push(c, 0, 0)
	}
	c, err := l.dial(8002, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	near(t, "dix envois", l.push(c, 5*time.Second, 4*time.Second), 2e6, 0.08)
	t0 := time.Now()
	d, err := l.dial(8002, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	t.Logf("nouvelle connexion en %v", time.Since(t0))
	if time.Since(t0) > 250*time.Millisecond {
		t.Error("file d'attente trop longue")
	}
}

func TestScopes(t *testing.T) {
	for _, sc := range []struct {
		scope string
		total float64
	}{{"shared", 600e3}, {"conn", 1200e3}} {
		l := newLab(t, cfgWith(&Rule{ID: "a", Kind: "limit", Target: Target{Kind: "all"}, Dir: "down", Rate: 600e3, Scope: sc.scope}), 0)
		l.serve(t, 8002)
		l.serve(t, 8003)
		a, _ := l.dial(8002, 5*time.Second)
		b, _ := l.dial(8003, 5*time.Second)
		ch := make(chan float64)
		go func() { ch <- readRate(a, 2*time.Second, 4*time.Second) }()
		r := readRate(b, 2*time.Second, 4*time.Second)
		near(t, "total "+sc.scope, r+<-ch, sc.total, 0.12)
	}
}

func TestUnlimitedAndLiveChange(t *testing.T) {
	l := newLab(t, cfgWith(), 0)
	l.serve(t, 8002)
	c, _ := l.dial(8002, 5*time.Second)
	free := readRate(c, time.Second, 2*time.Second)
	t.Logf("sans limite : %.0f Mo/s", free/1e6)
	if free < 20e6 {
		t.Error("le moteur freine sans règle")
	}
	l.e.SetConfig(cfgWith(&Rule{ID: "a", Kind: "limit", Target: app("steam"), Dir: "down", Rate: 400e3}))
	c.SetReadDeadline(time.Time{})
	go io.Copy(io.Discard, c)
	near(t, "première seconde", l.wireRate(8002, time.Second, time.Second), 400e3, 0.3)
	near(t, "limite posée en cours de transfert", l.wireRate(8002, 0, 5*time.Second), 400e3, 0.15)
	l.e.SetConfig(cfgWith())
	if r := l.wireRate(8002, time.Second, 2*time.Second); r < 10e6 {
		t.Errorf("la limite retirée freine encore : %.0f", r)
	}
}

func TestPriority(t *testing.T) {
	const link = 4e6
	c := cfgWith(&Rule{ID: "p1", Kind: "priority", Target: app("jeu"), Level: 0}, &Rule{ID: "p2", Kind: "priority", Target: app("steam"), Level: 4})
	c.Settings.CapDown = link
	l := newLab(t, c, link)
	l.serve(t, 8001)
	l.serve(t, 8002)
	s, _ := l.dial(8002, 5*time.Second)
	alone := readRate(s, 2*time.Second, 3*time.Second)
	t.Logf("arrière-plan seul : %.0f Ko/s", alone/1e3)
	if alone < link*0.8 {
		t.Error("l'arrière-plan est bridé alors que rien de prioritaire ne tourne")
	}
	j, err := l.dial(8001, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	s.SetReadDeadline(time.Time{})
	go io.Copy(io.Discard, s)
	go io.Copy(io.Discard, j)
	ch := make(chan float64)
	go func() { ch <- l.wireRate(8002, 3*time.Second, 5*time.Second) }()
	hi := l.wireRate(8001, 3*time.Second, 5*time.Second)
	lo := <-ch
	t.Logf("prioritaire %.0f Ko/s, arrière-plan %.0f Ko/s", hi/1e3, lo/1e3)
	if hi < link*0.65 || lo > link*0.25 {
		t.Error("priorité inefficace")
	}
}

func TestBlock(t *testing.T) {
	l := newLab(t, cfgWith(), 0)
	l.serve(t, 8002)
	l.serve(t, 8003)
	open, _ := l.dial(8002, 5*time.Second)
	l.e.SetConfig(cfgWith(&Rule{ID: "a", Kind: "block", Target: app("steam"), Dir: "both", Action: "deny"}))
	t0 := time.Now()
	if _, err := l.dial(8002, 10*time.Second); err == nil {
		t.Error("connexion bloquée acceptée")
	} else if time.Since(t0) > 5*time.Second {
		t.Error("le refus devrait être rapide")
	}
	open.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.Copy(io.Discard, open); err == nil {
		t.Error("la connexion déjà ouverte devrait être coupée")
	} else {
		t.Log("connexion ouverte :", err)
		if ne, ok := err.(net.Error); ok && ne.Timeout() {
			t.Error("coupure non signalée à l'application")
		}
	}
	if _, err := l.dial(8003, 5*time.Second); err != nil {
		t.Error("autre application touchée :", err)
	}
}

func TestAsk(t *testing.T) {
	c := cfgWith()
	c.Settings.DefaultAction = "ask"
	l := newLab(t, c, 0)
	l.serve(t, 8002)
	l.serve(t, 8003)
	answer := func(allow bool) {
		for i := 0; i < 50; i++ {
			time.Sleep(100 * time.Millisecond)
			if s := l.e.Snapshot(); len(s.Pending) > 0 {
				l.e.Answer(s.Pending[0].ID, allow, true)
				return
			}
		}
	}
	go answer(true)
	if _, err := l.dial(8002, 8*time.Second); err != nil {
		t.Error("autorisée mais échoue :", err)
	}
	if _, err := l.dial(8002, 3*time.Second); err != nil {
		t.Error("réponse de session oubliée :", err)
	}
	go answer(false)
	if _, err := l.dial(8003, 8*time.Second); err == nil {
		t.Error("refusée mais connectée")
	}
}

func TestQuota(t *testing.T) {
	l := newLab(t, cfgWith(&Rule{ID: "q", Name: "q", Kind: "quota", Target: app("steam"), Dir: "down", Bytes: 3e6, Period: "day", OnReach: "block"},
		&Rule{ID: "l", Kind: "limit", Target: Target{Kind: "all"}, Dir: "down", Rate: 2e6}), 0)
	hit := make(chan string, 1)
	l.e.Notify = func(_, s string) { hit <- s }
	l.serve(t, 8002)
	c, _ := l.dial(8002, 5*time.Second)
	c.SetReadDeadline(time.Now().Add(15 * time.Second))
	n, err := io.Copy(io.Discard, c)
	t.Logf("coupé après %.1f Mo : %v", float64(n)/1e6, err)
	if n < 2.7e6 || n > 6e6 {
		t.Error("quota mal appliqué")
	}
	select {
	case <-hit:
	case <-time.After(time.Second):
		t.Error("pas de notification")
	}
	l.e.ResetQuota("q")
	if _, err := l.dial(8002, 5*time.Second); err != nil {
		t.Error("toujours bloqué après remise à zéro")
	}
}

func TestSchedule(t *testing.T) {
	at := func(s string) time.Time { x, _ := time.ParseInLocation("2006-01-02 15:04", s, time.Local); return x }
	r := &Rule{Schedule: []Slot{{Days: []int{5}, From: "22:00", To: "06:00"}}} // vendredi soir
	for s, want := range map[string]bool{"2026-12-25 23:00": true, "2026-12-26 05:59": true, "2026-12-26 06:00": false, "2026-12-26 23:00": false, "2026-12-25 05:00": false} {
		if r.scheduled(at(s)) != want {
			t.Error(s, "attendu", want)
		}
	}
	q := &Rule{Period: "month", StartDay: 31}
	if g := q.periodStart(at("2026-02-10 12:00")); g != at("2026-01-31 00:00") {
		t.Error(g)
	}
	if g := q.periodStart(at("2026-02-28 12:00")); g != at("2026-02-28 00:00") {
		t.Error(g)
	}
	q.Period = "week"
	if g := q.periodStart(at("2026-12-27 12:00")); g != at("2026-12-21 00:00") {
		t.Error(g)
	}
}

func TestFilters(t *testing.T) {
	f := &Flow{Key: FlowKey{TCP, netip.MustParseAddrPort("192.168.1.2:50000"), netip.MustParseAddrPort("8.8.8.8:443")},
		App: &App{Key: "k", Name: "Steam", Path: `C:\Jeux\steam.exe`}, Domain: "cdn.steam.com", Zone: "internet", User: `PC\Léo`}
	for _, c := range []struct {
		f, v string
		want bool
	}{{"app", "steam.exe", true}, {"app", `c:\jeux\*`, true}, {"app", "team", false}, {"domain", "steam.com", true}, {"domain", "team.com", false},
		{"domain", "*.steam.*", true}, {"ip", "8.8.0.0/16", true}, {"ip", "8.8.8.1-8.8.8.9", true}, {"ip", "1.1.1.1", false},
		{"rport", "80, 440-450", true}, {"lport", "80", false}, {"proto", "udp", false}, {"dir", "out", true}, {"zone", "internet", true}, {"user", "léo", true}} {
		m, err := compileCond(Cond{Field: c.f, Value: c.v}, nil)
		if err != nil || m(f) != c.want {
			t.Error(c, err)
		}
	}
	if _, err := compileCond(Cond{Field: "ip", Value: "abc"}, nil); err == nil {
		t.Error("adresse invalide acceptée")
	}
}

func TestDNSandSNI(t *testing.T) {
	q := []byte{0, 1, 0x81, 0x80, 0, 1, 0, 2, 0, 0, 0, 0, 3, 'w', 'w', 'w', 2, 'f', 'r', 0, 0, 1, 0, 1}
	q = append(q, 0xc0, 12, 0, 5, 0, 1, 0, 0, 0, 60, 0, 2, 0xc0, 16)
	q = append(q, 0xc0, 16, 0, 1, 0, 1, 0, 0, 0, 60, 0, 4, 1, 2, 3, 4)
	n := names{map[netip.Addr]nameEntry{}}
	n.learn(q, time.Now())
	if g := n.get(netip.MustParseAddr("1.2.3.4")); g != "www.fr" {
		t.Error(g)
	}
	for i := range q {
		n.learn(q[:i], time.Now()) // ne doit pas paniquer
	}
	b := []byte{22, 3, 1, 0, 0, 1, 0, 0, 0, 3, 3}
	b = append(b, make([]byte, 32)...)
	b = append(b, 0, 0, 2, 1, 1, 1, 0, 0, 13, 0, 0, 0, 9, 0, 7, 0, 0, 4, 'a', '.', 'f', 'r')
	binary.BigEndian.PutUint16(b[3:], uint16(len(b)-5))
	if g, _ := sni(b); g != "a.fr" {
		t.Error("sni", g)
	}
	for i := range b {
		if _, more := sni(b[:i]); !more {
			t.Error("tronqué à", i)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte{0x60, 0, 0, 0, 0, 0, 0, 0})
	f.Fuzz(func(t *testing.T, b []byte) {
		if h, ok := parse(b); ok && h.proto == TCP {
			p := &Packet{Data: append([]byte(nil), b...)}
			makeRST(p, h)
			wscale(p, h)
			clampWindow(p, h, 7, 1000)
		}
		sni(b)
		(&names{map[netip.Addr]nameEntry{}}).learn(b, time.Now())
	})
}

func BenchmarkHandle(b *testing.B) {
	e := New(portRes{}, &memSink{use: map[string]int64{}})
	e.SetConfig(cfgWith(&Rule{ID: "a", Kind: "limit", Target: Target{Kind: "all"}, Dir: "down", Rate: 1e12}))
	pk := make([]byte, 1500)
	pk[0], pk[9], pk[16], pk[32] = 0x45, 6, 8, 5<<4
	pk[20], pk[21] = 31, 66
	p := &Packet{Data: pk}
	b.SetBytes(1500)
	for i := 0; i < b.N; i++ {
		e.Handle(p, false, time.Now())
	}
}

func TestImmediateRefusal(t *testing.T) {
	deny := func(k, id, dir string) *Rule {
		return &Rule{ID: NewID(), Kind: "block", Target: Target{Kind: k, ID: id}, Dir: dir, Action: "deny"}
	}
	with := func(r *Rule, act string) *Rule { r.Action = act; return r }
	steam := `c:\steam.exe`
	for _, c := range []struct {
		name string
		rs   []*Rule
		want bool
	}{
		{"application bloquée", []*Rule{deny("app", steam, "both")}, true},
		{"sortantes seulement", []*Rule{deny("app", steam, "out")}, true},
		{"entrantes seulement", []*Rule{deny("app", steam, "in")}, false},
		{"autre application", []*Rule{deny("app", `c:\jeu.exe`, "both")}, false},
		{"tout bloqué", []*Rule{deny("all", "", "both")}, true},
		{"étiquette", []*Rule{deny("tag", "jeux", "both")}, true},
		{"filtre seul", []*Rule{deny("filter", "lan", "both")}, false},
		{"exception avant", []*Rule{with(deny("filter", "lan", "both"), "allow"), deny("app", steam, "both")}, false},
		{"question avant", []*Rule{with(deny("app", steam, "both"), "ask"), deny("all", "", "both")}, false},
		{"autorisée avant tout bloqué", []*Rule{with(deny("app", steam, "both"), "allow"), deny("all", "", "both")}, false},
		{"filtre bloquant avant", []*Rule{deny("filter", "lan", "both"), deny("app", steam, "both")}, true},
	} {
		s := &memSink{use: map[string]int64{}}
		e := New(portRes{}, s)
		cfg := cfgWith(c.rs...)
		cfg.Tags = map[string][]string{steam: {"Jeux"}}
		if err := e.SetConfig(cfg); err != nil {
			t.Fatal(err)
		}
		kicked := 0
		e.OnProc = func() { kicked++ }
		l, r := netip.MustParseAddrPort("192.168.1.2:50000"), netip.MustParseAddrPort("8.8.8.8:443")
		e.SocketOpen(TCP, l, r, 8002)
		if _, got := e.BlockedPIDs()[8002]; got != c.want || (kicked == 1) != c.want {
			t.Error(c.name, got, kicked)
		}
		if !c.want {
			continue
		}
		for i := range 50 { // l'application insiste
			e.Refused(TCP, netip.AddrPortFrom(l.Addr(), uint16(50000+i)), r, 8002)
		}
		if n := len(e.Snapshot().Flows); n != 1 {
			t.Error(c.name, "connexions affichées", n)
		}
		e.Flush()
		if len(s.logs) != 1 || !s.logs[0].Denied {
			t.Error(c.name, "journal", s.logs)
		}
		cfg.Settings.Paused = true
		e.SetConfig(cfg)
		if len(e.BlockedPIDs()) != 0 {
			t.Error(c.name, "bloque encore, règles suspendues")
		}
	}
}

// Quand la remise prend du retard, un paquet libre ne double pas ceux qui attendent.
func TestOrder(t *testing.T) {
	e := New(portRes{}, &memSink{use: map[string]int64{}})
	e.SetConfig(cfgWith(&Rule{ID: "a", Kind: "limit", Target: Target{Kind: "all"}, Dir: "down", Rate: 100e3}))
	var got []byte
	e.Send = func(ps []*Packet) {
		for _, p := range ps {
			got = append(got, p.Data[40])
		}
	}
	pkt := func(i byte) *Packet {
		b := make([]byte, 1500)
		b[0], b[2], b[3], b[8], b[9] = 0x45, 1500>>8, 1500&255, 64, TCP
		copy(b[12:], []byte{8, 8, 8, 8, 192, 168, 1, 2, 0, 80, 200, 0})
		b[32], b[33], b[40] = 5<<4, fACK, i
		return &Packet{Data: b}
	}
	now, held := time.Now(), 0
	for i := range byte(6) {
		if i == 5 {
			now = now.Add(time.Second) // la remise est en retard d'une seconde
		}
		if act, _ := e.Handle(pkt(i), false, now); act == Pass {
			if held > 0 {
				t.Error("paquet passé devant ceux qui attendent : ", i)
			}
		} else {
			held++
		}
	}
	e.Drain()
	for i := 1; i < len(got); i++ {
		if got[i] <= got[i-1] {
			t.Error("désordre", got)
		}
	}
	if held < 2 || len(got) != held {
		t.Error("retenus", held, "rendus", len(got))
	}
	if act, _ := e.Handle(pkt(9), false, now.Add(time.Second)); act != Pass {
		t.Error("retenu sans raison")
	}
}
