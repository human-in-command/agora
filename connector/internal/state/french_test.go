package state

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCountFrench(t *testing.T) {
	home := t.TempDir()
	paths := For(home, "linux")
	// Never creates the folder of the machine.
	CountFrench(paths.French, []string{"ecrire"})
	if _, err := os.Stat(paths.Folder); !os.IsNotExist(err) {
		t.Fatalf("folder created: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(paths.French), 0o700); err != nil {
		t.Fatal(err)
	}
	CountFrench(paths.French, nil)
	if _, err := os.Stat(paths.French); !os.IsNotExist(err) {
		t.Fatalf("file written without a word: %v", err)
	}
	CountFrench(paths.French, []string{"ecrire", "--repond"})
	CountFrench(paths.French, []string{"ecrire"})
	u := ReadFrenchUse(paths.French)
	if u.Total != 3 || u.Words["ecrire"] != 2 || u.Words["--repond"] != 1 || u.Since.IsZero() || u.Last.Before(u.Since) {
		t.Errorf("%+v", u)
	}
}
