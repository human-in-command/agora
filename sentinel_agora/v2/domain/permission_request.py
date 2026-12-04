"""Answering a pending permission from Agora. Pure.

The second part of `docs/conception-permissions.md` (§ 2, 3 and 6). A
**permission request** is declared by the machine's connector when the tool
calls it (Claude Code: the `PermissionRequest` hook, which waits for Agora's
answer until its deadline). The human answers from "For You" (Allow / Deny); the
answer returns to the tool through the connector's long poll. The terminal stays
usable: the first answer wins.

Storage: a `permission_demande` action of the `actions` table (no migration).
Table state -> request state:

- `demandee`: `ouverte` (open);
- `faite`: `autorisee` (allowed) or `refusee` (denied): the human answered
  through Agora;
- `annulee`: `expiree` (expired), `repondue_ailleurs` (answered at the
  terminal) or `retiree` (withdrawn by the connector, or the session ended).

The fine state is in `resultat.etat`. This module neither reads nor writes the
database: it validates the declaration, extracts the command from the tool's
real input, and decides whether an answer is acceptable (§ 6, one guard per
rule).
"""

from __future__ import annotations

import hashlib
import json
import re
from dataclasses import dataclass
from datetime import datetime, timedelta
from typing import Any, Mapping, Optional

from ..clock import format_dt, parse
from .refus import RefusDomaine, champ_invalide, field
from . import tools as do

TYPE = "permission_demande"

OPEN_STATE = "ouverte"
ALLOWED_STATE = "autorisee"
DENIED_STATE = "refusee"
EXPIRED_STATE = "expiree"
ANSWERED_ELSEWHERE = "repondue_ailleurs"
WITHDRAWN_STATE = "retiree"
STATES = (OPEN_STATE, ALLOWED_STATE, DENIED_STATE, EXPIRED_STATE, ANSWERED_ELSEWHERE, WITHDRAWN_STATE)
# What the connector can say when withdrawing a request (DELETE).
WITHDRAWAL_REASONS = (WITHDRAWN_STATE, EXPIRED_STATE, ANSWERED_ELSEWHERE)

ALLOW = "autoriser"
DENY = "refuser"
DECISIONS = (ALLOW, DENY)
REQUEST_TYPES = ("outil", "bac_a_sable", "autre")

# § 2: the tool's full input, bounded to 64 KiB (UTF-8 bytes). An older connector
# still cuts at 8 KiB (`entree_coupee`): it stays under the bound, nothing
# changes for it.
INPUT_MAX = 65536
TOOL_MAX = 60
COMMAND_MAX = 500
REASON_MAX = 500
# Beyond this a deadline makes no sense: the hook gives up before (Claude Code's
# `timeout` is set by the installation, § 4).
DEADLINE_MAX = timedelta(hours=2)
RE_REQUEST_ID = re.compile(r"^[A-Za-z0-9_-]{8,64}$")
RE_SHA256 = re.compile(r"^[0-9a-f]{64}$")
_RE_CONTROL = re.compile(r"[\x00-\x08\x0b-\x1f\x7f]")

# The tools whose command is a field of the input (§ 1: Bash the command,
# Edit/Write/Read the path, WebFetch the URL). Never a Bash's `description`
# field: it is written by the model and may lie.
_COMMAND_FIELD = {
    "Bash": "command", "PowerShell": "command",
    "Edit": "file_path", "MultiEdit": "file_path", "Write": "file_path", "Read": "file_path",
    "NotebookEdit": "notebook_path",
    "WebFetch": "url",
}


def digest(entree: str) -> str:
    """The fingerprint of an input: sha-256 of its UTF-8 bytes, in
    hexadecimal."""
    return hashlib.sha256(entree.encode("utf-8")).hexdigest()


def _clean(v: str) -> str:
    """Without control characters (newlines and tabs kept)."""
    return _RE_CONTROL.sub(" ", v)


def _truncate(v: str, n: int) -> tuple[str, bool]:
    return (v, False) if len(v) <= n else (v[:n - 1] + "…", True)


def command(outil: Optional[str], entree: str) -> tuple[str, bool]:
    """What the call would do, taken from the tool's REAL input: the
    tool-specific field (a Bash's command, an Edit's path…), otherwise the
    whole input as compact JSON. Returns (command, cut). A Bash's `description`
    field is never read: the agent writes it."""
    try:
        obj = json.loads(entree)
    except ValueError:
        obj = None
    text_value = None
    if isinstance(obj, dict):
        field_name = _COMMAND_FIELD.get(outil or "")
        v = obj.get(field_name) if field_name else None
        if isinstance(v, str) and v.strip():
            text_value = v
        else:
            text_value = json.dumps(obj, ensure_ascii=False, separators=(",", ":"))
    if text_value is None:
        text_value = entree
    return _truncate(_clean(text_value).strip(), COMMAND_MAX)


@dataclass(frozen=True)
class PermissionRequest:
    session_id: int
    demande_id: str
    type: str
    outil: str
    entree: str
    entree_coupee: bool
    entree_sha256: str
    options: tuple
    depuis: str
    expire_le: str
    command: str
    command_truncated: bool

    def parametres(self, machine: str) -> dict:
        return {"demande_id": self.demande_id, "type": self.type, "outil": self.outil,
                "commande": self.command, "commande_coupee": self.command_truncated,
                "entree": self.entree, "entree_coupee": self.entree_coupee,
                "entree_sha256": self.entree_sha256, "options": list(self.options),
                "depuis": self.depuis, "expire_le": self.expire_le, "machine": machine}


def _date(v: Any, name_value: str) -> datetime:
    if not isinstance(v, str) or not v.strip():
        raise champ_invalide(why=f"`{name_value}` is missing.", what_to_do="Pass an ISO 8601 UTC date.",
                             fields=field(name_value, "expected ISO 8601 date"))
    try:
        return parse(v)
    except ValueError:
        raise champ_invalide(why=f"`{name_value}` is unreadable: {v[:40]!r}.",
                             what_to_do="Pass an ISO 8601 UTC date.",
                             fields=field(name_value, "expected ISO 8601 date"))


def read_request(body: Mapping[str, Any], now: datetime) -> PermissionRequest:
    """The connector's declaration, validated (422 `champ_invalide`
    otherwise).

    - `demande_id`: opaque, 8 to 64 characters `[A-Za-z0-9_-]`;
    - `entree`: the text of the tool input (at most `ENTREE_MAX` bytes); its
      fingerprint `entree_sha256` must be its own, except with `entree_coupee`
      (the input exceeded the connector's bound: the fingerprint is that of the
      whole input, and `autoriser` will be refused, § 6);
    - `options`: non-empty subset of `autoriser`, `refuser`;
    - `expire_le`: in the future, less than two hours away.
    The command shown is recomputed here from the input (`commande`)."""
    did = body.get("demande_id")
    if not isinstance(did, str) or not RE_REQUEST_ID.match(did):
        raise champ_invalide(why="`demande_id` is unreadable.",
                             what_to_do="8 to 64 characters among letters, digits, `_`, and `-`.",
                             fields=field("demande_id", "8 to 64 characters [A-Za-z0-9_-]"))
    type_ = body.get("type") or "outil"
    if type_ not in REQUEST_TYPES:
        raise champ_invalide(why=f"Unknown `type`: {type_!r}.",
                             what_to_do=f"One of: {', '.join(REQUEST_TYPES)}.",
                             fields=field("type", "unknown value"))
    outil = body.get("outil")
    if not isinstance(outil, str) or not _clean(outil).strip():
        raise champ_invalide(why="`outil` is missing.", what_to_do="Pass the tool name (Bash, Edit...).",
                             fields=field("outil", "expected text"))
    outil = _truncate(_clean(outil).strip(), TOOL_MAX)[0]
    entree = body.get("entree")
    if not isinstance(entree, str):
        raise champ_invalide(why="`entree` is missing.", what_to_do="Pass the tool input as text (JSON).",
                             fields=field("entree", "expected text"))
    if len(entree.encode("utf-8")) > INPUT_MAX:
        raise champ_invalide(why=f"`entree` exceeds {INPUT_MAX} bytes.",
                             what_to_do="Truncate the input and set `entree_coupee: true`.",
                             fields=field("entree", f"{INPUT_MAX} bytes at most"))
    truncated = body.get("entree_coupee") is True
    sha = body.get("entree_sha256")
    if not isinstance(sha, str) or not RE_SHA256.match(sha):
        raise champ_invalide(why="`entree_sha256` is unreadable.",
                             what_to_do="The sha-256 of the input, 64 lowercase hexadecimal characters.",
                             fields=field("entree_sha256", "64 hexadecimal characters"))
    if not truncated and digest(entree) != sha:
        raise champ_invalide(why="`entree_sha256` does not match the digest of `entree`.",
                             what_to_do="sha-256 of the UTF-8 bytes of `entree`, as sent.",
                             fields=field("entree_sha256", "digest mismatch"))
    options = body.get("options")
    if (not isinstance(options, list) or not options
            or any(o not in DECISIONS for o in options) or len(set(options)) != len(options)):
        raise champ_invalide(why="`options` is unreadable.",
                             what_to_do="A non-empty list from `autoriser`, `refuser`.",
                             fields=field("options", "subset of autoriser, refuser"))
    depuis = _date(body.get("depuis"), "depuis")
    expire = _date(body.get("expire_le"), "expire_le")
    if not now < expire <= now + DEADLINE_MAX:
        raise champ_invalide(why="`expire_le` is in the past, or more than two hours ahead.",
                             what_to_do="The hook deadline: in the future, two hours at most.",
                             fields=field("expire_le", "in the future, two hours at most"))
    cmd, cmd_truncated = command(outil, entree)
    return PermissionRequest(session_id=int(body["session_id"]), demande_id=did, type=type_, outil=outil,
                   entree=entree, entree_coupee=truncated, entree_sha256=sha,
                   options=tuple(o for o in DECISIONS if o in options),
                   depuis=format_dt(depuis), expire_le=format_dt(expire),
                   command=cmd, command_truncated=cmd_truncated)


def state_of(action_state: str, resultat: Optional[Mapping]) -> str:
    """The request's state, from the action."""
    if action_state == "demandee":
        return OPEN_STATE
    e = (resultat or {}).get("etat")
    return e if e in STATES else WITHDRAWN_STATE


def expiree(expire_le: Optional[str], now: datetime) -> bool:
    try:
        return expire_le is None or parse(expire_le) <= now
    except ValueError:
        return True


def answer_refusal(*, action_state: str, resultat: Optional[Mapping], parametres: Mapping,
                  session_ended: bool, decision: str, entree_sha256: str,
                  now: datetime) -> Optional[RefusDomaine]:
    """The guards of § 6 on a human answer, in order; None: acceptable. (Who
    answers, the web interface only, the owner, is checked before, by the route
    and service.)"""
    etat = state_of(action_state, resultat)
    if etat != OPEN_STATE:
        return RefusDomaine(409, "deja_fermee",
                            why=f"This request is no longer waiting for an answer ({etat}).",
                            what_to_do="Nothing to do: the first answer wins.", etat=etat)
    if session_ended:
        return RefusDomaine(409, "session_terminee", why="The session has ended.",
                            what_to_do="Nothing to do.")
    if expiree(parametres.get("expire_le"), now):
        return RefusDomaine(409, "expiree",
                            why="The request deadline has passed: the answer would no longer "
                                "reach the tool.",
                            what_to_do="Answer in the session's terminal.", etat=EXPIRED_STATE)
    if decision not in DECISIONS:
        return champ_invalide(why=f"Unknown decision {decision!r}.",
                              what_to_do="`autoriser` or `refuser`.",
                              fields=field("decision", "autoriser or refuser"))
    if decision not in (parametres.get("options") or ()):
        return RefusDomaine(409, "option_absente",
                            why=f"The tool cannot receive \"{decision}\" for this request.",
                            what_to_do="Answer in the session's terminal.")
    if entree_sha256 != parametres.get("entree_sha256"):
        return RefusDomaine(409, "entree_changee",
                            why="The command changed since it was displayed: it is not the one "
                                "you saw.",
                            what_to_do="Re-read the request, then answer.")
    if decision == ALLOW and parametres.get("entree_coupee"):
        return RefusDomaine(409, "entree_coupee",
                            why="The tool input exceeds what Agora displays: truncated input "
                                "cannot be allowed.",
                            what_to_do="Answer in the session's terminal, or deny.")
    return None


def clean_reason(motif: Optional[str]) -> Optional[str]:
    if not isinstance(motif, str):
        return None
    m = _clean(motif).strip()
    return _truncate(m, REASON_MAX)[0] if m else None


def closed_by_activity(activity_state: Optional[str], from_activity: Optional[str],
                        from_request: Optional[str]) -> bool:
    """The activity says the session left the dialog after the request was
    born: someone answered at the terminal. Only a known non-waiting state
    (`travaille`, `inactif`), started AFTER the request, says so; `attend`,
    `inconnu` or an older state closes nothing (a late activity send does not
    close a live request)."""
    if activity_state not in ("travaille", "inactif") or not from_activity or not from_request:
        return False
    try:
        return parse(from_activity) > parse(from_request)
    except ValueError:
        return False


def instruction(agent_type: Optional[str]) -> str:
    """What the card says under the buttons (`permission.demande` of the tool
    sheet)."""
    text_value = (do.welcome_sheet(agent_type).get("permission") or {}).get("demande")
    if text_value:
        return text_value
    return "Réponds dans l’outil de la session."
