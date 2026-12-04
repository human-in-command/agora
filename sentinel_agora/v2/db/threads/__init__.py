"""Threads, participants, mandate, register (§1.3 of the design).

`db/threads.py` (1253 lines, 8 responsibilities according to the audit) became
this package, one file per responsibility: `schema.py` (table creation),
`fils.py` (creation, reading, list, renaming), `participants.py` (identity,
entry, removal), `registre.py` (decisions, mandate, goal), `cycle.py`
(freshness: due, refresh, close, reopen). The reference grammar
(`name@machine#code|role`, `resolve_participant_ref`) moved out into
`services/participants.py`: it reads the database without being a simple SQL
query, it is no longer a `db` action.

This module re-exports everything: `db.threads.xxx` and `from ..db import
threads as tdb` work identically, without touching the (many) callers.

A thread participant is designated at session level, not only agent. Cold
closing spares a thread carrying an OPEN request addressed to a human. A thread
carries ONE goal (the steps that accompanied it are removed: table
`thread_steps` stays in the database, no longer read or written). Everything by
full identity (creator, mandate, actions of a session).

The routes contain no SQL: everything is here.
"""

from .cycle import close, due, refresh, reopen
from .threads import (
    count_for,
    create,
    create_in,
    get,
    by_ids,
    list_for,
    open_to_the_team,
    rename,
    set_acces,
)
from .participants import (
    agent,
    agents,
    creator_identity,
    enter,
    holds,
    human_participant,
    mandate_identity,
    participant,
    participant_rows,
    participates_by_lineage,
    participants,
    participants_of,
    remove_participant,
    remove_participant_in,
    remove_lines_in,
    resolve_agent,
    self_join,
    session_level_threads,
    session_participant_target,
    sessions_ouvertes,
    threads_of_humans,
    session_threads,
)
from .registry import (
    add_decision,
    count_decisions,
    decision,
    decisions_page,
    goals_state,
    recent_agent_messages,
    recent_decisions,
    set_goal,
    take_mandate,
)
from .schema import (
    MANDATE_SESSION_INDEX, PARTICIPANTS_SQL, SCHEMA, SQL_V41, SQL_V75, SQL_V85, SQL_V88, THREAD_STEPS_SQL,
)

__all__ = [
    "MANDATE_SESSION_INDEX", "PARTICIPANTS_SQL", "SCHEMA", "SQL_V41", "THREAD_STEPS_SQL",
    "add_decision", "agent", "agents", "by_ids", "close",
    "count_decisions", "count_for", "create", "create_in", "creator_identity", "decision",
    "decisions_page", "due", "enter", "etat_buts",
    "get", "holds", "human_participant", "list_for",
    "mandate_identity", "ouvrir_a_l_equipe", "participant", "participant_rows", "participe_par_lignee", "participants",
    "participants_of", "recent_agent_messages", "recent_decisions", "refresh",
    "remove_participant", "remove_participant_in", "retirer_lignes_in", "rename", "reopen",
    "resolve_agent",
    "self_join", "session_level_threads", "session_participant_target", "sessions_ouvertes",
    "set_acces", "set_goal", "take_mandate",
    "threads_of_humans", "SQL_V75", "SQL_V85", "SQL_V88",
]
