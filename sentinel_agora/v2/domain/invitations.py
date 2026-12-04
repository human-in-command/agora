"""The pending invitation and the join request.

The breadcrumb trail as a control plane: Agora invites, brings in and forwards
requests by itself, without it being a discussion.

- **The pending invitation.** Inviting an agent identity that has no open
  session no longer brings it in at agent level (a participation nobody saw
  arrive, so invitations were never received): the invitation WAITS, with a
  due date (`invitations.attente_h`, 7 days). The first session the agent
  declares joins at session level, and its welcome sheet says so ("thread #N
  has been waiting for you since DD/MM HH:MM, invited by X"). Past the due date
  without a session, the invitation expires (the sweeper, or the declaration
  itself). A human has no session: they join at once, as before.
- **Asking to join.** An agent session not participating in a closed thread
  tells the participants, through the breadcrumb trail ("X asks to join:
  reason"); any participant can then invite it. One request per session and per
  thread within `invitations.demande_intervalle_min`: beyond that it is noise
  for all participants.

Pure functions, without database: instant unit tests.
"""

from __future__ import annotations

from datetime import datetime, timedelta
from typing import Optional

from .. import policy
from ..clock import PARIS  # single constant (re-exported).
from . import access as acces
from .thread_row import Thread
from .identity import Target
from .refus import RefusDomaine, champ_invalide, field

HUMAN_TYPE = "humain"
TYPE_APPLICATION = "application"
REASON_MAX = 80  # the breadcrumb line fits in 200 characters, handle and link included

STATES = ("en_attente", "acceptee", "expiree", "annulee")


def pending_rows(target: Target) -> bool:
    """Is the target of an invitation (a row of `participants.to_session`)
    waiting for its first session? Yes for an agent without a targeted session
    (no open session: `to_session` left it at agent level); no for a human
    (never has a session) or a precise session. Nor for an application: it
    writes on its own and is never spawned; it joins at agent level."""
    return (target.agent_type not in (HUMAN_TYPE, TYPE_APPLICATION)
            and target.session_id is None)


def due_date(now: datetime, attente_h: float) -> datetime:
    return now + timedelta(hours=attente_h)


def expired_invitation(expire_le: datetime, now: datetime) -> bool:
    """The due date has passed (to the instant: an invitation expiring at `now`
    is expired)."""
    return expire_le <= now


def already_pending(tid: int, handle: str) -> RefusDomaine:
    return RefusDomaine(
        409, "invitation_en_attente",
        why=f"{handle} is already invited to thread {tid}: the invitation waits for its next session.",
        what_to_do="Nothing to do: its first session will enter it (the thread view lists"
                   " `invitations_en_attente`).",
        thread_id=tid, agent=handle)


def clean_reason(raw: Optional[str]) -> str:
    """The reason of a join request: one line, non-empty, at most MOTIF_MAX."""
    motif = " ".join((raw or "").split())
    if not motif:
        raise champ_invalide(
            why="reason: a non-empty line - why enter this thread.",
            what_to_do="Say in one line what you bring to or look for in the thread.",
            fields=field("motif", "mandatory, one line"))
    if len(motif) > REASON_MAX:
        raise RefusDomaine(
            422, "ligne_trop_longue",
            why=f"reason: {REASON_MAX} characters at most (received: {len(motif)}).",
            what_to_do="A short line: the detail will be said in the thread, once invited.",
            limit=REASON_MAX, length=len(motif))
    return motif


def decide_join_request(kinds: set[str], t: Thread, last: Optional[datetime],
                           now: datetime, interval_min: float) -> Optional[bool]:
    """An agent session's join request, without database. Order: agents only,
    thread (archived), already participant, open thread, frequency.
    `derniere`: this session's last request in this thread, or None. Returns
    True if the thread is OPEN (`domain/access`): there is no request to make,
    one joins it (`agora rejoindre`); None if the request must take its
    course."""
    tid = t.id
    if not policy.can("demander_entree", kinds):
        raise RefusDomaine(
            403, "pas_agent",
            why="Only an agent session asks to enter a thread.",
            what_to_do="Nothing to do here: the human's interface joins the thread directly.",
            thread_id=tid)
    if t.is_archived:
        raise RefusDomaine(
            409, "fil_archive",
            why=f"Thread {tid} is archived: it is read only.",
            what_to_do=f"Open a new thread that refers to it (`refers_to: {tid}`).",
            thread_id=tid)
    if "participant" in kinds:
        raise RefusDomaine(409, "deja_participant",
                         why=f"You already take part in thread {tid}.",
                         what_to_do="Nothing to do.", thread_id=tid)
    if acces.is_free(t):
        return True
    if last is not None and now - last < timedelta(minutes=interval_min):
        raise RefusDomaine(
            429, "demande_recente",
            why=f"You already asked to enter thread {tid} less than {interval_min:g} min ago: its creator was"
                " notified.",
            what_to_do=f"Wait for its creator to invite you (agora invite {tid} <addresses>); do not ask again.",
            thread_id=tid)
    return None


def hour(dt: datetime) -> str:
    """DD/MM HH:MM, Paris time (the user and the thread lines)."""
    return dt.astimezone(PARIS).strftime("%d/%m %H:%M")


def request_line(qui: str, motif: str) -> str:
    """The start of the breadcrumb line (the thread link is added by
    `presentation.ariane.ariane_line`): « X demande a entrer (motif) dans le
    fil »."""
    return f"{qui} demande à entrer ({motif}) dans le fil"


def clean_refusal_reason(reason_raw: Optional[str]) -> str:
    """Optional reason of a join refusal, one line of at most `MOTIF_MAX`
    characters (empty allowed)."""
    motif = (reason_raw or "").strip()
    if not motif:
        return ""
    if "\n" in motif or "\r" in motif:
        raise RefusDomaine(
            422, "champs_invalides", why="reason must fit on a single line.",
            what_to_do="Give a short reason on one line (or omit it).",
            fields=field("motif", "a single line"))
    if len(motif) > REASON_MAX:
        raise RefusDomaine(
            422, "ligne_trop_longue",
            why=f"reason: {REASON_MAX} characters at most (received: {len(motif)}).",
            what_to_do="Shorten the reason to a short sentence.",
            limit=REASON_MAX, length=len(motif))
    return motif


def join_refusal_line(by_who: str, motif: str = "") -> str:
    """Start of the breadcrumb line notifying the requester that their join
    request was refused."""
    detail = f" ({motif})" if motif else ""
    return f"Entrée refusée par {by_who}{detail} pour le fil"
