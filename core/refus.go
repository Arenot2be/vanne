// Copyright (C) 2026 Les auteurs de Vanne
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"net/netip"
	"time"
)

// Refus immédiat. Quand une demande de connexion reçoit un RST, Windows la renvoie cinq fois
// avant de prévenir l'application : deux secondes par adresse. Si toutes les connexions
// sortantes d'une application sont bloquées, le pilote peut donc les refuser dès l'appel
// « connect ». Le blocage des paquets reste en place derrière.

const refusedEvery = 5 * time.Second

// appBlocked dit si toute connexion sortante de l'application est refusée, quelle que soit
// sa destination. Dans le doute (filtre, question à poser) : faux.
func (e *Engine) appBlocked(a *App) bool {
	if e.set.Paused || a.Key == "?" {
		return false
	}
	hits := func(r *rt) bool {
		switch r.Target.Kind {
		case "all":
			return true
		case "app":
			return r.Target.ID == a.Key
		case "tag":
			return hasTag(e.tags, a.Key, r.Target.ID)
		}
		return false
	}
	for _, r := range e.rules {
		if r.active && r.Kind == "quota" && r.reached && r.OnReach == "block" && hits(r) {
			return true
		}
	}
	for _, r := range e.rules {
		if !r.active || r.Kind != "block" || r.Dir == "in" {
			continue
		}
		if r.Target.Kind == "filter" {
			if r.Action != "deny" {
				return false // une exception pourrait s'appliquer à certaines destinations
			}
			continue
		}
		if hits(r) {
			return r.Action == "deny"
		}
	}
	return false
}

// BlockedPIDs donne les processus connus dont toutes les connexions sortantes sont refusées.
func (e *Engine) BlockedPIDs() map[uint32]string {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := map[uint32]string{}
	for pid, a := range e.pids {
		if e.appBlocked(a) {
			out[pid] = a.Key
		}
	}
	return out
}

// Confirm revérifie qu'un numéro de processus désigne toujours cette application.
func (e *Engine) Confirm(pid uint32, key string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	a, _ := e.appOf(pid)
	e.pids[pid] = a
	return a.Key == key && e.appBlocked(a)
}

// Forget oublie un processus terminé.
func (e *Engine) Forget(pid uint32) {
	e.mu.Lock()
	delete(e.pids, pid)
	e.mu.Unlock()
}

// Refused inscrit une connexion refusée avant tout envoi, au plus une fois toutes les
// cinq secondes par destination : une application peut réessayer en boucle.
func (e *Engine) Refused(proto uint8, local, remote netip.AddrPort, pid uint32) {
	now := time.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	a, _ := e.appOf(pid)
	k, id := FlowKey{proto, local, remote}, a.Key+"|"+remote.String()
	if e.flows[k] != nil || now.Sub(e.refused[id]) < refusedEvery {
		return
	}
	e.nextID++
	f := &Flow{Key: k, ID: e.nextID, Start: now, last: now, override: -1, Zone: zoneOf(remote.Addr()), Domain: e.names.get(remote.Addr())}
	e.attach(f, pid)
	e.evaluate(f)
	if f.verdict != vDeny {
		return
	}
	e.refused[id] = now
	e.flows[k] = f
	e.logFlow(f)
}
