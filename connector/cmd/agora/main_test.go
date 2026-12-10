package main

import (
	"strings"
	"testing"

	"agora/connector/internal/grammar"
	"agora/connector/internal/version"
)

// Witnesses recorded in Python: bytes.decode("utf-8", "replace").
func TestDecodeReplaceLikePython(t *testing.T) {
	for raw, expected := range map[string]string{
		"été":           "été",
		"a\xffb":        "a�b",
		"\xe2\x82A":     "�A",
		"\xff\xfe":      "��",
		"\xed\xa0\x80":  "���",
		"\xf0\x9f\x98":  "�",
		"\xc3":          "�",
		"x\xf4\x90\x80": "x���",
	} {
		if r := decodeReplace([]byte(raw)); r != expected {
			t.Errorf("%q → %q, attendu %q", raw, r, expected)
		}
	}
}

// An exceeded limit is refused by the command itself, before any connection
// — without a machine (nil), a send would panic.
func TestLimitRefusedBeforeSend(t *testing.T) {
	var output, errs strings.Builder
	code := command(nil, []string{"decide", "35", strings.Repeat("d", 501)}, nil, &output, &errs)
	if code != grammar.USAGE {
		t.Fatalf("code %d, output %q", code, output.String())
	}
	if output.String() != "usage: <text>: 500 characters at most (got 501) → agora help decide\n" {
		t.Errorf("output %q", output.String())
	}
}

// The command's paths are those of its current folder (the connector runs
// elsewhere) — `--vers` of `piece`, the file of `joindre`.
func TestCommandPaths(t *testing.T) {
	args := map[string]any{"thread": int64(88), "path": "docs/rapport.docx"}
	commandPaths("attach", args, "/home/x/depot")
	if args["path"] != "/home/x/depot/docs/rapport.docx" {
		t.Errorf("joindre : %v", args["path"])
	}
	args = map[string]any{"path": "/tmp/a.png"}
	commandPaths("attach", args, "/home/x/depot")
	if args["path"] != "/tmp/a.png" {
		t.Errorf("absolu : %v", args["path"])
	}
	args = map[string]any{"file": "maquettes/a.png"}
	commandPaths("block", args, "/home/x/depot")
	if args["file"] != "/home/x/depot/maquettes/a.png" {
		t.Errorf("bloc --fichier : %v", args["file"])
	}
	args = map[string]any{"to": "pieces/"}
	commandPaths("attachment", args, "/home/x/depot")
	if args["to"] != "/home/x/depot/pieces/" {
		t.Errorf("piece : %v", args["to"])
	}
	args = map[string]any{"path": "a.png"}
	commandPaths("write", args, "/home/x/depot")
	if args["path"] != "a.png" {
		t.Errorf("autre commande touchée : %v", args["path"])
	}
}

// On Windows, the help of a command that takes text shows the --file form
// (PowerShell 5.1 loses accents in a pipe); elsewhere, nothing.
func TestWindowsHelpAddendum(t *testing.T) {
	g, err := grammar.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	c := helpAddendum("windows", g.Command("request"))
	if !strings.Contains(c, "\nSet-Content -Encoding UTF8 -Path $env:TEMP\\agora-<code>.txt -Value @'\n") ||
		!strings.Contains(c, "\n'@\nagora request … --file $env:TEMP\\agora-<code>.txt\n") {
		t.Errorf("request: %q", c)
	}
	if c := helpAddendum("windows", g.Command("write")); !strings.Contains(c, "\nagora write … --text-file $env:TEMP\\agora-<code>.txt\n") {
		t.Errorf("write: %q", c)
	}
	if !strings.Contains(helpAddendum("windows", nil), "--file <path>") {
		t.Error("the list of commands: no reminder")
	}
	for _, x := range []struct{ goos, name string }{{"linux", "request"}, {"darwin", "request"}, {"windows", "block"}, {"windows", "doc"}, {"windows", "read"}} {
		if c := helpAddendum(x.goos, g.Command(x.name)); c != "" {
			t.Errorf("%s %s: %q", x.goos, x.name, c)
		}
	}
}

// `agora help install` (and the other system subcommands) answers without
// going through the service — it would be "unknown command", although
// `install` appears in `agora help`.
func TestSystemHelp(t *testing.T) {
	for _, c := range []string{"install", "enroll", "uninstall", "update", "off", "on", "state", "version", "connector", "shim", "wait"} {
		var output, errs strings.Builder
		code := launch(nil, []string{"help", c}, nil, &output, &errs)
		if code != grammar.OK || !strings.Contains(output.String(), "agora "+c) {
			t.Errorf("help %s: %d %q", c, code, output.String())
		}
	}
	var output strings.Builder
	launch(nil, []string{"help", "install"}, nil, &output, &output)
	for _, pattern := range []string{"https://agora.example.com", "tools.<tool>.binary", "former Agora installation", "\"Reconnect\" on that machine's card"} {
		if !strings.Contains(output.String(), pattern) {
			t.Errorf("help install: %q missing", pattern)
		}
	}
}

// The options of the system subcommands have an English name; the French one
// is still accepted and means the same.
func TestSystemOptionsBothWays(t *testing.T) {
	type known struct{ values, flags []string }
	install := known{[]string{"code", "account", "url", "machine"}, []string{"text", "yes", "review"}}
	update := known{[]string{"url"}, []string{"check", "force", "after-shutdown"}}
	for _, c := range []struct {
		argv                  []string
		known                 known
		wantValue, wantOption string
	}{
		{[]string{"--compte", "ID"}, install, "account", ""},
		{[]string{"--account=ID"}, install, "account", ""},
		{[]string{"--texte"}, install, "", "text"},
		{[]string{"--oui"}, install, "", "yes"},
		{[]string{"--revoir"}, install, "", "review"},
		{[]string{"--remplacer"}, known{install.values, []string{"replace"}}, "", "replace"},
		{[]string{"--tout"}, known{nil, []string{"all"}}, "", "all"},
		{[]string{"--verifier"}, update, "", "check"},
		{[]string{"--forcer"}, update, "", "force"},
		{[]string{"--apres-arret"}, update, "", "after-shutdown"},
	} {
		v, d, err := lineOptions(c.argv, c.known.values, c.known.flags)
		if err != nil {
			t.Errorf("%q: %v", c.argv, err)
			continue
		}
		if len(v)+len(d) != 1 {
			t.Errorf("%q: %v %v (one option expected)", c.argv, v, d)
			continue
		}
		if c.wantValue != "" && v[c.wantValue] != "ID" {
			t.Errorf("%q: %v", c.argv, v)
		}
		if c.wantOption != "" && !d[c.wantOption] {
			t.Errorf("%q: %v", c.argv, d)
		}
	}
	if _, _, err := lineOptions([]string{"--compte", "ID"}, nil, nil); err == nil {
		t.Error("--compte accepted by a call that has no account option")
	}
	// The same French name, two English ones: resolved among the call's.
	if englishOption("verifier", "number") != "number" || englishOption("verifier", "check") != "check" ||
		englishOption("verifier", "autre") != "verifier" || englishOption("url", "url") != "url" {
		t.Error("the former name is not resolved against the known ones")
	}
	// `version` prints the number alone under either name.
	for _, name := range []string{"--number", "--verifier"} {
		var output strings.Builder
		if code := launch(nil, []string{"version", name}, nil, &output, &output); code != grammar.OK || output.String() != version.Version+"\n" {
			t.Errorf("version %s: %d %q", name, code, output.String())
		}
	}
	en, fr := readOptions([]string{"--once", "--detect", "--measure-local", "--with-agora"}),
		readOptions([]string{"--une-fois", "--detecter", "--mesurer-local", "--avec-agora"})
	if en != fr || !en.one || !en.detect || !en.measureLocal || !en.withAgora || fr.unknownOne != "" {
		t.Errorf("connector options: %+v / %+v", en, fr)
	}
}

// `--version` and `-v` are aliases for `version` and print the exact same line.
func TestVersionFlags(t *testing.T) {
	want := version.Text() + "\n"
	for _, flag := range []string{"version", "--version", "-v"} {
		var out, errs strings.Builder
		code := launch(nil, []string{flag}, nil, &out, &errs)
		if code != grammar.OK {
			t.Errorf("%s: exit code %d, want %d", flag, code, grammar.OK)
		}
		if out.String() != want {
			t.Errorf("%s: output %q, want %q", flag, out.String(), want)
		}
		if errs.Len() != 0 {
			t.Errorf("%s: unexpected stderr %q", flag, errs.String())
		}
	}
}
