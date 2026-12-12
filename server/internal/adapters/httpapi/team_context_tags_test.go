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

	"agora/server/db/migrations"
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

	// Nothing sets a team's tags any more: the stored value is seeded directly, and the
	// route that used to set it is gone.
	if _, err := h.pool.Exec(ctx, `UPDATE teams SET context_tags = ARRAY['personal'] WHERE id = $1`, personalTeamID); err != nil {
		t.Fatalf("seed team context tags: %v", err)
	}
	resp, raw := rtJSON(t, h.srv, http.MethodPut, fmt.Sprintf("/api/v3/ui/teams/%d/context-tags", personalTeamID),
		map[string]any{"context_tags": []string{"work"}}, h.opHeaders)
	if resp.StatusCode == http.StatusOK {
		t.Fatalf("PUT team context-tags still answers 200: body=%s", raw)
	}
	var stored []string
	if err := h.pool.QueryRow(ctx, `SELECT context_tags FROM teams WHERE id = $1`, personalTeamID).Scan(&stored); err != nil || !reflect.DeepEqual(stored, []string{"personal"}) {
		t.Fatalf("stored tags = %#v (err=%v), want [personal]", stored, err)
	}

	workSessID, _, workAgentID := h.declareSession(t, "work-agent")
	var memberUserID int64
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

	// Seed work space and create a Work-space project, then bind workSessID to it.
	if _, err := h.pool.Exec(ctx, `
		INSERT INTO spaces (owner_user_id, key, label, is_default)
		VALUES ($1, 'work', 'Pro', FALSE)
		ON CONFLICT (owner_user_id, key) DO NOTHING
	`, h.ownerUserID); err != nil {
		t.Fatalf("seed work space: %v", err)
	}
	resp, raw = rtJSON(t, h.srv, http.MethodPost, "/api/v3/ui/projects", map[string]any{"display_name": "Work Project"}, h.opHeaders)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create work project: status=%d body=%s", resp.StatusCode, raw)
	}
	var workRepo struct {
		ID int64 `json:"id"`
	}
	_ = json.Unmarshal(raw, &workRepo)
	resp, raw = rtJSON(t, h.srv, http.MethodPut, fmt.Sprintf("/api/v3/ui/projects/%d/spaces", workRepo.ID),
		map[string]any{"spaces": []string{"work"}, "all_spaces": false}, h.opHeaders)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("assign work space: status=%d body=%s", resp.StatusCode, raw)
	}
	if _, err := h.pool.Exec(ctx, `UPDATE sessions SET repository_id = $1 WHERE id = $2`, workRepo.ID, workSessID); err != nil {
		t.Fatalf("link work session to work project: %v", err)
	}

	// 1. Projectless thread in Personal Team -> untagged ([]): a team's own tags play no part.
	thPersonalOnly := h.openThread(t, "Personal team discussion", personalTeamID)
	// 2. Thread in Personal Team with a Work project session -> its project's tags only (["work"]).
	thMixed := h.openThread(t, "Mixed team thread", personalTeamID)
	if _, err := h.pool.Exec(ctx, `
		INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at)
		VALUES ($1, $2, $3, 'member', $4)
	`, thMixed, workAgentID, workSessID, now); err != nil {
		t.Fatalf("join work session to mixed team thread: %v", err)
	}
	// 3. Thread in Untagged Team with Work project session -> ["work"].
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
			Spaces []string `json:"spaces"`
			Team   struct {
				ContextTags []string `json:"context_tags"`
			} `json:"team"`
		}
		if err := json.Unmarshal(raw, &detail); err != nil {
			t.Fatalf("decode /threads/%d: %v", tid, err)
		}
		if !reflect.DeepEqual(detail.Spaces, wantTags) {
			t.Fatalf("thread %d detail spaces = %#v, want %#v", tid, detail.Spaces, wantTags)
		}
		if !reflect.DeepEqual(detail.Team.ContextTags, wantTeamTags) {
			t.Fatalf("thread %d detail team.context_tags = %#v, want %#v", tid, detail.Team.ContextTags, wantTeamTags)
		}
	}
	assertThreadDetail(thPersonalOnly, []string{}, []string{"personal"})
	assertThreadDetail(thMixed, []string{"work"}, []string{"personal"})
	assertThreadDetail(thUntaggedTeam, []string{"work"}, []string{})

	// Verify GET /api/v3/threads list matches.
	resp, raw = rtJSON(t, h.srv, http.MethodGet, "/api/v3/threads", nil, h.opHeaders)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /threads status=%d body=%s", resp.StatusCode, raw)
	}
	var listResp struct {
		Items []struct {
			ID     int64    `json:"id"`
			Spaces []string `json:"spaces"`
			Team   *struct {
				ContextTags []string `json:"context_tags"`
			} `json:"team"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &listResp); err != nil {
		t.Fatalf("decode /threads: %v", err)
	}
	gotByID := map[int64][]string{}
	for _, it := range listResp.Items {
		gotByID[it.ID] = it.Spaces
	}
	if !reflect.DeepEqual(gotByID[thPersonalOnly], []string{}) ||
		!reflect.DeepEqual(gotByID[thMixed], []string{"work"}) ||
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
				SessionID int64    `json:"session_id"`
				IsMine    bool     `json:"is_mine"`
				Spaces    []string `json:"spaces"`
				Liaisons  []struct {
					ID          int64    `json:"id"`
					ContextTags []string `json:"context_tags"`
				} `json:"liaisons"`
			} `json:"sessions"`
			Threads []struct {
				ID      int64    `json:"id"`
				Spaces  []string `json:"spaces"`
				Sharing *struct {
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
			// Lent to a team but in no thread: unclassified, a team's own tags play no part.
			if !reflect.DeepEqual(s.Spaces, []string{}) {
				t.Fatalf("peer session spaces = %#v, want []", s.Spaces)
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
			if !reflect.DeepEqual(th.Spaces, []string{}) {
				t.Fatalf("overview thread %d spaces = %#v, want []", th.ID, th.Spaces)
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

	// Also lend the foreign peer session to Untagged Team: it stays untagged ([]).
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
				SessionID int64    `json:"session_id"`
				Spaces    []string `json:"spaces"`
			} `json:"sessions"`
		} `json:"window"`
	}
	if err := json.Unmarshal(rawOv2, &ov2); err != nil {
		t.Fatalf("decode ov2: %v", err)
	}
	for _, s := range ov2.Window.Sessions {
		if s.SessionID == peerSessID && len(s.Spaces) != 0 {
			t.Fatalf("peer session also lent to untagged team: spaces = %#v, want []", s.Spaces)
		}
	}
}
