package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPatchTerminalSettingsNativeClipboard(t *testing.T) {
	// JSONC with comments, trailing comma, existing user settings
	// and a Ctrl+V binding pointing somewhere else.
	data := []byte(`{
    // my settings
    "$schema": "https://aka.ms/terminal-profiles-schema",
    "copyOnSelect": false,
    "theme": "dark",
    "actions": [
        { "command": "find", "keys": "ctrl+shift+f" },
        { "command": "sendInput", "keys": "ctrl+v" },
    ],
}`)
	out, changed, err := patchTerminalSettingsJSON(data)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected changes")
	}
	var settings map[string]interface{}
	if err := json.Unmarshal(out, &settings); err != nil {
		t.Fatal(err)
	}
	if settings["copyOnSelect"] != true {
		t.Fatalf("copyOnSelect = %v", settings["copyOnSelect"])
	}
	if settings["theme"] != "dark" {
		t.Fatal("user settings must be preserved")
	}
	bindings := map[string]string{}
	for _, entry := range settings["actions"].([]interface{}) {
		m := entry.(map[string]interface{})
		bindings[m["keys"].(string)] = m["command"].(string)
	}
	if bindings["ctrl+v"] != "paste" || bindings["ctrl+shift+v"] != "paste" {
		t.Fatalf("paste bindings: %v", bindings)
	}
	if bindings["ctrl+shift+c"] != "copy" {
		t.Fatalf("copy binding: %v", bindings)
	}
	if bindings["ctrl+shift+f"] != "find" {
		t.Fatalf("existing binding lost: %v", bindings)
	}
	if _, ok := bindings["ctrl+c"]; ok {
		t.Fatal("Ctrl+C must stay free to interrupt programs")
	}
	// Idempotent: patching again changes nothing.
	_, changed, err = patchTerminalSettingsJSON(out)
	if err != nil || changed {
		t.Fatalf("second patch changed=%v err=%v", changed, err)
	}
}

func TestPatchTerminalSettingsOldKeybindingsAndEmpty(t *testing.T) {
	out, _, err := patchTerminalSettingsJSON([]byte(`{"keybindings": []}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), `"keybindings"`) || strings.Contains(string(out), `"actions"`) {
		t.Fatalf("old keybindings key must be reused: %s", out)
	}
	out, changed, err := patchTerminalSettingsJSON(nil)
	if err != nil || !changed || !strings.Contains(string(out), `"copyOnSelect": true`) {
		t.Fatalf("empty settings: changed=%v err=%v out=%s", changed, err, out)
	}
}

func TestApplyTerminalClipboardSettingsBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	original := []byte("{\n    \"copyOnSelect\": false\n}\n")
	os.WriteFile(path, original, 0o644)
	updated := applyTerminalClipboardSettings([]string{path, filepath.Join(dir, "missing.json")})
	if len(updated) != 1 || updated[0] != path {
		t.Fatalf("updated = %v", updated)
	}
	backup, err := os.ReadFile(path + ".wsle-bak")
	if err != nil || string(backup) != string(original) {
		t.Fatalf("backup = %q err=%v", backup, err)
	}
	patched, _ := os.ReadFile(path)
	if !strings.Contains(string(patched), `"copyOnSelect": true`) {
		t.Fatalf("patched: %s", patched)
	}
	// Fragment stays a valid profile fragment (profiles only):
	// copyOnSelect is global and must not be faked into the profile.
	frag := string(terminalFragmentJSON(`C:\Windows\System32\wsle.exe`))
	var parsed map[string]interface{}
	if err := json.Unmarshal([]byte(frag), &parsed); err != nil {
		t.Fatal(err)
	}
	if _, ok := parsed["profiles"]; !ok {
		t.Fatalf("fragment profiles missing: %s", frag)
	}
}

// Regression: a leftover copy binding on Ctrl+C must be removed by
// the patch (Ctrl+C interrupts), including object commands and
// multi-key entries; Ctrl+V paste stays.
func TestPatchRemovesCtrlCBinding(t *testing.T) {
	data := []byte(`{
    "copyOnSelect": true,
    "actions": [
        { "command": "copy", "keys": "ctrl+c" },
        { "command": {"action": "copy"}, "keys": ["ctrl+c", "ctrl+shift+c"] },
        { "command": "paste", "keys": "ctrl+v" }
    ]
}`)
	out, changed, err := patchTerminalSettingsJSON(data)
	if err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	copySel, pasteV, ctrlC, err := terminalClipboardDiagnosis(out)
	if err != nil {
		t.Fatal(err)
	}
	if ctrlC {
		t.Fatalf("ctrl+c binding survived: %s", out)
	}
	if !copySel || !pasteV {
		t.Fatalf("copyOnSelect=%v pasteCtrlV=%v out=%s", copySel, pasteV, out)
	}
	if !strings.Contains(string(out), "ctrl+shift+c") {
		t.Fatalf("ctrl+shift+c copy lost: %s", out)
	}
	// Diagnosis detects the bad state before patching.
	_, _, badCtrlC, err := terminalClipboardDiagnosis(data)
	if err != nil || !badCtrlC {
		t.Fatalf("diagnosis missed ctrl+c: %v %v", badCtrlC, err)
	}
	// Idempotent.
	_, changed, err = patchTerminalSettingsJSON(out)
	if err != nil || changed {
		t.Fatalf("second patch changed=%v err=%v", changed, err)
	}
}
