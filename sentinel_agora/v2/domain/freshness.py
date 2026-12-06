"""Decaying freshness of a thread: the rules, without database or network
(§1.3, §3.2).

The tier is not stored: it is computed on read from `last_activity_at` (last
agent message, or reopening) and the configuration thresholds (`freshness.*`).
Changing a threshold therefore takes effect at once, without rewriting the
database.

| tier    | age since `last_activity_at`        | effect                                    |
|---------|-------------------------------------|-------------------------------------------|
| frais   | < tiede_after_h                     | none                                      |
| tiede   | [tiede_after_h, froid_after_h[      | `fil_tiede` reminder on writing; left out |
|         |                                     | of the welcome sheet                      |
| froid   | [froid_after_h, archive_after_h[    | open thread -> closed (`froid`), notified |
| archive | >= archive_after_h                  | thread -> archived, read-only             |

(frais = fresh, tiede = warm, froid = cold.)

The **effects** (`effects`) are stored by the caller, once: they notify people.
A thread that jumps straight from fresh to archive (service stopped, no access)
gets both effects, in order: closing notified, then archiving.
"""

from datetime import datetime, timedelta
from typing import Optional


FRESH, WARM, COLD, ARCHIVE = "frais", "tiede", "froid", "archive"
TIERS = (FRESH, WARM, COLD, ARCHIVE)

CLOSE_COLD = "fermeture_froid"
ARCHIVE_IT = "archivage"

WARM_REMINDER = {"rule": "fil_tiede", "line": "le sujet est-il toujours d'actualite ?"}


def _hours(cfg) -> tuple[float, float, float]:
    return (float(cfg.tiede_after_h), float(cfg.froid_after_h), float(cfg.archive_after_h))


def palier(now: datetime, last_activity_at: datetime, cfg) -> str:
    """A thread's tier from its age alone. `cfg` carries `tiede_after_h`,
    `froid_after_h`, `archive_after_h` (hours)."""
    warm, cold, archive = _hours(cfg)
    age_h = (now - last_activity_at).total_seconds() / 3600
    if age_h >= archive:
        return ARCHIVE
    if age_h >= cold:
        return COLD
    if age_h >= warm:
        return WARM
    return FRESH


def shown_palier(state: str, computed: str) -> str:
    """The tier shown: an archived thread stays archived, even if the thresholds
    have been lengthened since (the effect is stored, it is not undone)."""
    return ARCHIVE if state == "archive" else computed


def effects(state: str, p: str) -> list[str]:
    """The effects to record for a thread in state `state` at tier `p`. Empty if
    nothing is due: that is what makes refreshing idempotent."""
    out = []
    if state == "ouvert" and p in (COLD, ARCHIVE):
        out.append(CLOSE_COLD)
    if state != "archive" and p == ARCHIVE:
        out.append(ARCHIVE_IT)
    return out


def cutoffs(now: datetime, cfg) -> dict[str, datetime]:
    """For each tier (except fresh), the instant beyond which (`<=`) a
    `last_activity_at` falls into it. Used to filter in SQL without storing the
    tier."""
    warm, cold, archive = _hours(cfg)
    return {WARM: now - timedelta(hours=warm), COLD: now - timedelta(hours=cold),
            ARCHIVE: now - timedelta(hours=archive)}


def reminder(p: str) -> Optional[dict]:
    """The reminder returned when writing into a thread of this tier (§3.4:
    `{rule, line}`)."""
    return dict(WARM_REMINDER) if p == WARM else None


def cold_data(thread_id: int, age_h: float) -> dict:
    """The values of the `fermeture_froid` (closed for inactivity) event."""
    return {"fil": thread_id, "jours": f"{age_h / 24:.1f}"}


def validate(cfg) -> Optional[str]:
    """None if the thresholds are consistent, otherwise the reason."""
    try:
        warm, cold, archive = _hours(cfg)
    except (TypeError, ValueError):
        return "thresholds must be numbers of hours"
    if not (0 < warm < cold < archive):
        return "requires 0 < tiede_after_h < froid_after_h < archive_after_h"
    return None
