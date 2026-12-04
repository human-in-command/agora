"""Participants of a thread: identity, entry, removal.

A thread participant is designated at session level, not only agent. NULL
`session_id` in `thread_participants` = agent-level participant (all its
sessions count as it, historical behavior); a value = only THIS session counts.

Cold closing spares a thread carrying an OPEN request addressed to a human:
`human_participant` and `threads_of_humans` serve the writing and reading of
the interface on behalf of the human.

Everything by full identity. The creator of a thread created in v15 is attached
to THEIR session (`creator_identity`); the mandate is held by a session
(`mandate_identity`). Removal (`remove_participant`) targets a whole agent or a
session, purges its delivery entries not received and its open requests of the
thread, and may lift the mandate (removal through the interface).

The reference grammar (`name@machine#code|role`) moved out into
`services/participants.py`: `resolve_agent` (simple read) stays here, the rest
(`resolve_participant_ref`, `SessionRefused`) is a service action, not a pure
query.

Split out of `db/threads.py`.
"""

from typing import Callable, Optional, Sequence

from ...domain import thread_scope as dp
from ...domain.thread_row import Thread
from ...domain.identity import Target, read_address
from ...domain.participant import Participant
from .. import identities, messages
from . import thread_scope as pdb
from .registry import insert_decision

_AGENT_COLS = ("a.id AS agent_id, a.name, a.agent_type, a.repo, mc.name AS machine")
_AGENT_FROM = "agents a JOIN machines mc ON mc.id = a.machine_id"


async def participant(db, thread_id: int, agent_id: int,
                      session_id: Optional[int] = None) -> Optional[Participant]:
    """The participation of this identity: the precise row of the given session,
    otherwise the agent-level one (`session_id` NULL, which covers all the
    agent's sessions). If both exist for the same agent (the add guards should
    prevent it), the most precise wins: the session's exact row.
    """
    row = await db.fetchone(
        "SELECT * FROM thread_participants WHERE thread_id = ? AND agent_id = ? "
        "AND (session_id IS NULL OR session_id = ?) "
        "ORDER BY session_id IS NULL LIMIT 1", (thread_id, agent_id, session_id))
    return Participant.depuis_row(row) if row is not None else None


async def participates_by_lineage(db, thread_id: int, sessions: set[int]) -> bool:
    """Does one of these sessions (the lineage of a successor, without itself)
    have a session-level participation row in the thread. Serves the read-only
    access to closed threads a successor did not inherit.
    """
    if not sessions:
        return False
    marks_list = ",".join("?" * len(sessions))
    row = await db.fetchone(
        "SELECT 1 FROM thread_participants WHERE thread_id = ? "
        f"AND session_id IN ({marks_list}) LIMIT 1", (thread_id, *sorted(sessions)))
    return row is not None


async def sessions_in_thread(db, thread_id: int, sessions: set[int]) -> set[int]:
    """Those of these sessions that participate in the thread, through their
    session row, or through their agent's (`session_id` NULL, which covers all
    its sessions).
    """
    if not sessions:
        return set()
    marks_list = ",".join("?" * len(sessions))
    rows = await db.fetchall(
        "SELECT DISTINCT s.id FROM sessions s JOIN thread_participants p "
        "ON p.thread_id = ? AND p.agent_id = s.agent_id "
        "AND (p.session_id IS NULL OR p.session_id = s.id) "
        f"WHERE s.id IN ({marks_list})", (thread_id, *sorted(sessions)))
    return {r["id"] for r in rows}


async def participant_rows(db, thread_id: int, agent_id: int) -> list[Participant]:
    """All the agent's participation rows in the thread: the agent-level one
    (`session_id` NULL) and each of its named sessions. Serves the removal
    guard, which removes them all.
    """
    rows = await db.fetchall(
        "SELECT * FROM thread_participants WHERE thread_id = ? AND agent_id = ?",
        (thread_id, agent_id))
    return [Participant.depuis_row(r) for r in rows]


async def sessions_ouvertes(db, agent_id: int) -> list[dict]:
    """The agent's open sessions (`id`, `code`, `role`): those that go out with
    the agent's row when one of them leaves.
    """
    return await db.fetchall(
        "SELECT id, code, role FROM sessions WHERE agent_id = ? AND ended_at IS NULL "
        "ORDER BY id", (agent_id,))


async def session_level_threads(db, session_id: int) -> list[int]:
    """The NON-ARCHIVED threads where this session participates at session level
    (end of session; from most recently active to oldest, so that the handoff
    prioritizes live threads): a `thread_participants` row whose `session_id`
    is precisely this one. Does not include agent-level participations
    (`session_id` NULL): they do not move when a session ends.
    """
    rows = await db.fetchall(
        "SELECT p.thread_id FROM thread_participants p JOIN threads t ON t.id = p.thread_id "
        "WHERE p.session_id = ? AND t.archived_at IS NULL "
        "ORDER BY t.last_activity_at DESC, t.id DESC", (session_id,))
    return [r["thread_id"] for r in rows]


async def session_threads(db, agent_id: int, session_id: int) -> list[int]:
    """The OPEN and NON-ARCHIVED threads where THIS session participates through
    its own row (`session_id`): renaming a session leaves its trace line there.

    (Expert measurement) neither closed threads (the trace has nothing to do
    there, even without a wake-up), nor agent-level participation (`NULL`,
    which serves all the agent's live sessions: a renaming must only touch the
    threads of the renamed session).
    """
    rows = await db.fetchall(
        "SELECT p.thread_id FROM thread_participants p JOIN threads t ON t.id = p.thread_id "
        "WHERE p.agent_id = ? AND p.session_id = ? "
        "AND t.state = 'ouvert' AND t.archived_at IS NULL", (agent_id, session_id))
    return [r["thread_id"] for r in rows]


async def session_participant_target(db, session_id: int) -> Optional[Target]:
    """The target (shape of `resolve_participant_ref`) for a session KNOWN by its
    id, without going through a textual `ref`: its agent's identity, plus
    `session_id`/`session_code`/`session_role`. None if the session does not
    exist (race).
    """
    row = await db.fetchone(
        f"SELECT {_AGENT_COLS}, s.id AS session_id, s.code AS session_code, "
        "s.role AS session_role FROM sessions s JOIN agents a ON a.id = s.agent_id "
        "JOIN machines mc ON mc.id = a.machine_id WHERE s.id = ?", (session_id,))
    return Target.from_resolution(row) if row is not None else None


async def creator_identity(db, t: Thread) -> tuple[int, Optional[int]]:
    """The creator's identity: `(created_by, created_session)` if the thread's
    `createur` row carries that session: every thread created in v15;
    `(created_by, None)` otherwise: a historical thread (its creator row is at
    agent level, even if `created_session` is filled) or one created by the
    interface (human, without session).
    """
    if t.created_session is not None:
        row = await db.fetchone(
            "SELECT 1 FROM thread_participants WHERE thread_id = ? AND agent_id = ? "
            "AND session_id = ? AND role = 'createur'",
            (t.id, t.created_by, t.created_session))
        if row is not None:
            return (t.created_by, t.created_session)
    return (t.created_by, None)


def mandate_identity(t: Thread) -> tuple[Optional[int], Optional[int]]:
    """The delegate's identity: `(mandate_holder, mandate_session)`: NULL
    `mandate_session`: the whole agent (mandates from before v15). `(None,
    None)`: nobody. Delegates to `Fil.identite_mandataire`.
    """
    return t.mandate_holder_identity()


def holds(identity_: tuple[Optional[int], Optional[int]], agent_id: Optional[int],
          session_id: Optional[int]) -> bool:
    """Is the identity `(agent, session)` of a right the caller's? An agent-level
    identity (session None) covers all its sessions.
    """
    aid, sid = identity_
    return aid is not None and aid == agent_id and (sid is None or sid == session_id)


async def participants(db, thread_id: int) -> list[Participant]:
    """Participants in order of entry, with their identity and that of whoever
    brought them in. `session_id` and its code: a participant may be precise at
    session level, the reader sees which one.
    """
    rows = await db.fetchall(
        f"SELECT p.role, p.joined_at, p.reads_from, p.added_by, p.session_id, "
        "sc.code AS session_code, sc.role AS session_role, "
        "sc.presence AS presence, sc.presence_note AS presence_note, "
        "sc.presence_at AS presence_at, sc.ended_at AS session_ended_at, "
        # The push pause, which the user's composer says.
        "sc.push_paused_at AS session_push_paused_at, "
        f"{_AGENT_COLS}, "
        "ab.name AS added_by_name, ab.agent_type AS added_by_type, "
        "abm.name AS added_by_machine "
        "FROM thread_participants p JOIN agents a ON a.id = p.agent_id "
        "JOIN machines mc ON mc.id = a.machine_id "
        "LEFT JOIN sessions sc ON sc.id = p.session_id "
        "LEFT JOIN agents ab ON ab.id = p.added_by "
        "LEFT JOIN machines abm ON abm.id = ab.machine_id "
        "WHERE p.thread_id = ? ORDER BY p.joined_at, a.id", (thread_id,))
    return [Participant.depuis_row(r) for r in rows]


async def participants_of(db, thread_ids: list[int]) -> dict[int, list[Participant]]:
    """The participants of several threads in one query (interface card): thread
    -> participants in order of entry, with their identity. `session_id` and
    its code as in `participants`.
    """
    if not thread_ids:
        return {}
    marks = ",".join("?" * len(thread_ids))
    rows = await db.fetchall(
        "SELECT p.thread_id, p.role, p.session_id, sc.code AS session_code, "
        "sc.role AS session_role, sc.presence AS presence, "
        "sc.presence_note AS presence_note, sc.presence_at AS presence_at, "
        f"{_AGENT_COLS} "
        "FROM thread_participants p JOIN agents a ON a.id = p.agent_id "
        "JOIN machines mc ON mc.id = a.machine_id "
        "LEFT JOIN sessions sc ON sc.id = p.session_id "
        f"WHERE p.thread_id IN ({marks}) ORDER BY p.thread_id, p.joined_at, a.id",
        tuple(thread_ids))
    out: dict[int, list[Participant]] = {}
    for r in rows:
        out.setdefault(r.pop("thread_id"), []).append(Participant.depuis_row(r))
    return out


async def agent(db, agent_id: Optional[int]) -> Optional[dict]:
    if agent_id is None:
        return None
    return await db.fetchone(f"SELECT {_AGENT_COLS} FROM {_AGENT_FROM} WHERE a.id = ?",
                             (agent_id,))


async def agents(db, agent_ids) -> dict[int, dict]:
    """`agent` for several ids in ONE query (the thread list read one agent per
    query); id -> row.
    """
    ids = sorted({a for a in agent_ids if a is not None})
    if not ids:
        return {}
    marks = ", ".join("?" * len(ids))
    rows = await db.fetchall(f"SELECT {_AGENT_COLS} FROM {_AGENT_FROM} WHERE a.id IN ({marks})",
                             ids)
    return {r["agent_id"]: r for r in rows}


# -- humans ----------------------------------------------------------

async def human_participant(db, thread_id: int,
                            among: Optional[list[int]] = None) -> Optional[dict]:
    """The first human participant of the thread, by order of entry: the one on
    whose behalf the interface writes (the human only writes in their threads).
    None if no human participates. `parmi`, the human rows of the signed-in
    user (only they can sign); with the user's displayed name.
    """
    filter_value, params = "", [thread_id, identities.HUMAN_TYPE]
    if among is not None:
        filter_value = f"AND a.id IN ({','.join('?' * len(among))}) " if among else "AND 0 "
        params += list(among)
    return await db.fetchone(
        f"SELECT {_AGENT_COLS}, p.role, p.joined_at, p.reads_from, "
        "(SELECT u.display_name FROM users u WHERE u.id = a.user_id) AS display_name "
        "FROM thread_participants p JOIN agents a ON a.id = p.agent_id "
        "JOIN machines mc ON mc.id = a.machine_id "
        f"WHERE p.thread_id = ? AND a.agent_type = ? {filter_value}"
        "ORDER BY p.joined_at, a.id LIMIT 1", params)


async def threads_of_humans(db, humans: Optional[list[int]] = None) -> list[Thread]:
    """The OPEN threads where a human participates (closed ones have left "For
    You", they stay in Threads), "For You", from most recently active to
    oldest. Light by design: neither messages nor participants: extracts are
    read apart. The goal comes with the thread (no more current step, table
    `thread_steps` is no longer read). `humains`, the human rows of the
    signed-in user: the threads where one of them participates; None, any
    human.
    """
    filter_value, extra = "", []
    if humans is not None:
        filter_value = (f"AND a.id IN ({','.join('?' * len(humans))}) " if humans else "AND 0 ")
        extra = list(humans)
    rows = await db.fetchall(
        "SELECT t.id, t.type, t.subject, t.state, t.last_activity_at, t.goal, "
        "(SELECT max(m.id) FROM messages m WHERE m.thread_id = t.id) AS last_message_id "
        "FROM threads t "
        "WHERE t.state = 'ouvert' AND EXISTS ("
        "SELECT 1 FROM thread_participants p JOIN agents a ON a.id = p.agent_id "
        f"WHERE p.thread_id = t.id AND a.agent_type = ? {filter_value}) "
        "ORDER BY t.last_activity_at DESC, t.id DESC", (identities.HUMAN_TYPE, *extra))
    return [Thread.depuis_row(r) for r in rows]


async def resolve_agent(db, ref: str) -> list[dict]:
    """Designate an agent: its handle `name@machine`, or its name alone. Returns
    the candidates (0: unknown; 1: found; several: ambiguous, up to the route
    to say). `name@agora` designates the human of that name (whatever the
    machine of their row); their old shape `name@machine` remains an alias.
    """
    name, machine, humain = read_address(ref)
    if humain:
        return await db.fetchall(
            f"SELECT {_AGENT_COLS} FROM {_AGENT_FROM} WHERE a.name = ? AND a.agent_type = ? "
            "ORDER BY mc.name", (name, identities.HUMAN_TYPE))
    if machine is not None:
        return await db.fetchall(
            f"SELECT {_AGENT_COLS} FROM {_AGENT_FROM} WHERE a.name = ? AND mc.name = ?",
            (name, machine))
    return await db.fetchall(
        f"SELECT {_AGENT_COLS} FROM {_AGENT_FROM} WHERE a.name = ? ORDER BY mc.name", (name,))


# -- writing: entry and removal ---------------------------------------------

async def enter(db, thread_id: int, agent_id: int, added_by: Optional[int],
                history: bool, now: str, session_id: Optional[int] = None,
                event: Optional[str] = None, event_data: Optional[dict] = None,
                caused_by: tuple[Optional[int], Optional[int]] = (None, None),
                text_fn: Optional[Callable[[str, dict], str]] = None
                ) -> tuple[int, Optional[int]]:
    """Brings in a participant (at session level if `session_id` is given, at
    agent level otherwise; `join` passes the session). With history:
    `reads_from = 0`. Without: `reads_from` = the id the next message will
    carry, computed in the same transaction as the insertion (no message can
    slip in between). And in the same transaction the entry system line (event
    `invitation` or `jointure`, text derived from `event_data` by `texte_fn`,
    provided by the caller; `caused_by`: the identity performing the action,
    which its inbox excludes). Without history, the line carries id
    `reads_from`: the newcomer reads it. Returns (`reads_from`, line id or
    None). An agent not admitted to the thread (scope) does not enter: 404
    `domain/thread_scope.non_admis`, nothing is written.
    """
    async with db.transaction() as con:
        if not await pdb.admitted(con, thread_id, agent_id, session_id):
            raise dp.not_admitted(thread_id)
        if history:
            reads_from = 0
        else:
            cur = await con.execute("SELECT seq FROM sqlite_sequence WHERE name = 'messages'")
            row = await cur.fetchone()
            reads_from = (row[0] if row else 0) + 1
        await con.execute(
            "INSERT OR IGNORE INTO thread_participants (thread_id, agent_id, session_id, role, "
            "joined_at, added_by, reads_from) VALUES (?, ?, ?, 'membre', ?, ?, ?)",
            (thread_id, agent_id, session_id, now, added_by, reads_from))
        # The entry request is honored, it must no longer come back in "For
        # You" when the session leaves.
        await _withdraw_requests(con, thread_id, agent_id, session_id)
        mid = None
        if event is not None:
            mid = await messages.insert_system(con, thread_id, text_fn(event, event_data), now,
                                               caused_by_agent=caused_by[0],
                                               caused_by_session=caused_by[1],
                                               event=event, event_data=event_data)
    return reads_from, mid


async def _withdraw_requests(con, thread_id: int, agent_id: int,
                           session_id: Optional[int]) -> None:
    """Removes the entry requests honored by an entry (the session, or the whole
    agent if the entry is at agent level).
    """
    if session_id is None:
        await con.execute("DELETE FROM entry_requests WHERE thread_id = ? AND agent_id = ?",
                          (thread_id, agent_id))
    else:
        await con.execute("DELETE FROM entry_requests WHERE thread_id = ? AND session_id = ?",
                          (thread_id, session_id))


async def self_join(db, thread_id: int, agent_id: int, line: str, now: str,
                    event_data: Optional[dict] = None) -> int:
    """Entering a closed thread oneself (the human through the interface): for a
    thread where only the creator invites. In the same transaction: the
    agent-level participant row, the WHOLE history (`reads_from = 0`: the right
    is not chosen for the newcomer), and the system line announcing the entry.
    NULL `added_by`: nobody invited them, they entered; `insert_system` without
    `caused_by`: the action is the human's, who has neither inbox nor session
    to exclude from it (precedent of `open_line`). `line` is ALREADY the
    derived text (computed by the caller). Returns the system message id.
    Outside the thread's scope, 404 and nothing is written.
    """
    async with db.transaction() as con:
        if not await pdb.admitted(con, thread_id, agent_id):
            raise dp.not_admitted(thread_id)
        await con.execute(
            "INSERT INTO thread_participants (thread_id, agent_id, session_id, role, "
            "joined_at, added_by, reads_from) VALUES (?, ?, NULL, 'membre', ?, NULL, 0)",
            (thread_id, agent_id, now))
        # `event_data`: typed event `jointure`.
        return await messages.insert_system(con, thread_id, line, now,
                                            event="jointure",
                                            event_data=event_data)


async def remove_participant(db, thread_id: int, agent_id: int, who: str,
                             remover_agent_id: Optional[int], line: str, now: str,
                             session_id: Optional[int] = None,
                             remover_session_id: Optional[int] = None,
                             lift_mandate: Optional[str] = None,
                             event_data: Optional[dict] = None,
                             new_creator: Optional[tuple[int, Optional[int]]] = None,
                             agent_line: Optional[Sequence[int]] = None,
                             event: str = "retrait") -> int:
    """Removes a participant from the thread, in one transaction: `session_id`
    None, ALL the agent's rows (agent level and sessions); a session, its row
    only. With them goes everything that could still wake it through this
    thread: its delivery entries NOT received from this thread, and its OPEN
    request rows of this thread (a request of which nobody is a recipient any
    more no longer counts as open). `lift_mandate`: the register line when the
    removed one held the mandate (removal through the interface): the mandate
    is lifted (holder and session to NULL, floating mode: a fixed mandate
    without holder does not exist), recorded in the `mandat` register.
    `remover_*` None: the operator's action (no inbox to exclude). The action
    leaves its system line `line` (ALREADY composed by the caller); the
    receipts (`thread_receipts`) stay: harmless. Returns the system message id.
    `new_creator` `(agent, session)`: the creator leaves, creation passes to
    that participation row (`created_by`, `created_session`, and its `createur`
    role), in the same transaction. `ligne_agent` (see `retirer_lignes_in`).
    """
    async with db.transaction() as con:
        return await remove_participant_in(
            con, thread_id, agent_id, who, remover_agent_id, line, now, session_id=session_id,
            remover_session_id=remover_session_id, lift_mandate=lift_mandate,
            event_data=event_data, new_creator=new_creator, agent_line=agent_line,
            event=event)


async def remove_lines_in(con, thread_id: int, agent_id: int, session_id: Optional[int],
                            new_creator: Optional[tuple[int, Optional[int]]] = None,
                            agent_line: Optional[Sequence[int]] = None) -> None:
    """The removal itself, without a system line or mandate, inside the caller's
    transaction: the participation rows (the whole agent if `session_id` is
    None, otherwise only the session's row), creation handed to `new_creator`,
    the delivery entries NOT received and the OPEN request rows of this thread.
    `remove_participant_in` adds its line; migration v54 calls it alone for a
    mute of a closed thread (a departure without a line, `domain/mutes`).
    `ligne_agent` (the sessions that leave through it): `quitter` of a session
    participating through its agent's row: only that row goes (the named rows
    of other sessions stay), with what would wake the agent or those sessions
    through this thread.
    """
    if agent_line is not None:
        sids = tuple(agent_line)
        marks = ", ".join("?" * len(sids)) or "NULL"
        await con.execute("DELETE FROM thread_participants WHERE thread_id = ? AND agent_id = ? "
                          "AND session_id IS NULL", (thread_id, agent_id))
        scope = f"agent_id = ? AND (session_id IS NULL OR session_id IN ({marks}))"
        params = (agent_id, *sids)
    elif session_id is None:
        scope, params = "agent_id = ?", (agent_id,)
    else:
        scope, params = "agent_id = ? AND session_id = ?", (agent_id, session_id)
    if agent_line is None:
        await con.execute(f"DELETE FROM thread_participants WHERE thread_id = ? AND {scope}",
                          (thread_id, *params))
    if new_creator is not None:
        await con.execute(
            "UPDATE threads SET created_by = ?, created_session = ? WHERE id = ?",
            (new_creator[0], new_creator[1], thread_id))
        await con.execute(
            "UPDATE thread_participants SET role = 'createur' WHERE thread_id = ? "
            "AND agent_id = ? AND session_id IS ?", (thread_id, *new_creator))
    b_scope = scope.replace("agent_id", "to_agent").replace("session_id", "to_session")
    await con.execute(
        f"DELETE FROM breadcrumbs WHERE thread_id = ? AND {b_scope} AND received_at IS NULL",
        (thread_id, *params))
    await con.execute(
        f"DELETE FROM request_statuses WHERE {scope} AND done_at IS NULL "
        "AND message_id IN (SELECT id FROM messages WHERE thread_id = ?)",
        (*params, thread_id))


async def remove_participant_in(con, thread_id: int, agent_id: int, who: str,
                                remover_agent_id: Optional[int], line: str, now: str,
                                session_id: Optional[int] = None,
                                remover_session_id: Optional[int] = None,
                                lift_mandate: Optional[str] = None,
                                event_data: Optional[dict] = None,
                                new_creator: Optional[tuple[int, Optional[int]]] = None,
                                agent_line: Optional[Sequence[int]] = None,
                                event: str = "retrait") -> int:
    """`remove_participant` inside the caller's transaction (the withdrawal of an
    availability, a departure, make threads be left in their own transaction).
    Returns the system message id. `event`: `depart` for a voluntary departure,
    `retrait` otherwise.
    """
    await remove_lines_in(con, thread_id, agent_id, session_id, new_creator, agent_line)
    # `event_data`: typed event `retrait` (or `depart`).
    mid = await messages.insert_system(con, thread_id, line, now,
                                       caused_by_agent=remover_agent_id,
                                       caused_by_session=remover_session_id,
                                       event=event,
                                       event_data=event_data)
    if lift_mandate is not None:
        await con.execute(
            "UPDATE threads SET mandate_holder = NULL, mandate_session = NULL, "
            "mandate_since = NULL, mandate_mode = 'flottant' WHERE id = ?", (thread_id,))
        await insert_decision(con, thread_id, "mandat", lift_mandate, False, None, None,
                               mid, now)
    return mid
