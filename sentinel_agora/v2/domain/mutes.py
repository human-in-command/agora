"""Converting mutes into departures, without database.

Owner decision: muting a thread disappears, leaving the thread replaces it. A
muted session was "no longer in the thread but still in the thread": one could
neither talk to it nor invite it back. The migration (`db/schema._migrate_53_54`)
replays each existing mute as a departure, following the plan `convertir`
returns:

- **archived** thread: nothing moves (an archived thread no longer changes, like
  a session end); the mute disappears with its table;
- **open** thread: departure, with its line « X a quitté le fil »;
- **closed** thread: departure without a line: it would wake the remaining
  participants of a finished thread (a trace wakes nobody); unless the one
  leaving held the mandate: lifting it is recorded in the register, anchored on
  the line;
- the **last participant** does not leave (never a thread without participants,
  like `quitter`); the **creator** who leaves hands over creation
  (`choisir_successeur`);
- a session mute without its own row (already gone, or covered by its agent's
  row) removes nothing: the siblings are not made to leave.

The scope of each departure is that of the mute: the session alone, or the whole
agent for a mute from before sessions had rows (`session_id` NULL).
"""

from __future__ import annotations

from dataclasses import dataclass, replace
from typing import Mapping, Optional, Sequence

from .thread_rules import choose_successor, without_machine
from .identity import nom_session
from .participant import Participant


@dataclass(frozen=True)
class Mute:
    """A row of `thread_mutes`: `session_id` None, the whole agent."""
    thread_id: int
    agent_id: int
    session_id: Optional[int]


@dataclass(frozen=True)
class ThreadToConvert:
    """What the plan reads of a thread: its state, its scope (naming without
    machine in a team thread), its mandate and participation rows (identity
    joined)."""
    id: int
    state: str
    scope: str
    mandate_holder: Optional[int]
    mandate_session: Optional[int]
    lignes: tuple[Participant, ...]


@dataclass(frozen=True)
class Departure:
    """The fate of a mute. `issue`: `depart`, `archive`, `dernier` (last
    participant, stays) or `deja_parti` (nothing to remove). `lignes`: the
    removed participations; `retire`: their name in the thread line;
    `successeur`: who takes over creation, named `nom_successeur` in the
    line."""
    sourdine: Mute
    issue: str
    lignes: tuple[Participant, ...] = ()
    retire: Optional[str] = None
    ligne_du_fil: bool = False
    successeur: Optional[Participant] = None
    mandat_leve: bool = False
    nom_successeur: Optional[str] = None


def _name_of(p: Participant, session_id: Optional[int], scope: str) -> str:
    """A participant as the line names them: `handle#role-or-code` for a
    session (like a session end), the handle for the whole agent; without
    machine in a team thread."""
    nom = p.handle
    if session_id is not None:
        nom += "#" + (nom_session(p.session_role, p.session_code) or str(session_id))
    return without_machine(nom) if scope == "team" else nom


def _covers(sourdine: Mute, agent: Optional[int], session: Optional[int]) -> bool:
    """`participants.covers`, without database: does the departure of the mute
    carry away the identity (agent, session) holding a right?"""
    if agent is None or agent != sourdine.agent_id:
        return False
    return sourdine.session_id is None or session is None or session == sourdine.session_id


def convert(mutes: Sequence[Mute],
              threads: Mapping[int, ThreadToConvert]) -> list[Departure]:
    """The plan, one entry per mute, in order (thread, agent, session). The
    departures of one thread chain: each sees the rows the previous ones left,
    and the mandate they lifted."""
    remaining_ones: dict[int, list[Participant]] = {i: list(f.lignes) for i, f in threads.items()}
    mandates: dict[int, tuple[Optional[int], Optional[int]]] = {
        i: (f.mandate_holder, f.mandate_session) for i, f in threads.items()}
    plan: list[Departure] = []
    for s in sorted(mutes, key=lambda x: (x.thread_id, x.agent_id, x.session_id or 0)):
        thread_row = threads.get(s.thread_id)
        if thread_row is None:
            plan.append(Departure(s, "deja_parti"))
            continue
        if thread_row.state == "archive":
            plan.append(Departure(s, "archive"))
            continue
        lignes = remaining_ones[s.thread_id]
        leavers = [p for p in lignes if p.agent_id == s.agent_id
                    and (s.session_id is None or p.session_id == s.session_id)]
        if not leavers:
            plan.append(Departure(s, "deja_parti"))
            continue
        reste = [p for p in lignes if p not in leavers]
        if not reste:
            plan.append(Departure(s, "dernier"))
            continue
        succ = (choose_successor(reste)
                if any(p.role == "createur" for p in leavers) else None)
        mandat_leve = _covers(s, *mandates[s.thread_id])
        if succ is not None:
            reste = [replace(p, role="createur") if p is succ else p for p in reste]
        remaining_ones[s.thread_id] = reste
        if mandat_leve:
            mandates[s.thread_id] = (None, None)
        plan.append(Departure(s, "depart", tuple(leavers), _name_of(leavers[0], s.session_id, thread_row.scope),
                           thread_row.state == "ouvert" or mandat_leve, succ, mandat_leve,
                           _name_of(succ, succ.session_id, thread_row.scope) if succ is not None else None))
    return plan


def event_data(retire: str, successeur: Optional[str], mandat_leve: bool) -> dict:
    """The `event_data` of a converted mute's line: event `retrait`, carried
    without actor (`par: "systeme"`), variant `quitte`, cause `sourdine`."""
    data = {"par": "systeme", "quitte": True, "cause": "sourdine", "retire": retire}
    if successeur is not None:
        data["createur"] = successeur
    if mandat_leve:
        data["mandat_leve"] = True
    return data


def comptes(plan: Sequence[Departure]) -> dict[str, int]:
    """The counts of the plan, by outcome, and the lines written in threads."""
    out = {k: 0 for k in ("depart", "archive", "dernier", "deja_parti")}
    for d in plan:
        out[d.issue] += 1
    out["lignes_du_fil"] = sum(1 for d in plan if d.issue == "depart" and d.ligne_du_fil)
    return out
