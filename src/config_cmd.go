package main

// wsle --config: show and persist the saved configuration.
//   wsle --config                              show effective config
//   wsle --config cpu=host machine=q35 memory=8G cpus=4
// Per-run flags (--cpu/--machine/--accel/--memory/--cpus/--quiet)
// override the saved values for that run only.
//
// Defaults when nothing is saved: WHPX -> -cpu host + q35 machine,
// TCG -> -cpu max; memory 4G; vCPUs half the logical cores, max 4;
// quiet boot on; autologin on.

import (
	"fmt"
	"runtime"
	"strconv"
	"strings"
)

// machineType resolves the QEMU machine: explicit config/flag wins,
// otherwise q35 on Windows, pc elsewhere.
func (c *Config) machineType() string {
	if c.Machine == "q35" || c.Machine == "pc" {
		return c.Machine
	}
	if runtime.GOOS == "windows" {
		return "q35"
	}
	return "pc"
}

func (c *Config) cpuModelEffective() string {
	if c.CpuModel == "host" || c.CpuModel == "max" {
		return c.CpuModel
	}
	if runtime.GOOS == "windows" && !c.ForceTCG && c.Accel != "tcg" {
		return "host"
	}
	return "max"
}

func boolWord(b bool) string {
	if b {
		return L("on", "attivo")
	}
	return L("off", "disattivo")
}

func cmdConfig(c *Config, pairs []string) (int, error) {
	if len(pairs) == 0 {
		fmt.Println(L("WSLe configuration (effective values):", "Configurazione WSLe (valori effettivi):"))
		fmt.Printf("  memory=%s\n  cpus=%d\n  cpu=%s%s\n  machine=%s%s\n  accel=%s\n  boot=%s%s\n  quiet=%s\n  autologin=%s\n  gui=%s\n  gui_gl=%s\n  lang=%s (%s)\n  guestLocale=%s\n  guestTimezone=%s\n",
			c.Memory, c.cpus(),
			c.cpuModelEffective(), autoNote(c.CpuModel == ""),
			c.machineType(), autoNote(c.Machine == ""),
			c.Accel, c.bootModeEffective(), autoNote(c.BootMode == ""), boolWord(c.QuietBoot), boolWord(c.Autologin), boolWord(c.Gui), boolWord(c.GuiGL),
			currentLang, langSourceLabel(), currentGuestLocale().Locale, guestTimezone())
		fmt.Println(L(
			"Change with: wsle --config cpu=host machine=q35 memory=8G cpus=4",
			"Cambia con: wsle --config cpu=host machine=q35 memory=8G cpus=4"))
		fmt.Println(L(
			"Keys: memory, cpus, cpu (host|max|auto), machine (q35|pc|auto), accel (auto|whpx|tcg), boot (kernel|bios), quiet (on|off), autologin (on|off), gui (on|off), gui_gl (on|off), lang (en|it).",
			"Chiavi: memory, cpus, cpu (host|max|auto), machine (q35|pc|auto), accel (auto|whpx|tcg), boot (kernel|bios), quiet (on|off), autologin (on|off), gui (on|off), gui_gl (on|off), lang (en|it)."))
		return 0, nil
	}
	st, err := c.readState()
	if err != nil || st == nil {
		st = &State{User: c.User, SSHPort: c.SSHPort}
	}
	for _, pair := range pairs {
		k, v, ok := strings.Cut(pair, "=")
		if !ok {
			return 1, fmt.Errorf("%s", L(
				"invalid config item "+strconv.Quote(pair)+": use key=value, e.g. cpu=host",
				"voce di configurazione non valida "+strconv.Quote(pair)+": usa chiave=valore, es. cpu=host"))
		}
		k, v = strings.ToLower(strings.TrimSpace(k)), strings.TrimSpace(v)
		switch k {
		case "memory":
			if parseSize(v) == 0 {
				return 1, fmt.Errorf("%s", L("invalid memory: "+v+" (use e.g. 8G)", "memoria non valida: "+v+" (usa es. 8G)"))
			}
			st.Memory, c.Memory = v, v
		case "cpus":
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 64 {
				return 1, fmt.Errorf("%s", L("invalid cpus: "+v, "cpus non valido: "+v))
			}
			st.Cpus, c.Cpus = n, n
		case "cpu":
			switch strings.ToLower(v) {
			case "host", "max":
				st.CpuModel, c.CpuModel = strings.ToLower(v), strings.ToLower(v)
			case "auto":
				st.CpuModel, c.CpuModel = "", ""
			default:
				return 1, fmt.Errorf("%s", L("invalid cpu: "+v+" (host|max|auto)", "cpu non valido: "+v+" (host|max|auto)"))
			}
		case "machine":
			switch strings.ToLower(v) {
			case "q35", "pc":
				st.Machine, c.Machine = strings.ToLower(v), strings.ToLower(v)
			case "auto":
				st.Machine, c.Machine = "", ""
			default:
				return 1, fmt.Errorf("%s", L("invalid machine: "+v+" (q35|pc|auto)", "machine non valida: "+v+" (q35|pc|auto)"))
			}
		case "accel":
			switch strings.ToLower(v) {
			case "auto", "whpx", "tcg":
				st.Accel, c.Accel = strings.ToLower(v), strings.ToLower(v)
			default:
				return 1, fmt.Errorf("%s", L("invalid accel: "+v+" (auto|whpx|tcg)", "accel non valido: "+v+" (auto|whpx|tcg)"))
			}
		case "boot":
			switch strings.ToLower(v) {
			case "kernel", "bios":
				st.BootMode, c.BootMode = strings.ToLower(v), strings.ToLower(v)
			case "auto":
				st.BootMode, c.BootMode = "", ""
			default:
				return 1, fmt.Errorf("%s", L("invalid boot: "+v+" (kernel|bios)", "boot non valido: "+v+" (kernel|bios)"))
			}
		case "quiet":
			b, err := parseOnOff(v)
			if err != nil {
				return 1, err
			}
			st.QuietBoot, c.QuietBoot = &b, b
		case "autologin":
			b, err := parseOnOff(v)
			if err != nil {
				return 1, err
			}
			st.Autologin, c.Autologin = &b, b
		case "gui":
			b, err := parseOnOff(v)
			if err != nil {
				return 1, err
			}
			st.Gui, c.Gui = &b, b
		case "gui_gl":
			b, err := parseOnOff(v)
			if err != nil {
				return 1, err
			}
			st.GuiGL, c.GuiGL = &b, b
		case "lang":
			l := normalizeLang(v)
			if l == "" {
				return 1, fmt.Errorf("%s", L("invalid lang: "+v+" (en|it)", "lang non valida: "+v+" (en|it)"))
			}
			st.Lang = l
			currentLang = l
			currentLangSource = "saved"
		default:
			return 1, fmt.Errorf("%s", L(
				"unknown config key: "+k+" (memory, cpus, cpu, machine, accel, boot, quiet, autologin, gui, gui_gl, lang)",
				"chiave di configurazione sconosciuta: "+k+" (memory, cpus, cpu, machine, accel, boot, quiet, autologin, gui, gui_gl, lang)"))
		}
	}
	if err := c.saveState(st); err != nil {
		return 1, err
	}
	fmt.Println(L("Configuration saved. Effective now:", "Configurazione salvata. Valori effettivi:"))
	return cmdConfig(c, nil)
}

func autoNote(auto bool) string {
	if auto {
		return L(" (auto)", " (automatico)")
	}
	return ""
}

func parseOnOff(v string) (bool, error) {
	switch strings.ToLower(v) {
	case "on", "true", "yes", "1", "si", "sì":
		return true, nil
	case "off", "false", "no", "0":
		return false, nil
	}
	return false, fmt.Errorf("%s", L("invalid value: "+v+" (on|off)", "valore non valido: "+v+" (on|off)"))
}

// quietParams is the GRUB kernel parameter set for quiet boot:
// errors still visible (loglevel=3), no [ OK ] spam, no boot logo
// chatter on the serial console. Empty when quiet boot is off.
func quietParams(c *Config) string { return quietParamsFor(c.QuietBoot) }

func quietParamsFor(quiet bool) string {
	if quiet {
		return "quiet loglevel=3 systemd.show_status=auto "
	}
	return ""
}
