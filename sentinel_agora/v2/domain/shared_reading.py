"""Shared reading of an account's quotas, without database.

The problem: Anthropic's usage API answered 429; every host read the same
account every 10 min and backed off on its own after a 429. The owner's
decision: a host only reads if the account has not been read for 15 min; one
429 makes all hosts wait.

No master host: Agora returns to each host, in the response of
`PUT /v2/poste/comptes`, the time from which it may read each account again
(`prochaine_lecture`). The first live host that finds it past reads again; a
host that is off blocks nobody.

- `prochaine_lecture`: the last measure + `INTERVALLE`, or the end of the
  shared backoff if later;
- the backoff: the shared wait after 429s (10, 20, 40 min, ceiling 1 h), reset
  on the first success. Kept in the database (JSON `capacites` of the account,
  key `recul`): in memory, Agora restarts used to erase it and hosts read again
  at once (new 429);
- `Creneaux` (slots): when a new read is allowed, only one host receives it.
  Before, Agora returned the same time to all hosts, each woke up at that time
  and read: two reads of the same account a few seconds apart. The host asks
  (`demande` in a `differe` push); the first receives "now" for
  `DUREE_CRENEAU`, the others the end of the slot, and do not read. The result
  of its read (measure, 429, error) releases it. In memory: it only lives for
  the time of one read.
"""

from __future__ import annotations

from datetime import datetime, timedelta
from typing import Optional

INTERVAL = timedelta(minutes=15)
# Owner decision: as soon as a `5h` window reaches 60 %, re-reading goes to every
# 5 min for providers outside `INTERVALLES` (Z.ai, Google), to avoid a blind jump
# from 88 % to 100 % between two readings 15 min apart. Anthropic keeps 30 min
# (429 limit of the usage API).
FAST_INTERVAL = timedelta(minutes=5)
FAST_READING_THRESHOLD_5H: float = 60.0
# The Claude (Anthropic) account is only read again every 30 min (the usage API
# answers 429, a limit probably shared with Claude Code); other providers keep
# INTERVALLE.
INTERVALS = {"anthropic": timedelta(minutes=30)}
BACKOFF_BASE = timedelta(minutes=10)
BACKOFF_CAP = timedelta(hours=1)
# The time of a read (the host's request, then its push).
DURATION_CRENEAU = timedelta(minutes=2)
# The reason the connector pushes on a 429 (fournisseurs.Raison429).
REASON_429 = "fournisseur : trop de requêtes (429)"


def delay_backoff(n: int) -> timedelta:
    """The wait after the n-th consecutive 429 (n >= 1). Pure."""
    d = BACKOFF_BASE
    for _ in range(1, max(1, n)):
        if d >= BACKOFF_CAP:
            break
        d *= 2
    return min(d, BACKOFF_CAP)


def after_429(backoff: Optional[dict], now: datetime) -> dict:
    """An account's backoff after one more 429: `{"n", "jusqua"}` (ISO), as
    kept in the database. Pure."""
    n = (backoff or {}).get("n")
    n = (n if isinstance(n, int) and n > 0 else 0) + 1
    return {"n": n, "jusqua": (now + delay_backoff(n)).isoformat()}


def end_backoff(backoff: Optional[dict]) -> Optional[datetime]:
    """The end of the stored wait, or None (none, unreadable). Pure."""
    try:
        return datetime.fromisoformat((backoff or {})["jusqua"])
    except (KeyError, TypeError, ValueError):
        return None


class Slots:
    """Per account: the host holding the read slot, and its end."""

    def __init__(self):
        self.held: dict = {}

    def free_up(self, account_id: int) -> None:
        self.held.pop(account_id, None)

    def next_one(self, account_id: int, machine: str, permitted: Optional[datetime],
                  now: datetime, request: bool) -> Optional[datetime]:
        """The time returned to `machine`: `permise` (allowed) if it is in the
        future; otherwise the end of another host's slot if it holds one;
        otherwise, if it asks, the slot is given to it (`permise`, past or
        None: read now)."""
        if permitted is not None and permitted > now:
            return permitted
        t = self.held.get(account_id)
        if t is not None and t[1] > now and t[0] != machine:
            return t[1]
        if request:
            self.held[account_id] = (machine, now + DURATION_CRENEAU)
        return permitted


def effective_interval(provider: Optional[str] = None,
                        usage_5h: Optional[float] = None) -> timedelta:
    """The re-read interval of an account according to its provider and its last
    known `5h` usage. Anthropic stays fixed at 30 min; the others go from 15
    min to 5 min as soon as `5h >= 60 %`. Pure."""
    if provider in INTERVALS:
        return INTERVALS[provider]
    if isinstance(usage_5h, (int, float)) and float(usage_5h) >= FAST_READING_THRESHOLD_5H:
        return FAST_INTERVAL
    return INTERVAL


def next_reading(last: Optional[datetime], backoff_until: Optional[datetime],
                      provider: Optional[str] = None, *,
                      usage_5h: Optional[float] = None) -> Optional[datetime]:
    """When a host can read the account again: the last measure (all hosts) +
    the provider's effective interval, or the end of the backoff if later;
    None: right away (never measured, no backoff). Pure."""
    delay = effective_interval(provider, usage_5h)
    bounds = [t for t in (last + delay if last else None, backoff_until) if t]
    return max(bounds) if bounds else None
