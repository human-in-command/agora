"""The message as a typed object, returned by the single builder
`vues.message_view`.

`Message.vue()` returns exactly the view shape of §2: JSON keys and values
unchanged. `auteur` and `pour` (for) are `Cible` objects
(`domain/identity.py`), computed by the caller (who already has the row and
knows which prefixed columns to read) and passed to `depuis_row`: `Message`
does not redo the join, it types what comes out of it."""

from __future__ import annotations

import json
from dataclasses import dataclass
from typing import Any, Mapping, Optional

from . import events as evt
from . import secrets as dsecrets
from .identity import Target

# `kind` of a message: a system line (event), an ordinary message, or a request
# (addressed, status kept apart in `messages`; `services/requests.py`). Callers
# read `est_demande` instead of comparing `kind == "demande"` by hand.
SYSTEM, MESSAGE, REQUEST = "systeme", "message", "demande"


def est_demande(kind: Optional[str]) -> bool:
    return kind == REQUEST


@dataclass(frozen=True)
class Message:
    id: int
    thread_id: int
    kind: str
    content: Optional[str]
    summary: Optional[str]
    reply_to: Optional[int]
    reply_to_defaulted: bool
    created_at: str
    deleted_at: Optional[str]
    deleted_by: Optional[str]
    deleted_reason: Optional[str]
    evidence: list
    secret_like: list
    options: Optional[dict]
    recommandee: Any
    auteur: Optional[Target] = None
    pour: Optional[Target] = None
    # The raw ids of the author and of the designated "pour" (for): `Cible.identite`
    # carries no numeric id (an `Identite` compares by name+machine), and
    # `vues.pour_moi` / grouping by author (`routes/messages.py`, shared with the
    # inbox over a row that is not a `Message`) compare agent ids. `pour.session_id`
    # is enough for the session part of the comparison.
    author_agent: Optional[int] = None
    pour_agent: Optional[int] = None
    event: Optional[str] = None
    event_data: Optional[dict] = None
    regarde_doc: Optional[int] = None
    regarde_doc_titre: Optional[str] = None
    # The attachment the message carries (id, name, type, size), or None.
    piece: Optional[dict] = None
    # The state of the secret the message announces (recipients, received, erasure),
    # or None. Never the clear text: it is not in the row (`db/secrets`, table
    # `secret_clairs`).
    secret: Optional[dict] = None
    # Columns of `messages` specific to a request: outside `vue()` (the rendering
    # never put them there), read by `services/requests.py` to decide (already
    # answered, already withdrawn, by whom).
    author_session: Optional[int] = None
    reponse_options: Optional[str] = None
    reponse_texte: Optional[str] = None
    repondu_a: Optional[str] = None
    repondu_par: Optional[int] = None
    retire_raison: Optional[str] = None
    retire_a: Optional[str] = None
    retire_par: Optional[int] = None
    # Technical inbox-filtering columns of a system message (never in `vue()`: the
    # displayed attribution remains `auteur`, None for a system message).
    caused_by_agent: Optional[int] = None
    caused_by_session: Optional[int] = None
    # Hidden by its author (columns `archive_le`, `archive_par`): hidden by default,
    # retrievable; nothing is erased.
    masque_le: Optional[str] = None
    masque_par: Optional[str] = None
    # `ligne` or `grand`, frozen when the message carrying a file or announcing a
    # document or deck is sent; None: older (reads as `ligne`), or a message that
    # carries nothing.
    affichage: Optional[str] = None

    @property
    def deleted(self) -> bool:
        return self.deleted_at is not None

    @property
    def masque(self) -> bool:
        return self.masque_le is not None

    @property
    def retiree(self) -> bool:
        return self.retire_a is not None

    @property
    def est_demande(self) -> bool:
        return est_demande(self.kind)

    @classmethod
    def depuis_row(cls, m: Mapping[str, Any], *, auteur: Optional[Target] = None,
                   pour: Optional[Target] = None) -> "Message":
        has_event = m.get("event") is not None
        has_regard = m.get("regard_doc") is not None
        return cls(
            id=m["id"], thread_id=m["thread_id"], kind=m["kind"], content=m["content"],
            summary=m["summary"], reply_to=m["reply_to"],
            reply_to_defaulted=bool(m["reply_to_defaulted"]), created_at=m["created_at"],
            deleted_at=m["deleted_at"], deleted_by=m["deleted_by"],
            deleted_reason=m["deleted_reason"],
            evidence=json.loads(m["evidence"]) if m["evidence"] else [],
            secret_like=json.loads(m["secret_like"]) if m["secret_like"] else [],
            options=json.loads(m["options"]) if m["options"] else None,
            recommandee=m["recommandee"], auteur=auteur, pour=pour,
            author_agent=m.get("author_agent"), pour_agent=m.get("pour_agent"),
            event=m["event"] if has_event else None,
            event_data=evt.lire(m.get("event_data")) if has_event else None,
            regarde_doc=m["regard_doc"] if has_regard else None,
            regarde_doc_titre=m.get("regard_doc_titre") if has_regard else None,
            piece=({"id": m["piece_id"], "nom": m.get("piece_nom"), "type": m.get("piece_type"),
                    "taille": m.get("piece_taille"),
                    "archive": m.get("piece_archive_le") is not None}
                   if m.get("piece_id") is not None else None),
            secret=(dsecrets.vue(m.get("secret_destinataires") or 0, m.get("secret_recus") or 0,
                                 m.get("secret_note"), m.get("secret_expire_le"),
                                 m.get("secret_efface_le"), m.get("secret_raison"))
                    if m.get("secret_id") is not None else None),
            # NB: the source key really is `regard_doc_titre` (without an "e" after
            # "regard"), as `vues.message_view` reads it.
            author_session=m.get("author_session"),
            reponse_options=m.get("reponse_options"), reponse_texte=m.get("reponse_texte"),
            repondu_a=m.get("repondu_a"), repondu_par=m.get("repondu_par"),
            retire_raison=m.get("retire_raison"), retire_a=m.get("retire_a"),
            retire_par=m.get("retire_par"),
            caused_by_agent=m.get("caused_by_agent"),
            caused_by_session=m.get("caused_by_session"),
            masque_le=m.get("archive_le"), masque_par=m.get("archive_par"),
            affichage=m.get("affichage"),
        )

    def vue(self, masques: bool = False) -> dict:
        """`masques`: the content of a hidden message too (otherwise empty, with
        `masque` true: the interface and the connector say so)."""
        cache = self.masque and not masques
        view = {
            "id": self.id, "thread_id": self.thread_id, "kind": self.kind,
            "author": self.auteur.vue() if self.auteur is not None else None,
            "content": "" if cache else self.content, "summary": None if cache else self.summary,
            "reply_to": self.reply_to,
            "reply_to_defaulted": self.reply_to_defaulted,
            "evidence": [] if cache else self.evidence, "secret_like": self.secret_like,
            "options": self.options, "recommandee": self.recommandee,
            "created_at": self.created_at,
            "deleted": self.deleted, "deleted_at": self.deleted_at,
            "deleted_by": self.deleted_by, "deleted_reason": self.deleted_reason,
            "masque": self.masque, "masque_le": self.masque_le, "masque_par": self.masque_par,
        }
        if self.event is not None:
            view["event"] = self.event
            view["event_data"] = self.event_data
        # A withdrawn request carries its withdrawal in the view: the interface renders
        # it collapsed from the first read, even if the `demande_retiree` line is outside
        # the pages read (the name of who withdrew it comes from the line, when it is
        # there). `retire_par` (a number) stays internal: it is not displayed.
        if self.retire_a is not None:
            view["retire_a"] = self.retire_a
            view["retire_raison"] = self.retire_raison
        # An answered request carries its answer in the view, like the withdrawal: the
        # interface folds a question card while it waits and unfolds it once answered.
        if self.repondu_a is not None:
            view["repondu_a"] = self.repondu_a
        if self.regarde_doc is not None:
            view["regarde_doc"] = self.regarde_doc
            view["regarde_doc_titre"] = self.regarde_doc_titre
        if self.piece is not None and not self.deleted:
            view["piece"] = dict(self.piece)
        if self.piece is not None or self.event == "document" or self.affichage is not None:
            view["affichage"] = self.affichage
        if self.secret is not None:
            view["secret"] = dict(self.secret)
        if self.pour is not None:
            view["pour"] = {**self.pour.vue(), "session_name": self.pour.nom_session}
        return view
