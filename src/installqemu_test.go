package main

import (
	"os"
	"strings"
	"testing"
)

func TestSelectLatestQemuInstaller(t *testing.T) {
	html := `<a href="qemu-w64-setup-20240101.exe">old</a>
<a href="qemu-w64-setup-20251201.exe">new</a>
<a href="qemu-w64-setup-20251201.sha512">sha</a>`
	exe, sha := selectLatestQemuInstaller(html)
	if exe != "qemu-w64-setup-20251201.exe" || sha != "qemu-w64-setup-20251201.sha512" {
		t.Fatalf("got %q %q", exe, sha)
	}
	if exe, _ := selectLatestQemuInstaller("nothing"); exe != "" {
		t.Fatalf("empty listing gave %q", exe)
	}
}

// QEMU installs only from the official site: no package manager path.
func TestNoPackageManagerPath(t *testing.T) {
	for _, f := range []string{"installqemu.go", "main.go", "qemu.go"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(strings.ToLower(string(b)), "wing"+"et") {
			t.Errorf("%s still mentions a package manager", f)
		}
	}
	b, _ := os.ReadFile("installqemu.go")
	if !strings.Contains(string(b), "https://qemu.weilnetz.de/w64") {
		t.Error("official QEMU Windows URL missing")
	}
}
