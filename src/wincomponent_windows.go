//go:build windows

package main

// Windows hooks for the component install: HKLM Uninstall registry,
// UAC relaunch (ShellExecuteEx "runas", waited), deferred deletion
// (MoveFileEx DELAY_UNTIL_REBOOT), Windows Terminal fragment.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	procShellExecuteEx = shell32.NewProc("ShellExecuteExW")
	procMoveFileExW    = kernel32.NewProc("MoveFileExW")
	procRegCreateKeyEx = advapi32.NewProc("RegCreateKeyExW")
	procRegDeleteKeyW  = advapi32.NewProc("RegDeleteKeyW")
	procWaitForSingle  = kernel32.NewProc("WaitForSingleObject")
	procGetExitCode    = kernel32.NewProc("GetExitCodeProcess")
)

const uninstallSubkey = `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\WSLe`

func regSetValue(h uintptr, name string, value interface{}) error {
	n, _ := syscall.UTF16PtrFromString(name)
	switch v := value.(type) {
	case string:
		p, _ := syscall.UTF16FromString(v)
		r, _, _ := procRegSetValueExW.Call(h, uintptr(unsafe.Pointer(n)), 0, 1, // REG_SZ
			uintptr(unsafe.Pointer(&p[0])), uintptr(len(p)*2))
		if r != 0 {
			return fmt.Errorf(L("RegSetValueEx %s (code %d)", "RegSetValueEx %s (codice %d)"), name, r)
		}
	case uint32:
		r, _, _ := procRegSetValueExW.Call(h, uintptr(unsafe.Pointer(n)), 0, 4, // REG_DWORD
			uintptr(unsafe.Pointer(&v)), 4)
		if r != 0 {
			return fmt.Errorf(L("RegSetValueEx %s (code %d)", "RegSetValueEx %s (codice %d)"), name, r)
		}
	}
	return nil
}

func registerUninstall(values map[string]interface{}) error {
	sub, _ := syscall.UTF16PtrFromString(uninstallSubkey)
	var h uintptr
	var disp uint32
	r, _, _ := procRegCreateKeyEx.Call(hkeyLocalMachine,
		uintptr(unsafe.Pointer(sub)), 0, 0, 0, keyRead|keyWrite, 0,
		uintptr(unsafe.Pointer(&h)), uintptr(unsafe.Pointer(&disp)))
	if r != 0 {
		return fmt.Errorf(L("RegCreateKeyEx HKLM\\%s (code %d)", "RegCreateKeyEx HKLM\\%s (codice %d)"), uninstallSubkey, r)
	}
	defer procRegCloseKey.Call(h)
	for name, value := range values {
		if err := regSetValue(h, name, value); err != nil {
			return err
		}
	}
	return nil
}

func unregisterUninstall() error {
	sub, _ := syscall.UTF16PtrFromString(uninstallSubkey)
	r, _, _ := procRegDeleteKeyW.Call(hkeyLocalMachine, uintptr(unsafe.Pointer(sub)))
	if r != 0 && r != 2 { // 2 = not found: already gone
		return fmt.Errorf(L("RegDeleteKey HKLM\\%s (code %d)", "RegDeleteKey HKLM\\%s (codice %d)"), uninstallSubkey, r)
	}
	return nil
}

func registeredSourceDir() string {
	h, err := openEnvKey(hkeyLocalMachine, uninstallSubkey, false)
	if err != nil {
		return ""
	}
	defer procRegCloseKey.Call(h)
	name, _ := syscall.UTF16PtrFromString("WSLeSourceDir")
	var typ, size uint32
	r, _, _ := procRegQueryValueExW.Call(h, uintptr(unsafe.Pointer(name)), 0,
		uintptr(unsafe.Pointer(&typ)), 0, uintptr(unsafe.Pointer(&size)))
	if r != 0 || size == 0 {
		return ""
	}
	buf := make([]uint16, size/2+1)
	r, _, _ = procRegQueryValueExW.Call(h, uintptr(unsafe.Pointer(name)), 0,
		uintptr(unsafe.Pointer(&typ)), uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&size)))
	if r != 0 {
		return ""
	}
	return syscall.UTF16ToString(buf)
}

// removeDirFromPaths removes dir from user and system PATH values.
func removeDirFromPaths(dir string) {
	for _, e := range []struct {
		root   uintptr
		subkey string
	}{{hkeyCurrentUser, userEnvSubkey}, {hkeyLocalMachine, systemEnvSubkey}} {
		current, err := readPathValue(e.root, e.subkey)
		if err != nil {
			continue
		}
		if newValue, changed := removeFromPathValue(current, dir); changed {
			writePathValue(e.root, e.subkey, newValue)
		}
	}
}

// scheduleDelete deletes path now if possible, else at next reboot
// (MoveFileEx MOVEFILE_DELAY_UNTIL_REBOOT).
func scheduleDelete(path string) {
	if err := os.Remove(path); err == nil {
		return
	}
	p, _ := syscall.UTF16PtrFromString(path)
	procMoveFileExW.Call(uintptr(unsafe.Pointer(p)), 0, 0x4)
}

type shellExecuteInfo struct {
	cbSize        uint32
	fMask         uint32
	hwnd          uintptr
	verb          *uint16
	file          *uint16
	parameters    *uint16
	directory     *uint16
	show          int32
	instApp       uintptr
	idList        uintptr
	class         *uint16
	hkeyClass     uintptr
	hotKey        uint32
	iconOrMonitor uintptr
	process       uintptr
}

// relaunchElevated restarts wsle.exe elevated via UAC ("runas") and
// waits for it, returning its exit code.
func relaunchElevated(args []string) (int, error) {
	exe := selfExePath()
	if exe == "" {
		return 1, fmt.Errorf("%s", L("cannot determine the wsle.exe path",
			"impossibile determinare il percorso di wsle.exe"))
	}
	verb, _ := syscall.UTF16PtrFromString("runas")
	file, _ := syscall.UTF16PtrFromString(exe)
	params, _ := syscall.UTF16PtrFromString(strings.Join(args, " "))
	info := shellExecuteInfo{
		fMask:      0x00000040, // SEE_MASK_NOCLOSEPROCESS
		verb:       verb,
		file:       file,
		parameters: params,
		show:       1, // SW_SHOWNORMAL
	}
	info.cbSize = uint32(unsafe.Sizeof(info))
	r, _, callErr := procShellExecuteEx.Call(uintptr(unsafe.Pointer(&info)))
	if r == 0 {
		return 1, fmt.Errorf(L("UAC elevation failed: %v", "elevazione UAC fallita: %v"), callErr)
	}
	if info.process == 0 {
		return 0, nil
	}
	defer syscall.CloseHandle(syscall.Handle(info.process))
	procWaitForSingle.Call(info.process, 0xFFFFFFFF)
	var code uint32
	procGetExitCode.Call(info.process, uintptr(unsafe.Pointer(&code)))
	return int(code), nil
}

// terminalFragmentDir: machine-wide Windows Terminal fragments, only
// when Windows Terminal looks installed.
func terminalFragmentDir() string {
	programData := os.Getenv("ProgramData")
	if programData == "" {
		programData = `C:\ProgramData`
	}
	detected := false
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		if matches, _ := filepath.Glob(filepath.Join(local, "Packages", "Microsoft.WindowsTerminal*")); len(matches) > 0 {
			detected = true
		}
	}
	if _, err := os.Stat(filepath.Join(programData, "Microsoft", "Windows Terminal")); err == nil {
		detected = true
	}
	if !detected {
		return ""
	}
	return filepath.Join(programData, "Microsoft", "Windows Terminal", "Fragments", "WSLe")
}

func installTerminalFragment(exePath string) string {
	dir := terminalFragmentDir()
	if dir == "" {
		return ""
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ""
	}
	path := filepath.Join(dir, "wsle.json")
	if err := os.WriteFile(path, terminalFragmentJSON(exePath), 0o644); err != nil {
		return ""
	}
	note := L("Windows Terminal profile \"WSLe\" added ("+path+").",
		"Profilo Windows Terminal \"WSLe\" aggiunto ("+path+").")
	// copyOnSelect and paste/copy bindings are global Terminal
	// settings, not fragment settings: patch the current user's
	// settings.json so selection copies automatically and Ctrl+V
	// pastes, with no clipboard commands in normal use.
	if updated := applyTerminalClipboardSettings(terminalSettingsCandidates(os.Getenv("LOCALAPPDATA"))); len(updated) > 0 {
		note += "\n" + L(
			"Native copy & paste enabled in Windows Terminal (select text = copy, Ctrl+V = paste; backup: settings.json.wsle-bak).",
			"Copia e incolla nativi abilitati in Windows Terminal (selezione = copia, Ctrl+V = incolla; backup: settings.json.wsle-bak).")
	}
	return note
}

func removeTerminalFragment() {
	dir := terminalFragmentDir()
	if dir == "" {
		return
	}
	os.Remove(filepath.Join(dir, "wsle.json"))
	os.Remove(dir) // only succeeds when empty
	_ = time.Now
}
