package zcode

// the model requested at spawn goes into session/create (the catalog's {providerId,
// modelId} form) — at creation ONLY: a resumed session keeps its own, changing the
// model of a live session is another action. FAKE engine, like hold_test.go. The
// LEVEL, on the other hand, changes on the fly on a held conversation
// (SetReasoning, effort.go).

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"agora/connector/internal/contract"
)

// A model the engine does not know: the created session is closed again and the spawn
// fails, with its cause (the failure shows).
func TestLaunchHoldModelUnknownToEngine(t *testing.T) {
	fake := newFakeEngine()
	fake.key = "sess_inconnu"
	fake.settings = fakeSettings()
	z, _, _ := holdBench(t, fake)
	_, err := z.Launch(contract.Launch{Folder: t.TempDir(), Instruction: "Accueil", Binary: "/x/zcode",
		Model: "zai/GLM-9"})
	if err == nil {
		t.Fatal("le lancement échoue")
	}
	if !fake.a("session/close") || fake.a("session/setModel") {
		t.Fatalf("la session créée est refermée, aucun setModel : %v", fake.calls)
	}
}

// A resumed conversation (engine restarted) keeps its model: resume, never a model
// passed again — and the spawn model survives the persisted table
// (zcode-lancees.json).
func TestResumeDoesNotPassModelAgain(t *testing.T) {
	fake := newFakeEngine()
	z, l, r := holdBench(t, fake)
	r.Model = "account:zai-individual-coding-plan/GLM-5.3"
	depositMessage(t, l.unread, "Réponds juste : REPRISE")
	z.drive(l) // wakes up: the holding is redone through session/resume
	if fake.howMany("session/create") != 0 {
		t.Fatal("une conversation connue se reprend, elle ne se recrée pas")
	}
	p := fake.params["session/resume"][0]
	if !reflect.DeepEqual(p, map[string]any{"sessionId": r.Key}) {
		t.Fatalf("resume ne porte que la session : %v", p)
	}
	if fake.a("session/setModel") {
		t.Fatal("le modèle d'une session vivante n'est pas retouché à la reprise (lot 4)")
	}
	if !r.Hold || r.Turns != 1 {
		t.Fatalf("le tour est rendu malgré tout : tenue=%v tours=%d", r.Hold, r.Turns)
	}
}

// the level of a held conversation changes on the fly — the session/setThoughtLevel
// of creation (setModel), served between two turns on the live engine, with the
// same parameters.
func TestSetReasoningHeld(t *testing.T) {
	fake := newFakeEngine()
	z, l, r := holdBench(t, fake)
	depositMessage(t, l.unread, "Réponds juste : À CHAUD")
	z.drive(l) // the holding happens, the turn is returned: nothing in flight
	if !r.Hold || r.Turns != 1 || len(z.TurnsInFlight()) != 0 {
		t.Fatalf("conversation tenue au repos : tenue=%v tours=%d en_vol=%v", r.Hold, r.Turns, z.TurnsInFlight())
	}
	if err := z.SetReasoning(&contract.LocalSession{Tool: Tool, Key: r.Key}, "max"); err != nil {
		t.Fatalf("PoserRaisonnement : %v", err)
	}
	p := fake.params["session/setThoughtLevel"][0]
	if !reflect.DeepEqual(p, map[string]any{"sessionId": r.Key, "thoughtLevel": "max",
		"persistAsWorkspaceLastUsed": false}) {
		t.Fatalf("le niveau est posé à chaud : %v", p)
	}
}

// A conversation that is not held (adopted by a hook, unknown to the table, or ended)
// refuses the action without touching the engine; the condition states the same
// reason, and says nothing without a session (declaration of an installation).
func TestSetReasoningRefusedNotHeld(t *testing.T) {
	fake := newFakeEngine()
	z, _, r := holdBench(t, fake) // r is in the table, not held yet
	s := &contract.LocalSession{Tool: Tool, Key: r.Key}
	err := z.SetReasoning(s, "max")
	var refusal *contract.Refusal
	if !errors.As(err, &refusal) || !strings.Contains(refusal.Reason, "not held by Agora") {
		t.Fatalf("refus non tenue : %v", err)
	}
	if fake.a("session/setThoughtLevel") || fake.a("session/create") {
		t.Fatalf("aucun moteur touché : %v", fake.calls)
	}
	if d := z.SetReasoningCondition(s); !strings.Contains(d, "not held by Agora") {
		t.Fatalf("la condition dit la raison : %q", d)
	}
	adoptedOne := &contract.LocalSession{Tool: Tool, Key: "sess_adoptee"}
	if d := z.SetReasoningCondition(adoptedOne); !strings.Contains(d, "not held by Agora") {
		t.Fatalf("une adoptée aussi : %q", d)
	}
	if err := z.SetReasoning(adoptedOne, "max"); !errors.As(err, &refusal) {
		t.Fatalf("une adoptée refuse : %v", err)
	}
	if d := z.SetReasoningCondition(nil); d != "" {
		t.Fatalf("rien à dire sans session (déclaration d'installation) : %q", d)
	}
}

// The engine refuses the level (not allowed by the served model): its cause goes up
// as is in a failure — on the fly, the creation settings are no longer there to judge
// before calling.
func TestSetReasoningEngineError(t *testing.T) {
	fake := newFakeEngine()
	fake.setLevelFailure = true
	z, l, r := holdBench(t, fake)
	depositMessage(t, l.unread, "Réponds juste : REFUS MOTEUR")
	z.drive(l)
	err := z.SetReasoning(&contract.LocalSession{Tool: Tool, Key: r.Key}, "absurde")
	var failure *contract.Failure
	if !errors.As(err, &failure) || !strings.Contains(failure.Reason, "Reasoning level not supported") {
		t.Fatalf("la cause du moteur remonte : %v", err)
	}
}

// When a requested reasoning level is not offered by the selected model, setModel
// sends the non-escalating fallback level and logs the fallback with its reason.
func TestSetModelLogsReasoningFallback(t *testing.T) {
	fake := newFakeEngine()
	z, _, _ := holdBench(t, fake)
	j := &testJournal{}
	z.Journal = j.write

	if err := z.setModel(fake, "sess_fb", fakeSettings(),
		"account:zai-individual-coding-plan/GLM-5.3", "medium"); err != nil {
		t.Fatalf("setModel failed: %v", err)
	}
	if len(fake.params["session/setModel"]) != 1 {
		t.Fatalf("expected 1 session/setModel call, got %d", len(fake.params["session/setModel"]))
	}
	sel, _ := fake.params["session/setModel"][0]["model"].(map[string]any)
	opts, _ := sel["options"].(map[string]any)
	if opts == nil || opts["reasoningLevel"] != "low" {
		t.Fatalf("expected non-escalating fallback to low, got %v", sel)
	}
	if j.with(`reasoning level "medium" not offered`) != 1 ||
		j.with(`falling back to "low"`) != 1 ||
		j.with("highest allowed level at or below requested") != 1 {
		t.Fatalf("expected fallback and reason in journal, got: %v", j.lines)
	}
}

// Without an explicit model, an unlisted reasoning level also falls back without
// escalating and logs the fallback and reason.
func TestSetModelLevelOnlyLogsReasoningFallback(t *testing.T) {
	fake := newFakeEngine()
	z, _, _ := holdBench(t, fake)
	j := &testJournal{}
	z.Journal = j.write

	if err := z.setModel(fake, "sess_lvl", fakeSettings(), "", "medium"); err != nil {
		t.Fatalf("setModel failed: %v", err)
	}
	if len(fake.params["session/setThoughtLevel"]) != 1 {
		t.Fatalf("expected 1 session/setThoughtLevel call, got %d", len(fake.params["session/setThoughtLevel"]))
	}
	if got := fake.params["session/setThoughtLevel"][0]["thoughtLevel"]; got != "low" {
		t.Fatalf("expected non-escalating fallback to low, got %v", got)
	}
	if j.with(`reasoning level "medium" not offered`) != 1 ||
		j.with(`falling back to "low"`) != 1 ||
		j.with("highest allowed level at or below requested") != 1 {
		t.Fatalf("expected fallback and reason in journal, got: %v", j.lines)
	}
}

// Engine default (empty request) and allowed requests do not log a fallback.
func TestSetModelNoFallbackLogForDefaultOrAllowed(t *testing.T) {
	fake := newFakeEngine()
	z, _, _ := holdBench(t, fake)
	j := &testJournal{}
	z.Journal = j.write

	if err := z.setModel(fake, "sess_def", fakeSettings(),
		"account:zai-individual-coding-plan/GLM-5.3", ""); err != nil {
		t.Fatalf("setModel default failed: %v", err)
	}
	if err := z.setModel(fake, "sess_ok", fakeSettings(),
		"account:zai-individual-coding-plan/GLM-5.3", "high"); err != nil {
		t.Fatalf("setModel allowed failed: %v", err)
	}
	if j.with("falling back") != 0 {
		t.Fatalf("unexpected fallback log for default/allowed levels: %v", j.lines)
	}
}
