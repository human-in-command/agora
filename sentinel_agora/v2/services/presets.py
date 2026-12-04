"""The operator's message presets, service side: bounds, secret guard, formatting
and write actions (before, this module only renamed `db/presets.py`, and the
bounds, guard and formatting lived in `routes/admin.py`). The title bound stays
unique in `db/schema.py`; the content cap follows that of a message (config
`messages.content_max`, passed as an argument: this module stays pure of the
configuration).
"""

from __future__ import annotations

from typing import Optional

from ..db import presets as pdb
from ..db.schema import PRESET_TITLE_MAX
from ..domain.guard import guard_text, one_line
from ..errors import AgoraError, champ_invalide, field

TITLE_MAX = PRESET_TITLE_MAX


def _not_found(pid: int) -> AgoraError:
    return AgoraError(404, "inconnu", why=f"No preset {pid}.",
                      what_to_do="List presets: GET /v2/admin/presets.",
                      resource="preset", id=pid)


def belongs(proprietaire: Optional[int], user: Optional[int]) -> bool:
    """A preset belongs only to its owner. The single decision; list, edit and
    deletion carry it, and someone else's preset answers the 404 of a
    nonexistent preset.
    """
    return user is not None and proprietaire == user


def titre(value: str) -> str:
    """The displayed title: one line, like a thread goal (`une_ligne`)."""
    return one_line(
        value, "title", "champ_invalide",
        why="title: the displayed title of the preset, one line, 1 to 100 characters.",
        what="Send again with `title`: the name of the preset as it appears in the list.",
        limit=TITLE_MAX)


def contenu(value: str, plafond: int) -> str:
    """The content ready to go: same bounds as an interface message, stripping
    included (pattern of `POST /v2/ui/message`). The cap comes from the config
    (`messages.content_max`), passed by the caller.
    """
    v = value.strip()
    if not (1 <= len(v) <= plafond):
        raise champ_invalide(
            why=f"content: 1 to {plafond} characters after blanking (received: {len(value)}).",
            what_to_do="Write the message ready to send - neither empty, nor longer than a message.",
            fields=field("content", f"1 to {plafond} characters"))
    return v


def vue(r: dict) -> dict:
    return {"id": r["id"], "title": r["title"], "content": r["content"], "lieu": r["lieu"],
            "created_at": r["created_at"], "updated_at": r["updated_at"]}


async def page(db, limit: int, offset: int,
               user: Optional[int]) -> tuple[list[dict], int]:
    """The user's presets by title, already formatted."""
    total = await pdb.count(db, user)
    rows = await pdb.page(db, limit, offset, user)
    return [vue(r) for r in rows], total


async def create_new(db, config, auteur: str, title: str, content: str, now: str,
                proprietaire: Optional[int] = None, lieu: str = "fil") -> dict:
    """Create a preset: bounded title and content, secret guard without an escape
    hatch on both fields (the same guards as closing or renaming a thread). The
    content cap is read from the config.
    """
    t, c = titre(title), contenu(content, config.messages.content_max)
    guard_text({"title": t, "content": c}, auteur, "presets")
    pid = await pdb.create(db, t, c, now, proprietaire, lieu)
    return vue(await pdb.get(db, pid))


async def edit(db, config, auteur: str, preset_id: int, title: Optional[str],
                   content: Optional[str], now: str, user: Optional[int],
                   lieu: Optional[str] = None) -> dict:
    """Partial update: each given field replaces its own (same bounds and same
    guard as at creation: the content cap is read from the config), the others
    do not move; a call without fields changes nothing and returns the preset
    as is. Unknown, or another user's: 404 `inconnu`.
    """
    row = await pdb.get(db, preset_id)
    if row is None or not belongs(row["owner_user_id"], user):
        raise _not_found(preset_id)
    fields: dict = {}
    if title is not None:
        fields["title"] = titre(title)
    if content is not None:
        fields["content"] = contenu(content, config.messages.content_max)
    if fields:
        guard_text(fields, auteur, "presets")
    if lieu is not None:  # a closed choice, outside the text guard
        fields["lieu"] = lieu
    if fields:
        await pdb.update(db, preset_id, fields, now)
        row = {**row, **fields, "updated_at": now}
    return vue(row)


async def delete_item(db, preset_id: int, user: Optional[int]) -> int:
    """Delete a preset (the title becomes free again, no uniqueness). Unknown, or
    another user's: 404 `inconnu`; returns the removed id.
    """
    if user is None or not await pdb.delete(db, preset_id, user):
        raise _not_found(preset_id)
    return preset_id
