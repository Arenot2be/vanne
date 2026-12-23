// Copyright (C) 2026 Les auteurs de Vanne
// SPDX-License-Identifier: GPL-3.0-only

package win

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// Processes parcourt les processus en cours : nom du fichier, et chemin complet sur demande
// (vide si Windows le refuse).
func Processes(yield func(name string, path func() string) bool) {
	h, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)
	e := windows.ProcessEntry32{}
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(h, &e); err == nil; err = windows.Process32Next(h, &e) {
		pid := e.ProcessID
		if !yield(windows.UTF16ToString(e.ExeFile[:]), func() string { return imagePath(pid) }) {
			return
		}
	}
}

func imagePath(pid uint32) string {
	p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(p)
	b := make([]uint16, 2048)
	n := uint32(len(b))
	if windows.QueryFullProcessImageName(p, 0, &b[0], &n) != nil {
		return ""
	}
	return windows.UTF16ToString(b[:n])
}
