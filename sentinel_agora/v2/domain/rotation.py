"""Rotation of machine tokens: the rules, without database or network.

A host's connector renews ITS machine's token (`POST /v2/poste/rotation`); the
server issues the new one and withdraws the old. Without migration: the old
token is revoked by `rotation` (`revoked_by`), and its reason carries the number
of its successor: `rotation:<id>`.

**Overlap**: the old token stays valid `recouvrement_s` after rotation, as long
as its successor is the active token. This is the time for the connector to write
the new one to disk; a stop in between does not cut off the machine, and a new
rotation call with the old token returns a new successor (rotation catches up).
Revocation, removal or re-enrollment revoke the successor: the overlap dies with
it.
"""

from datetime import timedelta
from typing import Optional

BY = "rotation"
PREFIX = "rotation:"
# A successor issued but never received (the response was lost): replaced by the
# next rotation. Another `revoked_by`, so never in overlap.
ABANDONED_BY = "rotation-abandonnee"


def raison(successor_id: int) -> str:
    return f"{PREFIX}{successor_id}"


def successor(revoked_by: Optional[str], revoked_reason: Optional[str]) -> Optional[int]:
    """The number of the token that succeeded this one, or None if it was not
    revoked by rotation."""
    if revoked_by != BY or not (revoked_reason or "").startswith(PREFIX):
        return None
    next_part = revoked_reason[len(PREFIX):]
    return int(next_part) if next_part.isdigit() else None


def deadline(issued_at, period_s: int):
    """When the token issued at `issued_at` (datetime) must be renewed."""
    return issued_at + timedelta(seconds=period_s)


def in_overlap(revoked_at, right_now, overlap_s: int) -> bool:
    """True if a token revoked by rotation at `revoked_at` is still valid."""
    return right_now < revoked_at + timedelta(seconds=overlap_s)
