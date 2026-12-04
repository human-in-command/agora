"""Capabilities. The vocabulary, what the connector of each machine declares, and
the views (a session, the participants of a thread, the machines).

The computation is pure (`domain/capabilities.py`); this service reads the
vocabulary (versioned file), the database (`db/capabilities.py`), and assembles.

`services/capabilities.py` (1131 lines, 6 responsibilities according to the audit)
became this package, one file per responsibility: `vocabulaire.py` (reading and
state of the versioned file), `effectives.py` (computation of effective
capabilities, session views, neither reachable nor spawnable), `inventaire.py`
(inventory pushed by the connector, the owner's choices), `comptes.py` (local
accounts, linking, quotas), `systeme.py` (system of a machine), `postes.py`
(the Machines view, which assembles the previous ones).

This module re-exports everything: `services.capabilities.xxx` and `from . import
capacites as svc`/`capsvc` work identically, without touching the (many)
callers.

- **Only the connector declares**, through its machine (machine token,
  `/v2/poste/*` routes): the machine and its installations (`declarer_machine`,
  `services/lancement.declarer_poste`), each session of its machine
  (`services/metrics.du_poste`), the accounts (`declarer_comptes`). A session
  declares nothing about itself.
- **Without a declaration**, a capability is "no: not declared".
- The computation is **informative**: delivery, wake-up and rights do not
  depend on it.
"""

from .accounts import (
    RELIABILITIES,
    QUOTA,
    RE_IDENTIFIANT,
    HANDOFF_ERROR_S,
    declare_accounts,
    detach_session,
    windows_to_set,
    reliability_min,
    history_of,
    quotas_of,
    attach,
    set_manual_only,
    reset_value,
    report_out_of_credit,
    account_view,
)
from .effective import (
    declared_catalog,
    declared_catalog_name,
    installation_from_row,
    levels,
    target_warning,
    account_by_host,
    of_the_session,
    des_participants,
    effectives,
    wakeup_state,
    unavailable,
    installation_of,
    installation_by_name,
    participant_metrics,
    metrics_view,
    unavailable_refusal,
    refuse_unavailable,
    wakeup_of,
    session_viewed,
    session_view_of,
)
from .inventory import (
    PATH_MAX,
    HOST_CHOICE_MAX,
    INVENTORY_STATES,
    INVENTORY_KINDS,
    TOOL_OPERATIONS,
    BY_INSTALLATION,
    REASON_TO_CONFIRM,
    REASON_ABSENT,
    REASON_EXCLUDED,
    RE_NOM,
    bound_host_body,
    bound_installation,
    bound_machine,
    choose,
    machine_choice,
    dismiss_repository,
    host_choice,
    account_by_choice,
    configuration,
    host_configuration,
    decided_by,
    declare_machine,
    chosen_state,
    inventory_by_choice,
    read_host_choice,
    read_inventory,
    mark_missing_installations,
    under_a_root,
    choice_table,
)
from .hosts import to_confirm, hosts
from .system import declare_system
from .vocabulary import DEFAULT_VOCABULARY, read_file, use, vocabulary_value

__all__ = [
    "PATH_MAX", "HOST_CHOICE_MAX", "INVENTORY_STATES", "RELIABILITIES",
    "INVENTORY_KINDS", "TOOL_OPERATIONS", "BY_INSTALLATION", "QUOTA",
    "REASON_TO_CONFIRM", "REASON_ABSENT", "REASON_EXCLUDED",
    "RE_IDENTIFIANT", "RE_NOM", "HANDOFF_ERROR_S", "DEFAULT_VOCABULARY",
    "to_confirm", "target_warning", "bound_host_body",
    "bound_installation", "bound_machine", "declared_catalog",
    "declared_catalog_name", "choose", "machine_choice", "dismiss_repository",
    "host_choice", "account_by_host", "account_by_choice",
    "configuration", "host_configuration", "of_the_session",
    "decided_by", "declare_accounts", "declare_machine",
    "declare_system", "des_participants", "detach_session", "effectives",
    "chosen_state", "wakeup_state", "windows_to_set", "reliability_min",
    "history_of",
    "unavailable", "installation_of", "installation_from_row", "installation_by_name",
    "inventory_by_choice", "read_host_choice", "read_file",
    "read_inventory", "mark_missing_installations",
    "participant_metrics", "metrics_view", "hosts", "quotas_of", "attach",
    "unavailable_refusal", "refuse_unavailable", "reset_value", "wakeup_of",
    "session_viewed", "report_out_of_credit", "under_a_root", "choice_table", "use",
    "vocabulary_value", "account_view", "session_view_of",
]
