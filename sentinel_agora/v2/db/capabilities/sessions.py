"""Sessions, capability views. Split out of `db/capabilities.py`."""

from __future__ import annotations

import asyncio
import json
from typing import Optional

from ...domain.session import Session
from .. import communs
from .decode_json import decode_json


async def set_session_poste(db, session_id: int, declaration: dict) -> None:
    """What the machine's connector declares about the session (its whole session
    scope), the `poste` key of `sessions.capacites`; the rest (what hooks
    declared before) is kept as is and ignored by the computation.
    """
    await db.write(
        "UPDATE sessions SET capabilities = json_set(coalesce(capabilities, '{}'), '$.poste', "
        "json(?)) WHERE id = ?", (json.dumps(declaration, ensure_ascii=False), session_id))


_SESSION_COLS = ("s.id, s.code, s.role, s.agent_id, s.wake_mode, s.adapter, "
                 "s.ended_at, s.started_at, s.last_seen_at, s.last_pulse_at, s.pulse_state, "
                 "s.waiting_until, s.push_paused_at, s.relaunch_state, "
                 "s.capabilities AS capacites, s.installation_id, s.tool_account_id AS compte_id, "
                 "s.model AS modele, s.context_used AS contexte_utilise, s.context_max AS contexte_max, s.in_turn AS en_tour, s.measured_at AS mesure_le, "
                 "s.measured_for AS mesure_du, s.reasoning AS raisonnement, "
                 # The measurement contract (nature of the value, stated
                 # failure of its read).
                 "s.nature, s.metric_state AS mesure_etat, s.metric_reason AS mesure_raison, "
                 "s.presence, s.presence_note, s.presence_at, s.shell, "
                 # What is needed to terminate a session outside a spawn (key,
                 # pid, folder), and the "Sessions" view (end, delivering
                 # process).
                 "s.session_key, s.pid, s.cwd, s.end_reason, s.deliverer AS livreur, s.relaunch_of, "
                 "s.delivery_blocked AS livraison_bloquee, s.delivery_blocked_at AS livraison_bloquee_a, "
                 "a.agent_type, a.name, a.repo, m.name AS machine, m.id AS machine_id, "
                 # Who it belongs to (the machine's owner).
                 "m.system AS systeme, m.owner_user_id AS proprietaire")
_SESSION_FROM = communs.SESSIONS_AGENTS_MACHINES


def _session_row(r: dict) -> dict:
    r = dict(r)
    r["capacites"] = decode_json(r.get("capacites"))
    r["systeme"] = decode_json(r.get("systeme"))     # the machine's
    return r


async def session(db, session_id: int) -> Optional[Session]:
    """A session, with what is needed to compute its capabilities (type, mode,
    declaration).
    """
    r = await db.fetchone(f"SELECT {_SESSION_COLS} {_SESSION_FROM} WHERE s.id = ?",
                          (session_id,))
    return Session.depuis_row(_session_row(r)) if r else None


async def sessions(db, session_ids: list[int]) -> dict[int, Session]:
    """Several sessions in one query (participants of a thread)."""
    ids = sorted({i for i in session_ids if i is not None})
    if not ids:
        return {}
    marks = ",".join("?" * len(ids))
    rows = await db.fetchall(f"SELECT {_SESSION_COLS} {_SESSION_FROM} WHERE s.id IN ({marks})",
                             tuple(ids))

    def build() -> dict[int, Session]:
        return {r["id"]: Session.depuis_row(_session_row(r)) for r in rows}

    # Decoding thousands of rows holds the event loop: not on it.
    return await asyncio.to_thread(build) if len(rows) > 500 else build()


async def sessions_ouvertes(db) -> list[Session]:
    """All open sessions, by machine then agent (Machines view)."""
    rows = await db.fetchall(
        f"SELECT {_SESSION_COLS} {_SESSION_FROM} WHERE s.ended_at IS NULL "
        "ORDER BY m.name, a.name, s.id")
    return [Session.depuis_row(_session_row(r)) for r in rows]


async def host_sessions(db, machine_id: int) -> list[dict]:
    """The open sessions of ONE machine, with what is needed to recognize them on
    the machine (type, tool session key, pid).
    """
    return await db.fetchall(
        "SELECT s.id AS session_id, s.code, a.agent_type, s.adapter, s.session_key, s.pid, "
        "s.measured_at AS mesure_le, s.deliverer AS livreur FROM sessions s JOIN agents a ON a.id = s.agent_id "
        "WHERE a.machine_id = ? AND s.ended_at IS NULL ORDER BY s.id", (machine_id,))


async def measured_sessions(db) -> list[Session]:
    """The open sessions that have measured something ("For You" gauge), fullest
    first (in absolute value; the caller sorts by percentage).
    """
    rows = await db.fetchall(
        f"SELECT {_SESSION_COLS} {_SESSION_FROM} WHERE s.ended_at IS NULL "
        "AND s.measured_at IS NOT NULL ORDER BY s.context_used DESC, s.id")
    return [Session.depuis_row(_session_row(r)) for r in rows]


async def session_folders(db, machine_id: int, limit_value: int = 300) -> list[str]:
    """The working folders (`sessions.cwd`) of the sessions of the agents of this
    machine, distinct, most recently seen first. Any agent, any tool; closed
    ones included (a repository one worked in yesterday remains a repository).
    """
    rows = await db.fetchall(
        "SELECT s.cwd, max(coalesce(s.last_seen_at, s.started_at)) AS vu FROM sessions s "
        "JOIN agents a ON a.id = s.agent_id WHERE a.machine_id = ? AND s.cwd IS NOT NULL "
        "AND s.cwd <> '' GROUP BY s.cwd ORDER BY vu DESC LIMIT ?", (machine_id, limit_value))
    return [r["cwd"] for r in rows]


async def recent_sessions(db, since: str) -> list[Session]:
    """("Sessions" view) All the open sessions, and those ended since `depuis`
    (ISO timestamp), whatever their threads.
    """
    rows = await db.fetchall(
        f"SELECT {_SESSION_COLS} {_SESSION_FROM} "
        "WHERE s.ended_at IS NULL OR s.ended_at >= ? ORDER BY s.id", (since,))
    return [Session.depuis_row(_session_row(r)) for r in rows]


async def session_threads(db, session_ids: list[int]) -> list[dict]:
    """For each session, the threads where it participates AT SESSION LEVEL
    (`participe` 1, `par_session` 1), plus those where it wrote without being
    (any longer) a participant: an ended session has left its threads, its
    messages stay. An open session also participates through its agent's row
    (`session_id` NULL: all its sessions are woken there): `participe` 1,
    `par_session` 0 if it is not there in its own name too. Rows `{session_id,
    thread_id, subject, state, participe, par_session}`.
    """
    ids = sorted({i for i in session_ids if i is not None})
    if not ids:
        return []
    marks = ",".join("?" * len(ids))
    return await db.fetchall(
        "SELECT x.session_id, t.id AS thread_id, t.subject, t.state, "
        "max(x.participe) AS participe, max(x.par_session) AS par_session FROM ("
        f"  SELECT tp.session_id, tp.thread_id, 1 AS participe, 1 AS par_session "
        f"  FROM thread_participants tp WHERE tp.session_id IN ({marks}) "
        "  UNION ALL "
        f"  SELECT s.id, tp.thread_id, 1, 0 FROM thread_participants tp "
        f"  JOIN sessions s ON s.agent_id = tp.agent_id "
        f"  WHERE tp.session_id IS NULL AND s.ended_at IS NULL AND s.id IN ({marks}) "
        "  UNION ALL "
        f"  SELECT DISTINCT mg.author_session, mg.thread_id, 0, 0 FROM messages mg "
        f"  WHERE mg.author_session IN ({marks}) AND mg.kind <> 'systeme'"
        ") x JOIN threads t ON t.id = x.thread_id "
        "GROUP BY x.session_id, t.id ORDER BY x.session_id, t.id",
        (*ids, *ids, *ids))


async def latest_messages(db, session_ids: list[int]) -> dict[int, str]:
    """The last message WRITTEN by each session (excluding system lines, deleted
    ones included: it is activity), `{id: date}`.
    """
    ids = sorted({i for i in session_ids if i is not None})
    if not ids:
        return {}
    marks = ",".join("?" * len(ids))
    rows = await db.fetchall(
        "SELECT author_session AS sid, max(created_at) AS le FROM messages "
        f"WHERE author_session IN ({marks}) AND kind <> 'systeme' GROUP BY author_session",
        tuple(ids))
    return {r["sid"]: r["le"] for r in rows}
