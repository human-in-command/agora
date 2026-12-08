package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"sync"
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/testpg"
)

func TestWakeupScheduleSpecToEveryTimesUnit(t *testing.T) {
	// 2026-12-03 is a Thursday (10:00 UTC = 11:00 Europe/Paris).
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)

	// 1. Time-of-day (`to`) + weekday recurrence (`every`) + count (`times`).
	times4 := 4
	res, ref := domain.ParseWakeupScheduleSpec(domain.WakeupScheduleSpec{
		To:    "09:00",
		Every: "lun,jeu",
		Times: &times4,
	}, now)
	if ref != nil {
		t.Fatalf("expected valid weekday schedule, got refusal: %+v", ref)
	}
	if res.Days != "1,4" {
		t.Fatalf("days = %q, want 1,4", res.Days)
	}
	if res.Count != 4 {
		t.Fatalf("count = %d, want 4", res.Count)
	}
	if !res.EndsAt.After(res.FirstFireAt) {
		t.Fatalf("expected ends_at (%s) > first_fire_at (%s)", res.EndsAt, res.FirstFireAt)
	}

	// 2. Relative delay + every_interval + times.
	times3 := 3
	res2, ref := domain.ParseWakeupScheduleSpec(domain.WakeupScheduleSpec{
		In:            "30m",
		EveryInterval: "15m",
		Times:         &times3,
	}, now)
	if ref != nil {
		t.Fatalf("expected valid interval+times schedule, got refusal: %+v", ref)
	}
	if res2.IntervalSeconds == nil || *res2.IntervalSeconds != 900 {
		t.Fatalf("interval = %v, want 900", res2.IntervalSeconds)
	}
	if wantEnd := res2.FirstFireAt.Add(30 * time.Minute); !res2.EndsAt.Equal(wantEnd) {
		t.Fatalf("ends_at = %s, want %s", res2.EndsAt, wantEnd)
	}

	// 3. Reject both `until` and `times`.
	if _, ref := domain.ParseWakeupScheduleSpec(domain.WakeupScheduleSpec{
		In:            "30m",
		EveryInterval: "15m",
		Until:         "2h",
		Times:         &times3,
	}, now); ref == nil {
		t.Fatalf("expected refusal when both until and times are set")
	}
}

type syncedLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncedLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncedLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestBlindspotParityGapsIntegration(t *testing.T) {
	ctx := context.Background()
	pool := testpg.NewDatabase(t)

	clk := &mutableTestClock{now: time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)}
	txMgr := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machRepo := postgres.NewMachineRepo(pool)
	sessRepo := postgres.NewSessionRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	contentRepo := postgres.NewContentRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	ephemeral := postgres.NewEphemeralStore(pool, clk)
	bus := &recordingEventBus{}
	objects := newMemObjectStore()

	gwRepo := postgres.NewGatewayRepo(pool)
	uiRepo := postgres.NewUIRepo(pool)
	msgSvc := app.NewMessagingService(txMgr, msgRepo, authRepo, bus, clk)
	contentSvc := app.NewContentService(txMgr, contentRepo, objects, clk, domain.SecretKeyRing{})
	orchSvc := app.NewOrchestrationService(txMgr, orchRepo, machRepo, sessRepo, msgSvc, bus, clk)
	orchSvc.SetEphemeralStore(ephemeral)
	authSvc := app.NewAuthService(txMgr, authRepo, machRepo, sessRepo, gwRepo, clk)
	enrSvc := app.NewEnrollmentService(txMgr, authRepo, machRepo, clk)
	machSvc := app.NewMachineService(machRepo)
	sessSvc := app.NewSessionService(txMgr, sessRepo, ephemeral, clk, "test-f2")
	uiSvc := app.NewUIService(uiRepo, clk, "test-f2")

	logBuf := &syncedLogBuffer{}
	logger := slog.New(slog.NewJSONHandler(logBuf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	router := NewRouter(Dependencies{
		Version:       "test-f2",
		Clock:         clk,
		Logger:        logger,
		DB:            pool,
		Auth:          authSvc,
		Enrollment:    enrSvc,
		Machines:      machSvc,
		Sessions:      sessSvc,
		Messaging:     msgSvc,
		Content:       contentSvc,
		Orchestration: orchSvc,
		UI:            uiSvc,
		EventBus:      bus,
		Ephemeral:     ephemeral,
	})
	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)

	httpClient := &http.Client{Timeout: 10 * time.Second}
	doJSON := func(method, path string, body any, headers map[string]string, cookies []*http.Cookie) (*http.Response, map[string]any) {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatalf("marshal %s %s: %v", method, path, err)
			}
			rdr = bytes.NewReader(raw)
		}
		req, err := http.NewRequest(method, srv.URL+path, rdr)
		if err != nil {
			t.Fatalf("new req %s %s: %v", method, path, err)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		for _, c := range cookies {
			req.AddCookie(c)
		}
		resp, err := httpClient.Do(req)
		if err != nil {
			t.Fatalf("do %s %s: %v", method, path, err)
		}
		rawResp, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		var out map[string]any
		_ = json.Unmarshal(rawResp, &out)
		if out == nil {
			out = map[string]any{"_raw": string(rawResp)}
		}
		return resp, out
	}

	// Setup operator account.
	setupResp, _ := doJSON(http.MethodPost, "/api/v3/ui/setup", map[string]any{
		"login":             "operator",
		"email":             "operator@example.test",
		"display_name":      "Operator",
		"organization_name": "Test Org",
		"personal_code":     "secret-pass-1234",
	}, map[string]string{"X-Agora-Interface": "1"}, nil)
	if setupResp.StatusCode != http.StatusCreated {
		t.Fatalf("setup status = %d", setupResp.StatusCode)
	}
	opCookies := setupResp.Cookies()
	opHeaders := map[string]string{"X-Agora-Interface": "1"}

	// --- 1. Installation code enrollment: create -> verify -> exchange -> connector/revoke ---
	instCodeResp, instCodeBody := doJSON(http.MethodPost, "/api/v3/ui/installations", map[string]any{}, opHeaders, opCookies)
	if instCodeResp.StatusCode != http.StatusCreated {
		t.Fatalf("create installation code status=%d body=%v", instCodeResp.StatusCode, instCodeBody)
	}
	instCode, _ := instCodeBody["code"].(string)
	if len(instCode) != 9 || instCode[4] != '-' {
		t.Fatalf("expected XXXX-XXXX installation code, got %q: %v", instCode, instCodeBody)
	}
	for i, ch := range instCode {
		if i == 4 {
			continue
		}
		if !strings.ContainsRune("23456789ABCDEFGHJKMNPQRSTVWXYZ", ch) {
			t.Fatalf("installation code %q contains character %q outside unambiguous alphabet", instCode, ch)
		}
	}

	// Verify unbound code with free name (public route, no auth).
	verResp, verBody := doJSON(http.MethodPost, "/api/v3/enroll/installation/verify", map[string]any{
		"code":    instCode,
		"machine": "workstation-f2",
	}, nil, nil)
	if verResp.StatusCode != http.StatusOK || verBody["state"] != "free" {
		t.Fatalf("verify installation code status=%d body=%v", verResp.StatusCode, verBody)
	}

	// Exchange code for agora2- machine token (public route, no auth).
	exchResp, exchBody := doJSON(http.MethodPost, "/api/v3/enroll/installation", map[string]any{
		"code":    instCode,
		"machine": "workstation-f2",
	}, nil, nil)
	if exchResp.StatusCode != http.StatusOK {
		t.Fatalf("exchange installation code status=%d body=%v", exchResp.StatusCode, exchBody)
	}
	machToken, _ := exchBody["token"].(string)
	if !strings.HasPrefix(machToken, "agora2-") {
		t.Fatalf("expected agora2- token, got %q", machToken)
	}
	if exchBody["machine"] != "workstation-f2" {
		t.Fatalf("expected machine workstation-f2, got %v", exchBody["machine"])
	}

	// Reusing the same installation code must fail with 409.
	reuseResp, _ := doJSON(http.MethodPost, "/api/v3/enroll/installation", map[string]any{
		"code":    instCode,
		"machine": "workstation-f2",
	}, nil, nil)
	if reuseResp.StatusCode != http.StatusConflict {
		t.Fatalf("reusing installation code status=%d, want 409", reuseResp.StatusCode)
	}

	// Declare a second installation code to test connector/revoke without losing our main token.
	instCodeResp2, instCodeBody2 := doJSON(http.MethodPost, "/api/v3/ui/installations", map[string]any{}, opHeaders, opCookies)
	if instCodeResp2.StatusCode != http.StatusCreated {
		t.Fatalf("create second installation code status=%d", instCodeResp2.StatusCode)
	}
	exchResp2, exchBody2 := doJSON(http.MethodPost, "/api/v3/enroll/installation", map[string]any{
		"code":    instCodeBody2["code"],
		"machine": "temp-box",
	}, nil, nil)
	if exchResp2.StatusCode != http.StatusOK {
		t.Fatalf("exchange second installation code status=%d", exchResp2.StatusCode)
	}
	tempToken, _ := exchBody2["token"].(string)
	revResp, revBody := doJSON(http.MethodPost, "/api/v3/connector/revoke", map[string]any{
		"reason": "legacy cleanup",
	}, map[string]string{"X-Agora-Token": tempToken}, nil)
	if revResp.StatusCode != http.StatusOK || revBody["revoked"] != true {
		t.Fatalf("connector/revoke status=%d body=%v", revResp.StatusCode, revBody)
	}
	// Revoked token must now be rejected on /api/v3/me.
	afterRevResp, _ := doJSON(http.MethodGet, "/api/v3/me", nil, map[string]string{"X-Agora-Token": tempToken}, nil)
	if afterRevResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("revoked token on /api/v3/me status=%d, want 401", afterRevResp.StatusCode)
	}

	// Register an installation on workstation-f2 so browse and session work.
	machHeaders := map[string]string{"X-Agora-Token": machToken}
	instPutResp, _ := doJSON(http.MethodPut, "/api/v3/connector/installations", map[string]any{
		"installations": []map[string]any{
			{"tool": "claude", "version": "1.0.0", "provider": "anthropic"},
		},
	}, machHeaders, nil)
	if instPutResp.StatusCode != http.StatusOK {
		t.Fatalf("put installations status=%d", instPutResp.StatusCode)
	}

	// Declare an agent session.
	sessResp, sessBody := doJSON(http.MethodPost, "/api/v3/sessions", map[string]any{
		"name":        "worker-f2",
		"agent_type":  "claude-code",
		"repo":        "acme/app",
		"role":        "coder",
		"adapter":     "claude-code",
		"session_key": "conv-f2-1",
	}, machHeaders, nil)
	if sessResp.StatusCode != http.StatusOK && sessResp.StatusCode != http.StatusCreated {
		t.Fatalf("declare session status=%d body=%v", sessResp.StatusCode, sessBody)
	}
	sessID := int64(sessBody["session_id"].(float64))
	sessCode, _ := sessBody["code"].(string)
	sessHeaders := map[string]string{
		"X-Agora-Token":   machToken,
		"X-Agora-Session": sessCode,
	}

	// Declare a second session to serve as co-participant in the thread.
	peerResp, peerBody := doJSON(http.MethodPost, "/api/v3/sessions", map[string]any{
		"name":        "reviewer-f2",
		"agent_type":  "claude-code",
		"repo":        "acme/app",
		"role":        "reviewer",
		"adapter":     "claude-code",
		"session_key": "conv-f2-2",
	}, machHeaders, nil)
	if peerResp.StatusCode != http.StatusOK && peerResp.StatusCode != http.StatusCreated {
		t.Fatalf("declare peer session status=%d body=%v", peerResp.StatusCode, peerBody)
	}
	peerCode, _ := peerBody["code"].(string)
	peerHeaders := map[string]string{
		"X-Agora-Token":   machToken,
		"X-Agora-Session": peerCode,
	}

	// --- 2. GET /api/v3/me ---
	meResp, meBody := doJSON(http.MethodGet, "/api/v3/me", nil, sessHeaders, nil)
	if meResp.StatusCode != http.StatusOK || meBody["machine"] != "workstation-f2" {
		t.Fatalf("GET /api/v3/me status=%d body=%v", meResp.StatusCode, meBody)
	}

	// --- 3. Create thread + P1 thread management (rename, access, goal, decisions) ---
	thResp, thBody := doJSON(http.MethodPost, "/api/v3/threads", map[string]any{
		"subject":      "Initial thread subject",
		"goal":         "Initial goal",
		"participants": []string{"reviewer-f2@workstation-f2"},
	}, sessHeaders, nil)
	if thResp.StatusCode != http.StatusCreated {
		t.Fatalf("create thread status=%d body=%v", thResp.StatusCode, thBody)
	}
	thObj, _ := thBody["thread"].(map[string]any)
	var threadID int64
	if thObj != nil {
		threadID = int64(thObj["id"].(float64))
	} else {
		threadID = int64(thBody["id"].(float64))
	}

	renResp, renBody := doJSON(http.MethodPatch, fmt.Sprintf("/api/v3/threads/%d", threadID), map[string]any{
		"subject": "Renamed thread subject",
	}, sessHeaders, nil)
	if renResp.StatusCode != http.StatusOK || renBody["subject"] != "Renamed thread subject" || renBody["renamed"] != true {
		t.Fatalf("PATCH thread rename status=%d body=%v", renResp.StatusCode, renBody)
	}

	accResp, accBody := doJSON(http.MethodPut, fmt.Sprintf("/api/v3/threads/%d/access", threadID), map[string]any{
		"access": "invitation",
	}, sessHeaders, nil)
	if accResp.StatusCode != http.StatusOK || accBody["access"] != "invitation" || accBody["changed"] != true {
		t.Fatalf("PUT thread access status=%d body=%v", accResp.StatusCode, accBody)
	}

	goalResp, goalBody := doJSON(http.MethodPut, fmt.Sprintf("/api/v3/threads/%d/goal", threadID), map[string]any{
		"goal": "Ship parity gaps cleanly",
	}, sessHeaders, nil)
	if goalResp.StatusCode != http.StatusOK || goalBody["goal"] != "Ship parity gaps cleanly" {
		t.Fatalf("PUT thread goal status=%d body=%v", goalResp.StatusCode, goalBody)
	}

	decResp, decBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decisions", threadID), map[string]any{
		"text": "Keep all parity handlers in a dedicated file",
	}, sessHeaders, nil)
	if decResp.StatusCode != http.StatusCreated || decBody["id"] == nil {
		t.Fatalf("POST thread decision status=%d body=%v", decResp.StatusCode, decBody)
	}

	// --- 4. Message hide / unhide / soft-delete ---
	msgResp, msgBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID), map[string]any{
		"content": "Temporary note to hide",
	}, sessHeaders, nil)
	if msgResp.StatusCode != http.StatusCreated {
		t.Fatalf("post message status=%d body=%v", msgResp.StatusCode, msgBody)
	}
	msgObj, _ := msgBody["message"].(map[string]any)
	msgID := int64(msgObj["id"].(float64))

	// Foreign author cannot hide another agent's message (403).
	forbidHideResp, _ := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages/%d/hide", threadID, msgID), nil, peerHeaders, nil)
	if forbidHideResp.StatusCode != http.StatusForbidden {
		t.Fatalf("foreign author hide status=%d, want 403", forbidHideResp.StatusCode)
	}

	hideResp, hideBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages/%d/hide", threadID, msgID), nil, sessHeaders, nil)
	if hideResp.StatusCode != http.StatusOK || hideBody["hidden"] != true || hideBody["already"] != false {
		t.Fatalf("hide message status=%d body=%v", hideResp.StatusCode, hideBody)
	}
	// Hide response must return author as an identity object (not a bare string)
	// and expose hidden_at / hidden_by matching GET /messages?hidden=true.
	hideAuthor, ok := hideBody["author"].(map[string]any)
	if !ok || hideAuthor["handle"] == "" {
		t.Fatalf("hide response author must be an identity object, got %T (%v)", hideBody["author"], hideBody["author"])
	}
	if hideBody["hidden_at"] == nil || hideBody["hidden_at"] == "" {
		t.Fatalf("hide response missing hidden_at: %v", hideBody)
	}
	hideBy, ok := hideBody["hidden_by"].(string)
	if !ok || hideBy == "" {
		t.Fatalf("hide response missing hidden_by: %v", hideBody)
	}
	listHiddenResp, listHiddenBody := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages?after=0&hidden=true", threadID), nil, sessHeaders, nil)
	if listHiddenResp.StatusCode != http.StatusOK {
		t.Fatalf("GET messages?hidden=true status=%d body=%v", listHiddenResp.StatusCode, listHiddenBody)
	}
	var listedMsg map[string]any
	items, _ := listHiddenBody["items"].([]any)
	for _, raw := range items {
		m, _ := raw.(map[string]any)
		if int64(m["id"].(float64)) == msgID {
			listedMsg = m
			break
		}
	}
	if listedMsg == nil {
		t.Fatalf("hidden message %d not found in GET /messages?hidden=true", msgID)
	}
	listedAuthor, ok := listedMsg["author"].(map[string]any)
	if !ok || listedAuthor["handle"] != hideAuthor["handle"] {
		t.Fatalf("hide author %v does not match GET /messages author %v", hideAuthor, listedMsg["author"])
	}
	if listedMsg["hidden_by"] != hideBody["hidden_by"] || listedMsg["hidden_at"] != hideBody["hidden_at"] {
		t.Fatalf("hide response (hidden_by=%v hidden_at=%v) does not match GET /messages (hidden_by=%v hidden_at=%v)",
			hideBody["hidden_by"], hideBody["hidden_at"], listedMsg["hidden_by"], listedMsg["hidden_at"])
	}
	// Repeating hide is idempotent (`already: true`).
	hideAgainResp, hideAgainBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages/%d/hide", threadID, msgID), nil, sessHeaders, nil)
	if hideAgainResp.StatusCode != http.StatusOK || hideAgainBody["already"] != true {
		t.Fatalf("repeat hide status=%d body=%v", hideAgainResp.StatusCode, hideAgainBody)
	}
	// Unhide restores it and clears hidden_at / hidden_by while keeping the author identity object.
	unhideResp, unhideBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages/%d/unhide", threadID, msgID), nil, sessHeaders, nil)
	if unhideResp.StatusCode != http.StatusOK || unhideBody["hidden"] != false || unhideBody["already"] != false {
		t.Fatalf("unhide message status=%d body=%v", unhideResp.StatusCode, unhideBody)
	}
	if unhideAuthor, ok := unhideBody["author"].(map[string]any); !ok || unhideAuthor["handle"] != hideAuthor["handle"] {
		t.Fatalf("unhide response author must be an identity object matching %v, got %T (%v)", hideAuthor["handle"], unhideBody["author"], unhideBody["author"])
	}
	if unhideBody["hidden_at"] != nil || unhideBody["hidden_by"] != nil {
		t.Fatalf("unhide response must clear hidden_at/hidden_by, got hidden_at=%v hidden_by=%v", unhideBody["hidden_at"], unhideBody["hidden_by"])
	}
	// DELETE soft-hides it as well (UI contract).
	delResp, delBody := doJSON(http.MethodDelete, fmt.Sprintf("/api/v3/threads/%d/messages/%d?reason=cleanup", threadID, msgID), nil, opHeaders, opCookies)
	if delResp.StatusCode != http.StatusOK || delBody["hidden"] != true {
		t.Fatalf("DELETE message status=%d body=%v", delResp.StatusCode, delBody)
	}
	if _, ok := delBody["author"].(map[string]any); !ok {
		t.Fatalf("DELETE response author must be an identity object, got %T (%v)", delBody["author"], delBody["author"])
	}
	if delBody["hidden_by"] == nil || delBody["hidden_by"] == "" {
		t.Fatalf("DELETE response missing hidden_by: %v", delBody)
	}

	// --- 5. Request detail: GET /api/v3/requests/{message_id} ---
	reqPostResp, reqPostBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/requests", threadID), map[string]any{
		"content": "Please review this design",
		"to":      []string{"reviewer-f2@workstation-f2"},
	}, sessHeaders, nil)
	if reqPostResp.StatusCode != http.StatusCreated {
		t.Fatalf("create request status=%d body=%v", reqPostResp.StatusCode, reqPostBody)
	}
	reqMsgObj, _ := reqPostBody["message"].(map[string]any)
	reqMsgID := int64(reqMsgObj["id"].(float64))

	getReqResp, getReqBody := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/requests/%d", reqMsgID), nil, sessHeaders, nil)
	if getReqResp.StatusCode != http.StatusOK || int64(getReqBody["id"].(float64)) != reqMsgID {
		t.Fatalf("GET /api/v3/requests/%d status=%d body=%v", reqMsgID, getReqResp.StatusCode, getReqBody)
	}
	if thField, ok := getReqBody["thread"].(map[string]any); !ok || int64(thField["id"].(float64)) != threadID {
		t.Fatalf("GET /api/v3/requests/%d missing thread info: %v", reqMsgID, getReqBody)
	}

	// --- 6. Breadcrumbs: POST then GET /api/v3/breadcrumbs ---
	bcPostResp, _ := doJSON(http.MethodPost, "/api/v3/breadcrumbs", map[string]any{
		"to":        "worker-f2@workstation-f2",
		"thread_id": threadID,
		"line":      "Check build output",
	}, sessHeaders, nil)
	if bcPostResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/v3/breadcrumbs status=%d", bcPostResp.StatusCode)
	}
	bcGetResp, bcGetBody := doJSON(http.MethodGet, "/api/v3/breadcrumbs?after=0&limit=10", nil, sessHeaders, nil)
	if bcGetResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v3/breadcrumbs status=%d body=%v", bcGetResp.StatusCode, bcGetBody)
	}
	bcItems, _ := bcGetBody["items"].([]any)
	if len(bcItems) == 0 {
		t.Fatalf("expected at least 1 breadcrumb item, got %v", bcGetBody)
	}

	// --- 7. Attachment upload + archive & restore ---
	var mpBuf bytes.Buffer
	mpWriter := multipart.NewWriter(&mpBuf)
	partHeader := make(textproto.MIMEHeader)
	partHeader.Set("Content-Disposition", `form-data; name="file"; filename="sample.png"`)
	partHeader.Set("Content-Type", "image/png")
	part, err := mpWriter.CreatePart(partHeader)
	if err != nil {
		t.Fatalf("create multipart part: %v", err)
	}
	_, _ = part.Write(makeSamplePNGBytes(t))
	_ = mpWriter.Close()
	upReq, _ := http.NewRequest(http.MethodPost, fmt.Sprintf("%s/api/v3/threads/%d/attachments", srv.URL, threadID), &mpBuf)
	upReq.Header.Set("Content-Type", mpWriter.FormDataContentType())
	for k, v := range sessHeaders {
		upReq.Header.Set(k, v)
	}
	upResp, err := httpClient.Do(upReq)
	if err != nil {
		t.Fatalf("upload attachment: %v", err)
	}
	var upBody map[string]any
	_ = json.NewDecoder(upResp.Body).Decode(&upBody)
	upResp.Body.Close()
	if upResp.StatusCode != http.StatusCreated {
		t.Fatalf("upload attachment status=%d body=%v", upResp.StatusCode, upBody)
	}
	attObj, _ := upBody["attachment"].(map[string]any)
	attID := int64(attObj["id"].(float64))

	archAttResp, archAttBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/attachments/%d/archive", threadID, attID), nil, sessHeaders, nil)
	if archAttResp.StatusCode != http.StatusOK || archAttBody["archived"] != true || archAttBody["already"] != false {
		t.Fatalf("archive attachment status=%d body=%v", archAttResp.StatusCode, archAttBody)
	}
	restAttResp, restAttBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/attachments/%d/restore", threadID, attID), nil, sessHeaders, nil)
	if restAttResp.StatusCode != http.StatusOK || restAttBody["archived"] != false || restAttBody["already"] != false {
		t.Fatalf("restore attachment status=%d body=%v", restAttResp.StatusCode, restAttBody)
	}

	// --- 8. Review deck: AddBlock with `after` & `confirm`, GET block, PATCH block ---
	deckResp, deckBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks", threadID), map[string]any{
		"title": "Parity Review Deck",
	}, sessHeaders, nil)
	if deckResp.StatusCode != http.StatusCreated {
		t.Fatalf("create deck status=%d body=%v", deckResp.StatusCode, deckBody)
	}
	deckObj, _ := deckBody["deck"].(map[string]any)
	var deckID int64
	if deckObj != nil {
		deckID = int64(deckObj["id"].(float64))
	} else {
		deckID = int64(deckBody["id"].(float64))
	}

	b1Resp, b1Body := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/blocks", threadID, deckID), map[string]any{
		"type":    "text",
		"content": "First block",
	}, sessHeaders, nil)
	if b1Resp.StatusCode != http.StatusCreated || int(b1Body["position"].(float64)) != 1 {
		t.Fatalf("add block 1 status=%d body=%v", b1Resp.StatusCode, b1Body)
	}
	b1ID := int64(b1Body["id"].(float64))

	// Insert block 2 at top (`after: 0`) with `confirm: true`.
	b2Resp, b2Body := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/blocks", threadID, deckID), map[string]any{
		"type":    "text",
		"content": "Inserted at top",
		"after":   0,
		"confirm": true,
	}, sessHeaders, nil)
	if b2Resp.StatusCode != http.StatusCreated || int(b2Body["position"].(float64)) != 1 {
		t.Fatalf("add block 2 at top status=%d body=%v", b2Resp.StatusCode, b2Body)
	}
	b2ID := int64(b2Body["id"].(float64))

	// GET block 1 should now be at position 2.
	getB1Resp, getB1Body := doJSON(http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/blocks/%d", threadID, b1ID), nil, sessHeaders, nil)
	if getB1Resp.StatusCode != http.StatusOK || int(getB1Body["position"].(float64)) != 2 {
		t.Fatalf("GET block 1 after top insert status=%d body=%v", getB1Resp.StatusCode, getB1Body)
	}

	// PATCH block 2 content with version 1 -> bumps to version 2.
	patchB2Resp, patchB2Body := doJSON(http.MethodPatch, fmt.Sprintf("/api/v3/threads/%d/blocks/%d", threadID, b2ID), map[string]any{
		"version": 1,
		"content": "Updated top block",
	}, sessHeaders, nil)
	if patchB2Resp.StatusCode != http.StatusOK || int(patchB2Body["version"].(float64)) != 2 || patchB2Body["content"] != "Updated top block" {
		t.Fatalf("PATCH block 2 status=%d body=%v", patchB2Resp.StatusCode, patchB2Body)
	}
	// Stale version 1 must be refused with 409.
	staleResp, _ := doJSON(http.MethodPatch, fmt.Sprintf("/api/v3/threads/%d/blocks/%d", threadID, b2ID), map[string]any{
		"version": 1,
		"content": "Should conflict",
	}, sessHeaders, nil)
	if staleResp.StatusCode != http.StatusConflict {
		t.Fatalf("stale PATCH block status=%d, want 409", staleResp.StatusCode)
	}

	// --- 9. Wakeups with `to`, `every`, `times` (API + UI preview) ---
	wkResp, wkBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/wakeups", threadID), map[string]any{
		"body":  "Weekly standup check",
		"to":    "09:00",
		"every": "mon,thu",
		"times": 4,
	}, sessHeaders, nil)
	if wkResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST wakeup to/every/times status=%d body=%v", wkResp.StatusCode, wkBody)
	}
	wkObj, _ := wkBody["wakeup"].(map[string]any)
	if wkObj["days"] != "1,4" {
		t.Fatalf("wakeup days = %v, want 1,4", wkObj["days"])
	}

	prevResp, prevBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/wakeups/preview", threadID), map[string]any{
		"to":    "09:00",
		"every": "lun,jeu",
		"times": 5,
	}, opHeaders, opCookies)
	if prevResp.StatusCode != http.StatusOK || int(prevBody["count"].(float64)) != 5 {
		t.Fatalf("POST ui wakeup preview status=%d body=%v", prevResp.StatusCode, prevBody)
	}

	// --- 10. Handoffs with `reasoning` and `confirm` ---
	hoResp, hoBody := doJSON(http.MethodPost, fmt.Sprintf("/api/v3/sessions/%d/handoffs", sessID), map[string]any{
		"reason":    "context full",
		"model":     "opus",
		"reasoning": "high",
		"confirm":   true,
	}, sessHeaders, nil)
	if hoResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST handoff status=%d body=%v", hoResp.StatusCode, hoBody)
	}
	handoffID := int64(hoBody["id"].(float64))
	var rawParams []byte
	if err := pool.QueryRow(ctx, `SELECT parameters FROM handoffs WHERE id = $1`, handoffID).Scan(&rawParams); err != nil {
		t.Fatalf("read handoff parameters: %v", err)
	}
	var hoParams map[string]any
	_ = json.Unmarshal(rawParams, &hoParams)
	if hoParams["reasoning"] != "high" || hoParams["confirm"] != true {
		t.Fatalf("handoff parameters = %v, want reasoning=high and confirm=true", hoParams)
	}

	// --- 11. POST /api/v3/ui/machines/browse with simulated connector ---
	var browseDone sync.WaitGroup
	browseDone.Add(1)
	go func() {
		defer browseDone.Done()
		for i := 0; i < 40; i++ {
			aResp, aBody := doJSON(http.MethodGet, "/api/v3/connector/actions", nil, machHeaders, nil)
			if aResp.StatusCode == http.StatusOK {
				acts, _ := aBody["actions"].([]any)
				for _, item := range acts {
					act, _ := item.(map[string]any)
					if act["type"] == domain.ActionTypeHostFSBrowse {
						aid := int64(act["id"].(float64))
						doJSON(http.MethodPost, fmt.Sprintf("/api/v3/connector/actions/%d/result", aid), map[string]any{
							"status": "done",
							"data": map[string]any{
								"path":      "/workspace/app",
								"parent":    "/workspace",
								"root":      "/workspace",
								"truncated": false,
								"entries": []map[string]any{
									{"name": "src", "path": "/workspace/app/src", "repository": true, "to_approve": false},
								},
							},
						}, machHeaders, nil)
						return
					}
				}
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()

	browseResp, browseBody := doJSON(http.MethodPost, "/api/v3/ui/machines/browse", map[string]any{
		"machine": "workstation-f2",
		"tool":    "claude",
		"path":    "/workspace/app",
		"wait_ms": 4000,
	}, opHeaders, opCookies)
	browseDone.Wait()
	if browseResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/v3/ui/machines/browse status=%d body=%v", browseResp.StatusCode, browseBody)
	}
	if browseBody["path"] != "/workspace/app" || browseBody["parent"] != "/workspace" {
		t.Fatalf("unexpected browse response: %v", browseBody)
	}
	entries, _ := browseBody["entries"].([]any)
	if len(entries) != 1 {
		t.Fatalf("expected 1 browse entry, got %v", browseBody["entries"])
	}

	// --- 12. UI Telemetry FR key mapping ---
	telResp, telBody := doJSON(http.MethodPost, "/api/v3/ui/telemetry", map[string]any{
		"events": []map[string]any{
			{
				"genre":  "appel_lent",
				"vue":    "fils/1",
				"chemin": "/api/v3/threads",
				"ms":     425.5,
				"detail": "slow query",
				"statut": 200,
			},
		},
	}, opHeaders, opCookies)
	if telResp.StatusCode != http.StatusAccepted || int(telBody["accepted"].(float64)) != 1 {
		t.Fatalf("POST /api/v3/ui/telemetry status=%d body=%v", telResp.StatusCode, telBody)
	}
	logged := logBuf.String()
	for _, want := range []string{
		`"msg":"ui telemetry"`,
		`"path":"/api/v3/threads"`,
		`"duration_ms":425.5`,
		`"details":"slow query"`,
		`"status":200`,
	} {
		if !strings.Contains(logged, want) {
			t.Fatalf("expected slog output to contain %s, got:\n%s", want, logged)
		}
	}
}
