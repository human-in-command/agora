"""Resolve or reopen a remark ("Resolved").

A remark, block or global, is marked resolved (`resolue_le`, `resolue_par`) then
reopened; nothing is erased. Who does it: the human (any remark), the agent that
authored the remark, the agent that owns the targeted block (the document, for a
global remark). Already in the target state: nothing changes, the response says
so (`deja`). The rules, without database.
"""

from __future__ import annotations

from typing import Optional

from .refus import RefusDomaine

RESOLVE = "resoudre"
REOPEN = "rouvrir"
OPERATIONS = (RESOLVE, REOPEN)


def can(est_humain: bool, agent_id: Optional[int], auteur: Optional[int],
         proprietaire: Optional[int]) -> bool:
    """The human always; an agent if it is the author of the remark or the
    owner of the block (of the document, for a global remark)."""
    if est_humain:
        return True
    return agent_id is not None and agent_id in (auteur, proprietaire)


def already(operation: str, resolved_at: Optional[str]) -> bool:
    """The remark is already in the state the action aims at."""
    if operation == RESOLVE:
        return resolved_at is not None
    if operation == REOPEN:
        return resolved_at is None
    raise ValueError(operation)


def not_author_refusal(thread_id: int, remark_id: int, operation: str) -> RefusDomaine:
    what_value = "resolve it" if operation == RESOLVE else "reopen it"
    return RefusDomaine(
        403, "pas_auteur",
        why=f"Remark {remark_id} is not yours, and the block it targets is not "
            f"yours: only its author, the block's owner, or the human can {what_value}.",
        what_to_do=f"Reply with another remark (agora block remark {thread_id} <block>), "
                   "or say so in the thread.",
        thread_id=thread_id, resource="remarque", id=remark_id)


def unknown_refusal(thread_id: int, remark_id: int) -> RefusDomaine:
    return RefusDomaine(
        404, "inconnu", why=f"No remark {remark_id} in thread {thread_id}.",
        what_to_do=f"Read a block's remarks: agora block read {thread_id} <block>.",
        thread_id=thread_id, resource="remarque", id=remark_id)
