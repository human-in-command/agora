"""The scope of `quitter` (leave), without database.

`quitter` targets the session asking, not the whole agent. One agent carries
several sessions at once (an expert, an operator…): if the operator leaves a
thread, the expert stays.

- a session participating under its own name (a row with `session_id`) removes
  ITS row only (`session`);
- a session participating through its agent's row (`session_id` NULL, older
  case) removes that row (`ligne_agent`); the other open sessions of the agent
  that participated through it (without their own row) leave too, and the
  thread line names them (`emportees`);
- without a session (the human through the web interface, a call without
  session): all the agent's rows (`agent`), the previous behaviour.

Leaving is announced. The reason is mandatory (one sentence, at most
`RAISON_MAX` characters) and the departure is a separate event, `depart`
(`event_data`: `qui`, `raison`, `auto: false`), which the interface highlights.
Automatic departures (session end, handoff) keep their event and say
`auto: true` and their cause.

The human of the web interface may leave without a reason
(`raison_facultative`); event_data then carries no `raison` and the thread line
simply says « X a quitté le fil ». Agents keep the obligation (`raison`,
`raison_du_client`).

A connector older than 0.1.45, or of unknown version, may leave without a
reason. It becomes « (client à mettre à jour) » (client to be updated). A 0.1.45
or newer connector without a reason is still refused.
"""

from __future__ import annotations

import json
from dataclasses import dataclass
from typing import Optional, Sequence

from . import client
from . import guard
from .thread_rules import without_machine
from .participant import Participant

REASON_MAX = 200
# The first connector version that sends the reason. Older, or unknown: a
# departure without reason is accepted.
REASON_THRESHOLD = "0.1.45"
OLD_CLIENT_REASON = "(client à mettre à jour)"


def raison(raw_value: Optional[str]) -> str:
    """The reason of a departure: absent or blank -> 422 `raison_requise`; more
    than `RAISON_MAX` characters or several lines -> 422 `champ_invalide`.
    Returns the trimmed reason. Pure.

    This is the rule for agents (the `POST /v2/threads/{id}/leave` route and the
    `agora quitter <thread> <reason>` grammar); the human of the web interface
    goes through `raison_facultative`."""
    return guard.one_line(
        raw_value, "raison", "raison_requise",
        why="Leaving a thread must be stated: the reason is required and shown in the thread "
            "so the human understands the departure without having to ask.",
        what=f"Resend with `raison`: a sentence of at most {REASON_MAX} characters "
             "(agora leave <thread> <reason>).",
        limit=REASON_MAX)


def optional_reason(raw_value: Optional[str]) -> Optional[str]:
    """The reason of departure of the web interface's human: offered, not
    required: absent or blank -> None (nothing made up: the thread line just
    says « X a quitté le fil »); present, the same rules as an agent's reason
    (`RAISON_MAX` characters, one line). Pure."""
    if not (raw_value or "").strip():
        return None
    return raison(raw_value)


def client_reason(raw_value: Optional[str], version: Optional[str]) -> str:
    """Accept or refuse a departure according to the connector version and the
    reason. A present reason is validated like `raison`. Without a reason: a
    connector older than `SEUIL_RAISON`, or of unknown version, leaves with
    `RAISON_CLIENT_ANCIEN`; an equal or newer one is refused (422
    `raison_requise`). Pure."""
    if (raw_value or "").strip():
        return raison(raw_value)
    if client.earlier(version, REASON_THRESHOLD) is False:
        return raison(None)
    return OLD_CLIENT_REASON


def qui(*, handle: str, nom: str, role: Optional[str], code: Optional[str],
        repo: Optional[str], color_slot: Optional[int], equipe: bool,
        color_hex: Optional[str] = None) -> dict:
    """The one leaving as the `depart` event carries it. A team thread says
    neither the machine (`sans_machine`, like `nom_dans`), nor the repository,
    nor the colour slot, nor the free colour (nothing of someone else's;
    `color_hex` wins over the slot). Pure."""
    if equipe:
        return {"handle": without_machine(handle), "nom": without_machine(nom), "role": role,
                "code": code, "repo": None, "color_slot": None, "color_hex": None}
    return {"handle": handle, "nom": nom, "role": role, "code": code, "repo": repo,
            "color_slot": color_slot, "color_hex": color_hex}


def departure_data(*, by: str, qui: dict, raison: Optional[str],
                   carried_away: Optional[Sequence[str]] = None,
                   creator: Optional[str] = None, mandat_leve: bool = False) -> dict:
    """The `event_data` of the `depart` event: `par` (`agent` or `humain`),
    `qui`, `auto: false`, then the consequences of the departure (sibling
    sessions carried away, who takes over creation, mandate lifted). `raison`
    is only set if given (the human may leave without it: nothing made up).
    Pure."""
    d = {"par": by, "qui": qui, "auto": False}
    if raison:
        d["raison"] = raison
    if carried_away:
        d["emportees"] = list(carried_away)
    if creator is not None:
        d["createur"] = creator
    if mandat_leve:
        d["mandat_leve"] = True
    return d


@dataclass(frozen=True)
class Sibling:
    """Another open session of the agent: its id and name (role, otherwise
    code)."""
    id: int
    nom: str


@dataclass(frozen=True)
class Scope:
    """What `quitter` removes. `mode`: `session`, `ligne_agent` or `agent`;
    `lignes`: the participation rows that go; `emportees`: the sibling sessions
    that were leaving through the agent's row; `reste_agent`: does the agent
    keep a row in the thread?"""
    agent_id: int
    session_id: Optional[int]
    mode: str
    lignes: tuple[Participant, ...]
    carried_away: tuple[Sibling, ...] = ()
    agent_left: bool = False

    @property
    def leaving_sessions(self) -> tuple[int, ...]:
        """The sessions that leave (`ligne_agent`: the one leaving and its siblings
        carried away; `session`: only the one leaving)."""
        if self.mode == "agent":
            return ()
        return (self.session_id, *(s.id for s in self.carried_away))

    @property
    def created(self) -> bool:
        """Does the one leaving hold creation (one of its rows is `createur`)?"""
        return any(p.role == "createur" for p in self.lignes)

    def remaining_ones(self, lignes: Sequence[Participant]) -> list[Participant]:
        leaving_ones = {(p.agent_id, p.session_id) for p in self.lignes}
        return [p for p in lignes if (p.agent_id, p.session_id) not in leaving_ones]

    def does_cover(self, ident: tuple[Optional[int], Optional[int]]) -> bool:
        """Does the departure carry away the identity (agent, session) holding a
        right (the mandate)? An agent-level identity goes with the agent's row,
        or with the agent's last row in the thread."""
        aid, sid = ident
        if aid is None or aid != self.agent_id:
            return False
        if self.mode == "agent":
            return True
        if sid is None:
            return self.mode == "ligne_agent" or not self.agent_left
        return sid in self.leaving_sessions


def portee(lignes: Sequence[Participant], agent_id: int, session_id: Optional[int],
           siblings: Sequence[Sibling]) -> Optional[Scope]:
    """The scope of the departure of `(agent_id, session_id)` among the rows of
    the thread; `soeurs`: the agent's other open sessions. None: it does not
    participate."""
    own_set = [p for p in lignes if p.agent_id == agent_id]
    if not own_set:
        return None
    if session_id is None:
        return Scope(agent_id, None, "agent", tuple(own_set))
    own_value = [p for p in own_set if p.session_id == session_id]
    if own_value:
        return Scope(agent_id, session_id, "session", tuple(own_value),
                      agent_left=len(own_set) > len(own_value))
    agent = [p for p in own_set if p.session_id is None]
    if not agent:
        return None
    named_ones = {p.session_id for p in own_set}
    carried_away = tuple(s for s in siblings if s.id != session_id and s.id not in named_ones)
    return Scope(agent_id, session_id, "ligne_agent", tuple(agent), carried_away,
                  agent_left=len(own_set) > len(agent))


def last_departure(event_data: Optional[str], le: Optional[str]) -> Optional[dict]:
    """A thread's `dernier_depart` in the web interface list: `{qui, raison,
    le}` from the `event_data` (JSON) of its last `depart`; None without a
    departure. Pure."""
    if not event_data:
        return None
    d = json.loads(event_data)
    return {"qui": d.get("qui"), "raison": d.get("raison"), "le": le}
