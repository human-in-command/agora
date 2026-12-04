"""Reconnect a host tool from the "For You" card (a single Reconnect action).
Pure.

The contract, common to all tools (ZCode, Cursor, Codex will join without
changing its shape): a three-step flow:

1. `demande`: the human clicks Reconnect; the host connector takes it and starts
   the tool's login;
2. `lien`: the connector returns the address to open (and, for a tool expecting
   a code typed in the browser, `code_utilisateur`); if a code must be copied
   back to the host (`attend_code`, Claude), the human pastes it in the card:
   `code`, which the connector takes (`verification`) and writes into the
   running login;
3. `fait` | `echoue`: the connector re-reads the tool's state and says it;
   `expire` (a deadline passed) and `annule` (the human) also close the flow.

Security:
- **never a token**: only the authorization code passes (single use, useless
  without the PKCE verifier kept in the host process). It only lives in memory
  (`services/reconnect.py`) until the connector takes it; never in the
  database, a message, a thread or the log, never returned to the interface;
- **only the human owner of the host**, through the web interface, starts,
  pastes and cancels; an agent cannot;
- **one flow at a time per host**, each step bounded in time;
- **the link is checked**: https, and a host of the tool (`HOTES`): a stolen
  machine token cannot make any link be displayed.
"""

from __future__ import annotations

import re
from typing import Optional
from urllib.parse import urlsplit

from . import tools as do

REQUEST, LINK, CODE, VERIFICATION = "demande", "lien", "code", "verification"
DONE, FAILED, EXPIRE, CANCELLED = "fait", "echoue", "expire", "annule"
IN_PROGRESS = (REQUEST, LINK, CODE, VERIFICATION)
FINISHED = (DONE, FAILED, EXPIRE, CANCELLED)

# The deadline of each step, in seconds: beyond it, the flow expires.
TIMEOUTS = {
    REQUEST: 90,          # the connector takes the request (it polls during an outage)
    LINK: 10 * 60,        # the human signs in and pastes the code
    CODE: 90,             # the connector takes the code
    VERIFICATION: 2 * 60,  # the login completes, the state is re-read
}
# Per-tool LINK deadlines when the tool's CLI expires sooner than the default
# window (ZCode's OAuth polling stops after 5 min).
LINK_TIMEOUTS = {
    "zcode": 5 * 60,
}
# A finished flow stays readable this long (the card shows its outcome).
KEEP_FINISHED_S = 10 * 60

# The accepted sign-in addresses, per tool (exact host or subdomain). A tool
# absent from here cannot be reconnected yet. `reconnexion.hotes` of the tool
# sheet.
HOSTS = {t: r["hotes"] for t, r in do.table("reconnexion").items() if r.get("hotes")}

CODE_MAX = 512
URL_MAX = 4096
_CODE_OK = re.compile(r"^[\x21-\x7e]+$")   # printable ASCII, no space


def reconnectable_tool(outil: Optional[str]) -> bool:
    return outil in HOSTS


def allowed_link(outil: str, url: Optional[str]) -> bool:
    """The address returned by the host: https, without credentials, on a host
    of the tool."""
    if not url or len(url) > URL_MAX or not url.startswith("https://"):
        return False
    try:
        u = urlsplit(url)
    except ValueError:
        return False
    host = (u.hostname or "").lower()
    if u.username or u.password or not host:
        return False
    return any(host == h or host.endswith("." + h) for h in HOSTS.get(outil, ()))


def readable_code(code: Optional[str]) -> Optional[str]:
    """The code pasted by the human, cleaned (surrounding spaces), or None if
    it cannot be one: empty, too long, a space or control character inside
    (nothing but the code is written into the login)."""
    c = (code or "").strip()
    if not c or len(c) > CODE_MAX or not _CODE_OK.match(c):
        return None
    return c


def deadline(etape: str, step_start: float, outil: Optional[str] = None) -> float:
    if etape == LINK and outil in LINK_TIMEOUTS:
        return step_start + LINK_TIMEOUTS[outil]
    return step_start + TIMEOUTS.get(etape, 0)


def expiry_cause(etape: str) -> str:
    return {
        REQUEST: "le poste n’a pas pris la demande (connecteur arrêté, ou trop ancien)",
        LINK: "aucun code collé à temps",
        CODE: "le poste n’a pas pris le code",
        VERIFICATION: "le poste n’a pas dit l’issue du login",
    }.get(etape, "délai dépassé")


def following_connector(etape: str, handed_back: str, attend_code: bool) -> Optional[str]:
    """The step after what the host returns (`lien`, `fait`, `echoue`), or None
    if that result has no place now."""
    if handed_back == LINK:
        return LINK if etape == REQUEST else None
    if handed_back == FAILED:
        return FAILED if etape in IN_PROGRESS else None
    if handed_back == DONE:
        # Without a code to copy (ZCode, Cursor), the host concludes from `lien`; from
        # `demande`: the tool was already signed in.
        if etape in (VERIFICATION, REQUEST) or (etape == LINK and not attend_code):
            return DONE
        return None
    return None
