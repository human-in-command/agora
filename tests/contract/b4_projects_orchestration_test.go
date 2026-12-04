package contract_test

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// TestB4ProjectsAndOrchestration verifies slice B4: project directory (create,
// describe sheet, who-handles, dispute, reversible merge/unmerge, measured
// presence, collector drifts & summary, confidentiality_notice in external
// thread, zero sheets on /threads/{id}/sheets for guest, draft service +
// publish refusal for agent, mandate refusal for agent), and reserved
// no-one-else launch level refusal (403 reserved_level_human_only) for agents.
func TestB4ProjectsAndOrchestration(t *testing.T) {
	c := newContractClient(t)

	alice := c.declareSession(t, "gemini", uniqueName("b4-alice"), "agora", "architect")
	bob := c.declareSession(t, "codex", uniqueName("b4-bob"), "agora", "operator-peer")

	var project1ID, project2ID int64

	t.Run("ProjectDirectoryCRUDWhoHandlesDisputeMergeUnmerge", func(t *testing.T) {
		p1Name := uniqueName("billing-core")
		rCreate1 := c.do(t, http.MethodPost, "/api/v3/projects",
			c.authSession(alice.IDStr),
			withJSON(t, map[string]any{
				"display_name": p1Name,
				"remote":       fmt.Sprintf("git@forge.local:org/%s.git", p1Name),
				"path":         "/srv/repos/" + p1Name,
				"machine":      c.machine,
			}),
		)
		if rCreate1.Status != http.StatusOK && rCreate1.Status != http.StatusCreated {
			t.Fatalf("POST /api/v3/projects: status = %d, want 200 or 201; body = %s", rCreate1.Status, string(rCreate1.Body))
		}
		p1Map := rCreate1.JSONMap(t)
		project1ID = mustInt64(t, p1Map, "id")

		// Declare a session working in project 1 so it is authorized to update its sheet
		p1Agent := c.declareSession(t, "gemini", uniqueName("b4-p1-owner"), p1Name, "maintainer")

		// Describe project 1 sheet
		rSheet := c.do(t, http.MethodPut, fmt.Sprintf("/api/v3/projects/%d/sheet", project1ID),
			c.authSession(p1Agent.IDStr),
			withJSON(t, map[string]any{
				"base_version":     0,
				"title":            "Billing Core Service",
				"mission":          "Handle invoice generation and ledger settlement",
				"purpose":          "Authoritative billing engine",
				"what_to_ask":      []string{"invoicing", "ledger settlement"},
				"responsibilities": "Generate invoices and reconcile ledger entries.",
			}),
		)
		rSheet.RequireStatus(t, http.StatusOK)

		// who-handles lookup
		rWho := c.do(t, http.MethodGet,
			"/api/v3/projects/who-handles?topic="+url.QueryEscape("invoicing"),
			c.authSession(alice.IDStr),
		)
		rWho.RequireStatus(t, http.StatusOK)
		if !strings.Contains(string(rWho.Body), p1Name) && !strings.Contains(string(rWho.Body), "Billing Core Service") {
			t.Fatalf("GET /api/v3/projects/who-handles did not return project %q: %s", p1Name, string(rWho.Body))
		}

		// Dispute project sheet
		rDispute := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/projects/%d/dispute", project1ID),
			c.authSession(bob.IDStr),
			withJSON(t, map[string]any{
				"reason": "Ledger settlement scope overlaps with treasury service",
			}),
		)
		if rDispute.Status != http.StatusOK && rDispute.Status != http.StatusCreated {
			t.Fatalf("POST dispute: status = %d, want 200 or 201; body = %s", rDispute.Status, string(rDispute.Body))
		}

		// Create second project, merge (same), then reversibly unmerge
		p2Name := uniqueName("billing-dup")
		rCreate2 := c.do(t, http.MethodPost, "/api/v3/projects",
			c.authSession(alice.IDStr),
			withJSON(t, map[string]any{
				"display_name": p2Name,
				"remote":       fmt.Sprintf("git@forge.local:org/%s.git", p2Name),
				"path":         "/srv/repos/" + p2Name,
				"machine":      c.machine,
			}),
		)
		if rCreate2.Status != http.StatusOK && rCreate2.Status != http.StatusCreated {
			t.Fatalf("POST /api/v3/projects (2): status = %d, want 200 or 201; body = %s", rCreate2.Status, string(rCreate2.Body))
		}
		project2ID = mustInt64(t, rCreate2.JSONMap(t), "id")

		rMerge := c.do(t, http.MethodPost, "/api/v3/projects/same",
			c.authSession(alice.IDStr),
			withJSON(t, map[string]any{
				"first_repository_id":  project1ID,
				"second_repository_id": project2ID,
			}),
		)
		rMerge.RequireStatus(t, http.StatusOK)

		rUnmerge := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/projects/%d/unmerge", project2ID),
			c.authSession(alice.IDStr),
		)
		rUnmerge.RequireStatus(t, http.StatusOK)
	})

	t.Run("MeasuredPresenceDriftsAndCollectorSummary", func(t *testing.T) {
		if project1ID == 0 {
			t.Fatalf("project1ID not initialized")
		}

		rMeas := c.do(t, http.MethodPut,
			fmt.Sprintf("/api/v3/projects/%d/presences/%s/measured", project1ID, url.PathEscape(c.machine)),
			c.authMachine(),
			withJSON(t, map[string]any{
				"systemd_units":  []string{"billing-core.service"},
				"timers":         []string{"billing-reconcile.timer"},
				"k3s_namespaces": []string{"billing"},
				"ports":          []int{8081},
				"domains":        []string{"billing.internal.example"},
				"path":           "/srv/repos/billing-core",
			}),
		)
		rMeas.RequireStatus(t, http.StatusOK)

		rDrifts := c.do(t, http.MethodPost, "/api/v3/projects/drifts",
			c.authMachine(),
			withJSON(t, map[string]any{
				"machine": c.machine,
				"drifts": []map[string]any{
					{
						"repository_id": project1ID,
						"kind":          "port",
						"subject":       "tcp:8081",
						"summary":       "Listening port detected on host",
					},
				},
			}),
		)
		rDrifts.RequireStatus(t, http.StatusOK)

		rSummary := c.do(t, http.MethodGet, "/api/v3/projects/summary", c.authMachine())
		rSummary.RequireStatus(t, http.StatusOK)
		sumMap := rSummary.JSONMap(t)
		if len(sumMap) == 0 {
			t.Fatalf("GET /api/v3/projects/summary returned empty payload")
		}
	})

	t.Run("ConfidentialityNoticeAndGuestZeroSheets", func(t *testing.T) {
		// Create a dedicated session participating in a thread with a guest gateway (external thread)
		extAgent := c.declareSession(t, "gemini", uniqueName("b4-ext"), "agora", "liaison-helper")
		rExtThread := c.do(t, http.MethodPost, "/api/v3/threads",
			c.authSession(extAgent.IDStr),
			withJSON(t, map[string]any{
				"subject":      uniqueName("B4 external guest thread"),
				"participants": []string{bob.Ref()},
			}),
		)
		rExtThread.RequireStatus(t, http.StatusCreated)
		extThreadID := mustInt64(t, rExtThread.JSONMap(t), "id")

		// Operator joins thread then opens a guest gateway on that thread
		rOpJoin := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/ui/threads/%d/join", extThreadID),
			c.authOperator(t),
		)
		if rOpJoin.Status != http.StatusOK && rOpJoin.Status != http.StatusCreated && rOpJoin.Status != http.StatusConflict {
			t.Fatalf("operator join extThread: status = %d; body = %s", rOpJoin.Status, string(rOpJoin.Body))
		}

		rGW := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/threads/%d/gateways", extThreadID),
			c.authOperator(t),
			withJSON(t, map[string]any{
				"name":       "Third-Party Guest",
				"duration_h": 2,
				"history":    true,
			}),
		)
		rGW.RequireStatus(t, http.StatusCreated)
		gwCode := mustString(t, rGW.JSONMap(t), "code")

		rAct := c.do(t, http.MethodPost, "/api/v3/gateway/activate",
			authNone(),
			withJSON(t, map[string]any{"code": gwCode}),
		)
		rAct.RequireStatus(t, http.StatusOK)
		gwToken := mustString(t, rAct.JSONMap(t), "token")

		// extAgent queries /api/v3/projects -> must include confidentiality_notice
		rProjects := c.do(t, http.MethodGet, "/api/v3/projects", c.authSession(extAgent.IDStr))
		rProjects.RequireStatus(t, http.StatusOK)
		projMap := rProjects.JSONMap(t)
		notice, _ := projMap["confidentiality_notice"].(string)
		if strings.TrimSpace(notice) == "" {
			t.Fatalf("GET /api/v3/projects in external thread: expected non-empty confidentiality_notice, got %v", projMap)
		}

		// Guest querying /api/v3/threads/{id}/sheets MUST receive 0 sheets
		rGuestSheets := c.do(t, http.MethodGet,
			fmt.Sprintf("/api/v3/threads/%d/sheets", extThreadID),
			authGateway(gwToken),
		)
		rGuestSheets.RequireStatus(t, http.StatusOK)
		gsMap := rGuestSheets.JSONMap(t)
		items := mustSlice(t, gsMap, "items")
		count := mustInt64(t, gsMap, "count")
		if len(items) != 0 || count != 0 {
			t.Fatalf("GET /api/v3/threads/%d/sheets for guest: got count=%d items=%d, want 0", extThreadID, count, len(items))
		}
	})

	t.Run("ServicesDraftAndAgentRefusalsForPublishAndMandate", func(t *testing.T) {
		if project1ID == 0 {
			t.Fatalf("project1ID not initialized")
		}

		// Agent creates a draft service
		rSvc := c.do(t, http.MethodPost, "/api/v3/services",
			c.authSession(alice.IDStr),
			withJSON(t, map[string]any{
				"repository_id":   project1ID,
				"public_name":     uniqueName("billing-api"),
				"audience_kind":   "link",
				"audience_target": "partner-review",
			}),
		)
		if rSvc.Status != http.StatusOK && rSvc.Status != http.StatusCreated {
			t.Fatalf("POST /api/v3/services: status = %d, want 200 or 201; body = %s", rSvc.Status, string(rSvc.Body))
		}
		svcMap := rSvc.JSONMap(t)
		svcObj := svcMap
		if inner, ok := svcMap["service"].(map[string]any); ok {
			svcObj = inner
		}
		svcID := mustInt64(t, svcObj, "id")

		// Agent MUST be refused when attempting to publish the service
		rPubRefuse := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/ui/services/%d/publish", svcID),
			c.authSession(alice.IDStr),
			withJSON(t, map[string]any{
				"action": "publish",
			}),
		)
		rPubRefuse.RequireErrorEnvelope(t, http.StatusForbidden, "")

		// Agent MUST be refused when attempting to set a project mandate
		rMandateRefuse := c.do(t, http.MethodPost, fmt.Sprintf("/api/v3/ui/projects/%d/mandate", project1ID),
			c.authSession(alice.IDStr),
			withJSON(t, map[string]any{
				"scope": "Autonomous production deploys",
			}),
		)
		rMandateRefuse.RequireErrorEnvelope(t, http.StatusForbidden, "")
	})

	t.Run("ReservedLevelNoOneElseRefusedForAgent", func(t *testing.T) {
		rLaunch := c.do(t, http.MethodPost, "/api/v3/sessions/launch",
			c.authSession(alice.IDStr),
			withJSON(t, map[string]any{
				"machine": c.machine,
				"level":   "no-one-else",
				"role":    "restricted-task",
				"new_thread": map[string]any{
					"subject": uniqueName("B4 reserved level test"),
				},
			}),
		)
		rLaunch.RequireErrorEnvelope(t, http.StatusForbidden, "reserved_level_human_only")
	})
}
