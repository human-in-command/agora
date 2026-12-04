"""The permission a session is waiting for, displayed in its thread as long as the
blockage lasts.

The case: a session stayed 1 h 50 stopped on a permission; the human wrote "I
authorize you" in the thread (a session stopped on a permission does not read
its thread), then clicked "Seen" on the "For You" card, which did not come back
(one card per blockage, on purpose).

So the thread itself shows, above the input, for the whole duration of the
blockage ("Seen" does not remove it), one entry per session, most precise
first:

- a request to answer (open `permission_demande`, within its deadline): Allow /
  Refuse, through the SAME door as "For You" (`POST
  /v2/ui/permissions/{id}/reponse`, unchanged guards);
- otherwise the alert (open `permission_attente`, seen or not): the command and
  where to answer ("its terminal");
- otherwise the activity alone (`attend` / `permission prompt`, not outdated):
  below the alert threshold, or a confirmation that does not go through the
  hook (that of an MCP tool, like `delete_artifact`): without command, with
  where to answer.

Nothing new is stored. Who sees: the owner of the session only (the same filter
as "For You"), in a thread they see, for the sessions that participate in it.
"""

from __future__ import annotations

from typing import Any, Mapping, Optional

from .. import clock
from ..db import identities
from ..db import permission_wait as padb
from ..db.threads.participants import sessions_in_thread
from ..domain import permission_wait as dpa
from ..domain import ownership
from ..domain.activity import activity_view
from . import permission_wait as alert_svc
from . import permission_request as request_svc


def seen_from_activity(row: Mapping[str, Any], now) -> Optional[dict]:
    """The wait of a session read from its activity alone, without a command (it
    is not known); None if the activity is not, or no longer (outdated), a
    permission wait. `row`: a row of `attentes_du_fil`. Pure.
    """
    act = activity_view(row, now)
    if act is None or dpa.block_key(act["etat"], act["detail"], act["depuis"], None) is None:
        return None
    return {"id": f"activite-{row['id']}", "type": dpa.TYPE, "source": "activite",
            "session_id": row["id"], "handle": identities.handle(row["name"], row["machine"]),
            "agent_type": row.get("agent_type"), "session_code": row.get("code"),
            "session_role": row.get("role"), "machine": row.get("machine"),
            "depuis": act["depuis"], "outil": None, "description": None,
            "consigne": dpa.instruction(row.get("agent_type")), "vue": False}


def for_thread(demandes: list[dict], alertes: list[dict], inside: set[int],
                activities: list[dict] = ()) -> list[dict]:
    """What the thread displays, one entry per session of the thread: its request,
    otherwise its alert, otherwise its wait read from the activity
    (`activites`: already of the thread). Oldest wait first. Pure.
    """
    out, taken = [], set()
    for c in list(demandes) + list(alertes):
        if c["session_id"] in inside and c["session_id"] not in taken:
            out.append(c)
            taken.add(c["session_id"])
    out += [a for a in activities if a["session_id"] not in taken]
    return sorted(out, key=lambda c: c.get("depuis") or "")


async def of_thread(db, thread_id: int, *, user_id: Optional[int], enabled: bool) -> list[dict]:
    """The permissions awaited by the user's sessions participating in the thread.
    The thread must be visible to the user: the route checks it beforehand.
    """
    demandes = await request_svc.pour_toi(db, user_id=user_id, enabled=enabled)
    alertes = await alert_svc.opened_ones(db, user_id=user_id)
    sids = {c["session_id"] for c in demandes + alertes}
    inside = await sessions_in_thread(db, thread_id, sids)
    now = clock.now_dt()
    activities = [v for v in (seen_from_activity(r, now) for r in ownership.their_own(
        user_id, await padb.thread_waits(db, thread_id))) if v is not None]
    return for_thread(demandes, alertes, inside, activities)
