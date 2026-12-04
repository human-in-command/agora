"""Thread pins: a user pins a thread to keep it at the top of their column,
whatever its state. The pin belongs to the user (table `thread_pins`), not to
an agent or a session: a display preference of the web interface that changes
nothing in the thread.

Who can pin or unpin: the user of the web interface (or of their machine's
operator token), on a thread they see (`domain/thread_scope.voit`, scope unchanged).
An agent gets the same refusal whether the thread exists or not; a thread out
of scope returns the same 404 as a non-existent one.

The pin became a mark, one per thread and per user, by choice: `epingle`
(subject being driven right now), `attente` (waiting for someone or something
outside, with an optional short note "waiting for: ..."), `fond` (long-running
subject with no action right now). `valider_marque` says which mark and note
are valid; the table also bounds them (CHECK constraint).

Pure functions: no database, no network (instant unit tests).
"""

from __future__ import annotations

import re
from typing import Any, Optional

from .refus import RefusDomaine, champ_invalide, field

MARKERS = ("epingle", "attente", "fond")
NOTE_MAX = 120


def decide_pin(*, operator: bool, user_id: Optional[int], sees: bool,
                    thread_id: int) -> None:
    """Nothing if the user may pin or unpin this thread; otherwise the
    refusal."""
    if not operator:
        raise RefusDomaine(
            403, "reserve_a_l_humain",
            why="Pinning a thread is a preference of the user, in the interface: an agent does not pin.",
            what_to_do="Nothing to do: the pin changes nothing in the thread.")
    if user_id is None:
        raise RefusDomaine(
            403, "pas_d_utilisateur",
            why="No user in whose name to pin.",
            what_to_do="Epingler depuis l'interface, connecte.")
    if not sees:
        raise RefusDomaine(404, "inconnu", why=f"No thread {thread_id}.",
                           what_to_do="List the human's threads: GET /v2/ui/pour-toi.",
                           resource="thread", id=thread_id)


def validate_marker(kind: Any, note: Any) -> tuple[str, Optional[str]]:
    """The mark and its note, normalized: `(kind, note)`. The note fits on one
    line (blanks collapsed to a space, trimmed); empty, it does not exist.
    Refusal 422 `champ_invalide`: unknown mark, note that is not text, longer
    than 120 characters, or set on a mark other than "waiting"."""
    if not isinstance(kind, str) or kind not in MARKERS:
        raise champ_invalide(
            why=f"Unknown mark: {kind!r}.",
            what_to_do="kind: 'epingle', 'attente' or 'fond'.",
            fields=field("kind", "inconnue"))
    if note is None:
        return kind, None
    if not isinstance(note, str):
        raise champ_invalide(why="The note is a text.", what_to_do="note: a text, or null.",
                             fields=field("note", "not a text"))
    note = re.sub(r"\s+", " ", note).strip() or None
    if note is None:
        return kind, None
    if kind != "attente":
        raise champ_invalide(
            why="Only an \"En attente\" thread carries a note.",
            what_to_do="Set kind 'attente', or remove the note.",
            fields=field("note", "only for 'attente'"))
    if len(note) > NOTE_MAX:
        raise champ_invalide(
            why=f"The note is {len(note)} characters, {NOTE_MAX} at most.",
            what_to_do="Raccourcir la note.", fields=field("note", "too long"))
    return kind, note
