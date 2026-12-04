"""The periods of the Network view, in the user's days (kept out of
`routes/ui.py` so they can be tested without a database).

- `periode(now, h, premier)`: the single period of the overview screen: start,
  size and number of slices. 3 h -> 5 min (36); 24 h -> 30 min (48); 7 d ->
  4 h (42); 30 d and "since always" -> one Paris day: bounds follow
  Europe/Paris, a clock change does not cut the night in two. Sliced periods
  are aligned on a fixed GRID: start = now rounded down to the slice, minus the
  duration, within one slice, which is the current one: the last, partial one,
  contains now. The body of the view then only changes when a slice passes or a
  message arrives (otherwise the slices slid with now, a message moved from one
  to the next within a second, and no 304 held).
- `Periode.tranche(instant)`: a message's slice, bounded to the period.
- `jours_de_paris(now, n)`: the user's last `n` days, today included, each
  `[midnight, next midnight[` Paris time: 23 h or 25 h on clock changes
  (day-by-day activity).

Pure functions: no database, no clock (the instant is given).
"""

from __future__ import annotations

from dataclasses import dataclass
from datetime import date, datetime, time, timedelta
from typing import Optional

from ..clock import PARIS  # the user's days, not the server's (UTC);
                            # single constant (re-exported).

# `window_h`: 3 h by default; 0 = "since always", bounded to the first counted
# message. Any other value is refused: the period is a display choice, not free
# data.
HOURS = (3, 24, 168, 720, 0)


@dataclass(frozen=True)
class Period:
    since: datetime
    bucket_min: int    # size of a slice, in minutes (1440: one Paris day)
    buckets: int       # number of slices
    paris: bool        # slices in Paris days, not uniform multiples

    def raw_slice(self, instant: datetime) -> int:
        """The slice of an instant, unbounded. Uniform: floor of the minutes
        elapsed since `since`. Paris days: difference of local dates."""
        if self.paris:
            return (instant.astimezone(PARIS).date() - self.since.astimezone(PARIS).date()).days
        return int((instant - self.since).total_seconds() // 60 // self.bucket_min)

    def slice_row(self, instant: datetime) -> int:
        """A message's slice, brought within `[0, buckets - 1]`."""
        return min(self.buckets - 1, max(0, self.raw_slice(instant)))

    def contains(self, instant: datetime) -> bool:
        """Does the instant fall in the period (from `since`)?"""
        return instant >= self.since


# The grid of the live heat: the last 2 hours in 5-minute slices, aligned on now
# like those of the 3 h view. Each period serves it per thread
# (`series_recente`): beyond 3 h, a 4-hour or one-day slice does not say whether a
# thread spoke 5 min or 3 h ago.
RECENT_MIN = 5
RECENT_SLICES = 24


def recent_one(now: datetime) -> Period:
    return _in_slices(now, RECENT_MIN, RECENT_SLICES)


def _grille(now: datetime, bucket_min: int) -> datetime:
    """`now` rounded down to the slice of `bucket_min` minutes, on the grid of
    whole minutes of the epoch: the same for everyone, independent of the time
    zone. Pure."""
    step_size = bucket_min * 60
    return datetime.fromtimestamp((int(now.timestamp()) // step_size) * step_size,
                                  tz=now.tzinfo)


def _in_slices(now: datetime, bucket_min: int, buckets: int) -> Period:
    """The sliced period aligned on the grid (module docstring): the start
    follows `now rounded down to the bucket, minus the duration`, within one
    slice; the last, partial one contains `now`. Pure."""
    since = _grille(now, bucket_min) - timedelta(minutes=(buckets - 1) * bucket_min)
    return Period(since, bucket_min, buckets, False)


def paris_midnight(day_value: date) -> datetime:
    return datetime.combine(day_value, time.min, tzinfo=PARIS)


def period(now: datetime, h: int, premier: Optional[datetime]) -> Period:
    """The period of `h` hours ending at the current slice; `premier`: the
    first counted message (for `h == 0`, "since always"; for `h == 720`, the
    earliest start). Sliced periods are aligned on the grid (module
    docstring)."""
    if h == 3:
        return _in_slices(now, 5, 36)
    if h == 24:
        return _in_slices(now, 30, 48)
    if h == 168:
        return _in_slices(now, 240, 42)
    if h == 720:
        # At the first counted message if it is more recent than 30 days (`premier`, when
        # given); otherwise the timeline opened on empty days before any data.
        today = now.astimezone(PARIS).date()
        started = today - timedelta(days=29)
        if premier is not None:
            started = min(today, max(started, premier.astimezone(PARIS).date()))
        return Period(paris_midnight(started), 1440, (today - started).days + 1, True)
    # 0: since always, from the first counted message.
    since = premier or now
    days = (now.astimezone(PARIS).date() - since.astimezone(PARIS).date()).days + 1
    return Period(since, 1440, max(1, days), True)
