"""The pending invitation and the entry request: the delivery trail as a control
plane. The pure decisions are in `domain/invitations.py`; here, the writes and
the signals.

- `poser`: `services/thread_actions.py` (inviter, ouvrir, ouvrir_1a1) calls it instead of
  entry at agent level when the target has no open session. A system line in
  the thread ("X invited by Y — waiting…"), no delivery entry: the agent has
  nobody to wake yet.
- `apres_declaration`: `POST /v2/sessions` (new or resumed session, not an
  attachment) makes the session enter every thread waiting for it, at session
  level, with the history chosen at invitation time; system line in the thread,
  `invitation` delivery entry to the session; the welcome sheet says so
  (`acceptees_par`). Due: expired; archived thread: cancelled.
- `expirer`: the sweeper expires the due invitations (line in the thread).
- `signaler_demande`: a non-participant's entry request, to the thread's
  creator only: a `signal` delivery entry to its session (the whole agent if it
  is closed); a human creator reads it in "For You" (`demandes_pour_humain`).
"""

from __future__ import annotations

from typing import Optional

from .. import clock, context
from ..errors import AgoraError
from ..actor import Actor
from ..db import delivery, identities
from ..db import invitations as idb
from ..db import threads as tdb
from ..domain import directory as da
from ..domain import capabilities as dc
from ..domain import events as ev
from ..domain import invitations as di
from ..domain import sharing as dpart
from ..domain.thread_row import Thread
from ..domain.identity import Target
from ..domain.session import Session
from ..presentation.breadcrumbs import ARIANE_LINE_MAX, ariane_line


def attente_h() -> float:
    return float(context.current().invitations.attente_h)


def interval_min() -> float:
    return float(context.current().invitations.demande_intervalle_min)


def _by_of(kind: str) -> str:
    return kind if kind in ("agent", "humain", "operateur") else "agent"


def warning(handle: str, expire_le: str) -> str:
    """The line returned to whoever invites (the `avertissement` field)."""
    return (f"{handle} n'a aucune session ouverte : l'invitation attend sa prochaine session, "
            f"qui entrera dans le fil (expire le {expire_le}).")


async def replace_existing(db, thread_id: int, agent_id: int) -> None:
    """The pending invitation of the agent in this thread, if there is one, is
    replaced by the spawn of its session (cancelled, without a line: the spawn
    line says so).
    """
    inv = await idb.open_for(db, thread_id, agent_id)
    if inv is not None:
        await idb.close(db, inv["id"], "annulee", clock.now())


def _session_name(row: Session) -> str:
    """Delegates to `domain.capabilities.nom_cible`: handle and name (role, otherwise
    code) in a single computation, not recomposed here.
    """
    return dc.target_name(identities.handle(row.name, row.machine), row.code, row.role)


async def _expire_one(db, inv: dict, handle: str, now: str) -> bool:
    data = {"par": _by_of(inv["invited_by_kind"]), "qui": inv["invited_by_label"],
            "invite": handle, "attente": "expiree",
            "depuis": di.hour(clock.parse(inv["created_at"])),
            "expire_le": di.hour(clock.parse(inv["expires_at"]))}
    line = ev.texte("invitation", data) if inv.get("thread_state") != "archive" else None
    return await idb.close(db, inv["id"], "expiree", now, inv["thread_id"], line,
                           data if line else None)


async def apres_declaration(db, agent_id: int, session_id: int) -> list[int]:
    """An agent's new session takes its pending invitations: it enters each
    thread, at session level. Returns the threads entered.
    """
    pending = await idb.open_of_agent(db, agent_id)
    if not pending:
        return []
    row = await identities.get_session(db, session_id)
    if row is None:
        return []
    agent = await tdb.agent(db, agent_id)
    handle = identities.handle(agent["name"], agent["machine"], agent["agent_type"])
    # `row` (Session) already joins the agent: same name/machine as `agent`; no
    # more recomposed dict to force them.
    nom = _session_name(row)
    now_dt = clock.now_dt()
    now = clock.format_dt(now_dt)
    entered = []
    for inv in pending:
        if di.expired_invitation(clock.parse(inv["expires_at"]), now_dt):
            await _expire_one(db, inv, handle, now)
            continue
        if inv["thread_state"] == "archive":
            await idb.close(db, inv["id"], "annulee", now)
            continue
        depuis = di.hour(clock.parse(inv["created_at"]))
        data = {"par": _by_of(inv["invited_by_kind"]), "qui": inv["invited_by_label"],
                "invite": nom, "historique": bool(inv["history"]), "attente": "acceptee",
                "depuis": depuis}
        mid = await idb.accept(db, inv["id"], inv["thread_id"], agent_id, session_id,
                               inv["reads_from"], inv["invited_by"], now,
                               ev.texte("invitation", data), data)
        if mid is None:
            continue
        entered.append(inv["thread_id"])
        # The inviting agent, someone else's, without its machine.
        of_value = (await delivery.agent_seen_by(db, inv["invited_by"],
                                          await delivery.owner_of(db, agent_id))
              if inv["invited_by_kind"] == "agent" and inv["invited_by"] is not None
              else inv["invited_by_label"])
        line = ariane_line(f"Invitation de {of_value} (en attente "
                           f"depuis le {depuis}) dans le fil", inv["thread_id"],
                           inv["thread_subject"])
        await delivery.emit(db, [(agent_id, session_id)], inv["thread_id"], "invitation", line,
                            inv["invited_by"], now)
    return entered


async def expirer(db) -> list[int]:
    """The sweeper: due invitations become `expiree`, a line in the thread says so
    (except an archived thread). Returns their ids.
    """
    now = clock.now()
    out = []
    for inv in await idb.due(db, now):
        handle = identities.handle(inv["agent_name"], inv["agent_machine"])
        if await _expire_one(db, inv, handle, now):
            out.append(inv["id"])
    return out


def pending_view(r: dict, my: set) -> dict:
    """A pending invitation as the welcome sheet shows it (who, by whom, since,
    deadline). Someone else's invitee and inviter (their agent is not in `mes`,
    the reader's agents) are read by their name, without machine; the operator
    keeps its label. Pure.
    """
    return {"agent": dpart.signature_of(identities.handle(r["agent_name"], r["agent_machine"]),
                                        r["agent_id"] in my),
            "invite_par": dpart.signature_of(r["invited_by_label"], r["invited_by"] in my),
            "historique": bool(r["history"]),
            "depuis": r["created_at"], "expire_le": r["expires_at"]}


async def for_thread(db, thread_id: int, my: set) -> list[dict]:
    """The visible state of the pending invitations of a thread (its view), for
    the reader whose agents are `mes`.
    """
    return [pending_view(r, my) for r in await idb.of_thread(db, thread_id)]


async def accepted_by(db, session_id: int) -> list[dict]:
    """What the welcome sheet says to the session: the threads that were waiting
    for it.
    """
    return [{"thread_id": r["thread_id"], "subject": r["thread_subject"],
             "depuis": r["created_at"], "invite_par": r["invited_by_label"]}
            for r in await idb.accepted_by_session(db, session_id)]


# -- asking to enter
# ----------------------------------------------------------------

async def latest_request(db, session_id: int, thread_id: int):
    at = await idb.last_request(db, session_id, thread_id)
    return clock.parse(at) if at else None


SUBJECT_MIN = 12  # what is kept at least of the subject in a request line


def request_line(qui: str, motif: str, thread_id: int, sujet: str) -> str:
    """The delivery line of an entry request, 200 characters at most, thread link
    included: the reason is shortened first (it is whole in the response and in
    `entry_requests`), then the subject.
    """
    empty_one = ariane_line(di.request_line(qui, ""), thread_id, "")
    room = ARIANE_LINE_MAX - len(empty_one) - SUBJECT_MIN
    if len(motif) > room:
        motif = motif[:max(room - 1, 0)] + "…"
    return ariane_line(di.request_line(qui, motif), thread_id, sujet)


def refusal_line(by_who: str, motif: str, thread_id: int, sujet: str) -> str:
    """Delivery line notifying the requester that their entry request has been
    refused (200 characters at most, thread link included).
    """
    empty_one = ariane_line(di.join_refusal_line(by_who, ""), thread_id, "")
    room = ARIANE_LINE_MAX - len(empty_one) - SUBJECT_MIN
    if motif and len(motif) > room:
        motif = motif[:max(room - 1, 0)] + "…"
    return ariane_line(di.join_refusal_line(by_who, motif), thread_id, sujet)


async def recipient_request(db, t: Thread) -> Optional[da.Recipient]:
    """The creator of the thread, who receives the request
    (`domain/annuaire.destinataire_demande`): its creating session, or the one
    that succeeded it by relaunch; the whole agent if it is closed or if it
    created the thread at agent level; its human row for "For You".
    """
    agent_id, session_id = await tdb.creator_identity(db, t)
    if agent_id is None:
        return None
    row = (await tdb.agents(db, [agent_id])).get(agent_id)
    heir_id = await identities.heir(db, session_id) if session_id is not None else None
    session_row = await identities.get_session(db, heir_id) if heir_id is not None else None
    return da.recipient_request(
        creator_agent=agent_id,
        creator_human=row is not None and row["agent_type"] == di.HUMAN_TYPE,
        heir_session=heir_id,
        session_close=session_row is None or session_row.ended_at is not None)


async def report_request(db, caller_actor: Actor, t: Thread, motif: str, qui: str) -> dict:
    """Records the request and signals it to the creator of the thread, and to
    them only: by delivery if it is an agent; a human reads it in "For You"
    (the recorded request is enough: `demandes_pour_humain`). `qui`: the
    address of the requesting session (`handle#role`), the one the creator
    replays to invite it. Returns `{"thread_id", "demande_id", "qui", "motif",
    "prevenus", "canal"}`; `prevenus`: the creator (a list, empty if the thread
    has none).
    """
    now = clock.now()
    did = await idb.add_request(db, t.id, caller_actor.agent_id, caller_actor.session_id, motif, now)
    dest = await recipient_request(db, t)
    names: list[str] = []
    if dest is not None:
        row = (await tdb.agents(db, [dest.agent_id])).get(dest.agent_id)
        names = [identities.handle(row["name"], row["machine"], row["agent_type"])] if row else []
        if dest.canal == da.BREADCRUMBS:
            line = request_line(qui, motif, t.id, t.subject)
            await delivery.emit(db, [(dest.agent_id, dest.session_id)], t.id, "signal", line,
                                caller_actor.agent_id, now)
    return {"thread_id": t.id, "demande_id": did, "qui": qui, "motif": motif,
            "prevenus": names, "canal": dest.canal if dest is not None else None}


async def requests_for_human(db, human_ids: list[int], now_dt) -> list[dict]:
    """The entry requests that "For You" shows to the user, in the threads created
    by their human rows `humains` (`domain/annuaire.demandes_a_montrer`: the
    latest per session, not yet entered, thread not archived, less than
    `attente_h` hours).
    """
    rows = await idb.requests_for_creators(db, human_ids)
    for r in rows:
        r["created_at"] = clock.parse(r["created_at"])
    return da.requests_to_show(rows, now_dt, attente_h())


async def ignore_request(db, request_id: int, human_ids: list[int]) -> dict:
    """The creator (or the co-participating human) removes the request from "For
    You", without notifying the agent (nothing is written in the thread or
    sent). 404 if the request is not theirs or no longer exists.
    """
    r = await idb.request_of_creators(db, request_id, human_ids)
    if r is None or not da.ignorable_request(r, human_ids):
        raise AgoraError(
            404, "inconnu", why=f"No join request {request_id} for you.",
            what_to_do="Pending requests: GET /v2/ui/pour-toi.",
            resource="demande_entree", id=request_id)
    n = await idb.delete_requests_of(db, r["thread_id"], r["session_id"])
    return {"demande_id": request_id, "thread_id": r["thread_id"], "retirees": n}


async def reject_human_request(db, request_id: int, human_ids: list[int], *,
                                 by_who: str, author_id: Optional[int],
                                 reason_raw: Optional[str] = None) -> dict:
    """The human explicitly refuses an entry request from "For You" with an
    optional reason: removes the request and notifies the requesting session
    through its delivery trail.
    """
    motif = di.clean_refusal_reason(reason_raw)
    r = await idb.request_of_creators(db, request_id, human_ids)
    if r is None or not da.ignorable_request(r, human_ids):
        raise AgoraError(
            404, "inconnu", why=f"No join request {request_id} for you.",
            what_to_do="Pending requests: GET /v2/ui/pour-toi.",
            resource="demande_entree", id=request_id)
    n = await idb.delete_requests_of(db, r["thread_id"], r["session_id"])
    now = clock.now()
    line = refusal_line(by_who, motif, r["thread_id"], r["thread_subject"] or "")
    await delivery.emit(db, [(r["agent_id"], r["session_id"])], r["thread_id"],
                        "signal", line, author_id, now)
    cible = f"{identities.handle(r['name'], r['machine'])}#{r['session_code']}"
    return {"demande_id": request_id, "thread_id": r["thread_id"],
            "retirees": n, "prevenu": cible, "motif": motif}


def _matches_requested_target(r: dict, cible: str) -> bool:
    """Says whether `r` matches `cible` (numeric id `#7`/`7`, session code, handle
    `name@machine`, `name`, or `name@machine#role|code`).
    """
    c = cible.strip()
    if c.startswith("#") and c[1:].isdigit():
        return r["id"] == int(c[1:])
    if c.isdigit():
        return r["id"] == int(c)
    handle = identities.handle(r["name"], r["machine"], r.get("agent_type"))
    code = r.get("session_code") or ""
    role = (r.get("session_role") or "").strip()
    cl = c.lower()
    candidats = {code.lower(), r["name"].lower(), handle.lower(), f"{handle}#{code}".lower()}
    if role:
        candidats.add(f"{handle}#{role}".lower())
        candidats.add(role.lower())
    return cl in candidats


async def reject_request(db, caller_actor: Actor, t: Thread, cible: Optional[str],
                          motif: str, by_who: str) -> dict:
    """A thread participant refuses an open entry request and notifies the
    requesting session through its delivery trail.
    """
    open_rows = await idb.requests_of_thread(db, t.id)
    if not open_rows:
        raise AgoraError(
            404, "aucune_demande_entree",
            why=f"No pending join request in thread {t.id}.",
            what_to_do="Nothing to refuse (the session may have already joined or ended).",
            thread_id=t.id)
    c = (cible or "").strip()
    if not c:
        if len(open_rows) > 1:
            names = ", ".join(
                f"{identities.handle(r['name'], r['machine'])}#{r['session_code']}"
                for r in open_rows)
            raise AgoraError(
                409, "cible_requise",
                why=f"{len(open_rows)} join requests are pending in thread {t.id}: specify who to refuse.",
                what_to_do=f"agora refuse-join {t.id} <session_or_address> [--reason \"…\"] ({names}).",
                thread_id=t.id)
        kept_rows = open_rows
    else:
        kept_rows = [r for r in open_rows if _matches_requested_target(r, c)]
        if not kept_rows:
            names = ", ".join(
                f"{identities.handle(r['name'], r['machine'])}#{r['session_code']}"
                for r in open_rows)
            raise AgoraError(
                404, "demande_entree_inconnue",
                why=f"No open join request for `{c}` in thread {t.id}.",
                what_to_do=f"Open join requests in this thread: {names}.",
                thread_id=t.id)
        if len(kept_rows) > 1:
            codes = ", ".join(
                f"{identities.handle(r['name'], r['machine'])}#{r['session_code']}"
                for r in kept_rows)
            raise AgoraError(
                409, "cible_ambigue",
                why=f"Multiple sessions match `{c}` in thread {t.id}.",
                what_to_do=f"Specify the session code: {codes}.",
                thread_id=t.id)
    r = kept_rows[0]
    n = await idb.delete_requests_of(db, t.id, r["session_id"])
    now = clock.now()
    line = refusal_line(by_who, motif, t.id, t.subject or "")
    await delivery.emit(db, [(r["agent_id"], r["session_id"])], t.id,
                        "signal", line, caller_actor.agent_id, now)
    qui = f"{identities.handle(r['name'], r['machine'])}#{r['session_code']}"
    return {"thread_id": t.id, "demande_id": r["id"], "retirees": n,
            "prevenu": qui, "motif": motif}
