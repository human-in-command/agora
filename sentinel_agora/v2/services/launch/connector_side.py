"""The machine service: tool declaration, long-poll of actions, their result (step
2 of the path). See `services/lancement/__init__.py` for the overview of the
package.

`rendre` calls `services.thread_actions.fin_de_sessions` when a session end succeeds: a
DEFERRED import (inside the function, not at the top of the file), kept since
this module was first written and not removed by this split. The reason is a
really circular dependency between two services, not the organization in one
file or a package: `services/fils/composition.py` imports THIS package at the
top (`from .. import ... lancement ...`) to call `lancer` from an invitation
that triggers a spawn; THIS module needs, in the other direction,
`fils.fin_de_sessions` to remove from threads a session the machine has just
terminated. A top-level import on both sides would block at load time (one of
the two packages would not exist yet). Removing it would require moving
`fin_de_sessions` (or an equivalent primitive) under both services: a logic
change, outside the scope of a split by files with no behavior change.
"""

import asyncio
from typing import Awaitable, Callable, Optional

from ... import shutdown, clock
from ...db import actions as adb
from ...db import capabilities as cdb
from ...db import identities
from ...db import threads as tdb
from ...domain.action import Action, FAILED, IN_PROGRESS, reussie
from ...domain.thread_row import Thread
from ...domain import capabilities as dc
from ...domain import launch as dl
from ...domain import gaps as of
from ...domain import stale as dp
from ...errors import AgoraError
from .. import capabilities as capsvc
from ._common import action_view, line, nom_session, where_text
from .after import attach_action


async def declare_host(db, machine_id: int, data: dict) -> list[dict]:
    """The connector declares the tools of its machine: for each, its version, its
    state in the inventory (`detecte`, `confirme`), its installation-scope
    capabilities computed by introspection (`presentes`: spawn, terminate,
    list; `absentes` with the reason), its allowed `depots`, the `permission`
    of its sessions and its catalog of `modeles` (identifiers in the tool's
    dialect, normalized in the capabilities JSON), its `perimes` (the files of
    the old Agora it reads) and its `ecarts` (what the tool says differently
    from Agora). Replaces the previous declaration. Unknown capability or
    another scope: 422, nothing is written.
    """
    voc = capsvc.vocabulary_value()
    now = clock.now()
    to_set = []
    for i, o in enumerate(data.get("installations") or []):
        try:
            d = dc.read_declaration(voc, {**o, "contrat": data.get("contrat")},
                                    ("installation",), now)
        except dc.InvalidDeclaration as e:
            raise AgoraError(
                422, e.code, why=f"Declaration of tool {o.get('outil')} refused: {e}.",
                what_to_do="Only declare installation-scope capabilities from the vocabulary "
                           "for a tool (GET /v2/capacites). Nothing was written.",
                fields=[{"name": f"installations[{i}].{p['champ']}", "problem": p["probleme"]}
                        for p in e.problemes]) from None
        names, detail = dl.declared_repositories(o.get("depots") or [])
        decl = {**d.to_json(), "outil": o["outil"], "etat": o.get("etat"),
                "depots": names, "depots_detail": detail,
                # The tool's model catalog, kept in the capabilities JSON (no
                # additional column).
                "modeles": dl.models_declared(o.get("modeles") or []),
                # The files of the old Agora that the tool reads, likewise (the
                # welcome sheet shows them).
                "perimes": dp.declarations(o.get("perimes") or []),
                # What the tool says differently from Agora, likewise (adapter
                # texts, the welcome sheet shows them).
                "ecarts": of.declarations(o.get("ecarts") or []),
                "permission": o.get("permission")}
        to_set.append((o, decl))
    out = []
    for o, decl in to_set:
        iid = await cdb.put_installation(db, machine_id, o["outil"], o.get("version"),
                                           decl, now)
        out.append({"id": iid, **decl})
    return out


async def attendre(db, machine_id: int, wait_s: float, interval: float = 1.0,
                   is_disconnected: Optional[Callable[[], Awaitable[bool]]] = None
                   ) -> list[dict]:
    """Long-poll of the machine service: the `demandee` actions that target it,
    taken (`en_cours`) before being returned; [] after `attendre_s`.

    `est_deconnecte` (provided by the route, never imported here: a plain
    callback, no dependency on starlette/fastapi) says whether the client of
    THIS call has already closed the connection. An action is never taken for a
    departed client: checked before each take, and one last time just before
    handing back: if the client disappeared between the take and the send, the
    taken actions become `demandee` again rather than being lost to a response
    nobody will read.
    """
    fin = asyncio.get_event_loop().time() + max(0.0, wait_s)
    while True:
        if is_disconnected is not None and await is_disconnected():
            return []
        await cdb.host_seen(db, machine_id, clock.now())
        taken_rows = []
        for a in await adb.actions_for_machine(db, machine_id, dl.TYPES):
            if is_disconnected is not None and await is_disconnected():
                break
            if await adb.take_action(db, a.id):
                taken_rows.append((a.id, await _for_host(db, a)))
        if taken_rows:
            if is_disconnected is not None and await is_disconnected():
                for action_id, _ in taken_rows:
                    await adb.return_to_requested(db, action_id)
                return []
            return [p for _, p in taken_rows]
        if asyncio.get_event_loop().time() >= fin:
            return []
        if await shutdown.attendre(interval):  # service shutdown
            return []


def subject_of(t: Optional[Thread]) -> str:
    """The subject of the origin thread, for the prompt sent to the machine: empty
    if the thread is gone (`t` is a `Fil`, no longer a dict; attribute access,
    not `.get`).
    """
    return (t.subject if t else None) or ""


async def _for_host(db, a: Action) -> dict:
    """What the machine receives: the type (the capability), and complete
    parameters: for a spawn, the first message (`consigne`), the name, the
    origin thread (`fil`) and the brief message (`brief_msg`, absent without
    brief or thread).
    """
    p = dict(a.parametres or {})
    if a.type == dl.TYPE_LAUNCH:
        # The origin thread, where the connector resends a cut brief
        # (cursor-agent: "agora lire <thread>"); None for a handoff.
        p.setdefault("fil", a.fil_origine)
        if p.get("relais") is not None:
            # The successor of a handoff: its prompt carries the handoff, its
            # threads and what is expected of it.
            from .. import handoffs as handoff_svc
            p["consigne"] = await handoff_svc.consigne(db, a)
            p["nom"] = dl.nom_session(p.get("role", ""), a.id)
            return {"id": a.id, "type": a.type, "parametres": p}
        t = await tdb.get(db, a.fil_origine) if a.fil_origine else None
        # The prompt only carries the brief, and points to the message where it
        # is posted in the thread (`brief_msg`, set by `lancer._ecrire` and
        # already in the parameters: the connector uses it too).
        p["consigne"] = dl.consigne(thread_ident=a.fil_origine, sujet=subject_of(t),
                                    requester=a.signataire, brief=p.get("brief", ""),
                                    brief_message=p.get("brief_msg"))
        p["nom"] = dl.nom_session(p.get("role", ""), a.id)
    return {"id": a.id, "type": a.type, "parametres": p}


def _action_unknown(action_id: int) -> AgoraError:
    """The 404 `inconnu` of `rendre`: the action does not exist, or targets
    another machine: a single body.
    """
    return AgoraError(404, "inconnu", why=f"Unknown action {action_id}.",
                      what_to_do="Only report results for an action taken via GET "
                                 "/v2/poste/actions.", id=action_id)


async def release(db, machine_id: int, action_id: int, data: dict) -> dict:
    a = await adb.action(db, action_id)
    if a is None or a.type not in dl.TYPES:
        raise _action_unknown(action_id)
    inst = await cdb.installation(db, a.cible_installation) if a.cible_installation else None
    if inst is None or inst["machine_id"] != machine_id:
        # The same 404 as an action that does not exist.
        raise _action_unknown(action_id)
    statut = data.get("statut") or "echoue"
    etat = dl.state_result(statut)
    resultat = {"statut": statut, "detail": (data.get("detail") or "")[:500],
                **{k: v for k, v in (data.get("donnees") or {}).items()
                   if k in ("session_key", "job", "pid", "nom", "url", "via")}}
    if a.type == dl.TYPE_BROWSE:
        # The listing, bounded and filtered on the roots that the connector
        # declares for its machine (a machine capability).
        decl_m = next((m.get("capacites") for m in await cdb.machines(db)
                       if m["id"] == machine_id), None) or {}
        racines = dl.roots_declarees(decl_m.get("racines") or [])
        resultat.update(dl.browse_result(data.get("donnees") or {}, racines))
    # An action the sweeper marked as failed (silent machine, timeout) can
    # still receive its real result if it arrives late: it is authoritative.
    late = a.etat == FAILED and bool((a.resultat or {}).get("expiree"))
    depuis = (FAILED,) if late else (IN_PROGRESS,)
    if late:
        resultat["apres_expiration"] = True
    # A session attached at its declaration (`action`) is already attached in
    # the result; the machine's return does not erase it.
    if not await adb.finish_action(db, action_id, etat, resultat, clock.now(), depuis,
                                  garder=("session_id",)):
        raise AgoraError(409, "deja_fermee", why=f"Action {action_id} is not in progress "
                                                 f"({a.etat}).", what_to_do="Nothing to do.",
                         id=action_id, etat=a.etat)
    p = a.parametres or {}
    if a.type == dl.TYPE_BROWSE:
        pass                        # no thread: the interface is waiting for the result
    elif a.type == dl.TYPE_LAUNCH:
        if reussie(etat):
            await line(db, a.fil_origine, "lancement_fait",
                       {"machine": inst["machine"], "outil": p.get("outil"), "ou": where_text(p),
                        "action": action_id}, None)
            # The session may already have declared itself: bring it in
            # (nothing if it was brought in at its declaration).
            key = resultat.get("session_key")
            if key:
                sid = await identities.open_session_by_key(db, key, machine_id)
                if sid is not None:
                    await attach_action(db, await adb.action(db, action_id), sid)
        else:
            await line(db, a.fil_origine, "lancement_echec",
                       {"action": action_id, "machine": inst["machine"],
                        "raison": resultat["detail"] or statut}, None)
            # The successor of a handoff did not start: abort.
            from .. import handoffs as handoff_svc
            await handoff_svc.launch_failed(db, action_id, resultat["detail"] or statut)
    else:
        if a.type == dl.TYPE_EFFORT:
            # The thread line already states the change (request); a refusal or
            # failure of the machine (engine, turn in flight) retracts it.
            if not reussie(etat):
                from .effort import lines_failure
                await lines_failure(db, a, resultat["detail"] or statut)
            return action_view(await adb.action(db, action_id))
        sid = a.cible_session
        if sid is None:
            # Stop of a never-declared spawn: no session to close, only the
            # thread line.
            nom = dl.name_launch(p.get("lancement"))
            if reussie(etat):
                await line(db, a.fil_origine, "fin_faite", {"session": nom, "action": action_id}, None)
            else:
                await line(db, a.fil_origine, "fin_echec",
                            {"session": nom, "raison": resultat["detail"] or statut,
                             "action": action_id}, None)
            return action_view(await adb.action(db, action_id))
        row = await cdb.session(db, sid)
        if reussie(etat):
            await identities.detach(db, sid, clock.now())
            # "fin_faite" before the removal from the thread: the logical order
            # is end requested, then terminated, then left; deferred import,
            # cycle between services.thread_actions and services.lancement (see the
            # header note of this file).
            await line(db, a.fil_origine, "fin_faite",
                       {"session": nom_session(row), "action": action_id}, None)
            from .. import thread_actions as threads_svc
            await threads_svc.end_of_sessions(db, [sid])
        else:
            await line(db, a.fil_origine, "fin_echec",
                       {"session": nom_session(row), "raison": resultat["detail"] or statut,
                        "action": action_id}, None)
            # The former session of a handoff could not be stopped: it is
            # marked "relayee" (handed off).
            from .. import handoffs as handoff_svc
            await handoff_svc.end_echouee(db, action_id)
    return action_view(await adb.action(db, action_id))


async def machine_folders(db, machine_id: int) -> list[str]:
    """The folders where sessions have already run on this machine
    (`sessions.cwd`, any agent, any tool), most recent first. The machine
    service draws from them a source for its repository discovery.
    """
    return await cdb.session_folders(db, machine_id)
