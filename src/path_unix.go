//go:build !windows

package main

// Unix test doubles for the Windows PATH behavior. The real registry
// code lives in path_windows.go; here the decision logic runs against
// a simulated PATH value so it can be unit-tested on Linux.

import (
	"fmt"
	"os"
)

func setupPath() (int, error) {
	return 1, fmt.Errorf("%s", L(
		"--setup-path is for Windows (user PATH in HKCU): here, add the wsle folder to your shell PATH",
		"--setup-path è per Windows (PATH utente HKCU): qui aggiungi la cartella di wsle al PATH della shell"))
}

func removePath() (int, error) {
	return 1, fmt.Errorf("%s", L(
		"--remove-path is for Windows (user/system PATH in the registry)",
		"--remove-path è per Windows (PATH utente/di sistema nel registro)"))
}

// ensureAdminPath simulates the elevated-launch behavior for tests:
// WSLE_TEST_ELEVATED=1 plus WSLE_TEST_SYSTEM_PATH as the current
// system PATH value. Prints the same localized message as Windows
// (marked as simulated) and reports whether it would have added.
func ensureAdminPath() bool {
	if !isElevated() {
		return false
	}
	dir := exeDir()
	if dir == "" {
		return false
	}
	_, changed := addToPathValue(os.Getenv("WSLE_TEST_SYSTEM_PATH"), dir)
	if !changed {
		return false
	}
	fmt.Println(L(
		"WSLe (administrator): added "+dir+" to the system PATH. [simulated on Unix]",
		"WSLe (amministratore): aggiunto "+dir+" al PATH di sistema. [simulato su Unix]"))
	fmt.Println(L(
		"Open a NEW terminal and type wsle from anywhere. Terminals already open must be reopened.",
		"Apri un NUOVO terminale e digita wsle da qualsiasi cartella. I terminali già aperti vanno riaperti."))
	return true
}
