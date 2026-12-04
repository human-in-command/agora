"""An agent's availability and its liaison (vocabulary: `GLOSSARY.md`).

The owner of an agent makes it available to a team; a dedicated session of
that agent, the **liaison**, holds that availability. It is the only way an
agent enters a team thread (rule 4), and only at the level of that session:
never "the whole agent", never a work session of the same agent
(`domain/thread_scope.admis`).

What an availability carries: the **direction** and, if needed, an **expiry**.
No consumption limit (no budget, answers per day or time window): making an
agent available means accepting to pay.

- `listen`: it can be invited into a thread of the team; there it receives
  the named requests and the messages of the threads it takes part in;
- `open`: the liaison opens a team thread and invites team members into it;
- `both`: both.

An availability is **active** as long as it is neither withdrawn nor expired,
and the agent's owner is still a member of the team (rule 8: an agent never has
more rights than its owner). It is checked again on joining, writing and every
delivery (rule 3).

Only the owner makes available, edits, withdraws (rule 3); for anyone else, the
agent is unknown (404, rule 9: no enumeration).

Pure functions: no database, no network (instant unit tests).
"""

from __future__ import annotations

from dataclasses import dataclass
from typing import Iterable, Optional

from .. import clock
from . import thread_scope as dp
from .refus import RefusDomaine, champ_invalide, field

LISTENING = "listen"
OPENING = "open"
BOTH = "both"
DIRECTIONS = (LISTENING, OPENING, BOTH)

ROLE_MAX = 60  # sessions.role
ROLE_PREFIX = "Liaison "


@dataclass(frozen=True)
class Availability:
    """A row of `availabilities`, and what is known of its owner:
    `owner_member`, is the agent's owner still a member of the team?"""
    id: int
    agent_id: int
    team_id: int
    direction: str
    expires_at: Optional[str] = None
    revoked_at: Optional[str] = None
    liaison_session_id: Optional[int] = None
    owner_member: bool = True


def active(d: Availability, now: str) -> bool:
    """Neither withdrawn nor expired, and its owner still in the team."""
    if d.revoked_at is not None or not d.owner_member:
        return False
    return d.expires_at is None or clock.parse(d.expires_at) > clock.parse(now)


def listening(d: Availability) -> bool:
    return d.direction in (LISTENING, BOTH)


def opens(d: Availability) -> bool:
    return d.direction in (OPENING, BOTH)


def liaisons(ds: Iterable[Availability], now: str) -> frozenset:
    """The (team, liaison session) pairs of the active availabilities that
    have a session: what an agent can be in a team thread
    (`domain/thread_scope.Membre.liaisons`)."""
    return frozenset((d.team_id, d.liaison_session_id) for d in ds
                     if d.liaison_session_id is not None and active(d, now))


def exit_reason(p: dict, removed_ones: dict, reason: dict, why_value: str) -> dict:
    """The reason of the system line of a participation that leaves its team
    thread because its owner leaves the team. If the agent was available there
    (`retirees`: (agent, team) -> team name, what the action has just
    withdrawn), the line says the availability was withdrawn, like
    `services/availability.retirer`; otherwise the reason of the departure or
    removal, unchanged. Pure."""
    name_value = removed_ones.get((p["agent_id"], p["team_id"]))
    if name_value is None:
        return reason
    return {"par": "disposition", "equipe": name_value, "cause": why_value}


def validate_direction(raw: Optional[str]) -> str:
    direction_value = (raw or "").strip()
    if direction_value not in DIRECTIONS:
        raise champ_invalide("Le sens d'une mise à disposition est `listen` (écoute), "
                             "`open` (ouverture) ou `both` (les deux).",
                             "Choisir l'un des trois sens.", field("direction", "valeur"))
    return direction_value


def validate_expiry(raw: Optional[str], now: str) -> Optional[str]:
    """Optional; otherwise a future ISO date, returned in the clock format
    (UTC, comparable in SQL)."""
    if raw is None or not raw.strip():
        return None
    try:
        when = clock.parse(raw)
    except ValueError:
        when = None
    if when is None or when <= clock.parse(now):
        raise champ_invalide("L'expiration est une date ISO 8601 à venir.",
                             "Saisir une date future, ou rien pour une mise à disposition "
                             "sans fin.", field("expires_at", "format"))
    return clock.format_dt(when)


def role_liaison(team: str) -> str:
    """The role of the session that holds the availability: « Liaison
    <team> », within the bound of `sessions.role`."""
    return (ROLE_PREFIX + (team or "").strip())[:ROLE_MAX].rstrip()


def owner_guard(user: Optional[int], owner: Optional[int],
                       human: bool, ref: Optional[str]) -> None:
    """Only the agent's owner makes it available, edits it, withdraws it
    (rule 3); a human row is not an agent. Otherwise the agent is unknown
    (404, with the text of an unknown reference)."""
    if user is None or human or owner != user:
        raise dp.out_of_scope(ref)


def unknown_one(availability_id: Optional[int] = None) -> RefusDomaine:
    """404: the availability does not exist, or is not the caller's."""
    return RefusDomaine(
        404, "disposition_inconnue",
        why="No availability with this number belongs to you.",
        what_to_do="List yours: GET /v2/ui/availabilities.",
        availability_id=availability_id)


def unique_guard(existing_one: Optional[Availability]) -> None:
    """Only one non-withdrawn availability per agent and per team: it is
    edited, a second one is not added."""
    if existing_one is not None:
        raise RefusDomaine(
            409, "deja_a_disposition",
            why="This agent is already available to this team.",
            what_to_do=f"Update it: PATCH /v2/ui/availabilities/{existing_one.id}.",
            availability_id=existing_one.id)


def liaison_of(d: Optional[Availability], now: str, ref: Optional[str], *,
               ouverte: bool) -> int:
    """The session through which an agent enters a thread of the team when
    someone other than its liaison invites it: the liaison of an availability
    active in listen. Without it, the agent is unknown (404, like someone
    else's agent). `ouverte`: is the liaison session open? Not spawned yet or
    closed: 409 `liaison_absente` (its owner relaunches it), never a spawn
    from the thread."""
    if d is None or not active(d, now) or not listening(d):
        raise dp.out_of_scope(ref)
    if d.liaison_session_id is None or not ouverte:
        raise RefusDomaine(
            409, "liaison_absente",
            why="This agent's liaison session is not open: it cannot join the thread.",
            what_to_do="Ask its owner to restart its liaison session.",
            agent=ref)
    return d.liaison_session_id


def opening_guard(ds: Iterable[Availability], team_id: int, session_id: Optional[int],
                    now: str) -> Availability:
    """An agent session only opens a team thread if it is the liaison of an
    active availability, in open direction, for that team. Otherwise 404
    `equipe_inconnue`, like a team one is not a member of."""
    held_ones = [d for d in ds if session_id is not None and d.liaison_session_id == session_id
              and active(d, now) and opens(d)]
    dp.guard_team_opening(team_id, [d.team_id for d in held_ones])
    return next(d for d in held_ones if d.team_id == team_id)


def launch_guard(is_liaison: bool) -> None:
    """The liaison does not have the `lancer` (spawn) right: it works in its
    session and does not open another one on its owner's machine."""
    if is_liaison:
        raise RefusDomaine(
            403, "liaison_sans_lancement",
            why="A liaison session cannot spawn sessions.",
            what_to_do="Open a personal thread with its owner and ask them.")
