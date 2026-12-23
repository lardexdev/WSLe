package main

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUninstallValues(t *testing.T) {
	v := uninstallValues(`C:\Windows\System32\wsle.exe`, 7*1024*1024, `C:\Users\antonio\Downloads\WSLe`)
	if v["DisplayName"] != "WSLe (WSL Enhanced)" {
		t.Fatalf("DisplayName %v", v["DisplayName"])
	}
	if v["UninstallString"] != `"C:\Windows\System32\wsle.exe" --uninstall-windows` {
		t.Fatalf("UninstallString %v", v["UninstallString"])
	}
	if v["EstimatedSize"] != uint32(7*1024) {
		t.Fatalf("EstimatedSize %v", v["EstimatedSize"])
	}
	if v["InstallLocation"] != `C:\Windows\System32` {
		t.Fatalf("InstallLocation %v", v["InstallLocation"])
	}
}

func TestTerminalFragment(t *testing.T) {
	s := string(terminalFragmentJSON(`C:\Windows\System32\wsle.exe`))
	for _, want := range []string{`"name": "WSLe"`, `System32`, `wsle.exe`} {
		if !strings.Contains(s, want) {
			t.Fatalf("fragment missing %q: %s", want, s)
		}
	}
}

func TestCopyExeReplaceInUse(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "downloads", "wsle.exe")
	dst := filepath.Join(dir, "System32", "wsle.exe")
	os.MkdirAll(filepath.Dir(src), 0o755)
	os.MkdirAll(filepath.Dir(dst), 0o755)
	os.WriteFile(src, []byte("new-version"), 0o755)
	os.WriteFile(dst, []byte("old-version"), 0o755)
	if err := copyExeReplace(src, dst); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(dst)
	if string(b) != "new-version" {
		t.Fatalf("dst = %q", b)
	}
	// Idempotent / same file.
	if err := copyExeReplace(dst, dst); err != nil {
		t.Fatal(err)
	}
}

func TestDeleteDataKeepsIso(t *testing.T) {
	dir := t.TempDir()
	c := &Config{DataDir: dir, IsoDir: filepath.Join(dir, "iso")}
	os.MkdirAll(c.IsoDir, 0o755)
	os.WriteFile(filepath.Join(c.IsoDir, "archlinux-2026.12.01-x86_64.iso"), []byte("iso"), 0o644)
	os.WriteFile(filepath.Join(dir, "wsle.qcow2"), []byte("disk"), 0o644)
	os.WriteFile(filepath.Join(dir, "state.json"), []byte("{}"), 0o644)
	if err := deleteWsleDataKeepIso(c); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(c.IsoDir, "archlinux-2026.12.01-x86_64.iso")); err != nil {
		t.Fatal("ISO must survive data deletion")
	}
	if _, err := os.Stat(filepath.Join(dir, "wsle.qcow2")); !os.IsNotExist(err) {
		t.Fatal("disk should be deleted")
	}
}

// Unregister keeps the cached ISO: fixture with disk+state+iso,
// stdin confirmation DELETE via the shared stdinReader.
func TestUnregisterKeepsIso(t *testing.T) {
	dir := t.TempDir()
	c := &Config{
		DataDir:   dir,
		IsoDir:    filepath.Join(dir, "iso"),
		DiskPath:  filepath.Join(dir, "wsle.qcow2"),
		StatePath: filepath.Join(dir, "state.json"),
		PidPath:   filepath.Join(dir, "qemu.pid"),
		DaemonPid: filepath.Join(dir, "daemon.pid"),
		BootDir:   filepath.Join(dir, "boot"),
	}
	os.MkdirAll(c.IsoDir, 0o755)
	iso := filepath.Join(c.IsoDir, "archlinux-2026.12.01-x86_64.iso")
	os.WriteFile(iso, []byte("iso"), 0o644)
	os.WriteFile(c.DiskPath, []byte("disk"), 0o644)
	os.WriteFile(c.StatePath, []byte(`{"installed":true}`), 0o644)
	old := stdinReader
	stdinReader = bufio.NewReader(strings.NewReader("DELETE\n"))
	defer func() { stdinReader = old }()
	if code := cmdUnregister(c, false); code != 0 {
		t.Fatalf("unregister code %d", code)
	}
	if _, err := os.Stat(iso); err != nil {
		t.Fatal("unregister deleted the cached ISO")
	}
	if _, err := os.Stat(c.DiskPath); !os.IsNotExist(err) {
		t.Fatal("disk should be gone after unregister")
	}
}
