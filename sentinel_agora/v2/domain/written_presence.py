"""Presence is no longer rewritten on every request.

Signs of life (`sessions.last_seen_at`, `agents.last_seen_at`,
`machine_tokens.last_used_at`, `installations.mesure_le` through the host
service's wait) used to be written on every call: about twenty small
transactions per second, most of the database journal. A row is now only
rewritten if its last write is at least `DELAI_S` old.

The memory of these writes lives in the server process (there is only one),
attached to the open database (`memoire`): a restart starts empty, and the first
request of each row writes. All readers of presence have a threshold well above
`DELAI_S` (the shortest: live host service, 90 s); a displayed date can age by
`DELAI_S` at most.
"""
from __future__ import annotations

from datetime import datetime
from typing import Optional

# The only setting: the minimum gap between two writes of one presence.
DELAY_S = 25.0


def to_write(latest: Optional[datetime], now_value: datetime,
             delay_s: float = DELAY_S, transition: bool = False) -> bool:
    """Must this presence be rewritten? Yes for a real transition, a row never
    written by this process (`derniere` None), or a last write at least
    `delai_s` old. A `maintenant` earlier than the last write (two concurrent
    requests) does not write: the row already carries something newer.
    Pure."""
    if transition or latest is None:
        return True
    return (now_value - latest).total_seconds() >= delay_s


# Under `window_s - MARGE_ATTENTE_S`, the stream's wait fits within the window of
# the pulse written at the same instant.
WAIT_MARGIN_S = 5.0


def clear_wait(wait_s: float, window_s: float,
                    margin_s: float = WAIT_MARGIN_S) -> bool:
    """Must the stream's wait (`waiting_until` = start + `attente_s`) be
    cleared at the end of the call? Not as long as it fits within the pulse
    window (`window_s`, minus the margin): it expires by itself, and
    "listening" is already true from the pulse written at the start. Pure."""
    return wait_s > window_s - margin_s


def memory(db) -> dict:
    """The memory of the last writes, specific to this open database (a new
    database, a restart: empty). Keys: `("session", id)`, `("agent", id)`,
    `("jeton", id)`, `("poste", machine_id)`."""
    m = getattr(db, "_presence_ecrite", None)
    if m is None:
        m = {}
        db._presence_ecrite = m
    return m
