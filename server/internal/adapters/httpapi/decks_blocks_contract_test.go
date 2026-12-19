package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/server/internal/testpg"
)

func TestDecodeDeckChoicesStringsAndObjects(t *testing.T) {
	var raw []json.RawMessage
	if err := json.Unmarshal([]byte(`["Yes", "No", "Redo*"]`), &raw); err != nil {
		t.Fatalf("unmarshal raw choices: %v", err)
	}
	choices, err := decodeDeckChoices(raw)
	if err != nil {
		t.Fatalf("decodeDeckChoices: %v", err)
	}
	if len(choices) != 3 {
		t.Fatalf("expected 3 choices, got %d", len(choices))
	}
	if choices[0].Label != "Yes" || choices[0].Resume {
		t.Fatalf("unexpected choices[0]: %+v", choices[0])
	}
	if choices[2].Label != "Redo" || !choices[2].Resume {
		t.Fatalf("expected trailing '*' to mark resume=true and strip suffix, got %+v", choices[2])
	}

	validated, ref := domain.ValidateDeckChoices(choices)
	if ref != nil {
		t.Fatalf("ValidateDeckChoices refused string choices: %v", ref)
	}
	if validated[0].Key != "yes" || validated[2].Key != "redo" || !validated[2].Resume {
		t.Fatalf("unexpected validated choices: %+v", validated)
	}

	var mixed []json.RawMessage
	if err := json.Unmarshal([]byte(`["Approve", {"label": "Revise", "resume": true}]`), &mixed); err != nil {
		t.Fatalf("unmarshal mixed choices: %v", err)
	}
	mixedChoices, err := decodeDeckChoices(mixed)
	if err != nil {
		t.Fatalf("decodeDeckChoices mixed: %v", err)
	}
	if len(mixedChoices) != 2 || mixedChoices[0].Label != "Approve" || mixedChoices[1].Label != "Revise" || !mixedChoices[1].Resume {
		t.Fatalf("unexpected mixed choices: %+v", mixedChoices)
	}
}

func TestDecksBlocksAndRearmGatewayContractsPostgres(t *testing.T) {
	ctx := context.Background()
	pool := testpg.NewDatabase(t)

	keyRing := domain.SecretKeyRing{
		ActiveKeyID: "k1",
		Keys: map[string][]byte{
			"k1": []byte("0123456789abcdef0123456789abcdef"),
		},
	}
	clk := ports.RealClock{}
	txMgr := postgres.NewTxManager(pool)
	contentRepo := postgres.NewContentRepo(pool)
	bus := &recordingEventBus{}
	objects := newMemObjectStore()
	contentSvc := app.NewContentService(txMgr, contentRepo, objects, clk, keyRing)

	var userID, machineID, agentID, sessionID, threadID int64
	if err := pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin)
		VALUES ('reviewer', 'Reviewer', 'reviewer@example.test', true)
		RETURNING id
	`).Scan(&userID); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO machines (name, kind, owner_user_id)
		VALUES ('worker-box', 'machine', $1)
		RETURNING id
	`, userID).Scan(&machineID); err != nil {
		t.Fatalf("seed machine: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO agents (name, machine_id, agent_type, repo)
		VALUES ('worker', $1, 'codex', 'agora')
		RETURNING id
	`, machineID).Scan(&agentID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO sessions (code, agent_id, role, adapter, wake_mode)
		VALUES ('wrk01', $1, 'author', 'codex', 'push')
		RETURNING id
	`, agentID).Scan(&sessionID); err != nil {
		t.Fatalf("seed session: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO threads (subject, scope, owner_user_id, created_by, state)
		VALUES ('Contract Thread', 'personal', $1, $2, 'open')
		RETURNING id
	`, userID, agentID).Scan(&threadID); err != nil {
		t.Fatalf("seed thread: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role)
		VALUES ($1, $2, $3, 'member')
	`, threadID, agentID, sessionID); err != nil {
		t.Fatalf("seed participant: %v", err)
	}

	opActor := domain.Actor{Kind: domain.ActorOperator, UserID: userID, UserLogin: "reviewer", PlatformAdmin: true}
	agentActor := domain.Actor{Kind: domain.ActorSession, UserID: userID, AgentID: agentID, SessionID: sessionID, SessionCode: "wrk01", AgentName: "worker"}

	var logBuf bytes.Buffer
	rt := &Router{
		deps: Dependencies{
			DB:       pool,
			Content:  contentSvc,
			EventBus: bus,
			Clock:    clk,
			Logger:   slog.New(slog.NewTextHandler(&logBuf, nil)),
		},
		mux: http.NewServeMux(),
	}
	rt.registerContentRoutes()
	rt.registerObjectActionRoutes()

	call := func(method, path string, actor domain.Actor, body any) *httptest.ResponseRecorder {
		var rdr io.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			rdr = bytes.NewReader(raw)
		}
		req := httptest.NewRequest(method, path, rdr)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		req = req.WithContext(context.WithValue(req.Context(), actorContextKey{}, actor))
		rec := httptest.NewRecorder()
		rt.mux.ServeHTTP(rec, req)
		return rec
	}

	// 1. Choices belong to the panels: an older connector that sends them with the deck is
	// refused, so that its deck never reaches the human without its buttons.
	for _, body := range []map[string]any{
		{"title": "Old", "choices": []any{"Yes", "Redo*"}},
		{"title": "Old", "nature": "decide"},
	} {
		if rec := call(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks", threadID), agentActor, body); rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("deck-level choices %v: status=%d body=%s, want 422", body, rec.Code, rec.Body.String())
		}
	}
	recDeck := call(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks", threadID), agentActor, map[string]any{
		"title": "String Choices Deck",
		"state": "ready",
	})
	if recDeck.Code != http.StatusCreated {
		t.Fatalf("create deck: status=%d body=%s", recDeck.Code, recDeck.Body.String())
	}
	var deckResp map[string]any
	_ = json.Unmarshal(recDeck.Body.Bytes(), &deckResp)
	deckID := int64(deckResp["id"].(float64))
	readDeck := func() map[string]any {
		t.Helper()
		rec := call(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/decks/%d", threadID, deckID), opActor, nil)
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("get deck: status=%d body=%s", rec.Code, rec.Body.String())
		}
		return out
	}

	// 1b. A panel without choices asks nothing: no status, no decision, a deck to read.
	recPlain := call(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/blocks", threadID, deckID), agentActor, map[string]any{
		"type": "text", "content": "Just to read.",
	})
	var plain map[string]any
	_ = json.Unmarshal(recPlain.Body.Bytes(), &plain)
	plainBlk, _ := plain["block"].(map[string]any)
	if recPlain.Code != http.StatusCreated || plainBlk["status"] != nil || len(plainBlk["choices"].([]any)) != 0 {
		t.Fatalf("panel without choices: status=%d body=%s", recPlain.Code, recPlain.Body.String())
	}
	if dk := readDeck(); dk["nature"] != "read" || dk["to_review"] != float64(0) || len(dk["choices"].([]any)) != 0 {
		t.Fatalf("deck without choices: nature=%v to_review=%v choices=%v", dk["nature"], dk["to_review"], dk["choices"])
	}
	plainID := int64(plain["id"].(float64))
	if rec := call(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/blocks/%d/status", threadID, plainID), opActor, map[string]any{
		"status": "kept", "version": 1,
	}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("verdict on a panel without choices: status=%d, want 422", rec.Code)
	}

	// 1c. Choices are given to a panel and taken back; the deck follows.
	patchChoices := func(version int, choices []any) map[string]any {
		t.Helper()
		rec := call(http.MethodPatch, fmt.Sprintf("/api/v3/threads/%d/blocks/%d", threadID, plainID), agentActor, map[string]any{
			"version": version, "choices": choices,
		})
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("patch choices: status=%d body=%s", rec.Code, rec.Body.String())
		}
		return out
	}
	withChoices := patchChoices(1, []any{"Yes", "Redo*"})
	choicesOut := withChoices["choices"].([]any)
	if len(choicesOut) != 2 || choicesOut[1].(map[string]any)["resume"] != true || withChoices["status"] != "to_review" {
		t.Fatalf("expected two choices, the second resuming, and to_review: %v", withChoices)
	}
	if dk := readDeck(); dk["nature"] != "decide" || dk["to_review"] != float64(1) {
		t.Fatalf("deck with choices: nature=%v to_review=%v", dk["nature"], dk["to_review"])
	}
	if cleared := patchChoices(2, []any{}); len(cleared["choices"].([]any)) != 0 || cleared["status"] != nil {
		t.Fatalf("cleared choices: %v", cleared)
	}
	if dk := readDeck(); dk["nature"] != "read" {
		t.Fatalf("deck with its choices taken back: nature=%v, want read", dk["nature"])
	}
	if rec := call(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/blocks/%d/archive", threadID, plainID), agentActor, nil); rec.Code != http.StatusOK {
		t.Fatalf("archive panel: status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 2. Add a text block, decide it, edit it in place, verify previous_verdict appears and clears once re-decided.
	recAddText := call(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/blocks", threadID, deckID), agentActor, map[string]any{
		"type":    "text",
		"content": "Initial paragraph for review.",
		"choices": []any{"Yes", "Redo*"},
	})
	if recAddText.Code != http.StatusCreated {
		t.Fatalf("add text block: status=%d body=%s", recAddText.Code, recAddText.Body.String())
	}
	var textBlkResp map[string]any
	_ = json.Unmarshal(recAddText.Body.Bytes(), &textBlkResp)
	textBlkID := int64(textBlkResp["id"].(float64))

	recDecide1 := call(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/blocks/%d/status", threadID, textBlkID), opActor, map[string]any{
		"status":  "yes",
		"version": 1,
	})
	if recDecide1.Code != http.StatusOK {
		t.Fatalf("decide v1: status=%d body=%s", recDecide1.Code, recDecide1.Body.String())
	}

	recEditText := call(http.MethodPatch, fmt.Sprintf("/api/v3/threads/%d/blocks/%d", threadID, textBlkID), agentActor, map[string]any{
		"version": 2,
		"content": "Revised paragraph for review.",
	})
	if recEditText.Code != http.StatusOK {
		t.Fatalf("edit text block: status=%d body=%s", recEditText.Code, recEditText.Body.String())
	}

	// Undecided v3 should surface previous_verdict.
	recDeckV3 := call(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/decks/%d", threadID, deckID), opActor, nil)
	if recDeckV3.Code != http.StatusOK {
		t.Fatalf("get deck v3: status=%d body=%s", recDeckV3.Code, recDeckV3.Body.String())
	}
	var deckV3 map[string]any
	_ = json.Unmarshal(recDeckV3.Body.Bytes(), &deckV3)
	blkV3 := deckV3["blocks"].([]any)[0].(map[string]any)
	if blkV3["previous_verdict"] == nil {
		t.Fatalf("expected previous_verdict on undecided revised block, got %v", blkV3)
	}

	// Re-deciding v3 must clear previous_verdict.
	recDecide2 := call(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/blocks/%d/status", threadID, textBlkID), opActor, map[string]any{
		"status":  "yes",
		"version": 3,
	})
	if recDecide2.Code != http.StatusOK {
		t.Fatalf("decide v3: status=%d body=%s", recDecide2.Code, recDecide2.Body.String())
	}
	recDeckV4 := call(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/decks/%d", threadID, deckID), opActor, nil)
	var deckV4 map[string]any
	_ = json.Unmarshal(recDeckV4.Body.Bytes(), &deckV4)
	blkV4 := deckV4["blocks"].([]any)[0].(map[string]any)
	if blkV4["previous_verdict"] != nil {
		t.Fatalf("expected previous_verdict to clear once decided, got %v", blkV4["previous_verdict"])
	}

	// 3. Anchored remark + reply_ref resuming anchor.
	recRem1 := call(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/blocks/%d/remarks", threadID, textBlkID), opActor, map[string]any{
		"body":   "Check this phrase.",
		"anchor": map[string]any{"quote": "Revised paragraph", "prefix": "", "suffix": " for review."},
	})
	if recRem1.Code != http.StatusCreated {
		t.Fatalf("add anchored remark: status=%d body=%s", recRem1.Code, recRem1.Body.String())
	}
	var rem1Resp map[string]any
	_ = json.Unmarshal(recRem1.Body.Bytes(), &rem1Resp)
	rem1 := rem1Resp["remark"].(map[string]any)
	rem1ID := int64(rem1["id"].(float64))
	anchorOut, ok := rem1["anchor"].(map[string]any)
	if !ok || anchorOut["quote"] != "Revised paragraph" {
		t.Fatalf("expected persisted anchor in remark response, got %v", rem1["anchor"])
	}
	if rem1["anchor_version"] == nil {
		t.Fatalf("expected anchor_version to default to block version, got nil")
	}

	recRem2 := call(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/blocks/%d/remarks", threadID, textBlkID), agentActor, map[string]any{
		"body":      "Fixed the phrasing.",
		"reply_ref": rem1ID,
	})
	if recRem2.Code != http.StatusCreated {
		t.Fatalf("add reply_ref remark: status=%d body=%s", recRem2.Code, recRem2.Body.String())
	}
	var rem2Resp map[string]any
	_ = json.Unmarshal(recRem2.Body.Bytes(), &rem2Resp)
	if rem2Resp["anchor_resumed"] != true {
		t.Fatalf("expected anchor_resumed=true, got %v", rem2Resp["anchor_resumed"])
	}
	rem2 := rem2Resp["remark"].(map[string]any)
	anchorOut2, ok := rem2["anchor"].(map[string]any)
	if !ok || anchorOut2["quote"] != "Revised paragraph" {
		t.Fatalf("expected resumed anchor on reply remark, got %v", rem2["anchor"])
	}

	// 4. Upload two attachments, create attachment block, PATCH block with new attachment, and verify /versions contract.
	att1, err := contentSvc.UploadAttachment(ctx, agentActor, threadID, app.UploadAttachmentInput{
		Name:               "v1.txt",
		ContentType:        "text/plain",
		Data:               []byte("first file"),
		SkipCarrierMessage: true,
	})
	if err != nil {
		t.Fatalf("upload att1: %v", err)
	}
	att2, err := contentSvc.UploadAttachment(ctx, agentActor, threadID, app.UploadAttachmentInput{
		Name:               "v2.txt",
		ContentType:        "text/plain",
		Data:               []byte("second file"),
		SkipCarrierMessage: true,
	})
	if err != nil {
		t.Fatalf("upload att2: %v", err)
	}
	recAddAtt := call(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/blocks", threadID, deckID), agentActor, map[string]any{
		"type":       "attachment",
		"attachment": att1.ID,
		"caption":    "Version one",
	})
	if recAddAtt.Code != http.StatusCreated {
		t.Fatalf("add attachment block: status=%d body=%s", recAddAtt.Code, recAddAtt.Body.String())
	}
	var attBlkResp map[string]any
	_ = json.Unmarshal(recAddAtt.Body.Bytes(), &attBlkResp)
	attBlkID := int64(attBlkResp["id"].(float64))

	// PATCH attachment block with new attachment ID.
	recPatchAtt := call(http.MethodPatch, fmt.Sprintf("/api/v3/threads/%d/blocks/%d", threadID, attBlkID), agentActor, map[string]any{
		"version":    1,
		"attachment": att2.ID,
	})
	if recPatchAtt.Code != http.StatusOK {
		t.Fatalf("patch block attachment: status=%d body=%s", recPatchAtt.Code, recPatchAtt.Body.String())
	}
	var patchedBlk map[string]any
	_ = json.Unmarshal(recPatchAtt.Body.Bytes(), &patchedBlk)
	if int64(patchedBlk["attachment"].(map[string]any)["id"].(float64)) != att2.ID {
		t.Fatalf("expected updated attachment %d, got %v", att2.ID, patchedBlk["attachment"])
	}

	// PATCH text block with attachment must fail with 422.
	recPatchBad := call(http.MethodPatch, fmt.Sprintf("/api/v3/threads/%d/blocks/%d", threadID, textBlkID), agentActor, map[string]any{
		"version":    4,
		"attachment": att2.ID,
	})
	if recPatchBad.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 patching attachment on text block, got %d body=%s", recPatchBad.Code, recPatchBad.Body.String())
	}

	// GET /versions must expose block, versions, items, attachment, and piece_id.
	recVers := call(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/blocks/%d/versions", threadID, attBlkID), opActor, nil)
	if recVers.Code != http.StatusOK {
		t.Fatalf("get block versions: status=%d body=%s", recVers.Code, recVers.Body.String())
	}
	var versResp map[string]any
	_ = json.Unmarshal(recVers.Body.Bytes(), &versResp)
	if versResp["block"] == nil {
		t.Fatalf("expected 'block' in versions response, got %v", versResp)
	}
	versList, ok := versResp["versions"].([]any)
	if !ok || len(versList) < 2 {
		t.Fatalf("expected >=2 entries in 'versions', got %v", versResp["versions"])
	}
	itemsList, ok := versResp["items"].([]any)
	if !ok || len(itemsList) != len(versList) {
		t.Fatalf("expected 'items' to match 'versions', got %v", versResp["items"])
	}
	latestVer := versList[0].(map[string]any)
	if int64(latestVer["attachment"].(float64)) != att2.ID || int64(latestVer["piece_id"].(float64)) != att2.ID {
		t.Fatalf("expected attachment and piece_id to equal %d, got %v", att2.ID, latestVer)
	}

	// 5. RearmGateway deterministic code persistence across simulated server restart.
	gwCreated, err := contentSvc.CreateGateway(ctx, opActor, threadID, app.CreateGatewayInput{
		Name:          "Guest Reviewer",
		DurationHours: 24,
	})
	if err != nil {
		t.Fatalf("CreateGateway: %v", err)
	}
	origSalt := gwCreated.Gateway.Salt
	rearmed, err := contentSvc.RearmGateway(ctx, opActor, threadID, gwCreated.Gateway.ID, 48, nil)
	if err != nil {
		t.Fatalf("RearmGateway: %v", err)
	}
	if rearmed.Code == "" || rearmed.Code == gwCreated.Code {
		t.Fatalf("expected fresh rearmed code distinct from initial code, got %q", rearmed.Code)
	}
	if rearmed.Gateway.Salt == "" || rearmed.Gateway.Salt == origSalt {
		t.Fatalf("expected fresh salt persisted on rearm, orig=%q new=%q", origSalt, rearmed.Gateway.Salt)
	}

	// Simulate server restart: construct a fresh ContentService with empty pendingCodes cache.
	restartedSvc := app.NewContentService(txMgr, contentRepo, objects, clk, keyRing)
	reloadedGW, err := contentRepo.GetGatewayByID(ctx, gwCreated.Gateway.ID)
	if err != nil {
		t.Fatalf("GetGatewayByID after restart: %v", err)
	}
	recoveredCode, ok := restartedSvc.RecomputeGatewayCode(reloadedGW, clk.Now().UTC())
	if !ok || recoveredCode != rearmed.Code {
		t.Fatalf("expected RecomputeGatewayCode after restart to recover %q, got %q (ok=%v)", rearmed.Code, recoveredCode, ok)
	}
	if !strings.HasPrefix(recoveredCode, "agp-") {
		t.Fatalf("expected agp- prefix on recovered code, got %q", recoveredCode)
	}
}
