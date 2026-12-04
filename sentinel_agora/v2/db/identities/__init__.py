"""Identities and sessions (§1.2 of the design): short code and role of a session.

`db/identities.py` (994 lines, mixing SQL and rules, audit) became this
package, one file per responsibility:
- `schema.py`: the creation SQL (`agents`, `sessions`);
- `agents.py`: the identity (agent) outside a session: creation without a
  session, handle, first human among ids;
- `sessions.py`: the life cycle of a session: declaration, handover to a resume
  or successor, accessors, pause, availability, expiry;
- `pouls.py`: the aggregated reads: who am I, pulse (`who_page`, `pulse_page`),
  overview (`sessions_window`), Network view (`all_agents`, `human_agents`,
  `precedents_relance`).

The rules and decisions (name conflict, role to set at declaration, cursors of
a new session) are PURE, in `domain/declaration.py`: this package only reads,
writes and returns objects. The relaunch question (`domain/relance.py`,
`answer_relaunch`, `open_candidates`) has disappeared.

This module re-exports everything: `db.identities.xxx` and `from ..db import
identities as idb` work identically, without touching the (many) callers.

The routes contain no SQL: everything is here.
"""

from ...domain.declaration import (
    CODE_CONSONANTS,
    CODE_VOWELS,
    NameTaken,
    PRESENCE_NOTE_MAX,
    PRESENCES,
    REPO_NONE,
    RE_NAME,
    RE_REPO,
    RE_SESSION_CODE,
    ROLE_MAX,
    RoleTaken,
    HUMAN_TYPE,
    normalize_role,
)
from .agents import (HumanExists, create_without_session, first_human, handle, identity_of,
                     put_interface_human)
from .pulse import (
    owner_agents,
    all_agents,
    count_agents,
    human_agents,
    owner_humans,
    last_messages,
    liveness_of,
    previous_relaunches,
    pulse_page,
    session_listened,
    sessions_window,
    who_count,
    who_page,
)
from .schema import SCHEMA
from .sessions import (
    CodeExhausted,
    claim_end_prompt,
    declare,
    detach,
    expire_idle,
    get_session,
    get_session_by_code,
    heir,
    lineage,
    mint_code,
    open_sessions,
    open_sessions_with_role,
    relay_on,
    wakeup_of,
    role_holder,
    session_mark,
    set_session_repository,
    open_session_by_key,
    set_presence,
    set_presence_note,
    set_push_paused,
    set_role,
    successor,
    touch_session,
    beat_stream,
)

__all__ = [
    "SCHEMA",
    "RE_NAME", "RE_REPO", "REPO_NONE", "HUMAN_TYPE",
    "CODE_CONSONANTS", "CODE_VOWELS", "RE_SESSION_CODE", "ROLE_MAX",
    "PRESENCES", "PRESENCE_NOTE_MAX",
    "normalize_role", "RoleTaken", "NameTaken", "CodeExhausted",
    "role_holder", "mint_code",
    "handle", "identity_of",
    "declare", "create_without_session", "HumanExists", "put_interface_human",
    "get_session", "wakeup_of", "heir", "lineage", "open_sessions", "get_session_by_code",
    "open_sessions_with_role", "relay_on",
    "open_session_by_key", "session_mark", "set_role", "set_presence",
    "set_presence_note", "set_push_paused", "set_session_repository", "claim_end_prompt", "successor",
    "touch_session", "beat_stream", "detach", "expire_idle",
    "who_count", "who_page", "last_messages", "count_agents", "pulse_page",
    "session_listened", "liveness_of", "owner_agents", "all_agents", "human_agents",
    "previous_relaunches", "sessions_window", "first_human",
]
