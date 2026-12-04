"""The cycle of a thread: close, reopen, rename, set the goal. Split out of
`services/thread_actions.py`; the same pattern for each action: kinds
(`_commun.genres_de`), pure decision (`domain/thread_rules.py`), write
(`db/threads`), delivery signal.
"""

from __future__ import annotations

from typing import Optional

from ... import clock
from ...actor import Actor
from ...db import identities, messages as mdb, threads as tdb
from ...domain import events as ev
from ...domain.thread_row import Thread
from ...domain.participant import Participant
from ...domain.request_rules import unanswered
from ...domain.thread_rules import (
    conclusion_inscrite, decide_access, decide_goal, decide_closing, decide_rename,
    decide_reopening,
)
from ...domain import guard
from ...errors import AgoraError
from .. import breadcrumbs, wakeups

# `fils` (the package itself, self-referenced from one of its submodules):
# `genres_de` and `motifs` are called THROUGH THE ATTRIBUTE on this module,
# like `garde.guard_text` above, so that `mock.patch.object(fils, "genres_de",
# ...)` (test_invitation_lance.py) actually replaces them: a bare import (`from
# ._commun import genres_de`) would freeze the reference before the patch.
from .. import thread_actions


# Read cap on the open requests of a thread at its closing: beyond it, the list
# of the refusal would be unreadable anyway [a choice].
WAIT_MAX = 200


async def pending_requests(db, t: Thread) -> list[dict]:
    """The requests of thread `t` where a named recipient has not finished
    (`domain.request_rules.sans_reponse`), all read, without a read window:
    closing concerns the whole thread.
    """
    requests, _ = await mdb.thread_requests(db, t.id, 0, True, 0, WAIT_MAX)
    return unanswered(requests, await mdb.statuses(db, [m.id for m in requests]))


async def close_record(db, config, acteur: Actor, t: Thread, me: Optional[Participant],
                 conclusion: Optional[str], confirm: bool = False,
                 optional_conclusion: bool = False) -> int:
    """Closes thread `t` on behalf of `acteur`; returns the id of the system line.
    `t`: the thread as the route loaded it (freshness applied), `me`: the
    actor's participant row (None for the operator). A request still waiting
    for a named recipient blocks, unless `confirm`; the recorded conclusion
    then states the missing answers. `conclusion_facultative`, set by the
    user's interface door (`routes/admin.py`, `op.user_id` not null): the human
    closes without a conclusion (`domain/thread_rules.decider_fermeture`); the
    agents' doors and a machine's operator token keep it mandatory.
    """
    creator_row = await tdb.agent(db, t.created_by) if t.created_by else None
    creator = (identities.handle(creator_row["name"], creator_row["machine"],
                                  creator_row["agent_type"])
                if creator_row else "—")
    kinds_list = await thread_actions.kinds_of(db, t, me, acteur)
    waiting = await pending_requests(db, t) if t.is_ouvert else []
    data = decide_closing(acteur, kinds_list, t, creator, conclusion, confirm, waiting,
                             optional_conclusion=optional_conclusion)
    guard.guard_text({"conclusion": data["conclusion"]}, acteur.handle, str(t.id),
                     motifs=thread_actions.motifs(config))
    line = ev.texte("fermeture", data)
    mid = await tdb.close(db, t.id, acteur.agent_id, acteur.session_id,
                          conclusion_inscrite(data),
                          line, clock.now(),
                          reason="operateur" if acteur.is_operator else "volontaire",
                          event_data=data)
    if mid is None:  # closed meanwhile (sweeper, another call)
        raise AgoraError(409, "deja_ferme", why=f"Thread {t.id} was just closed.",
                         what_to_do="Re-read the thread.", thread_id=t.id)
    # A wake-up only lives in an open thread: closing stops its own ones, one
    # line each, caused by whoever closes (like the closing line). Another
    # closing path is caught up by the loop.
    await wakeups.stop_of_thread(db, t.id, "fil_ferme", acteur)
    await breadcrumbs.report_signal(db, acteur, t.id, "fermeture", mid)
    return mid


async def reopen_record(db, config, acteur: Actor, t: Thread, me: Optional[Participant],
                  motif: Optional[str]) -> int:
    """Reopens thread `t` (closed, voluntarily or cold); returns the id of the
    system line. The thread becomes fresh again; delivery signal signed by the
    actor.
    """
    data = decide_reopening(acteur, await thread_actions.kinds_of(db, t, me, acteur), t, motif)
    guard.guard_text({"reason": data["motif"]}, acteur.handle, str(t.id),
                     motifs=thread_actions.motifs(config))
    mid = await tdb.reopen(db, t.id, acteur.agent_id, acteur.session_id,
                           ev.texte("reouverture", data), clock.now(), event_data=data)
    if mid is None:  # reopened meanwhile (sweeper, another call)
        raise AgoraError(409, "deja_ouvert", why=f"Thread {t.id} was just reopened.",
                         what_to_do="Re-read the thread.", thread_id=t.id)
    await breadcrumbs.report_signal(db, acteur, t.id, "reouverture", mid)
    return mid


async def rename_record(db, config, acteur: Actor, t: Thread, me: Optional[Participant],
                   sujet: str) -> Optional[int]:
    """Renames thread `t`; returns the id of the system line, or None if the
    subject is unchanged (nothing is traced: `renamed: false`). `renommage`
    register.
    """
    data = decide_rename(acteur, await thread_actions.kinds_of(db, t, me, acteur), t, sujet)
    guard.guard_text({"subject": data["nouveau"]}, acteur.handle, str(t.id),
                     motifs=thread_actions.motifs(config))
    if data["nouveau"] == data["ancien"]:
        return None
    return await tdb.rename(db, t.id, data["ancien"], data["nouveau"], acteur.agent_id,
                            acteur.session_id, ev.texte("renommage", data), clock.now(),
                            event_data=data)


async def configure_access(db, acteur: Actor, t: Thread, me: Optional[Participant],
                       acces: str) -> Optional[int]:
    """Switches thread `t` to `libre` (free) or `invitation`; returns the id of
    the system line, or None if the thread already has it (nothing is traced).
    The creator (agent session) or a participating human (the interface).
    """
    data = decide_access(acteur, await thread_actions.kinds_of(db, t, me, acteur), t, acces)
    if data is None:
        return None
    return await tdb.set_acces(db, t.id, data["acces"], acteur.agent_id, acteur.session_id,
                               ev.texte("renommage", data), clock.now(), event_data=data)


async def set_goal_text(db, config, acteur: Actor, t: Thread, me: Optional[Participant],
                    but: str) -> Optional[int]:
    """Sets, replaces or reconfirms the goal of thread `t`; returns the id of the
    system line, or None if the thread already has this same goal still fresh.
    """
    data = decide_goal(acteur, await thread_actions.kinds_of(db, t, me, acteur), t, but)
    guard.guard_text({"goal": data["but"]}, acteur.handle, str(t.id),
                     motifs=thread_actions.motifs(config))
    now_dt = clock.now_dt()
    if t.goal == data["but"]:
        eb = (await tdb.goals_state(db, [t.id])).get(t.id) or {}
        if not thread_actions.goal_is_old(t.goal, eb.get("but_le"), eb.get("messages_depuis", 0), now_dt):
            return None
        data = {**data, "reconfirme": True}
    return await tdb.set_goal(db, t.id, data["but"], acteur.handle, acteur.agent_id,
                              clock.format_dt(now_dt), acteur.session_id, event_data=data,
                              text_fn=ev.texte)
