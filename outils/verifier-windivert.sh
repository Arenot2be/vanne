#!/usr/bin/env bash
# Copyright (C) 2026 Les auteurs de Vanne
# SPDX-License-Identifier: GPL-3.0-only
# Vérifie que les fichiers du pilote sont ceux de la version officielle de WinDivert.
set -euo pipefail
cd "$(dirname "$0")/.."
t="$(mktemp -d)"; trap 'rm -rf "$t"' EXIT
curl -fsSL -o "$t/w.zip" https://github.com/basil00/WinDivert/releases/download/v2.2.2/WinDivert-2.2.2-A.zip
echo "63cb41763bb4b20f600b6de04e991a9c2be73279e317d4d82f237b150c5f3f15  $t/w.zip" | sha256sum -c -
unzip -q "$t/w.zip" -d "$t"
for f in WinDivert.dll WinDivert64.sys; do cmp "$t/WinDivert-2.2.2-A/x64/$f" "divert/bin/$f"; done
cmp "$t/WinDivert-2.2.2-A/include/windivert.h" divert/testdata/windivert.h
echo "WinDivert : fichiers officiels"
