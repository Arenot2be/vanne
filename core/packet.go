// Copyright (C) 2026 Les auteurs de Vanne
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"encoding/binary"
	"net/netip"
)

const (
	TCP = 6
	UDP = 17
)

const (
	fFIN = 1
	fSYN = 2
	fRST = 4
	fACK = 16
)

// Packet est un paquet IP intercepté. Meta appartient au pilote et est rendu tel quel.
type Packet struct {
	Data     []byte
	Outbound bool
	Resummed bool // contenu modifié, somme de contrôle TCP recalculée
	Meta     [80]byte

	// Refuses : ce RST répond à une demande de connexion locale (adresses locale, distante).
	Refuses *[2]netip.AddrPort
}

func (p *Packet) clone() *Packet {
	q := *p
	q.Data = append([]byte(nil), p.Data...)
	return &q
}

type ipHeader struct {
	proto       uint8
	src, dst    netip.AddrPort
	flags       uint8
	seq, ack    uint32
	l4, payload int
}

// parse lit les en-têtes IP + TCP/UDP. ok=false : fragment ou protocole non géré, à laisser passer.
func parse(b []byte) (h ipHeader, ok bool) {
	if len(b) < 20 {
		return
	}
	var s, d netip.Addr
	switch b[0] >> 4 {
	case 4:
		ihl := int(b[0]&15) * 4
		if ihl < 20 || len(b) < ihl || binary.BigEndian.Uint16(b[6:])&0x1fff != 0 {
			return
		}
		s, d = netip.AddrFrom4([4]byte(b[12:16])), netip.AddrFrom4([4]byte(b[16:20]))
		h.proto, h.l4 = b[9], ihl
	case 6:
		if len(b) < 40 {
			return
		}
		s, d = netip.AddrFrom16([16]byte(b[8:24])), netip.AddrFrom16([16]byte(b[24:40]))
		next, off := b[6], 40
	ext:
		for {
			switch next {
			case 0, 43, 60:
				if len(b) < off+8 {
					return
				}
				next, off = b[off], off+int(b[off+1])*8+8
			case 44:
				if len(b) < off+8 || binary.BigEndian.Uint16(b[off+2:])&0xfff8 != 0 {
					return
				}
				next, off = b[off], off+8
			default:
				break ext
			}
		}
		h.proto, h.l4 = next, off
	default:
		return
	}
	t := b[min(h.l4, len(b)):]
	switch h.proto {
	case TCP:
		if len(t) < 20 {
			return
		}
		h.seq, h.ack, h.flags = binary.BigEndian.Uint32(t[4:]), binary.BigEndian.Uint32(t[8:]), t[13]
		h.payload = h.l4 + int(t[12]>>4)*4
	case UDP:
		if len(t) < 8 {
			return
		}
		h.payload = h.l4 + 8
	default:
		return
	}
	if h.payload > len(b) || h.proto == TCP && h.payload < h.l4+20 {
		return
	}
	h.src = netip.AddrPortFrom(s, binary.BigEndian.Uint16(t))
	h.dst = netip.AddrPortFrom(d, binary.BigEndian.Uint16(t[2:]))
	return h, true
}

func sum16(b []byte, s uint32) uint32 {
	for ; len(b) >= 2; b = b[2:] {
		s += uint32(b[0])<<8 | uint32(b[1])
	}
	if len(b) == 1 {
		s += uint32(b[0]) << 8
	}
	return s
}

func fold(s uint32) uint16 {
	for s > 0xffff {
		s = s>>16 + s&0xffff
	}
	return ^uint16(s)
}

// makeRST fabrique la réponse RST qu'une application locale reçoit quand sa connexion est
// refusée : elle échoue tout de suite au lieu d'attendre l'expiration du délai TCP.
func makeRST(p *Packet, h ipHeader) *Packet {
	var refuses *[2]netip.AddrPort
	if p.Outbound && h.flags&(fSYN|fACK) == fSYN {
		refuses = &[2]netip.AddrPort{h.src, h.dst}
	}
	seq, ack := uint32(0), h.seq+uint32(len(p.Data)-h.payload)
	if h.flags&(fSYN|fFIN) != 0 {
		ack++
	}
	if h.flags&fACK != 0 {
		seq = h.ack
	}
	if !p.Outbound { // paquet entrant refusé : le RST prend sa place dans la séquence
		seq, ack = h.seq, h.ack
		h.src, h.dst = h.dst, h.src
	}
	n := 20
	v6 := h.src.Addr().Is6()
	if v6 {
		n = 40
	}
	b := make([]byte, n+20)
	t := b[n:]
	binary.BigEndian.PutUint16(t, h.dst.Port())
	binary.BigEndian.PutUint16(t[2:], h.src.Port())
	binary.BigEndian.PutUint32(t[4:], seq)
	binary.BigEndian.PutUint32(t[8:], ack)
	t[12], t[13] = 5<<4, fRST|fACK
	src, dst := h.dst.Addr().AsSlice(), h.src.Addr().AsSlice()
	s := sum16(src, 0)
	s = sum16(dst, s) + TCP + 20
	binary.BigEndian.PutUint16(t[16:], fold(sum16(t, s)))
	if v6 {
		b[0], b[5], b[6], b[7] = 0x60, 20, TCP, 64
		copy(b[8:], src)
		copy(b[24:], dst)
	} else {
		b[0], b[3], b[8], b[9] = 0x45, 40, 64, TCP
		copy(b[12:], src)
		copy(b[16:], dst)
		binary.BigEndian.PutUint16(b[10:], fold(sum16(b[:20], 0)))
	}
	return &Packet{Data: b, Outbound: false, Meta: p.Meta, Refuses: refuses}
}

// PacketLen donne la longueur du premier paquet IP d'un lot concaténé.
func PacketLen(b []byte) int {
	if len(b) >= 20 && b[0]>>4 == 4 {
		return int(binary.BigEndian.Uint16(b[2:]))
	}
	if len(b) >= 40 && b[0]>>4 == 6 {
		return int(binary.BigEndian.Uint16(b[4:])) + 40
	}
	return 0
}

// wscale lit l'option « window scale » d'un SYN ; -1 si absente.
func wscale(p *Packet, h ipHeader) int {
	for o := p.Data[h.l4+20 : h.payload]; len(o) > 0; {
		switch o[0] {
		case 0:
			return -1
		case 1:
			o = o[1:]
			continue
		}
		if len(o) < 2 || o[1] < 2 || int(o[1]) > len(o) {
			return -1
		}
		if o[0] == 3 && o[1] == 3 {
			return min(int(o[2]), 14)
		}
		o = o[o[1]:]
	}
	return -1
}

// clampWindow réduit la fenêtre annoncée au serveur : il ralentit de lui-même, sans perte.
func clampWindow(p *Packet, h ipHeader, scale int, limit float64) {
	t := p.Data[h.l4:]
	w := uint16(min(max(int(limit)>>scale, 1), 65535))
	if binary.BigEndian.Uint16(t[14:]) <= w {
		return
	}
	binary.BigEndian.PutUint16(t[14:], w)
	t[16], t[17] = 0, 0
	s := sum16(h.src.Addr().AsSlice(), 0)
	s = sum16(h.dst.Addr().AsSlice(), s) + TCP + uint32(len(t))
	binary.BigEndian.PutUint16(t[16:], fold(sum16(t, s)))
	p.Resummed = true
}
