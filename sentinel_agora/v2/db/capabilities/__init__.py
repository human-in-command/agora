"""The capability model in the database.

`db/capabilities.py` (722 lines, 6 responsibilities according to the audit) became
this package, one file per responsibility: `schema.py` (schema and column
migrations, plus the pure functions of `domain/capabilities.py` re-exported),
`sessions.py` (sessions, capability views), `machines.py` (machines,
installations), `comptes.py` (global accounts and quotas), `choix.py` (the
owner's choices on the inventory, bounded declarations), `mesures.py` (session
measurements).

This module re-exports everything: `db.capabilities.xxx` and `from ..db import
capacites as cdb` work identically, without touching the (many) callers.

The routes contain no SQL: everything is here.
"""

from .choices import (
    choice,
    choice_con,
    ignored_repository_rows,
    machine_declarations,
    write_declarations,
    forget_tool_sessions,
    put_choice,
    carry_choice,
)
from .accounts import (
    HISTORY_DAYS,
    alias,
    account_of_key,
    own_local_account,
    account_rows,
    latest_metric,
    detach_session,
    history,
    clean_hosts,
    put_account,
    put_backoff,
    account_main,
    quotas,
    account_backoff,
    attach,
    open_sessions_for_arbitration,
    report_exhaustion,
    pending_spawns_for_arbitration,
    account_usage_5h,
    manual_only_account_ids,
    manual_only_providers,
    set_account_choice,
)
from .machines import (
    installation_capabilities,
    machine_capabilities,
    session_capabilities,
    installation,
    installations,
    machine_by_name,
    machine_owner,
    machines,
    put_installation,
    put_machine,
    host_seen,
)
from .metrics import set_mesures
from .schema import (
    ALIAS_TABLE,
    CHOICE_TABLE,
    TOOL_ACCOUNT_CHOICES_SQL,
    ACCOUNTS_TABLE,
    CHOICE_STATES,
    FULL_SQL,
    KINDS,
    MACHINES_ALTER,
    MACHINES_COLONNE,
    MACHINES_SQL,
    BROWSER,
    QUOTAS_ALTER,
    QUOTAS_COLONNE,
    REASON_ROOTS,
    RE_SEGMENT,
    SCHEMA,
    SCHEMA_SQL,
    RESERVED_SEGMENTS,
    SESSIONS_ALTERS,
    SQL_V53,
    SQL_V59,
    SESSIONS_COLUMNS,
    SQL_V42,
    TABLES,
    V25_SQL,
    V25_TABLES,
    bound_roots,
    account_key,
    local_key,
    merge_hosts,
    merge_quotas,
    refused_identifier,
    local_machine,
)
from .sessions import (
    latest_messages,
    session_folders,
    session_threads,
    session,
    sessions,
    host_sessions,
    measured_sessions,
    sessions_ouvertes,
    recent_sessions,
    set_session_poste,
)

__all__ = [
    "ALIAS_TABLE", "CHOICE_TABLE", "ACCOUNTS_TABLE", "CHOICE_STATES", "FULL_SQL",
    "KINDS", "HISTORY_DAYS", "MACHINES_ALTER", "MACHINES_COLONNE", "MACHINES_SQL",
    "BROWSER", "QUOTAS_ALTER", "QUOTAS_COLONNE", "REASON_ROOTS",
    "RE_SEGMENT", "SCHEMA", "SCHEMA_SQL", "RESERVED_SEGMENTS",
    "SESSIONS_ALTERS", "SESSIONS_COLUMNS", "SQL_V42", "SQL_V53", "SQL_V59", "TABLES", "V25_SQL",
    "V25_TABLES",
    "alias", "bound_roots", "machine_capabilities", "session_capabilities", "installation_capabilities",
    "choice", "choice_con", "ignored_repository_rows",
    "account_key",
    "local_key", "account_of_key", "own_local_account", "account_rows",
    "machine_declarations", "latest_metric", "latest_messages", "detach_session",
    "session_folders", "session_threads", "write_declarations", "merge_hosts",
    "merge_quotas", "history", "refused_identifier", "installation", "installations",
    "local_machine", "machine_by_name", "machine_owner", "machines", "clean_hosts",
    "forget_tool_sessions", "put_choice", "put_account", "put_backoff", "account_main", "account_backoff",
    "put_installation", "put_machine", "host_seen", "quotas", "attach",
    "carry_choice", "session", "sessions", "host_sessions",
    "measured_sessions", "sessions_ouvertes", "recent_sessions", "set_mesures",
    "set_session_poste", "report_exhaustion",
]
