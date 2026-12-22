// Copyright (C) 2026 Les auteurs de Vanne
// SPDX-License-Identifier: GPL-3.0-only

package divert

import (
	"encoding/binary"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"vanne/core"
	"vanne/win"
)

type sink struct{}

func (sink) Usage(time.Time, map[core.UseKey][2]int64, map[string]core.App) {}
func (sink) Conns([]core.LogEntry)                                          {}
func (sink) SaveQuota(string, time.Time, int64)                             {}
func (sink) LoadQuota(string) (time.Time, int64)                            { return time.Time{}, 0 }

// Les vrais filtres sont compilés par la vraie DLL.
func TestRealFilters(t *testing.T) {
	d, err := Load(tmp())
	if err != nil {
		t.Fatal(err)
	}
	c, _ := d.open.Dll.FindProc("WinDivertHelperCompileFilter")
	for f, l := range map[string]uintptr{guardFilter(1234): layerSocket, "!loopback and (tcp or udp)": layerNetwork, "tcp or udp": layerSocket} {
		p, _ := windows.BytePtrFromString(f)
		var msg *byte
		var pos uint32
		r, _, _ := c.Call(uintptr(unsafe.Pointer(p)), l, 0, 0, uintptr(unsafe.Pointer(&msg)), uintptr(unsafe.Pointer(&pos)))
		if r == 0 {
			t.Error(f, windows.BytePtrToString(msg))
		}
	}
}

func ip(src, dst string, sp, dp uint16, flags byte, n int) []byte {
	s, d := netip.MustParseAddr(src), netip.MustParseAddr(dst)
	h := 20
	b := make([]byte, 60+n)
	if s.Is6() {
		h = 40
		b[0], b[6], b[7] = 0x60, 6, 64
		binary.BigEndian.PutUint16(b[4:], uint16(20+n))
		copy(b[8:], s.AsSlice())
		copy(b[24:], d.AsSlice())
	} else {
		b[0], b[8], b[9] = 0x45, 64, 6
		binary.BigEndian.PutUint16(b[2:], uint16(40+n))
		copy(b[12:], s.AsSlice())
		copy(b[16:], d.AsSlice())
	}
	b = b[:h+20+n]
	binary.BigEndian.PutUint16(b[h:], sp)
	binary.BigEndian.PutUint16(b[h+2:], dp)
	b[h+12], b[h+13] = 5<<4, flags
	return b
}

// words met une adresse au format de WinDivert, via la fonction officielle de conversion.
func words(s string) (w [4]uint32) {
	a := netip.MustParseAddr(s).As16()
	for i := range 4 {
		w[3-i] = binary.BigEndian.Uint32(a[i*4:])
	}
	return
}

func TestDriverLoop(t *testing.T) {
	fake, err := os.ReadFile("testdata/fake.dll")
	if err != nil {
		t.Skip("fake.dll absente")
	}
	defer func(b []byte) { dllBytes = b }(dllBytes)
	dllBytes = fake
	d, err := Load(tmp())
	if err != nil {
		t.Fatal(err)
	}
	fp := func(n string) *windows.Proc {
		p, err := d.open.Dll.FindProc(n)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	push, flow, net, sent, flags := fp("FakePush"), fp("FakeFlow"), fp("FakeNet"), fp("FakeSent"), fp("FakeFlags")
	send := func(b []byte, out, ifi uintptr) {
		a := make([]byte, 80)
		net.Call(uintptr(unsafe.Pointer(&a[0])), out, ifi)
		if r, _, _ := push.Call(0, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), uintptr(unsafe.Pointer(&a[0]))); r == 0 {
			t.Error("poignée réseau fermée")
		}
	}
	type out struct {
		b            []byte
		out, ifi, ck uint32
	}
	got := func() (l []out) {
		for i := uintptr(0); ; i++ {
			b := make([]byte, 2000)
			var n uint32
			var o out
			if r, _, _ := sent.Call(i, uintptr(unsafe.Pointer(&b[0])), uintptr(unsafe.Pointer(&n)), uintptr(unsafe.Pointer(&o.out)), uintptr(unsafe.Pointer(&o.ifi)), uintptr(unsafe.Pointer(&o.ck))); r == 0 {
				return
			}
			o.b = b[:n]
			l = append(l, o)
		}
	}
	event := func(ev uintptr, l string, lp uintptr, r string, rp uintptr) {
		a, lw, rw := make([]byte, 80), words(l), words(r)
		flow.Call(uintptr(unsafe.Pointer(&a[0])), layerSocket, ev, uintptr(os.Getpid()), uintptr(unsafe.Pointer(&lw[0])), lp, uintptr(unsafe.Pointer(&rw[0])), rp, 6)
		push.Call(layerSocket, 0, 0, uintptr(unsafe.Pointer(&a[0])))
	}

	e := core.New(win.NewResolver(), sink{})
	cfg := core.DefaultConfig()
	e.SetConfig(cfg)
	if err := d.Start(e); err != nil {
		t.Fatal(err)
	}
	e.Run()
	mode := func() int { r, _, _ := flags.Call(); return int(int32(r)) }
	if mode() != 5 {
		t.Fatal("devrait observer sans intercepter", mode())
	}
	event(evConnect, "::ffff:192.168.1.2", 50000, "::ffff:8.8.8.8", 443)
	event(evConnect, "2001:db8::2", 50001, "2001:db8:1::9", 443)
	time.Sleep(100 * time.Millisecond)
	send(ip("192.168.1.2", "8.8.8.8", 50000, 443, 2, 0), 1, 7)
	send(ip("2001:db8::2", "2001:db8:1::9", 50001, 443, 2, 0), 1, 7)
	time.Sleep(200 * time.Millisecond)
	s := e.Snapshot()
	if len(s.Flows) != 2 || len(got()) != 0 {
		t.Fatal("flux", len(s.Flows), "réinjectés en observation", len(got()))
	}
	for _, f := range s.Flows {
		t.Logf("%s %s pid=%d user=%s app=%s", f.Local, f.IP, f.PID, f.User, f.App)
		if f.PID != uint32(os.Getpid()) || !strings.Contains(f.App, "test") {
			t.Error("processus mal identifié")
		}
	}

	// Une règle de limite fait passer en interception ; les lots ressortent intacts et étalés.
	cfg.Rules = []*core.Rule{{ID: "l", Kind: "limit", Enabled: true, Target: core.Target{Kind: "all"}, Dir: "down", Rate: 100000, Scope: "shared"}}
	e.SetConfig(cfg)
	time.Sleep(400 * time.Millisecond)
	if mode() != 0 {
		t.Fatal("devrait intercepter", mode())
	}
	t0 := time.Now()
	for i := range 20 {
		b := ip("8.8.8.8", "192.168.1.2", 443, 50000, 16, 1460)
		b[40] = byte(i)
		send(b, 0, 7)
	}
	for len(got()) < 20 && time.Since(t0) < 3*time.Second {
		time.Sleep(5 * time.Millisecond)
	}
	el := time.Since(t0)
	l := got()
	t.Logf("%d paquets de 1500 octets rendus en %v à 100 Ko/s", len(l), el)
	if len(l) < 18 || el < 200*time.Millisecond {
		t.Error("débit non tenu")
	}
	last := -1
	for _, o := range l {
		if len(o.b) != 1500 || o.out != 0 || o.ifi != 7 || int(o.b[40]) <= last {
			t.Error("paquet abîmé ou désordonné", len(o.b), o.out, o.ifi, o.b[40])
		}
		last = int(o.b[40])
	}

	// Blocage : la demande de connexion revient sous forme de RST entrant.
	cfg.Rules = []*core.Rule{{ID: "b", Kind: "block", Enabled: true, Target: core.Target{Kind: "all"}, Dir: "both", Action: "deny"}}
	e.SetConfig(cfg)
	n := len(got())
	send(ip("192.168.1.2", "8.8.8.8", 50009, 443, 2, 0), 1, 9)
	send(ip("2001:db8::2", "2001:db8:1::9", 50008, 443, 2, 0), 1, 9)
	time.Sleep(200 * time.Millisecond)
	l = got()[n:]
	if len(l) != 2 {
		t.Fatal("réponses", len(l))
	}
	for _, o := range l {
		h := len(o.b) - 20
		if o.out != 0 || o.ifi != 9 || o.ck != 1 || o.b[h+13] != 0x14 || binary.BigEndian.Uint16(o.b[h:]) != 443 {
			t.Error("RST incorrect", o)
		}
	}

	// Sans règle, retour à la simple observation.
	cfg.Rules = nil
	e.SetConfig(cfg)
	time.Sleep(2600 * time.Millisecond)
	if mode() != 5 {
		t.Error("devrait observer de nouveau", mode())
	}
	d.Stop()
	e.Close()
}

func TestResolver(t *testing.T) {
	r := win.NewResolver()
	p := r.Proc(uint32(os.Getpid()))
	t.Logf("%+v", p)
	if !strings.HasSuffix(p.Path, ".exe") || p.User == "" || !p.Essential {
		t.Error("processus courant mal décrit")
	}
	t.Logf("%+v", r.Proc(4))
	r.Owner(6, netip.MustParseAddrPort("1.1.1.1:1"), netip.MustParseAddrPort("1.1.1.1:1"))
	ic := win.Icon(os.Getenv("ICONE"))
	t.Log("icône :", len(ic))
}

// tmp : une DLL chargée ne peut pas être effacée, donc pas de t.TempDir ici.
func tmp() string { d, _ := os.MkdirTemp("", "vanne"); return d }
