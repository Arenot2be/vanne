// Copyright (C) 2026 Les auteurs de Vanne
// SPDX-License-Identifier: GPL-3.0-only

// Package win : ce qui dépend de Windows hors pilote (processus, icônes, zone de notification…).
package win

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"vanne/core"
	"vanne/tr"
)

var (
	iphlp   = windows.NewLazySystemDLL("iphlpapi.dll")
	pTCP    = iphlp.NewProc("GetExtendedTcpTable")
	pUDP    = iphlp.NewProc("GetExtendedUdpTable")
	selfPID = uint32(os.Getpid())
)

type cached struct {
	born int64
	info core.ProcInfo
}

type Resolver struct {
	mu    sync.Mutex
	at    time.Time
	exact map[core.FlowKey]uint32
	ports map[[2]uint16]uint32
	procs map[uint32]cached
	desc  map[string]string
	users map[string]string
	svc   map[uint32][2]string // noms techniques, noms affichés
	svcAt time.Time
}

func NewResolver() *Resolver {
	return &Resolver{procs: map[uint32]cached{}, desc: map[string]string{}, users: map[string]string{}}
}

func table(p *windows.LazyProc, family, class uintptr) []byte {
	size := uint32(64 << 10)
	for i := 0; i < 6; i++ {
		b := make([]byte, size)
		r, _, _ := p.Call(uintptr(unsafe.Pointer(&b[0])), uintptr(unsafe.Pointer(&size)), 0, family, class, 0)
		if r == 0 {
			return b
		}
		if r != uintptr(windows.ERROR_INSUFFICIENT_BUFFER) {
			return nil
		}
		size += 16 << 10
	}
	return nil
}

func rows(b []byte, n int, f func(r []byte)) {
	if len(b) < 4 {
		return
	}
	c := int(binary.LittleEndian.Uint32(b))
	for b = b[4:]; c > 0 && len(b) >= n; c-- {
		f(b[:n])
		b = b[n:]
	}
}

func (r *Resolver) refresh() {
	r.exact, r.ports = map[core.FlowKey]uint32{}, map[[2]uint16]uint32{}
	port := func(b []byte) uint16 { return binary.BigEndian.Uint16(b) }
	u32 := binary.LittleEndian.Uint32
	tcp := func(la, ra netip.Addr, lp, rp uint16, state, pid uint32) {
		if state == 2 { // à l'écoute
			r.ports[[2]uint16{core.TCP, lp}] = pid
		} else if pid != 0 {
			r.exact[core.FlowKey{Proto: core.TCP, Local: netip.AddrPortFrom(la.Unmap(), lp), Remote: netip.AddrPortFrom(ra.Unmap(), rp)}] = pid
		}
	}
	rows(table(pTCP, windows.AF_INET, 5), 24, func(b []byte) {
		tcp(netip.AddrFrom4([4]byte(b[4:8])), netip.AddrFrom4([4]byte(b[12:16])), port(b[8:]), port(b[16:]), u32(b), u32(b[20:]))
	})
	rows(table(pTCP, windows.AF_INET6, 5), 56, func(b []byte) {
		tcp(netip.AddrFrom16([16]byte(b[:16])), netip.AddrFrom16([16]byte(b[24:40])), port(b[20:]), port(b[44:]), u32(b[48:]), u32(b[52:]))
	})
	rows(table(pUDP, windows.AF_INET, 1), 12, func(b []byte) { r.ports[[2]uint16{core.UDP, port(b[4:])}] = u32(b[8:]) })
	rows(table(pUDP, windows.AF_INET6, 1), 28, func(b []byte) { r.ports[[2]uint16{core.UDP, port(b[20:])}] = u32(b[24:]) })
}

func (r *Resolver) Owner(proto uint8, local, remote netip.AddrPort) (uint32, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if time.Since(r.at) > 100*time.Millisecond {
		r.refresh()
		r.at = time.Now()
	}
	if p, ok := r.exact[core.FlowKey{Proto: proto, Local: local, Remote: remote}]; ok {
		return p, true
	}
	p, ok := r.ports[[2]uint16{uint16(proto), local.Port()}]
	return p, ok
}

func (r *Resolver) Proc(pid uint32) core.ProcInfo {
	if pid == 0 || pid == 4 {
		return core.ProcInfo{Name: tr.T("Système Windows"), Path: "System", User: `NT AUTHORITY\SYSTEM`}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		if c, ok := r.procs[pid]; ok { // déjà terminé, mais on l'a connu
			return c.info
		}
		return core.ProcInfo{Name: fmt.Sprintf(tr.T("Processus %d"), pid)}
	}
	defer windows.CloseHandle(h)
	var ct, et, kt, ut windows.Filetime
	windows.GetProcessTimes(h, &ct, &et, &kt, &ut)
	born := ct.Nanoseconds()
	if c, ok := r.procs[pid]; ok && c.born == born {
		return c.info
	}
	buf := make([]uint16, 1024)
	n := uint32(len(buf))
	var in core.ProcInfo
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &n) == nil {
		in.Path = windows.UTF16ToString(buf[:n])
	}
	in.Name = r.describe(in.Path)
	in.User = r.user(h)
	in.Essential = pid == selfPID
	if strings.EqualFold(filepath.Base(in.Path), "svchost.exe") {
		if time.Since(r.svcAt) > 5*time.Second {
			r.svc, r.svcAt = services(), time.Now()
		}
		if s, ok := r.svc[pid]; ok {
			in.Service, in.Name = s[0], s[1]
			l := "," + strings.ToLower(s[0]) + ","
			in.Essential = strings.Contains(l, ",dnscache,") || strings.Contains(l, ",dhcp,")
		}
	}
	if in.Name == "" {
		in.Name = fmt.Sprintf(tr.T("Processus %d"), pid)
	}
	if len(r.procs) > 5000 {
		r.procs = map[uint32]cached{}
	}
	r.procs[pid] = cached{born, in}
	return in
}

func services() map[uint32][2]string {
	out := map[uint32][2]string{}
	m, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_ENUMERATE_SERVICE)
	if err != nil {
		return out
	}
	defer windows.CloseServiceHandle(m)
	b := make([]byte, 256<<10)
	var need, n, resume uint32
	if windows.EnumServicesStatusEx(m, windows.SC_ENUM_PROCESS_INFO, windows.SERVICE_WIN32, windows.SERVICE_ACTIVE, &b[0], uint32(len(b)), &need, &n, &resume, nil) != nil {
		return out
	}
	for _, s := range unsafe.Slice((*windows.ENUM_SERVICE_STATUS_PROCESS)(unsafe.Pointer(&b[0])), n) {
		pid := s.ServiceStatusProcess.ProcessId
		a, d := windows.UTF16PtrToString(s.ServiceName), windows.UTF16PtrToString(s.DisplayName)
		if o, ok := out[pid]; ok {
			a, d = o[0]+","+a, o[1]+", "+d
		}
		out[pid] = [2]string{a, d}
	}
	return out
}

func (r *Resolver) describe(p string) string {
	if p == "" {
		return ""
	}
	if d, ok := r.desc[p]; ok {
		return d
	}
	d := fileDescription(p)
	if d == "" {
		d = strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
	}
	r.desc[p] = d
	return d
}

func fileDescription(p string) string {
	var z windows.Handle
	n, err := windows.GetFileVersionInfoSize(p, &z)
	if err != nil || n == 0 {
		return ""
	}
	b := make([]byte, n)
	if windows.GetFileVersionInfo(p, 0, n, unsafe.Pointer(&b[0])) != nil {
		return ""
	}
	var ptr unsafe.Pointer
	var ln uint32
	langs := []string{"040904b0", "040904e4", "000004b0"}
	if windows.VerQueryValue(unsafe.Pointer(&b[0]), `\VarFileInfo\Translation`, unsafe.Pointer(&ptr), &ln) == nil && ln >= 4 {
		t := unsafe.Slice((*uint16)(ptr), 2)
		langs = append([]string{fmt.Sprintf("%04x%04x", t[0], t[1])}, langs...)
	}
	for _, l := range langs {
		if windows.VerQueryValue(unsafe.Pointer(&b[0]), `\StringFileInfo\`+l+`\FileDescription`, unsafe.Pointer(&ptr), &ln) == nil && ln > 1 {
			if s := strings.TrimSpace(windows.UTF16ToString(unsafe.Slice((*uint16)(ptr), ln))); s != "" {
				return s
			}
		}
	}
	return ""
}

func (r *Resolver) user(h windows.Handle) string {
	var t windows.Token
	if windows.OpenProcessToken(h, windows.TOKEN_QUERY, &t) != nil {
		return ""
	}
	defer t.Close()
	u, err := t.GetTokenUser()
	if err != nil {
		return ""
	}
	sid := u.User.Sid.String()
	if n, ok := r.users[sid]; ok {
		return n
	}
	n := sid
	if a, d, _, err := u.User.Sid.LookupAccount(""); err == nil {
		n = d + `\` + a
	}
	r.users[sid] = n
	return n
}
