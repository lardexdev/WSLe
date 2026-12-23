package main

import (
	"os"
	"strings"
	"testing"
)

func TestValidPayload(t *testing.T) {
	if validPayload([]byte("placeholder")) {
		t.Fatal("placeholder accepted as payload")
	}
	pe := make([]byte, 2*1024*1024)
	pe[0], pe[1] = 'M', 'Z'
	if !validPayload(pe) {
		t.Fatal("PE payload rejected")
	}
	pe[0] = 'X'
	if validPayload(pe) {
		t.Fatal("non-PE payload accepted")
	}
}

func TestManifestRequiresAdministrator(t *testing.T) {
	b, err := os.ReadFile("WSLeSetup.exe.manifest")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{
		`requestedExecutionLevel level="requireAdministrator"`,
		`uiAccess="false"`,
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("manifest missing %s", want)
		}
	}
}
