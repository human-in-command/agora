"""A thread participant as a typed object.

`db/threads/participants.py` used to return a participant as a `dict`, raw
(`participant`, `participant_rows`: only the columns of `thread_participants`,
without a join) or complete (`participants`, `participants_of`: with identity
and session joined).

`Participant` carries the union of both shapes: the columns of the complete form
are optional, a raw row (`me`, the caller's participation) only fills some.
`cible` gives access to `domain.identity.Cible` (handle, nom_session,
reference) without rebuilding the identity by hand either."""

from __future__ import annotations

from dataclasses import dataclass
from typing import Any, Mapping, Optional

from .identity import Target, Identity


@dataclass(frozen=True)
class Participant:
    """A row of `thread_participants`, with identity joined where applicable.
    `thread_id`: absent (None) from a read already filtered by thread
    (`participants`); set for a read of several threads (`participants_of`,
    before grouping by thread)."""

    agent_id: int
    role: str
    thread_id: Optional[int] = None
    session_id: Optional[int] = None
    joined_at: Optional[str] = None
    added_by: Optional[int] = None
    reads_from: Optional[int] = None
    # Agent identity (joined): absent from a raw read (`participant`,
    # `participant_rows`: `SELECT * FROM thread_participants`, without join).
    name: Optional[str] = None
    machine: Optional[str] = None
    agent_type: Optional[str] = None
    repo: Optional[str] = None
    # Joined session.
    session_code: Optional[str] = None
    session_role: Optional[str] = None
    # Declared presence and pulse: `participants` only.
    presence: Optional[str] = None
    presence_note: Optional[str] = None
    presence_at: Optional[str] = None
    session_ended_at: Optional[str] = None
    session_push_paused_at: Optional[str] = None
    # Who brought them in (`participants` only).
    added_by_name: Optional[str] = None
    added_by_machine: Optional[str] = None
    added_by_type: Optional[str] = None  # a human is addressed `name@agora`

    @property
    def identite(self) -> Identity:
        return Identity(self.name, self.machine, self.agent_type, self.repo)

    @property
    def cible(self) -> Target:
        return Target(self.identite, self.session_id, self.session_code, self.session_role,
                    agent_id=self.agent_id)

    @property
    def handle(self) -> str:
        return self.cible.handle

    @property
    def nom_session(self) -> Optional[str]:
        return self.cible.nom_session

    @property
    def reference(self) -> str:
        """The handle, followed by `#code` when this row names a session: THE
        single computation."""
        return self.cible.reference

    @classmethod
    def depuis_row(cls, row: Mapping[str, Any]) -> "Participant":
        """`row`: any of the reads of `db/threads/participants.py`
        (`participant`, `participant_rows`: raw columns only; `participants`,
        `participants_of`: identity and session joined)."""
        return cls(
            agent_id=row["agent_id"], role=row["role"], thread_id=row.get("thread_id"),
            session_id=row.get("session_id"), joined_at=row.get("joined_at"),
            added_by=row.get("added_by"), reads_from=row.get("reads_from"),
            name=row.get("name"), machine=row.get("machine"), agent_type=row.get("agent_type"),
            repo=row.get("repo"), session_code=row.get("session_code"),
            session_role=row.get("session_role"), presence=row.get("presence"),
            presence_note=row.get("presence_note"), presence_at=row.get("presence_at"),
            session_ended_at=row.get("session_ended_at"),
            session_push_paused_at=row.get("session_push_paused_at"),
            added_by_name=row.get("added_by_name"), added_by_machine=row.get("added_by_machine"),
            added_by_type=row.get("added_by_type"))


def reads_since(me: Optional[Participant]) -> Optional[str]:
    """From when this participant reads the deposits of the thread (documents,
    attachments, review decks). Joined without history (`reads_from` set),
    only what is deposited since their arrival (`joined_at`), like messages;
    with history, or without participation (operator, successor): everything
    (None). Pure."""
    if me is None or not me.reads_from:
        return None
    return me.joined_at
