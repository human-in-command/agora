"""The "provisional name" reminder, without database.

A session that has not set its role carries the code drawn at its declaration
("janeh"), which does not tell the human who they are talking to. The welcome
sheet says it once; after that, nothing recalled it. On the first `agora
ecrire` (or `demander`) of a session without a role, the response carries a
reminder, like `rafale` or `trop_long`; then at most once an hour while the
role is not set. Nothing is blocked: the message goes.

The state (each session's last reminder) lives in process memory (`Rappels`): a
restart loses it, and a session without role is reminded on its next message:
intended, the role is still missing.
"""

from __future__ import annotations

from datetime import datetime, timedelta
from typing import Optional

RULE = "nom_provisoire"
INTERVAL = timedelta(hours=1)


def line(code: str) -> str:
    return (f'you are writing under a provisional name ({code}): agora role "<your role>" — '
            "a random name does not tell the human who they are talking to.")


def reminder(role: Optional[str], code: Optional[str], last_one: Optional[datetime],
           now: datetime) -> Optional[dict]:
    """The reminder to return, or None: role set (not blank), no code, or
    already reminded less than an hour ago (`dernier`). Pure."""
    if (role or "").strip() or not code:
        return None
    if last_one is not None and now - last_one < INTERVAL:
        return None
    return {"rule": RULE, "line": line(code)}


class Reminders:
    """Each session's last reminder (id -> instant)."""

    def __init__(self) -> None:
        self.last_ones: dict[int, datetime] = {}

    def pour(self, session_id: Optional[int], role: Optional[str], code: Optional[str],
             now: datetime) -> Optional[dict]:
        """The reminder of this write, and the retained instant if it goes. A
        session that has set its role is forgotten."""
        if session_id is None:
            return None
        if (role or "").strip():
            self.last_ones.pop(session_id, None)
            return None
        r = reminder(role, code, self.last_ones.get(session_id), now)
        if r is not None:
            self.last_ones[session_id] = now
        return r
