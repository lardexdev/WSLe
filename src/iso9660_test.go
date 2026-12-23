package main

import (
	"os"
	"path/filepath"
	"testing"
)

// Test with a real Arch ISO: WSLE_TEST_ISO=/path/archlinux-*.iso go test -run TestExtractIso
func TestExtractIsoBootFiles(t *testing.T) {
	iso := os.Getenv("WSLE_TEST_ISO")
	if iso == "" {
		t.Skip("WSLE_TEST_ISO not set")
	}
	dir := t.TempDir()
	for _, inner := range []string{"arch/boot/x86_64/vmlinuz-linux", "arch/boot/x86_64/initramfs-linux.img"} {
		dest := filepath.Join(dir, filepath.Base(inner))
		if err := extractIsoFile(iso, inner, dest); err != nil {
			t.Fatalf("extract %s: %v", inner, err)
		}
		fi, err := os.Stat(dest)
		if err != nil || fi.Size() < 1024*1024 {
			t.Fatalf("%s extracted too small: %v %v", inner, fi, err)
		}
		t.Logf("%s -> %d bytes", inner, fi.Size())
	}
	// Compare against a reference extraction if present.
	if ref := os.Getenv("WSLE_TEST_KERNEL_REF"); ref != "" {
		got, _ := sha256File(filepath.Join(dir, "vmlinuz-linux"))
		want, _ := sha256File(ref)
		if got != want {
			t.Fatalf("kernel sha256 differs: got %s want %s", got, want)
		}
	}
}
