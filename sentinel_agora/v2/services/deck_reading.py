"""A human's visit to a working document, the Documents view of all their threads
and the modified documents of "For You". The rules are in
`domain/deck_reading.py`, the table in `db/deck_reading.py`.

Nothing marks a visit when reading: only `visiter` (the explicit route, called
by the front end on opening) sets the marker.

The human's list. `visiter` also marks "opened", without taking the document
out of their list. `ranger`, `deranger`, `remettre_nouveau` act in batch, for
them only; filing notifies the author with a delivery signal grouped by author
and by thread (`signer_rangements`, every `INTERVALLE_S` seconds, for filings
older than two minutes: an "Undo" before that lets nothing go). Nothing is
written in the thread. `terminer` is the interface's "I'm done": "I have
decided" for a review deck to decide (it files; the thread line and the signal
with the count stay as before), filing for a document to read. `etats_humains`:
what agents read of this list.
"""

from __future__ import annotations

import asyncio
import logging
from datetime import datetime
from typing import Optional

from .. import actor as ac
from .. import clock
from ..actor import Actor
from ..db import identities
from ..db import revision
from ..db import deck_reading as dbl
from ..db import messages as mdb
from ..db import threads as tdb
from ..db.threads import thread_scope as pdb
from ..domain import document_archive as ad
from ..domain import events as ev
from ..domain import deck_reading as dl
from ..domain.thread_row import Thread
from ..errors import AgoraError
from . import decks as st

logger = logging.getLogger("agora.v2.lecture_travail")

INTERVAL_S = 60


def without_user() -> AgoraError:
    return AgoraError(
        409, "pas_d_utilisateur",
        why="A deck visit is tracked per user: this connection has none.",
        what_to_do="Open the deck from the interface while signed in.")


def _per_document(rows: list[dict]) -> dict[int, list[dict]]:
    out: dict[int, list[dict]] = {}
    for r in rows:
        out.setdefault(r["document_id"], []).append(r)
    return out


async def _items(x, user_id: int, self: set[int], thread_ids: list[int],
                 now: Optional[datetime] = None,
                 archives: bool = False, ids: Optional[set[int]] = None) -> list[dict]:
    docs = await dbl.documents(x, user_id, thread_ids, archives)
    if ids is not None:
        docs = [d for d in docs if d["id"] in ids]
    docs = await st.with_to_see(x, docs)
    blocks, versions, remarks = await dbl.new_items(x, user_id, [d["id"] for d in docs])
    b, v, r = _per_document(blocks), _per_document(versions), _per_document(remarks)
    out = []
    for d in docs:
        iv = dl.item_view(d, dl.count(dl.Landmark.since(d), b.get(d["id"], ()),
                                       v.get(d["id"], ()), r.get(d["id"], ()), self), now)
        iv["version_max"] = int(d.get("version_max") or 1)
        iv["en_reprise"] = bool(iv.get("etat") == dl.FILED and d.get("attente_agent")
                                and not d.get("archive_le") and d.get("thread_state") == "ouvert")
        out.append(iv)
    return out


async def _all_items(db, user_id: int, self: set[int], thread_ids: list[int],
                     now: datetime) -> list[dict]:
    """Every document of these threads, archived included. The list, its tab
    badge and "For You" all ask for it, every few seconds: it is read once and
    kept while the content does not move. Shared: not to be modified.
    """
    threads = tuple(sorted(thread_ids))
    return await revision.garder(
        db, ("deck-items", user_id, frozenset(self), threads),
        lambda: _items(db, user_id, self, list(threads), now, archives=True))


async def _threads(db, user_id: int, visible: Optional[list[int]],
                thread_id: Optional[int]) -> list[int]:
    """The threads read: `thread_id` alone if they see it (otherwise none: no 404,
    enumerate nothing), otherwise `visibles` or all those they see.
    """
    if thread_id is not None:
        return [thread_id] if await pdb.sees(db, thread_id, user_id) else []
    if visible is None:
        return await pdb.visible_threads(db, user_id)
    return list(visible)


async def listing(db, user_id: Optional[int], self: set[int], now: datetime, *,
                vue: Optional[str] = None, a_trancher: bool = False, modifies: bool = False,
                hier: bool = False, visible: Optional[list[int]] = None,
                thread_id: Optional[int] = None) -> tuple[list[dict], dict]:
    """The documents of the threads `user_id` sees, in view `vue` (`dl.VUES`;
    none: the live ones not filed), filtered and sorted, and the count of each
    view (`dl.compter_vues`) on the same threads. `visibles`: those threads,
    already read by the caller (`pdb.fils_visibles`). `thread_id`: that thread
    only.
    """
    if user_id is None:
        return [], dl.count_views([])
    thread_list = await _threads(db, user_id, visible, thread_id)
    items = await _all_items(db, user_id, self, thread_list, now) if thread_list else []
    gardes = [i for i in items if dl.keep_view(i, vue)
              and dl.keep(i, now, a_trancher=a_trancher, modifies=modifies, hier=hier)]
    return dl.sort(gardes), dl.count_views(items)


async def documents(db, user_id: Optional[int], self: set[int], now: datetime, *,
                    a_trancher: bool = False, modifies: bool = False, hier: bool = False,
                    visible: Optional[list[int]] = None,
                    thread_id: Optional[int] = None, vue: Optional[str] = None) -> list[dict]:
    """`liste`, without the counts."""
    return (await listing(db, user_id, self, now, vue=vue, a_trancher=a_trancher,
                        modifies=modifies, hier=hier, visible=visible,
                        thread_id=thread_id))[0]


async def attach_previews(db, items: list[dict]) -> list[dict]:
    """Return shallow copies of document list items enriched with live preview
    attachment IDs, text excerpt, and content-type flags.
    """
    if not items:
        return []
    rows = await dbl.deck_preview_blocks(db, [i["id"] for i in items])
    by_doc = dl.build_deck_previews(rows)
    return [{**item, **by_doc.get(item["id"], dl.empty_deck_preview())} for item in items]


async def _untouched(db, docs: list[dict]) -> list[dict]:
    """Among the review decks to decide, those no human has touched, with their
    author and the start of their first block.
    """
    ctx = {c["id"]: c for c in await dbl.deck_context(db, [d["id"] for d in docs])}
    return [dict(d, **{"auteur": dl.deck_author(ctx.get(d["id"]))},
                 extrait=dl.deck_excerpt(ctx.get(d["id"])))
            for d in docs if not (ctx.get(d["id"]) or {}).get("touche")]


async def for_you_and_to_settle(db, user_id: Optional[int], self: set[int], now: datetime,
                                 visible: Optional[list[int]] = None
                                 ) -> tuple[list[dict], list[dict]]:
    """The documents modified since the visit and the untouched review decks to
    decide for "For You", from a single read of the documents (audit: `_items`
    read and counted the same documents twice, ~31 ms).
    """
    if user_id is None:
        return [], []
    thread_list = await _threads(db, user_id, visible, None)
    items = await _all_items(db, user_id, self, thread_list, now) if thread_list else []
    alive = [i for i in items if dl.keep_view(i, None)]
    modifies = dl.sort([i for i in alive if dl.keep(i, now, modifies=True)])
    a_trancher = dl.sort([i for i in alive if dl.keep(i, now, a_trancher=True)])
    return modifies, await _untouched(db, a_trancher)


async def visit(db, user_id: Optional[int], self: set[int], thread_id: int,
                  document_id: int) -> dict:
    """Sets `user_id`'s marker on the document, after counting what was new before
    it, in the same transaction. The thread and the document have already been
    checked by the caller. Returns `{document_id, vu_le, nouveautes}`. Marks
    "opened" (`ouvert_le`) without taking the document out of the list; a filed
    document that had changed since comes back into it.
    """
    if user_id is None:
        raise without_user()
    now = clock.now()
    async with db.transaction() as con:
        line = await dbl.landmark(con, user_id, document_id)
        rep = dl.Landmark.since(line)
        blocks, versions, remarks = await dbl.new_items(con, user_id, [document_id])
        news_items = dl.count(rep, blocks, versions, remarks, self)
        await dbl.open_up(con, user_id, document_id, now, dl.came_back(line, news_items))
    return {"document_id": document_id, "thread_id": thread_id, "vu_le": now,
            "ouvert_le": now, "nouveautes": news_items}


# -- filing, in batch
# ------------------------------------------------------------


def _none_of(ids: list[int]) -> AgoraError:
    return AgoraError(
        404, "inconnu",
        why=f"None of these documents is in a thread you can see: {ids}.",
        what_to_do="Use the IDs returned by GET /v2/ui/documents.",
        resource="document_travail", ids=ids)


async def _targets(db, user_id: Optional[int], self: set[int], ids: list[int],
                  now: datetime) -> tuple[list[dict], list[int]]:
    """The requested documents that `user_id` sees (archived included), with their
    state; and the unknown numbers. None known: 404.
    """
    if user_id is None:
        raise without_user()
    wanted_ones = list(dict.fromkeys(ids))
    items = await _items(db, user_id, self, await pdb.visible_threads(db, user_id), now,
                         archives=True, ids=set(wanted_ones))
    known_ones = {i["id"] for i in items}
    if not known_ones:
        raise _none_of(wanted_ones)
    return items, [i for i in wanted_ones if i not in known_ones]


async def file(db, user_id: Optional[int], self: set[int], ids: list[int]) -> dict:
    """Files these documents for `user_id`: `lu` if they opened them,
    `sans_ouvrir` otherwise. Already filed (by them or automatically): nothing.
    The author of a document for the human will be notified by the grouped
    signal, in two minutes at the earliest. Returns `{ranges, deja, inconnus}`.
    """
    now_dt = clock.now_dt()
    items, unknowns = await _targets(db, user_id, self, ids, now_dt)
    now = clock.format_dt(now_dt)
    facts, already = [], []
    async with db.transaction() as con:
        for i in items:
            if i["etat"] == dl.FILED:
                already.append(i["id"])
                continue
            await dbl.file(con, user_id, i["id"], now)
            facts.append(i["id"])
    return {"ranges": facts, "deja": already, "inconnus": unknowns, "le": now}


async def _take_out(db, user_id: Optional[int], self: set[int], ids: list[int],
                  new: bool) -> dict:
    now_dt = clock.now_dt()
    items, unknowns = await _targets(db, user_id, self, ids, now_dt)
    now = clock.format_dt(now_dt)
    facts, already = [], []
    async with db.transaction() as con:
        for i in items:
            if not new and i["etat"] != dl.FILED:
                already.append(i["id"])
                continue
            if new and i["etat"] == dl.NEW:
                already.append(i["id"])
                continue
            await dbl.sortir(con, user_id, i["id"], now, new)
            facts.append(i["id"])
    return {"faits": facts, "deja": already, "inconnus": unknowns, "le": now}


async def unfile(db, user_id: Optional[int], self: set[int], ids: list[int]) -> dict:
    """Takes these documents out of the filed ones ("Undo", "take out of Filed"),
    automatically filed ones included; a pending signal does not go out. Not
    filed: nothing. Returns `{faits, deja, inconnus}`.
    """
    return await _take_out(db, user_id, self, ids, new=False)


async def set_new_again(db, user_id: Optional[int], self: set[int], ids: list[int]) -> dict:
    """Sets these documents back to "new" (never opened), out of the filed ones,
    without a signal. Already new: nothing. Returns `{faits, deja, inconnus}`.
    """
    return await _take_out(db, user_id, self, ids, new=True)


async def terminate(db, who: Actor, user_id: Optional[int], self: set[int], t: Thread,
                   document_id: int) -> list[str]:
    """The interface's "I'm done" (`archiver {fini: true}`): it files, it no
    longer archives for everyone (the user's decision). A review deck to
    decide: "I have decided": filed `tranche`, the thread line "has finished
    with" and the signal with the count, right away. A document to read: filing
    (`lu`, since they opened it), grouped signal later, nothing in the thread.
    Already in that state: nothing. Returns the handles notified right away.
    """
    if user_id is None:
        raise without_user()
    d = await st.get_document(db, t.id, document_id)
    now_dt = clock.now_dt()
    items = await _items(db, user_id, self, [t.id], now_dt, archives=True, ids={document_id})
    item = items[0] if items else None
    now = clock.format_dt(now_dt)
    if d.get("nature") != "trancher":
        if item is not None and item["etat"] == dl.FILED:
            return []
        async with db.transaction() as con:
            await dbl.file(con, user_id, document_id, now)
        return []
    if item is not None and (item["etat"], item["comment"]) == (dl.FILED, dl.SETTLED):
        return []
    data = dict(ad.payload(by="humain", who=who.signataire, title_text=d["title"],
                           document_id=document_id, operation=ad.ARCHIVE, decks=True,
                           fini=True), range=True)
    async with db.transaction() as con:
        await dbl.file(con, user_id, document_id, now, comment=dl.SETTLED, signal=True)
        await mdb.insert_system(con, t.id, ev.texte("document", data), now,
                                caused_by_agent=who.agent_id, event="document",
                                event_data=data)
    return await st.warn_end(db, who, t, d)


async def finalize_pass(db, config, who: Actor, user_id: Optional[int], self: set[int],
                          t: Thread, document_id: int, action: str,
                          depuis_remarque_id: Optional[int] = None) -> dict:
    """The single exit button of the unified Document.
    - `envoyer` ("Send my feedback to the thread"): posts ONE recap message
      signed by the human in the thread (which wakes the participating agents
      only once), files the document for them (`signe=True`: no false "no
      answer" signal two minutes later), and leaves it marked as being reworked
      (`en_reprise`) until the agent's new version.
    - `valider` ("Validate & file"): marks the human's open remarks as
      resolved, files the document (`tranche` or `lu`, `signe=True`), and sets
      a discreet line if the review deck was to be decided.
    Returns `{action, document_id, thread_id, message_id, etat, comment,
    reveilles}`.
    """
    if user_id is None:
        raise without_user()
    from ..db import decks as dbt
    from ..domain import decks as dt
    d = await st.get_document(db, t.id, document_id)
    blocks = await dbt.blocks(db, d["id"], False)
    version_max = max((int(b.get("version") or 1) for b in blocks), default=1)
    choix = dt.choice_of_document(d.get("nature"), d.get("choix"))
    all_rem, _, _ = await dbt.page_remarks(db, d["id"], t.id, None, 500)
    my_rem = [r for r in all_rem if r.get("par_agent") in self and not r.get("resolue_le")]
    if depuis_remarque_id is not None:
        new_items = [r for r in my_rem if r["id"] > depuis_remarque_id]
        if new_items:
            my_rem = new_items
    now = clock.now()
    comment = dl.SETTLED if d.get("nature") == dt.NATURE_SETTLE else dl.READ
    message_id = None
    woken: list[str] = []
    if action == "envoyer":
        short_summary = dt.short_feedback_summary(d.get("nature"), choix, blocks, my_rem)
        detail = dt.summarize_feedback_pass(
            d["title"], d["id"], t.id, version_max, d.get("nature"), choix, blocks, my_rem,
            body_alone=True)
        data = {
            "par": "humain", "qui": who.signataire, "titre": d["title"],
            "document": document_id, "fil": t.id, "travail": True, "retours": True,
            **({"resume": short_summary} if short_summary else {}),
            **({"detail": detail} if detail else {}),
        }
        async with db.transaction() as con:
            await dbl.file(con, user_id, document_id, now, comment=comment, signal=True)
            message_id = await mdb.insert_system(
                con, t.id, ev.texte("document", data), now,
                caused_by_agent=who.agent_id, event="document", event_data=data)
        if message_id is None:
            woken = await st.warn_end(db, who, t, d)
        return {"action": "envoyer", "document_id": document_id, "thread_id": t.id,
                "message_id": message_id, "etat": dl.FILED, "comment": comment,
                "en_reprise": True, "reveilles": woken}
    # action == "valider"
    by = who.signataire
    for r in my_rem:
        await dbt.set_resolution(db, r["id"], now, by)
    async with db.transaction() as con:
        await dbl.file(con, user_id, document_id, now, comment=comment, signal=True)
        if d.get("nature") == dt.NATURE_SETTLE:
            data = dict(ad.payload(by="humain", who=who.signataire, title_text=d["title"],
                                   document_id=document_id, operation=ad.ARCHIVE, decks=True,
                                   fini=True), range=True)
            await mdb.insert_system(con, t.id, ev.texte("document", data), now,
                                    caused_by_agent=who.agent_id, event="document",
                                    event_data=data)
    if d.get("nature") == dt.NATURE_SETTLE:
        woken = await st.warn_end(db, who, t, d)
    return {"action": "valider", "document_id": document_id, "thread_id": t.id,
            "message_id": None, "etat": dl.FILED, "comment": comment,
            "en_reprise": False, "reveilles": woken}


# -- the grouped signal to the author
# ------------------------------------------------

_human_of = ac.user_human


async def sign_filings(db, now: Optional[datetime] = None) -> int:
    """Sends the due signals (`dl.a_signer`): one delivery line per user, author
    and thread, to the author only (`prevenir_auteur_document`), then marks
    these filings. A group with nothing to say (notes) is marked without a
    signal. Returns the number of signals sent.
    """
    now = now or clock.now_dt()
    gone = 0
    for g in dl.to_sign(await dbl.pending_filings(db), now):
        who = await _human_of(db, g["user_id"]) if g["signer"] else None
        t = await tdb.get(db, g["thread_id"]) if who is not None else None
        if who is not None and t is not None:
            last = g["signer"][-1]
            d = await st.get_document(db, t.id, last["document_id"])
            h = await st.warn_author_document(
                db, who, t, d, lambda nom, g=g: dl.line_rangement(
                    nom, g["thread_id"], g["thread_subject"] or "", g["signer"]))
            gone += 1 if h else 0
        async with db.transaction() as con:
            await dbl.mark_signes(con, g["user_id"], [r["document_id"] for r in g["rows"]],
                                     clock.format_dt(now))
    return gone


async def boucle(db, interval_s: float = INTERVAL_S, *,
                 delai_initial_s: float = 0.0) -> None:
    """Every `intervalle_s` seconds, the due signals. An error in one pass is
    logged, not fatal.
    """
    from ._loop import periodic_loop

    async def _step() -> None:
        n = await sign_filings(db)
        if n:
            logger.info("rangements : %d signe(s) a l'auteur", n)

    await periodic_loop(_step, interval_s, log=logger, nom="rangements",
                            delai_initial_s=delai_initial_s)


# -- what agents read --------------------------------------------------


async def human_states(db, thread_id: int, recipients: dict[int, str]) -> dict[int, dict]:
    """The state of these working documents (`{id: recipient}`) in the list of the
    thread's human (`dl.etat_humain`), per document; empty without a human in
    the thread. Their own actions do not count as news.
    """
    h = await dbl.thread_human(db, thread_id)
    document_ids = list(recipients)
    if h is None or not document_ids:
        return {}
    self = {to_whom["id"] for to_whom in await identities.human_agents(db, user_id=h["user_id"])}
    now = clock.now_dt()
    lines = {r["document_id"]: r for r in await dbl.reads_of(db, h["user_id"], document_ids)}
    blocks, versions, remarks = await dbl.new_items(db, h["user_id"], document_ids)
    b, v, r = _per_document(blocks), _per_document(versions), _per_document(remarks)
    out = {}
    for i in document_ids:
        line = dict(lines.get(i) or {}, destinataire=recipients[i],
                     thread_state=h["thread_state"], thread_closed_at=h["thread_closed_at"])
        n = dl.count(dl.Landmark.since(lines.get(i)), b.get(i, ()), v.get(i, ()),
                       r.get(i, ()), self)
        out[i] = dl.human_state(line, n, now, h["nom"])
    return out
