// Copyright (C) 2026 Les auteurs de Vanne
// SPDX-License-Identifier: GPL-3.0-only

//go:build !windows

// Hors Windows, Vanne tourne avec un trafic fictif : utile pour travailler l'interface.
package main

import (
	"fmt"
	"log"
	"net/http"
	"os"

	"vanne/api"
	"vanne/core"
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
	fmt.Printf("http://127.0.0.1:47810/auth?t=%s\n", s.Token)
	log.Fatal(http.ListenAndServe("127.0.0.1:47810", s.Handler(true)))
}
