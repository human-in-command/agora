"""Thread attachments: deposit from the interface, read within the thread scope.
Pure rules: `domain/attachments.py`; table and file: `db/attachments.py`.

Deposit: the human of the signed-in user, in their threads (the guards of the
interface message: `messages.humain_qui_ecrit`); or a participating agent
session (`agora joindre`, the guards of a session's write:
`messages.decider_ecriture`). A single deposit afterwards, the same for both:
type, size, name, guard, carrier message. The body arrives raw, one file per
request; it is written into a temporary file of the attachments folder while
counting the bytes (refusal as soon as the cap is exceeded, before the end),
then the type is read from its first bytes. The attachment, its carrier message
and the final file name are written together.

Reading serves video inline, with Starlette's partial requests; an attachment
left generic (video deposited before recognition) is re-examined
(`recalculer_type`), and the interface's `<video>` tag reads through a signed
token specific to the attachment (`jeton_pour`): it cannot carry headers. Audio
follows video (MP3, WAV, M4A, OGG, FLAC), same service, same token for the
`<audio>` tag.
"""

from __future__ import annotations

import asyncio
import hashlib
import os
import secrets
from pathlib import Path
from typing import AsyncIterator, Optional

from .. import clock
from ..actor import Actor
from ..db import attachments as pdb
from ..domain import sketch as dcroquis
from ..domain import deposit_rules
from ..domain import tokens as djetons
from ..domain import attachments as rules
from ..domain.thread_row import Thread
from ..domain.participant import Participant
from . import previews as sapercus
from . import deposits as sdepots
from . import thread_actions
from . import messages as smsg

PREFIX_RECEIVED = ".recu-"

# The secret of an attachment's read tokens: per process, the database keeps
# nothing of it; a restart invalidates the tokens in flight (2 h at most,
# `domain/tokens.py`).
_SECRET_TOKENS = secrets.token_bytes(32)


def token_for(thread_id: int, piece_id: int) -> str:
    """A read token for THIS attachment: the interface's `<video>` tag carries it
    in the URL, it cannot carry headers.
    """
    return djetons.sign(_SECRET_TOKENS, thread_id, piece_id,
                          int(clock.now_dt().timestamp()))


def token_valid(token: str, thread_id: int, piece_id: int) -> bool:
    return djetons.verify(_SECRET_TOKENS, token, thread_id, piece_id,
                            int(clock.now_dt().timestamp()))


def dossier(config) -> Path:
    d = Path(getattr(config, "pieces").dossier)
    d.mkdir(mode=0o700, parents=True, exist_ok=True)
    return d


async def receive(stream: AsyncIterator[bytes], target: Path, maximum: int) -> tuple[int, str, bytes]:
    """Writes the stream into `cible` (mode 600); returns (size, sha256, first
    bytes). Beyond `maximum`, stops and raises the 413 refusal; the partial
    file is to be erased by the caller.
    """
    taille, fingerprint, start = 0, hashlib.sha256(), b""
    fd = os.open(target, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(fd, "wb") as f:
        async for chunk in stream:
            if not chunk:
                continue
            taille += len(chunk)
            if taille > maximum:
                rules.check_taille(taille, maximum)
            if len(start) < rules.HEADER:
                start += chunk[:rules.HEADER - len(start)]
            fingerprint.update(chunk)
            f.write(chunk)
    return taille, fingerprint.hexdigest(), start


async def deposit(db, config, t: Thread, stream: AsyncIterator[bytes], name_raw: Optional[str],
                  type_declared: Optional[str], allow_secret_like: bool,
                  among: Optional[list[int]] = None,
                  affichage: Optional[str] = None) -> tuple[int, int]:
    """Deposits an attachment on behalf of the human in thread `t`; returns
    (attachment id, carrier message id).
    """
    acteur = await smsg.human_who_writes(db, t, among)
    return await _deposit(db, config, t, acteur, stream, name_raw, type_declared,
                          allow_secret_like, affichage)


async def deposit_agent(db, config, acteur: Actor, t: Thread, me: Optional[Participant],
                        stream: AsyncIterator[bytes], name_raw: Optional[str],
                        type_declared: Optional[str],
                        allow_secret_like: bool,
                        affichage: Optional[str] = None) -> tuple[int, int]:
    """Deposits an attachment on behalf of the agent session `acteur` (`agora
    joindre`); guards of a session's write (non-participant 403, archived
    thread, closed thread 409) before reading the body. The carrier message is
    signed by the session: its delivery and wake-ups are those of an agent
    message. Returns (attachment id, carrier message id).
    """
    smsg.decide_write(acteur, await thread_actions.kinds_of(db, t, me, acteur), t)
    return await _deposit(db, config, t, acteur, stream, name_raw, type_declared,
                          allow_secret_like, affichage)


def _extract_sketch_lines(path: Path) -> list[str]:
    """Reads the optional `agora:croquis` chunk of a PNG without loading its
    `IDAT` pixels into memory.
    """
    try:
        with open(path, "rb") as fh:
            scene = dcroquis.extract_png_scene_stream(fh)
    except OSError:
        return []
    return dcroquis.sketch_carrier_lines(scene)


async def _deposit(db, config, t: Thread, acteur: Actor, stream: AsyncIterator[bytes],
                   name_raw: Optional[str], type_declared: Optional[str],
                   allow_secret_like: bool,
                   affichage: Optional[str] = None) -> tuple[int, int]:
    """The deposit, once the author is admitted: receive, check, write.
    `affichage`: that of the carrier, already resolved.
    """
    d = dossier(config)
    received_one = d / f"{PREFIX_RECEIVED}{secrets.token_hex(8)}"
    try:
        taille, sha, start = await receive(stream, received_one, getattr(config, "pieces").taille_max)
        rules.check_taille(taille, getattr(config, "pieces").taille_max)
        type_ = rules.check_type(start, type_declared)
        nom = rules.clean_name(name_raw, type_)
        sketch_lines = (await asyncio.to_thread(_extract_sketch_lines, received_one)
                          if type_ == "image/png" else [])
        return await pdb.create(
            db, t.id, acteur.agent_id, nom, type_, taille, sha, received_one, d,
            lambda pid: rules.carrier_text(
                nom, taille, type_, thread=t.id, piece_id=pid,
                sketch_lines=sketch_lines or None),
            clock.now(), None, session_id=acteur.session_id, affichage=affichage)
    finally:
        try:
            received_one.unlink()
        except FileNotFoundError:
            pass


def _read_start(f: Path, n: int) -> bytes:
    with open(f, "rb") as fh:
        return fh.read(n)


async def recompute_type(db, config, piece: dict) -> str:
    """The effective type of an attachment left generic: the video was not
    recognized when deposited, and no row migrates. Reads its first bytes
    again: recognized, the type is set in the database (once: the next deposit
    already reads right) and holds for the response; unknown or missing file,
    the generic one. The `piece` dict follows (the views return it).
    """
    if piece.get("type") != rules.GENERIC:
        return piece["type"]
    f = pdb.file(Path(getattr(config, "pieces").dossier), piece["id"])
    try:
        start = await asyncio.to_thread(_read_start, f, rules.HEADER)
    except OSError:
        return rules.GENERIC
    type_ = rules.detect_type(start)
    if type_ is None:
        return rules.GENERIC
    await pdb.set_type(db, piece["id"], type_)
    piece["type"] = type_
    return type_


async def read_one(db, config, thread_id: int, piece_id: int,
               since: Optional[str] = None) -> tuple[Path, dict]:
    """The file and headers of an attachment of the thread (the thread scope is
    checked by the route); 404 / 410 otherwise. An attachment left generic is
    re-examined: the video deposited before its recognition is served with its
    real type. `depuis`: `domain/participant.lit_depuis`.
    """
    p = await pdb.get(db, piece_id)
    refusal = rules.refusal_reading(rules.decide_reading(p, thread_id=thread_id, since=since),
                                 thread_id=thread_id, piece_id=piece_id)
    if refusal is not None:
        raise refusal
    f = pdb.file(Path(getattr(config, "pieces").dossier), p["id"])
    if not f.is_file():
        raise rules.refusal_missing(thread_id=thread_id, piece_id=piece_id)
    return f, rules.headers_reading(p["nom"], await recompute_type(db, config, p))


async def page(db, thread_id: int, after: Optional[int], limit: int,
               recent: bool = False, archives: bool = False,
               since: Optional[str] = None) -> tuple[
        list[dict], int, bool, Optional[str]]:
    """The readable attachments of the thread, paginated, next cursor computed
    (pattern of `services/documents.page`); archived ones with `archives`.
    """
    rows, total, more = await pdb.page(db, thread_id, after, limit, recent, archives, since)
    return rows, total, more, str(rows[-1]["id"]) if more and rows else None


async def _thread_attachment(db, t: Thread, piece_id: int) -> dict:
    p = await pdb.get(db, piece_id)
    if p is None or p["thread_id"] != t.id:
        raise rules.refusal_reading("inconnue", thread_id=t.id, piece_id=piece_id)
    return p


async def archiver(db, acteur: Actor, t: Thread, piece_id: int, archiver: bool = True) -> dict:
    """(Nothing is deleted.) Archives the attachment, or restores it (`archiver`
    false), after the caller's admission (`services/deposits`). An agent, its
    own; the human, any attachment. The file stays: it is still readable, the
    thread list hides it unless `?archives=true`. An attachment deposited in a
    document lives in its block (409 `piece_de_document`). Already in the
    target state: nothing (`deja`). Returns `{id, thread_id, nom, archive_le,
    archive_par, deja}`.
    """
    p = await _thread_attachment(db, t, piece_id)
    rules.reject_document_deletion(p, thread_id=t.id)
    sdepots.check_right(acteur, "piece", piece_id, t, p["created_by"])
    done = await pdb.set_archive(db, piece_id, clock.now() if archiver else None,
                                   acteur.signataire if archiver else None)
    p = await pdb.get(db, piece_id)
    return {"id": piece_id, "thread_id": t.id, "nom": p["nom"], "archive_le": p["archive_le"],
            "archive_par": p["archive_par"], "deja": not done}


async def erase(db, config, acteur: Actor, t: Thread, piece_id: int, raison: str) -> dict:
    """The real deletion, for a published secret: the human only (the route),
    `raison` mandatory (422 `motif_requis`). The file is removed from disk; the
    carrier message, if there is one, is erased with that reason (an attachment
    deposited in a document keeps its row: reading it says it is missing).
    Returns `{id, nom, deleted, fichier_retire}`.
    """
    raison = sdepots.erase_reason(raison)
    p = await _thread_attachment(db, t, piece_id)
    sdepots.check_right(acteur, "piece", piece_id, t, p["created_by"])
    removed = await pdb.remove_item(db, p, Path(getattr(config, "pieces").dossier), acteur.signataire,
                                 f"{deposit_rules.attachment_reason()} : {raison}", clock.now())
    # Thumbnails and preview go with the file.
    sapercus.remove(config, piece_id)
    return {"id": piece_id, "thread_id": t.id, "nom": p["nom"], "deleted": True,
            "fichier_retire": removed}
