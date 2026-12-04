""""Delivered" / "read" of a human's messages (read-only). See
`db/delivery/__init__.py` for the overview of the package.

The user's read receipt on THEIR messages: two levels, derived without storing
anything more (decision: "if it received the message in its context, that is a
read receipt").
- "read": the message entered the context of a recipient's session: inbox
  acknowledgement set by its delivering process (it dropped it into the
  session) or served polling read. That is `thread_receipts`: `received_upto >=
  m.id` for a recipient's session.
- "delivered": "read", or the message waits in the inbox of an OPEN session of
  a recipient (its inbox cursor has not passed it yet): the machinery has taken
  it in charge. A closed session no longer counts: its inbox delivers nothing;
  its set receipts stay (the message did enter its context while it was alive).
Recipients: the NON-human participants of the thread, excluding the author: a
human reads through the interface, no session will ever acknowledge for them. A
session opened AFTER the message does not receive it through the inbox (its
cursor starts from the last id, history is re-read on demand): it makes the
message neither delivered nor read. That is the truth of the mechanics.
"""

from .. import identities


async def _human_receipt_rows(db, thread_id: int, author_agent: int) -> list[dict]:
    """Per recipient session covered by receipts in this thread: up to where it
    has received (`received_upto`) and the `reads_from` floor of its
    participation (a participant who entered "without history" after the
    message never saw it: its receipt does not cover it).
    """
    return await db.fetchall(
        "SELECT r.session_id, r.received_upto AS upto, min(p.reads_from) AS reads_from "
        "FROM thread_receipts r "
        "JOIN sessions s ON s.id = r.session_id "
        "JOIN agents a ON a.id = s.agent_id AND a.agent_type <> ? "
        "JOIN thread_participants p ON p.thread_id = r.thread_id AND p.agent_id = s.agent_id "
        "  AND (p.session_id IS NULL OR p.session_id = r.session_id) "
        "WHERE r.thread_id = ? AND s.agent_id <> ? GROUP BY r.session_id",
        (identities.HUMAN_TYPE, thread_id, author_agent))


async def _human_open_boxes(db, thread_id: int, author_agent: int) -> list[dict]:
    """Per OPEN recipient session: its inbox cursor and the `reads_from` floor of
    its participation: the visible messages beyond the cursor wait there.
    """
    return await db.fetchall(
        "SELECT s.id AS session_id, s.inbox_msg_cursor AS box_upto, "
        "min(p.reads_from) AS reads_from "
        "FROM sessions s "
        "JOIN agents a ON a.id = s.agent_id AND a.agent_type <> ? "
        "JOIN thread_participants p ON p.thread_id = ? AND p.agent_id = s.agent_id "
        "  AND (p.session_id IS NULL OR p.session_id = s.id) "
        "WHERE s.ended_at IS NULL AND s.agent_id <> ? GROUP BY s.id",
        (identities.HUMAN_TYPE, thread_id, author_agent))


def human_delivery(message_ids: list[int], receipts: list[dict],
                   boxes: list[dict]) -> dict[int, dict]:
    """"delivered" and "read" of each requested message (pure, without a
    database): `{id: {"remis": bool, "lu": bool}}`. A message neither delivered
    nor read is returned too: the interface shows "pending": saying nothing
    would be ambiguous.
    """
    out = {}
    for mid in message_ids:
        read = any(r["upto"] >= mid and mid >= r["reads_from"] for r in receipts)
        delivered = read or any(mid >= b["reads_from"] and mid > b["box_upto"]
                                for b in boxes)
        out[mid] = {"remis": delivered, "lu": read}
    return out


async def human_message_delivery(db, thread_id: int, author_agent: int,
                                 message_ids: list[int]) -> dict[int, dict]:
    """The complete derivation for the messages of a human in a thread (a pair of
    queries, whatever the number of messages).
    """
    if not message_ids:
        return {}
    return human_delivery(
        message_ids,
        await _human_receipt_rows(db, thread_id, author_agent),
        await _human_open_boxes(db, thread_id, author_agent))
