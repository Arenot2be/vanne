// Copyright (C) 2026 Les auteurs de Vanne
// SPDX-License-Identifier: GPL-3.0-only

// Package sim : trafic fictif qui traverse le vrai moteur, pour développer l'interface hors Windows.
package sim

import (
	"encoding/binary"
	"math"
	"math/rand"
	"net/netip"
	"sync/atomic"
	"time"

	"vanne/core"
	"vanne/tr"
)

type app struct {
	name, path, svc, host, ip string
	port                      uint16
	down, up                  float64
	udp                       bool
}

var apps = []app{
	{"Steam", `C:\Program Files (x86)\Steam\steam.exe`, "", "cache1.exemple-jeux.net", "155.133.1.10", 443, 18e6, 40e3, false},
	{"Steam", `C:\Program Files (x86)\Steam\steam.exe`, "", "cache2.exemple-jeux.net", "155.133.1.11", 443, 9e6, 20e3, false},
	{"Navigateur", `C:\Program Files\Navigateur\navigateur.exe`, "", "video.exemple.fr", "142.250.1.9", 443, 2.4e6, 60e3, false},
	{"Navigateur", `C:\Program Files\Navigateur\navigateur.exe`, "", "www.exemple.org", "142.250.1.30", 443, 90e3, 9e3, false},
	{"Discord", `C:\Users\moi\AppData\Local\Discord\Discord.exe`, "", "voix.exemple.gg", "162.159.1.4", 50004, 12e3, 14e3, true},
	{"Jeu en ligne", `D:\Jeux\Arene\arene.exe`, "", "eu-west.arene.exemple", "35.180.2.7", 27015, 48e3, 21e3, true},
	{"Sauvegarde en ligne", `C:\Program Files\Nuage\nuage.exe`, "", "depot.exemple-nuage.com", "13.107.4.2", 443, 30e3, 1.6e6, false},
	{"Windows Update", `C:\Windows\System32\svchost.exe`, "wuauserv", "maj.exemple.com", "13.107.4.50", 443, 3.2e6, 15e3, false},
	{"Partage de fichiers", "System", "", "", "192.168.1.20", 445, 400e3, 5e3, false},
}

// english donne des noms anglais au trafic fictif, pour les captures d'écran.
var english = map[string]string{"Navigateur": "Web browser", "Jeu en ligne": "Online game", "Sauvegarde en ligne": "Cloud backup", "Partage de fichiers": "File sharing"}

type Res struct{}

func (Res) Owner(_ uint8, l, _ netip.AddrPort) (uint32, bool) { return uint32(l.Port()), true }
func (Res) Proc(pid uint32) core.ProcInfo {
	a := apps[(pid-50000)%uint32(len(apps))]
	if n := english[a.name]; n != "" && tr.Lang() == "en" {
		a.name = n
	}
	return core.ProcInfo{Name: a.name, Path: a.path, Service: a.svc, User: `PC\moi`}
}

func packet(a app, i int, out bool, n int) *core.Packet {
	b := make([]byte, n)
	b[0], b[8] = 0x45, 64
	binary.BigEndian.PutUint16(b[2:], uint16(n))
	l, r := netip.MustParseAddr("192.168.1.2").AsSlice(), netip.MustParseAddr(a.ip).AsSlice()
	lp, rp := uint16(50000+i), a.port
	if !out {
		l, r, lp, rp = r, l, rp, lp
	}
	copy(b[12:], l)
	copy(b[16:], r)
	binary.BigEndian.PutUint16(b[20:], lp)
	binary.BigEndian.PutUint16(b[22:], rp)
	b[9] = core.UDP
	if !a.udp {
		b[9], b[32], b[33] = core.TCP, 5<<4, 16
	}
	return &core.Packet{Data: b, Outbound: out}
}

func dns(a app) *core.Packet {
	q := []byte{0, 1, 0x81, 0x80, 0, 1, 0, 1, 0, 0, 0, 0}
	s := 0
	h := a.host + "."
	for i := range h {
		if h[i] == '.' {
			q = append(append(q, byte(i-s)), h[s:i]...)
			s = i + 1
		}
	}
	q = append(q, 0, 0, 1, 0, 1, 0xc0, 12, 0, 1, 0, 1, 0, 0, 1, 0, 0, 4)
	q = append(q, netip.MustParseAddr(a.ip).AsSlice()...)
	p := packet(app{ip: "192.168.1.1", port: 53, udp: true}, 7, false, 28+len(q))
	copy(p.Data[28:], q)
	return p
}

func Run(e *core.Engine) {
	var held [64][2]atomic.Int64
	e.Send = func(ps []*core.Packet) {
		for _, p := range ps {
			o, d := 22, 0
			if p.Outbound {
				o, d = 20, 1
			}
			if i := int(binary.BigEndian.Uint16(p.Data[o:])) - 50000; i >= 0 && i < 64 {
				held[i][d].Add(-1)
			}
		}
	}
	for _, a := range apps {
		if a.host != "" {
			e.Handle(dns(a), false, time.Now())
		}
	}
	for i, a := range apps {
		go func() {
			credit := [2]float64{}
			back := [2]float64{1, 1}
			ph := rand.Float64() * 6
			for t := time.Now(); ; {
				time.Sleep(10 * time.Millisecond)
				now := time.Now()
				dt := now.Sub(t).Seconds()
				t = now
				w := 0.8 + 0.2*math.Sin(float64(now.UnixMilli())/4000+ph) + 0.1*rand.Float64()
				for d, r := range [2]float64{a.down, a.up} {
					back[d] = min(1, back[d]+dt*0.3)
					credit[d] = min(credit[d]+r*w*dt*back[d], 60000)
					n := 1500
					if r < 100e3 {
						n = 300
					}
					for credit[d] >= float64(n) {
						credit[d] -= float64(n)
						if held[i][d].Load() > 40 {
							continue
						}
						act, _ := e.Handle(packet(a, i, d == 1, n), false, now)
						if act == core.Hold {
							held[i][d].Add(1)
						} else if act == core.Drop {
							back[d] *= 0.7
						}
					}
				}
			}
		}()
	}
}
