"""Identities (agents): creation without a session, handle rendering, "all agents"
/ "human agents" views (§1.2, §1.5).

The rules (name conflict, human type, name alphabet) are PURE, in
`domain/declaration.py`: called here, never reimplemented. What remains in
`db`: read, write, return rows.

Split out of `db/identities.py`.
"""

from __future__ import annotations

from typing import Optional

from ...domain.declaration import (  # noqa: F401  reexportes par le paquet
    NameTaken,
    REPO_NONE,
    RE_NAME,
    RE_REPO,
    HUMAN_TYPE,
)
from ...domain.identity import Identity
from ...domain.people import UnknownUser
from ...domain.session import Session


async def _fetchone(con, sql: str, params=()) -> Optional[dict]:
    cur = await con.execute(sql, params)
    r = await cur.fetchone()
    return dict(r) if r is not None else None


def handle(name: str, machine: str, agent_type: Optional[str] = None) -> str:
    """`Identite(name, machine).handle`: kept for callers that only have a name
    and a machine, not a full row. `agent_type` human -> `name@agora`; any
    caller that may designate a human passes it.
    """
    return Identity(name, machine, agent_type).handle


def identity_of(row: Session) -> dict:
    """The identity as Agora returns it (§2: shape of an author, without
    session_id): `Session.identite`, not a recomposition.
    """
    return row.identite.vue()


async def create_without_session(db, machine_id: int, agent_type: str, name: str, repo: str,
                                  now: str) -> dict:
    """Creates an identity WITHOUT a session (`admin agent`): a human, whom the
    web interface represents and whom threads name as participant. No session
    declaration transaction: the caller has already checked that `agent_type`
    is not sessionable (not in `agent_types`). Raises `NameTaken` if the name
    already exists on the machine (same type or not): `admin agent` never
    overwrites an existing identity, unlike `declare` which attaches a session.
    Returns `{"agent_id", "existed"}`.

    A human identity is that of a user, the one with the same login
    (`users.login` = `name`); without it, `UtilisateurInconnu` (nothing is
    created in its place). If they already have one (on one of their machines,
    or that of their interface), `HumainExistant`.
    """
    async with db.transaction() as con:
        existing = await _fetchone(
            con, "SELECT id, agent_type, repo, name, created_at FROM agents "
                 "WHERE machine_id = ? AND name = ?", (machine_id, name))
        if existing is not None:
            raise NameTaken(existing)
        user_id = None
        if agent_type == HUMAN_TYPE:
            user = await _fetchone(con, "SELECT id FROM users WHERE login = ?", (name,))
            if user is None:
                raise UnknownUser(name)
            user_id = user["id"]
            # A single human row per user (otherwise `humain_ambigu` on every
            # interface action).
            already = await _fetchone(
                con, "SELECT a.name, m.name AS machine FROM agents a "
                     "JOIN machines m ON m.id = a.machine_id "
                     "WHERE a.user_id = ? AND a.agent_type = ?", (user_id, HUMAN_TYPE))
            if already is not None:
                raise HumanExists(already["name"], already["machine"])
        cur = await con.execute(
            "INSERT INTO agents (machine_id, agent_type, name, repo, created_at, "
            "last_seen_at, user_id) VALUES (?, ?, ?, ?, ?, ?, ?)",
            (machine_id, agent_type, name, repo, now, now, user_id))
        return {"agent_id": cur.lastrowid, "existed": False}


class HumanExists(RuntimeError):
    """The user already has their human row (`name`, on `machine`)."""

    def __init__(self, name: str, machine: str):
        super().__init__(f"{name} already has a human identity (machine `{machine}`)")
        self.name, self.machine = name, machine


async def put_interface_human(con, user_id: int, now: str) -> int:
    """The human row of `user_id`, in the caller's transaction `con`; created if
    they have none, on their interface machine (`machines.MACHINE_INTERFACE`,
    `interface` = 1, theirs, without a token), also created if needed. A human
    who only reads and writes has no machine: the interface writes on their
    behalf (`acteur.humain_requis`). Name: their login; repository: `aucun`.
    The one that already exists (on a real machine) does not move. Returns the
    row id.
    """
    from ..machines import INTERFACE_MACHINE
    already = await _fetchone(con, "SELECT id FROM agents WHERE user_id = ? AND agent_type = ? "
                                "ORDER BY id LIMIT 1", (user_id, HUMAN_TYPE))
    if already is not None:
        return already["id"]
    user = await _fetchone(con, "SELECT login FROM users WHERE id = ?", (user_id,))
    if user is None:
        raise UnknownUser(str(user_id))
    m = await _fetchone(con, "SELECT id FROM machines WHERE owner_user_id = ? AND interface = 1",
                        (user_id,))
    if m is None:
        cur = await con.execute(
            "INSERT INTO machines (name, kind, is_operator, created_at, owner_user_id, "
            "interface) VALUES (?, 'application', 0, ?, ?, 1)",
            (INTERFACE_MACHINE, now, user_id))
        machine_id = cur.lastrowid
    else:
        machine_id = m["id"]
    cur = await con.execute(
        "INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at, "
        "user_id) VALUES (?, ?, ?, ?, ?, ?, ?)",
        (machine_id, HUMAN_TYPE, user["login"], REPO_NONE, now, now, user_id))
    return cur.lastrowid


async def first_human(db, agent_ids: list[int]) -> Optional[dict]:
    """The first human (name, machine) among `agent_ids`, or None (SQL moved out
    of routes/requests.py).
    """
    if not agent_ids:
        return None
    marks = ",".join("?" * len(agent_ids))
    return await db.fetchone(
        f"SELECT a.name, mc.name AS machine FROM agents a "
        f"JOIN machines mc ON mc.id = a.machine_id "
        f"WHERE a.id IN ({marks}) AND a.agent_type = ? LIMIT 1",
        (*agent_ids, HUMAN_TYPE))
