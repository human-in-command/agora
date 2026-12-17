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
	const w = `C:\Users\emma\.odea\bin\odea.exe`
	for _, h := range zcodeHooksFor(w, "windows") {
		if !strings.HasPrefix(h.Command, `"`+w+`" shim zcode `) || strings.Contains(h.Command, "'") {
			t.Fatalf("windows : %s", h.Command)
		}
		if !hooks.IsOurs(h.Command) {
			t.Fatalf("non reconnue : %s", h.Command)
		}
	}
	for _, h := range zcodeHooksFor("/home/alice/.odea bin/odea", "linux") {
		if !strings.HasPrefix(h.Command, `'/home/alice/.odea bin/odea' shim zcode `) {
			t.Fatalf("linux : %s", h.Command)
		}
	}
}

// A hook installed with apostrophes (the former form) is replaced in place by the
// cmd quoting, without duplicate or foreign hook touched.
func TestZCodeHooksApostrophesReplaced(t *testing.T) {
	const w = `C:\Users\emma\.odea\bin\odea.exe`
	r := load(t, `{"hooks":{"enabled":true,"events":{
	  "SessionStart":[{"hooks":[{"type":"command","command":"'C:\\Users\\emma\\.odea\\bin\\odea.exe' cale zcode demarrer","enabled":true,"timeout":15}]}],
	  "Stop":[{"hooks":[{"type":"command","command":"autre-hook","enabled":true}]}]}}}`)
	ev, _ := ZCodeFile("/x").Events(r, true)
	if err := hooks.Merge(ev, zcodeHooksFor(w, "windows"), zcodeEntry); err != nil {
		t.Fatal(err)
	}
	if n := len(pyjson.List(ev.Get("SessionStart"))); n != 1 {
		t.Fatalf("SessionStart : %d groupes", n)
	}
	g := pyjson.Dumps(ev.Get("SessionStart"), -1)
	if strings.Contains(g, `'C:`) || !strings.Contains(g, `\"C:\\Users\\emma\\.odea\\bin\\odea.exe\" shim zcode start`) {
		t.Fatalf("SessionStart : %s", g)
	}
	if g := pyjson.Dumps(ev.Get("Stop"), -1); !strings.Contains(g, "autre-hook") || !strings.Contains(g, "shim zcode stop") {
		t.Fatalf("Stop : %s", g)
	}
}

// Repairing a config that accumulated legacy `cale` hooks next to `shim` hooks
// leaves exactly one Odea hook per event, whatever the binary path used.
func TestZCodeRepairRemovesLegacyAndDuplicates(t *testing.T) {
	for _, old := range []string{"/home/alice/.odea/bin/odea", "/usr/local/bin/odea"} {
		r := load(t, `{"hooks":{"enabled":true,"events":{
		  "SessionStart":[{"hooks":[{"type":"command","command":"`+old+` cale zcode demarrer","enabled":true}]},
		                  {"hooks":[{"type":"command","command":"`+old+` shim zcode start","enabled":true}]}],
		  "UserPromptSubmit":[{"hooks":[{"type":"command","command":"`+old+` cale zcode prompt","enabled":true},
		                                {"type":"command","command":"`+old+` shim zcode prompt","enabled":true}]}],
		  "Stop":[{"hooks":[{"type":"command","command":"`+old+` cale zcode fin","enabled":true}]},
		          {"hooks":[{"type":"command","command":"autre-hook","enabled":true}]},
		          {"hooks":[{"type":"command","command":"`+old+` shim zcode stop","enabled":true}]}]}}}`)
		ev, _ := ZCodeFile("/x").Events(r, true)
		for i := 0; i < 2; i++ { // repairing twice stays stable
			if err := ZCodeFile("/x").Merge(ev, ZCodeHooks("/home/alice/.odea/bin/odea"), zcodeEntry); err != nil {
				t.Fatal(err)
			}
		}
		all := pyjson.Dumps(ev, -1)
		if strings.Contains(all, "cale zcode") {
			t.Fatalf("%s: legacy hook left: %s", old, all)
		}
		for _, e := range []string{"SessionStart", "UserPromptSubmit", "Stop"} {
			if n := strings.Count(pyjson.Dumps(ev.Get(e), -1), "shim zcode"); n != 1 {
				t.Fatalf("%s %s: %d agora hooks: %s", old, e, n, all)
			}
		}
		if !strings.Contains(pyjson.Dumps(ev.Get("Stop"), -1), "autre-hook") {
			t.Fatalf("foreign hook lost: %s", all)
		}
	}
}
