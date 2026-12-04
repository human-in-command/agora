"""A session's inbox (§2.4): what the connector's stream serves. See
`db/delivery/__init__.py` for the overview of the package.

Two streams, each ordered by its increasing identifier (AUTOINCREMENT, never
reused): the messages of the threads the agent participates in, and its
delivery trail. The inbox cursor is the pair (message, delivery); its external
form, opaque to the client, is "<msg>.<ariane>".
`encode_cursor`/`decode_cursor` live in `domain.connector_delivery` (pure, no `db`
access): `encode_cursor` is imported above (used below); callers needing one or
the other go through `domain.connector_delivery` directly, not this module.

What the inbox SERVES is received: the thread read receipt advances as soon as
the page is served (`_receipts_served`), not only at the acknowledgement of the
delivering process (`accuse.acknowledge`).
"""

import json
from dataclasses import dataclass, replace
from typing import Optional

from ... import clock
from ...domain import announcements as da
from ...domain import secrets as dsecrets
from ...domain.connector_delivery import KIND_BREADCRUMB, KIND_MESSAGE, encode_cursor
from ...domain.events import clause_sans_livraison
from ...domain.external_view import external_view
from ...domain.message import est_demande
from .. import announcements as adb
from .. import availability as ddb
from .. import secrets as sdb
from ..messages import messages as mdb
from ..threads import thread_scope as pdb
from ._common import BREADCRUMBS_MINE
from .views import breadcrumbs_external, author_seen, recipient_seen

# The author's owner (rule 1: the user of their human row, otherwise that of
# their machine: the same expression as `db/threads/thread_scope`, machine under
# alias `mc`).
_OWNER = "CASE WHEN a.user_id IS NOT NULL THEN a.user_id ELSE mc.owner_user_id END"
# The author's name for the "external" mention (their human row: the user's
# displayed name).
_LABEL = "CASE WHEN a.user_id IS NOT NULL THEN u.display_name ELSE a.name END"

# Visible messages of a session: threads whose identity (agent, session) is a
# participant (at agent level (p.session_id NULL) or at the level of this
# precise session: another session of the same agent, named alone, is not
# enough), from `reads_from`, excluding deleted messages, and excluding "own"
# messages: those of the session itself, and those another session of its agent
# wrote BEFORE its start (the earlier history is re-read on demand; what a
# sister session writes afterwards is pushed: sessions of the same repository
# talk through Agora). The start is that of the session itself, never that of
# the session it resumes or relaunches: the former one's messages are all prior
# to it, dating from the former one would push them back: the very defect this
# corrects. A system message caused by the recipient's own action is not
# returned to it either (`messages.caused_by_agent`): whoever closes a thread
# knows they closed it; the other participants stay notified. The action is
# that of a SESSION (`caused_by_session`): only it is excluded, a sister
# session sees the renaming done by the other; a message from before v15
# (`caused_by_session` NULL) keeps the per-agent rule. Nobody sees the renaming
# come through their inbox: the line stays in the thread history, that is all.
# Life lines without a turn are not DELIVERED. They stay in the thread history
# (the interface reads them), but the connector's inbox does not return them: a
# trace wakes nobody, it is read at the next natural wake-up. Scope measured
# first: renaming (159 repositories / 47 spurious wake-ups in two days); then
# the addition of files to a working document. The rule lives in
# `domain/events.LIGNES_SANS_LIVRAISON` (event + key of its values: only the
# renaming of a SESSION is silent, that of the SUBJECT is still delivered).

# The clause comes from the rule (`events.clause_sans_livraison`), not from a
# copy: coded names, never user input.
_NO_DELIVERY = clause_sans_livraison("m")

_MSG_VISIBLE = ("JOIN thread_participants p ON p.thread_id = m.thread_id AND p.agent_id = ? "
                "AND (p.session_id IS NULL OR p.session_id = ?) ",
                "m.id > ? AND m.id >= p.reads_from AND m.deleted_at IS NULL AND m.archived_at IS NULL "
                "AND (m.author_session IS NULL OR m.author_session <> ?) "
                "AND (m.author_agent IS NULL OR m.author_agent <> ? OR m.created_at >= ?) "
                "AND (CASE WHEN m.caused_by_session IS NOT NULL "
                "THEN m.caused_by_session <> ? "
                "ELSE (m.caused_by_agent IS NULL OR m.caused_by_agent <> ?) END) "
                "AND NOT (" + _NO_DELIVERY + ")")


# Scope is checked again on EVERY delivery. A participation existing in the
# database is not enough: a thread where the agent is not admitted
# (`domain/thread_scope.admis`: another user's agent forced into a personal thread,
# any agent in a team thread) delivers nothing, neither message nor delivery
# entry. The set of refused threads is computed before the query
# (`hors_portee`); empty in the normal case, it adds nothing to the SQL.


def except_threads(column: str, excluded_ones, without_thread: bool = False) -> tuple[str, list]:
    """The clause that removes the `exclus` threads (and its parameters); empty
    without exclusions. `sans_fil`: a row without a thread (delivery,
    `thread_id` NULL) passes.
    """
    if not excluded_ones:
        return "", []
    ids = sorted(excluded_ones)
    clause = f"{column} NOT IN ({','.join('?' * len(ids))})"
    return (f"AND ({column} IS NULL OR {clause}) " if without_thread else f"AND {clause} "), ids


async def out_of_scope(db, agent_id: int, bc: int, session_id: Optional[int]) -> set[int]:
    """The threads where the agent participates, or where a delivery entry awaits
    it, and where it is not admitted, seen from `session_id` (in a team thread,
    only the liaison session is; a work session of the same agent receives
    nothing from it, even through a "whole agent" row).
    """
    rows = await db.fetchall(
        "SELECT thread_id FROM thread_participants WHERE agent_id = ? UNION "
        "SELECT thread_id FROM breadcrumbs WHERE to_agent = ? AND id > ? "
        "AND thread_id IS NOT NULL", (agent_id, agent_id, bc))
    return await pdb.refused_threads(db, agent_id, [r["thread_id"] for r in rows], session_id)


# The connector stream re-read, on each 0.5 s turn and for EVERY session, its
# out-of-scope threads, its listening teams and the owner of its agent (about
# ten queries per session). `contextes` reads them once per turn for all the
# sessions of the machine; `assembler_contextes` derives, per session, exactly
# what `hors_portee`, `equipes_a_l_ecoute` and `proprietaire_de` returned (no
# more mute).


@dataclass(frozen=True)
class Context:
    """What a session's inbox reads before its messages: the out-of-scope threads
    (`hors_portee`), the listening teams (`equipes_a_l_ecoute`), the owner of
    its agent (`proprietaire_de`).
    """
    excluded_ones: set
    ecoute: frozenset
    proprietaire: Optional[int]


def assemble_contexts(keys, participations, ariane, membres, scopes,
                        dispositions, now: str) -> dict[int, Context]:
    """The `Contexte` of each session in `cles` [(agent, session, delivery
    cursor)], from grouped reads: participations [{agent_id, thread_id}],
    delivery [{agent_id, thread_id, dernier}] (largest entry id per thread),
    `membres` (agent -> `Membre`, without a session), `portees` (thread ->
    `Portee`), non-withdrawn availabilities. Pure.
    """
    out = {}
    for agent_id, session_id, bc in keys:
        thread_set = {r["thread_id"] for r in participations if r["agent_id"] == agent_id}
        thread_set |= {r["thread_id"] for r in ariane
                 if r["agent_id"] == agent_id and r["dernier"] > bc}
        m = membres.get(agent_id)
        seen_value = replace(m, session=session_id) if m is not None else None
        out[session_id] = Context(
            excluded_ones=pdb.refused_among(thread_set, scopes, seen_value),
            ecoute=da.listening_teams(dispositions, session_id, now),
            proprietaire=m.proprietaire if m is not None else None)
    return out


async def contexts(db, keys: list[tuple[int, int, int]]) -> dict[int, Context]:
    """The `Contexte` of these sessions [(agent, session, delivery cursor)], in a
    few reads for all, whatever their number.
    """
    if not keys:
        return {}
    agents = sorted({a for a, _, _ in keys})
    marks = ",".join("?" * len(agents))
    # Participations (`dernier` NULL) and delivery (largest entry per thread,
    # beyond the smallest cursor) in one read.
    rows = await db.fetchall(
        f"SELECT DISTINCT agent_id, thread_id, NULL AS dernier FROM thread_participants "
        f"WHERE agent_id IN ({marks}) UNION ALL "
        f"SELECT to_agent, thread_id, max(id) FROM breadcrumbs "
        f"WHERE to_agent IN ({marks}) AND id > ? AND thread_id IS NOT NULL "
        f"GROUP BY to_agent, thread_id", (*agents, *agents, min(bc for _, _, bc in keys)))
    participations = [r for r in rows if r["dernier"] is None]
    ariane = [r for r in rows if r["dernier"] is not None]
    by_agent_map = await ddb.unremoved(db)
    membres = await pdb.membres(db, agents, {a: by_agent_map[a] for a in agents if a in by_agent_map})
    dispositions = [d for ds in by_agent_map.values() for d in ds]
    return assemble_contexts(keys, participations, ariane, membres,
                               await pdb.scopes(db, {r["thread_id"] for r in rows}),
                               dispositions, clock.now())


_INBOX_COLUMNS = (
    "SELECT m.id, m.thread_id, m.kind, m.author_agent, m.author_session, m.content, "
    "m.summary, m.reply_to, m.evidence, m.created_at, "
    "t.subject AS thread_subject, t.type AS thread_type, "
    "a.name AS author_name, a.agent_type AS author_type, a.repo AS author_repo, "
    "mc.name AS author_machine, sc.code AS author_session_code, "
    "sc.role AS author_session_role, "
    # What is needed to say "external" (owner and name of the author, team of
    # the thread).
    f"{_OWNER} AS author_owner, "
    f"{_LABEL} AS author_label, "
    "tm.name AS thread_team ")
_INBOX_JOINS = (
    "JOIN threads t ON t.id = m.thread_id "
    "LEFT JOIN agents a ON a.id = m.author_agent "
    "LEFT JOIN machines mc ON mc.id = a.machine_id "
    "LEFT JOIN sessions sc ON sc.id = m.author_session "
    "LEFT JOIN users u ON u.id = a.user_id "
    "LEFT JOIN teams tm ON tm.id = t.team_id ")


async def inbox_messages(db, agent_id: int, session_id: int, started_at: str,
                          after: int, limit: int, excluded_ones=()) -> list[dict]:
    except_value, ids = except_threads("m.thread_id", excluded_ones)
    return await db.fetchall(
        f"{_INBOX_COLUMNS}FROM messages m {_MSG_VISIBLE[0]}{_INBOX_JOINS}"
        f"WHERE {_MSG_VISIBLE[1]} {except_value}ORDER BY m.id LIMIT ?",
        (agent_id, session_id, after, session_id, agent_id, started_at, session_id, agent_id,
         *ids, limit))


# An announcement wakes the LISTENING liaisons of its team, participants of the
# thread or not. Participants already receive it through their participation;
# the others, through this second stream, on the same message cursor. Listening
# is re-checked on every delivery (active availability, listening, held by THIS
# session); only the announcements written since the session started, neither
# by its agent, nor deleted, nor withdrawn.
_ANNOUNCEMENT_VISIBLE = ("m.id > ? AND m.created_at >= ? AND m.author_agent <> ? ")


async def listening_teams(db, session_id: int) -> frozenset:
    """The teams whose listening liaison this session is, right now."""
    return da.listening_teams(await ddb.of_the_session(db, session_id), session_id,
                                 clock.now())


async def inbox_announcements(db, agent_id: int, session_id: int, started_at: str, after: int,
                         limit: int, ecoute) -> list[dict]:
    """The announcements of the `ecoute` teams in the threads where the session
    does not participate, from the message cursor.
    """
    if not ecoute:
        return []
    filter_value, teams = adb.outside_participation(ecoute)
    return await db.fetchall(
        f"{_INBOX_COLUMNS}FROM messages m {_INBOX_JOINS}"
        f"WHERE {_ANNOUNCEMENT_VISIBLE}AND {filter_value} ORDER BY m.id LIMIT ?",
        (after, started_at, agent_id, *teams, agent_id, session_id, limit))


def _merge(msgs: list[dict], announcements: list[dict], n: int) -> list[dict]:
    """The two message streams in one, by increasing number, without duplicates,
    `n` at most.
    """
    seen_set, out = set(), []
    for m in sorted(msgs + announcements, key=lambda r: r["id"]):
        if m["id"] not in seen_set:
            seen_set.add(m["id"])
            out.append(m)
    return out[:n]


# The emitter of a delivery entry, with its owner and what is needed to say
# "external": also read by `ariane.ariane_rows`.
BREADCRUMBS_COLUMNS = (
    "SELECT b.id, b.thread_id, b.kind, b.line, b.from_agent, b.created_at, "
    "t.subject AS thread_subject, a.name AS from_name, a.agent_type AS from_type, "
    "a.repo AS from_repo, mc.name AS from_machine, "
    f"{_OWNER} AS from_owner, {_LABEL} AS from_label, tm.name AS thread_team ")
BREADCRUMBS_JOINS = (
    "FROM breadcrumbs b LEFT JOIN threads t ON t.id = b.thread_id "
    "LEFT JOIN agents a ON a.id = b.from_agent "
    "LEFT JOIN machines mc ON mc.id = a.machine_id "
    "LEFT JOIN users u ON u.id = a.user_id "
    "LEFT JOIN teams tm ON tm.id = t.team_id ")


def breadcrumb_view(b: dict, lecteur: Optional[int]) -> dict:
    """A delivery entry as seen by its recipient (owner `lecteur`): someone else's
    emitter without machine or repository, and the "external" mention.
    """
    return {**author_seen(b, "from", lecteur), "external": breadcrumbs_external(b, lecteur)}


async def owner_of(db, agent_id: int) -> Optional[int]:
    """The recipient's owner: what is "one's own" in their inbox."""
    m = await pdb.member(db, agent_id)
    return m.proprietaire if m is not None else None


async def inbox_breadcrumbs(db, agent_id: int, session_id: int, after: int,
                        limit: int, excluded_ones=()) -> list[dict]:
    except_value, ids = except_threads("b.thread_id", excluded_ones, without_thread=True)
    return await db.fetchall(
        f"{BREADCRUMBS_COLUMNS}{BREADCRUMBS_JOINS}"
        f"WHERE {BREADCRUMBS_MINE} AND b.id > ? {except_value}ORDER BY b.id LIMIT ?",
        (agent_id, session_id, after, *ids, limit))


async def _requests(db, message_ids: list[int], agent_id: int,
                    session_id: Optional[int] = None,
                    lecteur: Optional[int] = None) -> dict[int, dict]:
    """Recipients of the requests of the page (`request_statuses` rows). `for_me`
    holds for the row of THIS session or of the whole agent; the recipient of a
    session row carries its `#code`. Someone else's (an owner other than
    `lecteur`) is read by its name, without machine.
    """
    if not message_ids:
        return {}
    marks = ",".join("?" * len(message_ids))
    rows = await db.fetchall(
        "SELECT r.message_id, r.agent_id, r.session_id, a.name, a.agent_type, "
        "mc.name AS machine, "
        f"ss.code AS session_code, {_OWNER} AS owner "
        "FROM request_statuses r JOIN agents a ON a.id = r.agent_id "
        "JOIN machines mc ON mc.id = a.machine_id "
        "LEFT JOIN sessions ss ON ss.id = r.session_id "
        f"WHERE r.message_id IN ({marks}) ORDER BY r.message_id, a.id, r.session_id",
        message_ids)
    out: dict[int, dict] = {}
    for r in rows:
        d = out.setdefault(r["message_id"], {"recipients": [], "for_me": False})
        d["recipients"].append(recipient_seen(r["name"], r["machine"], r["session_code"],
                                               r["owner"], lecteur, r["agent_type"]))
        if r["agent_id"] == agent_id and r["session_id"] in (None, session_id):
            d["for_me"] = True
    # An announcement has no named recipient; its block carries `announcement`
    # (team, up for grabs or taken by …).
    for mid, r in (await adb.announcements(db, message_ids)).items():
        d = out.setdefault(mid, {"recipients": [], "for_me": False})
        p = adb.taken_row(r)
        d["announcement"] = da.vue({"id": r["team_id"], "name": r["team_name"]}, p,
                                   {"name": p.nom} if p else None, agent_id, session_id)
    return out


async def pending_count(db, agent_id: int, session_id: int, started_at: str,
                        msg: int, bc: int, context_value: Optional[Context] = None) -> int:
    """Number of inbox elements beyond the cursor (the `total` of the page).
    Outside the threads where the agent is not admitted. `contexte`: read by
    the stream turn; absent, re-read here.
    """
    excluded_ones = (context_value.excluded_ones if context_value is not None
              else await out_of_scope(db, agent_id, bc, session_id))
    except_value, ids = except_threads("m.thread_id", excluded_ones)
    row = await db.fetchone(
        f"SELECT count(*) AS n FROM messages m {_MSG_VISIBLE[0]}WHERE {_MSG_VISIBLE[1]} {except_value}",
        (agent_id, session_id, msg, session_id, agent_id, started_at, session_id, agent_id,
         *ids))
    n = row["n"]
    ecoute = (context_value.ecoute if context_value is not None
              else await listening_teams(db, session_id))
    if ecoute:
        filter_value, teams = adb.outside_participation(ecoute)
        row = await db.fetchone(
            f"SELECT count(*) AS n FROM messages m WHERE {_ANNOUNCEMENT_VISIBLE}AND {filter_value}",
            (msg, started_at, agent_id, *teams, agent_id, session_id))
        n += row["n"]
    b_except, bids = except_threads("b.thread_id", excluded_ones, without_thread=True)
    row = await db.fetchone(
        f"SELECT count(*) AS n FROM breadcrumbs b WHERE {BREADCRUMBS_MINE} AND b.id > ? {b_except}",
        (agent_id, session_id, bc, *bids))
    return n + row["n"]


async def inbox_page(db, agent_id: int, session_id: int, started_at: str,
                     msg: int, bc: int, limit: int,
                     served_is_received: bool = True,
                     context_value: Optional[Context] = None) -> tuple[list[dict], bool]:
    """A page of the inbox from the cursor (msg, bc): the two streams merged by
    creation date, each in the order of its identifiers. Each element carries
    `cursor` = the inbox cursor once this element is consumed; acknowledging
    the cursor of the last dropped element is enough. Returns (elements, there
    are more). No more mute: no more `muted` shells; whoever no longer wants a
    thread leaves it. Serving the page already advances the thread read receipt
    of each served message (`_receipts_served`): what the inbox delivers is
    received, the acknowledgement of the delivering process is no longer the
    only one to say so. `served_is_received=False` (`ecoute=0` stream of a
    ZCode session): serving is NOT receiving: the message goes into a box the
    conversation only reads in a turn or through its watch, and may stay there
    (the "read" shown to the user was false: a message stayed in `unread/` of
    three boxes). The receipt then comes from the delivering process's
    acknowledgement, set at actual entry (`unread/` -> `read/`) and sent as
    soon as it is seen. `contexte`, read once per stream turn for all sessions
    (`contextes`); absent, each read is done here.
    """
    c = context_value
    excluded_ones = (c.excluded_ones if c is not None
              else await out_of_scope(db, agent_id, bc, session_id))
    msgs = await inbox_messages(db, agent_id, session_id, started_at, msg, limit + 1, excluded_ones)
    # The team's announcements, to a listening liaison.
    ecoute = c.ecoute if c is not None else await listening_teams(db, session_id)
    msgs = _merge(msgs, await inbox_announcements(db, agent_id, session_id, started_at, msg,
                                              limit + 1, ecoute),
                   limit + 1)
    crumbs = await inbox_breadcrumbs(db, agent_id, session_id, bc, limit + 1, excluded_ones)
    # The recipient's owner, for the "external" mention; and so as not to show
    # someone else's machine.
    lecteur = None
    if msgs or crumbs:
        lecteur = c.proprietaire if c is not None else await owner_of(db, agent_id)
    reqs = await _requests(db, [m["id"] for m in msgs if est_demande(m["kind"])], agent_id,
                           session_id, lecteur)
    # A message announcing a secret carries, for a recipient session and as
    # long as it is not erased, the delivered text (instruction and plaintext)
    # in place of the thread text. Only the inbox reads it.
    secrets = await sdb.for_the_inbox(db, [m["id"] for m in msgs if m["kind"] == "message"],
                                      session_id)
    # A free-text system line is "external" depending on the owner of whoever
    # set it.
    set_ones = await mdb.setters(db, [m["id"] for m in msgs if m["author_agent"] is None])
    items: list[dict] = []
    i = j = 0
    cur_msg, cur_bc = msg, bc
    while len(items) < limit and (i < len(msgs) or j < len(crumbs)):
        take_msg = j >= len(crumbs) or (
            i < len(msgs) and msgs[i]["created_at"] <= crumbs[j]["created_at"])
        if take_msg:
            m = author_seen(msgs[i], "author", lecteur)
            i += 1
            cur_msg = m["id"]
            m["request"] = reqs.get(m["id"]) if est_demande(m["kind"]) else None
            sx = secrets.get(m["id"])
            if sx is not None:
                m["content"] = dsecrets.content_for(m["content"], sx["clair"],
                                                     bool(sx["destinataire"]),
                                                     m["author_label"], sx["note"])
            m["evidence_count"] = len(json.loads(m["evidence"])) if m["evidence"] else 0
            proprietaire, nom = set_ones.get(m["id"], (m["author_owner"], m["author_label"]))
            m["external"] = external_view(proprietaire, lecteur, nom, m["thread_team"])
            items.append({"cursor": encode_cursor(cur_msg, cur_bc), "kind": KIND_MESSAGE,
                          "row": m})
        else:
            b = breadcrumb_view(crumbs[j], lecteur)
            j += 1
            cur_bc = b["id"]
            items.append({"cursor": encode_cursor(cur_msg, cur_bc), "kind": KIND_BREADCRUMB,
                          "row": b})
    more = i < len(msgs) or j < len(crumbs)
    if served_is_received:
        await _receipts_served(db, session_id, items)
    return items, more


async def _receipts_served(db, session_id: int, items: list[dict]) -> None:
    """The thread read receipt of what the inbox has just served: for each thread
    of which the page carries a message, `thread_receipts.received_upto`
    advances to the largest served id, never backwards, in the session's wake
    mode: that of its acknowledgement, the delivering process sets the same.
    Field case: a message delivered by the inbox (dropped into the session
    during a turn) but not yet acknowledged (the ZCode delivering process
    defers its acknowledgement until actual entry) let the guard "one does not
    write without having received" refuse a POST on an already read message;
    the data becomes true on serving. Delivery entries are not thread messages:
    they advance nothing. What remains BEYOND the cursor, not served, is not
    received: the guard keeps its rule.
    """
    per_thread: dict[int, int] = {}
    for it in items:
        if it["kind"] == KIND_MESSAGE:
            row = it["row"]
            tid = row["thread_id"]
            per_thread[tid] = max(per_thread.get(tid, 0), row["id"])
    if not per_thread:
        return
    now = clock.now()
    async with db.transaction() as con:
        cur = await con.execute("SELECT wake_mode FROM sessions WHERE id = ?",
                                (session_id,))
        row = await cur.fetchone()
        if row is None:
            return
        for tid, upto in per_thread.items():
            await con.execute(
                "INSERT INTO thread_receipts (session_id, thread_id, received_upto, "
                "received_at, mode) VALUES (?, ?, ?, ?, ?) "
                "ON CONFLICT (session_id, thread_id) DO UPDATE SET "
                "  received_at = CASE WHEN excluded.received_upto > received_upto "
                "                     THEN excluded.received_at ELSE received_at END, "
                "  mode = CASE WHEN excluded.received_upto > received_upto "
                "              THEN excluded.mode ELSE mode END, "
                "  received_upto = max(received_upto, excluded.received_upto)",
                (session_id, tid, upto, now, row[0]))
