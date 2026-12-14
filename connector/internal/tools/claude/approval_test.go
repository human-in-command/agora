package claude

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

// Approval of a directory at spawn time. Throwaway HOME and configuration
// directory, never the real ~/.claude.json, no claude is spawned.

// configBefore: the form Claude Code writes (JSON.stringify, 2 spaces, no final
// newline), with what a naive re-encoding would damage: floats (1e-7,
// 0.00001234), a big integer, escapes, non-ASCII.
const configBefore = `{
  "numStartups": 12,
  "userID": "abc",
  "tipsHistory": {
    "a": 1
  },
  "projects": {
    "/home/x/projects": {
      "allowedTools": [],
      "mcpServers": {},
      "hasTrustDialogAccepted": true,
      "lastCost": 0.00001234,
      "lastAPIDuration": 1e-7,
      "lastSessionId": "é \"q\" \\ \t\u001b"
    },
    "/home/x/projects/refuse": {
      "allowedTools": [],
      "hasTrustDialogAccepted": false,
      "exampleFiles": [
        "a.go"
      ]
    }
  },
  "grand": 123456789012345678901234567890,
  "oauthAccount": {
    "emailAddress": "x@y"
  }
}`

func writeConfig(t *testing.T, contents string) (string, string) {
	t.Helper()
	d := t.TempDir()
	t.Setenv("HOME", d)
	t.Setenv("USERPROFILE", d)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	f := filepath.Join(d, ".claude.json")
	if err := os.WriteFile(f, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	return d, f
}

func read(t *testing.T, f string) string {
	t.Helper()
	b, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func leftovers(t *testing.T, d string) []string {
	t.Helper()
	l, _ := filepath.Glob(filepath.Join(d, ".claude.json*"))
	var out []string
	for _, x := range l {
		if filepath.Base(x) != ".claude.json" {
			out = append(out, filepath.Base(x))
		}
	}
	return out
}

func TestApprovalWrittenStaysIdentical(t *testing.T) {
	d, f := writeConfig(t, configBefore)
	folder := filepath.Join(d, "depot")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	key, written, err := ApproveFolder(f, folder+"/")
	if err != nil || !written || key != folder {
		t.Fatalf("%q %v %v", key, written, err)
	}
	// only the new entry is added, at the end of `projects`
	expected := strings.Replace(configBefore, `        "a.go"
      ]
    }
  },`, `        "a.go"
      ]
    },
    "`+folder+`": {
      "hasTrustDialogAccepted": true
    }
  },`, 1)
	if got := read(t, f); got != expected {
		t.Errorf("fichier :\n%s\nattendu :\n%s", got, expected)
	}
	if st, _ := os.Stat(f); runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Errorf("permissions %v", st.Mode().Perm())
	}
	if r := leftovers(t, d); len(r) != 0 {
		t.Errorf("restes (temporaire ou verrou) : %v", r)
	}
	if !IsApproved(folder, Projects(f)) {
		t.Error("relu : pas approuvé")
	}

	// an entry at false becomes true in place, its other keys intact
	refused := "/home/x/projects/refuse"
	before := read(t, f)
	if _, written, err := ApproveFolder(f, refused); err != nil || !written {
		t.Fatalf("%v %v", written, err)
	}
	if got, want := read(t, f), strings.Replace(before, `"hasTrustDialogAccepted": false`, `"hasTrustDialogAccepted": true`, 1); got != want {
		t.Errorf("entrée à false :\n%s", got)
	}
}

func TestApprovalAlreadyDoneNotRewritten(t *testing.T) {
	_, f := writeConfig(t, configBefore)
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(f, old, old); err != nil {
		t.Fatal(err)
	}
	bf, _ := os.Stat(f)
	key, written, err := ApproveFolder(f, "/home/x/projects")
	if err != nil || written || key != "/home/x/projects" {
		t.Fatalf("%q %v %v", key, written, err)
	}
	ap, _ := os.Stat(f)
	if !ap.ModTime().Equal(bf.ModTime()) || !os.SameFile(bf, ap) || read(t, f) != configBefore {
		t.Error("fichier déjà approuvé réécrit")
	}
}

// The guard compares the CONTENT, no longer the bytes. A file with the same
// content but another form (4-space indentation) can be approved: the result is
// in Claude Code's format, with only the added key on top.
func TestApprovalOtherIndentationAccepted(t *testing.T) {
	four := strings.ReplaceAll(configBefore, "  ", "    ")
	d, f := writeConfig(t, four)
	folder := filepath.Join(d, "z")
	if _, written, err := ApproveFolder(f, folder); err != nil || !written {
		t.Fatalf("contenu équivalent refusé : %v %v", written, err)
	}
	expected := strings.Replace(configBefore, `        "a.go"
      ]
    }
  },`, `        "a.go"
      ]
    },
    "`+folder+`": {
      "hasTrustDialogAccepted": true
    }
  },`, 1)
	if got := read(t, f); got != expected {
		t.Errorf("fichier :\n%s", got)
	}
	if r := leftovers(t, d); len(r) != 0 {
		t.Errorf("restes : %v", r)
	}
}

// A third party rewrote the file with escaped accents (\uXXXX, including a
// surrogate pair): same content, different bytes.
func TestApprovalEscapedAccents(t *testing.T) {
	escaped := `{
  "numStartups": 3,
  "projects": {
    "/home/x/café": {
      "hasTrustDialogAccepted": true,
      "note": "été 😀 \u0001 à",
      "lastCost": 1.0
    }
  },
  "grand": 123456789012345678901234567890
}`
	d, f := writeConfig(t, escaped)
	folder := filepath.Join(d, "dépôt")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, written, err := ApproveFolder(f, folder); err != nil || !written {
		t.Fatalf("accents échappés refusés : %v %v", written, err)
	}
	expected := `{
  "numStartups": 3,
  "projects": {
    "/home/x/café": {
      "hasTrustDialogAccepted": true,
      "note": "été 😀 \u0001 à",
      "lastCost": 1.0
    },
    "` + folder + `": {
      "hasTrustDialogAccepted": true
    }
  },
  "grand": 123456789012345678901234567890
}`
	if got := read(t, f); got != expected {
		t.Errorf("fichier :\n%s\nattendu :\n%s", got, expected)
	}
	if st, _ := os.Stat(f); runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Errorf("permissions %v", st.Mode().Perm())
	}
	if r := leftovers(t, d); len(r) != 0 {
		t.Errorf("restes : %v", r)
	}
	if !IsApproved(folder, Projects(f)) {
		t.Error("relu : pas approuvé")
	}
	// already approved (other form included): nothing is rewritten
	before := read(t, f)
	if _, written, err := ApproveFolder(f, folder); err != nil || written || read(t, f) != before {
		t.Errorf("deuxième appel : %v %v", written, err)
	}
}

// Negative proof: what cannot be rewritten without losing something, or is not
// an object, stays refused, with the file intact.
func TestApprovalRefusedLossyOrUnreadable(t *testing.T) {
	cases := map[string]string{
		"tableau":              `[1, 2]`,
		"illisible":            `{"projects": {`,
		"vide":                 ``,
		"deux valeurs":         `{} {}`,
		"projects pas objet":   `{"projects": [1]}`,
		"entrée pas objet":     `{"projects": {"@DOSSIER@": 3}}`,
		"substitut seul":       `{"a": "\ud83d", "projects": {}}`,
		"substitut bas seul":   `{"a": "\ude00", "projects": {}}`,
		"substitut haut + a":   `{"a": "\ud83dx", "projects": {}}`,
		"UTF-8 invalide":       "{\"a\": \"\xff\", \"projects\": {}}",
		"clé à substitut seul": `{"\ud83d": 1, "projects": {}}`,
	}
	for name, contents := range cases {
		t.Run(name, func(t *testing.T) {
			d, f := writeConfig(t, "")
			folder := filepath.Join(d, "z")
			contents = strings.ReplaceAll(contents, "@DOSSIER@", folder)
			if err := os.WriteFile(f, []byte(contents), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, written, err := ApproveFolder(f, folder); err == nil || written {
				t.Fatalf("écrit malgré un contenu refusable : %v %v", written, err)
			}
			if read(t, f) != contents || len(leftovers(t, d)) != 0 {
				t.Error("fichier touché")
			}
		})
	}
}

// The content comparison itself: exact on numbers (text as read), key order and
// types.
func TestSameContents(t *testing.T) {
	load := func(s string) any {
		v, err := pyjson.Load([]byte(s))
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	equalOnes := [][2]string{
		{`{"a": [1, {"b": null}], "c": "é"}`, `{"a":[1,{"b":null}],"c":"é"}`},
		{`{}`, "{ \n}"},
	}
	for _, p := range equalOnes {
		if !sameContents(load(p[0]), load(p[1])) {
			t.Errorf("devraient être égaux : %s / %s", p[0], p[1])
		}
	}
	different := [][2]string{
		{`{"a": 1}`, `{"a": 1.0}`},
		{`{"a": 1}`, `{"a": true}`},
		{`{"a": 1, "b": 2}`, `{"b": 2, "a": 1}`},
		{`{"a": 1}`, `{"a": 1, "b": 2}`},
		{`{"a": [1, 2]}`, `{"a": [2, 1]}`},
		{`{"a": "x"}`, `{"a": "y"}`},
		{`{"a": null}`, `{"a": 0}`},
		{`{"a": {}}`, `{"a": []}`},
	}
	for _, p := range different {
		if sameContents(load(p[0]), load(p[1])) {
			t.Errorf("devraient différer : %s / %s", p[0], p[1])
		}
	}
}

func TestConfigFile(t *testing.T) {
	d := t.TempDir()
	home := filepath.Join(d, "home")
	conf := filepath.Join(d, "conf")
	_ = os.MkdirAll(conf, 0o755)
	env := []string{"HOME=" + home, "USERPROFILE=" + home}
	if got := ConfigFile(env); got != filepath.Join(home, ".claude.json") {
		t.Errorf("défaut : %s", got)
	}
	env = append(env, "CLAUDE_CONFIG_DIR="+conf)
	if got := ConfigFile(env); got != filepath.Join(conf, ".claude.json") {
		t.Errorf("CLAUDE_CONFIG_DIR : %s", got)
	}
	_ = os.WriteFile(filepath.Join(conf, ".config.json"), []byte("{}"), 0o600)
	if got := ConfigFile(env); got != filepath.Join(conf, ".config.json") {
		t.Errorf("ancien emplacement : %s", got)
	}
}

func newLauncher(t *testing.T) *Claude {
	t.Helper()
	c := trialCheckedRepo(&Claude{machine: &simulatedMachine{liveOnes: map[int]bool{}}, root: t.TempDir(), stateDir: t.TempDir(),
		readings: map[string]*reading{}, launchedList: map[string]*launchedConversation{}})
	t.Cleanup(c.stopWatches)
	return c
}

// trialCheckedRepo: each test directory is its own git repository, ticked in
// Agora (checked_repo_test.go tests the refusal).
func trialCheckedRepo(c *Claude) *Claude {
	c.gitRoot = func(d string) string { return d }
	c.checked = func(string) bool { return true }
	return c
}

func launching(folder string) contract.Launch {
	return contract.Launch{Folder: folder, Name: "n", Instruction: "Accueil", Permission: "bypassPermissions",
		Binary: "/nulle/part/claude"}
}

// The spawn approves BEFORE `claude --bg` (the missing binary then fails: the
// approval is already set, and no claude runs).
func TestLaunchApprovesFirst(t *testing.T) {
	d, f := writeConfig(t, configBefore)
	folder := filepath.Join(d, "depot")
	_ = os.Mkdir(folder, 0o755)
	var journal []string
	var pauses []time.Duration
	before := pause
	pause = func(d time.Duration) { pauses = append(pauses, d) }
	defer func() { pause = before }()
	c := newLauncher(t)
	c.Journal = func(s string) { journal = append(journal, s) }
	_, err := c.Launch(launching(folder))
	if err == nil || !strings.Contains(err.Error(), "FileNotFoundError") {
		t.Fatalf("attendu l'échec du binaire absent, après l'approbation : %v", err)
	}
	if !IsApproved(folder, Projects(f)) {
		t.Error("pas approuvé avant le lancement")
	}
	if len(journal) != 1 || !strings.Contains(journal[0], "folder approved for Claude Code: "+folder) {
		t.Errorf("journal : %v", journal)
	}
	// the new trust gives the daemon time to re-read it.
	if len(pauses) != 1 || pauses[0] != trustRereadDelay {
		t.Errorf("pause après l'écriture : %v", pauses)
	}
	if got, err := c.approveForLaunch(folder, os.Environ()); err != nil || got != "" {
		t.Errorf("déjà approuvé : %q %v", got, err)
	}
	if len(pauses) != 1 {
		t.Errorf("déjà approuvé : pas de pause attendue, %v", pauses)
	}
}

// Write failure → spawn failure, with the cause; the binary is not reached.
func TestLaunchWriteFailure(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("dossier en lecture seule : Unix, non root")
	}
	d, f := writeConfig(t, configBefore)
	folder := filepath.Join(d, "depot")
	_ = os.Mkdir(folder, 0o755)
	if err := os.Chmod(d, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(d, 0o700)
	_, err := newLauncher(t).Launch(launching(folder))
	var e *contract.Failure
	if err == nil || !errors.As(err, &e) || !strings.Contains(err.Error(), "cannot approve folder for Claude Code") ||
		strings.Contains(err.Error(), "FileNotFoundError") {
		t.Fatalf("attendu l'échec de l'approbation avant le binaire : %v", err)
	}
	if read(t, f) != configBefore {
		t.Error("fichier modifié")
	}
	// file absent: clear failure, nothing created
	_ = os.Chmod(d, 0o700)
	_ = os.Remove(f)
	if _, err := newLauncher(t).Launch(launching(folder)); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("fichier absent : %v", err)
	}
	if _, e := os.Stat(f); e == nil {
		t.Error("fichier créé")
	}
}
