"""The code gateway (rules: `domain/passerelle.py`).

Two sides:
- **the creator** (a thread participant: the human through the interface, or a
  participating session through the command) creates a code, retrieves it each
  time from the thread as long as it is not used, revokes it, or makes a new
  one for the same guest (`rearmer`);
- **the guest** (without an account or a machine) exchanges the code for a
  token bound to the thread, then reads, writes, deposits a document, waits for
  what follows.

Every call of the guest checks the gateway again (thread, deadline,
revocation): nothing is kept in process memory. The gateway bypasses thread
participation, on purpose; it opens nothing else.
"""

from __future__ import annotations

import asyncio
import os
import time
from pathlib import Path
from typing import Optional

from .. import clock, context
from ..db import documents as ddb
from ..db import messages as mdb
from ..db import gateways as pdb
from ..db import threads as tdb
from ..domain import events as ev
from ..domain import gateway as dp
from ..domain import doc_gateway as pdoc
from ..domain.thread_row import Thread
from ..errors import AgoraError, champ_invalide, field
from . import thread_access, thread_actions
from . import guest_presence as presence_svc
from . import documents as sdocs

WAIT_MAX_S = 50
READ_LIMIT = 100

_cache_key: dict[str, bytes] = {}


def _key_path() -> Path:
    db_path = Path(os.path.expanduser(context.current().database.path))
    return db_path.parent / "passerelle.cle"


def key_value() -> bytes:
    """The key that recomputes the codes: 32 bytes in a 0600 file next to the
    database, created at first use. Out of the database: the database alone
    does not give away the codes.
    """
    chemin = _key_path()
    k = str(chemin)
    if k in _cache_key:
        return _cache_key[k]
    if not chemin.exists():
        fd = os.open(chemin, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
        with os.fdopen(fd, "wb") as f:
            f.write(os.urandom(32))
    _cache_key[k] = chemin.read_bytes()
    return _cache_key[k]


# -- system lines ---------------------------------------------


async def _line(db, thread_id: int, event: str, data: dict, agent_id: Optional[int] = None):
    """A system line of the guest's life (`events._passerelle`): delivered to
    participants like the entry of a session. Closed thread: nothing (the rule
    of `insert_system`).
    """
    data = {"par": "passerelle", **data}
    async with db.transaction() as con:
        await mdb.insert_system(con, thread_id, ev.texte(event, data), clock.now(),
                                caused_by_agent=agent_id, event=event, event_data=data)


def _hist(row: dict) -> str:
    return "tout" if row.get("historique", 1) else "depuis_entree"


# -- creator side
# ----------------------------------------------------------------------


def _view(row: dict, base: str, sujet: str, now_value: str) -> dict:
    """A gateway seen by the creator. The code (and its documentation) is only
    returned as long as it can still be used (`a_activer`).
    """
    e = dp.etat(row, now_value)
    out = {"id": row["id"], "thread_id": row["thread_id"], "nom": row["nom"],
           "etat": e, "cree_par": row["cree_par"], "cree_le": row["cree_le"],
           "expire_le": row["expire_le"], "active_le": row["active_le"],
           "vu_le": row["vu_le"], "revoque_le": row["revoque_le"],
           "revoque_par": row["revoque_par"],
           "historique": "tout" if row.get("historique", 1) else "depuis_entree",
           "code": None, "lien": None, "doc": None, "a_envoyer": None,
           "doc_lien": pdoc.link_doc(base)}
    if e == dp.TO_ACTIVATE:
        code = dp.code_by_id(key_value(), row["sel"])
        # What gets sent (code, entry link, link to the served documentation);
        # the full documentation (`doc`, with the code) stays behind.
        out.update(code=code, **{"lien": dp.link(base, code)},
                   **{"a_envoyer": pdoc.to_send(base, sujet, row["nom"], code, row["expire_le"])},
                   doc=dp.doc(base, row["thread_id"], sujet, row["nom"], code, row["expire_le"],
                          historique=bool(row.get("historique", 1))))
    return out


def _open_thread_guard(t: Thread) -> None:
    thread_actions.refuse_if_archived(t)
    if t.is_ferme:
        raise AgoraError(409, "fil_ferme", why=f"Thread {t.id} is closed ({t.closed_reason}).",
                         what_to_do="Reopen it before inviting someone.", thread_id=t.id)


async def create_new(db, t: Thread, raw_name: str, duree_h, created_by: str, user_id: Optional[int],
                base: str, historique: bool = True) -> dict:
    """`historique` (v96): the guest reads the whole thread, or only since their
    entry.
    """
    _open_thread_guard(t)
    nom = dp.clean_name(raw_name)
    if nom is None:
        raise champ_invalide(
            why=f"nom: {dp.NAME_MIN} to {dp.NAME_MAX} characters, letters, digits, spaces, "
                "dot, apostrophe, hyphen.",
            what_to_do="Provide the guest's first name or short name (e.g. 'Alex').",
            fields=field("nom", "invalid"))
    h = dp.valid_duration(dp.DEFAULT_DURATION_H if duree_h is None else duree_h)
    if h is None:
        raise champ_invalide(why=f"duree_h: 1 to {dp.MAX_DURATION_H} hours.",
                             what_to_do="Choose a duration: 1, 4, 24, 72, or 168 hours.",
                             fields=field("duree_h", "out of range"))
    if user_id is None:
        raise AgoraError(409, "sans_proprietaire",
                         why="No user to attach the guest to.",
                         what_to_do="Create the gateway from the UI or from a session on an "
                                    "enrolled machine.")
    now_value = clock.now_dt()
    now = clock.format_dt(now_value)
    expire = clock.format_dt(dp.due_date(now_value, h))
    salt = dp.new_salt()
    pid = await pdb.create_new(db, thread_id=t.id, nom=nom, agent_name=dp.agent_name(nom), salt=salt,
                          code_hash=dp.fingerprint(dp.code_by_id(key_value(), salt)), created_by=created_by,
                          user_id=user_id, now=now, expire_le=expire,
                          guest_type=dp.GUEST_TYPE, historique=historique)
    row = await pdb.one(db, t.id, pid)
    from ..domain import invitations as di
    await _line(db, t.id, "invitation", {"etape": "code", "qui": nom, "par_qui": created_by,
                                          "passerelle": pid, "expire_le": di.hour(dp.due_date(now_value, h)),
                                          "historique": _hist(row)})
    return _view(row, base, t.subject or "", now)


async def list_all(db, t: Thread, base: str) -> list[dict]:
    now = clock.now()
    return [_view(r, base, t.subject or "", now) for r in await pdb.for_thread(db, t.id)]


async def _one_item(db, t: Thread, pid: int) -> dict:
    row = await pdb.one(db, t.id, pid)
    if row is None:
        raise AgoraError(404, "inconnu", why=f"No gateway {pid} in thread {t.id}.",
                         what_to_do=f"List them: agora gateway {t.id}.",
                         resource="passerelle", id=pid)
    return row


async def revoke(db, t: Thread, pid: int, by: str, base: str) -> dict:
    row = await _one_item(db, t, pid)
    if await pdb.revoke(db, pid, by, clock.now()):
        await _line(db, t.id, "retrait", {"etape": "revoque", "qui": row["nom"], "par_qui": by,
                                           "passerelle": pid}, row["agent_id"])
    return _view(await pdb.one(db, t.id, pid), base, t.subject or "", clock.now())


async def rearm(db, t: Thread, pid: int, duree_h, base: str) -> dict:
    """A new code for the same guest: the former code and former token cease to be
    valid, the deadline restarts from now.
    """
    _open_thread_guard(t)
    await _one_item(db, t, pid)
    h = dp.valid_duration(dp.DEFAULT_DURATION_H if duree_h is None else duree_h)
    if h is None:
        raise champ_invalide(why=f"duree_h: 1 to {dp.MAX_DURATION_H} hours.",
                             what_to_do="Choose a duration: 1, 4, 24, 72, or 168 hours.",
                             fields=field("duree_h", "out of range"))
    now_value = clock.now_dt()
    salt = dp.new_salt()
    await pdb.rearm(db, pid, salt, dp.fingerprint(dp.code_by_id(key_value(), salt)),
                      clock.format_dt(now_value),
                      clock.format_dt(dp.due_date(now_value, h)))
    return _view(await pdb.one(db, t.id, pid), base, t.subject or "", clock.now())


# -- guest side
# --------------------------------------------------------------------------


def closed() -> AgoraError:
    return AgoraError(
        401, "passerelle_fermee",
        why="This guest code or token is invalid (already used, expired, revoked, or "
            "unknown).",
        what_to_do="Ask the person who invited you for a new code; they can find or "
                   "recreate it from the thread.")


async def activate(db, code: str) -> tuple[dict, str]:
    """Consumes the code; returns (gateway, token in plaintext, returned once)."""
    if not dp.code_form(code):
        raise closed()
    token = dp.new_token()
    row = await pdb.activate(db, dp.fingerprint(code), dp.fingerprint(token), clock.now())
    if row is None:
        raise closed()
    # The thread participants learn it through ordinary delivery: this is a
    # guest, with reduced rights. A system line, like the entry of a session
    # (before: a message signed by the guest itself).
    await _line(db, row["thread_id"], "jointure",
                 {"etape": "entree", "qui": row["nom"], "par_qui": row["cree_par"],
                  "passerelle": row["id"], "historique": _hist(row)}, row["agent_id"])
    return row, token


async def guest(db, token: str, call_row: bool = True) -> dict:
    """The gateway of the token, checked again: active, not revoked, not expired.
    `appel`: counts a call of the guest (their last call and their pace); the
    re-checks of a single wait do not count.
    """
    if not dp.token_form(token):
        raise closed()
    row = await pdb.by_token(db, dp.fingerprint(token))
    if row is None or dp.etat(row, clock.now()) != dp.ACTIVE:
        raise closed()
    if call_row:
        await pdb.call_row(db, row["id"], clock.now())
    return row


async def thread_of(db, p: dict) -> Thread:
    t = await tdb.get(db, p["thread_id"])
    if t is None:
        raise closed()
    await thread_access.refresh_value(db, t.id)
    return await tdb.get(db, t.id)


def _author_name(m) -> tuple[str, str]:
    """(readable name, kind) of a message: human, agent, guest, system."""
    if m.kind == "systeme" or m.auteur is None:
        return "Agora", "systeme"
    to = m.auteur
    if to.agent_type == "humain":
        return to.name[:1].upper() + to.name[1:], "humain"
    if to.agent_type == dp.GUEST_TYPE:
        return to.name, "invite"
    return (to.nom_session or to.handle), "agent"


def guest_message(m) -> dict:
    nom, genre = _author_name(m)
    # The life of THEIR access (the lines of others are already discarded), so
    # that the page says it in the guest's language.
    d = m.event_data or {}
    acces = ({"etape": d.get("etape"), "par": d.get("par_qui"), "dans": d.get("dans"),
              "expire_le": d.get("expire_le"), "jusqua": d.get("jusqua")}
             if m.kind == "systeme" and d.get("par") == "passerelle" else None)
    return {"id": m.id, "auteur": nom, "genre": genre, "type": m.kind, "acces": acces,
            "contenu": None if m.deleted_at else m.content, "le": m.created_at,
            "reponse_a": m.reply_to,
            "document": ({"id": m.regarde_doc, "titre": m.regarde_doc_titre}
                         if m.regarde_doc else None),
            "piece": ({"nom": m.piece.get("name") or m.piece.get("nom")}
                      if isinstance(m.piece, dict) else None)}


def _welcome(p: dict, t: Thread, base: str) -> dict:
    return {"passerelle": p["id"], "nom": p["nom"], "fil": t.id, "sujet": t.subject,
            "expire_le": p["expire_le"], "ferme": bool(t.is_ferme),
            "permis": ["lire", "ecrire", "deposer un document", "attendre"],
            "aide": _aide(base)}


def _aide(base: str) -> str:
    api = f"{base.rstrip('/')}/api/passerelle"
    return (f"Passerelle d'invite : ce fil seul. GET {api}/fil?apres=<id>, "
            f"GET {api}/attendre?apres=<id> (attente longue ~{WAIT_MAX_S} s), "
            f"POST {api}/messages {{contenu}}, POST {api}/documents {{titre, contenu}}, "
            f"GET {api}/documents/<n> ; en-tete {dp.HEADER}: <jeton>. "
            f"Le guide complet : {pdoc.link_doc(base)}")


def _floor(p: dict) -> int:
    """v96: without history, the guest reads nothing from before their entry."""
    return 0 if p.get("historique", 1) else int(p.get("depuis_msg") or 0)


def _doc_visible(p: dict, created_ts: str) -> bool:
    """v96: without history, the documents deposited since their entry."""
    return bool(p.get("historique", 1)) or not p.get("active_le") or created_ts >= p["active_le"]


async def lire(db, p: dict, apres: int, base: str) -> dict:
    t = await thread_of(db, p)
    floor = _floor(p)
    if floor and apres < floor:
        apres = floor
    if apres > 0:
        msgs, more_items = await mdb.page(db, t.id, 0, apres, None, READ_LIMIT)
        old = False
    else:
        # First read: the most recent ones (a long thread is not re-read from
        # its start on the phone); `plus_anciens` says there are earlier ones.
        msgs, old = await mdb.page(db, t.id, 0, None,
                                       (await mdb.last_visible_id(db, t.id, 0) or 0) + 1,
                                       READ_LIMIT)
        more_items = False
    # `dernier` and the read acknowledgement also count the discarded lines:
    # otherwise the wait would come back to them immediately.
    last = msgs[-1].id if msgs else apres
    others = {r["nom"] for r in await pdb.for_thread(db, t.id) if r["id"] != p["id"]}
    msgs = [m for m in msgs if dp.readable_line(m.event_data, p["id"], p["nom"], others)]
    docs, total, _ = await ddb.page(db, t.id, None, 200, without_archives=True)
    # The read acknowledgement (the last call itself is counted by `invite`).
    if last > apres:
        await pdb.loaded(db, p["id"], last)
    return {**_welcome(p, t, base),
            "messages": [guest_message(m) for m in msgs], "il_en_reste": more_items,
            "plus_anciens": old,
            "dernier": last,
            "documents": [{"id": d["id"], "titre": d["title"], "le": d["created_at"],
                           "auteur": d["author_name"]} for d in docs
                          if _doc_visible(p, d["created_at"])],
            "documents_total": (total if p.get("historique", 1)
                                else sum(1 for d in docs if _doc_visible(p, d["created_at"]))),
            "historique": "tout" if p.get("historique", 1) else "depuis_entree"}


# The first guest relaunched `attendre` with an outdated `apres` (the next
# message already returned): the wait came back immediately, in a tight loop.
# Beyond `BOUCLE_MAX` immediate returns of the same `apres` within
# `BOUCLE_FENETRE_S`, a 429 that says what to do. In process memory: a restart
# forgets it, harmlessly.
LOOP_MAX = 5
LOOP_WINDOW_S = 20.0
_feedback: dict[int, tuple[int, int, float]] = {}


def _loop_guard(pid: int, apres: int, last: int) -> None:
    if last <= apres:
        _feedback.pop(pid, None)
        return
    t = time.monotonic()
    to, n, started = _feedback.get(pid, (None, 0, t))
    if to != apres or t - started > LOOP_WINDOW_S:
        to, n, started = apres, 0, t
    n += 1
    _feedback[pid] = (to, n, started)
    if n > LOOP_MAX:
        raise AgoraError(
            429, "apres_depasse",
            why=f"`apres={apres}` is stale: the thread already has messages after it (latest: "
                f"{last}), so the wait returns immediately — {n} times in a row.",
            what_to_do=f"Retry with `apres` set to the `dernier` field from the previous response "
                       f"(here {last}): the wait will then hold until the next message.")


async def attendre(db, token: str, apres: int, attente_s: float, base: str,
                   departed_flag) -> dict:
    """The long wait: returns as soon as a message with id > `apres` is in the
    thread, otherwise after `attente_s` (≤ `ATTENTE_MAX_S`). Checks the gateway
    again every 5 s: a revocation cuts the wait.
    """
    attente_s = max(0.0, min(float(attente_s), WAIT_MAX_S))
    p = await guest(db, token)
    _loop_guard(p["id"], apres, await mdb.last_visible_id(db, p["thread_id"], 0) or 0)
    fin = time.monotonic() + attente_s
    checked = time.monotonic()
    # "listening" for the duration of the wait.
    with presence_svc.wait(p["id"]):
        while True:
            last = await mdb.last_visible_id(db, p["thread_id"], 0) or 0
            if last > apres or time.monotonic() >= fin:
                break
            if await departed_flag():
                break
            if time.monotonic() - checked >= 5:
                p = await guest(db, token, call_row=False)
                checked = time.monotonic()
            await asyncio.sleep(1.0)
    return await lire(db, await guest(db, token, call_row=False), apres, base)


def _write_guard(t: Thread) -> None:
    thread_actions.refuse_if_archived(t)
    if t.is_ferme:
        raise AgoraError(409, "fil_ferme", why=f"Thread {t.id} is closed ({t.closed_reason}).",
                         what_to_do="The thread is closed: nothing more can be written to it.",
                         thread_id=t.id)


async def write_message(db, config, p: dict, content_raw: str, reponse_a: Optional[int]) -> int:
    t = await thread_of(db, p)
    _write_guard(t)
    contenu = (content_raw or "").strip()
    mx = config.messages.content_max
    if not (1 <= len(contenu) <= mx):
        raise champ_invalide(why=f"contenu: 1 to {mx} characters.",
                             what_to_do="Write a message that is neither empty nor too long.",
                             fields=field("contenu", f"1 to {mx} characters"))
    if reponse_a is not None:
        cible = await mdb.get(db, reponse_a)
        if cible is None or cible.thread_id != t.id:
            reponse_a = None
    mid = await mdb.create(db, t.id, p["agent_id"], None, contenu, None, reponse_a, False, [],
                           [], clock.now())
    return mid


async def deposit(db, p: dict, raw_title: str, content_raw: str) -> int:
    t = await thread_of(db, p)
    _write_guard(t)
    titre = sdocs.clean_title(raw_title)
    contenu = sdocs.check_content(content_raw or "")
    if not contenu.strip():
        raise champ_invalide(why="contenu: empty.", what_to_do="Deposit a non-empty document.",
                             fields=field("contenu", "empty"))
    choix = await sdocs.choose_recipient(db, t, "lire", None)
    qui = dp.agent_name(p["nom"])
    data = {"par": "agent", "qui": qui, "titre": titre}
    doc_id, _ = await ddb.create(db, t.id, titre, contenu, p["agent_id"], None,
                                 ev.texte("document", data), [], clock.now(),
                                 event_data=data, affichage=None,
                                 destinataire=choix["destinataire"])
    return doc_id


async def document(db, p: dict, doc_id: int) -> dict:
    t = await thread_of(db, p)
    d = await sdocs.fetch(db, t.id, doc_id)
    if not _doc_visible(p, d["created_at"]):
        raise AgoraError(404, "inconnu", why=f"No document {doc_id} visible in this thread.",
                         what_to_do="List documents: GET /api/passerelle/fil.",
                         resource="document", id=doc_id)
    return {"id": d["id"], "titre": d["title"], "contenu": d["content"],
            "le": d["created_at"], "auteur": d["author_name"], "version": d.get("version")}


def check_https(request) -> None:
    """HTTPS mandatory ("right away"), including from the local network; the only
    exception, the machine itself (127.0.0.1: the disposable test instance, in
    HTTP).
    """
    from ..auth import source_ip
    if request.url.scheme == "https" or source_ip(request) in ("127.0.0.1", "::1"):
        return
    raise AgoraError(403, "https_requis",
                     why="The gateway only responds over HTTPS.",
                     what_to_do="Use the https:// link (as given in the documentation).")


def public_base(request) -> str:
    """The base URL of links: `interface.url_publique` (HTTPS, the public front),
    never a LAN HTTP URL from where an agent creates the code (the token would
    travel in plaintext). The request address when it is empty, or for a local
    instance (127.0.0.1, localhost: the disposable test instance).
    """
    host = (request.url.hostname or "").lower()
    public_value = (context.current().interface.url_publique or "").strip()
    if public_value and host not in ("127.0.0.1", "localhost", "::1"):
        return public_value.rstrip("/")
    return str(request.base_url).rstrip("/")


# -- the deadline ------------------------------------------------------

INTERVAL_S = 60


def _when(dt) -> str:
    """"on 20/11 at 18:16", Paris time."""
    from ..domain import invitations as di
    j, h = di.hour(dt).split(" ")
    return f"le {j} à {h}"


def _in(seconds_count: float) -> str:
    m = max(1, round(seconds_count / 60))
    return f"{m} min" if m < 60 else (f"{m // 60} h" + (f" {m % 60:02d}" if m % 60 else ""))


async def sweep(db) -> int:
    """One pass: the warning before the deadline of a guest who has entered, then
    the deadline line (entered or never entered). Each line once per deadline
    (`pdb.deja_dit`); an extension reopens its warning. Returns the number of
    lines written.
    """
    now_value = clock.now_dt()
    now = clock.format_dt(now_value)
    from datetime import timedelta
    horizon = clock.format_dt(now_value + timedelta(hours=1, minutes=1))
    depuis = clock.format_dt(now_value - timedelta(days=1))
    n = 0
    for row in await pdb.to_watch(db, now, horizon, depuis):
        t = await tdb.get(db, row["thread_id"])
        if t is None or t.is_ferme or t.archived_at:
            continue
        exp = clock.parse(row["expire_le"])
        reste = (exp - now_value).total_seconds()
        base = {"passerelle": row["id"], "qui": row["nom"], "echeance": row["expire_le"],
                "a": _when(exp)}
        if reste <= 0:
            if not await pdb.already_said(db, t.id, row["id"], "expiree", row["expire_le"]):
                await _line(db, t.id, "retrait",
                             {**base, "etape": "expiree",
                              **({"jamais_entre": True} if not row["active_le"] else {})},
                             row["agent_id"])
                n += 1
        elif row["active_le"] and reste <= dp.notice_s(row["cree_le"], row["expire_le"]):
            if not await pdb.already_said(db, t.id, row["id"], "bientot", row["expire_le"]):
                await _line(db, t.id, "invitation", {**base, "etape": "bientot",
                                                      "dans": _in(reste)}, row["agent_id"])
                n += 1
    return n


async def boucle(db, intervalle_s: float = INTERVAL_S, *,
                 delai_initial_s: float = 0.0) -> None:
    """Every `intervalle_s` seconds, one pass; an error is logged, not fatal."""
    import logging
    from ._loop import periodic_loop

    log = logging.getLogger(__name__)
    await periodic_loop(lambda: sweep(db), intervalle_s, log=log, nom="passerelles",
                            delai_initial_s=delai_initial_s)


async def extend(db, t: Thread, pid: int, duree_h, by: str, base: str) -> dict:
    """The guest who has entered keeps their code and token; the deadline restarts
    from now for `duree_h` hours (24 by default, 168 at most).
    """
    _open_thread_guard(t)
    row = await _one_item(db, t, pid)
    h = dp.valid_duration(dp.DEFAULT_DURATION_H if duree_h is None else duree_h)
    if h is None:
        raise champ_invalide(why=f"duree_h: 1 to {dp.MAX_DURATION_H} hours.",
                             what_to_do="Choose a duration: 1, 4, 24, 72, or 168 hours.",
                             fields=field("duree_h", "out of range"))
    now_value = clock.now_dt()
    exp = dp.due_date(now_value, h)
    if not await pdb.extend(db, pid, clock.format_dt(exp), clock.format_dt(now_value)):
        raise AgoraError(409, "pas_active",
                         why="Only an active guest who has already joined can be extended.",
                         what_to_do="For an unused, expired, or revoked code: issue a new code.",
                         resource="passerelle", id=pid)
    await _line(db, t.id, "invitation", {"etape": "prolonge", "qui": row["nom"], "par_qui": by,
                                          "passerelle": pid, "jusqua": _when(exp)[3:]},
                 row["agent_id"])
    return _view(await pdb.one(db, t.id, pid), base, t.subject or "", clock.now())
