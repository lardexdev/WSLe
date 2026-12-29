package main

// Paths and state. WSLe uses THE SAME paths as ArchShell 1.3
// (%LOCALAPPDATA%\ArchShell: archshell.qcow2, state.json, iso\, boot\,
// logs\, qemu.pid): an Arch already installed by ArchShell is adopted
// in place, without moving or deleting anything. The original
// ArchShell state is kept in state.json.archshell.bak at the first
// migration.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	wsleVersion  = "1.5.0"
	distroName   = "Arch"
	defaultUser  = "antonio"
	defaultSSH   = 2222
	defaultShare = 5640 // loopback 9P port for the shared folder
)

type Config struct {
	DataDir      string
	IsoDir       string
	BootDir      string
	LogDir       string
	DiskPath     string
	StatePath    string
	PidPath      string // QEMU PID
	DaemonPid    string // wsle __daemon process PID (if the VM runs in the background)
	QemuLog      string
	InstallLog   string
	SerialLog    string
	KeyPath      string // wsle private SSH key (provisioned)
	KnownHosts   string
	DataLegacy   bool   // true when the legacy data location was adopted
	OtherDataDir string // other location holding a disk, if any (not in use)

	// Runtime options (CLI flags > state > defaults)
	Memory        string
	Cpus          int
	DiskSize      string
	SSHPort       int
	SharePort     int
	User          string
	SharedDir     string
	ForceTCG      bool
	DryRun        bool
	Distro        string
	Forwards      []string // persistent "host:guest" forwards
	USBDevices    []string // hex "vid:pid" pairs
	Nested        bool     // expose vmx/svm to the guest (nested virt)
	Autologin     bool     // console autologin as User (default true, WSL-style)
	LastAccel     string   // accelerator used by the last boot (from state)
	LastAccelNote string   // fallback reason for the last boot (from state)
	CpuModel      string   // host|max|"" (auto: host with WHPX, max with TCG)
	Machine       string   // q35|pc|"" (auto: q35 on Windows, pc elsewhere)
	Accel         string   // auto|whpx|tcg
	QuietBoot     bool     // quieter guest boot (GRUB quiet loglevel)
	BootMode      string   // kernel|bios|"" (default kernel: direct boot, BIOS fallback)
	Gui           bool     // WSLEG Wayland GUI: QEMU display window (wsle --gui / --config gui=on)
	GuiGL         bool     // virgl host-GL acceleration, default ON (wsle --config gui_gl=off)
	GuiPSP        bool     // PSP mode: exactly 480x272@60 (wsle --gui --psp)
	GuiDisplay    string   // runtime probe result: ""|sdl-gl|gtk-readback|software
	BootIso       string
	CustomKernel  string
	CustomInitrd  string
	CustomAppend  string

	installedKernelMeta *kernelMeta // verified meta for direct boot (runtime)
}

type State struct {
	Installed bool   `json:"installed"`
	User      string `json:"user,omitempty"`
	SSHPort   int    `json:"sshPort,omitempty"`
	// WSLe fields (absent in ArchShell 1.3 states)
	WSLeVersion   string   `json:"wsleVersion,omitempty"`
	SharedDir     string   `json:"sharedDir,omitempty"`
	Memory        string   `json:"memory,omitempty"`
	Cpus          int      `json:"cpus,omitempty"`
	DiskSize      string   `json:"diskSize,omitempty"`
	SharePort     int      `json:"sharePort,omitempty"`
	Hostname      string   `json:"hostname,omitempty"`
	FixApplied    bool     `json:"fixApplied,omitempty"`
	Forwards      []string `json:"forwards,omitempty"`
	USBDevices    []string `json:"usbDevices,omitempty"`
	Lang          string   `json:"lang,omitempty"`          // interface language: en|it (wsle --lang)
	GuestLocale   string   `json:"guestLocale,omitempty"`   // last locale applied inside Arch
	GuestTimezone string   `json:"guestTimezone,omitempty"` // last timezone applied inside Arch
	Autologin     *bool    `json:"autologin,omitempty"`     // nil = default ON (wsle --autologin/--no-autologin)
	Adopted       bool     `json:"adopted,omitempty"`       // state repaired by disk-size adoption (see adoptDiskIfNeeded)
	// LastAccel/LastAccelNote record the accelerator the last boot
	// actually used ("whpx"/"tcg") and, on fallback, why. Written by
	// the QEMU launch path; read by --status/--doctor so "WHPX
	// available" is never confused with "WHPX actually used".
	LastAccel     string `json:"lastAccel,omitempty"`
	LastAccelNote string `json:"lastAccelNote,omitempty"`
	CpuModel      string `json:"cpuModel,omitempty"` // host|max (wsle --config cpu=...)
	Machine       string `json:"machine,omitempty"`  // q35|pc
	Accel         string `json:"accel,omitempty"`    // auto|whpx|tcg
	QuietBoot     *bool  `json:"quietBoot,omitempty"`
	BootMode      string `json:"bootMode,omitempty"` // kernel|bios (wsle --config boot=...)
	Gui           *bool  `json:"gui,omitempty"`      // WSLEG GUI display (wsle --config gui=on|off)
	GuiGL         *bool  `json:"guiGl,omitempty"`    // virgl host GL, nil = ON (wsle --config gui_gl=on|off)
}

// Two data locations are checked on every start: the current WSLe
// location (WSLe/wsle.qcow2) and the legacy location from before
// WSLe existed. Whichever holds a real installation wins, so an
// existing Arch is adopted in place wherever it lives; nothing is
// moved or deleted. With no installation anywhere, the WSLe
// location is used for new installs.
func legacyDirName() string  { return "ArchShell" }
func legacyDiskName() string { return "archshell.qcow2" }

type dataLocation struct {
	Dir      string
	DiskName string
	Legacy   bool
}

func dataBaseDir() string {
	if runtime.GOOS == "windows" {
		if v := os.Getenv("LOCALAPPDATA"); v != "" {
			return v
		}
	}
	if v := os.Getenv("XDG_DATA_HOME"); v != "" {
		return v
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "share")
}

func dataLocations() []dataLocation {
	if v := os.Getenv("WSLE_DATA_DIR"); v != "" {
		// Explicit override (also how the daemon inherits the chosen
		// location): both disk names are checked inside it.
		return []dataLocation{
			{Dir: v, DiskName: "wsle.qcow2"},
			{Dir: v, DiskName: legacyDiskName(), Legacy: true},
		}
	}
	base := dataBaseDir()
	return []dataLocation{
		{Dir: filepath.Join(base, "WSLe"), DiskName: "wsle.qcow2"},
		{Dir: filepath.Join(base, legacyDirName()), DiskName: legacyDiskName(), Legacy: true},
	}
}

// locationScore rates how much a location looks like a real
// installation: a disk big enough to hold Arch and a state.json
// saying installed=true each count. No disk scores zero.
func locationScore(loc dataLocation) int {
	fi, err := os.Stat(filepath.Join(loc.Dir, loc.DiskName))
	if err != nil || fi.Size() == 0 {
		return 0
	}
	score := 1
	if fi.Size() >= diskInstalledMinBytes {
		score += 2
	}
	var st State
	if readJSONFile(filepath.Join(loc.Dir, "state.json"), &st) == nil && st.Installed {
		score += 2
	}
	return score
}

// chooseDataLocation picks the location holding the real
// installation. The WSLe location wins ties (it is listed first);
// the legacy location is adopted when it alone holds the disk, or
// holds the more complete installation. It also reports the other
// location when that one holds a disk too, for --status.
func chooseDataLocation(locs []dataLocation) (chosen dataLocation, otherDiskDir string) {
	chosen = locs[0]
	best := locationScore(chosen)
	for _, loc := range locs[1:] {
		if score := locationScore(loc); score > best {
			chosen, best = loc, score
		}
	}
	for _, loc := range locs {
		if loc.Dir == chosen.Dir && loc.DiskName == chosen.DiskName {
			continue
		}
		if fi, err := os.Stat(filepath.Join(loc.Dir, loc.DiskName)); err == nil && fi.Size() > 0 {
			otherDiskDir = filepath.Join(loc.Dir, loc.DiskName)
		}
	}
	return chosen, otherDiskDir
}

func dataDir() string {
	loc, _ := chooseDataLocation(dataLocations())
	return loc.Dir
}

// dataLocationLabel names the location in use for --status/--doctor.
func (c *Config) dataLocationLabel() string {
	if c.DataLegacy {
		return L("legacy ArchShell location, adopted in place", "posizione legacy ArchShell, adottata sul posto")
	}
	return L("WSLe location", "posizione WSLe")
}

func defaultSharedDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "WSLe", "shared")
}

func loadConfig() *Config {
	loc, otherDisk := chooseDataLocation(dataLocations())
	d := loc.Dir
	c := &Config{
		DataDir:      d,
		IsoDir:       filepath.Join(d, "iso"),
		BootDir:      filepath.Join(d, "boot"),
		LogDir:       filepath.Join(d, "logs"),
		DiskPath:     filepath.Join(d, loc.DiskName),
		DataLegacy:   loc.Legacy,
		OtherDataDir: otherDisk,
		StatePath:    filepath.Join(d, "state.json"),
		PidPath:      filepath.Join(d, "qemu.pid"),
		DaemonPid:    filepath.Join(d, "wsle.pid"),
		QemuLog:      filepath.Join(d, "logs", "qemu.log"),
		InstallLog:   filepath.Join(d, "logs", "install.log"),
		SerialLog:    filepath.Join(d, "logs", "serial.log"),
		KeyPath:      filepath.Join(d, "keys", "id_ed25519"),
		KnownHosts:   filepath.Join(d, "known_hosts"),
		Memory:       "4G",
		DiskSize:     "32G",
		SSHPort:      defaultSSH,
		SharePort:    defaultShare,
		User:         defaultUser,
		SharedDir:    defaultSharedDir(),
		Autologin:    true,
		GuiGL:        true,
		Accel:        "auto",
		QuietBoot:    true,
	}
	if st, err := c.readState(); err == nil && st != nil {
		if st.User != "" {
			c.User = st.User
		}
		if st.SSHPort > 0 {
			c.SSHPort = st.SSHPort
		}
		if st.SharedDir != "" {
			c.SharedDir = st.SharedDir
		}
		if st.Memory != "" {
			c.Memory = st.Memory
		}
		if st.Cpus > 0 {
			c.Cpus = st.Cpus
		}
		if st.DiskSize != "" {
			c.DiskSize = st.DiskSize
		}
		if st.SharePort > 0 {
			c.SharePort = st.SharePort
		}
		c.Forwards = st.Forwards
		c.USBDevices = st.USBDevices
		if st.Autologin != nil {
			c.Autologin = *st.Autologin
		}
		c.CpuModel = st.CpuModel
		c.Machine = st.Machine
		if st.Accel != "" {
			c.Accel = st.Accel
		}
		if st.QuietBoot != nil {
			c.QuietBoot = *st.QuietBoot
		}
		c.BootMode = st.BootMode
		if st.Gui != nil {
			c.Gui = *st.Gui
		}
		if st.GuiGL != nil {
			c.GuiGL = *st.GuiGL
		}
		c.LastAccel = st.LastAccel
		c.LastAccelNote = st.LastAccelNote
	}
	return c
}

func (c *Config) ensureDirs() error {
	for _, d := range []string{c.DataDir, c.IsoDir, c.BootDir, c.LogDir, filepath.Dir(c.KeyPath)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	return nil
}

// readJSONFile reads and unmarshals a JSON file, tolerating a UTF-8
// BOM and leading whitespace. PowerShell's Set-Content -Encoding UTF8
// writes a BOM, and Go's json.Unmarshal rejects it: that once made a
// perfectly good state.json (installed=true) unreadable, so WSLe
// thought Arch was not installed. Shared by state.json and the other
// JSON files (distros.json, snapshots.json).
func readJSONFile(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	b = bytes.TrimPrefix(b, []byte{0xEF, 0xBB, 0xBF})
	b = bytes.TrimSpace(b)
	return json.Unmarshal(b, v)
}

// stateHasBOM reports whether state.json starts with a UTF-8 BOM, so
// migrate can repair it (saveState never writes one).
func (c *Config) stateHasBOM() bool {
	b, err := os.ReadFile(c.StatePath)
	return err == nil && bytes.HasPrefix(b, []byte{0xEF, 0xBB, 0xBF})
}

func (c *Config) readState() (*State, error) {
	var st State
	if err := readJSONFile(c.StatePath, &st); err != nil {
		return nil, err
	}
	return &st, nil
}

func (c *Config) saveState(st *State) error {
	if err := c.ensureDirs(); err != nil {
		return err
	}
	st.WSLeVersion = wsleVersion
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := c.StatePath + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, c.StatePath)
}

// diskInstalledMinBytes is the adoption heuristic threshold: a fresh
// empty qcow2 is ~200 KB, an installed Arch is well over 1 GB. A disk
// whose real (allocated) size reaches 256 MiB therefore contains a
// real system even if state.json is missing, corrupt, or says
// installed=false. Declared heuristic, surfaced in --status/--doctor
// as the detection source; it never deletes or overwrites the disk.
const diskInstalledMinBytes = 256 << 20 // 256 MiB

func diskRealSize(c *Config) int64 {
	fi, err := os.Stat(c.DiskPath)
	if err != nil {
		return 0
	}
	return fi.Size()
}

// diskLooksInstalled reports whether the qcow2 disk is big enough to
// contain an installed Arch (see diskInstalledMinBytes).
func diskLooksInstalled(c *Config) bool {
	return diskRealSize(c) >= diskInstalledMinBytes
}

// installDetection explains how installation was detected, for
// --status/--doctor. source is "state" (state.json installed=true and
// disk present), "adopted-by-size" (disk-size heuristic), or "none".
func installDetection(c *Config) (source string, statePresent, stateInstalled bool, diskSize int64) {
	diskSize = diskRealSize(c)
	statePresent = fileExists(c.StatePath)
	if st, err := c.readState(); err == nil && st != nil {
		stateInstalled = st.Installed
		if st.Installed && diskSize > 0 {
			if st.Adopted {
				return "adopted-by-size", statePresent, stateInstalled, diskSize
			}
			return "state", statePresent, stateInstalled, diskSize
		}
	}
	if diskSize >= diskInstalledMinBytes {
		return "adopted-by-size", statePresent, stateInstalled, diskSize
	}
	return "none", statePresent, stateInstalled, diskSize
}

func (c *Config) installed() bool {
	if diskLooksInstalled(c) {
		return true
	}
	st, err := c.readState()
	if err != nil || st == nil || !st.Installed {
		return false
	}
	_, err = os.Stat(c.DiskPath)
	return err == nil
}

// backupStateFile copies state.json aside without ever overwriting an
// existing backup, and returns the backup path ("" if none was made).
func (c *Config) backupStateFile() string {
	b, err := os.ReadFile(c.StatePath)
	if err != nil {
		return ""
	}
	candidates := []string{
		c.StatePath + ".pre-adoption.bak",
		c.StatePath + ".pre-adoption-" + time.Now().Format("20060102-150405") + ".bak",
	}
	for i := 2; ; i++ {
		for _, p := range candidates {
			f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
			if err != nil {
				continue
			}
			_, werr := f.Write(b)
			cerr := f.Close()
			if werr == nil && cerr == nil {
				return p
			}
			return ""
		}
		candidates = []string{fmt.Sprintf("%s.pre-adoption-%s-%d.bak",
			c.StatePath, time.Now().Format("20060102-150405"), i)}
	}
}

// adoptDiskIfNeeded is the safety net behind the BOM fix: the disk
// clearly contains Arch but state.json is missing/corrupt or says
// installed=false. It backs the old state up (never overwriting a
// backup), repairs it preserving every field that could be read
// (user, ports, shared folder, language, autologin), and reports the
// adoption. A valid state with installed=true is never touched here.
// Returns true when an adoption happened (the guest fix is then due).
func adoptDiskIfNeeded(c *Config) bool {
	if !diskLooksInstalled(c) {
		return false
	}
	st, err := c.readState()
	if err == nil && st != nil && st.Installed {
		return false // state is authoritative; do not clobber it
	}
	if vmRunning(c) > 0 {
		return false // install/boot in progress; size detection still applies
	}
	backup := ""
	if fileExists(c.StatePath) {
		backup = c.backupStateFile()
	}
	if err != nil || st == nil {
		st = &State{}
	}
	st.Installed = true
	st.Adopted = true
	st.FixApplied = false // shared/SSH/autologin setup may be missing
	if st.User == "" {
		st.User = c.User
	}
	if st.SSHPort == 0 {
		st.SSHPort = c.SSHPort
	}
	if st.SharedDir == "" {
		st.SharedDir = c.SharedDir
	}
	if st.SharePort == 0 {
		st.SharePort = c.SharePort
	}
	if st.Hostname == "" {
		st.Hostname = "archshell" // hostname of ArchShell installations
	}
	if err := c.saveState(st); err != nil {
		fmt.Println(L(
			"WSLe: the Arch disk looks installed ("+humanGB(diskRealSize(c))+") but saving the repaired state failed: "+err.Error(),
			"WSLe: il disco Arch sembra installato ("+humanGB(diskRealSize(c))+") ma il salvataggio dello stato riparato è fallito: "+err.Error()))
		return false
	}
	c.User, c.SSHPort, c.SharedDir, c.SharePort = st.User, st.SSHPort, st.SharedDir, st.SharePort
	if st.Autologin != nil {
		c.Autologin = *st.Autologin
	}
	fmt.Println(L(
		"WSLe: found an installed Arch disk ("+humanGB(diskRealSize(c))+") but state.json was missing or said not installed: state repaired, disk untouched.",
		"WSLe: trovato un disco Arch installato ("+humanGB(diskRealSize(c))+") ma state.json mancava o diceva non installato: stato riparato, disco intatto."))
	if backup != "" {
		fmt.Println(L("      Previous state backed up to ", "      Stato precedente salvato in ") + backup)
	}
	fmt.Println(L(
		"      Run wsle --fix once to set up ~/shared, the SSH key and console autologin. Do NOT reinstall over this disk.",
		"      Esegui una volta wsle --fix per cartella ~/shared, chiave SSH e autologin console. NON reinstallare sopra questo disco."))
	return true
}

// migrate adopts an existing ArchShell installation: same disk, same
// paths, state extended with the WSLe fields and a backup of the
// original. It moves and deletes no data. It returns true if this was
// a pre-WSLe ArchShell installation (vconsole/shared fix still due).
func (c *Config) migrate() bool {
	if adoptDiskIfNeeded(c) {
		return true // adopted disk: the guest fix is due
	}
	st, err := c.readState()
	if err != nil || st == nil {
		// No readable state and no adoptable disk (or the VM is
		// running): a big disk still means the fix is due.
		return diskLooksInstalled(c)
	}
	if st.WSLeVersion != "" {
		if c.stateHasBOM() {
			_ = c.saveState(st) // repair: rewrite without the BOM
		}
		// Already migrated: the fix stays due until it is applied.
		return st.Installed && !st.FixApplied
	}
	if _, err := os.Stat(c.DiskPath); err != nil && !st.Installed {
		return false
	}
	// One-time backup of the original ArchShell state.
	bak := c.StatePath + ".archshell.bak"
	if _, err := os.Stat(bak); os.IsNotExist(err) {
		if b, err := os.ReadFile(c.StatePath); err == nil {
			_ = os.WriteFile(bak, b, 0o644)
		}
	}
	if st.SharedDir == "" {
		st.SharedDir = c.SharedDir
	}
	if st.Hostname == "" {
		st.Hostname = "archshell" // hostname of ArchShell installations
	}
	_ = c.saveState(st)
	return st.Installed && !st.FixApplied
}

// cpus is the vCPU count: an explicit --cpus is honored as given;
// the default is half the logical cores, capped at 4. More vCPUs
// than that usually make WHPX slower, not faster: the Windows
// hypervisor scheduler has to timeshare every vCPU thread against
// the host, and Arch desktop/CLI work rarely scales past 4.
func (c *Config) cpus() int {
	if c.Cpus > 0 {
		return c.Cpus
	}
	n := runtime.NumCPU() / 2
	if n < 1 {
		n = 1
	}
	if n > 4 {
		n = 4
	}
	return n
}

// parseSize converts "4G"/"8192M"/"32G" to bytes (0 if invalid).
func parseSize(s string) int64 {
	s = strings.TrimSpace(strings.ToUpper(s))
	if s == "" {
		return 0
	}
	mult := int64(1)
	switch s[len(s)-1] {
	case 'K':
		mult, s = 1024, s[:len(s)-1]
	case 'M':
		mult, s = 1024*1024, s[:len(s)-1]
	case 'G':
		mult, s = 1024*1024*1024, s[:len(s)-1]
	case 'T':
		mult, s = 1024*1024*1024*1024, s[:len(s)-1]
	case 'B':
		s = s[:len(s)-1]
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || f <= 0 {
		return 0
	}
	return int64(f * float64(mult))
}

func humanGB(n int64) string {
	return fmt.Sprintf("%.1f GB", float64(n)/(1024*1024*1024))
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func readPidFile(p string) int {
	b, err := os.ReadFile(p)
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return n
}

func writePidFile(p string, pid int) {
	_ = os.WriteFile(p, []byte(strconv.Itoa(pid)+"\n"), 0o644)
}
