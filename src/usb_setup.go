package main

// WinUSB setup for USB passthrough (wsle --usb setup [VID:PID]).
//
// WinUSB is a Microsoft driver already inside Windows; what is
// missing is a tool that assigns it to one specific device. That
// tool is Zadig (based on libwdi): WSLe downloads the official,
// digitally signed Zadig 2.9 from the release linked by
// https://zadig.akeo.ie/ , verifies a pinned SHA256 before running
// anything, launches it elevated (UAC) and walks the user through
// the clicks. A fully silent libwdi integration would mean
// embedding opaque driver packages and generating/signing driver
// catalogs inside wsle.exe; the assisted, explicit Zadig route is
// the safe and transparent one, so that is what WSLe does.

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

const (
	zadigVersion  = "2.9"
	zadigFileName = "zadig-2.9.exe"
	// Official release asset linked from https://zadig.akeo.ie/
	zadigURL = "https://github.com/pbatard/libwdi/releases/download/v1.5.1/zadig-2.9.exe"
	// The official site publishes no checksum; this SHA256 is the
	// hash of the signed zadig-2.9.exe (signer: Akeo Consulting),
	// pinned here so a tampered download is never launched.
	zadigSHA256 = "4ecaa95df3da3621486a043aef8b3050b8bafe7c901402871e816229ef82039b"
)

// zadigHTTPClient is swapped in tests with a local test server.
var zadigHTTPClient = &http.Client{Timeout: 5 * time.Minute}

// zadigLauncher starts the verified Zadig elevated and waits for it
// to close. Swapped in tests.
var zadigLauncher = launchElevatedFile

type usbDevice struct {
	ID         string // vid:pid, lowercase hex
	InstanceID string // Windows instance ID, when known
	Name       string
	Driver     string // Windows service/driver name, when known
	WinUSB     bool   // driver already WinUSB (or libusb-family)
	Known      bool   // driver state could be determined
}

var vidPidRe = regexp.MustCompile(`(?i)VID_([0-9a-f]{4})&PID_([0-9a-f]{4})`)

// parseVIDPID extracts "vid:pid" from a Windows hardware id such as
// USB\VID_046D&PID_C52B\... Returns "" when there is no match.
func parseVIDPID(s string) string {
	m := vidPidRe.FindStringSubmatch(s)
	if m == nil {
		return ""
	}
	return strings.ToLower(m[1]) + ":" + strings.ToLower(m[2])
}

// parseUSBInstanceID extracts "vid:pid" from a present-device
// instance ID such as USB\VID_046D&PID_C52B\6&1234&0&1. Only USB
// enumerator devices with a VID:PID qualify: hubs, root hubs and
// other enumerators (PCI, ACPI, HID, ...) return "".
func parseUSBInstanceID(instanceID string) string {
	if !strings.HasPrefix(strings.ToUpper(instanceID), `USB\`) {
		return ""
	}
	return parseVIDPID(instanceID)
}

// cleanDeviceDesc unwraps the "@oem12.inf,%str%;Real Name" form that
// DeviceDesc registry values often have.
func cleanDeviceDesc(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "@") {
		if i := strings.LastIndex(s, ";"); i >= 0 {
			s = strings.TrimSpace(s[i+1:])
		}
	}
	return s
}

// isWinUSBDriver reports whether a Windows driver/service name is
// one QEMU usb-host can claim.
func isWinUSBDriver(service string) bool {
	switch strings.ToLower(strings.TrimSpace(service)) {
	case "winusb", "libusb0", "libusbk", "libusb-win32":
		return true
	}
	return false
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// downloadZadig fetches Zadig into destDir and verifies the pinned
// SHA256. A cached copy that already verifies is reused. A file
// that does not verify is deleted and never returned.
func downloadZadig(destDir, url, wantSHA256 string) (string, error) {
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", err
	}
	dest := filepath.Join(destDir, zadigFileName)
	if sum, err := fileSHA256(dest); err == nil && sum == wantSHA256 {
		return dest, nil
	}
	resp, err := zadigHTTPClient.Get(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d for %s", resp.StatusCode, url)
	}
	tmp := dest + ".part"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(f, h), resp.Body)
	closeErr := f.Close()
	if copyErr != nil {
		os.Remove(tmp)
		return "", copyErr
	}
	if closeErr != nil {
		os.Remove(tmp)
		return "", closeErr
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != wantSHA256 {
		os.Remove(tmp)
		return "", fmt.Errorf("%s", L(
			"SHA256 mismatch for "+zadigFileName+" (got "+got+"): corrupt or tampered download, NOT launching it",
			"SHA256 diversa per "+zadigFileName+" (ottenuta "+got+"): download corrotto o manomesso, NON lo avvio"))
	}
	if err := os.Rename(tmp, dest); err != nil {
		os.Remove(tmp)
		return "", err
	}
	return dest, nil
}

// usbList enumerates USB devices and, on Windows, whether each one
// already uses the WinUSB driver QEMU usb-host needs.
func usbList() (int, error) {
	devices, err := enumerateUSBDevices()
	if err != nil {
		return 1, err
	}
	if len(devices) == 0 {
		fmt.Println(L("No USB device found.", "Nessun dispositivo USB trovato."))
	} else {
		fmt.Println(L("USB devices (VID:PID  name  [driver]):", "Dispositivi USB (VID:PID  nome  [driver]):"))
		for _, d := range devices {
			state := ""
			if d.Known {
				if d.WinUSB {
					state = L("  [WinUSB: ready for wsle --usb attach "+d.ID+"]",
						"  [WinUSB: pronto per wsle --usb attach "+d.ID+"]")
				} else {
					state = L("  [driver: "+d.Driver+" - run wsle --usb setup "+d.ID+" first]",
						"  [driver: "+d.Driver+" - prima esegui wsle --usb setup "+d.ID+"]")
				}
			}
			fmt.Printf("  %s  %s%s\n", d.ID, d.Name, state)
		}
	}
	fmt.Println(L(
		"Attach: wsle --usb attach VID:PID (applied at the next VM start).",
		"Attach: wsle --usb attach VID:PID (applicato al prossimo avvio VM)."))
	fmt.Println(L(
		"QEMU usb-host needs the device on the WinUSB driver: wsle --usb setup VID:PID",
		"QEMU usb-host richiede il driver WinUSB sul dispositivo: wsle --usb setup VID:PID"))
	fmt.Println(L(
		"downloads the official Zadig and guides you. Once attached, the device",
		"scarica Zadig ufficiale e ti guida. Una volta attaccato, il dispositivo"))
	fmt.Println(L(
		"disappears from Windows and appears in Arch (lsusb).",
		"sparisce da Windows e appare in Arch (lsusb)."))
	fmt.Println(L(
		"Give a WinUSB device back to Windows: wsle --usb restore VID:PID.",
		"Restituisci un dispositivo WinUSB a Windows: wsle --usb restore VID:PID."))
	return 0, nil
}

// usbSetup explains WinUSB, downloads/verifies Zadig, launches it
// elevated and guides the user. id may be "" (choose in Zadig).
func usbSetup(c *Config, id string) int {
	if runtime.GOOS != "windows" && os.Getenv("WSLE_TEST_ZADIG") == "" {
		fmt.Fprintln(os.Stderr, L(
			"wsle --usb setup is for Windows: WinUSB is a Windows driver.",
			"wsle --usb setup è per Windows: WinUSB è un driver Windows."))
		return 1
	}
	fmt.Println(L(
		"WinUSB is a Microsoft driver already inside Windows: there is nothing to",
		"WinUSB è un driver Microsoft già dentro Windows: non c'è nulla da"))
	fmt.Println(L(
		"download for the driver itself. What you need is a tool that assigns",
		"scaricare per il driver in sé. Serve uno strumento che lo assegni"))
	fmt.Println(L(
		"WinUSB to one specific USB device, so QEMU can pass it to Arch.",
		"a uno specifico dispositivo USB, così QEMU può passarlo ad Arch."))
	fmt.Println(L(
		"WSLe uses Zadig "+zadigVersion+", the official tool for this (signed by",
		"WSLe usa Zadig "+zadigVersion+", lo strumento ufficiale per questo (firmato"))
	fmt.Println(L(
		"Akeo Consulting, linked from https://zadig.akeo.ie/). WSLe downloads it",
		"Akeo Consulting, collegato da https://zadig.akeo.ie/). WSLe lo scarica"))
	fmt.Println(L(
		"over HTTPS, verifies its SHA256, and launches it as administrator.",
		"via HTTPS, ne verifica la SHA256 e lo avvia come amministratore."))
	fmt.Println()
	fmt.Println(L(
		"WARNING: after this, Windows will no longer use that device normally",
		"ATTENZIONE: dopo, Windows non userà più quel dispositivo normalmente"))
	fmt.Println(L(
		"(a flash drive stops opening in Explorer, a serial adapter loses its COM",
		"(una chiavetta smette di aprirsi in Esplora file, un adattatore seriale"))
	fmt.Println(L(
		"port, and so on) until you restore its original driver. Do this only",
		"perde la porta COM, ecc.) finché non ripristini il driver originale."))
	fmt.Println(L(
		"for a device you really want inside Arch - not mouse, keyboard or the",
		"Fallo solo per un dispositivo che vuoi davvero dentro Arch, non per"))
	fmt.Println(L(
		"flash drive you use every day. To undo and give it back to Windows:",
		"mouse, tastiera o la chiavetta di tutti i giorni. Per tornare indietro"))
	fmt.Println(L(
		"wsle --usb restore VID:PID (removes the libwdi package, Windows",
		"e restituirlo a Windows: wsle --usb restore VID:PID (rimuove il"))
	fmt.Println(L(
		"reinstalls the original driver).",
		"pacchetto libwdi, Windows reinstalla il driver originale)."))
	fmt.Println()
	if id != "" {
		fmt.Println(L("Target device: "+id, "Dispositivo scelto: "+id))
	}
	if !promptYes(L("Download Zadig and launch it as administrator? [y/N]: ",
		"Scarico Zadig e lo avvio come amministratore? [s/N]: ")) {
		fmt.Println(L("Cancelled. Nothing was downloaded or changed.",
			"Annullato. Nulla scaricato o modificato."))
		return 0
	}
	destDir := filepath.Join(c.DataDir, "downloads")
	fmt.Println(L("Downloading "+zadigURL+" ...", "Scarico "+zadigURL+" ..."))
	path, err := downloadZadig(destDir, zadigURL, zadigSHA256)
	if err != nil {
		fmt.Fprintln(os.Stderr, "WSLe:", err)
		fmt.Fprintln(os.Stderr, L(
			"Download it manually from https://zadig.akeo.ie/ instead, run it as administrator,",
			"Scaricalo a mano da https://zadig.akeo.ie/, eseguilo come amministratore,"))
		fmt.Fprintln(os.Stderr, L(
			"then follow the steps below.",
			"poi segui i passi qui sotto."))
		printZadigSteps(id)
		return 1
	}
	fmt.Println(L("SHA256 verified: "+path, "SHA256 verificata: "+path))
	printZadigSteps(id)
	fmt.Println(L(
		"Launching Zadig as administrator (accept the UAC prompt)...",
		"Avvio Zadig come amministratore (accetta la richiesta UAC)..."))
	if err := zadigLauncher(path); err != nil {
		fmt.Fprintln(os.Stderr, "WSLe:", err)
		fmt.Fprintln(os.Stderr, L(
			"Launch it manually as administrator: "+path,
			"Avvialo a mano come amministratore: "+path))
		return 1
	}
	fmt.Println(L("Zadig closed. Check the result:", "Zadig chiuso. Controlla il risultato:"))
	fmt.Println("  wsle --usb list")
	if id != "" {
		fmt.Println(L(
			"The device should now show [WinUSB]. Then attach it and start Arch:",
			"Il dispositivo deve ora mostrare [WinUSB]. Poi attaccalo e avvia Arch:"))
		fmt.Println("  wsle --usb attach " + id)
		fmt.Println("  wsle")
		fmt.Println(L("Inside Arch, lsusb should list it.", "Dentro Arch, lsusb deve elencarlo."))
	}
	return 0
}

func printZadigSteps(id string) {
	fmt.Println()
	fmt.Println(L("In Zadig:", "In Zadig:"))
	if id != "" {
		fmt.Println(L(
			"  1. Select the device with USB ID "+strings.ToUpper(strings.Replace(id, ":", " ", 1))+
				" (VID PID). If it is not listed: Options > List All Devices,",
			"  1. Seleziona il dispositivo con USB ID "+strings.ToUpper(strings.Replace(id, ":", " ", 1))+
				" (VID PID). Se non è elencato: Options > List All Devices,"))
		fmt.Println(L(
			"     and untick \"Ignore Hubs or Composite Parents\" only if needed.",
			"     e togli \"Ignore Hubs or Composite Parents\" solo se serve."))
	} else {
		fmt.Println(L(
			"  1. Select your device. If it is not listed: Options > List All Devices.",
			"  1. Seleziona il tuo dispositivo. Se non è elencato: Options > List All Devices."))
		fmt.Println(L(
			"     Check the USB ID (VID PID) matches wsle --usb list before going on.",
			"     Controlla che l'USB ID (VID PID) coincida con wsle --usb list."))
	}
	fmt.Println(L(
		"  2. On the right of the green arrow, choose WinUSB (not libusb-win32/libusbK).",
		"  2. A destra della freccia verde scegli WinUSB (non libusb-win32/libusbK)."))
	fmt.Println(L(
		"  3. Click \"Replace Driver\" (or \"Install Driver\") and wait for success.",
		"  3. Clicca \"Replace Driver\" (o \"Install Driver\") e aspetta il successo."))
	fmt.Println(L(
		"  4. Close Zadig.",
		"  4. Chiudi Zadig."))
	fmt.Println()
}
