package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"odea/server/internal/app"
	"odea/server/internal/domain"
	"odea/server/internal/ports"
)

type launchOfferJSON struct {
	InstallationID int64                      `json:"installation_id"`
	Machine        string                     `json:"machine"`
	Tool           string                     `json:"tool"`
	Version        string                     `json:"version"`
	Capabilities   map[string]json.RawMessage `json:"capabilities"`
	Models         []launchModelJSON          `json:"models"`
	// RequiresModel: the tool cannot be launched while Models is empty.
	RequiresModel     bool                     `json:"requires_model,omitempty"`
	Repositories      []launchRepoJSON         `json:"repositories"`
	RepositoryDetails []launchRepoJSON         `json:"repository_details"`
	Provider          string                   `json:"provider,omitempty"`
	AccountLabel      string                   `json:"account_label,omitempty"`
	Accounts          []launchOfferAccountJSON `json:"accounts,omitempty"`
}

type launchRepoJSON struct {
	Name      string   `json:"name"`
	Path      string   `json:"path"`
	Spaces    []string `json:"spaces"`
	AllSpaces bool     `json:"all_spaces"`
}

type launchOffersResponseJSON struct {
	Active      bool              `json:"active"`
	Offers      []launchOfferJSON `json:"offers"`
	Unavailable []any             `json:"unavailable"`
	// MachinesWithoutOffer: connected machines that offer no launch, with
	// why (no agent installed / no accepted tool) — never "no machine" (#1039).
	MachinesWithoutOffer []launchMachineBlockerJSON `json:"machines_without_offer,omitempty"`
	// HasThread: the user already has a thread, open or closed (#1039).
	HasThread bool `json:"has_thread"`
}

type launchMachineBlockerJSON struct {
	Machine    string `json:"machine"`
	ReasonCode string `json:"reason_code"`
}

type launchActionJSON struct {
	ID          int64  `json:"id"`
	ActionID    int64  `json:"action_id"`
	Type        string `json:"type"`
	State       string `json:"state"`
	ThreadID    int64  `json:"thread_id"`
	RequestedAt string `json:"requested_at"`
}

func (rt *Router) queryLaunchOffers(ctx context.Context, userID int64) ([]launchOfferJSON, []launchMachineBlockerJSON, bool, error) {
	offers := make([]launchOfferJSON, 0)
	if rt.deps.DB == nil || rt.deps.UI == nil {
		return offers, nil, false, nil
	}

	snap, err := rt.deps.UI.GetLaunchOffersSnapshot(ctx, userID)
	if err != nil {
		return nil, nil, false, err
	}

	toolDecisions, excludedRepos, confirmedRepos := buildLaunchInventoryFilters(snap.Choices)
	idx := rt.loadProjectIndex(ctx, userID)

	for _, entry := range snap.Offers {
		inst := entry.Installation
		if st := toolDecisions[inst.MachineID].StateOf(inst.Tool); st == "excluded" || st == "detected" {
			continue
		}
		var caps map[string]json.RawMessage
		if len(inst.Capabilities) > 0 {
			_ = json.Unmarshal(inst.Capabilities, &caps)
		}

		models := extractLaunchOfferModels(caps)
		repos := extractLaunchOfferRepos(caps, confirmedRepos[inst.MachineID], excludedRepos[inst.MachineID])
		attachLaunchRepoSpaces(repos, idx, inst.MachineID)

		offer := launchOfferJSON{
			InstallationID:    inst.ID,
			Machine:           inst.MachineName,
			Tool:              inst.Tool,
			Version:           derefStrPtr(entry.Version),
			Capabilities:      canonicalRawMap(caps),
			Models:            models,
			RequiresModel:     domain.RequiresKnownModel(inst.Tool),
			Repositories:      repos,
			RepositoryDetails: repos,
		}
		if entry.AccountProvider != "" {
			offer.Provider = entry.AccountProvider
		}
		if entry.AccountLabel != "" {
			offer.AccountLabel = entry.AccountLabel
		}
		if accs := buildLaunchOfferAccounts(inst); len(accs) > 0 {
			offer.Accounts = accs
		}
		offers = append(offers, offer)
	}
	return offers, launchMachinesWithoutOffer(snap.Machines, offers, rt.deps.Clock.Now().UTC()), snap.HasThread, nil
}

// launchMachinesWithoutOffer names each connected machine that offers no
// launch and what it still lacks (#1039), in machine order.
func launchMachinesWithoutOffer(machines []ports.LaunchMachineRow, offers []launchOfferJSON, now time.Time) []launchMachineBlockerJSON {
	withOffer := make(map[string]bool, len(offers))
	for _, o := range offers {
		withOffer[o.Machine] = true
	}
	var out []launchMachineBlockerJSON
	for _, m := range machines {
		if m.Kind != "machine" {
			continue
		}
		alive := domain.IsMachineOnline(domain.MachineLiveness{ConnectorSeenAt: m.LastActivityAt}, now, domain.MachineConnectorWindow, domain.MachineSessionWindow)
		if reason := domain.LaunchMachineBlocker(alive, m.Installations, withOffer[m.Name]); reason != "" {
			out = append(out, launchMachineBlockerJSON{Machine: m.Name, ReasonCode: reason})
		}
	}
	return out
}

func buildLaunchInventoryFilters(choices []ports.LaunchInventoryChoice) (map[int64]domain.ToolDecisions, map[int64]map[string]bool, map[int64][]string) {
	toolChoices := make(map[int64][]domain.InventoryChoice)
	excludedRepos := make(map[int64]map[string]bool)
	confirmedRepos := make(map[int64][]string)
	for _, c := range choices {
		nk := normalizeInventoryKind(c.Kind)
		ns := normalizeInventoryState(c.State)
		switch nk {
		case "tool":
			toolChoices[c.MachineID] = append(toolChoices[c.MachineID], domain.InventoryChoice{Kind: c.Kind, Key: c.Key, State: c.State})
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
	toolDecisions := make(map[int64]domain.ToolDecisions, len(toolChoices))
	for machineID, choices := range toolChoices {
		toolDecisions[machineID] = domain.ToolDecisionsOf(choices)
	}
	return toolDecisions, excludedRepos, confirmedRepos
}

func attachLaunchRepoSpaces(repos []launchRepoJSON, idx *domain.ProjectIndex, machineID int64) {
	for i := range repos {
		var set domain.SpaceSet
		if p, ok := idx.Resolve(domain.SessionProjectInput{
			CWD:       repos[i].Path,
			AgentRepo: repos[i].Name,
			MachineID: machineID,
		}); ok {
			set = domain.SpaceSet{
				Keys:      domain.UnionSpaceKeys([][]string{p.Spaces}),
				AllSpaces: p.AllSpaces,
			}
		}
		repos[i].Spaces = nonNilStrings(set.Keys)
		repos[i].AllSpaces = set.AllSpaces
	}
}

// launchModelJSON is a model a tool declares: a bare name, or an object with
// its own id and details.
type launchModelJSON struct {
	name   string
	object map[string]json.RawMessage
}

// WebContractType declares the TypeScript shape MarshalJSON writes: a bare name
// or the object the tool declared.
func (launchModelJSON) WebContractType() string { return "string | Record<string, Untyped>" }

func (m launchModelJSON) MarshalJSON() ([]byte, error) {
	if m.object != nil {
		return unescapedJSON(m.object), nil
	}
	return unescapedJSON(m.name), nil
}

func extractLaunchOfferModels(caps map[string]json.RawMessage) []launchModelJSON {
	out := make([]launchModelJSON, 0)
	if caps == nil {
		return out
	}
	raw, ok := rawMessageList(caps, "models")
	if !ok {
		raw, _ = rawMessageList(caps, "modeles")
	}
	for _, item := range raw {
		var s string
		if json.Unmarshal(item, &s) == nil {
			if t := strings.TrimSpace(s); t != "" {
				out = append(out, launchModelJSON{name: t})
			}
			continue
		}
		m := anyToRawMap(item)
		if m == nil {
			continue
		}
		if stringFromRawMap(m, "id") != "" {
			out = append(out, launchModelJSON{object: canonicalRawMap(m)})
		}
	}
	return out
}
func extractLaunchOfferRepos(caps map[string]json.RawMessage, confirmed []string, excluded map[string]bool) []launchRepoJSON {
	seen := make(map[string]bool)
	out := make([]launchRepoJSON, 0)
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
		out = append(out, launchRepoJSON{Name: name, Path: path})
	}
	if caps != nil {
		raw, ok := rawMessageList(caps, "repositories")
		if !ok {
			raw, _ = rawMessageList(caps, "depots")
		}
		for _, item := range raw {
			var s string
			if json.Unmarshal(item, &s) == nil {
				addRepo(repoBaseName(s), s)
				continue
			}
			m := anyToRawMap(item)
			if m == nil {
				continue
			}
			rPath := stringFromRawMap(m, "path", "chemin")
			rName := stringFromRawMap(m, "name", "nom")
			addRepo(rName, rPath)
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
	offers, withoutOffer, hasThread, err := rt.queryLaunchOffers(r.Context(), actor.UserID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	filterLaunchOffersByContext(offers, contextMode, strings.TrimSpace(r.URL.Query().Get("keep_repo")))
	WriteJSON(w, http.StatusOK, launchOffersResponseJSON{
		Active:               true,
		Offers:               offers,
		Unavailable:          []any{},
		MachinesWithoutOffer: withoutOffer,
		HasThread:            hasThread,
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
	offers, withoutOffer, hasThread, err := rt.queryLaunchOffers(r.Context(), actor.UserID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, launchOffersResponseJSON{
		Active:               true,
		Offers:               offers,
		Unavailable:          []any{},
		MachinesWithoutOffer: withoutOffer,
		HasThread:            hasThread,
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
		// ConfirmExhausted approves the launch on an exhausted or quota-paused
		// subscription (409 account_exhausted otherwise, #912).
		ConfirmExhausted bool `json:"confirm_exhausted"`
		// ConfirmRunning approves the launch while a chain of this requester is
		// still alive for the same thread and role (#1007 C).
		ConfirmRunning bool `json:"confirm_running"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.Orchestration != nil {
		res, err := rt.deps.Orchestration.LaunchSession(r.Context(), actor, app.LaunchSessionInput{
			ThreadID:         threadID,
			Machine:          body.Machine,
			Tool:             body.Tool,
			Repo:             body.Repository,
			CWD:              body.Folder,
			Role:             body.Role,
			Brief:            body.Brief,
			Model:            body.Model,
			Level:            body.Level,
			Reasoning:        firstNonEmpty(body.Reasoning, body.Effort),
			Isolation:        body.Isolation,
			ConfirmExhausted: body.ConfirmExhausted,
			ConfirmRunning:   body.ConfirmRunning,
		})
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		WriteJSON(w, http.StatusCreated, launchActionJSON{
			ID:          res.Action.ID,
			ActionID:    res.Action.ID,
			Type:        res.Action.Type,
			State:       res.Action.State,
			ThreadID:    threadID,
			RequestedAt: res.Action.RequestedAt.UTC().Format(time.RFC3339Nano),
		})
		return
	}
	WriteError(w, r, rt.deps.Logger, fmt.Errorf("orchestration service not configured"))
}
