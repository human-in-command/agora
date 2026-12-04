"""The rule of silent sessions (typed, taken out of `routes/ui.py`). The group
mode "Where do things stand?" of "For You": the user nudges with one click the
sessions that have said nothing for a long time in their threads. NO automatic
wake-up: the rule only chooses.

A session is **silent** in a thread when the most recent of these instants is
more than `seuil_min` minutes old:
- its last message (or request) in the thread;
- the user's last message in the thread (they just spoke there: the session has
  their question, this is not the time to nudge it);
- its joining the thread (session-level row) and its start (a new session is not
  silent).
It is **excluded** if it cannot be woken up (paused push: the message would pile
up without waking it) or if it is waiting for the user's answer to an open
question in this thread (nudging it would be backwards). Threads go from the
most silent to the least silent.

Pure function: the rows of `db/silent_sessions.lignes` and the instant given,
neither database nor clock.
"""

from __future__ import annotations

from dataclasses import dataclass
from datetime import datetime
from typing import Optional

from ..clock import parse
from .identity import Identity

THRESHOLD_MIN = 30  # decision: "silent for more than 30 min"


@dataclass(frozen=True)
class SilentSession:
    session_id: int
    handle: str
    code: str
    role: Optional[str]
    adresse: str        # the address that `pour` of POST /v2/ui/message expects
    muette_min: int
    dernier_message_at: Optional[str]
    presence: Optional[str]
    en_tour: bool


@dataclass(frozen=True)
class SilentThread:
    thread_id: int
    subject: str
    sessions: tuple[SilentSession, ...]   # from most silent to least silent


def silent_session_list(rows: list[dict], now: datetime,
                     threshold_min: int = THRESHOLD_MIN) -> list[SilentThread]:
    """The threads that have at least one silent session, each with its silent
    sessions."""
    subjects: dict[int, str] = {}
    by_thread: dict[int, list[SilentSession]] = {}
    for r in rows:
        if r["push_paused_at"] or r["attend_humain"]:
            continue
        landmarks = [x for x in (r["dernier_message_at"], r["dernier_humain_at"],
                               r["joined_at"], r["started_at"]) if x]
        ref = max(parse(x) for x in landmarks)
        muette_min = int((now - ref).total_seconds() // 60)
        if muette_min < threshold_min:
            continue
        subjects.setdefault(r["thread_id"], r["subject"])
        handle = Identity(r["name"], r["machine"]).handle
        by_thread.setdefault(r["thread_id"], []).append(SilentSession(
            session_id=r["session_id"], handle=handle, code=r["code"], role=r["role"],
            adresse=f"{handle}#{r['code']}", muette_min=muette_min,
            dernier_message_at=r["dernier_message_at"], presence=r["presence"],
            en_tour=r["pulse_state"] == "vivant_occupe"))
    out = [SilentThread(tid, subjects[tid], tuple(sorted(ss, key=lambda s: -s.muette_min)))
           for tid, ss in by_thread.items()]
    out.sort(key=lambda f: (-f.sessions[0].muette_min, f.thread_id))
    return out
