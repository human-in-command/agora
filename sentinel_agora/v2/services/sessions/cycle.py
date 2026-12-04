"""Detachment: the end of a session's cycle, its termination (the answer to the
relaunch question, the other end, disappeared with it). See
`services/sessions/__init__.py` for the overview of the package.
"""

from typing import Optional

from ... import clock
from ...db import identities
from .. import thread_actions as threads_svc
from ._common import wakeup_of, session_view


# -- detachment
# ---------------------------------------------------------------------------

async def detach_session(db, config, session_id: int, reason: Optional[str]) -> dict:
    """Ends ITS session, optional reason: returned, and said in the threads it
    leaves, not stored on the session.
    """
    await identities.detach(db, session_id, clock.now())
    # Detachment = end of session, it leaves the threads where it participated
    # at session level.
    await threads_svc.end_of_sessions(db, [session_id], raison=reason)
    view = session_view(await identities.get_session(db, session_id),
                        await wakeup_of(db, session_id, config.pulse.window_s))
    # No column for the reason (§1.2): it is returned, not stored.
    view["reason"] = reason
    return view
