// Copyright (C) 2026 Les auteurs de Vanne
// SPDX-License-Identifier: GPL-3.0-only

package core

import (
	"encoding/binary"
	"net/netip"
	"strings"
	"time"
)

type nameEntry struct {
	name string
	exp  time.Time
}

// names associe adresses IP et noms de domaine d'après les réponses DNS observées.
type names struct{ m map[netip.Addr]nameEntry }

func (n *names) get(a netip.Addr) string { return n.m[a].name }

func (n *names) gc(now time.Time) {
	for a, e := range n.m {
		if now.After(e.exp) {
			delete(n.m, a)
		}
	}
}

func dnsName(b []byte, off int) (string, int) {
	var sb strings.Builder
	end := -1
	for hops := 0; hops < 128; hops++ {
		if off >= len(b) {
			return "", -1
		}
		l := int(b[off])
		switch {
		case l == 0:
			if end < 0 {
				end = off + 1
			}
			return strings.ToLower(sb.String()), end
		case l&0xc0 == 0xc0:
			if off+1 >= len(b) {
				return "", -1
			}
			if end < 0 {
				end = off + 2
			}
			off = (l&0x3f)<<8 | int(b[off+1])
		case l > 63 || off+1+l > len(b):
			return "", -1
		default:
			if sb.Len() > 0 {
				sb.WriteByte('.')
			}
			sb.Write(b[off+1 : off+1+l])
			off += 1 + l
		}
	}
	return "", -1
}

// learn lit une réponse DNS et retient les adresses A/AAAA sous le nom demandé.
func (n *names) learn(b []byte, now time.Time) {
	if len(b) < 12 || b[2]&0x80 == 0 || binary.BigEndian.Uint16(b[4:]) != 1 {
		return
	}
	q, off := dnsName(b, 12)
	if off < 0 || q == "" {
		return
	}
	off += 4
	for i := int(binary.BigEndian.Uint16(b[6:])); i > 0; i-- {
		_, o := dnsName(b, off)
		if o < 0 || o+10 > len(b) {
			return
		}
		typ, ttl, l := binary.BigEndian.Uint16(b[o:]), binary.BigEndian.Uint32(b[o+4:]), int(binary.BigEndian.Uint16(b[o+8:]))
		o += 10
		if o+l > len(b) {
			return
		}
		if typ == 1 && l == 4 || typ == 28 && l == 16 {
			a, _ := netip.AddrFromSlice(b[o : o+l])
			if len(n.m) < 50000 {
				n.m[a] = nameEntry{q, now.Add(max(time.Duration(ttl)*time.Second, time.Hour))}
			}
		}
		off = o + l
	}
}

// sni extrait le nom de serveur d'un ClientHello TLS. more=true : il manque la suite.
func sni(b []byte) (name string, more bool) {
	if len(b) < 6 {
		return "", len(b) == 0 || b[0] == 22
	}
	if b[0] != 22 || b[5] != 1 {
		return "", false
	}
	need := 5 + int(binary.BigEndian.Uint16(b[3:]))
	if need > 16384 {
		return "", false
	}
	if len(b) < need {
		return "", true
	}
	r := b[5:need]
	skip := func(lenBytes int) bool {
		if len(r) < lenBytes {
			return false
		}
		l := 0
		for _, c := range r[:lenBytes] {
			l = l<<8 | int(c)
		}
		if len(r) < lenBytes+l {
			return false
		}
		r = r[lenBytes+l:]
		return true
	}
	if len(r) < 38 {
		return "", false
	}
	r = r[38:]
	if !skip(1) || !skip(2) || !skip(1) || len(r) < 2 {
		return "", false
	}
	for r = r[2:]; len(r) >= 4; {
		typ, l := binary.BigEndian.Uint16(r), int(binary.BigEndian.Uint16(r[2:]))
		if len(r) < 4+l {
			return "", false
		}
		e := r[4 : 4+l]
		if typ == 0 && l > 5 {
			if nl := int(binary.BigEndian.Uint16(e[3:])); 5+nl <= l {
				return strings.ToLower(string(e[5 : 5+nl])), false
			}
		}
		r = r[4+l:]
	}
	return "", false
}
