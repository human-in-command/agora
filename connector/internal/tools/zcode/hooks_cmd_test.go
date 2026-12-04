package zcode

import (
	"strings"
	"testing"

	"agora/connector/internal/hooks"
	"agora/connector/internal/pyjson"
)

// on Windows ZCode passes the command to cmd.exe — double quotes; elsewhere, the
// previous POSIX shell quoting.
func TestZCodeHooksWindowsQuoting(t *testing.T) {
	const w = `C:\Users\clara\.agora\bin\agora.exe`
	for _, h := range zcodeHooksFor(w, "windows") {
		if !strings.HasPrefix(h.Command, `"`+w+`" cale zcode `) || strings.Contains(h.Command, "'") {
			t.Fatalf("windows : %s", h.Command)
		}
		if !hooks.IsOurs(h.Command) {
			t.Fatalf("non reconnue : %s", h.Command)
		}
	}
	for _, h := range zcodeHooksFor("/home/l/.agora bin/agora", "linux") {
		if !strings.HasPrefix(h.Command, `'/home/l/.agora bin/agora' cale zcode `) {
			t.Fatalf("linux : %s", h.Command)
		}
	}
}

// A hook installed with apostrophes (the former form) is replaced in place by the
// cmd quoting, without duplicate or foreign hook touched.
func TestZCodeHooksApostrophesReplaced(t *testing.T) {
	const w = `C:\Users\clara\.agora\bin\agora.exe`
	r := load(t, `{"hooks":{"enabled":true,"events":{
	  "SessionStart":[{"hooks":[{"type":"command","command":"'C:\\Users\\clara\\.agora\\bin\\agora.exe' cale zcode demarrer","enabled":true,"timeout":15}]}],
	  "Stop":[{"hooks":[{"type":"command","command":"autre-hook","enabled":true}]}]}}}`)
	ev, _ := ZCodeFile("/x").Events(r, true)
	if err := hooks.Merge(ev, zcodeHooksFor(w, "windows"), zcodeEntry); err != nil {
		t.Fatal(err)
	}
	if n := len(pyjson.List(ev.Get("SessionStart"))); n != 1 {
		t.Fatalf("SessionStart : %d groupes", n)
	}
	g := pyjson.Dumps(ev.Get("SessionStart"), -1)
	if strings.Contains(g, `'C:`) || !strings.Contains(g, `\"C:\\Users\\clara\\.agora\\bin\\agora.exe\" cale zcode demarrer`) {
		t.Fatalf("SessionStart : %s", g)
	}
	if g := pyjson.Dumps(ev.Get("Stop"), -1); !strings.Contains(g, "autre-hook") || !strings.Contains(g, "cale zcode stop") {
		t.Fatalf("Stop : %s", g)
	}
}
