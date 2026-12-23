package main

// Shared PATH logic (pure functions, unit-tested): the Windows
// registry code and the Unix test doubles both build on these.

import (
	"os"
	"path/filepath"
	"strings"
)

func exeDir() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	abs, err := filepath.Abs(exe)
	if err != nil {
		abs = exe
	}
	return filepath.Dir(abs)
}

func pathContains(pathValue, dir string) bool {
	for _, p := range strings.Split(pathValue, ";") {
		if strings.EqualFold(strings.TrimSpace(p), dir) {
			return true
		}
	}
	return false
}

// addToPathValue returns the new PATH value and whether it changed.
func addToPathValue(current, dir string) (string, bool) {
	if pathContains(current, dir) {
		return current, false
	}
	if strings.TrimSpace(current) == "" {
		return dir, true
	}
	return strings.TrimRight(current, ";") + ";" + dir, true
}

// removeFromPathValue returns the new PATH value and whether it changed.
func removeFromPathValue(current, dir string) (string, bool) {
	if !pathContains(current, dir) {
		return current, false
	}
	var kept []string
	for _, p := range strings.Split(current, ";") {
		if strings.TrimSpace(p) != "" && !strings.EqualFold(strings.TrimSpace(p), dir) {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, ";"), true
}
