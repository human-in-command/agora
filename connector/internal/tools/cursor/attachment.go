package cursor

// Attaching a cursor-agent spawn to its Cursor conversation. The connector
// declares the session before the first turn under a provisional key, the job
// (`cursor-<timestamp>-<n>`), which it passes to the turn in AGORA_CURSOR_JOB. The
// conversation's session_id, which is used for resumes (`--resume`), arrives
// through two paths:
//
//   - the JSON result of the turn, at its end (it is authoritative);
//   - the sessionStart hook that the 2026.10.01 CLI fires in `-p`, from the
//     start of the turn: the hook shim (`agora cale cursor-ide demarrer`, another
//     process) notes its `conversation_id` in a per-job file, which the adapter
//     reads back. The first noted wins: a cursor-agent started INSIDE the turn
//     inherits the job.

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"agora/connector/internal/machine"
	"agora/connector/internal/state"
)

// jobRe: a cursor-agent spawn job.
var jobRe = regexp.MustCompile(`^cursor-[0-9]{1,20}-[0-9]{1,10}$`)

// CursorAttachments: the directory of the conversations noted per job.
func CursorAttachments() string {
	return filepath.Join(machine.Expand(state.StateDir()), "cursor-agent-lancements")
}

// noteAttachment: the job's conversation, if none is already. Returns false
// if a conversation was already noted.
func noteAttachment(folder, job, conv string) (bool, error) {
	if !jobRe.MatchString(job) || !ConversationRe.MatchString(conv) {
		return false, errors.New("unreadable job or conversation")
	}
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return false, err
	}
	f, err := os.OpenFile(filepath.Join(folder, job), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	_, err = f.WriteString(conv + "\n")
	if e := f.Close(); err == nil {
		err = e
	}
	return err == nil, err
}

// readAttachment: the conversation noted for the job ("": none).
func readAttachment(folder, job string) string {
	if folder == "" || !jobRe.MatchString(job) {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(folder, job))
	if err != nil {
		return ""
	}
	if c := strings.TrimSpace(string(b)); ConversationRe.MatchString(c) {
		return c
	}
	return ""
}

// forgetAttachment: the job's note erased (attached, or ended).
func forgetAttachment(folder, job string) {
	if folder != "" && jobRe.MatchString(job) {
		_ = os.Remove(filepath.Join(folder, job))
	}
}
