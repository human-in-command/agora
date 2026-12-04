"""Delete a document or an attachment of a thread: the rules, without
database or file.

- **The human** (web interface) deletes any deposit of a thread they take
  part in, whoever the author; the action is irreversible, the interface asks
  for confirmation.
- **An agent** only deletes what it deposited itself (same author agent, all
  its sessions: the rule for erasing a message), in a thread it takes part in.
  Nothing deposited by another agent or by the human.
- A deleted deposit is erased for good (database and file); the thread keeps a
  line saying so.
"""

from __future__ import annotations

from typing import Optional

from .refus import RefusDomaine

KINDS = ("document", "piece")


def can_delete(gate: str, *, author_agent_id: Optional[int],
                   caller_agent: Optional[int] = None) -> bool:
    """`interface`: the participating human, any deposit. `agent`: only its
    own."""
    if gate == "interface":
        return True
    if gate == "agent":
        return caller_agent is not None and caller_agent == author_agent_id
    return False


def not_depositor_refusal(kind: str, repository_id: int, thread_id: int) -> RefusDomaine:
    name_value = "document" if kind == "document" else "attachment"
    return RefusDomaine(
        403, "pas_deposant",
        why=f"The {name_value} {repository_id} in thread {thread_id} is not yours: an agent "
            "can only delete what it deposited itself (neither another agent's deposit "
            "nor the human's).",
        what_to_do="Ask its author to delete it, or ask the human in the thread "
                   "(from the Documents panel in the UI).",
        thread_id=thread_id, resource=kind, id=repository_id)


def attachment_reason() -> str:
    """The reason written on the message that carried the file (displayed as
    is: « Supprimé par X le … : pièce supprimée »)."""
    return "pièce supprimée"
