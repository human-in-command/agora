"""The welcome served to each session: the machine's connector pushes what it
served to the tool (`PUT /v2/poste/sessions/{id}/accueil`), the session reads
it back (`GET /v2/sessions/{id}/accueil`, `agora fiche --servie`). The table:
`db/accueils_servis.py`.
"""

from __future__ import annotations

from typing import Optional

from .. import clock
from ..db import served_welcomes as asdb
from ..db import capabilities as cdb
from ..domain import ownership
from ..errors import AgoraError


async def poser(db, machine_id: int, proprietaire: Optional[int], session_id: int,
                welcome_data: dict) -> dict:
    """Stores the served welcome of `session_id`, a session of the machine
    `machine_id`, replacing the previous one. 404 `inconnu`: the session does
    not exist, or does not belong to the machine's user (nothing can be
    enumerated); 403 `autre_machine`: a session of another of their machines.
    """
    session = (await cdb.sessions(db, [session_id])).get(session_id)
    if session is None or (session.machine_id != machine_id
                           and not ownership.owns(proprietaire, session.proprietaire)):
        raise AgoraError(404, "inconnu", why=f"Unknown session {session_id}.",
                         what_to_do="Push the welcome for a session of this host "
                                    "(GET /v2/poste/sessions).", session_id=session_id)
    if session.machine_id != machine_id:
        raise AgoraError(403, "autre_machine",
                         why=f"Session {session_id} does not belong to this machine: "
                             "a host can only push welcomes for sessions it serves.",
                         what_to_do="Push the welcome from the connector of the session's "
                                    "machine.", session_id=session_id)
    now = clock.now()
    await asdb.replace_existing(db, session_id, welcome_data, now)
    return {"session_id": session_id, "servi_le": now}


async def of_session(db, session_id: int) -> dict:
    """The served welcome of the session; 404 `accueil_non_servi` if the connector
    has not pushed any.
    """
    to = await asdb.of_session(db, session_id)
    if to is None:
        raise AgoraError(
            404, "accueil_non_servi",
            why=f"No served welcome is known for session {session_id}: it started "
                "before the connector pushed it, or its tool has no startup hook "
                "handled by the connector.",
            what_to_do="Read the welcome sheet as Agora renders it now: agora welcome; "
                       "on the next conversation start, the served welcome will be kept.",
            session_id=session_id)
    return to
