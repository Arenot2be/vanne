// Copyright (C) 2026 Les auteurs de Vanne
// SPDX-License-Identifier: GPL-3.0-only

package divert

import (
	"encoding/binary"
	"net/netip"
	"unsafe"

	"golang.org/x/sys/windows"
	"vanne/core"
)

// Fermeture d'une demande de connexion en attente. Répondre par un RST ne suffit pas :
// Windows renvoie alors sa demande cinq fois, pendant deux secondes, avant de prévenir
// l'application. Supprimer la connexion du côté de Windows la prévient aussitôt.

var (
	pSetTcpEntry = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("SetTcpEntry")
	pNsiSet      = windows.NewLazySystemDLL("nsi.dll").NewProc("NsiSetAllParameters")
)

// tcpModule est NPI_MS_TCP_MODULEID.
var tcpModule = struct {
	size, _ uint16
	kind    uint32
	id      windows.GUID
}{24, 0, 1, windows.GUID{Data1: 0xeb004a03, Data2: 0x9b1a, Data3: 0x11d4, Data4: [8]byte{0x91, 0x23, 0x00, 0x50, 0x04, 0x77, 0x59, 0xbc}}}

// abort supprime la connexion ; faux si Windows ne la connaît pas ou refuse.
func abort(local, remote netip.AddrPort) bool {
	if local.Addr().Is4() && remote.Addr().Is4() {
		row := [20]byte{0: 12} // MIB_TCP_STATE_DELETE_TCB
		l, r := local.Addr().As4(), remote.Addr().As4()
		copy(row[4:], l[:])
		binary.BigEndian.PutUint16(row[8:], local.Port())
		copy(row[12:], r[:])
		binary.BigEndian.PutUint16(row[16:], remote.Port())
		if pSetTcpEntry.Find() != nil {
			return false
		}
		e, _, _ := pSetTcpEntry.Call(uintptr(unsafe.Pointer(&row)))
		return e == 0
	}
	// Windows n'a pas d'équivalent documenté en IPv6. SetTcpEntry passe par cette fonction
	// interne ; si elle venait à changer, le RST prendrait le relais.
	var pair [56]byte // deux SOCKADDR_INET
	for i, a := range []netip.AddrPort{local, remote} {
		s, ip := pair[28*i:], a.Addr().As16()
		binary.LittleEndian.PutUint16(s, windows.AF_INET6)
		binary.BigEndian.PutUint16(s[2:], a.Port())
		copy(s[8:], ip[:])
	}
	if pNsiSet.Find() != nil {
		return false
	}
	e, _, _ := pNsiSet.Call(1, 2, uintptr(unsafe.Pointer(&tcpModule)), 16, uintptr(unsafe.Pointer(&pair)), uintptr(len(pair)), 0, 0)
	return e == 0
}

// refuseLoop ferme les demandes refusées à l'écart de la boucle des paquets.
func (d *Driver) refuseLoop() {
	for {
		select {
		case <-d.stop:
			return
		case p := <-d.refuse:
			if !abort(p.Refuses[0], p.Refuses[1]) {
				d.inject([]*core.Packet{p})
			}
		}
	}
}
