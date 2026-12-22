// Copyright (C) 2026 Les auteurs de Vanne
// SPDX-License-Identifier: GPL-3.0-only

package win

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"

	"vanne/tr"
)

const taskName = "Vanne"

// SecureDir prépare un dossier que seuls Windows et les administrateurs peuvent modifier :
// un pilote et une DLL y sont chargés, un compte ordinaire ne doit pas pouvoir les remplacer.
func SecureDir() (string, error) {
	dir := filepath.Join(os.Getenv("ProgramData"), "Vanne")
	return dir, secure(dir)
}

func secure(dir string) error {
	if fi, err := os.Lstat(dir); err == nil && (!fi.IsDir() || fi.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0) {
		return fmt.Errorf(tr.T("%s n'est pas un dossier normal"), dir)
	}
	sd, err := windows.SecurityDescriptorFromString("O:BAG:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)")
	if err != nil {
		return err
	}
	sa := &windows.SecurityAttributes{Length: 24, SecurityDescriptor: sd}
	p, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	err = windows.CreateDirectory(p, sa)
	if err == nil {
		return nil
	}
	if !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return err
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, owner, nil, dacl, nil)
}

func sys(name string) string {
	d, err := windows.GetSystemDirectory()
	if err != nil {
		d = `C:\Windows\System32`
	}
	return filepath.Join(d, name)
}

func run(name string, args ...string) error {
	c := exec.Command(sys(name), args...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return c.Run()
}

func installed() string { return filepath.Join(os.Getenv("ProgramFiles"), "Vanne", "Vanne.exe") }

// Autostart lit ou change le lancement à l'ouverture de session. La tâche planifiée s'exécute
// avec les droits administrateur : elle vise donc une copie placée dans Program Files.
func Autostart(set *bool) (bool, error) {
	if set == nil {
		return run("schtasks.exe", "/query", "/tn", taskName) == nil, nil
	}
	if !*set {
		if on, _ := Autostart(nil); !on {
			return false, nil
		}
		if err := run("schtasks.exe", "/delete", "/f", "/tn", taskName); err != nil {
			return true, errors.New(tr.T("la tâche planifiée n'a pas pu être supprimée"))
		}
		return false, nil
	}
	self, err := os.Executable()
	if err != nil {
		return false, err
	}
	dst := installed()
	if !strings.EqualFold(self, dst) {
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return false, err
		}
		if err := copyFile(self, dst); err != nil {
			return false, fmt.Errorf(tr.T("copie dans Program Files impossible : %w"), err)
		}
	}
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return false, err
	}
	sid := u.User.Sid.String()
	xml := `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
<Triggers><LogonTrigger><Enabled>true</Enabled><UserId>` + sid + `</UserId></LogonTrigger></Triggers>
<Principals><Principal id="A"><UserId>` + sid + `</UserId><LogonType>InteractiveToken</LogonType><RunLevel>HighestAvailable</RunLevel></Principal></Principals>
<Settings><MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy><DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries><StopIfGoingOnBatteries>false</StopIfGoingOnBatteries><ExecutionTimeLimit>PT0S</ExecutionTimeLimit><Priority>5</Priority></Settings>
<Actions Context="A"><Exec><Command>"` + dst + `"</Command><Arguments>--discret</Arguments></Exec></Actions>
</Task>`
	dir, err := SecureDir()
	if err != nil {
		return false, err
	}
	f := filepath.Join(dir, "tache.xml")
	w, _ := windows.UTF16FromString(xml)
	b := []byte{0xff, 0xfe}
	for _, c := range w[:len(w)-1] {
		b = append(b, byte(c), byte(c>>8))
	}
	if err := os.WriteFile(f, b, 0o600); err != nil {
		return false, err
	}
	defer os.Remove(f)
	if err := run("schtasks.exe", "/create", "/f", "/tn", taskName, "/xml", f); err != nil {
		return false, errors.New(tr.T("Windows a refusé la création de la tâche planifiée"))
	}
	return true, nil
}

func copyFile(a, b string) error {
	in, err := os.Open(a)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(b)
	if err != nil {
		return err
	}
	if _, err = io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// Uninstall retire la tâche, la copie installée et le service du pilote. data efface aussi réglages et statistiques.
func Uninstall(data bool) {
	off := false
	Autostart(&off)
	run("sc.exe", "stop", "WinDivert")
	run("sc.exe", "delete", "WinDivert")
	later := func(p string) {
		if os.RemoveAll(p) != nil { // fichier en cours d'usage : au prochain démarrage
			if u, err := windows.UTF16PtrFromString(p); err == nil {
				windows.MoveFileEx(u, nil, windows.MOVEFILE_DELAY_UNTIL_REBOOT)
			}
		}
	}
	later(installed())
	later(filepath.Dir(installed()))
	dir := filepath.Join(os.Getenv("ProgramData"), "Vanne")
	if data {
		later(dir)
	} else {
		later(filepath.Join(dir, "WinDivert.dll"))
		later(filepath.Join(dir, "WinDivert64.sys"))
	}
}

func Message(title, text string) {
	t, _ := windows.UTF16PtrFromString(title)
	x, _ := windows.UTF16PtrFromString(text)
	windows.MessageBox(0, x, t, windows.MB_ICONINFORMATION|windows.MB_SETFOREGROUND)
}

func Confirm(title, text string) bool {
	t, _ := windows.UTF16PtrFromString(title)
	x, _ := windows.UTF16PtrFromString(text)
	r, _ := windows.MessageBox(0, x, t, windows.MB_YESNO|windows.MB_ICONQUESTION|windows.MB_SETFOREGROUND)
	return r == 6
}

// Language donne la langue d'affichage de Windows : fr si c'est le français, en sinon.
func Language() string {
	l, err := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME)
	if err == nil && len(l) > 0 && strings.HasPrefix(strings.ToLower(l[0]), "fr") {
		return "fr"
	}
	return "en"
}
