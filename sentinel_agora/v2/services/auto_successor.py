"""The automatic handoff above a context threshold. The rules are pure
(`domain/releve_auto.py`); the columns: `db/releve_auto.py`; the handoff
itself: `services/relais.py`.

- **The user's setting**: `GET`/`PUT /v2/ui/reglages/releve-auto` (the switch
  in the interface header and its threshold).
- **The exception** of a session: `PUT /v2/ui/sessions/{id}/releve-auto`
  `{exclue}` ("Do not hand off automatically", ⋯ menu of the session).
- **The trigger** (`apres_mesure`): on every measurement received from the
  machine (`services/metrics.du_poste`, every 10 s), if all the conditions are
  met, the handoff of the session is requested in the name of the owning human,
  `declencheur = auto`. A refusal of the handoff mechanics (silent machine,
  actions switched off, folder outside the roots…) is silent: recorded in the
  journal and on the session (no new attempt for 1 h). The same reception
  terminates a former session that was waiting for the end of its turn (soft
  end).
"""

from __future__ import annotations

import logging
from typing import Any, Optional

from .. import clock, context as app_context
from ..actor import Actor, human_of, owner_of
from ..db import capabilities as cdb
from ..db import identities
from ..db import handoffs as rdb
from ..db import auto_successor as radb
from ..domain import launch as dl
from ..domain import metrics as dm
from ..domain import auto_successor as dra
from ..domain.ownership import owns
from ..errors import AgoraError

logger = logging.getLogger("sentinel_agora.releve_auto")


def _handoff():
    # Deferred import: services.relais imports the spawn, which imports the
    # measurements, which call this module.
    from . import handoffs
    return handoffs


# -- the setting
# --------------------------------------------------------------------------------

async def setting(db, user_id: Optional[int]) -> dict:
    """The user's setting, its bounds, and today's automatic handoffs for their
    sessions.
    """
    r = await radb.setting(db, user_id)
    depuis = clock.format_dt(dra.start_of_day(clock.now_dt()))
    return {**r, "defaut": dra.DEFAULT_THRESHOLD, "min": dra.THRESHOLD_MIN, "max": dra.THRESHOLD_MAX,
            "proposes": list(dra.PROPOSED_THRESHOLDS), "outils": list(dra.TOOLS),
            "aujourdhui": await radb.of_day(db, user_id, depuis)}


async def set_setting(db, user_id: Optional[int], actif: Any, seuil: Any,
                      on_quota: Any = None) -> dict:
    v = dra.validate_setting(actif, seuil, on_quota)
    if user_id is None:
        raise AgoraError(409, "pas_d_utilisateur",
                         why="The automatic handoff setting belongs to a user.",
                         what_to_do="Sign in to the interface with your account.")
    await radb.poser(db, user_id, actif=v.get("actif"), seuil=v.get("seuil"),
                     on_quota=v.get("on_quota"))
    logger.info("releve automatique : utilisateur %s, %s", user_id, v)
    return await setting(db, user_id)


# -- a session's exception
# -------------------------------------------------------------------

async def exclure(db, qui: Actor, session_id: int, exclue: Any, *,
                  user_id: Optional[int]) -> dict:
    """Sets or lifts the "Do not hand off automatically" exception of a session of
    the user (404 otherwise, like any session of someone else).
    """
    if not isinstance(exclue, bool):
        from ..errors import champ_invalide
        raise champ_invalide(why="exclue: expected a boolean.",
                             what_to_do="exclue: true (do not hand off automatically) or false.",
                             fields=[{"name": "exclue", "problem": "boolean"}])
    row = await cdb.session(db, session_id)
    if row is None or not owns(await owner_of(db, qui, user_id), row.proprietaire):
        raise AgoraError(404, "inconnu", why=f"Unknown session {session_id}.",
                         what_to_do="See the Sessions view.", session_id=session_id)
    await radb.exclure(db, session_id, exclue)
    return {"session_id": session_id, "exclue": exclue}


# -- the trigger
# ----------------------------------------------------------------------------

from ..actor import user_human as _human


# A session above the threshold that is not handed off leaves a journal line
# with the reason (`en_tour`, `hors_lancement`…), once per (session, reason)
# and per hour: measurements arrive every 10 s, the same reason does not
# repeat. Process memory only.
JOURNAL_REPETE = 3600.0
_logged_ids: dict[tuple[int, str], float] = {}


def _log_withheld(session_id: int, raison: str, context_: int, seuil: int,
                         now_s: float) -> bool:
    """The line "above the threshold, not handed off: <reason>", if it has not
    already been written within the hour for this session and this reason.
    Returns true if written.
    """
    cle = (session_id, raison)
    before = _logged_ids.get(cle)
    if before is not None and now_s - before < JOURNAL_REPETE:
        return False
    for k_, t in list(_logged_ids.items()):
        if now_s - t >= JOURNAL_REPETE:
            del _logged_ids[k_]
    _logged_ids[cle] = now_s
    logger.info("releve automatique : session %s au-dessus du seuil (%s > %s), pas relevee : %s",
                session_id, context_, seuil, raison)
    return True


async def examiner(db, config, session_id: int, m: dm.Metric) -> Optional[str]:
    """Should the session be handed off after measurement `m`? If so, the handoff
    is requested. Returns the reason not to (a short code), `fait` if
    requested, `refuse:<code>` if the mechanics refused.
    """
    row = await cdb.session(db, session_id)
    if row is None or row.ended_at is not None:
        return "session_terminee"
    now_dt = clock.now_dt()
    context_ = m.contexte_utilise
    outil = dl.tool_of_session(row.capacites, row.agent_type)
    nature = m.nature or dm.NATURE_BY_TOOL.get(row.agent_type or "") or "remplissage"
    if not dra.readable_metric(outil=outil, nature=nature, etat=m.etat, contexte=context_,
                                mesure_du=m.mesure_du, now=now_dt):
        return "mesure"
    if context_ <= dra.THRESHOLD_MIN:
        return "sous_seuil"
    reg = await radb.setting(db, row.proprietaire)
    if not reg["actif"]:
        return "arret"
    if context_ <= reg["seuil"]:
        return "sous_seuil"
    now_s = now_dt.timestamp()
    if not dra.above(context_, reg["seuil"], m.en_tour):
        _log_withheld(session_id, "en_tour", context_, reg["seuil"], now_s)
        return "en_tour"
    etat = await radb.state_session(db, session_id)
    handoff_active = await rdb.active_of(db, session_id) is not None
    ctx = (await _handoff()._launch().contexts_end(db, config, [row]))[row.id]
    from ..domain import handoffs as dr
    raison = dra.refus(
        actif=True, exclue=etat["exclue"],
        launched_by_agora=dr.decision_end(ctx["fin"]) == "terminer",
        session_terminated=False, handoff_active=handoff_active, now=now_dt,
        already_relayed=await radb.already_relayed(db, session_id),
        feedback_at=await radb.feedback_of(db, session_id),
        last_abandonment_at=await radb.last_abandonment_at(db, session_id),
        refusal_at=etat["refus_le"],
        last_auto_at=await radb.last_auto_at(db))
    if raison is not None:
        _log_withheld(session_id, raison, context_, reg["seuil"], now_s)
        return raison
    now = clock.format_dt(now_dt)
    qui = await _human(db, row.proprietaire)
    if qui is None:
        await radb.record_refusal(db, session_id, now)
        logger.info("releve automatique de la session %s : pas d'humain proprietaire seul",
                    session_id)
        return "refuse:pas_d_humain"
    try:
        await _handoff().ask(db, config, qui, str(row.id), user_id=row.proprietaire,
                                 declencheur=dra.AUTO, contexte=context_, seuil=reg["seuil"])
    except AgoraError as e:
        code = e.body.get("error") or "?"
        await radb.record_refusal(db, session_id, now)
        logger.info("releve automatique de la session %s refusee : %s (%s)", session_id, code,
                    e.body.get("why"))
        return f"refuse:{code}"
    logger.info("releve automatique demandee : session %s, contexte %s > seuil %s",
                session_id, context_, reg["seuil"])
    return "fait"


async def after_metrics(db, measured_ones: list) -> None:
    """The follow-ups of a send of measurements: [(session_id, measurement,
    owner)]. `apres_mesure` (4 to 10 reads per session) is only called for a
    session that may have one: a pending soft end (read in one query for the
    send), or a context above its owner's threshold (the setting, read once).
    """
    if not measured_ones:
        return
    try:
        attentes = await radb.pending_ends_among(db, [sid for sid, _, _ in measured_ones])
        seuils: dict = {}
        to_review = []
        for sid, m, owner_row in measured_ones:
            context_ = m.contexte_utilise
            can = context_ is not None and context_ > dra.THRESHOLD_MIN
            if can:
                if owner_row not in seuils:
                    reg = await radb.setting(db, owner_row)
                    seuils[owner_row] = reg["seuil"] if reg["actif"] else None
                can = seuils[owner_row] is not None and context_ > seuils[owner_row]
            if can or sid in attentes:
                to_review.append((sid, m))
    except Exception:            # noqa: BLE001 — the measurement comes first
        logger.exception("releve automatique : tri des sessions mesurees")
        to_review = [(sid, m) for sid, m, _ in measured_ones]
    for sid, m in to_review:
        await after_metric(db, sid, m)


async def after_metric(db, session_id: int, m: dm.Metric) -> Optional[str]:
    """Called by the reception of measurements, for each measured session: the
    soft end of an idle former session, then the trigger. An error here never
    makes the reception fail (it is logged).
    """
    config = app_context.current()
    try:
        await _handoff().finish_if_idle(db, config, session_id)
        if m.contexte_utilise is None:
            return None
        return await examiner(db, config, session_id, m)
    except Exception:            # noqa: BLE001 — the measurement comes first
        logger.exception("releve automatique : session %s", session_id)
        return "erreur"
