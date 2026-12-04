"""Answer a pending permission from Agora.

The rules are pure (`domain/permission_request.py`), the write in
`db/permission_request.py`; this service plugs them in:

- **the connector declares** the request (`PUT /v2/poste/permissions`, machine
  token, a session of ITS machine, capability `agora/session.permission.answer`
  declared present);
- **the human answers** from "For You" (`POST /v2/ui/permissions/{id}/reponse`,
  the interface only, the session's owner);
- **the connector takes the answer** by a long wait (`GET
  /v2/poste/permissions/{demande_id}/reponse`) and hands it to the tool;
- **the request closes** without an answer from Agora: withdrawn by the
  connector (the terminal answered, the hook deadline), exit from the dialog
  seen in the activity, past deadline or ended session (sweeper).

All behind the switch `actions.reponse_permission`, off by default. Each
request and each answer goes to the audit log.
"""

from __future__ import annotations

import time
from typing import Awaitable, Callable, Optional

from .. import shutdown, clock
from ..db import actions as adb
from ..db import capabilities as cdb
from ..db import identities
from ..db import permission_request as pdb
from ..domain import activity as da
from ..domain import metrics as dm
from ..domain import permission_request as dpd
from ..domain import ownership
from ..errors import AgoraError

TYPE = dpd.TYPE
CAPABILITY = "agora/session.permission.answer"
WAIT_MAX_S = 25.0
STEP_S = 0.5


def truncated() -> AgoraError:
    return AgoraError(
        403, "reponse_permission_coupee",
        why="Answering permissions from Agora is disabled "
            "(`actions.reponse_permission` in agora.yaml).",
        what_to_do="Answer in the session's terminal.")


def _unknown(ref) -> AgoraError:
    return AgoraError(404, "inconnu", why=f"No permission request {ref}.",
                      what_to_do="Reload \"For You\".", resource="permission")


# -- the connector
# ----------------------------------------------------------------------

async def declare(db, *, enabled: bool, machine_id: int, machine: str,
                   user_id: Optional[int], body: dict) -> dict:
    """Sets the request of a session of the machine. Replayed (same `demande_id`,
    same input), it returns the already set request.
    """
    if not enabled:
        raise truncated()
    sid = body["session_id"]
    session = (await cdb.sessions(db, [sid])).get(sid)
    refus = dm.sort_upload({"session_id": sid}, vars(session) if session else None,
                           machine_id, (), proprietaire=user_id)
    if refus is not None:
        status_value = {"inconnue": 404, "autre_machine": 403, "session_terminee": 409}.get(refus["code"], 409)
        raise AgoraError(status_value, refus["code"], why=refus["raison"],
                         what_to_do="A permission request can only be declared for an open "
                                    "session on your own machine.")
    if da.capability_declared(session.capacites, CAPABILITY) is None:
        raise AgoraError(409, "capacite_non_declaree",
                         why=f"Capability `{CAPABILITY}` is not declared present for "
                             f"session {sid}.",
                         what_to_do="Declare it (PUT /v2/poste/sessions/mesures) before posting "
                                    "a request.")
    now = clock.now_dt()
    d = dpd.read_request(body, now)
    row, created = await pdb.create(db, d, machine_id=machine_id, machine=machine,
                                 handle=identities.handle(session.name, session.machine),
                                 proprietaire=session.proprietaire, now=clock.format_dt(now))
    p = row["parametres"]
    if not created and (row["cible_session"] != sid or p.get("entree_sha256") != d.entree_sha256):
        raise AgoraError(409, "demande_differente",
                         why=f"`{d.demande_id}` is already used for another request.",
                         what_to_do="Use a fresh `demande_id` per request.")
    return {"id": row["id"], "demande_id": d.demande_id, "creee": created,
            "etat": dpd.state_of(row["etat"], row["resultat"]), "expire_le": p.get("expire_le")}


def _closing(row: dict, by: str) -> dict:
    return {"action": "permission.fermee", "actor_kind": "service", "pour": row["proprietaire"],
            "session_id": row["cible_session"],
            "details": {"demande_id": row["parametres"].get("demande_id"), "par": by}}


async def _close(db, row: dict, etat: str, by: str) -> bool:
    now = clock.now()
    return await pdb.close_all(db, row["id"], etat, {"par": by, "le": now}, now,
                            audit=_closing(row, by))


async def withdraw(db, *, machine_id: int, demande_id: str, raison: str) -> dict:
    """The connector withdraws its request: the terminal answered
    (`repondue_ailleurs`), its hook's deadline (`expiree`), or it no longer
    wants it (`retiree`). An already closed request stays as it is.
    """
    if raison not in dpd.WITHDRAWAL_REASONS:
        raise AgoraError(422, "champ_invalide", why=f"Unknown reason {raison!r}.",
                         what_to_do=f"One of: {', '.join(dpd.WITHDRAWAL_REASONS)}.")
    row = await pdb.by_request_id(db, machine_id, demande_id)
    if row is None:
        raise _unknown(demande_id)
    if row["etat"] == "demandee":
        await _close(db, row, raison, "poste")
        row = await pdb.by_id(db, row["id"])
    return {"demande_id": demande_id, "etat": dpd.state_of(row["etat"], row["resultat"])}


def answer_view(row: dict) -> dict:
    """What the connector receives: the state, and the human's decision only if it
    came through Agora.
    """
    etat = dpd.state_of(row["etat"], row["resultat"])
    p, r = row["parametres"], row["resultat"] or {}
    out = {"demande_id": p.get("demande_id"), "etat": etat,
           "entree_sha256": p.get("entree_sha256"), "expire_le": p.get("expire_le")}
    if etat in (dpd.ALLOWED_STATE, dpd.DENIED_STATE):
        out["decision"] = r.get("decision")
        if r.get("motif"):
            out["motif"] = r["motif"]
    return out


async def wait_answer(db, *, machine_id: int, demande_id: str, wait_s: float,
                           is_disconnected: Optional[Callable[[], Awaitable[bool]]] = None) -> dict:
    """Long wait: the answer as soon as it exists, otherwise `etat: ouverte` after
    `attendre_s` (25 s at most). A due request, or one whose session has ended,
    closes here too (the connector learns it).
    """
    row = await pdb.by_request_id(db, machine_id, demande_id)
    if row is None:
        raise _unknown(demande_id)
    end_time = time.monotonic() + max(0.0, min(wait_s, WAIT_MAX_S))
    while True:
        if row["etat"] == "demandee":
            if row["session_ended_at"] is not None:
                await _close(db, row, dpd.WITHDRAWN_STATE, "agora")
            elif dpd.expiree(row["parametres"].get("expire_le"), clock.now_dt()):
                await _close(db, row, dpd.EXPIRED_STATE, "agora")
            row = await pdb.by_id(db, row["id"])
        if row["etat"] != "demandee":
            seen = answer_view(row)
            if "decision" in seen:
                await pdb.mark_delivered(db, row["id"], clock.now())
            return seen
        if is_disconnected is not None and await is_disconnected():
            return answer_view(row)
        if time.monotonic() >= end_time or await shutdown.attendre(STEP_S):
            return answer_view(row)
        row = await pdb.by_id(db, row["id"])


# -- the human
# -------------------------------------------------------------------------------

async def answer(db, action_id: int, *, enabled: bool, user_id: Optional[int], by: str,
                   ip: str, decision: str, motif: Optional[str], entree_sha256: str) -> dict:
    """The human's answer, from the interface (the route keeps the origin: the
    cookie, never a token). Guards of § 6: switched off, not theirs (the same
    404 as nonexistent), already closed, session ended, due, option absent,
    input changed, input cut. An answer refused for one of these reasons also
    goes to the journal.
    """
    if not enabled:
        raise truncated()
    row = await pdb.by_id(db, action_id)
    if row is None or not ownership.owns(user_id, row["proprietaire"]):
        raise _unknown(action_id)
    now_dt = clock.now_dt()
    now = clock.format_dt(now_dt)
    p = row["parametres"]
    motif = dpd.clean_reason(motif) if decision == dpd.DENY else None
    details = {"decision": decision, "ip": ip, "demande_id": p.get("demande_id"),
               "session_id": row["cible_session"], "outil": p.get("outil"),
               "commande": p.get("commande"), "entree_sha256_vue": entree_sha256,
               "entree_sha256": p.get("entree_sha256")}
    refus = dpd.answer_refusal(action_state=row["etat"], resultat=row["resultat"], parametres=p,
                              session_ended=row["session_ended_at"] is not None,
                              decision=decision, entree_sha256=entree_sha256, now=now_dt)
    if refus is not None:
        async with db.transaction() as con:
            await pdb.journaliser(con, now, "permission.reponse_refusee", actor_kind="user",
                                  actor_user_id=user_id, for_whom=user_id,
                                  session_id=row["cible_session"], object_id=action_id,
                                  details={**details, "refus": refus.body["error"]})
        if refus.body["error"] == "expiree" and row["etat"] == "demandee":
            await _close(db, row, dpd.EXPIRED_STATE, "agora")
        raise refus
    etat = dpd.ALLOWED_STATE if decision == dpd.ALLOW else dpd.DENIED_STATE
    resultat = {"decision": decision, "par": by, "le": now, "ip": ip}
    if motif:
        resultat["motif"] = motif
    ok = await pdb.close_all(db, action_id, etat, resultat, now, audit={
        "action": "permission.reponse", "actor_kind": "user", "actor_user_id": user_id,
        "pour": user_id, "session_id": row["cible_session"],
        "details": {**details, "motif": motif}})
    if not ok:  # another answer got in between the read and the write
        row = await pdb.by_id(db, action_id)
        e = dpd.state_of(row["etat"], row["resultat"])
        raise AgoraError(409, "deja_fermee", why=f"This request is no longer waiting for an answer ({e}).",
                         what_to_do="Nothing to do: the first answer wins.", etat=e)
    return {"id": action_id, "etat": etat, "decision": decision}


# -- "For You", activity, sweeper
# ----------------------------------------------------

def seen_card(a) -> dict:
    """A "For You" card. `a`: an `Action` of `actions_ouvertes`."""
    p = a.parametres or {}
    return {"id": a.id, "type": TYPE, "session_id": a.cible_session,
            "handle": identities.handle(a.name, a.machine), "agent_type": a.agent_type,
            "session_code": a.session_code, "session_role": a.session_role,
            "machine": a.machine, "depuis": p.get("depuis"), "expire_le": p.get("expire_le"),
            "outil": p.get("outil"), "commande": p.get("commande"),
            "commande_coupee": bool(p.get("commande_coupee")),
            "entree": p.get("entree"), "entree_coupee": bool(p.get("entree_coupee")),
            "entree_sha256": p.get("entree_sha256"), "options": p.get("options") or [],
            "consigne": dpd.instruction(a.agent_type), "demande_le": a.demande_le}


async def pour_toi(db, *, user_id: Optional[int], enabled: bool) -> list[dict]:
    """The open requests of the user's sessions, still within their deadline,
    oldest first. Switched off: none.
    """
    if not enabled:
        return []
    now = clock.now_dt()
    out = [seen_card(a) for a in ownership.their_own(user_id, await adb.open_actions(db, TYPE))
           if a.session_ended_at is None
           and not dpd.expiree((a.parametres or {}).get("expire_le"), now)]
    return sorted(out, key=lambda c: c["depuis"] or "")


async def after_activity(db, session_id: int, act: Optional[da.Activity]) -> list[int]:
    """The activity says the session left the dialog after the request was born:
    the terminal answered (`repondue_ailleurs`).
    """
    if act is None:
        return []
    closed_ones = []
    for row in await pdb.open_of_session(db, session_id):
        if dpd.closed_by_activity(act.etat, act.depuis, row["parametres"].get("depuis")):
            if await _close(db, row, dpd.ANSWERED_ELSEWHERE, "activite"):
                closed_ones.append(row["id"])
    return closed_ones


async def sweep(db) -> list[int]:
    """The sweeper closes the due requests (`expiree`) and those whose session has
    ended (`retiree`). Idempotent.
    """
    closed_ones = []
    for row in await pdb.to_sweep(db, clock.now()):
        etat = dpd.WITHDRAWN_STATE if row["session_ended_at"] is not None else dpd.EXPIRED_STATE
        if await _close(db, row, etat, "balayeur"):
            closed_ones.append(row["id"])
    return closed_ones
