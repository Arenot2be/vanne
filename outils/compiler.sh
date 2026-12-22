#!/usr/bin/env bash
# Copyright (C) 2026 Les auteurs de Vanne
# SPDX-License-Identifier: GPL-3.0-only
# Compile Vanne.exe et prépare le dossier à distribuer.  Usage : outils/compiler.sh 1.0.0
set -euo pipefail
cd "$(dirname "$0")/.."
V="${1:?version attendue, par exemple 1.0.0}"
[[ "$V" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "version invalide : $V" >&2; exit 1; }
go run github.com/tc-hib/go-winres@v0.3.3 make --arch amd64 --in winres/winres.json --product-version "$V.0" --file-version "$V.0"
rm -rf sortie && mkdir -p sortie/Vanne
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-H windowsgui -s -w -X main.version=$V" -o sortie/Vanne/Vanne.exe .
cp LICENSE README.md README.en.md sortie/Vanne/
{
  echo "Vanne contient les composants libres suivants."
  printf '\n===== WinDivert 2.2.2 (https://github.com/basil00/WinDivert) =====\n\n'; cat divert/bin/LICENSE
  printf '\n===== Go =====\n\n'; cat "$(go env GOROOT)/LICENSE"
  CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go list -deps -f '{{with .Module}}{{if .Version}}{{.Path}}|{{.Version}}|{{.Dir}}{{end}}{{end}}' . | sort -u | while IFS='|' read -r p v d; do
    f="$(find "$d" -iname 'licen[sc]e*' -type f ! -path '*/testdata/*' | sort)"
    [ -n "$f" ] || { echo "licence introuvable : $p" >&2; exit 1; }
    while read -r x; do printf '\n===== %s %s =====\n\n' "$p" "$v"; cat "$x"; done <<<"$f"
  done
} > sortie/Vanne/LICENCES-TIERCES.txt
echo "sortie/Vanne prêt"
