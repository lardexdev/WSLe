package main

import (
	"os"
	"path/filepath"
	"testing"
)

// Regression: state.json written by PowerShell Set-Content -Encoding
// UTF8 starts with a UTF-8 BOM. Go json.Unmarshal rejects it, which
// made WSLe report a fully installed Arch as "not installed".
func TestReadStateWithBOM(t *testing.T) {
	dir := t.TempDir()
	c := &Config{
		DataDir:   dir,
		DiskPath:  filepath.Join(dir, "wsle.qcow2"),
		StatePath: filepath.Join(dir, "state.json"),
		User:      "antonio",
		SSHPort:   2222,
		SharePort: 5640,
		SharedDir: filepath.Join(dir, "shared"),
	}
	// Sparse disk file with the real size Antonio reported.
	f, err := os.Create(c.DiskPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(2559311872); err != nil {
		t.Fatal(err)
	}
	f.Close()
	bom := []byte{0xEF, 0xBB, 0xBF}
	body := []byte(`{"installed":true,"user":"antonio","sshPort":2222}`)
	if err := os.WriteFile(c.StatePath, append(bom, body...), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := c.readState()
	if err != nil {
		t.Fatalf("readState with BOM failed: %v", err)
	}
	if st == nil || !st.Installed || st.User != "antonio" || st.SSHPort != 2222 {
		t.Fatalf("unexpected state: %+v", st)
	}
	if !c.installed() {
		t.Fatal("installed() = false for BOM state + real disk, want true")
	}
}
