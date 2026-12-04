"""Messages, requests, statuses and statistics (§1.4 of the design).

`db/messages.py` (1063 lines, 3 responsibilities) became this package, one file
per responsibility: `messages.py` (schema, writing, reading a message),
`demandes.py` (requests and statuses), `stats.py` (Network view and overview).
This module re-exports everything: `db.messages.xxx` and `from ..db import
messages as mdb` work identically, without touching the callers.
"""

from .requests import (
    answer_request,
    human_ids_among,
    human_recipient,
    human_request_open,
    my_requests,
    open_for_humans,
    open_human_questions,
    set_done,
    set_started,
    status_of,
    statuses,
    statuses_via_ecriture,
    thread_requests,
    withdraw_request,
)
from .messages import (
    ALTER_AFTER_REBUILD,
    COLS,
    EVENTS_IN_DB,
    EVENT_CHECK_LIST,
    FROM,
    MESSAGES_CAUSED_SESSION_INDEX,
    MESSAGES_INDEXES,
    MESSAGES_TABLE,
    REQUEST_STATUSES_SQL,
    REQUEST_STATUSES_TABLE,
    SCHEMA,
    check_events_of,
    count_visible,
    count_viewings,
    create,
    default_reply_to,
    delete,
    from_line,
    viewed_document,
    get,
    get_via_writer,
    NO_LINE,
    insert_system,
    system_update,
    inserer,
    last_visible_id,
    deliveries_since, DELIVERIES_MARGIN_S,
    page,
    for_of,
    pour_of,
    set_hidden,
    setters,
    receive_served,
    received_upto,
    last_of_thread, recent_human_ids,
    rebuild_messages,
    recents,
    viewings_of,
    session_liveness,
    author_sessions,
    threads_extracts,
    last_departures,
    rows_by_ids,
    max_non_silent,
    unreceived,
)
from .stats import (
    first_message_at,
    threads_author_volumes,
    threads_last3,
    threads_message_counts,
    threads_totals,
    window_rows,
)

# Compatibility: the historical COUNTED remained importable from `db.messages`.
from .messages import COUNTED  # noqa: E402  (after the grouped imports above)

__all__ = [
    "ALTER_APRES_RECONSTRUCTION", "COLS", "COUNTED", "EVENEMENTS_EN_BASE", "EVENT_CHECK_LIST", "FROM",
    "MESSAGES_CAUSED_SESSION_INDEX", "MESSAGES_INDEXES", "MESSAGES_TABLE",
    "REQUEST_STATUSES_SQL", "REQUEST_STATUSES_TABLE", "SCHEMA",
    "answer_request", "check_evenements_de", "count_visible", "compter_regards",
    "create", "default_reply_to", "delete", "depuis_ligne", "document_regarde",
    "first_message_at", "get", "get_via_ecriture", "human_recipient",
    "human_request_open", "insert_system", "maj_systeme", "SANS_LIGNE", "inserer", "last_visible_id", "livraisons_depuis", "LIVRAISONS_MARGE_S",
    "my_requests",
    "open_for_humans",
    "page", "pour_de", "pour_of", "receive_served", "received_upto",
    "derniers_du_fil", "recent_human_ids", "reconstruire_messages", "recents", "regards_of",
    "session_liveness", "sessions_auteures", "set_done", "set_started", "status_of",
    "statuses", "statuses_via_ecriture", "thread_requests", "threads_author_volumes",
    "threads_extracts", "derniers_departs", "lignes_par_ids", "max_non_muets",
    "threads_last3", "threads_message_counts", "threads_totals",
    "unreceived", "window_rows", "withdraw_request",
]
