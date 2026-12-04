"""Access to a thread and its freshness effects (kept out of `routes/threads.py`:
the sweeper does not import a route).

- `rafraichir`: applies the freshness effects due on the thread (cold closing,
  archiving; once only, §1.3) and passes each notified event to delivery.
  Called on each access (`charger`), by the thread list and by the sweeper.
- `charger`: the thread, its due effects applied first (lazy update: the
  returned state is today's), and the caller's participation (or None), without
  any rights check. THIS single path serves the three doors (session:
  routes/threads.py, operator: routes/admin.py, interface: routes/ui.py): each
  builds its Acteur, then calls `charger` (or `lisible`) rather than reading
  the thread itself; `introuvable` lets a door keep its own 404 text (the
  interface has one, specific to its door).
- `lisible`: `charger`, then the reading rule (`policy.PEUT["lire"]`:
  participant or operator). Otherwise 403 `non_participant`.
- **Scope**: `charger` is also THE scope guard of the three doors, before any
  action and any read. An agent session only reaches the threads its agent is
  admitted to (`domain/thread_scope.admis`, owner read on the agent's machine); the
  operator (token of a machine or interface) and the human row of the interface
  only reach those seen by the user they act for (`domain/thread_scope.voit`, rule 12
  included): the operator token no longer reads "everything". Out of scope: the
  same 404 as a nonexistent thread, nothing says that the thread exists. A
  hidden thread (visibility `participants`) is only reached by a session if it
  participates in it.
"""

from __future__ import annotations

from datetime import datetime
from typing import Callable, Optional

from .. import clock, policy
from ..db import identities
from ..db import threads as tdb
from ..db.threads import thread_scope as pdb
from ..domain import events as ev
from ..domain import thread_scope as dp
from ..domain.thread_row import Thread
from . import breadcrumbs, session_conduct, thread_actions


async def refresh_value(db, tid: int) -> list[dict]:
    """Applies the freshness effects due on the thread; returns the events."""
    events = await tdb.refresh(db, tid, clock.now(), session_conduct.freshness_config(),
                               text_fn=ev.texte)
    for e in events:
        if e["message_id"] is not None:
            await breadcrumbs.lifecycle(db, tid, e["event"], e["message_id"], None)
    return events


async def refresh_due(db, agent_id: Optional[int] = None,
                         session_id: Optional[int] = None,
                         now: Optional[datetime] = None) -> int:
    """The due effects of all the threads the identity sees (all of them without
    an identity: the sweeper); returns the number of events emitted.
    """
    n = 0
    for tid in await tdb.due(db, now or clock.now_dt(), session_conduct.freshness_config(),
                             agent_id, session_id):
        n += len(await refresh_value(db, tid))
    return n


async def in_scope(db, tid: int, agent_id: Optional[int], user_id: Optional[int],
                   session_id: Optional[int] = None) -> bool:
    """The scope guard: an agent session (`agent_id` of an agent) if its agent is
    admitted to the thread; otherwise (operator, human row of the interface) if
    the user `user_id` sees it. The agent is seen from ITS session
    (`session_id`): in a team thread, only its liaison session is admitted. In
    a hidden thread (the 1-1 between liaisons), it must also participate:
    another liaison of the team gets a 404.
    """
    if agent_id is not None:
        m = await pdb.member(db, agent_id, session_id)
        if m is not None and not m.humain:
            p = await pdb.portee(db, tid)
            if p is None:
                return False
            participe = (p.cache and await tdb.participant(db, tid, agent_id, session_id)
                         is not None)
            return dp.reached(p, m, participe)
    return await pdb.sees(db, tid, user_id)


async def load(db, tid: int, agent_id: Optional[int],
                  session_id: Optional[int], *, user_id: Optional[int],
                  not_found: Optional[Callable[[int], Exception]] = None,
                  ) -> tuple[Thread, Optional[dict]]:
    """`introuvable`: the caller's own 404 if the thread does not exist (by
    default `fils.introuvable`); each door keeps its text. `user_id`
    (required): the user the caller acts for (`MachineAuth.user_id`); a thread
    outside their scope returns the same 404 as a nonexistent thread.
    """
    if await tdb.get(db, tid) is None or not await in_scope(db, tid, agent_id, user_id,
                                                             session_id):
        raise (not_found or thread_actions.not_found)(tid)
    await refresh_value(db, tid)
    t = await tdb.get(db, tid)
    return t, await tdb.participant(db, tid, agent_id, session_id)


async def check_readable(db, tid: int, agent_id: Optional[int], session_id: Optional[int],
                  operator: bool, *, user_id: Optional[int]) -> tuple[Thread, Optional[dict]]:
    t, me = await load(db, tid, agent_id, session_id, user_id=user_id)
    kinds_list = ({"participant"} if me is not None else set()) | (
        {"operateur"} if operator else set())
    # A handoff successor reads, read-only, the (closed) threads the session it
    # replaces participated in; it does not join them.
    if me is None and session_id is not None and not operator:
        ancestors = (await identities.lineage(db, session_id)) - {session_id}
        if await tdb.participates_by_lineage(db, tid, ancestors):
            kinds_list.add("heritier")
    if not policy.can("lire", kinds_list):
        raise thread_actions.not_participant(t)
    return t, me
