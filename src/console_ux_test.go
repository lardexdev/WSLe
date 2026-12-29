package main

import (
	"os"
	"strings"
	"testing"
)

// The interactive start must never clear the terminal screen or
// scrollback: wsle opens in the same window like wsl.exe.
func TestNoClearScreenSequences(t *testing.T) {
	for _, f := range []string{"main.go", "qemu.go", "ssh.go", "clipboard.go"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, seq := range []string{`\x1b[2J`, `\x1b[3J`, `\x1b[H\x1b[2J`, "Clear-Host"} {
			if strings.Contains(string(b), seq) {
				t.Errorf("%s contains clear sequence %q", f, seq)
			}
		}
	}
}

// Silent, invisible startup like wsl.exe: no "starting in the
// background" message, and QEMU/daemon spawned with
// CREATE_NO_WINDOW + HideWindow so no QEMU window or taskbar
// button ever appears (DETACHED_PROCESS would make QEMU allocate
// a visible console).
func TestSilentInvisibleStartup(t *testing.T) {
	for _, f := range []string{"main.go", "qemu.go"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, msg := range []string{"starting Arch in the background", "avvio Arch in background", "starting Arch Linux", "avvio Arch Linux"} {
			if strings.Contains(string(b), msg) {
				t.Errorf("%s still prints startup message %q", f, msg)
			}
		}
	}
	b, err := os.ReadFile("platform_windows.go")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{"createNoWindow", "0x08000000", "HideWindow:    true", "func hiddenChildAttrs", "func detachAttrs"} {
		if !strings.Contains(s, want) {
			t.Errorf("platform_windows.go missing %q", want)
		}
	}
	if strings.Contains(s, "0x00000008") {
		t.Error("platform_windows.go still uses DETACHED_PROCESS (0x8): QEMU would get a visible console")
	}
	q, err := os.ReadFile("qemu.go")
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(q), "hiddenChildAttrs(cmd)"); n < 3 {
		t.Errorf("qemu.go hiddenChildAttrs calls = %d, want >=3 (qemu-img, foreground, daemon)", n)
	}
	// Headless default stays -display none; the WSLEG gtk window is
	// opt-in only (guiEnabled), never the default start.
	if !strings.Contains(string(q), `display := "none"`) || !strings.Contains(string(q), "guiEnabled(mode)") {
		t.Error("qemu.go lost headless -display none default / WSLEG opt-in gate")
	}
}
