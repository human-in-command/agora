"""The "For You" card of a session blocked on a permission.

The rule is pure (`domain/permission_wait.py`), the write in
`db/permission_wait.py`; this service plugs them in:
- on reception of activity (`services/activity.du_poste`): create, complete or
  close the session's card;
- in "For You" (`services/ui.pour_toi`): the open cards of the user's sessions;
- "Seen" (`POST /v2/ui/actions/{id}/cloture`, `annulee`): the human removes it
  from "For You"; it does not come back for that blockage. It stays open
  (marked `vue`) as long as the blockage lasts: the session's thread still
  displays it (`services/thread_permissions.py`);
- the sweeper: a card whose session has ended is closed.

The card does not answer the tool (second part,
`docs/conception-permissions.md`).
"""

from __future__ import annotations

from typing import Optional

from .. import clock
from ..db import actions as adb
from ..db import identities
from ..db import permission_wait as pdb
from ..domain import activity as da
from ..domain import permission_wait as dpa
from ..domain import ownership

TYPE = dpa.TYPE


async def after_activity(db, session_id: int, act: Optional[da.Activity], now,
                         seuil_min: float) -> dict:
    """A session's activity has just been taken: its cards follow."""
    if act is None:
        return {"fermees": [], "creee": None}
    bucket_key = dpa.block_key(act.etat, act.detail, act.depuis, act.permission)
    return await pdb.apply_change(db, session_id, act.etat, bucket_key, act.permission, now,
                               clock.format_dt(now), seuil_min)


def seen_card(a) -> dict:
    """A "For You" card. `a`: an `Action` of `actions_ouvertes`."""
    p = a.parametres or {}
    return {"id": a.id, "type": a.type, "session_id": a.cible_session,
            "handle": identities.handle(a.name, a.machine), "agent_type": a.agent_type,
            "session_code": a.session_code, "session_role": a.session_role,
            "machine": a.machine, "depuis": p.get("depuis"),
            "outil": p.get("outil"), "description": p.get("description"),
            "consigne": dpa.instruction(a.agent_type), "demande_le": a.demande_le,
            "vue": bool(p.get("vue"))}


async def opened_ones(db, *, user_id: Optional[int]) -> list[dict]:
    """The blockages in progress of the user's sessions, seen or not, oldest wait
    first. An ended session waits for nothing.
    """
    out = [seen_card(a) for a in ownership.their_own(user_id, await adb.open_actions(db, TYPE))
           if a.session_ended_at is None]
    return sorted(out, key=lambda c: c["depuis"] or "")


async def pour_toi(db, *, user_id: Optional[int]) -> list[dict]:
    """The "For You" cards: the blockages in progress not yet seen."""
    return [c for c in await opened_ones(db, user_id=user_id) if not c["vue"]]


async def marquer_vue(db, action_id: int, by: str) -> bool:
    """"Seen": the human removes the card from "For You"; it stays open until the
    end of the blockage (the thread still displays it).
    """
    return await pdb.marquer_vue(db, action_id, by, clock.now())


async def fermer_sessions_finies(db) -> list[int]:
    """The sweeper closes (`annulee`) the cards whose session has ended.
    Idempotent.
    """
    now = clock.now()
    closed_ones = []
    for r in await pdb.open_of_finished_sessions(db):
        if await pdb.close_all(db, r["id"], "annulee", {
                "constate": "session_terminee", "par": "balayeur",
                "session_terminee_le": r["ended_at"]}, now):
            closed_ones.append(r["id"])
    return closed_ones
