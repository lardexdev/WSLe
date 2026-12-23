//go:build windows

package main

// Windows PATH management through the registry (advapi32) plus a
// WM_SETTINGCHANGE broadcast so new terminals pick it up.
//   - wsle --setup-path: user PATH (HKCU\Environment), no admin needed
//   - running wsle.exe as administrator: its folder is added to the
//     system PATH automatically (HKLM ...\Session Manager\Environment)
//   - wsle --remove-path: removes it wherever it is present (system
//     removal needs administrator rights)
// All operations are idempotent. No PowerShell.

import (
	"fmt"
	"syscall"
	"unsafe"
)

var (
	advapi32 = syscall.NewLazyDLL("advapi32.dll")
	user32   = syscall.NewLazyDLL("user32.dll")

	procRegOpenKeyExW       = advapi32.NewProc("RegOpenKeyExW")
	procRegQueryValueExW    = advapi32.NewProc("RegQueryValueExW")
	procRegSetValueExW      = advapi32.NewProc("RegSetValueExW")
	procRegDeleteValueW     = advapi32.NewProc("RegDeleteValueW")
	procRegCloseKey         = advapi32.NewProc("RegCloseKey")
	procSendMessageTimeoutW = user32.NewProc("SendMessageTimeoutW")
)

const (
	hkeyCurrentUser  = uintptr(0x80000001)
	hkeyLocalMachine = uintptr(0x80000002)
	keyRead          = 0x20019
	keyWrite         = 0x20006
	regExpandSz      = 2

	userEnvSubkey   = "Environment"
	systemEnvSubkey = `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`
)

func openEnvKey(root uintptr, subkey string, write bool) (uintptr, error) {
	sub, _ := syscall.UTF16PtrFromString(subkey)
	access := uintptr(keyRead)
	if write {
		access = keyRead | keyWrite
	}
	var h uintptr
	r, _, _ := procRegOpenKeyExW.Call(root, uintptr(unsafe.Pointer(sub)), 0, access, uintptr(unsafe.Pointer(&h)))
	if r != 0 {
		return 0, fmt.Errorf(L("RegOpenKeyEx %s %s (code %d)", "RegOpenKeyEx %s %s (codice %d)"), rootName(root), subkey, r)
	}
	return h, nil
}

func rootName(root uintptr) string {
	if root == hkeyLocalMachine {
		return "HKLM"
	}
	return "HKCU"
}

func readPathValue(root uintptr, subkey string) (string, error) {
	h, err := openEnvKey(root, subkey, false)
	if err != nil {
		return "", err
	}
	defer procRegCloseKey.Call(h)
	name, _ := syscall.UTF16PtrFromString("Path")
	var typ uint32
	var size uint32
	r, _, _ := procRegQueryValueExW.Call(h, uintptr(unsafe.Pointer(name)), 0,
		uintptr(unsafe.Pointer(&typ)), 0, uintptr(unsafe.Pointer(&size)))
	if r != 0 {
		return "", nil // no Path value yet: empty
	}
	buf := make([]uint16, size/2+1)
	r, _, _ = procRegQueryValueExW.Call(h, uintptr(unsafe.Pointer(name)), 0,
		uintptr(unsafe.Pointer(&typ)), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if r != 0 {
		return "", fmt.Errorf("%s", L(
			fmt.Sprintf("reading the %s Path failed (code %d)", rootName(root), r),
			fmt.Sprintf("lettura del Path %s fallita (codice %d)", rootName(root), r)))
	}
	return syscall.UTF16ToString(buf), nil
}

func writePathValue(root uintptr, subkey, value string) error {
	h, err := openEnvKey(root, subkey, true)
	if err != nil {
		return err
	}
	defer procRegCloseKey.Call(h)
	name, _ := syscall.UTF16PtrFromString("Path")
	if value == "" {
		procRegDeleteValueW.Call(h, uintptr(unsafe.Pointer(name)))
	} else {
		p, _ := syscall.UTF16FromString(value)
		r, _, _ := procRegSetValueExW.Call(h, uintptr(unsafe.Pointer(name)), 0, regExpandSz,
			uintptr(unsafe.Pointer(&p[0])), uintptr(len(p)*2))
		if r != 0 {
			return fmt.Errorf("%s", L(
				fmt.Sprintf("writing the %s Path failed (code %d)", rootName(root), r),
				fmt.Sprintf("scrittura del Path %s fallita (codice %d)", rootName(root), r)))
		}
	}
	broadcastEnvChange()
	return nil
}

// broadcastEnvChange: new processes re-read the PATH. Terminals that
// are already open must be reopened.
func broadcastEnvChange() {
	env, _ := syscall.UTF16PtrFromString("Environment")
	var result uintptr
	procSendMessageTimeoutW.Call(0xFFFF, 0x001A, 0, uintptr(unsafe.Pointer(env)),
		0x0002, 5000, uintptr(unsafe.Pointer(&result))) // HWND_BROADCAST, WM_SETTINGCHANGE, SMTO_ABORTIFHUNG
}

// setupPath adds the wsle.exe folder to the user PATH (no admin).
func setupPath() (int, error) {
	dir := exeDir()
	if dir == "" {
		return 1, fmt.Errorf("%s", L("cannot determine the wsle.exe folder", "impossibile determinare la cartella di wsle.exe"))
	}
	current, err := readPathValue(hkeyCurrentUser, userEnvSubkey)
	if err != nil {
		return 1, err
	}
	newValue, changed := addToPathValue(current, dir)
	if !changed {
		fmt.Println(L(
			dir+" is already in the user PATH: wsle works from any new terminal.",
			dir+" è già nel PATH utente: wsle funziona da qualsiasi nuovo terminale."))
		return 0, nil
	}
	if err := writePathValue(hkeyCurrentUser, userEnvSubkey, newValue); err != nil {
		return 1, err
	}
	fmt.Println(L("Added to the user PATH: "+dir, "Aggiunto al PATH utente: "+dir))
	fmt.Println(L(
		"Open a NEW terminal (cmd/PowerShell/Windows Terminal) and type: wsle --help",
		"Apri un NUOVO terminale (cmd/PowerShell/Windows Terminal) e digita: wsle --help"))
	fmt.Println(L(
		"Terminals that are already open do not see the new PATH: reopen them.",
		"I terminali già aperti non vedono il nuovo PATH: riaprili."))
	return 0, nil
}

// ensureAdminPath runs on every elevated launch: the wsle.exe folder
// is added to the SYSTEM PATH automatically. Returns true when it was
// just added. Silent when already present.
func ensureAdminPath() bool {
	if !isElevated() {
		return false
	}
	dir := exeDir()
	if dir == "" {
		return false
	}
	current, err := readPathValue(hkeyLocalMachine, systemEnvSubkey)
	if err != nil {
		fmt.Println(L(
			"WSLe (administrator): could not read the system PATH: "+err.Error(),
			"WSLe (amministratore): lettura del PATH di sistema fallita: "+err.Error()))
		return false
	}
	newValue, changed := addToPathValue(current, dir)
	if !changed {
		return false
	}
	if err := writePathValue(hkeyLocalMachine, systemEnvSubkey, newValue); err != nil {
		fmt.Println(L(
			"WSLe (administrator): could not update the system PATH: "+err.Error(),
			"WSLe (amministratore): aggiornamento del PATH di sistema fallito: "+err.Error()))
		return false
	}
	fmt.Println(L(
		"WSLe (administrator): added "+dir+" to the system PATH.",
		"WSLe (amministratore): aggiunto "+dir+" al PATH di sistema."))
	fmt.Println(L(
		"Open a NEW terminal and type wsle from anywhere. Terminals already open must be reopened.",
		"Apri un NUOVO terminale e digita wsle da qualsiasi cartella. I terminali già aperti vanno riaperti."))
	return true
}

// removePath removes the wsle.exe folder from the user PATH and, when
// present there, from the system PATH (administrator required).
func removePath() (int, error) {
	dir := exeDir()
	removed := false
	if current, err := readPathValue(hkeyCurrentUser, userEnvSubkey); err == nil {
		if newValue, changed := removeFromPathValue(current, dir); changed {
			if err := writePathValue(hkeyCurrentUser, userEnvSubkey, newValue); err != nil {
				return 1, err
			}
			fmt.Println(L("Removed from the user PATH: "+dir, "Rimosso dal PATH utente: "+dir))
			removed = true
		}
	}
	if current, err := readPathValue(hkeyLocalMachine, systemEnvSubkey); err == nil && pathContains(current, dir) {
		if !isElevated() {
			fmt.Println(L(
				dir+" is also in the system PATH: run wsle.exe as administrator and repeat wsle --remove-path to remove it there too.",
				dir+" è anche nel PATH di sistema: esegui wsle.exe come amministratore e ripeti wsle --remove-path per rimuoverlo anche da lì."))
		} else {
			newValue, _ := removeFromPathValue(current, dir)
			if err := writePathValue(hkeyLocalMachine, systemEnvSubkey, newValue); err != nil {
				return 1, err
			}
			fmt.Println(L("Removed from the system PATH: "+dir, "Rimosso dal PATH di sistema: "+dir))
			removed = true
		}
	}
	if !removed {
		fmt.Println(L(
			dir+" is not in the PATH: nothing to remove.",
			dir+" non è nel PATH: nulla da rimuovere."))
	} else {
		fmt.Println(L(
			"New terminals will no longer find wsle without its full path.",
			"I nuovi terminali non troveranno più wsle senza percorso completo."))
	}
	return 0, nil
}
