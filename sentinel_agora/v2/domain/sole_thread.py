"""Threads where a session is left alone, without database.

The problem: open threads where an agent is alone. They all come from the same
move: a parent spawns a session in a thread, the session finishes and leaves,
the parent does not close it; then every successor of the parent wrote "handoff
ready" there, and the thread never cooled down.

The owner's decision: a light reminder, no obligation (sometimes it is normal
to leave a thread open if it is still needed), and a successor no longer writes
in a thread where it is alone.

- `restante_seule`: after a session ends, the session left alone in the thread
  (Agora sends it `ligne_seule`, a breadcrumb line);
- `seule`: is the session the only participant of the thread (the handoff note
  and the "relayée par" line skip these threads).
"""

from __future__ import annotations

from typing import Optional, Sequence

from .breadcrumbs import ariane_line
from .participant import Participant

TYPE_HUMAIN = "humain"  # duplicate of `db.identities.TYPE_HUMAIN` (domain/invitations.py does the same)


def alone(participants: Sequence[Participant], agent_id: int, session_id: int) -> bool:
    """All the rows of the thread are this session's (no human, no other agent,
    no other session). A thread without participants is not "its alone".
    Pure."""
    return bool(participants) and all(
        p.agent_id == agent_id and p.session_id == session_id for p in participants)


def remaining_alone(participants: Sequence[Participant]) -> Optional[Participant]:
    """The participant left alone after a departure: a single row, an open agent
    session. Otherwise None (several participants, a human, an agent row
    without session, a closed session). Pure."""
    if len(participants) != 1:
        return None
    p = participants[0]
    if p.agent_type == TYPE_HUMAIN or p.session_id is None or p.session_ended_at:
        return None
    return p


def sole_line(thread_id: int, sujet: str) -> str:
    """The reminder to the session left alone: one breadcrumb line, at most 200
    characters. A reminder, not an order: keeping the thread is allowed."""
    return ariane_line("Only you left in thread", thread_id, sujet,
                       f": close it if it has no further purpose (agora close {thread_id}), "
                       "otherwise keep it")
