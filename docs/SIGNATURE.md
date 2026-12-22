# Code signing policy

*(English below, for the reviewers of the signing programme.)*

## Politique de signature du code

État : **demande à déposer auprès de SignPath Foundation.** Les versions actuelles ne sont pas signées.

- Seul `Vanne.exe` est signé, compilé par GitHub Actions à partir de la branche `main` de ce dépôt, puis étiqueté à la publication.
- Chaque signature est approuvée à la main par un approbateur.
- Le pilote WinDivert contenu dans `Vanne.exe` est repris tel quel de la version officielle 2.2.2, vérifiée à chaque compilation. Il n'est jamais signé séparément au nom de Vanne.

| Rôle | Personnes |
|---|---|
| Auteurs et relecteurs | [@Arenot2be](https://github.com/Arenot2be) |
| Approbateurs | [@Arenot2be](https://github.com/Arenot2be) |

Confidentialité : voir [CONFIDENTIALITE.md](CONFIDENTIALITE.md).

## English

Status: **application to SignPath Foundation not yet submitted.** Current releases are unsigned.

- Only `Vanne.exe` is signed. It is built by GitHub Actions from the `main` branch of this repository, then tagged on publication.
- Every signing request is approved manually.
- The WinDivert driver embedded in `Vanne.exe` is the unmodified official 2.2.2 release, checked on every build. It is never signed separately in Vanne's name.
- Authors, reviewers and approvers: [@Arenot2be](https://github.com/Arenot2be)
- Privacy policy: [CONFIDENTIALITE.md](CONFIDENTIALITE.md)

<!-- Après acceptation, remplacer les deux lignes « État / Status » par :
Free code signing provided by [SignPath.io](https://signpath.io), certificate by [SignPath Foundation](https://signpath.org).
-->
