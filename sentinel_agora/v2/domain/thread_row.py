"""The thread as a typed object: the archived, creator and mandate-holder
predicates as properties or methods, so that each is computed in one place
instead of being re-read by hand (`t["state"] == "archive"`,
`t["closed_by"] == t["created_by"]`) in several places.

`palier` (freshness tier) is NOT a pure property: it depends on the clock and
on configuration thresholds (`domain/freshness.py`, §1.3), neither stored nor
frozen once the `Fil` is built. Making it a property would have hidden that
dependency or forced `Fil` to carry `now`/`cfg` as fields, invalid the next
instant. It is a method, like `freshness.palier` itself; `conduite.palier_of`
delegates to it (see `services/conduite.py`).

Built from the `threads` row as `db/threads.py` reads it (same keys): no new
query or column.

`db.threads.get`/`by_ids`/`list_for` return `Fil` objects directly (no longer
dicts); all their consumers read attributes, not keys."""

from __future__ import annotations

from dataclasses import dataclass
from datetime import datetime
from typing import Any, Mapping, Optional

from . import freshness
from .. import clock


@dataclass(frozen=True)
class Thread:
    """All the columns of the `threads` table (`db/threads.py`, CREATE TABLE):
    the main read (`db.threads.get`/`by_ids`/`list_for`) returns this object,
    with no dict left for a thread outside `db` and the building of JSON
    views."""

    id: int
    type: str
    state: str
    subject: Optional[str] = None
    created_by: Optional[int] = None
    created_session: Optional[int] = None
    created_at: Optional[str] = None
    closed_at: Optional[str] = None
    closed_by: Optional[int] = None
    closed_reason: Optional[str] = None
    conclusion: Optional[str] = None
    reopened_at: Optional[str] = None
    archived_at: Optional[str] = None
    last_message_id: Optional[int] = None
    # Optional: the tests of the pure rules (domain/invitations.py and related)
    # build a minimal thread, without activity; only `palier()` needs it, and then
    # raises clearly (clock.parse(None)).
    last_activity_at: Optional[str] = None
    mandate_mode: Optional[str] = None
    mandate_holder: Optional[int] = None
    mandate_since: Optional[str] = None
    refers_to: Optional[int] = None
    human_quote: Optional[str] = None
    goal: Optional[str] = None
    mandate_session: Optional[int] = None
    # The scope (see the glossary): `personal` (owner_user_id) or `team` (team_id).
    # Absent from a partial row: personal.
    scope: str = "personal"
    owner_user_id: Optional[int] = None
    team_id: Optional[int] = None
    # `participants`: a team thread hidden from the rest of the team.
    team_visibility: str = "team"
    # `libre` (any agent of the account joins it on its own) or `invitation`;
    # `domain/access.effectif` takes the scope into account.
    acces: str = "invitation"
    # The creator never joined ("without me"): the `createur` kind of action (close,
    # rename, set access) falls to them without participating; a creator who left or
    # was removed no longer has it.
    creator_absent: bool = False
    # Aggregates of `db.threads.list_for`: relative to the identity listing, not
    # columns of `threads`. Carried here anyway: it is the same row, read once for
    # that identity.
    participants_count: Optional[int] = None
    is_participant: Optional[bool] = None
    open_requests: Optional[int] = None

    @property
    def is_archived(self) -> bool:
        return self.state == "archive"

    @property
    def is_ouvert(self) -> bool:
        return self.state == "ouvert"

    @property
    def is_ferme(self) -> bool:
        return self.state == "ferme"

    def is_created_by(self, agent_id: Optional[int]) -> bool:
        """True if `agent_id` is the creator agent of the thread (for
        `closed_by_creator` and related)."""
        return agent_id is not None and self.created_by == agent_id

    def mandate_holder_identity(self) -> tuple[Optional[int], Optional[int]]:
        """`(agent, session)` of the mandate holder
        (`db.threads.mandate_identity`)."""
        return (self.mandate_holder, self.mandate_session)

    def palier(self, now: datetime, cfg) -> str:
        """The tier shown (§1.3): never stored; an archived thread stays so even
        if the thresholds have changed since (`freshness.shown_palier`)."""
        return freshness.shown_palier(
            self.state, freshness.palier(now, clock.parse(self.last_activity_at), cfg))

    @classmethod
    def depuis_row(cls, row: Mapping[str, Any]) -> "Thread":
        return cls(id=row["id"], type=row["type"], state=row["state"],
                   subject=row.get("subject"),
                   created_by=row.get("created_by"),
                   created_session=row.get("created_session"),
                   created_at=row.get("created_at"),
                   closed_at=row.get("closed_at"), closed_by=row.get("closed_by"),
                   closed_reason=row.get("closed_reason"), conclusion=row.get("conclusion"),
                   reopened_at=row.get("reopened_at"), archived_at=row.get("archived_at"),
                   last_message_id=row.get("last_message_id"),
                   last_activity_at=row.get("last_activity_at"),
                   mandate_mode=row.get("mandate_mode"),
                   mandate_holder=row.get("mandate_holder"),
                   mandate_since=row.get("mandate_since"),
                   refers_to=row.get("refers_to"), human_quote=row.get("human_quote"),
                   goal=row.get("goal"),
                   mandate_session=row.get("mandate_session"),
                   scope=row.get("scope") or "personal",
                   owner_user_id=row.get("owner_user_id"), team_id=row.get("team_id"),
                   team_visibility=row.get("team_visibility") or "team",
                   acces=row.get("acces") or "invitation",
                   creator_absent=bool(row.get("creator_absent")),
                   participants_count=row.get("participants_count"),
                   is_participant=(bool(row["is_participant"])
                                   if row.get("is_participant") is not None else None),
                   open_requests=row.get("open_requests"))
