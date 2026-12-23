package main

// Direct kernel boot for the installed system: skip SeaBIOS + GRUB and
// hand QEMU the guest's own kernel/initramfs with -kernel/-initrd/
// -append, exactly like the live system already boots. The extracted
// kernel lives per-distro in boot/installed/ next to a meta.json
// (kernel version, root UUID, SHA256 of both files). It is only used
// when every check passes; any doubt falls back to the BIOS/GRUB boot
// with the reason printed, never silently, and never with a kernel
// that does not match the modules on disk.
//
// Keeping the extracted kernel in sync with the guest:
//   - automatic install uploads /boot/vmlinuz-linux + initramfs +
//     metadata to wsle.exe over the one-time install channel;
//   - wsle --fix extracts them over SSH from the running guest;
//   - a pacman hook in the guest copies the new kernel into
//     ~/shared/.wsle-boot/<distro>/ after a linux package update, and
//     wsle imports it (SHA256-verified) before the next boot;
//   - wsle --shutdown re-syncs over SSH before powering off.
// Snapshot restore / clone / import invalidate the extracted kernel
// until it is re-extracted: the disk changed underneath it.

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type kernelMeta struct {
	KernelVersion string `json:"kernelVersion"`
	RootUUID      string `json:"rootUUID"`
	RootDevice    string `json:"rootDevice,omitempty"`
	KernelSHA256  string `json:"kernelSHA256"`
	InitrdSHA256  string `json:"initrdSHA256"`
	ExtractedAt   string `json:"extractedAt,omitempty"`
	Source        string `json:"source,omitempty"` // install|fix|ssh|shared-hook
}

func installedBootDir(c *Config) string {
	return filepath.Join(c.BootDir, "installed")
}

func installedKernelPaths(c *Config) (kernel, initrd, meta string) {
	d := installedBootDir(c)
	return filepath.Join(d, "vmlinuz-linux"),
		filepath.Join(d, "initramfs-linux.img"),
		filepath.Join(d, "meta.json")
}

// bootModeEffective: saved/flag value, default kernel.
func (c *Config) bootModeEffective() string {
	if c.BootMode == "bios" {
		return "bios"
	}
	return "kernel"
}

var uuidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// verifyInstalledKernel checks the extracted kernel/initramfs against
// their metadata. It returns the boot files + meta when direct boot is
// safe, or a localized reason why BIOS boot must be used instead.
func verifyInstalledKernel(c *Config) (*bootFiles, *kernelMeta, string) {
	kernel, initrd, metaPath := installedKernelPaths(c)
	if !fileExists(kernel) || !fileExists(initrd) || !fileExists(metaPath) {
		return nil, nil, L("no extracted guest kernel yet (run wsle --fix once while Arch can start, it extracts /boot/vmlinuz-linux over SSH)",
			"nessun kernel guest estratto (esegui una volta wsle --fix con Arch avviabile: estrae /boot/vmlinuz-linux via SSH)")
	}
	var meta kernelMeta
	if err := readJSONFile(metaPath, &meta); err != nil {
		return nil, nil, L("kernel metadata unreadable: ", "metadati kernel illeggibili: ") + err.Error()
	}
	if meta.KernelVersion == "" {
		return nil, nil, L("kernel metadata has no kernel version", "i metadati kernel non hanno la versione del kernel")
	}
	if !uuidRe.MatchString(meta.RootUUID) {
		return nil, nil, L("kernel metadata has no valid root UUID", "i metadati kernel non hanno un UUID root valido")
	}
	for _, f := range []struct {
		path, want, label string
		minSize           int64
	}{
		{kernel, meta.KernelSHA256, "vmlinuz-linux", 1 << 20},
		{initrd, meta.InitrdSHA256, "initramfs-linux.img", 1 << 20},
	} {
		fi, err := os.Stat(f.path)
		if err != nil || fi.Size() < f.minSize {
			return nil, nil, L("extracted ", "file estratto ") + f.label + L(" missing or too small", " mancante o troppo piccolo")
		}
		got, err := sha256File(f.path)
		if err != nil || !strings.EqualFold(got, f.want) {
			return nil, nil, L("SHA256 mismatch on extracted ", "SHA256 non corrispondente su ") + f.label +
				L(" (kernel/initramfs may not match the modules on disk)", " (kernel/initramfs potrebbero non corrispondere ai moduli su disco)")
		}
	}
	return &bootFiles{Kernel: kernel, Initrd: initrd}, &meta, ""
}

// invalidateInstalledKernel drops the extracted kernel: after a
// snapshot restore, clone or import the disk changed underneath it,
// so direct boot stays off (BIOS fallback) until re-extraction.
func invalidateInstalledKernel(c *Config) {
	os.RemoveAll(installedBootDir(c))
}

// sharedKernelDir is where the guest pacman hook drops a freshly
// updated kernel, inside the shared folder.
func sharedKernelDir(c *Config) string {
	name := c.Distro
	if name == "" {
		name = distroName
	}
	return filepath.Join(c.SharedDir, ".wsle-boot", name)
}

// importSharedKernel adopts a kernel the guest hook copied into the
// shared folder, after verifying both SHA256 against its metadata.
// Returns true when a (different) kernel was imported.
func importSharedKernel(c *Config) bool {
	srcDir := sharedKernelDir(c)
	srcKernel := filepath.Join(srcDir, "vmlinuz-linux")
	srcInitrd := filepath.Join(srcDir, "initramfs-linux.img")
	srcMeta := filepath.Join(srcDir, "meta.json")
	if !fileExists(srcKernel) || !fileExists(srcInitrd) || !fileExists(srcMeta) {
		return false
	}
	var meta kernelMeta
	if err := readJSONFile(srcMeta, &meta); err != nil {
		return false
	}
	if meta.KernelVersion == "" || !uuidRe.MatchString(meta.RootUUID) {
		return false
	}
	for _, f := range []struct{ path, want string }{
		{srcKernel, meta.KernelSHA256}, {srcInitrd, meta.InitrdSHA256},
	} {
		got, err := sha256File(f.path)
		if err != nil || !strings.EqualFold(got, f.want) {
			return false // never import an unverified kernel
		}
	}
	// Already the same kernel? Nothing to do.
	if _, cur, reason := verifyInstalledKernel(c); reason == "" &&
		strings.EqualFold(cur.KernelSHA256, meta.KernelSHA256) &&
		strings.EqualFold(cur.InitrdSHA256, meta.InitrdSHA256) {
		return false
	}
	kernel, initrd, metaPath := installedKernelPaths(c)
	if err := os.MkdirAll(installedBootDir(c), 0o755); err != nil {
		return false
	}
	if err := copyFileAtomic(srcKernel, kernel); err != nil {
		return false
	}
	if err := copyFileAtomic(srcInitrd, initrd); err != nil {
		return false
	}
	meta.Source = "shared-hook"
	meta.ExtractedAt = time.Now().Format(time.RFC3339)
	if err := writeKernelMeta(metaPath, &meta); err != nil {
		return false
	}
	fmt.Printf(L("WSLe: guest kernel updated (%s): imported from the shared folder for direct boot.\n",
		"WSLe: kernel guest aggiornato (%s): importato dalla cartella shared per il boot diretto.\n"), meta.KernelVersion)
	return true
}

func copyFileAtomic(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

func writeKernelMeta(path string, meta *kernelMeta) error {
	b, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// prepareInstalledBoot decides how the installed system boots. It
// returns boot files for direct kernel boot, or nil for BIOS/GRUB
// (configured, or fallback with the reason printed). Custom
// kernel/ISO boots are handled by the caller and never reach here.
func prepareInstalledBoot(c *Config) *bootFiles {
	if c.bootModeEffective() == "bios" {
		return nil
	}
	if !c.DryRun {
		importSharedKernel(c)
	}
	bf, meta, reason := verifyInstalledKernel(c)
	if reason != "" {
		fmt.Printf(L("WSLe: direct kernel boot unavailable (%s): falling back to BIOS/GRUB boot.\n",
			"WSLe: boot diretto da kernel non disponibile (%s): ripiego su boot BIOS/GRUB.\n"), reason)
		return nil
	}
	if !c.DryRun {
		fmt.Printf(L("WSLe: direct kernel boot (%s, root UUID %s): skipping SeaBIOS and GRUB.\n",
			"WSLe: boot diretto da kernel (%s, UUID root %s): salto SeaBIOS e GRUB.\n"),
			meta.KernelVersion, meta.RootUUID)
	}
	c.installedKernelMeta = meta
	return bf
}

// installedAppend is the kernel command line for direct boot: same
// console order as GRUB (last console= wins -> ttyS0), root by UUID.
func installedAppend(c *Config) string {
	root := "root=/dev/vda2"
	if c.installedKernelMeta != nil && uuidRe.MatchString(c.installedKernelMeta.RootUUID) {
		root = "root=UUID=" + c.installedKernelMeta.RootUUID
	}
	return root + " rw console=tty0 console=ttyS0,115200 " +
		quietParams(c) + "systemd.setenv=TERM=xterm-256color"
}

// ---------------------------------------------------------- SSH sync

// sshCapture runs a command in the guest and captures stdout. Stdin
// and stderr stay on the terminal so an SSH/sudo password prompt
// still works; with the provisioned key it is silent.
func sshCapture(c *Config, remote string) ([]byte, error) {
	ssh, err := findSSH()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(ssh, append(sshArgs(c, false), remote)...)
	cmd.Stdin = nil
	cmd.Stderr = os.Stderr
	var out strings.Builder
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	return []byte(out.String()), nil
}

// sshDownload streams a guest file to a local path over SSH.
func sshDownload(c *Config, remotePath, localPath string) error {
	ssh, err := findSSH()
	if err != nil {
		return err
	}
	tmp := localPath + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	// /boot/initramfs-linux.img is often 0600 root: try plain cat,
	// then passwordless sudo. Interactive sudo is left to --fix,
	// whose root script copies the kernel to the shared folder.
	runErr := func() error {
		for _, remote := range []string{
			"cat -- " + shellQuote(remotePath),
			"sudo -n cat -- " + shellQuote(remotePath),
		} {
			if _, err := f.Seek(0, 0); err != nil {
				return err
			}
			if err := f.Truncate(0); err != nil {
				return err
			}
			cmd := exec.Command(ssh, append(sshArgs(c, false), remote)...)
			cmd.Stdin = nil
			cmd.Stderr = os.Stderr
			cmd.Stdout = f
			if err := cmd.Run(); err == nil {
				return nil
			} else if remote[0] == 's' {
				return err
			}
		}
		return nil
	}()
	closeErr := f.Close()
	if runErr != nil || closeErr != nil {
		os.Remove(tmp)
		if runErr != nil {
			return runErr
		}
		return closeErr
	}
	return os.Rename(tmp, localPath)
}

// guestKernelInfo asks the running guest for its kernel version, root
// UUID/device and the SHA256 of /boot/vmlinuz-linux + initramfs.
func guestKernelInfo(c *Config) (*kernelMeta, error) {
	script := `v=$(ls /usr/lib/modules 2>/dev/null | sort -V | tail -n 1); ` +
		`echo "version=$v"; ` +
		`echo "rootuuid=$(findmnt -no UUID / 2>/dev/null)"; ` +
		`echo "rootdev=$(findmnt -no SOURCE / 2>/dev/null)"; ` +
		`sha256sum /boot/vmlinuz-linux /boot/initramfs-linux.img 2>/dev/null`
	out, err := sshCapture(c, script)
	if err != nil {
		return nil, err
	}
	meta := &kernelMeta{Source: "ssh"}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "version="):
			meta.KernelVersion = strings.TrimPrefix(line, "version=")
		case strings.HasPrefix(line, "rootuuid="):
			meta.RootUUID = strings.TrimPrefix(line, "rootuuid=")
		case strings.HasPrefix(line, "rootdev="):
			meta.RootDevice = strings.TrimPrefix(line, "rootdev=")
		case strings.HasSuffix(line, "/boot/vmlinuz-linux"):
			meta.KernelSHA256 = strings.Fields(line)[0]
		case strings.HasSuffix(line, "/boot/initramfs-linux.img"):
			meta.InitrdSHA256 = strings.Fields(line)[0]
		}
	}
	if meta.KernelVersion == "" || !uuidRe.MatchString(meta.RootUUID) ||
		meta.KernelSHA256 == "" || meta.InitrdSHA256 == "" {
		return nil, fmt.Errorf(L("guest did not report a usable kernel (version=%q rootUUID=%q)",
			"il guest non ha riportato un kernel utilizzabile (versione=%q UUID root=%q)"),
			meta.KernelVersion, meta.RootUUID)
	}
	return meta, nil
}

// syncKernelFromGuest extracts /boot/vmlinuz-linux + initramfs from
// the running guest over SSH when they differ from the extracted
// copy. Best effort with a printed outcome; the caller decides
// whether a failure matters (--fix: warn; --shutdown: ignore).
func syncKernelFromGuest(c *Config, source string) error {
	meta, err := guestKernelInfo(c)
	if err != nil {
		return err
	}
	if _, cur, reason := verifyInstalledKernel(c); reason == "" &&
		strings.EqualFold(cur.KernelSHA256, meta.KernelSHA256) &&
		strings.EqualFold(cur.InitrdSHA256, meta.InitrdSHA256) &&
		cur.RootUUID == meta.RootUUID {
		return nil // already in sync
	}
	if err := os.MkdirAll(installedBootDir(c), 0o755); err != nil {
		return err
	}
	kernel, initrd, metaPath := installedKernelPaths(c)
	if err := sshDownload(c, "/boot/vmlinuz-linux", kernel); err != nil {
		return fmt.Errorf(L("downloading guest kernel failed: %w", "download kernel guest fallito: %w"), err)
	}
	if err := sshDownload(c, "/boot/initramfs-linux.img", initrd); err != nil {
		return fmt.Errorf(L("downloading guest initramfs failed: %w", "download initramfs guest fallito: %w"), err)
	}
	// Verify what actually arrived before trusting it for boot.
	for _, f := range []struct{ path, want string }{
		{kernel, meta.KernelSHA256}, {initrd, meta.InitrdSHA256},
	} {
		got, err := sha256File(f.path)
		if err != nil || !strings.EqualFold(got, f.want) {
			return fmt.Errorf(L("SHA256 mismatch after extracting %s: not using it for direct boot",
				"SHA256 non corrispondente dopo l'estrazione di %s: non lo uso per il boot diretto"), filepath.Base(f.path))
		}
	}
	meta.Source = source
	meta.ExtractedAt = time.Now().Format(time.RFC3339)
	if err := writeKernelMeta(metaPath, meta); err != nil {
		return err
	}
	fmt.Printf(L("WSLe: guest kernel %s extracted for direct boot (root UUID %s).\n",
		"WSLe: kernel guest %s estratto per il boot diretto (UUID root %s).\n"),
		meta.KernelVersion, meta.RootUUID)
	return nil
}

// kernelHookGuestSetup is the guest-side pacman hook + sync helper,
// shared by the install bootstrap (root="/mnt") and wsle --fix
// (root=""). After a linux package update it copies the new kernel
// into ~/shared/.wsle-boot/<distro>/ with metadata, so the next
// direct boot uses the kernel that matches the modules on disk.
func kernelHookGuestSetup(root, distro, user string) string {
	if distro == "" {
		distro = distroName
	}
	return fmt.Sprintf(`mkdir -p %[1]s/usr/local/lib/wsle %[1]s/etc/pacman.d/hooks
cat > %[1]s/usr/local/lib/wsle/wsle-kernel-sync <<'WSLE_KERNEL_SYNC'
#!/bin/bash
# Copy the installed kernel to the shared folder so wsle.exe can
# direct-boot it (skipping SeaBIOS/GRUB) with matching modules.
set -u
DISTRO=%[2]q
USER_NAME=%[3]q
SHARED="/home/$USER_NAME/shared"
DEST="$SHARED/.wsle-boot/$DISTRO"
[ -f /boot/vmlinuz-linux ] && [ -f /boot/initramfs-linux.img ] || exit 0
mountpoint -q "$SHARED" 2>/dev/null || exit 0
mkdir -p "$DEST" || exit 0
VERSION=$(ls /usr/lib/modules 2>/dev/null | sort -V | tail -n 1)
ROOTUUID=$(findmnt -no UUID / 2>/dev/null)
ROOTDEV=$(findmnt -no SOURCE / 2>/dev/null)
KSHA=$(sha256sum /boot/vmlinuz-linux | cut -d' ' -f1)
ISHA=$(sha256sum /boot/initramfs-linux.img | cut -d' ' -f1)
cp -f /boot/vmlinuz-linux "$DEST/vmlinuz-linux.tmp" && mv -f "$DEST/vmlinuz-linux.tmp" "$DEST/vmlinuz-linux"
cp -f /boot/initramfs-linux.img "$DEST/initramfs-linux.img.tmp" && mv -f "$DEST/initramfs-linux.img.tmp" "$DEST/initramfs-linux.img"
printf '{"kernelVersion":"%%s","rootUUID":"%%s","rootDevice":"%%s","kernelSHA256":"%%s","initrdSHA256":"%%s","source":"shared-hook"}\n' \
  "$VERSION" "$ROOTUUID" "$ROOTDEV" "$KSHA" "$ISHA" > "$DEST/meta.json.tmp" && mv -f "$DEST/meta.json.tmp" "$DEST/meta.json"
chown -R "$USER_NAME:$USER_NAME" "$SHARED/.wsle-boot" 2>/dev/null || true
WSLE_KERNEL_SYNC
chmod 755 %[1]s/usr/local/lib/wsle/wsle-kernel-sync
cat > %[1]s/etc/pacman.d/hooks/wsle-kernel.hook <<'WSLE_KERNEL_HOOK'
[Trigger]
Operation = Install
Operation = Upgrade
Type = Package
Target = linux
Target = linux-lts
Target = linux-zen
Target = linux-hardened

[Action]
Description = WSLe: syncing kernel for direct boot...
When = PostTransaction
Exec = /usr/local/lib/wsle/wsle-kernel-sync
WSLE_KERNEL_HOOK
`, root, distro, user)
}

// bootModeLabel describes the configured boot mode for status/doctor.
func bootModeLabel(c *Config) string {
	if c.bootModeEffective() == "bios" {
		return L("bios (SeaBIOS + GRUB; wsle --config boot=kernel for direct kernel boot)",
			"bios (SeaBIOS + GRUB; wsle --config boot=kernel per il boot diretto da kernel)")
	}
	if _, meta, reason := verifyInstalledKernel(c); reason == "" {
		return fmt.Sprintf(L("kernel (direct, %s, root UUID %s; skipping SeaBIOS/GRUB)",
			"kernel (diretto, %s, UUID root %s; salto SeaBIOS/GRUB)"), meta.KernelVersion, meta.RootUUID)
	} else {
		return L("kernel (direct boot configured, BIOS fallback until extracted: ",
			"kernel (boot diretto configurato, fallback BIOS finché non estratto: ") + reason + ")"
	}
}
