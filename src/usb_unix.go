//go:build !windows

package main

// Unix test doubles for USB enumeration (sysfs) and the elevated
// Zadig launch (simulated; WSLE_TEST_ZADIG=1 enables the setup flow
// in tests).

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func enumerateUSBDevices() ([]usbDevice, error) {
	entries, _ := filepath.Glob("/sys/bus/usb/devices/*/idVendor")
	var devices []usbDevice
	for _, v := range entries {
		dir := filepath.Dir(v)
		vid, _ := os.ReadFile(v)
		pid, _ := os.ReadFile(filepath.Join(dir, "idProduct"))
		prod, _ := os.ReadFile(filepath.Join(dir, "product"))
		name := strings.TrimSpace(string(prod))
		if name == "" {
			name = L("(unknown device)", "(dispositivo sconosciuto)")
		}
		devices = append(devices, usbDevice{
			ID:   strings.TrimSpace(string(vid)) + ":" + strings.TrimSpace(string(pid)),
			Name: name,
		})
	}
	sort.Slice(devices, func(i, j int) bool { return devices[i].ID < devices[j].ID })
	return devices, nil
}

func launchElevatedFile(path string) error {
	if os.Getenv("WSLE_TEST_ZADIG") != "" {
		fmt.Println(L("[simulated] Would launch elevated: "+path,
			"[simulato] Avvierei come amministratore: "+path))
		return nil
	}
	return fmt.Errorf("%s", L(
		"elevated launch is Windows-only [simulated failure on Unix]",
		"l'avvio come amministratore è solo Windows [fallimento simulato su Unix]"))
}

func usbRestoreInstances(id string) ([]usbDevice, error) {
	return nil, fmt.Errorf("%s", L(
		"USB restore is Windows-only [simulated failure on Unix]",
		"il ripristino USB è solo Windows [fallimento simulato su Unix]"))
}
