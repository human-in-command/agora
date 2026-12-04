"""Hand off a session (v52): the `relais` table and its accesses. The rules are
pure (`domain/relais.py`); the sequence (request, posting of the handoff, spawn
of the successor, transfer, end of the former one, abort):
`services/relais.py`.

One row per requested handoff. Its state: `passation` (the session must post
its handoff before `echeance`), `lancement` (the successor is spawned, action
`action_id`; it must declare itself before `echeance`), then `fait` (the
successor `releve_session` has taken over everything; `fin_mode` says what
became of the former one: `terminee`, `fermee` or `marquee` "handed off") or
`abandonne` (`raison`). A single active handoff per session: the partial unique
index settles two simultaneous requests. Each state transition is conditional
on the state read (`UPDATE … WHERE etat = ?`): the deadline loop and a
concurrent action only apply it once.

The handoff text lives in its row, bounded by the domain
(`relais.passation_max`, under the cap of a brief) and, more widely, by the
CHECK (`domain/relais.PASSATION_MAX_BASE`).
"""

from __future__ import annotations

import json
from typing import Optional

import aiosqlite

from . import identities

# One statement per element: migration 51 -> 52 runs them one by one in ITS
# transaction, a new database receives them in the full script. The states and
# bounds are those of `domain/relais`: test_relais.py checks it.
SQL_V52 = (
    """CREATE TABLE relais (
    id                INTEGER PRIMARY KEY,
    session_id        INTEGER NOT NULL REFERENCES sessions(id),
    agent_id          INTEGER NOT NULL REFERENCES agents(id),
    etat              TEXT NOT NULL DEFAULT 'passation'
                      CHECK (etat IN ('passation','lancement','fait','abandonne')),
    demandeur_kind    TEXT NOT NULL CHECK (demandeur_kind IN ('agent','humain','operateur')),
    demandeur_agent   INTEGER REFERENCES agents(id),
    demandeur_session INTEGER REFERENCES sessions(id),
    demandeur_handle  TEXT NOT NULL,
    demandeur_nom     TEXT,
    proprietaire      INTEGER,
    parametres        TEXT,
    passation         TEXT CHECK (passation IS NULL OR length(passation) <= 200000),
    action_id         INTEGER REFERENCES actions(id),
    releve_session    INTEGER REFERENCES sessions(id),
    fin_mode          TEXT CHECK (fin_mode IS NULL OR fin_mode IN ('terminee','fermee','marquee')),
    fin_action        INTEGER REFERENCES actions(id),
    raison            TEXT,
    demande_le        TEXT NOT NULL,
    echeance          TEXT,
    depose_le         TEXT,
    fait_le           TEXT,
    abandonne_le      TEXT,
    vu_le             TEXT,
    CHECK ((etat IN ('passation','lancement')) = (echeance IS NOT NULL)),
    CHECK ((etat = 'abandonne') = (abandonne_le IS NOT NULL)),
    CHECK ((etat = 'fait') = (fait_le IS NOT NULL)),
    CHECK (etat = 'passation' OR etat = 'abandonne' OR passation IS NOT NULL)
) STRICT""",
    "CREATE UNIQUE INDEX ux_relais_actif ON relais(session_id) "
    "WHERE etat IN ('passation', 'lancement')",
    "CREATE INDEX ix_relais_action ON relais(action_id) WHERE action_id IS NOT NULL",
    "CREATE INDEX ix_relais_releve ON relais(releve_session) WHERE releve_session IS NOT NULL",
)

TABLES_V52 = ("relais",)

# All columns except the handoff text (read apart), plus its length; and
# `retour_le`: the successor's first message in a thread after the transfer: it
# said it came back. Derived from messages, without a column: nothing to
# migrate, nothing to keep up to date.
_COLS = ("id, session_id, agent_id, state AS etat, requester_kind AS demandeur_kind, "
         "requester_agent AS demandeur_agent, requester_session AS demandeur_session, "
         "requester_handle AS demandeur_handle, requester_name AS demandeur_nom, "
         "owner AS proprietaire, parameters AS parametres, "
         "length(handoff_note) AS passation_longueur, action_id, "
         "successor_session AS releve_session, end_mode AS fin_mode, end_action AS fin_action, "
         "reason AS raison, requested_at AS demande_le, due_at AS echeance, "
         "deposited_at AS depose_le, done_at AS fait_le, abandoned_at AS abandonne_le, "
         "seen_on AS vu_le, "
         # (v89) The trigger, the measurement and the threshold of an automatic
         # handoff, the wait of the soft end.
         "trigger AS declencheur, trigger_context AS contexte_declenche, "
         "trigger_threshold AS seuil_declenche, wait_ends_at AS fin_attente_le, "
         "(SELECT min(m.created_at) FROM messages m "
         "WHERE m.author_session = handoffs.successor_session "
         "AND m.kind IN ('message', 'demande') AND m.deleted_at IS NULL "
         "AND handoffs.done_at IS NOT NULL AND m.created_at >= handoffs.done_at) AS retour_le")


def _line(r) -> Optional[dict]:
    if r is None:
        return None
    d = dict(r)
    try:
        d["parametres"] = json.loads(d["parametres"]) if d.get("parametres") else {}
    except ValueError:
        d["parametres"] = {}
    return d


async def create(db, *, session_id: int, agent_id: int, demandeur_kind: str,
                demandeur_agent: Optional[int], demandeur_session: Optional[int],
                demandeur_handle: str, requester_name: Optional[str],
                proprietaire: Optional[int], parametres: dict, due_at: str,
                now: str, declencheur: str = "manuel",
                triggered_context: Optional[int] = None,
                triggered_threshold: Optional[int] = None) -> Optional[int]:
    """The new handoff (`passation`); None if a handoff is already active for the
    session (the unique index settles it). `declencheur` (`manuel` or `auto`),
    and for an automatic handoff the measurement and threshold.
    """
    try:
        return await db.write(
            "INSERT INTO handoffs (session_id, agent_id, state, requester_kind, requester_agent, "
            "requester_session, requester_handle, requester_name, owner, parameters, "
            "requested_at, due_at, trigger, trigger_context, trigger_threshold) "
            "VALUES (?, ?, 'passation', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
            (session_id, agent_id, demandeur_kind, demandeur_agent, demandeur_session,
             demandeur_handle, requester_name, proprietaire,
             json.dumps(parametres, ensure_ascii=False), now, due_at, declencheur,
             triggered_context, triggered_threshold))
    except aiosqlite.IntegrityError:
        return None


async def get(db, relais_id: int) -> Optional[dict]:
    return _line(await db.fetchone(f"SELECT {_COLS} FROM handoffs WHERE id = ?", (relais_id,)))


async def active_of(db, session_id: int) -> Optional[dict]:
    """The active handoff (`passation` or `lancement`) of the session, if there is
    one.
    """
    return _line(await db.fetchone(
        f"SELECT {_COLS} FROM handoffs WHERE session_id = ? "
        "AND state IN ('passation', 'lancement')", (session_id,)))


async def last_of(db, session_id: int) -> Optional[dict]:
    """The latest handoff of the session, whatever its state."""
    return _line(await db.fetchone(f"SELECT {_COLS} FROM handoffs WHERE session_id = ? "
                                    "ORDER BY id DESC LIMIT 1", (session_id,)))


# A real chain has a few. The cap stops an abnormal loop, in addition to the
# already-seen link.
_STRING_MAX = 20


async def done_chain(db, session_id: Optional[int]) -> list[tuple[int, bool]]:
    """The session and its successive successors (`fait` handoffs), from the
    author to the last: `(id, vivante)`. `vivante`: null `ended_at`. Empty list
    if the session is unknown or absent. A cycle, or more than `_CHAINE_MAX`
    links, stops. The wake-up of a block follows this chain
    (`domain/decks.derniere_releve_vivante`).
    """
    if session_id is None:
        return []
    out: list[tuple[int, bool]] = []
    seen_ids: set[int] = set()
    cur: Optional[int] = session_id
    while cur is not None and cur not in seen_ids and len(out) < _STRING_MAX:
        seen_ids.add(cur)
        row = await db.fetchone("SELECT ended_at FROM sessions WHERE id = ?", (cur,))
        if row is None:
            break
        out.append((cur, row["ended_at"] is None))
        nxt = await db.fetchone(
            "SELECT successor_session AS releve_session FROM handoffs "
            "WHERE session_id = ? AND state = 'fait' "
            "AND successor_session IS NOT NULL ORDER BY id DESC LIMIT 1", (cur,))
        cur = nxt["releve_session"] if nxt else None
    return out


async def of_launch(db, action_id: int) -> Optional[dict]:
    return _line(await db.fetchone(f"SELECT {_COLS} FROM handoffs WHERE action_id = ?",
                                    (action_id,)))


async def of_the_end(db, action_id: int) -> Optional[dict]:
    return _line(await db.fetchone(f"SELECT {_COLS} FROM handoffs WHERE end_action = ?",
                                    (action_id,)))


async def handoff_note(db, relais_id: int) -> Optional[str]:
    r = await db.fetchone("SELECT handoff_note AS passation FROM handoffs WHERE id = ?", (relais_id,))
    return r["passation"] if r else None


async def deposit(db, relais_id: int, texte: str, now: str) -> bool:
    """The handoff text, once, as long as the handoff is waiting for it."""
    async with db.transaction() as con:
        cur = await con.execute(
            "UPDATE handoffs SET handoff_note = ?, deposited_at = ? WHERE id = ? "
            "AND state = 'passation' AND handoff_note IS NULL", (texte, now, relais_id))
        return cur.rowcount == 1


async def start_launch(db, relais_id: int, action_id: int, parametres: dict, due_at: str) -> bool:
    """`passation` -> `lancement`: the successor's action is created."""
    async with db.transaction() as con:
        cur = await con.execute(
            "UPDATE handoffs SET state = 'lancement', action_id = ?, parameters = ?, due_at = ? "
            "WHERE id = ? AND state = 'passation' AND handoff_note IS NOT NULL",
            (action_id, json.dumps(parametres, ensure_ascii=False), due_at, relais_id))
        return cur.rowcount == 1


async def abandon(db, relais_id: int, raison: str, now: str,
                     depuis: tuple = ("passation", "lancement")) -> bool:
    marks = ",".join("?" * len(depuis))
    async with db.transaction() as con:
        cur = await con.execute(
            f"UPDATE handoffs SET state = 'abandonne', reason = ?, abandoned_at = ?, due_at = NULL "
            f"WHERE id = ? AND state IN ({marks})", (raison[:500], now, relais_id, *depuis))
        return cur.rowcount == 1


async def transferer(db, relais_id: int, old_id: int, new_id: int,
                     now: str) -> Optional[list[int]]:
    """`lancement` -> `fait`, and the successor takes over the former one
    (`identities.relayer`), in ONE transaction: returns the threads that pass,
    or None if the handoff was no longer in `lancement` (nothing is done).
    """
    async with db.transaction() as con:
        cur = await con.execute(
            "UPDATE handoffs SET state = 'fait', successor_session = ?, done_at = ?, due_at = NULL "
            "WHERE id = ? AND state = 'lancement'", (new_id, now, relais_id))
        if cur.rowcount != 1:
            return None
        return await identities.relay_on(con, old_id, new_id)


async def set_successor(db, relais_id: int, session_id: int) -> None:
    """The successor of an aborted handoff that declared itself too late: noted,
    without transferring anything.
    """
    await db.write("UPDATE handoffs SET successor_session = ? WHERE id = ? AND successor_session IS NULL",
                   (session_id, relais_id))


async def set_end(db, relais_id: int, end_mode: str, end_action: Optional[int]) -> None:
    await db.write("UPDATE handoffs SET end_mode = ?, end_action = ? WHERE id = ?",
                   (end_mode, end_action, relais_id))


async def seen(db, relais_id: int, now: str) -> bool:
    """The human has read the abort, or the silent successor, in "For You"."""
    async with db.transaction() as con:
        cur = await con.execute(
            "UPDATE handoffs SET seen_on = ? WHERE id = ? AND state IN ('abandonne', 'fait') "
            "AND seen_on IS NULL",
            (now, relais_id))
        return cur.rowcount == 1


async def active(db) -> list[dict]:
    """The active handoffs, for the deadline loop."""
    rows = await db.fetchall(f"SELECT {_COLS} FROM handoffs "
                             "WHERE state IN ('passation', 'lancement') ORDER BY id")
    return [_line(r) for r in rows]


async def of_sessions(db, session_ids: list[int]) -> tuple[dict, dict]:
    """For the Sessions view: the latest handoff of each session (as the former
    one), and the handoff each is the successor of.
    """
    ids = sorted(set(session_ids))
    if not ids:
        return {}, {}
    marks = ",".join("?" * len(ids))
    old_ones: dict[int, dict] = {}
    for r in await db.fetchall(f"SELECT {_COLS} FROM handoffs WHERE session_id IN ({marks}) "
                               "ORDER BY id", tuple(ids)):
        old_ones[r["session_id"]] = _line(r)
    successors = {r["releve_session"]: _line(r) for r in await db.fetchall(
        f"SELECT {_COLS} FROM handoffs WHERE successor_session IN ({marks}) AND state = 'fait'",
        tuple(ids))}
    return old_ones, successors


async def links_successor(db, session_ids: list[int], proprietaire: Optional[int],
                       turns: int = 8) -> list[dict]:
    """The completed handoffs where one of the sessions is the successor, going up
    the chain (the relayed one may itself have been a successor):
    `releve_code`, `de_code`, `de_repo`, `proprietaire`. The handoffs of
    `proprietaire` only; at most `tours` links. No write.
    """
    departure_at = sorted({i for i in session_ids if i is not None})
    if proprietaire is None or not departure_at:
        return []
    # A single recursive query (before: one per link). `vues`: each session at
    # the first round that reaches it.
    rows = await db.fetchall(
        f"WITH RECURSIVE chaine(sid, tour) AS ("
        f"  VALUES {', '.join('(?, 0)' for _ in departure_at)} "
        "  UNION "
        "  SELECT r.session_id, c.tour + 1 FROM chaine c "
        "  JOIN handoffs r ON r.successor_session = c.sid "
        "  WHERE r.state = 'fait' AND r.owner = ? AND c.tour + 1 < ?), "
        "vues AS (SELECT sid, min(tour) AS tour FROM chaine GROUP BY sid) "
        "SELECT sr.code AS releve_code, so.code AS de_code, ao.repo AS de_repo, "
        "r.owner AS proprietaire FROM vues v "
        "JOIN handoffs r ON r.successor_session = v.sid "
        "JOIN sessions sr ON sr.id = r.successor_session "
        "JOIN sessions so ON so.id = r.session_id "
        "JOIN agents ao ON ao.id = so.agent_id "
        "WHERE r.state = 'fait' AND r.owner = ? ORDER BY v.tour, r.id",
        (*departure_at, proprietaire, turns, proprietaire))
    return [dict(r) for r in rows]


async def unseen_done_without_return(db, proprietaire: Optional[int]) -> list[dict]:
    """"For You": the completed handoffs whose successor has not written anything
    in a thread yet, unread, for the sessions of `proprietaire`; the caller
    keeps those whose delay has passed (`domain/relais.retour`).
    """
    if proprietaire is None:
        return []
    rows = await db.fetchall(f"SELECT * FROM (SELECT {_COLS} FROM handoffs WHERE state = 'fait' "
                             "AND seen_on IS NULL AND owner = ?) WHERE retour_le IS NULL "
                             "ORDER BY id", (proprietaire,))
    return [_line(r) for r in rows]


async def unseen_abandons(db, proprietaire: Optional[int]) -> list[dict]:
    """"For You": the aborted handoffs the human has not read yet, for the
    sessions of `proprietaire`.
    """
    if proprietaire is None:
        return []
    rows = await db.fetchall(f"SELECT {_COLS} FROM handoffs WHERE state = 'abandonne' "
                             "AND seen_on IS NULL AND owner = ? ORDER BY id",
                             (proprietaire,))
    return [_line(r) for r in rows]
