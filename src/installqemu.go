package main

// QEMU installation: direct download of the official Windows
// installer from qemu.weilnetz.de (the Windows distribution linked
// from qemu.org), SHA512 verified before launch. No package manager.

import (
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
)

// selectLatestQemuInstaller is pure parsing of the official directory listing.
func selectLatestQemuInstaller(html string) (fileName, shaName string) {
	re := regexp.MustCompile(`qemu-w64-setup-(\d{8})\.exe`)
	seen := map[string]bool{}
	var dates []string
	for _, m := range re.FindAllStringSubmatch(html, -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			dates = append(dates, m[1])
		}
	}
	if len(dates) == 0 {
		return "", ""
	}
	sort.Strings(dates)
	latest := dates[len(dates)-1]
	return "qemu-w64-setup-" + latest + ".exe", "qemu-w64-setup-" + latest + ".sha512"
}

func installQemuDirect(c *Config) (bool, error) {
	if runtime.GOOS != "windows" {
		return false, fmt.Errorf(L("direct QEMU installation is only available on Windows", "installazione diretta QEMU disponibile solo su Windows"))
	}
	base := "https://qemu.weilnetz.de/w64"
	fmt.Println(L("Official QEMU installer, downloaded directly from the official site.", "Installer QEMU ufficiale, scaricato direttamente dal sito ufficiale."))
	fmt.Printf(L("Source: %s/ (page linked from https://www.qemu.org/download/#windows)\n", "Sorgente: %s/ (pagina collegata da https://www.qemu.org/download/#windows)\n"), base)
	fmt.Println(L("I download the listing, take the latest 64-bit installer (~200 MB), verify its SHA512", "Scarico l'elenco, prendo l'installer 64 bit più recente (~200 MB), verifico la SHA512"))
	fmt.Println(L("and launch it: a normal installation with windows and a UAC prompt.", "e lo avvio: installazione normale con finestre e richiesta UAC."))
	if !promptYes(L("Proceed with the direct download? [y/N]: ", "Procedo con il download diretto? [s/N]: ")) {
		fmt.Println(L("Cancelled.", "Annullato."))
		return false, nil
	}
	downloadDir := filepath.Join(c.DataDir, "downloads")
	if err := os.MkdirAll(downloadDir, 0o755); err != nil {
		return false, err
	}
	listing, err := httpGet(base + "/")
	if err != nil {
		return false, fmt.Errorf(L("cannot read %s/ (%v). Download QEMU manually from https://www.qemu.org/download/#windows", "impossibile leggere %s/ (%v). Scarica QEMU a mano da https://www.qemu.org/download/#windows"), base, err)
	}
	fileName, shaName := selectLatestQemuInstaller(string(listing))
	if fileName == "" {
		return false, fmt.Errorf(L("no qemu-w64-setup-*.exe installer found in %s/. Download QEMU manually from https://www.qemu.org/download/#windows", "nessun installer qemu-w64-setup-*.exe trovato in %s/. Scarica QEMU a mano da https://www.qemu.org/download/#windows"), base)
	}
	exePath := filepath.Join(downloadDir, fileName)
	fmt.Printf(L("WSLe: downloading %s and its SHA512...\n", "WSLe: scarico %s e la sua SHA512...\n"), fileName)
	if err := downloadResumable(base+"/"+fileName, exePath); err != nil {
		return false, fmt.Errorf(L("QEMU download failed: %v. Download manually from %s/%s", "download QEMU fallito: %v. Scarica a mano da %s/%s"), err, base, fileName)
	}
	shaBytes, err := httpGet(base + "/" + shaName)
	if err != nil {
		return false, fmt.Errorf(L("SHA512 download failed: %v", "download SHA512 fallito: %v"), err)
	}
	expected := strings.ToLower(strings.Fields(string(shaBytes))[0])
	if !regexp.MustCompile(`^[0-9a-f]{128}$`).MatchString(expected) {
		return false, fmt.Errorf(L("invalid SHA512 file (%s): not launching the installer", "file SHA512 non valido (%s): non avvio l'installer"), shaName)
	}
	f, err := os.Open(exePath)
	if err != nil {
		return false, err
	}
	h := sha512.New()
	io.Copy(h, f)
	f.Close()
	if hex.EncodeToString(h.Sum(nil)) != expected {
		return false, fmt.Errorf(L("SHA512 mismatch for %s: corrupt or tampered file, NOT launching it. Delete %s and retry", "SHA512 diversa per %s: file corrotto o manomesso, NON lo avvio. Cancella %s e riprova"), fileName, exePath)
	}
	fmt.Println(L("SHA512 verified. Launching the QEMU installer (UAC and windows are normal)...", "SHA512 verificata. Avvio l'installer QEMU (UAC e finestre sono normali)..."))
	cmd := exec.Command(exePath)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		fmt.Println(L("The QEMU installer exited with an error (cancelled?):", "L'installer QEMU è uscito con errore (annullato?):"), err)
	}
	if q := findQemu(); q != "" {
		fmt.Println(L("QEMU installed:", "QEMU installato:"), q)
		return true, nil
	}
	fmt.Println(L("Installer finished but qemu-system-x86_64.exe not found in C:\\Program Files\\qemu or on PATH.", "Installer terminato ma qemu-system-x86_64.exe non trovato in C:\\Program Files\\qemu né nel PATH."))
	fmt.Println(L("If you changed the folder during installation, add it to PATH or reinstall in the default folder, then wsle --doctor", "Se hai cambiato cartella durante l'installazione, aggiungila al PATH o reinstalla nella cartella predefinita, poi wsle --doctor"))
	return false, nil
}

func installQemu(c *Config) (int, error) {
	if q := findQemu(); q != "" {
		fmt.Println(L("QEMU already present:", "QEMU già presente:"), q)
		return 0, nil
	}
	if runtime.GOOS != "windows" {
		return 1, fmt.Errorf(L("--install-qemu is only available on Windows", "--install-qemu è disponibile solo su Windows"))
	}
	ok, err := installQemuDirect(c)
	if err != nil {
		return 1, err
	}
	if ok {
		return 0, nil
	}
	return 1, nil
}
