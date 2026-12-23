package main

// Shared-folder safety guard.
//
// The shared folder is exposed read/write to the guest over 9P:
// anything deleted in ~/shared is deleted for real on Windows,
// outside the qcow2 disk and its snapshots. Sharing a drive root
// (C:\) or a system folder therefore hands the guest the whole
// Windows installation. That is never a legitimate choice, so it
// is refused outright -- both when the folder is chosen
// (wsle --shared) and when the VM starts with a previously saved
// configuration (startShared).

import (
	"fmt"
	"strings"
)

// validateSharedDir returns a localized error if path is a drive
// root, a UNC share root, the filesystem root, a Windows system
// folder, or a whole user profile. Subfolders of those locations
// (C:\Users\antonio\WSLe\shared, D:\data) are fine.
//
// The check is purely lexical and understands Windows paths on any
// OS, so it can be unit-tested everywhere.
func validateSharedDir(path string) error {
	p := strings.TrimSpace(strings.ReplaceAll(path, `\`, "/"))
	// Strip a trailing slash, but keep a lone root detectable.
	p = strings.TrimSuffix(p, "/")
	lower := strings.ToLower(p)

	refuse := func() error {
		return fmt.Errorf(L(
			"refusing to share %q: a drive root or system folder must never be exposed to Arch, because deletions in ~/shared are real deletions on Windows, outside the disk snapshots. Pick a dedicated folder instead, e.g. wsle --shared %%USERPROFILE%%\\WSLe\\shared",
			"rifiuto di condividere %q: la radice di un disco o una cartella di sistema non deve mai essere esposta ad Arch, perché le cancellazioni in ~/shared sono cancellazioni reali su Windows, fuori dagli snapshot del disco. Scegli una cartella dedicata, ad esempio wsle --shared %%USERPROFILE%%\\WSLe\\shared"), path)
	}

	if p == "" || p == "/" || p == "." {
		return refuse()
	}
	// UNC share root: //server/share
	if strings.HasPrefix(lower, "//") {
		parts := strings.FieldsFunc(lower[2:], func(r rune) bool { return r == '/' })
		if len(parts) <= 2 {
			return refuse()
		}
		return nil
	}
	// Windows drive paths: C:, C:/...
	if len(lower) >= 2 && lower[1] == ':' && lower[0] >= 'a' && lower[0] <= 'z' {
		rest := strings.TrimPrefix(lower[2:], "/")
		if rest == "" {
			return refuse() // drive root
		}
		parts := strings.Split(rest, "/")
		switch parts[0] {
		case "windows", "program files", "program files (x86)", "programdata",
			"system volume information", "$recycle.bin", "recovery", "boot", "efi":
			return refuse()
		case "users":
			// C:\Users and C:\Users\<name> (a whole profile) are
			// refused; a dedicated subfolder inside the profile is fine.
			if len(parts) <= 2 {
				return refuse()
			}
		}
		return nil
	}
	// POSIX absolute roots that must never be shared wholesale.
	switch lower {
	case "/etc", "/usr", "/var", "/boot", "/home", "/root", "/sys", "/proc", "/dev":
		return refuse()
	}
	return nil
}
