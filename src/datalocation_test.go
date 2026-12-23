package main

import (
	"os"
	"path/filepath"
	"testing"
)

// makeInstall creates a data location fixture: a sparse qcow2 of the
// given size and, when installed is true, a state.json saying so.
func makeInstall(t *testing.T, dir, diskName string, diskBytes int64, installed bool) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, diskName))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(diskBytes); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if installed {
		state := `{"installed":true,"user":"antonio","sshPort":2222}`
		if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(state), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func fixtureLocations(base string) []dataLocation {
	return []dataLocation{
		{Dir: filepath.Join(base, "WSLe"), DiskName: "wsle.qcow2"},
		{Dir: filepath.Join(base, legacyDirName()), DiskName: legacyDiskName(), Legacy: true},
	}
}

const bigDisk = 300 << 20 // above the 256 MiB adoption threshold

func TestChooseDataLocationOnlyNew(t *testing.T) {
	base := t.TempDir()
	locs := fixtureLocations(base)
	makeInstall(t, locs[0].Dir, locs[0].DiskName, bigDisk, true)
	chosen, other := chooseDataLocation(locs)
	if chosen.Legacy || chosen.Dir != locs[0].Dir {
		t.Fatalf("only-new: chose %+v, want WSLe location", chosen)
	}
	if other != "" {
		t.Fatalf("only-new: other disk %q, want none", other)
	}
}

func TestChooseDataLocationOnlyLegacy(t *testing.T) {
	base := t.TempDir()
	locs := fixtureLocations(base)
	makeInstall(t, locs[1].Dir, locs[1].DiskName, bigDisk, true)
	chosen, other := chooseDataLocation(locs)
	if !chosen.Legacy || chosen.Dir != locs[1].Dir {
		t.Fatalf("only-legacy: chose %+v, want legacy location adopted", chosen)
	}
	if other != "" {
		t.Fatalf("only-legacy: other disk %q, want none", other)
	}
}

func TestChooseDataLocationBothPrefersNew(t *testing.T) {
	base := t.TempDir()
	locs := fixtureLocations(base)
	makeInstall(t, locs[0].Dir, locs[0].DiskName, bigDisk, true)
	makeInstall(t, locs[1].Dir, locs[1].DiskName, bigDisk, true)
	chosen, other := chooseDataLocation(locs)
	if chosen.Legacy {
		t.Fatalf("both valid: chose legacy, want WSLe location preferred")
	}
	if other != filepath.Join(locs[1].Dir, locs[1].DiskName) {
		t.Fatalf("both valid: other disk %q, want legacy disk reported", other)
	}
}

func TestChooseDataLocationNeitherDefaultsNew(t *testing.T) {
	base := t.TempDir()
	locs := fixtureLocations(base)
	chosen, other := chooseDataLocation(locs)
	if chosen.Legacy || chosen.Dir != locs[0].Dir {
		t.Fatalf("neither: chose %+v, want WSLe location for new installs", chosen)
	}
	if other != "" {
		t.Fatalf("neither: other disk %q, want none", other)
	}
}

// The reported bug: a real disk+state in the WSLe location while the
// legacy location holds only leftovers (ISO cache, logs, no disk).
func TestChooseDataLocationNewDiskLegacyLeftovers(t *testing.T) {
	base := t.TempDir()
	locs := fixtureLocations(base)
	makeInstall(t, locs[0].Dir, locs[0].DiskName, bigDisk, true)
	if err := os.MkdirAll(filepath.Join(locs[1].Dir, "iso"), 0o755); err != nil {
		t.Fatal(err)
	}
	chosen, _ := chooseDataLocation(locs)
	if chosen.Legacy {
		t.Fatalf("new disk + legacy leftovers: chose legacy, want WSLe location")
	}
}

// A complete legacy installation beats a stray small disk in the new
// location (e.g. an aborted install): validity wins over recency.
func TestChooseDataLocationLegacyCompleteBeatsNewStray(t *testing.T) {
	base := t.TempDir()
	locs := fixtureLocations(base)
	makeInstall(t, locs[0].Dir, locs[0].DiskName, 1<<20, false)
	makeInstall(t, locs[1].Dir, locs[1].DiskName, bigDisk, true)
	chosen, other := chooseDataLocation(locs)
	if !chosen.Legacy {
		t.Fatalf("legacy complete vs new stray: chose new, want legacy adopted")
	}
	if other != filepath.Join(locs[0].Dir, locs[0].DiskName) {
		t.Fatalf("legacy complete vs new stray: other disk %q, want new disk reported", other)
	}
}
