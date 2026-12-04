"""How something sent into a thread is displayed: an attachment, a deposited
document or an opened review deck shows either as a short clickable line
(`ligne`) or large (`grand`). The value is frozen at send time on the message
that carries it; an older message (NULL column) reads as `ligne`.

At send time the explicit choice comes first, then the sender's default (the
user's preference for the human, their agent's for a session), then `ligne`.
Pure rules; the column and the defaults: `db/affichage.py`.
"""

from __future__ import annotations

from typing import Any, Optional

from .refus import champ_invalide, field

LINE, GRAND = "ligne", "grand"
DISPLAYS = (LINE, GRAND)


def resolve_one(choix: Optional[str], default: Optional[str]) -> str:
    """The display of a send: `choix` (already validated), else `defaut`, else
    `ligne`. A default outside the two values does not count."""
    if choix in DISPLAYS:
        return choix
    if default in DISPLAYS:
        return default
    return LINE


def validate(valeur: Any, field_name: str = "affichage") -> Optional[str]:
    """The choice of a send: absent (None), `ligne` or `grand`. Otherwise 422
    `champ_invalide`."""
    if valeur is None:
        return None
    if isinstance(valeur, str) and valeur in DISPLAYS:
        return valeur
    raise champ_invalide(
        why=f"Unknown display mode: {valeur!r}.",
        what_to_do=f"{field_name}: 'ligne' (a clickable line in the thread) or 'grand' "
                   "(shown large), or omit for the sender's default.",
        fields=field(field_name, "unknown"))


def validate_default(valeur: Any) -> str:
    """The default the sender sets: `ligne` or `grand`, mandatory."""
    v = validate(valeur)
    if v is None:
        raise champ_invalide(
            why="The default display mode is missing.",
            what_to_do="affichage: 'ligne' or 'grand'.",
            fields=field("affichage", "absent"))
    return v
