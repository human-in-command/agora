"""A machine's system. Split out of `services/capabilities.py`."""

from __future__ import annotations

from typing import Optional

from ... import clock
from ...db import system as sysdb
from ...domain import system as dsys


async def declare_system(db, machine_id: int, data, source: str,
                           session_id: Optional[int] = None) -> list[str]:
    """Sets the declared system (hook or connector) on the machine, and the shell
    on the session if there is one. Informative: nothing is refused; returns
    what was set aside (one line each).
    """
    sys_, shell, problems = dsys.lire(data)
    if sys_ is not None:
        await sysdb.post_system(db, machine_id, dsys.poser(sys_, source, clock.now()))
    if session_id is not None and data is not None:
        await sysdb.set_shell(db, session_id, shell)
    return problems
