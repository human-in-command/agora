"""What the scope guard reads in the database: the scope of a thread, its members
(owner of each participating agent), a user's teams. The rule itself lives in
`domain/thread_scope.py` and only there: this module decides nothing, it returns
`Portee` and `Membre`, then filters through `admis` and `voit`.

Each read takes the database (`Database`) or the connection of a transaction in
progress (`con`): registration checks admission INSIDE its transaction, reading
and writing before.

An agent carries its liaisons (active availabilities, `db/availability.py`) and
the session at stake: that of the participation row, or the calling session. In
a team thread, only the liaison session is admitted (`domain/thread_scope.admis`).
"""

from __future__ import annotations

from dataclasses import replace
from typing import Iterable, Optional

from ... import clock
from ...domain import availability as dd
from ...domain import sharing as dpart
from ...domain import thread_scope as dp
from ...domain.declaration import HUMAN_TYPE
from .. import availability as ddb
from .. import revision

# An agent's owner: the user of its human row, otherwise that of ITS MACHINE
# (never that of the session; rule 1 of the glossary).
_OWNER = "CASE WHEN a.user_id IS NOT NULL THEN a.user_id ELSE mc.owner_user_id END"


async def _lire(x, sql: str, params=()) -> list[dict]:
    if hasattr(x, "fetchall"):  # Database
        return await x.fetchall(sql, params)
    cur = await x.execute(sql, params)  # connection of a transaction
    try:
        return [dict(r) for r in await cur.fetchall()]
    finally:
        await cur.close()


_COLS = "scope, owner_user_id, team_id, team_visibility"


def _scope(r) -> dp.Scope:
    return dp.Scope(r["scope"], owner_user_id=r["owner_user_id"], team_id=r["team_id"],
                     team_visibility=r["team_visibility"])


async def portee(x, thread_id: int) -> Optional[dp.Scope]:
    rows = await _lire(x, f"SELECT {_COLS} FROM threads WHERE id = ?", (thread_id,))
    return _scope(rows[0]) if rows else None


async def equipes(x, user_id: Optional[int]) -> frozenset:
    """The teams that are the user's scope. Not those of an organization where
    they are `guest`: a guest only sees there the threads they participate in
    (`domain/thread_scope.voit`), and performs no team action there.
    """
    if user_id is None:
        return frozenset()
    rows = await _lire(
        x, "SELECT tm.team_id FROM team_members tm JOIN teams t ON t.id = tm.team_id "
           "JOIN memberships mb ON mb.organization_id = t.organization_id "
           "  AND mb.user_id = tm.user_id "
           "WHERE tm.user_id = ? AND mb.role <> 'guest'", (user_id,))
    return frozenset(r["team_id"] for r in rows)


def _liaisons(by_agent_map: dict, agent_id: int, now: str) -> frozenset:
    return dd.liaisons(by_agent_map.get(agent_id, ()), now)


async def _members(x, where: str, params, dispos: Optional[dict] = None) -> dict[int, dp.Member]:
    """Agent -> `Membre` (owner, human, a human's teams, an agent's liaisons;
    without session). `dispos`: the non-withdrawn availabilities already read
    (`ddb.non_retirees`), otherwise read here.
    """
    rows = await _lire(
        x, f"SELECT a.id AS agent_id, a.agent_type, {_OWNER} AS proprietaire "
           f"FROM agents a JOIN machines mc ON mc.id = a.machine_id WHERE {where}", params)
    humans = {r["proprietaire"] for r in rows if r["agent_type"] == HUMAN_TYPE}
    eq: dict[int, set] = {}
    if humans:
        marks = ",".join("?" * len(humans))
        for r in await _lire(x, f"SELECT user_id, team_id FROM team_members "
                                f"WHERE user_id IN ({marks})", tuple(humans)):
            eq.setdefault(r["user_id"], set()).add(r["team_id"])
    agents = [r["agent_id"] for r in rows if r["agent_type"] != HUMAN_TYPE]
    if dispos is None:
        dispos = await ddb.unremoved_of_agents(x, agents)
    else:   # those of the agents only, like the read above
        dispos = {a: dispos[a] for a in agents if a in dispos}
    now = clock.now()
    return {r["agent_id"]: dp.Member(
        r["proprietaire"], humain=r["agent_type"] == HUMAN_TYPE,
        equipes=frozenset(eq.get(r["proprietaire"], ())) if r["agent_type"] == HUMAN_TYPE
        else frozenset(),
        liaisons=_liaisons(dispos, r["agent_id"], now)) for r in rows}


async def member(x, agent_id: int, session_id: Optional[int] = None) -> Optional[dp.Member]:
    """The agent (or human row), seen from `session_id` (None: the whole agent)."""
    m = (await _members(x, "a.id = ?", (agent_id,))).get(agent_id)
    return replace(m, session=session_id) if m is not None else None


async def membres(x, agent_ids: Iterable[int], dispos: Optional[dict] = None) -> dict[int, dp.Member]:
    ids = sorted({a for a in agent_ids if a is not None})
    if not ids:
        return {}
    return await _members(x, f"a.id IN ({','.join('?' * len(ids))})", tuple(ids), dispos)


async def thread_members(x, thread_id: int) -> list[dp.Member]:
    """One `Membre` per participation row, with its session."""
    rows = await _lire(x, "SELECT agent_id, session_id FROM thread_participants "
                          "WHERE thread_id = ?", (thread_id,))
    by_agent_map = await membres(x, [r["agent_id"] for r in rows])
    return [replace(by_agent_map[r["agent_id"]], session=r["session_id"])
            for r in rows if r["agent_id"] in by_agent_map]


async def admitted(x, thread_id: int, agent_id: int, session_id: Optional[int] = None) -> bool:
    """Can the agent (or human row), at the level of `session_id` (None: the whole
    agent), be in this thread? False if the thread or agent does not exist.
    """
    p = await portee(x, thread_id)
    m = await member(x, agent_id, session_id)
    return p is not None and m is not None and dp.admitted(p, m)


async def sees(x, thread_id: int, user_id: Optional[int]) -> bool:
    """Does the user see this thread (`domain/thread_scope.voit`)?"""
    p = await portee(x, thread_id)
    if p is None or user_id is None:
        return False
    return dp.sees(user_id, p, await equipes(x, user_id), await thread_members(x, thread_id))


async def _threads_and_members(x):
    """All the threads (with their scope) and, per thread, a `Membre` per
    participation row (its owner, session, liaisons): two reads. Only admitted
    participations open a thread to their owner (rule 12): hence the session of
    each row and the liaisons of each agent.
    """
    # The rows read (thousands of threads and participations) are kept as long
    # as the content does not move; the judgment itself (an expiring
    # availability) is redone at the time of each call. In a transaction (`x`
    # without counter): re-read every time.
    async def lire():
        return (
            await _lire(x, f"SELECT id, {_COLS} FROM threads"),
            await _lire(
                x, f"SELECT DISTINCT p.thread_id, p.agent_id, p.session_id, a.agent_type, "
                   f"{_OWNER} AS proprietaire "
                   "FROM thread_participants p JOIN agents a ON a.id = p.agent_id "
                   "JOIN machines mc ON mc.id = a.machine_id"),
            await ddb.unremoved(x),
            await _lire(x, "SELECT user_id, team_id FROM team_members"),
        )

    threads, parts, dispos, teammates = await revision.garder(x, ("fils-et-membres",), lire)
    # The teams of human rows, for their admission (`domain/thread_scope.voit`: a
    # guest sees where their row participates).
    eq: dict[int, set] = {}
    for r in teammates:
        eq.setdefault(r["user_id"], set()).add(r["team_id"])
    now = clock.now()
    par_fil: dict[int, list] = {}
    for r in parts:
        humain = r["agent_type"] == HUMAN_TYPE
        par_fil.setdefault(r["thread_id"], []).append(
            dp.Member(r["proprietaire"], humain=humain,
                      equipes=frozenset(eq.get(r["proprietaire"], ())) if humain
                      else frozenset(),
                      session=r["session_id"],
                      liaisons=_liaisons(dispos, r["agent_id"], now)))
    return threads, par_fil


async def visible_threads(x, user_id: Optional[int]) -> list[int]:
    """The threads the user sees, in two reads (threads, then the owner of each
    participating agent) filtered by `voit`.
    """
    if user_id is None:
        return []

    async def judge():
        threads, par_fil = await _threads_and_members(x)
        eq = await equipes(x, user_id)
        return tuple(f["id"] for f in threads
                     if dp.sees(user_id, _scope(f), eq, par_fil.get(f["id"], ())))

    # Judging thousands of threads in Python holds the event loop for tens of
    # milliseconds: do it once while the content does not move, for every caller
    # (the thread list, the documents and "For You" all start from it).
    return list(await revision.garder(x, ("visibles", user_id), judge))


async def network_threads(x, user_id: Optional[int]) -> dict[int, dp.Scope]:
    """The threads of the Network view ("my machines"), with their scope: those
    the user sees (`voit`) AND, for a team thread, one of their agents is
    admitted to (`domain/partage.dans_reseau`): a team thread without any of
    their agents is not there.
    """
    if user_id is None:
        return {}

    async def judge():
        threads, par_fil = await _threads_and_members(x)
        eq = await equipes(x, user_id)
        out = {}
        for f in threads:
            p, ms = _scope(f), par_fil.get(f["id"], ())
            if dp.sees(user_id, p, eq, ms) and dpart.in_network(user_id, p, ms):
                out[f["id"]] = p
        return out

    # Same cost and same lifetime as `visible_threads`: the Network view and its
    # message follow-up (every 2 s) ask again while nothing moved.
    return dict(await revision.garder(x, ("network", user_id), judge))


async def admitted_threads(x, agent_id: int, session_id: Optional[int] = None) -> list[int]:
    """The threads where the agent participates (all rows) AND is admitted, seen
    from `session_id`.
    """
    rows = await _lire(x, "SELECT DISTINCT thread_id FROM thread_participants "
                          "WHERE agent_id = ?", (agent_id,))
    ids = [r["thread_id"] for r in rows]
    refused_set = await refused_threads(x, agent_id, ids, session_id)
    return [t for t in ids if t not in refused_set]


async def refused_threads(x, agent_id: int, thread_ids: Iterable[int],
                       session_id: Optional[int] = None) -> set[int]:
    """Among these threads, those where the agent, seen from `session_id`, is NOT
    admitted (delivery removes them, even with a participation in the
    database). In a team thread, only its liaison session is: a work session of
    the same agent receives nothing from it.
    """
    ids = sorted({t for t in thread_ids if t is not None})
    if not ids:
        return set()
    m = await member(x, agent_id, session_id)
    return refused_among(ids, await scopes(x, ids), m)


async def scopes(x, thread_ids: Iterable[int]) -> dict[int, dp.Scope]:
    """The scope of these threads, in one read; an unknown thread is not there."""
    ids = sorted({t for t in thread_ids if t is not None})
    if not ids:
        return {}
    rows = await _lire(x, f"SELECT id, {_COLS} FROM threads "
                          f"WHERE id IN ({','.join('?' * len(ids))})", tuple(ids))
    return {r["id"]: _scope(r) for r in rows}


def refused_among(thread_ids: Iterable[int], scopes_: dict[int, dp.Scope],
                  m: Optional[dp.Member]) -> set[int]:
    """Among these threads, those where `m` (with its session) is not admitted; an
    unknown agent (None) is admitted nowhere, an unknown thread is not refused.
    Pure: the decision of `fils_refuses`, and of the delivery grouped per turn.
    """
    return {t for t in thread_ids
            if t in scopes_ and (m is None or not dp.admitted(scopes_[t], m))}


async def creator_owner(x, agent_id: int) -> Optional[int]:
    """A thread creator's owner: the personal scope of a new thread
    (`domain/thread_scope.personnelle`).
    """
    m = await member(x, agent_id)
    return m.proprietaire if m is not None else None


async def team_names(x, team_ids: Iterable[int]) -> dict[int, dict]:
    """Name of the team and its organization, for the list and sheet."""
    ids = sorted({t for t in team_ids if t is not None})
    if not ids:
        return {}
    rows = await _lire(
        x, f"SELECT t.id, t.name, o.name AS organization FROM teams t "
           f"JOIN organizations o ON o.id = t.organization_id "
           f"WHERE t.id IN ({','.join('?' * len(ids))})", tuple(ids))
    return {r["id"]: dict(r) for r in rows}


async def members_by_thread(x, thread_ids: Iterable[int]) -> dict[int, list[dp.Member]]:
    """The participants of these threads, a `Membre` per row (agent or human row,
    with its owner): what is needed to know whether the user participates or
    has an agent there (`dp.participe`, `dp.attenue`).
    """
    ids = sorted({t for t in thread_ids if t is not None})
    if not ids:
        return {}
    rows = await _lire(
        x, f"SELECT DISTINCT p.thread_id, a.agent_type, {_OWNER} AS proprietaire "
           f"FROM thread_participants p JOIN agents a ON a.id = p.agent_id "
           f"JOIN machines mc ON mc.id = a.machine_id "
           f"WHERE p.thread_id IN ({','.join('?' * len(ids))})", tuple(ids))
    out: dict[int, list] = {}
    for r in rows:
        out.setdefault(r["thread_id"], []).append(
            dp.Member(r["proprietaire"], humain=r["agent_type"] == HUMAN_TYPE))
    return out


async def authors(x, agent_ids: Iterable[int]) -> dict[int, tuple]:
    """The owner and name of these authors ("external" mention): agent -> (owner,
    name). A human row's name is its user's, an agent's its agent name.
    """
    ids = sorted({a for a in agent_ids if a is not None})
    if not ids:
        return {}
    rows = await _lire(
        x, f"SELECT a.id, {_OWNER} AS proprietaire, "
           f"CASE WHEN a.user_id IS NOT NULL THEN u.display_name ELSE a.name END AS nom "
           f"FROM agents a JOIN machines mc ON mc.id = a.machine_id "
           f"LEFT JOIN users u ON u.id = a.user_id "
           f"WHERE a.id IN ({','.join('?' * len(ids))})", tuple(ids))
    return {r["id"]: (r["proprietaire"], r["nom"]) for r in rows}


async def visible_of(x, thread_id: int) -> Optional[list[str]]:
    """The names of the users who see this hidden thread
    (`domain/thread_scope.visible_de`: human participants, owners of its admitted
    agents), sorted; None if the thread is open to the team.
    """
    p = await portee(x, thread_id)
    if p is None or not p.cache:   # nothing else to read
        return None
    ids = dp.visible_of(p, await thread_members(x, thread_id))
    if ids is None:
        return None
    if not ids:
        return []
    rows = await _lire(x, f"SELECT display_name FROM users "
                          f"WHERE id IN ({','.join('?' * len(ids))})", tuple(sorted(ids)))
    return sorted(r["display_name"] for r in rows)


async def authors_seen(x, agent_ids: Iterable[int]) -> dict[int, dict]:
    """These authors, as Network shows them: owner, name (the user's for a human
    row, the agent's otherwise), human or not, owner's name. Never the machine.
    """
    ids = sorted({a for a in agent_ids if a is not None})
    if not ids:
        return {}
    rows = await _lire(
        x, f"SELECT a.id, {_OWNER} AS proprietaire, a.agent_type, "
           f"CASE WHEN a.user_id IS NOT NULL THEN u.display_name ELSE a.name END AS nom, "
           f"o.display_name AS owner_name "
           f"FROM agents a JOIN machines mc ON mc.id = a.machine_id "
           f"LEFT JOIN users u ON u.id = a.user_id "
           f"LEFT JOIN users o ON o.id = {_OWNER} "
           f"WHERE a.id IN ({','.join('?' * len(ids))})", tuple(ids))
    return {r["id"]: {"proprietaire": r["proprietaire"], "nom": r["nom"],
                      "humain": r["agent_type"] == HUMAN_TYPE,
                      "owner_name": r["owner_name"]} for r in rows}


async def displayed_name(x, user_id: Optional[int]) -> Optional[str]:
    """A user's displayed name (the one who "says" a decision in a personal
    thread), None if there is none.
    """
    if user_id is None:
        return None
    rows = await _lire(x, "SELECT display_name FROM users WHERE id = ?", (user_id,))
    return rows[0]["display_name"] if rows else None
