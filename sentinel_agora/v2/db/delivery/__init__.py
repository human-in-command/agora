"""Delivery trail, per-thread receipts, a session's inbox (§1.5 and §2.4 of the
design).

The server side: the inbox (`inbox_page`), the "received" acknowledgement
(`acknowledge`), the wait and the pulse. The emission of delivery entries
(`emit`, which takes the line already composed by
`presentation.ariane.ariane_line`), their recipients
(`participants_without_session`) and their polling read (`ariane_page`). Muting
a thread was removed (leaving the thread replaces it; migration v54,
`thread_mutes` dropped). What the inbox SERVES is received: the thread read
receipt advances as soon as the page is served, not only at the acknowledgement
of the delivering process.

This module was a single file of 719 lines, split here into a package by
responsibility:
- `schema.py`: the tables (`breadcrumbs`, `thread_receipts`; `thread_mutes`
  until v53);
- `boite.py`: a session's inbox: `inbox_messages`, `inbox_ariane`,
  `inbox_page`, `pending_count`;
- `accuse.py`: the "received" acknowledgement: `acknowledge`, `max_ids`,
  `mark_requests_received`;
- `humain.py`: "delivered"/"read" of a human's messages, read-only;
- `attente.py`: wait and pulse, columns of `sessions` (§1.5);
- `ariane.py`: emission and polling read of the delivery trail;
- `vues.py`: what the inbox shows of someone else's author: neither machine nor
  repository, "external" mention on delivery, pure rules;
- `_commun.py`: the only helper shared between two of these files
  (`ARIANE_MINE`, between `boite` and `ariane`). `ariane.py` and `accuse.py`
  also read in `boite.py` the scope guard (`hors_portee`, `sauf_fils`) and the
  delivery columns.

This module re-exports everything: `db.delivery.xxx`, `from ..db import
delivery` then `delivery.xxx` work identically, without touching the (many)
callers (services, routes, tests) or `db/schema.py`, which reads
`delivery.SCHEMA` by its module name in `MODULES`.
"""

from .ack import acknowledge, mark_requests_received, max_ids, set_blockage
from .breadcrumbs import (
    agent_handle,
    agent_seen_by,
    breadcrumbs_get,
    breadcrumbs_page,
    breadcrumbs_rows,
    emit,
    mark_ariane_received,
    participants_without_session,
    signals_since,
)
from .waiting import mark_read, pulse, set_waiting
from .inbox import inbox_breadcrumbs, inbox_messages, inbox_page, pending_count, owner_of
from .human import human_delivery, human_message_delivery
from .schema import (
    BREADCRUMBS_COLS,
    BREADCRUMBS_SESSION_INDEX,
    SCHEMA,
    SQL_V44,
    SQL_V54,
    SQL_V73,
    THREAD_MUTES_INDEX,
    THREAD_MUTES_SQL,
    THREAD_MUTES_TABLE,
)

__all__ = [
    "BREADCRUMBS_COLS", "BREADCRUMBS_SESSION_INDEX", "SCHEMA", "SQL_V44", "SQL_V54", "SQL_V73", "THREAD_MUTES_INDEX",
    "THREAD_MUTES_SQL",
    "THREAD_MUTES_TABLE",
    "acknowledge", "agent_handle", "agent_vu_par", "ariane_get", "ariane_page", "ariane_rows",
    "emit", "human_delivery", "human_message_delivery",
    "inbox_ariane", "inbox_messages", "inbox_page", "mark_ariane_received", "mark_read",
    "mark_requests_received", "max_ids",
    "participants_without_session", "pending_count", "proprietaire_de", "pulse", "set_waiting",
    "signals_since",
]
