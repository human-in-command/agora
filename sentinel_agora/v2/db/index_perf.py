"""The performance indexes of the probed reads.

Outside the schema version, on purpose: additive and idempotent, set at each
database opening (after the migrations, which may rebuild a table and lose its
indexes); going back to the previous version ignores them, without a refused
database. Measurements on a copy of the database (120,000 messages) at the head
of each line; their creation takes less than a second.
"""

INDEX = (
    # the spawn of a session (thread sheet, Network): 12 ms -> 0.1 ms
    "CREATE INDEX IF NOT EXISTS ix_actions_lancee "
    "ON actions(type, json_extract(result, '$.session_id'))",
    # the remarks of a document (`compter_regards`): 170 ms -> 0.1 ms
    "CREATE INDEX IF NOT EXISTS ix_messages_regard "
    "ON messages(viewing_doc) WHERE viewing_doc IS NOT NULL",
    # the last goal (`etat_buts`): 37 ms -> 12 ms
    "CREATE INDEX IF NOT EXISTS ix_messages_but "
    "ON messages(thread_id, id, created_at) WHERE event = 'but'",
    # the last departure (`derniers_departs`): 34 ms -> 1 ms
    "CREATE INDEX IF NOT EXISTS ix_messages_depart "
    "ON messages(thread_id, id) WHERE event = 'depart'",
    # speaking volume (`threads_author_volumes`, `threads_message_counts`): 40
    # to 100 ms -> 4 ms
    "CREATE INDEX IF NOT EXISTS ix_messages_compte "
    "ON messages(thread_id, author_agent, kind, deleted_at, archived_at)",
    # the wake-ups of a thread by state (sheet, list, freshness)
    "CREATE INDEX IF NOT EXISTS ix_reveils_fil ON wakeups(thread_id, state)",
    # the awaited soft end of a session, read on every measurement
    "CREATE INDEX IF NOT EXISTS ix_relais_fin_attendue "
    "ON handoffs(session_id) WHERE state = 'fait' AND end_mode IS NULL",
    # a session's messages (last message per session: Sessions, activity,
    # capabilities, spawn); the whole table was read, 194 ms -> 0.9 ms, the
    # subquery per open session 1,690 -> 1 ms (loaded machine; creation: 2.7 s
    # at the first startup)
    "CREATE INDEX IF NOT EXISTS ix_messages_session "
    "ON messages(author_session, kind, created_at)",
    # the per-document aggregates of the documents list (live blocks, last
    # update, rework flag), read from the index alone: ~40 ms -> ~17 ms on a copy
    "CREATE INDEX IF NOT EXISTS ix_blocks_doc_cover "
    "ON blocks(document_id, archived_at, updated_at, status, version, updated_by)",
)


async def poser(con) -> None:
    for stmt in INDEX:
        await con.execute(stmt)
