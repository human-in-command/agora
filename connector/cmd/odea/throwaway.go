package main

// On Windows, the welcome sheet and `odea aide` have the text of a message
// written in $env:TEMP\odea-<code>.txt, then `odea … --fichier` that path.
// The file stayed on disk with the text of the last message. agora deletes
// it after a successful send — never after a refusal, so that one can
// correct and resend — and only if it has exactly that form: nothing else
// than this throwaway file is erased.

import (
	"os"
	"path/filepath"
	"strings"
)

// throwawayFile: `chemin` is an ordinary file (Lstat: not a link) named
// odea-*.txt, placed directly in one of the `temporaires` (compared by
// os.SameFile, not by their spelling).
func throwawayFile(path string, temporaryOnes []string) bool {
	abs, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	if ok, _ := filepath.Match("odea-*.txt", strings.ToLower(filepath.Base(abs))); !ok {
		return false
	}
	st, err := os.Lstat(abs)
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	folder, err := os.Stat(filepath.Dir(abs))
	if err != nil {
		return false
	}
	for _, t := range temporaryOnes {
		if t == "" {
			continue
		}
		if dt, err := os.Stat(t); err == nil && os.SameFile(folder, dt) {
			return true
		}
	}
	return false
}

// tempDirs: $TEMP (the one the welcome sheet names under
// PowerShell) and the system's temporary folder.
func tempDirs() []string {
	return []string{os.Getenv("TEMP"), os.TempDir()}
}

// deleteThrowaway: after a successful send, the --fichier file if it is
// throwaway (throwawayFile); otherwise nothing.
func deleteThrowaway(path string) {
	if path != "" && throwawayFile(path, tempDirs()) {
		os.Remove(path)
	}
}
