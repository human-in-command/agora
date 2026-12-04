"""A thread's scope and the single access guard (vocabulary:
`GLOSSARY.md`).

A thread has a **scope** set at creation, never changed (rule 2):

- `personal`: it belongs to a user (`owner_user_id`). Only that user and their
  own agents enter (rule 4); nobody else sees it, neither organization admin nor
  platform admin (rule 9);
- `team`: it belongs to a team (`team_id`). All its human members see it in
  full; an agent only enters through an availability (rule 4) and only at the
  level of its liaison session: never "the whole agent", never a work session of
  the same agent (`domain/availability.py`).

Two questions, two pure functions, and only them:

- `admis(portee, membre)`: can this participant (an agent, or a user's human
  row) be IN this thread: enter, read, write, receive its messages? Checked on
  joining, writing, reading and every delivery: a participation forced into the
  database opens nothing;
- `voit(utilisateur, portee, equipes, membres)`: does this user (through the web
  interface or the token of one of their machines) see this thread? The owner of
  a machine sees all the threads their agents take part in, whatever the scope
  (rule 12), without being able to enter them. Only ADMITTED participations
  count: a participation forced into the database opens nothing, not even to its
  owner.

An agent's owner is that of its machine (rule 1), read on the agent's machine,
never on the session; a human row's owner is its user (`agents.user_id`). Out of
scope, the answer is 404 with neutral text (rule 9: no enumeration).

A team thread has a **visibility** (`team_visibility`): `team` (default: all
human members of the team see it) or `participants` (the 1-1 thread between
liaisons opened when an announcement is taken: only its human participants and,
by rule 12, the owners of its agents see it; another team member gets 404, a
team liaison that does not take part cannot reach it: `atteint`). "Open to the
team" switches it to `team`, with no way back
(`decider_ouverture_a_l_equipe`). Visibility does not touch `admis`: a
participant can bring a team member in, which opens it to them.

Pure functions: no database, no network (instant unit tests).
"""

from __future__ import annotations

from dataclasses import dataclass, field
from typing import Iterable, Optional

from .refus import RefusDomaine

PERSONAL = "personal"
TEAM = "team"
SCOPES = (PERSONAL, TEAM)

# The visibility of a team thread (`threads.team_visibility`).
VISIBLE_TEAM, VISIBLE_PARTICIPANTS = "team", "participants"


@dataclass(frozen=True)
class Scope:
    """A thread's scope: `scope`, and its owner (personal) or its team (team):
    exactly one of the two, like the database CHECK."""
    scope: str
    owner_user_id: Optional[int] = None
    team_id: Optional[int] = None
    # `participants` hides a team thread from the rest of the team.
    team_visibility: str = VISIBLE_TEAM

    @property
    def cache(self) -> bool:
        return self.scope == TEAM and self.team_visibility == VISIBLE_PARTICIPANTS


@dataclass(frozen=True)
class Member:
    """A possible participant of a thread: an agent (its `proprietaire` is its
    machine's) or a user's human row (`humain`, its `proprietaire` is that
    user, `equipes` theirs). `session`: the session at stake (that of the
    participation row, or the calling session; None: the whole agent);
    `liaisons`: the (team, liaison session) pairs of the agent's active
    availabilities (`domain/availability.liaisons`)."""
    proprietaire: Optional[int]
    humain: bool = False
    equipes: frozenset = field(default_factory=frozenset)
    session: Optional[int] = None
    liaisons: frozenset = field(default_factory=frozenset)


def personal(proprietaire: int) -> Scope:
    """The scope of a personal thread: its creator's."""
    return Scope(PERSONAL, owner_user_id=proprietaire)


def equipe(team_id: int) -> Scope:
    """The scope of a team thread: its team's."""
    return Scope(TEAM, team_id=team_id)


def guard_team_opening(team_id: int, equipes: Iterable[int]) -> None:
    """Only a member of the team opens a thread there. Otherwise 404
    `equipe_inconnue`, with the same text as a non-existent team: no
    enumeration (rule 9)."""
    if team_id not in set(equipes):
        raise RefusDomaine(
            404, "equipe_inconnue",
            why="No team with that name is open to you.",
            what_to_do="Choose a team you are a member of (People view).")


def vue(scope: str, team_id: Optional[int], names: dict,
        team_visibility: str = VISIBLE_TEAM) -> dict:
    """A thread's scope as the list and the sheet return it: `scope` and, for a
    team, `team` (id, name, organization; names are None if the team is not
    readable) and `team_visibility` (None for a personal thread).
    `noms`: {id: {name, organization}}."""
    if scope != TEAM:
        return {"scope": scope, "team": None, "team_visibility": None}
    n = names.get(team_id) or {}
    return {"scope": scope, "team": {"id": team_id, "name": n.get("name"),
                                     "organization": n.get("organization")},
            "team_visibility": team_visibility}


def participe(user_row: Optional[int], membres: Iterable[Member]) -> bool:
    """Is this user's human row in the thread? Reading a team thread does not
    make one a participant: only a participant is woken up."""
    return user_row is not None and any(
        m.humain and m.proprietaire == user_row for m in membres)


def softened(scope: str, user_row: Optional[int], membres: Iterable[Member]) -> bool:
    """A team thread where none of this user's agents is active is shown
    dimmed (glossary, case 1 §3.5 c); a personal thread never."""
    return scope == TEAM and not any(
        not m.humain and m.proprietaire == user_row for m in membres)


def admitted(p: Scope, m: Member) -> bool:
    """Can this participant be in this thread (enter, read, write,
    receive)?"""
    if m.proprietaire is None:
        return False
    if p.scope == PERSONAL:
        return p.owner_user_id is not None and m.proprietaire == p.owner_user_id
    if p.scope == TEAM:
        if p.team_id is None:
            return False
        if m.humain:  # a human, if a member of the team
            return p.team_id in m.equipes
        # An agent, through an active availability, at the level of its liaison session
        # ONLY: neither the whole agent nor its work sessions.
        return m.session is not None and (p.team_id, m.session) in m.liaisons
    return False


def sees(user_row: Optional[int], p: Scope, equipes: Iterable[int],
         membres: Iterable[Member]) -> bool:
    """Does this user see this thread? Their own (personal), one of their
    teams', or a thread where one of their agents takes part (rule 12). A human
    row is not an agent: it opens nothing to its user through rule 12. Only an
    admitted participation counts. A hidden thread (visibility `participants`)
    is only seen by a team member if they take part in it (their human row). A
    `guest`, whose team is not in `equipes`
    (`db/threads/thread_scope.equipes`), sees a team thread where their human row
    takes part and is admitted (team member: `Membre.equipes`)."""
    if user_row is None:
        return False
    membres = list(membres)
    if p.scope == PERSONAL and p.owner_user_id == user_row:
        return True
    if p.scope == TEAM and p.team_id is not None and p.team_id in set(equipes):
        if not p.cache or participe(user_row, membres):
            return True
    if p.scope == TEAM and any(m.humain and m.proprietaire == user_row and admitted(p, m)
                                 for m in membres):
        return True
    return any(not m.humain and m.proprietaire == user_row and admitted(p, m)
               for m in membres)


def reached(p: Scope, m: Member, participe: bool) -> bool:
    """Does an agent session reach this thread (read it, act in it)? Admitted,
    and, in a hidden thread, participating: another team liaison knows nothing
    of it, 404."""
    return admitted(p, m) and (participe or not p.cache)


def visible_of(p: Scope, membres: Iterable[Member]) -> Optional[set]:
    """The users who see a hidden thread, admins aside ("Visible to: …"): its
    human participants and the owners of its admitted agents (rule 12). None: a
    thread open to the team (or personal)."""
    if not p.cache:
        return None
    return {m.proprietaire for m in membres if m.proprietaire is not None
            and (m.humain or admitted(p, m))}


def already_open() -> RefusDomaine:
    return RefusDomaine(409, "deja_ouvert", why="This thread is already visible to the whole team.",
                        what_to_do="Nothing to do.")


def decide_team_opening(p: Scope, confirmed: bool) -> None:
    """"Open to the team": a hidden team thread becomes visible to the whole
    team. Irreversible (what has been read is not hidden again), hence the
    required confirmation."""
    if p.scope != TEAM:
        raise RefusDomaine(
            422, "fil_personnel",
            why="A personal thread cannot be opened to a team: its scope never changes.",
            what_to_do="Open a thread in the team and summarize the subject there.")
    if not p.cache:
        raise already_open()
    if not confirmed:
        raise RefusDomaine(
            422, "confirmation_requise",
            why="Opening the thread to the team is irreversible: all members will read its "
                "entire history, and it cannot be hidden again.",
            what_to_do="Resend with `confirm: true`.")


def own_ones(user_row: Optional[int], membres: dict) -> set:
    """Among `membres` (agent -> `Membre`), the agents owned by
    `utilisateur`."""
    if user_row is None:
        return set()
    return {a for a, m in membres.items() if m.proprietaire == user_row}


def designable(p: Optional[Scope], m: Optional[Member], own_value: bool = False) -> bool:
    """Can a reference (`name@machine`, `#code`, `#role`) designate this
    possible participant in this scope? Resolution only happens among what the
    scope admits, at agent level: in a personal thread, the agents and human
    row of its owner; in a team thread, its human members and the agents that
    have a liaison there (the liaison session itself is then checked by
    `admis`). The rest is unknown: nothing says it exists. `propre`: removing a
    participant of the caller themselves, which stays designable when the scope
    no longer admits it (a withdrawn liaison leaves it orphaned in the team
    thread)."""
    if p is None or m is None or m.proprietaire is None:
        return False
    if own_value:
        return True
    if p.scope == TEAM and not m.humain:
        return p.team_id is not None and any(eq == p.team_id for eq, _ in m.liaisons)
    return admitted(p, m)


def detailed(p: Optional[Scope], m: Optional[Member],
             caller: Optional[int] = None) -> bool:
    """Can an error detail this participant (its sessions, their codes and
    roles, its namesakes)? Only if it belongs to the caller: `appelant`, or
    failing that the owner of a personal thread (only their agents are
    designable there). In a team thread without a known caller, never."""
    if m is None or m.proprietaire is None:
        return False
    if caller is None and p is not None and p.scope == PERSONAL:
        caller = p.owner_user_id
    return caller is not None and m.proprietaire == caller


def unknown_agent(refs: Iterable[str]) -> RefusDomaine:
    """404 `agent_inconnu`: the ONLY constructor, for a reference that
    designates nothing as for another user's agent (out of scope): same text,
    same fields: no enumeration (rule 9)."""
    refs = [r for r in refs if r]
    qui = ": " + ", ".join(refs) if refs else " this reference"
    return RefusDomaine(
        404, "agent_inconnu",
        why=f"No declared identity matches{qui}.",
        what_to_do="Check the `name@machine` handle (agora pulse lists identities).",
        unknown=refs)


def out_of_scope(ref: Optional[str] = None) -> RefusDomaine:
    """404 `agent_inconnu`: the target of an enrollment in a thread is not
    admitted. The body is that of an unknown reference (`agent_inconnu`): it
    does not say that another user's agent exists."""
    return unknown_agent([ref] if ref else [])


def not_admitted(thread_id: Optional[int] = None) -> RefusDomaine:
    """404 `hors_portee`: the database guard (or an action on oneself, like
    joining a thread one sees through rule 12 without being able to enter):
    the identity is not admitted in the thread."""
    thread_row = f" {thread_id}" if thread_id is not None else ""
    return RefusDomaine(
        404, "hors_portee",
        why=f"This identity is not allowed in thread{thread_row}: a personal thread "
            "only admits its owner and their agents.",
        what_to_do="Open your own thread and summarize the subject there.",
        thread_id=thread_id)
