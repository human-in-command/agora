package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	_ "modernc.org/sqlite"

	"agora/server/internal/adapters/httpapi"
	"agora/server/internal/adapters/postgres"
	"agora/server/internal/adapters/s3"
	"agora/server/internal/app"
	"agora/server/internal/domain"
)

func TestConvertHelpers(t *testing.T) {
	// Timestamps
	tsCases := []struct {
		in   any
		want string
	}{
		{"2026-11-30T12:34:56Z", "2026-11-30T12:34:56Z"},
		{"2026-11-30 12:34:56", "2026-11-30T12:34:56Z"},
		{"2026-11-30T12:34", "2026-11-30T12:34:00Z"},
		{"2026-11-24T16:32Z", "2026-11-24T16:32:00Z"},
		{int64(1700000000), time.Unix(1700000000, 0).UTC().Format(time.RFC3339)},
		{int64(1700000000000), time.Unix(1700000000, 0).UTC().Format(time.RFC3339)},
	}
	for _, tc := range tsCases {
		got, ok, err := parseTimestamp(tc.in)
		if err != nil || !ok {
			t.Fatalf("parseTimestamp(%v): ok=%v err=%v", tc.in, ok, err)
		}
		if got.Format(time.RFC3339) != tc.want {
			t.Fatalf("parseTimestamp(%v) = %s, want %s", tc.in, got.Format(time.RFC3339), tc.want)
		}
	}

	// Booleans
	if b, ok, err := parseBool(int64(1)); err != nil || !ok || !b {
		t.Fatalf("parseBool(1) = %v %v %v", b, ok, err)
	}
	if b, ok, err := parseBool(int64(0)); err != nil || !ok || b {
		t.Fatalf("parseBool(0) = %v %v %v", b, ok, err)
	}

	// JSONB fallbacks
	if got := parseJSONB("", "[]"); got != "[]" {
		t.Fatalf("parseJSONB empty = %v, want []", got)
	}
	if got := parseJSONB("{invalid", "{}"); got != "{}" {
		t.Fatalf("parseJSONB invalid = %v, want {}", got)
	}
	if got := parseJSONB(`{"k":1}`, "{}"); got != `{"k":1}` {
		t.Fatalf("parseJSONB valid = %v", got)
	}

	// NUL stripping
	if got := stripNUL("ab\x00cd"); got != "abcd" {
		t.Fatalf("stripNUL = %q", got)
	}

	// Email normalization
	if got := normalizeEmail(nil, "Alice"); got != "alice@local.agora" {
		t.Fatalf("normalizeEmail nil = %q", got)
	}
	if got := normalizeEmail("  Admin@Example.ORG ", "admin"); got != "admin@example.org" {
		t.Fatalf("normalizeEmail upper = %q", got)
	}

	// Enum mapping
	if got := mapEnum("ouvert", enumThreadState, "open"); got != "open" {
		t.Fatalf("mapEnum(ouvert) = %v", got)
	}
	if got := mapEnum("closed", enumThreadState, "open"); got != "closed" {
		t.Fatalf("mapEnum(closed) = %v", got)
	}
}

func TestSchemaCoverageMatchesBaseline(t *testing.T) {
	baselinePath := filepath.Join("..", "..", "db", "migrations", "000001_baseline.sql")
	raw, err := os.ReadFile(baselinePath)
	if err != nil {
		t.Fatalf("read baseline migration: %v", err)
	}

	re := regexp.MustCompile(`CREATE TABLE ([a-z_][a-z0-9_]*)`)
	matches := re.FindAllStringSubmatch(string(raw), -1)
	if len(matches) == 0 {
		t.Fatalf("no CREATE TABLE found in %s", baselinePath)
	}

	baselineTables := make(map[string]bool, len(matches))
	for _, m := range matches {
		baselineTables[m[1]] = true
	}

	specs := allTableSpecs()
	specTables := make(map[string]bool, len(specs))
	for _, s := range specs {
		if specTables[s.pgTable] {
			t.Fatalf("duplicate table spec: %s", s.pgTable)
		}
		specTables[s.pgTable] = true
		if !baselineTables[s.pgTable] {
			t.Fatalf("spec table %q not found in 000001_baseline.sql", s.pgTable)
		}
	}

	for tbl := range baselineTables {
		if !specTables[tbl] {
			t.Fatalf("baseline table %q is missing from allTableSpecs()", tbl)
		}
	}
}

func startTestPostgres(t *testing.T) (*pgxpool.Pool, string) {
	t.Helper()

	if dsn := os.Getenv("AGORA_TEST_POSTGRES_DSN"); dsn != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		pool, err := postgres.NewPool(ctx, dsn)
		if err != nil {
			t.Fatalf("connect AGORA_TEST_POSTGRES_DSN: %v", err)
		}
		t.Cleanup(pool.Close)
		return pool, dsn
	}

	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("skipping postgres integration test: AGORA_TEST_POSTGRES_DSN not set and docker not found")
	}
	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Skipf("skipping postgres integration test: docker daemon unavailable: %v", err)
	}

	const password = "agora_migrate_test_pw"
	cmd := exec.Command(
		"docker", "run", "--rm", "-d", "-P",
		"-e", "POSTGRES_USER=agora",
		"-e", "POSTGRES_PASSWORD="+password,
		"-e", "POSTGRES_DB=agora_migrate_test",
		"postgres:17-alpine",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Skipf("skipping postgres integration test: failed to start postgres container: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	containerID := strings.TrimSpace(string(out))
	t.Cleanup(func() {
		_ = exec.Command("docker", "rm", "-f", containerID).Run()
	})

	portOut, err := exec.Command("docker", "port", containerID, "5432/tcp").CombinedOutput()
	if err != nil {
		t.Fatalf("docker port failed: %v (%s)", err, string(portOut))
	}
	var hostPort string
	for _, line := range strings.Split(strings.TrimSpace(string(portOut)), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "0.0.0.0:") {
			hostPort = "127.0.0.1:" + strings.TrimPrefix(line, "0.0.0.0:")
			break
		}
		if strings.HasPrefix(line, "127.0.0.1:") {
			hostPort = line
			break
		}
	}
	if hostPort == "" {
		t.Fatalf("could not parse docker port output: %q", string(portOut))
	}
	dsn := fmt.Sprintf("postgres://agora:%s@%s/agora_migrate_test?sslmode=disable", password, hostPort)

	deadline := time.Now().Add(30 * time.Second)
	var pool *pgxpool.Pool
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		p, err := postgres.NewPool(ctx, dsn)
		cancel()
		if err == nil {
			pool = p
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	if pool == nil {
		t.Fatalf("postgres container did not become ready in time")
	}
	t.Cleanup(pool.Close)
	return pool, dsn
}

func createSyntheticSQLite(t *testing.T, dbPath string, uiTokenHash string) {
	t.Helper()

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open synthetic sqlite: %v", err)
	}
	defer func() { _ = db.Close() }()

	ddl := `
PRAGMA user_version = 116;

CREATE TABLE users (
	id INTEGER PRIMARY KEY,
	login TEXT NOT NULL,
	display_name TEXT NOT NULL,
	platform_admin INTEGER NOT NULL DEFAULT 0,
	state TEXT NOT NULL DEFAULT 'active',
	created_at TEXT NOT NULL,
	display TEXT,
	auto_successor INTEGER NOT NULL DEFAULT 0,
	auto_successor_threshold INTEGER,
	email TEXT,
	auto_switch_on_quota INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE organizations (
	id INTEGER PRIMARY KEY,
	name TEXT NOT NULL,
	state TEXT NOT NULL DEFAULT 'active',
	created_at TEXT NOT NULL
);

CREATE TABLE memberships (
	organization_id INTEGER NOT NULL,
	user_id INTEGER NOT NULL,
	role TEXT NOT NULL,
	created_at TEXT NOT NULL
);

CREATE TABLE teams (
	id INTEGER PRIMARY KEY,
	organization_id INTEGER NOT NULL,
	name TEXT NOT NULL,
	is_default INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL
);

CREATE TABLE team_members (
	team_id INTEGER NOT NULL,
	user_id INTEGER NOT NULL,
	created_at TEXT NOT NULL
);

CREATE TABLE ui_sessions (
	token_hash TEXT PRIMARY KEY,
	user_id INTEGER NOT NULL,
	created_at TEXT NOT NULL,
	expires_at TEXT NOT NULL,
	short_code INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE machines (
	id INTEGER PRIMARY KEY,
	name TEXT NOT NULL,
	kind TEXT NOT NULL,
	is_operator INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL,
	system TEXT,
	capabilities TEXT,
	owner_user_id INTEGER NOT NULL,
	retired_at TEXT,
	interface INTEGER NOT NULL DEFAULT 0,
	merged_into_machine_id INTEGER
);

CREATE TABLE machine_tokens (
	id INTEGER PRIMARY KEY,
	machine_id INTEGER NOT NULL,
	token_hash TEXT NOT NULL,
	issued_at TEXT NOT NULL,
	issued_via TEXT NOT NULL,
	enrollment_id INTEGER,
	revoked_at TEXT,
	revoked_by TEXT,
	revoked_reason TEXT,
	last_ip TEXT,
	last_used_at TEXT,
	uses_count INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE agents (
	id INTEGER PRIMARY KEY,
	machine_id INTEGER NOT NULL,
	agent_type TEXT NOT NULL,
	name TEXT NOT NULL,
	repo TEXT NOT NULL,
	created_at TEXT NOT NULL,
	last_seen_at TEXT NOT NULL,
	user_id INTEGER,
	display TEXT
);

CREATE TABLE tool_accounts (
	id INTEGER PRIMARY KEY,
	provider TEXT NOT NULL,
	label TEXT NOT NULL,
	type TEXT NOT NULL,
	capabilities TEXT,
	created_at TEXT NOT NULL,
	key TEXT NOT NULL,
	owner_user_id INTEGER NOT NULL
);

CREATE TABLE installations (
	id INTEGER PRIMARY KEY,
	machine_id INTEGER NOT NULL,
	tool TEXT NOT NULL,
	version TEXT,
	tool_account_id INTEGER,
	capabilities TEXT,
	measured_at TEXT
);

CREATE TABLE quota_history (
	id INTEGER PRIMARY KEY,
	tool_account_id INTEGER NOT NULL,
	window TEXT NOT NULL,
	utilization REAL,
	resets_at TEXT,
	measured_at TEXT NOT NULL,
	scope TEXT NOT NULL DEFAULT ''
);

CREATE TABLE repositories (
	id INTEGER PRIMARY KEY,
	owner_user_id INTEGER NOT NULL,
	canonical_key TEXT NOT NULL,
	display_name TEXT NOT NULL,
	status TEXT NOT NULL DEFAULT 'active',
	current_version INTEGER NOT NULL DEFAULT 0,
	verified_at TEXT,
	verified_by TEXT,
	mark TEXT,
	mark_reason TEXT,
	responder_agent_id INTEGER,
	responder_confirmed INTEGER NOT NULL DEFAULT 0,
	responder_suggested TEXT,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	mark_at TEXT,
	mark_by TEXT,
	merged_into_id INTEGER,
	merged_at TEXT,
	merged_by TEXT
);

CREATE TABLE repository_sheet_versions (
	id INTEGER PRIMARY KEY,
	repository_id INTEGER NOT NULL,
	version INTEGER NOT NULL,
	title TEXT NOT NULL DEFAULT '',
	mission TEXT NOT NULL DEFAULT '',
	purpose TEXT NOT NULL DEFAULT '',
	what_to_ask TEXT NOT NULL DEFAULT '[]',
	responsibilities TEXT NOT NULL DEFAULT '',
	out_of_scope TEXT NOT NULL DEFAULT '[]',
	status TEXT NOT NULL DEFAULT 'active',
	references_json TEXT NOT NULL DEFAULT '[]',
	project_key TEXT,
	author_kind TEXT NOT NULL,
	author_label TEXT NOT NULL,
	author_agent_id INTEGER,
	author_session_id INTEGER,
	author_machine TEXT,
	reason TEXT NOT NULL DEFAULT '',
	preflight_ok INTEGER NOT NULL DEFAULT 1,
	preflight_issues TEXT NOT NULL DEFAULT '[]',
	restored_from INTEGER,
	created_at TEXT NOT NULL
);

CREATE TABLE repository_presences (
	id INTEGER PRIMARY KEY,
	repository_id INTEGER NOT NULL,
	machine_id INTEGER NOT NULL,
	path TEXT NOT NULL,
	role TEXT NOT NULL DEFAULT '',
	archived_at TEXT,
	updated_at TEXT NOT NULL,
	updated_by TEXT NOT NULL,
	measured_json TEXT NOT NULL DEFAULT '{}',
	measured_at TEXT,
	measured_by TEXT
);

CREATE TABLE repository_mandates (
	id INTEGER PRIMARY KEY,
	owner_user_id INTEGER NOT NULL,
	repository_id INTEGER NOT NULL,
	scope TEXT NOT NULL,
	exceptions TEXT NOT NULL DEFAULT '',
	granted_at TEXT NOT NULL,
	granted_by TEXT NOT NULL,
	revoked_at TEXT,
	revoked_by TEXT
);

CREATE TABLE sessions (
	id INTEGER PRIMARY KEY,
	agent_id INTEGER NOT NULL,
	code TEXT NOT NULL,
	role TEXT,
	session_key TEXT,
	adapter TEXT NOT NULL,
	wake_mode TEXT NOT NULL,
	started_at TEXT NOT NULL,
	last_seen_at TEXT NOT NULL,
	ended_at TEXT,
	end_reason TEXT,
	relaunch_of INTEGER,
	relaunch_state TEXT NOT NULL DEFAULT 'sans_objet',
	inbox_msg_cursor INTEGER NOT NULL DEFAULT 0,
	inbox_bc_cursor INTEGER NOT NULL DEFAULT 0,
	push_paused_at TEXT,
	pid INTEGER,
	cwd TEXT,
	installation_id INTEGER,
	tool_account_id INTEGER,
	capabilities TEXT,
	model TEXT,
	context_used INTEGER,
	context_max INTEGER,
	measured_at TEXT,
	measured_for TEXT,
	shell TEXT,
	deliverer TEXT,
	deliverer_at TEXT,
	reasoning TEXT,
	tokens_input INTEGER,
	tokens_output INTEGER,
	tokens_cache_read INTEGER,
	tokens_cache_write INTEGER,
	tokens_request_count INTEGER,
	tokens_at TEXT,
	nature TEXT,
	metric_state TEXT,
	metric_reason TEXT,
	auto_successor_excluded INTEGER NOT NULL DEFAULT 0,
	auto_successor_refused_at TEXT,
	delivery_blocked TEXT,
	delivery_blocked_at TEXT,
	repo_remote TEXT,
	repo_root TEXT,
	repository_id INTEGER,
	end_prompt_at TEXT
);

CREATE TABLE threads (
	id INTEGER PRIMARY KEY,
	type TEXT NOT NULL,
	subject TEXT NOT NULL,
	created_by INTEGER NOT NULL,
	created_session INTEGER,
	created_at TEXT NOT NULL,
	state TEXT NOT NULL DEFAULT 'ouvert',
	closed_at TEXT,
	closed_by INTEGER,
	closed_reason TEXT,
	conclusion TEXT,
	reopened_at TEXT,
	archived_at TEXT,
	last_message_id INTEGER,
	last_activity_at TEXT NOT NULL,
	mandate_mode TEXT NOT NULL DEFAULT 'flottant',
	mandate_holder INTEGER,
	mandate_since TEXT,
	refers_to INTEGER,
	human_quote TEXT,
	goal TEXT,
	mandate_session INTEGER,
	scope TEXT NOT NULL,
	owner_user_id INTEGER,
	team_id INTEGER,
	team_visibility TEXT NOT NULL DEFAULT 'team',
	access TEXT NOT NULL DEFAULT 'invitation',
	creator_absent INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE thread_participants (
	id INTEGER PRIMARY KEY,
	thread_id INTEGER NOT NULL,
	agent_id INTEGER NOT NULL,
	session_id INTEGER,
	role TEXT NOT NULL,
	joined_at TEXT NOT NULL,
	added_by INTEGER,
	reads_from INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE decks (
	id INTEGER PRIMARY KEY,
	thread_id INTEGER NOT NULL,
	title TEXT NOT NULL,
	owner_agent INTEGER NOT NULL,
	created_session INTEGER,
	created_at TEXT NOT NULL,
	archived_at TEXT,
	archived_by TEXT,
	nature TEXT NOT NULL DEFAULT 'trancher',
	choice TEXT,
	audience TEXT NOT NULL DEFAULT 'humain',
	pinned_at TEXT,
	pinned_by TEXT
);

CREATE TABLE documents (
	id INTEGER PRIMARY KEY,
	thread_id INTEGER NOT NULL,
	title TEXT NOT NULL,
	content TEXT NOT NULL,
	created_by INTEGER NOT NULL,
	created_session INTEGER,
	secret_like TEXT,
	created_at TEXT NOT NULL,
	archived_at TEXT,
	archived_by TEXT,
	deck_id INTEGER
);

CREATE TABLE messages (
	id INTEGER PRIMARY KEY,
	thread_id INTEGER NOT NULL,
	kind TEXT NOT NULL,
	author_agent INTEGER,
	author_session INTEGER,
	caused_by_agent INTEGER,
	content TEXT NOT NULL,
	summary TEXT,
	reply_to INTEGER,
	reply_to_defaulted INTEGER NOT NULL DEFAULT 0,
	evidence TEXT,
	secret_like TEXT,
	options TEXT,
	recommended INTEGER,
	answer_options TEXT,
	answer_text TEXT,
	answered_at TEXT,
	answered_by INTEGER,
	withdrawn_reason TEXT,
	withdrawn_at TEXT,
	withdrawn_by INTEGER,
	viewing_doc INTEGER,
	for_agent INTEGER,
	created_at TEXT NOT NULL,
	deleted_at TEXT,
	deleted_by TEXT,
	deleted_reason TEXT,
	caused_by_session INTEGER,
	event TEXT,
	event_data TEXT,
	for_session INTEGER,
	archived_at TEXT,
	archived_by TEXT,
	display TEXT
);

CREATE TABLE attachments (
	id INTEGER PRIMARY KEY,
	thread_id INTEGER NOT NULL,
	message_id INTEGER,
	name TEXT NOT NULL,
	type TEXT NOT NULL,
	size INTEGER NOT NULL,
	sha256 TEXT NOT NULL,
	created_by INTEGER NOT NULL,
	created_session INTEGER,
	created_at TEXT NOT NULL,
	archived_at TEXT,
	archived_by TEXT
);

CREATE TABLE blocks (
	id INTEGER PRIMARY KEY,
	document_id INTEGER NOT NULL,
	thread_id INTEGER NOT NULL,
	position INTEGER NOT NULL,
	type TEXT NOT NULL,
	content TEXT,
	piece_id INTEGER,
	caption TEXT,
	status TEXT,
	version INTEGER NOT NULL,
	created_by INTEGER NOT NULL,
	created_session INTEGER,
	created_at TEXT NOT NULL,
	owner_agent INTEGER NOT NULL,
	updated_by INTEGER NOT NULL,
	updated_session INTEGER,
	updated_at TEXT NOT NULL,
	archived_at TEXT,
	archived_by INTEGER,
	secret_like TEXT
);

CREATE TABLE block_versions (
	block_id INTEGER NOT NULL,
	version INTEGER NOT NULL,
	operation TEXT NOT NULL,
	content TEXT,
	piece_id INTEGER,
	caption TEXT,
	position INTEGER NOT NULL,
	archived INTEGER NOT NULL DEFAULT 0,
	status TEXT,
	proposal_id INTEGER,
	by_agent INTEGER NOT NULL,
	by_session INTEGER,
	at TEXT NOT NULL,
	PRIMARY KEY (block_id, version)
);

CREATE TABLE secrets (
	id INTEGER PRIMARY KEY,
	message_id INTEGER NOT NULL,
	thread_id INTEGER NOT NULL,
	note TEXT,
	entrusted_by INTEGER NOT NULL,
	entrusted_at TEXT NOT NULL,
	expires_on TEXT NOT NULL,
	recipients INTEGER NOT NULL,
	received INTEGER NOT NULL DEFAULT 0,
	erased_at TEXT,
	reason TEXT
);

CREATE TABLE secret_plaintexts (
	secret_id INTEGER PRIMARY KEY,
	plaintext TEXT NOT NULL
);

CREATE TABLE secret_recipients (
	secret_id INTEGER NOT NULL,
	session_id INTEGER NOT NULL,
	received_on TEXT
);
`
	if _, err := db.Exec(ddl); err != nil {
		t.Fatalf("create synthetic sqlite schema: %v", err)
	}

	now := time.Now().UTC().Format(time.RFC3339)
	future := time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339)
	sha := strings.Repeat("a", 64)

	stmts := []string{
		fmt.Sprintf(`INSERT INTO users (id, login, display_name, platform_admin, state, created_at, display, email)
			VALUES (10, 'operator', 'Operator User', 1, 'active', '%s', 'ligne', NULL)`, now),
		fmt.Sprintf(`INSERT INTO organizations (id, name, state, created_at) VALUES (1, 'Default Org', 'active', '%s')`, now),
		fmt.Sprintf(`INSERT INTO memberships (organization_id, user_id, role, created_at) VALUES (1, 10, 'owner', '%s')`, now),
		fmt.Sprintf(`INSERT INTO teams (id, organization_id, name, is_default, created_at) VALUES (1, 1, 'Core', 1, '%s')`, now),
		fmt.Sprintf(`INSERT INTO team_members (team_id, user_id, created_at) VALUES (1, 10, '%s')`, now),
		fmt.Sprintf(`INSERT INTO ui_sessions (token_hash, user_id, created_at, expires_at, short_code) VALUES ('%s', 10, '%s', '%s', 0)`, uiTokenHash, now, future),
		fmt.Sprintf(`INSERT INTO machines (id, name, kind, is_operator, created_at, system, owner_user_id, interface)
			VALUES (1, 'agora', 'application', 1, '%s', '{"os":"linux"}', 10, 1)`, now),
		fmt.Sprintf(`INSERT INTO machines (id, name, kind, is_operator, created_at, owner_user_id, interface)
			VALUES (2, 'workstation', 'machine', 0, '%s', 10, 0)`, now),
		fmt.Sprintf(`INSERT INTO machine_tokens (id, machine_id, token_hash, issued_at, issued_via, uses_count)
			VALUES (1, 2, '%s', '%s', 'amorce', 5)`, sha, now),
		fmt.Sprintf(`INSERT INTO agents (id, machine_id, agent_type, name, repo, created_at, last_seen_at, user_id, display)
			VALUES (1, 1, 'human', 'operator', '-', '%s', '%s', 10, 'grand')`, now, now),
		fmt.Sprintf(`INSERT INTO agents (id, machine_id, agent_type, name, repo, created_at, last_seen_at)
			VALUES (2, 2, 'claude', 'builder', 'demo', '%s', '%s')`, now, now),
		fmt.Sprintf(`INSERT INTO tool_accounts (id, provider, label, type, created_at, key, owner_user_id)
			VALUES (1, 'anthropic', 'Main Sub', 'abonnement', '%s', 'anthropic:sub:1', 10)`, now),
		fmt.Sprintf(`INSERT INTO installations (id, machine_id, tool, version, tool_account_id, measured_at)
			VALUES (1, 2, 'claude', '1.2.3', 1, '%s')`, now),
		fmt.Sprintf(`INSERT INTO quota_history (id, tool_account_id, window, utilization, measured_at, scope)
			VALUES (1, 1, '5h', 0.42, '%s', '')`, now),
		fmt.Sprintf(`INSERT INTO repositories (id, owner_user_id, canonical_key, display_name, status, current_version, responder_agent_id, created_at, updated_at)
			VALUES (5, 10, 'forge/demo', 'demo', 'active', 1, 2, '%s', '%s')`, now, now),
		fmt.Sprintf(`INSERT INTO repository_sheet_versions (id, repository_id, version, title, mission, purpose, what_to_ask, responsibilities, out_of_scope, status, references_json, author_kind, author_label, author_agent_id, created_at)
			VALUES (1, 5, 1, 'Demo Service', 'Demo mission', 'Demo purpose', '["builds"]', 'Maintains demo', '[]', 'active', '[]', 'agent', 'builder@workstation', 2, '%s')`, now),
		fmt.Sprintf(`INSERT INTO repository_presences (id, repository_id, machine_id, path, role, updated_at, updated_by, measured_json)
			VALUES (1, 5, 2, '/home/dev/demo', 'primary', '%s', 'builder@workstation', '{"branch":"main"}')`, now),
		fmt.Sprintf(`INSERT INTO repository_mandates (id, owner_user_id, repository_id, scope, exceptions, granted_at, granted_by)
			VALUES (1, 10, 5, 'Run tests and open PRs', 'No prod deploy', '%s', 'operator')`, now),
		fmt.Sprintf(`INSERT INTO sessions (id, agent_id, code, role, adapter, wake_mode, started_at, last_seen_at, relaunch_state, installation_id, tool_account_id, model, context_used, context_max, tokens_input, tokens_output, nature, metric_state, measured_at, repository_id)
			VALUES (7, 2, 'abcde', 'Worker', 'claude', 'poussee', '%s', '%s', 'sans_objet', 1, 1, 'claude-sonnet', 42000, 200000, 12000, 3400, 'remplissage', 'ok', '%s', 5)`, now, now, now),
		fmt.Sprintf(`INSERT INTO threads (id, type, subject, created_by, created_session, created_at, state, last_message_id, last_activity_at, mandate_mode, scope, owner_user_id, access)
			VALUES (42, 'ferme', 'Migrated Thread Subject', 2, 7, '%s', 'ouvert', 101, '%s', 'flottant', 'personal', 10, 'libre')`, now, now),
		fmt.Sprintf(`INSERT INTO thread_participants (id, thread_id, agent_id, session_id, role, joined_at)
			VALUES (1, 42, 2, 7, 'createur', '%s')`, now),
		fmt.Sprintf(`INSERT INTO thread_participants (id, thread_id, agent_id, session_id, role, joined_at)
			VALUES (2, 42, 1, NULL, 'membre', '%s')`, now),
		fmt.Sprintf(`INSERT INTO decks (id, thread_id, title, owner_agent, created_session, created_at, nature, audience)
			VALUES (3, 42, 'Architecture Deck', 2, 7, '%s', 'trancher', 'humain')`, now),
		fmt.Sprintf(`INSERT INTO documents (id, thread_id, title, content, created_by, created_session, created_at, deck_id)
			VALUES (4, 42, 'Spec Doc', 'Hello migrated document', 2, 7, '%s', 3)`, now),
		fmt.Sprintf(`INSERT INTO messages (id, thread_id, kind, author_agent, author_session, content, created_at, event)
			VALUES (100, 42, 'systeme', NULL, NULL, 'Thread opened', '%s', 'ouverture')`, now),
		fmt.Sprintf(`INSERT INTO messages (id, thread_id, kind, author_agent, author_session, content, created_at, display)
			VALUES (101, 42, 'message', 2, 7, 'Hello from migrated SQLite!', '%s', 'ligne')`, now),
		fmt.Sprintf(`INSERT INTO attachments (id, thread_id, message_id, name, type, size, sha256, created_by, created_session, created_at)
			VALUES (9, 42, 101, 'report.txt', 'text/plain', 12, '%s', 2, 7, '%s')`, sha, now),
		fmt.Sprintf(`INSERT INTO blocks (id, document_id, thread_id, position, type, content, version, created_by, created_session, created_at, owner_agent, updated_by, updated_session, updated_at)
			VALUES (11, 3, 42, 1, 'texte', 'Block body', 1, 2, 7, '%s', 2, 2, 7, '%s')`, now, now),
		fmt.Sprintf(`INSERT INTO block_versions (block_id, version, operation, content, position, archived, by_agent, by_session, at)
			VALUES (11, 1, 'ajout', 'Block body', 1, 0, 2, 7, '%s')`, now),
		fmt.Sprintf(`INSERT INTO secrets (id, message_id, thread_id, note, entrusted_by, entrusted_at, expires_on, recipients, received)
			VALUES (15, 101, 42, 'API token', 1, '%s', '%s', 1, 0)`, now, future),
		`INSERT INTO secret_plaintexts (secret_id, plaintext) VALUES (15, 'super-secret-value')`,
		`INSERT INTO secret_recipients (secret_id, session_id) VALUES (15, 7)`,
	}

	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("seed sqlite (%s): %v", s[:min(60, len(s))], err)
		}
	}
}

type testClock struct{}

func (testClock) Now() time.Time { return time.Now().UTC() }

func TestMigrateSQLiteToPostgresAndServe(t *testing.T) {
	pool, dsn := startTestPostgres(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	rawUIToken := "migrated-ui-session-token-for-test"
	sum := sha256.Sum256([]byte(rawUIToken))
	uiTokenHash := hex.EncodeToString(sum[:])

	tmpDir := t.TempDir()
	sqPath := filepath.Join(tmpDir, "source.db")
	createSyntheticSQLite(t, sqPath, uiTokenHash)

	secretKeyHex := strings.Repeat("42", 32)
	env := map[string]string{
		"AGORA_DATABASE_URL":  dsn,
		"AGORA_SECRET_KEY":    secretKeyHex,
		"AGORA_SECRET_KEY_ID": "v1",
	}
	getenv := func(k string) string { return env[k] }

	// 1. Run full migration with JSON output.
	var stdout, stderr bytes.Buffer
	err := run(ctx, []string{"--sqlite", sqPath, "--format", "json"}, getenv, &stdout, &stderr)
	if err != nil {
		t.Fatalf("migrate failed: %v\nstderr: %s\nstdout: %s", err, stderr.String(), stdout.String())
	}

	var rep Report
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatalf("parse json report: %v\n%s", err, stdout.String())
	}
	if !rep.OK || rep.Mismatches != 0 {
		t.Fatalf("expected OK report with 0 mismatches, got OK=%v mismatches=%d", rep.OK, rep.Mismatches)
	}
	if rep.SQLiteSchemaVersion != 116 {
		t.Fatalf("expected sqlite user_version 116, got %d", rep.SQLiteSchemaVersion)
	}
	if rep.SequencesReset == 0 {
		t.Fatalf("expected sequences to be reset")
	}

	// Verify session_metrics was populated from sessions.
	var metricsCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM session_metrics WHERE session_id = 7 AND nature = 'fill' AND metric_state = 'ok'`).Scan(&metricsCount); err != nil {
		t.Fatalf("query session_metrics: %v", err)
	}
	if metricsCount != 1 {
		t.Fatalf("expected 1 row in session_metrics, got %d", metricsCount)
	}

	// Verify secret_plaintexts AEAD decryption works with AGORA_SECRET_KEY.
	var ciphertext, nonce []byte
	var keyID string
	if err := pool.QueryRow(ctx, `SELECT ciphertext, nonce, key_id FROM secret_plaintexts WHERE secret_id = 15`).Scan(&ciphertext, &nonce, &keyID); err != nil {
		t.Fatalf("query secret_plaintexts: %v", err)
	}
	ring, err := domain.NewSecretKeyRingFromHex("v1", secretKeyHex)
	if err != nil {
		t.Fatalf("build key ring: %v", err)
	}
	plain, err := domain.OpenSecret(ring, []byte("agora:secret:thread:42"), domain.SecretEnvelope{
		Ciphertext: ciphertext,
		Nonce:      nonce,
		KeyID:      keyID,
	})
	if err != nil || string(plain) != "super-secret-value" {
		t.Fatalf("decrypt migrated secret: plain=%q err=%v", string(plain), err)
	}

	// 2. Re-running without --truncate must refuse on non-empty PG.
	stdout.Reset()
	stderr.Reset()
	if err := run(ctx, []string{"--sqlite", sqPath, "--format", "json"}, getenv, &stdout, &stderr); err == nil {
		t.Fatalf("expected refusal when target PG is non-empty and --truncate is false")
	}

	// 3. Run --verify-only and assert 0 mismatches.
	stdout.Reset()
	stderr.Reset()
	if err := run(ctx, []string{"--sqlite", sqPath, "--verify-only", "--format", "json"}, getenv, &stdout, &stderr); err != nil {
		t.Fatalf("verify-only failed: %v\n%s", err, stderr.String())
	}
	var verifyRep Report
	if err := json.Unmarshal(stdout.Bytes(), &verifyRep); err != nil {
		t.Fatalf("parse verify json report: %v", err)
	}
	if !verifyRep.OK || verifyRep.Mismatches != 0 || verifyRep.Mode != "verify" {
		t.Fatalf("unexpected verify report: %+v", verifyRep)
	}

	// 4. Verify sequences do not collide on new inserts.
	var newUserID int64
	err = pool.QueryRow(ctx, `
		INSERT INTO users (login, display_name, email)
		VALUES ('newuser', 'New User', 'newuser@example.org')
		RETURNING id
	`).Scan(&newUserID)
	if err != nil {
		t.Fatalf("insert new user after migration: %v", err)
	}
	if newUserID <= 10 {
		t.Fatalf("expected newUserID > 10, got %d", newUserID)
	}

	var newMsgID int64
	err = pool.QueryRow(ctx, `
		INSERT INTO messages (thread_id, owner_user_id, kind, author_agent, author_session, content)
		VALUES (42, 10, 'message', 2, 7, 'Post-migration message')
		RETURNING id
	`).Scan(&newMsgID)
	if err != nil {
		t.Fatalf("insert new message after migration: %v", err)
	}
	if newMsgID <= 101 {
		t.Fatalf("expected newMsgID > 101, got %d", newMsgID)
	}

	// 5. Boot real agora-server HTTP router against the migrated PG and verify reads.
	txMgr := postgres.NewTxManager(pool)
	clk := testClock{}
	authRepo := postgres.NewAuthRepo(pool)
	machineRepo := postgres.NewMachineRepo(pool)
	sessionRepo := postgres.NewSessionRepo(pool)
	gatewayRepo := postgres.NewGatewayRepo(pool)
	msgRepo := postgres.NewMessagingRepo(pool)
	contentRepo := postgres.NewContentRepo(pool)
	orchRepo := postgres.NewOrchestrationRepo(pool)
	projRepo := postgres.NewProjectsRepo(pool)
	uiRepo := postgres.NewUIRepo(pool)
	ephemeral := postgres.NewEphemeralStore(pool, clk)
	bus := postgres.NewEventBus(pool)
	objStore := s3.NewMemoryObjectStore()

	authSvc := app.NewAuthService(txMgr, authRepo, machineRepo, sessionRepo, gatewayRepo, clk)
	enrollSvc := app.NewEnrollmentService(txMgr, authRepo, machineRepo, clk)
	machineSvc := app.NewMachineService(machineRepo)
	sessionSvc := app.NewSessionService(txMgr, sessionRepo, ephemeral, clk, "test-migrate")
	msgSvc := app.NewMessagingService(txMgr, msgRepo, authRepo, bus, clk)
	contentSvc := app.NewContentService(txMgr, contentRepo, objStore, clk, ring)
	orchSvc := app.NewOrchestrationService(txMgr, orchRepo, machineRepo, sessionRepo, msgSvc, bus, clk)
	projSvc := app.NewProjectsService(txMgr, projRepo, clk)
	uiSvc := app.NewUIService(uiRepo, clk, "test-migrate")

	router := httpapi.NewRouter(httpapi.Dependencies{
		Version:       "test-migrate",
		Clock:         clk,
		ReadyCheck:    pool.Ping,
		Auth:          authSvc,
		Enrollment:    enrollSvc,
		Machines:      machineSvc,
		Sessions:      sessionSvc,
		Messaging:     msgSvc,
		Content:       contentSvc,
		Orchestration: orchSvc,
		Projects:      projSvc,
		UI:            uiSvc,
		EventBus:      bus,
	})

	// 5a. Deep health check
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v3/health?deep=true", nil)
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v3/health?deep=true = %d: %s", rec.Code, rec.Body.String())
	}

	// 5b. UI session check with migrated cookie
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v3/ui/session", nil)
	req.AddCookie(&http.Cookie{Name: "agora_interface", Value: rawUIToken})
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v3/ui/session = %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"login":"operator"`) {
		t.Fatalf("unexpected ui/session response: %s", rec.Body.String())
	}

	// 5c. Read migrated threads
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v3/threads", nil)
	req.AddCookie(&http.Cookie{Name: "agora_interface", Value: rawUIToken})
	req.Header.Set("X-Agora-Interface", "1")
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v3/threads = %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "Migrated Thread Subject") {
		t.Fatalf("migrated thread missing from /api/v3/threads: %s", rec.Body.String())
	}

	// 5d. Read migrated messages
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v3/threads/42/messages", nil)
	req.AddCookie(&http.Cookie{Name: "agora_interface", Value: rawUIToken})
	req.Header.Set("X-Agora-Interface", "1")
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v3/threads/42/messages = %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "Hello from migrated SQLite!") {
		t.Fatalf("migrated message missing from /api/v3/threads/42/messages: %s", rec.Body.String())
	}

	// 5e. Read migrated projects
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v3/projects", nil)
	req.AddCookie(&http.Cookie{Name: "agora_interface", Value: rawUIToken})
	req.Header.Set("X-Agora-Interface", "1")
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v3/projects = %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "Demo Service") {
		t.Fatalf("migrated project missing from /api/v3/projects: %s", rec.Body.String())
	}
}
