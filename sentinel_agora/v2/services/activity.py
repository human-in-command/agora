"""The activity of sessions and their tokens.

The computation is pure (`domain/activity.py`); this service reads and writes
the database (`db/activity.py`) and assembles.

- **What the machine sends** (`PUT /v2/poste/activite`): for the sessions of
  ITS machine, the activity and the cumulative counters. Each element is
  explicitly accepted or refused, like a measurement
  (`domain/metrics.trier_envoi`); a block is only accepted if the connector
  declared its capability present for the session (through `PUT
  /v2/poste/sessions/mesures`).
- **Now** (`GET /v2/activite`): per machine, the open sessions of the user,
  their activity (with its reliability, or the tool's "why not"), their
  counters and their tokens of the last hour.
- **The timeline** (`GET /v2/activite/historique`): per session, the time
  worked and the tokens per slice of minutes.
"""

from __future__ import annotations

from datetime import timedelta
from typing import Optional

from .. import clock
from ..db import activity as adb
from ..db import capabilities as cdb
from ..domain import activity as da
from ..domain import metrics as dm
from ..domain import permission_wait as dpa
from ..domain import pulse as dpulse
from ..domain import ownership
from ..domain.declaration import HUMAN_TYPE
from . import permission_wait, permission_request

HOUR_FORMAT = timedelta(hours=1)


async def of_host(db, machine_id: int, items: list[dict], *,
                   proprietaire: Optional[int], machine: Optional[str] = None,
                   permission_threshold_min: float = dpa.DEFAULT_THRESHOLD_MIN) -> dict:
    """What the connector service of the machine `machine_id` says about the
    activity of its sessions. Each element is accepted or refused (`code`,
    `raison`), writing nothing for a refused one. `base`: the tokens of this
    send reset the base (a counter that went backwards): no difference is
    counted. Once the activity is taken, the "permission pending" cards of the
    session follow (`services/permission_wait`).
    """
    rows = await cdb.sessions(db, [it["session_id"] for it in items])
    now = clock.now_dt()
    out = []
    for it in items:
        sid = it["session_id"]
        session = rows.get(sid)
        refusal = dm.sort_upload({"session_id": sid}, vars(session) if session else None,
                               machine_id, (), proprietaire=proprietaire)
        act = tk = None
        if refusal is None:
            try:
                act = da.read_activity(it.get("activite"))
                tk = da.read_tokens(it.get("tokens"))
            except da.InvalidActivity as e:
                refusal = {"code": "champ_invalide", "raison": str(e)[:300]}
        if refusal is None:
            refusal = da.capability_refusal(act, tk, session.capacites)
        if refusal is not None:
            out.append({"session_id": sid, "pris": False, **refusal})
            continue
        r = await adb.put(db, sid, act, tk, now)
        await permission_wait.after_activity(db, sid, act, now, permission_threshold_min)
        # Leaving the dialog after the request: the terminal has answered.
        await permission_request.after_activity(db, sid, act)
        out.append({"session_id": sid, "pris": True, "base": r["base"]})
    return {"machine": machine, "recu_le": clock.format_dt(now), "sessions": out}


def _why_not(capacites: Optional[dict], cap: str) -> Optional[str]:
    host = (capacites or {}).get("poste") or {}
    return (host.get("absentes") or {}).get(cap) if isinstance(host, dict) else None


def _own_ones(rows: list[dict], user_id: Optional[int], machine: Optional[str]) -> list[dict]:
    return [r for r in rows if ownership.owns(user_id, r.get("proprietaire"))
            and r.get("agent_type") != HUMAN_TYPE
            and (machine is None or r.get("machine") == machine)]


def in_turn(act: Optional[dict], row: dict, now) -> bool:
    """The session has a turn in progress: its connector says `travaille`
    (working, fresh activity), or its measurement says "in the middle of a
    turn" and is less than `BUSY_WINDOW_S` old (the `occupee` state of
    sessions). Pure.
    """
    if act and not act.get("perimee") and act.get("etat") == "travaille":
        return True
    return dm.fresh_in_turn(row.get("en_tour"), row.get("mesure_le"), now, dpulse.BUSY_WINDOW_S)


def lines_fingerprint(rows: list[dict], user_id: Optional[int], now) -> str:
    """Compact and deterministic fingerprint of the activity state of the open
    sessions of `user_id`: it changes as soon as a session enters or leaves a
    turn (`activite_etat`, `activite_detail`, `en_tour`), without changing on
    the mere identical periodic reminder. Pure.
    """
    parts = []
    for r in rows:
        if not ownership.owns(user_id, r.get("proprietaire")) or r.get("agent_type") == HUMAN_TYPE:
            continue
        act = da.activity_view(r, now)
        state = act.get("etat") if act and not act.get("perimee") else "inconnu"
        detail = (act.get("detail") or "") if state != "inconnu" else ""
        turn = 1 if in_turn(act, r, now) else 0
        parts.append(f"{r['id']}:{state}:{detail}:{turn}")
    return "|".join(parts)


async def fingerprint(db, *, user_id: Optional[int]) -> str:
    """The activity fingerprint served with `GET /v2/ui/recents`."""
    now = clock.now_dt()
    rows = await adb.open_summary(db)
    return lines_fingerprint(rows, user_id, now)


async def now_value(db, *, user_id: Optional[int], machine: Optional[str] = None) -> dict:
    """The open sessions of the user `user_id`, per machine: their activity, their
    cumulative counters, and the last hour (time worked and tokens).
    """
    now = clock.now_dt()
    rows = _own_ones(await adb.sessions_ouvertes(db), user_id, machine)
    ids = [r["id"] for r in rows]
    hour = await adb.sums_since(db, da.minute(now - HOUR_FORMAT), ids)
    # What is needed to say "working" (activite-pur.js, `travaille`): a turn in
    # progress, or a message written less than 3 min ago.
    messages = await cdb.latest_messages(db, ids)
    hosts: dict[str, list] = {}
    for r in rows:
        h = hour.get(r["id"])
        act = da.activity_view(r, now)
        s = {"id": r["id"], "code": r["code"], "role": r["role"], "agent": r["name"],
             "outil": r["agent_type"], "repo": r["repo"],
             "activite": act, "tokens": da.tokens_view(r),
             "en_tour": in_turn(act, r, now), "dernier_message_le": messages.get(r["id"]),
             "derniere_heure": None if h is None else
             {k: h.get(k) or 0 for k in ("travail_s", *da.TOKEN_FIELDS)}}
        pp = {k: v for k, v in (("activite", _why_not(r["capacites"], da.CAP_ACTIVITY)),
                                ("tokens", _why_not(r["capacites"], da.CAP_TOKENS))) if v}
        if pp:
            s["pourquoi_pas"] = pp
        hosts.setdefault(r["machine"], []).append(s)
    return {"now": clock.format_dt(now),
            "postes": [{"machine": m, "sessions": ss} for m, ss in hosts.items()]}


async def history(db, *, user_id: Optional[int], since_min: int, step_min: int,
                     machine: Optional[str] = None) -> dict:
    """The timeline of the last `depuis_min` minutes, in slices of `pas_min`: the
    sessions of the user that worked or consumed in it, open or ended since.
    """
    now = clock.now_dt()
    start = now - timedelta(minutes=since_min)
    lines = await adb.history(db, da.minute(start), step_min)
    sessions: dict[int, dict] = {}
    minutes: dict[int, list] = {}
    for r in _own_ones(lines, user_id, machine):
        sid = r["session_id"]
        if sid not in sessions:
            sessions[sid] = {"id": sid, "code": r["code"], "role": r["role"],
                             "agent": r["name"], "outil": r["agent_type"],
                             "machine": r["machine"], "terminee": r["ended_at"] is not None}
        minutes.setdefault(sid, []).append(r)
    out = []
    for sid, s in sessions.items():
        s["tranches"] = da.slices(minutes[sid], start, now, step_min)
        out.append(s)
    return {"now": clock.format_dt(now), "debut": da.minute(start), "pas_min": step_min,
            "sessions": out}


async def purger(db) -> int:
    """The per-minute table keeps `GARDE_MINUTES_J` days."""
    limit_value = clock.now_dt() - timedelta(days=da.MINUTES_KEPT_DAYS)
    return await adb.purger(db, da.minute(limit_value))
