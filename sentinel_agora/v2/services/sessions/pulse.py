"""The pulse: `GET /v2/pulse`. See `services/sessions/__init__.py` for the
overview of the package.
"""

from datetime import timedelta
from typing import Optional

from ... import clock
from ...db import actions as actions_db
from ...db import capabilities as capabilities_db
from ...db import identities
from ...domain import launch as dl
from ...domain import metrics as dmetrics
from ...domain import ownership
from ...domain import pulse as pulse_rules
from ...domain.session import Session
from .. import capabilities as capabilities_svc
from .. import tool_connection as tool_connection_svc
from ._common import presence_view

# The window during which the pulse shows the last failed end of a still open
# session (the end without a thread requests it again; beyond that, nobody
# looks at it any more).
FAILED_END_SHOWN_H = 24.0


def end_view(a, now) -> Optional[dict]:
    """The state of the requested end of an open session, readable in the pulse:
    the last `agora/session.terminate` action if it is running, or its recent
    failure (`action`, `etat`, `le`, and the reason for a failure). Pure; `a`
    is an Action or None.
    """
    if a is None:
        return None
    if a.etat in ("demandee", "en_cours"):
        return {"action": a.id, "etat": a.etat, "le": a.demande_le}
    if a.etat == "echouee":
        finished = clock.parse(a.fini_le) if a.fini_le else None
        if finished is not None and now - finished <= timedelta(hours=FAILED_END_SHOWN_H):
            return {"action": a.id, "etat": a.etat, "le": a.fini_le,
                    "raison": (a.resultat or {}).get("detail")}
    return None


def pulse_session_view(row: Session, now, window_s: float, threads_listened: int,
                        inactive_after_min: Optional[float] = None,
                        declares=None, end_value=None, disconnection: Optional[dict] = None) -> dict:
    # `pulse_rules`/`capacites_svc.mesures_vue` stay generic (Mapping): bridge
    # through `vars()`, not a reimplementation of the Mapping protocol on
    # `Session`.
    rm = vars(row)
    if disconnection:
        # The tool cut off on the machine: `injoignable` (unreachable).
        rm = {**rm, "deconnexion": disconnection["texte"]}
    state = pulse_rules.session_state(now, rm, window_s, inactive_after_min)
    # The wake mode is deduced from what delivers the session (the connector's
    # declaration, otherwise a delivering process that beats, otherwise the
    # mode set at declaration), no longer from the agent type.
    rv = pulse_rules.wakeup(now, rm, window_s)
    return {
        "session_id": row.id, "code": row.code, "role": row.role,
        "state": state, "wake_mode": rv.mode,
        "effective_mode": pulse_rules.effective_mode(state, rv.mode),
        "reveil": rv.vue(),
        "adapter": row.adapter, "session_key": row.session_key,
        "started_at": row.started_at, "last_seen_at": row.last_seen_at,
        "last_pulse_at": row.last_pulse_at, "pulse_state": row.pulse_state,
        "waiting_until": row.waiting_until,
        "push_paused": row.push_paused_at is not None,
        "push_paused_at": row.push_paused_at,
        # Who delivers it: the connector, if it has claimed it.
        "livreur": row.livreur,
        "last_read_at": row.last_read_at,
        "threads_listened": threads_listened,
        "relaunch_of": row.relaunch_of, "relaunch_state": row.relaunch_state,
        "relaunch_of_code": row.relaunch_of_code,
        "pid": row.pid, "cwd": row.cwd,
        **presence_view(row),
        # The latest measurement (None: never measured): model, context gauge,
        # in the middle of a turn. The window declared by the session's machine
        # first (`declares`). Without `age_s`, which moved every second: the
        # client recomputes it from `mesure_du`/`mesure_le`
        # (`dmesures.sans_age`).
        "mesures": dmetrics.ageless(
            capabilities_svc.metrics_view(rm, now, declares=declares)),
        # Its requested end (or recently failed), said in the pulse.
        "fin": end_view(end_value, now),
        # `{texte, depuis, outil, machine}` when the session's tool is
        # disconnected on its machine, otherwise None.
        "deconnexion": disconnection,
        # `{raison, depuis}` when a guard of the connector refuses to deliver
        # to it (it is then `injoignable`), otherwise None.
        "livraison_bloquee": pulse_rules.blockage_view(rm),
    }


async def pulse_list(db, config, machine: Optional[str], agent: Optional[str],
                limit: int, offset: int, *, user_id: Optional[int]) -> tuple[list, int, dict]:
    """The pulse: machines -> agents -> open sessions. Returns `(items, total,
    extra)`; `extra` completes the paginated body once built by the route
    (`window_s`, thresholds, machine tree: no more `now`; the interface takes
    the server time from the headers). Only the agents (and their sessions) of
    the user `user_id`, paginated among them.
    """
    now, window = clock.now_dt(), config.pulse.window_s
    own_items = [a["id"] for a in ownership.their_own(
        user_id, await identities.owner_agents(db))]
    total = await identities.count_agents(db, machine, agent, among=own_items)
    rows = await identities.pulse_page(db, machine, agent, limit, offset, among=own_items)
    # The catalog declared by the machine of each (machine, tool): the sessions
    # of the pulse do not carry the ids, the agent does.
    insts = {r["id"]: r for r in await capabilities_db.installations(db)} if rows else {}
    # The last requested end of each open session (the pulse shows it:
    # requested, in progress, or recently failed).
    fins = (await actions_db.last_ends(db, [r.id for a in rows for r in a["sessions"]],
                                            dl.TYPE_TERMINATE) if rows else {})
    cuts = await tool_connection_svc.by_tool(db) if rows else {}
    items, tree = [], []
    for a in rows:
        inactive = config.sessions.inactive_after_min(a["agent_type"])
        declares = capabilities_svc.declared_catalog_name(insts, a["machine"],
                                                       a["agent_type"], user_id)
        # Each session counts the threads IT listens to.
        cut = cuts.get((a["machine_id"], a["agent_type"]))
        sessions = [pulse_session_view(r, now, window, r.threads_listened, inactive,
                                       declares, fins.get(r.id), cut)
                    for r in a["sessions"]]
        item = {
            "handle": identities.handle(a["name"], a["machine"], a["agent_type"]),
            "name": a["name"],
            "machine": a["machine"], "agent_type": a["agent_type"], "repo": a["repo"],
            "created_at": a["created_at"], "last_seen_at": a["last_seen_at"],
            "state": pulse_rules.agent_state(x["state"] for x in sessions),
            "threads_listened": a["threads_listened"],
            "sessions": sessions, "sessions_ended": a["sessions_ended"],
        }
        items.append(item)
        if not tree or tree[-1]["machine"] != a["machine"]:
            tree.append({"machine": a["machine"], "kind": a["machine_kind"], "agents": []})
        tree[-1]["agents"].append(item)
    extra = {
        "window_s": window,
        # The server time, so that the interface computes the age of each sign
        # of life without depending on the phone's clock. `now` no longer goes
        # in the body (it changed on every read, the 304 was dead); the
        # interface reads the server time in the `Date` header of each response
        # (`noyau-pur.js`, `noterHorlogeServeur`).
        "expire_after_h": config.sessions.expire_after_h,
        # Thresholds per type, for the interface legend (the state of each
        # session itself is already derived above).
        "sessions_by_type": config.sessions.by_type,
        "machines": [{"machine": t["machine"], "kind": t["kind"],
                     "agents": [i["handle"] for i in t["agents"]],
                     "listening": sum(i["state"] == pulse_rules.AT_LISTENING
                                      for i in t["agents"])} for t in tree],
    }
    return items, total, extra
