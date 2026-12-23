// Copyright (C) 2026 Les auteurs de Vanne
// SPDX-License-Identifier: GPL-3.0-only

package api

import (
	"time"

	"vanne/core"
)

// Profil automatique : tant qu'une application déclarée par un profil tourne, ce profil est
// choisi. Un choix fait à la main pendant ce temps l'emporte jusqu'à la fermeture du jeu.

// profile donne le profil en vigueur. À appeler verrou pris.
func (s *Server) profile(c *core.Config) string {
	if s.auto != "" && !s.held {
		for _, p := range c.Profiles {
			if p.ID == s.auto {
				return s.auto
			}
		}
	}
	return c.Settings.Profile
}

// apply remet au moteur les réglages, avec le profil en vigueur.
func (s *Server) apply(c *core.Config) error {
	x := *c
	x.Settings.Profile = s.profile(c)
	return s.Eng.SetConfig(&x)
}

func (s *Server) SetProfile(id string) error {
	return s.update(func(c *core.Config) error { s.choose(c, id); return nil })
}

func (s *Server) choose(c *core.Config, id string) {
	c.Settings.Profile = id
	s.held = s.auto != ""
}

func (s *Server) setAuto(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.auto == id {
		return
	}
	s.auto, s.held = id, false
	s.apply(s.cfg)
	s.ver++
}

// wanted donne le premier profil dont une application tourne.
func (s *Server) wanted() string {
	s.mu.Lock()
	ps := s.cfg.Profiles
	s.mu.Unlock()
	best := len(ps)
	used := false
	for _, p := range ps {
		used = used || len(p.Apps) > 0
	}
	if !used || s.Running == nil {
		return ""
	}
	for name, path := range s.Running {
		for i := 0; i < best; i++ {
			for _, pat := range ps[i].Apps {
				if i < best && core.MatchProcess(pat, name, path) {
					best = i
				}
			}
		}
		if best == 0 {
			break
		}
	}
	if best == len(ps) {
		return ""
	}
	return ps[best].ID
}

// Watch suit les applications des profils et retire les réglages temporaires échus.
func (s *Server) Watch(every time.Duration) {
	missing := 0
	for ; ; time.Sleep(every) {
		s.dropExpired(time.Now())
		id := s.wanted()
		s.mu.Lock()
		cur := s.auto
		s.mu.Unlock()
		if id == "" && cur != "" {
			// Certains jeux se relancent eux-mêmes : on attend trois absences de suite.
			if missing++; missing < 3 {
				continue
			}
		}
		missing = 0
		s.setAuto(id)
	}
}

func (s *Server) dropExpired(now time.Time) {
	old := func(r *core.Rule) bool { return r.Temp && now.After(*r.Expires) }
	s.mu.Lock()
	n := 0
	for _, r := range s.cfg.Rules {
		if old(r) {
			n++
		}
	}
	s.mu.Unlock()
	if n == 0 {
		return
	}
	s.update(func(c *core.Config) error {
		keep := []*core.Rule{}
		for _, r := range c.Rules {
			if !old(r) {
				keep = append(keep, r)
			}
		}
		c.Rules = keep
		return nil
	})
}
