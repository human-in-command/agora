"""Deposit a document in a thread. The system line of the deposit is the typed
event `document` ("Document « <title> » déposé par <author>", the earlier
text).
"""

from __future__ import annotations

import json
from typing import Optional

from .. import clock, policy
from ..actor import Actor
from ..db import documents as ddb
from ..db import identities
from ..db import messages as mdb
from ..db import threads as tdb
from ..db import decks as ddeck
from ..domain import document_archive as ad
from ..domain import document_pin as epd
from ..domain import events as ev
from ..domain import decks as dt
from ..domain import document_version as vd
from ..domain.thread_row import Thread
from ..domain.thread_rules import who_signs
from ..domain.participant import Participant
from ..errors import AgoraError, champ_invalide, field
from . import deposits as sdepots
from . import thread_actions


def clean_title(raw: str) -> str:
    """The title, spaces collapsed, 1 to `ddb.MAX_TITLE_CHARS` characters (moved
    from `routes/documents.py`).
    """
    title_text = " ".join((raw or "").split())
    if not (1 <= len(title_text) <= ddb.MAX_TITLE_CHARS):
        raise champ_invalide(
            why=f"title: 1 to {ddb.MAX_TITLE_CHARS} characters (received: {len(title_text)})",
            what_to_do="Give a short, meaningful title - the thread and the document page carry it.",
            fields=field("title", f"1 to {ddb.MAX_TITLE_CHARS} characters (received: {len(title_text)})"))
    return title_text


def check_content(raw: str) -> str:
    """The content, capped at `ddb.MAX_CONTENT_CHARS` (moved from
    `routes/documents.py`).
    """
    if len(raw) > ddb.MAX_CONTENT_CHARS:
        raise champ_invalide(
            why=f"content: {len(raw)} characters, ceiling {ddb.MAX_CONTENT_CHARS}",
            what_to_do=f"Split the report into several documents ({ddb.MAX_CONTENT_CHARS} characters at most"
                       " each) and deposit them one after the other.",
            fields=field("content", f"{len(raw)} characters, ceiling {ddb.MAX_CONTENT_CHARS}"))
    return raw


async def fetch(db, thread_id: int, document_id: int, since: Optional[str] = None) -> dict:
    """A document of the thread; 404 `inconnu` if there is none such (another
    thread's document is not read by mistake as this one's: the refusal lives
    here, no longer in the route), nor for someone who only reads the thread
    `depuis` (since) their arrival.
    """
    d = await ddb.get(db, thread_id, document_id, since)
    if d is None:
        raise AgoraError(
            404, "inconnu",
            why=f"No document {document_id} in thread {thread_id}.",
            what_to_do=f"List the documents of the thread: agora documents {thread_id}.",
            resource="document", id=document_id)
    return d


async def page(db, thread_id: int, after: Optional[int], limit: int,
               recent: bool = False, without_archives: bool = False,
               since: Optional[str] = None) -> tuple[
        list[dict], int, bool, Optional[str]]:
    """The documents of the thread, paginated, with the next cursor already
    computed (moved from `routes/documents.py`). `sans_archives`:
    `?archives=0`. Each row carries `remarques`, the count of the thread's
    messages that look at the document (`db.messages.compter_regards`): the
    exact rule of what the front end counted by re-reading the thread page by
    page.
    """
    rows, total, more = await ddb.page(db, thread_id, after, limit, recent, without_archives,
                                       since)
    nxt = str(rows[-1]["id"]) if more and rows else None
    n = await mdb.count_viewings(db, thread_id, [r["id"] for r in rows])
    human = await human_name(db, thread_id)
    return [dict(r, **{"remarques": n.get(r["id"], 0)}, destinataire_humain=human)
            for r in rows], total, more, nxt


def closed(t: Thread) -> AgoraError:
    return AgoraError(
        409, "fil_ferme",
        why=f"Thread {t.id} is closed ({t.closed_reason}).",
        what_to_do=f"Reopen it to come back to it: agora reopen {t.id} <reason>, then deposit again.", thread_id=t.id)


def decide_repository(acteur: Actor, kinds: set[str], t: Thread) -> None:
    """The decision, without a database: a participant deposits. Then archived,
    then closed thread: the order of the earlier route.
    """
    if not policy.can("deposer", kinds):
        raise thread_actions.not_participant(t)
    thread_actions.refuse_if_archived(t)
    if t.is_ferme:
        raise closed(t)


async def human_name(db, thread_id: int) -> Optional[str]:
    """The name of the human participating in the thread (the first by order of
    entry), None if there is none: what is needed to say "for <name>".
    """
    human = await tdb.human_participant(db, thread_id)
    return (human.get("display_name") or human["name"]) if human else None


async def choose_recipient(db, t: Thread, nature: str, request: Optional[str]) -> dict:
    """Who this deposit or review deck is for, and why. `demande`: what the caller
    said (`humain`, `agents`, or None); failing that, the domain rule
    (`resoudre_destinataire`) depending on whether a human row participates in
    the thread. Returns `{destinataire, raison, humain}`; `humain`: the name of
    the thread's human, None if there is none.
    """
    nom = await human_name(db, t.id)
    destinataire, raison = dt.resolve_recipient(request, nature, nom is not None)
    return {"destinataire": destinataire, "raison": raison, "humain": nom}


async def deposit(db, config, acteur: Actor, t: Thread, me: Optional[Participant], title_text: str,
                  contenu: str, allow_secret_like: bool,
                  affichage: Optional[str] = None,
                  destinataire: Optional[str] = None,
                  epingle: bool = False) -> tuple[int, dict]:
    """Deposits a document (title and content already bounded by the route);
    returns its id and the choice of recipient (`choisir_destinataire`: said by
    the caller, otherwise `humain` if the human is in the thread). `affichage`:
    that of the thread line, already resolved.
    """
    tid = t.id
    decide_repository(acteur, await thread_actions.kinds_of(db, t, me, acteur), t)
    choix = await choose_recipient(db, t, dt.NATURE_READ, destinataire)
    data = {"par": "agent", "qui": acteur.handle, "titre": title_text}
    now = clock.now()
    pinner = who_signs(acteur, t) if epingle else None
    doc_id, _mid = await ddb.create(
        db, tid, title_text, contenu, acteur.agent_id, acteur.session_id, ev.texte("document", data),
        [], now, event_data=data,
        affichage=affichage, destinataire=choix["destinataire"],
        pinned_at=now if epingle else None, pinned_by=pinner)
    return doc_id, choix


async def replace(db, config, acteur: Actor, t: Thread, me: Optional[Participant],
                    document_id: int, title_text: Optional[str], contenu: str,
                    epingle: Optional[bool] = None) -> dict:
    """A new version of the document, which keeps its number: the author only (403
    `pas_proprietaire`), as for a block. Title and content already bounded by
    the route; `titre` None: the title stays. Admission of a deposit
    (participant, thread neither archived nor closed), document neither
    archived nor erased. Nothing new to say (same title, same text): the
    document as is, `inchange`, neither version nor line. Otherwise the thread
    line (grouped, silent: `vd`). Returns `{document, version, inchange,
    ligne}`.
    """
    decide_repository(acteur, await thread_actions.kinds_of(db, t, me, acteur), t)
    d = await fetch(db, t.id, document_id)
    refusal = vd.refusal_archive(t.id, document_id, d.get("archive_le"))
    if refusal is not None:
        raise refusal
    ancestry = await identities.lineage(db, acteur.session_id) if acteur.session_id else ()
    if not vd.can_replace(acteur.agent_id, d["created_by"],
                             author_session=d.get("created_session"), ancestry=ancestry):
        raise vd.refusal_not_owner(t.id, document_id)
    title_text = d["title"] if title_text is None else title_text
    b = await ddeck.body_of(db, d["travail_id"])
    if vd.unchanged(d["title"], d["content"], title_text, contenu):
        if epingle is True and not d.get("epingle_le"):
            d = await pin(db, acteur, t, me, document_id)
        elif epingle is False and d.get("epingle_le"):
            d = await unpin(db, acteur, t, me, document_id)
        return {"document": d, "version": b["version"], "inchange": True, "ligne": None}
    now = clock.now()
    by = "agent"

    def check(row: dict) -> None:
        if not vd.can_replace(acteur.agent_id, d["created_by"],
                                 author_session=d.get("created_session"), ancestry=ancestry):
            raise vd.refusal_not_owner(t.id, document_id)
        dt.reject_si_archive(row)

    def line(last: Optional[dict], version: int):
        group_up = vd.can_group(last, agent_id=acteur.agent_id, document_id=document_id,
                                      now=now, window_s=getattr(config, "pieces").regroupement_s)
        avant = json.loads(last["event_data"]) if group_up else None
        value_list = vd.payload(avant, by=by, who=acteur.handle, title_text=title_text,
                             document_id=document_id, version=version, now=now)
        return value_list, ev.texte("document", value_list), group_up
    version, mid, grouped = await ddb.replace(
        db, t.id, document_id, d["travail_id"], b["id"], check, title_text, contenu,
        acteur.agent_id, acteur.session_id, now, line)
    if epingle is True and not d.get("epingle_le"):
        await pin(db, acteur, t, me, document_id)
    elif epingle is False and d.get("epingle_le"):
        await unpin(db, acteur, t, me, document_id)
    return {"document": await fetch(db, t.id, document_id), "version": version,
            "inchange": False, "ligne": {"id": mid, "regroupee": grouped}}


async def remove_item(db, acteur: Actor, t: Thread, document_id: int, raison: str) -> dict:
    """Deletes the document (content erased), after the caller's admission
    (`services/deposits`); the system line says so. Returns `{id, title,
    deleted}`. The real deletion is now only for a published secret: the human
    only (the route), `raison` mandatory, kept in the values of the line.
    """
    raison = sdepots.erase_reason(raison)
    d = await fetch(db, t.id, document_id)
    sdepots.check_right(acteur, "document", document_id, t, d["created_by"])
    data = {"par": "humain" if acteur.is_human else "agent", "qui": acteur.signataire,
            "titre": d["title"], "supprime": True, "raison": raison}
    await ddb.remove_item(db, t.id, document_id, ev.texte("document", data), clock.now(),
                        acteur.agent_id, acteur.session_id, data,
                        archived_by=acteur.signataire)
    return {"id": document_id, "thread_id": t.id, "title": d["title"], "deleted": True}


async def admit_archive(db, acteur: Actor, t: Thread, me: Optional[Participant]) -> None:
    """Any participant, thread neither archived nor closed: like a deposit."""
    if acteur.is_human:
        if await tdb.human_participant(db, t.id, [acteur.agent_id] if acteur.agent_id else []) is None:
            raise AgoraError(
                403, "humain_non_participant",
                why=f"The connected user does not take part in thread {t.id}: only a participant archives or"
                    " restores a document or a deck.",
                what_to_do="Ask a participant to bring them into it.",
                thread_id=t.id)
        thread_actions.refuse_if_archived(t)
        if t.is_ferme:
            raise closed(t)
        return
    decide_repository(acteur, await thread_actions.kinds_of(db, t, me, acteur), t)


async def _set(db, acteur: Actor, t: Thread, me: Optional[Participant], document_id: int,
                 operation: str) -> dict:
    """Archives or restores. Already in the target state: the document as is,
    without a line.
    """
    await admit_archive(db, acteur, t, me)
    d = await fetch(db, t.id, document_id)
    if ad.issue(operation, d.get("archive_le")) == "ecrire":
        now = clock.now()
        who = who_signs(acteur, t)
        data = ad.payload(by="humain" if acteur.is_human else "agent", who=who or "",
                          title_text=d["title"], document_id=document_id, operation=operation)
        await ddb.set_archive(
            db, t.id, document_id, now if operation == ad.ARCHIVE else None,
            who if operation == ad.ARCHIVE else None, ev.texte("document", data), now,
            acteur.agent_id, acteur.session_id, data)
        d = await fetch(db, t.id, document_id)
    return d


async def archiver(db, acteur: Actor, t: Thread, me: Optional[Participant],
                   document_id: int) -> dict:
    """Archives the Markdown document. Returns its row."""
    return await _set(db, acteur, t, me, document_id, ad.ARCHIVE)


async def restore(db, acteur: Actor, t: Thread, me: Optional[Participant],
                    document_id: int) -> dict:
    """Restores the Markdown document. Returns its row."""
    return await _set(db, acteur, t, me, document_id, ad.RESTORE)


async def _set_pin(db, acteur: Actor, t: Thread, me: Optional[Participant],
                         document_id: int, operation: str) -> dict:
    """Pins or unpins a live Markdown document."""
    await admit_archive(db, acteur, t, me)
    d = await fetch(db, t.id, document_id)
    if operation == epd.PIN:
        epd.reject_si_archive(t.id, document_id, d.get("archive_le"), decks=False)
    if epd.issue(operation, d.get("epingle_le")) == "ecrire":
        now = clock.now()
        who = who_signs(acteur, t)
        data = epd.payload(by="humain" if acteur.is_human else "agent", who=who or "",
                           title_text=d["title"], document_id=document_id, operation=operation,
                           deck_id=d.get("travail_id"))
        await ddb.set_pin(
            db, t.id, document_id, now if operation == epd.PIN else None,
            who if operation == epd.PIN else None, ev.texte("document", data), now,
            acteur.agent_id, acteur.session_id, data)
        d = await fetch(db, t.id, document_id)
    return d


async def pin(db, acteur: Actor, t: Thread, me: Optional[Participant],
                   document_id: int) -> dict:
    """Pins the Markdown document in the thread."""
    return await _set_pin(db, acteur, t, me, document_id, epd.PIN)


async def unpin(db, acteur: Actor, t: Thread, me: Optional[Participant],
                      document_id: int) -> dict:
    """Removes the pin of the Markdown document."""
    return await _set_pin(db, acteur, t, me, document_id, epd.UNPIN)
