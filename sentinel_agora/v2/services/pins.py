"""Service for per-user thread pins and marks (extracted from
`routes/ui/gestes.py`).
"""

from __future__ import annotations

from typing import Any, Optional

from .. import clock
from ..db import pins as edb
from ..db.threads import thread_scope as pdb
from ..domain.pins import decide_pin, validate_marker


async def check_pinnable(db, *, operator: bool, user_id: Optional[int],
                              thread_id: int) -> None:
    """An agent is refused without learning anything about the thread; a thread
    outside the user's scope returns 404 like a nonexistent thread.
    """
    sees = (operator and user_id is not None
            and thread_id in await pdb.visible_threads(db, user_id))
    decide_pin(operator=operator, user_id=user_id, sees=sees, thread_id=thread_id)


async def pin_item(db, *, operator: bool, user_id: Optional[int], thread_id: int) -> dict:
    await check_pinnable(db, operator=operator, user_id=user_id, thread_id=thread_id)
    new_one = await edb.pin_item(db, user_id, thread_id, clock.now())
    return {"thread_id": thread_id, "epingle": True, "deja": not new_one}


async def unpin_item(db, *, operator: bool, user_id: Optional[int], thread_id: int) -> dict:
    await check_pinnable(db, operator=operator, user_id=user_id, thread_id=thread_id)
    await edb.unpin_item(db, user_id, thread_id)
    return {"thread_id": thread_id, "epingle": False, "marque": None}


async def mark_it(db, *, operator: bool, user_id: Optional[int], thread_id: int,
                  kind_raw: Any, note_raw: Any) -> dict:
    await check_pinnable(db, operator=operator, user_id=user_id, thread_id=thread_id)
    kind, note = validate_marker(kind_raw, note_raw)
    await edb.mark_it(db, user_id, thread_id, kind, note, clock.now())
    marked_flag = (await edb.de(db, user_id)).get(thread_id)
    return {"thread_id": thread_id, "epingle": kind == "epingle", "marque": marked_flag}
