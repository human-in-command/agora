package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"sync"
	"time"

	"agora/server/internal/app"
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

func (s *refusedRepoStore) listAll() []app.PendingRefusedRepo {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]app.PendingRefusedRepo, 0, len(s.entries))
	for _, rec := range s.entries {
		out = append(out, app.PendingRefusedRepo{
			MachineID:   rec.machineID,
			Key:         rec.key,
			Path:        rec.path,
			Name:        rec.name,
			Tool:        rec.tool,
			RequestedAt: rec.requestedAt,
		})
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

func detailString(details map[string]any, key string) string {
	v, ok := details[key].(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(v)
}

func extractRepoRefusalInput(
	actor domain.Actor,
	reqMachine, reqTool, reqRepo, reqCWD string,
	ref *domain.Refusal,
	now time.Time,
) app.RepoApprovalRefusalInput {
	machineName := strings.TrimSpace(reqMachine)
	tool := strings.TrimSpace(reqTool)
	rawPath := strings.TrimSpace(reqCWD)
	repoName := strings.TrimSpace(reqRepo)

	if ref.Details != nil {
		if v := detailString(ref.Details, "machine"); v != "" {
			machineName = v
		}
		if v := detailString(ref.Details, "tool"); v != "" {
			tool = v
		}
		if v := detailString(ref.Details, "path"); v != "" {
			rawPath = v
		} else if v := detailString(ref.Details, "key"); v != "" {
			rawPath = v
		}
		if v := detailString(ref.Details, "repository"); v != "" {
			repoName = v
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
	return app.RepoApprovalRefusalInput{
		ActorUserID:    actor.UserID,
		ActorMachineID: actor.MachineID,
		MachineName:    machineName,
		Tool:           tool,
		RepoName:       repoName,
		RawPath:        rawPath,
		Now:            now,
	}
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
	if rt.deps.Machines == nil {
		return
	}

	in := extractRepoRefusalInput(actor, reqMachine, reqTool, reqRepo, reqCWD, ref, rt.deps.Clock.Now().UTC())
	res, recErr := rt.deps.Machines.RecordRepositoryApprovalRefusal(ctx, in)
	if recErr != nil || !res.Recorded {
		return
	}

	// Record in-memory so GET /api/v3/ui/for-you sees the refusal immediately
	// even if no installation row exists yet for the tool.
	rt.refusedRepos().record(refusedRepoRecord{
		machineID:   res.MachineID,
		key:         res.Key,
		path:        res.Path,
		name:        res.Name,
		tool:        res.Tool,
		requestedAt: res.RequestedAt,
	})

	// Wake the owner's UI SSE stream so the approval card appears immediately.
	if rt.deps.EventBus != nil {
		payload, _ := json.Marshal(map[string]any{
			"machine":      res.MachineName,
			"key":          res.Key,
			"path":         res.Path,
			"name":         res.Name,
			"tool":         res.Tool,
			"requested_at": res.RequestedAt.Format(time.RFC3339Nano),
		})
		ch := UIUserEventChannel(res.OwnerUserID)
		_ = rt.deps.EventBus.Publish(ctx, ch, ports.Event{
			Type:       "repository.approval_requested",
			Channel:    ch,
			Payload:    payload,
			OccurredAt: res.RequestedAt,
		})
	}
}

// loadForYouUnapprovedRepositories returns unapproved repositories across all
// non-retired machines owned by ownerUserID, excluding repositories that are
// confirmed, excluded, under a confirmed trusted_root, or in ignored_repositories.
func (rt *Router) loadForYouUnapprovedRepositories(ctx context.Context, ownerUserID int64) []map[string]any {
	out := make([]map[string]any, 0)
	if rt.deps.Machines == nil || ownerUserID <= 0 {
		return out
	}

	res := rt.deps.Machines.ListUnapprovedRepositories(ctx, ownerUserID, rt.refusedRepos().listAll())
	for _, k := range res.StaleRefusedKeys {
		rt.refusedRepos().remove(k.MachineID, k.Key)
	}
	if len(res.Candidates) == 0 {
		return out
	}

	projIdx := rt.loadProjectIndex(ctx, ownerUserID)
	for _, c := range res.Candidates {
		tools := c.Tools
		if tools == nil {
			tools = []string{}
		}
		var reqAtVal any
		if c.RequestedAt != nil && !c.RequestedAt.IsZero() {
			reqAtVal = c.RequestedAt.UTC().Format(time.RFC3339Nano)
		}
		spaceSet := domain.SpaceSet{Keys: []string{}}
		if p, ok := projIdx.Resolve(domain.SessionProjectInput{
			CWD:       c.Path,
			AgentRepo: c.Name,
			MachineID: c.MachineID,
		}); ok {
			spaceSet = domain.SpaceSet{
				Keys:      domain.UnionSpaceKeys([][]string{p.Spaces}),
				AllSpaces: p.AllSpaces,
			}
		}
		out = append(out, map[string]any{
			"machine_id":   c.MachineID,
			"machine":      c.Machine,
			"key":          c.Key,
			"path":         c.Path,
			"name":         c.Name,
			"tools":        tools,
			"requested_at": reqAtVal,
			"spaces":       nonNilStrings(spaceSet.Keys),
			"all_spaces":   spaceSet.AllSpaces,
		})
	}
	return out
}
