"""Spawn a session from a thread, and terminate it.

The path:

1. an actor (the user through the interface, the operator, an agent session)
   requests a spawn from a thread: `lancer` checks the guards
   (`domain/lancement.py`), creates the action `agora/host.session.spawn`
   (table `actions`, target: the tool x machine installation) and writes a
   system line in the thread;
2. the machine service (the `agora` client), which waits for its actions by
   long-polling (`attendre`), takes it (`en_cours`), has the tool adapter
   execute it (`executer`) and returns the result (`rendre`): the session key,
   the connector identifier (`job`)… The action becomes `faite` or `echouee`;
3. the spawned session declares itself (tool hook, `POST /v2/sessions`) with
   the returned key: `apres_declaration` brings it into the thread, at session
   level, with its role (`invitation` line). Both orders hold: if the session
   declared itself before the machine returned its key, `rendre` finds it again
   and brings it in. A session that states its spawn (`action`, which the
   connector knows before the key) is attached to it as soon as it declares
   itself; `rendre` keeps that attachment (a single entry);
4. "terminate" creates the action `agora/session.terminate` for the spawned
   session; the machine executes it (the adapter knows how to stop it) and,
   once done, Agora ends the session (`detachee`) and says so in the thread.

No migration: the earlier tables carry everything (see `db/capabilities.py`).

This module was a single file of 568 lines, split here into a package by
responsibility, one file per step of the path above:
- `lancer.py`: step 1, `lancer`;
- `poste.py`: step 2, `declarer_poste`, `attendre`, `rendre`, `sujet_de`,
  `dossiers_du_poste`;
- `apres.py`: step 3, `apres_declaration`, `rattacher_action`;
- `cycle_session.py`: step 4, `terminer`, `terminer_ref`; three end modes
  (`contextes_fin`), `terminer_lot`;
- `liste.py`: the "Sessions" view, `vue_sessions`;
- `parcours.py`: the folder browser, `parcourir`;
- `balayeur.py`: orphaned actions, `expirer_orphelines`;
- `muets.py`: a completed spawn whose session does not declare itself within 90
  s, reported in its thread (`signaler`, `boucle`);
- `vues.py`: `vue_fil`, `vue_nue`, `des_participants`;
- `_commun.py`: the shared helpers (`fenetre`, `actif`, `refus`, `offres`,
  `ou`, `nom_session`, `ligne`, `action_vue`).

`poste.py` keeps the DEFERRED import of `services.thread_actions` (in `rendre`, not at
the top of the file): a really circular dependency between `services.thread_actions`
(which imports this package at the top to call `lancer` from an invitation) and
this package (which needs `fils.fin_de_sessions` when the machine ends a
session): see the header note of `poste.py`. This split does not remove it:
that would require moving `fin_de_sessions` under both services, a logic change
outside its scope.

This module re-exports everything: `services.lancement.xxx`, `from . import
lancement as lancement_svc` then `lancement_svc.xxx`, and `from
sentinel_agora.v2.services.lancement import sujet_de` work identically, without
touching the callers (services, routes, tests), including `cdb`, `adb` and
`tdb` (`db.capabilities`, `db.actions`, `db.threads`), read and patched as
attributes of this module by the tests (`patch.object(svc.cdb, ...)`,
`patch.object(lancement.tdb, ...)`) since the first day of this file.
"""

from ...db import actions as adb
from ...db import capabilities as cdb
from ...db import threads as tdb
from .after import apres_declaration, attach_action
from .sweeper import expire_orphans
from ._common import nom_session, offers
from .session_cycle import contexts_end, terminer, terminate_launch, terminate_batch, terminate_ref
from .effort import changer_effort, lines_failure
from .listing import vue as view_sessions
from .launching import start_launch, launch_new_thread
from .browse import parcourir
from .connector_side import attendre, declare_host, machine_folders, release, subject_of
from .views import des_participants, thread_views, view_nue

__all__ = [
    "adb", "cdb", "tdb",
    "apres_declaration", "attendre", "changer_effort", "contexts_end", "declare_host",
    "des_participants", "machine_folders", "expire_orphans", "start_launch", "launch_new_thread",
    "lines_failure", "nom_session", "offers", "parcourir", "attach_action", "release", "subject_of", "terminer",
    "terminate_launch", "terminate_batch", "terminate_ref",
    "vue_fil", "view_nue", "view_sessions",
]
