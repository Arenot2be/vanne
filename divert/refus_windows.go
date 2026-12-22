// Copyright (C) 2026 Les auteurs de Vanne
// SPDX-License-Identifier: GPL-3.0-only

package divert

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"time"

	"golang.org/x/sys/windows"
)

// maxGuards borne le nombre de poignées ; au-delà, le blocage des paquets suffit.
const maxGuards = 64

// guard refuse les connexions d'un processus dès l'appel « connect ». Garder proc ouvert
// empêche Windows de donner ce numéro à un autre programme tant que la garde existe.
type guard struct {
	key  string
	h    uintptr
	proc windows.Handle
	done chan struct{}
}

func guardFilter(pid uint32) string {
	return fmt.Sprintf("event == CONNECT and tcp and !loopback and processId == %d", pid)
}

func (d *Driver) guardLoop() {
	defer close(d.guardsDone)
	guards := map[uint32]*guard{}
	failed := map[uint32]string{}
	t := time.NewTicker(100 * time.Millisecond)
	defer t.Stop()
	for {
		want := d.eng.BlockedPIDs()
		for pid, g := range guards {
			ended := false
			if r, _ := windows.WaitForSingleObject(g.proc, 0); r == windows.WAIT_OBJECT_0 {
				ended = true
				d.eng.Forget(pid)
			}
			if ended || want[pid] != g.key {
				d.unguard(g)
				delete(guards, pid)
				delete(want, pid)
			}
		}
		for pid := range failed {
			if want[pid] != failed[pid] {
				delete(failed, pid)
			}
		}
		for pid, key := range want {
			if guards[pid] != nil || failed[pid] == key || len(guards) >= maxGuards {
				continue
			}
			if g := d.guard(pid, key); g != nil {
				guards[pid] = g
			} else {
				failed[pid] = key
			}
		}
		select {
		case <-d.stop:
			for _, g := range guards {
				d.unguard(g)
			}
			return
		case <-t.C:
		case <-d.kick:
		}
	}
}

func (d *Driver) guard(pid uint32, key string) *guard {
	proc, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		if err == windows.ERROR_INVALID_PARAMETER { // processus terminé
			d.eng.Forget(pid)
		}
		return nil
	}
	if !d.eng.Confirm(pid, key) {
		windows.CloseHandle(proc)
		return nil
	}
	h, err := d.handle(guardFilter(pid), layerSocket, flagRecvOnly)
	if err != nil {
		windows.CloseHandle(proc)
		return nil
	}
	g := &guard{key, h, proc, make(chan struct{})}
	go func() {
		defer close(g.done)
		a := make([]byte, addrSize)
		for {
			if _, _, ok := d.recv(h, nil, a); !ok {
				return
			}
			u := a[16:]
			d.eng.Refused(u[56], netip.AddrPortFrom(addrOf(u[20:36]), binary.LittleEndian.Uint16(u[52:])),
				netip.AddrPortFrom(addrOf(u[36:52]), binary.LittleEndian.Uint16(u[54:])), binary.LittleEndian.Uint32(u[16:]))
		}
	}()
	return g
}

func (d *Driver) unguard(g *guard) {
	d.shutdown.Call(g.h, 1)
	<-g.done
	d.close.Call(g.h)
	windows.CloseHandle(g.proc)
}
