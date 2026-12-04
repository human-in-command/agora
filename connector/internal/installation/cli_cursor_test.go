package installation

// Merge, idempotence, removal, other fields kept. Temporary files only —
// never the machine's cli-config.json.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agora/connector/internal/pyjson"
)

const fakeSecret = "jeton-factice-593"

// configWithSecret: a dummy cli-config.json. `authInfo` is not a real token;
// it serves to prove that it is neither displayed nor changed.
const configWithSecret = `{
  "authInfo": {"accessToken": "` + fakeSecret + `", "n": 9007199254740993},
  "approvalMode": "allowlist",
  "permissions": {"deny": ["Shell(rm)"], "allow": ["Shell(ls)", {"commande": "x"}, "Shell(agora-autre)"]},
  "version": 1
}
`

func TestCLIConfigPath(t *testing.T) {
	if g := CLIConfigPath(`C:\Users\clara`, "windows"); g != `C:\Users\clara\.cursor\cli-config.json` {
		t.Fatalf("windows : %s", g)
	}
	if g := CLIConfigPath("/home/clara", "linux"); g != "/home/clara/.cursor/cli-config.json" {
		t.Fatalf("linux : %s", g)
	}
	if g := CLIConfigPath("/home/clara", "darwin"); g != "/home/clara/.cursor/cli-config.json" {
		t.Fatalf("darwin : %s", g)
	}
}

func TestCLIPermission(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cli-config.json")
	saved := filepath.Join(dir, "sauvegardes")
	if err := os.WriteFile(path, []byte(configWithSecret), 0o640); err != nil {
		t.Fatal(err)
	}
	before := readRaw(t, path)

	l, err := MergeCLIPermission(path, saved)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(l, fakeSecret) {
		t.Fatal("la ligne de bilan contient le contenu du fichier")
	}
	if !strings.Contains(l, "Shell(agora) added") {
		t.Fatalf("ligne : %s", l)
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o640 {
		t.Fatalf("droits : %v", st.Mode().Perm())
	}
	root := loadConfig(t, path)
	if keys := root.Keys(); keys[0] != "authInfo" || keys[1] != "approvalMode" || keys[2] != "permissions" || keys[3] != "version" {
		t.Fatalf("ordre des champs : %v", keys)
	}
	perm := pyjson.Obj(root.Get("permissions"))
	if pc := perm.Keys(); pc[0] != "deny" || pc[1] != "allow" {
		t.Fatalf("ordre dans permissions : %v", pc)
	}
	allow := pyjson.List(perm.Get("allow"))
	if len(allow) != 4 || allow[0] != "Shell(ls)" || allow[3] != agoraShellPermission {
		t.Fatalf("allow : %v", allow)
	}
	if pyjson.Obj(allow[1]) == nil || pyjson.Obj(allow[1]).Get("commande") != "x" {
		t.Fatal("entrée non texte perdue")
	}
	auth := pyjson.Dumps(root.Get("authInfo"), -1)
	if !strings.Contains(auth, fakeSecret) || !strings.Contains(auth, "9007199254740993") {
		t.Fatalf("authInfo modifié : %s", auth)
	}
	if pyjson.Dumps(perm.Get("deny"), -1) != `["Shell(rm)"]` || root.Get("approvalMode") != "allowlist" || pyjson.Dumps(root.Get("version"), -1) != "1" {
		t.Fatal("un autre champ a changé")
	}
	if n := backupCount(t, saved); n != 1 {
		t.Fatalf("sauvegardes : %d", n)
	}
	if !strings.Contains(readRaw(t, firstBackup(t, saved)), fakeSecret) {
		t.Fatal("la sauvegarde n'est pas l'original")
	}

	// Idempotence: already present, not a byte rewritten.
	after := readRaw(t, path)
	st, _ := os.Stat(path)
	l2, err := MergeCLIPermission(path, saved)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(l2, "already in place") || strings.Contains(l2, fakeSecret) {
		t.Fatalf("ligne : %s", l2)
	}
	if readRaw(t, path) != after {
		t.Fatal("deuxième fusion : le fichier a été réécrit")
	}
	if st2, _ := os.Stat(path); !st2.ModTime().Equal(st.ModTime()) || st2.Mode().Perm() != 0o640 {
		t.Fatal("deuxième fusion : date ou droits changés")
	}
	if n := backupCount(t, saved); n != 1 {
		t.Fatalf("sauvegarde en trop : %d", n)
	}

	// Already present, even badly formatted: we do not rewrite.
	already := []byte("{\"authInfo\":{\"accessToken\":\"" + fakeSecret + "\"},\"permissions\":{\"allow\":[\"Shell(agora)\"]}}")
	if err := os.WriteFile(path, already, 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := MergeCLIPermission(path, saved); err != nil {
		t.Fatal(err)
	}
	if readRaw(t, path) != string(already) {
		t.Fatal("entrée déjà là : fichier réécrit")
	}

	// Removal: the other entries and the other fields remain.
	if err := os.WriteFile(path, []byte(before), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := MergeCLIPermission(path, saved); err != nil {
		t.Fatal(err)
	}
	lr, err := RemoveCLIPermission(path, saved)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(lr, fakeSecret) || !strings.Contains(lr, "Shell(agora) removed") {
		t.Fatalf("ligne : %s", lr)
	}
	root = loadConfig(t, path)
	allow = pyjson.List(pyjson.Obj(root.Get("permissions")).Get("allow"))
	if len(allow) != 3 || allow[0] != "Shell(ls)" || allow[2] != "Shell(agora-autre)" {
		t.Fatalf("après retrait : %v", allow)
	}
	if pyjson.Dumps(root.Get("authInfo"), -1) != pyjson.Dumps(load(t, configWithSecret).Get("authInfo"), -1) {
		t.Fatal("authInfo changé au retrait")
	}
	if root.Keys()[0] != "authInfo" || pyjson.Dumps(root.Get("version"), -1) != "1" {
		t.Fatal("ordre ou version perdu au retrait")
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o640 {
		t.Fatalf("droits après retrait : %v", st.Mode().Perm())
	}
	bytesList := readRaw(t, path)
	if _, err := RemoveCLIPermission(path, saved); err != nil {
		t.Fatal(err)
	}
	if readRaw(t, path) != bytesList {
		t.Fatal("retrait idempotent : fichier réécrit")
	}

	// Duplicates removed at once; the other entries remain.
	double := []byte(`{"authInfo":{"accessToken":"` + fakeSecret + `"},"permissions":{"allow":["Shell(agora)","Shell(ls)","Shell(agora)"]}}`)
	if err := os.WriteFile(path, double, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := RemoveCLIPermission(path, saved); err != nil {
		t.Fatal(err)
	}
	allow = pyjson.List(pyjson.Obj(loadConfig(t, path).Get("permissions")).Get("allow"))
	if len(allow) != 1 || allow[0] != "Shell(ls)" {
		t.Fatalf("doublons : %v", allow)
	}
}

func TestCLIPermissionCreationAndRefusal(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".cursor", "cli-config.json")
	saved := filepath.Join(dir, "sauvegardes")

	l, err := RemoveCLIPermission(path, saved)
	if err != nil || l != "" {
		t.Fatalf("retrait sans fichier : %v %q", err, l)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("retrait a créé le fichier")
	}

	l, err = MergeCLIPermission(path, saved)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(l, fakeSecret) || !strings.Contains(l, "added") {
		t.Fatalf("ligne : %s", l)
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
		t.Fatalf("droits du fichier créé : %v", st.Mode().Perm())
	}
	root := loadConfig(t, path)
	if root.Len() != 1 || !root.Has("permissions") {
		t.Fatalf("fichier créé : %v", root.Keys())
	}
	allow := pyjson.List(pyjson.Obj(root.Get("permissions")).Get("allow"))
	if len(allow) != 1 || allow[0] != agoraShellPermission {
		t.Fatalf("allow créé : %v", allow)
	}
	if _, err := MergeCLIPermission(path, saved); err != nil {
		t.Fatal(err)
	}

	// Only our entry: the removal leaves the list empty, not the field.
	if _, err := RemoveCLIPermission(path, saved); err != nil {
		t.Fatal(err)
	}
	allow = pyjson.List(pyjson.Obj(loadConfig(t, path).Get("permissions")).Get("allow"))
	if len(allow) != 0 {
		t.Fatalf("allow après retrait total : %v", allow)
	}

	// Unreadable, or field of the wrong type: nothing is written, and the
	// error does not quote the content.
	for _, body := range []string{`{pas du json "authInfo":"` + fakeSecret + `"}`, `{"permissions":"non"}`, `{"permissions":{"allow":{}}}`} {
		if err := os.WriteFile(path, []byte(body), 0o640); err != nil {
			t.Fatal(err)
		}
		_, err := MergeCLIPermission(path, saved)
		if err == nil {
			t.Fatalf("accepté : %s", body)
		}
		if strings.Contains(err.Error(), fakeSecret) || strings.Contains(err.Error(), "pas du json") {
			t.Fatalf("l'erreur cite le fichier : %v", err)
		}
		if readRaw(t, path) != body {
			t.Fatal("fichier illisible réécrit")
		}
		if _, err := RemoveCLIPermission(path, saved); err == nil && strings.HasPrefix(body, "{pas") {
			t.Fatal("retrait a accepté un fichier illisible")
		}
	}
}

// Malformed file: the step warns and returns no fatal error.
func TestMalformedCLIPermissionStep(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cli-config.json")
	saved := filepath.Join(dir, "sauvegardes")
	for _, body := range []string{
		`{pas du json "authInfo":"` + fakeSecret + `"}`,
		`{"permissions":"non","authInfo":{"accessToken":"` + fakeSecret + `"}}`,
		`{"permissions":{"allow":{}},"authInfo":{"accessToken":"` + fakeSecret + `"}}`,
	} {
		if err := os.WriteFile(path, []byte(body), 0o640); err != nil {
			t.Fatal(err)
		}
		for _, put := range []bool{true, false} {
			var l string
			var err error
			if put {
				l, err = MergeCLIPermission(path, saved)
			} else {
				l, err = RemoveCLIPermission(path, saved)
			}
			line, fatal := permissionFollowUp(l, err)
			if fatal != nil {
				t.Fatalf("poser %v : fatal %v", put, fatal)
			}
			if !strings.Contains(line, "permission cursor-agent:") || !strings.Contains(line, "add `Shell(agora)` manually") {
				t.Fatalf("poser %v : %s", put, line)
			}
			if strings.Contains(line, fakeSecret) || strings.Contains(line, "pas du json") {
				t.Fatalf("la ligne cite le fichier : %s", line)
			}
			if readRaw(t, path) != body {
				t.Fatal("fichier mal formé réécrit")
			}
		}
	}
}

func readRaw(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func loadConfig(t *testing.T, path string) *pyjson.Object {
	t.Helper()
	return load(t, readRaw(t, path))
}

func backupCount(t *testing.T, dir string) int {
	t.Helper()
	l, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	return len(l)
}

func firstBackup(t *testing.T, dir string) string {
	t.Helper()
	l, err := os.ReadDir(dir)
	if err != nil || len(l) == 0 {
		t.Fatal(err)
	}
	return filepath.Join(dir, l[0].Name())
}
