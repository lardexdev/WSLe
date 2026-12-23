package main

// Multi-distro registry: Arch (the default) lives in the original
// paths (%LOCALAPPDATA%\WSLe\wsle.qcow2); other distros
// created with --clone/--import have their own qcow2 in
// distros\<name>\ and their own ports, so they can run at the same time.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type DistroEntry struct {
	Disk      string   `json:"disk"`
	User      string   `json:"user"`
	SSHPort   int      `json:"sshPort"`
	SharePort int      `json:"sharePort"`
	Memory    string   `json:"memory,omitempty"`
	Cpus      int      `json:"cpus,omitempty"`
	SharedDir string   `json:"sharedDir,omitempty"`
	Hostname  string   `json:"hostname,omitempty"`
	Forwards  []string `json:"forwards,omitempty"`
	USB       []string `json:"usb,omitempty"`
}

type registry struct {
	Distros map[string]*DistroEntry `json:"distros"`
}

func registryPath(c *Config) string {
	// The registry always lives in the base data folder.
	base := c.DataDir
	if c.Distro != "" && c.Distro != distroName {
		// DataDir does not change per distro (see applyDistro), but
		// climb back up if we are in distros/<name>, to be safe.
		if filepath.Base(filepath.Dir(base)) == "distros" {
			base = filepath.Dir(filepath.Dir(base))
		}
	}
	return filepath.Join(base, "distros.json")
}

func loadRegistry(c *Config) *registry {
	r := &registry{Distros: map[string]*DistroEntry{}}
	if b, err := os.ReadFile(registryPath(c)); err == nil {
		// Strip a UTF-8 BOM (PowerShell Set-Content -Encoding UTF8
		// writes one; json.Unmarshal rejects it) and leading space.
		b = bytes.TrimSpace(bytes.TrimPrefix(bytes.TrimSpace(b), []byte{0xEF, 0xBB, 0xBF}))
		json.Unmarshal(b, r)
		if r.Distros == nil {
			r.Distros = map[string]*DistroEntry{}
		}
	}
	return r
}

func saveRegistry(c *Config, r *registry) error {
	if err := os.MkdirAll(filepath.Dir(registryPath(c)), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	tmp := registryPath(c) + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, registryPath(c))
}

var distroNameRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,31}$`)

func validDistroName(n string) bool { return distroNameRe.MatchString(n) }

// applyDistro points c's paths at the chosen distro (Arch = originals).
func applyDistro(c *Config, name string) error {
	c.Distro = name
	if name == "" || name == distroName {
		c.Distro = distroName
		return nil
	}
	r := loadRegistry(c)
	e, ok := r.Distros[name]
	if !ok {
		return fmt.Errorf(L("unknown distro %q: wsle --list to see them, wsle --clone Arch %s to create it", "distro %q sconosciuta: wsle --list per vederle, wsle --clone Arch %s per crearla"), name, name)
	}
	dir := filepath.Join(c.DataDir, "distros", name)
	c.BootDir = filepath.Join(dir, "boot") // extracted kernel is per-distro
	c.DiskPath = e.Disk
	c.StatePath = filepath.Join(dir, "state.json")
	c.PidPath = filepath.Join(dir, "qemu.pid")
	c.DaemonPid = filepath.Join(dir, "wsle.pid")
	c.LogDir = filepath.Join(dir, "logs")
	c.QemuLog = filepath.Join(c.LogDir, "qemu.log")
	c.InstallLog = filepath.Join(c.LogDir, "install.log")
	c.SerialLog = filepath.Join(c.LogDir, "serial.log")
	if e.User != "" {
		c.User = e.User
	}
	if e.SSHPort > 0 {
		c.SSHPort = e.SSHPort
	}
	if e.SharePort > 0 {
		c.SharePort = e.SharePort
	}
	if e.Memory != "" {
		c.Memory = e.Memory
	}
	if e.Cpus > 0 {
		c.Cpus = e.Cpus
	}
	if e.SharedDir != "" {
		c.SharedDir = e.SharedDir
	}
	c.Forwards = e.Forwards
	c.USBDevices = e.USB
	return nil
}

// configForDistro clones c and points it at the given distro.
func configForDistro(c *Config, name string) (*Config, error) {
	clone := *c
	// Always start again from the base Arch paths.
	base := loadConfig()
	clone.DataDir = base.DataDir
	clone.IsoDir = base.IsoDir
	clone.BootDir = base.BootDir
	clone.LogDir = base.LogDir
	clone.DiskPath = base.DiskPath
	clone.StatePath = base.StatePath
	clone.PidPath = base.PidPath
	clone.DaemonPid = base.DaemonPid
	clone.QemuLog = base.QemuLog
	clone.InstallLog = base.InstallLog
	clone.SerialLog = base.SerialLog
	if err := applyDistro(&clone, name); err != nil {
		return nil, err
	}
	return &clone, nil
}

func listDistroNames(c *Config) []string {
	names := []string{distroName}
	r := loadRegistry(c)
	for n := range r.Distros {
		names = append(names, n)
	}
	sort.Strings(names[1:])
	return names
}

// freeDistroPorts finds free SSH/shared ports for a new distro.
func freeDistroPorts(c *Config) (sshPort, sharePort int) {
	used := map[int]bool{defaultSSH: true, defaultShare: true}
	r := loadRegistry(c)
	for _, e := range r.Distros {
		used[e.SSHPort] = true
		used[e.SharePort] = true
	}
	sshPort = defaultSSH
	for used[sshPort] {
		sshPort++
	}
	sharePort = defaultShare
	for used[sharePort] {
		sharePort++
	}
	return
}

func distroEntryFor(c *Config, name string) *DistroEntry {
	if name == distroName {
		return &DistroEntry{
			Disk: c.DiskPath, User: c.User, SSHPort: c.SSHPort,
			SharePort: c.SharePort, Memory: c.Memory, Cpus: c.Cpus,
			SharedDir: c.SharedDir, Hostname: "wsle",
			Forwards: c.Forwards, USB: c.USBDevices,
		}
	}
	r := loadRegistry(c)
	return r.Distros[name]
}

func saveDistroEntry(c *Config, name string, e *DistroEntry) error {
	if name == distroName {
		// Arch: persist forwards/usb/shared in the original state.json.
		st, err := c.readState()
		if err != nil || st == nil {
			st = &State{User: c.User, SSHPort: c.SSHPort}
		}
		st.Forwards = e.Forwards
		st.USBDevices = e.USB
		st.SharedDir = e.SharedDir
		st.SharePort = e.SharePort
		return c.saveState(st)
	}
	r := loadRegistry(c)
	r.Distros[name] = e
	return saveRegistry(c, r)
}

func parseForward(s string) (host, guest int, err error) {
	parts := strings.Split(s, ":")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf(L("invalid forward format %q (use host:guest, e.g. 8080:80)", "formato forward non valido %q (usa host:guest, es. 8080:80)"), s)
	}
	var h, g int
	if _, err := fmt.Sscanf(parts[0], "%d", &h); err != nil || h < 1 || h > 65535 {
		return 0, 0, fmt.Errorf(L("invalid host port in %q", "porta host non valida in %q"), s)
	}
	if _, err := fmt.Sscanf(parts[1], "%d", &g); err != nil || g < 1 || g > 65535 {
		return 0, 0, fmt.Errorf(L("invalid guest port in %q", "porta guest non valida in %q"), s)
	}
	return h, g, nil
}
