package postgres

// Session repository arrival: resolving or linking the owner's
// repository when a session declares itself.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
)

// ResolveAndLinkRepository resolves or auto-registers the owner's repository
// when a session declares itself, upserts the machine presence, and links
// sessions.repository_id.
//
// Liaison sessions never touch the owner's repository directory, and ignored
// repositories are skipped completely. Plain folders without a git remote that
// do not match an existing repository are not auto-created.
func (r *SessionRepo) ResolveAndLinkRepository(
	ctx context.Context,
	ownerUserID, sessionID int64,
	machineName, repoRemote, repoRoot, cwd string,
) (*int64, error) {
	if ownerUserID <= 0 || sessionID <= 0 {
		return nil, nil
	}
	q := QuerierFromContext(ctx, r.pool)
	resolution, ok, err := loadSessionArrivalResolution(ctx, q, ownerUserID, sessionID, machineName)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, nil
	}
	cleanCWD := strings.TrimSpace(cwd)
	cleanRoot := strings.TrimSpace(repoRoot)
	ignored, err := arrivalRepositoryIgnored(ctx, q, resolution, cleanRoot, cleanCWD)
	if err != nil {
		return nil, err
	}
	if ignored {
		if err := clearSessionRepositoryLink(ctx, q, sessionID, "clear repository link for ignored session"); err != nil {
			return nil, err
		}
		return nil, nil
	}
	normRemote, err := normalizedArrivalRemote(ctx, q, resolution.effectiveOwnerID, repoRemote)
	if err != nil {
		return nil, err
	}
	repoID, found, err := findOrCreateArrivalRepository(ctx, q, resolution, normRemote, cleanRoot, cleanCWD)
	if err != nil {
		return nil, err
	}
	if !found {
		if err := clearSessionRepositoryLink(ctx, q, sessionID, "clear repository link for session"); err != nil {
			return nil, err
		}
		return nil, nil
	}
	if err := ensureArrivalPresence(ctx, q, repoID, resolution, normRemote, cleanRoot, cleanCWD); err != nil {
		return nil, err
	}
	if _, err := q.Exec(ctx, `UPDATE sessions SET repository_id = $2 WHERE id = $1`, sessionID, repoID); err != nil {
		return nil, fmt.Errorf("link session %d to repository %d: %w", sessionID, repoID, err)
	}
	return &repoID, nil
}

// sessionArrivalResolution carries the effective owner, machine and arrival
// time resolved from a session's arrival metadata.
type sessionArrivalResolution struct {
	meta             sessionArrivalMeta
	effectiveOwnerID int64
	effectiveMachine string
	now              time.Time
}

// loadSessionArrivalResolution loads the arrival metadata and derives the
// effective owner, machine and arrival time, reporting ok=false when the
// session is missing, a liaison, or has no resolvable owner.
func loadSessionArrivalResolution(ctx context.Context, q Querier, ownerUserID, sessionID int64, machineName string) (sessionArrivalResolution, bool, error) {
	meta, ok, err := loadSessionArrivalMeta(ctx, q, sessionID)
	if err != nil {
		return sessionArrivalResolution{}, false, err
	}
	if !ok || meta.isLiaison {
		return sessionArrivalResolution{}, false, nil
	}
	effectiveOwnerID := meta.ownerUserID
	if effectiveOwnerID <= 0 {
		effectiveOwnerID = ownerUserID
	}
	if effectiveOwnerID <= 0 {
		return sessionArrivalResolution{}, false, nil
	}
	effectiveMachine := strings.TrimSpace(machineName)
	if effectiveMachine == "" {
		effectiveMachine = strings.TrimSpace(meta.machineName)
	}
	now := meta.lastSeenAt.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}
	return sessionArrivalResolution{
		meta:             meta,
		effectiveOwnerID: effectiveOwnerID,
		effectiveMachine: effectiveMachine,
		now:              now,
	}, true, nil
}

// clearSessionRepositoryLink clears sessions.repository_id for a session.
func clearSessionRepositoryLink(ctx context.Context, q Querier, sessionID int64, wrapStem string) error {
	if _, err := q.Exec(ctx, `UPDATE sessions SET repository_id = NULL WHERE id = $1`, sessionID); err != nil {
		return fmt.Errorf("%s %d: %w", wrapStem, sessionID, err)
	}
	return nil
}

// arrivalRepositoryIgnored reports whether the arrival paths match an ignored
// repository key for the session's machine.
func arrivalRepositoryIgnored(ctx context.Context, q Querier, resolution sessionArrivalResolution, cleanRoot, cleanCWD string) (bool, error) {
	ignoredKeys, err := listIgnoredRepositoryKeys(ctx, q, resolution.meta.machineID)
	if err != nil {
		return false, err
	}
	return domain.IsRepositoryIgnored(ignoredKeys, cleanRoot, cleanCWD, resolution.meta.repoSlug), nil
}

// normalizedArrivalRemote normalizes the declared remote with the owner's
// forge aliases applied.
func normalizedArrivalRemote(ctx context.Context, q Querier, effectiveOwnerID int64, repoRemote string) (string, error) {
	forgeAliases, err := listOwnerForgeAliases(ctx, q, effectiveOwnerID)
	if err != nil {
		return "", err
	}
	return normalizeArrivalRemote(repoRemote, forgeAliases), nil
}

// findOrCreateArrivalRepository finds the session's existing repository,
// upgrading a local key to the normalized remote when needed, or auto-creates
// it from the remote on arrival.
func findOrCreateArrivalRepository(ctx context.Context, q Querier, resolution sessionArrivalResolution, normRemote, cleanRoot, cleanCWD string) (int64, bool, error) {
	repoID, repoCanonicalKey, found, err := findExistingRepositoryForSession(
		ctx, q, resolution.effectiveOwnerID, resolution.meta.machineID, resolution.effectiveMachine, normRemote, cleanRoot, cleanCWD,
	)
	if err != nil {
		return 0, false, err
	}
	if found {
		if normRemote != "" && strings.HasPrefix(repoCanonicalKey, "local:") {
			if err := upgradeLocalRepositoryKey(ctx, q, repoID, resolution.effectiveOwnerID, normRemote, repoCanonicalKey, resolution.now); err != nil {
				return 0, false, err
			}
		}
		return repoID, true, nil
	}
	if normRemote != "" {
		return autoCreateRepositoryOnArrival(ctx, q, resolution.effectiveOwnerID, normRemote, resolution.meta.repoSlug, resolution.now)
	}
	return 0, false, nil
}

// ensureArrivalPresence upserts the machine presence for the resolved
// repository at the session's root (or cwd when only a remote is known).
func ensureArrivalPresence(ctx context.Context, q Querier, repoID int64, resolution sessionArrivalResolution, normRemote, cleanRoot, cleanCWD string) error {
	presencePath := cleanRoot
	if presencePath == "" && normRemote != "" {
		presencePath = cleanCWD
	}
	if presencePath == "" {
		return nil
	}
	agentHandle := strings.TrimSpace(resolution.meta.agentName)
	if resolution.effectiveMachine != "" {
		if agentHandle != "" {
			agentHandle += "@" + resolution.effectiveMachine
		} else {
			agentHandle = resolution.effectiveMachine
		}
	}
	agentHandle = domain.TruncateRunes(agentHandle, 120)
	if agentHandle == "" {
		agentHandle = "session"
	}
	return ensurePresenceFromSession(
		ctx, q, repoID, resolution.meta.machineID,
		domain.TruncateRunes(presencePath, domain.ProjectPathMax),
		resolution.now, agentHandle,
	)
}

type sessionArrivalMeta struct {
	machineID   int64
	ownerUserID int64
	machineName string
	agentName   string
	repoSlug    string
	lastSeenAt  time.Time
	isLiaison   bool
}

func loadSessionArrivalMeta(ctx context.Context, q Querier, sessionID int64) (sessionArrivalMeta, bool, error) {
	var meta sessionArrivalMeta
	err := q.QueryRow(ctx, `
		SELECT a.machine_id,
		       m.owner_user_id,
		       m.name,
		       a.name,
		       a.repo,
		       s.last_seen_at,
		       EXISTS (
		           SELECT 1 FROM availabilities av
		           WHERE av.liaison_session_id = s.id
		       ) AS is_liaison
		FROM sessions s
		JOIN agents a ON a.id = s.agent_id
		JOIN machines m ON m.id = a.machine_id
		WHERE s.id = $1
	`, sessionID).Scan(
		&meta.machineID,
		&meta.ownerUserID,
		&meta.machineName,
		&meta.agentName,
		&meta.repoSlug,
		&meta.lastSeenAt,
		&meta.isLiaison,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return sessionArrivalMeta{}, false, nil
		}
		return sessionArrivalMeta{}, false, fmt.Errorf("load session arrival metadata %d: %w", sessionID, err)
	}
	return meta, true, nil
}

func listIgnoredRepositoryKeys(ctx context.Context, q Querier, machineID int64) ([]string, error) {
	rows, err := q.Query(ctx, `SELECT key FROM ignored_repositories WHERE machine_id = $1`, machineID)
	if err != nil {
		return nil, fmt.Errorf("list ignored repositories for machine %d: %w", machineID, err)
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, fmt.Errorf("scan ignored repository key: %w", err)
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}

func listOwnerForgeAliases(ctx context.Context, q Querier, ownerUserID int64) (map[string]string, error) {
	rows, err := q.Query(ctx, `SELECT alias_host, canonical_host FROM forge_aliases WHERE owner_user_id = $1`, ownerUserID)
	if err != nil {
		return nil, fmt.Errorf("list forge aliases for owner %d: %w", ownerUserID, err)
	}
	defer rows.Close()
	aliases := make(map[string]string)
	for rows.Next() {
		var aliasHost, canonicalHost string
		if err := rows.Scan(&aliasHost, &canonicalHost); err != nil {
			return nil, fmt.Errorf("scan forge alias: %w", err)
		}
		aliases[strings.ToLower(strings.TrimSpace(aliasHost))] = strings.ToLower(strings.TrimSpace(canonicalHost))
	}
	return aliases, rows.Err()
}

func normalizeArrivalRemote(repoRemote string, forgeAliases map[string]string) string {
	norm := domain.NormalizeRemote(repoRemote, forgeAliases)
	if norm != "" {
		return norm
	}
	raw := strings.TrimSpace(repoRemote)
	if raw == "" || len(forgeAliases) == 0 || strings.Contains(raw, "://") {
		return ""
	}
	if strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "~") || strings.HasPrefix(raw, ".") {
		return ""
	}
	first, _, ok := strings.Cut(raw, "/")
	if !ok {
		return ""
	}
	host := strings.ToLower(strings.TrimSpace(first))
	if _, exists := forgeAliases[host]; exists {
		return domain.NormalizeRemote("https://"+raw, forgeAliases)
	}
	return ""
}

func findExistingRepositoryForSession(
	ctx context.Context,
	q Querier,
	ownerUserID, machineID int64,
	machineName, normRemote, repoRoot, cwd string,
) (int64, string, bool, error) {
	if normRemote != "" {
		id, key, found, err := findRepositoryByKey(ctx, q, ownerUserID, normRemote)
		if err != nil || found {
			return id, key, found, err
		}
	}
	for _, path := range []string{repoRoot, cwd} {
		if path == "" {
			continue
		}
		id, key, found, err := findRepositoryByPresencePath(ctx, q, ownerUserID, machineID, path)
		if err != nil || found {
			return id, key, found, err
		}
		if fb := domain.FallbackRepoKey(machineName, path); fb != "" {
			id, key, found, err := findRepositoryByKey(ctx, q, ownerUserID, fb)
			if err != nil || found {
				return id, key, found, err
			}
		}
	}
	return 0, "", false, nil
}

func findRepositoryByKey(ctx context.Context, q Querier, ownerUserID int64, key string) (int64, string, bool, error) {
	var (
		id           int64
		canonicalKey string
	)
	err := q.QueryRow(ctx, `
		SELECT id, canonical_key
		FROM repositories
		WHERE owner_user_id = $1
		  AND lower(canonical_key) = lower($2)
		  AND merged_into_id IS NULL
		LIMIT 1
	`, ownerUserID, key).Scan(&id, &canonicalKey)
	if err == nil {
		return id, canonicalKey, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return 0, "", false, fmt.Errorf("find repository by canonical key %q: %w", key, err)
	}

	err = q.QueryRow(ctx, `
		SELECT r.id, r.canonical_key
		FROM repositories r
		JOIN repository_key_aliases a ON a.repository_id = r.id
		WHERE a.owner_user_id = $1
		  AND lower(a.alias_key) = lower($2)
		  AND r.merged_into_id IS NULL
		LIMIT 1
	`, ownerUserID, key).Scan(&id, &canonicalKey)
	if err == nil {
		return id, canonicalKey, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return 0, "", false, fmt.Errorf("find repository by alias key %q: %w", key, err)
	}

	var mergedInto *int64
	err = q.QueryRow(ctx, `
		SELECT id, canonical_key, merged_into_id
		FROM repositories
		WHERE owner_user_id = $1
		  AND lower(canonical_key) = lower($2)
		LIMIT 1
	`, ownerUserID, key).Scan(&id, &canonicalKey, &mergedInto)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, "", false, nil
		}
		return 0, "", false, fmt.Errorf("find merged repository by key %q: %w", key, err)
	}
	return resolveActiveRepositoryTarget(ctx, q, id, canonicalKey, mergedInto)
}

func resolveActiveRepositoryTarget(
	ctx context.Context,
	q Querier,
	id int64,
	canonicalKey string,
	mergedInto *int64,
) (int64, string, bool, error) {
	curID := id
	curKey := canonicalKey
	nextID := mergedInto
	seen := make(map[int64]struct{}, 5)
	for nextID != nil {
		if _, visited := seen[curID]; visited || len(seen) >= 5 {
			break
		}
		seen[curID] = struct{}{}
		var (
			targetID   int64
			targetKey  string
			targetNext *int64
		)
		err := q.QueryRow(ctx, `
			SELECT id, canonical_key, merged_into_id
			FROM repositories
			WHERE id = $1
		`, *nextID).Scan(&targetID, &targetKey, &targetNext)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				break
			}
			return 0, "", false, fmt.Errorf("resolve merged repository target %d: %w", *nextID, err)
		}
		curID = targetID
		curKey = targetKey
		nextID = targetNext
	}
	return curID, curKey, true, nil
}

func findRepositoryByPresencePath(
	ctx context.Context,
	q Querier,
	ownerUserID, machineID int64,
	path string,
) (int64, string, bool, error) {
	clean := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(path), "\\", "/"), "/")
	if clean == "" {
		return 0, "", false, nil
	}
	rows, err := q.Query(ctx, `
		SELECT r.id, r.canonical_key, p.path
		FROM repository_presences p
		JOIN repositories r ON r.id = p.repository_id
		WHERE r.owner_user_id = $1
		  AND r.merged_into_id IS NULL
		  AND p.machine_id = $2
		  AND p.archived_at IS NULL
	`, ownerUserID, machineID)
	if err != nil {
		return 0, "", false, fmt.Errorf("list repository presences for machine %d: %w", machineID, err)
	}
	defer rows.Close()

	cleanLow := strings.ToLower(clean)
	var (
		bestID    int64
		bestKey   string
		bestLen   = -1
		bestFound bool
	)
	for rows.Next() {
		var (
			id           int64
			canonicalKey string
			presencePath string
		)
		if err := rows.Scan(&id, &canonicalKey, &presencePath); err != nil {
			return 0, "", false, fmt.Errorf("scan repository presence: %w", err)
		}
		p := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(presencePath), "\\", "/"), "/")
		if p == "" {
			continue
		}
		pLow := strings.ToLower(p)
		if cleanLow == pLow || strings.HasPrefix(cleanLow, pLow+"/") {
			if len(p) > bestLen {
				bestID = id
				bestKey = canonicalKey
				bestLen = len(p)
				bestFound = true
			}
		}
	}
	if err := rows.Err(); err != nil {
		return 0, "", false, err
	}
	return bestID, bestKey, bestFound, nil
}
