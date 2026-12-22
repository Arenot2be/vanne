// Copyright (C) 2026 Les auteurs de Vanne
// SPDX-License-Identifier: GPL-3.0-only

// Package store conserve réglages (JSON) et statistiques (SQLite).
package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
	"vanne/core"
)

type Store struct {
	db  *sql.DB
	dir string
}

func Open(dir string) (*Store, error) {
	db, err := sql.Open("sqlite", filepath.Join(dir, "stats.db")+"?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`
CREATE TABLE IF NOT EXISTS app(key TEXT PRIMARY KEY, name TEXT, path TEXT, service TEXT, last INTEGER);
CREATE TABLE IF NOT EXISTS usage(t INTEGER, app TEXT, zone TEXT, down INTEGER, up INTEGER, PRIMARY KEY(t,app,zone)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS host(day TEXT, app TEXT, host TEXT, zone TEXT, down INTEGER, up INTEGER, PRIMARY KEY(day,app,host,zone)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS conn(id INTEGER PRIMARY KEY, t INTEGER, app TEXT, name TEXT, host TEXT, remote TEXT, proto TEXT, incoming INTEGER, denied INTEGER, why TEXT, down INTEGER, up INTEGER, secs INTEGER);
CREATE INDEX IF NOT EXISTS conn_t ON conn(t);
CREATE TABLE IF NOT EXISTS quota(id TEXT PRIMARY KEY, start INTEGER, used INTEGER);`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db, dir}, nil
}

func (s *Store) Close() { s.db.Close() }

const bucket = 300 // secondes

func (s *Store) Usage(t time.Time, m map[core.UseKey][2]int64, apps map[string]core.App) {
	tx, err := s.db.Begin()
	if err != nil {
		return
	}
	defer tx.Rollback()
	b, day := t.Unix()/bucket*bucket, t.Format("2006-01-02")
	for k, v := range m {
		tx.Exec(`INSERT INTO usage VALUES(?,?,?,?,?) ON CONFLICT DO UPDATE SET down=down+excluded.down, up=up+excluded.up`, b, k.App, k.Zone, v[0], v[1])
		tx.Exec(`INSERT INTO host VALUES(?,?,?,?,?,?) ON CONFLICT DO UPDATE SET down=down+excluded.down, up=up+excluded.up`, day, k.App, k.Host, k.Zone, v[0], v[1])
	}
	for _, a := range apps {
		tx.Exec(`INSERT INTO app VALUES(?,?,?,?,?) ON CONFLICT DO UPDATE SET name=excluded.name, path=excluded.path, last=excluded.last`, a.Key, a.Name, a.Path, a.Service, t.Unix())
	}
	tx.Commit()
}

func (s *Store) Conns(l []core.LogEntry) {
	tx, err := s.db.Begin()
	if err != nil {
		return
	}
	defer tx.Rollback()
	for _, e := range l {
		tx.Exec(`INSERT INTO conn(t,app,name,host,remote,proto,incoming,denied,why,down,up,secs) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
			e.Time, e.App, e.Name, e.Host, e.Remote, e.Proto, e.In, e.Denied, e.Why, e.Down, e.Up, e.Secs)
	}
	tx.Commit()
}

func (s *Store) SaveQuota(id string, start time.Time, used int64) {
	s.db.Exec(`INSERT INTO quota VALUES(?,?,?) ON CONFLICT DO UPDATE SET start=excluded.start, used=excluded.used`, id, start.Unix(), used)
}

func (s *Store) LoadQuota(id string) (time.Time, int64) {
	var t, u int64
	if s.db.QueryRow(`SELECT start,used FROM quota WHERE id=?`, id).Scan(&t, &u) != nil {
		return time.Time{}, 0
	}
	return time.Unix(t, 0), u
}

func (s *Store) Prune(set core.Settings) {
	now := time.Now()
	if d := set.StatsDays; d > 0 {
		s.db.Exec(`DELETE FROM usage WHERE t<?`, now.AddDate(0, 0, -d).Unix())
		s.db.Exec(`DELETE FROM host WHERE day<?`, now.AddDate(0, 0, -d).Format("2006-01-02"))
	}
	if d := set.LogDays; d > 0 {
		s.db.Exec(`DELETE FROM conn WHERE t<?`, now.AddDate(0, 0, -d).Unix())
	}
}

func (s *Store) Clear() error {
	_, err := s.db.Exec(`DELETE FROM usage; DELETE FROM host; DELETE FROM conn; VACUUM`)
	return err
}

type Row struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	Down int64  `json:"down"`
	Up   int64  `json:"up"`
}

func (s *Store) rows(q string, a ...any) ([]Row, error) {
	r, err := s.db.Query(q, a...)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	out := []Row{}
	for r.Next() {
		var x Row
		if err := r.Scan(&x.Key, &x.Name, &x.Down, &x.Up); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, r.Err()
}

// Stats renvoie le trafic entre deux instants : par application, par hôte et par tranche de temps.
func (s *Store) Stats(from, to time.Time, app, zone string) (map[string]any, error) {
	w, args := ` WHERE t>=? AND t<?`, []any{from.Unix() / bucket * bucket, to.Unix()}
	hw, hargs := ` WHERE day>=? AND day<=?`, []any{from.Format("2006-01-02"), to.Add(-time.Second).Format("2006-01-02")}
	if zone != "" {
		w, args = w+` AND zone=?`, append(args, zone)
		hw, hargs = hw+` AND zone=?`, append(hargs, zone)
	}
	apps, err := s.rows(`SELECT u.app, COALESCE(a.name,u.app), SUM(down), SUM(up) FROM usage u LEFT JOIN app a ON a.key=u.app`+w+` GROUP BY u.app ORDER BY SUM(down)+SUM(up) DESC`, args...)
	if err != nil {
		return nil, err
	}
	if app != "" {
		w, args = w+` AND app=?`, append(args, app)
		hw, hargs = hw+` AND app=?`, append(hargs, app)
	}
	hosts, err := s.rows(`SELECT host, host, SUM(down), SUM(up) FROM host`+hw+` GROUP BY host ORDER BY SUM(down)+SUM(up) DESC LIMIT 100`, hargs...)
	if err != nil {
		return nil, err
	}
	fmtS, step := "%Y-%m-%d", "day"
	switch d := to.Sub(from); {
	case d <= 2*time.Hour:
		fmtS, step = "%Y-%m-%dT%H:%M", "min"
	case d <= 49*time.Hour:
		fmtS, step = "%Y-%m-%dT%H:00", "hour"
	case d > 100*24*time.Hour:
		fmtS, step = "%Y-%m", "month"
	}
	series, err := s.rows(`SELECT strftime('`+fmtS+`',t,'unixepoch','localtime') k, '', SUM(down), SUM(up) FROM usage`+w+` GROUP BY k ORDER BY k`, args...)
	if err != nil {
		return nil, err
	}
	return map[string]any{"apps": apps, "hosts": hosts, "series": series, "step": step}, nil
}

func (s *Store) Log(q string, denied bool, before int64, limit int) ([]map[string]any, error) {
	if before <= 0 {
		before = 1 << 62
	}
	r, err := s.db.Query(`SELECT id,t,app,name,host,remote,proto,incoming,denied,why,down,up,secs FROM conn
WHERE id<? AND (?='' OR instr(lower(name||' '||host||' '||remote),lower(?))>0) AND (?=0 OR denied=1) ORDER BY id DESC LIMIT ?`, before, q, q, denied, limit)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	out := []map[string]any{}
	for r.Next() {
		var id, t, down, up, secs int64
		var app, name, host, remote, proto, why string
		var in, den bool
		if err := r.Scan(&id, &t, &app, &name, &host, &remote, &proto, &in, &den, &why, &down, &up, &secs); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"id": id, "time": t, "app": app, "name": name, "host": host, "remote": remote, "proto": proto, "in": in, "denied": den, "why": why, "down": down, "up": up, "secs": secs})
	}
	return out, r.Err()
}

func (s *Store) Apps() ([]Row, error) {
	return s.rows(`SELECT key,name,0,0 FROM app ORDER BY name COLLATE NOCASE`)
}

func (s *Store) LoadConfig() (*core.Config, error) {
	c := core.DefaultConfig()
	b, err := os.ReadFile(filepath.Join(s.dir, "config.json"))
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err == nil {
		err = json.Unmarshal(b, c)
	}
	if err != nil { // fichier abîmé : on le garde de côté plutôt que de l'écraser
		os.Rename(filepath.Join(s.dir, "config.json"), filepath.Join(s.dir, "config.abime.json"))
		return core.DefaultConfig(), err
	}
	return c, nil
}

func (s *Store) SaveConfig(c *core.Config) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	p := filepath.Join(s.dir, "config.json")
	if err := os.WriteFile(p+".tmp", b, 0o600); err != nil {
		return err
	}
	return os.Rename(p+".tmp", p)
}
