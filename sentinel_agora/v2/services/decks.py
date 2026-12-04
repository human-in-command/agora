"""Working documents made of blocks: open a document in a thread, add, edit, move,
archive its blocks, read them. The rules are in `domain/decks.py`, the tables
in `db/decks.py`.

Admission is that of a deposit (`documents.decider_depot`): a participant,
thread neither archived nor closed. Opening writes a line in the thread (event
`document`, "Document de travail « … » ouvert par …"); the actions on blocks do
not write one (the thread stays short). Secret guard on the title, text,
caption and remarks, with the escape hatch of messages.

The status of a block, set by the human only (`poser_statut`, interface door;
an agent is refused, `refuser_statut`), and remarks on a block (`remarquer`,
human or agent). Both notify the block's author only, through a `signe`
delivery entry (the channel that targets an agent, writing nothing in the
thread): nobody else is woken up.

A global remark (`remarquer_document`) has no block. It notifies the document's
author, through the same successor resolution. The document's list
(`page_remarques`) mixes the two, in order. "Resolved": a remark is resolved
and reopened (`resoudre_remarque`, `domain/resolution.py`), notifying nobody.

A file deposited directly into the document (`deposer_fichier`): same types,
cap, name and guard as an attachment (`services/attachments`), but without a carrier
message; the thread receives a grouped line that wakes nobody
(`domain/events.LIGNES_SANS_LIVRAISON`).

Sections (a `section` block, without status), moving a section with its blocks
(`deplacer(avec_blocs=True)`), restoring an archived block (`restaurer`); the
human arranges and adds sections through the interface. The choices of the
document to decide, set at opening, bound the status and say what goes back to
"to review".

Proposals on another's block (`proposer`), accepted or refused by the block
owner or the human (`accepter`, `refuser`), withdrawn by their author
(`retirer`). The human's correction (`corriger`) applies right away. Each
action notifies one person: the block's author (proposal, correction) or the
proposal's author (decision).
"""

from __future__ import annotations

import json
import secrets
from typing import AsyncIterator, Callable, Optional

from .. import clock
from ..actor import Actor
from ..db import delivery
from ..db import messages as mdb
from ..db import attachments as dpieces
from ..db import handoffs as rdb
from ..db import threads as tdb
from ..db import decks as dbt
from ..domain import anchors as da
from ..domain import document_archive as ad
from ..domain import document_pin as epd
from ..domain import events as ev
from ..domain import launch as dla
from ..domain import attachments as dpr
from ..domain import proposals as dp
from ..domain import replies as drep
from ..domain import resolution as dr
from ..domain import decks as dt
from ..domain.thread_rules import who_signs
from ..domain.thread_row import Thread
from ..domain.participant import Participant
from ..errors import AgoraError, champ_invalide, field
from ..views import identity_prefixed
from . import documents as sdocs
from . import thread_actions
from . import attachments as spieces


# -- views
# ---------------------------------------------------------------------------------


def anchor_view(r: dict) -> dict:
    """The anchor of a remark as set (`ancre`, never rewritten), the version of
    the block at its creation, and its state relative to the current block
    (`domain/anchors.etat`). All None without an anchor.
    """
    ancre = json.loads(r["ancre"]) if r.get("ancre") else None
    return {"ancre": ancre, "ancre_version": r.get("ancre_version") if ancre else None,
            "ancre_etat": da.etat(r.get("ancre_version"), r.get("bloc_version"),
                                  ancre["citation"], r.get("bloc_texte")) if ancre else None}


def resolution_view(r: dict) -> dict:
    """"Resolved": when and by whom (the name signed on the action); None for an
    open remark.
    """
    return {"resolue_le": r.get("resolue_le"), "resolue_par": r.get("resolue_par")}


def remark_view(r: dict) -> dict:
    return {"id": r["id"], "bloc_id": r["bloc_id"], "texte": r["texte"],
            "par": identity_prefixed(r, "par", r["par_session"]), "le": r["le"],
            "secret_like": json.loads(r["secret_like"]) if r["secret_like"] else [],
            **anchor_view(r), **resolution_view(r)}


def remark_thread_view(r: dict) -> dict:
    """A remark in the single list of the document. `bloc` is the block id, or
    None if the remark is global. No replies: a remark has none.
    """
    return {"id": r["id"], "bloc": r["bloc_id"], "texte": r["texte"],
            "auteur": identity_prefixed(r, "par", r["par_session"]),
            "created_at": r["le"], **anchor_view(r), **resolution_view(r)}


def block_view(b: dict, remarks: Optional[list[dict]] = None,
             section: Optional[int] = None, open_ones: Optional[list[int]] = None) -> dict:
    """The shape of a block, complete (text included); `remarques`: its own, in
    the order they came; `section`: the id of the live section that contains
    it, None outside a section. A section additionally carries its `titre` and
    `description`. `ouvertes`: the ids of its open proposals.
    """
    piece = None
    if b["piece_id"] is not None:
        piece = {"id": b["piece_id"], "nom": b.get("piece_nom"), "type": b.get("piece_type"),
                 "taille": b.get("piece_taille"), "supprimee": b.get("piece_supprimee_le") is not None}
    title_text = description = None
    if b["type"] == dt.TYPE_SECTION:
        title_text, description = dt.split_section(b["contenu"])
    return {
        "id": b["id"], "document_id": b["document_id"], "thread_id": b["thread_id"],
        "position": b["position"], "type": b["type"], "contenu": b["contenu"],
        "titre": title_text, "description": description,
        "piece": piece, "legende": b["legende"], "version": b["version"],
        "section": section, "statut": b["statut"],
        "auteur": identity_prefixed(b, "author", b["created_session"]),
        "proprietaire": identity_prefixed(b, "owner"),
        "modifie_par": identity_prefixed(b, "updated_by", b["updated_session"]),
        "cree_le": b["created_at"], "modifie_le": b["updated_at"],
        "archive": b["archived_at"] is not None, "archive_le": b["archived_at"],
        "secret_like": json.loads(b["secret_like"]) if b["secret_like"] else [],
        "remarques": [remark_view(r) for r in remarks or []],
        "propositions_ouvertes": list(open_ones or []),
    }


def document_rendered(d: dict) -> dict:
    """The shape of a working document, without its blocks."""
    return {
        "id": d["id"], "thread_id": d["thread_id"], "title": d["title"],
        "proprietaire": identity_prefixed(d, "owner", d["created_session"]),
        "created_at": d["created_at"], "nb_blocs": d["blocs_vivants"],
        "modifie_le": d["bloc_modifie_le"] or d["created_at"],
        # The archive of the whole document (`archive_le`), not `archived_at`
        # (planned column, not written).
        "archive": d.get("archive_le") is not None, "archive_le": d.get("archive_le"),
        "archive_par": d.get("archive_par"),
        # The shared pin of the document or review deck in the thread.
        "epingle": d.get("epingle_le") is not None, "epingle_le": d.get("epingle_le"),
        "epingle_par": d.get("epingle_par"),
        # `lire` (merged Markdown, or deposit) or `trancher`.
        "nature": d.get("nature"),
        # Who it is for, `humain` or `agents` (a note between agents).
        "destinataire": d.get("destinataire"),
        # Its choices, the default ones if it set none.
        "choix": dt.choice_of_document(d.get("nature"), d.get("choix")),
        # The live blocks still to review (`avec_a_voir`).
        "a_voir": d.get("a_voir"),
    }


async def with_to_see(db, docs: list[dict]) -> list[dict]:
    """Sets `a_voir` on each document, in a single query for all
    (`domain/decks.compter_a_voir`), whatever its nature.
    """
    n = dt.count_to_see(await dbt.blocks_to_see(db, [d["id"] for d in docs]))
    return [dict(d, a_voir=n.get(d["id"], 0)) for d in docs]


async def with_remarks(db, thread_id: int, docs: list[dict]) -> list[dict]:
    """Sets `remarques` on each document: the count of the thread's messages that
    look at it, chained replies included, computed in SQL
    (`db.messages.compter_regards`, the exact rule of what the front end
    counted by re-reading the thread page by page). A document without a linked
    Markdown deposit is looked at by nothing in the thread: 0.
    """
    linked_ones = await dbt.linked_views(db, [d["id"] for d in docs])
    n = await mdb.count_viewings(db, thread_id, linked_ones.values())
    return [dict(d, **{"remarques": n.get(linked_ones.get(d["id"]), 0)}) for d in docs]


def version_view(v: dict) -> dict:
    return {"version": v["version"], "geste": v["geste"], "contenu": v["contenu"],
            "piece_id": v["piece_id"], "legende": v["legende"], "position": v["position"],
            "archive": bool(v["archive"]), "statut": v["statut"],
            "par": identity_prefixed(v, "par", v["par_session"]),
            "le": v["le"], "proposition": v.get("proposition_id")}


def proposal_view(p: dict, base: Optional[dict] = None) -> dict:
    """The shape of a proposal. `perimee`: open on a version of the block that is
    no longer current. `base` (the block at `version_base`): the full read,
    with what is proposed and its unified `diff` (None for an archiving).
    """
    vue = {
        "id": p["id"], "bloc": p["bloc_id"], "document_id": p["document_id"],
        "thread_id": p["thread_id"], "geste": p["geste"],
        "auteur": identity_prefixed(p, "par", p["par_session"]), "motif": p["motif"],
        "version_base": p["version_base"], "version_bloc": p["bloc_version"],
        "perimee": dp.is_stale(p, p["bloc_version"]), "etat": p["etat"], "le": p["le"],
        "decide_par": identity_prefixed(p, "decide", p["decide_session"]),
        "decide_le": p["decide_le"], "raison": p["raison"],
        "version_resultat": p["version_resultat"],
        "secret_like": json.loads(p["secret_like"]) if p["secret_like"] else [],
    }
    if base is not None:
        field_name = "legende" if p["bloc_type"] == "piece" else "contenu"
        vue["contenu"], vue["legende"] = p["contenu"], p["legende"]
        vue["diff"] = None if p["geste"] == dp.ARCHIVING else dp.diff(
            base.get(field_name), p[field_name], p["bloc_id"], p["version_base"], p["id"])
    return vue


# -- reading
# ---------------------------------------------------------------------------------


async def get_document(db, thread_id: int, document_id: int,
                           since: Optional[str] = None) -> dict:
    """`depuis`: `domain/participant.lit_depuis` of the reader."""
    d = await dbt.document(db, thread_id, document_id, since)
    if d is None:
        raise AgoraError(
            404, "inconnu", why=f"No deck {document_id} in thread {thread_id}.",
            what_to_do=f"List the thread's decks: agora deck list {thread_id}.",
            resource="document_travail", id=document_id)
    return d


async def get_block(db, thread_id: int, bloc_id: int, since: Optional[str] = None) -> dict:
    b = await dbt.block(db, thread_id, bloc_id, since)
    if b is None:
        raise AgoraError(
            404, "inconnu", why=f"No block {bloc_id} in thread {thread_id}.",
            what_to_do=f"Read the deck to see its blocks: "
                       f"agora deck read {thread_id} <n>.",
            resource="bloc", id=bloc_id)
    return b


async def page_documents(db, thread_id: int, after: Optional[int], limit: int,
                         without_archives: bool = False, since: Optional[str] = None):
    rows, total, more = await dbt.page_documents(db, thread_id, after, limit, without_archives,
                                                 since)
    nxt = str(rows[-1]["id"]) if more and rows else None
    human = await sdocs.human_name(db, thread_id)
    docs = await with_remarks(db, thread_id, await with_to_see(db, rows))
    return [dict(d, destinataire_humain=human) for d in docs], total, more, nxt


async def read_one(db, thread_id: int, document_id: int, archives: bool,
               section: Optional[int] = None, since: Optional[str] = None) -> dict:
    """The document and its blocks in order; `rang`: the place among the returned
    blocks (positions also count the archived ones). `section`: that section
    and its blocks only (422 if it is not a live section of the document).
    `remarques_globales`: those of the document, without a block, apart from
    those of each block.
    """
    d = await get_document(db, thread_id, document_id, since)
    out = document_rendered((await with_to_see(db, [d]))[0])
    out["remarques_globales"] = [remark_view(r) for r in await dbt.remarks_globales(db, d["id"])]
    ordre = await dbt.order_types(db, d["id"])
    sections = dt.sections_of_blocks(ordre)
    rows = await dbt.blocks(db, d["id"], archives)
    if section is not None:
        guard = set(dt.blocks_of_section(ordre, section))
        rows = [b for b in rows if b["id"] in guard]
    ids = [b["id"] for b in rows]
    rq = await dbt.remarks(db, ids)
    po = await dbt.open_ones(db, ids)
    out["blocs"] = [dict(block_view(b, rq.get(b["id"]), sections.get(b["id"]), po.get(b["id"])),
                         **{"rang": i})
                    for i, b in enumerate(rows, 1)]
    out["propositions_ouvertes"] = sum(len(v) for v in po.values())
    return out


async def with_feedback(db, thread_id: int, out: dict) -> dict:
    """The view of an already decided review deck carries `retour`: the date of
    the last feedback sent and the blocks new or modified since.
    """
    feedback = await _settled_feedback(db, thread_id, out)
    if feedback is None:
        return out
    return {**out, "retour": {"le": feedback,
                              "nouveaux": await dbt.blocks_since(db, out["id"], feedback)}}


async def _settled_feedback(db, thread_id: int, d: dict) -> Optional[str]:
    """The date of the human's last feedback on a review deck to decide; None for
    a document to read.
    """
    if d.get("nature") != dt.NATURE_SETTLE:
        return None
    return await dbt.feedback_human(db, thread_id, d["id"])


# The memory of the "already decided" pre-flights: sending the same command
# again counts as confirmation (a client without `--confirmer`).
_SETTLED_PREFLIGHTS = dla.PreflightBrief()


async def _settled_preflight(db, acteur: Actor, thread_id: int, d: dict, addition: list,
                          confirmer: bool) -> None:
    """An agent that adds to an already decided review deck is warned (409), then
    passes with `confirmer` or by sending the same `ajout` again.
    """
    if acteur.is_human or confirmer:
        return
    feedback = await _settled_feedback(db, thread_id, d)
    if feedback is None:
        return
    item_key = (acteur.agent_id, acteur.session_id, d["id"])
    if _SETTLED_PREFLIGHTS.already_warned_or_record(item_key, json.dumps(addition), clock.now_dt()):
        return
    raise dt.refusal_already_settled(thread_id, d["id"], feedback)


async def read_block(db, thread_id: int, bloc_id: int, since: Optional[str] = None) -> dict:
    """The block with its remarks (they are read with it), its section and its
    open proposals.
    """
    b = await get_block(db, thread_id, bloc_id, since)
    sections = dt.sections_of_blocks(await dbt.order_types(db, b["document_id"]))
    return block_view(b, (await dbt.remarks(db, [b["id"]]))[b["id"]], sections.get(b["id"]),
                    (await dbt.open_ones(db, [b["id"]])).get(b["id"]))


async def history(db, thread_id: int, bloc_id: int, since: Optional[str] = None) -> dict:
    b = await read_block(db, thread_id, bloc_id, since)
    return {"bloc": b, "versions": [version_view(v) for v in await dbt.versions(db, b["id"])]}


# -- writing
# -------------------------------------------------------------------------------


async def _admit(db, acteur: Actor, t: Thread, me: Optional[Participant]) -> None:
    sdocs.decide_repository(acteur, await thread_actions.kinds_of(db, t, me, acteur), t)


async def _admit_or_open(db, acteur: Actor, t: Thread, me: Optional[Participant]) -> None:
    """The human writes on any open thread; an agent, if it participates in it."""
    if acteur.is_human:
        _open(t)
    else:
        await _admit(db, acteur, t, me)


def _guard(config, acteur: Actor, tid: int, field_names: dict, allow_secret_like: bool) -> list[str]:
    """No effect any more: no more secret guard, no covered pattern.
    `allow_secret_like` is accepted and ignored.
    """
    return []


async def open_up(db, config, acteur: Actor, t: Thread, me: Optional[Participant], title_text: str,
                 allow_secret_like: bool, nature: Optional[str] = None,
                 choix: Optional[list] = None, affichage: Optional[str] = None,
                 destinataire: Optional[str] = None,
                 epingle: bool = False) -> tuple[int, dict]:
    """Opens an empty working document in the thread, `trancher` by default (or
    `lire`), with its choices (absent: the default ones); returns its id and
    the choice of recipient (`sdocs.choisir_destinataire`: `trancher` is always
    for the human, 422 `champ_invalide` if the caller says `agents`).
    `affichage`: that of the thread line, already resolved.
    """
    await _admit(db, acteur, t, me)
    title_text = dt.clean_title(title_text)
    nature = dt.validate_nature(nature)
    dest = await sdocs.choose_recipient(db, t, nature, destinataire)
    choix = dt.validate_choice(choix, nature)
    _guard(config, acteur, t.id, {"title": title_text,
                                  "choix": " ".join(c["libelle"] for c in choix or [])},
           allow_secret_like)
    data = {"par": "agent", "qui": acteur.handle, "titre": title_text, "travail": True,
            "nature": nature}
    now = clock.now()
    pinner = who_signs(acteur, t) if epingle else None
    doc_id, _mid = await dbt.create_document(
        db, t.id, title_text, acteur.agent_id, acteur.session_id,
        ev.texte("document", data), now, data,
        nature, choix=choix, affichage=affichage,
        destinataire=dest["destinataire"],
        pinned_at=now if epingle else None, pinned_by=pinner)
    return doc_id, dest


async def _set_archive(db, acteur: Actor, t: Thread, me: Optional[Participant],
                         document_id: int, operation: str, fini: bool = False) -> list[str]:
    """Archives or restores the whole document. Already in the target state:
    nothing. `fini` (the human's "I'm done", an archiving): the thread line
    says "has finished with", and the author of the review deck and those of
    its blocks are notified by delivery (the line itself stays silent). Returns
    the notified handles.
    """
    await sdocs.admit_archive(db, acteur, t, me)
    d = await get_document(db, t.id, document_id)
    if ad.issue(operation, d.get("archive_le")) != "ecrire":
        return []
    fini = fini and acteur.is_human and operation == ad.ARCHIVE
    now = clock.now()
    who = who_signs(acteur, t)
    data = ad.payload(by="humain" if acteur.is_human else "agent", who=who or "",
                      title_text=d["title"], document_id=document_id, operation=operation, decks=True,
                      fini=fini)
    await dbt.set_archive(
        db, t.id, document_id, now if operation == ad.ARCHIVE else None,
        who if operation == ad.ARCHIVE else None, ev.texte("document", data), now,
        acteur.agent_id, acteur.session_id, data)
    if not fini:
        return []
    return await _warn_end(db, acteur, t, d)


async def _warn_end(db, who: Actor, t: Thread, d: dict) -> list[str]:
    """The delivery signal of "I'm done", with the count of decisions (nothing for
    a review deck to read), to the review deck's author then to each author of
    a live block, once per agent (`domain/decks.a_prevenir_fin`); the human
    themselves is not (`qui_reveiller`).
    """
    blocks = await dbt.blocks(db, d["id"], False)
    tally = (None if d.get("nature") == dt.NATURE_READ
                else dt.decision_tally(blocks, _choice(d)))
    warned_ones = []
    for c in dt.to_warn_of_end(d, blocks):
        h = await _warn(
            db, who, t, c["agent"], c["session"], c["source"], c["prefixe"],
            lambda nom: dt.line_fini(nom, d["id"], d["title"], t.id, t.subject or "",
                                      tally))
        if h:
            warned_ones.append(h)
    return warned_ones


async def warn_end(db, who: Actor, t: Thread, d: dict) -> list[str]:
    """The signal of "I have decided" (that of "I'm done"), for
    `services/deck_reading.terminer`.
    """
    return await _warn_end(db, who, t, d)


async def warn_author_document(db, who: Actor, t: Thread, d: dict, line) -> Optional[str]:
    """Notifies the document's author only (the grouped signal of filing), through
    the same successor resolution.
    """
    return await _warn(db, who, t, d["owner_agent"], d["created_session"], d, "owner",
                           line)


async def reclassify(db, who: Actor, t: Thread, document_id: int,
                    destinataire: Optional[str]) -> Optional[str]:
    """The human files the document or review deck as `humain` or `agents` (a note
    between agents). A review deck to decide stays for them (422
    `champ_invalide`). If the value changes, the author receives a one-line
    delivery signal ("<name> a classé « … » en note"); the thread writes
    nothing. Returns the notified handle, None if the value does not change or
    if there is nobody to notify.
    """
    d = await get_document(db, t.id, document_id)
    target = dt.check_reclassification(d.get("nature"), destinataire)
    if not await dbt.set_recipient(db, t.id, document_id, target):
        return None
    return await _warn(
        db, who, t, d["owner_agent"], d["created_session"], d, "owner",
        lambda nom: dt.line_reclasse(nom, d["title"], target, d["id"], t.id, t.subject or ""))


async def archive_one_document(db, acteur: Actor, t: Thread, me: Optional[Participant],
                            document_id: int, fini: bool = False) -> list[str]:
    """Archives the working document. The blocks stay. `fini`, the human's "I'm
    done"; returns the notified handles (empty without `fini`).
    """
    return await _set_archive(db, acteur, t, me, document_id, ad.ARCHIVE, fini)


async def restore_document(db, acteur: Actor, t: Thread, me: Optional[Participant],
                             document_id: int) -> None:
    """Restores the working document."""
    await _set_archive(db, acteur, t, me, document_id, ad.RESTORE)


async def _set_pin(db, acteur: Actor, t: Thread, me: Optional[Participant],
                         document_id: int, operation: str) -> None:
    """Pins or unpins the live working document."""
    await sdocs.admit_archive(db, acteur, t, me)
    d = await get_document(db, t.id, document_id)
    if operation == epd.PIN:
        epd.reject_si_archive(t.id, document_id, d.get("archive_le"), decks=True)
    if epd.issue(operation, d.get("epingle_le")) != "ecrire":
        return
    now = clock.now()
    who = who_signs(acteur, t)
    data = epd.payload(by="humain" if acteur.is_human else "agent", who=who or "",
                       title_text=d["title"], document_id=document_id, operation=operation, decks=True)
    await dbt.set_pin(
        db, t.id, document_id, now if operation == epd.PIN else None,
        who if operation == epd.PIN else None, ev.texte("document", data), now,
        acteur.agent_id, acteur.session_id, data)


async def pin_document(db, acteur: Actor, t: Thread, me: Optional[Participant],
                            document_id: int) -> None:
    """Pins the review deck or working document."""
    await _set_pin(db, acteur, t, me, document_id, epd.PIN)


async def unpin_document(db, acteur: Actor, t: Thread, me: Optional[Participant],
                               document_id: int) -> None:
    """Removes the pin of the review deck or working document."""
    await _set_pin(db, acteur, t, me, document_id, epd.UNPIN)


def _freeze(d: dict) -> None:
    """An archived working document no longer accepts writes."""
    ad.reject_write(d)


async def add_to(db, config, acteur: Actor, t: Thread, me: Optional[Participant],
                  document_id: int, type_: str, contenu: Optional[str], piece: Optional[int],
                  legende: Optional[str], apres: Optional[int], allow_secret_like: bool,
                  confirmer: bool = False) -> int:
    """Adds a block to the document (any participant; the human, through the
    interface, a section); returns its id.
    """
    await _admit_or_open(db, acteur, t, me)
    d = await get_document(db, t.id, document_id)
    _freeze(d)
    field_names = dt.validate_addition(type_, contenu, piece, legende)
    if field_names["piece_id"] is not None:
        p = await dpieces.get(db, field_names["piece_id"])
        if p is None or p["thread_id"] != t.id or p["message_deleted_at"] is not None:
            raise champ_invalide(
                why=f"piece: no readable attachment {field_names['piece_id']} in thread {t.id}",
                what_to_do=f"Attach the file to the thread (agora attach {t.id} <path>), then "
                           "pass the returned attachment number.",
                fields=field("piece", "unknown in this thread, or deleted"))
    reasons = _guard(config, acteur, t.id, {"contenu": field_names["contenu"],
                                           "legende": field_names["legende"]}, allow_secret_like)
    await _settled_preflight(db, acteur, t.id, d, [type_, contenu, piece, legende, apres],
                          confirmer)
    return await dbt.add_to(db, d["id"], t.id, field_names, apres, acteur.agent_id,
                             acteur.session_id, reasons, clock.now())


async def _remarks_of(db, bloc_id: int) -> list[dict]:
    """The block's remarks, read before the write: the 409 returns them with the
    current state (it used to return them empty).
    """
    return (await dbt.remarks(db, [bloc_id])).get(bloc_id, [])


def _check(acteur: Actor, version: int, droit,
              remarks: Optional[list[dict]] = None) -> Callable[[dict], None]:
    """The check done INSIDE the write transaction, on the re-read block: right,
    archived, expected version (409 with the current state and the block's
    remarks).
    """
    def check(row: dict) -> None:
        droit(row)
        dt.reject_si_archive(row)
        vue = block_view(row, remarks)
        who = (vue["modifie_par"] or {}).get("handle")
        dt.check_version(dict(row, updated_by_name=who), version, vue)
    return check


def _owner(acteur: Actor, operation: str):
    def droit(row: dict) -> None:
        if not dt.can_write(acteur.agent_id, row["owner_agent"]):
            raise dt.refusal_not_owner(row, operation)
    return droit


async def edit(db, config, acteur: Actor, t: Thread, me: Optional[Participant], bloc_id: int,
                   version: int, contenu: Optional[str], legende: Optional[str],
                   allow_secret_like: bool) -> None:
    """Replaces the text (text block or section) or the caption (attachment block,
    or the attachment of a section that carries one).
    """
    await _admit(db, acteur, t, me)
    b = await get_block(db, t.id, bloc_id)
    d = await get_document(db, t.id, b["document_id"])
    _freeze(d)
    changes = dt.validate_edit(b["type"], contenu, legende, b["piece_id"])
    reasons = _guard(config, acteur, t.id, changes, allow_secret_like)
    await dbt.edit(db, t.id, bloc_id, _check(acteur, version, _owner(acteur, "modifier"),
                                                         await _remarks_of(db, bloc_id)),
                       changes, acteur.agent_id, acteur.session_id, reasons, clock.now(),
                       dt.resumptions(_choice(d)))


def _choice(d: dict) -> list[dict]:
    return dt.choice_of_document(d.get("nature"), d.get("choix"))


async def move(db, acteur: Actor, t: Thread, me: Optional[Participant], bloc_id: int,
                   version: int, apres: int, avec_blocs: bool = False) -> None:
    """Places the block after another (0: at the head). `avec_blocs`: a section
    and its blocks, by the document owner. The human (through the interface)
    arranges everything.
    """
    await _admit_or_open(db, acteur, t, me)
    b = await get_block(db, t.id, bloc_id)
    d = await get_document(db, t.id, b["document_id"])
    _freeze(d)
    if avec_blocs and b["type"] != dt.TYPE_SECTION:
        raise champ_invalide(
            why=f"avec_blocs: block {bloc_id} is not a section",
            what_to_do="Move this block alone (without --with-blocks); only a section moves "
                       "its blocks along.",
            fields=field("avec_blocs", "block is not a section"))

    def droit(row: dict) -> None:
        if acteur.is_human:
            return
        if avec_blocs:
            if not dt.can_file_section(acteur.agent_id, d["owner_agent"]):
                raise dt.refusal_file_section(row)
        elif not dt.can_move(acteur.agent_id, owner_block=row["owner_agent"],
                                  owner_doc=d["owner_agent"]):
            raise dt.refusal_not_owner(row, "deplacer")
    remarks = await _remarks_of(db, bloc_id)
    await dbt.move(db, t.id, bloc_id, _check(acteur, version, droit, remarks), apres,
                       acteur.agent_id, acteur.session_id, clock.now(), avec_blocs)


async def restore(db, acteur: Actor, t: Thread, me: Optional[Participant], bloc_id: int,
                    version: int) -> None:
    """Brings an archived block back to life, in its place: its owner. Already
    live: nothing changes (nor the version).
    """
    await _admit(db, acteur, t, me)
    b = await get_block(db, t.id, bloc_id)
    _freeze(await get_document(db, t.id, b["document_id"]))
    droit = _owner(acteur, "restaurer")
    if b["archived_at"] is None:
        droit(b)
        return
    remarks = await _remarks_of(db, bloc_id)

    def check(row: dict) -> None:
        droit(row)
        vue = block_view(row, remarks)
        who = (vue["modifie_par"] or {}).get("handle")
        dt.check_version(dict(row, updated_by_name=who), version, vue)
    await dbt.restore(db, t.id, bloc_id, check, acteur.agent_id, acteur.session_id,
                        clock.now())


async def archiver(db, acteur: Actor, t: Thread, me: Optional[Participant], bloc_id: int,
                   version: int) -> None:
    """Archives the block (nothing is erased)."""
    await _admit(db, acteur, t, me)
    b = await get_block(db, t.id, bloc_id)
    _freeze(await get_document(db, t.id, b["document_id"]))
    await dbt.archiver(db, t.id, bloc_id, _check(acteur, version, _owner(acteur, "archiver"),
                                                    await _remarks_of(db, bloc_id)),
                       acteur.agent_id, acteur.session_id, clock.now())


# -- status and remarks
# ----------------------------------------------------------


def reject_status(t: Thread, bloc_id: int) -> None:
    """An agent does not set a status: only the human decides it."""
    raise dt.refusal_reserved_status(t.id, bloc_id)


def _open(t: Thread) -> None:
    """The human writes on a block of a thread neither archived nor closed (same
    refusals as a deposit).
    """
    thread_actions.refuse_if_archived(t)
    if t.is_ferme:
        raise sdocs.closed(t)


async def _warn(db, who: Actor, t: Thread, author: int, session_author: Optional[int],
                    row: dict, prefix: str, line) -> Optional[str]:
    """Notifies `auteur` only: a `signe` delivery entry, signed by `qui`.
    `ligne(name)` composes the line with the name of `qui` as the author sees
    it. Returns the notified handle, None if nobody is (it is the one
    performing the action, or it has left the thread).

    The completed handoff chain (`rdb.chaine_faite`) starts from
    `session_auteur`. The wake-up goes to its last live session if it
    participates in the thread, or if the agent participates in it as a whole
    (`qui_reveiller`).
    """
    lines = [p.session_id for p in await tdb.participant_rows(db, t.id, author)]
    string = await rdb.done_chain(db, session_author)
    dest = dt.whom_to_wake(author, session_author, who.agent_id, lines, string)
    if dest is None:
        return None
    if who.is_human:
        nom = who.signataire
    else:
        nom = await delivery.agent_seen_by(db, who.agent_id,
                                          await delivery.owner_of(db, author))
    ids = await delivery.emit(db, [dest], t.id, "signe", line(nom), who.agent_id, clock.now())
    if not ids:
        return None
    return (identity_prefixed(row, prefix, session_author) or {}).get("handle")


async def _warn_author(db, who: Actor, t: Thread, block: dict, line) -> Optional[str]:
    """Notifies the block's author only."""
    return await _warn(db, who, t, block["created_by"], block["created_session"],
                           block, "author", line)


def _line_block(who: Actor, d: dict, b: dict, event: str, **extra_items) -> Optional[dict]:
    """The values of the thread line that says the human's feedback on a block:
    `{event, data, texte}`, the text derived from the event
    (`domain/events.texte`): `{qui, titre, document, bloc, extrait}`, plus
    `statut` and `libelle` for a decision. None outside the human: agents'
    remarks say no line. An already closed thread wants none (`ligne_permise`,
    the write alone silences it).
    """
    if not who.is_human:
        return None
    data = {"par": "humain", "qui": who.signataire, "titre": d["title"],
            "document": d["id"], "bloc": b["id"], "extrait": dt.block_excerpt(b), **extra_items}
    return {"event": event, "data": data, "texte": ev.texte(event, data)}


def _line_document(who: Actor, d: dict, event: str) -> Optional[dict]:
    """The values of the thread line that says the human's remark on a whole
    document: `{event, data, texte}`: `{qui, titre, document}`. None outside
    the human, as for a block; an already closed thread wants none
    (`ligne_permise`, the write alone silences it).
    """
    if not who.is_human:
        return None
    data = {"par": "humain", "qui": who.signataire, "titre": d["title"],
            "document": d["id"]}
    return {"event": event, "data": data, "texte": ev.texte(event, data)}


async def set_status(db, who: Actor, t: Thread, bloc_id: int, version: int,
                       statut: str, *, silencieux: bool = False) -> Optional[str]:
    """The human (`qui`, their human row) decides the status of the block:
    expected version, block neither archived nor unknown; one more version
    (action `statut`), and the block's author is notified. The same status, on
    the current version, changes nothing (no version, no wake-up). Returns the
    handle of the notified author, or None. A section has no status (422
    `sans_statut`); `statut` is `a_voir` or one of the document's choices. The
    decision says a silent line in the thread (`bloc_statut`, the human only):
    it wakes nobody beyond the author's delivery line. `silencieux` (the calm
    pass of the interface) writes no individual line and does not wake the
    agent on every click: the single recap goes out on exit.
    """
    _open(t)
    b = await get_block(db, t.id, bloc_id)
    d = await get_document(db, t.id, b["document_id"])
    _freeze(d)
    if b["type"] == dt.TYPE_SECTION:
        raise dt.refusal_without_status(t.id, bloc_id)
    choix = _choice(d)
    statut = dt.validate_status(statut, choix)

    def droit(row: dict) -> None:
        if not who.is_human:
            raise dt.refusal_reserved_status(t.id, bloc_id)
    if b["statut"] == statut and b["version"] == version and not b["archived_at"]:
        return None
    remarks = await _remarks_of(db, bloc_id)
    line = (None if silencieux
             else _line_block(who, d, b, "bloc_statut",
                              libelle=dt.label_status(statut, choix), statut=statut))
    await dbt.set_status(db, t.id, bloc_id, _check(who, version, droit, remarks), statut,
                           who.agent_id, clock.now(), line=line)
    if silencieux:
        return None
    return await _warn_author(
        db, who, t, b,
        lambda nom: dt.line_status(nom, bloc_id, statut, t.id, t.subject or "", choix))


async def remark_on(db, config, who: Actor, t: Thread, me: Optional[Participant], bloc_id: int,
                    texte: str, allow_secret_like: bool,
                    ancre: Optional[dict] = None,
                    repond: Optional[int] = None,
                    *, silencieux: bool = False,
                    auto_resume: bool = False) -> tuple[dict, Optional[str], dict]:
    """A remark on the block, from the human (`qui.est_humain`) or a participating
    agent; the block does not change. An archived block receives no more.
    `ancre`: `{citation, avant, apres}`, the targeted passage as rendered, kept
    with the current version of the block; never refused for not being found in
    the source. Notifies the block's author only. The human's remark says a
    silent line in the thread (`bloc_remarque`): it wakes nobody beyond the
    author's delivery line. `repond`, the remark of this block it replies to;
    it takes over its anchor (`ancre`, `ancre_version`), without an anchor if
    the target has none; refused with `ancre`, or if the target is not of this
    block (`domain/replies`). An agent's remark without an anchor on a block
    where the human awaits an answer on their passage: a reminder. `silencieux`
    keeps the remark without waking the agent; `auto_reprise` on a `trancher`
    block still `a_voir` moves its status to the rework choice (`a_refaire` by
    default). Returns (the remark, the handle of the notified author or None,
    the follow-up: `{repond_a, ancre_reprise, rappel, bloc}`).
    """
    if who.is_human:
        _open(t)
    else:
        await _admit(db, who, t, me)
    b = await get_block(db, t.id, bloc_id)
    d = await get_document(db, t.id, b["document_id"])
    _freeze(d)
    dt.reject_si_archive(b)
    anchor_version = None
    if repond is not None:
        if ancre is not None:
            raise drep.quoted_refusal(t.id, bloc_id, repond)
        targeted = await dbt.remark(db, repond)
        if targeted is None or targeted["thread_id"] != t.id:
            raise dr.unknown_refusal(t.id, repond)
        if targeted["bloc_id"] != b["id"]:
            raise drep.other_block_refusal(t.id, bloc_id, repond, targeted["bloc_id"])
        if targeted["ancre"]:
            ancre, anchor_version = json.loads(targeted["ancre"]), targeted["ancre_version"]
    texte = dt.clean_remark(texte)
    if ancre is not None and repond is None:
        ancre = da.validate(ancre.get("citation"), ancre.get("avant"), ancre.get("apres"))
    reminder = None
    if not who.is_human and ancre is None:
        reminder = drep.reminder(t.id, bloc_id, drep.en_attente(await _remarks_of(db, b["id"])))
    reasons = _guard(config, who, t.id, {"texte": texte}, allow_secret_like)
    line = (None if silencieux
             else (_line_block(who, d, b, "bloc_remarque") if who.is_human else None))
    rid = await dbt.add_remark(db, b["document_id"], t.id, texte, who.agent_id,
                                     who.session_id, reasons, clock.now(), bloc_id=b["id"],
                                     ancre=ancre, line=line, anchor_version=anchor_version)
    block_maj = None
    if auto_resume and who.is_human and d.get("nature") == dt.NATURE_SETTLE \
            and b["type"] != dt.TYPE_SECTION and b.get("statut") == dt.STATUS_NEW:
        target_rep = dt.first_choice_resume(_choice(d))
        if target_rep:
            await set_status(db, who, t, b["id"], b["version"], target_rep, silencieux=True)
            block_maj = await read_block(db, t.id, b["id"])
    warned = (None if silencieux
               else await _warn_author(
                   db, who, t, b, lambda nom: dt.line_remark(nom, bloc_id, t.id, t.subject or "")))
    continuation = {"repond_a": repond, "ancre_reprise": repond is not None and ancre is not None,
             "rappel": reminder, **({"bloc": block_maj} if block_maj is not None else {})}
    return remark_view(await dbt.remark(db, rid)), warned, continuation


async def remark_on_document(db, config, who: Actor, t: Thread, me: Optional[Participant],
                             document_id: int, texte: str, allow_secret_like: bool,
                             ancre: Optional[dict] = None,
                             *, silencieux: bool = False) -> tuple[dict, Optional[str]]:
    """A global remark on the document, without a block, from the human or a
    participating agent. An archived document receives no more (409
    `document_archive`); an anchor is refused (422 `champ_invalide`). Notifies
    the document's author only, successor resolution included; nobody if they
    are the one setting it. The human's remark says a silent line in the thread
    (`document_remarque`): it wakes nobody beyond the author's delivery line.
    `silencieux` keeps the remark without waking the agent until the exit
    button. Returns (the remark, the notified handle or None).
    """
    if who.is_human:
        _open(t)
    else:
        await _admit(db, who, t, me)
    d = await get_document(db, t.id, document_id)
    _freeze(d)
    if ancre is not None:
        raise da.refusal_globale()
    texte = dt.clean_remark(texte)
    reasons = _guard(config, who, t.id, {"texte": texte}, allow_secret_like)
    line = None if silencieux else _line_document(who, d, "document_remarque")
    rid = await dbt.add_remark(db, d["id"], t.id, texte, who.agent_id, who.session_id,
                                     reasons, clock.now(), line=line)
    warned = (None if silencieux
               else await _warn(
                   db, who, t, d["owner_agent"], d["created_session"], d, "owner",
                   lambda nom: dt.line_remark_globale(nom, d["id"], t.id, t.subject or "")))
    return remark_thread_view(await dbt.remark(db, rid)), warned


async def resolve_remark(db, who: Actor, t: Thread, me: Optional[Participant],
                            remarque_id: int, operation: str) -> dict:
    """"Resolved": resolves or reopens the remark (`geste`, `domain/resolution`),
    on a thread neither archived nor closed, non-archived document. The human,
    the agent author of the remark, or that of the targeted block (of the
    document, for a global one); otherwise 403 `pas_auteur`. Already in the
    target state: nothing changes (`deja`). Nobody is notified. Returns
    `{remarque, deja}`.
    """
    if who.is_human:
        _open(t)
    else:
        await _admit(db, who, t, me)
    r = await dbt.remark(db, remarque_id)
    if r is None or r["thread_id"] != t.id:
        raise dr.unknown_refusal(t.id, remarque_id)
    d = await get_document(db, t.id, r["document_id"])
    _freeze(d)
    if r["bloc_id"] is None:
        owner_row = d["owner_agent"]
    else:
        owner_row = (await get_block(db, t.id, r["bloc_id"]))["owner_agent"]
    if not dr.can(who.is_human, who.agent_id, r["par_agent"], owner_row):
        raise dr.not_author_refusal(t.id, remarque_id, operation)
    written = False
    if not dr.already(operation, r.get("resolue_le")):
        resolve = operation == dr.RESOLVE
        written = await dbt.set_resolution(db, remarque_id, clock.now() if resolve else None,
                                           who_signs(who, t) if resolve else None)
        r = await dbt.remark(db, remarque_id)
    return {"remarque": remark_thread_view(r), "deja": not written}


async def page_remarks(db, thread_id: int, document_id: int, after: Optional[int], limit: int,
                         since: Optional[str] = None):
    """The document's remarks, global and block ones, in chronological order. 404
    if the document is not in the thread.
    """
    d = await get_document(db, thread_id, document_id, since)
    rows, total, more = await dbt.page_remarks(db, d["id"], thread_id, after, limit)
    nxt = str(rows[-1]["id"]) if more and rows else None
    return rows, total, more, nxt


# -- file deposited into the document ---------------------------------------


async def deposit_file(db, config, who: Actor, t: Thread, me: Optional[Participant],
                          document_id: int, stream: AsyncIterator[bytes],
                          name_raw: Optional[str], type_declared: Optional[str],
                          legende: Optional[str], apres: Optional[int],
                          allow_secret_like: bool, confirmer: bool = False) -> dict:
    """Deposits a file into the document: an attachment without a carrier message,
    its `piece` block ("to review", version 1), and the grouped thread line.
    `qui`: a participating session (admission of a deposit), or the interface
    human (thread neither archived nor closed). Everything that is refused
    without the file (admission, document, caption and its guard) is refused
    before reading the body. Returns `{bloc, ligne: {id, regroupee}}`.
    """
    if who.is_human:
        _open(t)
    else:
        await _admit(db, who, t, me)
    d = await get_document(db, t.id, document_id)
    _freeze(d)
    legende = dt.validate_caption(legende)
    reasons = _guard(config, who, t.id, {"legende": legende}, allow_secret_like)
    await _settled_preflight(db, who, t.id, d, ["fichier", name_raw, legende, apres], confirmer)
    dossier = spieces.dossier(config)
    received_one = dossier / f"{spieces.PREFIX_RECEIVED}{secrets.token_hex(8)}"
    try:
        taille, sha, start = await spieces.receive(stream, received_one, getattr(config, "pieces").taille_max)
        dpr.check_taille(taille, getattr(config, "pieces").taille_max)
        type_ = dpr.check_type(start, type_declared)
        nom = dpr.clean_name(name_raw, type_)
        now = clock.now()
        by = "humain" if who.is_human else "agent"

        def line(last: Optional[dict], bloc_id: int):
            group_up = dt.can_group(last, agent_id=who.agent_id, document_id=d["id"],
                                          now=now, window_s=getattr(config, "pieces").regroupement_s)
            avant = json.loads(last["event_data"]) if group_up else None
            value_list = dt.file_addition_data(avant, by=by, who=who.signataire,
                                               title_text=d["title"], document_id=d["id"],
                                               bloc_id=bloc_id, now=now)
            return value_list, ev.texte("document", value_list), group_up
        done = await dbt.deposit_file(
            db, d["id"], t.id, {"nom": nom, "type": type_, "taille": taille, "sha256": sha},
            received_one, dossier, legende, apres, who.agent_id, who.session_id, reasons, now, line)
    finally:
        try:
            received_one.unlink()
        except FileNotFoundError:
            pass
    return {"bloc": await read_block(db, t.id, done["bloc_id"]),
            "ligne": {"id": done["ligne_id"], "regroupee": done["regroupee"]}}


# -- proposals
# -----------------------------------------------------------------


async def get_proposal(db, thread_id: int, proposition_id: int,
                              since: Optional[str] = None) -> dict:
    p = await dbt.proposal(db, thread_id, proposition_id, since)
    if p is None:
        raise AgoraError(
            404, "inconnu",
            why=f"No proposal {proposition_id} in thread {thread_id}.",
            what_to_do=f"Read a block's proposals with agora block read {thread_id} <block> "
                       "(agora deck read shows the count per block).",
            resource="proposition", id=proposition_id)
    return p


async def read_proposal(db, thread_id: int, proposition_id: int,
                           since: Optional[str] = None) -> dict:
    """The proposal, with what it proposes and its diff against the version of the
    block it read.
    """
    p = await get_proposal(db, thread_id, proposition_id, since)
    return proposal_view(p, await dbt.version_of(db, p["bloc_id"], p["version_base"]) or {})


async def page_proposals(db, thread_id: int, document_id: int, etat: Optional[str],
                            after: Optional[int], limit: int, since: Optional[str] = None):
    """The document's proposals, in order of arrival; `etat`: only those. 404 if
    the document is not in the thread.
    """
    etat = dp.validate_state(etat)
    d = await get_document(db, thread_id, document_id, since)
    rows, total, more = await dbt.page_proposals(db, d["id"], thread_id, etat, after, limit)
    nxt = str(rows[-1]["id"]) if more and rows else None
    return rows, total, more, nxt


async def _prepare_proposal(db, config, who: Actor, t: Thread, b: dict,
                                contenu: Optional[str], legende: Optional[str], archiver: bool,
                                motif: Optional[str],
                                allow_secret_like: bool) -> tuple[dict, Optional[str], list[str], dict]:
    """(fields, reason, covered patterns, document) of a proposal on `b`."""
    d = await get_document(db, t.id, b["document_id"])
    _freeze(d)
    field_names = dp.validate_proposal(b["type"], contenu, legende, archiver, b.get("piece_id"))
    motif = dp.clean_reason(motif)
    reasons = _guard(config, who, t.id, {"contenu": field_names["contenu"],
                                        "legende": field_names["legende"], "motif": motif},
                    allow_secret_like)
    return field_names, motif, reasons, d


async def propose(db, config, who: Actor, t: Thread, me: Optional[Participant], bloc_id: int,
                   version: int, contenu: Optional[str], legende: Optional[str], archiver: bool,
                   motif: Optional[str], allow_secret_like: bool) -> tuple[dict, Optional[str]]:
    """Proposes to edit (`contenu` or `legende`) or to archive another's block, on
    its current version (`version`). Replaces the still open proposal of the
    same proposer on this block. Notifies the block's author. Returns (the
    proposal, the notified handle or None).
    """
    await _admit(db, who, t, me)
    b = await get_block(db, t.id, bloc_id)
    field_names, motif, reasons, _d = await _prepare_proposal(
        db, config, who, t, b, contenu, legende, archiver, motif, allow_secret_like)

    def droit(row: dict) -> None:
        if dt.can_write(who.agent_id, row["owner_agent"]):
            raise dp.refusal_own_block(row)
    pid, _superseded = await dbt.propose(
        db, t.id, bloc_id, _check(who, version, droit, await _remarks_of(db, bloc_id)),
        field_names, motif, who.agent_id, who.session_id, reasons, clock.now())
    warned = await _warn_author(
        db, who, t, b,
        lambda nom: dp.line_proposal(nom, field_names["geste"], bloc_id, pid, t.id, t.subject or ""))
    return proposal_view(await dbt.proposal(db, t.id, pid)), warned


async def correct(db, config, who: Actor, t: Thread, bloc_id: int, version: int,
                   contenu: Optional[str], legende: Optional[str], archiver: bool,
                   motif: Optional[str], allow_secret_like: bool) -> dict:
    """The human corrects (or archives) an agent's block, right away: a proposal
    accepted in the same action, a version of the block that carries it, and
    the block's author notified. Returns `{proposition, bloc, reveille}`.
    """
    _open(t)
    b = await get_block(db, t.id, bloc_id)
    field_names, motif, reasons, d = await _prepare_proposal(
        db, config, who, t, b, contenu, legende, archiver, motif, allow_secret_like)
    pid = await dbt.correct(
        db, t.id, bloc_id,
        _check(who, version, lambda row: None, await _remarks_of(db, bloc_id)),
        field_names, motif, who.agent_id, reasons, clock.now(), dt.resumptions(_choice(d)))
    warned = await _warn_author(
        db, who, t, b,
        lambda nom: dp.line_correction(nom, field_names["geste"], bloc_id, t.id, t.subject or ""))
    return {"proposition": proposal_view(await dbt.proposal(db, t.id, pid)),
            "bloc": await read_block(db, t.id, bloc_id), "reveille": warned}


async def _admit_decider(db, who: Actor, t: Thread, me: Optional[Participant]) -> None:
    if who.is_human:
        _open(t)
    else:
        await _admit(db, who, t, me)


async def _decide(db, who: Actor, t: Thread, proposition_id: int, etat: str, droit,
                   raison: Optional[str] = None) -> dict:
    """The pattern of a decision: re-read the proposal and its block INSIDE the
    transaction, refuse if it is closed, apply `droit(p)`, then (for an
    acceptance) refuse if it is outdated.
    """
    p = await get_proposal(db, t.id, proposition_id)
    d = await get_document(db, t.id, p["document_id"])
    if etat == dp.ACCEPTED:
        _freeze(d)
    remarks = await _remarks_of(db, p["bloc_id"])

    def check(p_: dict, row: dict) -> None:
        dp.reject_si_close(p_)
        droit(p_, row)
        if etat == dp.ACCEPTED and dp.is_stale(p_, row["version"]):
            raise dp.refusal_stale(p_, row["version"], block_view(row, remarks))
    await dbt.decide(db, t.id, proposition_id, check, etat, who.agent_id, who.session_id,
                      clock.now(), raison, dt.resumptions(_choice(d)))
    return p


def _decideur(who: Actor):
    def droit(p: dict, row: dict) -> None:
        if not dp.can_decide(who.agent_id, who.is_human, row["owner_agent"]):
            raise dp.refusal_not_decider(p)
    return droit


async def _warn_proposer(db, who: Actor, t: Thread, p: dict, etat: str) -> Optional[str]:
    return await _warn(
        db, who, t, p["par_agent"], p["par_session"], p, "par",
        lambda nom: dp.line_decision(nom, etat, p["bloc_id"], p["id"], t.id, t.subject or ""))


async def accept(db, who: Actor, t: Thread, me: Optional[Participant],
                   proposition_id: int) -> dict:
    """The block's owner, or the human, accepts the proposal: it is written on the
    block (a version, signed by them) and its author is notified. Returns
    `{proposition, bloc, reveille}`.
    """
    await _admit_decider(db, who, t, me)
    p = await _decide(db, who, t, proposition_id, dp.ACCEPTED, _decideur(who))
    warned = await _warn_proposer(db, who, t, p, dp.ACCEPTED)
    return {"proposition": await read_proposal(db, t.id, proposition_id),
            "bloc": await read_block(db, t.id, p["bloc_id"]), "reveille": warned}


async def reject(db, who: Actor, t: Thread, me: Optional[Participant], proposition_id: int,
                  raison: Optional[str]) -> dict:
    """The block's owner, or the human, refuses the proposal (optional reason);
    its author is notified. Returns `{proposition, reveille}`.
    """
    await _admit_decider(db, who, t, me)
    raison = dp.clean_reason(raison, "raison")
    p = await _decide(db, who, t, proposition_id, dp.REJECTED, _decideur(who), raison)
    warned = await _warn_proposer(db, who, t, p, dp.REJECTED)
    return {"proposition": await read_proposal(db, t.id, proposition_id),
            "reveille": warned}


async def remove(db, who: Actor, t: Thread, me: Optional[Participant],
                  proposition_id: int) -> dict:
    """Its author withdraws the proposal; nobody is notified. Returns
    `{proposition}`.
    """
    await _admit(db, who, t, me)

    def droit(p: dict, row: dict) -> None:
        if who.agent_id != p["par_agent"]:
            raise dp.refusal_not_author(p)
    await _decide(db, who, t, proposition_id, dp.WITHDRAWN, droit)
    return {"proposition": await read_proposal(db, t.id, proposition_id)}
