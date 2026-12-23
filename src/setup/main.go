// WSLeSetup.exe: double-click installer for WSLe.
//
// The manifest embedded at build time requests administrator rights
// (requireAdministrator), so a plain double-click shows the UAC
// prompt and then installs or updates WSLe as a Windows component:
// System32 copy, Settings > Apps registration, Windows Terminal
// profile and native copy/paste settings. The wsle.exe payload is
// embedded in this file at build time and extracted to a temp
// folder; the payload itself performs the component install, so
// there is exactly one install implementation. The installed
// System32 wsle.exe does not carry this manifest and never asks
// for administrator rights in normal use.
package main

import (
	"bufio"
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

//go:embed payload.bin
var payload []byte

const setupVersion = "1.4.9"

// validPayload reports whether the embedded payload is a real
// wsle.exe build (PE magic and a plausible size), not the source
// placeholder committed to the repository.
func validPayload(b []byte) bool {
	return len(b) > 1024*1024 && b[0] == 'M' && b[1] == 'Z'
}

// italianUI: WSLE_LANG wins, else the Windows user locale.
func italianUI() bool {
	if v := strings.ToLower(os.Getenv("WSLE_LANG")); v != "" {
		return strings.HasPrefix(v, "it")
	}
	return systemLocaleItalian()
}

func main() { os.Exit(run()) }

func run() int {
	it := italianUI()
	L := func(en, itStr string) string {
		if it {
			return itStr
		}
		return en
	}
	fmt.Printf("WSLe Setup %s (WSL Enhanced)\n\n", setupVersion)
	if !validPayload(payload) {
		fmt.Fprintln(os.Stderr, L(
			"This WSLeSetup.exe was built without the wsle.exe payload. Download the official WSLeSetup.exe from the WSLe releases.",
			"Questo WSLeSetup.exe è stato compilato senza il payload wsle.exe. Scarica WSLeSetup.exe ufficiale dalle release WSLe."))
		pause(it)
		return 1
	}
	dst := `C:\Windows\System32\wsle.exe`
	if root := os.Getenv("SystemRoot"); root != "" {
		dst = filepath.Join(root, "System32", "wsle.exe")
	}
	_, statErr := os.Stat(dst)
	updating := statErr == nil
	if updating {
		fmt.Println(L(
			"WSLe is already installed as a Windows component. Setup will UPDATE it to version "+setupVersion+":",
			"WSLe è già installato come componente Windows. Setup lo AGGIORNERÀ alla versione "+setupVersion+":"))
	} else {
		fmt.Println(L(
			"Setup will install WSLe as a Windows component:",
			"Setup installerà WSLe come componente Windows:"))
	}
	fmt.Println("  - " + dst + L(" (like wsl.exe, available to every user)", " (come wsl.exe, disponibile per ogni utente)"))
	fmt.Println(L("  - registered in Settings > Apps", "  - registrato in Impostazioni > App"))
	fmt.Println(L("  - WSLe profile in Windows Terminal, native copy/paste (select to copy, Ctrl+V to paste)",
		"  - profilo WSLe in Windows Terminal, copia/incolla nativi (selezione copia, Ctrl+V incolla)"))
	fmt.Println(L("Your Arch distro, snapshots, shared folder and cached ISO are not touched.",
		"Distro Arch, snapshot, cartella shared e ISO in cache non vengono toccati."))
	fmt.Println()
	if !confirm(it) {
		fmt.Println(L("Cancelled. Nothing was installed.", "Annullato. Niente è stato installato."))
		pause(it)
		return 0
	}
	tmp, err := os.MkdirTemp("", "wsle-setup-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, "WSLe Setup:", err)
		pause(it)
		return 1
	}
	defer os.RemoveAll(tmp)
	exe := filepath.Join(tmp, "wsle.exe")
	if err := os.WriteFile(exe, payload, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "WSLe Setup:", err)
		pause(it)
		return 1
	}
	cmd := exec.Command(exe, "--setup-install")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	self, _ := os.Executable()
	cmd.Env = append(os.Environ(), "WSLE_SOURCE_DIR="+filepath.Dir(self))
	if err := cmd.Run(); err != nil {
		fmt.Fprintln(os.Stderr, L("Installation failed: ", "Installazione fallita: "), err)
		pause(it)
		return 1
	}
	fmt.Println()
	fmt.Println(L("Done. Open a NEW terminal and type:  wsle",
		"Fatto. Apri un NUOVO terminale e digita:  wsle"))
	fmt.Println(L("WSLeSetup.exe can be deleted now.",
		"Ora puoi eliminare WSLeSetup.exe."))
	pause(it)
	return 0
}

// confirm: Enter installs (the double-click default), n cancels.
func confirm(it bool) bool {
	if it {
		fmt.Print("Premi Invio per installare, oppure scrivi n per annullare: ")
	} else {
		fmt.Print("Press Enter to install, or type n to cancel: ")
	}
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	line = strings.ToLower(strings.TrimSpace(line))
	return line == "" || line == "y" || line == "yes" || line == "s" || line == "si" || line == "sì"
}

func pause(it bool) {
	if it {
		fmt.Print("\nPremi Invio per chiudere...")
	} else {
		fmt.Print("\nPress Enter to close...")
	}
	bufio.NewReader(os.Stdin).ReadString('\n')
}
