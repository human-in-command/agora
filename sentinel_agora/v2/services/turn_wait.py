"""A message held on the machine by a long turn, said in the thread.

A Claude Code session served by the connector, dead but wakeable, receives its
messages through a `claude --resume -p` turn; a message that arrives DURING
that turn waits on the machine (`claude-attente/`) for the end of the turn. It
stays "delivered, not read" (the acknowledgement only goes when it actually
enters); after two minutes, the connector says so in the thread, once per turn:

- `POST /v2/poste/sessions/{id}/attente`: the ⏳ line (event `attente_tour`,
  silent: it wakes nobody), in the thread of the held messages;
- `POST /v2/poste/sessions/{id}/attente/{ligne}/remise`: on delivery, a ✅
  reaction of the session on that line.

Token of ITS machine; an open session of the machine, participant of the
messages' thread.
"""

from __future__ import annotations

from typing import Optional

from .. import clock
from ..db import turn_wait as adb
from ..db import capabilities as cdb
from ..db import messages as mdb
from ..db import reactions as rdb
from ..domain import events as ev
from ..domain import metrics as dm
from ..errors import AgoraError
from .launch._common import nom_session

EVENT = "attente_tour"
RESET = "✅"
MESSAGES_MAX = 20


async def _session(db, machine_id: int, user_id: Optional[int], sid: int):
    session = (await cdb.sessions(db, [sid])).get(sid)
    refusal = dm.sort_upload({"session_id": sid}, vars(session) if session else None,
                           machine_id, (), proprietaire=user_id)
    if refusal is not None:
        statut = {"inconnue": 404, "autre_machine": 403}.get(refusal["code"], 409)
        raise AgoraError(statut, refusal["code"], why=refusal["raison"],
                         what_to_do="A wait line can only be set for an open session "
                                    "on your own machine.")
    return session


def _outside_thread(sid: int) -> AgoraError:
    return AgoraError(404, "inconnu",
                      why=f"Unknown message, or outside the threads of session {sid}.",
                      what_to_do="Only reference messages delivered to this session, from the "
                                 "same thread.", resource="message")


async def announce_message(db, *, machine_id: int, user_id: Optional[int], session_id: int,
                   message_ids: list[int], depuis: str) -> dict:
    """The ⏳ line: `message_ids` (a single thread, where the session participates)
    wait for the end of the turn that started at `depuis` (ISO 8601). Returns
    `ligne`, the id of the written line (None: thread closed or archived,
    nothing is written).
    """
    session = await _session(db, machine_id, user_id, session_id)
    try:
        start_at = clock.parse(depuis)
    except ValueError:
        raise AgoraError(422, "depuis_invalide", why=f"Unreadable `depuis`: {depuis!r}.",
                         what_to_do="Provide an ISO 8601 timestamp (2026-11-17T21:30:00Z).")
    ids = sorted(set(message_ids))
    if not ids or len(ids) > MESSAGES_MAX:
        raise AgoraError(422, "messages_invalides",
                         why=f"From 1 to {MESSAGES_MAX} messages per line.",
                         what_to_do="Reference the held messages from the same thread.")
    threads = await adb.message_threads(db, ids, session.agent_id, session_id)
    if len(threads) != len(ids) or len(set(threads.values())) != 1:
        raise _outside_thread(session_id)
    data = {"session": nom_session(session), "depuis": clock.hm(clock.format_dt(start_at)),
            "messages": ids}
    thread_row = next(iter(threads.values()))
    async with db.transaction() as con:
        mid = await mdb.insert_system(con, thread_row, ev.texte(EVENT, data), clock.now(),
                                      caused_by_agent=session.agent_id,
                                      caused_by_session=session_id,
                                      event=EVENT, event_data=data)
    return {"ligne": mid}


async def put_back(db, *, machine_id: int, user_id: Optional[int], session_id: int,
                   row_id: int) -> dict:
    """The messages of the ⏳ line have entered: the session reacts ✅ to it.
    `pose`: false if it was already there.
    """
    session = await _session(db, machine_id, user_id, session_id)
    row = await adb.session_line(db, row_id, EVENT, session_id)
    if row is None:
        raise AgoraError(404, "inconnu",
                         why=f"No wait line {row_id} for session {session_id}.",
                         what_to_do="Reference the `ligne` returned by POST .../attente.",
                         resource="message")
    pose = await rdb.set_session(db, row["id"], row["thread_id"], session_id,
                                   session.agent_id, RESET, clock.now())
    return {"ligne": row["id"], "pose": pose}
