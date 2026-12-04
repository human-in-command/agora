"""Author, kind and silence of the last message, for the thread list and "For
You".

One primary-key read of the last messages (`threads.last_message_id`). The
largest speaking id is only read for the threads whose last line is silent
(`db.messages.max_non_muets`, index `ix_messages_fil`).
"""

from __future__ import annotations

from ..db import messages as mdb
from ..domain.last_message import last_view


async def of_threads(db, threads) -> dict[int, dict]:
    """`{thread id: fields}` for threads that carry `id` and `last_message_id`. A
    thread without messages: author and kind null, muet false, visible null.
    """
    ids = [f.last_message_id for f in threads if f.last_message_id is not None]
    lignes = await mdb.rows_by_ids(db, ids)
    out: dict[int, dict] = {}
    silent_ones: list[int] = []
    for f in threads:
        ligne_row = (lignes.get(f.last_message_id)
               if f.last_message_id is not None else None)
        vue = last_view(ligne_row)
        out[f.id] = vue
        if vue["last_message_muet"]:
            silent_ones.append(f.id)
    if silent_ones:
        audibles = await mdb.max_non_silent(db, silent_ones)
        for tid in silent_ones:
            out[tid] = {**out[tid], "last_visible_message_id": audibles.get(tid)}
    return out
