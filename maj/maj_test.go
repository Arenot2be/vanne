// Copyright (C) 2026 Les auteurs de Vanne
// SPDX-License-Identifier: GPL-3.0-only

package maj

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"1.2.0", "1.1.9", true}, {"1.10.0", "1.9.0", true}, {"2.0.0", "1.9.9", true}, {"1.2.0", "1.2.0", false},
		{"1.1.0", "1.2.0", false}, {"v1.2.1", "1.2.0", true}, {"1.2.0", "dev", false}, {"9.9", "1.0.0", false}, {"", "1.0.0", false}} {
		if Newer(c.a, c.b) != c.want {
			t.Error(c)
		}
	}
}

func TestLatest(t *testing.T) {
	defer func(s string) { Source = s }(Source)
	for body, want := range map[string]string{`{"tag_name":"v1.3.0","html_url":"https://exemple.test"}`: "1.3.0",
		`{"tag_name":"v1/../../x"}`: "", `{"tag_name":""}`: "", `<html>`: ""} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) }))
		Source = s.URL
		got, err := Latest(context.Background())
		if got != want || (err == nil) != (want != "") {
			t.Error(body, got, err)
		}
		s.Close()
	}
	if _, err := Latest(context.Background()); err == nil {
		t.Error("serveur arrêté : une erreur était attendue")
	}
}
