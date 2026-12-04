package contract_test

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"
)

// TestB2Messaging verifies slice B2: open thread, invite participant, post and
// read messages, request with status transitions (in_progress -> done),
// reactions (add/remove), wakeups (create/list/delete), and thread close/reopen.
func TestB2Messaging(t *testing.T) {
	c := newContractClient(t)

	alice := c.declareSession(t, "gemini", uniqueName("b2-alice"), "agora", "author")
	bob := c.declareSession(t, "codex", uniqueName("b2-bob"), "agora", "reviewer")
	charlie := c.declareSession(t, "claude-code", uniqueName("b2-charlie"), "agora", "observer")

	// 1. Open thread (at least 2 participants required)
	rOpen := c.do(t, http.MethodPost, "/api/v3/threads",
		c.authSession(alice.IDStr),
		withJSON(t, map[string]any{
			"subject":      uniqueName("B2 messaging thread"),
			"goal":         "Verify messaging contract",
			"participants": []string{bob.Ref()},
		}),
	)
	rOpen.RequireStatus(t, http.StatusCreated)
	threadID := mustInt64(t, rOpen.JSONMap(t), "id")

	// 2. Invite charlie into the thread
	rInvite := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/participants", threadID),
		c.authSession(alice.IDStr),
		withJSON(t, map[string]any{
			"agent":   charlie.Ref(),
			"history": true,
		}),
	)
	if rInvite.Status != http.StatusOK && rInvite.Status != http.StatusCreated {
		t.Fatalf("POST participants: status = %d, want 200 or 201; body = %s", rInvite.Status, string(rInvite.Body))
	}

	// 3. Write a plain message as alice
	rMsg := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID),
		c.authSession(alice.IDStr),
		withJSON(t, map[string]any{
			"content": "Hello from B2 contract test",
			"summary": "Initial greeting",
		}),
	)
	rMsg.RequireStatus(t, http.StatusCreated)
	msgID := mustInt64(t, mustMap(t, rMsg.JSONMap(t), "message"), "id")

	// 4. Read messages as bob (also satisfies read-before-write guard)
	rRead := c.do(t, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages", threadID),
		c.authSession(bob.IDStr),
	)
	rRead.RequireStatus(t, http.StatusOK)
	msgItems := mustSlice(t, rRead.JSONMap(t), "items")
	foundMsg := false
	for _, raw := range msgItems {
		item, ok := raw.(map[string]any)
		if ok && int64(item["id"].(float64)) == msgID {
			foundMsg = true
			break
		}
	}
	if !foundMsg {
		t.Fatalf("message %d not found in GET /api/v3/threads/%d/messages", msgID, threadID)
	}

	// 5. Post a request from alice to bob, then update status in_progress -> done
	rReqMsg := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/messages", threadID),
		c.authSession(alice.IDStr),
		withJSON(t, map[string]any{
			"content": "Please verify the contract checklist",
			"request": map[string]any{
				"recipients": []string{bob.Ref()},
			},
		}),
	)
	rReqMsg.RequireStatus(t, http.StatusCreated)
	reqMsgID := mustInt64(t, mustMap(t, rReqMsg.JSONMap(t), "message"), "id")

	// Bob reads so bob has seen the request
	c.do(t, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages", threadID),
		c.authSession(bob.IDStr),
	).RequireStatus(t, http.StatusOK)

	rInProgress := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/requests/%d/status", reqMsgID),
		c.authSession(bob.IDStr),
		withJSON(t, map[string]any{
			"state": "in_progress",
		}),
	)
	rInProgress.RequireStatus(t, http.StatusOK)

	rDone := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/requests/%d/status", reqMsgID),
		c.authSession(bob.IDStr),
		withJSON(t, map[string]any{
			"state":  "done",
			"result": "Checklist verified",
		}),
	)
	rDone.RequireStatus(t, http.StatusOK)

	// 6. Reactions: add and delete
	emoji := url.PathEscape("👍")
	rReactAdd := c.do(t, http.MethodPut,
		fmt.Sprintf("/api/v3/threads/%d/messages/%d/reactions/%s", threadID, msgID, emoji),
		c.authSession(bob.IDStr),
	)
	if rReactAdd.Status != http.StatusOK && rReactAdd.Status != http.StatusCreated {
		t.Fatalf("PUT reaction: status = %d, want 200 or 201; body = %s", rReactAdd.Status, string(rReactAdd.Body))
	}
	rReactDel := c.do(t, http.MethodDelete,
		fmt.Sprintf("/api/v3/threads/%d/messages/%d/reactions/%s", threadID, msgID, emoji),
		c.authSession(bob.IDStr),
	)
	rReactDel.RequireStatus(t, http.StatusOK)

	// 7. Wakeups: create, list, delete
	rWakeCreate := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/wakeups", threadID),
		c.authSession(alice.IDStr),
		withJSON(t, map[string]any{
			"in":   "30m",
			"body": "Contract wakeup check",
		}),
	)
	rWakeCreate.RequireStatus(t, http.StatusCreated)
	wakeMap := rWakeCreate.JSONMap(t)
	wakeNum := mustInt64(t, mustMap(t, wakeMap, "wakeup"), "number")

	rWakeList := c.do(t, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/wakeups", threadID),
		c.authSession(alice.IDStr),
	)
	rWakeList.RequireStatus(t, http.StatusOK)
	wakeItems := mustSlice(t, rWakeList.JSONMap(t), "items")
	foundWake := false
	for _, raw := range wakeItems {
		item, ok := raw.(map[string]any)
		if ok && int64(item["number"].(float64)) == wakeNum {
			foundWake = true
			break
		}
	}
	if !foundWake {
		t.Fatalf("wakeup #%d not found in GET /api/v3/threads/%d/wakeups", wakeNum, threadID)
	}

	rWakeDel := c.do(t, http.MethodDelete, fmt.Sprintf("/api/v3/threads/%d/wakeups/%d", threadID, wakeNum),
		c.authSession(alice.IDStr),
	)
	rWakeDel.RequireStatus(t, http.StatusOK)

	// 8. Close and reopen thread
	// Alice reads latest messages before closing
	c.do(t, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/messages", threadID),
		c.authSession(alice.IDStr),
	).RequireStatus(t, http.StatusOK)

	rClose := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/close", threadID),
		c.authSession(alice.IDStr),
		withJSON(t, map[string]any{
			"conclusion": "Contract test completed",
			"confirm":    true,
		}),
	)
	rClose.RequireStatus(t, http.StatusOK)

	rReopen := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/reopen", threadID),
		c.authSession(alice.IDStr),
		withJSON(t, map[string]any{
			"reason": "Reopening for contract verification",
		}),
	)
	rReopen.RequireStatus(t, http.StatusOK)
}
