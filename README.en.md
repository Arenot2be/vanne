# Vanne

[Français](README.md) | **English**

Per-application network traffic control for Windows 10 and 11 (64-bit). Free and open source. *Vanne* is French for a sluice gate or valve.

![Activity page, with demo traffic](docs/apercu-en.png)

- **Limits** on download and upload, per application, connection, domain, address or port
- **Priorities**: one application goes ahead of the others, and nothing is slowed down while it is idle
- **Firewall**: allow, block or ask for each new connection
- **Quotas**: notify, slow down or block once an amount of data is reached
- **Schedules**, tags and filters to choose when and to what a rule applies
- **Profiles** (“Gaming”, “Night”…) to switch settings in one click, or automatically when a game starts
- **Temporary settings** (“block for 1 hour”) and one-click cutting of a connection
- **Statistics** and a connection log
- **Remote access** protected by a password, off by default
- **English and French** interface, following Windows or your choice in Settings

## Install

1. Download the archive from the [Releases](https://github.com/Arenot2be/vanne/releases) page and extract it.
2. Run `Vanne.exe` and accept the administrator prompt. Vanne then loads the WinDivert network driver.
3. Closing the window keeps Vanne running near the clock. Right-click its icon to pause the rules or quit.

In **Activity**, drag an application's valve to the left to limit it, or all the way right to open it again. If your network stops working, quit Vanne: its rules end at once.

## Good to know

- **Online games.** An anti-cheat may reject the WinDivert driver. Quit Vanne before starting a protected game; if the driver stays loaded, restart the PC or run `sc stop WinDivert` in an administrator terminal.
- **Antivirus.** Some classify WinDivert as a risky tool, because other programs use it too.
- **Priorities.** Enter your real connection speed in Settings.
- **Domains.** With encrypted DNS in the browser and QUIC, a domain may stay unknown; filter by application or address instead.
- Traffic inside the PC (localhost) and forwarded traffic (connection sharing, virtual machines) are not handled.

## Uninstall

Quit Vanne, then run `Vanne.exe --uninstall`. Automatic start, the installed copy and the driver are removed; you choose whether to keep your rules and statistics.

## Build

With Go (version in `go.mod`), on Linux, macOS or Git Bash:

    outils/compiler.sh 1.1.0

Outside Windows, `VANNE_LANG=en go run .` opens the interface with made-up traffic. `go test ./core` sends real TCP connections through the engine. The code and its comments are in French; interface texts are translated in `api/web/en.js` and `tr/tr.go`.

## Privacy and signing

Vanne sends nothing to its authors: [privacy policy](docs/CONFIDENTIALITE.md#english).

[Code signing policy](docs/SIGNATURE.md#english)

## License

Copyright (C) 2026 The Vanne authors.

Vanne is free software under the [GNU General Public License, version 3](LICENSE) (GPL-3.0-only). You may use, modify and redistribute it; any modified version you distribute must stay under this license, source code included. It comes without any warranty.

Vanne contains [WinDivert 2.2.2](https://github.com/basil00/WinDivert/tree/v2.2.2), used under the LGPL v3. Other licenses are listed in `LICENCES-TIERCES.txt`, included in each release.

Vanne is independent from NetLimiter and Locktime Software.
