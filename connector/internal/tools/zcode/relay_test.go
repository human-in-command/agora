package zcode

// the detached relay, for real — real subprocesses (sh, cat, sleep) as engine, a
// real Unix socket, the real Plug opposite. Linux only (Unix socket and /proc);
// elsewhere the relay is not set up and these tests have nothing to test.

import (
	"testing"
)

// The relay arguments: the three files, the engine argv after "--", the clean
// refusals, the default log.
func TestReadRelayArgs(t *testing.T) {
	o, engine, err := readRelayArgs([]string{"--socket", "/a/s.sock", "--erreurs", "/a/s.err",
		"--journal", "/a/s.log", "--", "/bin/echo", "x"})
	if err != nil || o.socket != "/a/s.sock" || o.errs != "/a/s.err" || o.journal != "/a/s.log" {
		t.Fatalf("arguments : %+v %v %v", o, engine, err)
	}
	if len(engine) != 2 || engine[0] != "/bin/echo" {
		t.Fatalf("argv du moteur : %v", engine)
	}
	if o2, _, err := readRelayArgs([]string{"--erreurs", "/a/s.err", "--", "/bin/echo"}); err == nil {
		t.Fatalf("sans socket : refusé (%+v)", o2)
	}
	if o3, _, err := readRelayArgs([]string{"--socket", "/a/s.sock", "--erreurs", "/a/s.err", "inconnu"}); err == nil {
		t.Fatalf("argument inconnu : refusé (%+v)", o3)
	}
	o4, _, _ := readRelayArgs([]string{"--socket", "/a/s.sock", "--erreurs", "/a/s.err", "--", "/bin/echo"})
	if o4.journal != "/a/s.relais.log" {
		t.Fatalf("journal par défaut : %s", o4.journal)
	}
}

// shortHash: short enough for a Unix socket address (~108), stable, distinct from
// another directory.
func TestShortHash(t *testing.T) {
	a, b := shortHash("/un/long/dossier/de/travail"), shortHash("/un/autre/dossier")
	if len(a) > 32 || a == b {
		t.Fatalf("hash court : %q %q", a, b)
	}
	if shortHash("/un/long/dossier/de/travail") != a {
		t.Fatal("stable")
	}
}

// --first-line: the file the relay writes to the engine itself, as it starts.
func TestReadRelayArgsFirstLine(t *testing.T) {
	o, _, err := readRelayArgs([]string{"--socket", "/a/s.sock", "--erreurs", "/a/s.err", "--first-line", "/a/p.prompt", "--", "/bin/echo"})
	if err != nil || o.firstLine != "/a/p.prompt" {
		t.Fatalf("%+v %v", o, err)
	}
	if _, _, err := readRelayArgs([]string{"--socket", "/a/s.sock", "--erreurs", "/a/s.err", "--first-line"}); err == nil {
		t.Fatal("a missing path is refused")
	}
}
