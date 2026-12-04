"""What the inbox shows of others (glossary §4: "they see neither your machine nor
your plan").

Same rule as the list and sheet of a thread (`domain/partage`), but by owner
rather than by handle: the inbox knows the owner of the author (`_PROPRIETAIRE`
of `boite.py`) and that of the recipient. Someone else's agent is read by its
name: neither machine nor repository; `routes/inbox.item_view` then renders it
without handle. Messages between agents of the same owner do not change
(personal threads, all of today's Agora).

Pure functions: no database, no network.
"""

from __future__ import annotations

from typing import Optional

from ...domain.external_view import external_view
from ...domain.identity import address
from ...domain.sharing import identity_view
from ...views import for_view


def of_others(proprietaire: Optional[int], lecteur: Optional[int]) -> bool:
    """Does the author belong to another owner than the reader? An unknown owner,
    on either side, counts as someone else: nothing is shown without knowing to
    whom.
    """
    return proprietaire is None or lecteur is None or proprietaire != lecteur


def author_seen(row: dict, prefix: str, lecteur: Optional[int]) -> dict:
    """An inbox or delivery row whose author (columns `<prefix>_*`,
    `<prefix>_owner` its owner) is someone else's: without its machine or
    repository, marked `<prefix>_externe`. Without an author (system, Agora) or
    one's own: the row as is.
    """
    if row.get(f"{prefix}_name") is None or not of_others(row.get(f"{prefix}_owner"), lecteur):
        return row
    return {**row, f"{prefix}_machine": None, f"{prefix}_repo": None,
            f"{prefix}_externe": True}


def recipient_seen(nom: str, machine: str, code: Optional[str],
                    proprietaire: Optional[int], lecteur: Optional[int],
                    agent_type: Optional[str] = None) -> str:
    """A request recipient: `name@machine#code` for one's own, `name#code` for
    someone else's; one's own human, `name@agora`.
    """
    qui = nom if of_others(proprietaire, lecteur) else address(nom, machine, agent_type)
    return f"{qui}#{code}" if code else qui


def sender_seen(nom: str, machine: str, proprietaire: Optional[int],
                lecteur: Optional[int], agent_type: Optional[str] = None) -> str:
    """An agent named in a text composed for a reader (delivery line, welcome
    sheet): `name@machine` for one's own, its name alone for someone else's.
    """
    return recipient_seen(nom, machine, None, proprietaire, lecteur, agent_type)


def for_seen(r: dict, lecteur: Optional[int]) -> Optional[dict]:
    """The "for" of an inbox message (`pour_*` columns of `mdb.pour_of`,
    `pour_owner` its owner): one's own, the earlier view; someone else's,
    without handle, machine or repository, marked `externe`, like the author
    (`auteur_vu`).
    """
    v = for_view(r)
    if v is None or not of_others(r.get("pour_owner"), lecteur):
        return v
    return identity_view(v, set())


def breadcrumbs_external(row: dict, lecteur: Optional[int]) -> Optional[dict]:
    """The "external" mention of a delivery entry, as for a message
    (`domain/external_view`): set by an agent or user of another owner. Agora
    (without an emitter) never carries it.
    """
    return external_view(row.get("from_owner"), lecteur, row.get("from_label"),
                   row.get("thread_team"))
