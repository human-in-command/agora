"""A secret entrusted from the interface (the user's decision, choice A):
delivered to the sessions of the thread's agents, then erased from the
database. Pure rules: `domain/secrets.py`; tables: `db/secrets.py`.

- `confier`: the human signed in to the interface, in their threads (the guards
  of the interface message: `messages.humain_qui_ecrit`). The recipients are
  frozen at send time: the open agent sessions of the thread served by their
  connector, admitted by the scope (no more mute to exclude, whoever no longer
  wants the thread has left it). None: 409 `aucun_destinataire`, nothing is
  written.
- `apres_accuse`: a session's acknowledgement (`livraison.accuser`) has passed
  the message: it has received it; if nothing else is waiting, the plaintext is
  erased at once.
- `passer` / `boucle`: every 60 s, the 24 h deadline and the ended recipients;
  then, after an erasure, the WAL journal is brought back to zero bytes
  (`db/secrets.purger_journal`).
- `effacer_du_message`: a deleted message takes its plaintext with it.

Nothing here logs the plaintext or the note: the journal lines only carry
numbers.
"""

from __future__ import annotations

import asyncio
import logging
from datetime import datetime
from typing import Optional

from .. import clock
from ..db import identities
from ..db import secrets as sdb
from ..db.threads import thread_scope as pdb
from ..domain import guard
from ..domain import secrets as rules
from ..domain.thread_row import Thread
from ..domain.thread_rules import motifs
from ..errors import AgoraError
from . import messages as smsg

logger = logging.getLogger("agora.v2.secrets")

INTERVAL_S = 60

# An erasure has happened since the last successful TRUNCATE checkpoint: the
# WAL journal may still hold page images with the plaintext. The process is the
# only one writing to the database. True at startup: a stop between an erasure
# and its purge leaves nothing.
_journal_to_purge = True


async def recipients(db, thread_id: int) -> list[int]:
    """The sessions that will receive the plaintext (see the module header)."""
    out = []
    for d in await sdb.recipients(db, thread_id, identities.HUMAN_TYPE):
        if thread_id in await pdb.refused_threads(db, d["agent_id"], [thread_id], d["session_id"]):
            continue
        out.append(d["session_id"])
    return out


async def entrust(db, config, t: Thread, secret_raw: Optional[str], note_raw: Optional[str],
                  among: Optional[list[int]] = None) -> int:
    """Writes the masked message and keeps the plaintext for delivery; returns the
    message id.
    """
    actor = await smsg.human_who_writes(db, t, among)
    plain = rules.validate_secret(secret_raw)
    note = rules.validate_note(note_raw)
    if note is not None:
        # The note is visible to all: the guard reads it like any thread text.
        guard.guard_text({"note": note}, actor.handle, str(t.id), motifs=motifs(config))
    sessions = await recipients(db, t.id)
    if not sessions:
        raise AgoraError(
            409, "aucun_destinataire",
            why=f"No agent session in thread {t.id} would receive the secret (none "
                "open and served by its connector).",
            what_to_do="Add or spawn a session in the thread, then entrust the secret.",
            thread_id=t.id)
    now_dt = clock.now_dt()
    human = actor.signataire
    _, mid = await sdb.create(db, t.id, actor.agent_id, rules.body_hidden(human, note), note,
                             plain, sessions, clock.format_dt(now_dt),
                             clock.format_dt(rules.expires_on(now_dt)))
    logger.info("secret confie dans le fil %s (message %s, %d session(s) destinataire(s))",
                t.id, mid, len(sessions))
    return mid


async def _erase_dus(db, secrets: list[dict], now_dt: datetime) -> list[int]:
    global _journal_to_purge
    now = clock.format_dt(now_dt)
    out = []
    for s in secrets:
        raison = rules.to_erase(now_dt, clock.parse(s["expire_le"]), s["etats"])
        if raison is not None and await sdb.erase(db, s["id"], raison, now):
            _journal_to_purge = True
            out.append(s["id"])
            logger.info("secret %s efface (%s)", s["id"], raison)
    return out


async def after_ack(db, session_id: int, upto: int,
                       now_dt: Optional[datetime] = None) -> list[int]:
    """The secrets that the session's acknowledgement up to `upto` makes it
    receive, erased at once if nothing else is waiting. Returns the erased
    secrets.
    """
    now_dt = now_dt or clock.now_dt()
    ids = await sdb.record_received(db, session_id, upto, clock.format_dt(now_dt))
    if not ids:
        return []
    return await _erase_dus(db, await sdb.pending(db, ids), now_dt)


async def erase_from_message(db, message_id: int) -> bool:
    """The message that announced a secret is deleted: the plaintext goes with it."""
    global _journal_to_purge
    sid = await sdb.of_message(db, message_id)
    if sid is None:
        return False
    done = await sdb.erase(db, sid, "message_supprime", clock.now())
    if done:
        _journal_to_purge = True
        logger.info("secret %s efface (message_supprime)", sid)
    return done


async def skip(db, now_dt: Optional[datetime] = None) -> dict:
    """One pass: the due secrets erased (deadline, ended recipients), then the WAL
    journal purged if needed. Returns the counts.
    """
    global _journal_to_purge
    now_dt = now_dt or clock.now_dt()
    erased_ones = await _erase_dus(db, await sdb.pending(db), now_dt)
    purge = None
    if _journal_to_purge:
        purge = await sdb.purge_journal(db)
        if purge:
            _journal_to_purge = False
    return {"effaces": erased_ones, "journal_purge": purge}


async def boucle(db, interval_s: float = INTERVAL_S, *,
                 delai_initial_s: float = 0.0) -> None:
    """Every `intervalle_s` seconds, one pass (with an optional initial offset at
    sweeper startup).
    """
    from ._loop import periodic_loop

    async def _step() -> None:
        c = await skip(db)
        if c["journal_purge"] is False:
            logger.info("secrets : journal WAL retenu par un lecteur, nouvel essai "
                        "dans %ss", interval_s)

    await periodic_loop(_step, interval_s, log=logger, nom="secrets",
                            delai_initial_s=delai_initial_s)
