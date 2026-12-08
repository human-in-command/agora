package installation

// `agora desinstaller [--tout]`:
//  1. detach the served sessions (DELETE /api/v3/sessions/{id}, like `agora off`);
//  2. stop and remove the service;
//  3. remove our hooks (backup first), the minimal skill of an installation from before skills were dropped if it is intact, and the link;
//  4. delete ~/.agora except backups/ (--tout: it too).
//
// The token is not revoked by the machine: the user revokes the machine in
// the interface.

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"agora/connector/internal/api"
	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/state"
	"agora/connector/internal/tools"
)

// UninstallOptions: the arguments of `agora desinstaller`. `Machine`:
// injected at the assembly point (cmd/agora).
type UninstallOptions struct {
	All     bool
	Output  io.Writer
	Machine contract.Machine
}

// Uninstall: returns the exit code.
func Uninstall(o UninstallOptions) int {
	if o.Output == nil {
		o.Output = os.Stdout
	}
	say := func(format string, args ...any) { fmt.Fprintf(o.Output, format+"\n", args...) }
	c, err := state.Here()
	if err != nil {
		say("agora desinstaller : %v", err)
		return Refusal
	}
	say("Uninstalling Agora from this machine")
	for _, l := range detachSessions(c) {
		say("  %s", l)
	}
	saved := c.Backups
	if l, err := LocalService(o.Machine).Remove(saved); err != nil {
		say("  service : %v", err)
		return Refusal
	} else {
		say("  %s", l)
	}
	for _, out := range tools.All(o.Machine, pyjson.New(), nil) {
		h, ok := out.(contract.Hooks)
		if !ok {
			continue
		}
		l, err := h.Remove()
		if err != nil {
			say("  hooks %s : %v", out.ShortName(), err)
			return Refusal
		}
		if l != "" {
			say("  %s", l)
		}
	}
	// Remove Shell(agora). Unreadable or malformed file: warning, we
	// continue. Refusal only if the write fails after the backup.
	line, fatal := permissionFollowUp(RemoveMachinePermission(saved))
	if fatal != nil {
		say("  %s", fatal.Error())
		return Refusal
	}
	if line != "" {
		say("  %s", line)
	}
	// The minimal skill an installer used to set, if it is intact.
	for _, s := range toolSkills(tools.All(o.Machine, pyjson.New(), nil)) {
		if l, err := RemoveMinimalSkill(s.Folder); err != nil {
			say("  skill agora %s : %v", s.Label, err)
		} else if l != "" {
			say("  %s", l)
		}
	}
	if l, err := RemoveLink(o.Machine, c.Binary); err != nil {
		say("  link: %v", err)
	} else {
		say("  %s", l)
	}
	notes, err := emptyDir(c, o.All)
	for _, n := range notes {
		say("  %s", n)
	}
	if err != nil {
		say("  ~/.agora : %v", err)
		return Refusal
	}
	if o.All {
		say("  %s removed", c.Folder)
	} else {
		say("  %s removed, except %s", c.Folder, c.Backups)
	}
	say("Done. The token was not revoked: revoke this machine in Agora's Machines view if it will not return.")
	return OK
}

// detachSessions: DELETE /api/v3/sessions/{id} for each session of
// etat/livraisons.json, with the machine's token.
func detachSessions(c state.Paths) []string {
	token := ReadToken(c.ExistingToken())
	raw, err := os.ReadFile(c.Deliveries)
	if token == "" || err != nil {
		return []string{"sessions: no served session to detach"}
	}
	var e struct {
		Sessions []struct {
			SessionID int64 `json:"session_id"`
		} `json:"sessions"`
	}
	if json.Unmarshal(raw, &e) != nil || len(e.Sessions) == 0 {
		return []string{"sessions: no served session to detach"}
	}
	conf, _ := readConf(c.Config)
	url := DefaultURL
	if u, ok := conf.Get("url").(string); ok && u != "" {
		url = u
	}
	if url == "" {
		return []string{"sessions: Agora URL missing, detach skipped"}
	}
	cl := api.New(url, token)
	var out []string
	for _, s := range e.Sessions {
		if s.SessionID == 0 {
			continue
		}
		_, err := cl.Do("DELETE", fmt.Sprintf("/api/v3/sessions/%d", s.SessionID),
			map[string]any{"reason": "machine uninstalled (agora uninstall)"}, fmt.Sprint(s.SessionID))
		if err != nil {
			out = append(out, fmt.Sprintf("session %d: detach failed (%v)", s.SessionID, err))
		} else {
			out = append(out, fmt.Sprintf("session %d: detached", s.SessionID))
		}
	}
	return out
}

// emptyDir: ~/.agora deleted, except backups/ (unless --tout). On
// Windows, what cannot be erased (the running binary) is erased later
// (eraseLater); returns the lines to say.
func emptyDir(c state.Paths, all bool) ([]string, error) {
	var notes []string
	erase := func(p string) error {
		err := os.RemoveAll(p)
		if err == nil {
			return err
		}
		// eraseLater (build-tagged) does nothing outside Windows: the
		// original error `err` then remains the right one, without comparing
		// the system.
		l, err2 := eraseLater(p)
		if err2 != nil {
			return err
		}
		notes = append(notes, l)
		return nil
	}
	if all {
		return notes, erase(c.Folder)
	}
	entries, err := os.ReadDir(c.Folder)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		p := filepath.Join(c.Folder, e.Name())
		if p == c.Backups || p == filepath.Join(c.Folder, "backups") || p == filepath.Join(c.Folder, "sauvegardes") {
			continue
		}
		if err := erase(p); err != nil {
			return notes, err
		}
	}
	return notes, nil
}
