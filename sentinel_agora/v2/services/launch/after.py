"""The spawned session declares itself (step 3 of the path). See
`services/lancement/__init__.py` for the overview of the package.
"""

import logging
from typing import Optional

from ... import clock, context
from ...db import actions as adb
from ...db import capabilities as cdb
from ...db import identities
from ...db import threads as tdb
from ...db.threads import thread_scope as pdb
from ...domain import events as ev
from ...domain.action import Action
from ...domain import launch as dl
from ._common import nom_session

logger = logging.getLogger("agora.v2.lancement")


async def apres_declaration(db, machine_id: int, session_id: int,
                            session_key: Optional[str], action: Optional[int] = None,
                            agent_type: Optional[str] = None, cwd: Optional[str] = None) -> None:
    """Called by `POST /v2/sessions`: a session whose key is that of a spawn done
    on this machine enters the origin thread.

    A session that says which spawn it is born from (`action`) is attached to
    it right away, before the machine has returned the action: its welcome
    sheet, read just after, already knows it was spawned (role set, origin
    thread). Only if the action gives birth to it (`dl.raison_naissance`: spawn
    taken or done by this machine, by this tool, not yet attached, whose folder
    contains its `cwd`); otherwise a journal line, and the path through the
    key, as before.
    """
    if action is not None:
        a = await adb.action(db, action)
        inst = (await cdb.installation(db, a.cible_installation)
                if a is not None and a.cible_installation else None)
        raison = dl.reason_birth(a, inst, machine_id=machine_id,
                                     agent_type=agent_type or "", cwd=cwd)
        if raison is None:
            await attach_action(db, a, session_id)
            return
        logger.info("session %s : action %s ignoree a la declaration (%s)",
                    session_id, action, raison)
    if not session_key:
        return
    a = await adb.expected_launch(db, machine_id, session_key, dl.TYPE_LAUNCH)
    if a is not None:
        await attach_action(db, a, session_id)


async def attach_action(db, a: Action, session_id: int) -> None:
    res = dict(a.resultat or {})
    if res.get("session_id") is not None:
        return
    res["session_id"] = session_id
    await adb.complete_result(db, a.id, res)
    # The session spawned for an availability holds it (it has no origin
    # thread).
    from ..availability import after_launch
    await after_launch(db, a, session_id)
    row = await cdb.session(db, session_id)
    # A session declared without a role (served by the Claude Code daemon,
    # which does not pass on the spawn role) takes that of the spawn.
    role = dl.role_on_attach(row.role if row else None, a.parametres)
    if role is not None:
        try:
            await identities.set_role(db, session_id, role)
            row = await cdb.session(db, session_id)
        except identities.RoleTaken:
            pass                    # an open sister carries it: the session stays without a role
    # The successor of a handoff takes over the former one (threads, requests,
    # role), then the former one is terminated or marked. Deferred import:
    # services.relais imports this package.
    from .. import handoffs as handoff_svc
    await handoff_svc.after_rattachement(db, context.current(), a, session_id)
    tid = a.fil_origine
    t = await tdb.get(db, tid) if tid else None
    if row is None or t is None or t.is_archived:
        return
    # The spawned session only enters if its agent is admitted to the thread
    # (the declaration itself must not fail).
    if not await pdb.admitted(db, tid, row.agent_id, session_id):
        return
    qui = a.signataire
    historique = bool((a.parametres or {}).get("historique", True))
    await tdb.enter(db, tid, row.agent_id, a.demandeur_agent,
                    historique, clock.now(), session_id=session_id, event="invitation",
                    event_data={"par": "lancement", "qui": qui, "invite": nom_session(row),
                                "historique": historique}, text_fn=ev.texte)
