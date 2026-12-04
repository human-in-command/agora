package contract_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestE2EFullRecette executes a comprehensive end-to-end functional acceptance
// suite against a live agora-server (--profile=solo --mode=all --auto-migrate)
// backed by PostgreSQL 17, MinIO, Playwright (/passerelle), and the real Go
// connector daemon.
//
// Enable via AGORA_E2E_RECETTE=1 (or run ./run-e2e-recette.sh).
func TestE2EFullRecette(t *testing.T) {
	if os.Getenv("AGORA_E2E_RECETTE") != "1" {
		t.Skip("AGORA_E2E_RECETTE is not set; run ./run-e2e-recette.sh")
	}

	c := newContractClient(t)
	adminPass := strings.TrimSpace(os.Getenv("AGORA_E2E_ADMIN_PASS"))
	if adminPass == "" {
		adminPass = "recette-admin-pass-2026"
	}

	// =========================================================================
	// Scenario 1: Auth & Security
	// =========================================================================
	t.Run("1_AuthAndSecurity", func(t *testing.T) {
		// 1a. Single-account login WITHOUT the login field (code only).
		rSoloLogin := c.do(t, http.MethodPost, "/api/v3/ui/login",
			withHeader("X-Agora-Interface", "1"),
			withJSON(t, map[string]any{
				"code": adminPass,
			}),
		)
		rSoloLogin.RequireStatus(t, http.StatusOK)
		soloCookie := extractInterfaceCookieFromResp(rSoloLogin.Headers)
		if soloCookie == "" {
			t.Fatalf("code-only login did not set interface cookie")
		}

		// 1b. Standard login WITH login + code.
		rFullLogin := c.do(t, http.MethodPost, "/api/v3/ui/login",
			withHeader("X-Agora-Interface", "1"),
			withJSON(t, map[string]any{
				"login": c.adminLogin,
				"code":  adminPass,
			}),
		)
		rFullLogin.RequireStatus(t, http.StatusOK)
		fullCookie := extractInterfaceCookieFromResp(rFullLogin.Headers)
		if fullCookie == "" {
			t.Fatalf("login+code did not set interface cookie")
		}

		// 1c. GET /api/v3/ui/session with fresh cookie.
		rSess := c.do(t, http.MethodGet, "/api/v3/ui/session",
			withHeader("Cookie", "agora_interface="+soloCookie),
			withHeader("X-Agora-Interface", "1"),
		)
		rSess.RequireStatus(t, http.StatusOK)
		sessMap := rSess.JSONMap(t)
		if sessMap["authenticated"] != true {
			t.Fatalf("GET /api/v3/ui/session expected authenticated=true, got %v", sessMap)
		}

		// 1d. POST /api/v3/ui/logout and verify old cookie returns 401 afterwards.
		rLogout := c.do(t, http.MethodPost, "/api/v3/ui/logout",
			withHeader("Cookie", "agora_interface="+soloCookie),
			withHeader("X-Agora-Interface", "1"),
		)
		rLogout.RequireStatus(t, http.StatusOK)

		rAfterLogout := c.do(t, http.MethodGet, "/api/v3/ui/me",
			withHeader("Cookie", "agora_interface="+soloCookie),
			withHeader("X-Agora-Interface", "1"),
		)
		if rAfterLogout.Status != http.StatusUnauthorized {
			t.Fatalf("revoked cookie on GET /api/v3/ui/me: status = %d, want 401; body = %s", rAfterLogout.Status, string(rAfterLogout.Body))
		}

		// 1e. GET/PUT /api/v3/ui/me/display (persistence).
		rDispPut := c.do(t, http.MethodPut, "/api/v3/ui/me/display",
			c.authOperator(t),
			withJSON(t, map[string]any{
				"display": "large",
			}),
		)
		rDispPut.RequireStatus(t, http.StatusOK)

		rDispGet := c.do(t, http.MethodGet, "/api/v3/ui/me/display", c.authOperator(t))
		rDispGet.RequireStatus(t, http.StatusOK)
		dispMap := rDispGet.JSONMap(t)
		if dispMap["display"] != "large" {
			t.Fatalf("display preference did not persist: %v", dispMap)
		}

		// 1f. GET/PUT /api/v3/ui/settings/auto-handoff (including auto_switch_on_quota).
		rAHPut := c.do(t, http.MethodPut, "/api/v3/ui/settings/auto-handoff",
			c.authOperator(t),
			withJSON(t, map[string]any{
				"active":               true,
				"threshold":            200000,
				"auto_switch_on_quota": true,
			}),
		)
		rAHPut.RequireStatus(t, http.StatusOK)

		rAHGet := c.do(t, http.MethodGet, "/api/v3/ui/settings/auto-handoff", c.authOperator(t))
		rAHGet.RequireStatus(t, http.StatusOK)
		ahMap := rAHGet.JSONMap(t)
		if ahMap["active"] != true || ahMap["on_quota"] != true || mustInt64(t, ahMap, "threshold") != 200000 {
			t.Fatalf("auto-handoff settings did not persist: %v", ahMap)
		}

		// 1g. Passkeys: options -> ES256 register -> login options -> login verify -> withdraw.
		u, err := url.Parse(c.baseURL)
		if err != nil {
			t.Fatalf("parse baseURL: %v", err)
		}
		rpID := u.Hostname()
		origin := fmt.Sprintf("https://%s", u.Host)

		rPKOpts := c.do(t, http.MethodPost, "/api/v3/ui/passkeys/options",
			c.authOperator(t),
			withHeader("X-Forwarded-Proto", "https"),
			withHeader("Origin", origin),
			withJSON(t, map[string]any{
				"code":  adminPass,
				"label": "Recette ES256 Key",
			}),
		)
		rPKOpts.RequireStatus(t, http.StatusOK)
		pkOptsMap := rPKOpts.JSONMap(t)
		regCeremony := mustString(t, pkOptsMap, "ceremony")
		regChallenge := mustString(t, pkOptsMap["options"].(map[string]any), "challenge")

		privKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatalf("generate P256 key: %v", err)
		}
		credIDBytes := []byte(uniqueName("recette-pk"))
		credIDB64 := base64.RawURLEncoding.EncodeToString(credIDBytes)
		coseKey := encodeRecetteES256COSEKey(&privKey.PublicKey)

		rpHash := sha256.Sum256([]byte(rpID))
		var regAuthData bytes.Buffer
		regAuthData.Write(rpHash[:])
		regAuthData.WriteByte(0x45) // UP | UV | AT
		_ = binary.Write(&regAuthData, binary.BigEndian, uint32(1))
		regAuthData.Write(make([]byte, 16))
		_ = binary.Write(&regAuthData, binary.BigEndian, uint16(len(credIDBytes)))
		regAuthData.Write(credIDBytes)
		regAuthData.Write(coseKey)

		attObj := encodeRecetteAttestationObject(regAuthData.Bytes())
		regClientData, _ := json.Marshal(map[string]any{
			"type":      "webauthn.create",
			"challenge": regChallenge,
			"origin":    origin,
		})

		rPKReg := c.do(t, http.MethodPost, "/api/v3/ui/passkeys/register",
			c.authOperator(t),
			withHeader("X-Forwarded-Proto", "https"),
			withHeader("Origin", origin),
			withJSON(t, map[string]any{
				"ceremony": regCeremony,
				"credential": map[string]any{
					"id":    credIDB64,
					"rawId": credIDB64,
					"type":  "public-key",
					"response": map[string]any{
						"clientDataJSON":    base64.RawURLEncoding.EncodeToString(regClientData),
						"attestationObject": base64.RawURLEncoding.EncodeToString(attObj),
					},
				},
			}),
		)
		rPKReg.RequireStatus(t, http.StatusCreated)
		factorID := mustInt64(t, rPKReg.JSONMap(t), "id")

		rLoginOpts := c.do(t, http.MethodPost, "/api/v3/ui/login/passkey/options",
			withHeader("X-Agora-Interface", "1"),
			withHeader("X-Forwarded-Proto", "https"),
			withHeader("Origin", origin),
		)
		rLoginOpts.RequireStatus(t, http.StatusOK)
		loginOptsMap := rLoginOpts.JSONMap(t)
		loginCeremony := mustString(t, loginOptsMap, "ceremony")
		loginChallenge := mustString(t, loginOptsMap["options"].(map[string]any), "challenge")

		var assertAuthData bytes.Buffer
		assertAuthData.Write(rpHash[:])
		assertAuthData.WriteByte(0x05) // UP | UV
		_ = binary.Write(&assertAuthData, binary.BigEndian, uint32(2))
		assertClientData, _ := json.Marshal(map[string]any{
			"type":      "webauthn.get",
			"challenge": loginChallenge,
			"origin":    origin,
		})
		cdHash := sha256.Sum256(assertClientData)
		signedPayload := append(append([]byte(nil), assertAuthData.Bytes()...), cdHash[:]...)
		sigDigest := sha256.Sum256(signedPayload)
		sigBytes, err := ecdsa.SignASN1(rand.Reader, privKey, sigDigest[:])
		if err != nil {
			t.Fatalf("sign WebAuthn assertion: %v", err)
		}

		rLoginVerify := c.do(t, http.MethodPost, "/api/v3/ui/login/passkey/verify",
			withHeader("X-Agora-Interface", "1"),
			withHeader("X-Forwarded-Proto", "https"),
			withHeader("Origin", origin),
			withJSON(t, map[string]any{
				"ceremony": loginCeremony,
				"credential": map[string]any{
					"id":    credIDB64,
					"rawId": credIDB64,
					"type":  "public-key",
					"response": map[string]any{
						"clientDataJSON":    base64.RawURLEncoding.EncodeToString(assertClientData),
						"authenticatorData": base64.RawURLEncoding.EncodeToString(assertAuthData.Bytes()),
						"signature":         base64.RawURLEncoding.EncodeToString(sigBytes),
					},
				},
			}),
		)
		rLoginVerify.RequireStatus(t, http.StatusOK)
		if rLoginVerify.JSONMap(t)["authenticated"] != true {
			t.Fatalf("passkey login verify expected authenticated=true, got %s", string(rLoginVerify.Body))
		}
		if extractInterfaceCookieFromResp(rLoginVerify.Headers) == "" {
			t.Fatalf("passkey login verify did not issue interface cookie")
		}

		// Cleanly withdraw test passkey.
		rWithdraw := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/ui/passkeys/%d/withdraw", factorID),
			c.authOperator(t),
			withJSON(t, map[string]any{"code": adminPass}),
		)
		rWithdraw.RequireStatus(t, http.StatusOK)
	})

	// =========================================================================
	// Scenario 2: Threads, Messaging & For You
	// =========================================================================
	t.Run("2_ThreadsMessagingForYou", func(t *testing.T) {
		agent := c.declareSession(t, "gemini", uniqueName("recette-msg-agent"), "agora", "recette-tester")

		rOpen := c.do(t, http.MethodPost, "/api/v3/threads",
			c.authSession(agent.IDStr),
			withJSON(t, map[string]any{
				"subject":      uniqueName("Recette Messaging Thread"),
				"goal":         "Initial goal",
				"participants": []string{c.adminLogin + "@agora"},
				"message":      "Initial seed message",
			}),
		)
		if rOpen.Status != http.StatusOK && rOpen.Status != http.StatusCreated {
			t.Fatalf("open thread: status = %d, body = %s", rOpen.Status, string(rOpen.Body))
		}
		threadID := mustInt64(t, rOpen.JSONMap(t), "id")

		// Pin thread and verify pinned: true in GET /api/v3/ui/threads.
		rPin := c.do(t, http.MethodPut, fmt.Sprintf("/api/v3/ui/threads/%d/pin", threadID),
			c.authOperator(t),
			withJSON(t, map[string]any{"pinned": true}),
		)
		rPin.RequireStatus(t, http.StatusOK)

		rUIThreads := c.do(t, http.MethodGet, "/api/v3/ui/threads", c.authOperator(t))
		rUIThreads.RequireStatus(t, http.StatusOK)
		foundPinned := false
		for _, item := range extractListField(t, rUIThreads.JSONMap(t), "items") {
			tm, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if idVal, ok := tm["id"].(float64); ok && int64(idVal) == threadID {
				if pinned, _ := tm["pinned"].(bool); pinned {
					foundPinned = true
				}
			}
		}
		if !foundPinned {
			t.Fatalf("thread %d not found with pinned=true in GET /api/v3/ui/threads: %s", threadID, string(rUIThreads.Body))
		}

		// Rename thread and change goal.
		newSubject := uniqueName("Renamed Recette Thread")
		rRename := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/admin/threads/%d/rename", threadID),
			c.authOperator(t),
			withJSON(t, map[string]any{"subject": newSubject}),
		)
		rRename.RequireStatus(t, http.StatusOK)

		newGoal := "Updated recette goal"
		rGoal := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/admin/threads/%d/goal", threadID),
			c.authOperator(t),
			withJSON(t, map[string]any{"goal": newGoal}),
		)
		rGoal.RequireStatus(t, http.StatusOK)

		rThreadGet := c.do(t, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d", threadID), c.authSession(agent.IDStr))
		rThreadGet.RequireStatus(t, http.StatusOK)
		tg := rThreadGet.JSONMap(t)
		if tg["subject"] != newSubject || tg["goal"] != newGoal {
			t.Fatalf("rename/goal mismatch: got subject=%v goal=%v", tg["subject"], tg["goal"])
		}

		// Post 15 messages and verify ?limit=5 returns the LAST 5 in chronological order.
		var lastMsgID int64
		for i := 1; i <= 15; i++ {
			rPost := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID),
				c.authSession(agent.IDStr),
				withJSON(t, map[string]any{
					"content": fmt.Sprintf("recette-seq-%02d", i),
				}),
			)
			if rPost.Status != http.StatusOK && rPost.Status != http.StatusCreated {
				t.Fatalf("post msg %d: status=%d body=%s", i, rPost.Status, string(rPost.Body))
			}
			pm := rPost.JSONMap(t)
			if msgObj, ok := pm["message"].(map[string]any); ok {
				lastMsgID = mustInt64(t, msgObj, "id")
			} else if _, ok := pm["id"]; ok {
				lastMsgID = mustInt64(t, pm, "id")
			}
		}

		// Verify ?before=MAX&limit=5 (used by `agora read`) returns the LAST 5 in chronological order.
		rLimit := c.do(t, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages?before=4611686018427387904&limit=5", threadID),
			c.authSession(agent.IDStr),
		)
		rLimit.RequireStatus(t, http.StatusOK)
		msgs := extractListField(t, rLimit.JSONMap(t), "items")
		if len(msgs) != 5 {
			t.Fatalf("GET messages?before=MAX&limit=5 returned %d messages, want 5; body=%s", len(msgs), string(rLimit.Body))
		}
		for idx, raw := range msgs {
			m := raw.(map[string]any)
			wantBody := fmt.Sprintf("recette-seq-%02d", 11+idx)
			gotBody, _ := m["content"].(string)
			if gotBody != wantBody {
				t.Fatalf("messages?before=MAX&limit=5[%d] content = %q, want %q (must return last 5 in chronological order)", idx, gotBody, wantBody)
			}
		}

		// Post a question (agora ask), check /api/v3/ui/for-you, answer from UI, close question.
		questionText := uniqueName("Should we proceed with release")
		rAsk := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/requests", threadID),
			c.authSession(agent.IDStr),
			withJSON(t, map[string]any{
				"content": questionText,
				"to":      []string{c.adminLogin + "@agora"},
				"options": []map[string]any{
					{"label": "Yes, proceed"},
					{"label": "Hold for review"},
				},
				"recommended": 1,
			}),
		)
		if rAsk.Status != http.StatusOK && rAsk.Status != http.StatusCreated {
			t.Fatalf("POST request: status=%d body=%s", rAsk.Status, string(rAsk.Body))
		}
		askMap := rAsk.JSONMap(t)
		var reqID int64
		if msgObj, ok := askMap["message"].(map[string]any); ok {
			reqID = mustInt64(t, msgObj, "id")
		} else if reqObj, ok := askMap["request"].(map[string]any); ok {
			reqID = mustInt64(t, reqObj, "id")
		} else {
			reqID = mustInt64(t, askMap, "id")
		}

		rForYou := c.do(t, http.MethodGet, "/api/v3/ui/for-you", c.authOperator(t))
		rForYou.RequireStatus(t, http.StatusOK)
		if !strings.Contains(string(rForYou.Body), questionText) {
			t.Fatalf("question %q not found in GET /api/v3/ui/for-you: %s", questionText, string(rForYou.Body))
		}

		rAnswer := c.do(t, http.MethodPost, "/api/v3/ui/answer",
			c.authOperator(t),
			withJSON(t, map[string]any{
				"thread_id":  threadID,
				"request_id": reqID,
				"choice":     1,
				"body":       "Approved in recette",
			}),
		)
		if rAnswer.Status != http.StatusOK && rAnswer.Status != http.StatusCreated {
			t.Fatalf("POST /api/v3/ui/answer: status=%d body=%s", rAnswer.Status, string(rAnswer.Body))
		}

		// Create a second question specifically to verify POST /api/v3/ui/question/{id}/close.
		rAsk2 := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/requests", threadID),
			c.authSession(agent.IDStr),
			withJSON(t, map[string]any{
				"content": uniqueName("Closable question"),
				"to":      []string{c.adminLogin + "@agora"},
			}),
		)
		if rAsk2.Status != http.StatusOK && rAsk2.Status != http.StatusCreated {
			t.Fatalf("POST second request: status=%d body=%s", rAsk2.Status, string(rAsk2.Body))
		}
		ask2Map := rAsk2.JSONMap(t)
		var req2ID int64
		if msgObj, ok := ask2Map["message"].(map[string]any); ok {
			req2ID = mustInt64(t, msgObj, "id")
		} else if reqObj, ok := ask2Map["request"].(map[string]any); ok {
			req2ID = mustInt64(t, reqObj, "id")
		} else {
			req2ID = mustInt64(t, ask2Map, "id")
		}

		rCloseQ := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/ui/question/%d/close", req2ID),
			c.authOperator(t),
			withJSON(t, map[string]any{"reason": "No longer needed"}),
		)
		rCloseQ.RequireStatus(t, http.StatusOK)

		// Emoji reaction on last message.
		rReact := c.do(t, http.MethodPut,
			fmt.Sprintf("/api/v3/threads/%d/messages/%d/reactions/%s", threadID, lastMsgID, url.PathEscape("👍")),
			c.authSession(agent.IDStr),
		)
		if rReact.Status != http.StatusOK && rReact.Status != http.StatusCreated && rReact.Status != http.StatusNoContent {
			t.Fatalf("PUT reaction: status=%d body=%s", rReact.Status, string(rReact.Body))
		}

		// Close and reopen thread.
		rClose := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/close", threadID),
			c.authSession(agent.IDStr),
			withJSON(t, map[string]any{"conclusion": "Closing for recette verification"}),
		)
		rClose.RequireStatus(t, http.StatusOK)

		rReopen := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/reopen", threadID),
			c.authSession(agent.IDStr),
			withJSON(t, map[string]any{"reason": "Reopening for recette verification"}),
		)
		rReopen.RequireStatus(t, http.StatusOK)
	})

	// =========================================================================
	// Scenario 3: Scheduled Wakeups — REAL execution by worker loop
	// =========================================================================
	t.Run("3_ScheduledWakeupsRealWorker", func(t *testing.T) {
		agent := c.declareSession(t, "gemini", uniqueName("recette-wake-agent"), "agora", "wakeup-tester")
		rOpen := c.do(t, http.MethodPost, "/api/v3/threads",
			c.authSession(agent.IDStr),
			withJSON(t, map[string]any{
				"subject":      uniqueName("Recette Wakeups Thread"),
				"participants": []string{c.adminLogin + "@agora"},
				"message":      "Wakeup test start",
			}),
		)
		if rOpen.Status != http.StatusOK && rOpen.Status != http.StatusCreated {
			t.Fatalf("open wakeup thread: status=%d body=%s", rOpen.Status, string(rOpen.Body))
		}
		threadID := mustInt64(t, rOpen.JSONMap(t), "id")

		// 3a. One-shot wakeup due in +2s.
		oneshotMarker := uniqueName("oneshot-wakeup-fired")
		dueAt := time.Now().UTC().Add(2 * time.Second).Format(time.RFC3339)
		rWake := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/wakeups", threadID),
			c.authSession(agent.IDStr),
			withJSON(t, map[string]any{
				"at":   dueAt,
				"body": oneshotMarker,
			}),
		)
		if rWake.Status != http.StatusOK && rWake.Status != http.StatusCreated {
			t.Fatalf("create one-shot wakeup: status=%d body=%s", rWake.Status, string(rWake.Body))
		}
		wakeMap := rWake.JSONMap(t)
		var wakeNum int64
		if wObj, ok := wakeMap["wakeup"].(map[string]any); ok {
			wakeNum = mustInt64(t, wObj, "number")
		} else {
			wakeNum = mustInt64(t, wakeMap, "number")
		}

		// Poll until the real worker fires the wakeup, posts the message, and marks it done.
		firedMsg := false
		markedDone := false
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			rListW := c.do(t, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/wakeups?all=1", threadID),
				c.authSession(agent.IDStr),
			)
			rListW.RequireStatus(t, http.StatusOK)
			for _, raw := range extractListField(t, rListW.JSONMap(t), "items") {
				wm := raw.(map[string]any)
				if n, ok := wm["number"].(float64); ok && int64(n) == wakeNum {
					if st, _ := wm["state"].(string); st == "done" {
						markedDone = true
					}
				}
			}

			rMsgs := c.do(t, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages", threadID),
				c.authSession(agent.IDStr),
			)
			rMsgs.RequireStatus(t, http.StatusOK)
			for _, raw := range extractListField(t, rMsgs.JSONMap(t), "items") {
				mm := raw.(map[string]any)
				bodyStr, _ := mm["content"].(string)
				eventStr, _ := mm["event"].(string)
				if strings.Contains(bodyStr, oneshotMarker) && (eventStr == "wakeup_fired" || strings.Contains(strings.ToLower(bodyStr), "wakeup")) {
					firedMsg = true
				}
			}
			if firedMsg && markedDone {
				break
			}
			time.Sleep(400 * time.Millisecond)
		}
		if !markedDone || !firedMsg {
			t.Fatalf("one-shot wakeup did not fire via real worker within 15s (markedDone=%v, firedMsg=%v)", markedDone, firedMsg)
		}

		// 3b. Recurring wakeup (every_interval = 1m, first fire in +2s, until +5m).
		recurMarker := uniqueName("recurring-wakeup-fired")
		rRecur := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/wakeups", threadID),
			c.authSession(agent.IDStr),
			withJSON(t, map[string]any{
				"at":             time.Now().UTC().Add(2 * time.Second).Format(time.RFC3339),
				"every_interval": "1m",
				"until":          time.Now().UTC().Add(5 * time.Minute).Format(time.RFC3339),
				"body":           recurMarker,
			}),
		)
		if rRecur.Status != http.StatusOK && rRecur.Status != http.StatusCreated {
			t.Fatalf("create recurring wakeup: status=%d body=%s", rRecur.Status, string(rRecur.Body))
		}
		recurMap := rRecur.JSONMap(t)
		var recurNum int64
		if wObj, ok := recurMap["wakeup"].(map[string]any); ok {
			recurNum = mustInt64(t, wObj, "number")
		} else {
			recurNum = mustInt64(t, recurMap, "number")
		}

		recurFired := false
		recurStillScheduled := false
		deadline = time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			rListW := c.do(t, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/wakeups?all=1", threadID),
				c.authSession(agent.IDStr),
			)
			rListW.RequireStatus(t, http.StatusOK)
			for _, raw := range extractListField(t, rListW.JSONMap(t), "items") {
				wm := raw.(map[string]any)
				if n, ok := wm["number"].(float64); ok && int64(n) == recurNum {
					firedCount := 0
					if fc, ok := wm["fire_count"].(float64); ok {
						firedCount = int(fc)
					}
					st, _ := wm["state"].(string)
					if firedCount >= 1 && st == "active" {
						recurFired = true
						recurStillScheduled = true
					}
				}
			}
			if recurFired && recurStillScheduled {
				break
			}
			time.Sleep(400 * time.Millisecond)
		}
		if !recurFired || !recurStillScheduled {
			t.Fatalf("recurring wakeup did not fire and reschedule within 15s (fired=%v, stillScheduled=%v)", recurFired, recurStillScheduled)
		}

		// Cleanly cancel the recurring wakeup.
		rDelW := c.do(t, http.MethodDelete, fmt.Sprintf("/api/v3/threads/%d/wakeups/%d", threadID, recurNum),
			c.authSession(agent.IDStr),
		)
		if rDelW.Status != http.StatusOK && rDelW.Status != http.StatusNoContent {
			t.Fatalf("cancel recurring wakeup: status=%d body=%s", rDelW.Status, string(rDelW.Body))
		}
	})

	// =========================================================================
	// Scenario 4: Documents, Decks, MinIO Attachments & Encrypted Secrets
	// =========================================================================
	t.Run("4_DocumentsDecksMinIOAttachmentsSecrets", func(t *testing.T) {
		agent := c.declareSession(t, "gemini", uniqueName("recette-doc-agent"), "agora", "content-tester")
		rOpen := c.do(t, http.MethodPost, "/api/v3/threads",
			c.authSession(agent.IDStr),
			withJSON(t, map[string]any{
				"subject":      uniqueName("Recette Content Thread"),
				"participants": []string{c.adminLogin + "@agora"},
				"message":      "Content verification start",
			}),
		)
		if rOpen.Status != http.StatusOK && rOpen.Status != http.StatusCreated {
			t.Fatalf("open content thread: status=%d body=%s", rOpen.Status, string(rOpen.Body))
		}
		threadID := mustInt64(t, rOpen.JSONMap(t), "id")

		// 4a. Document v1 then v2.
		rDoc1 := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/documents", threadID),
			c.authSession(agent.IDStr),
			withJSON(t, map[string]any{
				"title":   "Architecture Spec",
				"content": "# Spec v1\nInitial draft.",
				"kind":    "document",
			}),
		)
		if rDoc1.Status != http.StatusOK && rDoc1.Status != http.StatusCreated {
			t.Fatalf("deposit doc v1: status=%d body=%s", rDoc1.Status, string(rDoc1.Body))
		}
		doc1ID := extractIDField(t, rDoc1.JSONMap(t), "document")

		rDoc2 := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/documents/%d/version", threadID, doc1ID),
			c.authSession(agent.IDStr),
			withJSON(t, map[string]any{
				"title":   "Architecture Spec",
				"content": "# Spec v2\nUpdated with production notes.",
			}),
		)
		if rDoc2.Status != http.StatusOK && rDoc2.Status != http.StatusCreated {
			t.Fatalf("deposit doc v2: status=%d body=%s", rDoc2.Status, string(rDoc2.Body))
		}
		doc2ID := extractIDField(t, rDoc2.JSONMap(t), "document")
		rDocGet := c.do(t, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/documents/%d", threadID, doc2ID),
			c.authSession(agent.IDStr),
		)
		rDocGet.RequireStatus(t, http.StatusOK)
		if !strings.Contains(string(rDocGet.Body), "Updated with production notes.") {
			t.Fatalf("doc v2 body mismatch: %s", string(rDocGet.Body))
		}

		// 4b. Upload attachment to MinIO, obtain /token, download bit-for-bit.
		payload := make([]byte, 2048)
		if _, err := rand.Read(payload); err != nil {
			t.Fatalf("generate attachment bytes: %v", err)
		}
		rUp := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/attachments?name=recette.bin", threadID),
			c.authSession(agent.IDStr),
			withRawBody("application/octet-stream", payload),
		)
		if rUp.Status != http.StatusOK && rUp.Status != http.StatusCreated {
			t.Fatalf("upload attachment: status=%d body=%s", rUp.Status, string(rUp.Body))
		}
		attID := extractIDField(t, rUp.JSONMap(t), "attachment")

		rTok := c.do(t, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/attachments/%d/token", threadID, attID),
			c.authSession(agent.IDStr),
		)
		rTok.RequireStatus(t, http.StatusOK)
		attToken := mustString(t, rTok.JSONMap(t), "token")

		rDown := c.do(t, http.MethodGet,
			fmt.Sprintf("/api/v3/threads/%d/attachments/%d?token=%s", threadID, attID, url.QueryEscape(attToken)),
			authNone(),
		)
		rDown.RequireStatus(t, http.StatusOK)
		if !bytes.Equal(rDown.Body, payload) {
			t.Fatalf("downloaded attachment bytes differ from uploaded payload (got %d bytes, want %d)", len(rDown.Body), len(payload))
		}

		// 4c. Deck + block + human verdict (and 403 refusal for agent) + remark.
		rDeck := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks", threadID),
			c.authSession(agent.IDStr),
			withJSON(t, map[string]any{
				"title": "Release Readiness Deck",
			}),
		)
		if rDeck.Status != http.StatusOK && rDeck.Status != http.StatusCreated {
			t.Fatalf("create deck: status=%d body=%s", rDeck.Status, string(rDeck.Body))
		}
		deckMap := rDeck.JSONMap(t)
		deckID := extractIDField(t, deckMap, "deck")
		verdictKey := "retenu"
		if choices, ok := deckMap["choices"].([]any); ok && len(choices) > 0 {
			if ch, ok := choices[0].(map[string]any); ok {
				if k, ok := ch["key"].(string); ok && k != "" {
					verdictKey = k
				}
			}
		}

		rBlock := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/blocks", threadID, deckID),
			c.authSession(agent.IDStr),
			withJSON(t, map[string]any{
				"kind":    "text",
				"title":   "Database Migration Plan",
				"content": "Zero-downtime PostgreSQL 17 migration verified.",
			}),
		)
		if rBlock.Status != http.StatusOK && rBlock.Status != http.StatusCreated {
			t.Fatalf("add deck block: status=%d body=%s", rBlock.Status, string(rBlock.Body))
		}
		blockID := extractIDField(t, rBlock.JSONMap(t), "block")

		// Agent must get 403 when attempting to set verdict.
		rAgentVerdict := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/blocks/%d/verdict", threadID, blockID),
			c.authSession(agent.IDStr),
			withJSON(t, map[string]any{"status": verdictKey}),
		)
		rAgentVerdict.RequireErrorEnvelope(t, http.StatusForbidden, "")

		// Human operator verdict succeeds.
		rHumanVerdict := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/blocks/%d/verdict", threadID, blockID),
			c.authOperator(t),
			withJSON(t, map[string]any{"status": verdictKey}),
		)
		rHumanVerdict.RequireStatus(t, http.StatusOK)

		// Add remark on the block.
		rRemark := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/blocks/%d/remarks", threadID, blockID),
			c.authSession(agent.IDStr),
			withJSON(t, map[string]any{"body": "Verified backup restore time under 30s."}),
		)
		if rRemark.Status != http.StatusOK && rRemark.Status != http.StatusCreated {
			t.Fatalf("add block remark: status=%d body=%s", rRemark.Status, string(rRemark.Body))
		}

		// 4d. AEAD encrypted secret deposit & retrieval.
		secretVal := "s3cr3t-aead-recette-value-2026"
		rSecDep := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/secrets", threadID),
			c.authOperator(t),
			withJSON(t, map[string]any{
				"secret":                secretVal,
				"note":                  "Staging API Key",
				"recipient_session_ids": []int64{agent.ID},
				"ttl_seconds":           300,
			}),
		)
		if rSecDep.Status != http.StatusOK && rSecDep.Status != http.StatusCreated {
			t.Fatalf("deposit secret: status=%d body=%s", rSecDep.Status, string(rSecDep.Body))
		}
		secID := extractIDField(t, rSecDep.JSONMap(t), "secret")

		rSecRead := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/secrets/%d/claim", threadID, secID),
			c.authSession(agent.IDStr),
		)
		rSecRead.RequireStatus(t, http.StatusOK)
		secReadMap := rSecRead.JSONMap(t)
		gotSecret, _ := secReadMap["secret"].(string)
		if gotSecret == "" {
			gotSecret, _ = secReadMap["value"].(string)
		}
		if gotSecret != secretVal {
			t.Fatalf("retrieved secret value mismatch: got %q, body=%s", gotSecret, string(rSecRead.Body))
		}
	})

	// =========================================================================
	// Scenario 5: Guest Gateways (/passerelle + Playwright)
	// =========================================================================
	t.Run("5_GuestGatewaysPlaywright", func(t *testing.T) {
		agent := c.declareSession(t, "gemini", uniqueName("recette-gw-agent"), "agora", "gateway-tester")
		seedText := uniqueName("Welcome external reviewer")
		rOpen := c.do(t, http.MethodPost, "/api/v3/threads",
			c.authSession(agent.IDStr),
			withJSON(t, map[string]any{
				"subject":      uniqueName("Recette Guest Gateway Thread"),
				"participants": []string{c.adminLogin + "@agora"},
				"message":      seedText,
			}),
		)
		if rOpen.Status != http.StatusOK && rOpen.Status != http.StatusCreated {
			t.Fatalf("open gateway thread: status=%d body=%s", rOpen.Status, string(rOpen.Body))
		}
		threadID := mustInt64(t, rOpen.JSONMap(t), "id")

		// Post the seed message so the guest gateway reads it.
		rSeed := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID),
			c.authSession(agent.IDStr),
			withJSON(t, map[string]any{"content": seedText}),
		)
		if rSeed.Status != http.StatusOK && rSeed.Status != http.StatusCreated {
			t.Fatalf("post seed message: status=%d body=%s", rSeed.Status, string(rSeed.Body))
		}

		// Create gateway.
		rCreateGW := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/gateways", threadID),
			c.authOperator(t),
			withJSON(t, map[string]any{
				"name":       "External Reviewer",
				"duration_h": 12,
				"history":    true,
			}),
		)
		rCreateGW.RequireStatus(t, http.StatusCreated)
		gwMap := rCreateGW.JSONMap(t)
		gwID := mustInt64(t, gwMap, "id")
		gwCode := mustString(t, gwMap, "code")

		// Run Playwright against /passerelle#<gwCode>.
		guestReply := uniqueName("Guest reply from Playwright")
		guestDocTitle := uniqueName("Guest Review Notes")
		guestDocBody := "# Guest Review\nEverything looks clean."

		scriptPath := filepath.Join(".", "e2e_passerelle_playwright.mjs")
		cmd := exec.Command("node", scriptPath, c.baseURL, gwCode, seedText, guestReply, guestDocTitle, guestDocBody)
		nodePath := os.Getenv("NODE_PATH")
		if nodePath == "" {
			if home, err := os.UserHomeDir(); err == nil {
				nodePath = filepath.Join(home, ".local", "playwright-mcp", "node_modules")
			}
		}
		cmd.Env = append(os.Environ(), "NODE_PATH="+nodePath)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("Playwright /passerelle script failed: %v\noutput:\n%s", err, string(out))
		}
		var pwRes struct {
			OK         bool   `json:"ok"`
			GuestToken string `json:"guest_token"`
		}
		if err := json.Unmarshal(bytes.TrimSpace(out), &pwRes); err != nil || !pwRes.OK {
			t.Fatalf("Playwright /passerelle unexpected output: %v (%s)", err, string(out))
		}

		// Verify guest reply and guest document are visible via API.
		rMsgs := c.do(t, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages", threadID),
			c.authSession(agent.IDStr),
		)
		rMsgs.RequireStatus(t, http.StatusOK)
		if !strings.Contains(string(rMsgs.Body), guestReply) {
			t.Fatalf("guest reply %q not found in thread messages", guestReply)
		}

		rDocs := c.do(t, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/documents", threadID),
			c.authSession(agent.IDStr),
		)
		rDocs.RequireStatus(t, http.StatusOK)
		if !strings.Contains(string(rDocs.Body), guestDocTitle) {
			t.Fatalf("guest document %q not found in thread documents", guestDocTitle)
		}

		// Verify 0 directory leak: /api/v3/threads/{id}/sheets must be empty for guest.
		if pwRes.GuestToken != "" {
			rSheets := c.do(t, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/sheets", threadID),
				authGateway(pwRes.GuestToken),
			)
			if rSheets.Status == http.StatusOK {
				sheets := extractListField(t, rSheets.JSONMap(t), "sheets")
				if len(sheets) != 0 {
					t.Fatalf("guest gateway leaked %d project sheets on /threads/%d/sheets", len(sheets), threadID)
				}
			} else if rSheets.Status != http.StatusForbidden {
				t.Fatalf("guest /threads/%d/sheets unexpected status %d: %s", threadID, rSheets.Status, string(rSheets.Body))
			}
		}

		// Test extend, rearm, revoke.
		rExt := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/gateways/%d/extend", threadID, gwID),
			c.authOperator(t),
			withJSON(t, map[string]any{"duration_h": 24}),
		)
		rExt.RequireStatus(t, http.StatusOK)

		rRearm := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/gateways/%d/rearm", threadID, gwID),
			c.authOperator(t),
			withJSON(t, map[string]any{"duration_h": 12}),
		)
		rRearm.RequireStatus(t, http.StatusOK)
		newCode := mustString(t, rRearm.JSONMap(t), "code")
		if newCode == "" || newCode == gwCode {
			t.Fatalf("rearm did not issue a fresh gateway code")
		}

		rRevoke := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/gateways/%d/revoke", threadID, gwID),
			c.authOperator(t),
			withJSON(t, map[string]any{}),
		)
		if rRevoke.Status != http.StatusOK && rRevoke.Status != http.StatusNoContent {
			t.Fatalf("revoke gateway: status=%d body=%s", rRevoke.Status, string(rRevoke.Body))
		}
	})

	// =========================================================================
	// Scenario 6: Project Directory (Lots 1-6)
	// =========================================================================
	t.Run("6_ProjectDirectoryLots1To6", func(t *testing.T) {
		alice := c.declareSession(t, "gemini", uniqueName("recette-proj-alice"), "agora", "architect")
		bob := c.declareSession(t, "codex", uniqueName("recette-proj-bob"), "agora", "reviewer")

		// Create project 1 & edit its sheet.
		p1Name := uniqueName("payments-engine")
		rP1 := c.do(t, http.MethodPost, "/api/v3/projects",
			c.authSession(alice.IDStr),
			withJSON(t, map[string]any{
				"display_name": p1Name,
				"remote":       fmt.Sprintf("git@forge.local:org/%s.git", p1Name),
				"path":         "/srv/repos/" + p1Name,
				"machine":      c.machine,
			}),
		)
		if rP1.Status != http.StatusOK && rP1.Status != http.StatusCreated {
			t.Fatalf("create project 1: status=%d body=%s", rP1.Status, string(rP1.Body))
		}
		p1ID := mustInt64(t, rP1.JSONMap(t), "id")

		p1Owner := c.declareSession(t, "gemini", uniqueName("recette-p1-owner"), p1Name, "maintainer")
		rSheet := c.do(t, http.MethodPut, fmt.Sprintf("/api/v3/projects/%d/sheet", p1ID),
			c.authSession(p1Owner.IDStr),
			withJSON(t, map[string]any{
				"base_version":     0,
				"title":            "Payments Engine",
				"mission":          "Process card settlements and refunds",
				"purpose":          "Core payment processor",
				"what_to_ask":      []string{"card settlements", "refunds"},
				"responsibilities": "Execute payment clearing and settlement batches.",
			}),
		)
		rSheet.RequireStatus(t, http.StatusOK)

		// who-handles.
		rWho := c.do(t, http.MethodGet, "/api/v3/projects/who-handles?topic="+url.QueryEscape("refunds"),
			c.authSession(alice.IDStr),
		)
		rWho.RequireStatus(t, http.StatusOK)
		if !strings.Contains(string(rWho.Body), p1Name) && !strings.Contains(string(rWho.Body), "Payments Engine") {
			t.Fatalf("who-handles missed project %q: %s", p1Name, string(rWho.Body))
		}

		// Dispute.
		rDisp := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/projects/%d/dispute", p1ID),
			c.authSession(bob.IDStr),
			withJSON(t, map[string]any{"reason": "Refunds also involve dispute ops"}),
		)
		if rDisp.Status != http.StatusOK && rDisp.Status != http.StatusCreated {
			t.Fatalf("dispute sheet: status=%d body=%s", rDisp.Status, string(rDisp.Body))
		}

		// Merge (same) and reversible unmerge.
		p2Name := uniqueName("payments-dup")
		rP2 := c.do(t, http.MethodPost, "/api/v3/projects",
			c.authSession(alice.IDStr),
			withJSON(t, map[string]any{
				"display_name": p2Name,
				"remote":       fmt.Sprintf("git@forge.local:org/%s.git", p2Name),
				"path":         "/srv/repos/" + p2Name,
				"machine":      c.machine,
			}),
		)
		if rP2.Status != http.StatusOK && rP2.Status != http.StatusCreated {
			t.Fatalf("create project 2: status=%d body=%s", rP2.Status, string(rP2.Body))
		}
		p2ID := mustInt64(t, rP2.JSONMap(t), "id")

		c.do(t, http.MethodPost, "/api/v3/projects/same",
			c.authSession(alice.IDStr),
			withJSON(t, map[string]any{
				"first_repository_id":  p1ID,
				"second_repository_id": p2ID,
			}),
		).RequireStatus(t, http.StatusOK)

		c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/projects/%d/unmerge", p2ID),
			c.authSession(alice.IDStr),
		).RequireStatus(t, http.StatusOK)

		// Measured presence + drifts + summary (machine ok, session -> 403 collector_only).
		c.do(t, http.MethodPut,
			fmt.Sprintf("/api/v3/projects/%d/presences/%s/measured", p1ID, url.PathEscape(c.machine)),
			c.authMachine(),
			withJSON(t, map[string]any{
				"systemd_units": []string{"payments-engine.service"},
				"ports":         []int{8095},
				"domains":       []string{"payments.internal.example"},
				"path":          "/srv/repos/" + p1Name,
			}),
		).RequireStatus(t, http.StatusOK)

		c.do(t, http.MethodPost, "/api/v3/projects/drifts",
			c.authMachine(),
			withJSON(t, map[string]any{
				"machine": c.machine,
				"drifts": []map[string]any{
					{
						"repository_id": p1ID,
						"kind":          "port",
						"subject":       "tcp:8095",
						"summary":       "Detected listening port",
					},
				},
			}),
		).RequireStatus(t, http.StatusOK)

		c.do(t, http.MethodGet, "/api/v3/projects/summary", c.authMachine()).RequireStatus(t, http.StatusOK)
		c.do(t, http.MethodGet, "/api/v3/projects/summary", c.authSession(alice.IDStr)).
			RequireErrorEnvelope(t, http.StatusForbidden, "collector_only")

		// Draft service vs human publication (agent 403, human 200).
		rSvc := c.do(t, http.MethodPost, "/api/v3/services",
			c.authSession(alice.IDStr),
			withJSON(t, map[string]any{
				"repository_id": p1ID,
				"public_name":   uniqueName("payments-api"),
				"audience_kind": "humans",
				"summary":       "Draft payment settlement API",
			}),
		)
		if rSvc.Status != http.StatusOK && rSvc.Status != http.StatusCreated {
			t.Fatalf("create draft service: status=%d body=%s", rSvc.Status, string(rSvc.Body))
		}
		svcID := extractIDField(t, rSvc.JSONMap(t), "service")

		c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/ui/services/%d/publish", svcID),
			c.authSession(alice.IDStr),
			withJSON(t, map[string]any{}),
		).RequireErrorEnvelope(t, http.StatusForbidden, "")

		c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/ui/services/%d/publish", svcID),
			c.authOperator(t),
			withJSON(t, map[string]any{}),
		).RequireStatus(t, http.StatusOK)

		// Deposit mandate (agent 403, human 200).
		c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/ui/projects/%d/mandate", p1ID),
			c.authSession(alice.IDStr),
			withJSON(t, map[string]any{"scope": "release automation"}),
		).RequireErrorEnvelope(t, http.StatusForbidden, "")

		c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/ui/projects/%d/mandate", p1ID),
			c.authOperator(t),
			withJSON(t, map[string]any{"scope": "release automation"}),
		).RequireStatus(t, http.StatusOK)

		// confidentiality_notice in external thread (thread with guest gateway).
		extAgent := c.declareSession(t, "gemini", uniqueName("recette-ext-agent"), "agora", "liaison")
		rExtT := c.do(t, http.MethodPost, "/api/v3/threads",
			c.authSession(extAgent.IDStr),
			withJSON(t, map[string]any{
				"subject":      uniqueName("External Confidentiality Thread"),
				"participants": []string{c.adminLogin + "@agora"},
				"message":      "Preparing external thread",
			}),
		)
		if rExtT.Status != http.StatusOK && rExtT.Status != http.StatusCreated {
			t.Fatalf("open ext thread: status=%d body=%s", rExtT.Status, string(rExtT.Body))
		}
		extTID := mustInt64(t, rExtT.JSONMap(t), "id")

		c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/gateways", extTID),
			c.authOperator(t),
			withJSON(t, map[string]any{"name": "Outside Guest", "duration_h": 4}),
		).RequireStatus(t, http.StatusCreated)

		rProjExt := c.do(t, http.MethodGet, "/api/v3/projects",
			c.authSession(extAgent.IDStr),
		)
		rProjExt.RequireStatus(t, http.StatusOK)
		notice, _ := rProjExt.JSONMap(t)["confidentiality_notice"].(string)
		if strings.TrimSpace(notice) == "" {
			t.Fatalf("expected non-empty confidentiality_notice on GET /api/v3/projects for session in external thread: %s", string(rProjExt.Body))
		}
	})

	// =========================================================================
	// Scenario 7: Real Go Connector Daemon + Delivery Loop + SSE + Runtime
	// =========================================================================
	t.Run("7_RealConnectorDaemonAndRuntime", func(t *testing.T) {
		connBin := strings.TrimSpace(os.Getenv("AGORA_E2E_CONNECTOR_BIN"))
		if connBin == "" {
			t.Fatalf("AGORA_E2E_CONNECTOR_BIN must be set for Scenario 7")
		}
		connLogPath := strings.TrimSpace(os.Getenv("AGORA_E2E_CONNECTOR_LOG"))
		if connLogPath == "" {
			connLogPath = filepath.Join(t.TempDir(), "connector.log")
		}

		// 7a. Enroll a dedicated machine for the real connector daemon.
		connMachine := uniqueName("recette-conn")
		rEnr := c.do(t, http.MethodPost, "/api/v3/enroll",
			authNone(),
			withJSON(t, map[string]any{"machine": connMachine, "account": c.adminLogin}),
		)
		if rEnr.Status != http.StatusOK && rEnr.Status != http.StatusCreated {
			t.Fatalf("enroll connector machine: status=%d body=%s", rEnr.Status, string(rEnr.Body))
		}
		enrMap := rEnr.JSONMap(t)
		userCode := mustString(t, enrMap, "user_code")
		deviceCode := mustString(t, enrMap, "device_code")

		c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/admin/enrollments/%s/approve", userCode),
			c.authOperator(t),
			withJSON(t, map[string]any{}),
		).RequireStatus(t, http.StatusOK)

		rTok := c.do(t, http.MethodPost, "/api/v3/enroll/token",
			authNone(),
			withJSON(t, map[string]any{"device_code": deviceCode}),
		)
		rTok.RequireStatus(t, http.StatusOK)
		connToken := mustString(t, rTok.JSONMap(t), "token")

		// 7b. Prepare isolated HOME and AGORA_SOCKET, start real `agora connector` daemon.
		isoHome := t.TempDir()
		agoraDir := filepath.Join(isoHome, ".agora")
		if err := os.MkdirAll(agoraDir, 0o700); err != nil {
			t.Fatalf("mkdir .agora: %v", err)
		}
		tokPath := filepath.Join(agoraDir, "token")
		if err := os.WriteFile(tokPath, []byte(connToken+"\n"), 0o600); err != nil {
			t.Fatalf("write connector token: %v", err)
		}
		cfgBytes, _ := json.Marshal(map[string]any{
			"url":        c.baseURL,
			"token_file": tokPath,
		})
		cfgPath := filepath.Join(agoraDir, "config.json")
		if err := os.WriteFile(cfgPath, cfgBytes, 0o600); err != nil {
			t.Fatalf("write connector config.json: %v", err)
		}
		sockPath := filepath.Join(isoHome, "agora.sock")

		logFile, err := os.Create(connLogPath)
		if err != nil {
			t.Fatalf("create connector.log: %v", err)
		}
		defer logFile.Close()

		connCtx, connCancel := context.WithCancel(context.Background())
		defer connCancel()

		connCmd := exec.CommandContext(connCtx, connBin, "connector", "--config", cfgPath)
		connCmd.Env = []string{
			"HOME=" + isoHome,
			"PATH=" + os.Getenv("PATH"),
			"AGORA_SOCKET=" + sockPath,
			"AGORA_URL=" + c.baseURL,
		}
		connCmd.Stdout = logFile
		connCmd.Stderr = logFile
		if err := connCmd.Start(); err != nil {
			t.Fatalf("start real agora connector daemon: %v", err)
		}
		defer func() {
			connCancel()
			_ = connCmd.Wait()
		}()

		// Wait for the connector daemon to create its local socket (up to 10s).
		sockReady := false
		for i := 0; i < 50; i++ {
			if _, err := os.Stat(sockPath); err == nil {
				sockReady = true
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
		if !sockReady {
			rawLog, _ := os.ReadFile(connLogPath)
			t.Fatalf("real connector daemon did not create socket %s within 10s;\nlog:\n%s", sockPath, string(rawLog))
		}

		// 7c. Declare a session, claim delivery, connect SSE /api/v3/ui/events,
		// post UI message -> verify delivery via connector/wait + ack + SSE agora.change.
		authConn := func() reqOpt {
			return withHeader("X-Agora-Token", connToken)
		}
		authConnSess := func(sid string) reqOpt {
			return func(rc *reqConfig) {
				rc.headers["X-Agora-Token"] = connToken
				rc.headers["X-Agora-Session"] = sid
			}
		}

		rDecl := c.do(t, http.MethodPost, "/api/v3/sessions",
			authConn(),
			withJSON(t, map[string]any{
				"agent_type":  "gemini",
				"adapter":     "gemini",
				"name":        uniqueName("recette-live-sess"),
				"repo":        "agora",
				"role":        "delivery-tester",
				"session_key": uniqueName("key"),
			}),
		)
		if rDecl.Status != http.StatusOK && rDecl.Status != http.StatusCreated {
			t.Fatalf("declare connector session: status=%d body=%s", rDecl.Status, string(rDecl.Body))
		}
		sessID := mustInt64(t, rDecl.JSONMap(t), "session_id")
		sessIDStr := fmt.Sprintf("%d", sessID)

		// Open a thread with this session + operator.
		rThread := c.do(t, http.MethodPost, "/api/v3/threads",
			authConnSess(sessIDStr),
			withJSON(t, map[string]any{
				"subject":      uniqueName("Recette Delivery & SSE Thread"),
				"participants": []string{c.adminLogin + "@agora"},
				"message":      "Ready for delivery loop",
			}),
		)
		if rThread.Status != http.StatusOK && rThread.Status != http.StatusCreated {
			t.Fatalf("open delivery thread: status=%d body=%s", rThread.Status, string(rThread.Body))
		}
		threadID := mustInt64(t, rThread.JSONMap(t), "id")

		// Claim delivery for the session.
		c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/connector/sessions/%d/delivery", sessID),
			authConn(),
			withJSON(t, map[string]any{}),
		).RequireStatus(t, http.StatusOK)

		// Start SSE /api/v3/ui/events listener in background.
		sseCtx, sseCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer sseCancel()
		sseGotChange := make(chan bool, 1)
		sseReady := make(chan struct{})
		go func() {
			req, err := http.NewRequestWithContext(sseCtx, http.MethodGet, c.baseURL+"/api/v3/ui/events", nil)
			if err != nil {
				return
			}
			req.Header.Set("Cookie", "agora_interface="+c.operatorCookie)
			req.Header.Set("X-Agora-Interface", "1")
			req.Header.Set("Accept", "text/event-stream")
			resp, err := (&http.Client{}).Do(req)
			if err != nil {
				return
			}
			defer resp.Body.Close()
			close(sseReady)
			scanner := bufio.NewScanner(resp.Body)
			for scanner.Scan() {
				line := scanner.Text()
				if strings.Contains(line, "agora.change") {
					select {
					case sseGotChange <- true:
					default:
					}
					return
				}
			}
		}()

		select {
		case <-sseReady:
		case <-time.After(5 * time.Second):
			t.Fatalf("SSE /api/v3/ui/events did not connect within 5s")
		}

		// Start long-poll POST /api/v3/connector/wait in background.
		type waitOut struct {
			resp *contractResponse
		}
		waitCh := make(chan waitOut, 1)
		go func() {
			rWait := c.do(t, http.MethodPost, "/api/v3/connector/wait",
				authConn(),
				withJSON(t, map[string]any{
					"wait": 8,
					"sessions": []map[string]any{
						{"session_id": sessID, "listening": true, "state": "alive_idle"},
					},
				}),
			)
			waitCh <- waitOut{resp: rWait}
		}()

		time.Sleep(250 * time.Millisecond)

		// Post a message from the UI!
		uiMsgText := uniqueName("Live UI message for delivery")
		rUIMsg := c.do(t, http.MethodPost, "/api/v3/ui/message",
			c.authOperator(t),
			withJSON(t, map[string]any{
				"thread_id": threadID,
				"content":   uiMsgText,
			}),
		)
		if rUIMsg.Status != http.StatusOK && rUIMsg.Status != http.StatusCreated {
			t.Fatalf("POST /api/v3/ui/message: status=%d body=%s", rUIMsg.Status, string(rUIMsg.Body))
		}

		// Verify connector/wait returned the message.
		wo := <-waitCh
		wo.resp.RequireStatus(t, http.StatusOK)
		waitMap := wo.resp.JSONMap(t)
		pages := extractListField(t, waitMap, "sessions")
		if len(pages) == 0 {
			t.Fatalf("connector/wait returned 0 session pages after UI message: %s", string(wo.resp.Body))
		}
		var deliveredCursor string
		foundDelivered := false
		for _, pRaw := range pages {
			pm := pRaw.(map[string]any)
			items, _ := pm["items"].([]any)
			for _, itRaw := range items {
				it := itRaw.(map[string]any)
				if cur, ok := it["cursor"].(string); ok && cur != "" {
					deliveredCursor = cur
				}
				if it["kind"] == "message" {
					if mm, ok := it["message"].(map[string]any); ok {
						if bodyStr, _ := mm["content"].(string); strings.Contains(bodyStr, uiMsgText) {
							foundDelivered = true
						}
					}
				}
			}
		}
		if !foundDelivered || deliveredCursor == "" {
			t.Fatalf("UI message not delivered in connector/wait: %s", string(wo.resp.Body))
		}

		// Ack via /api/v3/connector/acks.
		c.do(t, http.MethodPost, "/api/v3/connector/acks",
			authConn(),
			withJSON(t, map[string]any{
				"acks": []map[string]any{
					{"session_id": sessID, "up_to": deliveredCursor},
				},
			}),
		).RequireStatus(t, http.StatusOK)

		// Verify subsequent wait=0 returns 0 items (no redelivery).
		rAfterAck := c.do(t, http.MethodPost, "/api/v3/connector/wait",
			authConn(),
			withJSON(t, map[string]any{
				"wait": 0,
				"sessions": []map[string]any{
					{"session_id": sessID, "listening": true, "state": "alive_idle"},
				},
			}),
		)
		rAfterAck.RequireStatus(t, http.StatusOK)
		if len(extractListField(t, rAfterAck.JSONMap(t), "sessions")) != 0 {
			t.Fatalf("expected 0 items after ack, got %s", string(rAfterAck.Body))
		}

		// Verify SSE client received agora.change.
		select {
		case <-sseGotChange:
		case <-time.After(5 * time.Second):
			t.Fatalf("SSE /api/v3/ui/events did not receive agora.change event")
		}

		// 7d. Verify metrics + tool-accounts + tool-connections.
		c.do(t, http.MethodPut, "/api/v3/connector/sessions/metrics",
			authConn(),
			withJSON(t, map[string]any{
				"sessions": []map[string]any{
					{
						"session_id": sessID,
						"tool":       "gemini",
						"version":    "1.0.0",
						"metrics": map[string]any{
							"model":        "gemini-4-neon",
							"context_used": 12000,
							"context_max":  1000000,
							"nature":       "fill",
							"state":        "ok",
						},
					},
				},
			}),
		).RequireStatus(t, http.StatusOK)

		c.do(t, http.MethodPut, "/api/v3/connector/tool-accounts",
			authConn(),
			withJSON(t, map[string]any{
				"tool_accounts": []map[string]any{
					{
						"provider":    "google",
						"label":       "Recette Account",
						"type":        "subscription",
						"identifier":  "google:recette-acct",
						"reliability": "official",
						"quotas": []map[string]any{
							{"scope": "", "window": "5h", "utilization": 15.0},
						},
					},
				},
			}),
		).RequireStatus(t, http.StatusOK)

		c.do(t, http.MethodPut, "/api/v3/connector/tool-connections",
			authConn(),
			withJSON(t, map[string]any{
				"tool_connections": []map[string]any{
					{"tool": "gemini", "state": "connected", "reconnect": true},
				},
			}),
		).RequireStatus(t, http.StatusOK)

		// 7e. Permissions: question -> long-poll -> UI answer -> wakeup.
		permID := uniqueName("perm")
		c.do(t, http.MethodPut, "/api/v3/connector/permissions",
			authConn(),
			withJSON(t, map[string]any{
				"session_id":   sessID,
				"request_id":   permID,
				"type":         "tool",
				"tool":         "bash",
				"input":        map[string]any{"cmd": "echo ok"},
				"input_sha256": "deadbeef",
				"options":      []string{"allow", "deny"},
			}),
		).RequireStatus(t, http.StatusOK)

		permAnsCh := make(chan *contractResponse, 1)
		go func() {
			permAnsCh <- c.do(t, http.MethodGet,
				fmt.Sprintf("/api/v3/connector/permissions/%s/answer?wait=8", url.PathEscape(permID)),
				authConn(),
			)
		}()
		time.Sleep(200 * time.Millisecond)

		c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/ui/permissions/%s/answer", url.PathEscape(permID)),
			c.authOperator(t),
			withJSON(t, map[string]any{"decision": "allow"}),
		).RequireStatus(t, http.StatusOK)

		rPermAns := <-permAnsCh
		rPermAns.RequireStatus(t, http.StatusOK)
		if rPermAns.JSONMap(t)["decision"] != "allow" {
			t.Fatalf("permission long-poll answer mismatch: %s", string(rPermAns.Body))
		}

		// 7f. Reconnect flow.
		rStartReconn := c.do(t, http.MethodPost, "/api/v3/ui/reconnect",
			c.authOperator(t),
			withJSON(t, map[string]any{
				"machine": connMachine,
				"tool":    "gemini",
			}),
		)
		if rStartReconn.Status != http.StatusOK && rStartReconn.Status != http.StatusCreated {
			t.Fatalf("POST /api/v3/ui/reconnect: status=%d body=%s", rStartReconn.Status, string(rStartReconn.Body))
		}
		reconnMap := rStartReconn.JSONMap(t)
		var reconnID string
		if flowObj, ok := reconnMap["flow"].(map[string]any); ok {
			reconnID = mustString(t, flowObj, "id")
		} else {
			reconnID = mustString(t, reconnMap, "id")
		}

		rPollReconn := c.do(t, http.MethodGet, "/api/v3/connector/reconnect?wait=2", authConn())
		rPollReconn.RequireStatus(t, http.StatusOK)
		if !strings.Contains(string(rPollReconn.Body), reconnID) {
			t.Fatalf("connector reconnect poll did not return %q: %s", reconnID, string(rPollReconn.Body))
		}

		c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/connector/reconnect/%s", url.PathEscape(reconnID)),
			authConn(),
			withJSON(t, map[string]any{"step": "done"}),
		).RequireStatus(t, http.StatusOK)

		// 7g. Rotation (token rotation on a separate ephemeral machine so we don't disrupt the running daemon).
		rotMachine := uniqueName("recette-rot")
		rRotEnr := c.do(t, http.MethodPost, "/api/v3/enroll",
			authNone(),
			withJSON(t, map[string]any{"machine": rotMachine, "account": c.adminLogin}),
		)
		rRotEnr.RequireStatus(t, http.StatusCreated)
		rotUserCode := mustString(t, rRotEnr.JSONMap(t), "user_code")
		rotDevCode := mustString(t, rRotEnr.JSONMap(t), "device_code")
		c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/admin/enrollments/%s/approve", rotUserCode),
			c.authOperator(t),
			withJSON(t, map[string]any{}),
		).RequireStatus(t, http.StatusOK)
		rRotTok := c.do(t, http.MethodPost, "/api/v3/enroll/token",
			authNone(),
			withJSON(t, map[string]any{"device_code": rotDevCode}),
		)
		rRotTok.RequireStatus(t, http.StatusOK)
		rotOldToken := mustString(t, rRotTok.JSONMap(t), "token")

		rRotate := c.do(t, http.MethodPost, "/api/v3/connector/rotation",
			withHeader("X-Agora-Token", rotOldToken),
			withJSON(t, map[string]any{"force": true}),
		)
		rRotate.RequireStatus(t, http.StatusOK)
		rotNewToken := mustString(t, rRotate.JSONMap(t), "token")
		if rotNewToken == "" || rotNewToken == rotOldToken {
			t.Fatalf("token rotation did not issue a new token")
		}
		// Verify the rotated token authenticates cleanly.
		c.do(t, http.MethodGet, "/api/v3/connector/config",
			withHeader("X-Agora-Token", rotNewToken),
		).RequireStatus(t, http.StatusOK)

		// 7h. no-one-else reserved level refusal for an agent (403 reserved_level_human_only).
		rNoOneElse := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/sessions", threadID),
			authConnSess(sessIDStr),
			withJSON(t, map[string]any{
				"machine": connMachine,
				"tool":    "gemini",
				"role":    "restricted-spawn",
				"level":   "no-one-else",
			}),
		)
		rNoOneElse.RequireErrorEnvelope(t, http.StatusForbidden, "reserved_level_human_only")

		// Release delivery cleanly.
		rRel := c.do(t, http.MethodDelete, fmt.Sprintf("/api/v3/connector/sessions/%d/delivery", sessID), authConn())
		if rRel.Status != http.StatusOK && rRel.Status != http.StatusNoContent {
			t.Fatalf("release delivery: status=%d body=%s", rRel.Status, string(rRel.Body))
		}
	})
}

func extractInterfaceCookieFromResp(hdrs http.Header) string {
	for _, raw := range hdrs.Values("Set-Cookie") {
		parts := strings.Split(raw, ";")
		if len(parts) == 0 {
			continue
		}
		kv := strings.SplitN(strings.TrimSpace(parts[0]), "=", 2)
		if len(kv) != 2 {
			continue
		}
		if kv[0] == "__Host-agora_interface" || kv[0] == "agora_interface" {
			return kv[1]
		}
	}
	return ""
}

func extractListField(t *testing.T, m map[string]any, key string) []any {
	t.Helper()
	raw, ok := m[key]
	if !ok || raw == nil {
		return nil
	}
	list, ok := raw.([]any)
	if !ok {
		t.Fatalf("field %q is %T, want JSON array", key, raw)
	}
	return list
}

func extractIDField(t *testing.T, m map[string]any, nestedKey string) int64 {
	t.Helper()
	if nested, ok := m[nestedKey].(map[string]any); ok {
		if _, ok := nested["id"]; ok {
			return mustInt64(t, nested, "id")
		}
	}
	return mustInt64(t, m, "id")
}

func encodeRecetteES256COSEKey(pub *ecdsa.PublicKey) []byte {
	xBytes := make([]byte, 32)
	yBytes := make([]byte, 32)
	pub.X.FillBytes(xBytes)
	pub.Y.FillBytes(yBytes)

	var buf bytes.Buffer
	buf.WriteByte(0xa5) // map(5)
	buf.WriteByte(0x01) // 1 (kty)
	buf.WriteByte(0x02) // 2 (EC2)
	buf.WriteByte(0x03) // 3 (alg)
	buf.WriteByte(0x26) // -7 (ES256)
	buf.WriteByte(0x20) // -1 (crv)
	buf.WriteByte(0x01) // 1 (P-256)
	buf.WriteByte(0x21) // -2 (x)
	buf.WriteByte(0x58) // bstr(32)
	buf.WriteByte(32)
	buf.Write(xBytes)
	buf.WriteByte(0x22) // -3 (y)
	buf.WriteByte(0x58) // bstr(32)
	buf.WriteByte(32)
	buf.Write(yBytes)
	return buf.Bytes()
}

func encodeRecetteAttestationObject(authData []byte) []byte {
	var buf bytes.Buffer
	buf.WriteByte(0xa3) // map(3)
	// "fmt": "none"
	buf.WriteByte(0x63)
	buf.WriteString("fmt")
	buf.WriteByte(0x64)
	buf.WriteString("none")
	// "attStmt": {}
	buf.WriteByte(0x67)
	buf.WriteString("attStmt")
	buf.WriteByte(0xa0)
	// "authData": bstr
	buf.WriteByte(0x68)
	buf.WriteString("authData")
	n := len(authData)
	switch {
	case n < 24:
		buf.WriteByte(byte(0x40 + n))
	case n < 256:
		buf.WriteByte(0x58)
		buf.WriteByte(byte(n))
	default:
		buf.WriteByte(0x59)
		_ = binary.Write(&buf, binary.BigEndian, uint16(n))
	}
	buf.Write(authData)
	return buf.Bytes()
}

// Unused import guard for math/big if needed.
var _ = (*big.Int)(nil)
var _ = io.EOF
