"""The "For You" card of a session blocked on a permission. Pure.

A background session once stayed 40 minutes on a permission request without
anyone seeing it, although Agora knew the state (`activite_etat = 'attend'`,
`activite_detail = 'permission prompt'`).

The rule (Agora's, not one team's):
- **A block**: a session whose connector says `attend` with a permission detail
  (`DETAILS_PERMISSION`) or a `permission` block. It is identified by its
  `depuis` (the start of the wait, stated by the tool): a new wait has a new
  `depuis`.
- **The card**: when the block lasts more than `seuil_min` minutes (setting
  `sessions.permission_attente_min`, 10 by default), a `permission_attente`
  action (table `actions`, like the compaction request: no migration) with the
  session, the requested tool and its description (the command) when the
  connector reads them.
- **Only one per block**: never a second one for the same `depuis`, even after
  "Seen" (the human has seen it).
- **Closed by itself** when the connector says the session left that block
  (another known state, or another `depuis`), or by the sweeper when the
  session ended. `inconnu` closes nothing: we do not know.

The `permission` block (optional, inside `activite`): `outil` (the name of the
requested tool, "Bash") and `description` (what it would do, the command). It
is conversation content: it only serves this card, shown to the session's owner
alone, and the description is erased on closing. Full contract:
`docs/conception-permissions.md`.
"""

from __future__ import annotations

import re
from dataclasses import dataclass
from datetime import timedelta
from typing import Any, Mapping, Optional

from ..clock import parse
from . import tools as do

TYPE = "permission_attente"
AWAITS = "attend"
UNKNOWN = "inconnu"
# Claude Code's `waitingFor` values that are a permission (the dialog of a tool or
# hook asking for confirmation; the sandbox request).
PERMISSION_DETAILS = ("permission prompt", "sandbox request")
DEFAULT_THRESHOLD_MIN = 10.0
TOOL_MAX = 60
DESCRIPTION_MAX = 500

_RE_CONTROL = re.compile(r"[\x00-\x08\x0b-\x1f\x7f]")


@dataclass(frozen=True)
class Permission:
    outil: Optional[str] = None
    description: Optional[str] = None


def _clean(v: Any, n: int) -> Optional[str]:
    """A text without control characters (newlines kept), trimmed, cut to `n`
    characters; None if empty or not text."""
    if not isinstance(v, str):
        return None
    v = _RE_CONTROL.sub(" ", v).strip()
    if not v:
        return None
    return v if len(v) <= n else v[:n - 1] + "…"


def read_permission(data: Optional[Mapping[str, Any]]) -> Optional[Permission]:
    """The `permission` block of an activity, normalized (None: absent or
    empty). Never refuses: a description that is too long is cut, a field that
    is not text is ignored: the alert is better without the command than not at
    all."""
    if not isinstance(data, Mapping):
        return None
    p = Permission(_clean(data.get("outil"), TOOL_MAX),
                   _clean(data.get("description"), DESCRIPTION_MAX))
    return p if (p.outil or p.description) else None


def block_key(etat: Optional[str], detail: Optional[str], depuis: Optional[str],
                permission: Optional[Permission]) -> Optional[str]:
    """The `depuis` of the block if the session is waiting for a permission,
    otherwise None. Without `depuis`, no measurable block: None."""
    if etat != AWAITS or not depuis:
        return None
    if detail in PERMISSION_DETAILS or permission is not None:
        return depuis
    return None


def long_enough(bucket_key: str, now, seuil_min: float) -> bool:
    """The block starting at `cle` has lasted more than `seuil_min`
    minutes."""
    try:
        return now - parse(bucket_key) >= timedelta(minutes=seuil_min)
    except ValueError:
        return False


def decide(etat: Optional[str], bucket_key: Optional[str], opened_ones: list[Mapping],
            existing_key: bool, now, seuil_min: float) -> tuple[list[int], bool]:
    """What the activity send does with the session's cards: the ids to close,
    and whether to create one. `ouvertes`: `{id, depuis}` of the session's open
    cards; `deja_cle`: a card (open or closed) already exists for this block.
    `inconnu` neither closes nor creates anything; a threshold of 0 disables
    creation (open cards still close)."""
    if etat == UNKNOWN:
        return [], False
    close_all = [o["id"] for o in opened_ones if o.get("depuis") != bucket_key]
    create = (seuil_min > 0 and bucket_key is not None and not existing_key
             and not any(o.get("depuis") == bucket_key for o in opened_ones)
             and long_enough(bucket_key, now, seuil_min))
    return close_all, create


def instruction(agent_type: Optional[str]) -> str:
    """Where to answer, depending on the tool (`permission.attente` of its
    sheet): the card does not answer (second part)."""
    text_value = (do.welcome_sheet(agent_type).get("permission") or {}).get("attente")
    if text_value:
        return text_value
    return "Réponds dans l’outil de la session."
