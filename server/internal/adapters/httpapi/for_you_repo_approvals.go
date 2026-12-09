package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

type refusedRepoKey struct {
	machineID int64
	key       string
}

type refusedRepoRecord struct {
	machineID   int64
	key         string
	path        string
	name        string
	tool        string
	requestedAt time.Time
}

type refusedRepoStore struct {
	mu      sync.RWMutex
	entries map[refusedRepoKey]refusedRepoRecord
}

var routerRefusedRepos sync.Map // *Router -> *refusedRepoStore

func (rt *Router) refusedRepos() *refusedRepoStore {
	if v, ok := routerRefusedRepos.Load(rt); ok {
		return v.(*refusedRepoStore)
	}
	st := &refusedRepoStore{
		entries: make(map[refusedRepoKey]refusedRepoRecord),
	}
	actual, _ := routerRefusedRepos.LoadOrStore(rt, st)
	return actual.(*refusedRepoStore)
}

func (s *refusedRepoStore) record(rec refusedRepoRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := refusedRepoKey{machineID: rec.machineID, key: rec.key}
	if prev, ok := s.entries[k]; ok {
		if rec.path == "" {
			rec.path = prev.path
		}
		if rec.name == "" {
			rec.name = prev.name
		}
		if rec.tool == "" {
			rec.tool = prev.tool
		}
	}
	s.entries[k] = rec
}

func (s *refusedRepoStore) listForMachines(machineIDs map[int64]string) []refusedRepoRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]refusedRepoRecord, 0)
	for _, rec := range s.entries {
		if _, ok := machineIDs[rec.machineID]; ok {
			out = append(out, rec)
		}
	}
	return out
}

func (s *refusedRepoStore) remove(machineID int64, key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.entries, refusedRepoKey{machineID: machineID, key: key})
}

var repoRefusalWhyRe = regexp.MustCompile(`^Spawn refused: (?:repository|project) (.+) is not approved on ([^ ]+) for ([^.]+)\.$`)

func parseRepoRefusalFromWhy(why string) (rawPath, machine, tool string) {
	m := repoRefusalWhyRe.FindStringSubmatch(strings.TrimSpace(why))
	if len(m) != 4 {
		return "", "", ""
	}
	return strings.TrimSpace(m[1]), strings.TrimSpace(m[2]), strings.TrimSpace(m[3])
}

func repoBaseNameOrFallback(p string) string {
	clean := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(p), "\\", "/"), "/")
	if clean == "" {
		return ""
	}
	base := path.Base(clean)
	if base == "." || base == "/" {
		return clean
	}
	return base
}

func isTrustRepoToolName(tool string) bool {
	norm := strings.ToLower(domain.NormalizeToolAlias(strings.TrimSpace(tool)))
	return domain.TrustTools[norm]
}

// recordRepositoryApprovalRefusal surfaces a repository_not_approved refusal
// immediately in "For You" without waiting for the next periodic connector scan
// and without overwriting any existing confirmed or excluded inventory choice.
func (rt *Router) recordRepositoryApprovalRefusal(
	ctx context.Context,
	actor domain.Actor,
	reqMachine, reqTool, reqRepo, reqCWD string,
	err error,
) {
	var ref *domain.Refusal
	if !errors.As(err, &ref) || ref.Code != apiv3.CodeRepositoryNotApproved {
		return
	}
	if rt.deps.DB == nil {
		return
	}

	machineName := strings.TrimSpace(reqMachine)
	tool := strings.TrimSpace(reqTool)
	rawPath := strings.TrimSpace(reqCWD)
	repoName := strings.TrimSpace(reqRepo)

	if ref.Details != nil {
		if v, ok := ref.Details["machine"].(string); ok && strings.TrimSpace(v) != "" {
			machineName = strings.TrimSpace(v)
		}
		if v, ok := ref.Details["tool"].(string); ok && strings.TrimSpace(v) != "" {
			tool = strings.TrimSpace(v)
		}
		if v, ok := ref.Details["path"].(string); ok && strings.TrimSpace(v) != "" {
			rawPath = strings.TrimSpace(v)
		} else if v, ok := ref.Details["key"].(string); ok && strings.TrimSpace(v) != "" {
			rawPath = strings.TrimSpace(v)
		}
		if v, ok := ref.Details["repository"].(string); ok && strings.TrimSpace(v) != "" {
			repoName = strings.TrimSpace(v)
		}
	}
	if rawPath == "" || machineName == "" || tool == "" {
		whyPath, whyMach, whyTool := parseRepoRefusalFromWhy(ref.Why)
		if rawPath == "" {
			rawPath = whyPath
		}
		if machineName == "" {
			machineName = whyMach
		}
		if tool == "" {
			tool = whyTool
		}
	}

	key := domain.CanonicalRepoPathKey(rawPath)
	if key == "" {
		return
	}
	if repoName == "" {
		repoName = repoBaseNameOrFallback(key)
	}

	// Resolve target machine ID and owner user ID.
	var (
		machineID   int64
		ownerUserID int64
	)
	lookupOwner := actor.UserID
	if lookupOwner <= 0 && actor.MachineID > 0 {
		_ = rt.deps.DB.QueryRow(ctx, `SELECT owner_user_id FROM machines WHERE id = $1`, actor.MachineID).Scan(&lookupOwner)
	}
	var lookupErr error
	switch {
	case machineName != "" && lookupOwner > 0:
		lookupErr = rt.deps.DB.QueryRow(ctx, `
			SELECT id, owner_user_id
			FROM machines
			WHERE owner_user_id = $1 AND name = $2 AND retired_at IS NULL
			LIMIT 1
		`, lookupOwner, machineName).Scan(&machineID, &ownerUserID)
	case machineName != "":
		lookupErr = rt.deps.DB.QueryRow(ctx, `
			SELECT id, owner_user_id
			FROM machines
			WHERE name = $1 AND retired_at IS NULL
			ORDER BY id ASC
			LIMIT 1
		`, machineName).Scan(&machineID, &ownerUserID)
	case actor.MachineID > 0:
		lookupErr = rt.deps.DB.QueryRow(ctx, `
			SELECT id, name, owner_user_id
			FROM machines
			WHERE id = $1 AND retired_at IS NULL
		`, actor.MachineID).Scan(&machineID, &machineName, &ownerUserID)
	default:
		return
	}
	if lookupErr != nil || machineID <= 0 || ownerUserID <= 0 {
		return
	}

	// Never overwrite or surface a repository that already has an explicit choice
	// (confirmed or excluded) in inventory_choices.
	var existingState string
	if stErr := rt.deps.DB.QueryRow(ctx, `
		SELECT state
		FROM inventory_choices
		WHERE machine_id = $1 AND kind = 'repository' AND key = $2
	`, machineID, key).Scan(&existingState); stErr == nil {
		norm := strings.ToLower(strings.TrimSpace(existingState))
		if norm == "confirmed" || norm == "excluded" {
			return
		}
	}

	// Do not surface repositories explicitly ignored on this machine.
	if igRows, igErr := rt.deps.DB.Query(ctx, `SELECT key FROM ignored_repositories WHERE machine_id = $1`, machineID); igErr == nil {
		isIgnored := false
		for igRows.Next() {
			var k string
			if igRows.Scan(&k) == nil && (k == rawPath || domain.SameRepoPath(k, key)) {
				isIgnored = true
			}
		}
		igRows.Close()
		if isIgnored {
			return
		}
	}

	now := rt.deps.Clock.Now().UTC()

	// Record in-memory so GET /api/v3/ui/for-you sees the refusal immediately
	// even if no installation row exists yet for the tool.
	rt.refusedRepos().record(refusedRepoRecord{
		machineID:   machineID,
		key:         key,
		path:        rawPath,
		name:        repoName,
		tool:        tool,
		requestedAt: now,
	})

	// Best-effort persist into installations.capabilities so the requested repo
	// survives across restarts without altering inventory_choices constraints.
	rt.persistRefusedRepoInInstallationCaps(ctx, machineID, tool, key, rawPath, repoName, now)

	// Wake the owner's UI SSE stream so the approval card appears immediately.
	if rt.deps.EventBus != nil {
		payload, _ := json.Marshal(map[string]any{
			"machine":      machineName,
			"key":          key,
			"path":         rawPath,
			"name":         repoName,
			"tool":         tool,
			"requested_at": now.Format(time.RFC3339Nano),
		})
		ch := UIUserEventChannel(ownerUserID)
		_ = rt.deps.EventBus.Publish(ctx, ch, ports.Event{
			Type:       "repository.approval_requested",
			Channel:    ch,
			Payload:    payload,
			OccurredAt: now,
		})
	}
}

func (rt *Router) persistRefusedRepoInInstallationCaps(
	ctx context.Context,
	machineID int64,
	tool, key, rawPath, repoName string,
	now time.Time,
) {
	if rt.deps.DB == nil || machineID <= 0 || key == "" {
		return
	}
	var (
		instID  int64
		capsRaw []byte
	)
	var err error
	if tool != "" {
		err = rt.deps.DB.QueryRow(ctx, `
			SELECT id, capabilities
			FROM installations
			WHERE machine_id = $1 AND lower(tool) = lower($2)
			LIMIT 1
		`, machineID, tool).Scan(&instID, &capsRaw)
	}
	if err != nil || instID == 0 {
		err = rt.deps.DB.QueryRow(ctx, `
			SELECT id, capabilities
			FROM installations
			WHERE machine_id = $1
			ORDER BY id ASC
			LIMIT 1
		`, machineID).Scan(&instID, &capsRaw)
	}
	if err != nil || instID == 0 {
		return
	}

	caps := make(map[string]any)
	if len(capsRaw) > 0 {
		_ = json.Unmarshal(capsRaw, &caps)
	}
	repos, _ := caps["repositories"].([]any)
	found := false
	nowStr := now.Format(time.RFC3339Nano)
	for i, item := range repos {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		p, _ := m["path"].(string)
		if p == "" {
			p, _ = m["chemin"].(string)
		}
		if domain.CanonicalRepoPathKey(p) == key {
			m["requested_at"] = nowStr
			repos[i] = m
			found = true
			break
		}
	}
	if !found {
		repos = append(repos, map[string]any{
			"name":         repoName,
			"path":         rawPath,
			"requested_at": nowStr,
		})
	}
	caps["repositories"] = repos
	updatedRaw, mErr := json.Marshal(caps)
	if mErr != nil {
		return
	}
	_, _ = rt.deps.DB.Exec(ctx, `UPDATE installations SET capabilities = $1 WHERE id = $2`, updatedRaw, instID)
}

func extractRepoRequestedAtMap(rawCaps []byte) map[string]time.Time {
	if len(rawCaps) == 0 {
		return nil
	}
	var caps map[string]any
	if json.Unmarshal(rawCaps, &caps) != nil {
		return nil
	}
	out := make(map[string]time.Time)
	for _, field := range []string{"repositories_detail", "repositories", "depots_detail", "depots"} {
		items, ok := caps[field].([]any)
		if !ok {
			continue
		}
		for _, item := range items {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			p, _ := m["path"].(string)
			if p == "" {
				p, _ = m["chemin"].(string)
			}
			key := domain.CanonicalRepoPathKey(p)
			if key == "" {
				continue
			}
			rawTS, _ := m["requested_at"].(string)
			if rawTS == "" {
				continue
			}
			if ts, err := time.Parse(time.RFC3339Nano, rawTS); err == nil {
				ts = ts.UTC()
				if prev, ok := out[key]; !ok || ts.After(prev) {
					out[key] = ts
				}
			}
		}
	}
	return out
}

// loadForYouUnapprovedRepositories returns unapproved repositories across all
// non-retired machines owned by ownerUserID, excluding repositories that are
// confirmed, excluded, under a confirmed trusted_root, or in ignored_repositories.
func (rt *Router) loadForYouUnapprovedRepositories(ctx context.Context, ownerUserID int64) []map[string]any {
	out := make([]map[string]any, 0)
	if rt.deps.DB == nil || ownerUserID <= 0 {
		return out
	}

	// 1. Load owned non-retired machines.
	machineNames := make(map[int64]string)
	machineIDs := make([]int64, 0)
	mRows, err := rt.deps.DB.Query(ctx, `
		SELECT id, name
		FROM machines
		WHERE owner_user_id = $1 AND retired_at IS NULL
		ORDER BY name ASC, id ASC
	`, ownerUserID)
	if err != nil {
		return out
	}
	for mRows.Next() {
		var id int64
		var name string
		if mRows.Scan(&id, &name) == nil && id > 0 {
			machineNames[id] = name
			machineIDs = append(machineIDs, id)
		}
	}
	mRows.Close()
	if len(machineIDs) == 0 {
		return out
	}

	// 2. Load inventory_choices for these machines.
	toolState := make(map[int64]map[string]string)
	repoState := make(map[int64]map[string]string)
	detectedChoices := make([]struct {
		machineID int64
		key       string
		decidedAt time.Time
	}, 0)
	trustedRoots := make(map[int64][]string)

	if cRows, err := rt.deps.DB.Query(ctx, `
		SELECT machine_id, kind, key, state, decided_at
		FROM inventory_choices
		WHERE machine_id = ANY($1::bigint[])
		ORDER BY decided_at, id
	`, machineIDs); err == nil {
		for cRows.Next() {
			var (
				mid             int64
				kind, key, st   string
				decidedAt       time.Time
			)
			if cRows.Scan(&mid, &kind, &key, &st, &decidedAt) != nil {
				continue
			}
			kind = strings.ToLower(strings.TrimSpace(kind))
			st = strings.ToLower(strings.TrimSpace(st))
			switch kind {
			case "tool":
				if toolState[mid] == nil {
					toolState[mid] = make(map[string]string)
				}
				toolState[mid][strings.ToLower(strings.TrimSpace(key))] = st
			case "repository":
				ck := domain.CanonicalRepoPathKey(key)
				if ck == "" {
					continue
				}
				if repoState[mid] == nil {
					repoState[mid] = make(map[string]string)
				}
				repoState[mid][ck] = st
				if st == "detected" {
					detectedChoices = append(detectedChoices, struct {
						machineID int64
						key       string
						decidedAt time.Time
					}{machineID: mid, key: ck, decidedAt: decidedAt.UTC()})
				}
			case "trusted_root":
				if st == "confirmed" {
					ck := domain.CanonicalRepoPathKey(key)
					if ck != "" {
						trustedRoots[mid] = append(trustedRoots[mid], ck)
					}
				}
			}
		}
		cRows.Close()
	}

	// 3. Load ignored_repositories for these machines.
	ignoredRepos := make(map[int64]map[string]bool)
	if igRows, err := rt.deps.DB.Query(ctx, `
		SELECT machine_id, key
		FROM ignored_repositories
		WHERE machine_id = ANY($1::bigint[])
	`, machineIDs); err == nil {
		for igRows.Next() {
			var mid int64
			var key string
			if igRows.Scan(&mid, &key) == nil {
				if ignoredRepos[mid] == nil {
					ignoredRepos[mid] = make(map[string]bool)
				}
				ignoredRepos[mid][strings.TrimSpace(key)] = true
				ignoredRepos[mid][domain.RepoPathKey(key)] = true
			}
		}
		igRows.Close()
	}

	type candidate struct {
		machineID   int64
		machine     string
		key         string
		path        string
		name        string
		tools       map[string]bool
		requestedAt *time.Time
	}
	candidates := make(map[refusedRepoKey]*candidate)
	upsertCandidate := func(mid int64, key, rawPath, name, tool string, reqAt *time.Time) {
		if key == "" {
			return
		}
		mName := machineNames[mid]
		if mName == "" {
			return
		}
		k := refusedRepoKey{machineID: mid, key: key}
		c := candidates[k]
		if c == nil {
			p := strings.TrimSpace(rawPath)
			if p == "" {
				p = key
			}
			n := strings.TrimSpace(name)
			if n == "" {
				n = repoBaseNameOrFallback(key)
			}
			c = &candidate{
				machineID: mid,
				machine:   mName,
				key:       key,
				path:      p,
				name:      n,
				tools:     make(map[string]bool),
			}
			candidates[k] = c
		} else {
			if c.name == "" && strings.TrimSpace(name) != "" {
				c.name = strings.TrimSpace(name)
			}
			if c.path == "" && strings.TrimSpace(rawPath) != "" {
				c.path = strings.TrimSpace(rawPath)
			}
		}
		if strings.TrimSpace(tool) != "" {
			c.tools[strings.TrimSpace(tool)] = true
		}
		if reqAt != nil && !reqAt.IsZero() {
			ts := reqAt.UTC()
			if c.requestedAt == nil || ts.After(*c.requestedAt) {
				c.requestedAt = &ts
			}
		}
	}

	// 4. Inspect installations.capabilities for declared repositories.
	if iRows, err := rt.deps.DB.Query(ctx, `
		SELECT machine_id, tool, capabilities, measured_at
		FROM installations
		WHERE machine_id = ANY($1::bigint[])
		ORDER BY tool ASC
	`, machineIDs); err == nil {
		for iRows.Next() {
			var (
				mid     int64
				tool    string
				capsRaw []byte
				measAt  *time.Time
			)
			if iRows.Scan(&mid, &tool, &capsRaw, &measAt) != nil {
				continue
			}
			if !isTrustRepoToolName(tool) {
				continue
			}
			if toolState[mid] != nil && toolState[mid][strings.ToLower(strings.TrimSpace(tool))] == "excluded" {
				continue
			}
			var declMap map[string]any
			if len(capsRaw) > 0 && json.Unmarshal(capsRaw, &declMap) == nil {
				if st := stringFromAnyMap(declMap, "etat", "state"); strings.EqualFold(st, "absent") {
					continue
				}
			}
			reqAtByKey := extractRepoRequestedAtMap(capsRaw)
			for _, repo := range domain.ExtractDeclaredRepos(capsRaw) {
				ck := domain.CanonicalRepoPathKey(repo.Path)
				if ck == "" {
					continue
				}
				var reqAt *time.Time
				if ts, ok := reqAtByKey[ck]; ok {
					t := ts
					reqAt = &t
				}
				upsertCandidate(mid, ck, repo.Path, repo.Name, tool, reqAt)
			}
		}
		iRows.Close()
	}

	// 5. Merge any inventory_choices with kind='repository' and state='detected'.
	for _, dc := range detectedChoices {
		ts := dc.decidedAt
		upsertCandidate(dc.machineID, dc.key, dc.key, repoBaseNameOrFallback(dc.key), "", &ts)
	}

	// 6. Merge any immediate in-memory refused repositories.
	for _, rec := range rt.refusedRepos().listForMachines(machineNames) {
		ts := rec.requestedAt
		upsertCandidate(rec.machineID, rec.key, rec.path, rec.name, rec.tool, &ts)
	}

	// 7. Filter out confirmed, excluded, under trusted_root, or ignored repos.
	filtered := make([]*candidate, 0, len(candidates))
	for _, c := range candidates {
		st := ""
		if repoState[c.machineID] != nil {
			st = repoState[c.machineID][c.key]
		}
		if st == "confirmed" || st == "excluded" {
			rt.refusedRepos().remove(c.machineID, c.key)
			continue
		}
		underTrusted := false
		for _, root := range trustedRoots[c.machineID] {
			if domain.PathUnderRoot(c.key, root) {
				underTrusted = true
				break
			}
		}
		if underTrusted {
			rt.refusedRepos().remove(c.machineID, c.key)
			continue
		}
		if ignoredRepos[c.machineID] != nil && (ignoredRepos[c.machineID][c.key] || ignoredRepos[c.machineID][c.path]) {
			rt.refusedRepos().remove(c.machineID, c.key)
			continue
		}
		filtered = append(filtered, c)
	}

	// Sort: recently requested first, then machine, name, key.
	sort.Slice(filtered, func(i, j int) bool {
		a, b := filtered[i], filtered[j]
		aHas := a.requestedAt != nil && !a.requestedAt.IsZero()
		bHas := b.requestedAt != nil && !b.requestedAt.IsZero()
		if aHas != bHas {
			return aHas
		}
		if aHas && !a.requestedAt.Equal(*b.requestedAt) {
			return a.requestedAt.After(*b.requestedAt)
		}
		if a.machine != b.machine {
			return a.machine < b.machine
		}
		if a.name != b.name {
			return a.name < b.name
		}
		return a.key < b.key
	})

	var projIdx *domain.ProjectIndex
	if len(filtered) > 0 {
		projIdx = rt.loadProjectIndex(ctx, ownerUserID)
	}
	for _, c := range filtered {
		tools := make([]string, 0, len(c.tools))
		for tName := range c.tools {
			tools = append(tools, tName)
		}
		sort.Strings(tools)
		var reqAtVal any
		if c.requestedAt != nil && !c.requestedAt.IsZero() {
			reqAtVal = c.requestedAt.UTC().Format(time.RFC3339Nano)
		}
		ctxTags := []string{}
		if p, ok := projIdx.Resolve(domain.SessionProjectInput{
			CWD:       c.path,
			AgentRepo: c.name,
			MachineID: c.machineID,
		}); ok {
			ctxTags = domain.ThreadContextTags([][]string{p.ContextTags})
		}
		out = append(out, map[string]any{
			"machine_id":   c.machineID,
			"machine":      c.machine,
			"key":          c.key,
			"path":         c.path,
			"name":         c.name,
			"tools":        tools,
			"requested_at": reqAtVal,
			"context_tags": ctxTags,
		})
	}
	return out
}
