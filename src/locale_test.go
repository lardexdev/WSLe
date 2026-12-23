package main

import (
	"strings"
	"testing"
)

func TestGuestLocaleFor(t *testing.T) {
	if g := guestLocaleFor("it"); g.Locale != "it_IT.UTF-8" || g.KbLayout != "it" {
		t.Fatalf("it -> %+v", g)
	}
	if g := guestLocaleFor("it-IT"); g.Locale != "it_IT.UTF-8" {
		t.Fatalf("it-IT -> %+v", g)
	}
	if g := guestLocaleFor("en"); g.Locale != "en_US.UTF-8" || g.KbLayout != "us" {
		t.Fatalf("en -> %+v", g)
	}
	if g := guestLocaleFor("de-DE"); g.Locale != "en_US.UTF-8" {
		t.Fatalf("other -> %+v", g)
	}
}

func TestIanaTimezone(t *testing.T) {
	if tz := ianaTimezone("W. Europe Standard Time"); tz != "Europe/Rome" {
		t.Fatalf("W. Europe -> %q", tz)
	}
	if tz := ianaTimezone("Eastern Standard Time"); tz != "America/New_York" {
		t.Fatalf("Eastern -> %q", tz)
	}
	if tz := ianaTimezone("Nope Standard Time"); tz != "" {
		t.Fatalf("unknown -> %q", tz)
	}
}

func TestGuestLocaleScript(t *testing.T) {
	old := currentLang
	defer func() { currentLang = old }()
	currentLang = "en"
	s := guestLocaleScript("")
	for _, want := range []string{"en_US.UTF-8", "locale.conf.wsle-bak", "locale-gen", "etc/localtime"} {
		if !strings.Contains(s, want) {
			t.Fatalf("script missing %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "vconsole.conf\"") && strings.Contains(s, "KEYMAP") {
		t.Fatal("script must not write a console keymap (serial KDSKBMODE)")
	}
	currentLang = "it"
	if s := guestLocaleScript("/mnt"); !strings.Contains(s, "it_IT.UTF-8") || !strings.Contains(s, `WSLE_ROOT="/mnt"`) {
		t.Fatalf("it install script wrong:\n%s", s)
	}
}

func TestBootstrapLocalePlaceholders(t *testing.T) {
	old := currentLang
	defer func() { currentLang = old }()
	currentLang = "en"
	s := bootstrapScript(1234, "tok", "antonio", "Arch", 5640, true, true)
	for _, bad := range []string{"__GUEST_LOCALE__", "__KB_LAYOUT__", "__GUEST_TZ__", "__GUEST_LOCALE_SCRIPT__"} {
		if strings.Contains(s, bad) {
			t.Fatalf("unreplaced placeholder %s", bad)
		}
	}
	if !strings.Contains(s, `"sys_lang": "en_US.UTF-8"`) || !strings.Contains(s, `"kb_layout": "us"`) {
		t.Fatal("archinstall config does not follow English")
	}
	currentLang = "it"
	s = bootstrapScript(1234, "tok", "antonio", "Arch", 5640, true, true)
	if !strings.Contains(s, `"sys_lang": "it_IT.UTF-8"`) || !strings.Contains(s, `"kb_layout": "it"`) {
		t.Fatal("archinstall config does not follow Italian")
	}
}
