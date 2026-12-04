"""Small helpers shared between the submodules of `routes/ui/` (the former single `routes/ui.py`
was split into a package by responsibility: static, access, reads, gestures).
"""

from __future__ import annotations

from typing import Optional

from ...errors import AgoraError
from ...services import thread_access


def not_found_thread(thread_id: int) -> AgoraError:
    return AgoraError(404, "inconnu", why=f"No thread {thread_id}.",
                      what_to_do="List the human's threads: GET /v2/ui/pour-toi.",
                      resource="thread", id=thread_id)


async def load_thread(db, thread_id: int, agent_id: Optional[int] = None,
                      session_id: Optional[int] = None, *, user_id: Optional[int]):
    """The interface gestures on an existing thread used to load the row with plain `tdb.get`, so
    freshness (cold closing, archiving) was never applied on the interface side.
    `acces_fil.charger` now does this job for the three doors (session, operator, interface);
    `introuvable=not_found_thread` keeps the 404 text of this door. Returns
    `(thread, participation)`: the given identity (None by default, as for the operator).
    `user_id`: the signed-in user; a thread they do not see answers the same 404 as a thread
    that does not exist.
    """
    return await thread_access.load(db, thread_id, agent_id, session_id, user_id=user_id,
                                   not_found=not_found_thread)
