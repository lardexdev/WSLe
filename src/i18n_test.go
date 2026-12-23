package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestDetectLangPrecedence(t *testing.T) {
	cases := []struct {
		env, saved, osLocale, posix, want string
	}{
		{"en", "it", "it-IT", "it_IT.UTF-8", "en"}, // WSLE_LANG wins
		{"it", "en", "en-US", "", "it"},
		{"", "it", "en-US", "", "it"}, // saved --lang wins over locale
		{"", "en", "it-IT", "", "en"},
		{"", "", "it-IT", "", "it"}, // Windows locale
		{"", "", "en-GB", "", "en"},
		{"", "", "fr-FR", "", "en"}, // anything else -> English
		{"", "", "", "it_IT.UTF-8", "it"},
		{"", "", "", "C.UTF-8", "en"},
		{"en-US", "", "", "", "en"},
		{"it_IT", "", "", "", "it"},
		{"bogus", "it", "", "", "it"}, // invalid env falls through
	}
	for _, tc := range cases {
		if got := detectLang(tc.env, tc.saved, tc.osLocale, tc.posix); got != tc.want {
			t.Errorf("detectLang(%q,%q,%q,%q) = %q, want %q",
				tc.env, tc.saved, tc.osLocale, tc.posix, got, tc.want)
		}
	}
}

func TestConfirmAliases(t *testing.T) {
	for _, in := range []string{"INSTALL", "INSTALLA", "install", "Installa", " INSTALL "} {
		if !confirmIs(in, "INSTALL", "INSTALLA") {
			t.Errorf("confirmIs(%q) = false", in)
		}
	}
	if confirmIs("yes", "INSTALL", "INSTALLA") {
		t.Error("confirmIs(yes) should be false")
	}
	if !confirmIs("ELIMINA", "DELETE", "ELIMINA") || !confirmIs("delete", "DELETE", "ELIMINA") {
		t.Error("DELETE/ELIMINA aliases broken")
	}
	if !confirmIs("RIPRISTINA", "RESTORE", "RIPRISTINA") || !confirmIs("restore", "RESTORE", "RIPRISTINA") {
		t.Error("RESTORE/RIPRISTINA aliases broken")
	}
}

func TestPathValueLogic(t *testing.T) {
	v, changed := addToPathValue(`C:\Windows;C:\Tools`, `C:\WSLe`)
	if !changed || v != `C:\Windows;C:\Tools;C:\WSLe` {
		t.Errorf("add: %q %v", v, changed)
	}
	if _, changed := addToPathValue(v, `c:\wsle`); changed {
		t.Error("add must be idempotent (case-insensitive)")
	}
	v, changed = removeFromPathValue(v, `C:\WSLe`)
	if !changed || v != `C:\Windows;C:\Tools` {
		t.Errorf("remove: %q %v", v, changed)
	}
	if _, changed := removeFromPathValue(v, `C:\WSLe`); changed {
		t.Error("remove must be idempotent")
	}
	if v, changed := addToPathValue("", `C:\WSLe`); !changed || v != `C:\WSLe` {
		t.Errorf("add to empty: %q %v", v, changed)
	}
}

// TestI18nStringPairs scans this package and the setup subpackage:
// every L(en, it) pair must have both sides non-empty and, when it
// is prose, actually translated; user-facing print/error literals
// outside L() must be on the small allowlist (product names,
// technical keys, guest scripts, POSIX 9P errors, bilingual
// branches). English is the default, Italian the translation.
func TestI18nStringPairs(t *testing.T) {
	allow := []string{
		"WSLe Setup", "WSLe daemon:", "PID QEMU:", "ISO Arch:",
		"Press Enter", "Premi Invio", "Language: English", "Lingua: italiano",
		"permission denied", "invalid argument", "not a directory",
		"memory=%s", "HTTP %d for", "wsle --usb list",
		"#!/bin/bash", "# Copy & paste", "# WSLe system adaptation",
		"mkdir -p", // guest setup scripts, not interface text
	}
	for _, dir := range []string{".", "setup"} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			name := e.Name()
			if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			path := filepath.Join(dir, name)
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			type span struct{ lo, hi token.Pos }
			var lspans []span
			ast.Inspect(f, func(n ast.Node) bool {
				ce, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				id, ok := ce.Fun.(*ast.Ident)
				if !ok || id.Name != "L" {
					return true
				}
				lspans = append(lspans, span{ce.Pos(), ce.End()})
				if len(ce.Args) != 2 {
					t.Errorf("%s:%d L() with %d args", path, fset.Position(ce.Pos()).Line, len(ce.Args))
					return true
				}
				en, ok1 := i18nLitStr(ce.Args[0])
				it, ok2 := i18nLitStr(ce.Args[1])
				if ok1 && ok2 {
					if strings.TrimSpace(en) == "" || strings.TrimSpace(it) == "" {
						t.Errorf("%s:%d empty L() side en=%q it=%q", path, fset.Position(ce.Pos()).Line, en, it)
					}
					if en == it && i18nProse(en) && !strings.Contains(en, "WSL Enhanced") && !strings.Contains(en, "[info] RAM") {
						t.Errorf("%s:%d untranslated L() pair %q", path, fset.Position(ce.Pos()).Line, en)
					}
				}
				return true
			})
			inL := func(p token.Pos) bool {
				for _, s := range lspans {
					if p >= s.lo && p <= s.hi {
						return true
					}
				}
				return false
			}
			ast.Inspect(f, func(n ast.Node) bool {
				ce, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				callName := ""
				switch fn := ce.Fun.(type) {
				case *ast.SelectorExpr:
					callName = fn.Sel.Name
				case *ast.Ident:
					callName = fn.Name
				}
				switch callName {
				case "Print", "Println", "Printf", "Fprint", "Fprintln", "Fprintf", "Errorf", "promptLine", "promptYes":
					for _, a := range ce.Args {
						if inL(a.Pos()) {
							continue
						}
						s, ok := i18nLitStr(a)
						if !ok || !i18nProse(s) {
							continue
						}
						allowed := false
						for _, sub := range allow {
							if strings.Contains(s, sub) {
								allowed = true
							}
						}
						if !allowed {
							t.Errorf("%s:%d user-facing literal outside L(): %q", path, fset.Position(ce.Pos()).Line, s)
						}
					}
				}
				return true
			})
		}
	}
}

func i18nLitStr(e ast.Expr) (string, bool) {
	switch v := e.(type) {
	case *ast.BasicLit:
		if v.Kind == token.STRING {
			s, err := strconv.Unquote(v.Value)
			return s, err == nil
		}
	case *ast.BinaryExpr:
		if v.Op == token.ADD {
			a, ok1 := i18nLitStr(v.X)
			b, ok2 := i18nLitStr(v.Y)
			if ok1 && ok2 {
				return a + b, true
			}
		}
	}
	return "", false
}

func i18nProse(s string) bool {
	words := 0
	for _, w := range strings.FieldsFunc(s, func(r rune) bool {
		return !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r > 127)
	}) {
		if len([]rune(w)) >= 3 {
			words++
		}
	}
	return words >= 2 && strings.Contains(s, " ")
}
