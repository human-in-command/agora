package contract_test

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Minimal valid 1x1 transparent PNG.
const samplePNGBase64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

// TestB3ContentAndAccess verifies slice B3: markdown documents (deposit + new
// version), binary attachments (upload + download), review decks (create, list
// blocks, verdict, remark), and code-based guest gateway (isolated thread read,
// refusal outside thread).
func TestB3ContentAndAccess(t *testing.T) {
	c := newContractClient(t)

	alice := c.declareSession(t, "gemini", uniqueName("b3-alice"), "agora", "author")
	bob := c.declareSession(t, "codex", uniqueName("b3-bob"), "agora", "reviewer")

	// Open primary thread A (with human operator participating via UI later) and an unrelated thread B.
	rThreadA := c.do(t, http.MethodPost, "/api/v3/threads",
		c.authSession(alice.IDStr),
		withJSON(t, map[string]any{
			"subject":      uniqueName("B3 content thread A"),
			"participants": []string{bob.Ref()},
		}),
	)
	rThreadA.RequireStatus(t, http.StatusCreated)
	threadAID := mustInt64(t, rThreadA.JSONMap(t), "id")

	rThreadB := c.do(t, http.MethodPost, "/api/v3/threads",
		c.authSession(alice.IDStr),
		withJSON(t, map[string]any{
			"subject":      uniqueName("B3 private thread B"),
			"participants": []string{bob.Ref()},
		}),
	)
	rThreadB.RequireStatus(t, http.StatusCreated)
	threadBID := mustInt64(t, rThreadB.JSONMap(t), "id")

	t.Run("DocumentsAndVersions", func(t *testing.T) {
		rDeposit := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/documents", threadAID),
			c.authSession(alice.IDStr),
			withJSON(t, map[string]any{
				"title":   "Architecture Spec",
				"content": "# Version 1\n\nInitial draft.",
			}),
		)
		rDeposit.RequireStatus(t, http.StatusCreated)
		docObj := rDeposit.JSONMap(t)
		docID := mustInt64(t, docObj, "id")
		if v := mustInt64(t, docObj, "version"); v != 1 {
			t.Fatalf("deposited document version = %d, want 1", v)
		}

		// Read v1
		rGet1 := c.do(t, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/documents/%d", threadAID, docID),
			c.authSession(bob.IDStr),
		)
		rGet1.RequireStatus(t, http.StatusOK)
		if !strings.Contains(string(rGet1.Body), "Initial draft.") {
			t.Fatalf("GET document v1 missing expected content: %s", string(rGet1.Body))
		}

		// Deposit v2
		rVer := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/documents/%d/version", threadAID, docID),
			c.authSession(alice.IDStr),
			withJSON(t, map[string]any{
				"title":   "Architecture Spec",
				"content": "# Version 2\n\nUpdated specification.",
			}),
		)
		if rVer.Status != http.StatusOK && rVer.Status != http.StatusCreated {
			t.Fatalf("POST document version: status = %d, want 200 or 201; body = %s", rVer.Status, string(rVer.Body))
		}
		verDoc := rVer.JSONMap(t)
		if v := mustInt64(t, verDoc, "version"); v != 2 {
			t.Fatalf("updated document version = %d, want 2", v)
		}

		// Read v2
		rGet2 := c.do(t, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/documents/%d", threadAID, docID),
			c.authSession(bob.IDStr),
		)
		rGet2.RequireStatus(t, http.StatusOK)
		if !strings.Contains(string(rGet2.Body), "Updated specification.") {
			t.Fatalf("GET document v2 missing updated content: %s", string(rGet2.Body))
		}
	})

	t.Run("AttachmentsUploadAndDownload", func(t *testing.T) {
		pngBytes, err := base64.StdEncoding.DecodeString(samplePNGBase64)
		if err != nil {
			t.Fatalf("decode sample png: %v", err)
		}

		uploadPath := fmt.Sprintf("/api/v3/threads/%d/attachments?name=%s", threadAID, url.QueryEscape("pixel.png"))
		rUp := c.do(t, http.MethodPost, uploadPath,
			c.authSession(alice.IDStr),
			withRawBody("image/png", pngBytes),
		)
		rUp.RequireStatus(t, http.StatusCreated)
		attObj := mustMap(t, rUp.JSONMap(t), "attachment")
		attID := mustInt64(t, attObj, "id")

		// List attachments
		rList := c.do(t, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/attachments", threadAID),
			c.authSession(bob.IDStr),
		)
		rList.RequireStatus(t, http.StatusOK)
		attItems := mustSlice(t, rList.JSONMap(t), "items")
		found := false
		for _, raw := range attItems {
			item, ok := raw.(map[string]any)
			if ok && int64(item["id"].(float64)) == attID {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("attachment %d not found in GET /api/v3/threads/%d/attachments", attID, threadAID)
		}

		// Download attachment and verify byte-for-byte integrity
		rDown := c.do(t, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/attachments/%d", threadAID, attID),
			c.authSession(bob.IDStr),
		)
		rDown.RequireStatus(t, http.StatusOK)
		if !bytes.Equal(rDown.Body, pngBytes) {
			t.Fatalf("downloaded attachment bytes mismatch: got %d bytes, want %d bytes", len(rDown.Body), len(pngBytes))
		}
	})

	t.Run("ReviewDeckBlocksVerdictAndRemark", func(t *testing.T) {
		// Create deck
		rDeck := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks", threadAID),
			c.authSession(alice.IDStr),
			withJSON(t, map[string]any{
				"title": "Design Review Deck",
			}),
		)
		rDeck.RequireStatus(t, http.StatusCreated)
		deckObj := rDeck.JSONMap(t)
		deckID := mustInt64(t, deckObj, "id")
		verdictKey := "retenu"
		if choices, ok := deckObj["choices"].([]any); ok && len(choices) > 0 {
			if first, ok := choices[0].(map[string]any); ok {
				if k, ok := first["key"].(string); ok && k != "" {
					verdictKey = k
				}
			}
		}

		// Add markdown text block
		rBlock := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/decks/%d/blocks", threadAID, deckID),
			c.authSession(alice.IDStr),
			withJSON(t, map[string]any{
				"type":    "texte",
				"content": "## Proposal A\n\nUse clean hexagonal ports.",
			}),
		)
		rBlock.RequireStatus(t, http.StatusCreated)
		blockResp := rBlock.JSONMap(t)
		blockObj := blockResp
		if inner, ok := blockResp["block"].(map[string]any); ok {
			blockObj = inner
		}
		blockID := mustInt64(t, blockObj, "id")
		blockVer := mustInt64(t, blockObj, "version")

		// List blocks via GET deck
		rGetDeck := c.do(t, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d/decks/%d", threadAID, deckID),
			c.authSession(bob.IDStr),
		)
		rGetDeck.RequireStatus(t, http.StatusOK)
		blocks := mustSlice(t, rGetDeck.JSONMap(t), "blocks")
		foundBlock := false
		for _, raw := range blocks {
			item, ok := raw.(map[string]any)
			if ok && int64(item["id"].(float64)) == blockID {
				foundBlock = true
				break
			}
		}
		if !foundBlock {
			t.Fatalf("block %d not found in GET /api/v3/threads/%d/decks/%d", blockID, threadAID, deckID)
		}

		// Agent cannot set block verdict: 403 error envelope
		rAgentVerdict := c.do(t, http.MethodPost,
			fmt.Sprintf("/api/v3/threads/%d/blocks/%d/status", threadAID, blockID),
			c.authSession(bob.IDStr),
		)
		rAgentVerdict.RequireErrorEnvelope(t, http.StatusForbidden, "")

		// Operator joins the thread (or already has UI access) and sets verdict
		rOpJoin := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/join", threadAID),
			c.authOperator(t),
		)
		if rOpJoin.Status != http.StatusOK && rOpJoin.Status != http.StatusCreated && rOpJoin.Status != http.StatusConflict {
			t.Fatalf("operator join thread: status = %d; body = %s", rOpJoin.Status, string(rOpJoin.Body))
		}

		rVerdict := c.do(t, http.MethodPost,
			fmt.Sprintf("/api/v3/ui/threads/%d/blocks/%d/status", threadAID, blockID),
			c.authOperator(t),
			withJSON(t, map[string]any{
				"status":  verdictKey,
				"version": blockVer,
			}),
		)
		rVerdict.RequireStatus(t, http.StatusOK)

		// Agent adds a remark on the block
		rRemark := c.do(t, http.MethodPost,
			fmt.Sprintf("/api/v3/threads/%d/blocks/%d/remarks", threadAID, blockID),
			c.authSession(bob.IDStr),
			withJSON(t, map[string]any{
				"body": "Looks solid, clear boundaries.",
			}),
		)
		rRemark.RequireStatus(t, http.StatusCreated)
	})

	t.Run("GuestGatewayIsolatedReadAndRefusalOutsideThread", func(t *testing.T) {
		// Ensure the operator participates in thread A before creating a gateway
		rOpJoin := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/join", threadAID),
			c.authOperator(t),
		)
		if rOpJoin.Status != http.StatusOK && rOpJoin.Status != http.StatusCreated && rOpJoin.Status != http.StatusConflict {
			t.Fatalf("operator join thread A: status = %d; body = %s", rOpJoin.Status, string(rOpJoin.Body))
		}

		// Operator creates a guest gateway on thread A
		rGW := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/gateways", threadAID),
			c.authOperator(t),
			withJSON(t, map[string]any{
				"name":       "External Reviewer",
				"duration_h": 2,
				"history":    true,
			}),
		)
		rGW.RequireStatus(t, http.StatusCreated)
		gwMap := rGW.JSONMap(t)
		code := mustString(t, gwMap, "code")

		// Guest activates the short code to obtain X-Agora-Passerelle token
		rAct := c.do(t, http.MethodPost, "/api/v3/gateway/activate",
			authNone(),
			withJSON(t, map[string]any{
				"code": code,
			}),
		)
		rAct.RequireStatus(t, http.StatusOK)
		gwToken := mustString(t, rAct.JSONMap(t), "token")

		// Guest reads thread A via /api/v3/gateway/thread
		rGWThread := c.do(t, http.MethodGet, "/api/v3/gateway/thread", authGateway(gwToken))
		rGWThread.RequireStatus(t, http.StatusOK)
		gwThreadMap := rGWThread.JSONMap(t)
		if gotID := mustInt64(t, gwThreadMap, "thread"); gotID != threadAID {
			t.Fatalf("gateway thread id = %d, want %d", gotID, threadAID)
		}

		// Guest posts a message into thread A
		rGWMsg := c.do(t, http.MethodPost, "/api/v3/gateway/messages",
			authGateway(gwToken),
			withJSON(t, map[string]any{
				"content": "Guest feedback from isolated gateway.",
			}),
		)
		rGWMsg.RequireStatus(t, http.StatusCreated)

		// Gateway token MUST be refused outside gateway routes (e.g. thread B or thread list)
		rOutThread := c.do(t, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d", threadBID), authGateway(gwToken))
		rOutThread.RequireErrorEnvelope(t, http.StatusUnauthorized, "")

		rOutList := c.do(t, http.MethodGet, "/api/v3/threads", authGateway(gwToken))
		rOutList.RequireErrorEnvelope(t, http.StatusUnauthorized, "")
	})
}
