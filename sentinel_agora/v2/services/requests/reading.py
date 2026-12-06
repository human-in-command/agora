"""The views on a request: recipients, body, lists and answer already given
(`routes/requests.py`). See `services/demandes/__init__.py` for the overview of
the package.
"""

from __future__ import annotations

import json
from datetime import timedelta
from typing import Mapping, Optional

from ... import clock
from ...db import identities
from ...db import messages as mdb
from ...db import threads as tdb
from ...db.threads import thread_scope as pdb
from ...domain import sharing as dpart
from ...domain import ownership
from ...domain.request_rules import open_one
from ...domain.thread_row import Thread
from ...domain.message import Message, est_demande
from ...domain.participant import Participant
from ...domain.pulse import MODE_LABELS
from ...errors import AgoraError
from ...views import identity, message_view
from ._common import unknown_one
from .announcements import blocks as announced_blocks


def state_of(r: dict) -> str:
    if r["done_at"] is not None:
        return "fini"
    if r["started_at"] is not None:
        return "en_cours"
    if r["received_at"] is not None:
        return "recu"
    return "en_attente"


def status_line(r: dict, today=None) -> str:
    """`name — received hh:mm (mode) · in progress hh:mm (≈n min) · done hh:mm:
    "…"`.
    """
    today = today or clock.now_dt().astimezone(clock.PARIS).date()
    parts = []
    if r["received_at"] is not None:
        mode = MODE_LABELS.get(r["received_mode"], r["received_mode"])
        parts.append(f"received {clock.hm(r['received_at'], today)} ({mode})")
    if r["started_at"] is not None:
        eta = f" (≈{r['eta_minutes']} min)" if r["eta_minutes"] else ""
        parts.append(f"in progress {clock.hm(r['started_at'], today)}{eta}")
    if r["done_at"] is not None:
        parts.append(f'done {clock.hm(r["done_at"], today)}: "{r["result"]}"')
    code = f"#{r['session_code']}" if r.get("session_code") else ""
    return f"{r['name']}{code} — " + (" · ".join(parts) if parts else "not received yet")


def status_view(r: dict, today=None, *, to_self: bool) -> dict:
    # `agent` carries the recipient session (None: the whole agent). Someone
    # else's recipient without handle, machine or repository.
    return {
        "agent": dpart.identity_line_of(
            identity(r, r.get("session_id"), r.get("session_code"), r.get("session_role")),
            to_self),
        "state": state_of(r),
        "received_at": r["received_at"], "received_mode": r["received_mode"],
        "received_session": r["received_session"],
        "started_at": r["started_at"], "eta_minutes": r["eta_minutes"],
        "done_at": r["done_at"], "result": r["result"],
        "line": status_line(r, today),
    }


def _for(r: dict, me: Optional[int], my_session: Optional[int]) -> bool:
    """Is the row `r` that of the identity (agent `me`, session `my_session`)? A
    session row is only its own.
    """
    return (me is not None and r["agent_id"] == me
            and (r.get("session_id") is None or r["session_id"] == my_session))


def request_block(rows: list[dict], me: Optional[int],
                  my_session: Optional[int] = None, *,
                  owners: Mapping[int, Optional[int]],
                  lecteur: Optional[int]) -> dict:
    """The `request` block of a request: one status line per recipient.
    `proprietaires` (agent -> owner, `proprietaires_de`) and `lecteur` decide
    who is shown in full.
    """
    today = clock.now_dt().astimezone(clock.PARIS).date()
    views = [status_view(r, today, to_self=ownership.owns(
        lecteur, owners.get(r["agent_id"]))) for r in rows]
    return {
        "recipients": views,
        "open": sum(1 for v in views if open_one(v["state"])),
        "for_me": any(_for(r, me, my_session) for r in rows),
        "text": "\n".join(v["line"] for v in views),
    }


async def owners_of(db, agent_ids) -> dict[int, Optional[int]]:
    """Agent -> its owner."""
    return {a: p for a, (p, _) in (await pdb.authors(db, agent_ids)).items()}


async def with_requests(db, views: list[dict], me: Optional[int],
                        my_session: Optional[int] = None,
                        via_writer: bool = False,
                        humans: frozenset = frozenset(), *,
                        lecteur: Optional[int]) -> list[dict]:
    """Adds `request` to each message view: the block for a request, null
    otherwise. `via_ecriture` reads the status rows on the write connection:
    reading back a request that THIS request has just posted (see
    `vue_apres_poster`: the read connection may hold a frozen snapshot and
    report the rows of a committed request as absent). `humains`: the human
    rows of the interface reader, to say whether the take of an announcement is
    theirs. `lecteur`: the user on whose behalf we read.
    """
    ids = [v["id"] for v in views if est_demande(v["kind"])]
    rows = (await mdb.statuses_via_ecriture(db, ids) if via_writer
            else await mdb.statuses(db, ids))
    owners = await owners_of(
        db, [r["agent_id"] for lignes in rows.values() for r in lignes])
    # An announcement (whole team) has no named recipient; its block carries
    # `announcement` (team, up for grabs or taken by …) and its readable line.
    announcements = await announced_blocks(db, ids, me, my_session, humans, lecteur=lecteur)
    for v in views:
        v["request"] = (request_block(rows[v["id"]], me, my_session,
                                      owners=owners, lecteur=lecteur)
                        if est_demande(v["kind"]) else None)
        a = announcements.get(v["id"])
        if a is not None:
            v["request"]["announcement"] = a
            v["request"]["text"] = (f"announcement to the whole team {a['team']['name']} — "
                                    f"{a['line']}")
    return views


def late_of(r: dict, asked_at, now, late_after_min: int) -> Optional[str]:
    """Why this recipient is late, or None [a choice, the design being silent]:
    done -> never; in progress with an estimate -> beyond `started_at + eta`;
    otherwise -> `late_after_min` minutes after the request. (Moved here from
    `routes/ui.py` then `routes/requests.py`: the list of open questions
    addressed to a human serves the interface AND the sessions.)
    """
    if r["done_at"] is not None:
        return None
    if r["started_at"] is not None and r["eta_minutes"]:
        due = clock.parse(r["started_at"]) + timedelta(minutes=r["eta_minutes"])
        if now > due:
            return f"estimate exceeded by {int((now - due).total_seconds() // 60)} min"
        return None
    waited = int((now - asked_at).total_seconds() // 60)
    if waited < late_after_min:
        return None
    step = ("in progress" if r["started_at"] is not None else
            "received, not done" if r["received_at"] is not None else "not received yet")
    return f"{step} for {waited} min since the request"


def questions_items(rows: list[dict], now, late_after_min: int) -> list[dict]:
    """The `questions` list of "For You" and of `GET /v2/questions-ouvertes`: one
    entry per open request addressed to a human (the first waiting human row
    designates the human concerned), the body of the question and its age.
    `rows`: those of `mdb.open_for_humans`.
    """
    items, seen = [], set()
    for r in rows:
        if r["id"] in seen:
            continue
        seen.add(r["id"])
        human = {"received_at": r["h_received_at"], "started_at": r["h_started_at"],
                 "eta_minutes": r["h_eta_minutes"], "done_at": r["h_done_at"]}
        items.append({
            "request_id": r["id"], "thread_id": r["thread_id"],
            "thread_subject": r["thread_subject"],
            # The question ITSELF (UX feedback: the choices arrived without the
            # question): the summary if set, otherwise the start of the body.
            # The WHOLE question (cut at 300 characters, the user was reading
            # questions amputated of their end without knowing it).
            "content": (r["content"] or r["summary"] or "").strip(),
            "author_handle": identities.handle(r["author_name"], r["author_machine"],
                                               r.get("author_type")),
            # The AUTHOR session of the request (its code and its role), so
            # that the user knows which session they answer; null if the
            # message has no session.
            "author_session_code": r.get("author_session_code"),
            "author_session_role": r.get("author_session_role"),
            # The author's repository, shown small (hidden for someone else's
            # agent, `ui.question_vue`).
            "author_repo": r.get("author_repo"),
            "created_at": r["created_at"],
            # No more `age_min` (it moved every minute, the poll's 304 was
            # dead): the age is computed on the client side from `created_at`.
            "options": json.loads(r["options"]) if r["options"] else None,
            "recommandee": r["recommandee"],
            "late": late_of(human, clock.parse(r["created_at"]), now, late_after_min),
        })
    return items


async def identity_of(db, agent_id: Optional[int]) -> Optional[dict]:
    """The identity returned for an agent by its id, null for None (repondu_par,
    retire_par: nullable).
    """
    return identity(await tdb.agent(db, agent_id))


async def load(db, message_id: int, what_to_do: Optional[str] = None) -> Message:
    """A request by the id of its message; 404 `inconnu` otherwise (or if the
    message is not a request).
    """
    m = await mdb.get(db, message_id)
    if m is None or not m.est_demande:
        raise unknown_one(message_id, what_to_do) if what_to_do is not None else unknown_one(message_id)
    return m


async def full_view(db, m: Message, t: Thread, me: Optional[Participant], agent_id: Optional[int],
                       session_id: Optional[int], *, lecteur: Optional[int]) -> dict:
    """The full view of a request read back: its message (`request` block
    included), its `reponse`, its `retrait`, the thread that carries it. 404 if
    it precedes the caller's entry without history into the thread.
    """
    if m.id < (me.reads_from if me else 0):
        raise AgoraError(
            404, "inconnu",
            why=f"Request {m.id} predates your history-less entry into thread "
                f"{t.id}: it cannot be read.",
            what_to_do="A participant of the thread can invite you with history.",
            resource="request", id=m.id, thread_id=t.id)
    view = (await with_requests(db, [message_view(m)], agent_id, session_id,
                                lecteur=lecteur))[0]
    owners = await owners_of(db, [m.repondu_par, m.retire_par])

    async def qui(agent: Optional[int]) -> Optional[dict]:
        # Who answered, who withdrew: someone else's, by their name.
        return dpart.identity_line_of(await identity_of(db, agent),
                                 ownership.owns(lecteur, owners.get(agent)))
    view["reponse"] = (
        {"options": json.loads(m.reponse_options) if m.reponse_options else [],
         "texte": m.reponse_texte, "repondu_a": m.repondu_a,
         "repondu_par": await qui(m.repondu_par)}
        if m.repondu_a is not None else None)
    view["retrait"] = (
        {"raison": m.retire_raison, "retire_a": m.retire_a,
         "retire_par": await qui(m.retire_par)}
        if m.retire_a is not None else None)
    view["thread"] = {"id": t.id, "subject": t.subject, "type": t.type,
                      "state": t.state}
    return view


async def status_view_of(db, message_id: int, mine_id: int, agent_id: Optional[int],
                     session_id: Optional[int], *, lecteur: Optional[int]) -> tuple[dict, dict]:
    """After `poser_statut`: (the view of the set row, the whole `request` block)."""
    rows = (await mdb.statuses(db, [message_id]))[message_id]
    block = request_block(rows, agent_id, session_id, lecteur=lecteur,
                          owners=await owners_of(db, [r["agent_id"] for r in rows]))
    status = next(v for v, r in zip(block["recipients"], rows) if r["id"] == mine_id)
    return status, block


async def thread_listing(db, thread_id: int, reads_from: int, open_ones: bool, offset: int,
                       limit: int, agent_id: Optional[int],
                       session_id: Optional[int], *,
                       lecteur: Optional[int]) -> tuple[list[dict], int]:
    """The requests of the thread, each with its row per recipient."""
    rows, total = await mdb.thread_requests(db, thread_id, reads_from, open_ones, offset, limit)
    items = await with_requests(db, [message_view(r) for r in rows], agent_id, session_id,
                                lecteur=lecteur)
    return items, total


async def my_listing(db, agent_id: Optional[int], open_ones: bool, offset: int, limit: int,
                      session_id: Optional[int], *,
                      lecteur: Optional[int]) -> tuple[list[dict], int]:
    """The requests waiting for this session (its own, plus those of its whole
    agent), with `thread` and `mine` (its own row).
    """
    rows, total = await mdb.my_requests(db, agent_id, open_ones, offset, limit, session_id)
    items = await with_requests(db, [message_view(m) for m, _ in rows], agent_id, session_id,
                                lecteur=lecteur)
    stats = await mdb.statuses(db, [m.id for m, _ in rows])
    for item, (m, extra) in zip(items, rows):
        item["thread"] = {"id": m.thread_id, "subject": extra["thread_subject"],
                          "type": extra["thread_type"]}
        item["mine"] = next(v for v, x in zip(item["request"]["recipients"], stats[m.id])
                            if _for(x, agent_id, session_id))
    return items, total


async def view_after_answer(db, request_id: int, mid: int, *,
                            lecteur: Optional[int]) -> tuple[dict, dict]:
    """After `repondre_question` (`POST /v2/ui/reponse`): (the view of the message
    signed by the human, the `request` block of the request).
    """
    view = message_view(await mdb.get(db, mid))
    rows = (await mdb.statuses(db, [request_id]))[request_id]
    block = request_block(rows, None, lecteur=lecteur,
                          owners=await owners_of(db, [r["agent_id"] for r in rows]))
    return view, block
