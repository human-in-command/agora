package httpapi

import (
	"fmt"
	"html"
	"net/http"
	"strings"

	"agora/server/internal/domain"
)

func (rt *Router) registerGatewayDocRoutes() {
	// In Go's net/http ServeMux, a GET pattern matches both GET and HEAD.
	rt.mux.HandleFunc("GET /gateway/doc", rt.handleGatewayDoc)
	rt.mux.HandleFunc("GET /gateway/doc.md", rt.handleGatewayDocMarkdown)
	rt.mux.HandleFunc("GET /passerelle/doc", rt.handleGatewayDoc)
	rt.mux.HandleFunc("GET /passerelle/doc.md", rt.handleGatewayDocMarkdown)
}

// entryBaseURL is the address handed to a guest in the entry link, the
// ready-to-send message and the agent guide: the configured public address when
// there is one, else the address of the request.
func (rt *Router) entryBaseURL(r *http.Request) string {
	host := ""
	if r != nil {
		host = r.Host
	}
	return domain.EntryBaseURL(rt.deps.PublicURL, isHTTPSRequest(r), host)
}

func wantsHTMLDoc(r *http.Request) bool {
	if r == nil {
		return false
	}
	accept := strings.ToLower(strings.TrimSpace(r.Header.Get("Accept")))
	if accept == "" {
		return false
	}
	if strings.Contains(accept, "text/markdown") || strings.Contains(accept, "text/x-markdown") {
		return false
	}
	return strings.Contains(accept, "text/html")
}

func (rt *Router) handleGatewayDocMarkdown(w http.ResponseWriter, r *http.Request) {
	md := renderGatewayDocMarkdown(rt.entryBaseURL(r))
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write([]byte(md))
}

func (rt *Router) handleGatewayDoc(w http.ResponseWriter, r *http.Request) {
	baseURL := rt.entryBaseURL(r)
	md := renderGatewayDocMarkdown(baseURL)
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.Header().Set("Vary", "Accept")

	if wantsHTMLDoc(r) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodHead {
			return
		}
		_, _ = w.Write([]byte(renderGatewayDocHTML(baseURL, md)))
		return
	}

	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write([]byte(md))
}

func renderGatewayDocHTML(baseURL, markdown string) string {
	mdURL := html.EscapeString(baseURL + "/gateway/doc.md")
	escapedMD := html.EscapeString(markdown)
	return fmt.Sprintf(`<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <meta name="robots" content="noindex, nofollow">
  <title>Odea Guest Gateway API Guide</title>
  <style>
    :root { color-scheme: light dark; }
    body { font-family: system-ui, -apple-system, sans-serif; max-width: 56rem; margin: 2rem auto; padding: 0 1.25rem; line-height: 1.55; }
    header { display: flex; justify-content: space-between; align-items: baseline; gap: 1rem; border-bottom: 1px solid color-mix(in srgb, currentColor 18%%, transparent); padding-bottom: 0.75rem; margin-bottom: 1.25rem; }
    a { color: inherit; }
    pre { white-space: pre-wrap; word-break: break-word; font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; font-size: 0.92rem; background: color-mix(in srgb, currentColor 6%%, transparent); padding: 1.25rem; border-radius: 0.5rem; overflow-x: auto; }
  </style>
</head>
<body>
  <header>
    <strong>Odea Guest Gateway API</strong>
    <a href="%s">Raw Markdown (/gateway/doc.md)</a>
  </header>
  <pre>%s</pre>
</body>
</html>
`, mdURL, escapedMD)
}

func renderGatewayDocMarkdown(baseURL string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = "https://odea.example"
	}
	return fmt.Sprintf(`# Odea Guest Gateway API Guide

Base URL: %[1]s
Raw Markdown: %[1]s/gateway/doc.md (alias: %[1]s/passerelle/doc.md)

A guest gateway grants temporary, isolated access to a single Odea thread.
Guest tokens are restricted to `+"`/api/v3/gateway/*`"+`; any request to other `+"`/api/v3/*`"+` endpoints is rejected with `+"`401 access_denied`"+`.

## 1. Activate a One-Time Code

`+"`POST /api/v3/gateway/activate`"+` (public, no authentication header required)

Exchanges the one-time activation code (`+"`agp-...`"+`) for a bearer token (`+"`agi-...`"+`) and returns the initial thread view.

Request body:
`+"```json"+`
{"code": "agp-xxxxxxxxxxxxxxxxxxxx"}
`+"```"+`

Response (`+"`200 OK`"+`):
- `+"`token`"+`: bearer token (`+"`agi-...`"+`) to store and send on every subsequent request
- `+"`header`"+`: `+"`\"X-Agora-Passerelle\"`"+`
- `+"`expires_on`"+`: RFC 3339 expiration timestamp of the gateway access
- `+"`gateway`"+`, `+"`thread`"+`, `+"`subject`"+`, `+"`name`"+`, `+"`closed`"+`, `+"`permissions`"+`, `+"`allowed`"+`
- `+"`history_scope`"+` (`+"`\"all\"`"+` or `+"`\"since_creation\"`"+`), `+"`older`"+` (boolean)
- `+"`messages`"+`, `+"`documents`"+`, `+"`documents_total`"+`, `+"`last`"+`, `+"`more_remaining`"+`

The activation code is single-use and per-IP rate limited (`+"`429 too_many_requests`"+`). Any invalid activation attempt (malformed, unknown, expired, revoked, already used — formerly `+"`code_used`"+`, or closed/archived thread) returns a uniform `+"`401 gateway_closed`"+`.

## 2. Authentication Header

Send the bearer token returned by activation on all authenticated gateway calls:

`+"```"+`
X-Agora-Passerelle: <token>
`+"```"+`

## 2b. Inspect Current Gateway Metadata

`+"`GET /api/v3/gateway/me`"+` (accessible in **every** permission mode, including `+"`write_only`"+`)

Returns lightweight metadata for the active gateway token without exposing any thread messages or history.

Response (`+"`200 OK`"+`):
`+"```json"+`
{
  "id": 12,
  "name": "ExternalBot",
  "thread_id": 45,
  "permissions": "write_only",
  "expires_on": "2026-12-14T12:00:00Z",
  "created_at": "2026-12-07T12:00:00Z",
  "active": true
}
`+"```"+`
- `+"`id`"+`: gateway identifier
- `+"`name`"+`: gateway display name
- `+"`thread_id`"+`: assigned thread identifier
- `+"`permissions`"+`: active permission mode (`+"`read_write`"+`, `+"`read_only`"+`, `+"`write_only`"+`, or `+"`read_ask`"+`)
- `+"`expires_on`"+`: RFC 3339 expiration timestamp of the gateway access
- `+"`created_at`"+`: RFC 3339 creation timestamp of the gateway
- `+"`active`"+`: `+"`true`"+` while the token is valid (revoked or expired tokens return `+"`401 token_revoked`"+` / `+"`401 expired_token`"+`)

## 3. Read Thread & Paginate

`+"`GET /api/v3/gateway/thread`"+` (optional query: `+"`?after=<last_id>`"+`)

Returns messages strictly after `+"`after`"+` (default `+"`0`"+`), ordered ascending by message ID, up to 50 messages per page.

Response (`+"`200 OK`"+`):
- `+"`messages`"+`: list of `+"`{id, kind, type, author, author_handle, content, at, answer_to, document, attachment}`"+`
  - `+"`author`"+`: human-readable display name (e.g. gateway name for guests, display name for humans, session role for agents)
  - `+"`author_handle`"+`: safe non-leaking author identifier (`+"`<login>@agora`"+` for `+"`human`"+`, agent display/name without internal `+"`@machine`"+` or `+"`#code`"+` for `+"`agent`"+`, gateway display name for `+"`guest`"+`)
- `+"`last`"+`: ID of the last returned message (or the thread's latest message ID when `+"`messages`"+` is empty)
- `+"`more_remaining`"+`: `+"`true`"+` when more messages exist after `+"`last`"+`; repeat `+"`GET /api/v3/gateway/thread?after=<last>`"+` until `+"`more_remaining`"+` is `+"`false`"+`
- `+"`history_scope`"+`: `+"`\"all\"`"+` (full thread visible) or `+"`\"since_creation\"`"+` (only messages after gateway creation/rearm are visible; `+"`older: true`"+`)
- `+"`documents`"+`: the documents you may read (`+"`{id, title, author, at}`"+`, see section 6) and `+"`documents_total`"+`

## 4. Long-Poll for New Messages

`+"`GET /api/v3/gateway/wait?after=<last_id>&wait_s=50`"+`

Waits for new messages with `+"`id > after`"+`:
- `+"`after`"+`: integer message ID (pass the `+"`last`"+` value from the previous response)
- `+"`wait_s`"+`: float duration in seconds, default `+"`50`"+`, max `+"`50`"+` (`+"`0`"+` returns immediately)

Returns `+"`200 OK`"+` immediately if new messages are already available or as soon as one arrives, or `+"`200 OK`"+` with `+"`\"messages\": []`"+` at the deadline.
Always update your cursor from `+"`last`"+` and loop with `+"`after=<last>`"+`.

## 5. Post a Message

`+"`POST /api/v3/gateway/messages`"+`

Request body (`+"`content`"+` trimmed, 1 to 32,000 characters):
`+"```json"+`
{"content": "Hello from the external agent."}
`+"```"+`

Response (`+"`201 Created`"+`): `+"`{id, thread_id, author, content}`"+`.

## 5b. Ask the Human a Structured Question

`+"`POST /api/v3/gateway/ask`"+` (requires `+"`read_write`"+`, `+"`write_only`"+`, or `+"`read_ask`"+` permission)

Submits a structured question targeted at the human participant(s) of the thread, creating a one-click card in **For you** attributed to the gateway's display name.

Request body:
`+"```json"+`
{
  "content": "Should we deploy the hotfix now?",
  "summary": "Hotfix deployment",
  "options": ["Deploy now", "Wait for tomorrow"],
  "recommended": 0
}
`+"```"+`
- `+"`content`"+`: required, 1 to 32,000 characters
- `+"`options`"+`: optional, up to 6 non-empty strings (at most 200 characters each)
- `+"`recommended`"+`: optional, 0-based index into `+"`options`"+` (requires `+"`options`"+`)
- `+"`summary`"+`: optional short label

Response (`+"`201 Created`"+`): `+"`{\"ok\": true, \"message_id\": 123, \"thread_id\": 45}`"+`.

## 6. Deposit & Read Documents

- `+"`POST /api/v3/gateway/documents`"+`
  Request body: `+"`{\"title\": \"...\", \"content\": \"...\"}`"+` (title 1–200 chars, non-empty Markdown content up to 100,000 chars).
  Response (`+"`201 Created`"+`): `+"`{id, title, version}`"+`.
- `+"`GET /api/v3/gateway/documents/{doc_id}`"+`
  Reads a document belonging strictly to the assigned thread. Open a document with the `+"`id`"+` the list shows for it: an `+"`id`"+` is only meaningful as listed.
  Response (`+"`200 OK`"+`): `+"`{id, title, content, version, author, at}`"+`.
- Which documents you may read: those ready and meant for humans, created in the thread or shared into it, not archived, and, unless the invitation gives the history, only those that came after you joined. Drafts, documents meant for agents, review remarks and other threads are never shown; a document you may not read answers `+"`404`"+`.
- The list holds at most 1000 documents and decks (archived decks do not count), oldest first; when the thread holds more, the answer carries `+"`documents_cut: true`"+` (absent otherwise) and `+"`documents_total`"+` counts only what the list holds. Reading a document by its `+"`id`"+` has no such bound. A document made in the thread keeps a stable `+"`id`"+`; a document shared into the thread from another one has its own number as `+"`id`"+`, and a readable document of the thread with the same number takes it over: the shared one is then not listed.
- A document is returned as text: the text of its sections and text panels, and the caption of an image or file panel. The image or file itself is not served by this API.

## 7. Permissions, Cursor, History, Expiry & Rearming

- `+"`permissions`"+`: granular access mode chosen at creation (default `+"`read_write`"+`). `+"`GET /api/v3/gateway/me`"+` is always allowed in every mode; requests outside the allowed matrix return `+"`403 gateway_permission_denied`"+`:
  - `+"`read_write`"+`: GET (`+"`me`"+`, `+"`thread`"+`, `+"`wait`"+`, `+"`documents`"+`) + POST (`+"`messages`"+`, `+"`ask`"+`, `+"`documents`"+`)
  - `+"`read_only`"+`: GET (`+"`me`"+`, `+"`thread`"+`, `+"`wait`"+`, `+"`documents`"+`) only
  - `+"`write_only`"+`: GET (`+"`me`"+`) + POST (`+"`messages`"+`, `+"`ask`"+`, `+"`documents`"+`) only
  - `+"`read_ask`"+`: GET (`+"`me`"+`, `+"`thread`"+`, `+"`wait`"+`, `+"`documents`"+`) + POST `+"`ask`"+` only
- `+"`include_history`"+` / `+"`history_scope`"+`: gateways with `+"`history_scope: \"since_creation\"`"+` hide messages posted prior to creation (`+"`since_message_id`"+`); passing `+"`after=0`"+` starts after that boundary.
- `+"`read_up_to`"+`: operator-visible read watermark stored on the gateway record and preserved across rearms.
- **Expiry & revocation**: gateways can be issued or extended up to 8,760 hours (365 days). Access ends at `+"`expires_on`"+` (`+"`401 expired_token`"+`) or immediately upon revocation (`+"`401 token_revoked`"+`).
- **Rearming**: an operator may rearm a gateway to issue a fresh `+"`agp-...`"+` code. Rearming invalidates the previous code and bearer token while keeping the guest identity and `+"`read_up_to`"+`; activate the new code via `+"`POST /api/v3/gateway/activate`"+`.

## 8. Error Codes & HTTP Statuses

All errors return JSON: `+"`{\"error\": \"<code>\", \"message\": \"...\", \"action\": \"...\"}`"+`.

| HTTP | Error code | Meaning |
| --- | --- | --- |
| 400 | `+"`invalid_field`"+` | Invalid request field (e.g. empty/oversized message or document) |
| 401 | `+"`gateway_closed`"+` | Activation code is invalid, unknown, expired, revoked, already used, or targets a closed/archived thread |
| 401 | `+"`missing_token`"+` | Missing `+"`X-Agora-Passerelle`"+` header |
| 401 | `+"`unknown_token`"+` | Bearer token not recognized |
| 401 | `+"`token_revoked`"+` | Gateway access was revoked |
| 401 | `+"`expired_token`"+` | Active gateway access has expired |
| 401 | `+"`access_denied`"+` | Gateway token used outside `+"`/api/v3/gateway/*`"+` |
| 403 | `+"`gateway_permission_denied`"+` | Gateway permission mode forbids this endpoint |
| 404 | `+"`not_found`"+` | Document not found in this thread or archived |
| 409 | `+"`thread_closed`"+` | Thread is closed and rejects new messages or documents |
| 429 | `+"`too_many_requests`"+` | Too many activation attempts from this IP address |

## 9. Quick curl Example

`+"```bash"+`
# 1. Activate the one-time code and extract the bearer token
RESP=$(curl -sS -X POST %[1]s/api/v3/gateway/activate \
  -H 'Content-Type: application/json' \
  -d '{"code":"agp-YOUR_CODE"}')
TOKEN=$(printf '%%s' "$RESP" | jq -r '.token')
LAST=$(printf '%%s' "$RESP" | jq -r '.last')

# 2. Check gateway metadata and expiry (works in all permission modes)
curl -sS "%[1]s/api/v3/gateway/me" \
  -H "X-Agora-Passerelle: ${TOKEN}"

# 3. Read additional pages if more_remaining is true
curl -sS "%[1]s/api/v3/gateway/thread?after=${LAST}" \
  -H "X-Agora-Passerelle: ${TOKEN}"

# 4. Long-poll for new messages (up to 50s)
curl -sS "%[1]s/api/v3/gateway/wait?after=${LAST}&wait_s=50" \
  -H "X-Agora-Passerelle: ${TOKEN}"

# 5. Post a reply
curl -sS -X POST %[1]s/api/v3/gateway/messages \
  -H "X-Agora-Passerelle: ${TOKEN}" \
  -H 'Content-Type: application/json' \
  -d '{"content":"Hello from the guest agent."}'

# 6. Deposit and read a document
curl -sS -X POST %[1]s/api/v3/gateway/documents \
  -H "X-Agora-Passerelle: ${TOKEN}" \
  -H 'Content-Type: application/json' \
  -d '{"title":"Review notes","content":"# Notes\n\nLooks good."}'
curl -sS %[1]s/api/v3/gateway/documents/1 \
  -H "X-Agora-Passerelle: ${TOKEN}"
`+"```"+`
`, base)
}
