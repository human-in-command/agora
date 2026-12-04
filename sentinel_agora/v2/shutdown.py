"""Service stop, requested once for the whole process.

On stop (SIGTERM, SIGINT), uvicorn accepts no more connections and waits for
requests in progress to finish: long polls (connector stream
`POST /v2/poste/attendre`, host actions `GET /v2/poste/actions`) held their
25 s, and stopping took ~24 s. The entry point raises this flag together with
`should_exit`; every long wait sleeps through `attendre`, which returns as soon
as it is raised: it returns its empty response cleanly, and the connector
reconnects to the next service.

`DELAI_GRACIEUX_S` bounds uvicorn's graceful stop: a request still running
beyond it is cut (a short wait not covered here, a slow read).
"""

import asyncio

GRACEFUL_DELAY_S = 3

_event = asyncio.Event()


def ask() -> None:
    """Stop has been requested: waits in progress return."""
    _event.set()


def asked() -> bool:
    return _event.is_set()


async def attendre(delay_value: float) -> bool:
    """Sleeps `delai` seconds, or less if stop is requested: returns True in
    that case (the long wait ends), False at the end of the delay."""
    if _event.is_set():
        return True
    if delay_value <= 0:
        return False
    try:
        await asyncio.wait_for(_event.wait(), delay_value)
    except asyncio.TimeoutError:
        return False
    return True


def _reset() -> None:
    """For tests: a new flag (an `Event` binds to its loop)."""
    global _event
    _event = asyncio.Event()
