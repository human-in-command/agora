"""Change the effort of a live session. See `services/lancement/__init__.py` for
the overview of the package.

The path (the pattern of "terminate", `cycle_session.py`):

1. an actor (the human through the interface, or the session itself, never an
   agent on another) requests the change: `changer_effort` checks
   (`domain/lancement.verifier_effort_chaud`: the family can set it live, the
   level is well formed), creates the action `agora/session.effort.set`
   (target: the installation of the tool on the session's machine) and writes
   the `effort` line in each open thread of the session: ONE transaction: the
   machine never takes an action whose line is missing;
2. the machine service (the `agora` client) takes it through its long-poll
   (`attendre` reads `dl.TYPES`, which carries the type) and returns it: done,
   the line already states the change (applied on the next turn, which it
   says); refused or failed (engine, turn in flight), `lignes_echec` retracts
   it: same event, waking nobody;
3. the connector sets the level on the tool's engine (zcode:
   `session/setThoughtLevel`); the measurement (`sessions.raisonnement`) will
   follow on the completed turn.
"""

from typing import Optional

from ... import clock
from ...actor import Actor
from ...db import actions as adb
from ...db import capabilities as cdb
from ...db import threads as tdb
from ...domain import launch as dl
from ...domain.action import REQUESTED, Action
from ...domain.session import Session
from ...domain.ownership import owns
from ...errors import AgoraError
from .. import participants
from ._common import action_view, insert_line, line, nom_session, owner_of


async def changer_effort(db, config, caller_actor: Actor, session_id: int, niveau, *,
                         thread_id: Optional[int] = None,
                         user_id: Optional[int] = None) -> dict:
    """Requests the effort change of a live session: the action goes to the
    installation of the tool on the session's machine, the `effort` line is
    read in each of its open threads, waking nobody. Returns the action
    (`action_vue` shape) plus `session_id`. Refusals: 404 `session_inconnue`
    (also someone else's session, nothing can be enumerated), 403
    `autre_session` (an agent only changes ITS session: the rule of the agent
    door `own_session`, kept by the service), 409 `session_close`,
    `actions_coupees`, `pas_de_poste` (capability absent or silent machine),
    422 `raisonnement_non_permis` (the family cannot do it live) or
    `champ_invalide` (level absent or malformed): all BEFORE any action.
    """
    row = await cdb.session(db, session_id)
    if row is not None and not owns(await owner_of(db, caller_actor, user_id),
                                       row.proprietaire):
        row = None
    if row is None:
        raise participants.unknown_session_ref(str(session_id))
    if caller_actor.is_agent and caller_actor.session_id != session_id:
        raise AgoraError(
            403, "autre_session",
            why=f"Session {caller_actor.session_id} can only change its own effort, not "
                f"session {session_id}'s.",
            what_to_do="Ask the human to change it (from the interface), "
                       "or ask the session itself.",
            session_id=caller_actor.session_id, target=session_id)
    outil = dl.tool_of_session(row.capacites, row.agent_type)
    if row.ended_at is not None:
        raise AgoraError(
            409, "session_close",
            why=f"Session {session_id} has already ended: its effort can no longer be changed.",
            what_to_do="Choose the effort when spawning a new session.",
            session_id=session_id)
    try:
        niveau = dl.check_warm_effort(outil, niveau)
    except dl.Refusal as r:
        raise AgoraError(r.statut, r.code,
                         why=f"Effort change refused: {r.why_text}.",
                         what_to_do="Spawn effort levels: agora spawn --effort.",
                         session_id=session_id) from None
    if not config.actions.actif:
        raise AgoraError(
            409, "actions_coupees",
            why="the master actions switch (actions.actif) is off",
            what_to_do="Nothing to do: only the human can turn it back on.",
            session_id=session_id)
    # The target: the installation of the tool on the session's machine (the
    # same computation as for the end, `cycle_session._installation_de`).
    insts = await cdb.installations(db)
    inst = ((next((i for i in insts if i["id"] == row.installation_id), None)
             if row.installation_id else None)
            or next((i for i in insts if i["machine_id"] == row.machine_id
                     and i["outil"] == outil), None))
    if not dl.effort_possible(inst, clock.now_dt(), float(config.actions.poste_vivant_s),
                              lambda v: clock.parse(v) if v else None):
        why_text = ("the host service does not declare agora/session.effort.set, or no longer "
                    "responds" if inst is not None else
                    f"no live host service serves {outil} on {row.machine}")
        raise AgoraError(
            409, "pas_de_poste", why=why_text,
            what_to_do="Check the host (agora etat): this capability requires an up-to-date "
                       "client.", session_id=session_id)
    kind = caller_actor.kind if caller_actor.kind in ("agent", "humain", "operateur") else "operateur"
    parametres = {"outil": outil, "session_key": row.session_key, "session": row.id,
                  "raisonnement": niveau}
    # The line, in each open thread of the session (the pattern of renaming,
    # `services/sessions/settings._tracer_renommage`); `session` in the data
    # makes it silent (`LIGNES_SANS_LIVRAISON`): a session life event does not
    # start a turn.
    data = {"qui": caller_actor.signataire, "par": kind, "session": nom_session(row),
            "niveau": niveau}
    thread_rows = await tdb.session_threads(db, row.agent_id, session_id)
    now = clock.now()
    async with db.transaction() as con:
        aid = await adb.insert_action(
            con, dl.TYPE_EFFORT, cible_session=row.id, cible_installation=inst["id"],
            demandeur_kind=kind, demandeur_agent=caller_actor.agent_id,
            demandeur_session=caller_actor.session_id, demandeur_handle=caller_actor.handle,
            fil_origine=thread_id, parent_action=None, profondeur=1, etat=REQUESTED,
            parametres=parametres, resultat=None, now=now)
        for tid in thread_rows:
            await insert_line(con, tid, "effort", {**data, "action": aid}, caller_actor)
    return {**action_view(await adb.action(db, aid)), "session_id": row.id}


async def lines_failure(db, a: Action, raison: str) -> None:
    """The machine did not return the change (refused, failed, or never returned:
    the sweeper): the request line retracts it in each open thread of the
    session, same event, waking nobody. A vanished session (no more row) writes
    nowhere; its thread keeps the request line.
    """
    if a.cible_session is None:
        return
    row = await cdb.session(db, a.cible_session)
    if row is None:
        return
    data = {"session": nom_session(row), "echec": raison[:500], "action": a.id}
    for tid in await tdb.session_threads(db, row.agent_id, row.id):
        await line(db, tid, "effort", data, None)
