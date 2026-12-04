"""The rendered shapes common to routes and services.

`identity` used to live in `routes/threads.py`; services need it (resolution
errors list handles) without importing a route. `message_view` used to live in
`routes/messages.py`, which `routes/requests.py` imported for it while `messages`
imported `requests`: the import cycle is broken. Routes keep the names.

These builders go through the typed objects `domain.identity.Identite`/`Cible`
(handle and nom_session as properties) and `domain.message.Message`: the rendered
JSON shape is unchanged to the byte.
"""

from __future__ import annotations

from typing import Optional

from .domain.identity import Target, Identity
from .domain.identity import nom_session as _session_name
from .domain.message import Message


def identity(row: Optional[dict], session_id: Optional[int] = None,
             session_code: Optional[str] = None,
             session_role: Optional[str] = None) -> Optional[dict]:
    """The shape of an author (§2): `{handle, name, machine, agent_type, repo,
    session_id}`. The code and role of the authoring session accompany the
    number when known."""
    if row is None:
        return None
    return Target(Identity.depuis_row(row), session_id, session_code, session_role).vue()


def session_name_of(code: Optional[str], role: Optional[str]) -> Optional[str]:
    """A session's name: its role, otherwise its code. Delegates to
    `domain.identity.nom_session`, THE computation."""
    return _session_name(role, code)


def identity_prefixed(row: dict, prefix: str,
                      session_id: Optional[int] = None) -> Optional[dict]:
    """An author (§2) from prefixed columns `<prefix>_name`, `<prefix>_machine`,
    `<prefix>_type`, `<prefix>_repo` (and `<prefix>_session_code`/`_role`): the
    pattern of the inbox (`routes/inbox.py`, author of a message and "from" of a
    breadcrumb), generalized."""
    if row.get(f"{prefix}_name") is None:
        return None
    return identity({"name": row[f"{prefix}_name"], "machine": row[f"{prefix}_machine"],
                     "agent_type": row[f"{prefix}_type"], "repo": row[f"{prefix}_repo"]},
                    session_id, row.get(f"{prefix}_session_code"),
                    row.get(f"{prefix}_session_role"))


def for_target(r: dict) -> Optional[Target]:
    """The target of a message's "pour" (for), from the `pour_*` columns of a
    row (message view or `mdb.pour_of`). None: the message designates
    nobody."""
    if r.get("pour_agent") is None:
        return None
    sid = r.get("pour_session")
    return Target(Identity(r.get("pour_name"), r.get("pour_machine"), r.get("pour_type"),
                         r.get("pour_repo")),
                sid, r.get("pour_session_code") if sid is not None else None,
                r.get("pour_session_role") if sid is not None else None)


def for_view(r: dict) -> Optional[dict]:
    """Like `pour_cible`, rendered: the agent's identity, and, when "pour"
    targets a session, its number, code, role and `session_name` (role,
    otherwise code: `Cible.nom_session`)."""
    cible = for_target(r)
    if cible is None:
        return None
    return {**cible.vue(), "session_name": cible.nom_session}


def for_me(pour_agent: Optional[int], for_session: Optional[int],
             agent_id: Optional[int], session_id: Optional[int]) -> bool:
    """Is the message for the reading session? A "pour" at agent level covers
    all the agent's sessions; a "pour" of a session, that one only. Without
    "pour", nobody in particular: False (the message is for all, not "for
    you")."""
    if pour_agent is None or agent_id is None or pour_agent != agent_id:
        return False
    return for_session is None or for_session == session_id


def message_view(m: Message, masques: bool = False) -> dict:
    """The view of a message (§2): the single method `Message.vue()`.
    `db/messages.py` returns `Message` objects directly (no more dict to type
    here on every call: the author and "pour" are already `Cible` objects on
    the object)."""
    return m.vue(masques)
