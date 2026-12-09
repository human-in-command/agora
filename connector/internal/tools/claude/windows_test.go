package claude

import (
	"os"
	"path/filepath"
	"testing"

	"agora/connector/internal/pyjson"
)

// Claude Code's registry on Windows carries `procStartFt` (FILETIME of
// GetProcessTimes), not `procStart`.
func TestRegistryStart(t *testing.T) {
	for raw, expected := range map[string]string{
		`{"pid":1,"procStart":"123"}`:                            "123",
		`{"pid":1,"procStartFt":"134041234567890123"}`:           "134041234567890123",
		`{"pid":1,"procStart":"9","procStartFt":"134041234567"}`: "9",
		`{"pid":1}`: "",
	} {
		v, err := pyjson.Load([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		if d := RegistryStart(pyjson.Obj(v)); d != expected {
			t.Errorf("%s : %q, attendu %q", raw, d, expected)
		}
	}
}

func TestExecutableWindows(t *testing.T) {
	for p, ok := range map[string]bool{
		`C:\Users\x\.local\bin\claude.exe`: true, `C:\npm\claude.CMD`: true, `C:\x\claude`: false, `C:\x\claude.ps1`: false,
	} {
		if ExecutableWindows(p) != ok {
			t.Errorf("%s : %v attendu", p, ok)
		}
	}
}

// The PermissionRequest hook set on Windows (CiterWindows) is recognized; another hook
// is not.
func TestPermissionHookPlacedWindows(t *testing.T) {
	for cmd, placed := range map[string]bool{
		`C:/Users/clara/.agora/bin/agora.exe cale claude permission`:         true,
		`"C:/Users/Clara M/.agora/bin/agora.exe" cale claude permission`:     true,
		`/home/alice/.agora/bin/agora cale claude permission`:                true,
		`C:/Users/clara/.agora/bin/agora.exe cale claude demarrer`:      false,
		`C:/Users/clara/.agora/bin/autre.exe cale claude permission --essai`: false,
	} {
		d := t.TempDir()
		body := `{"hooks":{"PermissionRequest":[{"hooks":[{"type":"command","command":` + pyjson.Dumps(cmd, -1) + `}]}]}}`
		if err := os.WriteFile(filepath.Join(d, "settings.json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if placedHook(d, "PermissionRequest", placedPermissionRe) != placed {
			t.Errorf("%s : posé=%v attendu", cmd, placed)
		}
	}
}

func TestWindowsEscapedGlob(t *testing.T) {
	if g := WindowsEscapedGlob(`C:\Users\a[1]*?\.claude`); g != `C:\Users\a[[]1][*][?]\.claude` {
		t.Fatalf("échappement : %s", g)
	}
	// The escaped form only matches the literal name (Match, POSIX rules here,
	// without "\" in the name).
	ok, err := filepath.Match(WindowsEscapedGlob(`a[1]*?`), `a[1]*?`)
	if err != nil || !ok {
		t.Fatalf("littéral non reconnu (%v)", err)
	}
	if ok, _ := filepath.Match(WindowsEscapedGlob(`a*`), `abc`); ok {
		t.Fatal("« * » échappé ne doit plus être un joker")
	}
}
