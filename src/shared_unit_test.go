package main

import (
	"strings"
	"testing"
)

func TestSharedGuestSetupRetriesAndSkipsCleanly(t *testing.T) {
	currentLang = "en"
	s := sharedGuestSetup("/mnt", "antonio", 5640)
	for _, want := range []string{
		"/mnt/etc/wsle/shared.conf",
		"WSLE_SHARED_PORT=5640",
		"wsle-shared-mount",
		"while true",
		"mountpoint -q",
		"sleep \"$delay\"",
		"ConditionPathExists=/etc/wsle/shared.conf",
		"Type=simple",
		"Restart=on-failure",
		"Description=WSLe Windows shared folder (9P via wsle.exe)",
		"After=NetworkManager.service network.target",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("shared setup missing %q", want)
		}
	}
	for _, bad := range []string{"Type=oneshot", "network-online.target", "RemainAfterExit"} {
		if strings.Contains(s, bad) {
			t.Errorf("shared setup still contains %q (the boot-race unit)", bad)
		}
	}
	currentLang = "it"
	if s := sharedGuestSetup("", "antonio", 5641); !strings.Contains(s, "Description=WSLe cartella shared Windows") {
		t.Errorf("Italian unit description missing: %s", s)
	}
	currentLang = "en"
}

func TestBootstrapAndFixUseRetryingSharedUnit(t *testing.T) {
	currentLang = "en"
	boot := bootstrapScript(1234, "tok", "antonio", "Arch", 5640, true, true)
	if !strings.Contains(boot, "wsle-shared-mount") || strings.Contains(boot, "Type=oneshot") {
		t.Error("bootstrap does not install the retrying shared unit")
	}
	fix := guestFixScript(&Config{User: "antonio", SharePort: 5640, Autologin: true}, "ssh-ed25519 AAAA wsle")
	if !strings.Contains(fix, "wsle-shared-mount") || strings.Contains(fix, "Type=oneshot") {
		t.Error("fix script does not install the retrying shared unit")
	}
	if !strings.Contains(fix, "journalctl -u wsle-shared") {
		t.Error("fix script does not surface the shared journal on failure")
	}
}
