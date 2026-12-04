"""The journal of refused writes, service side: assembles the page (count + list)
requested by `routes/admin.py` (before, this module only renamed
`db/refus.py`).
"""

from __future__ import annotations

from typing import Optional

from ..db import refusals as rdb


async def page(db, limit: int, offset: int, code: Optional[str] = None,
              since: Optional[str] = None) -> tuple[list[dict], int]:
    total = await rdb.count(db, code, since)
    items = await rdb.list_all(db, limit, offset, code, since)
    return items, total
