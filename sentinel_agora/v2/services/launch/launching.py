"""Spawn a session from a thread (step 1 of the path). See
`services/lancement/__init__.py` for the overview of the package.
"""

from typing import Optional

from ... import clock
from ...actor import Actor
from ...db import actions as adb
from ...db import capabilities as cdb
from ...db import messages as mdb
from ...db import threads as tdb
from ...domain.action import REQUESTED
from ...domain import model_selection as arb
from ...domain import events as ev
from ...domain import guard
from ...domain import integration as di
from ...domain import launch as dl
from ...domain import handoffs as dr
from ...domain import zdr
from ...domain.thread_rules import signalled
from ...errors import AgoraError
from ...db.threads import thread_scope as pdb
from ._common import (action_view, choice_by_kind, repository_to_approve_offer, insert_line,
                      offers, where_text, owner_of, no_offer_reason, refus, check_machine)

_BRIEF_PREFLIGHTS = dl.PreflightBrief()
_TOOL_PREFLIGHTS = dl.PreflightBrief()


def refusal_repository(machine: str, outil: str, a: dict, *, agent: bool) -> AgoraError:
    """A: the spawn targets an unapproved repository (`dcap.depot_a_approuver`).
    The human, from the interface: 409 `depot_a_approuver`, with what is needed
    to tick it in one click and spawn again. An agent: 403
    `depot_non_approuve`, refused as by the machine.
    """
    context_ = {"machine": machine, "outil": outil, "depot": a["depot"], "cle": a["cle"],
                 "chemin": a["chemin"]}
    if agent:
        return AgoraError(
            403, "depot_non_approuve",
            why=f"Spawn refused: project {a['chemin']} is not approved on {machine} "
                f"for {outil}.",
            what_to_do="Only the human can approve it: tick it (agora installer --revoir, or the "
                       "Machines view).", **context_)
    return AgoraError(
        409, "depot_a_approuver",
        why=f"Project {a['chemin']} is not yet approved on {machine}: {outil} is only "
            "spawned there, and granted trust, once ticked.",
        what_to_do="Trust it: POST /v2/ui/postes/choix {machine, genre: \"depot\", "
                   "cle, etat: \"confirme\"}, then spawn again.", **context_)


def _or_thread(thread_id: Optional[int]) -> dict:
    """The context of a refusal: the thread number when it already exists."""
    return {"thread_id": thread_id} if thread_id is not None else {}


async def start_launch(db, config, caller_actor: Actor, thread_id: int, data: dict, *,
                 user_id: Optional[int] = None) -> dict:
    """On behalf of the caller's owner (`acteur.proprietaire_de`: that of its
    agent, otherwise `user_id`), on one of THEIR machines only: someone else's
    machine is unknown (404), like a thread they do not see; from a team
    thread, 409 refusal `fil_d_equipe`. A liaison session spawns nothing (403
    `liaison_sans_lancement`).
    """
    ready = await _preparer(db, config, caller_actor, thread_id, data, user_id=user_id)
    return await _write(db, caller_actor, thread_id, data, ready)


async def launch_new_thread(db, config, caller_actor: Actor, data: dict, *,
                             user_id: Optional[int] = None) -> dict:
    """Opens a closed thread then spawns the session into it.

    The spawn refusals (repository, depth, switch, secrets) are said BEFORE
    creation: a refusal does not leave an orphan thread. The thread is
    personal, of type `ferme`, creator = the spawning session (not the whole
    agent). No other member, no automatic spawn. The response is that of
    `lancer`: `fil` is the created number.
    """
    raw = data.get("nouveau_fil") or {}
    nf = dl.thread_new(raw.get("sujet") if isinstance(raw, dict) else "",
                     raw.get("but") if isinstance(raw, dict) else None)
    fields = {"subject": nf.sujet}
    if nf.but:
        fields["goal"] = nf.but
    guard.guard_text(fields, caller_actor.handle, "new thread")
    if caller_actor.session_id is None:
        raise AgoraError(
            403, "session_requise",
            why="A new thread is held by the spawning session, not by the whole agent.",
            what_to_do="Spawn from a session: agora spawn --new-thread \"subject\".")
    ready = await _preparer(db, config, caller_actor, None, data, user_id=user_id, thread_state="ouvert")
    tid = await _open_new_thread(db, caller_actor, nf)
    return await _write(db, caller_actor, tid, data, ready)


async def _open_new_thread(db, caller_actor: Actor, nf: dl.NewThread) -> int:
    """The thread, and it alone. `nf.membres` is empty; `nf.lancer_d_office` is
    false: no call to `_lancer_attentes`.
    """
    data = dl.launch_opening_data(caller_actor.handle)
    tid = await tdb.create(
        db, nf.type_, nf.sujet, caller_actor.agent_id, caller_actor.session_id,
        list(nf.membres), None, None, clock.now(),
        creator_session_id=caller_actor.session_id,
        open_line=ev.texte("ouverture", data), open_event_data=data,
        open_caused_by=(caller_actor.agent_id, caller_actor.session_id))
    if nf.but:
        await tdb.set_goal(db, tid, nf.but, caller_actor.handle, caller_actor.agent_id, clock.now(),
                           caller_actor.session_id,
                           event_data={**signalled(caller_actor), "but": nf.but},
                           text_fn=ev.texte)
    return tid


async def _preparer(db, config, caller_actor: Actor, thread_id: Optional[int], data: dict, *,
                    user_id: Optional[int] = None, thread_state: Optional[str] = None):
    """The refusals of a spawn, before writing the action. `thread_id` None: the
    thread does not exist yet (no thread read, state `fil_etat`: a new thread
    is `ouvert`). Returns what is needed to write the action.
    """
    # Deferred import: services.thread_access imports services.thread_actions, which imports
    # this package (see the header note of `poste.py`).
    from ..thread_access import in_scope
    from ..availability import launch_guard
    # The liaison does not have the `lancer` right, from any thread.
    await launch_guard(db, caller_actor)
    proprietaire = await owner_of(db, caller_actor, user_id)
    if thread_id is None:
        # The new thread is personal: the `fil_d_equipe` rule only applies to
        # it through this check, which passes.
        try:
            dl.check_launch_scope("personal")
        except dl.Refusal as r:
            raise refus(r) from None
        etat = thread_state or "ouvert"
    else:
        t = await tdb.get(db, thread_id)
        if t is None or not await in_scope(db, thread_id, caller_actor.agent_id, proprietaire,
                                          caller_actor.session_id):
            raise AgoraError(404, "inconnu", why=f"Unknown thread {thread_id}.",
                             what_to_do="List your threads: agora threads.", thread_id=thread_id)
        if caller_actor.is_agent:
            me = await tdb.participant(db, thread_id, caller_actor.agent_id, caller_actor.session_id) \
                or await tdb.participant(db, thread_id, caller_actor.agent_id, None)
            if me is None:
                raise AgoraError(403, "non_participant",
                                 why=f"Only participants of thread {thread_id} can spawn a "
                                     "session there.", what_to_do="Ask a participant.",
                                 thread_id=thread_id)
        try:
            dl.check_launch_scope((await pdb.portee(db, thread_id)).scope)
        except dl.Refusal as r:
            raise refus(r, thread_id=thread_id) from None
        etat = t.state
    machine, outil = (data.get("machine") or "").strip(), (data.get("outil") or "").strip()
    tool_initial = outil
    await check_machine(db, proprietaire, machine)
    toutes = await cdb.installations(db)
    choice_cache: dict[int, dict] = {}
    my_offers = await offers(db, proprietaire)
    model_request = data.get("modele")
    model_initial = model_request
    model_from_arbitration = False
    effort_from_arbitration: Optional[str] = None
    cached_arbitration_view: Optional[dict] = None
    machine_id = next(
        (i["machine_id"] for i in toutes
         if i["machine"] == machine and i.get("proprietaire") == proprietaire),
        None,
    )
    machine_choices = (await choice_by_kind(db, machine_id, choice_cache)
                       if machine_id is not None else {})
    # Tool absent, empty or "auto" -> automatic arbitration according to the
    # requested level (`niveau`, default `agent` = rank 20) and the credits.
    if not outil or outil.lower() == "auto":
        from ...domain import credit_failover as dbc
        from .. import model_selection as arbitration_svc
        rang = dbc.rank_of_level(data.get("niveau")) or 20
        if rang == arb.RESERVED_RANK and caller_actor.is_agent:
            raise AgoraError(
                403, "reserved_level_human_only",
                why="The 'No one else can do it' level is reserved for the human.",
                what_to_do=("Use another level (helper, agent, coordinator, expert), "
                            "or ask the human to launch this session."))
        offers_m = [o for o in my_offers if o.machine == machine]
        # Discard the offers whose target repository/folder is not approved.
        offers_ok = [
            o for o in offers_m
            if await repository_to_approve_offer(
                db, o, depot=data.get("depot") or "", dossier=data.get("dossier") or "",
                installations=toutes, choice_cache=choice_cache,
            ) is None
        ]
        pool = offers_ok or offers_m
        zdr_required = zdr.launch_requires_zdr(
            depot=data.get("depot") or "",
            dossier=data.get("dossier") or "",
            depots_details=(o.depots_detail for o in offers_m),
            choice_of_machine=machine_choices,
        )
        cached_arbitration_view = await arbitration_svc.vue(db, proprietaire)
        cand = dbc.choose_best_candidate(
            rang=rang,
            arbitration_preview=cached_arbitration_view,
            offers_machine=[{"outil": o.outil, "modeles": o.modeles} for o in pool],
            now=clock.now_dt(),
            zdr_required=zdr_required,
        )
        if cand is None and rang == arb.RESERVED_RANK:
            back = dbc.reserved_return(cached_arbitration_view, clock.now_dt())
            raise AgoraError(
                409, "reserved_level_unavailable",
                why=("No model of the reserved level can be launched on this machine now"
                     + (f": its credit comes back {back} (Paris time)." if back else ".")),
                what_to_do=("Wait for the credit to come back. Nothing else is launched in its "
                            "place; ask for another level only if another model can really do "
                            "the work."))
        if cand is not None:
            outil = cand["outil"]
            if model_request is None and cand.get("modele"):
                model_request = cand["modele"]
                model_from_arbitration = True
                # An arbitration key that names an effort (`glm-5.3-high`) for
                # a model id that does not carry it: that effort is requested.
                effort_from_arbitration = dl.effort_of_catalogue(
                    cand.get("modele_catalogue"), model_request, outil)
        elif pool:
            # Fallback without measured quotas: first ZDR-compliant offer
            # outside manual-only and backup accounts.
            manual_provs = (await cdb.manual_only_providers(db, proprietaire)
                            if proprietaire is not None else set())
            auto_pool = [o for o in pool
                         if dbc.PROVIDER_OF_TOOL.get(o.outil) not in manual_provs]
            if auto_pool:
                zdr_pool = ([o for o in auto_pool if zdr.tool_guarantees_zdr(o.outil)]
                            if zdr_required else auto_pool) or auto_pool
                no_fallback = [o for o in zdr_pool
                               if dbc.PROVIDER_OF_TOOL.get(o.outil) not in arb.DEFAULT_FALLBACK]
                outil = (no_fallback[0] if no_fallback else zdr_pool[0]).outil
    # A family name (`cursor`) designates its best-ranked tool that can spawn
    # on that machine; an exact tool name is kept.
    demande, without_family = outil, None
    outil = di.resolve_one(demande, machine, my_offers)
    if outil is None:
        outil = demande
        reasons = {i["outil"]: await no_offer_reason(db, machine, i["outil"], proprietaire)
                   for i in toutes if i["machine"] == machine and i["proprietaire"] == proprietaire
                   and di.famille(i["outil"]) == demande and i.get("capacites")}
        without_family = di.family_reason(demande, machine, reasons)
    inst = next((i for i in toutes if i["machine"] == machine and i["outil"] == outil
                 and i["proprietaire"] == proprietaire), None)
    offer = next((o for o in my_offers if o.machine == machine and o.outil == outil), None)
    parent = (await adb.session_launch(db, caller_actor.session_id, dl.TYPE_LAUNCH)
              if caller_actor.session_id is not None else None)
    # `profondeur` stays generic (Mapping): bridge through `vars()`. A handoff
    # successor counts like the former one it relays.
    prof = dl.profondeur(dr.launch_for_depth(vars(parent) if parent else None))
    now = clock.now()
    kind = caller_actor.kind if caller_actor.kind in ("agent", "humain", "operateur") else "operateur"
    params = {"machine": machine, "outil": outil, "depot": data.get("depot"),
              "dossier": data.get("dossier"),
              "role": data.get("role"), "brief": data.get("brief"),
              "modele": model_request,
              "raisonnement": data.get("raisonnement"),
              "isolation": data.get("isolation")}
    try:
        # A `mode` (an old client) is refused, never ignored.
        dl.reject_mode(data.get("mode"))
        cible, role, brief, modele, source = dl.check_launch(
            actif=config.actions.actif, offer=offer, machine=machine, outil=outil,
            depot=data.get("depot") or "", role=data.get("role") or "",
            brief=data.get("brief") or "", thread_state=etat,
            brief_max=config.messages.content_max,  # single cap
            # Absent (None): Agora's default for the tool, if it is in the
            # catalog; explicit "": the tool's default.
            dossier=data.get("dossier") or "", modele=model_request,
            defaut=config.actions.modeles_par_defaut.get(outil),
            without_offer=without_family or (await no_offer_reason(db, machine, outil, proprietaire)
                                        if offer is None else None),
            choice_of_machine=machine_choices)
        if model_from_arbitration and source == dl.REQUESTED_MODEL:
            source = dl.ARBITRATION_MODEL
        # The reasoning level (`--effort`). Absent (None): the effort named by
        # the arbitration key, else Agora's default for the model, else for
        # the tool; otherwise (or explicit "") the tool's default.
        demande = data.get("raisonnement")
        if demande is None and effort_from_arbitration:
            demande = effort_from_arbitration
        if demande is None:
            demande = dl.default_effort(outil, modele, config.actions.efforts_par_defaut,
                                        config.actions.efforts_par_modele)
        raisonnement = dl.check_reasoning(outil, demande)
        # Isolation (`--isolation`), claude-code only.
        isolation = dl.check_isolation(outil, data.get("isolation"))
    except dl.Refusal as r:
        # Everything is traced: a guard refusal leaves its row (if we know
        # which installation it targeted: the table requires a target). A new
        # thread is not created yet: the refusal has no origin thread.
        if inst is not None and r.code == "actions_coupees":
            await adb.create_action(
                db, dl.TYPE_LAUNCH, cible_session=None, cible_installation=inst["id"],
                demandeur_kind=kind, demandeur_agent=caller_actor.agent_id,
                demandeur_session=caller_actor.session_id, demandeur_handle=caller_actor.handle,
                fil_origine=thread_id, parent_action=parent.id if parent else None,
                profondeur=prof, etat="refusee", parametres=params,
                resultat={"code": r.code, "detail": r.why_text}, now=now)
        raise refus(r, **_or_thread(thread_id)) from None
    # The targeted repository must be approved (its box, or a trusted root);
    # otherwise the human can tick it (409), an agent is refused (403). Agora
    # cannot decide: the machine will.
    if offer is not None:
        a = await repository_to_approve_offer(
            db, offer,
            depot="" if data.get("dossier") else cible,
            dossier=cible if data.get("dossier") else "",
            installations=toutes, choice_cache=choice_cache,
        )
        if a is not None:
            raise refusal_repository(machine, outil, a, agent=caller_actor.is_agent)
    guard.guard_text({"role": role, "brief": brief}, caller_actor.handle,
                     f"thread {thread_id}" if thread_id is not None else "new thread")
    if caller_actor.is_agent:
        preflight_now = clock.now_dt()
        if (tool_initial and tool_initial.lower() != "auto") or model_initial is not None:
            from ...domain import credit_failover as dbc
            from .. import model_selection as arbitration_svc
            if cached_arbitration_view is None:
                cached_arbitration_view = await arbitration_svc.vue(db, proprietaire)
            dl.check_agent_tool_preflight(
                tool_request=tool_initial,
                model_request=model_initial,
                confirmer=bool(data.get("confirmer")),
                memoire=_TOOL_PREFLIGHTS,
                key_actor=(caller_actor.agent_id, caller_actor.session_id),
                now=preflight_now,
                summary_credits=dbc.summary_state_accounts(cached_arbitration_view, preflight_now),
                operation="lancement",
                thread_id=thread_id,
            )
        dl.check_brief_preflight(
            brief=brief,
            confirmer=bool(data.get("confirmer")),
            memoire=_BRIEF_PREFLIGHTS,
            key_actor=(caller_actor.agent_id, caller_actor.session_id),
            now=preflight_now,
            thread_id=thread_id,
        )
    return {"kind": kind, "offre": offer, "parent": parent, "prof": prof, "now": now,
            "machine": machine, "outil": outil, "cible": cible, "role": role,
            "brief": brief, "modele": modele, "modele_source": source,
            "raisonnement": raisonnement, "isolation": isolation}


async def _write(db, caller_actor: Actor, thread_id: int, data: dict, ready: dict) -> dict:
    """The requested action, the `lancement` line of the thread and, right after,
    the brief message (`_deposer_brief`): a single transaction: the machine
    never takes an action without its `brief_msg`. A brief already posted in
    the thread (same requester, same text) is not posted again, its number is
    used; the `lancement` line stays one per spawn.
    """
    kind, offer, parent, prof, now = (ready["kind"], ready["offre"], ready["parent"],
                                      ready["prof"], ready["now"])
    machine, outil, cible = ready["machine"], ready["outil"], ready["cible"]
    role, brief, modele = ready["role"], ready["brief"], ready["modele"]
    raisonnement, isolation = ready["raisonnement"], ready.get("isolation")
    parametres = {"machine": machine, "outil": outil,
                  "depot": None if data.get("dossier") else cible,
                  "dossier": cible if data.get("dossier") else None,
                  "role": role, "brief": brief,
                  # The requested model (None: the tool's default): the
                  # connector applies it when creating the session and checks
                  # again against its catalog of the moment.
                  "modele": modele,
                  # Where it comes from (like the `lancement` line): the
                  # "Birth" line of the welcome sheet says so.
                  "modele_source": ready["modele_source"],
                  # The reasoning level (absent: the tool's default); a handoff
                  # takes it over (`dr.raisonnement_releve`).
                  **({"raisonnement": raisonnement} if raisonnement else {}),
                  # Isolation (absent: none, the session starts on the
                  # repository); a handoff takes it over
                  # (`dl.isolation_releve`).
                  **({"isolation": isolation} if isolation else {}),
                  # The history chosen at invitation time (the whole thread by
                  # default), applied when the session enters.
                  "historique": bool(data.get("historique", True))}
    qui = caller_actor.signataire
    async with db.transaction() as con:
        aid = await adb.insert_action(
            con, dl.TYPE_LAUNCH, cible_session=None, cible_installation=offer.installation_id,
            demandeur_kind=kind, demandeur_agent=caller_actor.agent_id,
            demandeur_session=caller_actor.session_id, demandeur_handle=caller_actor.handle,
            fil_origine=thread_id, parent_action=parent.id if parent else None,
            profondeur=prof, etat=REQUESTED, parametres=parametres, resultat=None, now=now)
        await insert_line(
            con, thread_id, "lancement",
            {"qui": qui, "outil": outil, "machine": machine,
             "ou": where_text({'dossier': cible} if data.get('dossier') else {'depot': cible}),
             "role": role, "action": aid,
             # The requested model, as data of the line; and where it comes
             # from, which the text says (`domain/events._lancement`).
             **({"modele": modele} if modele else {}),
             "modele_source": ready["modele_source"],
             **({"raisonnement": raisonnement} if raisonnement else {}),
             **({"isolation": isolation} if isolation else {})},
            caller_actor)
        mid = await _deposit_brief(con, caller_actor, thread_id, brief,
                                   dl.summary_brief(role, outil, machine))
        if mid is not None:
            # The connector also uses it (resending a cut brief), the prompt
            # quotes it (`dl.consigne`).
            await adb.set_parameters(con, aid, {**parametres, "brief_msg": mid})
    return action_view(await adb.action(db, aid))


async def _deposit_brief(con, caller_actor: Actor, thread_id: Optional[int], brief: str,
                         resume: str) -> Optional[int]:
    """The brief is the first message of the thread after the `lancement` line:
    the thread keeps what was asked of the session. Once per thread ("briefs go
    by discussion thread"): if the same requester has already posted the same
    text there as a brief (`adb.brief_du_fil`), its number is returned without
    writing anything (five sessions spawned with a common brief had posted it
    five times); another text is posted. Signed by the requester (the spawning
    session, or the interface human: the same service), a one-line summary. No
    conduct reminder (`rafale`, `journal`, `trop_long`): Agora writes it in its
    name, and the brief has already passed the secret guard
    (`garde.guard_text`, in `_preparer`). The spawned session does not receive
    it a second time: its inbox cursor starts from the last message when it
    declares itself, and the welcome sheet does not count it
    (`services/accueil.vue_threads`). Returns its number, None without a brief,
    without a thread or without an identity to sign it (the operator without a
    human row).
    """
    if not brief or thread_id is None or caller_actor.agent_id is None:
        return None
    already = await adb.brief_du_fil(con, dl.TYPE_LAUNCH, thread_id, caller_actor.agent_id,
                                  caller_actor.session_id, brief)
    if already is not None:
        return already
    return await mdb.inserer(con, thread_id, caller_actor.agent_id, caller_actor.session_id, brief,
                             resume, None, False, [], [], clock.now())
