"""The silent sessions of the user's threads (moved out of `routes/ui.py`).
Read-only: nothing is sent or woken here, the send goes from the client through
POST /v2/ui/message, one message per thread, the user's action. Rule:
`domain/silent_sessions.py`; query: `db/silent_sessions.py`.
"""

from __future__ import annotations

from dataclasses import asdict
from datetime import datetime

from typing import Optional

from ..db import silent_sessions as smdb
from ..db.threads import thread_scope as pdb
from ..domain import ownership
from ..domain import silent_sessions as dsm

THRESHOLD_MIN = dsm.THRESHOLD_MIN


def _view(f: dsm.SilentThread) -> dict:
    return {"thread_id": f.thread_id, "subject": f.subject,
            "sessions": [asdict(s) for s in f.sessions]}


async def read(db, now: datetime, threshold_min: int, *, user_id: Optional[int]) -> dict:
    """`{seuil_min, fils, sessions}`: a thread = `{thread_id, subject, sessions}`,
    a session carries its `adresse` and `muette_min`. Only the threads the user
    `user_id` sees. And their sessions only: a thread they see through rule 12
    may carry another's session, which is not theirs to follow up.
    """
    visibles = set(await pdb.visible_threads(db, user_id))
    lines = [r for r in ownership.their_own(user_id, await smdb.lines(db))
              if r["thread_id"] in visibles]
    thread_rows = dsm.silent_session_list(lines, now, threshold_min)
    return {"seuil_min": threshold_min, "fils": [_view(f) for f in thread_rows],
            "sessions": sum(len(f.sessions) for f in thread_rows)}
