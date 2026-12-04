package main

import (
	"errors"
	"strings"
	"testing"
)

// "service restarted" only if the new version answers.
func TestRestartLine(t *testing.T) {
	l, ok := restartLine("0.1.39", "0.1.39", true, "windows")
	if !ok || l != "service restarted on the new version (0.1.39 answers on the socket)" {
		t.Errorf("answers: %q %v", l, ok)
	}
	l, ok = restartLine("0.1.39", "0.1.36", true, "windows")
	if ok || l != "service NOT restarted on the new version: the connector that answers is on 0.1.36"+
		" (0.1.39 expected) → schtasks /End /TN Agora, then schtasks /Run /TN Agora; log: ~/.agora/journal/agora.log" {
		t.Errorf("older: %q %v", l, ok)
	}
	l, ok = restartLine("0.1.39", "", false, "windows")
	if ok || l != "service NOT restarted: connector absent, no socket answers"+
		" → schtasks /Run /TN Agora; log: ~/.agora/journal/agora.log" {
		t.Errorf("absent: %q %v", l, ok)
	}
	l, ok = restartLine("0.1.39", "", false, "linux")
	if ok || !strings.HasSuffix(l, "→ systemctl --user restart agora.service; log: journalctl --user -u agora.service") {
		t.Errorf("absent, linux: %q", l)
	}
	// A socket that answers without a version (before 0.1.40, "connector
	// 1") is neither the new version nor an absence.
	l, ok = restartLine("0.1.40", "", true, "windows")
	if ok || l != "service NOT restarted on the new version: the connector that answers does not say its version (before 0.1.40)"+
		" (0.1.40 expected) → schtasks /End /TN Agora, then schtasks /Run /TN Agora; log: ~/.agora/journal/agora.log" {
		t.Errorf("without version: %q %v", l, ok)
	}
	if l, _ := restartLine("0.1.39", "", false, "darwin"); !strings.Contains(l, "launchctl kickstart -k gui/$(id -u)/org.agora.poste") {
		t.Errorf("absent, macOS: %q", l)
	}
}

// `agora state` says "connector absent".
func TestConnectorMissingLine(t *testing.T) {
	err := errors.New("no socket")
	if l := connectorMissingLine(`C:\u\.agora\run\agora.sock`, err, false, 0, "windows"); l !=
		`connector: ABSENT — no connector runs on this machine (socket C:\u\.agora\run\agora.sock: no socket)`+
			" → schtasks /Run /TN Agora; log: ~/.agora/journal/agora.log" {
		t.Errorf("free lock: %q", l)
	}
	if l := connectorMissingLine("/s", err, true, 38612, "windows"); l !=
		"connector: ABSENT in fact — process 38612 holds the connector's lock but its socket does not answer"+
			" (socket /s: no socket) → schtasks /End /TN Agora, then schtasks /Run /TN Agora; log: ~/.agora/journal/agora.log" {
		t.Errorf("held lock: %q", l)
	}
	if l := connectorMissingLine("/s", err, true, 0, "linux"); !strings.Contains(l, "— a process holds the connector's lock") {
		t.Errorf("held lock, unreadable pid: %q", l)
	}
}

// The instance that stops on the lock says whether the machine still has a
// connector.
func TestRefusedLockLine(t *testing.T) {
	if l := refusedLockLine("/v", 38612, "0.1.39", true, "même version"); l !=
		"un autre connecteur tourne deja sur ce poste (verrou /v, pid 38612, version 0.1.39) : arret (même version)" {
		t.Errorf("répond : %q", l)
	}
	if l := refusedLockLine("/v", 38612, "", false, "version du détenteur inconnue"); l !=
		"un autre connecteur tient le verrou (/v, pid 38612) mais sa socket ne répond pas : arret (version du détenteur inconnue) ;"+
			" connecteur ABSENT de fait tant qu'il ne répond pas" {
		t.Errorf("muet : %q", l)
	}
	// The socket answers "connecteur 1" (before 0.1.40).
	if l := refusedLockLine("/v", 44540, "", true, "version du détenteur inconnue"); l !=
		"un autre connecteur tourne deja sur ce poste (verrou /v, pid 44540, version inconnue : sa socket ne la dit pas) : arret (version du détenteur inconnue)" {
		t.Errorf("sans version : %q", l)
	}
}

// `agora update` on Windows, before the restart. A socket without a version
// (0.1.39 says "connector 1") that knows the stop signal receives the
// request: it is the one that judges (AcceptShutdown).
func TestShutdownBeforeRestartDecision(t *testing.T) {
	for _, c := range []struct {
		name, view, fresh string
		answers, shutdown bool
		send              bool
		line              string
	}{
		{"nothing runs", "", "0.1.41", false, false, false, ""},
		{"same version", "0.1.40", "0.1.40", true, true, false, ""},
		{"newer", "0.1.41", "0.1.40", true, true, false, ""},
		{"0.1.39: without version, knows the stop signal", "", "0.1.40", true, true, true, ""},
		{"0.1.40 older, knows the stop signal", "0.1.40", "0.1.41", true, true, true, ""},
		{"0.1.36: neither version nor stop signal", "", "0.1.39", true, false, false,
			"connector in place: unknown version, which does not know how to stop on request; the new version will take over at startup"},
		{"older, without the stop signal", "0.1.38", "0.1.39", true, false, false,
			"connector in place: 0.1.38, which does not know how to stop on request; the new version will take over at startup"},
	} {
		send, line := shutdownBeforeRestartDecision(c.view, c.answers, c.shutdown, c.fresh)
		if send != c.send || line != c.line {
			t.Errorf("%s: %v %q", c.name, send, line)
		}
	}
}
