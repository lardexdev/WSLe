package main

import "testing"

func TestValidateSharedDirRefusesDangerousRoots(t *testing.T) {
	for _, p := range []string{
		`C:\`, `C:`, `c:\`, `D:\`, `C:/`,
		`C:\Windows`, `C:\Windows\System32`, `C:\Program Files`, `C:\Program Files (x86)\App`,
		`C:\ProgramData`, `C:\Users`, `C:\Users\antonio`, `C:\$Recycle.Bin`,
		`\\server\share`, `/`, ``, `/etc`, `/home`,
	} {
		if err := validateSharedDir(p); err == nil {
			t.Errorf("validateSharedDir(%q) = nil, want refusal", p)
		}
	}
}

func TestValidateSharedDirAllowsDedicatedFolders(t *testing.T) {
	for _, p := range []string{
		`C:\Users\antonio\WSLe\shared`, `D:\data`, `C:\Games\shared`,
		`\\server\share\folder`, `/home/antonio/shared`,
	} {
		if err := validateSharedDir(p); err != nil {
			t.Errorf("validateSharedDir(%q) = %v, want nil", p, err)
		}
	}
}
