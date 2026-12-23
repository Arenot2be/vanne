// Copyright (C) 2026 Les auteurs de Vanne
// SPDX-License-Identifier: GPL-3.0-only

// Package tr traduit les messages de Vanne. Le texte français sert de clé.
package tr

import "sync/atomic"

// System est la langue de Windows, utilisée quand aucune langue n'est choisie.
var System = "fr"

var current atomic.Value

// Apply choisit la langue ; "" reprend celle du système.
func Apply(l string) {
	if l == "" {
		l = System
	}
	current.Store(l)
}

func Lang() string {
	if l, ok := current.Load().(string); ok {
		return l
	}
	return System
}

// T traduit un message, qui peut contenir des marques de fmt.
func T(fr string) string {
	if Lang() == "en" {
		if s, ok := en[fr]; ok {
			return s
		}
	}
	return fr
}

var en = map[string]string{
	" (automatique)": " (automatic)",
	"un réglage temporaire doit avoir une fin": "a temporary setting must have an end",
	"aucune connexion n'a pu être coupée":      "no connection could be cut",
	"Ko/s":                                     "KB/s",
	"Mo/s":                                     "MB/s",
	"Go/s":                                     "GB/s",
	"Profil : %s":                              "Profile: %s",
	"Profil":                                   "Profile",
	"Normal":                                   "Normal",
	"Règles suspendues":                        "Rules paused",
	"Télécharger Vanne %s":                     "Download Vanne %s",
	"Vanne %s est disponible":                  "Vanne %s is available",
	"Cliquez ici pour ouvrir Vanne et la télécharger.":       "Click here to open Vanne and download it.",
	"GitHub est injoignable":                                 "GitHub cannot be reached",
	"GitHub n'a pas donné la dernière version":               "GitHub did not return the latest version",
	"donnez un nom au profil":                                "give the profile a name",
	"la règle « %s » dépend d'un profil qui n'existe plus":   "rule “%s” belongs to a profile that no longer exists",
	"ce profil n'existe plus":                                "this profile no longer exists",
	"nom de profil trop long (40 caractères au plus)":        "profile name too long (40 characters at most)",
	"un profil porte déjà ce nom":                            "a profile already has this name",
	"réglage inconnu":                                        "unknown setting",
	"Réseau local":                                           "Local network",
	" ou ":                                                   " or ",
	"cible de règle invalide":                                "invalid rule target",
	"limite invalide : le débit minimal est de 100 octets/s": "invalid limit: the minimum speed is 100 bytes/s",
	"niveau de priorité invalide":                            "invalid priority level",
	"règle de pare-feu invalide":                             "invalid firewall rule",
	"quota invalide":                                         "invalid quota",
	"type de règle inconnu":                                  "unknown rule type",
	"heure de début invalide":                                "invalid start time",
	"heure de fin invalide":                                  "invalid end time",
	"condition « %s » vide":                                  "empty “%s” condition",
	"valeur « %s » invalide (attendu : %s)":                  "invalid value “%s” (expected: %s)",
	"plage d'adresses « %s » invalide":                       "invalid address range “%s”",
	"adresse « %s » invalide":                                "invalid address “%s”",
	"nombre « %s » invalide":                                 "invalid number “%s”",
	"champ « %s » inconnu":                                   "unknown field “%s”",
	"un filtre doit avoir au moins une condition":            "a filter needs at least one condition",
	"donnez un nom au filtre":                                "give the filter a name",
	"filtre « %s » : %w":                                     "filter “%s”: %w",
	"Processus inconnu":                                      "Unknown process",
	"Règle":                                                  "Rule",
	"Règle « %s »":                                           "Rule “%s”",
	"Quota « %s » atteint":                                   "Quota “%s” reached",
	"Action par défaut":                                      "Default action",
	"Réponse pour cette session":                             "Answer for this session",
	"Réponse ponctuelle":                                     "One-time answer",
	"Quota atteint":                                          "Quota reached",
	"Réglages illisibles, remis à zéro : %v":                 "Settings could not be read and were reset: %v",
	"Accès à distance : %v":                                  "Remote access: %v",
	"Jeton invalide. Ouvrez Vanne depuis son icône.":         "Invalid token. Open Vanne from its icon.",
	"hôte refusé":                                            "host refused",
	"Session expirée":                                        "Session expired",
	"Votre compte permet seulement de consulter.":            "Your account can only view.",
	"Requête refusée":                                        "Request refused",
	"Trop d'essais. Réessayez dans une minute.":              "Too many attempts. Try again in a minute.",
	"Nom ou mot de passe incorrect.":                         "Wrong name or password.",
	"la règle « %s » dépend de ce quota : modifiez-la ou supprimez-la d'abord": "rule “%s” depends on this quota: edit or delete it first",
	"%s vers %s":                     "%s to %s",
	"langue inconnue":                "unknown language",
	"enregistrement impossible : %w": "could not save: %w",
	"période invalide":               "invalid period",
	"règle sans identifiant":         "rule without an ID",
	"ce filtre est utilisé par une règle : supprimez-la d'abord":                       "this filter is used by a rule: delete that rule first",
	"l'accès à distance se règle depuis le PC lui-même":                                "remote access can only be changed on the PC itself",
	"le port doit être compris entre 1024 et 65535":                                    "the port must be between 1024 and 65535",
	"créez d'abord un compte pour l'accès à distance":                                  "create an account for remote access first",
	"le délai de réponse doit être compris entre 5 et 120 secondes":                    "the time to answer must be between 5 and 120 seconds",
	"les comptes se gèrent depuis le PC lui-même":                                      "accounts can only be managed on the PC itself",
	"il faut un nom et un mot de passe d'au moins 8 caractères":                        "a name and a password of at least 8 characters are required",
	"cette demande a expiré":                                                           "this request has expired",
	"ce fichier n'est pas un export de Vanne":                                          "this file is not a Vanne export",
	"règle sans identifiant dans le fichier":                                           "rule without an ID in the file",
	"filtre sans identifiant dans le fichier":                                          "filter without an ID in the file",
	"flux non pris en charge":                                                          "streaming not supported",
	"adresse invalide":                                                                 "invalid address",
	"annuaire RDAP injoignable":                                                        "RDAP directory unreachable",
	"aucune fiche pour cette adresse":                                                  "no record for this address",
	"copie de %s impossible : %w":                                                      "could not copy %s: %w",
	"WinDivert.dll refuse de se charger : %w":                                          "WinDivert.dll could not be loaded: %w",
	"Vanne doit être lancé en tant qu'administrateur":                                  "Vanne must be run as administrator",
	"fichier du pilote introuvable : votre antivirus l'a peut-être mis en quarantaine": "driver file not found: your antivirus may have quarantined it",
	"Windows refuse la signature du pilote WinDivert":                                  "Windows rejected the WinDivert driver signature",
	"une autre version de WinDivert est déjà chargée : fermez le logiciel qui l'utilise ou redémarrez le PC": "another version of WinDivert is already loaded: close the program using it or restart the PC",
	"le pilote WinDivert est bloqué par un logiciel de sécurité ou un anti-triche":                           "the WinDivert driver is blocked by security software or an anti-cheat",
	"le service du pilote WinDivert ne peut pas démarrer : redémarrez le PC":                                 "the WinDivert driver service cannot start: restart the PC",
	"le service Windows « Moteur de filtrage de base » (BFE) est arrêté":                                     "the Windows “Base Filtering Engine” service (BFE) is stopped",
	"ouverture du pilote impossible : %w":                                                                    "could not open the driver: %w",
	"%s n'est pas un dossier normal":                                                                         "%s is not a regular folder",
	"la tâche planifiée n'a pas pu être supprimée":                                                           "the scheduled task could not be deleted",
	"copie dans Program Files impossible : %w":                                                               "could not copy to Program Files: %w",
	"Windows a refusé la création de la tâche planifiée":                                                     "Windows refused to create the scheduled task",
	"Système Windows": "Windows system",
	"Processus %d":    "Process %d",
	"Le dossier de données ne peut pas être préparé : %v": "The data folder could not be prepared: %v",
	"La base de statistiques ne s'ouvre pas : %v":         "The statistics database could not be opened: %v",
	"Réglages invalides : %v":                             "Invalid settings: %v",
	"Aucun port local disponible : %v":                    "No local port available: %v",
	"Retirer Vanne de ce PC (démarrage automatique, copie installée et pilote) ?\n\nQuittez d'abord Vanne depuis son icône près de l'horloge.": "Remove Vanne from this PC (automatic start, installed copy and driver)?\n\nFirst quit Vanne from its icon near the clock.",
	"Effacer aussi vos règles et vos statistiques ?":                                      "Also erase your rules and statistics?",
	"Vanne a été retiré. Les fichiers encore utilisés partiront au prochain redémarrage.": "Vanne has been removed. Files still in use will go at the next restart.",
	"Vanne ne peut pas démarrer":                                                          "Vanne cannot start",
	"Vanne tourne déjà.":                                                                  "Vanne is already running.",
	"Ouvrir Vanne":                                                                        "Open Vanne",
	"Suspendre toutes les règles":                                                         "Pause all rules",
	"Quitter":                                                                             "Quit",
	"Vanne : demande de connexion":                                                        "Vanne: connection request",
}
