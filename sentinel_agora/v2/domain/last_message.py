"""The fields of a thread's last message, for the thread list and "For
You". Pure: no database or request.

Silence reuses `events.sans_livraison`: a line that wakes nobody is not
recognized a second time here.
"""

from __future__ import annotations

from typing import Mapping, Optional

from .events import lire, sans_livraison
from .identity import address


def last_view(ligne: Optional[Mapping], audible: Optional[int] = None) -> dict:
    """`ligne` None: the thread has no message. Otherwise `id`, `kind`,
    `event`, `event_data` (JSON or dict), `author_name`, `author_machine`,
    `author_type`. A system line has a null author (`name@agora` for a human,
    `name@machine` otherwise). `audible`: the largest id that makes noise,
    used only if the last line is silent; otherwise the visible one is the id
    of the last message."""
    if not ligne:
        return {
            "last_message_author": None,
            "last_message_kind": None,
            "last_message_muet": False,
            "last_visible_message_id": None,
        }
    data = ligne.get("event_data")
    if not isinstance(data, dict):
        data = lire(data)
    silent = sans_livraison(ligne.get("event"), data)
    kind = ligne.get("kind")
    author = None
    if kind != "systeme" and ligne.get("author_name"):
        author = address(ligne["author_name"], ligne.get("author_machine") or "",
                         ligne.get("author_type"))
    return {
        "last_message_author": author,
        "last_message_kind": kind,
        "last_message_muet": silent,
        "last_visible_message_id": audible if silent else ligne.get("id"),
    }
