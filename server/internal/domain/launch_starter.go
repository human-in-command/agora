package domain

import (
	"encoding/json"
	"fmt"
	"strings"

	"agora/shared/apiv3"
)

// StarterMode is the sub-capability a connector lists on its launch capability when it can
// prepare the starter folder: the folder a newcomer's first thread works in, when they have
// no project yet. It is read from the installation's declaration, never inferred from a name.
const StarterMode = "starter"

// StarterLaunchRequest is what a launch that asks for the starter folder says about itself.
type StarterLaunchRequest struct {
	// FromInterface: asked by the person through the interface, not by an agent session.
	FromInterface bool
	// NewThread: the launch opens the thread it runs in.
	NewThread bool
	// ThreadID, Repo, CWD: an existing thread, a project or a folder named by the launch.
	ThreadID int64
	Repo     string
	CWD      string
	// GuideActive: the person is still being guided, no agent has replied to them yet.
	GuideActive bool
}

// CheckStarterLaunch decides whether a launch may ask for the starter folder. Only the person,
// from the interface, for the thread that opens with the launch, while the newcomer guide is
// still shown, and without naming a project or a folder: any other launch without a project
// keeps being refused as before.
func CheckStarterLaunch(r StarterLaunchRequest) *Refusal {
	switch {
	case !r.FromInterface:
		return Forbidden(apiv3.CodeHumanOnly,
			"The starter folder is only for the first question of a person, from the interface.",
			"Launch the session in an approved project.")
	case strings.TrimSpace(r.Repo) != "" || strings.TrimSpace(r.CWD) != "" || r.ThreadID > 0 || !r.NewThread:
		return InvalidInput(apiv3.CodeInvalidField,
			"The starter folder is asked alone, for a new thread: not together with a project, a folder or an existing thread.",
			"Omit repository, folder and thread_id, and give new_thread.",
			apiv3.FieldProblem{Name: "starter", Problem: "cannot be combined with a project, a folder or an existing thread"})
	case !r.GuideActive:
		return Conflict(apiv3.CodeInvalidField,
			"The starter folder is only offered until an agent has replied to you once.",
			"Launch the session in an approved project from the New thread screen.")
	}
	return nil
}

// InstallationOffersStarter reads an installation's declared capabilities: its launch lists
// the starter mode.
func InstallationOffersStarter(rawCaps []byte) bool {
	if len(rawCaps) == 0 {
		return false
	}
	var doc struct {
		Present map[string]struct {
			Modes []string `json:"modes"`
		} `json:"present"`
	}
	if json.Unmarshal(rawCaps, &doc) != nil {
		return false
	}
	for _, m := range doc.Present[SpawnCapabilityKey].Modes {
		if m == StarterMode {
			return true
		}
	}
	return false
}

// StarterUnavailableRefusal: the connector of the machine cannot prepare the starter folder
// (too old to know it, or git is missing). The interface writes the sentence from the code.
func StarterUnavailableRefusal(machine, tool string) *Refusal {
	ref := Conflict(apiv3.CodeStarterUnavailable,
		fmt.Sprintf("The connector of machine %q cannot prepare a starter folder for %q.", machine, tool),
		"Update the Odea connector on that machine and check that git is installed, or launch the session in an approved project.")
	ref.Details = map[string]any{
		"reason_code": string(apiv3.CodeStarterUnavailable),
		"tool":        tool,
		"machine":     machine,
	}
	return ref
}
