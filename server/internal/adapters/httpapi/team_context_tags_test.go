package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"agora/server/db/migrations"
	"agora/server/internal/app"
)

func TestTeamContextTagsMigrationEmbedded(t *testing.T) {
	t.Parallel()
	raw, err := fs.ReadFile(migrations.FS, "000025_team_context_tags.sql")
	if err != nil {
		t.Fatalf("read migration 000025: %v", err)
	}
	sql := string(raw)
	for _, want := range []string{
		"ADD COLUMN IF NOT EXISTS context_tags TEXT[] NOT NULL DEFAULT '{}'",
		"CHECK (context_tags <@ ARRAY['work', 'personal']::text[])",
	} {
		if !strings.Contains(sql, want) {
			t.Errorf("migration 000025 missing %q", want)
		}
	}
	if strings.Contains(strings.ToUpper(sql), "CONCURRENTLY") {
		t.Error("migration 000025 must not use CONCURRENTLY")
	}
}

func TestTeamContextTagsIntegration(t *testing.T) {
	h := setupW3Harness(t)
	ctx := context.Background()
	now := h.clk.Now().UTC()

	// Find owner's organization ID.
	var orgID int64
	if err := h.pool.QueryRow(ctx, `SELECT organization_id FROM memberships WHERE user_id = $1 LIMIT 1`, h.ownerUserID).Scan(&orgID); err != nil {
		t.Fatalf("lookup org: %v", err)
	}

	// Create two non-default teams: Personal Team (will be tagged) and Untagged Team (stays empty).
	createTeam := func(name string) int64 {
		t.Helper()
		resp, raw := rtJSON(t, h.srv, http.MethodPost, fmt.Sprintf("/api/v3/ui/organizations/%d/teams", orgID),
			map[string]any{"name": name}, h.opHeaders)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create team %q: status=%d body=%s", name, resp.StatusCode, raw)
		}
		var out struct {
			ID          int64    `json:"id"`
			ContextTags []string `json:"context_tags"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("decode team %q: %v", name, err)
		}
		if out.ContextTags == nil || len(out.ContextTags) != 0 {
			t.Fatalf("new team %q context_tags = %#v, want []", name, out.ContextTags)
		}
		return out.ID
	}

	personalTeamID := createTeam("Personal Team")
	untaggedTeamID := createTeam("Untagged Team")

	// Valid PUT transitions + read-back via GET /api/v3/ui/people.
	putPath := fmt.Sprintf("/api/v3/ui/teams/%d/context-tags", personalTeamID)
	for _, tc := range []struct {
		name string
		in   []string
		want []string
	}{
		{"work", []string{"work"}, []string{"work"}},
		{"personal", []string{"personal"}, []string{"personal"}},
		{"both_dedup_sorted", []string{"work", "personal", "work"}, []string{"personal", "work"}},
		{"empty", []string{}, []string{}},
	} {
		resp, raw := rtJSON(t, h.srv, http.MethodPut, putPath, map[string]any{"context_tags": tc.in}, h.opHeaders)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: PUT status=%d body=%s", tc.name, resp.StatusCode, raw)
		}
		var put struct {
			ID          int64    `json:"id"`
			ContextTags []string `json:"context_tags"`
		}
		if err := json.Unmarshal(raw, &put); err != nil {
			t.Fatalf("%s: decode PUT: %v", tc.name, err)
		}
		if put.ID != personalTeamID || !reflect.DeepEqual(put.ContextTags, tc.want) {
			t.Fatalf("%s: PUT got id=%d tags=%#v, want id=%d tags=%#v", tc.name, put.ID, put.ContextTags, personalTeamID, tc.want)
		}

		// Read-back through /api/v3/ui/people.
		resp, raw = rtJSON(t, h.srv, http.MethodGet, "/api/v3/ui/people", nil, h.opHeaders)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: GET /ui/people status=%d body=%s", tc.name, resp.StatusCode, raw)
		}
		var ppl struct {
			Organizations []struct {
				ID    int64 `json:"id"`
				Teams []struct {
					ID          int64    `json:"id"`
					ContextTags []string `json:"context_tags"`
				} `json:"teams"`
			} `json:"organizations"`
		}
		if err := json.Unmarshal(raw, &ppl); err != nil {
			t.Fatalf("%s: decode /ui/people: %v", tc.name, err)
		}
		found := false
		for _, o := range ppl.Organizations {
			for _, tm := range o.Teams {
				if tm.ID == personalTeamID {
					found = true
					if !reflect.DeepEqual(tm.ContextTags, tc.want) {
						t.Fatalf("%s: /ui/people context_tags=%#v want %#v", tc.name, tm.ContextTags, tc.want)
					}
				}
			}
		}
		if !found {
			t.Fatalf("%s: team %d missing from /ui/people", tc.name, personalTeamID)
		}
	}

	// Set to ["personal"] and verify invalid tag -> 422 without changing stored value.
	resp, raw := rtJSON(t, h.srv, http.MethodPut, putPath, map[string]any{"context_tags": []string{"personal"}}, h.opHeaders)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("set personal: status=%d body=%s", resp.StatusCode, raw)
	}
	resp, raw = rtJSON(t, h.srv, http.MethodPut, putPath, map[string]any{"context_tags": []string{"personal", "hobby"}}, h.opHeaders)
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("invalid tag: status=%d body=%s, want 422", resp.StatusCode, raw)
	}
	var stored []string
	if err := h.pool.QueryRow(ctx, `SELECT context_tags FROM teams WHERE id = $1`, personalTeamID).Scan(&stored); err != nil || !reflect.DeepEqual(stored, []string{"personal"}) {
		t.Fatalf("stored tags after rejected PUT = %#v (err=%v), want [personal]", stored, err)
	}

	// Machine tokens (both regular and operator machines) and agent sessions are refused: human UI operator only.
	workSessID, workSessCode, workAgentID := h.declareSession(t, "work-agent")
	resp, raw = rtJSON(t, h.srv, http.MethodPut, putPath, map[string]any{"context_tags": []string{"work"}}, h.machHeaders)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("regular machine PUT: status=%d body=%s, want 403", resp.StatusCode, raw)
	}
	if _, err := h.pool.Exec(ctx, `UPDATE machines SET is_operator = TRUE WHERE id = $1`, h.machineID); err != nil {
		t.Fatalf("promote machine to operator: %v", err)
	}
	resp, raw = rtJSON(t, h.srv, http.MethodPut, putPath, map[string]any{"context_tags": []string{"work"}}, h.machHeaders)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("operator machine PUT: status=%d body=%s, want 403", resp.StatusCode, raw)
	}
	if _, err := h.pool.Exec(ctx, `UPDATE machines SET is_operator = FALSE WHERE id = $1`, h.machineID); err != nil {
		t.Fatalf("demote machine from operator: %v", err)
	}
	resp, raw = rtJSON(t, h.srv, http.MethodPut, putPath, map[string]any{"context_tags": []string{"work"}}, h.sessionHeaders(workSessCode))
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("agent session PUT: status=%d body=%s, want 403", resp.StatusCode, raw)
	}

	// Plain non-manager member in the same org gets 403; outsider in another org gets 404.
	var memberUserID, outsiderUserID int64
	if err := h.pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, state, created_at)
		VALUES ('teammate', 'Teammate One', 'teammate@example.test', FALSE, 'active', $1) RETURNING id
	`, now).Scan(&memberUserID); err != nil {
		t.Fatalf("insert member user: %v", err)
	}
	if _, err := h.pool.Exec(ctx, `
		INSERT INTO memberships (organization_id, user_id, role, created_at)
		VALUES ($1, $2, 'member', $3)
	`, orgID, memberUserID, now); err != nil {
		t.Fatalf("insert member membership: %v", err)
	}
	if _, err := h.pool.Exec(ctx, `
		INSERT INTO team_members (team_id, user_id, created_at)
		VALUES ($1, $3, $4), ($2, $3, $4)
	`, personalTeamID, untaggedTeamID, memberUserID, now); err != nil {
		t.Fatalf("insert member team memberships: %v", err)
	}
	memberTok := "member-ui-token-team-ctx-01"
	if _, err := h.pool.Exec(ctx, `
		INSERT INTO ui_sessions (token_hash, user_id, short_code, created_at, expires_at)
		VALUES ($1, $2, FALSE, $3, $4)
	`, app.SHA256Hex(memberTok), memberUserID, now, now.Add(24*time.Hour)); err != nil {
		t.Fatalf("insert member ui_session: %v", err)
	}
	memberHeaders := map[string]string{"Cookie": "agora_interface=" + memberTok, "X-Agora-Interface": "1"}
	resp, raw = rtJSON(t, h.srv, http.MethodPut, putPath, map[string]any{"context_tags": []string{"work"}}, memberHeaders)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("non-manager member PUT: status=%d body=%s, want 403", resp.StatusCode, raw)
	}

	if err := h.pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email, platform_admin, state, created_at)
		VALUES ('outsider', 'Outsider', 'outsider@example.test', FALSE, 'active', $1) RETURNING id
	`, now).Scan(&outsiderUserID); err != nil {
		t.Fatalf("insert outsider user: %v", err)
	}
	outsiderTok := "outsider-ui-token-team-ctx-01"
	if _, err := h.pool.Exec(ctx, `
		INSERT INTO ui_sessions (token_hash, user_id, short_code, created_at, expires_at)
		VALUES ($1, $2, FALSE, $3, $4)
	`, app.SHA256Hex(outsiderTok), outsiderUserID, now, now.Add(24*time.Hour)); err != nil {
		t.Fatalf("insert outsider ui_session: %v", err)
	}
	outsiderHeaders := map[string]string{"Cookie": "agora_interface=" + outsiderTok, "X-Agora-Interface": "1"}
	resp, raw = rtJSON(t, h.srv, http.MethodPut, putPath, map[string]any{"context_tags": []string{"work"}}, outsiderHeaders)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("outsider PUT: status=%d body=%s, want 404", resp.StatusCode, raw)
	}

	// Create a Work-tagged project and bind workSessID to it.
	resp, raw = rtJSON(t, h.srv, http.MethodPost, "/api/v3/ui/projects", map[string]any{"display_name": "Work Project"}, h.opHeaders)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create work project: status=%d body=%s", resp.StatusCode, raw)
	}
	var workRepo struct {
		ID int64 `json:"id"`
	}
	_ = json.Unmarshal(raw, &workRepo)
	resp, raw = rtJSON(t, h.srv, http.MethodPut, fmt.Sprintf("/api/v3/ui/projects/%d/context-tags", workRepo.ID),
		map[string]any{"context_tags": []string{"work"}}, h.opHeaders)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("tag work project: status=%d body=%s", resp.StatusCode, raw)
	}
	if _, err := h.pool.Exec(ctx, `UPDATE sessions SET repository_id = $1 WHERE id = $2`, workRepo.ID, workSessID); err != nil {
		t.Fatalf("link work session to work project: %v", err)
	}

	// 1. Projectless thread in Personal Team -> inherits ["personal"] from team.
	thPersonalOnly := h.openThread(t, "Personal team discussion", personalTeamID)
	// 2. Thread in Personal Team with a Work project session -> team labels add to project ones (["personal", "work"]).
	thMixed := h.openThread(t, "Mixed team thread", personalTeamID)
	if _, err := h.pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at)
		VALUES ($1, $2, $3, 'member', $4)
	`, thMixed, workAgentID, workSessID, now); err != nil {
		t.Fatalf("join work session to mixed team thread: %v", err)
	}
	// 3. Thread in Untagged Team with Work project session -> ["work"] (untagged team lets project rule apply).
	thUntaggedTeam := h.openThread(t, "Untagged team thread", untaggedTeamID)
	if _, err := h.pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at)
		VALUES ($1, $2, $3, 'member', $4)
	`, thUntaggedTeam, workAgentID, workSessID, now); err != nil {
		t.Fatalf("join work session to untagged team thread: %v", err)
	}

	// Verify GET /api/v3/threads/{id} returns derived context_tags and team.context_tags.
	assertThreadDetail := func(tid int64, wantTags, wantTeamTags []string) {
		t.Helper()
		resp, raw := rtJSON(t, h.srv, http.MethodGet, fmt.Sprintf("/api/v3/threads/%d", tid), nil, h.opHeaders)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /threads/%d status=%d body=%s", tid, resp.StatusCode, raw)
		}
		var detail struct {
			ContextTags []string `json:"context_tags"`
			Team        struct {
				ContextTags []string `json:"context_tags"`
			} `json:"team"`
		}
		if err := json.Unmarshal(raw, &detail); err != nil {
			t.Fatalf("decode /threads/%d: %v", tid, err)
		}
		if !reflect.DeepEqual(detail.ContextTags, wantTags) {
			t.Fatalf("thread %d detail context_tags = %#v, want %#v", tid, detail.ContextTags, wantTags)
		}
		if !reflect.DeepEqual(detail.Team.ContextTags, wantTeamTags) {
			t.Fatalf("thread %d detail team.context_tags = %#v, want %#v", tid, detail.Team.ContextTags, wantTeamTags)
		}
	}
	assertThreadDetail(thPersonalOnly, []string{"personal"}, []string{"personal"})
	assertThreadDetail(thMixed, []string{"personal", "work"}, []string{"personal"})
	assertThreadDetail(thUntaggedTeam, []string{"work"}, []string{})

	// Verify GET /api/v3/threads list matches.
	resp, raw = rtJSON(t, h.srv, http.MethodGet, "/api/v3/threads", nil, h.opHeaders)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /threads status=%d body=%s", resp.StatusCode, raw)
	}
	var listResp struct {
		Items []struct {
			ID          int64    `json:"id"`
			ContextTags []string `json:"context_tags"`
			Team        *struct {
				ContextTags []string `json:"context_tags"`
			} `json:"team"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &listResp); err != nil {
		t.Fatalf("decode /threads: %v", err)
	}
	gotByID := map[int64][]string{}
	for _, it := range listResp.Items {
		gotByID[it.ID] = it.ContextTags
	}
	if !reflect.DeepEqual(gotByID[thPersonalOnly], []string{"personal"}) ||
		!reflect.DeepEqual(gotByID[thMixed], []string{"personal", "work"}) ||
		!reflect.DeepEqual(gotByID[thUntaggedTeam], []string{"work"}) {
		t.Fatalf("/threads context_tags mismatch: got %#v", gotByID)
	}

	// Seed a foreign teammate session lent to Personal Team to verify overview sharing + foreign session derivation.
	var peerMachID, peerAgentID, peerSessID int64
	if err := h.pool.QueryRow(ctx, `
		INSERT INTO machines (owner_user_id, name, kind, is_operator, is_interface, created_at)
		VALUES ($1, 'peer-box', 'machine', FALSE, FALSE, $2) RETURNING id
	`, memberUserID, now).Scan(&peerMachID); err != nil {
		t.Fatalf("insert peer machine: %v", err)
	}
	if err := h.pool.QueryRow(ctx, `
		INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
		VALUES ($1, 'claude-code', 'peer-claude', 'peer-private-repo', $2, $2) RETURNING id
	`, peerMachID, now).Scan(&peerAgentID); err != nil {
		t.Fatalf("insert peer agent: %v", err)
	}
	if err := h.pool.QueryRow(ctx, `
		INSERT INTO sessions (agent_id, code, role, adapter, wake_mode, started_at, last_seen_at, cwd)
		VALUES ($1, 'pr001', 'peer', 'claude-code', 'push', $2, $2, '/tmp/peer') RETURNING id
	`, peerAgentID, now).Scan(&peerSessID); err != nil {
		t.Fatalf("insert peer session: %v", err)
	}
	if _, err := h.pool.Exec(ctx, `
		INSERT INTO availabilities (agent_id, team_id, direction, granted_by, liaison_session_id)
		VALUES ($1, $2, 'both', $3, $4)
	`, peerAgentID, personalTeamID, memberUserID, peerSessID); err != nil {
		t.Fatalf("insert peer availability: %v", err)
	}

	// Inspect GET /api/v3/ui/overview: team tags on teams, sharing.teams, liaisons, threads, and foreign session.
	fetchOverview := func() (map[string]any, []byte) {
		t.Helper()
		resp, raw := rtJSON(t, h.srv, http.MethodGet, "/api/v3/ui/overview?hours=24", nil, h.opHeaders)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /ui/overview status=%d body=%s", resp.StatusCode, raw)
		}
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("decode /ui/overview: %v", err)
		}
		return out, raw
	}

	_, rawOv := fetchOverview()
	var ov struct {
		Window struct {
			Sessions []struct {
				SessionID   int64    `json:"session_id"`
				IsMine      bool     `json:"is_mine"`
				ContextTags []string `json:"context_tags"`
				Liaisons    []struct {
					ID          int64    `json:"id"`
					ContextTags []string `json:"context_tags"`
				} `json:"liaisons"`
			} `json:"sessions"`
			Threads []struct {
				ID          int64    `json:"id"`
				ContextTags []string `json:"context_tags"`
				Sharing     *struct {
					Team struct {
						ID          int64    `json:"id"`
						ContextTags []string `json:"context_tags"`
					} `json:"team"`
				} `json:"sharing"`
			} `json:"threads"`
		} `json:"window"`
		Liaisons []struct {
			Team struct {
				ID          int64    `json:"id"`
				ContextTags []string `json:"context_tags"`
			} `json:"team"`
		} `json:"liaisons"`
		Teams []struct {
			ID          int64    `json:"id"`
			ContextTags []string `json:"context_tags"`
		} `json:"teams"`
		Sharing struct {
			Teams []struct {
				ID          int64    `json:"id"`
				ContextTags []string `json:"context_tags"`
			} `json:"teams"`
		} `json:"sharing"`
	}
	if err := json.Unmarshal(rawOv, &ov); err != nil {
		t.Fatalf("decode typed overview: %v", err)
	}

	foundPeer := false
	for _, s := range ov.Window.Sessions {
		if s.SessionID == peerSessID {
			foundPeer = true
			if s.IsMine {
				t.Fatal("peer session must have is_mine=false")
			}
			if !reflect.DeepEqual(s.ContextTags, []string{"personal"}) {
				t.Fatalf("peer session context_tags = %#v, want [personal]", s.ContextTags)
			}
			if len(s.Liaisons) != 1 || s.Liaisons[0].ID != personalTeamID || !reflect.DeepEqual(s.Liaisons[0].ContextTags, []string{"personal"}) {
				t.Fatalf("peer session liaisons = %#v, want team %d with [personal]", s.Liaisons, personalTeamID)
			}
		}
	}
	if !foundPeer {
		t.Fatalf("peer session %d missing from overview.window.sessions", peerSessID)
	}

	foundOvPersonalThread := false
	for _, th := range ov.Window.Threads {
		if th.ID == thPersonalOnly {
			foundOvPersonalThread = true
			if !reflect.DeepEqual(th.ContextTags, []string{"personal"}) {
				t.Fatalf("overview thread %d context_tags = %#v, want [personal]", th.ID, th.ContextTags)
			}
			if th.Sharing == nil || th.Sharing.Team.ID != personalTeamID || !reflect.DeepEqual(th.Sharing.Team.ContextTags, []string{"personal"}) {
				t.Fatalf("overview thread %d sharing.team = %#v, want team %d [personal]", th.ID, th.Sharing, personalTeamID)
			}
		}
	}
	if !foundOvPersonalThread {
		t.Fatalf("thread %d missing from overview.window.threads", thPersonalOnly)
	}

	if len(ov.Liaisons) == 0 || !reflect.DeepEqual(ov.Liaisons[0].Team.ContextTags, []string{"personal"}) {
		t.Fatalf("overview.liaisons = %#v, want team context_tags [personal]", ov.Liaisons)
	}
	teamTagsSeen := map[int64][]string{}
	for _, tm := range ov.Teams {
		teamTagsSeen[tm.ID] = tm.ContextTags
	}
	if !reflect.DeepEqual(teamTagsSeen[personalTeamID], []string{"personal"}) ||
		!reflect.DeepEqual(teamTagsSeen[untaggedTeamID], []string{}) {
		t.Fatalf("overview.teams context_tags = %#v", teamTagsSeen)
	}
	sharingTeamTagsSeen := map[int64][]string{}
	for _, tm := range ov.Sharing.Teams {
		sharingTeamTagsSeen[tm.ID] = tm.ContextTags
	}
	if !reflect.DeepEqual(sharingTeamTagsSeen[personalTeamID], []string{"personal"}) {
		t.Fatalf("overview.sharing.teams context_tags = %#v", sharingTeamTagsSeen)
	}

	// Also lend the foreign peer session to Untagged Team: having an untagged affiliation keeps it untagged ([]).
	if _, err := h.pool.Exec(ctx, `
		INSERT INTO availabilities (agent_id, team_id, direction, granted_by, liaison_session_id)
		VALUES ($1, $2, 'listen', $3, $4)
	`, peerAgentID, untaggedTeamID, memberUserID, peerSessID); err != nil {
		t.Fatalf("insert second peer availability: %v", err)
	}
	_, rawOv2 := fetchOverview()
	var ov2 struct {
		Window struct {
			Sessions []struct {
				SessionID   int64    `json:"session_id"`
				ContextTags []string `json:"context_tags"`
			} `json:"sessions"`
		} `json:"window"`
	}
	if err := json.Unmarshal(rawOv2, &ov2); err != nil {
		t.Fatalf("decode ov2: %v", err)
	}
	for _, s := range ov2.Window.Sessions {
		if s.SessionID == peerSessID && len(s.ContextTags) != 0 {
			t.Fatalf("peer session also lent to untagged team: context_tags = %#v, want []", s.ContextTags)
		}
	}
}
