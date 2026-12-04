"""A new version of a Markdown document: `agora deposer --remplace <d>` keeps
the document's number, the text becomes a new version of its block
(`blocs_versions`).

- **Who**: the document's author alone (like a block: 403 `pas_proprietaire`,
  with the way to proceed: a new document, or ask the author).
- **The thread line**: « X a mis a jour « title » (v3) », event `document` with
  values `version`; silent (`events.LIGNES_SANS_LIVRAISON`). Updates by the same
  author to the same document within a few minutes (`pieces.regroupement_s`)
  rewrite the same line, which states the latest version.
- Nothing new to read: a document's version is that of its text block.

Pure: no database.
"""

from __future__ import annotations

import json
from typing import Optional

from .. import clock
from .refus import RefusDomaine

KEY = "version"


def can_replace(caller_agent: Optional[int], author: int, *,
                   author_session: Optional[int] = None,
                   ancestry: tuple | set | list = ()) -> bool:
    """Only the document's author (same agent, all its sessions) or, after a
    cross-tool handoff, a session that took over from the authoring session
    (`lignee`)."""
    if caller_agent is not None and caller_agent == author:
        return True
    return author_session is not None and author_session in set(ancestry)


def refusal_not_owner(thread_id: int, document_id: int) -> RefusDomaine:
    return RefusDomaine(
        403, "pas_proprietaire",
        why=f"Document {document_id} is not yours: only its author can deposit a new version.",
        what_to_do="Deposit your own document (agora deposit), or ask its author in the "
                   "thread for an update.",
        thread_id=thread_id, resource="document", id=document_id)


def refusal_archive(thread_id: int, document_id: int, archived_at: Optional[str]) -> Optional[RefusDomaine]:
    """An archived document receives no more versions (nothing is erased: it is
    restored, then rewritten). None if it is live."""
    if not archived_at:
        return None
    return RefusDomaine(
        409, "document_archive",
        why=f"Document {document_id} has been archived since {archived_at}.",
        what_to_do=f"Restore it (agora restore-document {thread_id} document "
                   f"{document_id}), then deposit the new version.",
        thread_id=thread_id, resource="document", id=document_id)


def unchanged(current_title: str, current_content: str, title_text: str, contenu: str) -> bool:
    """The deposit repeats what is already there: no version, no line."""
    return title_text == current_title and contenu == current_content


def can_group(line: Optional[dict], *, agent_id: int, document_id: int, now: str,
                   window_s: int) -> bool:
    """Does the last update line (`ligne`: `caused_by_agent`, `event`,
    `event_data` as JSON) extend to this one? Same author, same document, last
    update at most `fenetre_s` seconds ago (0: never grouped)."""
    if line is None or line.get("event") != "document" or window_s <= 0:
        return False
    d = json.loads(line["event_data"]) if line.get("event_data") else {}
    if d.get(KEY) is None or d.get("document") != document_id \
            or line.get("caused_by_agent") != agent_id or not d.get("dernier"):
        return False
    return (clock.parse(now) - clock.parse(d["dernier"])).total_seconds() <= window_s


def payload(previous_one: Optional[dict], *, by: str, who: str, title_text: str, document_id: int,
            version: int, now: str) -> dict:
    """The values of the line after this update: a new line (`precedente`
    None), or the grouped one, which states the latest version and the current
    title. `document`: the document's number (the interface makes a link of
    it); `dernier`: the date of the last update, from which the grouping window
    starts; `mises_a_jour`: their number."""
    n = (previous_one or {}).get("mises_a_jour", 0) + 1
    return {"par": by, "qui": who, "titre": title_text, "document": document_id, KEY: version,
            "mises_a_jour": n, "dernier": now}

