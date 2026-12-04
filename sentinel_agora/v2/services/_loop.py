"""Resilient periodic execution shared by Agora's background loops
(`sweeper.lifespan`).
"""

from __future__ import annotations

import asyncio
import logging
from typing import Awaitable, Callable


async def periodic_loop(
    step_s: Callable[[], Awaitable[object]],
    intervalle_s: float,
    *,
    log: logging.Logger,
    nom: str,
    delai_initial_s: float = 0.0,
) -> None:
    """Runs `pas()` every `intervalle_s` seconds after an optional offset of
    `delai_initial_s`. Any error other than `CancelledError` is logged without
    interrupting the loop.
    """
    if delai_initial_s > 0:
        await asyncio.sleep(delai_initial_s)
    while True:
        try:
            await step_s()
        except asyncio.CancelledError:
            raise
        except Exception:  # noqa: BLE001
            log.exception("%s : passage en echec, nouvel essai dans %ss", nom, intervalle_s)
        await asyncio.sleep(intervalle_s)
