"""Sessions: declaration, settings, detachment, pulse and the state of a message's
recipients (split out of `routes/sessions.py`, which only keeps body
validation, the authentication dependency and the rendering: the whole business
sequence lives here).

The routes build the Acteur or the authorization (`SessionAuth`/`MachineAuth`,
`auth.py`), call a function from here, and return the view (pagination, HTTP
headers): they no longer touch `..db`.

This module was a single file of 646 lines, split here into a package by
responsibility:
- `_commun.py`: views and validations shared between several actions
  (`session_view`, `reveil_de`, `presence_view`, `role_taken_error`,
  `clean_role`, `clean_note`, `invalid_field`, `types_admis`);
- `declaration.py`: `declarer`;
- `reglages.py`: `patcher`;
- `candidats.py`: `candidats`, "who am I";
- `cycle.py`: `detacher`, the end of cycle (`repondre_relance`, the answer to
  the relaunch question, disappeared with it);
- `pouls.py`: `pulse_session_view` and `pouls`;
- `destinataires.py`: `recipients_status`, also used by `routes/messages.py`.

This module re-exports everything: `services.sessions.xxx`, `from ..services
import sessions as sessions_svc` then `sessions_svc.xxx`, and `from
..services.sessions import recipients_status` work identically, without
touching the callers (routes, tests).

Neither `SessionAuth` nor `MachineAuth` (authentication foundation, `auth.py`)
arrive here any more: the route reads in them what the action needs (simple
identifiers of the machine, `handle` of the session) before calling; the
`operateur_sans_session` refusal (`declarer`, operator `MachineAuth`) is
checked in the route, which still holds the authentication object.
"""

from ._common import admitted_types
from .candidates import list_candidates
from .cycle import detach_session
from .declaration import IDENTITY_FIELDS, REQUIRED_FIELDS, declare_value
from .recipients import recipients_status
from .pulse import pulse_list, pulse_session_view
from .settings import patch_row

__all__ = [
    "IDENTITY_FIELDS", "REQUIRED_FIELDS",
    "list_candidates", "declare_value", "detach_session", "patch_row", "pulse_list", "pulse_session_view",
    "recipients_status", "admitted_types",
]
