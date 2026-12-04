"""Write in a thread. Two doors, one service each:

- `poster`: an agent session (`POST /v2/threads/{id}/messages`): one does not
  write without having received (§3.3: `_unreceived`), the request and its
  recipients (services/requests.py), the conduct reminders;
- `poster_humain`: the human through the interface (`POST /v2/ui/message`).

A message is not a system line: no typed event here. The rule "one does not
write without having received" used to live in `routes/messages.py`, which
keeps the names.
"""

from __future__ import annotations

import logging
from typing import Optional

from .. import clock, policy
from .. import evidence as ev
from ..actor import Actor
from ..db import delivery, identities, refusals
from ..db import messages as mdb
from ..db import wakeups as rdb
from ..db import secrets as sdb
from ..db import threads as tdb
from ..db.threads import thread_scope as pdb
from ..domain import external_view as dx
from ..domain import guard
from ..domain import sharing as dpart
from ..domain import pulse as pulse_rules
from ..domain.thread_row import Thread
from ..domain.identity import Target
from ..domain.message import est_demande
from ..domain.participant import Participant
from ..errors import AgoraError, champ_invalide, field
from ..views import message_view, for_me
from . import session_conduct, requests, thread_actions, participants
from . import deposits as sdepots
from . import reactions as sreactions
from . import secrets as ssecrets


MISSED_MAX = 10      # lines returned at most (§3.3)
START_CHARS = 80     # start of each message (§3.3)

logger = logging.getLogger("agora.v2.refus")


async def effective_mode(db, session_id: int, live: dict, config) -> str:
    """Effective mode of a session (§1.5): the DEDUCED mode
    (`domain/pulse.reveil`: live declaration of the connector, otherwise a
    delivering process that beats, otherwise the mode set at declaration) if a
    delivering process is listening (long-poll in progress, or recent pulse),
    otherwise `sondage` (polling): a dead delivering process no longer delivers
    anything.

    Before, the guard only kept `wake_mode`, the mode SET at the session
    declaration, different from the DEDUCED mode already shown by the welcome
    sheet (`services/accueil.construire`) and the pulse
    (`services/sessions.pulse_session_view`) when the machine's connector had
    since explicitly declared that it does not (or no longer) deliver this
    precise session: an old pulse measurement still within the window then let
    a write through in push despite a live declaration of "non". Unified on the
    same read as the sheet (`identities.reveil_de`);
    `db/messages.session_liveness` keeps its own role (inbox cursor for
    `_unreceived`): that file is outside this scope, so it is not extended: a
    second read rather than a modified query.
    """
    now = clock.now_dt()
    window_s = config.pulse.window_s
    rv_row = await identities.wakeup_of(db, session_id) or live
    state = pulse_rules.session_state(now, rv_row, window_s)
    return pulse_rules.effective_mode(state, pulse_rules.wakeup(now, rv_row, window_s).mode)


async def delivered_by_deliverer(db, session_id: Optional[int], me: Optional[Participant],
                               config) -> tuple[bool, dict]:
    """(a delivering process delivers this thread to this session, state read
    again from the session). Public version: a route does not call the private
    `_delivered_by_livreur`.
    """
    live = await mdb.session_liveness(db, session_id)
    mode = await effective_mode(db, session_id, live, config)
    return me is not None and mode == pulse_rules.PUSH, live


async def _delivered_by_deliverer(db, s, me: Optional[Participant], config) -> tuple[bool, dict]:
    """(a delivering process delivers this thread to this session, state read
    again from the session).
    """
    return await delivered_by_deliverer(db, s.session_id, me, config)


def _missed_line(r: dict) -> str:
    """One line: `#<id> <author>[ (request)]: <first 80 characters>`."""
    text = " ".join(r["content"].split())
    start = text if len(text) <= START_CHARS else text[:START_CHARS].rstrip() + "…"
    kind = " (demande)" if est_demande(r["kind"]) else ""
    qui = identities.handle(r["author_name"], r["author_machine"], r.get("author_type"))
    return f"#{r['id']} {qui}{kind} : {start}"


async def _unreceived(db, t: Thread, me: Optional[Participant], s, config,
                      started_at: Optional[str] = None) -> tuple[list[str], int]:
    """Refuses (409 `non_recus`) the write of a polling session that has not
    received everything that arrived in the thread. In push, lets it through
    and returns what the delivering process still has to hand over (lines,
    total).
    """
    pushed, live = await _delivered_by_deliverer(db, s, me, config)
    reads_from = me.reads_from if me else 0
    floor = live["inbox_msg_cursor"] if pushed else 0
    rows, total = await mdb.unreceived(db, s.session_id, s.agent_id,
                                       started_at if started_at is not None
                                       else s.row.started_at,
                                       t.id, reads_from, floor, MISSED_MAX)
    lines = [_missed_line(r) for r in rows]
    if pushed or not total:
        return lines, total
    tid, wake = t.id, live["wake_mode"]
    if me is None:
        how = "vous n'etes pas participant : aucun livreur ne vous livre ce fil"
    elif wake == pulse_rules.PUSH:
        how = (f"session declaree en `{wake}` mais sans livreur a l'ecoute (ni pouls recent, "
               "ni attente en cours) : traitee en sondage")
    else:
        how = f"session en `{wake}` : rien ne vous livre ce fil, il se lit"
    after = rows[0]["id"] - 1
    raise AgoraError(
        409, "non_recus",
        why=f"{total} message(s) arrived in thread {tid} that did not reach you; one does not write without"
            f" having received ({how}). Nothing is recorded.",
        what_to_do=f"Catch up: agora read {tid} --since {after} (full text; this read counts as acknowledging"
                   " \"received\"), then send the writing again.",
        thread_id=tid, missed=lines, missed_total=total,
        read=f"/v2/threads/{tid}/messages?after={after}")


def closed_flag(t: Thread) -> AgoraError:
    return AgoraError(
        409, "fil_ferme",
        why=f"Thread {t.id} is closed ({t.closed_reason}).",
        what_to_do=f"Le rouvrir s'il faut y revenir : agora rouvrir {t.id} <motif>.",
        thread_id=t.id)


def decide_write(acteur: Actor, kinds_list: set[str], t: Thread) -> None:
    """The decision, without a database: a participant writes. Then archived, then
    closed thread: the order of the earlier route.
    """
    if not policy.can("poster", kinds_list):
        raise thread_actions.not_participant(t)
    thread_actions.refuse_if_archived(t)
    if t.is_ferme:
        raise closed_flag(t)


async def post_note(db, config, acteur: Actor, t: Thread, me: Optional[Participant], *,
                 started_at: str, content: str, summary: Optional[str],
                 reply_to_donne: bool, reply_to: Optional[int], demande,
                 evidence: list, allow_secret_like: bool) -> dict:
    """Writes the message of an agent session; returns `{message_id, joined,
    reminders, recipients, pending, pending_total}`. `demande`: the route's
    `RequestSpec`, or None; `reply_to_donne`: whether the field was in the body
    (explicit `null`: reply to nothing); `started_at`: the session start ("its
    own messages").
    """
    tid = t.id
    decide_write(acteur, await thread_actions.kinds_of(db, t, me, acteur), t)
    evidence = ev.prepare(evidence, config)
    fields = {"content": content, "summary": summary}
    for i, item in enumerate(evidence):
        fields[f"evidence[{i}].command"] = item["command"]
        fields[f"evidence[{i}].output"] = item["output"]
    # The options of a question are written text, like the content: the secret
    # guard reads them too.
    if demande is not None and demande.options:
        for i, o in enumerate(demande.options):
            fields[f"request.options[{i}]"] = o
    secret_like = guard.secret_with_escape(fields, acteur.handle, str(tid), config,
                                                 allow_secret_like)
    reads_from = me.reads_from if me else 0
    if reply_to_donne:
        defaulted = False
        if reply_to is not None:
            target = await mdb.get(db, reply_to)
            if target is None or target.thread_id != tid or reply_to < reads_from:
                raise reply_to_inconnu(reply_to, tid)
    else:
        reply_to = await mdb.default_reply_to(
            db, tid, acteur.agent_id, reads_from,
            await mdb.received_upto(db, acteur.session_id, tid))
        defaulted = reply_to is not None
    # An announcement targets the whole team of the thread, without a named
    # recipient (only the liaison of an open-direction availability).
    equipe = (await requests.announcements.targeted_team(db, t, acteur, demande)
              if demande is not None and demande.announcement else None)
    recipients = (await requests.recipients_for(db, t, acteur, demande)
                  if demande is not None and equipe is None
                  else [] if equipe is not None else None)
    # The body of the structured question, checked and normalized.
    options, recommandee = ((None, None) if demande is None
                            else requests.check_question(demande))
    # Pure pre-flight (no heuristics) when an open question already exists in
    # the thread for the targeted human: the agent decides itself between
    # `--remplace <id>` (V2) and `--en-plus` (another subject).
    to_replace = await requests.check_open_questions(db, t, acteur, recipients, demande)
    # Systematic self-containedness pre-flight on `agora question`
    # (`demande.question` true without `demande.confirmer`).
    await requests.check_question_self_contained(db, t, recipients, demande)
    # A question to a NAMED human stands on its own: otherwise a reminder (the
    # request goes anyway), among the conduct reminders.
    poor = None
    if demande is not None and (demande.recipients or demande.question):
        poor = await requests.poor_question_reminder(db, [a for a, _ in recipients], options,
                                                     content, open_one=demande.question)
    is_a_question = bool(demande is not None and (demande.question or options is not None))
    pending, pending_total = await _unreceived(db, t, me, acteur, config, started_at)
    reminders = await session_conduct.write_reminders(  # before writing
        db, t, acteur.agent_id, acteur.session_id, content, summary, extra=[poor],
        is_question=is_a_question)
    now = clock.now()
    mid = await mdb.create(db, tid, acteur.agent_id, acteur.session_id, content, summary,
                           reply_to, defaulted, evidence, secret_like, now,
                           recipients=recipients,
                           options=options, recommandee=recommandee,
                           announcement_team=equipe)
    if to_replace:
        await requests.withdraw_replaced(db, t, acteur, to_replace, mid, now)
    return {"message_id": mid, "joined": me is None, "reminders": reminders,
            "recipients": recipients, "pending": pending, "pending_total": pending_total}


# -- the human through the interface ------------------------------------------


def target_for(tid: int, target: Target, lignes: list[Participant],
               to_self: bool = True) -> tuple[int, Optional[int]]:
    """The target of the "for" of a human's message: pure decision, without a
    database: `target` is a row of `participants.resolve` (the agent, and
    `session_id` when the address carries `#code` or `#role`), `lignes` its
    participation rows in the thread (`tdb.participant_rows`). Returns
    `(pour_agent, pour_session)`:
    - the agent alone (`handle`): `(agent, None)`, if it has a row in the
      thread (whole agent or one of its sessions): the earlier shape, kept for
      historical participants;
    - a session (`handle#code|role`): `(agent, session)`, if a row covers it
      (its own, or the whole agent's) and it is open.
    Refusals: 409 `pas_participant` (nothing covers it), 409
    `humain_destinataire` (the author is already the human), 409
    `session_close` (it will receive nothing more). `a_soi` false: someone
    else's agent is named without its machine.
    """
    handle = target.handle if to_self else target.name
    sid = target.session_id
    if sid is not None:
        nom = target.nom_session
        qui = f"La session « {nom} » de {handle}"
        covered_flag = any(p.session_id in (None, sid) for p in lignes)
    else:
        qui = handle
        covered_flag = bool(lignes)
    if not covered_flag:
        raise AgoraError(
            409, "pas_participant",
            why=f"{qui} is not a participant of thread {tid}: the \"for\" names someone in the thread.",
            what_to_do=f"Name a participant of thread {tid} (a session: `name@machine#<code>` or `#<role>`):"
                       f" agora thread {tid} lists them.",
            thread_id=tid, agent=handle,
            **({"code": target.session_code} if sid is not None else {}))
    if target.agent_type == identities.HUMAN_TYPE:
        raise AgoraError(
            409, "humain_destinataire",
            why=f"{handle} is a human: the author of the message is already the human, the \"for\" names the agent"
                " concerned.",
            what_to_do="Choose an agent participant of the thread.",
            thread_id=tid, agent=handle)
    if sid is not None and target.session_ended is not None:
        raise participants.session_close(target, to_self)
    return target.agent_id, sid


def unknown_document(regarde_doc: int, tid: int) -> AgoraError:
    """404 `inconnu`: `regarde_doc` designates no document of thread `tid`
    (whether it does not exist or belongs to another thread, the same body).
    """
    return AgoraError(
        404, "inconnu",
        why=f"No document {regarde_doc} in thread {tid}.",
        what_to_do=f"Name a document of thread {tid}: agora documents {tid}.",
        resource="document", id=regarde_doc, thread_id=tid)


async def human_who_writes(db, t: Thread, among: Optional[list[int]] = None) -> Actor:
    """The human of the signed-in user who writes in thread `t` (a human only
    writes in their own threads), after the write guards: non-participant 403,
    archived thread, closed thread 409. Shared by the interface message and the
    deposit of an attachment.
    """
    tid = t.id
    humain = await tdb.human_participant(db, tid, among)
    if not policy.can("poster", {"humain"} | ({"participant"} if humain else set())):
        raise AgoraError(
            403, "humain_non_participant",
            why=f"The connected user does not take part in thread {tid}: one only writes in one's threads.",
            what_to_do=f"Ask a participant to bring the human into it (POST /v2/threads/{tid}/participants), or"
                       " write from a participating session.",
            thread_id=tid)
    acteur = Actor("humain", humain["agent_id"], None,
                    identities.handle(humain["name"], humain["machine"], identities.HUMAN_TYPE),
                    humain.get("display_name"))
    thread_actions.refuse_if_archived(t)
    if t.is_ferme:
        raise AgoraError(
            409, "fil_ferme",
            why=f"Thread {tid} is closed ({t.closed_reason}).",
            what_to_do=f"Le rouvrir s'il faut y revenir : POST /v2/admin/threads/{tid}"
                       "/reopen {\"reason\": ...} (porte operateur).",
            thread_id=tid)
    return acteur


def reply_to_inconnu(reply_to: int, tid: int) -> AgoraError:
    """The message `reply_to` is not a message of thread `tid` that can be read."""
    return AgoraError(
        404, "reply_to_inconnu",
        why=f"Message {reply_to} is not a message of thread {tid} that you can read.",
        what_to_do="Omit `reply_to` (Agora takes the last message received from someone else), or `null` to"
                   " answer nothing.",
        reply_to=reply_to, thread_id=tid)


async def post_as_human(db, config, t: Thread, content_raw: str, regarde_doc: Optional[int],
                        pour: Optional[str], allow_secret_like: bool,
                        among: Optional[list[int]] = None,
                        reply_to: Optional[int] = None) -> int:
    """Writes on behalf of the human participant of thread `t` (a human only
    writes in their own threads); returns the message id. Guards and order of
    the earlier route. `parmi`: the human rows of the signed-in user; the
    message is signed with theirs, never another's. `reply_to`: the message of
    the thread it replies to ("Reply on this image"); outside the thread, 404
    `reply_to_inconnu`.
    """
    acteur = await human_who_writes(db, t, among)
    tid = t.id
    if reply_to is not None:
        cible = await mdb.get(db, reply_to)
        if cible is None or cible.thread_id != tid:
            raise reply_to_inconnu(reply_to, tid)
    if regarde_doc is not None and await mdb.viewed_document(db, regarde_doc, tid) is None:
        # Looked up IN the thread (rule 10): another thread's document is
        # unknown, with the same text (neither its title nor its thread).
        raise unknown_document(regarde_doc, tid)
    pour_agent = for_session = None
    if pour is not None:
        # The target is resolved like any identity, then must participate in
        # the thread and be an agent: the message author is already the human,
        # a human has no reason to be designated there. A session address
        # (`handle#code|role`) designates that session. The metadata does not
        # filter delivery: it only sets the identity. Within the thread's
        # scope, detailed for the human.
        target = (await participants.resolve(db, [pour], thread_row=tid, acteur=acteur))[0]
        lignes = await tdb.participant_rows(db, tid, target.agent_id)
        # The refusals name someone else's agent without its machine.
        portee, caller = await participants.resolution_scope(db, thread_row=tid, acteur=acteur)
        to_self = await participants.target_is_self(db, target, caller, portee)
        pour_agent, for_session = target_for(tid, target, lignes, to_self)
    content = content_raw.strip()
    # The cap lives in the config (messages.content_max); the route has already
    # bounded the received form, stripping may change it.
    mx = config.messages.content_max
    if not (1 <= len(content) <= mx):
        raise champ_invalide(
            why=f"content: 1 to {mx} characters (received: {len(content_raw)}).",
            what_to_do="Write a message, neither an empty note nor a novel.",
            fields=field("content", f"1 to {mx} characters"), thread_id=tid)
    secret_like = guard.secret_with_escape({"content": content}, acteur.handle,
                                                 str(tid), config, allow_secret_like)
    return await mdb.create(db, tid, acteur.agent_id, None, content, None, reply_to, False, [],
                            secret_like, clock.now(), viewing_doc=regarde_doc,
                            pour_agent=pour_agent, for_session=for_session)


# -- journal of write refusals -------------------------------------------


async def record_refusal(db, now, session_id: Optional[int], agent_id: Optional[int],
                      thread_id: int, status: int, code: str,
                      user_agent: Optional[str]) -> None:
    """One line in the refusal journal and one in the service log, never the
    content. Never raises: a broken journal does not change the response.
    """
    try:
        logger.warning("ecriture refusee : session=%s agent=%s fil=%s %s %s", session_id,
                       agent_id, thread_id, status, code)
        await refusals.record(db, at=now, session_id=session_id, agent_id=agent_id,
                          thread_id=thread_id, operation="message", status=status, code=code,
                          user_agent=user_agent)
    except Exception:  # noqa: BLE001 — the original refusal prevails
        logger.exception("journal des refus : ecriture impossible (session=%s, fil=%s, %s)",
                         session_id, thread_id, code)


# -- view after writing (POST .../messages)
# ----------------------------------------------


async def _thread_mutes(db, thread_id: int) -> list[dict]:
    """The agent participation rows whose push is not served right now: their
    session has push suspended (nothing is served while it holds; mute, the
    former other cause, is removed). Humans never appear: without a session, no
    pause: they read through the interface, nothing waits. Returns a list of
    rows with since when.
    """
    out = []
    for p in await tdb.participants(db, thread_id):
        if p.agent_type == identities.HUMAN_TYPE:
            continue
        pause = p.session_push_paused_at
        if pause is None:
            continue
        out.append({"agent_id": p.agent_id, "session_id": p.session_id,
                    "qui": p.reference, "pause_depuis": pause})
    return out


def _without_repository_of(m, mutes: list[dict]) -> Optional[dict]:
    """The mark of ONE message (pure): the causes that held at the moment it was
    sent: set before it, on a row that is not its author's. A cause set AFTER
    the message does not mark it: that message was served normally.
    """
    pauses = []
    for s in mutes:
        if s["agent_id"] == m.author_agent and (s["session_id"] is None
                                                or s["session_id"] == m.author_session):
            continue  # the author's row: their own messages are not delivered to them
        if m.created_at >= s["pause_depuis"]:
            pauses.append(s["qui"])
    return {"pauses": pauses} if pauses else None


async def marks_without_repository(db, thread_id: int, rows: list) -> dict[int, dict]:
    """Per message of the page, the "not delivered" mark: a thread recipient's
    push is suspended (mute, the former other cause, is removed). The doctrine:
    nothing must be invisible: nine messages acknowledged without delivery had
    been seen by nobody, neither the sender nor in the sheet. The mark is
    visible to the thread participants (arbitration: what the send knows, the
    thread knows), sober: one line. System and deleted messages are never
    pushed: nothing to mark.
    """
    rows = [m for m in rows if m.kind != "systeme" and not m.deleted]
    if not rows:
        return {}
    mutes = await _thread_mutes(db, thread_id)
    if not mutes:
        return {}
    return {m.id: marked_flag for m in rows if (marked_flag := _without_repository_of(m, mutes))}


async def view_after_post(db, mid: int, agent_id: Optional[int],
                           session_id: Optional[int], *, lecteur: Optional[int]) -> dict:
    """The view of the message that has just been written, `request` block
    included, and its "not delivered" mark: the sender knows at send time what
    the thread shows them.

    This is "read back what you have just written": the re-read cannot rely on
    the read-only connection, whose snapshot may be frozen (a read transaction
    left open makes it report the message as absent although it is committed:
    seen live, message recorded and delivered but a 500 to the author). If it
    does not see the message, we read again on the write connection, which
    always sees its own commit: message AND request rows, committed together.
    If the re-read still fails, the minimal view: the message id, never a 500
    for a recorded message. Only the "not delivered" mark, additive, stays on
    the read connection: it reads the current state of the thread, not what
    this request has just written.
    """
    m = await mdb.get(db, mid)
    secours = m is None
    if secours:
        m = await mdb.get_via_writer(db, mid)
    if m is None:
        return {"id": mid,
                "note": f"Message {mid} enregistré ; sa vue n'a pas pu être relue."}
    qui = await pdb.authors(db, [m.author_agent, m.pour_agent])
    view = (await requests.with_requests(
        db, [dpart.message_seen(message_view(m), {a: p for a, (p, _) in qui.items()},
                              m.author_agent, m.pour_agent, lecteur)],
        agent_id, session_id, via_writer=secours, lecteur=lecteur))[0]
    marked_flag = await marks_without_repository(db, m.thread_id, [m])
    if marked_flag:
        view["sans_depot"] = marked_flag[m.id]
    return view


async def view_for(db, mid: int) -> dict:
    """The simple view of a message by its id (without a `request` block): `POST
    /v2/ui/message` (the human through the interface), and its "not delivered"
    mark, like the after-write view of a session.

    This is also "read back what you have just written": same fallback as
    `vue_apres_poster`: the write connection if the read-only one does not see
    the message, the minimal view if it remains unfindable. Never an error for
    a recorded message; a read error itself propagates.
    """
    m = await mdb.get(db, mid)
    if m is None:
        m = await mdb.get_via_writer(db, mid)
    if m is None:
        return {"id": mid,
                "note": f"Message {mid} enregistré ; sa vue n'a pas pu être relue."}
    view = message_view(m)
    marked_flag = await marks_without_repository(db, m.thread_id, [m])
    if marked_flag:
        view["sans_depot"] = marked_flag[m.id]
    return view


# -- reading (GET .../messages)
# ----------------------------------------------------------------


async def list_view(db, t: Thread, me: Optional[Participant], agent_id: Optional[int],
                    session_id: Optional[int], after: Optional[int], before: Optional[int],
                    limit: int, config, lecteur: Optional[int] = None,
                    masques: bool = False) -> dict:
    """`GET /v2/threads/{id}/messages`: the page (items, total, more, the next
    cursor), `reads_from`, the default applied to `received_upto`, the
    end-of-thread note if needed, the human delivery digest (operator without a
    session). Same rules and same texts as the earlier route. `lecteur`, the
    user on whose behalf we read (that of the interface, or the owner of the
    session's machine): a message of another owner carries `external`. Someone
    else's author and "for" without handle, machine or repository. `masques`,
    the content of hidden messages too.
    """
    reads_from = me.reads_from if me else 0
    received_upto = None
    # Without participation (the operator, the read-only handoff successor),
    # nothing resumes from the cursor: read from the beginning, no
    # acknowledgement.
    if after is None and before is None and session_id is not None and me is not None:
        received_upto = await mdb.received_upto(db, session_id, t.id)
        after = received_upto
    rows, more = await mdb.page(db, t.id, reads_from, after, before, limit)
    total = await mdb.count_visible(db, t.id, reads_from)
    nxt = None
    if more and rows:
        nxt = str(rows[0].id if before is not None else rows[-1].id)
    # (§3.3): a session its delivering process does not deliver acknowledges
    # here, in `sondage` mode, what it is served.
    if rows and session_id is not None and me is not None:
        pushed, _ = await delivered_by_deliverer(db, session_id, me, config)
        if not pushed:
            await mdb.receive_served(
                db, session_id, agent_id, t.id, max(r.id for r in rows),
                [r.id for r in rows if r.est_demande], clock.now())
    qui = await pdb.authors(db, [a for r in rows for a in (r.author_agent, r.pour_agent)])
    owners = {a: p for a, (p, _) in qui.items()}
    views = [dpart.message_seen(message_view(r, masques), owners, r.author_agent, r.pour_agent,
                              lecteur) for r in rows]
    if lecteur is not None and rows:  # the "external" mention
        equipe = ((await pdb.team_names(db, [t.team_id])).get(t.team_id) or {}).get("name")
        # A free-text system line, depending on who set it.
        set_ones = await mdb.setters(db, [r.id for r in rows if r.author_agent is None])
        dx.annotate(views, {**{r.id: qui[r.author_agent] for r in rows if r.author_agent in qui},
                           **set_ones}, lecteur, equipe)
    # A session reading the thread knows whether a "for" message is addressed
    # to it (its session, or its whole agent), as in its inbox.
    if session_id is not None:
        for r, v in zip(rows, views):
            if "pour" in v:
                v["pour"]["for_me"] = for_me(
                    r.pour_agent, r.pour.session_id if r.pour else None,
                    agent_id, session_id)
    # "delivered" and "read" of a HUMAN's messages: the user's acknowledgement
    # on their own messages, a read-only derivation (`db/delivery.py`). On
    # those only: agents' messages have no acknowledgement to show the human in
    # v1.
    by_author: dict[int, list[int]] = {}
    for r in rows:
        author_kind = r.auteur.identite.agent_type if r.auteur else None
        if author_kind == identities.HUMAN_TYPE and r.author_agent is not None:
            by_author.setdefault(r.author_agent, []).append(r.id)
    per_message: dict[int, dict] = {}
    for author, ids in by_author.items():
        per_message.update(await delivery.human_message_delivery(db, t.id, author, ids))
    for v in views:
        d = per_message.get(v["id"])
        if d is not None:
            v["delivery"] = d
    # The "not delivered" mark: a recipient has push suspended. Additive:
    # nothing when the thread is served.
    by_id = {v["id"]: v for v in views}
    for mid, marked_flag in (await marks_without_repository(db, t.id, rows)).items():
        by_id[mid]["sans_depot"] = marked_flag
    # A wake-up occurrence says to how many sessions it was delivered (put in
    # their inbox, on time) and how many have received it since (thread receipt
    # beyond the line): read here, nothing stored.
    occurrences = [v for v in views if v.get("event") == "reveil"
                   and (v.get("event_data") or {}).get("quoi") == "occurrence"]
    if occurrences:
        received = await rdb.received(db, t.id, [v["id"] for v in occurrences],
                                identities.HUMAN_TYPE)
        for v in occurrences:
            v["reveil"] = {"livre_a": v["event_data"].get("livre_a"), "recu_par": received[v["id"]]}
    # The interface reader knows whether the take of an announcement is theirs
    # ("I give it back"). In the interface, the emoji reactions: on each
    # message of the page, and for the whole thread at the head of the page
    # (the 5 s follow-up only re-reads the rest: the already displayed chips
    # follow).
    reactions = None
    if session_id is None:
        reactions = await sreactions.of_thread(db, t.id, lecteur)
        for v in views:
            if v["id"] in reactions:
                v["reactions"] = reactions[v["id"]]
    humans = (frozenset(h["id"] for h in await identities.human_agents(db, user_id=lecteur))
               if lecteur is not None and session_id is None else frozenset())
    items = await requests.with_requests(db, views, agent_id, session_id, humans=humans,
                                         lecteur=lecteur)
    note = None
    # An empty read although the thread contains messages (the lived trap of
    # the global number taken for an index of the thread) carries the note
    # saying where the thread ends. Only beyond the last one: at `after` ==
    # last, the session is simply up to date.
    if not rows and total and after is not None:
        last = await mdb.last_visible_id(db, t.id, reads_from)
        if last is not None and after > last:
            note = f"le dernier message de ce fil est le n° {last} ; after=0 relit tout"
    # In the interface (operator without a session) only, the digest of the
    # last human messages of the thread: its 5 s follow-up only re-reads the
    # rest (`after=`), the digest refreshes the already displayed bubbles:
    # "read" can drop in without any message arriving.
    digest = None
    if session_id is None:
        d: dict[int, dict] = {}
        recent: dict[int, list[int]] = {}
        for r in await mdb.recent_human_ids(db, t.id, 20):
            recent.setdefault(r["author_agent"], []).append(r["id"])
        for author, ids in recent.items():
            d.update(await delivery.human_message_delivery(db, t.id, author, ids))
        if d:
            digest = d
    # In the interface too, the state of the latest secrets of the thread
    # ("pending" -> "erased" on an already displayed message).
    secrets = await sdb.thread_states(db, t.id) if session_id is None else None
    return {"items": items, "total": total, "more": more, "next_cursor": nxt,
            "reads_from": reads_from, "received_upto": received_upto, "note": note,
            "digest": digest, "secrets": secrets or None, "reactions": reactions}


# -- hide, unhide (DELETE .../messages/{id}: hide), erase (secret)
# ------------------


def decide_deletion(kinds_list: set[str], t: Thread) -> None:
    """The copied check joins policy.py (`policy.PEUT["supprimer_message"]`), same
    right as before, byte for byte.
    """
    if not policy.can("supprimer_message", kinds_list):
        raise thread_actions.not_participant(t)


def decide_erasure(user_row: Optional[int], author_owner: Optional[int],
                       t: Thread, message_id: int, *, systeme: bool = False,
                       porte: str = "operateur", agent_appelant: Optional[int] = None,
                       auteur_agent: Optional[int] = None,
                       auteur_humain: bool = False) -> None:
    """(`policy.peut_effacer_message`): each one only erases what they wrote (an
    agent its messages, the human their lines); the operator keeps the
    administration of its user's messages. A system line has no author: nobody
    erases it, and the refusal says so (409 `ligne_systeme`, not "not yours").
    Nothing through rule 12 alone.
    """
    if systeme:
        raise AgoraError(
            409, "ligne_systeme",
            why=f"Message {message_id} of thread {t.id} is a system line of Agora: it has no author, and nobody"
                " deletes it.",
            what_to_do="Nothing to do: a system line is the trace of the thread.",
            thread_id=t.id, message_id=message_id)
    if not policy.can_erase_message(
            user_row, author_owner, porte=porte, agent_appelant=agent_appelant,
            auteur_agent=auteur_agent, auteur_humain=auteur_humain):
        raise AgoraError(
            403, "pas_auteur",
            why=f"Message {message_id} of thread {t.id} is not yours: only its author deletes it (an agent its"
                " messages, the human its lines).",
            what_to_do="Ask its author to delete it; a published secret gets rotated anyway.",
            thread_id=t.id, message_id=message_id)


async def _caller_message(db, t: Thread, me: Optional[Participant], is_operator: bool,
                                 message_id: int, thread_id: int, *,
                                 user_row: Optional[int], porte: str,
                                 agent_appelant: Optional[int]):
    """The message, if it is the caller's (each one only touches what they wrote;
    the operator, its user's messages).
    """
    kinds_list = ({"participant"} if me is not None else set()) | (
        {"operateur"} if is_operator else set())
    decide_deletion(kinds_list, t)
    m = await _obtain(db, message_id, thread_id)
    auteur = await pdb.member(db, m.author_agent) if m.author_agent is not None else None
    decide_erasure(user_row, auteur.proprietaire if auteur is not None else None,
                       t, message_id, systeme=m.author_agent is None, porte=porte,
                       agent_appelant=agent_appelant, auteur_agent=m.author_agent,
                       auteur_humain=auteur is not None and auteur.humain)
    return m


async def _obtain(db, message_id: int, thread_id: int):
    m = await mdb.get(db, message_id)
    if m is None or m.thread_id != thread_id:
        raise AgoraError(404, "inconnu", why=f"No message {message_id} in thread {thread_id}.",
                         what_to_do="Check the identifiers.", resource="message", id=message_id)
    return m


async def hide(db, t: Thread, me: Optional[Participant], is_operator: bool, message_id: int,
                  thread_id: int, by: str, now, *, user_row: Optional[int] = None,
                  porte: str = "operateur", agent_appelant: Optional[int] = None,
                  hide: bool = True) -> dict:
    """(Nothing is erased.) Hides the message, or unhides it (`masquer` false).
    Same rights as the former deletion: its author, or the operator on a
    message of its user. Nothing is erased: the message keeps its place, hidden
    by default, retrievable (`?masques=true`). Already in the target state, or
    erased: nothing changes (`deja` true). Returns the view of the message,
    content included.
    """
    m = await _caller_message(db, t, me, is_operator, message_id, thread_id,
                                     user_row=user_row, porte=porte,
                                     agent_appelant=agent_appelant)
    done_value = (not m.deleted and m.masque != hide
            and await mdb.set_hidden(db, message_id, now if hide else None,
                                       by if hide else None))
    out = message_view(await mdb.get(db, message_id), masques=True)
    out["deja"] = not done_value
    return out


async def erase_record(db, qui, t: Thread, message_id: int, reason_raw: str, now) -> dict:
    """The real deletion, for a published secret: the human only (`qui`, thread
    participant, through the interface), reason mandatory (422 `motif_requis`),
    on any message that has an author (409 `ligne_systeme` otherwise). Content,
    summary and measurements are erased; the line stays and says who, when and
    why; the plaintext of an announced secret goes with it. Returns the view of
    the message (`already_deleted` if a previous deletion already holds).
    """
    reason = sdepots.erase_reason(reason_raw)
    m = await _obtain(db, message_id, t.id)
    if m.author_agent is None:
        decide_erasure(None, None, t, message_id, systeme=True)
    done = await mdb.delete(db, message_id, qui.signataire, reason, now)
    # A message that announced a secret takes its plaintext with it.
    await ssecrets.erase_from_message(db, message_id)
    out = message_view(await mdb.get(db, message_id))
    out["already_deleted"] = not done
    return out
