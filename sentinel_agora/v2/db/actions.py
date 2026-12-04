"""The `actions` table: a single API.

Before this, two generations of actions had two parallel APIs on the same
table, same base columns: the older one
(`creer_action`/`action`/`finir_action`, without a target installation or
parent) and the newer one (`creer_action_c4`/`action_c4`/`finir_action_c4`,
with `cible_installation` and `parent_action`). Now a single API, with the
complete columns; the older callers (`services/metrics.py`, compaction) simply
pass `cible_installation`/`parent_action` as None.

The 8 readers below each returned a `dict` (or `list[dict]`/`dict[int, dict]`),
read by key by the services. They now return `Action` (`domain/action.py`),
read by attribute; `_action_row` only decodes the JSON of the columns before
building an `Action.depuis_row`.
"""

from __future__ import annotations

import json
from typing import Optional

from . import communs
from ..domain.action import Action, REQUESTED, CLOSED_STATES

_ACTION_COLS = ("x.id, x.type, x.target_session AS cible_session, x.target_installation AS cible_installation, "
                "x.requester_kind AS demandeur_kind, x.requester_agent AS demandeur_agent, x.requester_session AS demandeur_session, "
                "x.requester_handle AS demandeur_handle, x.origin_thread AS fil_origine, x.parent_action, x.depth AS profondeur, "
                "x.state AS etat, x.parameters AS parametres, x.result AS resultat, x.requested_at AS demande_le, x.finished_at AS fini_le")


def _json(v: Optional[str]) -> Optional[dict]:
    if not v:
        return None
    try:
        d = json.loads(v)
    except ValueError:
        return None
    return d if isinstance(d, dict) else None


def _action_row(r: dict) -> Action:
    r = dict(r)
    r["parametres"] = _json(r.get("parametres"))
    r["resultat"] = _json(r.get("resultat"))
    return Action.depuis_row(r)


async def create_action(db, type_: str, *, cible_session: Optional[int] = None,
                       cible_installation: Optional[int] = None,
                       demandeur_kind: str, demandeur_agent: Optional[int] = None,
                       demandeur_session: Optional[int] = None, demandeur_handle: str,
                       fil_origine: Optional[int] = None,
                       parent_action: Optional[int] = None, profondeur: int, etat: str,
                       parametres: Optional[dict], resultat: Optional[dict],
                       now: str) -> int:
    return await db.write(*_insertion(
        type_, cible_session, cible_installation, demandeur_kind, demandeur_agent,
        demandeur_session, demandeur_handle, fil_origine, parent_action, profondeur, etat,
        parametres, resultat, now))


async def insert_action(con, type_: str, *, cible_session: Optional[int] = None,
                         cible_installation: Optional[int] = None,
                         demandeur_kind: str, demandeur_agent: Optional[int] = None,
                         demandeur_session: Optional[int] = None, demandeur_handle: str,
                         fil_origine: Optional[int] = None,
                         parent_action: Optional[int] = None, profondeur: int, etat: str,
                         parametres: Optional[dict], resultat: Optional[dict],
                         now: str) -> int:
    """`creer_action`, inside the caller's transaction (the spawn is written with
    its line and the message of its brief, or nothing: the machine never takes
    an action whose `brief_msg` is still missing).
    """
    cur = await con.execute(*_insertion(
        type_, cible_session, cible_installation, demandeur_kind, demandeur_agent,
        demandeur_session, demandeur_handle, fil_origine, parent_action, profondeur, etat,
        parametres, resultat, now))
    return cur.lastrowid


def _insertion(type_, cible_session, cible_installation, demandeur_kind, demandeur_agent,
               demandeur_session, demandeur_handle, fil_origine, parent_action, profondeur,
               etat, parametres, resultat, now) -> tuple[str, tuple]:
    done_flag = now if etat in CLOSED_STATES else None
    return (
        "INSERT INTO actions (type, target_session, target_installation, requester_kind, "
        "requester_agent, requester_session, requester_handle, origin_thread, parent_action, "
        "depth, state, parameters, result, requested_at, finished_at) "
        "VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
        (type_, cible_session, cible_installation, demandeur_kind, demandeur_agent,
         demandeur_session, demandeur_handle, fil_origine, parent_action, profondeur, etat,
         json.dumps(parametres, ensure_ascii=False) if parametres is not None else None,
         json.dumps(resultat, ensure_ascii=False) if resultat is not None else None,
         now, done_flag))


async def set_parameters(con, action_id: int, parametres: dict) -> None:
    """The parameters of an action, inside the caller's transaction (the number of
    the brief message, known after the action).
    """
    await con.execute("UPDATE actions SET parameters = ? WHERE id = ?",
                      (json.dumps(parametres, ensure_ascii=False), action_id))


async def brief_du_fil(con, type_: str, thread_id: int, agent_id: int,
                       session_id: Optional[int], brief: str) -> Optional[int]:
    """(The user: "briefs go by discussion thread".) The brief message already
    posted in thread `thread_id` by this requester (same agent, same session;
    None for the interface human) with this text, or None. A brief message is
    one that a spawn started from this thread quotes (`parametres.brief_msg`);
    erased or hidden, it no longer counts. Inside the caller's transaction: two
    simultaneous spawns do not post twice.
    """
    cur = await con.execute(
        "SELECT m.id FROM actions x "
        "JOIN messages m ON m.id = json_extract(x.parameters, '$.brief_msg') "
        "WHERE x.type = ? AND x.origin_thread = ? AND m.thread_id = ? AND m.author_agent = ? "
        "AND m.author_session IS ? AND m.content = ? AND m.deleted_at IS NULL "
        "AND m.archived_at IS NULL ORDER BY m.id DESC LIMIT 1",
        (type_, thread_id, thread_id, agent_id, session_id, brief))
    r = await cur.fetchone()
    return r[0] if r is not None else None


async def action(db, action_id: int) -> Optional[Action]:
    r = await db.fetchone(f"SELECT {_ACTION_COLS} FROM actions x WHERE x.id = ?",
                          (action_id,))
    return _action_row(r) if r else None


async def open_actions(db, type_: str, session_id: Optional[int] = None) -> list[Action]:
    """The actions of a type still `demandee` (all, or those of a session), with
    the target session (for "For You"). Older generation (compaction).
    """
    where, params = "x.type = ? AND x.state = 'demandee'", [type_]
    if session_id is not None:
        where += " AND x.target_session = ?"
        params.append(session_id)
    rows = await db.fetchall(
        f"SELECT {_ACTION_COLS}, s.code AS session_code, s.role AS session_role, "
        "s.ended_at AS session_ended_at, s.model AS modele, s.context_used AS contexte_utilise, s.context_max AS contexte_max, "
        "s.in_turn AS en_tour, s.measured_at AS mesure_le, s.measured_for AS mesure_du, "
        # The measurement contract, joined like the rest.
        "s.nature, s.metric_state AS mesure_etat, s.metric_reason AS mesure_raison, "
        "a.name, a.agent_type, m.name AS machine, "
        "m.owner_user_id AS proprietaire "
        "FROM actions x JOIN sessions s ON s.id = x.target_session "
        f"{communs.JOINT_AGENT_DE_SESSION} "
        f"WHERE {where} ORDER BY x.id", tuple(params))
    return [_action_row(r) for r in rows]


async def finish_action(db, action_id: int, etat: str, resultat: Optional[dict],
                       now: str, depuis: tuple = (REQUESTED,), garder: tuple = ()) -> bool:
    """Closes an action from one of the states in `depuis`; False if it was no
    longer in it (already closed or taken meanwhile: the first wins). `depuis`
    by default: `demandee` (older generation); the newer one passes the
    expected state explicitly (`en_cours`, or the current state for a late
    result). `garder`: the keys of the result already in the database that
    survive into the new one (`session_id`: the session attached at its
    declaration, before the machine returns the action), re-read in the same
    transaction.
    """
    marks = ",".join("?" * len(depuis))
    async with db.transaction() as con:
        if garder:
            cur = await con.execute("SELECT result AS resultat FROM actions WHERE id = ?", (action_id,))
            r = await cur.fetchone()
            before_value = _json(r[0]) if r else None
            kept_ones = {k: before_value[k] for k in garder if before_value and before_value.get(k) is not None}
            if kept_ones:
                resultat = {**(resultat or {}), **kept_ones}
        cur = await con.execute(
            f"UPDATE actions SET state = ?, result = ?, finished_at = ? "
            f"WHERE id = ? AND state IN ({marks})",
            (etat, json.dumps(resultat, ensure_ascii=False) if resultat is not None else None,
             now, action_id, *depuis))
        return cur.rowcount == 1


async def thread_actions(db, thread_id: int, types: tuple, limite: int = 20) -> list[Action]:
    marks = ",".join("?" * len(types))
    rows = await db.fetchall(
        f"SELECT {_ACTION_COLS} FROM actions x WHERE x.origin_thread = ? "
        f"AND x.type IN ({marks}) ORDER BY x.id DESC LIMIT ?",
        (thread_id, *types, limite))
    return [_action_row(r) for r in rows]


# A session's spawn: returned `faite`, or expired by the sweeper while the
# machine had taken it (`echouee`, `resultat.expiree`, `etat_avant = en_cours`)
# and the session declared itself and attached meanwhile
# (`resultat.session_id`, set at declaration: the condition is always joined to
# this attachment). Real case: a session whose spawn expired after 20 min
# without a result, the session alive and well. The attachment of orphans
# (`lancements_sans_session`) only looks at spawns WITHOUT `session_id`: the
# two do not overlap.
_LAUNCH_HELD = (
    "(x.state = 'faite' OR (x.state = 'echouee' "
    "AND json_extract(x.result, '$.expiree') = 1 "
    "AND json_extract(x.result, '$.etat_avant') = 'en_cours'))")


async def session_launch(db, session_id: int, type_: str) -> Optional[Action]:
    """The action that spawned this session, if there is one
    (`resultat.session_id`), done or expired after it was taken
    (`_LANCEMENT_TENU`).
    """
    r = await db.fetchone(
        f"SELECT {_ACTION_COLS} FROM actions x WHERE x.type = ? AND {_LAUNCH_HELD} "
        "AND json_extract(x.result, '$.session_id') = ? ORDER BY x.id DESC LIMIT 1",
        (type_, session_id))
    return _action_row(r) if r else None


async def attached_launch(db, session_id: int, type_: str) -> Optional[Action]:
    """The spawn the session is attached to (`resultat.session_id`), taken or
    done: a session attached at its declaration is attached before the machine
    has returned the action. The welcome sheet reads its origin there.
    """
    r = await db.fetchone(
        f"SELECT {_ACTION_COLS} FROM actions x WHERE x.type = ? "
        "AND x.state IN ('en_cours', 'faite') "
        "AND json_extract(x.result, '$.session_id') = ? ORDER BY x.id DESC LIMIT 1",
        (type_, session_id))
    return _action_row(r) if r else None


async def launch_ends(db, launch_id: int, type_: str) -> list[Action]:
    """The end actions requested for this spawn (`parametres.lancement`), the
    session not having declared itself.
    """
    rows = await db.fetchall(
        f"SELECT {_ACTION_COLS} FROM actions x WHERE x.type = ? "
        "AND json_extract(x.parameters, '$.lancement') = ? ORDER BY x.id",
        (type_, launch_id))
    return [_action_row(r) for r in rows]


async def session_launches(db, session_ids: list[int], type_: str) -> dict[int, Action]:
    """The spawn of each session (`lancement_de_session`, grouped)."""
    ids = sorted({i for i in session_ids if i is not None})
    if not ids:
        return {}
    marks = ",".join("?" * len(ids))
    rows = await db.fetchall(
        f"SELECT {_ACTION_COLS}, json_extract(x.result, '$.session_id') AS sid "
        f"FROM actions x WHERE x.type = ? AND {_LAUNCH_HELD} "
        f"AND json_extract(x.result, '$.session_id') IN ({marks}) ORDER BY x.id",
        (type_, *ids))
    return {r["sid"]: _action_row(r) for r in rows}


async def failed_ends_agora(db, session_ids: list[int], type_: str) -> dict[int, Action]:
    """The latest failed action of type `type_` requested by Agora itself
    (requester "Agora": the end without a thread) for each session: the end is
    still due, the rule requests it again without a new warning. Failed ends of
    another requester (the human, a handoff) are not its concern.
    """
    ids = sorted({i for i in session_ids if i is not None})
    if not ids:
        return {}
    marks = ",".join("?" * len(ids))
    rows = await db.fetchall(
        f"SELECT {_ACTION_COLS} FROM actions x WHERE x.type = ? AND x.state = 'echouee' "
        f"AND x.requester_handle = 'Agora' AND x.target_session IN ({marks}) ORDER BY x.id",
        (type_, *ids))
    return {a.cible_session: a for a in (_action_row(r) for r in rows) if a.cible_session}


async def last_ends(db, session_ids: list[int], type_: str) -> dict[int, Action]:
    """The latest requested end action for each session, whatever its state or
    requester: the pulse shows it (requested, in progress, or recently failed).
    """
    ids = sorted({i for i in session_ids if i is not None})
    if not ids:
        return {}
    marks = ",".join("?" * len(ids))
    rows = await db.fetchall(
        f"SELECT {_ACTION_COLS} FROM actions x WHERE x.type = ? "
        f"AND x.target_session IN ({marks}) ORDER BY x.id",
        (type_, *ids))
    return {a.cible_session: a for a in (_action_row(r) for r in rows) if a.cible_session}


async def launches_without_session(db, type_: str) -> list[Action]:
    """The closed spawns that no session claims (`resultat.session_id` absent),
    but that the machine had in hand: session key returned (return done after
    the session's declaration), or the sweeper's "taken, never returned"
    (`expiree`, `etat_avant` in progress: an action never taken spawned no
    conversation). The raw material of the after-the-fact attachment that
    `domain.lancement.lancement_orphelin` decides.
    """
    marks = ",".join("?" * len(CLOSED_STATES))
    rows = await db.fetchall(
        f"SELECT {_ACTION_COLS} FROM actions x WHERE x.type = ? "
        f"AND x.state IN ({marks}) "
        "AND json_extract(x.result, '$.session_id') IS NULL "
        "AND (json_extract(x.result, '$.session_key') IS NOT NULL OR "
        "(json_extract(x.result, '$.expiree') = 1 AND "
        "json_extract(x.result, '$.etat_avant') = 'en_cours')) "
        "ORDER BY x.id", (type_, *CLOSED_STATES))
    return [_action_row(r) for r in rows]


async def silent_launches(db, type_: str, ends_before: str, ends_after: str) -> list[Action]:
    """The spawns done between `fini_apres` and `fini_avant` of which no session
    has declared itself (`resultat.session_id` absent) and not yet reported
    (`resultat.muette_signalee`), with the name of their machine
    (`Action.machine`).
    """
    rows = await db.fetchall(
        f"SELECT {_ACTION_COLS}, m.name AS machine FROM actions x "
        "LEFT JOIN installations i ON i.id = x.target_installation "
        "LEFT JOIN machines m ON m.id = i.machine_id "
        "WHERE x.type = ? AND x.state = 'faite' AND x.finished_at <= ? AND x.finished_at >= ? "
        "AND json_extract(x.result, '$.session_id') IS NULL "
        "AND json_extract(x.result, '$.muette_signalee') IS NULL ORDER BY x.id",
        (type_, ends_before, ends_after))
    return [_action_row(r) for r in rows]


async def mark_silent(db, action_id: int, now: str) -> bool:
    """Marks the spawn reported silent, once only and only if its session has
    still not declared itself (in the same statement); False otherwise.
    """
    async with db.transaction() as con:
        cur = await con.execute(
            "UPDATE actions SET result = json_set(COALESCE(result, '{}'), "
            "'$.muette_signalee', ?) WHERE id = ? AND state = 'faite' "
            "AND json_extract(result, '$.session_id') IS NULL "
            "AND json_extract(result, '$.muette_signalee') IS NULL",
            (now, action_id))
        return cur.rowcount == 1


async def expected_launch(db, machine_id: int, session_key: str, type_: str) -> Optional[Action]:
    """The spawn action done on this machine whose session is not yet attached,
    for this session key (returned by the machine).
    """
    r = await db.fetchone(
        f"SELECT {_ACTION_COLS} FROM actions x JOIN installations i "
        "ON i.id = x.target_installation WHERE x.type = ? AND x.state = 'faite' "
        "AND i.machine_id = ? AND json_extract(x.result, '$.session_key') = ? "
        "AND json_extract(x.result, '$.session_id') IS NULL ORDER BY x.id DESC LIMIT 1",
        (type_, machine_id, session_key))
    return _action_row(r) if r else None


async def actions_for_machine(db, machine_id: int, types: tuple) -> list[Action]:
    """The `demandee` actions that target this machine: through its installation
    (spawn), or through a session of this machine (terminate).
    """
    marks = ",".join("?" * len(types))
    rows = await db.fetchall(
        f"SELECT {_ACTION_COLS} FROM actions x "
        "LEFT JOIN installations i ON i.id = x.target_installation "
        "LEFT JOIN sessions s ON s.id = x.target_session "
        "LEFT JOIN agents a ON a.id = s.agent_id "
        f"WHERE x.state = 'demandee' AND x.type IN ({marks}) "
        "AND (i.machine_id = ? OR a.machine_id = ?) ORDER BY x.id",
        (*types, machine_id, machine_id))
    return [_action_row(r) for r in rows]


async def take_action(db, action_id: int) -> bool:
    """The machine takes an action: `demandee` -> `en_cours` (once only)."""
    async with db.transaction() as con:
        cur = await con.execute(
            "UPDATE actions SET state = 'en_cours' WHERE id = ? AND state = 'demandee'",
            (action_id,))
        return cur.rowcount == 1


async def return_to_requested(db, action_id: int) -> bool:
    """Puts a taken action (`en_cours`) back to `demandee`: the client that has
    just taken it disappeared before receiving the response, it becomes offered
    again to the next long-poll.
    """
    async with db.transaction() as con:
        cur = await con.execute(
            "UPDATE actions SET state = 'demandee' WHERE id = ? AND state = 'en_cours'",
            (action_id,))
        return cur.rowcount == 1


async def complete_result(db, action_id: int, resultat: dict) -> None:
    await db.write("UPDATE actions SET result = ? WHERE id = ?",
                   (json.dumps(resultat, ensure_ascii=False), action_id))


async def open_with_machine(db, types: tuple) -> list[Action]:
    """The actions of these types still `demandee` or `en_cours`, with the last
    wait of the targeted machine service (`poste_vu_le`) and its machine
    (sweeper of orphaned actions).
    """
    marks = ",".join("?" * len(types))
    rows = await db.fetchall(
        f"SELECT {_ACTION_COLS}, i.measured_at AS poste_vu_le, m.name AS machine "
        "FROM actions x LEFT JOIN installations i ON i.id = x.target_installation "
        "LEFT JOIN machines m ON m.id = i.machine_id "
        f"WHERE x.state IN ('demandee','en_cours') AND x.type IN ({marks}) ORDER BY x.id",
        tuple(types))
    return [_action_row(r) for r in rows]


async def lancees_vivantes(db, requesters: set[int], type_: str) -> list[dict]:
    """The spawns requested by one of the sessions `demandeurs` (a lineage: the
    session and those it takes over from) and still alive: the open action
    without a declared session (the machine is spawning), or the declared
    session not ended. Raw rows, that `domain.lancement.lancees_vivantes`
    formats; `message_le`: the last message written by the session (excluding
    system lines).
    """
    ids = sorted({i for i in requesters if i is not None})
    if not ids:
        return []
    marks = ",".join("?" * len(ids))
    return await db.fetchall(
        "SELECT x.id AS action_id, x.state AS etat, x.requested_at AS demande_le, x.origin_thread AS fil_origine, "
        "json_extract(x.parameters, '$.role') AS role_demande, t.subject AS sujet, "
        "s.id AS session_id, s.code, s.role, s.started_at, s.measured_for AS mesure_du, "
        "(SELECT max(m.created_at) FROM messages m WHERE m.author_session = s.id "
        " AND m.kind <> 'systeme') AS message_le "
        "FROM actions x "
        "LEFT JOIN sessions s ON s.id = json_extract(x.result, '$.session_id') "
        "LEFT JOIN threads t ON t.id = x.origin_thread "
        f"WHERE x.type = ? AND x.requester_session IN ({marks}) "
        "AND ((s.id IS NOT NULL AND s.ended_at IS NULL) "
        "  OR (s.id IS NULL AND x.state IN ('demandee', 'en_cours'))) "
        "ORDER BY x.id", (type_, *ids))


async def launched_by_session(db, session_id: int, type_: str, limite: int = 10) -> list[dict]:
    """The last `limite` spawns requested by `session_id` during its watch (live
    and ended), to inform the rescue handoff after a sudden cut at 100 %.
    """
    if db is None or not hasattr(db, "fetchall"):
        return []
    rows = await db.fetchall(
        "SELECT x.id AS action_id, x.state AS etat, x.requested_at AS demande_le, x.origin_thread AS fil_origine, "
        "json_extract(x.parameters, '$.role') AS role_demande, t.subject AS sujet, "
        "s.id AS session_id, s.code, s.role, s.ended_at "
        "FROM actions x "
        "LEFT JOIN sessions s ON s.id = json_extract(x.result, '$.session_id') "
        "LEFT JOIN threads t ON t.id = x.origin_thread "
        "WHERE x.type = ? AND x.requester_session = ? "
        "ORDER BY x.id DESC LIMIT ?",
        (type_, session_id, int(limite)),
    )
    return list(reversed(rows))
