"""The code gateway: a guest without an account in ONE thread.

The user creates a code from the thread ("Invite by code" button) or with the
command (`agora passerelle <thread>`), and sends it through another channel. The
code opens this thread and nothing else: read (messages and documents), write,
deposit a document, wait for what comes next by long polling.

- **The code**: `agp-` + 26 characters, single use. The database keeps only its
  sha-256 hash (the pattern of machine tokens, `auth.py`) and a salt: the
  clear text is RECOMPUTED (HMAC of the salt with a key outside the database, a
  0600 file next to it), so that the creator finds it again from the thread
  every time, without the database alone yielding it.
- **The guest token**: activation consumes the code and hands out `agi-` + 32
  random bytes, of which the database keeps only the hash. It is valid for this
  thread until the gateway expires, and can be revoked.
- **States**: `a_activer` (live code, not served yet), `active` (code consumed,
  token running), `expiree`, `revoquee`.

This module is pure (no database): unit tests use it as is.
"""

from __future__ import annotations

import base64
import hashlib
import hmac
import re
import secrets
from datetime import datetime, timedelta
from typing import Optional

PREFIX_CODE = "agp-"
PREFIX_TOKEN = "agi-"
HEADER = "X-Agora-Passerelle"
GUEST_TYPE = "invite"

DURATIONS_H = (1, 4, 24, 72, 168)
DEFAULT_DURATION_H = 24
MAX_DURATION_H = 168  # one week: a gateway is not left open and forgotten

NAME_MIN, NAME_MAX = 2, 40
_NAME_OK = re.compile(r"^[\w .'’-]+$", re.UNICODE)

TO_ACTIVATE, ACTIVE, EXPIRED_INVITATION, REVOKED = "a_activer", "active", "expiree", "revoquee"


def new_salt() -> str:
    return secrets.token_hex(16)


def code_by_id(key_value: bytes, salt: str) -> str:
    """The clear-text code, recomputed: HMAC sha-256 of the salt with the key
    outside the database, 26 lowercase base32 characters (130 bits). Pure and
    deterministic."""
    mac = hmac.new(key_value, f"passerelle/{salt}".encode(), hashlib.sha256).digest()
    return PREFIX_CODE + base64.b32encode(mac).decode().lower().rstrip("=")[:26]


def new_token() -> str:
    return PREFIX_TOKEN + secrets.token_urlsafe(32)


def fingerprint(valeur: str) -> str:
    return hashlib.sha256((valeur or "").strip().encode()).hexdigest()


def code_form(valeur: str) -> bool:
    v = (valeur or "").strip()
    return v.startswith(PREFIX_CODE) and 10 <= len(v) <= 64


def token_form(valeur: str) -> bool:
    v = (valeur or "").strip()
    return v.startswith(PREFIX_TOKEN) and 10 <= len(v) <= 128


def clean_name(raw: str) -> Optional[str]:
    """The display name chosen by the creator ("Jean"), spaces collapsed, 2 to
    40 characters: letters, digits, space, dot, apostrophe, dash. None if it
    does not fit."""
    nom = " ".join((raw or "").split())
    if not (NAME_MIN <= len(nom) <= NAME_MAX) or not _NAME_OK.match(nom):
        return None
    return nom


def agent_name(nom: str) -> str:
    """The name of the guest's lightweight agent row: what the thread
    displays."""
    return f"{nom} (guest)"


def readable_line(event_data: Optional[dict], gateway_id: int, nom: str,
                  other_names) -> bool:
    """Does a guest read this system line? Those that talk about ANOTHER guest
    (name, expiry) are not for them, even with the whole history. An older line
    does not carry its gateway number: it is recognized by name, and hidden if
    another gateway of the thread has the same one."""
    d = event_data or {}
    if d.get("par") != "passerelle":
        return True
    if d.get("passerelle") is not None:
        return d["passerelle"] == gateway_id
    return d.get("qui") == nom and nom not in other_names


def valid_duration(hour_count) -> Optional[int]:
    try:
        h = int(hour_count)
    except (TypeError, ValueError):
        return None
    return h if 1 <= h <= MAX_DURATION_H else None


def due_date(now_value: datetime, hour_count: int) -> datetime:
    return now_value + timedelta(hours=hour_count)


def notice_s(created_at_iso: str, expired_at_iso: str) -> float:
    """How many seconds before expiry the thread is warned: 1 h, or a quarter
    of the duration if shorter (15 min for a one-hour code). Pure."""
    from .. import clock
    duration = (clock.parse(expired_at_iso) - clock.parse(created_at_iso)).total_seconds()
    return max(60.0, min(3600.0, duration / 4))


def etat(row: dict, now_iso: str) -> str:
    """The state of a `passerelles` row (keys `revoque_le`, `expire_le`,
    `active_le`) at the given time (ISO, comparable as text like everywhere in
    the database)."""
    if row.get("revoque_le"):
        return REVOKED
    if row["expire_le"] <= now_iso:
        return EXPIRED_INVITATION
    return ACTIVE if row.get("active_le") else TO_ACTIVATE


def link(base: str, code: str) -> str:
    """The link to the guest page: the code in the fragment (`#`), which never
    goes to the server or into a proxy log; the page sends it itself at
    activation, on a click (a link preview does not consume it)."""
    return f"{base.rstrip('/')}/passerelle#{code}"


def doc(base: str, thread_id: int, sujet: str, nom: str, code: str,
        expire_le: str, historique: bool = True) -> str:
    """The small doc given with the code (Markdown): the link for a human, the
    exact curl lines for an agent, the waiting loop according to its type, the
    allowed actions. Pure."""
    api = f"{base.rstrip('/')}/api/passerelle"
    h = f'-H "{HEADER}: $AGORA_INVITE"'
    return f"""# Agora Gateway — thread {thread_id} "{sujet}"

You are invited into **a single Agora thread** as **{nom} (guest)**,
until {expire_le[:16].replace('T', ' ')} (UTC). No account, nothing to install.

**History**: {"the full thread from the beginning" if historique else "the thread from your entry onward only (nothing before)"}.

**Allowed**: read the thread (messages and documents), write messages, deposit a
Markdown document. **Nothing else**: no other threads, no invitations, no sessions,
no structured questions. Thread participants can see that you are a guest.

## Human
Open: {link(base, code)} then click "Enter".

## Agent (curl, HTTPS)
The code is **single-use**: exchange it once for a guest token to keep for all
subsequent calls.

```sh
# 1. Enter (once): returns {{"jeton": "agi-…", …}}
curl -fsS -X POST {api}/activer -H 'content-type: application/json' \\
  -d '{{"code": "{code}"}}'
export AGORA_INVITE='agi-…'   # the returned token

# 2. Read the thread (messages, documents; `apres` = last id already read)
curl -fsS {api}/fil?apres=0 {h}

# 3. Wait for updates (long poll: returns as soon as a message arrives, else after ~50 s)
curl -fsS "{api}/attendre?apres=<last id>" {h}

# 4. Write
curl -fsS -X POST {api}/messages {h} -H 'content-type: application/json' \\
  -d '{{"contenu": "Hello"}}'

# 5. Deposit a Markdown document
curl -fsS -X POST {api}/documents {h} -H 'content-type: application/json' \\
  -d '{{"titre": "Report", "contenu": "# …"}}'

# 6. Read a document
curl -fsS {api}/documents/<n> {h}
```

## Keeping the connection alive (polling)
- **Looping agent** (script, daemon): call `attendre` in a loop; after each
  response, call again with `apres` = the **`dernier`** field from the response
  (highest id received). Calling with the same `apres` returns immediately, and
  after a few repeats Agora responds 429 `apres_depasse`.
  On network error: wait 5 s and retry.
- **Turn-based agent** (Claude Code, Codex…): at the end of a turn, run `attendre`
  in the background (or in a shell `while` loop); the received message wakes up
  the next turn. Keep the token in an environment variable, never in a message.
- **401 `passerelle_fermee`**: the gateway expired or was revoked — stop.
"""
