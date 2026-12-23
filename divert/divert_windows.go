// Copyright (C) 2026 Les auteurs de Vanne
// SPDX-License-Identifier: GPL-3.0-only

// Package divert relie le moteur au pilote WinDivert.
package divert

import (
	"crypto/sha256"
	_ "embed"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"vanne/core"
	"vanne/tr"
)

//go:embed bin/WinDivert.dll
var dllBytes []byte

//go:embed bin/WinDivert64.sys
var sysBytes []byte

const (
	layerNetwork = 0
	layerFlow    = 2
	layerSocket  = 3

	evFlowEstablished = 1
	evBind            = 3
	evConnect         = 4
	evListen          = 5
	evAccept          = 6
	evClose           = 7

	flagSniff    = 1
	flagRecvOnly = 4

	addrSize = 80
	batchMax = 255
	bitOut   = 1 << 17
	bitIPSum = 1 << 21
	bitTCP   = 1 << 22
)

type Driver struct {
	open, recvEx, sendEx, shutdown, close, setParam *windows.Proc

	mu     sync.RWMutex
	cur    uintptr // poignée d'injection en cours, 0 si observation
	eng    *core.Engine
	stop   chan struct{}
	done   chan struct{}
	events []uintptr

	refuse     chan *core.Packet
	kick       chan struct{}
	guardsDone chan struct{}
	guarding   bool
}

// Load dépose les fichiers du pilote dans dir (réservé aux administrateurs) et charge la DLL.
func Load(dir string) (*Driver, error) {
	for name, want := range map[string][]byte{"WinDivert.dll": dllBytes, "WinDivert64.sys": sysBytes} {
		p := filepath.Join(dir, name)
		have, err := os.ReadFile(p)
		if err != nil || sha256.Sum256(have) != sha256.Sum256(want) {
			if err := os.WriteFile(p, want, 0o644); err != nil {
				return nil, fmt.Errorf(tr.T("copie de %s impossible : %w"), name, err)
			}
		}
	}
	dll, err := windows.LoadDLL(filepath.Join(dir, "WinDivert.dll"))
	if err != nil {
		return nil, fmt.Errorf(tr.T("WinDivert.dll refuse de se charger : %w"), err)
	}
	d := &Driver{stop: make(chan struct{}), done: make(chan struct{}),
		refuse: make(chan *core.Packet, 256),
		kick:   make(chan struct{}, 1), guardsDone: make(chan struct{})}
	for n, p := range map[string]**windows.Proc{"WinDivertOpen": &d.open, "WinDivertRecvEx": &d.recvEx, "WinDivertSendEx": &d.sendEx,
		"WinDivertShutdown": &d.shutdown, "WinDivertClose": &d.close, "WinDivertSetParam": &d.setParam} {
		if *p, err = dll.FindProc(n); err != nil {
			return nil, err
		}
	}
	return d, nil
}

func explain(err error) error {
	var no syscall.Errno
	if errors.As(err, &no) {
		switch no {
		case 5:
			return errors.New(tr.T("Vanne doit être lancé en tant qu'administrateur"))
		case 2:
			return errors.New(tr.T("fichier du pilote introuvable : votre antivirus l'a peut-être mis en quarantaine"))
		case 577:
			return errors.New(tr.T("Windows refuse la signature du pilote WinDivert"))
		case 654:
			return errors.New(tr.T("une autre version de WinDivert est déjà chargée : fermez le logiciel qui l'utilise ou redémarrez le PC"))
		case 1275:
			return errors.New(tr.T("le pilote WinDivert est bloqué par un logiciel de sécurité ou un anti-triche"))
		case 1058, 1060:
			return errors.New(tr.T("le service du pilote WinDivert ne peut pas démarrer : redémarrez le PC"))
		case 1753:
			return errors.New(tr.T("le service Windows « Moteur de filtrage de base » (BFE) est arrêté"))
		}
	}
	return fmt.Errorf(tr.T("ouverture du pilote impossible : %w"), err)
}

func (d *Driver) handle(filter string, layer int, flags uint64) (uintptr, error) {
	f, _ := windows.BytePtrFromString(filter)
	h, _, err := d.open.Call(uintptr(unsafe.Pointer(f)), uintptr(layer), 0, uintptr(flags))
	if h == 0 || windows.Handle(h) == windows.InvalidHandle {
		return 0, explain(err)
	}
	return h, nil
}

// recv lit un lot ; ok=false quand la poignée est arrêtée et vidée.
func (d *Driver) recv(h uintptr, buf []byte, addrs []byte) (n, na int, ok bool) {
	var ln uint32
	al := uint32(len(addrs))
	var bp uintptr
	if len(buf) > 0 {
		bp = uintptr(unsafe.Pointer(&buf[0]))
	}
	for {
		r, _, err := d.recvEx.Call(h, bp, uintptr(len(buf)), uintptr(unsafe.Pointer(&ln)), 0,
			uintptr(unsafe.Pointer(&addrs[0])), uintptr(unsafe.Pointer(&al)), 0)
		if r != 0 {
			return int(ln), int(al) / addrSize, true
		}
		if err == windows.ERROR_INSUFFICIENT_BUFFER { // paquet tronqué, sans gravité
			al = uint32(len(addrs))
			continue
		}
		return 0, 0, false
	}
}

func (d *Driver) sendRaw(h uintptr, buf, addrs []byte) bool {
	r, _, _ := d.sendEx.Call(h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0, 0,
		uintptr(unsafe.Pointer(&addrs[0])), uintptr(len(addrs)), 0)
	return r != 0
}

// flushBatch réinjecte un lot ; en cas d'échec, paquet par paquet pour ne perdre que le fautif.
func (d *Driver) flushBatch(h uintptr, buf, addrs []byte) {
	if len(addrs) == 0 || d.sendRaw(h, buf, addrs) || len(addrs) == addrSize {
		return
	}
	for ; len(addrs) > 0; addrs = addrs[addrSize:] {
		n := core.PacketLen(buf)
		if n <= 0 || n > len(buf) {
			return
		}
		d.sendRaw(h, buf[:n], addrs[:addrSize])
		buf = buf[n:]
	}
}

func fixMeta(p *core.Packet, forged bool) {
	f := binary.LittleEndian.Uint32(p.Meta[8:])
	if p.Outbound {
		f |= bitOut
	} else {
		f &^= bitOut
	}
	if forged {
		f |= bitIPSum | bitTCP
	}
	if p.Resummed {
		f |= bitTCP
	}
	binary.LittleEndian.PutUint32(p.Meta[8:], f)
}

// Send réinjecte des paquets retenus ou fabriqués par le moteur.
func (d *Driver) Send(ps []*core.Packet) {
	rest := make([]*core.Packet, 0, len(ps))
	for _, p := range ps {
		if p.Refuses != nil {
			select {
			case d.refuse <- p:
				continue
			default: // débordé : le RST suffira
			}
		}
		rest = append(rest, p)
	}
	d.inject(rest)
}

func (d *Driver) inject(ps []*core.Packet) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.cur == 0 {
		return
	}
	var buf, addrs []byte
	for _, p := range ps {
		// Un RST fabriqué garde le sens d'origine dans Meta : c'est ce qui le distingue.
		wasOut := binary.LittleEndian.Uint32(p.Meta[8:])&bitOut != 0
		fixMeta(p, wasOut != p.Outbound)
		if len(addrs) == batchMax*addrSize || len(buf)+len(p.Data) > 1<<20 {
			d.flushBatch(d.cur, buf, addrs)
			buf, addrs = nil, nil
		}
		buf = append(buf, p.Data...)
		addrs = append(addrs, p.Meta[:]...)
	}
	if len(buf) > 0 {
		d.flushBatch(d.cur, buf, addrs)
	}
}

// Start ouvre le pilote et lance la capture. Une erreur ici est définitive et explicite.
func (d *Driver) Start(e *core.Engine) error {
	d.eng = e
	e.Send, e.Abort = d.Send, abort
	e.OnProc = func() {
		select {
		case d.kick <- struct{}{}:
		default:
		}
	}
	sock, err := d.handle("tcp or udp", layerSocket, flagSniff|flagRecvOnly)
	if err != nil {
		return err
	}
	d.events = append(d.events, sock)
	go d.eventLoop(sock)
	if flow, err := d.handle("tcp or udp", layerFlow, flagSniff|flagRecvOnly); err == nil {
		d.events = append(d.events, flow)
		go d.eventLoop(flow)
	}
	go d.refuseLoop()
	first := make(chan error, 1)
	go d.netLoop(first)
	if err := <-first; err != nil {
		return err
	}
	d.guarding = true
	go d.guardLoop()
	return nil
}

func addrOf(b []byte) netip.Addr { // 128 bits en ordre petit-boutiste
	var a [16]byte
	for i := range a {
		a[i] = b[15-i]
	}
	return netip.AddrFrom16(a).Unmap()
}

func (d *Driver) eventLoop(h uintptr) {
	a := make([]byte, addrSize)
	for {
		if _, _, ok := d.recv(h, nil, a); !ok {
			return
		}
		u := a[16:]
		pid := binary.LittleEndian.Uint32(u[16:])
		local := netip.AddrPortFrom(addrOf(u[20:36]), binary.LittleEndian.Uint16(u[52:]))
		remote := netip.AddrPortFrom(addrOf(u[36:52]), binary.LittleEndian.Uint16(u[54:]))
		proto := u[56]
		switch a[9] {
		case evBind, evConnect, evListen, evAccept, evFlowEstablished:
			d.eng.SocketOpen(proto, local, remote, pid)
		case evClose:
			d.eng.SocketClose(proto, local, remote, pid)
		}
	}
}

func (d *Driver) netLoop(first chan error) {
	defer close(d.done)
	for {
		select {
		case <-d.stop:
			return
		default:
		}
		intercept := d.eng.NeedIntercept()
		flags := uint64(flagSniff | flagRecvOnly)
		if intercept {
			flags = 0
		}
		h, err := d.handle("!loopback and (tcp or udp)", layerNetwork, flags)
		if err != nil {
			if first != nil {
				first <- err
				return
			}
			d.eng.SetMode(true, err.Error())
			select {
			case <-d.stop:
				return
			case <-time.After(2 * time.Second):
			}
			continue
		}
		for p, v := range map[uintptr]uintptr{0: 16384, 1: 2000, 2: 33554432} {
			d.setParam.Call(h, p, v)
		}
		if intercept {
			d.mu.Lock()
			d.cur = h
			d.mu.Unlock()
		}
		d.eng.SetMode(!intercept, "")
		if first != nil {
			first <- nil
			first = nil
		}
		quit := make(chan struct{})
		go d.watch(h, intercept, quit)
		d.pump(h, !intercept)
		close(quit)
		if intercept {
			d.eng.Drain()
			d.mu.Lock()
			d.cur = 0
			d.mu.Unlock()
		}
		d.close.Call(h)
	}
}

// watch arrête la poignée quand il faut changer de mode, ou à la fermeture.
func (d *Driver) watch(h uintptr, intercept bool, quit chan struct{}) {
	t := time.NewTicker(100 * time.Millisecond)
	defer t.Stop()
	idle := 0
	for {
		select {
		case <-quit:
			return
		case <-d.stop:
			d.shutdown.Call(h, 1)
			<-quit
			return
		case <-t.C:
		}
		if d.eng.NeedIntercept() == intercept {
			idle = 0
			continue
		}
		if idle++; !intercept || idle > 20 {
			d.shutdown.Call(h, 1)
			<-quit
			return
		}
	}
}

func (d *Driver) pump(h uintptr, sniff bool) {
	buf := make([]byte, 1<<20)
	addrs := make([]byte, batchMax*addrSize)
	out := make([]byte, 0, 1<<20)
	outA := make([]byte, 0, batchMax*addrSize)
	var pk core.Packet
	for {
		n, na, ok := d.recv(h, buf, addrs)
		if !ok {
			return
		}
		now := time.Now()
		out, outA = out[:0], outA[:0]
		var replies []*core.Packet
		b := buf[:n]
		for i := 0; i < na; i++ {
			l := core.PacketLen(b)
			if na == 1 || l <= 0 || l > len(b) {
				l = len(b)
			}
			a := addrs[i*addrSize : (i+1)*addrSize]
			pk.Data, pk.Resummed = b[:l], false
			pk.Outbound = binary.LittleEndian.Uint32(a[8:])&bitOut != 0
			copy(pk.Meta[:], a)
			act, reply := d.eng.Handle(&pk, sniff, now)
			if act == core.Pass {
				if pk.Resummed {
					fixMeta(&pk, false)
					a = pk.Meta[:]
				}
				out = append(out, pk.Data...)
				outA = append(outA, a...)
			}
			if reply != nil {
				replies = append(replies, reply)
			}
			b = b[l:]
		}
		if sniff {
			continue
		}
		if len(outA) > 0 {
			d.flushBatch(h, out, outA)
		}
		if len(replies) > 0 {
			for _, r := range replies {
				fixMeta(r, true)
			}
			d.Send(replies)
		}
	}
}

// Stop rend la main à Windows ; les paquets retenus sont remis en circulation.
func (d *Driver) Stop() {
	close(d.stop)
	if d.eng == nil {
		return
	}
	for _, h := range d.events {
		d.shutdown.Call(h, 1)
	}
	if d.guarding {
		select {
		case <-d.guardsDone:
		case <-time.After(3 * time.Second):
		}
	}
	select {
	case <-d.done:
	case <-time.After(3 * time.Second):
	}
	for _, h := range d.events {
		d.close.Call(h)
	}
}
