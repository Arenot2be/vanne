// Copyright (C) 2026 Les auteurs de Vanne
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"context"
	"fmt"
	"strings"
	"time"

	"vanne/core"
	"vanne/maj"
	"vanne/tr"
)

// Profiles donne les profils et celui qui est choisi, pour le menu de l'icône.
func (s *Server) Profiles() ([]core.Profile, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.Profiles, s.profile(s.cfg)
}

func rate(v float64, bits bool) string {
	units, div := []string{tr.T("Ko/s"), tr.T("Mo/s"), tr.T("Go/s")}, 1e3
	if bits {
		units, v = []string{"kbit/s", "Mbit/s", "Gbit/s"}, v*8
	}
	i := 0
	for i < 2 && v >= div*1e3 {
		div, i = div*1e3, i+1
	}
	t := fmt.Sprintf("%.0f", v/div)
	if v /= div; v >= 0.05 && v < 9.95 {
		t = fmt.Sprintf("%.1f", v)
	}
	if tr.Lang() == "fr" {
		t = strings.Replace(t, ".", ",", 1)
	}
	return t + " " + units[i]
}

// Tip est le texte affiché au survol de l'icône.
func (s *Server) Tip() string {
	ps, cur := s.Profiles()
	set, r := s.Settings(), s.Eng.Rates()
	l := []string{"Vanne", "↓ " + rate(r[core.Down], set.Units == "bits") + "   ↑ " + rate(r[core.Up], set.Units == "bits")}
	if set.Paused {
		l = append(l, tr.T("Règles suspendues"))
	} else {
		for _, p := range ps {
			if p.ID == cur {
				t := fmt.Sprintf(tr.T("Profil : %s"), p.Name)
				if s.automatic() {
					t += tr.T(" (automatique)")
				}
				l = append(l, t)
			}
		}
	}
	return strings.Join(l, "\n")
}

func (s *Server) automatic() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.auto != "" && !s.held
}

// checkUpdate rend la nouvelle version, ou "" si la nôtre est la dernière.
func (s *Server) checkUpdate(ctx context.Context) (string, error) {
	v, err := maj.Latest(ctx)
	if err != nil {
		return "", err
	}
	if !maj.Newer(v, s.Version) {
		v = ""
	}
	s.mu.Lock()
	if s.latest != v {
		s.latest = v
		s.ver++
	}
	s.mu.Unlock()
	return v, nil
}

// Latest est la nouvelle version à proposer ; "" s'il n'y en a pas ou si elle a été écartée.
func (s *Server) Latest() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.latest == s.cfg.Settings.UpdateSkip {
		return ""
	}
	return s.latest
}

func (s *Server) OpenUpdate() {
	s.mu.Lock()
	v := s.latest
	s.mu.Unlock()
	if v != "" && s.OpenURL != nil {
		s.OpenURL(maj.Page(v))
	}
}

// WatchUpdates cherche une fois par jour, seulement si l'utilisateur l'a accepté, et
// n'annonce chaque version qu'une fois.
func (s *Server) WatchUpdates(first, every time.Duration, notify func(version string)) {
	time.Sleep(first)
	var last time.Time
	for ; ; time.Sleep(every) {
		if s.Settings().Updates != "on" || time.Since(last) < 24*time.Hour {
			continue
		}
		v, err := s.checkUpdate(context.Background())
		if err != nil {
			continue // nouvel essai au prochain tour
		}
		last = time.Now()
		if v != "" && s.Settings().UpdateTold != v && s.Settings().UpdateSkip != v {
			s.update(func(c *core.Config) error { c.Settings.UpdateTold = v; return nil })
			notify(v)
		}
	}
}
