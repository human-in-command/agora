"""The display of a send: resolve it at send time, read and set the sender's
default. Pure rules: `domain/affichage.py`; columns: `db/affichage.py`.
"""

from __future__ import annotations

from typing import Any, Optional

from ..db import display as dba
from ..domain import display as da


async def for_human(db, user_id: Optional[int], choix: Any) -> str:
    """The display of a send by the human from the interface: `choix` (validated
    here, 422 otherwise), otherwise the user's preference.
    """
    choix = da.validate(choix)
    if choix is not None:
        return choix
    return da.resolve_one(None, await dba.default_human(db, user_id))


async def pour_agent(db, agent_id: Optional[int], choix: Any) -> str:
    """The display of a send by a session: `choix` (validated here, 422
    otherwise), otherwise its agent's default.
    """
    choix = da.validate(choix)
    if choix is not None:
        return choix
    return da.resolve_one(None, await dba.default_agent(db, agent_id))


async def default_human(db, user_id: Optional[int]) -> dict:
    return {"affichage": da.resolve_one(None, await dba.default_human(db, user_id))}


async def set_human(db, user_id: int, valeur: Any) -> dict:
    v = da.validate_default(valeur)
    await dba.set_human(db, user_id, v)
    return {"affichage": v}


async def default_agent(db, agent_id: Optional[int]) -> dict:
    return {"affichage": da.resolve_one(None, await dba.default_agent(db, agent_id))}


async def set_agent(db, agent_id: int, valeur: Any) -> dict:
    v = da.validate_default(valeur)
    await dba.set_agent(db, agent_id, v)
    return {"affichage": v}
