// Copyright (C) 2026 Les auteurs de Vanne
// SPDX-License-Identifier: GPL-3.0-only

//go:build !windows

// Hors Windows, Vanne tourne avec un trafic fictif : utile pour travailler l'interface.
package main

import (
	"fmt"
	"log"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"time"

	"vanne/api"
	"vanne/core"
	"vanne/maj"
	"vanne/sim"
	"vanne/store"
	"vanne/tr"
)

func main() {
	dir := os.Getenv("VANNE_DIR")
	if dir == "" {
		dir, _ = os.MkdirTemp("", "vanne")
	}
	if l := os.Getenv("VANNE_LANG"); l != "" {
		tr.System = l
		tr.Apply("")
	}
	st, err := store.Open(dir)
	if err != nil {
		log.Fatal(err)
	}
	e := core.New(sim.Res{}, st)
	s, err := api.New(e, st, dir)
	if err != nil {
		log.Fatal(err)
	}
	s.Info = map[string]any{"version": "démo", "host": "demo"}
	s.Version = os.Getenv("VANNE_VERSION")
	if u := os.Getenv("VANNE_MAJ"); u != "" {
		maj.Source = u
	}
	on := false
	s.Autostart = func(v *bool) (bool, error) {
		if v != nil {
			on = *v
		}
		return on, nil
	}
	sim.Run(e)
	e.Run()
	s.ApplyRemote()
	e.Abort = func(_, _ netip.AddrPort) bool { return true }
	s.Running = func(yield func(string, func() string) bool) { // « jeu » lancé tant que ce fichier existe
		if _, err := os.Stat(filepath.Join(dir, "jeu")); err == nil {
			yield("Arene.exe", func() string { return `D:\Jeux\Arene\Arene.exe` })
		}
	}
	go s.Watch(500 * time.Millisecond)
	go s.WatchUpdates(time.Second, time.Second, func(v string) { log.Println("notification :", v) })
	go func() {
		for os.Getenv("VANNE_BULLE") != "" {
			time.Sleep(3 * time.Second)
			log.Printf("bulle : %q", s.Tip())
		}
	}()
	fmt.Printf("http://127.0.0.1:47810/auth?t=%s\n", s.Token)
	log.Fatal(http.ListenAndServe("127.0.0.1:47810", s.Handler(true)))
}
