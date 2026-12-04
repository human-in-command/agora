"""Delivery by the machine's connector: a single stream per machine, batch
acknowledgements, the claim of a session.

The connector (the service of the `agora` client, token of ITS machine):

1. **claims** a session it serves (`revendiquer`), once it has taken the
   session's delivery lock on the machine;
2. **waits** (`attendre`): a long-poll for ALL its sessions: per session, its
   delivery cursor (the connector's; absent: the last acknowledged at Agora),
   whether it "listens" (Claude Code: the stream counts as wait and pulse;
   ZCode: no, it is its watch that beats) and the state of its turn. Each
   session's page is that of the inbox (`delivery.inbox_page`: participant,
   paused, nothing of its own), re-read at each step
   (`long_poll.poll_interval`): a turn first reads the largest message and the
   largest delivery entry; only the sessions whose cursor is below them
   re-read, and their state, scope and listening teams are read once for all; a
   session that has just returned an empty page is not re-read during the wait
   as long as these maxima have not moved;
3. **acknowledges** in batch (`accuser`): each session's cursor advances, never
   backwards, in its wake mode.

The stream returns right away if a session of the machine has just been claimed
without being in the request: the connector re-reads its list (a new session
does not wait for the current wait to end).
"""

from __future__ import annotations

import asyncio
from datetime import timedelta
from typing import Awaitable, Callable, Optional

from .. import shutdown, clock
from ..db import delivery, identities
from ..db.delivery import inbox
from ..db import connector_delivery as ldb
from ..db import messages as mdb
from ..domain import connector_delivery as dl
from ..domain import written_presence as pe
from ..errors import AgoraError, champ_invalide, field
from . import secrets

DEFAULT_LIMIT = 100
MAX_LIMIT = 200


async def claim(db, machine_id: int, session_id: int, livreur: str) -> dict:
    """The session `session_id` (of THIS machine, open) is from now on served by
    `livreur`. 404 unknown (also another machine's), 409 ended.
    """
    row = await ldb.session(db, session_id)
    r = dl.common_refusal(row, machine_id, session_id)
    if r is not None:
        if r["code"] == "inconnue":
            raise AgoraError(404, "inconnu", why=f"Unknown session {session_id}.",
                             what_to_do="Claim an open session of this host "
                                        "(GET /v2/poste/sessions).", session_id=session_id)
        succ = await identities.successor(db, session_id)
        raise AgoraError(409, "session_terminee",
                         why=f"Session {session_id} is closed ({row.get('end_reason')}).",
                         what_to_do=(f"Serve session {succ}, which took over." if succ else
                                     "Nothing to serve: the session is closed."),
                         session_id=session_id, successor=succ)
    now = clock.now()
    await ldb.set_deliverer(db, session_id, livreur, now)
    row = await ldb.session(db, session_id)
    return {"session_id": session_id, "code": row["code"], "livreur": row["livreur"],
            "livreur_le": row["livreur_le"], "wake_mode": row["wake_mode"],
            "agent_type": row["agent_type"], "push_paused": row["push_paused_at"] is not None}


async def acknowledge_message(db, machine_id: int, acks: list) -> dict:
    """The connector's acknowledgements, in batch: each one is accepted (the
    cursor stored) or refused (code, reason), writing nothing for a refused
    one.
    """
    lignes = await ldb.sessions(db, [a["session_id"] for a in acks])
    to_set, refused_ones = dl.sort_acks(acks, lignes, machine_id, dl.decode_cursor,
                                         await delivery.max_ids(db))
    out = list(refused_ones)
    now = clock.now()
    for sid, agent_id, (msg, bc), mode in to_set:
        new = await delivery.acknowledge(db, sid, agent_id, msg, bc, mode, now)
        # The acknowledgement beyond a secret says it has been received; nobody
        # waits any more, the plaintext is erased.
        await secrets.after_ack(db, sid, new[0])
        # An acknowledgement is a sign of life of the session (for ZCode, the
        # acknowledgement of a real entry).
        await identities.touch_session(db, sid, agent_id, now)
        out.append({"session_id": sid, "pris": True,
                    "curseur": dl.encode_cursor(*new)})
    return {"accuses": out}


def to_read(departure: tuple, maxima: tuple) -> bool:
    """Can the inbox of a session at cursor `depart` (message, delivery) return
    anything, when `maxima` are the largest message and the largest delivery
    entry of the database? It only returns what is beyond the cursor: otherwise
    the page is empty without reading it.
    """
    return departure[0] < maxima[0] or departure[1] < maxima[1]


def relire(departure: tuple, maxima: tuple, seen_set: Optional[tuple]) -> bool:
    """Does a turn re-read a session's inbox: an element beyond its cursor
    (`a_lire`), and maxima other than `vus`, those read before its last empty
    page in this wait (None: not read yet). An empty page does not advance the
    cursor; without `vus`, a session below the global maximum (9 out of 10 in
    production) was re-read on every turn. Nothing is lost: a message or
    delivery entry written since moves the maxima.
    """
    return to_read(departure, maxima) and maxima != seen_set


def candidates(claims: list, maxima: tuple, empty_ones: dict) -> list:
    """The sessions a turn re-reads (`relire`), in request order; `vides`: session
    -> maxima seen before its last empty page.
    """
    return [p for p in claims if relire(p.departure, maxima, empty_ones.get(p.session_id))]


def empties_after(empty_ones: dict, read_ones, full_ones: set, maxima: tuple) -> dict:
    """The memory of empty pages after a turn, without touching `vides`: a session
    read (`lues`) returning nothing remembers `maxima`, read BEFORE its read
    (an element written between the two will move them); a session that
    returned something (`pleines`) forgets; a session not read keeps its
    memory.
    """
    out = dict(empty_ones)
    for sid in read_ones:
        if sid in full_ones:
            out.pop(sid, None)
        else:
            out[sid] = maxima
    return out


def servable(ligne: Optional[dict]) -> bool:
    """Is the session (its `ldb.sessions` row) still served by the stream: open,
    claimed by the connector, not paused from push: the rule of `ldb.servable`,
    on an already read row.
    """
    return bool(ligne) and ligne["ended_at"] is None and ligne["livreur"] == ldb.CONNECTOR \
        and ligne["push_paused_at"] is None


def to_serve(claims: list, maxima: tuple, lignes: dict) -> list:
    """The sessions whose inbox a turn reads: an element beyond their cursor
    (`a_lire`), and still servable (`lignes`: `ldb.sessions`).
    """
    return [p for p in claims
            if to_read(p.departure, maxima) and servable(lignes.get(p.session_id))]


async def _read_pages(db, claims: list, limite: int,
                      empty_ones: dict) -> tuple[list, dict, dict]:
    """A turn: the inbox page of each session taken, right now, for those that
    have one: nothing if push is paused, nothing either if the session was
    closed during the wait (the following stream will refuse it). At rest, one
    read (the maxima); otherwise, the state, scope and listening of all in a
    few reads, then the messages and delivery of each. `vides`, the memory of
    empty pages of the wait (`candidates`, `vides_apres`). Returns the pages,
    the context of each session read and the updated memory.
    """
    maxima = await delivery.max_ids(db)
    lire = candidates(claims, maxima, empty_ones)
    if not lire:
        return [], {}, empty_ones
    lignes = await ldb.sessions(db, [p.session_id for p in lire])
    servables = to_serve(lire, maxima, lignes)
    ctx = await inbox.contexts(db, [(p.agent_id, p.session_id, p.departure[1])
                                     for p in servables])
    out = []
    for p in servables:
        c = ctx[p.session_id]
        msg, bc = p.departure
        items, plus = await delivery.inbox_page(db, p.agent_id, p.session_id, p.started_at,
                                                msg, bc, limite,
                                                served_is_received=p.ecoute and not p.blocked_row,
                                                context_value=c)
        if items:
            out.append((p, items, plus))
    return out, ctx, empties_after(empty_ones, [p.session_id for p in servables],
                                 {p.session_id for p, _, _ in out}, maxima)


async def attendre(db, config, machine_id: int, machine: str, demande: dict,
                   disconnected: Callable[[], Awaitable[bool]], item_view) -> Optional[dict]:
    """The machine's stream. `demande`: `{attendre, sessions: [{session_id, apres,
    ecoute, etat}], limite}`. `vue_element(item, regards, pours, me, lecteur)`:
    the shape of an inbox element (`routes/inbox.item_view`); `lecteur`: the
    owner of the served session. Returns None if the connector disconnected
    during the wait.
    """
    cfg = config.long_poll
    waiting = demande.get("attendre", 25)
    if not (0 <= waiting <= cfg.max_timeout):
        raise champ_invalide(
            why=f"attendre: must be between 0 and {cfg.max_timeout} s (received: {waiting}).",
            what_to_do=f"Wait at most {cfg.max_timeout} s per request, then retry.",
            fields=field("attendre", f"between 0 and {cfg.max_timeout}"))
    limite = min(int(demande.get("limite") or DEFAULT_LIMIT), MAX_LIMIT)
    start_at = clock.now()
    requested = list(demande.get("sessions") or [])
    lignes = await ldb.sessions(db, [d["session_id"] for d in requested])
    claims, refused_ones = dl.sort_stream(requested, lignes, machine_id, dl.decode_cursor)
    # The delivery blockage told by the connector, written when it changes.
    by_sid = {int(d["session_id"]): d for d in requested}
    for p in claims:
        raison = dl.blockage_reported(by_sid[p.session_id], lignes[p.session_id])
        if raison is not None:
            await delivery.set_blockage(db, p.session_id, raison, start_at)
    for r in refused_ones:
        if r["code"] == "terminee":
            r["successeur"] = await identities.successor(db, r["session_id"])
    are_listening = [p for p in claims if p.ecoute]
    # The stream counts as pulse and sign of life of the sessions that listen;
    # not for ZCode (that is its watch). In one transaction for the whole call,
    # wait included when it fits in the pulse window: it then expires on its
    # own, without erasure at the end (`presence_ecrite.effacer_attente`).
    erase_record = pe.clear_wait(waiting, config.pulse.window_s)
    await identities.beat_stream(
        db, [(p.session_id, p.agent_id, p.etat) for p in are_listening], start_at,
        jusqua=None if erase_record or waiting <= 0 else
        clock.format_dt(clock.parse(start_at) + timedelta(seconds=waiting)))

    pages, ctx, empty_ones = await _read_pages(db, claims, limite, {})
    timed_out, to_reread = False, False
    if not pages and waiting > 0:
        loop = asyncio.get_running_loop()
        fin = loop.time() + waiting
        jusqua = clock.format_dt(clock.now_dt() + timedelta(seconds=waiting))
        for p in are_listening if erase_record else ():
            await delivery.set_waiting(db, p.session_id, jusqua)
        try:
            while True:
                if await disconnected():
                    return None
                reste = fin - loop.time()
                if reste <= 0:
                    timed_out = True
                    break
                # At service shutdown, the wait returns its empty page right
                # away; the connector reconnects.
                if await shutdown.attendre(min(cfg.poll_interval, reste)):
                    timed_out = True
                    break
                # A session just claimed by the connector, absent from its
                # request: it re-reads its list and comes back right away.
                if await ldb.claimed_since(db, machine_id, start_at,
                                                 [p.session_id for p in claims]):
                    to_reread = True
                    break
                pages, ctx, empty_ones = await _read_pages(db, claims, limite, empty_ones)
                if pages:
                    break
        finally:
            for p in are_listening if erase_record else ():
                await delivery.set_waiting(db, p.session_id, None)
    sessions = []
    for p, items, plus in pages:
        if p.ecoute and not p.blocked_row:
            await delivery.mark_read(db, p.session_id, clock.now())
        ids = [i["row"]["id"] for i in items if i["kind"] == dl.KIND_MESSAGE]
        viewings = await mdb.viewings_of(db, ids)
        for_whoms = await mdb.pour_of(db, ids)
        total = await delivery.pending_count(db, p.agent_id, p.session_id, p.started_at,
                                             *p.departure, context_value=ctx[p.session_id])
        sessions.append({
            "session_id": p.session_id,
            "items": [item_view(i, viewings, for_whoms, (p.agent_id, p.session_id),
                                  ctx[p.session_id].proprietaire) for i in items],
            "next_cursor": items[-1]["cursor"], "total": total, "plus": plus})
    return {"machine": machine, "sessions": sessions, "refusees": refused_ones,
            "servies": [p.session_id for p in claims], "timed_out": timed_out,
            "a_relire": to_reread}
