package main

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

func reportCode(code int, err error) int {
	if err != nil {
		fmt.Fprintln(os.Stderr, "WSLe:", err)
		if code == 0 {
			return 1
		}
	}
	return code
}

func cmdSnapshot(c *Config, o *options) int {
	if len(o.subArgs) == 0 {
		fmt.Fprintln(os.Stderr, L("Usage: wsle --snapshot create <name> [description] | list | restore <name> | delete <name>", "Uso: wsle --snapshot create <nome> [descrizione] | list | restore <nome> | delete <nome>"))
		return 1
	}
	switch o.subArgs[0] {
	case "create":
		if len(o.subArgs) < 2 {
			fmt.Fprintln(os.Stderr, L("Usage: wsle --snapshot create <name> [description]", "Uso: wsle --snapshot create <nome> [descrizione]"))
			return 1
		}
		desc := ""
		if len(o.subArgs) > 2 {
			desc = strings.Join(o.subArgs[2:], " ")
		}
		code, err := snapshotCreate(c, o.subArgs[1], desc)
		return reportCode(code, err)
	case "list":
		code, err := snapshotList(c)
		return reportCode(code, err)
	case "restore":
		if len(o.subArgs) < 2 {
			fmt.Fprintln(os.Stderr, L("Usage: wsle --snapshot restore <name>", "Uso: wsle --snapshot restore <nome>"))
			return 1
		}
		code, err := snapshotRestore(c, o.subArgs[1])
		return reportCode(code, err)
	case "delete":
		if len(o.subArgs) < 2 {
			fmt.Fprintln(os.Stderr, L("Usage: wsle --snapshot delete <name>", "Uso: wsle --snapshot delete <nome>"))
			return 1
		}
		code, err := snapshotDelete(c, o.subArgs[1])
		return reportCode(code, err)
	default:
		fmt.Fprintln(os.Stderr, L("Unknown snapshot subcommand:", "Sottocomando snapshot sconosciuto:"), o.subArgs[0])
		return 1
	}
}

func cmdForward(c *Config, o *options) int {
	entry := distroEntryFor(c, c.Distro)
	if entry == nil {
		entry = &DistroEntry{Disk: c.DiskPath, User: c.User, SSHPort: c.SSHPort, SharePort: c.SharePort, SharedDir: c.SharedDir}
	}
	if len(o.subArgs) == 0 || o.subArgs[0] == "list" {
		fmt.Printf(L("Persistent port-forwards for %s (host 127.0.0.1 -> guest):\n", "Port-forward persistenti %s (host 127.0.0.1 -> guest):\n"), c.Distro)
		fmt.Printf(L("  %d:22  (SSH, always)\n", "  %d:22  (SSH, sempre)\n"), c.SSHPort)
		for _, f := range entry.Forwards {
			fmt.Println(" ", f)
		}
		if len(entry.Forwards) == 0 {
			fmt.Println(L("  (no others) Add one: wsle --forward add 8080:80", "  (nessun altro) Aggiungi: wsle --forward add 8080:80"))
		}
		fmt.Println(L("Changes apply from the next VM start.", "Le modifiche valgono dal prossimo avvio della VM."))
		return 0
	}
	switch o.subArgs[0] {
	case "add":
		if len(o.subArgs) < 2 {
			fmt.Fprintln(os.Stderr, L("Usage: wsle --forward add 8080:80", "Uso: wsle --forward add 8080:80"))
			return 1
		}
		if _, _, err := parseForward(o.subArgs[1]); err != nil {
			fmt.Fprintln(os.Stderr, "WSLe:", err)
			return 1
		}
		for _, f := range entry.Forwards {
			if f == o.subArgs[1] {
				fmt.Println(L("Forward already present:", "Forward già presente:"), f)
				return 0
			}
		}
		entry.Forwards = append(entry.Forwards, o.subArgs[1])
	case "remove":
		if len(o.subArgs) < 2 {
			fmt.Fprintln(os.Stderr, L("Usage: wsle --forward remove 8080:80", "Uso: wsle --forward remove 8080:80"))
			return 1
		}
		kept := entry.Forwards[:0]
		for _, f := range entry.Forwards {
			if f != o.subArgs[1] {
				kept = append(kept, f)
			}
		}
		entry.Forwards = kept
	default:
		fmt.Fprintln(os.Stderr, L("Usage: wsle --forward [list|add host:guest|remove host:guest]", "Uso: wsle --forward [list|add host:guest|remove host:guest]"))
		return 1
	}
	c.Forwards = entry.Forwards
	if err := saveDistroEntry(c, c.Distro, entry); err != nil {
		fmt.Fprintln(os.Stderr, "WSLe:", err)
		return 1
	}
	fmt.Println(L("Forwards saved:", "Forward salvati:"), strings.Join(entry.Forwards, ", "), L("(apply from the next VM start)", "(valgono dal prossimo avvio VM)"))
	return 0
}

var usbIDRe = regexp.MustCompile(`^[0-9a-fA-F]{4}:[0-9a-fA-F]{4}$`)

func cmdUSB(c *Config, o *options) int {
	if len(o.subArgs) == 0 || o.subArgs[0] == "list" {
		code, err := usbList()
		if err != nil {
			return reportCode(code, err)
		}
		entry := distroEntryFor(c, c.Distro)
		if entry != nil && len(entry.USB) > 0 {
			fmt.Println(L("Configured attaches for", "Attach configurati per"), c.Distro+":", strings.Join(entry.USB, ", "))
		}
		return code
	}
	entry := distroEntryFor(c, c.Distro)
	if entry == nil {
		entry = &DistroEntry{Disk: c.DiskPath, User: c.User, SSHPort: c.SSHPort, SharePort: c.SharePort, SharedDir: c.SharedDir}
	}
	switch o.subArgs[0] {
	case "setup":
		id := ""
		if len(o.subArgs) > 1 {
			if !usbIDRe.MatchString(o.subArgs[1]) {
				fmt.Fprintln(os.Stderr, L("Usage: wsle --usb setup [VID:PID] (e.g. wsle --usb setup 046d:c52b)", "Uso: wsle --usb setup [VID:PID] (es. wsle --usb setup 046d:c52b)"))
				return 1
			}
			id = strings.ToLower(o.subArgs[1])
		}
		return usbSetup(c, id)
	case "restore":
		if len(o.subArgs) < 2 || !usbIDRe.MatchString(o.subArgs[1]) {
			fmt.Fprintln(os.Stderr, L("Usage: wsle --usb restore VID:PID (e.g. 346d:5678)", "Uso: wsle --usb restore VID:PID (es. 346d:5678)"))
			return 1
		}
		id := strings.ToLower(o.subArgs[1])
		// Detach from the WSLe configuration first, in this
		// (unelevated) process, so the next VM start does not try
		// to claim a device that belongs to Windows again.
		kept := entry.USB[:0]
		detached := false
		for _, u := range entry.USB {
			if u != id {
				kept = append(kept, u)
			} else {
				detached = true
			}
		}
		if detached {
			entry.USB = kept
			c.USBDevices = entry.USB
			if err := saveDistroEntry(c, c.Distro, entry); err != nil {
				fmt.Fprintln(os.Stderr, "WSLe:", err)
				return 1
			}
			fmt.Println(L("Detached from WSLe configuration: ", "Scollegato dalla configurazione WSLe: ") + id)
		}
		return usbRestore(c, id)
	case "attach":
		if len(o.subArgs) < 2 || !usbIDRe.MatchString(o.subArgs[1]) {
			fmt.Fprintln(os.Stderr, L("Usage: wsle --usb attach VID:PID (e.g. 046d:c52b)", "Uso: wsle --usb attach VID:PID (es. 046d:c52b)"))
			return 1
		}
		id := strings.ToLower(o.subArgs[1])
		for _, u := range entry.USB {
			if u == id {
				fmt.Println(L("USB device already configured:", "USB già configurato:"), id)
				return 0
			}
		}
		entry.USB = append(entry.USB, id)
	case "detach":
		if len(o.subArgs) < 2 {
			fmt.Fprintln(os.Stderr, L("Usage: wsle --usb detach VID:PID", "Uso: wsle --usb detach VID:PID"))
			return 1
		}
		id := strings.ToLower(o.subArgs[1])
		kept := entry.USB[:0]
		for _, u := range entry.USB {
			if u != id {
				kept = append(kept, u)
			}
		}
		entry.USB = kept
	default:
		fmt.Fprintln(os.Stderr, L("Usage: wsle --usb [list|setup [VID:PID]|attach VID:PID|detach VID:PID|restore VID:PID]", "Uso: wsle --usb [list|setup [VID:PID]|attach VID:PID|detach VID:PID|restore VID:PID]"))
		return 1
	}
	c.USBDevices = entry.USB
	if err := saveDistroEntry(c, c.Distro, entry); err != nil {
		fmt.Fprintln(os.Stderr, "WSLe:", err)
		return 1
	}
	fmt.Println(L("Configured USB devices for", "USB configurati per"), c.Distro+":", strings.Join(entry.USB, ", "), L("(apply from the next VM start)", "(valgono dal prossimo avvio VM)"))
	fmt.Println(L("The device needs the WinUSB driver first: wsle --usb setup VID:PID (guided Zadig).", "Prima serve il driver WinUSB sul dispositivo: wsle --usb setup VID:PID (Zadig guidato)."))
	return 0
}
