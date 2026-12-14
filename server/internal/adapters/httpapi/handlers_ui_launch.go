package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

func (rt *Router) queryLaunchOffers(ctx context.Context, userID int64) ([]map[string]any, error) {
	offers := make([]map[string]any, 0)
	if rt.deps.DB == nil || rt.deps.UI == nil {
		return offers, nil
	}

	snap, err := rt.deps.UI.GetLaunchOffersSnapshot(ctx, userID)
	if err != nil {
		return nil, err
	}

	excludedTools, excludedRepos, confirmedRepos := buildLaunchInventoryFilters(snap.Choices)
	idx := rt.loadProjectIndex(ctx, userID)

	for _, entry := range snap.Offers {
		inst := entry.Installation
		if excludedTools[[2]any{inst.MachineID, strings.ToLower(strings.TrimSpace(inst.Tool))}] {
			continue
		}
		var caps map[string]any
		if len(inst.Capabilities) > 0 {
			_ = json.Unmarshal(inst.Capabilities, &caps)
		}

		models := extractLaunchOfferModels(caps)
		repos := extractLaunchOfferRepos(caps, confirmedRepos[inst.MachineID], excludedRepos[inst.MachineID])
		attachLaunchRepoSpaces(repos, idx, inst.MachineID)

		offer := map[string]any{
			"installation_id":    inst.ID,
			"machine":            inst.MachineName,
			"tool":               inst.Tool,
			"version":            derefStrPtr(entry.Version),
			"capabilities":       caps,
			"models":             models,
			"repositories":       repos,
			"repository_details": repos,
		}
		if entry.AccountProvider != "" {
			offer["provider"] = entry.AccountProvider
		}
		if entry.AccountLabel != "" {
			offer["account_label"] = entry.AccountLabel
		}
		if accs := buildLaunchOfferAccounts(inst); len(accs) > 0 {
			offer["accounts"] = accs
		}
		offers = append(offers, offer)
	}
	return offers, nil
}

func buildLaunchInventoryFilters(choices []ports.LaunchInventoryChoice) (map[[2]any]bool, map[int64]map[string]bool, map[int64][]string) {
	excludedTools := make(map[[2]any]bool)
	excludedRepos := make(map[int64]map[string]bool)
	confirmedRepos := make(map[int64][]string)
	for _, c := range choices {
		nk := normalizeInventoryKind(c.Kind)
		ns := normalizeInventoryState(c.State)
		switch nk {
		case "tool":
			if ns == "excluded" {
				excludedTools[[2]any{c.MachineID, strings.ToLower(strings.TrimSpace(c.Key))}] = true
			}
		case "repository":
			ck := domain.RepoPathKey(c.Key)
			switch ns {
			case "excluded":
				if excludedRepos[c.MachineID] == nil {
					excludedRepos[c.MachineID] = make(map[string]bool)
				}
				excludedRepos[c.MachineID][ck] = true
			case "confirmed":
				confirmedRepos[c.MachineID] = append(confirmedRepos[c.MachineID], c.Key)
			}
		}
	}
	return excludedTools, excludedRepos, confirmedRepos
}

func attachLaunchRepoSpaces(repos []any, idx *domain.ProjectIndex, machineID int64) {
	for _, item := range repos {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name, _ := m["name"].(string)
		path, _ := m["path"].(string)
		var set domain.SpaceSet
		if p, ok := idx.Resolve(domain.SessionProjectInput{
			CWD:       path,
			AgentRepo: name,
			MachineID: machineID,
		}); ok {
			set = domain.SpaceSet{
				Keys:      domain.UnionSpaceKeys([][]string{p.Spaces}),
				AllSpaces: p.AllSpaces,
			}
		}
		setItemSpaces(m, set)
	}
}

func extractLaunchOfferModels(caps map[string]any) []any {
	out := make([]any, 0)
	if caps == nil {
		return out
	}
	raw, ok := caps["models"].([]any)
	if !ok {
		raw, _ = caps["modeles"].([]any)
	}
	for _, item := range raw {
		switch v := item.(type) {
		case string:
			if s := strings.TrimSpace(v); s != "" {
				out = append(out, s)
			}
		case map[string]any:
			if id, _ := v["id"].(string); strings.TrimSpace(id) != "" {
				out = append(out, v)
			}
		}
	}
	return out
}

func extractLaunchOfferRepos(caps map[string]any, confirmed []string, excluded map[string]bool) []any {
	seen := make(map[string]bool)
	out := make([]any, 0)
	addRepo := func(name, path string) {
		path = strings.TrimSpace(path)
		name = strings.TrimSpace(name)
		if path == "" && name == "" {
			return
		}
		key := domain.RepoPathKey(path)
		if key == "" {
			key = domain.RepoPathKey(name)
		}
		if excluded[key] || seen[key] {
			return
		}
		seen[key] = true
		if name == "" {
			name = repoBaseName(path)
		}
		if path == "" {
			path = name
		}
		out = append(out, map[string]any{
			"name": name,
			"path": path,
		})
	}
	if caps != nil {
		raw, ok := caps["repositories"].([]any)
		if !ok {
			raw, _ = caps["depots"].([]any)
		}
		for _, item := range raw {
			switch v := item.(type) {
			case string:
				addRepo(repoBaseName(v), v)
			case map[string]any:
				rPath := stringFromAnyMap(v, "path", "chemin")
				rName := stringFromAnyMap(v, "name", "nom")
				addRepo(rName, rPath)
			}
		}
	}
	for _, p := range confirmed {
		addRepo(repoBaseName(p), p)
	}
	return out
}

func (rt *Router) handleUIGetLaunchOffers(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	contextMode, err := rt.contextModeParam(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	offers, err := rt.queryLaunchOffers(r.Context(), actor.UserID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	filterLaunchOffersByContext(offers, contextMode, strings.TrimSpace(r.URL.Query().Get("keep_repo")))
	WriteJSON(w, http.StatusOK, map[string]any{
		"active":      true,
		"offers":      offers,
		"unavailable": []any{},
	})
}

func (rt *Router) handleUIGetThreadLaunch(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if _, err := rt.loadVisibleThread(r.Context(), actor.UserID, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	offers, err := rt.queryLaunchOffers(r.Context(), actor.UserID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"active":      true,
		"offers":      offers,
		"unavailable": []any{},
	})
}

func (rt *Router) handleUILaunchInThread(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if _, err := rt.loadVisibleThread(r.Context(), actor.UserID, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Machine    string `json:"machine"`
		Tool       string `json:"tool"`
		Repository string `json:"repository"`
		Folder     string `json:"folder"`
		Role       string `json:"role"`
		Brief      string `json:"brief"`
		Model      string `json:"model"`
		Level      string `json:"level"`
		Reasoning  string `json:"reasoning"`
		Effort     string `json:"effort"`
		Isolation  string `json:"isolation"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.Orchestration != nil {
		res, err := rt.deps.Orchestration.LaunchSession(r.Context(), actor, app.LaunchSessionInput{
			ThreadID:  threadID,
			Machine:   body.Machine,
			Tool:      body.Tool,
			Repo:      body.Repository,
			CWD:       body.Folder,
			Role:      body.Role,
			Brief:     body.Brief,
			Model:     body.Model,
			Level:     body.Level,
			Reasoning: firstNonEmpty(body.Reasoning, body.Effort),
			Isolation: body.Isolation,
		})
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		WriteJSON(w, http.StatusCreated, map[string]any{
			"id":           res.Action.ID,
			"action_id":    res.Action.ID,
			"type":         res.Action.Type,
			"state":        res.Action.State,
			"thread_id":    threadID,
			"requested_at": res.Action.RequestedAt.UTC().Format(time.RFC3339Nano),
		})
		return
	}
	WriteError(w, r, rt.deps.Logger, fmt.Errorf("orchestration service not configured"))
}
