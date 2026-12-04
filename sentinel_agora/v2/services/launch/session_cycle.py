"""Terminate a session (step 4 of the path; three modes, and in batch). See
`services/lancement/__init__.py` for the overview of the package.

Decisions: "terminate" kills the process everywhere, including a session
started outside Agora; a session whose process is already dead is closed in
Agora only. The mode is computed by `domain.lancement.mode_fin` (pure) from
what `contextes_fin` reads in the database; the "Sessions" view (`liste.py`)
and the action read the SAME computation:

- `processus` through `lancement`: the session was spawned by Agora, the action
  `agora/session.terminate` goes to the machine that spawned it (as before; the
  spawn is found again after the fact when the action was never returned
  (blocked machine, sweeper passed): see `_rattacher_orphelin`);
- `processus` through `cle` or `pid`: the session was not spawned by Agora, the
  action goes to the machine of its session (its installation: agent's machine
  x tool), which declares it knows how to find it again (sub-capability
  `modes`);
- `agora_seul`: process dead or not wakeable: immediate closing in the database
  (`detachee`), traced by a `faite` action that goes to no machine, and removal
  from threads.

Rights unchanged (policy "terminer"): the user or the operator, the session
that spawned it, or the session itself.
"""

from typing import Optional

from ... import clock, policy
from ...actor import Actor
from ...db import actions as adb
from ...db import capabilities as cdb
from ...db import identities
from ...domain import launch as dl
from ...domain import pulse as pulse_rules
from ...domain.action import REQUESTED, DONE, Action
from ...domain.session import Session
from ...errors import AgoraError
from .. import participants
from ...domain.ownership import owns
from ._common import action_view, line, nom_session, owner_of

# A batch termination: bound on the number of sessions per call.
BATCH_MAX = 50


async def terminate_ref(db, config, caller_actor: Actor, session_ref: str,
                       thread_id: Optional[int] = None, *,
                       user_id: Optional[int] = None) -> dict:
    """`terminer`, but the target is designated by a number, a code or a role
    (`agora terminer`), resolved by
    `services.participants.resolve_session_ref`; 404 `session_inconnue` if the
    reference designates nothing (`participants.session_ref_inconnue`).
    """
    # A role is looked up among the owner's sessions.
    row = await participants.resolve_session_ref(db, session_ref,
                                                 await owner_of(db, caller_actor, user_id))
    if row is None:
        raise participants.unknown_session_ref(session_ref)
    return await terminer(db, config, caller_actor, row.id, thread_id, user_id=user_id)


async def terminate_launch(db, config, caller_actor: Actor, action_id: int,
                             thread_id: Optional[int] = None, *,
                             user_id: Optional[int] = None) -> dict:
    """Stop, by its action number, a spawn whose session never declared itself
    (`agora terminer --action N`): the machine finds the job in its table of
    spawns and stops it (`claude stop`). Same rights as `terminer` (policy
    "terminer": the human, the operator, the session that requested the spawn);
    a spawn of someone else's machine, or an action that is not one: the same
    404 `lancement_inconnu` (nothing can be enumerated). The other refusals are
    those of `dl.verifier_fin_lancement`. If the spawn produced a declared
    session (only one per action: `resultat.session_id`), the action designates
    it: it is terminated as by `terminer` (same refusals, including
    `session_close` if it is already ended) and the response carries
    `session_id` and `lancement`. Returns the end action plus `mode` and `via`.
    """
    launch_row = await adb.action(db, action_id)
    inst = (await cdb.installation(db, launch_row.cible_installation)
            if launch_row is not None and launch_row.type == dl.TYPE_LAUNCH and launch_row.cible_installation
            else None)
    owner_row = await owner_of(db, caller_actor, user_id)
    machine = next((m for m in await cdb.machines(db) if inst and m["id"] == inst["machine_id"]),
                   None) if inst else None
    if inst is None or machine is None or not owns(owner_row, machine.get("proprietaire")):
        launch_row = None
    lineage_chain = (await identities.lineage(db, caller_actor.session_id)
              if caller_actor.session_id is not None else set())
    if launch_row is not None and not policy.can("terminer", dl.kinds_end(
            kind=caller_actor.kind, lineage_chain=lineage_chain, session_target=-1, launch=vars(launch_row))):
        raise AgoraError(403, "pas_lanceur",
                         why=f"Spawn {action_id} can only be stopped by the human (or "
                             "operator) or by the session that requested it.",
                         what_to_do="Ask the spawning session in the thread, or the human.",
                         action_id=action_id)
    declared = (launch_row.resultat or {}).get("session_id") if launch_row is not None else None
    if declared is not None:
        fin = await terminer(db, config, caller_actor, int(declared), thread_id, user_id=user_id)
        return {**fin, "session_id": int(declared), "lancement": action_id}
    ends = await adb.launch_ends(db, action_id, dl.TYPE_TERMINATE) if launch_row else []
    now = clock.now_dt()
    try:
        job = dl.check_launch_end(
            actif=bool(config.actions.actif), launch=vars(launch_row) if launch_row else None,
            terminate_launch=dl.termination(inst, now, float(config.actions.poste_vivant_s),
                                              _lire),
            ends=[{"etat": f.etat} for f in ends])
    except dl.Refusal as r:
        raise AgoraError(r.statut, r.code, why=f"Termination refused: {r.why_text}.",
                         what_to_do="See sessions: agora threads; machines: agora machines.",
                         action_id=action_id) from None
    render = launch_row.resultat or {}
    kind = caller_actor.kind if caller_actor.kind in ("agent", "humain", "operateur") else "operateur"
    thread = thread_id or launch_row.fil_origine
    aid = await adb.create_action(
        db, dl.TYPE_TERMINATE, cible_session=None, cible_installation=inst["id"],
        fil_origine=thread, parent_action=launch_row.id, profondeur=1, etat=REQUESTED,
        parametres={"mode": "lancement", "lancement": launch_row.id, "outil": inst["outil"],
                    "job": job, "session_key": render.get("session_key"),
                    # the machine only relies on its table of spawns
                    "sans_session": True},
        resultat=None, now=clock.now(), demandeur_kind=kind, demandeur_agent=caller_actor.agent_id,
        demandeur_session=caller_actor.session_id, demandeur_handle=caller_actor.handle)
    await line(db, thread, "fin_demandee",
                {"qui": caller_actor.signataire, "session": dl.name_launch(launch_row.id), "action": aid},
                caller_actor)
    return {**action_view(await adb.action(db, aid)), "mode": dl.PROCESSUS, "via": "lancement"}


def _declared_wakeup(s: Session) -> Optional[bool]:
    """What its machine's connector declares about the session's wake-up: True (it
    knows how to wake it), False (no: "process not found"…), None (nothing
    declared). Only the declaration is passed: `vars(s)` would carry `reveil_*`
    columns at None that would mask `capacites`.
    """
    r = pulse_rules.wakeup_declaration({"capacites": s.capacites})
    return None if r is None else r.oui


def _lire(v: Optional[str]):
    return clock.parse(v) if v else None


def _installation_of(s: Session, by_id: dict, by_tool: dict) -> Optional[dict]:
    """The session's installation: set (`installation_id`), otherwise guessed:
    agent's machine x tool.
    """
    return (by_id.get(s.installation_id) if s.installation_id else None) or \
        by_tool.get((s.machine_id, dl.tool_of_session(s.capacites, s.agent_type)))


async def _attach_orphan(db, sessions: list[Session], launch_row: dict[int, Action],
                              by_id: dict, by_tool: dict) -> None:
    """For the sessions spawned WITHOUT a returned spawn (the machine took the
    action without ever returning it (blocked) and the sweeper failed it, or
    returned it with its key after the declaration), find the spawn again after
    the fact (`dl.lancement_orphelin`, pure): the session then ends as a
    spawned one. A session that has a returned spawn is never touched again.
    """
    missing_rows = [s for s in sessions if s.id not in launch_row]
    if not missing_rows:
        return
    candidates = await adb.launches_without_session(db, dl.TYPE_LAUNCH)
    if not candidates:
        return
    by_action = {c.id: c for c in candidates}
    raw_rows = [vars(c) for c in candidates]
    for s in missing_rows:
        inst = _installation_of(s, by_id, by_tool)
        a = dl.orphan_launch(
            installation_id=inst["id"] if inst else None,
            session_key=s.session_key, started_at=s.started_at,
            candidates=raw_rows, parse=_lire)
        if a is not None:
            launch_row[s.id] = by_action[a["id"]]


async def contexts_end(db, config, sessions: list[Session]) -> dict[int, dict]:
    """For each session: its listening state, its spawn (or None), its session's
    installation, and its end mode (`dl.ModeFin`). Grouped reads
    (installations, spawns), never one per session.
    """
    now = clock.now_dt()
    fenetre = float(config.actions.poste_vivant_s)
    insts = await cdb.installations(db)
    by_id = {i["id"]: i for i in insts}
    by_tool = {(i["machine_id"], i["outil"]): i for i in insts}
    launch_row = await adb.session_launches(db, [s.id for s in sessions], dl.TYPE_LAUNCH)
    await _attach_orphan(db, sessions, launch_row, by_id, by_tool)

    out = {}
    for s in sessions:
        etat = pulse_rules.session_state(now, vars(s), config.pulse.window_s,
                                         config.sessions.inactive_after_min(s.agent_type))
        a = launch_row.get(s.id)
        inst = _installation_of(s, by_id, by_tool)
        fin = dl.mode_end(
            actif=bool(config.actions.actif), session_terminated=s.ended_at is not None,
            # Delivery blocked, `injoignable` (unreachable) but not dead.
            dead_row=not s.livraison_bloquee and dl.processus_mort(etat, _declared_wakeup(s)),
            launch=vars(a) if a else None,
            terminate_launch=dl.termination(by_id.get(a.cible_installation) if a else None,
                                              now, fenetre, _lire),
            installation_session=inst["id"] if inst else None,
            terminate_session=dl.termination(inst, now, fenetre, _lire),
            session_key=s.session_key, pid=s.pid)
        out[s.id] = {"etat": etat, "lancement": a, "installation": inst, "fin": fin}
    return out


async def terminer(db, config, caller_actor: Actor, session_id: int,
                   thread_id: Optional[int] = None, *, user_id: Optional[int] = None,
                   commentaire: Optional[str] = None) -> dict:
    """Terminates a session according to its mode (see the module). Returns the
    action (`action_vue` shape) plus `mode` and `via`. Refusals: 404
    `session_inconnue` (also someone else's session: only those of the caller's
    owner, `acteur.proprietaire_de`), 403 `pas_lanceur` (before everything
    else: a caller without the right learns nothing of the state), 409 with the
    code of the `non` mode (`session_close`, `actions_coupees`, `pas_de_poste`,
    `pas_lancee`). `commentaire` (optional, already cleaned by the route),
    carried by the action and the event line if given.
    """
    row = await cdb.session(db, session_id)
    if row is not None and not owns(await owner_of(db, caller_actor, user_id),
                                       row.proprietaire):
        row = None
    if row is None:
        # The same 404 as someone else's or a nonexistent session, and as
        # `terminer_ref` (nothing can be enumerated).
        raise participants.unknown_session_ref(str(session_id))
    launch_row = await adb.session_launch(db, session_id, dl.TYPE_LAUNCH)
    if launch_row is None:
        # Never returned (blocked machine; sweeper passed) while the
        # conversation itself may have declared itself: after-the-fact
        # attachment, the same computation as the view (`contextes_fin`).
        insts = await cdb.installations(db)
        attached: dict[int, Action] = {}
        await _attach_orphan(db, [row], attached,
                                  {i["id"]: i for i in insts},
                                  {(i["machine_id"], i["outil"]): i for i in insts})
        launch_row = attached.get(session_id)
    # Who may terminate (policy "terminer").
    lineage_chain = (await identities.lineage(db, caller_actor.session_id)
              if caller_actor.session_id is not None else set())
    # `genres_fin` stays generic (Mapping): bridge through `vars()`.
    if not policy.can("terminer", dl.kinds_end(
            kind=caller_actor.kind, lineage_chain=lineage_chain, session_target=session_id,
            launch=vars(launch_row) if launch_row else None)):
        raise AgoraError(403, "pas_lanceur",
                         why=f"Session {session_id} can only be terminated by the human (or "
                             "operator), by the session that spawned it, or by itself.",
                         what_to_do="Ask the spawning session in the thread, or the human.",
                         session_id=session_id)
    ctx = (await contexts_end(db, config, [row]))[row.id]
    try:
        fin = dl.check_end(ctx["fin"])
    except dl.Refusal as r:
        raise AgoraError(r.statut, r.code, why=f"Termination refused: {r.why_text}.",
                         what_to_do="Close the session where it is running.",
                         session_id=session_id, mode=dl.NO) from None
    return await ask_end(db, caller_actor, row, launch_row, fin, thread_id,
                              commentaire=commentaire)


async def ask_end(db, caller_actor: Actor, row: Session, launch_row: Optional[Action],
                       fin: dl.ModeEnd, thread_id: Optional[int] = None,
                       extra: Optional[dict] = None,
                       commentaire: Optional[str] = None) -> dict:
    """The end of `row` according to its mode (`processus` or `agora_seul`),
    rights already checked by the caller (`terminer`, or the handoff, which
    checked them on its request). `extra`: additional parameters for the action
    (the handoff that requested it). `commentaire` (optional, non-empty,
    already cleaned by the route), carried by the action parameters and by the
    thread event line if given; without it, nothing more written than before.
    """
    kind = caller_actor.kind if caller_actor.kind in ("agent", "humain", "operateur") else "operateur"
    requester = dict(demandeur_kind=kind, demandeur_agent=caller_actor.agent_id,
                     demandeur_session=caller_actor.session_id, demandeur_handle=caller_actor.handle)
    if fin.mode == dl.AGORA_ONLY:
        return await _close_in_agora(db, caller_actor, row, fin, thread_id, requester,
                                        commentaire)
    inst = await cdb.installation(db, fin.installation_id)
    if fin.via == "lancement":
        thread = thread_id or launch_row.fil_origine
        render = launch_row.resultat or {}
        if dl.end_launch_by_key(render=render, session_key=row.session_key,
                                    installation=inst):
            # Spawn expired without a returned job (the machine would refuse
            # "claude stop" without a job): the machine finds the conversation
            # by its key, the contract of termination outside a spawn.
            parametres = {"mode": "hors_lancement", "par": dl.MODE_KEY,
                          "outil": inst["outil"], "session_id": row.id, "code": row.code,
                          "session_key": row.session_key, "pid": row.pid, "cwd": row.cwd,
                          "lancement": launch_row.id}
        else:
            parametres = {"mode": "lancement", "lancement": launch_row.id, "outil": inst["outil"],
                          "job": render.get("job"),
                          # A never-returned action did not return the key; the
                          # session's own, declared by the connector, says the
                          # same conversation.
                          "session_key": render.get("session_key") or row.session_key}
        parent = launch_row.id
    else:
        # Connector contract for a session it did not spawn: README, "Spawn and
        # terminate a session", termination outside a spawn.
        thread = thread_id
        parametres = {"mode": "hors_lancement", "par": fin.via, "outil": inst["outil"],
                      "session_id": row.id, "code": row.code,
                      "session_key": row.session_key, "pid": row.pid, "cwd": row.cwd}
        parent = None
    if extra:
        parametres.update(extra)
    if commentaire:
        parametres["commentaire"] = commentaire
    aid = await adb.create_action(
        db, dl.TYPE_TERMINATE, cible_session=row.id, cible_installation=inst["id"],
        fil_origine=thread, parent_action=parent, profondeur=1, etat=REQUESTED,
        parametres=parametres, resultat=None, now=clock.now(), **requester)
    await line(db, thread, "fin_demandee",
                {"qui": caller_actor.signataire, "session": nom_session(row), "action": aid,
                 **({"commentaire": commentaire} if commentaire else {})}, caller_actor)
    return {**action_view(await adb.action(db, aid)), "mode": fin.mode, "via": fin.via}


async def _close_in_agora(db, caller_actor: Actor, row: Session, fin: dl.ModeEnd,
                             thread_id: Optional[int], requester: dict,
                             commentaire: Optional[str] = None) -> dict:
    """`agora_seul` mode: no action to a machine. The end is traced like the
    others (an `agora/session.terminate` action, already `faite`, without a
    target installation: no machine will take it), the session is ended
    (`detachee`) and leaves its threads. The human's comment, if given, is
    carried by the action and the `fin_faite` line.
    """
    now = clock.now()
    parametres = {"mode": dl.AGORA_ONLY, "raison": fin.raison}
    if commentaire:
        parametres["commentaire"] = commentaire
    aid = await adb.create_action(
        db, dl.TYPE_TERMINATE, cible_session=row.id, cible_installation=None,
        fil_origine=thread_id, parent_action=None, profondeur=1, etat=DONE,
        parametres=parametres,
        resultat={"statut": "fait", "detail": "fermée dans Agora seulement : " + fin.raison},
        now=now, **requester)
    await identities.detach(db, row.id, now)
    await line(db, thread_id, "fin_faite",
                {"session": nom_session(row), "action": aid,
                 **({"commentaire": commentaire} if commentaire else {})}, caller_actor)
    # Deferred import: cycle between services.thread_actions and services.lancement (see
    # the header note of `poste.py`).
    from .. import thread_actions as threads_svc
    await threads_svc.end_of_sessions(db, [row.id])
    return {**action_view(await adb.action(db, aid)), "mode": fin.mode, "via": None}


async def terminate_batch(db, config, caller_actor: Actor, session_ids: list[int], *,
                       user_id: Optional[int] = None,
                       commentaire: Optional[str] = None) -> dict:
    """"Terminate the selection". Each session is terminated as by `terminer`
    (same rights, same mode), independently of the others: one refusal does not
    stop the batch. `commentaire` (optional), carried by each end performed in
    the batch. Returns `{resultats: [{session_id, ok, mode, via?, action?} |
    {session_id, ok: false, statut, code, raison}], faites, refusees}` in the
    requested order (duplicates removed).
    """
    results = []
    for sid in dict.fromkeys(session_ids):
        try:
            a = await terminer(db, config, caller_actor, sid, user_id=user_id,
                               commentaire=commentaire)
        except AgoraError as e:
            results.append({"session_id": sid, "ok": False, "statut": e.status,
                              "code": e.body.get("error"), "raison": e.body.get("why")})
            continue
        results.append({"session_id": sid, "ok": True, "mode": a["mode"], "via": a["via"],
                          "action": a})
    ok = sum(1 for r in results if r["ok"])
    return {"resultats": results, "faites": ok, "refusees": len(results) - ok}
