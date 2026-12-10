package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// wave4bEnv bundles a real PostgreSQL schema with the services under test and one owner universe.
type wave4bEnv struct {
	t        *testing.T
	pool     *pgxpool.Pool
	clk      *auditClock
	projects *ProjectsService
	orch     *OrchestrationService
	suf      string

	userID, machineID, agentID int64
	machineName                string
}

func newWave4bEnv(t *testing.T) *wave4bEnv {
	t.Helper()
	pool := startAuditTestPostgres(t)
	e := &wave4bEnv{
		t:    t,
		pool: pool,
		clk:  &auditClock{now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)},
		suf:  randomAuditSuffix(t),
	}
	tx := postgres.NewTxManager(pool)
	e.projects = NewProjectsService(tx, postgres.NewProjectsRepo(pool), e.clk)
	e.orch = NewOrchestrationService(tx, postgres.NewOrchestrationRepo(pool), nil, nil, nil, &auditBus{}, e.clk)
	e.userID = e.insertUser("owner")
	e.machineName = "box-" + e.suf
	e.machineID = e.insertMachine(e.userID, e.machineName)
	e.agentID = e.insertAgent(e.machineID, "agora", "dev")
	return e
}

func (e *wave4bEnv) scan(query string, args ...any) int64 {
	e.t.Helper()
	var id int64
	if err := e.pool.QueryRow(context.Background(), query, args...).Scan(&id); err != nil {
		e.t.Fatalf("%s: %v", query, err)
	}
	return id
}

func (e *wave4bEnv) exec(query string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(context.Background(), query, args...); err != nil {
		e.t.Fatalf("%s: %v", query, err)
	}
}

func (e *wave4bEnv) insertUser(label string) int64 {
	login := label + "-" + e.suf
	return e.scan(`INSERT INTO users (login, email, display_name, state, platform_admin, created_at)
		VALUES ($1, $2, $1, 'active', FALSE, $3) RETURNING id`, login, login+"@example.test", e.clk.now)
}

func (e *wave4bEnv) insertMachine(userID int64, name string) int64 {
	return e.scan(`INSERT INTO machines (name, kind, owner_user_id, created_at) VALUES ($1, 'machine', $2, $3) RETURNING id`,
		name, userID, e.clk.now)
}

func (e *wave4bEnv) insertAgent(machineID int64, repo, name string) int64 {
	return e.scan(`INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at)
		VALUES ($1, 'claude-code', $2, $3, $4, $4) RETURNING id`, machineID, name+"-"+e.suf, repo, e.clk.now)
}

func (e *wave4bEnv) insertSession(agentID int64, code, cwd, root string) int64 {
	return e.scan(`INSERT INTO sessions (agent_id, code, adapter, wake_mode, started_at, last_seen_at, cwd, repo_root)
		VALUES ($1, $2, 'claude-code', 'push', $3, $3, NULLIF($4, ''), NULLIF($5, '')) RETURNING id`,
		agentID, code, e.clk.now, cwd, root)
}

func (e *wave4bEnv) operator(userID int64) domain.Actor {
	return domain.Actor{Kind: domain.ActorOperator, UserID: userID, UserLogin: "owner-" + e.suf}
}

func (e *wave4bEnv) machineActor() domain.Actor {
	return domain.Actor{Kind: domain.ActorMachine, UserID: e.userID, MachineID: e.machineID, MachineName: e.machineName}
}

func (e *wave4bEnv) sessionActor(sessionID int64) domain.Actor {
	return domain.Actor{
		Kind: domain.ActorSession, UserID: e.userID, MachineID: e.machineID, MachineName: e.machineName,
		SessionID: sessionID, AgentID: e.agentID, AgentName: "dev", Repo: "agora",
	}
}

func (e *wave4bEnv) createProject(name, remote, path string) ProjectView {
	e.t.Helper()
	v, err := e.projects.CreateProject(context.Background(), e.operator(e.userID), CreateProjectInput{
		DisplayName: name, Remote: remote, Path: path, Machine: e.machineName,
	})
	if err != nil {
		e.t.Fatalf("CreateProject %s: %v", name, err)
	}
	return v
}

func (e *wave4bEnv) writeSheet(actor domain.Actor, repoID int64, title, purpose string, base int) (ProjectView, error) {
	b := base
	return e.projects.WriteSheet(context.Background(), actor, repoID, SheetWriteInput{
		BaseVersion: &b, Title: title, Mission: "Does things", Purpose: purpose,
		WhatToAsk: []string{"ask me"}, Responsibilities: "stuff",
	})
}

func TestWave4BEndOfSessionDecisionPostgres(t *testing.T) {
	e := newWave4bEnv(t)
	ctx := context.Background()
	check := func(sessionID int64, merged bool) RepositoryEndCheckResult {
		t.Helper()
		res, err := e.orch.RepositoryEndCheck(ctx, e.machineActor(), sessionID, RepositoryEndCheckInput{
			MergedOnMain: merged, MainBranch: "main", CommitsCount: 2, CommandAccess: true,
		})
		if err != nil {
			t.Fatalf("RepositoryEndCheck: %v", err)
		}
		return res
	}
	endPrompt := func(sessionID int64) *time.Time {
		var at *time.Time
		if err := e.pool.QueryRow(ctx, `SELECT end_prompt_at FROM sessions WHERE id = $1`, sessionID).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}

	proj := e.createProject("tools/agora", "", "/srv/agora")
	sess := e.insertSession(e.agentID, "e1"+e.suf[:3], "/srv/agora", "/srv/agora")

	if got := check(sess, false); got.Ask || got.Reason != "not_merged" || endPrompt(sess) != nil {
		t.Fatalf("not merged: %+v prompted=%v", got, endPrompt(sess))
	}

	// Untracked: the session is not linked yet and no remote resolves it, but its root matches the
	// declared presence path, so the repository is found without a repository_id.
	got := check(e.insertSession(e.agentID, "e2"+e.suf[:3], "/srv/agora/.worktrees/x", "/srv/agora"), true)
	if !got.Ask || got.RepositoryID != proj.Repository.ID {
		t.Fatalf("worktree session should resolve through its repo root: %+v", got)
	}

	other := e.insertSession(e.agentID, "e3"+e.suf[:3], "/tmp/scratch", "")
	if got := check(other, true); got.Ask || got.Reason != "no_repository" || endPrompt(other) != nil {
		t.Fatalf("untracked session must not ask nor burn its prompt: %+v", got)
	}

	// Full fields, then at-most-once.
	first := check(sess, true)
	if !first.Ask || first.DisplayName != "tools/agora" || first.CurrentVersion != 0 || first.Describe == "" || first.Verify == "" || first.Edit == "" || first.Question == "" {
		t.Fatalf("incomplete ask fields: %+v", first)
	}
	if endPrompt(sess) == nil {
		t.Fatal("end_prompt_at should be claimed on ask")
	}
	if again := check(sess, true); again.Ask || again.Reason != "already_asked" {
		t.Fatalf("second check must not ask: %+v", again)
	}

	// Ignored repository on the machine.
	ign := e.insertSession(e.agentID, "e4"+e.suf[:3], "/srv/agora", "/srv/agora")
	e.exec(`INSERT INTO ignored_repositories (machine_id, key, ignored_by) VALUES ($1, '/srv/agora', 'test')`, e.machineID)
	if got := check(ign, true); got.Ask || got.Reason != "no_repository" {
		t.Fatalf("ignored repository: %+v", got)
	}
	e.exec(`DELETE FROM ignored_repositories WHERE machine_id = $1`, e.machineID)

	// Session that already wrote the sheet.
	wrote := e.insertSession(e.agentID, "e5"+e.suf[:3], "/srv/agora", "/srv/agora")
	if _, err := e.writeSheet(e.sessionActor(wrote), proj.Repository.ID, "Agora", "Messaging for agents", 0); err != nil {
		t.Fatalf("WriteSheet: %v", err)
	}
	if got := check(wrote, true); got.Ask || got.Reason != "already_updated" {
		t.Fatalf("already updated: %+v", got)
	}

	// Archived repository.
	e.exec(`UPDATE repositories SET status = 'archived' WHERE id = $1`, proj.Repository.ID)
	arch := e.insertSession(e.agentID, "e6"+e.suf[:3], "/srv/agora", "/srv/agora")
	if got := check(arch, true); got.Ask || got.Reason != "archived" {
		t.Fatalf("archived: %+v", got)
	}
	e.exec(`UPDATE repositories SET status = 'active' WHERE id = $1`, proj.Repository.ID)

	// A liaison session never gets the question, even once withdrawn.
	orgID := e.scan(`INSERT INTO organizations (name) VALUES ($1) RETURNING id`, "org-"+e.suf)
	teamID := e.scan(`INSERT INTO teams (organization_id, name) VALUES ($1, 'core') RETURNING id`, orgID)
	liaison := e.insertSession(e.agentID, "e7"+e.suf[:3], "/srv/agora", "/srv/agora")
	e.exec(`INSERT INTO availabilities (agent_id, team_id, direction, granted_by, liaison_session_id, revoked_at, revoked_by)
		VALUES ($1, $2, 'listen', $3, $4, now(), $3)`, e.agentID, teamID, e.userID, liaison)
	if got := check(liaison, true); got.Ask || got.Reason != "liaison" {
		t.Fatalf("liaison: %+v", got)
	}
}

func TestWave4BPublishedServicesVisibilityPostgres(t *testing.T) {
	e := newWave4bEnv(t)
	ctx := context.Background()

	orgID := e.scan(`INSERT INTO organizations (name) VALUES ($1) RETURNING id`, "org-"+e.suf)
	teamID := e.scan(`INSERT INTO teams (organization_id, name) VALUES ($1, 'core') RETURNING id`, orgID)
	otherTeam := e.scan(`INSERT INTO teams (organization_id, name) VALUES ($1, 'elsewhere') RETURNING id`, orgID)
	mate := e.insertUser("mate")
	stranger := e.insertUser("stranger")
	for _, u := range []int64{e.userID, mate, stranger} {
		e.exec(`INSERT INTO memberships (organization_id, user_id, role) VALUES ($1, $2, 'member')`, orgID, u)
	}
	e.exec(`INSERT INTO team_members (team_id, user_id) VALUES ($1, $2), ($1, $3), ($4, $5)`, teamID, e.userID, mate, otherTeam, stranger)

	proj := e.createProject("tools/billing", "", "/srv/billing")
	owner := e.operator(e.userID)
	draft, err := e.projects.CreateServiceDraft(ctx, owner, CreateServiceInput{
		RepositoryID: proj.Repository.ID, PublicName: "Billing API", Description: "Invoices", AudienceKind: "team", AudienceTarget: "core",
	})
	if err != nil {
		t.Fatalf("CreateServiceDraft: %v", err)
	}
	// A draft is never visible to teammates.
	if items, err := e.projects.ListServices(ctx, e.operator(mate), nil, ""); err != nil || len(items) != 0 {
		t.Fatalf("draft leaked to teammate: %v %+v", err, items)
	}
	if _, err := e.projects.PublishService(ctx, owner, draft.ID, PublishServiceInput{Action: "publish"}); err != nil {
		t.Fatalf("PublishService: %v", err)
	}

	own, err := e.projects.ListServices(ctx, owner, nil, "")
	if err != nil || len(own) != 1 || own[0].External || own[0].RepositoryID != proj.Repository.ID {
		t.Fatalf("owner view: %v %+v", err, own)
	}
	mateView, err := e.projects.ListServices(ctx, e.operator(mate), nil, "")
	if err != nil || len(mateView) != 1 || !mateView[0].External || mateView[0].PublicName != "Billing API" ||
		mateView[0].RepositoryID != 0 || mateView[0].Exposure != nil || mateView[0].ExposureAudit != nil {
		t.Fatalf("teammate view must be the stripped catalog entry: %v %+v", err, mateView)
	}
	if items, err := e.projects.ListServices(ctx, e.operator(stranger), nil, ""); err != nil || len(items) != 0 {
		t.Fatalf("other team must not see it: %v %+v", err, items)
	}
	if _, err := e.projects.ListServices(ctx, owner, nil, "bogus"); err == nil {
		t.Fatal("invalid state filter must be refused")
	}

	// A liaison session sees only published services of its active team audience, in external form.
	mateMachine := e.insertMachine(mate, "mate-box-"+e.suf)
	mateAgent := e.insertAgent(mateMachine, "x", "liaison")
	liaisonSess := e.insertSession(mateAgent, "l1"+e.suf[:3], "", "")
	e.exec(`INSERT INTO availabilities (agent_id, team_id, direction, granted_by, liaison_session_id) VALUES ($1, $2, 'listen', $3, $4)`,
		mateAgent, teamID, mate, liaisonSess)
	liaisonActor := domain.Actor{Kind: domain.ActorSession, UserID: mate, MachineID: mateMachine, SessionID: liaisonSess, AgentID: mateAgent}
	lv, err := e.projects.ListServices(ctx, liaisonActor, nil, "")
	if err != nil || len(lv) != 1 || !lv[0].External || lv[0].RepositoryID != 0 {
		t.Fatalf("liaison view: %v %+v", err, lv)
	}
	if lv, err := e.projects.ListServices(ctx, liaisonActor, nil, "draft"); err != nil || len(lv) != 0 {
		t.Fatalf("liaison must never see drafts: %v %+v", err, lv)
	}
}

func TestWave4BPreflightRestoreAndAliasesPostgres(t *testing.T) {
	e := newWave4bEnv(t)
	ctx := context.Background()
	owner := e.operator(e.userID)

	e.exec(`INSERT INTO forge_aliases (owner_user_id, alias_host, canonical_host, created_by) VALUES ($1, 'git.alias.example', 'forge.example', 'test')`, e.userID)
	proj := e.createProject("acme/app", "https://git.alias.example/acme/app.git", "/srv/app")
	if key := proj.Repository.CanonicalKey; key != "forge.example/acme/app" {
		t.Fatalf("CreateProject must resolve forge aliases, got key %q", key)
	}

	// Preflight knows alias hosts and key aliases of other repositories.
	if _, err := e.writeSheet(owner, proj.Repository.ID, "App", "Hosted on git.alias.example today", 0); err == nil {
		t.Fatal("alias forge host must be refused by the preflight")
	}
	billing := e.createProject("acme/billing", "https://forge.example/acme/billing", "/srv/billing")
	repo := postgres.NewProjectsRepo(e.pool)
	if err := repo.UpdateRepositoryKeys(ctx, e.userID, billing.Repository.ID, billing.Repository.CanonicalKey, []string{"old.example/acme/billing-legacy"}, e.clk.now); err != nil {
		t.Fatalf("UpdateRepositoryKeys: %v", err)
	}
	if _, err := e.writeSheet(owner, proj.Repository.ID, "App", "Moved from old.example/acme/billing-legacy", 0); err == nil {
		t.Fatal("key alias of another repository must be refused by the preflight")
	}

	// v1 is clean; later the sibling repository gets a name that v1 mentions.
	if _, err := e.writeSheet(owner, proj.Repository.ID, "App", "Talks about the orbit module", 0); err != nil {
		t.Fatalf("WriteSheet v1: %v", err)
	}
	if _, err := e.writeSheet(owner, proj.Repository.ID, "App v2", "Something else entirely", 1); err != nil {
		t.Fatalf("WriteSheet v2: %v", err)
	}
	e.createProject("orbit", "", "/srv/orbit")

	// Open alert and drift must be closed by the restore.
	e.exec(`INSERT INTO repository_alerts (owner_user_id, repository_id, kind, base_version, new_version, created_at)
		VALUES ($1, $2, 'conflicting_edits', 1, 2, now())`, e.userID, proj.Repository.ID)
	e.exec(`INSERT INTO repository_drifts (owner_user_id, repository_id, machine_id, fingerprint, kind, subject, summary, detected_at)
		VALUES ($1, $2, $3, 'fp', 'port', 'tcp:80', 'port open', now())`, e.userID, proj.Repository.ID, e.machineID)

	restored, err := e.projects.RestoreVersion(ctx, owner, proj.Repository.ID, 1, "")
	if err != nil {
		t.Fatalf("RestoreVersion: %v", err)
	}
	if restored.Repository.CurrentVersion != 3 || restored.Repository.Mark != "to_review" {
		t.Fatalf("restore must re-run preflight and mark the sheet for review: v=%d mark=%q", restored.Repository.CurrentVersion, restored.Repository.Mark)
	}
	if restored.Sheet == nil || restored.Sheet.PreflightOK || len(restored.Sheet.PreflightIssues) == 0 {
		t.Fatalf("restored version must carry the preflight issues: %+v", restored.Sheet)
	}
	var openAlerts, openDrifts int
	if err := e.pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM repository_alerts WHERE repository_id = $1 AND resolved_at IS NULL),
		(SELECT count(*) FROM repository_drifts WHERE repository_id = $1 AND resolved_at IS NULL)`, proj.Repository.ID).Scan(&openAlerts, &openDrifts); err != nil {
		t.Fatal(err)
	}
	if openAlerts != 0 || openDrifts != 0 {
		t.Fatalf("restore must close alerts and drifts: alerts=%d drifts=%d", openAlerts, openDrifts)
	}
}

func TestWave4BDriftsNeverReopenPostgres(t *testing.T) {
	e := newWave4bEnv(t)
	ctx := context.Background()
	proj := e.createProject("tools/agora", "https://forge.example/tools/agora", "/srv/agora")
	target := e.createProject("tools/agora-v2", "", "/srv/agora-v2")
	drift := func(f func(*domain.DriftInput)) domain.DriftInput {
		d := domain.DriftInput{Kind: "port", Subject: "tcp:8081", Summary: "port detected"}
		f(&d)
		return d
	}
	id := proj.Repository.ID
	res, err := e.projects.PushDrifts(ctx, e.machineActor(), PushDriftsInput{Machine: e.machineName, Drifts: []domain.DriftInput{
		drift(func(d *domain.DriftInput) { d.RepositoryID = &id }),
		drift(func(d *domain.DriftInput) { d.DisplayName = "unknown/project"; d.Subject = "tcp:1" }),
		drift(func(d *domain.DriftInput) { d.Path = "/srv/agora/sub/dir"; d.Subject = "tcp:2" }),
		drift(func(d *domain.DriftInput) {
			d.CanonicalKey = "https://forge.example/tools/agora.git"
			d.Subject = "tcp:3"
		}),
	}})
	if err != nil {
		t.Fatalf("PushDrifts must not abort on an unknown repository: %v", err)
	}
	if res.Created != 3 || res.Ignored != 1 || res.Deduplicated != 0 || len(res.Items) != 4 || res.Items[1].Status != "ignored" {
		t.Fatalf("unexpected batch result: %+v", res)
	}

	if _, err := e.projects.VerifySheet(ctx, e.operator(e.userID), id); err == nil {
		// A sheet is required to verify; write one first so that drifts get resolved.
		t.Fatal("verify without a sheet must be refused")
	}
	if _, err := e.writeSheet(e.operator(e.userID), id, "Agora", "Messaging", 0); err != nil {
		t.Fatalf("WriteSheet: %v", err)
	}
	var open int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM repository_drifts WHERE repository_id = $1 AND resolved_at IS NULL`, id).Scan(&open); err != nil || open != 0 {
		t.Fatalf("writing the sheet resolves open drifts: open=%d err=%v", open, err)
	}

	// The same novelty is deduplicated for good: a resolved drift is not reopened.
	res, err = e.projects.PushDrifts(ctx, e.machineActor(), PushDriftsInput{Machine: e.machineName, Drifts: []domain.DriftInput{
		drift(func(d *domain.DriftInput) { d.RepositoryID = &id }),
	}})
	if err != nil || res.Created != 0 || res.Deduplicated != 1 {
		t.Fatalf("repush: %v %+v", err, res)
	}
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM repository_drifts WHERE repository_id = $1 AND resolved_at IS NULL`, id).Scan(&open); err != nil || open != 0 {
		t.Fatalf("resolved drift reopened: open=%d err=%v", open, err)
	}

	// A merged repository resolves to its active target.
	if _, err := e.projects.DeclareSame(ctx, e.operator(e.userID), id, target.Repository.ID); err != nil {
		t.Fatalf("DeclareSame: %v", err)
	}
	var absorbed int64
	if err := e.pool.QueryRow(ctx, `SELECT id FROM repositories WHERE owner_user_id = $1 AND merged_into_id IS NOT NULL`, e.userID).Scan(&absorbed); err != nil {
		t.Fatal(err)
	}
	res, err = e.projects.PushDrifts(ctx, e.machineActor(), PushDriftsInput{Machine: e.machineName, Drifts: []domain.DriftInput{
		drift(func(d *domain.DriftInput) { d.RepositoryID = &absorbed; d.Subject = "tcp:99" }),
	}})
	if err != nil || res.Created != 1 {
		t.Fatalf("push to absorbed repo: %v %+v", err, res)
	}
	var kept int64
	if err := e.pool.QueryRow(ctx, `SELECT repository_id FROM repository_drifts WHERE subject = 'tcp:99'`).Scan(&kept); err != nil || kept == absorbed {
		t.Fatalf("drift must land on the active repository, got %d (absorbed %d) err=%v", kept, absorbed, err)
	}
}

func TestWave4BDisputeEscalationPostgres(t *testing.T) {
	e := newWave4bEnv(t)
	ctx := context.Background()
	owner := e.operator(e.userID)
	proj := e.createProject("tools/agora", "", "/srv/agora")
	id := proj.Repository.ID
	if _, err := e.writeSheet(owner, id, "Agora", "Messaging", 0); err != nil {
		t.Fatal(err)
	}
	sess := e.insertSession(e.agentID, "d1"+e.suf[:3], "/srv/agora", "/srv/agora")
	agent := e.sessionActor(sess)
	if _, err := e.projects.DisputeSheet(ctx, agent, id, "This is inaccurate"); err != nil {
		t.Fatalf("DisputeSheet: %v", err)
	}

	alerts, err := e.projects.ForYouAlerts(ctx, e.userID)
	if err != nil || len(alerts) != 0 {
		t.Fatalf("fresh dispute must not escalate: %v %+v", err, alerts)
	}
	e.clk.now = e.clk.now.Add(7*24*time.Hour + time.Minute)
	alerts, err = e.projects.ForYouAlerts(ctx, e.userID)
	if err != nil || len(alerts) != 1 {
		t.Fatalf("7-day dispute must escalate once: %v %+v", err, alerts)
	}
	a := alerts[0]
	if a.Alert.Kind != "dispute_unanswered" || a.Alert.DisputeAt == nil || a.DisplayName != "tools/agora" || a.Alert.Reason != "This is inaccurate" {
		t.Fatalf("escalated alert mismatch: %+v", a)
	}
	if a.Alert.BaseVersion == nil || *a.Alert.BaseVersion != 1 || a.BaseAuthor == nil || *a.BaseAuthor == "" || a.NewAuthor != nil {
		t.Fatalf("alert must carry the base version and its author: %+v", a)
	}
	if again, err := e.projects.ForYouAlerts(ctx, e.userID); err != nil || len(again) != 1 {
		t.Fatalf("escalation must be idempotent per dispute: %v %+v", err, again)
	}

	// restore is meaningless on a dispute alert; keep clears the disputed mark.
	if _, err := e.projects.ResolveAlert(ctx, owner, a.Alert.ID, "restore", ""); err == nil {
		t.Fatal("restore must be refused on dispute_unanswered")
	}
	if _, err := e.projects.ResolveAlert(ctx, owner, a.Alert.ID, "keep", ""); err != nil {
		t.Fatalf("keep: %v", err)
	}
	var mark *string
	if err := e.pool.QueryRow(ctx, `SELECT mark FROM repositories WHERE id = $1`, id).Scan(&mark); err != nil || mark != nil {
		t.Fatalf("keep must clear the disputed mark: mark=%v err=%v", mark, err)
	}

	// An agent edit supersedes the open dispute alert; an alert without base version cannot be restored.
	if _, err := e.projects.DisputeSheet(ctx, agent, id, "Still wrong"); err != nil {
		t.Fatal(err)
	}
	e.clk.now = e.clk.now.Add(8 * 24 * time.Hour)
	if alerts, err = e.projects.ForYouAlerts(ctx, e.userID); err != nil || len(alerts) != 1 {
		t.Fatalf("second dispute should escalate again: %v %+v", err, alerts)
	}
	if _, err := e.writeSheet(agent, id, "Agora", "Messaging, corrected", 1); err != nil {
		t.Fatalf("agent WriteSheet: %v", err)
	}
	var resolution string
	if err := e.pool.QueryRow(ctx, `SELECT resolution FROM repository_alerts WHERE id = $1`, alerts[0].Alert.ID).Scan(&resolution); err != nil || resolution != "superseded" {
		t.Fatalf("write_sheet must supersede the open alert: %q %v", resolution, err)
	}
	if _, err := e.projects.ResolveAlert(ctx, owner, alerts[0].Alert.ID, "keep", ""); err == nil {
		t.Fatal("an already resolved alert cannot be resolved again")
	}
}

func TestWave4BWorktreeOnlineAndMergePostgres(t *testing.T) {
	e := newWave4bEnv(t)
	ctx := context.Background()
	owner := e.operator(e.userID)
	proj := e.createProject("tools/agora", "", "/srv/agora")
	id := proj.Repository.ID

	// A worktree session (ephemeral cwd, no repo slug match) is accepted through its git root...
	wt := e.insertSession(e.agentID, "w1"+e.suf[:3], "/tmp/wt-9f3a", "/srv/agora")
	if _, err := e.writeSheet(e.sessionActor(wt), id, "Agora", "Messaging", 0); err != nil {
		t.Fatalf("worktree session must match through repo_root: %v", err)
	}
	// ... or through its linked repository id.
	linkedAgent := e.insertAgent(e.machineID, "unrelated", "linked")
	linked := e.insertSession(linkedAgent, "w2"+e.suf[:3], "/tmp/else", "")
	e.exec(`UPDATE sessions SET repository_id = $1 WHERE id = $2`, id, linked)
	la := e.sessionActor(linked)
	la.AgentID, la.Repo = linkedAgent, "unrelated"
	if _, err := e.writeSheet(la, id, "Agora", "Messaging v2", 1); err != nil {
		t.Fatalf("linked session must match: %v", err)
	}
	// A session elsewhere stays refused.
	stray := e.insertSession(e.agentID, "w3"+e.suf[:3], "/tmp/elsewhere", "/home/x/other")
	sa := e.sessionActor(stray)
	sa.Repo = "other"
	if _, err := e.writeSheet(sa, id, "Agora", "Hijack", 2); err == nil {
		t.Fatal("a session outside the project must not write its sheet")
	}

	// Presence online flags follow real liveness instead of a constant.
	view, err := e.projects.GetProject(ctx, owner, id)
	if err != nil || len(view.Presences) == 0 {
		t.Fatalf("GetProject: %v %+v", err, view.Presences)
	}
	if !view.Presences[0].MachineOnline {
		t.Fatal("machine with a fresh open session must be online")
	}
	e.clk.now = e.clk.now.Add(time.Hour)
	if view, err = e.projects.GetProject(ctx, owner, id); err != nil || view.Presences[0].MachineOnline {
		t.Fatalf("machine silent for an hour must be offline: %v online=%v", err, view.Presences[0].MachineOnline)
	}

	// Activity uses the 30-day window: a session seen 20 days ago still counts as recent.
	e.exec(`UPDATE sessions SET last_seen_at = $1, ended_at = $1, end_reason = 'detached', cwd = '/srv/agora'`, e.clk.now.Add(-20*24*time.Hour))
	view, err = e.projects.GetProject(ctx, owner, id)
	if err != nil || view.Activity.RecentSessions == 0 || view.Activity.LiveSessions != 0 {
		t.Fatalf("30-day activity window: %v %+v", err, view.Activity)
	}
	list, err := e.projects.ListProjects(ctx, owner, "", "")
	if err != nil || list.Count == 0 || list.Items[0].Activity.RecentSessions == 0 {
		t.Fatalf("list activity: %v %+v", err, list)
	}

	// declare_same closes the absorbed repository's alerts and drifts.
	other := e.createProject("tools/agora-copy", "", "/srv/agora-copy")
	e.exec(`INSERT INTO repository_alerts (owner_user_id, repository_id, kind, created_at) VALUES ($1, $2, 'conflicting_edits', now())`, e.userID, other.Repository.ID)
	e.exec(`INSERT INTO repository_drifts (owner_user_id, repository_id, machine_id, fingerprint, kind, subject, summary, detected_at)
		VALUES ($1, $2, $3, 'fp2', 'port', 'tcp:1', 'x', now())`, e.userID, other.Repository.ID, e.machineID)
	merge, err := e.projects.DeclareSame(ctx, owner, id, other.Repository.ID)
	if err != nil {
		t.Fatalf("DeclareSame: %v", err)
	}
	var openAlerts, openDrifts int
	if err := e.pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM repository_alerts WHERE repository_id = $1 AND resolved_at IS NULL),
		(SELECT count(*) FROM repository_drifts WHERE repository_id = $1 AND resolved_at IS NULL)`, merge.Source.Repository.ID).Scan(&openAlerts, &openDrifts); err != nil {
		t.Fatal(err)
	}
	if openAlerts != 0 || openDrifts != 0 {
		t.Fatalf("absorbed repository must have no open alerts/drifts: %d/%d", openAlerts, openDrifts)
	}
}

func TestWave4BThreadParticipantResolutionPostgres(t *testing.T) {
	e := newWave4bEnv(t)
	ctx := context.Background()
	e.exec(`INSERT INTO forge_aliases (owner_user_id, alias_host, canonical_host, created_by) VALUES ($1, 'git.alias.example', 'forge.example', 'test')`, e.userID)
	proj := e.createProject("acme/app", "https://forge.example/acme/app", "/srv/app")
	other := e.createProject("acme/other", "", "/srv/other")
	repos, err := e.projects.repo.ListRepositories(ctx, e.userID, false)
	if err != nil {
		t.Fatal(err)
	}
	pres, err := e.projects.repo.ListPresencesForOwner(ctx, e.userID)
	if err != nil {
		t.Fatal(err)
	}
	forge, err := e.projects.forgeAliasMap(ctx, e.userID)
	if err != nil {
		t.Fatal(err)
	}
	resolve := func(p ports.ThreadParticipantRepoInfo) *domain.Repository {
		t.Helper()
		r, err := e.projects.resolveRepoForParticipant(ctx, p, e.userID, forge, repos, pres)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	cases := []struct {
		name string
		p    ports.ThreadParticipantRepoInfo
		want int64
	}{
		{"remote through forge alias", ports.ThreadParticipantRepoInfo{SessionRepoRemote: "git@git.alias.example:acme/app.git"}, proj.Repository.ID},
		{"git root of a worktree", ports.ThreadParticipantRepoInfo{MachineID: e.machineID, SessionRepoRoot: "/srv/other", SessionCWD: "/tmp/wt-1"}, other.Repository.ID},
		{"linked repository", ports.ThreadParticipantRepoInfo{SessionRepoID: &proj.Repository.ID}, proj.Repository.ID},
		{"unknown", ports.ThreadParticipantRepoInfo{Repo: "nothing", SessionCWD: "/tmp/zzz"}, 0},
	}
	for _, tc := range cases {
		got := resolve(tc.p)
		switch {
		case tc.want == 0 && got != nil:
			t.Errorf("%s: expected no match, got %d", tc.name, got.ID)
		case tc.want != 0 && (got == nil || got.ID != tc.want):
			t.Errorf("%s: want %d, got %v", tc.name, tc.want, got)
		}
	}
}

func TestWave4BMergedNamePreflightAndRemoteDisplayNamePostgres(t *testing.T) {
	e := newWave4bEnv(t)
	ctx := context.Background()
	owner := e.operator(e.userID)

	// Original project with an older remote and an absorbed renamed clone.
	orig := e.createProject("legacy-app", "https://forge.example/org/legacy-app.git", "/srv/legacy-app")
	renamed := e.createProject("ProductName", "https://forge.example/org/productname.git", "/srv/productname")

	// Give orig a sheet first so ChooseMergeTarget keeps orig and absorbs renamed.
	if _, err := e.writeSheet(owner, orig.Repository.ID, "Legacy App", "Initial mission", 0); err != nil {
		t.Fatalf("WriteSheet initial: %v", err)
	}
	mergeRes, err := e.projects.DeclareSame(ctx, owner, orig.Repository.ID, renamed.Repository.ID)
	if err != nil {
		t.Fatalf("DeclareSame: %v", err)
	}
	if mergeRes.Target.Repository.ID != orig.Repository.ID {
		t.Fatalf("expected orig (%d) to survive merge, got %d", orig.Repository.ID, mergeRes.Target.Repository.ID)
	}

	// 1. Writing a sheet whose title names the absorbed project AND changing the primary remote
	// to the absorbed project's remote must pass preflight and update display_name.
	v := 1
	updated, err := e.projects.WriteSheet(ctx, owner, orig.Repository.ID, SheetWriteInput{
		BaseVersion: &v,
		Title:       "ProductName",
		Mission:     "Unified product sheet after rename",
		Remote:      "https://forge.example/org/productname.git",
	})
	if err != nil {
		t.Fatalf("WriteSheet after merge with absorbed title & remote: %v", err)
	}
	if updated.Repository.CanonicalKey != "forge.example/org/productname" {
		t.Fatalf("expected canonical_key to follow remote, got %q", updated.Repository.CanonicalKey)
	}
	if updated.Repository.DisplayName != "productname" {
		t.Fatalf("expected display_name to follow new remote, got %q", updated.Repository.DisplayName)
	}
	if updated.Sheet == nil || updated.Sheet.Title != "ProductName" {
		t.Fatalf("expected sheet title ProductName, got %+v", updated.Sheet)
	}

	// 2. UpdateKeys also updates display_name when it was derived from the previous remote.
	keyUpdated, err := e.projects.UpdateKeys(ctx, owner, orig.Repository.ID, "github.com/acme/product-v2", []string{"forge.example/org/legacy-app"})
	if err != nil {
		t.Fatalf("UpdateKeys: %v", err)
	}
	if keyUpdated.Repository.DisplayName != "product-v2" {
		t.Fatalf("expected UpdateKeys to update derived display_name to product-v2, got %q", keyUpdated.Repository.DisplayName)
	}

	// 3. A custom display_name chosen by the owner is preserved when the primary remote changes.
	custom := e.createProject("My Custom Portal", "https://forge.example/org/portal-old.git", "/srv/portal")
	v0 := 0
	customUpdated, err := e.projects.WriteSheet(ctx, owner, custom.Repository.ID, SheetWriteInput{
		BaseVersion: &v0,
		Title:       "Customer Portal",
		Mission:     "Portal mission",
		Remote:      "https://github.com/acme/portal-new.git",
	})
	if err != nil {
		t.Fatalf("WriteSheet custom display_name: %v", err)
	}
	if customUpdated.Repository.CanonicalKey != "github.com/acme/portal-new" {
		t.Fatalf("expected canonical_key github.com/acme/portal-new, got %q", customUpdated.Repository.CanonicalKey)
	}
	if customUpdated.Repository.DisplayName != "My Custom Portal" {
		t.Fatalf("expected custom display_name to be preserved, got %q", customUpdated.Repository.DisplayName)
	}
}

func TestWave4BRenameProjectPostgres(t *testing.T) {
	e := newWave4bEnv(t)
	ctx := context.Background()
	alpha := e.createProject("tools/alpha", "https://forge.example/org/alpha.git", "/srv/alpha")
	beta := e.createProject("tools/beta", "https://forge.example/org/beta.git", "/srv/beta")
	inAlpha := e.sessionActor(e.insertSession(e.agentID, "r1"+e.suf[:3], "/srv/alpha", "/srv/alpha"))
	rename := func(actor domain.Actor, p ProjectView, name string, base int) (ProjectView, error) {
		return e.projects.WriteSheet(ctx, actor, p.Repository.ID, SheetWriteInput{
			BaseVersion: &base, Title: "Alpha", Mission: "Does things", DisplayName: name,
		})
	}
	refused := func(err error, code string) {
		t.Helper()
		var ref *domain.Refusal
		if !errors.As(err, &ref) || string(ref.Code) != code {
			t.Fatalf("expected %s, got %v", code, err)
		}
	}
	base := 0
	if _, err := e.projects.WriteSheet(ctx, e.operator(e.userID), beta.Repository.ID, SheetWriteInput{
		BaseVersion: &base, Title: "Beta", Mission: "Does other things",
		References: []domain.ReferenceEntry{
			{Topic: "first", TargetDisplayName: "Tools/Alpha", Note: "kept"},
			{Topic: "second", TargetDisplayName: "tools/other"},
		},
	}); err != nil {
		t.Fatalf("WriteSheet beta: %v", err)
	}

	_, err := rename(inAlpha, alpha, "Tools/Beta", 0)
	refused(err, "display_name_taken")
	_, err = rename(inAlpha, beta, "tools/gamma", 1)
	refused(err, "not_repository_session")
	if v, err := e.projects.GetProjectByName(ctx, e.operator(e.userID), "tools/alpha"); err != nil || v.Repository.CurrentVersion != 0 {
		t.Fatalf("a refused rename must write nothing: %+v, %v", v.Repository, err)
	}

	renamed, err := rename(inAlpha, alpha, "tools/gamma", 0)
	if err != nil {
		t.Fatalf("rename: %v", err)
	}
	if renamed.Repository.ID != alpha.Repository.ID || renamed.Repository.DisplayName != "tools/gamma" {
		t.Fatalf("expected the same project under its new name, got %+v", renamed.Repository)
	}
	b, err := e.projects.GetProjectByName(ctx, e.operator(e.userID), "tools/beta")
	if err != nil {
		t.Fatal(err)
	}
	refs := b.Sheet.References
	if len(refs) != 2 || refs[0].Topic != "first" || refs[0].TargetDisplayName != "tools/gamma" ||
		refs[0].Note != "kept" || refs[1].TargetDisplayName != "tools/other" || b.Repository.CurrentVersion != 1 {
		t.Fatalf("the references to a renamed project must follow, got %+v", refs)
	}

	// The session is still in its project, and the name left is free again.
	if _, err := rename(inAlpha, alpha, "Tools/Gamma", 1); err != nil {
		t.Fatalf("a change of case must be accepted: %v", err)
	}
	e.createProject("tools/alpha", "https://forge.example/org/new-alpha.git", "/srv/new-alpha")
}

func TestWave4BUnmergeAfterReleasedKeyAndNamePostgres(t *testing.T) {
	e := newWave4bEnv(t)
	ctx := context.Background()
	owner := e.operator(e.userID)

	orig := e.createProject("legacy-app", "https://forge.example/org/legacy-app.git", "/srv/legacy-app")
	renamed := e.createProject("ProductName", "https://forge.example/org/productname.git", "/srv/productname")
	if _, err := e.writeSheet(owner, orig.Repository.ID, "Legacy App", "Initial mission", 0); err != nil {
		t.Fatalf("WriteSheet initial: %v", err)
	}
	if _, err := e.projects.DeclareSame(ctx, owner, orig.Repository.ID, renamed.Repository.ID); err != nil {
		t.Fatalf("DeclareSame: %v", err)
	}

	// Target takes over the absorbed repository's remote and display name.
	v := 1
	if _, err := e.projects.WriteSheet(ctx, owner, orig.Repository.ID, SheetWriteInput{
		BaseVersion: &v,
		Title:       "ProductName",
		Mission:     "Unified product sheet",
		Remote:      "https://forge.example/org/productname.git",
	}); err != nil {
		t.Fatalf("WriteSheet promote remote: %v", err)
	}

	// 1. Unmerge while target still occupies the absorbed project's key/name must refuse with 409
	// and leave the absorbed repository untouched (still merged).
	_, err := e.projects.UnmergeProject(ctx, owner, renamed.Repository.ID)
	if err == nil {
		t.Fatal("expected 409 Conflict when unmerging while target still holds key/name")
	}
	var ref *domain.Refusal
	if !errors.As(err, &ref) || ref.Status != 409 || ref.Why == "" || ref.WhatToDo == "" {
		t.Fatalf("expected 409 refusal with why/what_to_do, got: %v", err)
	}
	stillMerged, err := e.projects.repo.GetRepository(ctx, renamed.Repository.ID)
	if err != nil {
		t.Fatalf("GetRepository after refused unmerge: %v", err)
	}
	if stillMerged.MergedIntoID == nil || *stillMerged.MergedIntoID != orig.Repository.ID {
		t.Fatalf("refused unmerge must leave source merged into target, got MergedIntoID=%v", stillMerged.MergedIntoID)
	}

	// 2. Once target moves to another remote (freeing both canonical_key and display_name),
	// unmerge restores the absorbed project's original canonical_key and display_name and
	// removes its canonical key from target's aliases.
	if _, err := e.projects.UpdateKeys(ctx, owner, orig.Repository.ID, "github.com/acme/product-v2", []string{
		"forge.example/org/legacy-app",
		"forge.example/org/productname",
	}); err != nil {
		t.Fatalf("UpdateKeys move target away: %v", err)
	}

	res, err := e.projects.UnmergeProject(ctx, owner, renamed.Repository.ID)
	if err != nil {
		t.Fatalf("UnmergeProject after target freed key/name: %v", err)
	}
	if res.Source.Repository.MergedIntoID != nil {
		t.Fatalf("expected unmerged source MergedIntoID=nil, got %v", res.Source.Repository.MergedIntoID)
	}
	if res.Source.Repository.CanonicalKey != "forge.example/org/productname" {
		t.Fatalf("expected original canonical_key restored, got %q", res.Source.Repository.CanonicalKey)
	}
	if res.Source.Repository.DisplayName != "ProductName" {
		t.Fatalf("expected original display_name restored, got %q", res.Source.Repository.DisplayName)
	}
	for _, a := range res.Target.KeyAliases {
		if a == "forge.example/org/productname" {
			t.Fatalf("restored source canonical key must be removed from target aliases: %v", res.Target.KeyAliases)
		}
	}
}
