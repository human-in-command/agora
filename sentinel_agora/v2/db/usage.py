"""The consumption of sessions: what the per-minute table really counted during
the window, per session, with what is needed to name it, its spawner and the
thread of its spawn. Read-only, nothing is written here; the computation and
the assembled view live in `services/consommation.py`.
"""

from __future__ import annotations

import json

from . import communs

# The spawn action (domain/integration.py keeps its weight): its result carries
# the id of the born session, its requester the spawner, `fil_origine` the
# thread the spawn started from.
SPAWN = "agora/host.session.spawn"


async def consumed(db, minute_min: str) -> list[dict]:
    """The sessions that consumed since `minute_min` (open ones included, even at
    zero), each row carrying its tokens of the window: input, output and cache,
    the per-minute measurement being the only one that follows real time (the
    cumulative counter of `sessions` ages with the session). Sessions of
    another owner come out here: the service filters.
    """
    rows = await db.fetchall(
        "SELECT s.id, s.code, s.role, s.started_at, s.ended_at, s.model AS modele, s.adapter, "
        "s.cwd, a.name AS agent, a.repo, a.agent_type, m.name AS machine, "
        f"{communs.PROPRIETAIRE_AGENT} AS proprietaire, "
        "SUM(am.input + am.output + am.cache_read + am.cache_write) AS jetons, "
        # The four apart: cache reads are read separately from the rest, and
        # the API price of each differs
        "SUM(am.input) AS entree, SUM(am.output) AS sortie, "
        "SUM(am.cache_read) AS cache_lu, SUM(am.cache_write) AS cache_ecrit, "
        "SUM(am.requests) AS requetes "
        f"FROM sessions s {communs.JOINT_AGENT_DE_SESSION} "
        "LEFT JOIN activity_minutes am ON am.session_id = s.id AND am.minute >= ? "
        # open, or something counted in the window: the rest has nothing to say
        # about past consumption
        "WHERE s.ended_at IS NULL OR am.session_id IS NOT NULL "
        "GROUP BY s.id", (minute_min,))
    return [dict(r) for r in rows]


async def launches(db) -> dict[int, dict]:
    """For each session spawned by an action: `{lanceur, fil}`: who requested the
    spawn and from which thread. Self-spawned sessions or those born otherwise
    are not there: the service calls them "auto". A single read, the JSON
    result of each action carries the session id.
    """
    rows = await db.fetchall(
        "SELECT result AS resultat, requester_handle AS demandeur_handle, origin_thread AS fil_origine FROM actions "
        "WHERE type = ? AND result IS NOT NULL", (SPAWN,))
    out: dict[int, dict] = {}
    for r in rows:
        try:
            sid = json.loads(r["resultat"]).get("session_id")
        except (ValueError, AttributeError):
            continue
        if isinstance(sid, int):
            out[sid] = {"lanceur": (r["demandeur_handle"] or "?").split("@")[0],
                        "fil": r["fil_origine"]}
    return out


async def thread_subjects(db, ids: list[int]) -> dict[int, str]:
    """The subject of the given threads (the view's link leads to the thread, it
    needs its name).
    """
    ids = sorted(set(i for i in ids if i is not None))
    if not ids:
        return {}
    rows = await db.fetchall(
        f"SELECT id, subject FROM threads WHERE id IN ({','.join('?' * len(ids))})", ids)
    return {r["id"]: r["subject"] for r in rows}
