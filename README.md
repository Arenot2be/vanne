# Vanne

**Français** | [English](README.en.md)

Contrôle du trafic réseau par application, pour Windows 10 et 11 (64 bits). Gratuit et libre.

*Per-application network traffic control for Windows 10 and 11: live monitoring, speed limits, priorities, firewall, quotas and statistics. Available in English and French: see [README.en.md](README.en.md).*

![Page Activité, avec un trafic de démonstration](docs/apercu.png)

- **Limites** de descente et de montée, par application, connexion, domaine, adresse ou port
- **Priorités** : une application passe devant les autres, sans rien brider quand elle est inactive
- **Pare-feu** : autoriser, bloquer ou demander à chaque nouvelle connexion
- **Quotas** : prévenir, ralentir ou bloquer une fois le volume atteint
- **Horaires**, étiquettes et filtres pour préciser quand et à quoi s'applique une règle
- **Profils** (« Jeu », « Nuit »…) pour changer de réglages en un clic, ou automatiquement quand un jeu démarre
- **Réglages temporaires** (« bloquer pendant 1 heure ») et coupure d'une connexion en un clic
- **Statistiques** et journal des connexions
- **Accès à distance** protégé par mot de passe, désactivé au départ
- Interface en **français et en anglais**, selon la langue de Windows ou votre choix dans Réglages

## Installer

1. Téléchargez l'archive depuis la page [Releases](https://github.com/Arenot2be/vanne/releases) et extrayez-la.
2. Lancez `Vanne.exe` et acceptez la demande d'autorisation administrateur. Vanne charge alors le pilote réseau WinDivert.
3. Fermer la fenêtre laisse Vanne actif près de l'horloge. Un clic droit sur l'icône permet de suspendre les règles ou de quitter.

Dans **Activité**, glissez la vanne d'une application vers la gauche pour la limiter, tout à droite pour la rouvrir. En cas de coupure réseau, quittez Vanne : les règles cessent aussitôt.

## Bon à savoir

- **Jeux en ligne.** Un anti-triche peut refuser le pilote WinDivert. Quittez Vanne avant un jeu protégé ; si le pilote reste chargé, redémarrez le PC ou lancez `sc stop WinDivert` dans un terminal administrateur.
- **Antivirus.** Certains classent WinDivert parmi les outils à risque, car d'autres logiciels s'en servent.
- **Priorités.** Indiquez le débit réel de votre ligne dans Réglages.
- **Domaines.** Avec le DNS chiffré du navigateur et QUIC, un domaine peut rester inconnu ; filtrez alors par application ou par adresse.
- Le trafic interne au PC (localhost) et le trafic relayé (partage de connexion, machines virtuelles) ne sont pas gérés.

## Désinstaller

Quittez Vanne, puis lancez `Vanne.exe --desinstaller`. Le démarrage automatique, la copie installée et le pilote sont retirés ; vous choisissez de garder ou non règles et statistiques.

## Compiler

Avec Go (version indiquée dans `go.mod`), sous Linux, macOS ou Git Bash :

    outils/compiler.sh 1.0.0

Hors Windows, `go run .` ouvre l'interface avec un trafic fictif. `go test ./core` fait passer de vraies connexions TCP dans le moteur.

## Confidentialité et signature

Vanne n'envoie rien à ses auteurs : [politique de confidentialité](docs/CONFIDENTIALITE.md).

[Code signing policy (politique de signature du code)](docs/SIGNATURE.md)

## Licence

Copyright (C) 2026 Les auteurs de Vanne.

Vanne est un logiciel libre, distribué sous [licence publique générale GNU, version 3](LICENSE) (GPL-3.0-only). Vous pouvez l'utiliser, le modifier et le redistribuer ; une version modifiée que vous distribuez doit rester sous cette licence, code source compris. Il est fourni sans aucune garantie.

Vanne contient [WinDivert 2.2.2](https://github.com/basil00/WinDivert/tree/v2.2.2), utilisé sous LGPL v3. Les autres licences figurent dans `LICENCES-TIERCES.txt`, joint à chaque version.

Vanne est indépendant de NetLimiter et de Locktime Software.
