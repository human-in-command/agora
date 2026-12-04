package installation

// Permission of the cursor-agent CLI.
//
// An exception to the rule that forbids reading `~/.cursor/cli-config.json`
// (it carries `authInfo`, a token). The CLI, run with `-p`, approves no
// command outside `permissions.allow`: without `Shell(agora)`, each turn
// refuses `agora` ("Rejected", measured on a Linux server). The connector,
// for its part, still does not read this file — neither a turn, nor the
// `cursor` package. Only the installation does, and only for this:
//
//   - at installation, if cursor-agent is selected: merge `Shell(agora)` into `permissions.allow`;
//   - at uninstallation, or if it is not selected: remove this entry;
//   - nothing else is modified: the other fields (`authInfo` included) are copied over, in their order, and the file's permissions are kept;
//   - the content is never displayed (a message only carries the path and what was done).
//
// Trials only open temporary files, never the machine's `cli-config.json`.
// On Windows the file is `%USERPROFILE%\.cursor\cli-config.json`.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/tools/cursor"
)

// agoraShellPermission: the exact entry of `permissions.allow`. Another
// string (`Shell(agora-autre)`, a different case) is not ours.
const agoraShellPermission = "Shell(agora)"

var (
	errPermissionsNotObject = errors.New("`permissions` is not an object, nothing written")
	errAllowNotList         = errors.New("`permissions.allow` is not a list, nothing written")
	errRestNotIntact        = errors.New("a field other than permissions.allow would change, nothing written")
	errWriteAfterBackup     = errors.New("write failed after backup")
)

// CLIConfigPath: cursor-agent's `cli-config.json` for a home directory and
// a system (`windows`: backslashes, the folder is `%USERPROFILE%`).
func CLIConfigPath(home, goos string) string {
	if goos == "windows" {
		return strings.TrimRight(home, `\`) + `\.cursor\cli-config.json`
	}
	return filepath.Join(home, ".cursor", "cli-config.json")
}

func machineCLIConfigPath() (string, error) {
	h := home()
	if h == "" {
		return "", errors.New("home directory not found")
	}
	return CLIConfigPath(h, runtime.GOOS), nil
}

// MergeCLIPermission adds `Shell(agora)` to `permissions.allow` of
// `chemin`. Already present: the file is not rewritten. Missing: it is
// created (0600), with this single entry.
func MergeCLIPermission(path, backups string) (string, error) {
	return editCLIPermission(path, backups, true)
}

// RemoveCLIPermission removes `Shell(agora)` from `permissions.allow`. The
// other entries remain. Missing file: "" (nothing to say). Missing entry:
// one line, and nothing is written.
func RemoveCLIPermission(path, backups string) (string, error) {
	return editCLIPermission(path, backups, false)
}

// RemoveMachinePermission: the removal on the machine's cli-config.json.
func RemoveMachinePermission(backups string) (string, error) {
	path, err := machineCLIConfigPath()
	if err != nil {
		return "", err
	}
	return RemoveCLIPermission(path, backups)
}

// CLIPermissionState: "en place", "à poser", "absent" or "illisible", without
// any content of the file.
func CLIPermissionState(path string) string {
	root, exists, err := readCLIConfig(path)
	if err != nil {
		return "unreadable"
	}
	if !exists {
		return path + " missing"
	}
	if hasPermission(root) {
		return "in place"
	}
	return "to install"
}

// setCLIPermission: setting or removing, depending on whether cursor-agent
// is selected. The caller passes the result to permissionFollowUp.
func (in *installation) setCLIPermission(retained map[string]bool) (string, error) {
	path, err := machineCLIConfigPath()
	if err != nil {
		return "", err
	}
	if retained[cursor.AgentTool] {
		return MergeCLIPermission(path, in.c.Backups)
	}
	return RemoveCLIPermission(path, in.c.Backups)
}

// permissionFollowUp: what installation and uninstallation do with the result.
// An unreadable or malformed file does not stop the installation: a warning
// line, and we continue. Only a failed write after the backup is fatal
// (Refusal).
func permissionFollowUp(l string, err error) (line string, fatal error) {
	if err == nil {
		return l, nil
	}
	if errors.Is(err, errWriteAfterBackup) {
		return "", err
	}
	return fmt.Sprintf("permission %s: %s; add `Shell(agora)` manually", cursor.AgentTool, err.Error()), nil
}

// CLIPermissionStateLine: the line of the installation summary.
func CLIPermissionStateLine() string {
	path, err := machineCLIConfigPath()
	if err != nil {
		return "permission " + cursor.AgentTool + " : " + err.Error()
	}
	return "permission " + cursor.AgentTool + " : " + CLIPermissionState(path)
}

func editCLIPermission(path, backups string, put bool) (string, error) {
	root, exists, err := readCLIConfig(path)
	if err != nil {
		return "", err
	}
	if !exists && !put {
		return "", nil
	}
	othersBefore := fingerprintExcept(root, "permissions")
	existingPerm := root.Has("permissions")
	permOthersBefore := ""
	if existingPerm {
		if pyjson.Obj(root.Get("permissions")) == nil {
			return "", fmt.Errorf("%s : %w", path, errPermissionsNotObject)
		}
		permOthersBefore = fingerprintExcept(pyjson.Obj(root.Get("permissions")), "allow")
	}
	change, err := decidePermission(root, put)
	if err != nil {
		return "", fmt.Errorf("%s : %w", path, err)
	}
	if !change {
		if put {
			return fmt.Sprintf("permission %s: already in place (%s)", cursor.AgentTool, path), nil
		}
		return fmt.Sprintf("permission %s: nothing to remove (%s)", cursor.AgentTool, path), nil
	}
	if err := restIsIntact(root, othersBefore, permOthersBefore, existingPerm); err != nil {
		return "", fmt.Errorf("%s : %w", path, err)
	}
	mode := os.FileMode(0o600)
	if exists {
		st, err := os.Stat(path)
		if err != nil {
			return "", fmt.Errorf("%s : %w", path, err)
		}
		mode = st.Mode().Perm()
	}
	saved, err := writeCLIConfig(path, backups, exists, root, mode)
	if err != nil {
		return "", err
	}
	if err := rereadPermission(path, othersBefore, permOthersBefore, existingPerm, put); err != nil {
		return "", fmt.Errorf("%w : %v", errWriteAfterBackup, err)
	}
	what := "Shell(agora) added"
	if !put {
		what = "Shell(agora) removed"
	}
	l := fmt.Sprintf("permission %s: %s (%s)", cursor.AgentTool, what, path)
	if saved != "" {
		l += ", backup " + saved
	}
	return l, nil
}

// decidePermission modifies `racine` in memory. `change` is false when the
// entry is already in the wanted state: the caller then writes nothing.
func decidePermission(root *pyjson.Object, put bool) (bool, error) {
	missingPerm := !root.Has("permissions")
	var perm *pyjson.Object
	if !missingPerm {
		perm = pyjson.Obj(root.Get("permissions"))
		if perm == nil {
			return false, errPermissionsNotObject
		}
	}
	var allow []any
	allowAbsent := missingPerm || !perm.Has("allow")
	if !allowAbsent {
		l, ok := perm.Get("allow").([]any)
		if !ok {
			return false, errAllowNotList
		}
		allow = l
	}
	if put {
		if isIn(allow) {
			return false, nil
		}
		allow = append(append([]any{}, allow...), agoraShellPermission)
	} else {
		guard, found := removeFrom(allow)
		if !found {
			return false, nil
		}
		allow = guard
	}
	if missingPerm {
		perm = pyjson.New()
		root.Set("permissions", perm)
	}
	if allow == nil {
		allow = []any{}
	}
	perm.Set("allow", allow)
	return true, nil
}

func hasPermission(root *pyjson.Object) bool {
	perm := pyjson.Obj(root.Get("permissions"))
	if perm == nil {
		return false
	}
	l, ok := perm.Get("allow").([]any)
	return ok && isIn(l)
}

func isIn(allow []any) bool {
	for _, x := range allow {
		if s, ok := x.(string); ok && s == agoraShellPermission {
			return true
		}
	}
	return false
}

func removeFrom(allow []any) ([]any, bool) {
	var guard []any
	found := false
	for _, x := range allow {
		if s, ok := x.(string); ok && s == agoraShellPermission {
			found = true
			continue
		}
		guard = append(guard, x)
	}
	if guard == nil {
		guard = []any{}
	}
	return guard, found
}

func restIsIntact(root *pyjson.Object, othersBefore, permOthersBefore string, existingPerm bool) error {
	if fingerprintExcept(root, "permissions") != othersBefore {
		return errRestNotIntact
	}
	perm := pyjson.Obj(root.Get("permissions"))
	if perm == nil {
		return errRestNotIntact
	}
	if existingPerm {
		if fingerprintExcept(perm, "allow") != permOthersBefore {
			return errRestNotIntact
		}
		return nil
	}
	if perm.Len() != 1 || !perm.Has("allow") {
		return errRestNotIntact
	}
	return nil
}

func rereadPermission(path, othersBefore, permOthersBefore string, existingPerm, put bool) error {
	root, exists, err := readCLIConfig(path)
	if err != nil || !exists {
		return fmt.Errorf("%s re-read after write: cannot read", path)
	}
	if err := restIsIntact(root, othersBefore, permOthersBefore, existingPerm); err != nil {
		return fmt.Errorf("%s re-read after write: %w", path, err)
	}
	if put && !hasPermission(root) {
		return fmt.Errorf("%s re-read after write: Shell(agora) is missing", path)
	}
	if !put && hasPermission(root) {
		return fmt.Errorf("%s re-read after write: Shell(agora) is still present", path)
	}
	return nil
}

func readCLIConfig(path string) (*pyjson.Object, bool, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return pyjson.New(), false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("%s : %w", path, err)
	}
	if strings.TrimSpace(string(b)) == "" {
		return pyjson.New(), true, nil
	}
	v, err := pyjson.Load(b)
	if err != nil || pyjson.Obj(v) == nil {
		// The parse error can quote the file: we do not return it.
		return nil, true, fmt.Errorf("%s unreadable, nothing written", path)
	}
	return pyjson.Obj(v), true, nil
}

func writeCLIConfig(path, backups string, exists bool, root *pyjson.Object, mode os.FileMode) (string, error) {
	body := []byte(pyjson.Dumps(root, 2) + "\n")
	saved := ""
	if exists {
		var err error
		saved, err = machine.Backup(path, backups)
		if err != nil {
			return "", fmt.Errorf("cannot back up %s (%v): nothing written", path, err)
		}
	}
	if err := machine.WriteAtomic(path, body, mode); err != nil {
		return "", fmt.Errorf("%w : %s", errWriteAfterBackup, path)
	}
	return saved, nil
}

// fingerprintExcept: the fields other than `sauf`, in their order. Used to check
// that only `allow` is rewritten, without ever being displayed.
func fingerprintExcept(o *pyjson.Object, except string) string {
	n := pyjson.New()
	if o != nil {
		for _, k := range o.Keys() {
			if k != except {
				n.Set(k, o.Get(k))
			}
		}
	}
	return pyjson.Dumps(n, -1)
}
