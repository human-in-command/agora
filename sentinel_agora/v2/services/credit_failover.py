"""Alert in the open threads and automatic cross-tool switch on credit exhaustion
(preventive >= 90 % and rescue at the wall >= 100 % / 429).

Two complementary effects:
1. **Immediate visibility (always on)**: as soon as an account hits the wall
   (>= 100 % on an active window, or a 429 reported by the connector), each
   open session on that account posts a system line in its open threads (once
   per episode `(session_id, provider, remise_le)`), which wakes up its
   orchestrators and breaks the radio silence of sub-agents.
2. **Automatic cross-tool switch (when the owner turned `on_quota` on; off by
   default, independent from the context auto hand-off)**:
   - **Preventive (>= 90 %)**: between two turns (`not en_tour`), requests an
     automatic handoff to the best viable `(tool, model)` chosen by the
     arbiter; the former session writes its handoff cleanly.
   - **Rescue at the wall (>= 100 %)**: since the former session can no longer
     answer, Agora builds a synthetic rescue handoff (initial brief + inventory
     of threads + latest messages) and directly spawns the successor (or
     unblocks a handoff already waiting for it).

Cadence: triggered as soon as quotas are received
(`services/capabilities/accounts.py`) and by a light loop every 60 s
(`sweeper.lifespan`) to stagger the switches (1 per minute, protecting the
host's 4 CPU cores).
"""

from __future__ import annotations

import asyncio
import logging
import time
from typing import Optional

from .. import clock, context
from ..actor import user_human as _human
from ..db import actions as adb
from ..db import capabilities as cdb
from ..db import messages
from ..db import handoffs as rdb
from ..db import auto_successor as radb
from ..db import threads as tdb
from ..domain import credit_failover as dbc
from ..domain import events as ev
from ..domain import launch as dl
from ..domain import handoffs as dr
from ..domain import auto_successor as dra
from ..errors import AgoraError
from . import model_selection as arbitration_svc
from . import launch as launch_svc
from . import handoffs as handoff_svc

logger = logging.getLogger("sentinel_agora.bascule_credit")

INTERVAL_S = dbc.INTERVAL_SWITCH_S

# Process memory: deduplication of thread alerts per saturation episode
# `(session_id, provider, remise_le_or_day)`, bounded in duration (8 d: covers
# any `semaine` window) and in cardinality (FIFO).
ALERT_TTL_S: float = 8 * 86400.0
ALERT_CAP: int = 4096
LIVE_429_TTL_S: float = float(dbc.LIVE_429_WINDOW_S)
LIVE_429_CAP: int = 1024
LOCKS_CAP: int = 512
_alerts_envoyees: dict[tuple[int, str, str], float] = {}
_live_429_sessions: dict[tuple[int, str], float] = {}
_owner_locks: dict[int, asyncio.Lock] = {}


def _purge_alerts(now_mono: float) -> None:
    seuil = now_mono - ALERT_TTL_S
    stale_rows = [k for k, ts in _alerts_envoyees.items() if ts <= seuil]
    for k in stale_rows:
        _alerts_envoyees.pop(k, None)
    surplus = len(_alerts_envoyees) - ALERT_CAP
    if surplus > 0:
        for k in list(_alerts_envoyees.keys())[:surplus]:
            _alerts_envoyees.pop(k, None)


def _purge_live_429(now_mono: float) -> None:
    cutoff = now_mono - LIVE_429_TTL_S
    stale = [k for k, ts in _live_429_sessions.items() if ts <= cutoff]
    for k in stale:
        _live_429_sessions.pop(k, None)
    surplus = len(_live_429_sessions) - LIVE_429_CAP
    if surplus > 0:
        for k in list(_live_429_sessions.keys())[:surplus]:
            _live_429_sessions.pop(k, None)


def record_live_429(session_id: int, provider: str) -> None:
    """Marks `(session_id, provider)` as having hit a live 429 so that the
    immediate failover pass treats this session as blocked on a real turn."""
    now_mono = time.monotonic()
    _purge_live_429(now_mono)
    _live_429_sessions[(int(session_id), str(provider))] = now_mono


def _has_live_429(session_id: int, provider: str, now_mono: float) -> bool:
    ts = _live_429_sessions.get((session_id, provider))
    return ts is not None and (now_mono - ts) <= LIVE_429_TTL_S


def _owner_lock(proprietaire: int) -> asyncio.Lock:
    verrou = _owner_locks.get(proprietaire)
    if verrou is not None:
        return verrou
    if len(_owner_locks) >= LOCKS_CAP:
        for k in [ p for p, lk in _owner_locks.items() if not lk.locked() ][:LOCKS_CAP // 2]:
            _owner_locks.pop(k, None)
    verrou = asyncio.Lock()
    _owner_locks[proprietaire] = verrou
    return verrou


def _alert_key(session_id: int, provider: str, fenetre: dict, now_dt) -> tuple[int, str, str]:
    marker_value = str(fenetre.get("remise_le") or now_dt.strftime("%Y-%m-%d"))
    return (session_id, provider, marker_value)


async def _open_sessions(db, proprietaire: int) -> list:
    """Open sessions of the owner (all tools together)."""
    ids = await radb.sessions_open_of(db, proprietaire)
    if not ids:
        return []
    m = await cdb.sessions(db, ids)
    return [m[i] for i in ids if i in m]


async def _report_threads(db, row, *, provider: str, provider_libelle: str,
                         fenetre: dict, tool_target: Optional[str],
                         now_dt) -> int:
    """Posts the exhausted-credit system line in each open thread where `row`
    participates at session level (once per episode). Returns the number of
    threads notified.
    """
    cle = _alert_key(row.id, provider, fenetre, now_dt)
    now_mono = time.monotonic()
    _purge_alerts(now_mono)
    if cle in _alerts_envoyees:
        return 0
    # Immediate reservation before any `await` (anti-TOCTOU); released only if
    # an exception interrupts before anything is written to the database.
    _alerts_envoyees[cle] = now_mono
    n = 0
    try:
        tids = await tdb.session_level_threads(db, row.id)
        if not tids:
            return 0
        paris_reset = dbc.paris_reset_hour(fenetre.get("remise_le"), now_dt)
        data = {
            "par": "credit_epuise",
            "session": launch_svc.nom_session(row),
            "provider": provider,
            "provider_libelle": provider_libelle,
            "fenetre": str(fenetre.get("fenetre") or "quota"),
            "utilisation": float(fenetre.get("utilisation") or 100.0),
            "remise_paris": paris_reset,
            "outil_cible": tool_target,
        }
        texte = ev.texte("invitation", data)
        now = clock.format_dt(now_dt)
        for tid in tids:
            t = await tdb.get(db, tid)
            if t is None or t.state != "ouvert" or t.is_archived:
                continue
            async with db.transaction() as con:
                mid = await messages.insert_system(
                    con, tid, texte, now,
                    caused_by_agent=row.agent_id,
                    caused_by_session=row.id,
                    event="invitation", event_data=data)
                if mid is not None:
                    n += 1
    except BaseException:
        if n == 0:
            _alerts_envoyees.pop(cle, None)
        raise
    if n:
        logger.info("bascule crédit : alerte postée dans %d fil(s) pour session %s (%s %s %.0f%%)",
                    n, row.id, provider, fenetre.get("fenetre"), fenetre.get("utilisation") or 0)
    return n


async def examiner_owner(db, config, proprietaire: int, *,
                                max_bascules: int = 1) -> dict:
    """Examines all the accounts and open sessions of `proprietaire` under a
    per-owner lock (avoids any double switch between the 60 s loop, `PUT
    /v2/poste/comptes` and `POST /v2/poste/credit-epuise`).
    """
    async with _owner_lock(proprietaire):
        return await _examine_locked_owner(
            db, config, proprietaire, max_bascules=max_bascules)


async def _examine_locked_owner(db, config, proprietaire: int, *,
                                            max_bascules: int = 1) -> dict:
    """Serialized body of `examiner_proprietaire`:
    - posts the alert in the threads for every session whose account is at the
      wall;
    - if the owner's `on_quota` switch is on, triggers up to `max_bascules` automatic
      cross-tool switch(es) (preventive >= 90 % or rescue >= 100 %).
    Returns `{alertes: int, bascules: list[int]}`.
    """
    now_dt = clock.now_dt()
    vue = await arbitration_svc.vue(db, proprietaire)
    account_rows = {c["provider"]: c for c in (vue.get("comptes") or []) if c.get("provider")}
    if not account_rows:
        return {"alertes": 0, "bascules": []}

    # Which accounts are in preventive (dynamic 5h threshold depending on the
    # sessions in parallel) or at the wall (>= 100 %)?
    critiques: dict[str, tuple[str, dict, str]] = {}
    for prov, c in account_rows.items():
        if c.get("secours") or c.get("manuel_seulement"):
            continue
        five_hour_s = dbc.preventive_threshold_5h(
            prov,
            sessions_actives=int(c.get("sessions_actives") or 0),
            sessions_repos=int(c.get("sessions_repos") or 0),
        )
        etat, fen = dbc.state_account(
            c.get("fenetres") or [], now_dt,
            preventive_threshold_5h_value=five_hour_s,
        )
        if etat in ("preventif", "mur") and fen is not None:
            critiques[prov] = (etat, fen, c.get("libelle") or prov)
    if not critiques:
        return {"alertes": 0, "bascules": []}

    sessions = await _open_sessions(db, proprietaire)
    if not sessions:
        return {"alertes": 0, "bascules": []}

    reg = await radb.setting(db, proprietaire)
    switch_enabled = bool(reg.get("on_quota"))
    offers_all = await launch_svc.offers(db, proprietaire)
    offers_by_machine: dict[str, list[dict]] = {}
    full_offers_by_machine: dict[str, list] = {}
    for o in offers_all:
        offers_by_machine.setdefault(o.machine, []).append({
            "outil": o.outil, "modeles": o.modeles,
        })
        full_offers_by_machine.setdefault(o.machine, []).append(o)
    choice_cache: dict[int, dict] = {}

    # End context (spawned by Agora?) for all the candidate sessions, checking
    # the quota scopes that actually apply to each session's `(tool, model)`.
    from ..domain import model_selection as arb
    candidates = []
    for s in sessions:
        outil = dl.tool_of_session(s.capacites, s.agent_type)
        prov = dbc.PROVIDER_OF_TOOL.get(outil or "")
        if prov not in critiques:
            continue
        c_acc = account_rows[prov]
        scopes = arb.scopes_for_model(outil, getattr(s, "modele", None), prov)
        _, act, rep = dbc._pressure_for_scopes(c_acc, scopes)
        five_hour_s = dbc.preventive_threshold_5h(
            prov, sessions_actives=act, sessions_repos=rep)
        etat_s, fen_s = dbc.state_account(
            c_acc.get("fenetres") or [], now_dt,
            preventive_threshold_5h_value=five_hour_s,
            scopes=scopes,
        )
        if etat_s in ("preventif", "mur") and fen_s is not None:
            candidates.append((s, outil, prov, etat_s, fen_s, c_acc.get("libelle") or prov))
    if not candidates:
        return {"alertes": 0, "bascules": []}

    # Differentiated order of passage:
    # - At the wall (100 %, everything is blocked): handoffs already in HANDOFF
    #   first, then the coordinators (present in an open thread with the human)
    #   as no. 1 for zero wait on the human side, then the sub-agents.
    # - In preventive (gradual load shedding before the wall): the sub-agents
    #   first (shedding them raises the dynamic threshold and avoids
    #   interrupting the coordinator), coordinators last.
    active_by_session = {}
    for item in candidates:
        active_by_session[item[0].id] = await rdb.active_of(db, item[0].id)
    candidate_ids = [c[0].id for c in candidates]
    coordinateurs = await radb.sessions_with_human(db, candidate_ids)
    activity_by_session = await radb.sessions_activity_for_failover(db, candidate_ids)

    def _candidate_priority(item) -> tuple[int, int]:
        sid = item[0].id
        state_c = item[3]
        is_coordinator = sid in coordinateurs
        if state_c == "mur":
            if (active_by_session.get(sid) or {}).get("etat") == dr.HANDOFF_NOTE:
                rank_prio = 0
            elif is_coordinator:
                rank_prio = 1
            else:
                rank_prio = 2
        else:
            rank_prio = 4 if is_coordinator else 3
        return (rank_prio, -sid)

    candidates.sort(key=_candidate_priority)

    contexts_end = await launch_svc.contexts_end(
        db, config, [c[0] for c in candidates])
    qui = await _human(db, proprietaire)

    alerts = 0
    bascules: list[int] = []
    last_auto_read = False
    last_auto_val = None

    from ..domain import zdr
    from .launch._common import choice_by_kind
    now_mono = time.monotonic()
    _purge_live_429(now_mono)
    for row, outil, prov, state_c, fen, prov_lib in candidates:
        # Never wake or alert dormant sessions: only warm/active sessions (and
        # at the wall, sessions blocked on a real incoming message/wake-up,
        # live 429, or stuck handoff) are acted upon.
        act_info = activity_by_session.get(row.id) or {}
        actif = active_by_session.get(row.id)
        if not dbc.session_eligible_for_failover(
            state_c,
            en_tour=bool(row.en_tour),
            activity_state=act_info.get("activity_state"),
            started_at=getattr(row, "started_at", None),
            last_own_message_at=act_info.get("last_own_message_at"),
            last_incoming_at=act_info.get("last_incoming_at"),
            now=now_dt,
            has_live_429=_has_live_429(row.id, prov, now_mono),
            handoff_waiting=(actif is not None and actif.get("etat") == dr.HANDOFF_NOTE),
        ):
            continue

        machine_choices = (await choice_by_kind(db, row.machine_id, choice_cache)
                           if getattr(row, "machine_id", None) is not None else {})
        zdr_required = zdr.session_requires_zdr(
            cwd=getattr(row, "cwd", None),
            repo=getattr(row, "repo", None),
            depots_details=(o.depots_detail for o in full_offers_by_machine.get(row.machine or "", ())),
            choice_of_machine=machine_choices,
        )
        cible = dbc.target_switch(
            tool_actuel=outil,
            model_actuel=row.modele,
            provider_exclu=prov,
            arbitration_preview=vue,
            offers_machine=offers_by_machine.get(row.machine or "", []),
            now=now_dt,
            zdr_required=zdr_required,
        )

        # 1. Thread alert if at the wall (always, even if switching is off or
        #    without a target).
        if state_c == "mur":
            tool_announcement = cible["outil"] if (cible and switch_enabled) else None
            alerts += await _report_threads(
                db, row, provider=prov, provider_libelle=prov_lib,
                fenetre=fen, tool_target=tool_announcement, now_dt=now_dt)

        # 2. Automatic cross-tool switch (if active and switch quota not
        #    reached).
        if not switch_enabled or len(bascules) >= max_bascules or cible is None or qui is None:
            continue

        # At the wall: if a handoff is already blocked waiting for its handoff
        # text, the rescue handoff is injected into it directly instead of
        # waiting 15 min.
        actif = active_by_session.get(row.id)
        if actif is not None and state_c == "mur" and actif.get("etat") == dr.HANDOFF_NOTE:
            ctx_s = contexts_end.get(row.id) or {}
            launch_row = ctx_s.get("lancement")
            launch_params = (launch_row.parametres or {}) if launch_row is not None else {}
            is_handoff_run = bool(getattr(row, "relaunch_of", None) or launch_params.get("relais"))
            launched_s = await adb.launched_by_session(db, row.id, dl.TYPE_LAUNCH)
            body_sec = dbc.handoff_note_fallback(
                name_old=launch_svc.nom_session(row), tool_old=outil or "",
                provider_libelle=prov_lib, fenetre=str(fen.get("fenetre") or "quota"),
                utilisation=float(fen.get("utilisation") or 100.0),
                paris_reset=dbc.paris_reset_hour(fen.get("remise_le"), now_dt),
                tool_target=((actif.get("parametres") or {}).get("outil") or cible["outil"]),
                model_target=((actif.get("parametres") or {}).get("modele") or cible["modele"]),
                brief_initial=launch_params.get("brief"),
                start_old=getattr(row, "started_at", None),
                now=now_dt,
                is_successor=is_handoff_run,
                actions_launched=launched_s,
            )
            try:
                await handoff_svc.deposit(db, config, row.id, body_sec, qui.handle)
                bascules.append(row.id)
                logger.info("bascule crédit : passation de secours injectée sur relais actif %s (session %s)",
                            actif["id"], row.id)
            except AgoraError as e:
                logger.info("bascule crédit : injection secours refusée (session %s) : %s",
                            row.id, e.body.get("error"))
            continue

        # In preventive: wait for the end of the turn (do not cut a tool off in
        # mid-call).
        if state_c == "preventif" and row.en_tour:
            continue

        state_s = await radb.state_session(db, row.id)
        ctx_s = contexts_end.get(row.id) or {}
        end_mode = ctx_s.get("fin")
        launched_row = end_mode is not None and dr.decision_end(end_mode) == "terminer"
        if not last_auto_read:
            last_auto_val = await radb.last_auto_at(db)
            last_auto_read = True
        raison = dra.refus(
            actif=True,
            exclue=state_s["exclue"],
            launched_by_agora=launched_row,
            session_terminated=False,
            handoff_active=actif is not None,
            now=now_dt,
            already_relayed=await radb.already_relayed(db, row.id),
            feedback_at=await radb.feedback_of(db, row.id),
            last_abandonment_at=await radb.last_abandonment_at(db, row.id),
            refusal_at=state_s["refus_le"],
            last_auto_at=last_auto_val,
        )
        if raison is not None:
            continue

        motif = dbc.reason_credit(
            provider_libelle=prov_lib,
            fenetre=str(fen.get("fenetre") or "quota"),
            utilisation=float(fen.get("utilisation") or 0.0),
            mode=state_c,
        )
        handoff_note_imm = None
        line_custom = None
        if state_c == "mur":
            launch_row = ctx_s.get("lancement")
            launch_params = (launch_row.parametres or {}) if launch_row is not None else {}
            is_handoff_run = bool(getattr(row, "relaunch_of", None) or launch_params.get("relais"))
            launched_s = await adb.launched_by_session(db, row.id, dl.TYPE_LAUNCH)
            handoff_note_imm = dbc.handoff_note_fallback(
                name_old=launch_svc.nom_session(row), tool_old=outil or "",
                provider_libelle=prov_lib, fenetre=str(fen.get("fenetre") or "quota"),
                utilisation=float(fen.get("utilisation") or 100.0),
                paris_reset=dbc.paris_reset_hour(fen.get("remise_le"), now_dt),
                tool_target=cible["outil"], model_target=cible["modele"],
                brief_initial=launch_params.get("brief"),
                start_old=getattr(row, "started_at", None),
                now=now_dt,
                is_successor=is_handoff_run,
                actions_launched=launched_s,
            )
        else:
            line_custom = dbc.line_request_credit(
                provider_libelle=prov_lib, fenetre=str(fen.get("fenetre") or "quota"),
                utilisation=float(fen.get("utilisation") or 0.0),
                tool_target=cible["outil"],
                delay_min=float(config.relais.delai_passation_min),
            )
        try:
            await handoff_svc.ask(
                db, config, qui, str(row.id), user_id=proprietaire,
                declencheur=dra.AUTO,
                outil=cible["outil"],
                modele=cible["modele"],
                allow_changement_tool=True,
                reason_credit=motif,
                handoff_note_immediate=handoff_note_imm,
                line_request_custom=line_custom,
            )
            bascules.append(row.id)
            last_auto_read = False
            logger.info("bascule crédit (%s) demandée : session %s (%s -> %s / %s, %s)",
                        state_c, row.id, outil, cible["outil"], cible["modele"], motif)
        except AgoraError as e:
            code = e.body.get("error") or "?"
            await radb.record_refusal(db, row.id, clock.format_dt(now_dt))
            logger.info("bascule crédit refusée (session %s) : %s (%s)",
                        row.id, code, e.body.get("why"))

    return {"alertes": alerts, "bascules": bascules}


async def after_quotas(db, proprietaire: Optional[int], *,
                       session_id: Optional[int] = None,
                       provider: Optional[str] = None) -> Optional[dict]:
    """Called when quotas are received (`services/capabilities/accounts.py`). Never
    makes the reception of quotas fail.
    """
    if session_id is not None and provider:
        record_live_429(session_id, provider)
    if proprietaire is None:
        return None
    config = context.current()
    try:
        return await examiner_owner(db, config, proprietaire, max_bascules=1)
    except Exception:            # noqa: BLE001 — the measurement comes first
        logger.exception("bascule crédit : échec après réception des quotas (user %s)", proprietaire)
        return None


async def skip_all(db, config) -> dict:
    """One pass of the loop over all the owners that have accounts."""
    account_rows = await cdb.account_rows(db)
    owners = sorted({c["proprietaire"] for c in account_rows if c.get("proprietaire") is not None})
    total_alerts = 0
    total_bascules: list[int] = []
    for p in owners:
        r = await examiner_owner(db, config, p, max_bascules=1)
        total_alerts += r["alertes"]
        total_bascules.extend(r["bascules"])
    return {"alertes": total_alerts, "bascules": total_bascules}


async def boucle(db, config, intervalle_s: float = INTERVAL_S, *,
                 delai_initial_s: float = 0.0) -> None:
    """Light loop (60 s): staggers the switches if several sessions are on a
    saturated account (1 per minute) and catches any open session on an account
    already at the wall.
    """
    from ._loop import periodic_loop

    async def _not() -> None:
        r = await skip_all(db, config)
        if r["alertes"] or r["bascules"]:
            logger.info("bascule crédit : %d alerte(s), %d bascule(s) (%s)",
                        r["alertes"], len(r["bascules"]),
                        ", ".join(map(str, r["bascules"])))

    await periodic_loop(_not, intervalle_s, log=logger, nom="bascule crédit",
                            delai_initial_s=delai_initial_s)
