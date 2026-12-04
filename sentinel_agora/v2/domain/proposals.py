"""Proposals on someone else's block. Pure.

A participant proposes to change or archive a block they do not own; the owner
of the block, or the human, accepts or refuses it. The proposal carries the
version of the block it read (`version_base`): accepted, it becomes a version of
the block (`blocs_versions.proposition_id`), signed by whoever accepts it.

- `ouverte`: pending. Only one per block and per proposer (partial unique
  index): a new one replaces the previous one.
- `acceptee`: applied; `version_resultat` is the block version it wrote.
- `refusee`: by the owner of the block or the human, with an optional reason.
- `retiree`: by its author, or replaced by their next proposal.

Rules:

- Proposing: a participant other than the owner (otherwise 422
  `c_est_ton_bloc`: they modify directly), on the current version of the block,
  live block.
- Outdated: the block changed since `version_base`; it stays open but can no
  longer be accepted (409 `proposition_perimee`, with the current block).
- Closed: accepted, refused or withdrawn, it can no longer be decided (409
  `proposition_close`).
- The human's correction applies right away: a proposal accepted in the same
  move, with the block's author notified.
"""

from __future__ import annotations

import difflib
from typing import Optional

from .breadcrumbs import ariane_line
from . import decks as dt
from .refus import RefusDomaine, champ_invalide, field

EDIT = "modification"
ARCHIVING = "archivage"
OPERATIONS = (EDIT, ARCHIVING)
OPEN = "ouverte"
ACCEPTED = "acceptee"
REJECTED = "refusee"
WITHDRAWN = "retiree"
STATES = (OPEN, ACCEPTED, REJECTED, WITHDRAWN)
# The reason of a proposal and of a refusal: a line or two.
REASON_MAX = 500
REASON_SUPERSEDED = "remplacée par une proposition plus récente"


def _invalid(nom: str, problem: str, what: str) -> RefusDomaine:
    return champ_invalide(why=f"{nom} : {problem}", what_to_do=what, fields=field(nom, problem))


def validate_proposal(type_block: str, contenu: Optional[str], legende: Optional[str],
                        archiver: bool, piece_id: Optional[int] = None) -> dict:
    """`{geste, contenu, legende}`: an archival carries nothing; a change,
    whatever `modifier` would accept of this block (text of a text or section
    block, caption of a file, including that of a section that has one; empty
    to erase it)."""
    if archiver:
        if contenu is not None or legende is not None:
            raise _invalid("archiver", "an archive proposal carries neither text nor caption",
                            "Propose archiving alone (--archive), or an edit without "
                            "--archive.")
        return {"geste": ARCHIVING, "contenu": None, "legende": None}
    changes = dt.validate_edit(type_block, contenu, legende, piece_id)
    return {"geste": EDIT, "contenu": changes.get("contenu"),
            "legende": changes.get("legende")}


def clean_reason(raw: Optional[str], nom: str = "motif") -> Optional[str]:
    """The reason of a proposal or of a refusal: trimmed, at most `MOTIF_MAX`;
    empty, None."""
    texte = (raw or "").strip()
    if not texte:
        return None
    if len(texte) > REASON_MAX:
        raise _invalid(nom, f"{len(texte)} characters, ceiling {REASON_MAX}",
                        "One or two lines; put details in the thread.")
    return texte


def validate_state(raw: Optional[str]) -> Optional[str]:
    """The `etat` filter of a list: absent (all), or one of the `ETATS`."""
    if raw is None or raw == "":
        return None
    if raw not in STATES:
        raise _invalid("etat", f"unknown ({raw!r})", f"One of: {', '.join(STATES)}.")
    return raw


def can_decide(caller_agent: Optional[int], est_human: bool, owner_block: int) -> bool:
    """Accept or refuse: the owner of the block, or the human."""
    return est_human or (caller_agent is not None and caller_agent == owner_block)


def is_stale(p: dict, version_block: int) -> bool:
    """Open, on a block version that is no longer the current one."""
    return p["etat"] == OPEN and p["version_base"] != version_block


def refusal_own_block(block: dict) -> RefusDomaine:
    tid, bid, v = block["thread_id"], block["id"], block["version"]
    return RefusDomaine(
        422, "c_est_ton_bloc",
        why=f"Block {bid} is yours: no need to propose.",
        what_to_do=f"Edit it directly (agora block edit {tid} {bid} --version {v}) or "
                   f"archive it (agora block archive {tid} {bid} --version {v}).",
        thread_id=tid, resource="bloc", id=bid)


def refusal_not_decider(p: dict) -> RefusDomaine:
    return RefusDomaine(
        403, "pas_proprietaire",
        why=f"Proposal {p['id']} targets block {p['bloc_id']}, which is not yours: "
            "only its owner, or the human, can accept or reject it.",
        what_to_do="Give your feedback via a remark on the block (agora block remark), or "
                   "in the thread.",
        thread_id=p["thread_id"], resource="proposition", id=p["id"])


def refusal_not_author(p: dict) -> RefusDomaine:
    return RefusDomaine(
        403, "pas_auteur",
        why=f"Proposal {p['id']} is not yours: only its author can withdraw it.",
        what_to_do="The block's owner can reject it (agora proposal reject).",
        thread_id=p["thread_id"], resource="proposition", id=p["id"])


def reject_si_close(p: dict) -> None:
    """An accepted, refused or withdrawn proposal can no longer be decided."""
    if p["etat"] == OPEN:
        return
    raise RefusDomaine(
        409, "proposition_close",
        why=f"Proposal {p['id']} is already {p['etat']} ({p['decide_le']}).",
        what_to_do=f"Re-read it (agora proposal read {p['thread_id']} {p['id']}); another "
                   "can be proposed against the current version of the block (agora block propose).",
        thread_id=p["thread_id"], resource="proposition", id=p["id"], etat=p["etat"])


def refusal_stale(p: dict, version_block: int, vue: dict) -> RefusDomaine:
    """409 `proposition_perimee`, with the current block (`vue`)."""
    tid = p["thread_id"]
    return RefusDomaine(
        409, "proposition_perimee",
        why=f"Proposal {p['id']} was written against version {p['version_base']} of block "
            f"{p['bloc_id']}, which is now at version {version_block}.",
        what_to_do=f"Its author can re-read the block (agora block read {tid} {p['bloc_id']}) and propose "
                   f"again against version {version_block}; or reject it (agora proposal "
                   f"reject {tid} {p['id']}).",
        thread_id=tid, resource="proposition", id=p["id"], version_base=p["version_base"],
        version_courante=version_block, **{"bloc": vue})


def diff(avant: Optional[str], apres: Optional[str], bloc_id: int, version_base: int,
         proposition_id: int) -> str:
    """The unified diff of the text (or caption) from the base version to the
    proposal; empty if they are equal."""
    lines = difflib.unified_diff(
        (avant or "").splitlines(keepends=True), (apres or "").splitlines(keepends=True),
        fromfile=f"bloc #{bloc_id} v{version_base}", tofile=f"proposition #{proposition_id}")
    return "".join(l if l.endswith("\n") else l + "\n" for l in lines)


def _read(thread_id: int, proposition_id: int) -> str:
    return f" — agora proposition lire {thread_id} {proposition_id}"


def line_proposal(who: str, operation: str, bloc_id: int, proposition_id: int, thread_id: int,
                      subject: str) -> str:
    """For the author of the block: someone proposes to change it."""
    what = "une modification" if operation == EDIT else "l'archivage"
    return ariane_line(f"{who} propose {what} de ton bloc #{bloc_id}, fil", thread_id, subject,
                       _read(thread_id, proposition_id))


def line_decision(who: str, etat: str, bloc_id: int, proposition_id: int, thread_id: int,
                   subject: str) -> str:
    """For the author of the proposal: accepted or refused."""
    verb = "accepté" if etat == ACCEPTED else "refusé"
    return ariane_line(f"{who} a {verb} ta proposition #{proposition_id} sur le bloc "
                       f"#{bloc_id}, fil", thread_id, subject, _read(thread_id, proposition_id))


def line_correction(who: str, operation: str, bloc_id: int, thread_id: int, subject: str) -> str:
    """For the author of the block: the human corrected (or archived) it right
    away."""
    verb = "corrigé" if operation == EDIT else "archivé"
    return ariane_line(f"{who} a {verb} ton bloc #{bloc_id}, fil", thread_id, subject,
                       f" — agora bloc lire {thread_id} {bloc_id} --versions")
