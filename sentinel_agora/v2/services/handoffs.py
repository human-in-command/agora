"""Hand off a session: the sequence. The rules are pure (`domain/relais.py`, which
describes the states); the table: `db/relais.py`.

1. `demander` (the "Hand off" button of the Sessions view, `agora relais
   <session>`): rights (`policy` "relayer": the owning human, the operator, the
   session itself or the one that spawned it), open session, only one handoff
   at a time, the successor must be able to start (same live machine, same
   tool, same folder or repository: `_preparer`, the spawn guards). Then a
   delivery line to the session: "post your handoff" (its inbox, wake-up
   included);
2. `deposer` (`agora passation`): the handoff, bounded and passed through the
   secret guard, then `_lancer_releve`: the action `agora/host.session.spawn`
   WITHOUT an origin thread, parameters `relais`, `ancienne`, `fils`, `lieu`:
   the successor's prompt (`_pour_poste` of the spawn) carries the handoff;
3. `apres_rattachement` (called by `lancement.rattacher_action` when the
   successor declares itself): `db/relais.transferer` (the successor inherits
   everything, like a relaunch), a line "X relayée par Y (passation)" in each
   transferred thread, then `_finir_ancienne`: terminated (spawned by Agora:
   the existing "terminate" action), closed in Agora (dead process), otherwise
   marked "relayee" (handed off) with a last message;
4. abort: `expirer` (the sweeper: deadlines, failed spawn, session ended before
   its handoff), `lancement_echoue` (the machine returns a failure). The former
   session stays in place and is notified; the human reads it in "For You"
   (`pour_toi`, `vu`).

The handoff is made for Claude Code and ZCode in the same way: spawn and end go
through the existing actions, which each connector adapter knows how to
execute.
"""

from __future__ import annotations

from typing import Optional

from .. import clock, policy
from ..actor import Actor, owner_of
from ..db import actions as adb
from ..db import capabilities as cdb
from ..db import delivery, identities, messages
from ..db import documents as ddb
from ..db import handoffs as rdb
from ..db import auto_successor as radb
from ..db import wakeups as revdb
from ..db import threads as tdb
from ..db import decks as ddeck
from ..domain import capabilities as dcap
from ..domain import events as ev
from ..domain import thread_rules
from ..domain import sole_thread
from ..domain import guard
from ..domain import integration as di
from ..domain import launch as dl
from ..domain import metrics as dm
from ..domain import pulse as pulse_rules
from ..domain import handoffs as dr
from ..domain import auto_successor as dra
from ..domain import zdr
from ..domain.action import REQUESTED, FAILED, REJECTED
from ..domain.ownership import owns
from ..domain.session import Session
from ..errors import AgoraError
from . import participants
from . import wakeups as wakeups_svc
from .requests import state_of


def _launch():
    # Deferred import: services.lancement imports this module (attachment,
    # machine result); the reverse at load time would loop.
    from . import launch
    return launch


def _name(row: Optional[Session]) -> str:
    from .launch._common import nom_session
    return nom_session(row) if row is not None else "?"


async def _names(db, ids) -> dict[int, str]:
    ids = [i for i in ids if i is not None]
    return {i: _name(s) for i, s in (await cdb.sessions(db, ids)).items()}


def _feedback_kw(config) -> dict:
    """What is needed to compute the successor's `retour` in a view (the clock,
    and the successor's declaration delay); nothing without config.
    """
    if config is None:
        return {}
    return {"now": clock.now_dt(), "delai_retour_min": float(config.relais.delai_releve_min)}


async def vue(db, rel: dict, config=None) -> dict:
    return dr.vue(rel, await _names(db, (rel.get("session_id"), rel.get("releve_session"))),
                  **_feedback_kw(config))


def _actor(rel: dict) -> Actor:
    """The requester of the handoff, on whose behalf the successor is spawned and
    the former one terminated (their rights were checked at request time).
    """
    return Actor(rel["demandeur_kind"], rel.get("demandeur_agent"),
                  rel.get("demandeur_session"), rel["demandeur_handle"],
                  rel.get("demandeur_nom"))


# The refusals of the model and effort chosen at handoff.
_CHOICE_ADVICE = {
    "modele_hors_catalogue": "Choose a model from the tool's catalog on this machine (agora "
                             "machines), or hand off without --model: the successor keeps the "
                             "previous session's.",
    "raisonnement_non_permis": "Choose a level for the tool (agora help handoff, --effort), "
                               "or hand off without --effort: the successor keeps the "
                               "previous session's.",
    "zdr_required": "Choose a ZDR-compliant tool, hand off without --tool to let Agora "
                    "arbitrate, or mark this repository as not requiring ZDR in the Machines "
                    "screen.",
}

_HANDOFF_TOOL_PREFLIGHTS = dl.PreflightBrief()


def _refusal_launch(r: dl.Refusal) -> AgoraError:
    return AgoraError(r.statut, r.code, why=f"Handoff impossible: {r.why_text}.",
                      what_to_do=_CHOICE_ADVICE.get(
                          r.code, "See machines that can spawn: agora machines (or the "
                                  "Machines view); otherwise, compact inside the tool."))


async def _preparer(db, config, row: Session, launch_row,
                    demande: Optional[dict] = None, *,
                    declencheur: str = dra.MANUEL, agent: bool = True,
                    allow_changement_tool: bool = False) -> dict:
    """The spawn parameters of the successor, checked by the spawn guards
    (`domain/lancement.verifier_lancement`): same machine as the former one,
    same tool (or the tool chosen at a manual handoff, or at a credit switch
    when `autoriser_changement_outil=True`), its folder (or its repository),
    its role, its model if the machine's catalog carries it. Raises 409/422 if
    the successor cannot start. `lanc`: the former one's spawn (or None).
    """
    tool_actuel = dl.tool_of_session(row.capacites, row.agent_type)
    from .launch._common import choice_by_kind, repository_to_approve_offer, offers, no_offer_reason
    from .launch.launching import refusal_repository
    my_offers = await offers(db, row.proprietaire)
    installations_cache: Optional[list[dict]] = None
    choice_cache: dict[int, dict] = {}
    request_eff = dict(demande or {})
    tool_request = request_eff.get("outil")
    arbitration_view: Optional[dict] = None
    cand: Optional[dict] = None
    rang_trace: Optional[int] = None
    machine_id = getattr(row, "machine_id", None)
    machine_choices = (await choice_by_kind(db, machine_id, choice_cache)
                       if db is not None and machine_id is not None else {})
    # Without an explicit --outil or --modele (manual handoff or automatic
    # context successor), Agora automatically chooses the best (tool, model)
    # pair of the equivalent class according to the available credits.
    if tool_request is None and "modele" not in request_eff and row.proprietaire is not None:
        from ..domain import credit_failover as dbc
        from . import model_selection as arbitration_svc
        arbitration_view = await arbitration_svc.vue(db, row.proprietaire)
        offers_m_raw = [o for o in my_offers if o.machine == row.machine]
        offers_m = [{"outil": o.outil, "modeles": o.modeles} for o in offers_m_raw]
        zdr_required = zdr.session_requires_zdr(
            cwd=row.cwd,
            repo=row.repo,
            depots_details=(o.depots_detail for o in offers_m_raw),
            choice_of_machine=machine_choices,
        )
        cand = dbc.choose_best_candidate(
            rang=dbc.rank_of_session(row.modele),
            arbitration_preview=arbitration_view,
            offers_machine=offers_m,
            now=clock.now_dt(),
            tool_actuel=tool_actuel,
            zdr_required=zdr_required,
        )
        if cand is not None and cand["outil_change"]:
            # Check that the repository is approved for the new tool before
            # switching: otherwise, stay cautiously on the current tool.
            offer_c = next((o for o in my_offers
                            if o.machine == row.machine and o.outil == cand["outil"]), None)
            approved = offer_c is not None
            if approved:
                target_c = dr.target_successor(cwd=row.cwd, repo=row.repo,
                                          parcourir=bool(offer_c.parcourir))
                installations_cache = await cdb.installations(db)
                if await repository_to_approve_offer(
                    db, offer_c,
                    depot="" if target_c["dossier"] else (target_c["depot"] or ""),
                    dossier=target_c["dossier"] or "",
                    installations=installations_cache, choice_cache=choice_cache,
                ) is not None:
                    approved = False
            if approved:
                tool_request = cand["outil"]
                allow_changement_tool = True
                if cand.get("modele"):
                    request_eff["modele"] = cand["modele"]
        elif dbc.relay_takes_same_tool_model(row.modele, cand):
            # Same tool, but the session runs a model kept out of arbitration:
            # the relay takes the arbitration of its level instead of handing
            # the model over.
            request_eff["modele"] = cand["modele"]
        if cand is not None and cand.get("modele"):
            # An arbitration key that names an effort (`glm-5.3-high`) for a
            # model id that does not carry it: that effort is asked for.
            effort = dl.effort_of_catalogue(cand.get("modele_catalogue"), cand["modele"], cand["outil"])
            if effort and request_eff.get("modele") == cand["modele"]:
                request_eff.setdefault("raisonnement", effort)
            if request_eff.get("modele") == cand["modele"]:
                rang_trace = dbc.rank_of_session(row.modele)
    if tool_request is not None:
        raw_tool = dr.check_handoff_tool(
            tool_request, declencheur=declencheur,
            allow_auto=allow_changement_tool)
        resolu_tool = di.resolve_one(raw_tool, row.machine or "", my_offers)
        outil = resolu_tool or raw_tool
    else:
        outil = tool_actuel
    tool_change = bool(outil and outil != tool_actuel)
    offer = next((o for o in my_offers
                  if o.machine == row.machine and o.outil == outil), None)
    cible = dr.target_successor(cwd=row.cwd, repo=row.repo,
                            parcourir=bool(offer is not None and offer.parcourir))
    role = dr.role_successor(row.role, row.code)
    parametres = launch_row.parametres if launch_row is not None else None
    heritee = launch_row.profondeur if launch_row is not None else None
    try:
        # The choice of the handoff (`None` stored = the tool's default).
        choix = dr.choice_successor(
            outil=outil or "",
            tool_request=(outil if tool_change else None),
            declencheur=declencheur,
            allow_tool_auto=allow_changement_tool,
            **{k: ("" if v is None else v) for k, v in request_eff.items()
               if k in ("modele", "raisonnement")})
        # The model the successor will most likely run, to pick a per-model default.
        model_cand = (choix["modele"] if "modele" in choix else
                      (None if tool_change else dr.launched_successor_model(
                          parametres, row.modele,
                          offer.modeles if offer is not None else ())))
        tool_default = dl.default_effort(outil or "", model_cand,
                                         config.actions.efforts_par_defaut,
                                         config.actions.efforts_par_modele)
        modele, raisonnement = dr.successor_model_effort(
            choix,
            model_herite=dr.launched_successor_model(parametres, row.modele,
                                                 offer.modeles if offer is not None else ()),
            reasoning_herite=(dr.reasoning_successor(row.raisonnement, parametres)
                                 or tool_default),
            tool_change=tool_change,
            tool_target=outil or "",
            default_reasoning=tool_default)
        resolu, role, _, modele, _ = dl.check_launch(
            actif=config.actions.actif, offer=offer,
            machine=row.machine or "", outil=outil or "",
            depot="" if cible["dossier"] else cible["depot"], role=role, brief="",
            thread_state="ouvert", brief_max=config.messages.content_max,
            dossier=cible["dossier"] or "",
            modele=modele if "modele" in choix else (modele or None),
            defaut=config.actions.modeles_par_defaut.get(outil or ""),
            without_offer=(await no_offer_reason(db, row.machine or "", outil or "",
                                                row.proprietaire) if offer is None else None),
            choice_of_machine=machine_choices)
    except dl.Refusal as r:
        raise _refusal_launch(r) from None
    # If the tool changes, also check that the repository is approved for this
    # new tool on this machine (like `lancer.py`).
    if tool_change and offer is not None:
        to_approve_set = await repository_to_approve_offer(
            db, offer,
            depot="" if cible["dossier"] else resolu,
            dossier=resolu if cible["dossier"] else "",
            installations=installations_cache, choice_cache=choice_cache,
        )
        if to_approve_set is not None:
            raise refusal_repository(row.machine or "", outil or "", to_approve_set, agent=agent)
    if cible["dossier"]:
        depot = dl.repository_allowed(cible["depot"], offer.depots) or cible["depot"]
        params = {"dossier": resolu, "depot": depot}
    else:
        params = {"dossier": None, "depot": resolu}
    kept_choices = {
        **({"outil": outil} if "outil" in choix else {}),
        **({"modele": modele} if "modele" in choix else {}),
        **({"raisonnement": raisonnement} if "raisonnement" in choix else {}),
    }
    # Capture the arbitration trace at choice time (before the former one dies
    # or the successor declares itself), not at the end.
    arbitration_trace = None
    model_trace = kept_choices.get("modele") or modele
    if model_trace and row.proprietaire is not None:
        from . import model_selection as arbitration_svc
        if arbitration_view is not None:
            arbitration_trace = arbitration_svc.explanation_of_view(
                arbitration_view, model_trace, rang=rang_trace)
        else:
            arbitration_trace = await arbitration_svc.explanation_for_model(
                db, row.proprietaire, model_trace)
    return {**params, "machine": row.machine, "outil": outil, "role": role, "modele": modele,
            "raisonnement": raisonnement,
            "choix": kept_choices,
            **({"arbitrage": arbitration_trace} if arbitration_trace else {}),
            "isolation": dr.isolation_for_successor(parametres, outil or "",
                                                  tool_change=tool_change),
            "installation_id": offer.installation_id, "profondeur_heritee": heritee,
            "lieu": dr.lieu(params)}


async def _own_session(db, qui: Actor, user_id: Optional[int], ref: str) -> Session:
    owner_row = await owner_of(db, qui, user_id)
    s = await participants.resolve_session_ref(db, ref, owner_row)
    row = await cdb.session(db, s.id) if s is not None else None
    if row is None or not owns(owner_row, row.proprietaire):
        # Someone else's or a nonexistent session: the same 404 (nothing can be
        # enumerated).
        raise participants.unknown_session_ref(ref)
    return row


def _end_prevue(fin: dl.ModeEnd) -> str:
    return {"terminer": "it will be terminated by its host",
            "fermer": "it will be closed in Agora (dead process)",
            "marquer": "managed outside Agora, it will be marked \"handed off\" and notified"}[
        dr.decision_end(fin)]


async def ask(db, config, qui: Actor, ref: str, *, user_id: Optional[int],
                   declencheur: str = dra.MANUEL, contexte: Optional[int] = None,
                   seuil: Optional[int] = None, outil: Optional[str] = None,
                   modele: Optional[str] = None,
                   raisonnement: Optional[str] = None,
                   confirmer: bool = False,
                   allow_changement_tool: bool = False,
                   reason_credit: Optional[str] = None,
                   handoff_note_immediate: Optional[str] = None,
                   line_request_custom: Optional[str] = None) -> dict:
    """Requests the handoff of session `ref` (number, code or role). Returns
    `{relais, ligne, fin}`. Refusals: 404 `session_inconnue`, 403
    `pas_lanceur`, 403 `liaison_sans_lancement`, 409 `session_close`,
    `relais_en_cours`, `relais_sans_lieu`, and those of the spawn
    (`actions_coupees`, `pas_de_poste`, `hors_racines`, …). `declencheur`
    `auto` (automatic handoff, `services/releve_auto`), with the measured
    `contexte` and the user's `seuil` (threshold): the line to the session says
    so. `outil` (manual handoff only, except `autoriser_changement_outil=True`
    for the credit switch), `modele`, `raisonnement` replace those of the
    former one. `passation_immediate` allows a synthetic rescue successor
    (without waiting for `agora passation` from a session stuck at the 100 % /
    429 wall).
    """
    from .availability import launch_guard
    row = await _own_session(db, qui, user_id, ref)
    ctx = (await _launch().contexts_end(db, config, [row]))[row.id]
    launch_row = ctx["lancement"]
    lineage_chain = (await identities.lineage(db, qui.session_id)
              if qui.session_id is not None else set())
    if not policy.can("relayer", dl.kinds_end(kind=qui.kind, lineage_chain=lineage_chain,
                                                session_target=row.id,
                                                launch=vars(launch_row) if launch_row else None)):
        raise AgoraError(403, "pas_lanceur",
                         why=f"A handoff of session {row.id} can only be requested by the human (or "
                             "operator), by the session that spawned it, or by itself.",
                         what_to_do="Ask the human (Sessions view, ⋯ menu).",
                         session_id=row.id)
    await launch_guard(db, qui)
    dr.check_declenchement(session_terminated=row.ended_at is not None,
                              handoff_active=await rdb.active_of(db, row.id))
    demande = {k: v for k, v in (("outil", outil), ("modele", modele),
                                 ("raisonnement", raisonnement))
               if v is not None}
    params = await _preparer(db, config, row, launch_row, demande, declencheur=declencheur,
                             agent=qui.is_agent,
                             allow_changement_tool=allow_changement_tool)
    if qui.is_agent and declencheur == dra.MANUEL and (
        (outil and outil.strip().lower() != "auto") or modele is not None
    ):
        from ..domain import credit_failover as dbc
        from . import model_selection as arbitration_svc
        preflight_now = clock.now_dt()
        handoff_arbitration_view = await arbitration_svc.vue(db, row.proprietaire)
        dl.check_agent_tool_preflight(
            tool_request=outil,
            model_request=modele,
            confirmer=bool(confirmer),
            memoire=_HANDOFF_TOOL_PREFLIGHTS,
            key_actor=(qui.agent_id, qui.session_id),
            now=preflight_now,
            summary_credits=dbc.summary_state_accounts(handoff_arbitration_view, preflight_now),
            operation="relais",
        )
    if reason_credit:
        params["motif_credit"] = reason_credit
    if handoff_note_immediate is not None:
        params["secours_credit"] = True
    now_dt = clock.now_dt()
    now = clock.format_dt(now_dt)
    delay = float(config.relais.delai_passation_min)
    ech = dr.due_at(now_dt, delay)
    kind = qui.kind if qui.kind in ("agent", "humain", "operateur") else "operateur"
    rid = await rdb.create(
        db, session_id=row.id, agent_id=row.agent_id, demandeur_kind=kind,
        demandeur_agent=qui.agent_id, demandeur_session=qui.session_id,
        demandeur_handle=qui.handle, requester_name=qui.signataire,
        proprietaire=row.proprietaire, parametres=params, due_at=clock.format_dt(ech),
        now=now, declencheur=declencheur,
        triggered_context=contexte if declencheur == dra.AUTO else None,
        triggered_threshold=seuil if declencheur == dra.AUTO else None)
    if rid is None:                    # a simultaneous request won
        dr.check_declenchement(session_terminated=False,
                                  handoff_active=await rdb.active_of(db, row.id)
                                  or {"id": "?", "etat": dr.HANDOFF_NOTE})
    if handoff_note_immediate is not None:
        # Synthetic rescue handoff (session at the 100 % / 429 wall): we do not
        # ask a silent session for a handoff, we spawn directly.
        own = dr.validate_handoff_note(handoff_note_immediate,
                                      dr.handoff_note_max(config.messages.content_max))
        guard.guard_text({"passation": own}, qui.handle, f"relais {rid}")
        await rdb.deposit(db, rid, own, now)
        rel = await _launch_successor(db, config, await rdb.get(db, rid))
        fin = _end_prevue(ctx["fin"])
        choix = dr.mention_choice(params["choix"])
        return {"relais": await vue(db, rel, config),
                "fin": dr.decision_end(ctx["fin"]),
                "ligne": (f"{_name(row)} handed off in fallback mode ({reason_credit or 'credit exhausted'}) "
                          f"on {params['machine']} ({params['outil']}, {params['lieu']}"
                          f"{', ' + choix if choix else ''}); then the previous session: {fin}")}
    line = (line_request_custom
             or (dra.line_request(contexte=contexte or 0, seuil=seuil or 0, delay_min=delay)
                 if declencheur == dra.AUTO
                 else dr.line_request(qui=qui.signataire, delay_min=delay)))
    await delivery.emit(db, [(row.agent_id, row.id)], None, "signal", line, qui.agent_id, now)
    # The open-threads cheat sheet taken over automatically, so that the
    # outgoing session has them before its eyes without reconstructing them
    # from memory.
    for reminder_threads in dr.memory_aid_lines(await thread_inventory(db, row)):
        await delivery.emit(db, [(row.agent_id, row.id)], None, "signal", reminder_threads,
                            qui.agent_id, now)
    fin = _end_prevue(ctx["fin"])
    choix = dr.mention_choice(params["choix"])
    return {"relais": await vue(db, await rdb.get(db, rid), config),
            "fin": dr.decision_end(ctx["fin"]),
            "ligne": (f"{_name(row)} is writing its handoff (before {dr.hour_of_day(ech)}); the successor "
                      f"will start on {params['machine']} ({params['outil']}, {params['lieu']}"
                      f"{', ' + choix if choix else ''}); "
                      f"then the previous session: {fin}")}


async def batched_handoff(session_ids: list[int], ask_one) -> dict:
    """The handoff of several sessions, IN SEQUENCE: each request awaited before
    the next, never in parallel (4 cores). The batch is checked first
    (`dr.verifier_lot`: 10 at most, duplicates removed); one refusal does not
    stop the batch. `demander_un(session_id)`: the action of one session
    (`demander`). Returns `{resultats: [{session_id, ok: true, relais, ligne} |
    {session_id, ok: false, statut, code, raison}], faites, refusees}`, in the
    requested order.
    """
    results = []
    for sid in dr.check_batch(session_ids):
        try:
            r = await ask_one(sid)
        except AgoraError as e:
            results.append({"session_id": sid, "ok": False, "statut": e.status,
                              "code": e.body.get("error"), "raison": e.body.get("why")})
            continue
        results.append({"session_id": sid, "ok": True, "relais": r["relais"],
                          "ligne": r["ligne"]})
    ok = sum(1 for r in results if r["ok"])
    return {"resultats": results, "faites": ok, "refusees": len(results) - ok}


async def ask_batch(db, config, qui: Actor, session_ids: list[int], *,
                       user_id: Optional[int]) -> dict:
    """`POST /v2/ui/sessions/relais`: `demander` for each session, in sequence
    (`relais_en_lot`).
    """
    return await batched_handoff(
        session_ids, lambda sid: ask(db, config, qui, str(sid), user_id=user_id))


async def deposit(db, config, session_id: int, texte, handle: str) -> dict:
    """The session posts its handoff: it is kept, then the successor is spawned.
    Returns `{relais, ligne}`; if the successor can no longer start, the
    handoff is aborted (`relais.etat` says so, 200: the handoff text is kept).
    Refusals: 404 `pas_de_relais`, 409 `passation_deposee`, `relais_abandonne`,
    `relais_fait`, 422 `passation_vide`, `champ_invalide` (too long), secret
    guard.
    """
    rel = await rdb.active_of(db, session_id) or await rdb.last_of(db, session_id)
    dr.check_repository(rel)
    own = dr.validate_handoff_note(texte, dr.handoff_note_max(config.messages.content_max))
    guard.guard_text({"passation": own}, handle, f"relais {rel['id']}")
    if not await rdb.deposit(db, rel["id"], own, clock.now()):
        dr.check_repository(await rdb.get(db, rel["id"]))
    rel = await _launch_successor(db, config, await rdb.get(db, rel["id"]))
    if rel["etat"] == dr.ABANDONED:
        return {"relais": await vue(db, rel), "ligne": rel["raison"]}
    p = rel["parametres"]
    choix = dr.mention_choice(p.get("choix"))
    line = (f"successor launched (action {rel['action_id']}) on {p['machine']} "
             f"({p['outil']}, {p['lieu']}{', ' + choix if choix else ''}); "
             "it will take over your threads upon declaration, "
             "then you will be stopped. Do not start anything new.")
    reminder = dr.reminder_consignes(own)   # a reminder, not a refusal
    return {"relais": await vue(db, rel), "ligne": line + (" " + reminder if reminder else "")}


async def thread_inventory(db, row: Session) -> list[dict]:
    """The complete system inventory of the open threads where `row` participates
    at session level, sorted from most recently active to oldest
    (`tdb.session_level_threads`): subject, activity, goal, other participants,
    open requests (for it and asked by its lineage), active wake-ups and
    non-archived documents/review decks.
    """
    tids = await tdb.session_level_threads(db, row.id)
    if not tids:
        return []
    lineage_chain = await identities.lineage(db, row.id)
    now_dt = clock.now_dt()
    eb_map = await tdb.goals_state(db, tids)
    out: list[dict] = []
    for tid in tids:
        t = await tdb.get(db, tid)
        if t is None or t.state != "ouvert":
            continue
        parts = await tdb.participants(db, t.id)
        me = next((p for p in parts if p.agent_id == row.agent_id and p.session_id == row.id), None)
        others_list = []
        for p in parts:
            if p.agent_id == row.agent_id and p.session_id == row.id:
                continue
            ref = p.reference
            if p.session_role and p.session_id is not None:
                ref = f"{p.handle}#{p.session_role}"
            others_list.append(ref)
        reads_from = me.reads_from if me and me.reads_from else 0
        reqs, _ = await messages.thread_requests(db, t.id, reads_from, True, 0, 20)
        stats = await messages.statuses(db, [m.id for m in reqs]) if reqs else {}
        for_me, from_me = [], []
        for m in reqs:
            sts = stats.get(m.id) or []
            mine = next((x for x in sts if x["agent_id"] == row.agent_id
                         and x["session_id"] in (None, row.id) and x["done_at"] is None), None)
            if mine is not None:
                for_me.append({
                    "id": m.id,
                    "de": m.auteur.handle if m.auteur else "Agora",
                    "etat": state_of(mine),
                })
            if m.author_session in lineage_chain:
                att = [identities.handle(x["name"], x["machine"], x.get("agent_type"))
                       for x in sts if x["done_at"] is None]
                if att:
                    from_me.append({"id": m.id, "attente": att})
        revs = []
        for r in await revdb.of_thread(db, t.id, tous=False):
            v = wakeups_svc.vue(r, {row.agent_id}, now_dt)
            revs.append({"numero": v["numero"], "prochain": v["prochain"],
                         "cadence": v["cadence"], "texte": v["texte"]})
        ep_rows = await ddeck.thread_pins(db, t.id)
        pins = []
        pins_work_ids = set()
        for ep in ep_rows:
            pins_work_ids.add(ep["travail_id"])
            if ep.get("document_id") is not None:
                pins.append({"id": ep["document_id"], "genre": "doc",
                                 "titre": ep["title"], "version": ep.get("version") or 1})
            else:
                pins.append({"id": ep["travail_id"], "genre": "assemblage",
                                 "titre": ep["title"], "version": ep.get("version") or 1})
        docs = []
        d_rows, _, _ = await ddb.page(db, t.id, None, 5, recent=True, without_archives=True)
        for d in d_rows:
            if d.get("travail_id") in pins_work_ids:
                continue
            genre = "note" if d.get("destinataire") in ("note", "agents") else "doc"
            docs.append({"id": d["id"], "genre": genre, "titre": d["title"]})
        t_rows, _, _ = await ddeck.page_documents(db, t.id, None, 10, without_archives=True)
        for td in t_rows:
            if td["id"] in pins_work_ids:
                continue
            if td.get("nature") == "trancher":
                docs.append({"id": td["id"], "genre": "assemblage", "titre": td["title"]})
        paris_now = (clock.parse(t.last_activity_at).astimezone(clock.PARIS).strftime("%d/%m %H:%M")
                     if t.last_activity_at else None)
        eb = eb_map.get(t.id) or {}
        out.append({
            "id": t.id, "sujet": t.subject, "activite": t.last_activity_at,
            "activite_paris": paris_now, "but": t.goal,
            "but_ancien": thread_rules.goal_is_old(
                t.goal, eb.get("but_le"), eb.get("messages_depuis", 0), now_dt),
            "but_date": thread_rules.goal_short_date(eb.get("but_le")) if t.goal else None,
            "seul": sole_thread.alone(parts, row.agent_id, row.id),
            "participants": others_list,
            "demandes_pour_moi": for_me,
            "demandes_de_moi": from_me,
            "reveils": revs,
            "documents_epingles": pins,
            "documents": docs,
        })
    return dr.sort_threads(out)


async def _launch_successor(db, config, rel: dict) -> dict:
    """`passation` -> `lancement`: the successor's action, without an origin
    thread, in the requester's name. The successor can no longer start (silent
    machine, switch off…): abort.
    """
    row = await cdb.session(db, rel["session_id"])
    launch_row = ((await _launch().contexts_end(db, config, [row]))[row.id]["lancement"]
            if row is not None else None)
    try:
        if row is None or row.ended_at is not None:
            raise AgoraError(409, "session_close", why="the session has ended",
                             what_to_do="")
        # The choice made at request time, re-checked at spawn.
        params_before = rel.get("parametres") or {}
        choice_before = params_before.get("choix") or {}
        params = await _preparer(
            db, config, row, launch_row,
            choice_before,
            declencheur=rel.get("declencheur") or dra.MANUEL,
            agent=(rel.get("demandeur_kind") == "agent"),
            allow_changement_tool=bool(params_before.get("motif_credit")
                                            or "outil" in choice_before))
        if params_before.get("motif_credit"):
            params["motif_credit"] = params_before["motif_credit"]
        if params_before.get("secours_credit"):
            params["secours_credit"] = True
        # If the tool/model choice had already been frozen at request time
        # (credit switch, tool change or manual choice), keep its original
        # trace.
        if params_before.get("arbitrage") and ("outil" in choice_before or "modele" in choice_before):
            params["arbitrage"] = params_before["arbitrage"]
    except AgoraError as e:
        await abandon(db, rel, (e.body.get("why") or e.body.get("error") or "?")
                         .removeprefix("Handoff impossible: ").rstrip("."))
        return await rdb.get(db, rel["id"])
    thread_rows = await thread_inventory(db, row)
    # Its spawned sessions still alive, quoted at the head of the prompt (the
    # successor inherits the right to terminate them: `genres_fin`, the
    # lineage).
    lineage_chain = await identities.lineage(db, row.id)
    launched_rows = [{"action_id": l["action_id"], "role": l["role"]} for l in dl.lancees_vivantes(
        await adb.lancees_vivantes(db, lineage_chain, dl.TYPE_LAUNCH), lineage_chain, clock.now_dt())]
    caller_actor = _actor(rel)
    now_dt = clock.now_dt()
    aid = await adb.create_action(
        db, dl.TYPE_LAUNCH, cible_session=None, cible_installation=params["installation_id"],
        demandeur_kind=rel["demandeur_kind"], demandeur_agent=caller_actor.agent_id,
        demandeur_session=caller_actor.session_id, demandeur_handle=caller_actor.handle,
        fil_origine=None, parent_action=None, profondeur=params["profondeur_heritee"] or 1,
        etat=REQUESTED,
        parametres={"machine": params["machine"], "outil": params["outil"],
                    "depot": params["depot"], "dossier": params["dossier"],
                    "role": params["role"], "modele": params["modele"],
                    "raisonnement": params["raisonnement"],
                    **({"isolation": params["isolation"]} if params.get("isolation") else {}),
                    # The handoff is the brief; the successor's prompt
                    # (`dr.consigne`) surrounds it, at the machine
                    # (`_pour_poste`).
                    "brief": await rdb.handoff_note(db, rel["id"]), "historique": True,
                    "relais": rel["id"], "profondeur_heritee": params["profondeur_heritee"],
                    "ancienne": _name(row), "demandeur_nom": caller_actor.signataire,
                    "lieu": params["lieu"], "fils": thread_rows,
                    **({"secours_credit": True} if params.get("secours_credit") else {}),
                    **({"lancees": launched_rows} if launched_rows else {}),
                    **({"choix": params["choix"]} if params["choix"] else {})},
        resultat=None, now=clock.format_dt(now_dt))
    ech = dr.due_at(now_dt, float(config.relais.delai_releve_min))
    if not await rdb.start_launch(db, rel["id"], aid, {**params, "fils": [
            {"id": f["id"], "sujet": f["sujet"], "activite_paris": f.get("activite_paris"),
             "but": f.get("but"), "seul": f.get("seul")} for f in thread_rows]}, clock.format_dt(ech)):
        # Aborted meanwhile (deadline): the action goes anyway; the late
        # successor will be sent back (`apres_rattachement`).
        pass
    return await rdb.get(db, rel["id"])


async def consigne(db, a) -> str:
    """The successor's prompt, for `_pour_poste` (action `a` carries the
    parameters set by `_lancer_releve`). With the fresh system inventory of the
    open threads (sorted by activity) and the latest messages of the most
    recent ones, read at the moment the machine takes the action. If
    `secours_credit` is active, widens the extract to 15 messages per thread
    and applies the emergency protocol.
    """
    p = a.parametres or {}
    secours = bool(p.get("secours_credit"))
    thread_rows = dr.sort_threads(p.get("fils") or [])
    rid = p.get("relais")
    if rid is not None:
        rel = await rdb.get(db, int(rid))
        if rel is not None:
            if not secours and (rel.get("parametres") or {}).get("secours_credit"):
                secours = True
            target_id = rel.get("releve_session") or rel.get("session_id")
            cible = await cdb.session(db, target_id) if target_id else None
            if cible is not None:
                frais = await thread_inventory(db, cible)
                if frais:
                    thread_rows = frais
    message_count = dr.FALLBACK_LAST_N if secours else dr.LAST_N
    return dr.consigne(requester=p.get("demandeur_nom") or a.signataire,
                       old_session=p.get("ancienne") or "?", handoff_note=p.get("brief") or "",
                       thread_rows=thread_rows, choix=p.get("choix"),
                       launched_rows=p.get("lancees") or [],
                       last_ones=await derniers_messages(db, [f["id"] for f in thread_rows], n=message_count),
                       fallback_credit=secours)


async def derniers_messages(db, thread_ids: list, *, n: int = dr.LAST_N) -> dict:
    """The last `n` messages (and requests) of each thread, without system lines
    or deleted messages, from oldest to most recent: `{thread: [{id, heure,
    auteur, texte}]}` (Paris time).
    """
    out = {}
    for fid in thread_ids[:dr.LAST_THREADS_MAX + 1]:
        rows = await messages.last_of_thread(db, fid, int(n))
        out[fid] = [{"id": r["id"],
                     "heure": clock.parse(r["created_at"]).astimezone(clock.PARIS).strftime("%d/%m %H:%M"),
                     "auteur": r["name"] + (f" « {r['role']} »" if r["role"] else ""),
                     "texte": r["content"] or ""} for r in reversed(rows)]
    return out


async def abandon(db, rel: dict, raison: str) -> bool:
    """Abort of the handoff: the former session, if open, is notified (it stays in
    place); the human reads it in "For You".
    """
    now = clock.now()
    if rel.get("declencheur") == dra.AUTO:
        # On the second consecutive abort of an automatic handoff, the
        # exception is set on the session; the reason says so (the human reads
        # it in "For You"). The abort of a handoff set on a session already
        # handed off (a `fait` handoff, waiting for its end) does not count: it
        # says nothing of its successor, which did happen.
        before = [r for r in await radb.last_ones(db, rel["session_id"]) if r["id"] != rel["id"]]
        of_continuation = (0 if await radb.already_relayed(db, rel["session_id"], open_one=False)
                    else 1 + dra.consecutive_abandons(before))
        raison = dra.reason_abandonment(raison, of_continuation)
        if not await rdb.abandon(db, rel["id"], raison, now):
            return False
        if of_continuation >= dra.CONSECUTIVE_ABANDONMENTS:
            await radb.exclure(db, rel["session_id"], True)
    elif not await rdb.abandon(db, rel["id"], raison, now):
        return False
    row = await cdb.session(db, rel["session_id"])
    if row is not None and row.ended_at is None:
        await delivery.emit(db, [(row.agent_id, row.id)], None, "signal",
                            dr.line_abandonment(raison=raison), None, now)
    return True


async def after_rattachement(db, config, a, session_id: int) -> None:
    """The successor declared itself and attached to its spawn: it takes over from
    the former one, then the former one is terminated or marked.
    """
    rid = (a.parametres or {}).get("relais")
    if rid is None:
        return
    rel = await rdb.get(db, int(rid))
    if rel is None:
        return
    new = await cdb.session(db, session_id)
    old = await cdb.session(db, rel["session_id"])
    if new is None or old is None:
        return
    now = clock.now()
    tool_expected = ((rel.get("parametres") or {}).get("choix") or {}).get("outil")
    raison = (dr.check_rattachement(
        agent_old=old.agent_id, agent_successor=new.agent_id,
        machine_old=old.machine_id, machine_successor=new.machine_id,
        repo_old=old.repo, repo_successor=new.repo,
        tool_expected=tool_expected)
        if rel["etat"] == dr.LAUNCH else None)
    if raison is not None:
        await abandon(db, rel, raison)
        rel = await rdb.get(db, rel["id"])
    if rel["etat"] != dr.LAUNCH:
        if rel["etat"] == dr.ABANDONED:
            # Successor declared after the abort: it has nothing to take over.
            await rdb.set_successor(db, rel["id"], session_id)
            await delivery.emit(db, [(new.agent_id, new.id)], None, "signal",
                                dr.late_successor_line(old_session=_name(old)), None, now)
        return
    # The former one named BEFORE the transfer (its role passes to the
    # successor), the successor by its address (the role would no longer
    # distinguish them).
    name_old = _name(old)
    thread_rows = await rdb.transferer(db, rel["id"], old.id, new.id, now)
    if thread_rows is None:
        return
    old, new = await cdb.session(db, old.id), await cdb.session(db, new.id)
    handoff_params = rel.get("parametres") or {}
    choice_rel = handoff_params.get("choix")
    model_target = (choice_rel or {}).get("modele") or handoff_params.get("modele") or new.modele
    arbitration_trace = handoff_params.get("arbitrage")
    if arbitration_trace is None and model_target:
        from . import model_selection as arbitration_svc
        arbitration_trace = await arbitration_svc.explanation_for_model(db, old.proprietaire, model_target)
    data = dr.successor_data(name_old,
                             f"{identities.handle(new.name, new.machine)}#{new.code}",
                             declencheur=rel.get("declencheur"),
                             contexte=rel.get("contexte_declenche"),
                             seuil=rel.get("seuil_declenche"),
                             choix=choice_rel,
                             arbitration=arbitration_trace,
                             reason_credit=handoff_params.get("motif_credit"))
    # The "handed off by" line is only written (hence delivered) in open
    # threads.
    cand = []
    for tid in thread_rows:
        t = await tdb.get(db, tid)
        if t is not None:
            cand.append({"id": tid, "state": t.state, "archive": t.is_archived})
    for f in dr.to_announce(cand):
        tid = f["id"]
        async with db.transaction() as con:
            await messages.insert_system(con, tid, ev.texte("invitation", data), now,
                                         event="invitation", event_data=data)
    await _finish_old(db, config, await rdb.get(db, rel["id"]), old, _name(new),
                          douce=not bool(handoff_params.get("secours_credit")))


def _in_turn(old: Session) -> bool:
    """Is the former session in the middle of a turn right now (fresh
    measurement)?
    """
    return dm.fresh_in_turn(old.en_tour, old.mesure_le, clock.now_dt(),
                            pulse_rules.BUSY_WINDOW_S)


async def _finish_old(db, config, rel: dict, old: Session, successor: str,
                          douce: bool = True) -> None:
    """Terminated if Agora spawned it (its machine stops it: the "terminate"
    action), closed in Agora if its process is dead, otherwise marked "relayee"
    (handed off): a last message, and nothing more of its threads (they passed
    to the successor). (Soft end) a former session to terminate that is in the
    middle of a turn is only terminated between two turns: the wait is noted
    (`fin_attente_le`) and resumed at its next idle measurement
    (`finir_si_au_repos`) or by the sweeper, at most 5 min
    (`finir_en_attente`). `douce` False: without waiting.
    """
    ctx = (await _launch().contexts_end(db, config, [old]))[old.id]
    decision = dr.decision_end(ctx["fin"])
    if decision == "terminer" and douce and _in_turn(old):
        await radb.set_pending_end(db, rel["id"], clock.now())
        return
    if decision in ("terminer", "fermer"):
        try:
            from .launch.session_cycle import ask_end
            a = await ask_end(
                db, _actor(rel), old, ctx["lancement"], ctx["fin"], None,
                extra={"relais": rel["id"]})
        except AgoraError:
            a = None
        if a is not None:
            await rdb.set_end(db, rel["id"], dr.END_TERMINATED if decision == "terminer"
                                else dr.END_CLOSED, a["id"])
            return
    await mark(db, rel, old, successor)


async def mark(db, rel: dict, old: Optional[Session], successor: str,
                  end_action: Optional[int] = None) -> None:
    await rdb.set_end(db, rel["id"], dr.END_MARKED, end_action)
    if old is not None and old.ended_at is None:
        await delivery.emit(db, [(old.agent_id, old.id)], None, "signal",
                            dr.line_relayed(successor=successor), None, clock.now())


async def _finish_awaited(db, config, pending: dict, force: bool) -> bool:
    """The awaited end of the former session (soft end): done if it is idle, or if
    `forcer` (the wait has passed 5 min). Returns true if done.
    """
    old = await cdb.session(db, pending["session_id"])
    if old is not None and not force and _in_turn(old):
        return False
    if not await radb.take_end(db, pending["id"]):
        return False
    rel = await rdb.get(db, pending["id"])
    if old is None or old.ended_at is not None:
        await rdb.set_end(db, pending["id"], dr.END_CLOSED, None)
        return True
    successor = await cdb.session(db, rel["releve_session"]) if rel["releve_session"] else None
    await _finish_old(db, config, rel, old, _name(successor), douce=False)
    return True


async def finish_if_idle(db, config, session_id: int) -> bool:
    """On reception of a measurement (every 10 s): the former session that was
    waiting for the end of its turn to be terminated is, if it is idle or if
    the wait has passed 5 min (the sweeper only passes every 10 min: it remains
    the safety net for a former session that no longer measures).
    """
    pending = await radb.pending_end_of(db, session_id)
    if pending is None:
        return False
    force = not dra.end_wait(en_tour=True, pending_since=pending["fin_attente_le"],
                                  now=clock.now_dt())
    return await _finish_awaited(db, config, pending, force)


async def finish_pending(db, config) -> list[int]:
    """The sweeper: the former sessions waiting for the end of their turn (idle,
    or wait passed, 5 min) are terminated. Returns the handoffs.
    """
    now = clock.now_dt()
    out = []
    for pending in await radb.pending_ends(db):
        force = not dra.end_wait(en_tour=True, pending_since=pending["fin_attente_le"],
                                      now=now)
        if await _finish_awaited(db, config, pending, force):
            out.append(pending["id"])
    return out


async def end_echouee(db, action_id: int) -> None:
    """The end of a former session spawned by Agora failed (the machine returned
    it as failed, or the sweeper expired it): it is marked "relayee".
    """
    rel = await rdb.of_the_end(db, action_id)
    if rel is None or rel["fin_mode"] != dr.END_TERMINATED:
        return
    old = await cdb.session(db, rel["session_id"])
    successor = await cdb.session(db, rel["releve_session"]) if rel["releve_session"] else None
    await mark(db, rel, old, _name(successor), action_id)


async def launch_failed(db, action_id: int, detail: str) -> None:
    """The successor's spawn failed: abort."""
    rel = await rdb.of_launch(db, action_id)
    if rel is not None and rel["etat"] == dr.LAUNCH:
        await abandon(db, rel, f"successor launch failed: {detail}"[:300])


async def expirer(db, config) -> list[int]:
    """The sweeper: aborts the handoffs whose step has passed its deadline, whose
    spawn failed (safety net of `lancement_echoue`), or whose session ended
    before its handoff text. Returns their ids.
    """
    now = clock.now_dt()
    out = []
    timeouts = {dr.HANDOFF_NOTE: float(config.relais.delai_passation_min),
              dr.LAUNCH: float(config.relais.delai_releve_min)}
    for rel in await rdb.active(db):
        raison = dr.overdue(rel["etat"], clock.parse(rel["echeance"]) if rel["echeance"] else None,
                         now, timeouts[rel["etat"]])
        if raison is None and rel["etat"] == dr.HANDOFF_NOTE:
            row = await cdb.session(db, rel["session_id"])
            if row is None or row.ended_at is not None:
                raison = "the session ended before its handoff"
        if raison is None and rel["etat"] == dr.LAUNCH and rel["action_id"]:
            a = await adb.action(db, rel["action_id"])
            if a is not None and a.etat in (FAILED, REJECTED):
                raison = ("successor launch failed: "
                          + str((a.resultat or {}).get("detail") or a.etat))[:300]
        if raison is not None and await abandon(db, rel, raison):
            out.append(rel["id"])
    return out


# -- the interface
# ---------------------------------------------------------------------------------

async def of_sessions(db, ids: list[int], config=None) -> tuple[dict, dict]:
    """For the Sessions view and a thread's participants: `{session_id: handoff
    view}` (the latest, the session being the former one) and `{session_id:
    {id, nom, relais, retour}}` (the former session it is the successor of;
    with `config`: did it say it came back).
    """
    old_ones, successors = await rdb.of_sessions(db, ids)
    names = await _names(db, {r["session_id"] for r in old_ones.values()}
                       | {r["releve_session"] for r in old_ones.values()}
                       | {r["session_id"] for r in successors.values()})
    kw = _feedback_kw(config)
    return ({sid: dr.vue(r, names, **kw) for sid, r in old_ones.items()},
            {sid: {"id": r["session_id"], "nom": names.get(r["session_id"]), "relais": r["id"],
                   # The "automatic handoff" label of the successor.
                   "declencheur": r.get("declencheur") or "manuel",
                   "retour": (dr.feedback(r, kw["now"], kw["delai_retour_min"]) if kw else None)}
             for sid, r in successors.items()})


async def _own_handoff(db, relais_id: int, user_id: Optional[int]) -> dict:
    rel = await rdb.get(db, relais_id)
    if rel is None or not owns(user_id, rel["proprietaire"]):
        raise AgoraError(404, "inconnu", why=f"Unknown handoff {relais_id}.",
                         what_to_do="See the Sessions view.", id=relais_id)
    return rel


async def read_handoff_note(db, relais_id: int, *, user_id: Optional[int]) -> dict:
    """The handoff text, for the human owner of the session, with the list of
    threads taken over at spawn.
    """
    rel = await _own_handoff(db, relais_id, user_id)
    thread_rows = (rel.get("parametres") or {}).get("fils") or []
    return {**(await vue(db, rel)), "texte": await rdb.handoff_note(db, relais_id), "fils": thread_rows}


async def seen(db, relais_id: int, *, user_id: Optional[int]) -> dict:
    """The human has read the abort, or the silent successor: it leaves "For You"."""
    rel = await _own_handoff(db, relais_id, user_id)
    await rdb.seen(db, relais_id, clock.now())
    return await vue(db, await rdb.get(db, rel["id"]))


async def pour_toi(db, user_id: Optional[int], config=None) -> list[dict]:
    """The unread aborted handoffs and, with `config`, the completed handoffs
    whose successor wrote nothing within the declaration delay (`retour.etat` =
    `muette`): the human sees it.
    """
    kw = _feedback_kw(config)
    rows = await rdb.unseen_abandons(db, user_id)
    if kw:
        rows += [r for r in await rdb.unseen_done_without_return(db, user_id)
                 if (dr.feedback(r, kw["now"], kw["delai_retour_min"]) or {}).get("etat")
                 == dr.MUETTE]
    names = await _names(db, {r["session_id"] for r in rows} | {r["releve_session"] for r in rows})
    return [dr.vue(r, names, **kw) for r in rows]
