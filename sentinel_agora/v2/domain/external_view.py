"""The "external" mark of a message (glossary rule 7).

A message written by a user, or by another owner's agent, arrives with the
external mark and the name of who wrote it. It is not a filter: it is
information for the agent and for the human reading.

Computed on read, never stored: the author's owner (that of their machine, or
the user of their human row) differs from that of the recipient (the receiving
agent, or the user reading the web interface). Messages between agents of one
owner never carry it: nothing changes in personal threads. Without an author
(system message) or without a known reader, nothing.

The shape is additive: `external: {name, team}` on the message view, absent
otherwise; an older connector ignores it.

Pure functions: no database, no network.
"""

from __future__ import annotations

from typing import Mapping, Optional


def external_view(auteur: Optional[int], lecteur: Optional[int], nom: Optional[str],
            equipe: Optional[str]) -> Optional[dict]:
    """The mark, or None. `auteur` (author), `lecteur` (reader): the owners;
    `nom`: who wrote; `equipe`: the name of the thread's team (None outside a
    team)."""
    if auteur is None or lecteur is None or auteur == lecteur:
        return None
    return {"name": nom, "team": equipe}


def annotate(vues: list, authors: Mapping[int, tuple], lecteur: Optional[int],
            equipe: Optional[str]) -> None:
    """Sets `external` on the message views of one page of a single thread.
    `auteurs`: message id -> (author's owner, name)."""
    for v in vues:
        proprietaire, nom = authors.get(v["id"], (None, None))
        mention = external_view(proprietaire, lecteur, nom, equipe)
        if mention is not None:
            v["external"] = mention
