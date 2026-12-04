"""Answer a remark on its passage.

An agent answers remark `n` of a block (`agora bloc remarque <thread> <block>
--repond <n>`): its remark takes the anchor of the targeted remark (`ancre`,
`ancre_version`), copied by the server; the interface puts it on the same card,
under the remark (same passage). No new field: the same anchor is enough. A
targeted remark without an anchor: the answer goes without one. A remark without
an anchor posted by an agent on a block where the human is waiting for answers: a
neutral reminder, not a refusal. The rules, without database.
"""

from __future__ import annotations

import json
from typing import Optional

from .refus import RefusDomaine, champ_invalide, field

TYPE_HUMAIN = "humain"
PENDING_SHOWN = 5


def quoted_refusal(thread_id: int, block_id: int, remark_id: int) -> RefusDomaine:
    return champ_invalide(
        why="--reply-to reuses the targeted remark's passage: adding --quote "
            "would target a different passage.",
        what_to_do=f"Keep only one of the two: agora block remark {thread_id} {block_id} "
                   f"--reply-to {remark_id}, or --quote \"...\" alone.",
        fields=field("repond", "with anchor"), thread_id=thread_id, remarque=remark_id)


def other_block_refusal(thread_id: int, block_id: int, remark_id: int,
                     own_block: Optional[int]) -> RefusDomaine:
    ou = (f"on block #{own_block}" if own_block is not None
          else "global (on the deck, without a block)")
    do_it = (f"Reply on its block: agora block remark {thread_id} {own_block} "
             f"--reply-to {remark_id}." if own_block is not None
             else "Reply in the thread, or with a global remark.")
    return champ_invalide(
        why=f"Remark #{remark_id} does not belong to block #{block_id}: it is {ou}.",
        what_to_do=do_it, fields=field("repond", "remark from another block"),
        thread_id=thread_id, remarque=remark_id, bloc_de_la_remarque=own_block)


def _anchor(r: dict) -> Optional[dict]:
    a = r.get("ancre")
    if not a:
        return None
    return json.loads(a) if isinstance(a, str) else a


def same_pass(a: dict, b: dict) -> bool:
    """Two remarks on the same passage: same anchor (quote and context)."""
    x, y = _anchor(a), _anchor(b)
    return x is not None and x == y


def en_attente(remarks: list[dict]) -> list[int]:
    """The human's anchored remarks (`par_type`) without an agent answer on the
    same passage posted after them, in order (`remarques`: those of the block,
    by increasing id). A resolved one is no longer waiting."""
    out = []
    for i, r in enumerate(remarks):
        if r.get("par_type") != TYPE_HUMAIN or _anchor(r) is None or r.get("resolue_le"):
            continue
        if not any(s.get("par_type") != TYPE_HUMAIN and same_pass(r, s)
                   for s in remarks[i + 1:]):
            out.append(r["id"])
    return out


def reminder(thread_id: int, block_id: int, waiting: list[int]) -> Optional[dict]:
    """The neutral reminder for an agent remark without anchor (`attente`: the
    human's pending remarks, before its own); None if there are none."""
    if not waiting:
        return None
    shown = waiting[:PENDING_SHOWN]
    listing = ", ".join(f"#{n}" for n in shown)
    if len(waiting) > len(shown):
        listing += f" (et {len(waiting) - len(shown)} de plus)"
    texte = (f"l'humain attend une réponse sur son passage : {listing} ; répondre remarque "
             f"par remarque, sous chacune : agora bloc remarque {thread_id} {block_id} "
             f"--repond <n>")
    return {"code": "repondre_sur_le_passage", "texte": texte, "remarques": shown,
            "en_attente": len(waiting)}
