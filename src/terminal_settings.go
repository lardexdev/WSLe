package main

// Native copy & paste in Windows Terminal.
//
// Microsoft documents copyOnSelect as a GLOBAL interaction setting
// (root of settings.json), and paste/copy key bindings as global
// actions. JSON fragment extensions can only add profiles and color
// schemes, so putting copyOnSelect inside the WSLe profile fragment
// would be silently ignored. The component installer therefore
// updates the current user's Windows Terminal settings.json directly
// (with a one-time .wsle-bak backup):
//
//   - "copyOnSelect": true  -> selecting text with the mouse copies
//     it to the Windows clipboard immediately, no command needed;
//   - paste bound to Ctrl+V and Ctrl+Shift+V;
//   - copy bound to Ctrl+Shift+C, and any existing Ctrl+C binding
//     removed: Ctrl+C must always interrupt programs in Arch, never
//     copy. (Windows Terminal itself copies instead of interrupting
//     when a selection is active; copyOnSelect makes that gesture
//     unnecessary, and the binding removal covers the rest.)
//
// Trade-off: Ctrl+V pastes instead of reaching the guest, so vim's
// Ctrl+V visual-block is shadowed in Windows Terminal (its default
// behaviour too). Use Ctrl+Q in vim, or remove the binding in
// Settings > Actions.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// terminalSettingsCandidates lists the settings.json locations for
// the Store, Preview and unpackaged Windows Terminal installs.
func terminalSettingsCandidates(localAppData string) []string {
	if localAppData == "" {
		return nil
	}
	return []string{
		filepath.Join(localAppData, "Packages", "Microsoft.WindowsTerminal_8wekyb3d8bbwe", "LocalState", "settings.json"),
		filepath.Join(localAppData, "Packages", "Microsoft.WindowsTerminalPreview_8wekyb3d8bbwe", "LocalState", "settings.json"),
		filepath.Join(localAppData, "Microsoft", "Windows Terminal", "settings.json"),
	}
}

// stripJSONC removes // and /* */ comments and trailing commas so
// encoding/json can parse a Windows Terminal settings file. String
// contents are preserved exactly.
func stripJSONC(data []byte) []byte {
	var out []byte
	inString := false
	escaped := false
	for i := 0; i < len(data); i++ {
		c := data[i]
		if inString {
			out = append(out, c)
			switch {
			case escaped:
				escaped = false
			case c == '\\':
				escaped = true
			case c == '"':
				inString = false
			}
			continue
		}
		switch {
		case c == '"':
			inString = true
			out = append(out, c)
		case c == '/' && i+1 < len(data) && data[i+1] == '/':
			for i < len(data) && data[i] != '\n' {
				i++
			}
			i-- // keep the newline
		case c == '/' && i+1 < len(data) && data[i+1] == '*':
			i += 2
			for i+1 < len(data) && !(data[i] == '*' && data[i+1] == '/') {
				i++
			}
			i++
		default:
			out = append(out, c)
		}
	}
	// Drop trailing commas before } or ].
	var clean []byte
	inString = false
	escaped = false
	for i := 0; i < len(out); i++ {
		c := out[i]
		if inString {
			clean = append(clean, c)
			switch {
			case escaped:
				escaped = false
			case c == '\\':
				escaped = true
			case c == '"':
				inString = false
			}
			continue
		}
		if c == '"' {
			inString = true
			clean = append(clean, c)
			continue
		}
		if c == ',' {
			j := i + 1
			for j < len(out) && (out[j] == ' ' || out[j] == '\t' || out[j] == '\r' || out[j] == '\n') {
				j++
			}
			if j < len(out) && (out[j] == '}' || out[j] == ']') {
				continue
			}
		}
		clean = append(clean, c)
	}
	return clean
}

// desiredTerminalActions are the native copy/paste bindings WSLe
// ensures. Ctrl+C is deliberately absent: it must keep interrupting
// programs in Arch; selection copies automatically instead.
var desiredTerminalActions = []map[string]interface{}{
	{"command": "paste", "keys": "ctrl+v"},
	{"command": "paste", "keys": "ctrl+shift+v"},
	{"command": "copy", "keys": "ctrl+shift+c"},
}

// actionKeys returns the key chords of an action entry ("keys" may
// be a string or an array of strings in newer Terminal versions).
func actionKeys(m map[string]interface{}) []string {
	switch v := m["keys"].(type) {
	case string:
		return []string{v}
	case []interface{}:
		var out []string
		for _, e := range v {
			if str, ok := e.(string); ok {
				out = append(out, str)
			}
		}
		return out
	}
	return nil
}

func isCtrlC(keys string) bool {
	k := strings.ToLower(strings.ReplaceAll(keys, " ", ""))
	return k == "ctrl+c" || k == "control+c"
}

// removeCtrlCBindings drops every action bound to Ctrl+C (filtering
// it out of multi-key entries), so Ctrl+C reaches Arch as SIGINT.
// Returns the filtered actions and whether anything changed.
func removeCtrlCBindings(actions []interface{}) ([]interface{}, bool) {
	changed := false
	var out []interface{}
	for _, entry := range actions {
		m, ok := entry.(map[string]interface{})
		if !ok {
			out = append(out, entry)
			continue
		}
		keys := actionKeys(m)
		var kept []string
		removed := false
		for _, k := range keys {
			if isCtrlC(k) {
				removed = true
			} else {
				kept = append(kept, k)
			}
		}
		if !removed {
			out = append(out, entry)
			continue
		}
		changed = true
		if len(kept) == 0 {
			continue // whole entry was Ctrl+C: drop it
		}
		if len(kept) == 1 {
			m["keys"] = kept[0]
		} else {
			arr := make([]interface{}, len(kept))
			for i, k := range kept {
				arr[i] = k
			}
			m["keys"] = arr
		}
		out = append(out, entry)
	}
	return out, changed
}

// terminalClipboardDiagnosis inspects settings.json content for
// wsle --doctor: copyOnSelect, Ctrl+V paste, and any Ctrl+C binding
// that would steal the interrupt.
func terminalClipboardDiagnosis(data []byte) (copyOnSelect, pasteCtrlV, ctrlCBound bool, err error) {
	settings := map[string]interface{}{}
	if len(strings.TrimSpace(string(data))) > 0 {
		if err := json.Unmarshal(stripJSONC(data), &settings); err != nil {
			return false, false, false, err
		}
	}
	copyOnSelect = settings["copyOnSelect"] == true
	for _, key := range []string{"actions", "keybindings"} {
		actions, _ := settings[key].([]interface{})
		for _, entry := range actions {
			m, ok := entry.(map[string]interface{})
			if !ok {
				continue
			}
			for _, k := range actionKeys(m) {
				if isCtrlC(k) {
					ctrlCBound = true
				}
				if strings.EqualFold(k, "ctrl+v") {
					if cmd, _ := m["command"].(string); cmd == "paste" {
						pasteCtrlV = true
					}
					if cmd, ok := m["command"].(map[string]interface{}); ok && cmd["action"] == "paste" {
						pasteCtrlV = true
					}
				}
			}
		}
	}
	return copyOnSelect, pasteCtrlV, ctrlCBound, nil
}

// patchTerminalSettingsJSON returns settings with copyOnSelect and
// the copy/paste bindings ensured, preserving every other setting.
// changed reports whether anything actually had to change.
func patchTerminalSettingsJSON(data []byte) ([]byte, bool, error) {
	settings := map[string]interface{}{}
	if len(strings.TrimSpace(string(data))) > 0 {
		if err := json.Unmarshal(stripJSONC(data), &settings); err != nil {
			return nil, false, err
		}
	}
	changed := false
	if settings["copyOnSelect"] != true {
		settings["copyOnSelect"] = true
		changed = true
	}
	// Modern Terminal uses "actions"; older files use "keybindings".
	key := "actions"
	if _, ok := settings["actions"]; !ok {
		if _, ok := settings["keybindings"]; ok {
			key = "keybindings"
		}
	}
	var actions []interface{}
	if existing, ok := settings[key].([]interface{}); ok {
		actions = existing
	}
	// Ctrl+C must interrupt, never copy: drop any binding for it
	// (a leftover "copy" on ctrl+c is a prime suspect when Enter /
	// Ctrl+C seem dead after copying on Windows).
	if filtered, removed := removeCtrlCBindings(actions); removed {
		actions = filtered
		changed = true
	}
	for _, want := range desiredTerminalActions {
		found := false
		for _, entry := range actions {
			m, ok := entry.(map[string]interface{})
			if !ok {
				continue
			}
			keys, _ := m["keys"].(string)
			if !strings.EqualFold(keys, want["keys"].(string)) {
				continue
			}
			// Same keys already bound: replace the command so the
			// gesture does what the user expects in WSLe.
			if m["command"] != want["command"] {
				m["command"] = want["command"]
				changed = true
			}
			found = true
			break
		}
		if !found {
			actions = append(actions, want)
			changed = true
		}
	}
	settings[key] = actions
	out, err := json.MarshalIndent(settings, "", "    ")
	if err != nil {
		return nil, false, err
	}
	return append(out, '\n'), changed, nil
}

// applyTerminalClipboardSettings patches every existing Windows
// Terminal settings.json among paths. A one-time backup is kept as
// settings.json.wsle-bak. Returns the paths that were updated.
func applyTerminalClipboardSettings(paths []string) []string {
	var updated []string
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		patched, changed, err := patchTerminalSettingsJSON(data)
		if err != nil || !changed {
			continue
		}
		backup := path + ".wsle-bak"
		if _, err := os.Stat(backup); os.IsNotExist(err) {
			os.WriteFile(backup, data, 0o644)
		}
		tmp := path + ".wsle-tmp"
		if os.WriteFile(tmp, patched, 0o644) != nil {
			continue
		}
		if os.Rename(tmp, path) != nil {
			os.Remove(tmp)
			continue
		}
		updated = append(updated, path)
	}
	return updated
}
