"""The two helpers shared by several families of `services/fils/`, which read the
database or the clock (hence NOT pure, `domain/thread_rules.py` would refuse
them): `genres_de` (cycle, composition, registre) and `human_spoke_at`
(composition.ouvrir, registre.mandat).
"""

from __future__ import annotations

from datetime import datetime, timedelta
from typing import Optional

from ... import clock
from ...actor import Actor
from ...db import threads as tdb
from ...domain import access as acces
from ...domain.thread_row import Thread
from ...domain.participant import Participant
from ...errors import AgoraError, champ_invalide, field


async def kinds_of(db, t: Thread, me: Optional[Participant], acteur: Actor) -> set[str]:
    """What the actor is with respect to the thread: `operateur`, `humain`, or,
    for an agent, `agent` (always), `participant` (if it has a row), `createur`
    and `mandataire` (full identity, and still a participant). The creator of a
    thread opened "without me" (`creator_absent`) never entered: the `createur`
    kind (close, rename, set access) is theirs without participating; a creator
    who left or was removed through the interface no longer has it.
    """
    if acteur.is_operator:
        return {"operateur"}
    if acteur.is_human:
        return {"humain"} | ({"participant"} if me is not None else set())
    kinds_list: set[str] = {"agent"}
    if me is not None:
        kinds_list.add("participant")
    if acces.is_free(t):  # reopen a free thread without participating in it
        kinds_list.add("fil_libre")
    if (me is not None or t.creator_absent) and tdb.holds(
            await tdb.creator_identity(db, t), acteur.agent_id, acteur.session_id):
        kinds_list.add("createur")
    if me is not None and tdb.holds(tdb.mandate_identity(t), acteur.agent_id,
                                    acteur.session_id):
        kinds_list.add("mandataire")
    return kinds_list


def human_spoke_at(value: Optional[str], name: str) -> str:
    """"the user spoke to me at ...": ISO 8601 with time zone, not in the future.
    Returns the normalized timestamp (UTC, server format).
    """
    now = clock.now_dt()
    if value is None:
        return clock.format_dt(now)
    problem = None
    try:
        dt = datetime.fromisoformat(value.strip().replace("Z", "+00:00"))
        if dt.tzinfo is None:
            problem = "timezone required (e.g. 2026-09-24T18:02:00+02:00)"
        elif dt > now + timedelta(minutes=1):
            problem = "in the future"
    except ValueError:
        problem = "ISO 8601 timestamp expected (e.g. 2026-09-24T18:02:00+02:00)"
    if problem:
        raise champ_invalide(
            why=f"{name}: {problem} (received: {value!r}).",
            what_to_do="Provide the time the human spoke to you, with its timezone.",
            fields=field(name, problem))
    return clock.format_dt(dt)
