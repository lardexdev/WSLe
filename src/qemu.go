package main

// Hidden QEMU, official Arch ISO, qcow2 disk. Design carried over from
// ArchShell 1.3 (verified end to end): -display none, serial stdio in
// the current console, WHPX with TCG fallback, NAT + SSH, direct kernel
// boot for the live system with console ttyS0, and for the installed
// system too when the extracted guest kernel verifies (boot_kernel.go). Install/Installed use
// -vga std with display none: without a VGA the live tty1 does not
// autologin (the script= bootstrap never runs) and GRUB stays silent.

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

const mirrorBase = "https://geo.mirror.pkgbuild.com/iso/latest"

func findQemu() string {
	for _, n := range []string{"qemu-system-x86_64.exe", "qemu-system-x86_64"} {
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
	}
	for _, c := range qemuCandidates() {
		if fileExists(c) {
			return c
		}
	}
	return ""
}

func findQemuImg(qemuPath string) string {
	if qemuPath != "" {
		dir := filepath.Dir(qemuPath)
		for _, n := range []string{"qemu-img.exe", "qemu-img"} {
			p := filepath.Join(dir, n)
			if fileExists(p) {
				return p
			}
		}
	}
	if p, err := exec.LookPath("qemu-img"); err == nil {
		return p
	}
	return ""
}

func requireQemu(c *Config) (string, error) {
	q := findQemu()
	if q != "" {
		return q, nil
	}
	if c.DryRun {
		fmt.Println(L("QEMU not found on this machine: dry-run with the standard Windows path.", "QEMU non trovato su questa macchina: dry-run con percorso Windows standard."))
		return `C:\Program Files\qemu\qemu-system-x86_64.exe`, nil
	}
	return "", fmt.Errorf(L("QEMU not found. Install it with:  wsle --install-qemu\n"+
		"or:  wsle --install-qemu (official QEMU installer, SHA512 verified)",
		"QEMU non trovato. Installalo con:  wsle --install-qemu\n"+
			"oppure:  wsle --install-qemu (installer QEMU ufficiale, SHA512 verificata)"))
}

// ---------------------------------------------------------------- ISO

func cachedIso(c *Config) string {
	entries, _ := filepath.Glob(filepath.Join(c.IsoDir, "archlinux-*-x86_64.iso"))
	if len(entries) == 0 {
		return ""
	}
	sort.Strings(entries)
	return entries[len(entries)-1]
}

func isoLabel(isoPath string) string {
	m := regexp.MustCompile(`archlinux-(\d{4})\.(\d{2})\.\d{2}-x86_64\.iso`).FindStringSubmatch(filepath.Base(isoPath))
	if m != nil {
		return "ARCH_" + m[1] + m[2]
	}
	return "ARCH_202612"
}

func httpGet(url string) ([]byte, error) {
	resp, err := http.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf(L("HTTP %d for %s", "HTTP %d per %s"), resp.StatusCode, url)
	}
	return io.ReadAll(resp.Body)
}

// downloadResumable downloads with resume (Range) and progress on stderr.
func downloadResumable(url, dest string) error {
	var offset int64
	if fi, err := os.Stat(dest); err == nil {
		offset = fi.Size()
	}
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return err
	}
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	flags := os.O_CREATE | os.O_WRONLY
	if resp.StatusCode == http.StatusPartialContent {
		flags |= os.O_APPEND
	} else if resp.StatusCode == 200 {
		flags |= os.O_TRUNC
		offset = 0
	} else {
		return fmt.Errorf(L("HTTP %d downloading %s", "HTTP %d scaricando %s"), resp.StatusCode, url)
	}
	f, err := os.OpenFile(dest, flags, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	total := resp.ContentLength + offset
	done := offset
	buf := make([]byte, 256*1024)
	lastPrint := time.Now()
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				return werr
			}
			done += int64(n)
			if time.Since(lastPrint) > time.Second && total > 0 {
				fmt.Fprintf(os.Stderr, "\r  %s / %s (%.0f%%)   ", humanGB(done), humanGB(total), float64(done)*100/float64(total))
				lastPrint = time.Now()
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return fmt.Errorf(L("download interrupted (%v): run it again, it resumes where it stopped", "download interrotto (%v): rilancia, riprende da dove si è fermato"), rerr)
		}
	}
	fmt.Fprintln(os.Stderr)
	return nil
}

func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func ensureIso(c *Config, forceUpdate bool) (string, error) {
	if err := c.ensureDirs(); err != nil {
		return "", err
	}
	if cached := cachedIso(c); cached != "" && !forceUpdate {
		return cached, nil
	}
	fmt.Println(L("WSLe: checking the latest official Arch Linux ISO...", "WSLe: controllo ultima ISO ufficiale Arch Linux..."))
	sums, err := httpGet(mirrorBase + "/sha256sums.txt")
	if err != nil {
		return "", fmt.Errorf(L("cannot read the official sha256sums.txt: %w", "impossibile leggere sha256sums.txt ufficiale: %w"), err)
	}
	var hash, name string
	re := regexp.MustCompile(`^([0-9a-fA-F]{64})\s+(archlinux-\d{4}\.\d{2}\.\d{2}-x86_64\.iso)$`)
	sc := bufio.NewScanner(strings.NewReader(string(sums)))
	for sc.Scan() {
		if m := re.FindStringSubmatch(strings.TrimSpace(sc.Text())); m != nil {
			hash, name = strings.ToLower(m[1]), m[2]
		}
	}
	if name == "" {
		return "", fmt.Errorf(L("ISO name not found in the official sha256sums.txt", "nome ISO non trovato in sha256sums.txt ufficiale"))
	}
	dest := filepath.Join(c.IsoDir, name)
	if fileExists(dest) && !forceUpdate {
		if h, err := sha256File(dest); err == nil && h == hash {
			fmt.Printf(L("ISO already up to date: %s (SHA256 verified)\n", "ISO già aggiornata: %s (SHA256 verificata)\n"), name)
			return dest, nil
		}
		fmt.Println(L("Cached ISO has a different hash: downloading it again.", "ISO in cache con hash diverso: la riscarico."))
	}
	partial := dest + ".part"
	fmt.Printf(L("Downloading %s/%s (about 1.2 GB, resumes if interrupted)\n", "Download %s/%s (circa 1,2 GB, riprende se interrotto)\n"), mirrorBase, name)
	if err := downloadResumable(mirrorBase+"/"+name, partial); err != nil {
		return "", err
	}
	h, err := sha256File(partial)
	if err != nil {
		return "", err
	}
	if h != hash {
		return "", fmt.Errorf(L("SHA256 mismatch! Expected %s, got %s. File left in %s, not using it", "SHA256 non corrisponde! Attesa %s, ottenuta %s. File lasciato in %s, non lo uso"), hash, h, partial)
	}
	if err := os.Rename(partial, dest); err != nil {
		return "", err
	}
	fmt.Printf(L("ISO ready and verified: %s\n", "ISO pronta e verificata: %s\n"), name)
	return dest, nil
}

type bootFiles struct{ Kernel, Initrd string }

func ensureBootFiles(c *Config, isoPath string) (*bootFiles, error) {
	if err := c.ensureDirs(); err != nil {
		return nil, err
	}
	bf := &bootFiles{
		Kernel: filepath.Join(c.BootDir, "vmlinuz-linux"),
		Initrd: filepath.Join(c.BootDir, "initramfs-linux.img"),
	}
	stamp := filepath.Join(c.BootDir, "iso-source.txt")
	if fileExists(bf.Kernel) && fileExists(bf.Initrd) {
		if b, err := os.ReadFile(stamp); err == nil && strings.TrimSpace(string(b)) == filepath.Base(isoPath) {
			return bf, nil
		}
	}
	fmt.Println(L("WSLe: preparing kernel and initramfs from the ISO (built-in ISO9660 reader, no admin)...", "WSLe: preparo kernel e initramfs dall'ISO (lettore ISO9660 integrato, niente admin)..."))
	if err := extractIsoFile(isoPath, "arch/boot/x86_64/vmlinuz-linux", bf.Kernel); err != nil {
		return nil, err
	}
	if err := extractIsoFile(isoPath, "arch/boot/x86_64/initramfs-linux.img", bf.Initrd); err != nil {
		return nil, err
	}
	_ = os.WriteFile(stamp, []byte(filepath.Base(isoPath)+"\n"), 0o644)
	return bf, nil
}

func ensureDisk(c *Config, qemuPath string) error {
	if fileExists(c.DiskPath) {
		return nil
	}
	img := findQemuImg(qemuPath)
	if img == "" {
		return fmt.Errorf(L("qemu-img not found next to QEMU: reinstall QEMU (wsle --install-qemu)", "qemu-img non trovato accanto a QEMU: reinstalla QEMU (wsle --install-qemu)"))
	}
	if err := c.ensureDirs(); err != nil {
		return err
	}
	fmt.Printf(L("WSLe: creating persistent disk %s (qcow2, grows with use)...\n", "WSLe: creo disco persistente %s (qcow2, cresce con l'uso)...\n"), c.DiskSize)
	cmd := exec.Command(img, "create", "-f", "qcow2", c.DiskPath, c.DiskSize)
	hiddenChildAttrs(cmd)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf(L("qemu-img create failed: %w", "qemu-img create fallito: %w"), err)
	}
	return nil
}

// --------------------------------------------------------------- VM start

type vmMode string

const (
	modeLive      vmMode = "Live"
	modeInstall   vmMode = "Install"
	modeInstalled vmMode = "Installed"
)

// guiEnabled: WSLEG display applies to the installed system only
// (live/install stay headless serial, as before).
func (c *Config) guiEnabled(mode vmMode) bool { return c.Gui && mode == modeInstalled }

// guiDisplay: a real QEMU window on Windows (SDL GL presentation;
// with the official QEMU Windows build); dry-run shows the same GUI
// arguments on any host so they can be inspected/tested. A non-Windows
// real run keeps -display none (virtio-gpu still presented to the guest).
func (c *Config) guiDisplay() string {
	if runtime.GOOS == "windows" || c.DryRun {
		if c.GuiGL {
			// virgl guest OpenGL -> virglrenderer -> host GL (RTX).
			// Presentation via SDL GL, not GTK GL: on Windows the
			// GTK GL surface came up transparent (alpha never
			// composited by DWM, black only over the terminal),
			// verified on Antonio's PC 2026-12-29. SDL presents an
			// opaque GL window. Probe fallbacks below.
			switch c.GuiDisplay {
			case "gtk-readback":
				return "gtk,gl=off"
			case "software":
				return "gtk"
			default:
				return "sdl,gl=on"
			}
		}
		return "gtk"
	}
	return "none"
}

// qemuDisplayListed reports whether `qemu -display help` lists name
// (lines are bare display names, e.g. "sdl", "gtk", "none").
func qemuDisplayListed(helpOutput, name string) bool {
	for _, line := range strings.Split(helpOutput, "\n") {
		if strings.TrimSpace(line) == name {
			return true
		}
	}
	return false
}

// guiDevice is the virtio GPU presented to the guest. With GL on,
// virtio-vga-gl (VGA-compatible, works with SeaBIOS/GRUB on q35/WHPX
// and carries virgl); with gui_gl=off, plain virtio-gpu-pci software
// rendering. PSP mode pins the preferred mode to exactly 480x272.
func (c *Config) guiDevice() string {
	dev := "virtio-gpu-pci"
	if c.GuiGL && c.GuiDisplay != "software" {
		dev = "virtio-vga-gl"
	}
	if c.GuiPSP {
		dev += ",xres=480,yres=272"
	}
	return dev
}

// qemuDeviceListed reports whether `qemu -device help` output lists
// the named device. Lines look like:
//
//	name "virtio-vga-gl", bus PCI, desc "..."
func qemuDeviceListed(helpOutput, name string) bool {
	return strings.Contains(helpOutput, `name "`+name+`"`)
}

// probeGuiGL checks, before the VM starts, that this QEMU build
// actually has the virgl device. The official Windows QEMU build is
// not guaranteed to ship virglrenderer: without it, asking for
// virtio-vga-gl makes QEMU exit at startup instead of opening the
// GUI window. When the device is missing, fall back for this start
// only (config untouched) to virtio-gpu-pci + plain gtk, i.e.
// llvmpipe in the guest, and say so plainly. The fallback reaches
// the daemon through WSLE_GUI_GL=0, set from c.GuiGL below.
func probeGuiGL(c *Config) {
	if !c.Gui || !c.GuiGL || c.DryRun {
		return
	}
	qemuPath := findQemu()
	if qemuPath == "" {
		return // requireQemu reports the missing QEMU properly.
	}
	out, err := exec.Command(qemuPath, "-device", "help").CombinedOutput()
	if err == nil && qemuDeviceListed(string(out), "virtio-vga-gl") {
		// Virgl device present: prefer SDL GL presentation.
		dout, derr := exec.Command(qemuPath, "-display", "help").CombinedOutput()
		if derr == nil && qemuDisplayListed(string(dout), "sdl") {
			c.GuiDisplay = "sdl-gl"
			return
		}
		if derr == nil && qemuDisplayListed(string(dout), "gtk") {
			// No SDL: keep virgl rendering, present via GTK with
			// GL off (readback path), avoiding the transparent
			// GTK GL surface. Slower presentation, same guest GL.
			c.GuiDisplay = "gtk-readback"
			fmt.Println(L(
				"WSLEG WARNING: this QEMU build has no SDL display, so virgl presentation falls back to GTK readback (gtk,gl=off) for this start. Guest OpenGL stays on the host GPU; presentation may be slower.",
				"WSLEG AVVISO: questa build di QEMU non ha display SDL, quindi la presentazione virgl ripiega su GTK readback (gtk,gl=off) per questo avvio. OpenGL guest resta su GPU host; presentazione può essere più lenta."))
			return
		}
		c.GuiDisplay = "software"
		fmt.Println(L(
			"WSLEG WARNING: no SDL or GTK display in this QEMU build, falling back to software rendering (llvmpipe) for this start. Your gui_gl setting is unchanged.",
			"WSLEG AVVISO: nessun display SDL o GTK in questa build QEMU, ripiego su rendering software (llvmpipe) per questo avvio. La tua impostazione gui_gl resta invariata."))
		c.GuiGL = false
		return
	}
	c.GuiDisplay = "software"
	c.GuiGL = false
	fmt.Println(L(
		"WSLEG WARNING: this QEMU build has no virtio-vga-gl device (no virglrenderer), so host-GL/virgl cannot run: falling back to virtio-gpu-pci + software rendering (llvmpipe) for this start. Your gui_gl setting is unchanged.",
		"WSLEG AVVISO: questa build di QEMU non ha il device virtio-vga-gl (niente virglrenderer), quindi virgl su GPU host non può partire: per questo avvio ripiego su virtio-gpu-pci + rendering software (llvmpipe). La tua impostazione gui_gl resta invariata."))
}

func qemuArgs(c *Config, mode vmMode, isoPath string, bf *bootFiles, attempt vmAttempt, installScriptURL string) []string {
	vga := "none"
	display := "none"
	if mode == modeInstall || mode == modeInstalled {
		vga = "std" // display none: no window, but a VGA is present
	}
	if c.guiEnabled(mode) {
		// WSLEG: virtio-gpu replaces the std VGA; cage/wlroots in the
		// guest drives it via DRM/KMS (mesa/llvmpipe software rendering
		// unless virgl is available in the QEMU build).
		vga = "none"
		display = c.guiDisplay()
	}
	// Machine: q35 by default on Windows (modern PCIe topology, the
	// combination QEMU/WHPX is most tested with; BIOS GRUB boot and
	// the virtio disk /dev/vda are unchanged), pc elsewhere and as
	// the documented fallback (wsle --config machine=pc) if a host
	// misbehaves on q35. Explicit config/flag always wins.
	// SMP topology as one socket of N cores: better guest scheduling
	// than QEMU's default N sockets.
	args := []string{
		"-display", display, "-vga", vga, "-monitor", "none", "-parallel", "none",
		"-serial", "stdio",
		"-machine", c.machineType(),
		"-cpu", attempt.cpu,
		"-m", c.Memory,
		"-smp", fmt.Sprintf("%d,cores=%d,threads=1,sockets=1", c.cpus(), c.cpus()),
		"-accel", attempt.accelArg,
	}
	netdev := fmt.Sprintf("user,id=net0,hostfwd=tcp:127.0.0.1:%d-:22", c.SSHPort)
	for _, f := range c.Forwards {
		if h, g, err := parseForward(f); err == nil {
			netdev += fmt.Sprintf(",hostfwd=tcp:127.0.0.1:%d-:%d", h, g)
		}
	}
	// romfile= (empty): no iPXE ROM to load/probe, we never netboot.
	args = append(args,
		"-netdev", netdev,
		"-device", "virtio-net-pci,netdev=net0,romfile=",
		"-object", "rng-builtin,id=rng0",
		"-device", "virtio-rng-pci,rng=rng0",
	)
	if c.guiEnabled(mode) {
		// WSLEG devices: virtio-gpu (DRM/KMS for cage) + usb-tablet
		// (absolute pointer, no mouse grab mismatch in the window).
		args = append(args,
			"-device", c.guiDevice(),
			"-device", "qemu-xhci,id=wsleusb",
			"-device", "usb-tablet,bus=wsleusb.0",
			"-device", "usb-kbd,bus=wsleusb.0",
		)
	}
	if mode == modeInstall || mode == modeInstalled {
		// Explicit virtio-blk-pci on its own iothread (disk I/O off the
		// QEMU main loop that also serves serial/net), multiqueue,
		// discard/detect-zeroes=unmap so deleted guest blocks return
		// qcow2 clusters instead of growing the file forever.
		// cache=writeback kept; aio=threads is the Windows-safe AIO
		// (aio=native needs cache=none and is a Linux facility).
		// Same device type as if=virtio: guest still sees /dev/vda.
		numQueues := c.cpus()
		if numQueues > 4 {
			numQueues = 4
		}
		if numQueues < 1 {
			numQueues = 1
		}
		args = append(args,
			"-object", "iothread,id=wsleio",
			"-drive", "file="+c.DiskPath+",if=none,id=wsledisk,format=qcow2,cache=writeback,discard=unmap,detect-zeroes=unmap,aio=threads",
			"-device", fmt.Sprintf("virtio-blk-pci,drive=wsledisk,iothread=wsleio,num-queues=%d,romfile=", numQueues),
		)
	}
	if len(c.USBDevices) > 0 {
		if !c.guiEnabled(mode) {
			args = append(args, "-usb")
		}
		for _, u := range c.USBDevices {
			parts := strings.Split(u, ":")
			if len(parts) == 2 {
				args = append(args, "-device", "usb-host,vendorid=0x"+parts[0]+",productid=0x"+parts[1])
			}
		}
	}
	if c.BootIso != "" {
		// Boot from a custom ISO with the Arch disk attached (rescue/installer).
		args = append(args,
			"-drive", "file="+c.BootIso+",media=cdrom,readonly=on,if=ide,index=2",
			"-boot", "order=d", "-name", "WSLe")
		return args
	}
	if c.CustomKernel != "" {
		appendLine := c.CustomAppend
		if appendLine == "" {
			appendLine = "root=/dev/vda2 rw console=tty0 console=ttyS0,115200"
		}
		args = append(args, "-kernel", c.CustomKernel)
		if c.CustomInitrd != "" {
			args = append(args, "-initrd", c.CustomInitrd)
		}
		args = append(args, "-append", appendLine, "-name", "WSLe")
		return args
	}
	if mode == modeLive || mode == modeInstall {
		// Console order console=tty0 console=ttyS0,115200 is deliberate:
		// the LAST console= wins for /dev/console, so kernel/systemd
		// output and the login land on ttyS0 (this window). Do not swap.
		appendLine := "archisobasedir=arch archisolabel=" + isoLabel(isoPath) +
			" console=tty0 console=ttyS0,115200 earlyprintk=serial,ttyS0,115200 loglevel=3" +
			" systemd.mask=systemd-time-wait-sync.service systemd.default_device_timeout_sec=600" +
			" systemd.setenv=TERM=xterm-256color"
		if mode == modeInstall && installScriptURL != "" {
			appendLine += " script=" + installScriptURL
		}
		args = append(args,
			"-drive", "file="+isoPath+",media=cdrom,readonly=on,if=ide,index=2",
			"-kernel", bf.Kernel,
			"-initrd", bf.Initrd,
			"-append", appendLine,
			"-boot", "order=d",
		)
	} else if bf != nil {
		// Direct kernel boot: QEMU loads the guest kernel/initramfs
		// itself, skipping SeaBIOS and GRUB entirely. bf is only set
		// after SHA256/root-UUID verification (boot_kernel.go); nil
		// means BIOS/GRUB boot below.
		args = append(args,
			"-kernel", bf.Kernel,
			"-initrd", bf.Initrd,
			"-append", installedAppend(c),
		)
	} else {
		args = append(args, "-boot", "order=c")
	}
	args = append(args, "-name", "WSLe")
	return args
}

func formatCommand(path string, args []string) string {
	parts := []string{strconv.Quote(path)}
	for _, a := range args {
		if strings.ContainsAny(a, " \t\"") {
			parts = append(parts, strconv.Quote(a))
		} else {
			parts = append(parts, a)
		}
	}
	return strings.Join(parts, " ")
}

// vmAttempt is one QEMU launch configuration in the fallback chain.
type vmAttempt struct {
	accel    string // "whpx" or "tcg" (recorded in state)
	accelArg string // full -accel argument
	cpu      string // -cpu argument
}

// vmAttempts is the launch fallback chain. WHPX with -cpu host first:
// QEMU's WHPX supports host CPU passthrough, and it is much faster than
// -cpu max, whose extra features WHPX may trap/emulate (or reject,
// which used to drop straight to TCG). Then WHPX -cpu max, then WHPX
// with kernel-irqchip=off (the standard WHPX stability workaround;
// only as a fallback, since userspace IRQ handling is slower), and
// only then TCG. Every fallback is printed with its reason and
// recorded in state: TCG is never silent.
func vmAttempts(c *Config) []vmAttempt {
	cpuMax := "max"
	if c.Nested {
		// Nested virtualization: expose vmx/svm to the guest. With
		// -cpu host they come from the host CPU if WHPX allows it.
		cpuMax = "max,+vmx,+svm"
	}
	if c.ForceTCG || c.Accel == "tcg" || runtime.GOOS != "windows" {
		cpu := cpuMax
		if c.CpuModel == "host" && runtime.GOOS == "windows" {
			cpu = "host"
		}
		return []vmAttempt{{accel: "tcg", accelArg: "tcg", cpu: cpu}}
	}
	// WHPX: -cpu host first by default (passthrough; -cpu max features
	// get trapped/emulated or rejected). Explicit cpu=max starts at
	// max; explicit cpu=host still falls back to max with a printed
	// reason instead of dying. accel=whpx pins WHPX: no silent TCG,
	// the last WHPX attempt failing is an error, not emulation.
	attempts := []vmAttempt{}
	if c.CpuModel != "max" {
		attempts = append(attempts, vmAttempt{accel: "whpx", accelArg: "whpx", cpu: "host"})
	}
	attempts = append(attempts,
		vmAttempt{accel: "whpx", accelArg: "whpx", cpu: cpuMax},
		vmAttempt{accel: "whpx", accelArg: "whpx,kernel-irqchip=off", cpu: cpuMax})
	if c.Accel != "whpx" {
		attempts = append(attempts, vmAttempt{accel: "tcg", accelArg: "tcg", cpu: cpuMax})
	}
	return attempts
}

// recordAccel persists which accelerator this boot used (and why it
// fell back) in state, preserving every other field, so --status and
// --doctor never confuse "WHPX available" with "WHPX actually used".
// Best effort: it never blocks a boot. Before install there is no
// state file yet; the in-memory copy is saved by the install flow.
func recordAccel(c *Config, accel, note string) {
	c.LastAccel, c.LastAccelNote = accel, note
	st, err := c.readState()
	if err != nil || st == nil {
		return
	}
	st.LastAccel, st.LastAccelNote = accel, note
	_ = c.saveState(st)
}

// fallbackReason extracts the tail of qemu.log as the human reason for
// a failed launch attempt.
func fallbackReason(logText []byte, exitCode int) string {
	var lines []string
	for _, l := range strings.Split(string(logText), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) == 0 {
		return fmt.Sprintf(L("QEMU exited with code %d and an empty log", "QEMU è uscito con codice %d e log vuoto"), exitCode)
	}
	if len(lines) > 2 {
		lines = lines[len(lines)-2:]
	}
	reason := strings.Join(lines, " | ")
	if r := []rune(reason); len(r) > 300 {
		reason = string(r[:300]) + "..."
	}
	return reason
}

// vmRunning returns the QEMU PID if the VM appears to be on.
func vmRunning(c *Config) int {
	pid := readPidFile(c.PidPath)
	if pid > 0 && processAlive(pid) {
		return pid
	}
	return 0
}

// startShared starts the shared-folder 9P server (loopback).
func startShared(c *Config) (net.Listener, error) {
	// A previously saved configuration must not be able to expose a
	// drive root or system folder either: refuse before serving.
	if err := validateSharedDir(c.SharedDir); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(c.SharedDir, 0o755); err != nil {
		return nil, fmt.Errorf(L("cannot create shared folder %s: %w", "cartella shared %s non creabile: %w"), c.SharedDir, err)
	}
	ln, err := startSharedServer(fmt.Sprintf("127.0.0.1:%d", c.SharePort), c.SharedDir)
	if err != nil {
		return nil, fmt.Errorf(L("shared 9P server on 127.0.0.1:%d cannot start (%v): port in use? Change it with --shared-port", "server shared 9P su 127.0.0.1:%d non avviabile (%v): porta occupata? Cambiala con --shared-port"), c.SharePort, err)
	}
	return ln, nil
}

// runVMForeground starts QEMU with serial on this console (like WSL:
// the Arch shell lives in the current terminal). Handles WHPX fallback.
func runVMForeground(c *Config, qemuPath string, mode vmMode, isoPath string, bf *bootFiles, installScriptURL string) (int, error) {
	if pid := vmRunning(c); pid > 0 {
		return 1, fmt.Errorf(L("Arch is already running (PID %d): use wsle -- cmd, wsle --shutdown, or open a session with wsle (SSH)", "Arch è già in esecuzione (PID %d): usa wsle -- cmd, wsle --shutdown, oppure apri una sessione con wsle (SSH)"), pid)
	}
	sharedLn, err := startShared(c)
	if err != nil {
		return 1, err
	}
	defer sharedLn.Close()
	if mode == modeInstalled && bf == nil && c.CustomKernel == "" && c.BootIso == "" {
		bf = prepareInstalledBoot(c)
	}

	restoreCP := consoleUTF8()
	defer restoreCP()
	restoreTitle := setConsoleTitle("WSLe - Arch")
	defer restoreTitle()

	attempts := vmAttempts(c)
	fallbackNote := ""
	for i, attempt := range attempts {
		args := qemuArgs(c, mode, isoPath, bf, attempt, installScriptURL)
		if c.DryRun {
			fmt.Printf(L("WSLe dry-run (%s, accel %s, cpu %s): QEMU command that would run:\n", "WSLe dry-run (%s, accel %s, cpu %s): comando QEMU che verrebbe eseguito:\n"), mode, attempt.accelArg, attempt.cpu)
			fmt.Println(formatCommand(qemuPath, args))
			fmt.Printf(L("QEMU stderr -> %s (never on screen); shared 9P 127.0.0.1:%d -> %s (in Arch: ~/shared)\n", "stderr QEMU -> %s (mai a schermo); shared 9P 127.0.0.1:%d -> %s (in Arch: ~/shared)\n"),
				c.QemuLog, c.SharePort, c.SharedDir)
			return 0, nil
		}
		if err := c.ensureDirs(); err != nil {
			return 1, err
		}
		// Silent like wsl.exe: no startup banner, the shell just
		// appears in this window.
		// Same window, like wsl.exe: never clear the screen or
		// scrollback; the Windows prompt above stays visible.

		logFile, _ := os.Create(c.QemuLog)
		cmd := exec.Command(qemuPath, args...)
		if c.guiEnabled(mode) {
			guiChildAttrs(cmd) // WSLEG: the display window must show
		} else {
			hiddenChildAttrs(cmd)
		}
		// Console proxy: paste pacing/bracketed-paste handling on
		// input, untouched output (OSC 52 copy reaches the terminal).
		guestIn, errIn := cmd.StdinPipe()
		guestOut, errOut := cmd.StdoutPipe()
		if errIn != nil || errOut != nil {
			if logFile != nil {
				logFile.Close()
			}
			return 1, fmt.Errorf(L("QEMU console pipe failed: %v %v", "pipe console QEMU fallita: %v %v"), errIn, errOut)
		}
		cmd.Stderr = logFile
		restoreRaw := rawConsoleInput()
		started := time.Now()
		err := cmd.Start()
		if err != nil {
			restoreRaw()
			if logFile != nil {
				logFile.Close()
			}
			return 1, fmt.Errorf(L("QEMU start failed: %w", "avvio QEMU fallito: %w"), err)
		}
		proxyOpts := defaultProxyOptions(pasteDelay)
		proxyOpts.log = clipboardProxyLogger(c)
		go proxyConsoleInputOpts(guestIn, os.Stdin, proxyOpts)
		go proxyConsoleOutput(os.Stdout, guestOut)
		writePidFile(c.PidPath, cmd.Process.Pid)
		recordAccel(c, attempt.accel, fallbackNote)
		waitErr := cmd.Wait()
		restoreRaw()
		if logFile != nil {
			logFile.Close()
		}
		os.Remove(c.PidPath)
		elapsed := time.Since(started)
		exitCode := 0
		if waitErr != nil {
			if ee, ok := waitErr.(*exec.ExitError); ok {
				exitCode = ee.ExitCode()
			} else {
				exitCode = 1
			}
		}
		if exitCode == 0 {
			return 0, nil
		}
		logText, _ := os.ReadFile(c.QemuLog)
		reason := fallbackReason(logText, exitCode)
		// An early nonzero exit is a launch/accelerator failure (a
		// guest that boots and powers off exits 0): try the next
		// attempt, but NEVER silently - say what failed, why, and
		// what runs instead, and record it in state.
		if i+1 < len(attempts) && elapsed < 15*time.Second {
			next := attempts[i+1]
			slow := ""
			if next.accel == "tcg" {
				slow = L(" - software emulation, MUCH slower", " - emulazione software, MOLTO più lenta")
			}
			fmt.Printf(L("WSLe: WARNING: %s (cpu %s) failed to start: %s\nWSLe: retrying with %s (cpu %s)%s. Recorded in state (lastAccel).\n",
				"WSLe: AVVISO: %s (cpu %s) non è partito: %s\nWSLe: riprovo con %s (cpu %s)%s. Registrato nello stato (lastAccel).\n"),
				attempt.accelArg, attempt.cpu, reason, next.accelArg, next.cpu, slow)
			if next.accel == "tcg" {
				fmt.Println(L("For WHPX, enable \"Windows Hypervisor Platform\" in Windows features.", "Per WHPX abilita \"Windows Hypervisor Platform\" nelle funzionalità Windows."))
			}
			fallbackNote = fmt.Sprintf(L("%s (cpu %s) failed: %s; fell back to %s (cpu %s)",
				"%s (cpu %s) fallito: %s; fallback a %s (cpu %s)"),
				attempt.accelArg, attempt.cpu, reason, next.accelArg, next.cpu)
			continue
		}
		recordAccel(c, attempt.accel, strings.TrimSpace(fallbackNote+" "+
			fmt.Sprintf(L("boot failed: %s", "avvio fallito: %s"), reason)))
		fmt.Printf(L("WSLe: Arch stopped with an error (code %d).\n", "WSLe: Arch si è fermato con errore (codice %d).\n"), exitCode)
		lines := strings.Split(strings.TrimSpace(string(logText)), "\n")
		if len(lines) > 12 {
			lines = lines[len(lines)-12:]
		}
		for _, l := range lines {
			if strings.TrimSpace(l) != "" {
				fmt.Println("  " + l)
			}
		}
		fmt.Printf(L("Full log: %s\n", "Log completo: %s\n"), c.QemuLog)
		return exitCode, nil
	}
	return 1, nil
}

// runDaemon is the background `wsle __daemon` process: it holds QEMU
// (serial to log) + the shared server while the VM is on, like the WSL
// service. Writes qemu.pid/wsle.pid and cleans up on exit.
func runDaemon(c *Config) int {
	qemuPath, err := requireQemu(c)
	if err != nil {
		fmt.Fprintln(os.Stderr, "WSLe daemon:", err)
		return 1
	}
	if !c.installed() {
		fmt.Fprintln(os.Stderr, L("WSLe daemon: Arch not installed (wsle --install)", "WSLe daemon: Arch non installato (wsle --install)"))
		return 1
	}
	sharedLn, err := startShared(c)
	if err != nil {
		fmt.Fprintln(os.Stderr, "WSLe daemon:", err)
		return 1
	}
	defer sharedLn.Close()
	if err := c.ensureDirs(); err != nil {
		return 1
	}
	writePidFile(c.DaemonPid, os.Getpid())
	defer os.Remove(c.DaemonPid)

	bf := prepareInstalledBoot(c)
	attempts := vmAttempts(c)
	fallbackNote := ""
	for i, attempt := range attempts {
		args := qemuArgs(c, modeInstalled, "", bf, attempt, "")
		serial, _ := os.Create(c.SerialLog)
		logFile, _ := os.Create(c.QemuLog)
		cmd := exec.Command(qemuPath, args...)
		if c.guiEnabled(modeInstalled) {
			guiChildAttrs(cmd) // WSLEG: the display window must show
		} else {
			hiddenChildAttrs(cmd)
		}
		cmd.Stdin = nil
		cmd.Stdout = serial
		cmd.Stderr = logFile
		started := time.Now()
		if err := cmd.Start(); err != nil {
			fmt.Fprintln(os.Stderr, L("WSLe daemon: QEMU start failed:", "WSLe daemon: avvio QEMU fallito:"), err)
			return 1
		}
		writePidFile(c.PidPath, cmd.Process.Pid)
		recordAccel(c, attempt.accel, fallbackNote)
		waitErr := cmd.Wait()
		os.Remove(c.PidPath)
		if serial != nil {
			serial.Close()
		}
		if logFile != nil {
			logFile.Close()
		}
		if waitErr == nil {
			return 0
		}
		logText, _ := os.ReadFile(c.QemuLog)
		exitCode := 1
		if ee, ok := waitErr.(*exec.ExitError); ok {
			exitCode = ee.ExitCode()
		}
		reason := fallbackReason(logText, exitCode)
		// Same rule as the foreground path: fallback is never silent
		// (daemon.log + state lastAccel), TCG least of all.
		if i+1 < len(attempts) && time.Since(started) < 15*time.Second {
			next := attempts[i+1]
			slow := ""
			if next.accel == "tcg" {
				slow = L(" - software emulation, MUCH slower", " - emulazione software, MOLTO più lenta")
			}
			fmt.Fprintf(os.Stderr, L("WSLe daemon: WARNING: %s (cpu %s) failed to start: %s\nWSLe daemon: retrying with %s (cpu %s)%s. Recorded in state (lastAccel).\n",
				"WSLe daemon: AVVISO: %s (cpu %s) non è partito: %s\nWSLe daemon: riprovo con %s (cpu %s)%s. Registrato nello stato (lastAccel).\n"),
				attempt.accelArg, attempt.cpu, reason, next.accelArg, next.cpu, slow)
			fallbackNote = fmt.Sprintf(L("%s (cpu %s) failed: %s; fell back to %s (cpu %s)",
				"%s (cpu %s) fallito: %s; fallback a %s (cpu %s)"),
				attempt.accelArg, attempt.cpu, reason, next.accelArg, next.cpu)
			continue
		}
		recordAccel(c, attempt.accel, strings.TrimSpace(fallbackNote+" "+
			fmt.Sprintf(L("boot failed: %s", "avvio fallito: %s"), reason)))
		return 1
	}
	return 1
}

// startDaemonDetached launches `wsle __daemon` detached from the console.
func startDaemonDetached(c *Config) error {
	probeGuiGL(c)
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := c.ensureDirs(); err != nil {
		return err
	}
	logFile, err := os.OpenFile(filepath.Join(c.LogDir, "daemon.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer logFile.Close()
	cmd := exec.Command(exe, "__daemon")
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.Env = append(os.Environ(),
		"WSLE_DATA_DIR="+c.DataDir,
		"WSLE_MEMORY="+c.Memory,
		"WSLE_CPUS="+strconv.Itoa(c.cpus()),
		"WSLE_SSH_PORT="+strconv.Itoa(c.SSHPort),
		"WSLE_SHARE_PORT="+strconv.Itoa(c.SharePort),
		"WSLE_SHARED_DIR="+c.SharedDir,
		"WSLE_USER="+c.User,
	)
	if c.ForceTCG {
		cmd.Env = append(cmd.Env, "WSLE_TCG=1")
	}
	if len(c.Forwards) > 0 {
		cmd.Env = append(cmd.Env, "WSLE_FORWARDS="+strings.Join(c.Forwards, ","))
	}
	if len(c.USBDevices) > 0 {
		cmd.Env = append(cmd.Env, "WSLE_USB="+strings.Join(c.USBDevices, ","))
	}
	if c.Nested {
		cmd.Env = append(cmd.Env, "WSLE_NESTED=1")
	}
	if c.Gui {
		cmd.Env = append(cmd.Env, "WSLE_GUI=1")
	}
	if !c.GuiGL {
		cmd.Env = append(cmd.Env, "WSLE_GUI_GL=0")
	}
	if c.GuiPSP {
		cmd.Env = append(cmd.Env, "WSLE_GUI_PSP=1")
	}
	// Daemon log lines follow the interface language of this session.
	cmd.Env = append(cmd.Env, "WSLE_DISTRO="+c.Distro, "WSLE_LANG="+currentLang, "WSLE_BOOT="+c.bootModeEffective())
	detachAttrs(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	// Wait until the daemon reports QEMU started.
	for i := 0; i < 100; i++ {
		if vmRunning(c) > 0 {
			return nil
		}
		if !processAlive(cmd.Process.Pid) {
			return fmt.Errorf(L("WSLe daemon exited immediately: see %s", "daemon WSLe terminato subito: vedi %s"), filepath.Join(c.LogDir, "daemon.log"))
		}
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf(L("timeout starting the background VM: see %s", "timeout avvio VM in background: vedi %s"), c.QemuLog)
}

// applyDaemonEnv: the daemon receives its configuration via the
// environment from the process that launched it (CLI flags included).
func applyDaemonEnv(c *Config) {
	if v := os.Getenv("WSLE_MEMORY"); v != "" {
		c.Memory = v
	}
	if v := os.Getenv("WSLE_CPUS"); v != "" {
		c.Cpus, _ = strconv.Atoi(v)
	}
	if v := os.Getenv("WSLE_SSH_PORT"); v != "" {
		c.SSHPort, _ = strconv.Atoi(v)
	}
	if v := os.Getenv("WSLE_SHARE_PORT"); v != "" {
		c.SharePort, _ = strconv.Atoi(v)
	}
	if v := os.Getenv("WSLE_SHARED_DIR"); v != "" {
		c.SharedDir = v
	}
	if v := os.Getenv("WSLE_USER"); v != "" {
		c.User = v
	}
	if os.Getenv("WSLE_TCG") == "1" {
		c.ForceTCG = true
	}
	if v := os.Getenv("WSLE_FORWARDS"); v != "" {
		c.Forwards = strings.Split(v, ",")
	}
	if v := os.Getenv("WSLE_USB"); v != "" {
		c.USBDevices = strings.Split(v, ",")
	}
	if os.Getenv("WSLE_NESTED") == "1" {
		c.Nested = true
	}
	if os.Getenv("WSLE_GUI") == "1" {
		c.Gui = true
	}
	if os.Getenv("WSLE_GUI_GL") == "0" {
		c.GuiGL = false
	}
	if os.Getenv("WSLE_GUI_PSP") == "1" {
		c.GuiPSP = true
	}
	if v := os.Getenv("WSLE_BOOT"); v == "kernel" || v == "bios" {
		c.BootMode = v
	}
	if v := os.Getenv("WSLE_DISTRO"); v != "" && v != distroName {
		applyDistro(c, v)
		// Re-apply environment overrides after applyDistro.
		if p := os.Getenv("WSLE_SSH_PORT"); p != "" {
			c.SSHPort, _ = strconv.Atoi(p)
		}
		if p := os.Getenv("WSLE_SHARE_PORT"); p != "" {
			c.SharePort, _ = strconv.Atoi(p)
		}
		if p := os.Getenv("WSLE_SHARED_DIR"); p != "" {
			c.SharedDir = p
		}
	}
}
