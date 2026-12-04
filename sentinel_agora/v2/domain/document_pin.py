"""Pin or unpin a whole document in a thread.

Markdown (`documents`) or review deck (`documents_travail`). The pin lives on
`documents_travail` (`epingle_le`, `epingle_par`), a single source shared by
the human and all the agents of the thread. Any participant of an open,
non-archived thread can pin or unpin a live document.

An archived document cannot be pinned (`409 document_archive`), and archiving a
pinned document removes its pin. Pinning an already pinned document (or
unpinning one that is not) changes nothing and writes no line. The rules,
without database.
"""

from __future__ import annotations

from typing import Optional

from .refus import RefusDomaine

PIN = "epingler"
UNPIN = "desepingler"
# Key of `event_data`: the line (`document` event) stays silent.
KEY = "epingle_doc"


def pinnable(pinned_at: Optional[str]) -> bool:
    return pinned_at is None


def unpinnable(pinned_at: Optional[str]) -> bool:
    return pinned_at is not None


def issue(operation: str, pinned_at: Optional[str]) -> str:
    """`ecrire` (write): the state changes, a silent system line records it.
    `rien` (nothing): already in the target state; no line, document returned
    as is."""
    if operation == PIN:
        return "ecrire" if pinnable(pinned_at) else "rien"
    if operation == UNPIN:
        return "ecrire" if unpinnable(pinned_at) else "rien"
    raise ValueError(operation)


def reject_si_archive(thread_id: int, document_id: int, archived_at: Optional[str],
                       *, decks: bool = False) -> None:
    """An archived document cannot be pinned."""
    if not archived_at:
        return
    kind = "deck" if decks else "document"
    nom = f"Deck {document_id}" if decks else f"Document {document_id}"
    resource_kind = "document_travail" if decks else "document"
    raise RefusDomaine(
        409, "document_archive",
        why=f"{nom} has been archived since {archived_at}: archived content cannot be pinned.",
        what_to_do=(f"Restore it first (agora restore-document {thread_id} "
                    f"{kind} {document_id}), then pin it."),
        thread_id=thread_id, resource=resource_kind, id=document_id)


def payload(*, by: str, who: str, title_text: str, document_id: int, operation: str,
            decks: bool = False, deck_id: Optional[int] = None) -> dict:
    """The values of the silent system line
    (`events.LIGNES_SANS_LIVRAISON`)."""
    if operation not in (PIN, UNPIN):
        raise ValueError(operation)
    d: dict = {"par": by, "qui": who, "titre": title_text, "document": document_id, KEY: operation}
    if decks:
        d["travail"] = True
    if deck_id is not None:
        d["travail_id"] = deck_id
    return d
