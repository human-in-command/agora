package app

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"sort"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// RepoApprovalRefusalInput carries the details of a repository_not_approved spawn refusal.
type RepoApprovalRefusalInput struct {
	ActorUserID    int64
	ActorMachineID int64
	MachineName    string
	Tool           string
	RepoName       string
	RawPath        string
	Now            time.Time
}

// RepoApprovalRefusalResult describes whether a refusal was recorded and its resolved target.
type RepoApprovalRefusalResult struct {
	Recorded    bool
	MachineID   int64
	MachineName string
	OwnerUserID int64
	Key         string
	Path        string
	Name        string
	Tool        string
	RequestedAt time.Time
}

// PendingRefusedRepo represents an in-memory refused repository awaiting approval.
type PendingRefusedRepo struct {
	MachineID   int64
	Key         string
	Path        string
	Name        string
	Tool        string
	RequestedAt time.Time
}

// StaleRefusedRepoKey identifies an in-memory refusal that is now confirmed, excluded,
// covered by a trusted root, or ignored.
type StaleRefusedRepoKey struct {
	MachineID int64
	Key       string
}

// UnapprovedRepoCandidate is a sorted, deduplicated unapproved repository candidate.
type UnapprovedRepoCandidate struct {
	MachineID   int64
	Machine     string
	Key         string
	Path        string
	Name        string
	Tools       []string
	RequestedAt *time.Time
}

// UnapprovedReposResult holds the unapproved repository candidates and any stale in-memory keys.
type UnapprovedReposResult struct {
	Candidates       []UnapprovedRepoCandidate
	StaleRefusedKeys []StaleRefusedRepoKey
	MachineNames     map[int64]string
}

// RecordRepositoryApprovalRefusal validates and persists a repository_not_approved
// refusal into the target installation's capabilities so it survives restarts.
func (s *MachineService) RecordRepositoryApprovalRefusal(
	ctx context.Context,
	in RepoApprovalRefusalInput,
) (RepoApprovalRefusalResult, error) {
	rawPath := strings.TrimSpace(in.RawPath)
	key := domain.CanonicalRepoPathKey(rawPath)
	if key == "" {
		return RepoApprovalRefusalResult{}, nil
	}
	machineName := strings.TrimSpace(in.MachineName)
	tool := strings.TrimSpace(in.Tool)
	repoName := strings.TrimSpace(in.RepoName)
	if repoName == "" {
		repoName = repoApprovalBaseName(key)
	}

	lookupOwner := in.ActorUserID
	if lookupOwner <= 0 && in.ActorMachineID > 0 {
		if oid, err := s.machines.GetMachineOwnerUserID(ctx, in.ActorMachineID); err == nil {
			lookupOwner = oid
		}
	}
	target, err := s.machines.FindActiveMachineForApproval(ctx, lookupOwner, machineName, in.ActorMachineID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return RepoApprovalRefusalResult{}, nil
		}
		return RepoApprovalRefusalResult{}, err
	}
	if target.MachineID <= 0 || target.OwnerUserID <= 0 {
		return RepoApprovalRefusalResult{}, nil
	}

	if state, stErr := s.machines.GetRepositoryInventoryChoiceState(ctx, target.MachineID, key); stErr == nil {
		norm := strings.ToLower(strings.TrimSpace(state))
		if norm == "confirmed" || norm == "excluded" {
			return RepoApprovalRefusalResult{}, nil
		}
	}
	if ignoredKeys, igErr := s.machines.ListIgnoredRepoKeysForMachine(ctx, target.MachineID); igErr == nil {
		for _, k := range ignoredKeys {
			if k == rawPath || domain.SameRepoPath(k, key) {
				return RepoApprovalRefusalResult{}, nil
			}
		}
	}

	now := in.Now.UTC()
	s.persistRefusedRepoInInstallationCaps(ctx, target.MachineID, tool, key, rawPath, repoName, now)

	return RepoApprovalRefusalResult{
		Recorded:    true,
		MachineID:   target.MachineID,
		MachineName: target.MachineName,
		OwnerUserID: target.OwnerUserID,
		Key:         key,
		Path:        rawPath,
		Name:        repoName,
		Tool:        tool,
		RequestedAt: now,
	}, nil
}

func (s *MachineService) persistRefusedRepoInInstallationCaps(
	ctx context.Context,
	machineID int64,
	tool, key, rawPath, repoName string,
	now time.Time,
) {
	if machineID <= 0 || key == "" {
		return
	}
	inst, err := s.machines.FindInstallationForRepoApproval(ctx, machineID, tool)
	if err != nil || inst.ID == 0 {
		return
	}
	caps := make(map[string]any)
	if len(inst.Capabilities) > 0 {
		_ = json.Unmarshal(inst.Capabilities, &caps)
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
	_ = s.machines.UpdateInstallationCapabilities(ctx, inst.ID, updatedRaw)
}

// ListUnapprovedRepositories returns unapproved repositories across all active
// machines owned by ownerUserID, merged with in-memory refused repositories.
func (s *MachineService) ListUnapprovedRepositories(
	ctx context.Context,
	ownerUserID int64,
	inMemoryRefused []PendingRefusedRepo,
) UnapprovedReposResult {
	if ownerUserID <= 0 {
		return UnapprovedReposResult{}
	}
	machines, err := s.machines.ListOwnedActiveMachineNames(ctx, ownerUserID)
	if err != nil || len(machines) == 0 {
		return UnapprovedReposResult{}
	}

	machineNames := make(map[int64]string, len(machines))
	machineIDs := make([]int64, 0, len(machines))
	for _, m := range machines {
		if m.ID > 0 {
			machineNames[m.ID] = m.Name
			machineIDs = append(machineIDs, m.ID)
		}
	}
	if len(machineIDs) == 0 {
		return UnapprovedReposResult{}
	}

	choices, _ := s.machines.ListInventoryChoicesForMachines(ctx, machineIDs)
	ignored, _ := s.machines.ListIgnoredReposForMachines(ctx, machineIDs)
	installs, _ := s.machines.ListInstallationsCapsForMachines(ctx, machineIDs)

	inv := classifyMachineInventoryChoices(choices)
	ignoredRepos := buildIgnoredReposMap(ignored)

	candidates := make(map[StaleRefusedRepoKey]*repoCandidateAcc)
	mergeInstallationRepoCandidates(candidates, machineNames, inv.toolState, installs)
	for _, dc := range inv.detectedChoices {
		ts := dc.decidedAt
		upsertRepoCandidate(candidates, machineNames, dc.machineID, dc.key, dc.key, repoApprovalBaseName(dc.key), "", &ts)
	}
	for _, rec := range inMemoryRefused {
		ts := rec.RequestedAt
		upsertRepoCandidate(candidates, machineNames, rec.MachineID, rec.Key, rec.Path, rec.Name, rec.Tool, &ts)
	}

	filtered, stale := filterUnapprovedRepoCandidates(candidates, inv.repoState, inv.trustedRoots, ignoredRepos)
	sortUnapprovedRepoCandidates(filtered)

	return UnapprovedReposResult{
		Candidates:       toUnapprovedRepoCandidates(filtered),
		StaleRefusedKeys: stale,
		MachineNames:     machineNames,
	}
}

type detectedRepoChoice struct {
	machineID int64
	key       string
	decidedAt time.Time
}

type classifiedInventoryChoices struct {
	toolState       map[int64]map[string]string
	repoState       map[int64]map[string]string
	detectedChoices []detectedRepoChoice
	trustedRoots    map[int64][]string
}

func classifyMachineInventoryChoices(rows []ports.RepoApprovalInventoryChoiceRow) classifiedInventoryChoices {
	out := classifiedInventoryChoices{
		toolState:    make(map[int64]map[string]string),
		repoState:    make(map[int64]map[string]string),
		trustedRoots: make(map[int64][]string),
	}
	for _, r := range rows {
		kind := strings.ToLower(strings.TrimSpace(r.Kind))
		st := strings.ToLower(strings.TrimSpace(r.State))
		switch kind {
		case "tool":
			if out.toolState[r.MachineID] == nil {
				out.toolState[r.MachineID] = make(map[string]string)
			}
			out.toolState[r.MachineID][strings.ToLower(strings.TrimSpace(r.Key))] = st
		case "repository":
			ck := domain.CanonicalRepoPathKey(r.Key)
			if ck == "" {
				continue
			}
			if out.repoState[r.MachineID] == nil {
				out.repoState[r.MachineID] = make(map[string]string)
			}
			out.repoState[r.MachineID][ck] = st
			if st == "detected" {
				out.detectedChoices = append(out.detectedChoices, detectedRepoChoice{
					machineID: r.MachineID,
					key:       ck,
					decidedAt: r.DecidedAt.UTC(),
				})
			}
		case "trusted_root":
			if st == "confirmed" {
				if ck := domain.CanonicalRepoPathKey(r.Key); ck != "" {
					out.trustedRoots[r.MachineID] = append(out.trustedRoots[r.MachineID], ck)
				}
			}
		}
	}
	return out
}

func buildIgnoredReposMap(rows []ports.MachineIgnoredRepoRow) map[int64]map[string]bool {
	out := make(map[int64]map[string]bool)
	for _, r := range rows {
		if out[r.MachineID] == nil {
			out[r.MachineID] = make(map[string]bool)
		}
		out[r.MachineID][strings.TrimSpace(r.Key)] = true
		out[r.MachineID][domain.RepoPathKey(r.Key)] = true
	}
	return out
}

type repoCandidateAcc struct {
	machineID   int64
	machine     string
	key         string
	path        string
	name        string
	tools       map[string]bool
	requestedAt *time.Time
}

func upsertRepoCandidate(
	candidates map[StaleRefusedRepoKey]*repoCandidateAcc,
	machineNames map[int64]string,
	mid int64,
	key, rawPath, name, tool string,
	reqAt *time.Time,
) {
	mName := machineNames[mid]
	if key == "" || mName == "" {
		return
	}
	k := StaleRefusedRepoKey{MachineID: mid, Key: key}
	c := candidates[k]
	if c == nil {
		p := strings.TrimSpace(rawPath)
		if p == "" {
			p = key
		}
		n := strings.TrimSpace(name)
		if n == "" {
			n = repoApprovalBaseName(key)
		}
		c = &repoCandidateAcc{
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
	if t := strings.TrimSpace(tool); t != "" {
		c.tools[t] = true
	}
	if reqAt != nil && !reqAt.IsZero() {
		ts := reqAt.UTC()
		if c.requestedAt == nil || ts.After(*c.requestedAt) {
			c.requestedAt = &ts
		}
	}
}

func mergeInstallationRepoCandidates(
	candidates map[StaleRefusedRepoKey]*repoCandidateAcc,
	machineNames map[int64]string,
	toolState map[int64]map[string]string,
	installs []ports.MachineInstallationCapsRow,
) {
	for _, inst := range installs {
		if toolState[inst.MachineID] != nil && toolState[inst.MachineID][strings.ToLower(strings.TrimSpace(inst.Tool))] == "excluded" {
			continue
		}
		if isInstallationAbsent(inst.Capabilities) {
			continue
		}
		reqAtByKey := extractRepoRequestedAtMap(inst.Capabilities)
		for _, repo := range domain.ExtractDeclaredRepos(inst.Capabilities) {
			ck := domain.CanonicalRepoPathKey(repo.Path)
			if ck == "" {
				continue
			}
			var reqAt *time.Time
			if ts, ok := reqAtByKey[ck]; ok {
				t := ts
				reqAt = &t
			}
			upsertRepoCandidate(candidates, machineNames, inst.MachineID, ck, repo.Path, repo.Name, inst.Tool, reqAt)
		}
	}
}

func isInstallationAbsent(rawCaps []byte) bool {
	if len(rawCaps) == 0 {
		return false
	}
	var declMap map[string]any
	if json.Unmarshal(rawCaps, &declMap) != nil {
		return false
	}
	for _, key := range []string{"etat", "state"} {
		if v, ok := declMap[key].(string); ok && strings.EqualFold(strings.TrimSpace(v), "absent") {
			return true
		}
	}
	return false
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
		if items, ok := caps[field].([]any); ok {
			collectFieldRepoRequestedAt(items, out)
		}
	}
	return out
}

func collectFieldRepoRequestedAt(items []any, out map[string]time.Time) {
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
		rawTS, _ := m["requested_at"].(string)
		if key == "" || rawTS == "" {
			continue
		}
		ts, err := time.Parse(time.RFC3339Nano, rawTS)
		if err != nil {
			continue
		}
		ts = ts.UTC()
		if prev, ok := out[key]; !ok || ts.After(prev) {
			out[key] = ts
		}
	}
}

func filterUnapprovedRepoCandidates(
	candidates map[StaleRefusedRepoKey]*repoCandidateAcc,
	repoState map[int64]map[string]string,
	trustedRoots map[int64][]string,
	ignoredRepos map[int64]map[string]bool,
) ([]*repoCandidateAcc, []StaleRefusedRepoKey) {
	filtered := make([]*repoCandidateAcc, 0, len(candidates))
	var stale []StaleRefusedRepoKey
	for _, c := range candidates {
		if isRepoExcludedOrCovered(c, repoState, trustedRoots, ignoredRepos) {
			stale = append(stale, StaleRefusedRepoKey{MachineID: c.machineID, Key: c.key})
			continue
		}
		filtered = append(filtered, c)
	}
	return filtered, stale
}

func isRepoExcludedOrCovered(
	c *repoCandidateAcc,
	repoState map[int64]map[string]string,
	trustedRoots map[int64][]string,
	ignoredRepos map[int64]map[string]bool,
) bool {
	if repoState[c.machineID] != nil {
		st := repoState[c.machineID][c.key]
		if st == "confirmed" || st == "excluded" {
			return true
		}
	}
	for _, root := range trustedRoots[c.machineID] {
		if domain.PathUnderRoot(c.key, root) {
			return true
		}
	}
	if ignoredRepos[c.machineID] != nil && (ignoredRepos[c.machineID][c.key] || ignoredRepos[c.machineID][c.path]) {
		return true
	}
	return false
}

func sortUnapprovedRepoCandidates(filtered []*repoCandidateAcc) {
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
}

func toUnapprovedRepoCandidates(filtered []*repoCandidateAcc) []UnapprovedRepoCandidate {
	out := make([]UnapprovedRepoCandidate, 0, len(filtered))
	for _, c := range filtered {
		tools := make([]string, 0, len(c.tools))
		for tName := range c.tools {
			tools = append(tools, tName)
		}
		sort.Strings(tools)
		out = append(out, UnapprovedRepoCandidate{
			MachineID:   c.machineID,
			Machine:     c.machine,
			Key:         c.key,
			Path:        c.path,
			Name:        c.name,
			Tools:       tools,
			RequestedAt: c.requestedAt,
		})
	}
	return out
}

func repoApprovalBaseName(p string) string {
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
