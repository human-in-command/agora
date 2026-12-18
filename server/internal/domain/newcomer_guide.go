package domain

import (
	"strings"

	"agora/shared/apiv3"
)

// The three steps of the newcomer guide shown on For You, in order.
const (
	GuideStepConnect = "connect"
	GuideStepAgent   = "agent"
	GuideStepAsk     = "ask"
)

// The state of one step: a step is done, the one to do now, or waiting for the previous.
const (
	GuideDone    = "done"
	GuideCurrent = "current"
	GuideTodo    = "todo"
)

// The state of a tool found on a machine, as the guide offers it.
const (
	// GuideToolReady: the owner approved it ("Use" was pressed).
	GuideToolReady = "ready"
	// GuideToolFound: detected, waiting for the owner's approval.
	GuideToolFound = "found"
)

// NewcomerTool is a tool installed on a machine of the person, with the owner's decision
// ("confirmed", "excluded", or "" while none was taken) and whether the machine declared it
// absent.
type NewcomerTool struct {
	Tool     string
	Version  string
	Decision string
	Absent   bool
	// SpawnMissing: the installation lists the spawn capability under `missing`;
	// SpawnReason is the reason it gave and SpawnKind the kind it declared, if any.
	SpawnMissing bool
	SpawnReason  string
	SpawnKind    string
}

// cannotSpawn: the tool is absent from the spawn capability for good, as an IDE is (its
// adapter does not implement launching). A tool awaiting its owner's approval, or excluded,
// is also listed as missing the capability, but for now only: it stays offered.
func (t NewcomerTool) cannotSpawn() bool {
	if !t.SpawnMissing {
		return false
	}
	kind := apiv3.NormalizeCapabilityAbsenceKind(t.SpawnKind)
	if kind == "" {
		kind = InferMissingCapabilityKind(t.SpawnReason)
	}
	return kind == apiv3.CapabilityUnsupported
}

// NewcomerMachine is a machine of the person and its tools.
type NewcomerMachine struct {
	ID    int64
	Name  string
	Tools []NewcomerTool
}

// SpawnCapabilityKey is the key an installation lists under `missing` in its capabilities
// when its adapter cannot start a session.
const SpawnCapabilityKey = "agora/host.session.spawn"

// NewcomerFacts is what the store knows about the person; the guide is decided from it.
type NewcomerFacts struct {
	Machines []NewcomerMachine
	// AgentReplied: an agent has already written in a thread the person reads.
	AgentReplied bool
}

// GuideStep is one step and its state.
type GuideStep struct {
	ID    string `json:"id"`
	State string `json:"state"`
}

// GuideAgent is a tool found on one of the person's machines.
type GuideAgent struct {
	MachineID int64  `json:"machine_id"`
	Machine   string `json:"machine"`
	Tool      string `json:"tool"`
	Name      string `json:"name"`
	Version   string `json:"version,omitempty"`
	State     string `json:"state"`
}

// GuideTool is a tool to install, from the catalog.
type GuideTool struct {
	Tool    string            `json:"tool"`
	Name    string            `json:"name"`
	Install map[string]string `json:"install"`
	DocURL  string            `json:"doc_url"`
}

// GuideTarget is the agent the first question goes to.
type GuideTarget struct {
	Machine string `json:"machine"`
	Tool    string `json:"tool"`
	Name    string `json:"name"`
}

// NewcomerGuide is the state of the three steps. Its absence means the guide is over for
// good: an agent has replied.
type NewcomerGuide struct {
	Steps []GuideStep `json:"steps"`
	// Machine: the first machine of the person, "" before one is connected.
	Machine string `json:"machine"`
	// Agents: tools found on the machines, approved or not (step 2).
	Agents []GuideAgent `json:"agents"`
	// Recommended: the tool to install when none was found, the first of the catalog marked
	// free and without account; nil when none is marked or when tools were found.
	Recommended *GuideTool `json:"recommended"`
	// Others: the other catalog tools, behind a link; empty when tools were found.
	Others []GuideTool `json:"others"`
	// Ask: where the first question goes, once an agent is approved.
	Ask *GuideTarget `json:"ask"`
}

// BuildNewcomerGuide decides the three steps. It returns nil once an agent has replied.
// Step 1 is done when a machine exists, step 2 when one of its tools is approved, step 3
// is the current one after that; the first step not done is "current", the others after it
// "todo".
func BuildNewcomerGuide(f NewcomerFacts, catalog ToolCatalog) *NewcomerGuide {
	if f.AgentReplied {
		return nil
	}
	g := &NewcomerGuide{Agents: []GuideAgent{}, Others: []GuideTool{}}
	var ready *GuideAgent
	for _, m := range f.Machines {
		for _, t := range m.Tools {
			if t.Absent || t.cannotSpawn() || t.Decision == "excluded" {
				continue
			}
			name := t.Tool
			if e, ok := catalog.Entry(t.Tool); ok {
				name = e.Name
			}
			a := GuideAgent{MachineID: m.ID, Machine: m.Name, Tool: t.Tool, Name: name, Version: t.Version, State: GuideToolFound}
			if t.Decision == "confirmed" {
				a.State = GuideToolReady
			}
			g.Agents = append(g.Agents, a)
		}
	}
	for i := range g.Agents {
		if g.Agents[i].State == GuideToolReady {
			ready = &g.Agents[i]
			break
		}
	}
	connected := len(f.Machines) > 0
	if connected {
		g.Machine = f.Machines[0].Name
	}
	done := []bool{connected, ready != nil, false}
	current := true
	for i, id := range []string{GuideStepConnect, GuideStepAgent, GuideStepAsk} {
		state := GuideTodo
		switch {
		case done[i]:
			state = GuideDone
		case current:
			state = GuideCurrent
			current = false
		}
		g.Steps = append(g.Steps, GuideStep{ID: id, State: state})
	}
	if ready != nil {
		g.Ask = &GuideTarget{Machine: ready.Machine, Tool: ready.Tool, Name: ready.Name}
	}
	if connected && len(g.Agents) == 0 {
		g.Recommended, g.Others = splitCatalog(catalog)
	}
	return g
}

// splitCatalog separates the first tool marked free and without account from the rest.
func splitCatalog(catalog ToolCatalog) (*GuideTool, []GuideTool) {
	others := []GuideTool{}
	var rec *GuideTool
	for _, e := range catalog {
		t := GuideTool{Tool: e.Tool, Name: e.Name, Install: e.Install, DocURL: e.DocURL}
		if t.Install == nil {
			t.Install = map[string]string{}
		}
		if rec == nil && e.FreeNoAccount && strings.TrimSpace(e.Name) != "" {
			rec = &t
			continue
		}
		others = append(others, t)
	}
	return rec, others
}
