"""Archive or restore a whole document.

Markdown (`documents`) or review deck (`documents_travail`). Nothing is
erased: `archive_le` and `archive_par` record the state, the reverse action
clears them. Any participant of the thread. The rules, without database.

Archiving an already archived document, or restoring a live one, changes
nothing and writes no line. An archived review deck refuses writes to its
blocks until it is restored.
"""

from __future__ import annotations

from typing import Optional

from .refus import RefusDomaine

ARCHIVE = "archiver"
RESTORE = "restaurer"
# Key of `event_data`: the line (`document` event) is not delivered.
KEY = "archive_doc"


def archivable_flag(archived_at: Optional[str]) -> bool:
    """A document without an archive date can be archived."""
    return archived_at is None


def restorable(archived_at: Optional[str]) -> bool:
    """An archived document can be restored."""
    return archived_at is not None


def issue(operation: str, archived_at: Optional[str]) -> str:
    """`ecrire` (write): the action changes the state, a system line says so.
    `rien` (nothing): already in the target state; no line, the response is
    the document as it is."""
    if operation == ARCHIVE:
        return "ecrire" if archivable_flag(archived_at) else "rien"
    if operation == RESTORE:
        return "ecrire" if restorable(archived_at) else "rien"
    raise ValueError(operation)


def payload(*, by: str, who: str, title_text: str, document_id: int, operation: str,
            decks: bool = False, fini: bool = False) -> dict:
    """The values of the system line. `archive_doc` makes it silent
    (`events.LIGNES_SANS_LIVRAISON`). `fini`: the human's "I'm done" action
    (archiving only); the line says they are done with it, and the author is
    notified through the breadcrumb trail (`services/decks`)."""
    if operation not in (ARCHIVE, RESTORE):
        raise ValueError(operation)
    d = {"par": by, "qui": who, "titre": title_text, "document": document_id, KEY: operation}
    if decks:
        d["travail"] = True
    if fini and operation == ARCHIVE:
        d["fini"] = True
    return d


def reject_write(document: dict) -> None:
    """An archived review deck no longer accepts block writes."""
    if not document.get("archive_le"):
        return
    raise RefusDomaine(
        409, "document_archive",
        why=(f"Deck {document['id']} has been archived since "
             f"{document['archive_le']}."),
        what_to_do=(f"Restore it (agora restore-document {document['thread_id']} "
                    f"deck {document['id']}), then write again."),
        thread_id=document["thread_id"], resource="document_travail",
        id=document["id"])
