"""Announcements and takes (vocabulary: `GLOSSARY.md`).

An **announcement** is a request addressed to the whole team of a team thread
("who knows about …?") instead of named recipients. Only the liaison of an
active availability in **open** direction (or both) posts it, in a thread of
its team; a listen-only liaison is clearly refused (403
`annonce_ecoute_seule`).

It is delivered to the team's **listening** liaisons (participants of the
thread or not), checked again on every delivery; each decides whether it is
concerned and stays silent otherwise. A **volunteer** **takes** it: a
listening liaison of the team, or a human member of the team (through the web
interface). The take is **unique**: the database settles two simultaneous
takes (unique index on the take in progress), the second gets "deja prise par
…" (already taken by). The taker can **release** it: it becomes "a prendre"
(up for grabs) again. Withdrawing (or expiry of) the taker's availability
releases it too.

An announcement without an answer stays open, with no delay and no reminder;
no consumption limit; no dedicated filter.

Taking opens the **1-1 thread** between the volunteer and the announcer
(`fil_1a1`): a thread of the team, hidden from the rest of the team
(visibility `participants`), which points back to the announcement's thread.
An announcement cannot be posted in a hidden thread: it would be delivered to
the whole team. The take and the 1-1 thread go together, in one transaction
(`decider_fil_1a1`); the take keeps the id of its thread.

Pure functions: no database, no network (instant unit tests).
"""

from __future__ import annotations

from dataclasses import dataclass, field
from typing import Iterable, Optional

from . import availability as dd
from .refus import RefusDomaine, champ_invalide
from .refus import field as field_name

# The state of an announcement (API): `open` (up for grabs) or `taken`.
TO_TAKE, PRISE = "open", "taken"

# Why a take ended (`announcement_takes.released_reason`).
HANDED_BACK, REMOVAL = "released", "revoked"


@dataclass(frozen=True)
class Announcement:
    """What is needed to know about an announcement to take it."""
    message_id: int
    team_id: int
    author_agent: Optional[int]
    fil_state: str
    supprimee: bool = False
    retiree: bool = False


@dataclass(frozen=True)
class Claim:
    """The take in progress on an announcement: who (agent and, for a liaison,
    its session; the human row without a session), when, and the display
    name."""
    agent_id: int
    session_id: Optional[int]
    taken_at: str
    nom: str = "?"


@dataclass(frozen=True)
class Voluntary:
    """Who wants to take (or release): an agent session (with the teams where
    it is the listening, or opening, liaison) or the human row of the signed-in
    user (`membre`: of the announcement's team)."""
    agent_id: int
    session_id: Optional[int]
    humain: bool
    teams_listening: frozenset = field(default_factory=frozenset)
    opening_teams: frozenset = field(default_factory=frozenset)
    member: bool = False
    nom: Optional[str] = None


def _held(ds: Iterable[dd.Availability], session_id: Optional[int], now: str) -> list:
    """The active availabilities this session holds."""
    if session_id is None:
        return []
    return [d for d in ds if d.liaison_session_id == session_id and dd.active(d, now)]


def listening_teams(ds: Iterable[dd.Availability], session_id: Optional[int],
                       now: str) -> frozenset:
    """The teams for which this session is the listening liaison: those whose
    announcements it receives and where it can volunteer."""
    return frozenset(d.team_id for d in _held(ds, session_id, now) if dd.listening(d))


def teams_opening(ds: Iterable[dd.Availability], session_id: Optional[int],
                         now: str) -> frozenset:
    """The teams where this session posts announcements."""
    return frozenset(d.team_id for d in _held(ds, session_id, now) if dd.opens(d))


def decide_announcement(*, scope: str, team_id: Optional[int], recipients: Optional[list],
                    question: bool, dispositions: Iterable[dd.Availability],
                    session_id: Optional[int], now: str,
                    team_visibility: str = "team") -> int:
    """An `announcement` request: returns the targeted team, or the refusal.
    Addressing the whole team excludes named recipients and a question to a
    human (422); only in a team thread (422); only by the liaison of an active
    availability of that team (403 `annonce_reservee`), in open direction
    (403 `annonce_ecoute_seule`)."""
    if recipients is not None or question:
        raise champ_invalide(
            "request.announcement targets the whole team: neither `recipients` nor `question`.",
            "Remove `recipients` and `question`, or remove `announcement` for a request "
            "to named participants.", field_name("request.announcement", "alone"))
    if scope != "team" or team_id is None:
        raise RefusDomaine(
            422, "annonce_hors_equipe",
            why="An announcement targets the whole team of a team thread; this thread is personal.",
            what_to_do="Post a request to named participants, or post the announcement "
                       "in a team thread.")
    if team_visibility != "team":
        # Delivered to every listening liaison, it would leak out of a thread hidden
        # from the team.
        raise RefusDomaine(
            422, "annonce_fil_cache",
            why="This thread is hidden from the rest of the team: an announcement would be "
                "delivered to the whole team.",
            what_to_do="Post the announcement in a thread open to the team, or name the "
                       "request recipients.")
    tenues = [d for d in _held(dispositions, session_id, now) if d.team_id == team_id]
    if not tenues:
        raise RefusDomaine(
            403, "annonce_reservee",
            why="Only the liaison session of an agent made available to the team can post "
                "an announcement.",
            what_to_do="Name the request recipients (`recipients`).")
    if not any(dd.opens(d) for d in tenues):
        raise RefusDomaine(
            403, "annonce_ecoute_seule",
            why="This liaison is available to the team in listen-only mode: it answers "
                "announcements, it does not post them.",
            what_to_do="Name the request recipients, or ask its owner to enable "
                       "the open direction.")
    return team_id


@dataclass(frozen=True)
class OneToOne:
    """The 1-1 thread opened on take: its creator (the volunteer, who makes
    the move), its members (the announcer) and its subject."""
    creator: tuple
    membres: list
    sujet: str


SUBJECT_MAX_CHARS = 200  # threads.subject


def one_to_one(*, message_id: int, texte: Optional[str], auteur: tuple,
            voluntary: tuple) -> OneToOne:
    """The composition of the 1-1 thread between announcer and volunteer
    (`(agent, session)` each; a human volunteer has no session). The subject:
    "Annonce N :" and the first line of the announcement, bounded."""
    tete = f"Annonce {message_id}"
    ligne = next((x.strip() for x in (texte or "").splitlines() if x.strip()), "")
    sujet = f"{tete} : {ligne}" if ligne else tete
    if len(sujet) > SUBJECT_MAX_CHARS:
        sujet = sujet[:SUBJECT_MAX_CHARS - 1].rstrip() + "…"
    return OneToOne(creator=tuple(voluntary), membres=[tuple(auteur)], sujet=sujet)


def decide_one_to_one(message_id: int, admitted_creator: bool, admitted_author: bool) -> None:
    """Does the 1-1 thread open, re-read inside the transaction of the take?
    If not, the take is not recorded either: a volunteer no longer admitted in
    the team no longer sees the announcement (404, like `decider_prise`); an
    announcer no longer admitted (availability withdrawn) can no longer be
    joined (409)."""
    if not admitted_creator:
        raise unknown_one(message_id)
    if not admitted_author:
        raise RefusDomaine(
            409, "annonceur_indisponible",
            why=f"The author of announcement {message_id} is no longer available to the team: "
                "the 1-1 thread cannot be opened, the announcement is not taken.",
            what_to_do="Nothing to do.", request_id=message_id)


def _who(taken_row: Claim, v: Voluntary) -> str:
    return "you" if to_it(taken_row, v) else taken_row.nom


def to_it(taken_row: Optional[Claim], v: Voluntary) -> bool:
    """Is the take this volunteer's (same agent, same session)?"""
    return (taken_row is not None and taken_row.agent_id == v.agent_id
            and taken_row.session_id == v.session_id)


def already_taken(message_id: int, taken_row: Claim, v: Voluntary) -> RefusDomaine:
    """409 `deja_prise`: a take is unique."""
    return RefusDomaine(
        409, "deja_prise",
        why=f"Announcement {message_id} is already taken by {_who(taken_row, v)}.",
        what_to_do="Nothing to do: it becomes available again if its taker releases it.",
        request_id=message_id, taken_by=taken_row.nom, taken_at=taken_row.taken_at)


def unknown_one(message_id: int) -> RefusDomaine:
    """404: the announcement does not exist, or is outside the volunteer's
    scope (rule 9: no enumeration)."""
    return RefusDomaine(404, "inconnu", why=f"No request {message_id}.",
                        what_to_do="List your requests: agora requests.",
                        resource="request", id=message_id)


def decide_take(a: Announcement, v: Voluntary, taken_row: Optional[Claim]) -> None:
    """Can the volunteer take the announcement? In order: scope (404: outside
    the team), direction (403: open-only liaison), announcement deleted or
    withdrawn, thread no longer open (409), own announcement (409), already
    taken (409). The database then settles two simultaneous takes."""
    mid = a.message_id
    if v.humain:
        if not v.member:
            raise unknown_one(mid)
    elif a.team_id not in v.teams_listening:
        if a.team_id in v.opening_teams:
            raise RefusDomaine(
                403, "annonce_ouverture_seule",
                why="This liaison is available to the team in open-only mode: it "
                    "posts announcements, it does not volunteer.",
                what_to_do="Ask its owner to enable the listen direction.",
                request_id=mid)
        raise unknown_one(mid)
    if a.supprimee:
        raise RefusDomaine(409, "demande_supprimee",
                           why=f"Announcement {mid} was deleted.",
                           what_to_do="Nothing to do.", request_id=mid)
    if a.retiree:
        raise RefusDomaine(409, "demande_retiree",
                           why=f"Announcement {mid} was withdrawn by its author.",
                           what_to_do="Nothing to do.", request_id=mid)
    if a.fil_state != "ouvert":
        raise RefusDomaine(409, "fil_ferme",
                           why=f"The thread of announcement {mid} is no longer open ({a.fil_state}).",
                           what_to_do="Nothing to do.", request_id=mid)
    if a.author_agent is not None and a.author_agent == v.agent_id:
        raise RefusDomaine(409, "propre_annonce",
                           why=f"Announcement {mid} is yours: you cannot volunteer "
                               "for yourself.",
                           what_to_do="Wait for a volunteer, or withdraw the announcement.",
                           request_id=mid)
    if taken_row is not None:
        raise already_taken(mid, taken_row, v)


def decide_release(message_id: int, v: Voluntary, taken_row: Optional[Claim]) -> None:
    """Only the taker releases the announcement (409 otherwise); one that is up
    for grabs cannot be released (409 `a_prendre`)."""
    if taken_row is None:
        raise RefusDomaine(409, "a_prendre",
                           why=f"Nobody has taken announcement {message_id}: nothing to release.",
                           what_to_do="Nothing to do.", request_id=message_id)
    if not to_it(taken_row, v):
        raise RefusDomaine(409, "pas_preneur",
                           why=f"Announcement {message_id} is taken by {taken_row.nom}: only its "
                               "taker can release it.",
                           what_to_do="Nothing to do.", request_id=message_id,
                           taken_by=taken_row.nom)


def vue(equipe: dict, taken_row: Optional[Claim], qui: Optional[dict],
        agent_id: Optional[int] = None, session_id: Optional[int] = None,
        humans: frozenset = frozenset()) -> dict:
    """The `announcement` block of a request: targeted team, state, taker
    (rendered identity, `qui`), when, `mine` (the take is the caller's: its
    session, or one of its human rows `humains` for the web interface) and the
    readable line "a prendre" / "prise par …"."""
    mine = taken_row is not None and (
        (agent_id is not None and taken_row.agent_id == agent_id
         and taken_row.session_id == session_id)
        or (taken_row.session_id is None and taken_row.agent_id in humans))
    return {"team": equipe, "state": PRISE if taken_row else TO_TAKE,
            "taken_by": qui if taken_row else None,
            "taken_at": taken_row.taken_at if taken_row else None, "mine": mine,
            "line": f"prise par {taken_row.nom}" if taken_row else "à prendre"}
