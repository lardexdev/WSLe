package main

// Interface language (English / Italian).
//
// Precedence, highest first:
//  1. WSLE_LANG environment variable (en|it, also en-US/it_IT forms)
//  2. Saved choice: wsle --lang en|it (persisted in state.json "lang")
//  3. Windows user locale (it_* -> Italian, anything else -> English);
//     on other systems the LANG/LC_ALL environment is used the same way
//  4. English
//
// The Arch guest follows the same effective language: en ->
// en_US.UTF-8, it -> it_IT.UTF-8, timezone from Windows (see
// locale.go). No saved choice on an Italian PC therefore means
// Italian interface and Italian guest, automatically.

import (
	"fmt"
	"os"
	"strings"
)

var currentLang = "en"

// L picks the string for the current interface language.
func L(en, it string) string {
	if currentLang == "it" {
		return it
	}
	return en
}

func normalizeLang(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, "_", "-")
	switch {
	case s == "it" || strings.HasPrefix(s, "it-"):
		return "it"
	case s == "en" || strings.HasPrefix(s, "en-"):
		return "en"
	}
	return ""
}

// detectLang resolves the interface language. saved is the persisted
// --lang choice (may be empty); osLocale is the platform locale name
// (may be empty). Pure function for tests.
func detectLang(envLang, saved, osLocale, posixLang string) string {
	if l := normalizeLang(envLang); l != "" {
		return l
	}
	if l := normalizeLang(saved); l != "" {
		return l
	}
	if l := normalizeLang(osLocale); l != "" {
		return l
	}
	if strings.HasPrefix(strings.ToLower(posixLang), "it") {
		return "it"
	}
	return "en"
}

func initLang(c *Config) {
	saved := ""
	if st, err := c.readState(); err == nil && st != nil {
		saved = st.Lang
	}
	posix := os.Getenv("LC_ALL")
	if posix == "" {
		posix = os.Getenv("LANG")
	}
	env := os.Getenv("WSLE_LANG")
	currentLang = detectLang(env, saved, platformLocale(), posix)
	switch {
	case normalizeLang(env) != "":
		currentLangSource = "env"
	case normalizeLang(saved) != "":
		currentLangSource = "saved"
	case normalizeLang(platformLocale()) != "" || strings.HasPrefix(strings.ToLower(posix), "it") || strings.HasPrefix(strings.ToLower(posix), "en"):
		currentLangSource = "system"
	default:
		currentLangSource = "default"
	}
}

// setLang persists the language choice and applies it immediately.
func setLang(c *Config, lang string) (int, error) {
	l := normalizeLang(lang)
	if l == "" {
		return 1, fmt.Errorf("%s", L(
			"unsupported language "+fmt.Sprintf("%q", lang)+": use wsle --lang en or wsle --lang it",
			"lingua non supportata "+fmt.Sprintf("%q", lang)+": usa wsle --lang en oppure wsle --lang it"))
	}
	st, err := c.readState()
	if err != nil || st == nil {
		st = &State{User: c.User, SSHPort: c.SSHPort}
	}
	st.Lang = l
	if err := c.saveState(st); err != nil {
		return 1, err
	}
	currentLang = l
	currentLangSource = "saved"
	if l == "it" {
		fmt.Println("Lingua: italiano (salvata). WSLE_LANG la sovrascrive per una sessione.")
	} else {
		fmt.Println("Language: English (saved). WSLE_LANG overrides it for one session.")
	}
	// The guest follows: apply now when Arch is running, otherwise
	// wsle --fix applies it (doctor/status flag the pending change).
	if c.installed() {
		if applyGuestLocaleNow(c) {
			fmt.Println(L("Arch guest locale updated to "+currentGuestLocale().Locale+".",
				"Locale del guest Arch aggiornata a "+currentGuestLocale().Locale+"."))
		} else {
			fmt.Println(L("Arch guest will follow ("+currentGuestLocale().Locale+") at the next wsle --fix.",
				"Il guest Arch seguirà ("+currentGuestLocale().Locale+") al prossimo wsle --fix."))
		}
	}
	return 0, nil
}

// confirmWord returns the confirmation word in the current language.
func confirmWord(en, it string) string { return L(en, it) }

// confirmIs accepts the confirmation word in either language, so old
// habits keep working after switching the interface language.
func confirmIs(input, en, it string) bool {
	input = strings.TrimSpace(input)
	return strings.EqualFold(input, en) || strings.EqualFold(input, it)
}
