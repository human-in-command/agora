package postgres_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"agora/server/internal/adapters/postgres"
	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

func TestSessionArrivalRepositoryAutoDiscoveryPostgres(t *testing.T) {
	pool, _ := startTestPostgres(t)
	ctx := context.Background()

	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	clk := ports.NewFakeClock(now)

	txMgr := postgres.NewTxManager(pool)
	authRepo := postgres.NewAuthRepo(pool)
	machineRepo := postgres.NewMachineRepo(pool)
	sessionRepo := postgres.NewSessionRepo(pool)
	gatewayRepo := postgres.NewGatewayRepo(pool)
	projRepo := postgres.NewProjectsRepo(pool)
	eph := postgres.NewEphemeralStore(pool, clk)

	authSvc := app.NewAuthService(txMgr, authRepo, machineRepo, sessionRepo, gatewayRepo, clk)
	sessionSvc := app.NewSessionService(txMgr, sessionRepo, eph, clk, "test")

	setupRes, err := authSvc.Setup(ctx, app.SetupInput{
		Login:            "owner_auto",
		Email:            "owner_auto@example.test",
		DisplayName:      "Owner Auto",
		OrganizationName: "OrgAuto",
		PersonalCode:     "12345678",
	})
	if err != nil {
		t.Fatalf("setup owner: %v", err)
	}
	ownerID := setupRes.User.ID

	mach, err := machineRepo.CreateMachine(ctx, domain.Machine{
		OwnerUserID: ownerID,
		Name:        "workstation-a",
		Kind:        "machine",
		CreatedAt:   now,
	})
	if err != nil {
		t.Fatalf("create machine: %v", err)
	}
	actor := domain.Actor{
		Kind:        domain.ActorMachine,
		UserID:      ownerID,
		MachineID:   mach.ID,
		MachineName: mach.Name,
	}

	// 1. Auto-creation on unknown repo_remote + worktree presence path + plain folder skip.
	t.Run("auto_create_unknown_remote_and_worktree_presence", func(t *testing.T) {
		res, err := sessionSvc.DeclareSession(ctx, actor, app.DeclareSessionInput{
			AgentType:  "codex",
			Adapter:    "codex",
			Repo:       "alpha-app",
			SessionKey: "sess-auto-1",
			Remote:     "git@git.example.test:acme/alpha-app.git",
			RepoRoot:   "/srv/projects/alpha-app",
			CWD:        "/srv/projects/alpha-app/.worktrees/feature-1",
		})
		if err != nil {
			t.Fatalf("declare session: %v", err)
		}
		if res.RepositoryID == nil || *res.RepositoryID <= 0 {
			t.Fatalf("expected auto-created repository_id, got %v", res.RepositoryID)
		}

		repo, err := projRepo.GetRepository(ctx, *res.RepositoryID)
		if err != nil {
			t.Fatalf("get auto-created repository: %v", err)
		}
		if repo.CanonicalKey != "git.example.test/acme/alpha-app" {
			t.Fatalf("unexpected canonical_key: got %q", repo.CanonicalKey)
		}
		if repo.DisplayName != "alpha-app" {
			t.Fatalf("unexpected display_name: got %q", repo.DisplayName)
		}
		if repo.Status != "active" {
			t.Fatalf("unexpected status: got %q", repo.Status)
		}

		var linkedRepoID *int64
		if err := pool.QueryRow(ctx, `SELECT repository_id FROM sessions WHERE id = $1`, res.Session.ID).Scan(&linkedRepoID); err != nil {
			t.Fatalf("query sessions.repository_id: %v", err)
		}
		if linkedRepoID == nil || *linkedRepoID != repo.ID {
			t.Fatalf("expected sessions.repository_id=%d, got %v", repo.ID, linkedRepoID)
		}

		presences, err := projRepo.ListPresencesForRepo(ctx, repo.ID)
		if err != nil {
			t.Fatalf("list presences: %v", err)
		}
		if len(presences) != 1 {
			t.Fatalf("expected 1 presence, got %d", len(presences))
		}
		if presences[0].MachineID != mach.ID || presences[0].Path != "/srv/projects/alpha-app" {
			t.Fatalf("expected presence on machine %d with root path /srv/projects/alpha-app, got %+v", mach.ID, presences[0])
		}
		if presences[0].UpdatedBy == "" {
			t.Fatalf("expected non-empty updated_by on presence")
		}

		// Plain folder without remote must not auto-create any repository.
		plainRes, err := sessionSvc.DeclareSession(ctx, actor, app.DeclareSessionInput{
			AgentType:  "codex",
			Adapter:    "codex",
			Repo:       "scratch-dir",
			SessionKey: "sess-plain-1",
			CWD:        "/tmp/scratch-dir",
		})
		if err != nil {
			t.Fatalf("declare plain folder session: %v", err)
		}
		if plainRes.RepositoryID != nil {
			t.Fatalf("expected nil repository_id for plain folder, got %d", *plainRes.RepositoryID)
		}
	})

	// 2. Concurrency safety on simultaneous arrival for the same unknown remote.
	t.Run("concurrent_auto_create_same_remote", func(t *testing.T) {
		agentTypes := []string{"gemini", "codex", "claude", "agent"}
		var (
			wg      sync.WaitGroup
			mu      sync.Mutex
			repoIDs []int64
			errs    []error
		)
		for i, aType := range agentTypes {
			wg.Add(1)
			go func(idx int, agentType string) {
				defer wg.Done()
				res, err := sessionSvc.DeclareSession(ctx, actor, app.DeclareSessionInput{
					AgentType:  agentType,
					Adapter:    agentType,
					Repo:       "concurrent-svc",
					SessionKey: "sess-conc-" + string(rune('a'+idx)),
					Remote:     "https://git.example.test/acme/concurrent-svc.git",
					RepoRoot:   "/srv/projects/concurrent-svc",
					CWD:        "/srv/projects/concurrent-svc",
				})
				mu.Lock()
				defer mu.Unlock()
				if err != nil {
					errs = append(errs, err)
					return
				}
				if res.RepositoryID != nil {
					repoIDs = append(repoIDs, *res.RepositoryID)
				}
			}(i, aType)
		}
		wg.Wait()
		if len(errs) > 0 {
			t.Fatalf("concurrent declarations returned errors: %v", errs)
		}
		if len(repoIDs) != len(agentTypes) {
			t.Fatalf("expected %d repository IDs, got %d", len(agentTypes), len(repoIDs))
		}
		for i := 1; i < len(repoIDs); i++ {
			if repoIDs[i] != repoIDs[0] {
				t.Fatalf("expected all concurrent sessions to share repo ID %d, got %d", repoIDs[0], repoIDs[i])
			}
		}
	})

	// 3. Owner forge_aliases normalization (both dotted host and single-label SSH host).
	t.Run("forge_aliases_normalization", func(t *testing.T) {
		if _, err := pool.Exec(ctx, `
			INSERT INTO forge_aliases (owner_user_id, alias_host, canonical_host, created_at, created_by)
			VALUES ($1, 'forge.lan', 'forge.example.org', $2, 'owner_auto'),
			       ($1, 'gitea-lan', 'forge.example.org', $2, 'owner_auto')
		`, ownerID, now); err != nil {
			t.Fatalf("insert forge aliases: %v", err)
		}

		res1, err := sessionSvc.DeclareSession(ctx, actor, app.DeclareSessionInput{
			AgentType:  "claude",
			Adapter:    "claude-code",
			Repo:       "billing",
			SessionKey: "sess-alias-1",
			Remote:     "https://forge.lan/core/billing.git",
			RepoRoot:   "/srv/projects/billing",
			CWD:        "/srv/projects/billing",
		})
		if err != nil {
			t.Fatalf("declare session with dotted forge alias: %v", err)
		}
		if res1.RepositoryID == nil {
			t.Fatalf("expected repository_id for aliased remote")
		}
		repo1, err := projRepo.GetRepository(ctx, *res1.RepositoryID)
		if err != nil {
			t.Fatalf("get repo1: %v", err)
		}
		if repo1.CanonicalKey != "forge.example.org/core/billing" {
			t.Fatalf("expected canonical key forge.example.org/core/billing, got %q", repo1.CanonicalKey)
		}

		// Second session arrives using single-label SSH alias pointing to same canonical host.
		res2, err := sessionSvc.DeclareSession(ctx, actor, app.DeclareSessionInput{
			AgentType:  "codex",
			Adapter:    "codex",
			Repo:       "billing",
			SessionKey: "sess-alias-2",
			Remote:     "git@gitea-lan:core/billing.git",
			RepoRoot:   "/srv/projects/billing",
			CWD:        "/srv/projects/billing",
		})
		if err != nil {
			t.Fatalf("declare session with single-label forge alias: %v", err)
		}
		if res2.RepositoryID == nil || *res2.RepositoryID != repo1.ID {
			t.Fatalf("expected same repository_id %d via single-label alias, got %v", repo1.ID, res2.RepositoryID)
		}
	})

	// 4. Local key upgrade when a previously local-only repository gains a real git remote,
	//    plus repository_key_aliases lookup and presence role preservation.
	t.Run("local_key_upgrade_and_presence_role_preservation", func(t *testing.T) {
		localKey := domain.FallbackRepoKey(mach.Name, "/srv/projects/local-tool")
		localRepo, err := projRepo.CreateRepository(ctx, domain.Repository{
			OwnerUserID:  ownerID,
			CanonicalKey: localKey,
			DisplayName:  "local-tool",
			Status:       "active",
			CreatedAt:    now,
			UpdatedAt:    now,
		})
		if err != nil {
			t.Fatalf("create local repository: %v", err)
		}
		if _, err := projRepo.UpsertPresence(ctx, domain.RepositoryPresence{
			RepositoryID: localRepo.ID,
			MachineID:    mach.ID,
			Path:         "/srv/projects/local-tool",
			Role:         "primary checkout",
			UpdatedAt:    now.Add(-time.Hour),
			UpdatedBy:    "owner_auto",
		}); err != nil {
			t.Fatalf("seed presence with role: %v", err)
		}

		later := now.Add(15 * time.Minute)
		clk.Set(later)
		res, err := sessionSvc.DeclareSession(ctx, actor, app.DeclareSessionInput{
			AgentType:  "codex",
			Adapter:    "codex",
			Repo:       "local-tool",
			SessionKey: "sess-upgrade-1",
			Remote:     "https://git.example.test/acme/local-tool.git",
			RepoRoot:   "/srv/projects/local-tool",
			CWD:        "/srv/projects/local-tool/cmd",
		})
		if err != nil {
			t.Fatalf("declare session triggering local upgrade: %v", err)
		}
		if res.RepositoryID == nil || *res.RepositoryID != localRepo.ID {
			t.Fatalf("expected upgraded repository_id %d, got %v", localRepo.ID, res.RepositoryID)
		}

		upgraded, err := projRepo.GetRepository(ctx, localRepo.ID)
		if err != nil {
			t.Fatalf("get upgraded repository: %v", err)
		}
		if upgraded.CanonicalKey != "git.example.test/acme/local-tool" {
			t.Fatalf("expected upgraded canonical_key git.example.test/acme/local-tool, got %q", upgraded.CanonicalKey)
		}

		aliases, err := projRepo.ListKeyAliasesForRepo(ctx, localRepo.ID)
		if err != nil {
			t.Fatalf("list key aliases: %v", err)
		}
		foundOldAlias := false
		for _, a := range aliases {
			if a == localKey {
				foundOldAlias = true
				break
			}
		}
		if !foundOldAlias {
			t.Fatalf("expected previous local key %q to be stored in repository_key_aliases, got %v", localKey, aliases)
		}

		// Presence updated_at should advance while preserving the existing role.
		presences, err := projRepo.ListPresencesForRepo(ctx, localRepo.ID)
		if err != nil {
			t.Fatalf("list presences after upgrade: %v", err)
		}
		if len(presences) != 1 {
			t.Fatalf("expected 1 presence, got %d", len(presences))
		}
		if presences[0].Role != "primary checkout" {
			t.Fatalf("expected existing presence role to be preserved, got %q", presences[0].Role)
		}
		if !presences[0].UpdatedAt.Equal(later) {
			t.Fatalf("expected presence updated_at=%v, got %v", later, presences[0].UpdatedAt)
		}
	})

	// 5. Ignored repositories guard skips auto-creation and linking.
	t.Run("ignored_repositories_skip", func(t *testing.T) {
		if _, err := pool.Exec(ctx, `
			INSERT INTO ignored_repositories (machine_id, key, ignored_at, ignored_by)
			VALUES ($1, '/srv/projects/ignored-lab', $2, 'owner_auto')
		`, mach.ID, now); err != nil {
			t.Fatalf("insert ignored_repositories: %v", err)
		}

		res, err := sessionSvc.DeclareSession(ctx, actor, app.DeclareSessionInput{
			AgentType:  "codex",
			Adapter:    "codex",
			Repo:       "ignored-lab",
			SessionKey: "sess-ignored-1",
			Remote:     "https://git.example.test/acme/ignored-lab.git",
			RepoRoot:   "/srv/projects/ignored-lab",
			CWD:        "/srv/projects/ignored-lab/sub",
		})
		if err != nil {
			t.Fatalf("declare session in ignored repo: %v", err)
		}
		if res.RepositoryID != nil {
			t.Fatalf("expected nil repository_id for ignored repository, got %d", *res.RepositoryID)
		}

		_, found, err := projRepo.GetRepositoryByCanonicalKey(ctx, ownerID, "git.example.test/acme/ignored-lab")
		if err != nil {
			t.Fatalf("lookup ignored repo: %v", err)
		}
		if found {
			t.Fatalf("ignored repository must not be auto-created")
		}
	})

	// 6. Liaison session guard skips auto-creation, presence upsert, and linking.
	t.Run("is_liaison_skip", func(t *testing.T) {
		// Create a session without remote first, mark it as a liaison in availabilities,
		// then invoke ResolveAndLinkRepository with an unknown remote.
		baseRes, err := sessionSvc.DeclareSession(ctx, actor, app.DeclareSessionInput{
			AgentType:  "claude",
			Adapter:    "claude-code",
			Repo:       "liaison-agent",
			SessionKey: "sess-liaison-1",
			CWD:        "/srv/projects/liaison-secret",
		})
		if err != nil {
			t.Fatalf("declare liaison base session: %v", err)
		}
		var teamID int64
		if err := pool.QueryRow(ctx, `SELECT id FROM teams ORDER BY id LIMIT 1`).Scan(&teamID); err != nil {
			t.Fatalf("fetch default team: %v", err)
		}
		if _, err := pool.Exec(ctx, `
			INSERT INTO availabilities (agent_id, team_id, direction, granted_by, granted_at, liaison_session_id)
			VALUES ($1, $2, 'both', $3, $4, $5)
		`, baseRes.Session.AgentID, teamID, ownerID, now, baseRes.Session.ID); err != nil {
			t.Fatalf("insert availability for liaison session: %v", err)
		}

		// Re-attaching the liaison session with a repo_remote must not touch repositories.
		reRes, err := sessionSvc.DeclareSession(ctx, actor, app.DeclareSessionInput{
			AgentType:  "claude",
			Adapter:    "claude-code",
			Repo:       "liaison-agent",
			SessionKey: "sess-liaison-1",
			Remote:     "https://git.example.test/acme/liaison-private-repo.git",
			RepoRoot:   "/srv/projects/liaison-secret",
			CWD:        "/srv/projects/liaison-secret",
		})
		if err != nil {
			t.Fatalf("re-declare liaison session: %v", err)
		}
		if reRes.RepositoryID != nil {
			t.Fatalf("expected nil repository_id for liaison session, got %d", *reRes.RepositoryID)
		}

		_, found, err := projRepo.GetRepositoryByCanonicalKey(ctx, ownerID, "git.example.test/acme/liaison-private-repo")
		if err != nil {
			t.Fatalf("lookup liaison repo: %v", err)
		}
		if found {
			t.Fatalf("liaison session must not auto-create owner repositories")
		}

		var linkedRepoID *int64
		if err := pool.QueryRow(ctx, `SELECT repository_id FROM sessions WHERE id = $1`, baseRes.Session.ID).Scan(&linkedRepoID); err != nil {
			t.Fatalf("query liaison session repository_id: %v", err)
		}
		if linkedRepoID != nil {
			t.Fatalf("expected liaison session repository_id to remain NULL, got %d", *linkedRepoID)
		}
	})
}
