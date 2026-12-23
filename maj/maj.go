// Copyright (C) 2026 Les auteurs de Vanne
// SPDX-License-Identifier: GPL-3.0-only

// Package maj cherche si une version plus récente de Vanne est publiée. Il ne télécharge rien.
package maj

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"vanne/tr"
)

// Source est l'adresse interrogée ; les tests la remplacent.
var Source = "https://api.github.com/repos/Arenot2be/vanne/releases/latest"

var shape = regexp.MustCompile(`^v?(\d{1,5})\.(\d{1,5})\.(\d{1,5})$`)

func parse(s string) (v [3]int, ok bool) {
	m := shape.FindStringSubmatch(s)
	if m == nil {
		return v, false
	}
	for i := range v {
		v[i], _ = strconv.Atoi(m[i+1])
	}
	return v, true
}

// Newer dit si a est plus récente que b. Une version de travail (« dev ») n'est jamais dépassée.
func Newer(a, b string) bool {
	x, ok1 := parse(a)
	y, ok2 := parse(b)
	if !ok1 || !ok2 {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return false
}

// Page est construite ici : l'adresse ne vient jamais de la réponse reçue.
func Page(version string) string {
	return "https://github.com/Arenot2be/vanne/releases/tag/v" + version
}

// Latest donne le numéro de la dernière version publiée.
func Latest(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", Source, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Vanne")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", errors.New(tr.T("GitHub est injoignable"))
	}
	defer res.Body.Close()
	var d struct {
		Tag string `json:"tag_name"`
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&d) != nil {
		return "", errors.New(tr.T("GitHub n'a pas donné la dernière version"))
	}
	v, ok := parse(d.Tag)
	if !ok {
		return "", errors.New(tr.T("GitHub n'a pas donné la dernière version"))
	}
	return fmt.Sprintf("%d.%d.%d", v[0], v[1], v[2]), nil
}
