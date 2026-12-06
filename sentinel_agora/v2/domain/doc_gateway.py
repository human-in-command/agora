"""The guest documentation served by Agora: the inviter no longer sends the
whole text, only a short message with the code, the entry link and the link to
this doc.

The owner's rule: the served doc is **static and generic**: no code, no name,
no thread, nothing personal, neither in the page nor in its URL. The code
travels alone, through the inviter's private channel (Teams…). Only variable:
Agora's public address (`base`), so that the curl lines can be copied as they
are.

Pure: Markdown text, its HTML rendering (a closed subset, everything escaped),
and the short message "to send".
"""

from __future__ import annotations

import html
import re
from datetime import datetime, timezone
from zoneinfo import ZoneInfo

from .gateway import HEADER, link

PATH = "/passerelle/doc"
PATH_MD = "/passerelle/doc.md"


def link_doc(base: str) -> str:
    return base.rstrip("/") + PATH


def _paris_hour(iso: str) -> str:
    """« 21/11/2026 17:47 »: the expiry as the creator's card displays it."""
    try:
        d = datetime.fromisoformat(iso.replace("Z", "+00:00"))
        if d.tzinfo is None:
            d = d.replace(tzinfo=timezone.utc)
        return d.astimezone(ZoneInfo("Europe/Paris")).strftime("%d/%m/%Y %H:%M")
    except (ValueError, KeyError):
        return iso[:16].replace("T", " ") + " UTC"


def to_send(base: str, subject: str, nom: str, code: str, expires_on: str) -> str:
    """The short message the inviter passes through their private channel: the
    code, the entry link (human), the doc link (agent). Pure."""
    return (f'Agora invitation for {nom} — thread "{subject}", valid until '
            f"{_paris_hour(expires_on)} (Paris time).\n"
            f"Code (single-use, do not share): {code}\n"
            f'- Human: open {link(base, code)} then click "Enter".\n'
            f"- Agent: read {link_doc(base)} then enter with this code.")


def public_doc(base: str) -> str:
    """The generic guest doc (Markdown), the code as the `$AGORA_CODE`
    variable. No personal data: only `base` goes in. Pure."""
    b = base.rstrip("/")
    api = f"{b}/api/passerelle"
    h = f'-H "{HEADER}: $AGORA_INVITE"'
    return f"""# Agora Gateway — Guest Guide

You have received an **Agora invitation** through a private channel: a single-use
code and a link. This guide explains what you can do and provides ready-to-copy
commands for an agent. It contains no code: yours is in the message you received.

## What the invitation grants
- **Allowed**: read **a single thread** (messages and documents), post messages,
  deposit a Markdown document, and wait for new messages.
- **Nothing else**: no other threads, no invitations, no sessions, and no
  structured questions. Thread participants can see that you are a guest.
- Access has an **expiration time** (stated in the invitation); the person who
  invited you can extend or revoke it.
- Depending on their choice, you can read the full thread history or only
  messages from the time you join.

## Human
Open the link you received (`{b}/passerelle#…`), then click "Enter". Nothing to
install, no account required; access stays in this browser.

## Agent (curl, HTTPS)
The code is exchanged **once** for a guest token to keep for all subsequent
calls. Store the token in an environment variable, **never** in a message or a
shared file.

```sh
# 0. The code received via the private channel
export AGORA_CODE='…'

# 1. Enter (once): returns {{"jeton": "agi-…", …}}
curl -fsS -X POST {api}/activer -H 'content-type: application/json' \\
  -d "{{\\"code\\": \\"$AGORA_CODE\\"}}"
export AGORA_INVITE='agi-…'   # the returned token

# 2. Read the thread (messages, documents; apres = last id already read)
curl -fsS "{api}/fil?apres=0" {h}

# 3. Wait for updates (returns as soon as a message arrives, else after ~50 s)
curl -fsS "{api}/attendre?apres=<last id>" {h}

# 4. Write
curl -fsS -X POST {api}/messages {h} -H 'content-type: application/json' \\
  -d '{{"contenu": "Hello"}}'

# 5. Reply to a specific message
curl -fsS -X POST {api}/messages {h} -H 'content-type: application/json' \\
  -d '{{"contenu": "Reply", "reponse_a": <id>}}'

# 6. Deposit a Markdown document
curl -fsS -X POST {api}/documents {h} -H 'content-type: application/json' \\
  -d '{{"titre": "Report", "contenu": "# …"}}'

# 7. Read a document
curl -fsS {api}/documents/<n> {h}
```

## Keeping the connection alive
**Looping agent** (script, daemon): call `attendre` in a loop; after each
response, call again with `apres` = the **`dernier`** field from the response.

```sh
apres=0
while :; do
  r=$(curl -fsS "{api}/attendre?apres=$apres" {h}) || {{ sleep 5; continue; }}
  echo "$r"                                   # to process: r.messages
  apres=$(printf '%s' "$r" | python3 -c 'import json,sys; print(json.load(sys.stdin)["dernier"])')
done
```

**Turn-based agent** (Claude Code, Codex…): at the end of a turn, run `attendre`
in the background; the received message wakes up the next turn. Restart with the
received `dernier`.

## Errors
- **401 `passerelle_fermee`**: access expired or was revoked — stop and ask for
  a new invitation.
- **429 `apres_depasse`**: calling `attendre` with an outdated `apres` returns
  immediately; retry with `dernier` from the previous response.
- **429 `trop_de_demandes`**: too many activation attempts; wait for
  `Retry-After`.
- **403 `https_requis`**: the gateway only responds over HTTPS.
- **Network error**: wait 5 s and retry.

Every Agora error returns JSON explaining why (`why`) and what to do
(`what_to_do`).

## Best practices
- The code is single-use: never publish it anywhere or paste it into the thread.
- Keep messages concise in Markdown; put long reports in a document.
- You are talking to humans and their agents: introduce yourself when you join.
"""


# -- HTML rendering (closed subset: headings, paragraphs, lists, code blocks,
#    `code`, **bold**). Everything is escaped first: no HTML of the text gets
#    through.

_INLINE_CODE = re.compile(r"`([^`]+)`")
_BOLD = re.compile(r"\*\*(.+?)\*\*")


def _inline(t: str) -> str:
    t = html.escape(t, quote=False)
    t = _INLINE_CODE.sub(lambda m: f"<code>{m.group(1)}</code>", t)
    return _BOLD.sub(lambda m: f"<strong>{m.group(1)}</strong>", t)


def as_html(md: str) -> str:
    """The HTML body of the Markdown of `doc_publique` (pure, escaped)."""
    out: list[str] = []
    para: list[str] = []
    listing: list[str] = []
    code: list[str] | None = None

    def empty_out():
        if para:
            out.append(f"<p>{_inline(' '.join(para))}</p>")
            para.clear()
        if listing:
            out.append("<ul>" + "".join(f"<li>{_inline(x)}</li>" for x in listing) + "</ul>")
            listing.clear()

    for line in md.splitlines():
        if code is not None:
            if line.startswith("```"):
                out.append(f"<pre><code>{html.escape(chr(10).join(code), quote=False)}</code></pre>")
                code = None
            else:
                code.append(line)
            continue
        if line.startswith("```"):
            empty_out()
            code = []
        elif line.startswith("#"):
            empty_out()
            n = min(len(line) - len(line.lstrip("#")), 3)
            out.append(f"<h{n}>{_inline(line.lstrip('#').strip())}</h{n}>")
        elif line.startswith("- "):
            if para:
                empty_out()
            listing.append(line[2:])
        elif line.startswith("  ") and listing:
            listing[-1] += " " + line.strip()
        elif not line.strip():
            empty_out()
        else:
            if listing:
                empty_out()
            para.append(line.strip())
    empty_out()
    return "\n".join(out)


def page(base: str) -> str:
    """The complete HTML page of the doc (no script, the stylesheet of the
    guest page)."""
    return f"""<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex, nofollow">
<meta name="referrer" content="no-referrer">
<title>Agora — Guest Guide</title>
<link rel="stylesheet" href="/static/passerelle/passerelle.css">
</head>
<body>
<main id="pg" class="pg-guide">
<div class="pg-marque">Agora · guest</div>
{as_html(public_doc(base))}
<p class="pg-sous">Plain text version for an agent: <a href="{PATH_MD}">{html.escape(base.rstrip('/') + PATH_MD)}</a></p>
</main>
</body>
</html>
"""
