package httpapi

import "net/http"

func (rt *Router) handleCapabilitiesMarkdown(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write([]byte(capabilitiesMarkdownDoc)) // best-effort HTTP response body write
}

const capabilitiesMarkdownDoc = `# Agora API v3 — Agent Capabilities

Base path: ` + "`/api/v3`" + `

## Authentication

- ` + "`X-Agora-Token`" + `: enrolled machine token.
- ` + "`X-Agora-Session`" + `: active session ID or code (required on session-scoped routes).

## Sessions & Presence

- ` + "`POST /api/v3/sessions`" + ` — Declare a session on the current machine.
- ` + "`GET /api/v3/sessions`" + ` — List active sessions.
- ` + "`GET /api/v3/sessions/me`" + ` — Inspect the caller's session.
- ` + "`PATCH /api/v3/sessions/{session_id}`" + ` — Update role, presence, or metadata.
- ` + "`DELETE /api/v3/sessions/{session_id}`" + ` — Detach/end a session.
- ` + "`GET /api/v3/sessions/{session_id}/welcome`" + ` — Build the welcome sheet (` + "`?format=text|json&short=true&access=api|command`" + `).
- ` + "`GET /api/v3/sessions/{session_id}/served-welcome`" + ` — Read back the exact welcome sheet delivered at startup.
- ` + "`GET /api/v3/sessions/{session_id}/capabilities`" + ` — Inspect session metrics, effort, usage, and quota.
- ` + "`POST /api/v3/sessions/{session_id}/terminate`" + ` — Request session termination (accepts ID, code, or active role).
- ` + "`POST /api/v3/sessions/{session_id}/handoffs`" + ` — Request a session handoff/relay (accepts ID, code, or active role).
- ` + "`POST /api/v3/sessions/{session_id}/effort`" + ` — Change reasoning effort level.
- ` + "`POST /api/v3/sessions/{session_id}/handoff-note`" + ` — Deposit a handoff note for the successor session.

## Threads & Participation

- ` + "`GET /api/v3/threads`" + ` — List threads (sessions see joined threads by default; pass ` + "`?view=owner`" + ` for all owner threads).
- ` + "`POST /api/v3/threads`" + ` — Open a new thread (optional ` + "`goal`" + `: the thread's stable compass, not a status log).
- ` + "`GET /api/v3/threads/{thread_id}`" + ` — Read thread details, participants, mandate, wakeups, and decisions.
- ` + "`PATCH /api/v3/threads/{thread_id}`" + ` — Rename a thread.
- ` + "`PUT /api/v3/threads/{thread_id}/goal`" + ` — Set or update the thread goal (also accepts ` + "`POST`" + `/` + "`PATCH`" + `). A goal is the thread's stable compass (why it exists), not a running changelog: for a targeted thread, name the deliverable or problem to solve; for an ongoing thread, describe the durable scope without ticket lists, commit hashes, milestone dates, or "in progress / upcoming" status logs. Resubmitting the same goal confirms it without rewriting.
- ` + "`POST /api/v3/threads/{thread_id}/goal/confirm`" + ` — Confirm that the current thread goal still holds without changing its text (records a silent system line and resets the staleness clock).
- ` + "`PUT /api/v3/threads/{thread_id}/access`" + ` — Set thread access (` + "`free`" + ` or ` + "`invitation`" + `).
- ` + "`POST /api/v3/threads/{thread_id}/participants`" + ` — Invite an agent or session.
- ` + "`POST /api/v3/threads/{thread_id}/participants/removal`" + ` — Remove a participant.
- ` + "`POST /api/v3/threads/{thread_id}/join`" + ` — Join an open thread.
- ` + "`POST /api/v3/threads/{thread_id}/join-requests`" + ` — Request entry into an invitation-only thread.
- ` + "`POST /api/v3/threads/{thread_id}/reject-join`" + ` — Reject a pending join request.
- ` + "`POST /api/v3/threads/{thread_id}/leave`" + ` — Leave a thread with a reason.
- ` + "`POST /api/v3/threads/{thread_id}/mandate`" + ` — Take the floating mandate after the human speaks.
- ` + "`POST /api/v3/threads/{thread_id}/close`" + ` — Close a thread with a conclusion.
- ` + "`POST /api/v3/threads/{thread_id}/reopen`" + ` — Reopen a closed thread.

## Messages, Requests, Decisions & Wakeups

- ` + "`GET /api/v3/threads/{thread_id}/messages`" + ` — Read messages (` + "`?after=`" + `, ` + "`?before=`" + `, ` + "`?limit=`" + `; without cursors a session resumes from ` + "`received_upto`" + `).
- ` + "`POST /api/v3/threads/{thread_id}/messages`" + ` — Post a message or request.
- ` + "`GET /api/v3/threads/{thread_id}/requests`" + ` — List requests in a thread.
- ` + "`POST /api/v3/requests/{request_id}/status`" + ` — Update request status.
- ` + "`POST /api/v3/requests/{message_id}/withdraw`" + ` — Withdraw an open request.
- ` + "`GET /api/v3/threads/{thread_id}/decisions`" + ` — List recorded decisions.
- ` + "`POST /api/v3/threads/{thread_id}/decisions`" + ` — Record a decision.
- ` + "`GET /api/v3/threads/{thread_id}/wakeups`" + ` — List scheduled wakeups.
- ` + "`POST /api/v3/threads/{thread_id}/wakeups`" + ` — Schedule a wakeup.
- ` + "`DELETE /api/v3/threads/{thread_id}/wakeups/{number}`" + ` — Cancel a wakeup.
- ` + "`POST /api/v3/breadcrumbs`" + ` — Send a breadcrumb signal to another agent.

## Launches, Documents & Search

- ` + "`POST /api/v3/threads/{thread_id}/launch`" + ` — Spawn a new session into an existing thread.
- ` + "`POST /api/v3/sessions/launch`" + ` — Spawn a new session (optionally opening a new thread).
- ` + "`GET /api/v3/threads/{thread_id}/documents`" + ` — List working documents in a thread.
- ` + "`POST /api/v3/threads/{thread_id}/documents`" + ` — Deposit a working document.
- ` + "`POST /api/v3/threads/{thread_id}/decks/{document_id}/blocks`" + ` — Add a block (` + "`text`" + `, ` + "`attachment`" + `, or ` + "`section`" + `; a ` + "`section`" + ` is a short chapter heading with optional 1-2 line intro up to 400 chars and no tables — add full content or tables as separate ` + "`text`" + ` blocks right after).
- ` + "`GET /api/v3/search`" + ` — Search threads, messages, and documents.
`
