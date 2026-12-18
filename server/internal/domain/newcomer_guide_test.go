package domain

import "testing"

func testCatalog() ToolCatalog {
	return ToolCatalog{
		{Tool: "paid", Name: "Paid", DocURL: "https://example.test/paid"},
		{Tool: "free", Name: "Free", FreeNoAccount: true, Install: map[string]string{"linux": "get free"}, DocURL: "https://example.test/free"},
	}
}

func states(g *NewcomerGuide) string {
	out := ""
	for _, s := range g.Steps {
		out += s.State[:1]
	}
	return out
}

func TestGuideEndsAfterFirstAgentReply(t *testing.T) {
	if g := BuildNewcomerGuide(NewcomerFacts{AgentReplied: true, Machines: []NewcomerMachine{{Name: "m"}}}, testCatalog()); g != nil {
		t.Fatalf("guide = %+v, want nil", g)
	}
}

func TestGuideNoMachine(t *testing.T) {
	g := BuildNewcomerGuide(NewcomerFacts{}, testCatalog())
	if got := states(g); got != "ctt" {
		t.Fatalf("steps = %s, want ctt", got)
	}
	if g.Recommended != nil || len(g.Others) != 0 {
		t.Fatalf("no recommendation before a machine answers: %+v", g)
	}
}

func TestGuideMachineWithoutTool(t *testing.T) {
	g := BuildNewcomerGuide(NewcomerFacts{Machines: []NewcomerMachine{{Name: "m"}}}, testCatalog())
	if got := states(g); got != "dct" {
		t.Fatalf("steps = %s, want dct", got)
	}
	if g.Recommended == nil || g.Recommended.Tool != "free" || len(g.Others) != 1 || g.Others[0].Tool != "paid" {
		t.Fatalf("recommendation = %+v others = %+v", g.Recommended, g.Others)
	}
}

func TestGuideNoFreeToolMarked(t *testing.T) {
	cat := ToolCatalog{{Tool: "paid", Name: "Paid"}}
	g := BuildNewcomerGuide(NewcomerFacts{Machines: []NewcomerMachine{{Name: "m"}}}, cat)
	if g.Recommended != nil || len(g.Others) != 1 {
		t.Fatalf("recommended = %+v others = %+v", g.Recommended, g.Others)
	}
}

func TestGuideDetectedToolWaitsForApproval(t *testing.T) {
	f := NewcomerFacts{Machines: []NewcomerMachine{{Name: "m", Tools: []NewcomerTool{
		{Tool: "paid", Version: "1"},
		{Tool: "gone", Absent: true},
		{Tool: "free", Decision: "excluded"},
		{Tool: "ide", SpawnMissing: true, SpawnReason: "adapter ide does not implement lancer() : the IDE cannot be spawned remotely", Decision: "confirmed"},
	}}}}
	g := BuildNewcomerGuide(f, testCatalog())
	if got := states(g); got != "dct" {
		t.Fatalf("steps = %s, want dct", got)
	}
	if len(g.Agents) != 1 || g.Agents[0].State != GuideToolFound || g.Agents[0].Name != "Paid" {
		t.Fatalf("agents = %+v", g.Agents)
	}
	if g.Recommended != nil || g.Ask != nil {
		t.Fatalf("tools found: no recommendation, no target: %+v", g)
	}
}

func TestGuideApprovedToolOpensTheQuestion(t *testing.T) {
	f := NewcomerFacts{Machines: []NewcomerMachine{{Name: "m", Tools: []NewcomerTool{
		{Tool: "unknown-tool", Decision: "confirmed"},
	}}}}
	g := BuildNewcomerGuide(f, testCatalog())
	if got := states(g); got != "ddc" {
		t.Fatalf("steps = %s, want ddc", got)
	}
	if g.Ask == nil || g.Ask.Machine != "m" || g.Ask.Tool != "unknown-tool" || g.Ask.Name != "unknown-tool" {
		t.Fatalf("ask = %+v", g.Ask)
	}
}

func TestParseToolCatalog(t *testing.T) {
	if _, err := ParseToolCatalog([]byte(`{"tools":[{"tool":"a","name":"A"},{"tool":"A","name":"B"}]}`)); err == nil {
		t.Fatal("duplicate accepted")
	}
	if _, err := ParseToolCatalog([]byte(`{"tools":[{"tool":"a"}]}`)); err == nil {
		t.Fatal("entry without name accepted")
	}
	cat := DefaultToolCatalog()
	free := 0
	for _, e := range cat {
		if e.FreeNoAccount {
			free++
			if len(e.Install) == 0 {
				t.Errorf("%s is marked free but has no install line", e.Tool)
			}
		}
	}
	if free == 0 {
		t.Fatal("embedded catalog marks no free tool")
	}
}

func TestGuideKeepsToolsWhoseSpawnIsOnlyWaitingForNow(t *testing.T) {
	f := NewcomerFacts{Machines: []NewcomerMachine{{Name: "m", Tools: []NewcomerTool{
		{Tool: "paid", SpawnMissing: true, SpawnReason: "tool_to_confirm"},
		{Tool: "free", SpawnMissing: true, SpawnReason: "tool detected on this machine, to be confirmed by the owner"},
		{Tool: "ide", SpawnMissing: true, SpawnReason: "whatever", SpawnKind: "unsupported"},
		{Tool: "kind", SpawnMissing: true, SpawnReason: "tool_to_confirm", SpawnKind: "unavailable"},
	}}}}
	g := BuildNewcomerGuide(f, testCatalog())
	got := []string{}
	for _, a := range g.Agents {
		got = append(got, a.Tool)
	}
	if len(got) != 3 || got[0] != "paid" || got[1] != "free" || got[2] != "kind" {
		t.Fatalf("agents offered = %v, want paid, free, kind", got)
	}
}
