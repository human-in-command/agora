"""Threads: creation, reading, listing, renaming (§1.3 of the design).

Queries for closed threads and renaming. Split out of `db/threads.py`.
"""

from dataclasses import replace
from datetime import datetime
from typing import Optional

from ... import clock
from ...domain import access as daccess
from ...domain import freshness
from ...domain import thread_scope as dp
from ...domain.thread_row import Thread
from .. import messages
from . import thread_scope as pdb
from .registry import insert_decision

# The threads an identity (agent, session) sees: those where it participates,
# at agent level (session_id NULL) or at the level of this precise session.
# Another session of the same agent, named alone, is not enough. (Shared with
# `cycle.due`.)
VISIBLE = ("(EXISTS (SELECT 1 FROM thread_participants p "
           "WHERE p.thread_id = t.id AND p.agent_id = ? "
           "AND (p.session_id IS NULL OR p.session_id = ?)))")


async def get(db, thread_id: int) -> Optional[Thread]:
    row = await db.fetchone("SELECT *, access AS acces FROM threads WHERE id = ?", (thread_id,))
    return Thread.depuis_row(row) if row is not None else None


async def by_ids(db, thread_ids: list[int]) -> list[Thread]:
    """The threads by their ids, one query (overview): what the list and sheet
    read of them: subject, state, type, last activity.
    """
    if not thread_ids:
        return []
    marks = ",".join("?" * len(thread_ids))
    rows = await db.fetchall(
        f"SELECT id, subject, state, type, last_activity_at FROM threads "
        f"WHERE id IN ({marks})", thread_ids)
    return [Thread.depuis_row(r) for r in rows]


def _tier_filter(palier: str, now: datetime, cfg) -> tuple[str, list]:
    """The tier in SQL, from the same thresholds as `freshness.palier` (bounds
    included on the same side): it is never stored. An archived thread is at
    the archived tier, whatever the day's thresholds (`shown_palier`).
    """
    c = {k: clock.format_dt(v) for k, v in freshness.cutoffs(now, cfg).items()}
    if palier == freshness.ARCHIVE:
        return "(t.state = 'archive' OR t.last_activity_at <= ?)", [c[freshness.ARCHIVE]]
    live = "t.state <> 'archive' AND "
    if palier == freshness.COLD:
        return (live + "t.last_activity_at <= ? AND t.last_activity_at > ?",
                [c[freshness.COLD], c[freshness.ARCHIVE]])
    if palier == freshness.WARM:
        return (live + "t.last_activity_at <= ? AND t.last_activity_at > ?",
                [c[freshness.WARM], c[freshness.COLD]])
    return live + "t.last_activity_at > ?", [c[freshness.WARM]]


def _list_filter(agent_id: Optional[int], state: Optional[str], type_: Optional[str],
                 palier: Optional[str] = None, now: Optional[datetime] = None,
                 cfg=None, session_id: Optional[int] = None,
                 among: Optional[list[int]] = None) -> tuple[str, list]:
    # The threads where the identity (agent, session) is a participant (§2.5).
    # `agent_id` None: the operator. `parmi`, the threads of its scope
    # (`db/threads/thread_scope`: those its user sees, or those where the agent is
    # admitted); None, no bound: the Network view only.
    where = [VISIBLE] if agent_id is not None else ["1 = 1"]
    params: list = [agent_id, session_id] if agent_id is not None else []
    if among is not None:
        where.append(f"t.id IN ({','.join('?' * len(among))})" if among else "0")
        params.extend(among)
    if state:
        where.append("t.state = ?")
        params.append(state)
    if type_:
        where.append("t.type = ?")
        params.append(type_)
    if palier:
        clause, extra = _tier_filter(palier, now, cfg)
        where.append(clause)
        params.extend(extra)
    return " AND ".join(where), params


async def count_for(db, agent_id: Optional[int], state: Optional[str], type_: Optional[str],
                    palier: Optional[str] = None, now: Optional[datetime] = None,
                    cfg=None, session_id: Optional[int] = None,
                    among: Optional[list[int]] = None) -> int:
    where, params = _list_filter(agent_id, state, type_, palier, now, cfg, session_id, among)
    row = await db.fetchone(f"SELECT count(*) AS n FROM threads t WHERE {where}", params)
    return row["n"]


async def list_for(db, agent_id: Optional[int], state: Optional[str], type_: Optional[str],
                   limit: int, offset: int, palier: Optional[str] = None,
                   now: Optional[datetime] = None, cfg=None,
                   session_id: Optional[int] = None,
                   among: Optional[list[int]] = None) -> list[Thread]:
    """`open_requests`: non-deleted requests where a recipient has not finished,
    readable by the caller (id >= `reads_from`). `parmi`: the scope bound, see
    `_list_filter`.
    """
    where, params = _list_filter(agent_id, state, type_, palier, now, cfg, session_id, among)
    rows = await db.fetchall(
        "SELECT t.*, t.access AS acces, (SELECT count(*) FROM thread_participants p WHERE p.thread_id = t.id) "
        "AS participants_count, "
        "EXISTS (SELECT 1 FROM thread_participants p WHERE p.thread_id = t.id "
        "AND p.agent_id = ? AND (p.session_id IS NULL OR p.session_id = ?)) "
        "AS is_participant, "
        "(SELECT count(*) FROM messages m WHERE m.thread_id = t.id AND m.kind = 'demande' "
        "AND m.deleted_at IS NULL AND m.withdrawn_at IS NULL "
        "AND m.id >= COALESCE((SELECT p.reads_from FROM "
        "thread_participants p WHERE p.thread_id = t.id AND p.agent_id = ? "
        "AND (p.session_id IS NULL OR p.session_id = ?) "
        "ORDER BY p.session_id IS NULL LIMIT 1), 0) "
        "AND EXISTS (SELECT 1 FROM request_statuses rs WHERE rs.message_id = m.id "
        "AND rs.done_at IS NULL)) AS open_requests "
        f"FROM threads t WHERE {where} ORDER BY t.last_activity_at DESC, t.id DESC "
        "LIMIT ? OFFSET ?",
        [agent_id, session_id, agent_id, session_id, *params, limit, offset])
    return [Thread.depuis_row(r) for r in rows]


async def create(db, type_: str, subject: str, creator: int,
                 session_id: Optional[int],
                 members: list[tuple[int, Optional[int]]], human_quote: Optional[str],
                 refers_to: Optional[int], now: str, mandate_mode: str = "flottant",
                 mandate_take: bool = False, human_spoke_at: Optional[str] = None,
                 mandate_line: Optional[str] = None, mandate_entry: Optional[str] = None,
                 quote_entry: Optional[str] = None,
                 creator_session_id: Optional[int] = None,
                 open_line: Optional[str] = None,
                 open_event_data: Optional[dict] = None,
                 open_caused_by: tuple[Optional[int], Optional[int]] = (None, None),
                 portee: Optional[dp.Scope] = None,
                 acces: Optional[str] = None,
                 creator_absent: bool = False) -> int:
    """Creates the thread and its participants: the creator, then the members (the
    whole history, `reads_from = 0`: there is none yet). `creator_absent`: the
    thread "without me": the creator has NO participation row (the anti-journal
    guard then requires at least two members, counted by the service; the
    mandate taken at creation is refused by the service, a non-participant does
    not hold it). `members`: each its full identity `(agent_id, session_id)`:
    None: agent-level participant; a session id: session level.
    `creator_session_id`: the creator's level: their session (the route passes
    `session_id`), None for a human creator. The mandate taken at creation is
    held by that session. `session_id` NULL for a human creator: the interface
    opens a thread on behalf of the user, who has no session (column
    `created_session` is nullable). A member is only skipped if it is the EXACT
    duplicate of the creator's row: "same agent, another session" is inserted
    as a full member. In the same transaction: the mandate taken by the creator
    (`mandate_take`: first row of `mandate_transfers`, `mandat` register entry,
    text `mandate_entry`), the user's words recorded "said by the user"
    (`quote_entry`, no longer used since broadcast was removed), and
    `open_line`: the first line of the thread when creation comes from the
    interface: None for creation by session, which writes nothing (the
    announcement is the delivery invitation). `open_event_data`: the first line
    is the typed event `ouverture`, and creation by session writes it too;
    `open_caused_by`: the identity `(agent, session)` of the creator, which its
    inbox excludes (NULL for the human). `open_line` is ALREADY the text
    derived from the event (`domain/events.texte`): computed by the caller,
    stored as is. The thread is personal, to the creator's owner
    (`domain/thread_scope.personnelle`); a member not admitted to it (another user's
    agent) refuses creation, nothing is written (`domain/thread_scope.non_admis`,
    404). The services refuse it beforehand, with its reference; this is the
    database guard. `portee` (None: personal): a team thread requires the
    creator to be admitted (a human member of the team) like its members.
    `acces` (`libre` | `invitation`, `domain/access.initial`): not specified,
    `libre` for a personal thread, `invitation` for a team thread.
    """
    async with db.transaction() as con:
        return await create_in(
            con, type_, subject, creator, session_id, members, human_quote, refers_to, now,
            mandate_mode=mandate_mode, mandate_take=mandate_take, human_spoke_at=human_spoke_at,
            mandate_line=mandate_line, mandate_entry=mandate_entry, quote_entry=quote_entry,
            creator_session_id=creator_session_id, open_line=open_line,
            open_event_data=open_event_data, open_caused_by=open_caused_by, portee=portee,
            acces=acces, creator_absent=creator_absent)


async def create_in(con, type_: str, subject: str, creator: int,
                    session_id: Optional[int],
                    members: list[tuple[int, Optional[int]]], human_quote: Optional[str],
                    refers_to: Optional[int], now: str, mandate_mode: str = "flottant",
                    mandate_take: bool = False, human_spoke_at: Optional[str] = None,
                    mandate_line: Optional[str] = None, mandate_entry: Optional[str] = None,
                    quote_entry: Optional[str] = None,
                    creator_session_id: Optional[int] = None,
                    open_line: Optional[str] = None,
                    open_event_data: Optional[dict] = None,
                    open_caused_by: tuple[Optional[int], Optional[int]] = (None, None),
                    portee: Optional[dp.Scope] = None,
                    acces: Optional[str] = None,
                    creator_absent: bool = False) -> int:
    """`create` inside the caller's transaction (the take of an announcement and
    its 1-1 thread go together). Returns the thread id.
    """
    proprietaire = await pdb.creator_owner(con, creator)
    if proprietaire is None:
        raise dp.not_admitted()
    p = portee or dp.personal(proprietaire)
    if portee is not None and not dp.admitted(
            p, await pdb.member(con, creator, creator_session_id)):
        raise dp.not_admitted()
    # Each member seen from its session (in a team thread, an agent only enters
    # through its liaison session).
    others_list = await pdb.membres(con, [aid for aid, _ in members])
    if any(not dp.admitted(p, replace(others_list.get(aid, dp.Member(None)), session=sid))
           for aid, sid in members):
        raise dp.not_admitted()
    cur = await con.execute(
        "INSERT INTO threads (type, subject, created_by, created_session, created_at, "
        "last_activity_at, refers_to, human_quote, mandate_mode, mandate_holder, "
        "mandate_session, mandate_since, scope, owner_user_id, team_id, team_visibility, "
        "access, creator_absent) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
        (type_, subject, creator, session_id, now, now, refers_to, human_quote,
         mandate_mode, creator if mandate_take else None,
         session_id if mandate_take else None, now if mandate_take else None,
         p.scope, p.owner_user_id, p.team_id, p.team_visibility,
         daccess.initial(acces, p.scope), int(creator_absent)))
    tid = cur.lastrowid
    # "Without me": no row for the creator; `threads` keeps their identity
    # (created_by/created_session) and the mark `creator_absent` gives them
    # back the creator kind (close, rename, access).
    if not creator_absent:
        await con.execute(
            "INSERT INTO thread_participants (thread_id, agent_id, session_id, role, joined_at, "
            "added_by, reads_from) VALUES (?, ?, ?, 'createur', ?, NULL, 0)",
            (tid, creator, creator_session_id, now))
    for aid, msid in members:
        if (aid, msid) == (creator, creator_session_id):
            continue
        await con.execute(
            "INSERT OR IGNORE INTO thread_participants (thread_id, agent_id, session_id, "
            "role, joined_at, added_by, reads_from) VALUES (?, ?, ?, 'membre', ?, ?, 0)",
            (tid, aid, msid, now, creator))
    if quote_entry is not None:
        await insert_decision(con, tid, "decision", quote_entry, True, creator,
                               session_id, None, now)
    if mandate_take:
        await con.execute(
            "INSERT INTO mandate_transfers (thread_id, from_agent, to_agent, "
            "human_spoke_at, line, session_id, at) VALUES (?, NULL, ?, ?, ?, ?, ?)",
            (tid, creator, human_spoke_at, mandate_line, session_id, now))
        await insert_decision(con, tid, "mandat", mandate_entry, False, creator,
                               session_id, None, now)
    if open_line is not None:
        # The thread opened by the interface carries its first line: where it
        # comes from, who opened it. Without a causing author: the action is
        # the human's, who has neither inbox nor session to exclude from it.
        await messages.insert_system(con, tid, open_line, now,
                                     caused_by_agent=open_caused_by[0],
                                     caused_by_session=open_caused_by[1],
                                     event="ouverture",
                                     event_data=open_event_data)
    return tid


async def rename(db, thread_id: int, old: str, new: str, agent_id: int, session_id: int,
                 line: str, now: str, event_data: Optional[dict] = None) -> int:
    # The system message excludes the session of the action, not the agent.
    """Renames, and leaves two traces in the same transaction: a system message
    (all participants receive it) and a `renommage` entry in the register,
    which points to this message. Returns the system message id. `event_data`:
    the line is the typed event `renommage` (`line` is the derived text,
    services/thread_actions.renommer).
    """
    async with db.transaction() as con:
        await con.execute("UPDATE threads SET subject = ? WHERE id = ?", (new, thread_id))
        mid = await messages.insert_system(con, thread_id, line, now,
                                           caused_by_agent=agent_id,
                                           caused_by_session=session_id,
                                           event="renommage",
                                           event_data=event_data)
        await con.execute(
            "INSERT INTO decisions (thread_id, kind, text, said_by_human, author_agent, "
            "session_id, message_id, created_at) VALUES (?, 'renommage', ?, 0, ?, ?, ?, ?)",
            (thread_id, line[:500], agent_id, session_id, mid, now))
    return mid


async def set_acces(db, thread_id: int, acces: str, agent_id: Optional[int],
                    session_id: Optional[int], line: str, now: str,
                    event_data: Optional[dict] = None) -> int:
    """Sets the thread access (`libre` | `invitation`) and leaves its system line
    in the same transaction (event `renommage`, key `acces`: the CHECK of
    `messages.event` is frozen; the line wakes nobody,
    `LIGNES_SANS_LIVRAISON`). Returns the system message id.
    """
    async with db.transaction() as con:
        await con.execute("UPDATE threads SET access = ? WHERE id = ?", (acces, thread_id))
        return await messages.insert_system(con, thread_id, line, now,
                                            caused_by_agent=agent_id,
                                            caused_by_session=session_id,
                                            event="renommage", event_data=event_data)


async def open_to_the_team(db, thread_id: int, now: str, *, user_id: Optional[int],
                            agent_id: Optional[int] = None,
                            session_id: Optional[int] = None) -> bool:
    """The hidden thread (visibility `participants`) becomes visible to its whole
    team, and the audit log says so (an agent, in its owner's name; otherwise
    the user). False if the thread was not (or no longer) hidden: nothing is
    written.
    """
    async with db.transaction() as con:
        cur = await con.execute(
            "UPDATE threads SET team_visibility = 'team' WHERE id = ? "
            "AND scope = 'team' AND team_visibility = 'participants'", (thread_id,))
        if cur.rowcount != 1:
            return False
        kind = "agent" if agent_id is not None else ("user" if user_id is not None
                                                      else "system")
        await con.execute(
            "INSERT INTO audit_log (at, actor_kind, actor_user_id, actor_agent_id, "
            "actor_session_id, on_behalf_of_user_id, action, object_type, object_id) "
            "VALUES (?, ?, ?, ?, ?, ?, 'thread.open_to_team', 'thread', ?)",
            (now, kind, user_id if kind == "user" else None, agent_id, session_id, user_id,
             thread_id))
    return True
