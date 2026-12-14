package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

type recordedSysMsg struct {
	threadID  int64
	content   string
	event     string
	eventData map[string]any
}

type spawnCatalogTestOrchRepo struct {
	lot1aOrchRepo
	sysMsgs []recordedSysMsg
	actions map[int64]domain.Action
	nextMsg int64
}

func (r *spawnCatalogTestOrchRepo) PostThreadSystemMessage(
	_ context.Context,
	threadID int64,
	content, event string,
	eventData []byte,
	_ time.Time,
) (int64, error) {
	r.nextMsg++
	var evMap map[string]any
	if len(eventData) > 0 {
		_ = json.Unmarshal(eventData, &evMap)
	}
	r.sysMsgs = append(r.sysMsgs, recordedSysMsg{
		threadID:  threadID,
		content:   content,
		event:     event,
		eventData: evMap,
	})
	return r.nextMsg, nil
}

func (r *spawnCatalogTestOrchRepo) GetActionByID(_ context.Context, id int64) (domain.Action, error) {
	if act, ok := r.actions[id]; ok {
		return act, nil
	}
	return domain.Action{}, domain.ErrNotFound
}

func (r *spawnCatalogTestOrchRepo) GetActionOwnership(_ context.Context, _ int64) (int64, int64, error) {
	return 10, 1, nil
}

func (r *spawnCatalogTestOrchRepo) CompleteAction(
	_ context.Context,
	actionID int64,
	state string,
	result []byte,
	finishedAt time.Time,
) (domain.Action, error) {
	act, ok := r.actions[actionID]
	if !ok {
		return domain.Action{}, domain.ErrNotFound
	}
	if act.FinishedAt != nil {
		return domain.Action{}, domain.ErrConflict
	}
	act.State = state
	act.Result = result
	act.FinishedAt = &finishedAt
	r.actions[actionID] = act
	return act, nil
}

type spawnCatalogTestMsgRepo struct {
	lot1aMsgRepo
	openThreads []domain.Thread
}

func (r *spawnCatalogTestMsgRepo) ListThreads(_ context.Context, _ domain.ThreadFilter) ([]domain.Thread, int, error) {
	return r.openThreads, len(r.openThreads), nil
}

func (r *spawnCatalogTestMsgRepo) ListParticipants(_ context.Context, _ int64) ([]domain.ThreadParticipant, error) {
	return nil, nil
}

type spawnCatalogTestEventBus struct {
	events []ports.Event
}

func (b *spawnCatalogTestEventBus) Publish(_ context.Context, channel string, ev ports.Event) error {
	if ev.Channel == "" {
		ev.Channel = channel
	}
	b.events = append(b.events, ev)
	return nil
}

func (b *spawnCatalogTestEventBus) Subscribe(_ context.Context, _ ...string) (ports.Subscription, error) {
	return nil, errors.New("not implemented")
}

type spawnCatalogTestMachineRepo struct {
	ports.MachineRepository
	mach domain.Machine
}

func (r *spawnCatalogTestMachineRepo) GetMachineByOwnerAndName(_ context.Context, _ int64, name string) (domain.Machine, error) {
	if strings.EqualFold(name, r.mach.Name) {
		return r.mach, nil
	}
	return domain.Machine{}, domain.ErrNotFound
}

type spawnCatalogTestTx struct{}

func (spawnCatalogTestTx) WithinTx(ctx context.Context, fn func(context.Context) error) error {
	return fn(ctx)
}

func (spawnCatalogTestTx) WithinTxOptions(ctx context.Context, _ ports.TxOptions, fn func(context.Context) error) error {
	return fn(ctx)
}

type spawnCatalogTestClock struct{ now time.Time }

func (c spawnCatalogTestClock) Now() time.Time { return c.now }

func newSpawnCatalogTestEnv(
	installations []domain.Installation,
	threads map[int64]domain.Thread,
	openThreads []domain.Thread,
) (*OrchestrationService, *spawnCatalogTestOrchRepo, *spawnCatalogTestEventBus) {
	now := time.Date(2026, 12, 8, 1, 0, 0, 0, time.UTC)
	orchRepo := &spawnCatalogTestOrchRepo{
		lot1aOrchRepo: lot1aOrchRepo{
			installations: installations,
		},
		actions: make(map[int64]domain.Action),
	}
	msgRepo := &spawnCatalogTestMsgRepo{
		lot1aMsgRepo: lot1aMsgRepo{
			threads: threads,
		},
		openThreads: openThreads,
	}
	bus := &spawnCatalogTestEventBus{}
	tx := spawnCatalogTestTx{}
	clk := spawnCatalogTestClock{now: now}
	msgSvc := NewMessagingService(tx, msgRepo, nil, bus, clk)
	machRepo := &spawnCatalogTestMachineRepo{
		mach: domain.Machine{ID: 10, OwnerUserID: 1, Name: "workstation"},
	}
	svc := NewOrchestrationService(tx, orchRepo, machRepo, nil, msgSvc, bus, clk)
	return svc, orchRepo, bus
}

func TestLaunchExplicitModelRequiresToolAndResolvesCatalog(t *testing.T) {
	installations := []domain.Installation{
		{
			ID:           1,
			MachineID:    10,
			Tool:         "gemini",
			Capabilities: []byte(`{"models":[{"id":"gemini-4-neon-medium"}]}`),
		},
		{
			ID:           2,
			MachineID:    10,
			Tool:         "claude-code",
			Capabilities: []byte(`{"models":["claude-sonnet-5-5","claude-opus-5"]}`),
		},
		{
			ID:           3,
			MachineID:    10,
			Tool:         "zcode",
			Capabilities: []byte(`{"models":["account:zai-plan/GLM-5.3"]}`),
		},
	}

	svc, orchRepo, _ := newSpawnCatalogTestEnv(installations, nil, nil)
	actor := domain.Actor{Kind: domain.ActorOperator, UserID: 1}

	// 0. Naming a model without --tool is refused with 422 invalid_field.
	_, err := svc.LaunchSession(context.Background(), actor, LaunchSessionInput{
		Machine: "workstation",
		Model:   "claude-sonnet-5-5",
		Role:    "Worker",
	})
	var ref *domain.Refusal
	if !errors.As(err, &ref) || ref.HTTPStatus() != http.StatusUnprocessableEntity || ref.Code != apiv3.CodeInvalidField {
		t.Fatalf("expected 422 invalid_field when model is named without tool, got %v", err)
	}
	if len(orchRepo.createdActions) != 0 {
		t.Fatalf("expected 0 actions created on missing tool refusal, got %d", len(orchRepo.createdActions))
	}

	// 1. Explicit tool + string-array model resolves cleanly.
	res, err := svc.LaunchSession(context.Background(), actor, LaunchSessionInput{
		Machine: "workstation",
		Tool:    "claude-code",
		Model:   "claude-sonnet-5-5",
		Role:    "Worker",
	})
	if err != nil {
		t.Fatalf("LaunchSession(claude-code/claude-sonnet-5-5) failed: %v", err)
	}
	if res.ChosenTool != "claude-code" || res.ChosenModel != "claude-sonnet-5-5" {
		t.Fatalf("got (%q, %q), want (claude-code, claude-sonnet-5-5)", res.ChosenTool, res.ChosenModel)
	}

	// 2. BareModelID matches prefixed zcode catalog model when tool is named.
	res2, err := svc.LaunchSession(context.Background(), actor, LaunchSessionInput{
		Machine: "workstation",
		Tool:    "zcode",
		Model:   "glm-5.3",
		Role:    "Coder",
	})
	if err != nil {
		t.Fatalf("LaunchSession(zcode/glm-5.3) failed: %v", err)
	}
	if res2.ChosenTool != "zcode" || res2.ChosenModel != "account:zai-plan/GLM-5.3" {
		t.Fatalf("got (%q, %q), want (zcode, account:zai-plan/GLM-5.3)", res2.ChosenTool, res2.ChosenModel)
	}

	// 3. Suffix resolution (-medium) matches object-array gemini catalog model when tool is named.
	res3, err := svc.LaunchSession(context.Background(), actor, LaunchSessionInput{
		Machine: "workstation",
		Tool:    "gemini",
		Model:   "gemini-4-neon",
		Role:    "Analyst",
	})
	if err != nil {
		t.Fatalf("LaunchSession(gemini/gemini-4-neon) failed: %v", err)
	}
	if res3.ChosenTool != "gemini" || res3.ChosenModel != "gemini-4-neon-medium" {
		t.Fatalf("got (%q, %q), want (gemini, gemini-4-neon-medium)", res3.ChosenTool, res3.ChosenModel)
	}
	if len(orchRepo.createdActions) != 3 {
		t.Fatalf("expected 3 created actions, got %d", len(orchRepo.createdActions))
	}
}

func TestAutoArbitrationSkipsOutOfCatalogAndEmptyCatalogTools(t *testing.T) {
	// Case 1: codex has NO models key in capabilities while zcode/gemini/claude-code
	// declare their catalogs. Auto-arbitration must NOT invent codex/gpt-6-luna.
	installations := []domain.Installation{
		{
			ID:           1,
			MachineID:    10,
			Tool:         "codex",
			Capabilities: []byte(`{"spawn":true}`),
		},
		{
			ID:           2,
			MachineID:    10,
			Tool:         "zcode",
			Capabilities: []byte(`{"models":["GLM-5.3"]}`),
		},
	}

	models := resolveArbitrableModels(installations)
	for _, m := range models {
		if strings.EqualFold(m.Tool, "codex") {
			t.Fatalf("expected codex (without declared models) to be excluded when another tool declares models, got %+v", m)
		}
	}
	// GLM-5.3 is declared alone and has a single standard/medium entry in zcode.json.
	if len(models) != 1 {
		t.Fatalf("resolveArbitrableModels = %+v, want the single zcode/GLM-5.3 standard entry", models)
	}
	if models[0].Tool != "zcode" || models[0].ID != "GLM-5.3" || models[0].Rank != domain.StandardRank || models[0].Effort != "medium" {
		t.Fatalf("resolveArbitrableModels[0] = %+v, want zcode/GLM-5.3 rank %d effort %q", models[0], domain.StandardRank, "medium")
	}

	svc, _, _ := newSpawnCatalogTestEnv(installations, nil, nil)
	actor := domain.Actor{Kind: domain.ActorOperator, UserID: 1}
	res, err := svc.LaunchSession(context.Background(), actor, LaunchSessionInput{
		Machine: "workstation",
		Level:   "standard",
		Role:    "Worker",
	})
	if err != nil {
		t.Fatalf("LaunchSession auto-arbitration failed: %v", err)
	}
	if res.ChosenTool != "zcode" || res.ChosenModel != "GLM-5.3" {
		t.Fatalf("auto-arbitration picked (%q, %q), want (zcode, GLM-5.3)", res.ChosenTool, res.ChosenModel)
	}

	// Case 2: codex declares a catalog that omits gpt-6-luna; arbitration must
	// skip out-of-catalog models and fall back to the valid catalog-backed candidate.
	installationsWithCatalog := []domain.Installation{
		{
			ID:           1,
			MachineID:    10,
			Tool:         "codex",
			Capabilities: []byte(`{"models":["custom-unranked-model"]}`),
		},
		{
			ID:           2,
			MachineID:    10,
			Tool:         "claude-code",
			Capabilities: []byte(`{"models":[{"id":"claude-sonnet-5-5"}]}`),
		},
	}
	svc2, _, _ := newSpawnCatalogTestEnv(installationsWithCatalog, nil, nil)
	res2, err := svc2.LaunchSession(context.Background(), actor, LaunchSessionInput{
		Machine: "workstation",
		Level:   "advanced",
		Role:    "Lead",
	})
	if err != nil {
		t.Fatalf("LaunchSession fallback arbitration failed: %v", err)
	}
	if res2.ChosenTool != "claude-code" || res2.ChosenModel != "claude-sonnet-5-5" {
		t.Fatalf("fallback arbitration picked (%q, %q), want (claude-code, claude-sonnet-5-5)", res2.ChosenTool, res2.ChosenModel)
	}

	// Case 3: legacy fixture where NO installation declares capabilities.models
	// preserves builtin catalog fallback for installed tools.
	legacyInstallations := []domain.Installation{
		{ID: 1, MachineID: 10, Tool: "claude-code"},
	}
	legacyModels := resolveArbitrableModels(legacyInstallations)
	if len(legacyModels) == 0 {
		t.Fatal("expected legacy installations without any declared catalog to retain builtin models")
	}
}

func TestLaunchPreFlightRejectsModelOutsideDeclaredCatalog(t *testing.T) {
	installations := []domain.Installation{
		{
			ID:           1,
			MachineID:    10,
			Tool:         "codex",
			Capabilities: []byte(`{"models":["gpt-5.3-codex"]}`),
		},
		{
			ID:           2,
			MachineID:    10,
			Tool:         "gemini",
			Capabilities: []byte(`{"models":[{"id":"gemini-4-neon-medium"}]}`),
		},
	}

	svc, orchRepo, _ := newSpawnCatalogTestEnv(installations, nil, nil)
	actor := domain.Actor{Kind: domain.ActorOperator, UserID: 1}

	_, err := svc.LaunchSession(context.Background(), actor, LaunchSessionInput{
		Machine: "workstation",
		Tool:    "codex",
		Model:   "gpt-6-luna",
		Role:    "Worker",
	})
	var ref *domain.Refusal
	if !errors.As(err, &ref) {
		t.Fatalf("expected *domain.Refusal, got %v", err)
	}
	if ref.HTTPStatus() != http.StatusUnprocessableEntity || ref.Code != apiv3.CodeInvalidField {
		t.Fatalf("got (%d, %q), want (422, %q)", ref.HTTPStatus(), ref.Code, apiv3.CodeInvalidField)
	}
	if !strings.Contains(ref.Why, "model gpt-6-luna is not in tool codex catalog on machine workstation") {
		t.Fatalf("unexpected refusal reason: %q", ref.Why)
	}
	if !strings.Contains(ref.Why, "gpt-5.3-codex") {
		t.Fatalf("refusal must list available models, got: %q", ref.Why)
	}
	if len(orchRepo.createdActions) != 0 {
		t.Fatalf("expected 0 actions queued on pre-flight refusal, got %d", len(orchRepo.createdActions))
	}
}

func TestSpawnRefusalAndConnectorFailurePostVisibleMessagesInTargetAndOriginThreads(t *testing.T) {
	installations := []domain.Installation{
		{
			ID:           1,
			MachineID:    10,
			Tool:         "codex",
			Capabilities: []byte(`{"models":["gpt-5.3-codex"]}`),
		},
	}
	ownerID := int64(1)
	threads := map[int64]domain.Thread{
		101: {ID: 101, OwnerUserID: &ownerID, State: domain.ThreadStateOpen, Scope: domain.ThreadScopePersonal},
		202: {ID: 202, OwnerUserID: &ownerID, State: domain.ThreadStateOpen, Scope: domain.ThreadScopePersonal},
		303: {ID: 303, OwnerUserID: &ownerID, State: domain.ThreadStateOpen, Scope: domain.ThreadScopePersonal},
	}

	// 1. Pre-flight refusal with explicit target thread (101) and origin thread (202).
	svc, orchRepo, bus := newSpawnCatalogTestEnv(installations, threads, nil)
	actor := domain.Actor{Kind: domain.ActorOperator, UserID: 1}

	_, err := svc.LaunchSession(context.Background(), actor, LaunchSessionInput{
		ThreadID:       101,
		OriginThreadID: 202,
		Machine:        "workstation",
		Tool:           "codex",
		Model:          "gpt-6-luna",
		Role:           "Reviewer",
	})
	if err == nil {
		t.Fatal("expected pre-flight refusal error")
	}
	if len(orchRepo.sysMsgs) != 2 {
		t.Fatalf("expected 2 refusal system messages (target + origin), got %d: %+v", len(orchRepo.sysMsgs), orchRepo.sysMsgs)
	}
	seenThreads := map[int64]bool{}
	for _, m := range orchRepo.sysMsgs {
		seenThreads[m.threadID] = true
		if m.event != "launch_failed" {
			t.Fatalf("expected event=launch_failed, got %q", m.event)
		}
		if m.eventData["kind"] != "spawn_refused" {
			t.Fatalf("expected event_data.kind=spawn_refused, got %#v", m.eventData["kind"])
		}
		if m.eventData["role"] != "Reviewer" || m.eventData["machine"] != "workstation" || m.eventData["tool"] != "codex" || m.eventData["model"] != "gpt-6-luna" {
			t.Fatalf("unexpected event_data metadata: %#v", m.eventData)
		}
		if int64(m.eventData["target_thread_id"].(float64)) != 101 || int64(m.eventData["origin_thread_id"].(float64)) != 202 {
			t.Fatalf("unexpected thread IDs in event_data: %#v", m.eventData)
		}
	}
	if !seenThreads[101] || !seenThreads[202] {
		t.Fatalf("expected messages in threads 101 and 202, got %v", seenThreads)
	}
	busChannels := map[string]bool{}
	for _, ev := range bus.events {
		busChannels[ev.Channel] = true
	}
	if !busChannels["thread_101"] || !busChannels["thread_202"] {
		t.Fatalf("expected EventBus wakeup for thread_101 and thread_202, got %v", busChannels)
	}

	// 2. Derived single open thread for a session caller when OriginThreadID is unset.
	svcDerived, orchDerived, _ := newSpawnCatalogTestEnv(
		installations,
		threads,
		[]domain.Thread{threads[303]},
	)
	sessActor := domain.Actor{Kind: domain.ActorSession, UserID: 1, AgentID: 5, SessionID: 55, MachineName: "workstation"}
	_, err = svcDerived.LaunchSession(context.Background(), sessActor, LaunchSessionInput{
		Machine: "workstation",
		Tool:    "codex",
		Model:   "gpt-6-luna",
		Because: "test",
		Role:    "Helper",
	})
	if err == nil {
		t.Fatal("expected pre-flight refusal error")
	}
	if len(orchDerived.sysMsgs) != 1 || orchDerived.sysMsgs[0].threadID != 303 {
		t.Fatalf("expected 1 refusal message in derived origin thread 303, got %+v", orchDerived.sysMsgs)
	}

	// 3. Connector ReportActionResult failed & rejected post to both target & origin threads.
	for _, tc := range []struct {
		name     string
		actionID int64
		state    string
		detail   string
	}{
		{name: "failed", actionID: 701, state: domain.ActionStateFailed, detail: "exit status 1"},
		{name: "rejected", actionID: 702, state: domain.ActionStateRejected, detail: "model not in catalog"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svcR, orchR, busR := newSpawnCatalogTestEnv(installations, threads, nil)
			targetTID := int64(101)
			paramsJSON, _ := json.Marshal(map[string]any{
				"machine":          "workstation",
				"tool":             "codex",
				"model":            "gpt-5.3-codex",
				"role":             "Builder",
				"thread_id":        101,
				"origin_thread_id": 202,
			})
			orchR.actions[tc.actionID] = domain.Action{
				ID:             tc.actionID,
				Type:           domain.ActionTypeSessionSpawn,
				State:          domain.ActionStateInProgress,
				OriginThreadID: &targetTID,
				Parameters:     paramsJSON,
			}
			connActor := domain.Actor{Kind: domain.ActorMachine, UserID: 1, MachineID: 10, MachineName: "workstation"}
			_, err := svcR.ReportActionResult(context.Background(), connActor, tc.actionID, ActionResultInput{
				State:  tc.state,
				Detail: tc.detail,
			})
			if err != nil {
				t.Fatalf("ReportActionResult(%s) failed: %v", tc.state, err)
			}
			if len(orchR.sysMsgs) != 2 {
				t.Fatalf("expected 2 system messages (target + origin), got %d", len(orchR.sysMsgs))
			}
			gotThreads := map[int64]bool{}
			for _, m := range orchR.sysMsgs {
				gotThreads[m.threadID] = true
				if m.eventData["kind"] != "spawn_refused" || m.eventData["model"] != "gpt-5.3-codex" || m.eventData["reason"] != tc.detail {
					t.Fatalf("unexpected event_data: %#v", m.eventData)
				}
			}
			if !gotThreads[101] || !gotThreads[202] {
				t.Fatalf("expected messages in threads 101 and 202, got %v", gotThreads)
			}
			gotCh := map[string]bool{}
			for _, ev := range busR.events {
				gotCh[ev.Channel] = true
			}
			if !gotCh["thread_101"] || !gotCh["thread_202"] {
				t.Fatalf("expected EventBus wakeup for thread_101 and thread_202, got %v", gotCh)
			}
		})
	}
}
