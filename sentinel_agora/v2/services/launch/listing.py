"""The "Sessions" view: all the open sessions and those ended less than
`TERMINEES_J` days ago, independently of threads, with for each one what is
needed to terminate it (or, later, resume it), in particular its END MODE,
computed by the same `contextes_fin` as the action (`cycle_session.py`). See
`services/lancement/__init__.py` for the overview of the package.

"Last real activity": the last message WRITTEN by the session, or its last turn
(`mesure_du`: the time of the last assistant message, as told by the
connector), never `last_seen_at`, which the connector's long-poll refreshes for
all the sessions it serves.
"""

from datetime import datetime, timedelta
from typing import Optional

from ... import clock
from ...db import actions as adb
from ...db import capabilities as cdb
from ...db import identities
from ...db.threads import thread_scope as pdb
from ...domain import launch as dl
from ...domain import ownership
from ...domain import pulse as pulse_rules
from ...domain import self_view
from ...domain.action import OPEN_STATES
from ...domain.session import Session
from .. import capabilities as csvc
from .. import metrics as smesures
from .session_cycle import contexts_end

TERMINATED_DAYS = 7


def _date(v) -> Optional[datetime]:
    if not v:
        return None
    try:
        return clock.parse(v)
    except (TypeError, ValueError):
        return None


def derniere_activite(message_at: Optional[str], turn_at: Optional[str],
                      start: Optional[str]) -> dict:
    """The most recent of the last written message and the last turn; failing
    that, the session start (`source` says so). Pure.
    """
    cands = [(d, v, src) for v, src in ((message_at, "message"), (turn_at, "tour"))
             if (d := _date(v)) is not None]
    if cands:
        _, v, src = max(cands, key=lambda c: c[0])
        return {"le": v, "source": src}
    return {"le": start, "source": "debut"}


def _origin(a) -> dict:
    if a is None:
        return {"agora": False}
    return {"agora": True, "action_id": a.id, "demandeur": a.demandeur_handle,
            "fil": a.fil_origine}


def _resume(s: Session, a) -> Optional[dict]:
    """For an ended session: its tool's resume key, if known (its own, otherwise
    the one the machine returned at spawn).
    """
    if s.ended_at is None:
        return None
    cle = s.session_key or ((a.resultat or {}).get("session_key") if a else None)
    if not cle:
        return None
    return {"cle": cle, "outil": dl.tool_of_session(s.capacites, s.agent_type)}


def requested_ends(actions) -> dict[int, dict]:
    """The end already requested for each session: its oldest
    `agora/session.terminate` action still `demandee` or `en_cours` (`{action,
    le, etat}`), so that every place greys out "Terminate", reload included.
    Pure.
    """
    out: dict[int, dict] = {}
    for a in sorted(actions, key=lambda x: x.id):
        if (a.type == dl.TYPE_TERMINATE and a.cible_session is not None
                and a.etat in OPEN_STATES and a.cible_session not in out):
            out[a.cible_session] = {"action": a.id, "le": a.demande_le, "etat": a.etat}
    return out


def efforts_requests(actions) -> dict[int, dict]:
    """The effort change already requested for each session: its oldest
    `agora/session.effort.set` action still open, same shape as
    `fins_demandees`: what is needed to grey out "Change effort" until the
    machine has returned. Pure.
    """
    out: dict[int, dict] = {}
    for a in sorted(actions, key=lambda x: x.id):
        if (a.type == dl.TYPE_EFFORT and a.cible_session is not None
                and a.etat in OPEN_STATES and a.cible_session not in out):
            out[a.cible_session] = {"action": a.id, "le": a.demande_le, "etat": a.etat}
    return out


def _thread(f: dict, **extra) -> dict:
    """A thread of the session. `participe` also holds through the row of its
    agent (it is woken there); `par_session`, in its own name only (what
    "terminate" makes it leave). A row without `par_session` (earlier shape)
    participates in its own name.
    """
    participates = bool(f["participe"])
    return {"id": f["thread_id"], "sujet": f["subject"], "participe": participates,
            "par_session": bool(f.get("par_session", f["participe"])), **extra}


def view_session(s: Session, ctx: dict, thread_rows: list[dict], message_at: Optional[str],
                mesures: Optional[dict] = None, compaction: Optional[int] = None,
                relais: Optional[dict] = None, successor_of: Optional[dict] = None,
                end_requested: Optional[dict] = None,
                effort_request: Optional[dict] = None,
                wakeup: Optional[pulse_rules.Wakeup] = None,
                successor_auto_exclue: bool = False) -> dict:
    """A row of the view. `fils`: the rows of `cdb.fils_de_sessions` for this
    session; `mesures`: the served shape of its context measurements
    (`services/metrics.vue`, None: never measured); `compactage`: the id of its
    open compaction request; `reveil`: its deduced wake-up (the sentence "what
    can be expected"). An ended session shows neither gauge, request nor
    availability. Pure (apart from `identities.handle`, which is pure too).
    """
    open_ids = [_thread(f) for f in thread_rows if f["state"] == "ouvert"]
    fermes = [_thread(f, etat=f["state"]) for f in thread_rows if f["state"] != "ouvert"]
    a = ctx["lancement"]
    open_one = s.ended_at is None
    outil = dl.tool_of_session(s.capacites, s.agent_type)
    return {
        "id": s.id, "code": s.code, "role": s.role, "nom": s.nom,
        "agent": s.name, "handle": identities.handle(s.name, s.machine),
        "machine": s.machine, "agent_type": s.agent_type, "repo": s.repo,
        "a_dossier": bool(s.cwd),
        "outil": outil,
        # What can be expected from the tool, in plain words (None: the deduced
        # wake-up is not enough to say it).
        "attente": pulse_rules.waiting(wakeup, s.agent_type),
        # The served model, measured by the connector: the badge next to
        # "machine · tool".
        "modele": s.modele,
        # The effort: the connector's measurement otherwise the level requested
        # at spawn (`soi.effort`, the shape of the thread chip); whether the
        # tool can change it live (the family decides); and the change already
        # requested, waiting for the machine.
        "effort": self_view.effort(s.raisonnement, a.parametres if a else None),
        "effort_chaud": dl.warm_effort(outil),
        "effort_demande": effort_request if open_one else None,
        "origine": _origin(a),
        "fils": {"ouverts": open_ids, "fermes": fermes},
        "sans_fil_ouvert": not any(f["participe"] for f in open_ids),
        "derniere_activite": derniere_activite(message_at, s.mesure_du, s.started_at),
        # The last sign of life (pulse, call, stream wait), the date of "seen
        # ... ago", the same as the Network view (`lifeAgeS`).
        "last_seen_at": s.last_seen_at, "last_pulse_at": s.last_pulse_at,
        "waiting_until": s.waiting_until,
        "etat": ctx["etat"], "en_pause": s.push_paused_at is not None,
        # `{raison, depuis}` when its delivery is blocked.
        "livraison_bloquee": pulse_rules.blockage_view(vars(s)),
        "started_at": s.started_at, "ended_at": s.ended_at, "end_reason": s.end_reason,
        "fin": ctx["fin"].vue(),
        # The end already requested to its machine, pending.
        "fin_demandee": end_requested if open_one else None,
        "reprise": _resume(s, a),
        # What "For You" and "Machines" showed of the session: the context
        # gauge, the open compaction request, the declared availability.
        "mesures": mesures if open_one else None,
        "compactage_demande": compaction if open_one else None,
        "presence": s.presence if open_one else None,
        "presence_note": s.presence_note if open_one else None,
        "presence_at": s.presence_at if open_one else None,
        # Its last handoff (it is the former one: `domain/relais.vue`), and the
        # former one it is the successor of.
        "relais": relais,
        "releve_de": successor_of,
        # The "Do not hand off automatically" exception.
        "releve_auto_exclue": bool(successor_auto_exclue),
    }


def _sort_key(v: dict):
    """Open ones first (the most recently active at the top), then ended ones (the
    most recently ended at the top).
    """
    d = _date(v["ended_at"] or v["derniere_activite"]["le"])
    ts = d.timestamp() if d else 0.0
    return (v["ended_at"] is not None, -ts, -v["id"])


def threads_by_session(rows, visible) -> dict[int, list]:
    """The threads of each session (`cdb.fils_de_sessions`), grouped. Only those
    the user still sees (`visibles`): out of a team, their former sessions no
    longer show its subjects. Pure.
    """
    dans, out = set(visible), {}
    for f in rows:
        if f["thread_id"] in dans:
            out.setdefault(f["session_id"], []).append(f)
    return out


async def vue(db, config, *, user_id: Optional[int]) -> dict:
    """The "Sessions" view of the user `user_id`: the sessions of their machines
    only (`domain/propriete`).
    """
    depuis = clock.format_dt(clock.now_dt() - timedelta(days=TERMINATED_DAYS))
    sessions = ownership.their_own(user_id, await cdb.recent_sessions(db, depuis))
    ids = [s.id for s in sessions]
    ctx = await contexts_end(db, config, sessions)
    visible = await pdb.visible_threads(db, user_id) if ids else []
    thread_rows = threads_by_session(await cdb.session_threads(db, ids), visible)
    messages = await cdb.latest_messages(db, ids)
    # The measurements (same shape as "For You") and the open compaction
    # requests, read in batch.
    now = clock.now_dt()
    insts = {r["id"]: r for r in await cdb.installations(db)}
    compactions = {a.cible_session: a.id
                   for a in await adb.open_actions(db, smesures.COMPACT_TYPE)}
    from .. import handoffs as handoff_svc   # deferred import (relais imports this package)
    relais, successors = await handoff_svc.of_sessions(db, ids, config)
    from .. import auto_successor as successor_auto_svc
    from ...db import auto_successor as radb
    excluded_rows = await radb.excluded_rows(db, ids)
    # Open ends and effort changes, in one read: each function keeps its type.
    open_actions = await adb.open_with_machine(db, (dl.TYPE_TERMINATE, dl.TYPE_EFFORT))
    ends, efforts = requested_ends(open_actions), efforts_requests(open_actions)
    lignes = sorted((view_session(
        s, ctx[s.id], thread_rows.get(s.id, []), messages.get(s.id),
        mesures=(smesures.vue(vars(s), now, declares=csvc.declared_catalog(vars(s), insts))
                 if s.ended_at is None else None),
        compaction=compactions.get(s.id), relais=relais.get(s.id),
        successor_of=successors.get(s.id), end_requested=ends.get(s.id),
        effort_request=efforts.get(s.id), wakeup=csvc.wakeup_of(s, now),
        successor_auto_exclue=s.id in excluded_rows)
        for s in sessions), key=_sort_key)
    open_rows = sum(1 for v in lignes if v["ended_at"] is None)
    return {"sessions": lignes, "ouvertes": open_rows, "terminees": len(lignes) - open_rows,
            "terminees_depuis_j": TERMINATED_DAYS, "actif": bool(config.actions.actif),
            # The automatic handoff setting and the day's counter ("N automatic
            # handoffs today").
            "releve_auto": await successor_auto_svc.setting(db, user_id)}
