"""Who may delete a deposit of the thread: the admission common to documents and
attachments. The pure rules: `domain/deposit_rules.py`.

An archived thread is no longer touched; a CLOSED thread is cleaned up (that is
the point: threads are kept for a long time). The human must participate in the
thread; an agent too, and only deletes what it deposited.
"""

from __future__ import annotations

from typing import Optional

from .. import policy
from ..actor import Actor
from ..db import threads as tdb
from ..domain import deposit_rules as rules
from ..domain.thread_row import Thread
from ..domain.participant import Participant
from ..errors import AgoraError, champ_invalide, field
from . import thread_actions


async def deleting_human(db, t: Thread, among: Optional[list[int]]) -> Actor:
    """The human of the signed-in user, participant of the thread (403
    `humain_non_participant` otherwise); archived thread refused.
    """
    from ..db import identities
    human = await tdb.human_participant(db, t.id, among)
    if not policy.can("supprimer_depot", {"participant"} if human else set()):
        raise AgoraError(
            403, "humain_non_participant",
            why=f"The signed-in user does not participate in thread {t.id}: you can only "
                "delete in your own threads.",
            what_to_do="Ask a participant to invite you in, or delete from a thread you "
                       "participate in.",
            thread_id=t.id)
    thread_actions.refuse_if_archived(t)
    return Actor("humain", human["agent_id"], None,
                  identities.handle(human["name"], human["machine"], identities.HUMAN_TYPE),
                  human.get("display_name"))


async def deleting_agent(db, t: Thread, me: Optional[Participant], acting: Actor) -> None:
    """A participating session (403 `non_participant` otherwise); archived thread
    refused.
    """
    if not policy.can("supprimer_depot", await thread_actions.kinds_of(db, t, me, acting)):
        raise thread_actions.not_participant(t)
    thread_actions.refuse_if_archived(t)


def erase_reason(raw: Optional[str]) -> str:
    """The real deletion (a published secret) says why: 422 `motif_requis`
    otherwise; 500 characters at most.
    """
    reason = (raw or "").strip()
    if not reason:
        raise AgoraError(
            422, "motif_requis",
            why="Permanent deletion is only for a published secret: it must state why.",
            what_to_do="Provide `raison` (at most 500 characters). To tidy up a deposit, "
                       "archiving is enough: it stays findable and restorable. A published "
                       "secret still needs to be rotated.")
    if len(reason) > 500:
        raise champ_invalide(why=f"raison: {len(reason)} characters, limit 500",
                             what_to_do="Keep it to one or two lines.",
                             fields=field("raison", "over 500 characters"))
    return reason


def check_right(acting: Actor, kind: str, repository_id: int, t: Thread,
                   author_agent_id: Optional[int]) -> None:
    """Does the deposit belong to whoever wants to delete it? 403 `pas_deposant`."""
    gate = "agent" if acting.is_agent else "interface"
    if not rules.can_delete(gate, author_agent_id=author_agent_id,
                                 caller_agent=acting.agent_id):
        raise rules.not_depositor_refusal(kind, repository_id, t.id)
