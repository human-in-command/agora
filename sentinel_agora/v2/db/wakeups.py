"""Scheduled wake-ups of a thread (v49): the `reveils` table and its accesses. The
rules (command parsing, next deadline, catch-up, stop) are pure:
`domain/reveils.py`; the loop and actions: `services/reveils.py`.

A wake-up belongs to a thread and bears a number there (`numero`, 1, 2, … in
the thread: "Wake-up 3", `agora reveil-retirer <thread> 3`). Its state: `actif`
(a next deadline `prochain_a`), then `fini` (the last occurrence has rung),
`retire` (by a participant or the human) or `arrete` (closed or archived
thread, nobody left to deliver to): `fin_raison` says so. The next deadline
lives in the database: a restart resumes where it was, and the loop only
replays one (`domain/reveils.suivante`).

Each write (set, occurrence, stop) sets the wake-up AND its thread line (event
`reveil`) in the SAME transaction; the occurrence is claimed by its next
deadline (`UPDATE … WHERE prochain_a = ?`): two concurrent passes only write
one. The line text is composed by the caller (`db` does not know
`domain/events`), that of setting by a `texte_fn(numero)`: the number is only
known inside the transaction.
"""

from __future__ import annotations

from typing import Callable, Optional

from . import messages
from .messages.messages import NO_LINE

# One statement per element: the migration runs them one by one in ITS
# transaction, a new database receives them in the full script. The bounds are
# those of `domain/reveils` (TEXTE_BASE_MAX, INTERVALLE_MIN_S, ETATS):
# test_reveils.py checks it.
SQL_V49 = (
    """CREATE TABLE reveils (
    id               INTEGER PRIMARY KEY,
    thread_id        INTEGER NOT NULL REFERENCES threads(id),
    numero           INTEGER NOT NULL CHECK (numero > 0),
    texte            TEXT NOT NULL CHECK (length(texte) BETWEEN 1 AND 300),
    premier_a        TEXT NOT NULL,
    intervalle_s     INTEGER CHECK (intervalle_s IS NULL OR intervalle_s >= 60),
    fin_a            TEXT NOT NULL CHECK (fin_a >= premier_a),
    prochain_a       TEXT,
    fois             INTEGER NOT NULL DEFAULT 0 CHECK (fois >= 0),
    dernier_a        TEXT,
    dernier_message  INTEGER REFERENCES messages(id),
    dernier_livre_a  INTEGER CHECK (dernier_livre_a IS NULL OR dernier_livre_a >= 0),
    pose_par_agent   INTEGER NOT NULL REFERENCES agents(id),
    pose_par_session INTEGER REFERENCES sessions(id),
    pose_le          TEXT NOT NULL,
    etat             TEXT NOT NULL DEFAULT 'actif'
                     CHECK (etat IN ('actif','fini','retire','arrete')),
    fin_raison       TEXT,
    fini_le          TEXT,
    UNIQUE (thread_id, numero),
    CHECK ((etat = 'actif') = (prochain_a IS NOT NULL)),
    CHECK ((etat = 'actif') = (fini_le IS NULL))
) STRICT""",
    "CREATE INDEX ix_reveils_echeance ON reveils(prochain_a) WHERE etat = 'actif'",
)

TABLES_V49 = ("reveils",)

# MIGRATION v55 (taken here, nothing else has it): `reveils` rebuilt (SQLite
# does not change a CHECK in place) for (1) the `jours` column of a wake-up
# "every Monday at 09:00" (ISO numbers, "1,3"; `intervalle_s` stays NULL), (2)
# a text at the cap of a message (a preset fits in it:
# `domain/reveils.TEXTE_BASE_MAX`, wide so as not to rebuild if
# `messages.content_max` goes up). No table references `reveils`. The rows pass
# as is, `jours` empty. Same block for the new database (it goes through v49
# then this rebuild, empty).
SQL_V55 = (
    """CREATE TABLE reveils_v55 (
    id               INTEGER PRIMARY KEY,
    thread_id        INTEGER NOT NULL REFERENCES threads(id),
    numero           INTEGER NOT NULL CHECK (numero > 0),
    texte            TEXT NOT NULL CHECK (length(texte) BETWEEN 1 AND 200000),
    premier_a        TEXT NOT NULL,
    intervalle_s     INTEGER CHECK (intervalle_s IS NULL OR intervalle_s >= 60),
    jours            TEXT CHECK (jours IS NULL OR (intervalle_s IS NULL
                                 AND length(jours) BETWEEN 1 AND 13)),
    fin_a            TEXT NOT NULL CHECK (fin_a >= premier_a),
    prochain_a       TEXT,
    fois             INTEGER NOT NULL DEFAULT 0 CHECK (fois >= 0),
    dernier_a        TEXT,
    dernier_message  INTEGER REFERENCES messages(id),
    dernier_livre_a  INTEGER CHECK (dernier_livre_a IS NULL OR dernier_livre_a >= 0),
    pose_par_agent   INTEGER NOT NULL REFERENCES agents(id),
    pose_par_session INTEGER REFERENCES sessions(id),
    pose_le          TEXT NOT NULL,
    etat             TEXT NOT NULL DEFAULT 'actif'
                     CHECK (etat IN ('actif','fini','retire','arrete')),
    fin_raison       TEXT,
    fini_le          TEXT,
    UNIQUE (thread_id, numero),
    CHECK ((etat = 'actif') = (prochain_a IS NOT NULL)),
    CHECK ((etat = 'actif') = (fini_le IS NULL))
) STRICT""",
    "INSERT INTO reveils_v55 (id, thread_id, numero, texte, premier_a, intervalle_s, fin_a, "
    "prochain_a, fois, dernier_a, dernier_message, dernier_livre_a, pose_par_agent, "
    "pose_par_session, pose_le, etat, fin_raison, fini_le) "
    "SELECT id, thread_id, numero, texte, premier_a, intervalle_s, fin_a, prochain_a, fois, "
    "dernier_a, dernier_message, dernier_livre_a, pose_par_agent, pose_par_session, pose_le, "
    "etat, fin_raison, fini_le FROM reveils",
    "DROP TABLE reveils",
    "ALTER TABLE reveils_v55 RENAME TO reveils",
    "CREATE INDEX ix_reveils_echeance ON reveils(prochain_a) WHERE etat = 'actif'",
)

_COLS = ("r.id, r.thread_id, r.number AS numero, r.body AS texte, r.first_at_time AS premier_a, "
         "r.interval_seconds AS intervalle_s, r.days AS jours, r.ends_at AS fin_a, "
         "r.next_at AS prochain_a, r.times AS fois, r.last_at_time AS dernier_a, "
         "r.last_message AS dernier_message, r.last_delivered_at AS dernier_livre_a, "
         "r.set_by_agent AS pose_par_agent, r.set_by_session AS pose_par_session, "
         "r.set_on AS pose_le, r.state AS etat, r.end_reason AS fin_raison, "
         "r.finished_at AS fini_le, "
         "a.name AS pose_par_nom, a.agent_type AS pose_par_type, "
         "mc.name AS pose_par_machine, "
         "s.code AS pose_par_code, s.role AS pose_par_role")
_FROM = ("wakeups r JOIN agents a ON a.id = r.set_by_agent "
         "JOIN machines mc ON mc.id = a.machine_id "
         "LEFT JOIN sessions s ON s.id = r.set_by_session")


async def poser(db, thread_id: int, texte: str, first_time: str, intervalle_s: Optional[int],
                ends_at: str, agent_id: int, session_id: Optional[int], now: str,
                body_fn: Callable[[int], tuple[str, dict]],
                jours: Optional[str] = None) -> tuple[int, int]:
    """The wake-up and its set line (`texte_fn(numero)` -> (text, values)), in ONE
    transaction; the line is caused by the setting session (its inbox does not
    return it to it, the other participants receive it). Returns (number, line
    id).
    """
    async with db.transaction() as con:
        cur = await con.execute("SELECT coalesce(max(number), 0) + 1 FROM wakeups "
                                "WHERE thread_id = ?", (thread_id,))
        numero = (await cur.fetchone())[0]
        await con.execute(
            "INSERT INTO wakeups (thread_id, number, body, first_at_time, interval_seconds, days, "
            "ends_at, next_at, set_by_agent, set_by_session, set_on) "
            "VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
            (thread_id, numero, texte, first_time, intervalle_s, jours, ends_at, first_time,
             agent_id, session_id, now))
        contenu, data = body_fn(numero)
        mid = await messages.insert_system(con, thread_id, contenu, now,
                                           caused_by_agent=agent_id,
                                           caused_by_session=session_id,
                                           event="reveil", event_data=data)
    return numero, mid


async def of_thread(db, thread_id: int, tous: bool = False) -> list[dict]:
    """The wake-ups of the thread, by number: the active ones, or all (`tous`)."""
    filtering = "" if tous else "AND r.state = 'actif' "
    return await db.fetchall(f"SELECT {_COLS} FROM {_FROM} WHERE r.thread_id = ? {filtering}"
                             "ORDER BY r.number", (thread_id,))


async def next_of_threads(db, thread_ids: list[int]) -> dict[int, dict]:
    """The active wake-up with the next deadline of each thread of the page: the
    thread list and "For You" only show the date: {thread_id: {a, texte}},
    threads without an active wake-up absent. The thread sheet stays the only
    full view (`du_fil`).
    """
    out: dict[int, dict] = {}
    for i in range(0, len(thread_ids), 500):
        chunk = thread_ids[i:i + 500]
        rows = await db.fetchall(
            "SELECT thread_id, next_at AS prochain_a, body AS texte FROM wakeups "
            f"WHERE state = 'actif' AND thread_id IN ({','.join('?' * len(chunk))}) "
            "ORDER BY next_at, id", tuple(chunk))
        for r in rows:
            out.setdefault(r["thread_id"], {"a": r["prochain_a"], "texte": r["texte"]})
    return out


async def recently_terminated(db, thread_id: int, depuis: str) -> list[dict]:
    """The wake-ups finished, removed or stopped of the thread since `depuis`
    (UTC), from most recent to oldest.
    """
    return await db.fetchall(f"SELECT {_COLS} FROM {_FROM} WHERE r.thread_id = ? "
                             "AND r.state <> 'actif' AND r.finished_at >= ? "
                             "ORDER BY r.finished_at DESC, r.number DESC", (thread_id, depuis))


async def one(db, thread_id: int, numero: int) -> Optional[dict]:
    return await db.fetchone(f"SELECT {_COLS} FROM {_FROM} WHERE r.thread_id = ? "
                             "AND r.number = ?", (thread_id, numero))


async def dus(db, now: str) -> list[dict]:
    """The active wake-ups whose deadline has passed, with the state of their
    thread, from most overdue to least overdue.
    """
    return await db.fetchall(
        f"SELECT {_COLS}, t.state AS etat_fil, t.scope AS scope_fil FROM {_FROM} "
        "JOIN threads t ON t.id = r.thread_id "
        "WHERE r.state = 'actif' AND r.next_at <= ? ORDER BY r.next_at, r.id", (now,))


async def on_closed_threads(db) -> list[dict]:
    """The still active wake-ups of a thread that is no longer open (closed by a
    path that does not stop them itself: the loop catches up).
    """
    return await db.fetchall(
        f"SELECT {_COLS}, t.state AS etat_fil, t.scope AS scope_fil FROM {_FROM} "
        "JOIN threads t ON t.id = r.thread_id "
        "WHERE r.state = 'actif' AND t.state <> 'ouvert' ORDER BY r.id")


async def jouer(db, wakeup_id: int, expected_at: str, contenu: str, data: dict,
                prochain: Optional[str], delivered_time: int, now: str) -> Optional[int]:
    """An occurrence: the thread line (without cause: it goes to ALL participants,
    including the session that set the wake-up) and the wake-up state, if the
    deadline `prevu` is still its own. Without `prochain`, it was the last:
    `fini`. Returns the line id, or None (already played, removed or stopped
    meanwhile).
    """
    async with db.transaction() as con:
        if prochain is None:
            cur = await con.execute(
                "UPDATE wakeups SET times = times + 1, last_at_time = ?, last_delivered_at = ?, "
                "next_at = NULL, state = 'fini', end_reason = 'fin_atteinte', finished_at = ? "
                "WHERE id = ? AND state = 'actif' AND next_at = ?",
                (now, delivered_time, now, wakeup_id, expected_at))
        else:
            cur = await con.execute(
                "UPDATE wakeups SET times = times + 1, last_at_time = ?, last_delivered_at = ?, "
                "next_at = ? WHERE id = ? AND state = 'actif' AND next_at = ?",
                (now, delivered_time, prochain, wakeup_id, expected_at))
        if cur.rowcount != 1:
            return None
        cur = await con.execute("SELECT thread_id FROM wakeups WHERE id = ?", (wakeup_id,))
        thread_id = (await cur.fetchone())[0]
        mid = await messages.insert_system(con, thread_id, contenu, now,
                                           event="reveil", event_data=data)
        await con.execute("UPDATE wakeups SET last_message = ? WHERE id = ?",
                          (mid, wakeup_id))
    return mid


async def stop_all(db, wakeup_id: int, etat: str, raison: str, contenu: str, data: dict,
                  now: str, caused_by_agent: Optional[int] = None,
                  caused_by_session: Optional[int] = None) -> Optional[int]:
    """Stops an active wake-up (`retire` or `arrete`, `raison`: the key) and
    writes its line, in ONE transaction. Returns the line id, or None if it was
    no longer active, `SANS_LIGNE` if the line could not be written.
    """
    async with db.transaction() as con:
        cur = await con.execute(
            "UPDATE wakeups SET state = ?, end_reason = ?, finished_at = ?, next_at = NULL "
            "WHERE id = ? AND state = 'actif'", (etat, raison, now, wakeup_id))
        if cur.rowcount != 1:
            return None
        cur = await con.execute("SELECT thread_id FROM wakeups WHERE id = ?", (wakeup_id,))
        thread_id = (await cur.fetchone())[0]
        mid = await messages.insert_system(con, thread_id, contenu, now,
                                           caused_by_agent=caused_by_agent,
                                           caused_by_session=caused_by_session,
                                           event="reveil", event_data=data)
        # in a closed thread the line is not written, the wake-up is stopped
        # anyway: `SANS_LIGNE`, not None (None: not active).
        return NO_LINE if mid is None else mid


async def recipients(db, thread_id: int, type_human: str) -> list[dict]:
    """The OPEN agent sessions (not the human) whose inbox receives a line of this
    thread: participation at session level, or of the whole agent (all its open
    sessions): the inbox rule (`db/delivery/inbox._MSG_VISIBLE`). With, for
    each, its push pause: paused, the line is put in its inbox but not dropped.
    A dead conversation of an open session counts: the connector relaunches it.
    """
    return await db.fetchall(
        "SELECT DISTINCT s.id AS session_id, s.agent_id, a.name, s.code, s.role, "
        "s.push_paused_at "
        "FROM thread_participants p JOIN agents a ON a.id = p.agent_id AND a.agent_type <> ? "
        "JOIN sessions s ON s.agent_id = p.agent_id AND s.ended_at IS NULL "
        "  AND (p.session_id IS NULL OR p.session_id = s.id) "
        "WHERE p.thread_id = ? ORDER BY s.id", (type_human, thread_id))


async def received(db, thread_id: int, message_ids: list[int], type_human: str) -> dict[int, int]:
    """Per wake-up line, the number of agent sessions that have RECEIVED it
    (dropped into their context by their delivering process, or served in
    reading): `thread_receipts.received_upto` beyond the line, participation
    that could see it (`reads_from`).
    """
    if not message_ids:
        return {}
    lignes = await db.fetchall(
        "SELECT r.session_id, r.received_upto AS upto, min(p.reads_from) AS reads_from "
        "FROM thread_receipts r JOIN sessions s ON s.id = r.session_id "
        "JOIN agents a ON a.id = s.agent_id AND a.agent_type <> ? "
        "JOIN thread_participants p ON p.thread_id = r.thread_id AND p.agent_id = s.agent_id "
        "  AND (p.session_id IS NULL OR p.session_id = r.session_id) "
        "WHERE r.thread_id = ? "
        "GROUP BY r.session_id", (type_human, thread_id))
    return {mid: sum(1 for x in lignes if x["upto"] >= mid and mid >= x["reads_from"])
            for mid in message_ids}


def wakeup_active(thread_ref: str) -> str:
    """`NOT EXISTS (...)`: thread `thread_ref` (SQL expression) carries no active
    wake-up. Freshness neither cold-closes nor archives a thread that carries
    one ("a thread that has an active wake-up does not cold-close"); its stop
    (end, removal) gives the thread back to ordinary freshness.
    """
    return ("NOT EXISTS (SELECT 1 FROM wakeups rv WHERE rv.thread_id = " + thread_ref
            + " AND rv.state = 'actif')")
