package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFakeKernel(t *testing.T, dir, version string) *kernelMeta {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	kernel := filepath.Join(dir, "vmlinuz-linux")
	initrd := filepath.Join(dir, "initramfs-linux.img")
	if err := os.WriteFile(kernel, make([]byte, 2<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(initrd, make([]byte, 3<<20), 0o644); err != nil {
		t.Fatal(err)
	}
	ks, _ := sha256File(kernel)
	is, _ := sha256File(initrd)
	meta := &kernelMeta{
		KernelVersion: version,
		RootUUID:      "12345678-1234-1234-1234-123456789abc",
		RootDevice:    "/dev/vda2",
		KernelSHA256:  ks,
		InitrdSHA256:  is,
	}
	if err := writeKernelMeta(filepath.Join(dir, "meta.json"), meta); err != nil {
		t.Fatal(err)
	}
	return meta
}

func TestVerifyInstalledKernelAndFallback(t *testing.T) {
	c := &Config{BootDir: t.TempDir(), Distro: "Arch"}
	if _, _, reason := verifyInstalledKernel(c); reason == "" {
		t.Fatal("missing kernel must fall back to BIOS with a reason")
	}
	writeFakeKernel(t, installedBootDir(c), "7.3.9-arch1-1")
	bf, meta, reason := verifyInstalledKernel(c)
	if reason != "" || bf == nil || meta.KernelVersion != "7.3.9-arch1-1" {
		t.Fatalf("valid kernel rejected: bf=%v meta=%v reason=%q", bf, meta, reason)
	}
	// Corrupt the initramfs: SHA mismatch must fall back, never boot it.
	initrd := filepath.Join(installedBootDir(c), "initramfs-linux.img")
	f, _ := os.OpenFile(initrd, os.O_WRONLY, 0)
	f.WriteAt([]byte{0xFF}, 100)
	f.Close()
	if _, _, reason := verifyInstalledKernel(c); !strings.Contains(reason, "SHA256") {
		t.Fatalf("corrupt initramfs must fall back with SHA256 reason, got %q", reason)
	}
	// Invalidate (snapshot restore/clone/import) removes it entirely.
	invalidateInstalledKernel(c)
	if fileExists(filepath.Join(installedBootDir(c), "meta.json")) {
		t.Fatal("invalidate must remove extracted kernel metadata")
	}
}

func TestBootModeConfigAndAppend(t *testing.T) {
	c := &Config{BootDir: t.TempDir(), Distro: "Arch", QuietBoot: true}
	if c.bootModeEffective() != "kernel" {
		t.Fatal("default boot mode must be kernel")
	}
	c.BootMode = "bios"
	if c.bootModeEffective() != "bios" || prepareInstalledBoot(c) != nil {
		t.Fatal("bios mode must not direct-boot")
	}
	c.BootMode = "kernel"
	writeFakeKernel(t, installedBootDir(c), "7.3.9-arch1-1")
	bf := prepareInstalledBoot(c)
	if bf == nil {
		t.Fatal("verified kernel must direct-boot")
	}
	appendLine := installedAppend(c)
	for _, want := range []string{"root=UUID=12345678-1234-1234-1234-123456789abc", "console=tty0 console=ttyS0,115200", "loglevel=3"} {
		if !strings.Contains(appendLine, want) {
			t.Fatalf("append %q missing %q", appendLine, want)
		}
	}
	args := qemuArgs(c, modeInstalled, "", bf, vmAttempt{accel: "tcg", accelArg: "tcg", cpu: "max"}, "")
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "-kernel") || !strings.Contains(joined, "-initrd") || strings.Contains(joined, "order=c") {
		t.Fatalf("direct boot args wrong: %s", joined)
	}
	// BIOS fallback args keep GRUB boot order.
	args = qemuArgs(c, modeInstalled, "", nil, vmAttempt{accel: "tcg", accelArg: "tcg", cpu: "max"}, "")
	if !strings.Contains(strings.Join(args, " "), "order=c") {
		t.Fatal("BIOS fallback must keep -boot order=c")
	}
}

func TestImportSharedKernel(t *testing.T) {
	c := &Config{BootDir: t.TempDir(), SharedDir: t.TempDir(), Distro: "Arch"}
	writeFakeKernel(t, sharedKernelDir(c), "7.4.0-arch1-1")
	if !importSharedKernel(c) {
		t.Fatal("verified shared kernel must be imported")
	}
	if _, meta, reason := verifyInstalledKernel(c); reason != "" || meta.KernelVersion != "7.4.0-arch1-1" {
		t.Fatalf("imported kernel invalid: %v %q", meta, reason)
	}
	if importSharedKernel(c) {
		t.Fatal("same kernel must not be re-imported")
	}
	// Tampered shared kernel is never imported.
	kernel := filepath.Join(sharedKernelDir(c), "vmlinuz-linux")
	f, _ := os.OpenFile(kernel, os.O_WRONLY, 0)
	f.WriteAt([]byte{0xFF}, 7)
	f.Close()
	if importSharedKernel(c) {
		t.Fatal("tampered shared kernel must not be imported")
	}
}

func TestKernelHookSetup(t *testing.T) {
	s := kernelHookGuestSetup("", "Arch", "antonio")
	for _, want := range []string{"wsle-kernel.hook", "Target = linux", "wsle-kernel-sync", ".wsle-boot", "meta.json"} {
		if !strings.Contains(s, want) {
			t.Fatalf("hook setup missing %q", want)
		}
	}
	if strings.Contains(s, "__") && strings.Contains(s, "__WSLE") {
		t.Fatal("unreplaced placeholder in hook setup")
	}
}
