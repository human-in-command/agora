package hooks

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agora/connector/internal/pyjson"
)

// A case from the beta test — two hooks of the old client
// (`~/.local/share/agora/agora-hook`), among other hooks and settings, and
// the Go binary's hook shim already in place.
const settingsP52 = `{
  "model": "opus",
  "hooks": {
    "SessionStart": [
      {"hooks": [{"type": "command", "command": "/home/alice/.agora/bin/agora cale claude demarrer"}]},
      {"hooks": [{"type": "command", "command": "/home/alice/.local/share/agora/agora-hook SessionStart", "timeout": 5}]},
      {"hooks": [{"type": "command", "command": "/home/alice/bin/mon-hook"}]}
    ],
    "PreCompact": [
      {"hooks": [{"type": "command", "command": "/home/alice/.local/share/agora/agora-hook PreCompact"}]}
    ],
    "PreToolUse": [
      {"matcher": "Bash", "hooks": [
        {"type": "command", "command": "/home/alice/bin/garde-bash"},
        {"type": "command", "command": "AGORA_URL=http://192.0.2.10:7820 python3 /home/alice/.local/share/agora/agora-relay.py --once"}
      ]}
    ]
  },
  "permissions": {"allow": ["Bash(ls:*)"]}
}`

func TestOldHook(t *testing.T) {
	oldOnes := []string{
		"/home/alice/.local/share/agora/agora-hook SessionStart",
		"python3 ~/projects/perso/agora/clients/agora-hook",
		"AGORA_URL=x /usr/bin/Agora-relay",
	}
	for _, c := range oldOnes {
		if !IsOldAgora(c) {
			t.Errorf("%q devrait être un ancien hook d'Agora", c)
		}
	}
	guards := []string{
		"/home/alice/.agora/bin/agora cale claude demarrer", // the Go binary's hook shim
		"agora cale claude pause",                           // the hook shim through the PATH link
		"'/home/l l/.agora/bin/agora' cale zcode demarrer",
		"/home/alice/bin/mon-hook",
		"",
	}
	for _, c := range guards {
		if IsOldAgora(c) {
			t.Errorf("%q ne devrait pas être retiré", c)
		}
	}
}

func TestRemoveOldInMemory(t *testing.T) {
	r := load(t, settingsP52)
	ev := pyjson.Obj(r.Get("hooks"))
	removedList := RemoveIf(ev, IsOldAgora)
	if len(removedList) != 3 {
		t.Fatalf("3 entrées attendues, %d : %v", len(removedList), removedList)
	}
	expected := `{
  "model": "opus",
  "hooks": {
    "SessionStart": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "/home/alice/.agora/bin/agora cale claude demarrer"
          }
        ]
      },
      {
        "hooks": [
          {
            "type": "command",
            "command": "/home/alice/bin/mon-hook"
          }
        ]
      }
    ],
    "PreToolUse": [
      {
        "matcher": "Bash",
        "hooks": [
          {
            "type": "command",
            "command": "/home/alice/bin/garde-bash"
          }
        ]
      }
    ]
  },
  "permissions": {
    "allow": [
      "Bash(ls:*)"
    ]
  }
}`
	if got := pyjson.Dumps(r, 2); got != expected {
		t.Fatalf("réécriture inattendue :\n%s", got)
	}
}

func testFile(path string) ToolFile {
	return ToolFile{Name: "claude", Path: path, Factory: testEntry,
		Events: func(r *pyjson.Object, create bool) (*pyjson.Object, error) {
			return SubObject(r, "hooks", create, nil)
		}}
}

func TestRemoveOldOnFile(t *testing.T) {
	d := t.TempDir()
	path := filepath.Join(d, "settings.json")
	if err := os.WriteFile(path, []byte(settingsP52), 0o640); err != nil {
		t.Fatal(err)
	}
	f := testFile(path)
	seenSet, err := f.Old(IsOldAgora)
	if err != nil || len(seenSet) != 3 || !strings.Contains(seenSet[0], "agora-hook SessionStart") {
		t.Fatalf("Anciens : %v %v", seenSet, err)
	}
	// Nothing is written by reading.
	if b, _ := os.ReadFile(path); string(b) != settingsP52 {
		t.Fatal("Anciens a modifié le fichier")
	}
	l, err := f.RemoveOld(IsOldAgora, filepath.Join(d, "sauvegardes"))
	if err != nil || !strings.Contains(l, "3 entry(ies)") {
		t.Fatalf("RetirerAnciens : %q %v", l, err)
	}
	b, _ := os.ReadFile(path)
	if strings.Contains(string(b), "share/agora") || !strings.Contains(string(b), "mon-hook") ||
		!strings.Contains(string(b), "agora cale claude demarrer") {
		t.Fatalf("fichier réécrit inattendu :\n%s", b)
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o640 {
		t.Fatalf("mode changé : %v", st.Mode().Perm())
	}
	if s, _ := filepath.Glob(filepath.Join(d, "sauvegardes", "*")); len(s) != 1 {
		t.Fatalf("une sauvegarde attendue : %v", s)
	}
	// A second pass: nothing to remove, nothing written.
	if seenSet, _ := f.Old(IsOldAgora); len(seenSet) != 0 {
		t.Fatalf("encore des anciens : %v", seenSet)
	}
	l, err = f.RemoveOld(IsOldAgora, filepath.Join(d, "sauvegardes"))
	if err != nil || !strings.Contains(l, "nothing to remove") {
		t.Fatalf("seconde passe : %q %v", l, err)
	}
}

func TestRemoveOldUnreadable(t *testing.T) {
	d := t.TempDir()
	path := filepath.Join(d, "settings.json")
	os.WriteFile(path, []byte("{pas du json"), 0o600)
	f := testFile(path)
	if _, err := f.RemoveOld(IsOldAgora, d); err == nil {
		t.Fatal("un fichier illisible doit être refusé")
	}
	if b, _ := os.ReadFile(path); string(b) != "{pas du json" {
		t.Fatal("fichier illisible modifié")
	}
	// Missing: nothing.
	f = testFile(filepath.Join(d, "absent.json"))
	if seenSet, err := f.Old(IsOldAgora); err != nil || len(seenSet) != 0 {
		t.Fatalf("absent : %v %v", seenSet, err)
	}
}
