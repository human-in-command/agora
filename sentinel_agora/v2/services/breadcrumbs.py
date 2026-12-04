"""The delivery trail emitted by actions (sits below the services). The
notification rule, per event, is in `db/delivery.py` (at the top of the
delivery-trail section).

These functions used to live in `routes/threads.py` (`_ariane_invitation`,
`_ariane_lifecycle`); those old names are removed.

`signaler` and `mes_entrees` carry the action and the read of
`routes/ariane.py` (`POST`/`GET /v2/ariane`): the view (the JSON rendering of
an entry, which reuses `routes/inbox.item_view`) stays in the route: a service
never imports a route (`test_services_sans_routes`).
"""

from __future__ import annotations

from typing import Optional

from .. import clock, policy
from ..actor import Actor
from ..db import delivery, identities
from ..db import threads as tdb
from ..domain.thread_row import Thread
from ..domain import guard
from ..domain.participant import Participant
from ..errors import AgoraError, champ_invalide, field
from ..presentation.breadcrumbs import ARIANE_LINE_MAX, ariane_line
from . import thread_actions, participants


async def invitation(db, thread: Thread, to_identities: list[tuple[int, Optional[int]]],
                     from_agent: int,
                     from_identity: Optional[tuple[int, Optional[int]]] = None) -> None:
    """One `invitation` entry per identity that enters a closed thread (at
    creation, or through `POST .../participants`), never for the author.
    `to_identities`: the designated `(agent_id, session_id)`: a session of the
    same agent counts, the author itself does not (`from_identity`: its
    participant identity; None: the agent alone, the earlier `add_participant`
    case). One link, one line: the thread, its subject, who invites, "without
    history" when applicable.
    """
    now = clock.now()
    mine = from_identity if from_identity is not None else (from_agent, None)
    for aid, msid in to_identities:
        if (aid, msid) == mine:
            continue
        p = await tdb.participant(db, thread.id, aid, msid)
        after = " (sans l'historique)" if p is not None and p.reads_from > 0 else ""
        # Someone else's inviter by name only.
        who = await delivery.agent_seen_by(db, from_agent,
                                          await delivery.owner_of(db, aid))
        line = ariane_line(f"Invitation de {who} dans le fil", thread.id,
                           thread.subject, after)
        # A session's invitation goes to that session only.
        await delivery.emit(db, [(aid, msid)], thread.id, "invitation", line, from_agent,
                            now)


async def lifecycle(db, thread_id: int, event: str, message_id: int,
                       from_agent: Optional[int],
                       from_label: Optional[str] = None,
                       from_session: Optional[int] = None) -> None:
    """A life event of the thread (`event`: `fermeture_froid`, `fermeture`,
    `reouverture`, `mandat`; `from_agent` None: emitted by Agora). The
    notification is first the system message `message_id`, which every
    participant with an open session receives in its inbox. A `signal` entry
    only goes to the participants without any open session (except the author):
    their next session receives it. No double wake-up. Cold closing emits none
    (nobody acted, nothing to do). `from_label` signs the event when its author
    is not an agent (the operator): without it, `from_agent` NULL would read
    "Agora", misleading for someone's deliberate action.
    """
    if event not in ("fermeture", "reouverture", "mandat"):
        return None
    t = await tdb.get(db, thread_id)
    # By identity: the agent rows without an open session, and the session rows
    # whose session is closed (the entry waits for the one that succeeds it by
    # relaunch).
    to = await delivery.participants_without_session(db, thread_id, from_agent, from_session)
    if t is None or not to:
        return None
    # One row per recipient owner: someone else's author is named there without
    # their machine.
    by_reader: dict[Optional[int], list] = {}
    for dest in to:
        by_reader.setdefault(await delivery.owner_of(db, dest[0]), []).append(dest)
    now = clock.now()
    for reader, dests in by_reader.items():
        who = (from_label if from_label is not None
               else await delivery.agent_seen_by(db, from_agent, reader))
        if event == "mandat":
            line = ariane_line(f"Mandat pris par {who} dans le fil", thread_id,
                               t.subject)
        else:
            verb = "ferme" if event == "fermeture" else "rouvert"
            line = ariane_line("Fil", thread_id, t.subject, f" {verb} par {who}")
        await delivery.emit(db, dests, thread_id, "signal", line, from_agent, now)
    return None


def label_operator(acteur: Actor) -> str:
    """The operator's signature in delivery: the name of its user, never its
    machine. Pure.
    """
    return f"l'opérateur {acteur.nom}" if acteur.nom else "l'opérateur"


async def report_signal(db, acteur: Actor, thread_id: int, event: str, message_id: int) -> None:
    """The signal of a life action, signed by the actor: the operator by its label
    (`libelle_operateur`), an agent by its identity (its session excluded).
    """
    if acteur.is_operator:
        await lifecycle(db, thread_id, event, message_id, None,
                           from_label=label_operator(acteur))
    else:
        await lifecycle(db, thread_id, event, message_id, acteur.agent_id,
                           from_session=acteur.session_id)


# -- POST/GET /v2/ariane (routes/ariane.py) ---------------------


def clean_line(raw: Optional[str]) -> str:
    """The line of a delivery entry: a single non-empty line, `ARIANE_LINE_MAX`
    characters at most.
    """
    line = (raw or "").strip()
    if not line or "\n" in line or "\r" in line:
        raise champ_invalide(
            why="line: single non-empty line.",
            what_to_do="A one-line pointer ('go read thread #12'); never the content of a "
                       "discussion: that belongs in the thread.",
            fields=field("line", "one non-empty line"))
    if len(line) > ARIANE_LINE_MAX:
        raise AgoraError(
            422, "ligne_trop_longue",
            why=f"line: at most {ARIANE_LINE_MAX} characters (received: {len(line)}).",
            what_to_do="One link, one line: details go in a thread message.",
            limit=ARIANE_LINE_MAX, length=len(line))
    return line


async def send_signal(db, config, act: Actor, me: Optional[Participant], t: Thread, to_raw: str,
                      line_raw: str) -> tuple[dict, str]:
    """`POST /v2/ariane`: `act` (participant of thread `t`, otherwise 403
    `non_participant`: policy `signaler_ariane`) notifies `to_raw`: a `signe`
    entry, one link, one line. The target must have access to the thread (409
    `humain_destinataire` for a human; 422 `destinataire_sans_acces` in a
    closed thread it does not participate in). Returns (the created delivery
    line, the target's handle). The `signe` kind is the deliberate call action.
    """
    line = clean_line(line_raw)
    kinds = await thread_actions.kinds_of(db, t, me, act)
    if not policy.can("signaler_ariane", kinds):
        raise thread_actions.not_participant(t)
    # The target is looked up within the thread's scope.
    target = (await participants.resolve(db, [to_raw], thread_row=t.id, acteur=act))[0]
    # Someone else's target, in refusals and in the response, by name only.
    portee, caller = await participants.resolution_scope(db, thread_row=t.id, acteur=act)
    owner_row = await delivery.owner_of(db, target.agent_id)
    handle = participants.seen_by(target.handle, owner_row,
                                 participants.reader_of(caller, portee))
    if target.agent_type == identities.HUMAN_TYPE:
        # `delivery.emit` writes no entry for a human; they read "For You",
        # which does not serve the delivery trail.
        raise AgoraError(
            409, "humain_destinataire",
            why=f"{handle} is a human: they have no session, and therefore no breadcrumbs.",
            what_to_do=f"Send them a request in the thread: agora request {t.id} "
                       f"--to {handle} + text: they read it in For you.",
            thread_id=t.id, to=handle)
    covered = await tdb.participant(db, t.id, target.agent_id, target.session_id)
    if covered is None and target.session_id is None:
        covered = (await tdb.participant_rows(db, t.id, target.agent_id) or [None])[0]
    if covered is None:
        raise AgoraError(
            422, "destinataire_sans_acces",
            why=f"{handle} is not a participant of invite-only thread {t.id}: it could not "
                "read it.",
            what_to_do=f"Invite it in (agora invite {t.id} {handle}), which notifies it.",
            thread_id=t.id, to=handle)
    guard.guard_text({"line": line}, act.handle, str(t.id))
    dest = await participants.in_thread(db, t, target, "le signal", caller)
    ids = await delivery.emit(db, [dest], t.id, "signe", line, act.agent_id, clock.now())
    row = await delivery.breadcrumbs_get(db, ids[0])
    return row, handle


async def my_inputs(db, agent_id: int, after: int, limit: int, session_id: Optional[int],
                      now) -> tuple[list[dict], bool, int]:
    """`GET /v2/ariane`: the agent's entries since `after`, paginated; serving
    them marks them as received, mode `sondage` (polling: the first receipt
    wins).
    """
    rows, more, total = await delivery.breadcrumbs_page(db, agent_id, after, limit, session_id)
    await delivery.mark_ariane_received(db, agent_id, [r["id"] for r in rows], "sondage", now,
                                        session_id)
    for r in rows:
        if r["received_at"] is None:  # served right now: the receipt was just set
            r["received_at"], r["received_mode"] = now, "sondage"
    return rows, more, total
