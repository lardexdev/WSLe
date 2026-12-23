//go:build !windows

package main

// Unix test doubles for the Windows component install. With
// WSLE_TEST_SYSTEM_DIR set, install/uninstall run for real against
// that directory; the registry becomes a JSON file next to it and
// PATH edits are simulated, so the whole flow is unit-testable.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

func simulatedRegistryPath() string {
	dir := os.Getenv("WSLE_TEST_SYSTEM_DIR")
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "uninstall-registry.json")
}

func registerUninstall(values map[string]interface{}) error {
	path := simulatedRegistryPath()
	if path == "" {
		return fmt.Errorf("%s", L("simulated registry unavailable", "registro simulato non disponibile"))
	}
	// JSON numbers: keep EstimatedSize readable in the fixture.
	b, _ := json.MarshalIndent(values, "", "  ")
	return os.WriteFile(path, append(b, '\n'), 0o644)
}

func unregisterUninstall() error {
	path := simulatedRegistryPath()
	if path == "" {
		return nil
	}
	err := os.Remove(path)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func registeredSourceDir() string {
	path := simulatedRegistryPath()
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var values map[string]interface{}
	if json.Unmarshal(b, &values) != nil {
		return ""
	}
	s, _ := values["WSLeSourceDir"].(string)
	return s
}

func removeDirFromPaths(dir string) {
	fmt.Println(L(
		"[simulated] Would remove "+dir+" from the user/system PATH.",
		"[simulato] Rimuoverei "+dir+" dal PATH utente/di sistema."))
}

func scheduleDelete(path string) {
	os.Remove(path)
}

func relaunchElevated(args []string) (int, error) {
	return 1, fmt.Errorf("%s", L(
		"UAC elevation is Windows-only [simulated failure on Unix]",
		"l'elevazione UAC è solo Windows [fallimento simulato su Unix]"))
}

func installTerminalFragment(exePath string) string {
	dir := os.Getenv("WSLE_TEST_TERMINAL_DIR")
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
	note := L("Windows Terminal profile \"WSLe\" added ("+path+"). [simulated]",
		"Profilo Windows Terminal \"WSLe\" aggiunto ("+path+"). [simulato]")
	if updated := applyTerminalClipboardSettings([]string{filepath.Join(dir, "settings.json")}); len(updated) > 0 {
		note += "\n" + L(
			"Native copy & paste enabled in Windows Terminal (select text = copy, Ctrl+V = paste). [simulated]",
			"Copia e incolla nativi abilitati in Windows Terminal (selezione = copia, Ctrl+V = incolla). [simulato]")
	}
	return note
}

func removeTerminalFragment() {
	dir := os.Getenv("WSLE_TEST_TERMINAL_DIR")
	if dir == "" {
		return
	}
	os.Remove(filepath.Join(dir, "wsle.json"))
}
