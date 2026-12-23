package main

// Install WSLe as a Windows component: wsle.exe copied to
// C:\Windows\System32\wsle.exe, next to wsl.exe. System32 is already
// on the system PATH for every user and writable only by
// administrators, so no PATH entry of our own is added (and none is
// removed on uninstall: System32 must stay on the PATH). The app is
// registered under HKLM ...\Uninstall\WSLe so it shows in
// Settings > Apps with a working uninstaller, and a Windows Terminal
// profile fragment is dropped when Windows Terminal is detected.
//
// There is deliberately no separate install command: running
// wsle.exe as administrator with no arguments (right-click > Run as
// administrator) IS the component install, with a clear
// confirmation. --uninstall-windows removes the component; distro
// data and the cached ISO are kept unless explicitly deleted.
//   wsle --unregister Arch     distro only, component untouched
//
// Running elevated with no arguments offers the component install
// when wsle.exe is not in System32 yet, then shows status. Arch is
// never booted as administrator.

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// systemExePath is where the component lives: System32, like wsl.exe.
// WSLE_TEST_SYSTEM_DIR overrides it for tests/simulation.
func systemExePath() string {
	if v := os.Getenv("WSLE_TEST_SYSTEM_DIR"); v != "" {
		return filepath.Join(v, "wsle.exe")
	}
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	return filepath.Join(root, "System32", "wsle.exe")
}

func selfExePath() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	abs, err := filepath.Abs(exe)
	if err != nil {
		return exe
	}
	return abs
}

// samePath compares Windows paths case-insensitively; on Unix it is
// exact (test fixtures use real temp paths).
func samePath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

func runningFromSystem() bool {
	self := selfExePath()
	return self != "" && samePath(self, systemExePath())
}

// uninstallValues is the Settings > Apps registration. Pure function
// so the exact registry content is unit-tested.
func uninstallValues(exePath string, sizeBytes int64, sourceDir string) map[string]interface{} {
	return map[string]interface{}{
		"DisplayName":     "WSLe (WSL Enhanced)",
		"DisplayVersion":  wsleVersion,
		"Publisher":       "WSLe",
		"InstallLocation": exePath[:max(0, len(exePath)-len("wsle.exe")-1)],
		"DisplayIcon":     exePath,
		"UninstallString": `"` + exePath + `" --uninstall-windows`,
		"QuietUninstallString": `"` + exePath +
			`" --uninstall-windows --quiet`,
		"EstimatedSize": uint32(sizeBytes / 1024), // KB, as Settings expects
		"NoModify":      uint32(1),
		"NoRepair":      uint32(1),
		// Where the exe was installed from, so uninstall can also
		// drop that folder from the PATH if an earlier version
		// added it there.
		"WSLeSourceDir": sourceDir,
	}
}

// terminalFragmentJSON is the Windows Terminal profile fragment.
// Pure function, unit-tested.
func terminalFragmentJSON(exePath string) []byte {
	frag := map[string]interface{}{
		"profiles": []map[string]interface{}{{
			"name":              "WSLe",
			"commandline":       exePath,
			"startingDirectory": "%USERPROFILE%",
			"hidden":            false,
		}},
	}
	b, _ := json.MarshalIndent(frag, "", "  ")
	return append(b, '\n')
}

// copyExeReplace copies src to dst, handling a destination that is
// currently running (update in place): the old file is renamed aside
// and scheduled for deletion, then the new file takes its place.
func copyExeReplace(src, dst string) error {
	if samePath(src, dst) {
		return nil // already the system copy
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp := dst + ".new"
	if err := copyFileBytes(src, tmp); err != nil {
		return err
	}
	if _, err := os.Stat(dst); err == nil {
		old := dst + ".old-" + time.Now().Format("20060102150405")
		if err := os.Rename(dst, old); err != nil {
			os.Remove(tmp)
			return err
		}
		defer scheduleDelete(old)
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func copyFileBytes(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// cmdInstallWindows: copy wsle.exe into System32 and register it.
func installWindowsComponent(c *Config) int {
	if runtime.GOOS != "windows" && os.Getenv("WSLE_TEST_SYSTEM_DIR") == "" {
		fmt.Fprintln(os.Stderr, "WSLe:", L(
			"installing the Windows component is for Windows: run wsle.exe as administrator with no arguments.",
			"installare il componente Windows è per Windows: esegui wsle.exe come amministratore senza argomenti."))
		return 1
	}
	if !isElevated() {
		fmt.Fprintln(os.Stderr, "WSLe:", L(
			"installing the Windows component needs administrator rights: right-click wsle.exe > Run as administrator (no arguments).",
			"installare il componente Windows richiede diritti di amministratore: tasto destro su wsle.exe > Esegui come amministratore (senza argomenti)."))
		return 1
	}
	src := selfExePath()
	dst := systemExePath()
	already := runningFromSystem()
	if err := copyExeReplace(src, dst); err != nil {
		fmt.Fprintln(os.Stderr, "WSLe:", L("copying wsle.exe into System32 failed: ",
			"copia di wsle.exe in System32 fallita: "), err)
		return 1
	}
	var size int64
	if fi, err := os.Stat(dst); err == nil {
		size = fi.Size()
	}
	sourceDir := filepath.Dir(src)
	if v := os.Getenv("WSLE_SOURCE_DIR"); v != "" {
		sourceDir = v // WSLeSetup.exe folder, not its temp extraction dir
	}
	if already {
		// Keep the original source folder recorded earlier, if any.
		if prev := registeredSourceDir(); prev != "" {
			sourceDir = prev
		}
	}
	if err := registerUninstall(uninstallValues(dst, size, sourceDir)); err != nil {
		fmt.Fprintln(os.Stderr, "WSLe:", L("registering in Settings > Apps failed: ",
			"registrazione in Impostazioni > App fallita: "), err)
		return 1
	}
	fragNote := installTerminalFragment(dst)
	if already {
		fmt.Println(L("WSLe is already the Windows component at "+dst+" (registration refreshed).",
			"WSLe è già il componente Windows in "+dst+" (registrazione aggiornata)."))
	} else {
		fmt.Println(L("WSLe installed as a Windows component: "+dst,
			"WSLe installato come componente Windows: "+dst))
	}
	fmt.Println(L(
		"It is registered in Settings > Apps as \"WSLe (WSL Enhanced)\" and System32 is already on the PATH for every user: open a NEW terminal and type wsle from anywhere.",
		"È registrato in Impostazioni > App come \"WSLe (WSL Enhanced)\" e System32 è già nel PATH per ogni utente: apri un NUOVO terminale e digita wsle da qualsiasi cartella."))
	if fragNote != "" {
		fmt.Println(fragNote)
	}
	fmt.Println(L(
		"The copy you ran can be deleted; your Arch distro and data are untouched ("+c.DataDir+").",
		"La copia che hai eseguito può essere eliminata; distro Arch e dati sono intatti ("+c.DataDir+")."))
	fmt.Println(L(
		"Remove the component later with: wsle --uninstall-windows (the distro stays unless you choose to delete it).",
		"Per rimuovere il componente in seguito: wsle --uninstall-windows (la distro resta, salvo tu scelga di eliminarla)."))
	return 0
}

// cmdUninstallWindows: remove the component. Distro data is kept
// unless the user explicitly confirms deletion with DELETE/ELIMINA.
func cmdUninstallWindows(c *Config, quiet, purgeIso bool) int {
	if runtime.GOOS != "windows" && os.Getenv("WSLE_TEST_SYSTEM_DIR") == "" {
		fmt.Fprintln(os.Stderr, "WSLe:", L(
			"--uninstall-windows is for Windows.",
			"--uninstall-windows è per Windows."))
		return 1
	}
	if !isElevated() {
		fmt.Println(L(
			"Removing the WSLe Windows component needs administrator rights. Requesting elevation (UAC)...",
			"Rimuovere il componente Windows WSLe richiede diritti di amministratore. Richiedo l'elevazione (UAC)..."))
		args := []string{"--uninstall-windows"}
		if quiet {
			args = append(args, "--quiet")
		}
		if purgeIso {
			args = append(args, "--purge-iso")
		}
		code, err := relaunchElevated(args)
		if err != nil {
			fmt.Fprintln(os.Stderr, "WSLe:", err)
			fmt.Println(L(
				"Elevation was not granted. Run wsle --uninstall-windows as administrator.",
				"Elevazione non concessa. Esegui wsle --uninstall-windows come amministratore."))
			return 1
		}
		return code
	}
	if vmRunning(c) > 0 {
		fmt.Println(L("Arch is running: first wsle --shutdown",
			"Arch è in esecuzione: prima wsle --shutdown"))
		return 1
	}
	dst := systemExePath()
	sourceDir := registeredSourceDir()
	// Data deletion is a separate, explicit choice; default is NO.
	deleteData := false
	if !quiet {
		fmt.Println(L(
			"This removes the WSLe Windows component ("+dst+", Settings > Apps entry, Windows Terminal profile).",
			"Questo rimuove il componente Windows WSLe ("+dst+", voce in Impostazioni > App, profilo Windows Terminal)."))
		fmt.Println(L(
			"Your Arch distro, snapshots and data in "+c.DataDir+" are KEPT by default, and the cached Arch ISO is always kept (reinstall without re-downloading) unless --purge-iso is given.",
			"Distro Arch, snapshot e dati in "+c.DataDir+" vengono CONSERVATI di default, e la ISO Arch in cache resta sempre (reinstallazione senza re-download) salvo --purge-iso."))
		if promptYes(L("Also delete the distro and all WSLe data? [y/N]: ",
			"Eliminare anche la distro e tutti i dati WSLe? [s/N]: ")) {
			fmt.Println(L(
				"WARNING: this permanently deletes the Arch disk, snapshots and state in "+c.DataDir+". The cached ISO and the shared folder stay.",
				"ATTENZIONE: elimina definitivamente disco Arch, snapshot e stato in "+c.DataDir+". ISO in cache e cartella shared restano."))
			deleteData = confirmIs(promptLine(L("Type ", "Scrivi ")+
				confirmWord("DELETE", "ELIMINA")+
				L(" to confirm data deletion: ", " per confermare l'eliminazione dei dati: ")),
				"DELETE", "ELIMINA")
			if !deleteData {
				fmt.Println(L("Data kept.", "Dati conservati."))
			}
		}
	}
	removeTerminalFragment()
	if err := unregisterUninstall(); err != nil {
		fmt.Fprintln(os.Stderr, "WSLe:", L("removing the Settings > Apps entry failed: ",
			"rimozione della voce in Impostazioni > App fallita: "), err)
		return 1
	}
	// Drop PATH entries an earlier version may have added for the
	// source folder (e.g. Downloads). System32 itself is never
	// removed from the PATH.
	if sourceDir != "" && !samePath(sourceDir, filepath.Dir(dst)) {
		removeDirFromPaths(sourceDir)
	}
	if deleteData {
		if err := deleteWsleDataKeepIso(c); err != nil {
			fmt.Fprintln(os.Stderr, "WSLe:", L("deleting WSLe data failed: ",
				"eliminazione dati WSLe fallita: "), err)
			return 1
		}
		fmt.Println(L("Distro and WSLe data deleted (cached ISO kept): "+c.DataDir,
			"Distro e dati WSLe eliminati (ISO in cache conservata): "+c.DataDir))
	}
	if purgeIso {
		if err := purgeIsoCache(c, quiet); err != nil {
			fmt.Fprintln(os.Stderr, "WSLe:", err)
			return 1
		}
	}
	// Remove the system exe last. If it is the running file, rename
	// it aside first so the wsle command disappears immediately;
	// the renamed copy is deleted at next reboot if still locked.
	if _, err := os.Stat(dst); err == nil {
		if runningFromSystem() {
			aside := dst + ".uninstalling"
			os.Remove(aside)
			if err := os.Rename(dst, aside); err == nil {
				scheduleDelete(aside)
			} else {
				scheduleDelete(dst)
			}
		} else if err := os.Remove(dst); err != nil {
			scheduleDelete(dst)
		}
	}
	fmt.Println(L("WSLe Windows component removed.",
		"Componente Windows WSLe rimosso."))
	if !deleteData {
		fmt.Println(L(
			"Your Arch distro and data are still in "+c.DataDir+": reinstalling WSLe picks them up again.",
			"Distro Arch e dati sono ancora in "+c.DataDir+": reinstallando WSLe li ritrova."))
	}
	return 0
}

// offerComponentInstall runs on an elevated no-argument launch when
// wsle.exe is not in System32 yet: clear confirmation, then install.
// Returns true when it handled the launch.
func offerComponentInstall(c *Config) bool {
	if runningFromSystem() {
		return false
	}
	dst := systemExePath()
	fmt.Println(L(
		"WSLe is running as administrator from "+selfExePath()+".",
		"WSLe è in esecuzione come amministratore da "+selfExePath()+"."))
	fmt.Println(L(
		"It can install itself as a Windows component at "+dst+" (like wsl.exe): registered in Settings > Apps, available to every user, no copy left in Downloads.",
		"Può installarsi come componente Windows in "+dst+" (come wsl.exe): registrato in Impostazioni > App, disponibile per ogni utente, nessuna copia in Download."))
	if promptYes(L("Install WSLe as a Windows component now? [y/N]: ",
		"Installare ora WSLe come componente Windows? [s/N]: ")) {
		installWindowsComponent(c)
	} else {
		fmt.Println(L(
			"Skipped. Run wsle.exe as administrator again (no arguments) whenever you want to install it.",
			"Saltato. Riesegui wsle.exe come amministratore (senza argomenti) quando vuoi installarlo."))
	}
	return true
}

// deleteWsleDataKeepIso removes distro/data but always preserves
// the cached Arch ISO in iso/ so reinstalling never re-downloads.
func deleteWsleDataKeepIso(c *Config) error {
	entries, err := os.ReadDir(c.DataDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		if e.Name() == "iso" {
			continue
		}
		if err := os.RemoveAll(filepath.Join(c.DataDir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

// purgeIsoCache is the ONLY path that deletes the cached ISO, and
// only behind an explicit --purge-iso / --clean-cache with
// confirmation (quiet = already confirmed by the caller flag).
func purgeIsoCache(c *Config, quiet bool) error {
	iso := cachedIso(c)
	if iso == "" {
		fmt.Println(L("No cached Arch ISO to delete.", "Nessuna ISO Arch in cache da eliminare."))
		return nil
	}
	if !quiet {
		fmt.Println(L("WARNING: this deletes the cached Arch ISO: "+iso,
			"ATTENZIONE: elimina la ISO Arch in cache: "+iso))
		fmt.Println(L("Reinstalling Arch will need to download it again.",
			"Reinstallare Arch richiederà di scaricarla di nuovo."))
		if !confirmIs(promptLine(L("Type ", "Scrivi ")+confirmWord("DELETE", "ELIMINA")+
			L(" to confirm ISO deletion: ", " per confermare l'eliminazione della ISO: ")),
			"DELETE", "ELIMINA") {
			fmt.Println(L("ISO kept.", "ISO conservata."))
			return nil
		}
	}
	if err := os.RemoveAll(c.IsoDir); err != nil {
		return err
	}
	fmt.Println(L("Cached Arch ISO deleted: "+iso, "ISO Arch in cache eliminata: "+iso))
	return nil
}

// cmdCleanCache: wsle --clean-cache deletes only the cached ISO.
func cmdCleanCache(c *Config) int {
	if err := purgeIsoCache(c, false); err != nil {
		fmt.Fprintln(os.Stderr, "WSLe:", err)
		return 1
	}
	return 0
}
