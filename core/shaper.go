// Copyright (C) 2026 Les auteurs de Vanne
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"container/heap"
	"math"
	"time"
)

// limiter espace les paquets dans le temps pour tenir un débit. next est l'instant où la
// « vanne » redevient libre ; une petite avance (burst) absorbe la granularité des minuteries.
type limiter struct {
	rate float64 // octets/s ; 0 = ouvert
	next time.Time

	nextDrop time.Time // perte anticipée, voir early
	drops    float64
}

const (
	maxQueue   = time.Second
	targetWait = 80 * time.Millisecond
)

// early provoque, dès que l'attente dépasse targetWait, des pertes isolées et de plus en plus
// rapprochées (principe de CoDel). TCP ralentit alors en douceur, sans rafale de pertes.
func (l *limiter) early(wait time.Duration, now time.Time) bool {
	if wait < max(targetWait, 4*l.cost(1500)) {
		l.nextDrop = time.Time{}
		l.drops *= 0.98
		return false
	}
	if l.nextDrop.IsZero() {
		l.nextDrop = now.Add(20 * time.Millisecond)
		return false
	}
	if now.Before(l.nextDrop) {
		return false
	}
	l.drops++
	l.nextDrop = now.Add(time.Duration(150 * float64(time.Millisecond) / math.Sqrt(l.drops)))
	return true
}

func (l *limiter) burst() time.Duration {
	return max(25*time.Millisecond, time.Duration(3000/l.rate*float64(time.Second)))
}

func (l *limiter) cost(n int) time.Duration {
	return time.Duration(float64(n) / l.rate * float64(time.Second))
}

// reserve calcule l'instant de départ d'un paquet soumis à toutes ces limites.
// soft : la fenêtre TCP du flux est déjà réglée, inutile de provoquer des pertes.
// ok=false : la file serait trop longue, le paquet est jeté et TCP ralentit.
func reserve(ls []*limiter, n int, now time.Time, soft bool) (at time.Time, ok bool) {
	at = now
	for _, l := range ls {
		if l.rate <= 0 {
			continue
		}
		if early := now.Add(-l.burst()); l.next.Before(early) {
			l.next = early
		}
		if w := l.next.Sub(now); w > max(maxQueue, 8*l.cost(1500)) || !soft && l.early(w, now) {
			return at, false
		}
		if l.next.After(at) {
			at = l.next
		}
	}
	for _, l := range ls {
		if l.rate > 0 {
			l.next = l.next.Add(l.cost(n))
		}
	}
	return at, true
}

type queued struct {
	at  time.Time
	seq uint64
	p   *Packet
}

type pq []queued

func (q pq) Len() int { return len(q) }
func (q pq) Less(i, j int) bool {
	if q[i].at.Equal(q[j].at) {
		return q[i].seq < q[j].seq
	}
	return q[i].at.Before(q[j].at)
}
func (q pq) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *pq) Push(x any)   { *q = append(*q, x.(queued)) }
func (q *pq) Pop() any {
	o := *q
	x := o[len(o)-1]
	o[len(o)-1] = queued{}
	*q = o[:len(o)-1]
	return x
}

func (e *Engine) enqueue(p *Packet, at time.Time) {
	e.seq++
	heap.Push(&e.queue, queued{at, e.seq, p})
	if e.queue[0].seq == e.seq {
		select {
		case e.wake <- struct{}{}:
		default:
		}
	}
}

// releaseLoop remet en circulation les paquets retenus quand leur heure est venue.
func (e *Engine) releaseLoop() {
	t := time.NewTimer(time.Hour)
	for {
		e.mu.Lock()
		now := time.Now()
		var out []*Packet
		for len(e.queue) > 0 && !e.queue[0].at.After(now) && len(out) < 200 {
			out = append(out, heap.Pop(&e.queue).(queued).p)
		}
		wait := time.Hour
		if len(e.queue) > 0 {
			wait = time.Until(e.queue[0].at)
		}
		e.mu.Unlock()
		if len(out) > 0 {
			e.Send(out)
			continue
		}
		t.Reset(wait)
		select {
		case <-t.C:
		case <-e.wake:
		case <-e.stop:
			return
		}
	}
}

// Drain vide immédiatement la file (arrêt ou passage en simple observation).
func (e *Engine) Drain() {
	e.mu.Lock()
	var out []*Packet
	for len(e.queue) > 0 {
		out = append(out, heap.Pop(&e.queue).(queued).p)
	}
	e.mu.Unlock()
	if len(out) > 0 {
		e.Send(out)
	}
}

// ---- Priorités ----
//
// Méthode des « limites inversées » : dix fois par seconde, chaque classe reçoit ce que les
// classes plus prioritaires n'utilisent pas. Sans trafic prioritaire, rien n'est bridé.

const classes = 5

type prio struct {
	lim   [2][classes]limiter
	bytes [2][classes]int64
	use   [2][classes]float64
	peak  [2]float64
}

func (p *prio) adjust(caps [2]int64, dt float64) {
	for d := 0; d < 2; d++ {
		cp := float64(caps[d])
		if cp <= 0 {
			cp = p.peak[d]
		}
		reserved := 0.0
		for c := 0; c < classes; c++ {
			p.use[d][c] += (float64(p.bytes[d][c])/dt - p.use[d][c]) * 0.3
			p.bytes[d][c] = 0
			if reserved > 0 && cp > 50e3 {
				p.lim[d][c].rate = max(cp*0.05, cp*0.97-reserved)
			} else {
				p.lim[d][c].rate = 0
			}
			if u := p.use[d][c]; u > 2000 {
				reserved += min(u*1.2+cp*0.02, cp)
			}
		}
	}
}
