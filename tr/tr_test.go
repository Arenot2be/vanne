// Copyright (C) 2026 Les auteurs de Vanne
// SPDX-License-Identifier: GPL-3.0-only

package tr

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func read(t *testing.T, p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// check : chaque texte employé est traduit, avec les mêmes marques, et rien ne traîne.
func check(t *testing.T, used map[string]string, en map[string]string, mark *regexp.Regexp) {
	marks := func(s string) []string { m := mark.FindAllString(s, -1); slices.Sort(m); return m }
	for k, where := range used {
		v, ok := en[k]
		if !ok {
			t.Errorf("%s : pas d'anglais pour « %s »", where, k)
		} else if !slices.Equal(marks(k), marks(v)) {
			t.Errorf("marques différentes : « %s » / « %s »", k, v)
		}
	}
	for k := range en {
		if used[k] == "" {
			t.Errorf("traduction inutilisée : « %s »", k)
		}
	}
}

func TestGo(t *testing.T) {
	used := map[string]string{}
	call := regexp.MustCompile(`tr\.T\(("(?:[^"\\]|\\.)*")\)`)
	plain := regexp.MustCompile(`(?:errors\.New|fmt\.Errorf)\("`)
	filepath.WalkDir("..", func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return err
		}
		s := read(t, p)
		for _, m := range call.FindAllStringSubmatch(s, -1) {
			k, _ := strconv.Unquote(m[1])
			used[k] = p
		}
		if m := plain.FindString(s); m != "" {
			t.Errorf("%s : message sans traduction après %s", p, m)
		}
		return nil
	})
	check(t, used, en, regexp.MustCompile(`%[a-z]`))
}

func TestInterface(t *testing.T) {
	js := read(t, "../api/web/en.js")
	js = js[strings.Index(js, "= {")+2 : strings.LastIndex(js, ";")]
	en := map[string]string{}
	if err := json.Unmarshal([]byte(js), &en); err != nil {
		t.Fatal(err)
	}
	app := read(t, "../api/web/app.js")
	used := map[string]string{}
	str := regexp.MustCompile(`'((?:[^'\\]|\\.)*)'`)
	// L('…') et L(condition ? '…' : '…', …)
	for _, m := range regexp.MustCompile(`\bL\((?:'(?:[^'\\]|\\.)*'|[^'()]*(?:'[a-z]+' )?\? '(?:[^'\\]|\\.)*' : '(?:[^'\\]|\\.)*')`).FindAllString(app, -1) {
		if i := strings.Index(m, " ? "); i > 0 && m[2] != '\'' {
			m = m[i:]
		}
		for _, x := range str.FindAllStringSubmatch(m, -1) {
			used[strings.ReplaceAll(x[1], `\\`, `\`)] = "app.js"
		}
	}
	check(t, used, en, regexp.MustCompile(`\{\d\}`))
}
