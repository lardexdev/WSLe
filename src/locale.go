package main

// System adaptation: the effective WSLe language (Windows locale by
// default, --lang saved choice, WSLE_LANG for one session) also drives
// the Arch guest: locale, console keymap at install time, and the
// timezone detected from Windows. On Antonio's Italian PC the default
// is therefore Italian interface + it_IT.UTF-8 guest + Europe/Rome,
// with no command needed; --lang en switches both sides to English.

import (
	"fmt"
	"os"
	"strings"
)

// currentLangSource records where currentLang came from:
// "env" (WSLE_LANG), "saved" (--lang), "system" (Windows/POSIX
// locale) or "default" (English fallback).
var currentLangSource = "default"

func langSourceLabel() string {
	switch currentLangSource {
	case "env":
		return L("WSLE_LANG environment", "variabile WSLE_LANG")
	case "saved":
		return L("saved choice (wsle --lang)", "scelta salvata (wsle --lang)")
	case "system":
		return L("system locale", "locale di sistema")
	default:
		return L("default", "predefinita")
	}
}

// guestLocale is the Arch-side locale derived from a WSLe language.
type guestLocale struct {
	Lang     string // en | it
	Locale   string // en_US.UTF-8 | it_IT.UTF-8
	KbLayout string // us | it (install-time console keymap)
}

func guestLocaleFor(lang string) guestLocale {
	if normalizeLang(lang) == "it" {
		return guestLocale{Lang: "it", Locale: "it_IT.UTF-8", KbLayout: "it"}
	}
	return guestLocale{Lang: "en", Locale: "en_US.UTF-8", KbLayout: "us"}
}

func currentGuestLocale() guestLocale { return guestLocaleFor(currentLang) }

// windowsTZToIANA maps the Windows time zone names WSLe is likely to
// meet to IANA names for the guest. Unmapped zones fall back to
// Europe/Rome (documented in the README).
var windowsTZToIANA = map[string]string{
	"W. Europe Standard Time":        "Europe/Rome",
	"Central Europe Standard Time":   "Europe/Rome",
	"Romance Standard Time":          "Europe/Paris",
	"Central European Standard Time": "Europe/Warsaw",
	"GMT Standard Time":              "Europe/London",
	"Greenwich Standard Time":        "Atlantic/Reykjavik",
	"E. Europe Standard Time":        "Europe/Bucharest",
	"FLE Standard Time":              "Europe/Kyiv",
	"GTB Standard Time":              "Europe/Athens",
	"Turkey Standard Time":           "Europe/Istanbul",
	"Russian Standard Time":          "Europe/Moscow",
	"Eastern Standard Time":          "America/New_York",
	"Central Standard Time":          "America/Chicago",
	"Mountain Standard Time":         "America/Denver",
	"Pacific Standard Time":          "America/Los_Angeles",
	"Alaskan Standard Time":          "America/Anchorage",
	"Hawaiian Standard Time":         "Pacific/Honolulu",
	"Tokyo Standard Time":            "Asia/Tokyo",
	"China Standard Time":            "Asia/Shanghai",
	"India Standard Time":            "Asia/Kolkata",
	"AUS Eastern Standard Time":      "Australia/Sydney",
	"New Zealand Standard Time":      "Pacific/Auckland",
	"UTC":                            "UTC",
}

func ianaTimezone(windowsName string) string {
	if tz, ok := windowsTZToIANA[strings.TrimSpace(windowsName)]; ok {
		return tz
	}
	return ""
}

// guestTimezone follows the Windows time zone when it can be detected
// and mapped reliably; otherwise Europe/Rome.
func guestTimezone() string {
	if tz := platformTimezone(); tz != "" {
		return tz
	}
	return "Europe/Rome"
}

// guestLocaleScript is the bash block (run as root in the guest, at
// install time against /mnt via ROOT prefix or live via --fix) that
// generates both locales, sets LANG with a backup of the previous
// locale.conf, and sets the timezone. It never touches autologin,
// snapshots or the serial getty. The console keymap is intentionally
// NOT written to vconsole.conf: ttyS0 is serial and a vconsole setup
// there is exactly what produced the KDSKBMODE boot error; the keymap
// is set at install time for the virtual console only.
func guestLocaleScript(root string) string {
	gl := currentGuestLocale()
	return fmt.Sprintf(`
# WSLe system adaptation: guest locale + timezone follow the system.
WSLE_ROOT=%q
WSLE_LOCALE=%q
WSLE_TZ=%q
for loc in en_US.UTF-8 it_IT.UTF-8; do
  if grep -q "^#$loc UTF-8" "$WSLE_ROOT/etc/locale.gen" 2>/dev/null; then
    sed -i "s/^#$loc UTF-8/$loc UTF-8/" "$WSLE_ROOT/etc/locale.gen"
  elif ! grep -q "^$loc UTF-8" "$WSLE_ROOT/etc/locale.gen" 2>/dev/null; then
    echo "$loc UTF-8" >> "$WSLE_ROOT/etc/locale.gen"
  fi
done
if [ -n "$WSLE_ROOT" ]; then
  arch-chroot "$WSLE_ROOT" locale-gen >/dev/null 2>&1 || true
else
  locale-gen >/dev/null 2>&1 || true
fi
if [ -f "$WSLE_ROOT/etc/locale.conf" ] && ! grep -qx "LANG=$WSLE_LOCALE" "$WSLE_ROOT/etc/locale.conf"; then
  cp -a "$WSLE_ROOT/etc/locale.conf" "$WSLE_ROOT/etc/locale.conf.wsle-bak"
fi
printf 'LANG=%%s\n' "$WSLE_LOCALE" > "$WSLE_ROOT/etc/locale.conf"
if [ -e "$WSLE_ROOT/usr/share/zoneinfo/$WSLE_TZ" ]; then
  ln -sfn "/usr/share/zoneinfo/$WSLE_TZ" "$WSLE_ROOT/etc/localtime"
fi
echo "[WSLe] __M_GUEST_LOCALE__"
`, root, gl.Locale, guestTimezone())
}

func guestLocaleMessage() string {
	gl := currentGuestLocale()
	return L(
		fmt.Sprintf("Guest locale: %s, timezone %s (follows the system; previous locale.conf backed up).", gl.Locale, guestTimezone()),
		fmt.Sprintf("Locale guest: %s, fuso %s (segue il sistema; locale.conf precedente salvato in backup).", gl.Locale, guestTimezone()))
}

// applyGuestLocaleNow pushes the locale to a running guest over SSH.
// Returns false when the VM is not running (caller tells the user to
// run wsle --fix, which applies it then).
func applyGuestLocaleNow(c *Config) bool {
	if vmRunning(c) == 0 {
		return false
	}
	pubKey, err := ensureSSHKey(c)
	if err != nil {
		return false
	}
	_ = pubKey
	script := "#!/bin/bash\nset -e\nexport LANG=C.UTF-8\n" +
		strings.ReplaceAll(guestLocaleScript(""), "__M_GUEST_LOCALE__", guestLocaleMessage())
	code, err := sshRunScript(c, script)
	if err != nil || code != 0 {
		fmt.Fprintln(os.Stderr, L(
			"WSLe: could not apply the guest locale now; run wsle --fix to apply it.",
			"WSLe: locale guest non applicata ora; esegui wsle --fix per applicarla."))
		return false
	}
	if st, err := c.readState(); err == nil && st != nil {
		st.GuestLocale = currentGuestLocale().Locale
		st.GuestTimezone = guestTimezone()
		_ = c.saveState(st)
	}
	return true
}
