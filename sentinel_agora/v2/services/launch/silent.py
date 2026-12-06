"""The guard against silent spawns. A completed spawn action whose session has not
declared itself `DELAI_S` seconds later is reported once in its origin thread
("Spawned but not declared: …").

The measured case: the first `claude --bg` in a new repository, served by a
reserve process of the daemon that did not yet see the trust set by the
connector; the session ran without its hooks, so without declaring itself, and
nothing said so. Over the 903 spawns declared in a week, the slowest was
declared 44 s after the request: 90 s after the machine's return leaves the
margin. A late declaration still attaches the session
(`apres.rattacher_action`); the line stays.
"""

import asyncio
import logging
from datetime import timedelta

from ... import clock
from ...db import actions as adb
from ...domain import launch as dl
from ._common import line, where_text

logger = logging.getLogger(__name__)

DELAY_S = 90
# No catch-up beyond: at the first startup after delivery (or after a long
# service stop), old spawns stay untouched.
WINDOW_S = 30 * 60
INTERVAL_S = 30


async def report_signal(db) -> list[int]:
    """One pass: the spawns done for more than `DELAI_S` (and less than
    `FENETRE_S`) without a declared session, each reported once. Returns their
    numbers.
    """
    now = clock.now_dt()
    out = []
    for a in await adb.silent_launches(
            db, dl.TYPE_LAUNCH, clock.format_dt(now - timedelta(seconds=DELAY_S)),
            clock.format_dt(now - timedelta(seconds=WINDOW_S))):
        if not await adb.mark_silent(db, a.id, clock.now()):
            continue                # declared or reported meanwhile
        out.append(a.id)
        p = a.parametres or {}
        await line(db, a.fil_origine, "lancement_fait",
                    {"machine": a.machine or "?", "outil": p.get("outil"), "ou": where_text(p),
                     "action": a.id, "muette": DELAY_S}, None)
    return out


async def boucle(db, intervalle_s: float = INTERVAL_S, *,
                 delai_initial_s: float = 0.0) -> None:
    from .._loop import periodic_loop

    async def _not() -> None:
        silent_ones = await report_signal(db)
        if silent_ones:
            logger.info("launch(es) completed without a declared session within %s s: %s",
                        DELAY_S, ", ".join(map(str, silent_ones)))

    await periodic_loop(_not, intervalle_s, log=logger, nom="silent launches",
                            delai_initial_s=delai_initial_s)
