"""Pure decisions of a session's declaration and its identity (design §1.2):
taken out of `db/identities.py` so that the database layer holds no logic.

Each function here is pure: input = what `db` has already read (rows,
candidates), output = what to write or which exception to raise. `db` alone
reads and writes; this module knows neither connection nor transaction.
"""

from __future__ import annotations

import secrets
import unicodedata
from typing import Mapping, Optional, Sequence


# Agent name: same alphabet as machines, 2 to 63 characters (CHECK of the
# `agents` table, `db/identities/schema.py`).
import re

RE_NAME = re.compile(r"^[a-z0-9][a-z0-9-]{1,62}$")
# Repository, once normalized (naming.normaliser_depot); 'aucun' (none) is a repository like any other.
RE_REPO = re.compile(r"^[a-z0-9][a-z0-9._-]{0,99}$")

REPO_NONE = "aucun"

# Type of a human: an identity without a session, for ever. Deliberately ABSENT
# from agent_types (config): a session declaration refuses it (422
# type_inconnu).
HUMAN_TYPE = "humain"

# Session code: 5 pronounceable letters, consonant-vowel alternation ending with
# a consonant ("dalor"), same alphabet as the enrollment codes, in lower case:
# without the ambiguous consonants. 20 x 5 x 20 x 5 x 20 = 200,000
# combinations: at about twenty sessions a day, the space lasts decades.
CODE_CONSONANTS = "bcdfghjklmnpqrstvwxz"
CODE_VOWELS = "aeiou"
RE_SESSION_CODE = re.compile(r"^[a-z]{5}$")
ROLE_MAX = 60  # characters, no line break (checked by the route)

# Declared presence of a session.
PRESENCES = ("disponible", "occupee", "absente")
PRESENCE_NOTE_MAX = 120


class NameTaken(Exception):
    """The name is already taken on this machine by an identity of another type or another repository."""

    def __init__(self, existing: dict):
        super().__init__(existing["name"])
        self.existing = existing


class RoleTaken(Exception):
    """The role is already held by another open session of the same agent
    (`holder`: `{id, code, role}`)."""

    def __init__(self, holder: dict):
        super().__init__(holder["role"])
        self.holder = holder


def normalize_role(role: Optional[str]) -> str:
    """The compared form of a role: case-insensitive, without accents, spaces
    collapsed. « Développeur  Principal » and « developpeur principal » are
    the same name. Pure function: uniqueness among an agent's open sessions
    and `handle#role` addressing compare this form."""
    body = unicodedata.normalize("NFKD", role or "")
    body = "".join(c for c in body if not unicodedata.combining(c))
    return " ".join(body.casefold().split())


def find_role_holder(rows: Sequence[Mapping], role: Optional[str],
                      exclude: tuple = ()) -> Optional[dict]:
    """The open session (among `rows`, already read by `db`: `id, code, role`)
    that already holds `role` (compared form, `normaliser_role`), excluding
    `exclude`; None if there is none, or if `role` is empty. The comparison is
    done in Python: SQLite handles neither Unicode case nor accents."""
    key_value = normalize_role(role)
    if not key_value:
        return None
    for r in rows:
        r = dict(r)
        if r["id"] not in exclude and normalize_role(r["role"]) == key_value:
            return r
    return None


def random_code() -> str:
    """A candidate pronounceable short code (consonant-vowel x2, final
    consonant). Pure: uniqueness is checked against the database on the `db`
    side, which redraws as long as a candidate is taken
    (`db.identities.mint_code`)."""
    return "".join(secrets.choice(CODE_CONSONANTS if i % 2 == 0 else CODE_VOWELS)
                   for i in range(5))


def name_conflicts(existing: Mapping, agent_type: str, repo: str) -> bool:
    """Does the existing name designate ANOTHER identity (different type or
    repository)? The declaration must then raise `NameTaken` rather than
    attach a session to that identity."""
    return existing["agent_type"] != agent_type or existing["repo"] != repo


def resolve_role_on_declare(current_role: Optional[str], requested_role: Optional[str],
                             holder: Optional[dict]) -> tuple[Optional[str], Optional[dict]]:
    """What to do with the role announced in a declaration (resume or creation
    of a session). `db` has already checked whether `requested_role` is taken
    (`holder`, or None if free or empty). The session keeps `current_role` if
    it already has one (an announcement never replaces a role already set);
    otherwise the requested role if free, nothing if taken. Returns
    `(role_to_write, holder)`: `holder` names the session that already holds
    it, for `role_taken` in the response of `declare`."""
    if current_role:
        return current_role, None
    if holder is not None:
        return None, holder
    return requested_role, None


def new_session_cursors(max_message_id: int, first_unreceived_breadcrumb: Optional[int],
                         max_breadcrumb_id: int) -> tuple[int, int]:
    """The cursors of a new session (§2.4): messages at the last existing id;
    breadcrumbs just before the agent's first unreceived entry (those
    addressed to the whole agent), or at the last existing id if everything
    has been received."""
    msg_cursor = max_message_id
    if first_unreceived_breadcrumb is not None:
        bc_cursor = first_unreceived_breadcrumb - 1
    else:
        bc_cursor = max_breadcrumb_id
    return msg_cursor, bc_cursor
