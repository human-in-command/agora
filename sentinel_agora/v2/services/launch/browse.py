"""The folder browser. See `services/lancement/__init__.py` for the overview of
the package.
"""

import asyncio
from typing import Optional

from ... import clock
from ...actor import Actor
from ...db import actions as adb
from ...domain.action import CANCELLED, REQUESTED, OPEN_STATES, never_taken, reussie
from ...domain import launch as dl
from ...errors import AgoraError
from ._common import offers, owner_of, check_machine


async def parcourir(db, config, caller_actor: Actor, data: dict,
                    attente_s: float = dl.BROWSE_WAIT_S, not_s: float = 0.2, *,
                    user_id: Optional[int] = None) -> dict:
    """List the subfolders of a folder of the machine (under its roots), to spawn
    a session in a chosen folder. An `agora/host.fs.browse` action (traced,
    without a thread) that the machine service takes at its next wait (at most
    one second); we wait for its result at most `attente_s`. Empty `chemin`:
    the roots. `relire`: the machine also re-reads its repositories (discovery
    on demand) and declares them again. Only on a machine of the caller's owner
    (someone else's: 404, no action created).
    """
    from ..availability import launch_guard   # prepares a spawn
    await launch_guard(db, caller_actor)
    machine, outil = (data.get("machine") or "").strip(), (data.get("outil") or "").strip()
    proprietaire = await owner_of(db, caller_actor, user_id)
    await check_machine(db, proprietaire, machine)
    offer = next((o for o in await offers(db, proprietaire)
                  if o.machine == machine and o.outil == outil), None)
    chemin = (data.get("chemin") or "").strip()
    try:
        if not config.actions.actif:
            raise dl.Refusal("actions_coupees", "the master actions switch "
                                              "(actions.actif) is off", 409)
        if chemin:
            chemin = dl.check_folder(offer, chemin)
        elif offer is None or not offer.parcourir:
            dl.check_folder(offer, "")
    except dl.Refusal as r:
        raise AgoraError(r.statut, r.code, why=f"Browse refused: {r.why_text}.",
                         what_to_do="See machines: agora machines.") from None
    kind = caller_actor.kind if caller_actor.kind in ("agent", "humain", "operateur") else "operateur"
    aid = await adb.create_action(
        db, dl.TYPE_BROWSE, cible_session=None, cible_installation=offer.installation_id,
        demandeur_kind=kind, demandeur_agent=caller_actor.agent_id,
        demandeur_session=caller_actor.session_id, demandeur_handle=caller_actor.handle,
        fil_origine=None, parent_action=None, profondeur=1, etat=REQUESTED,
        parametres={"machine": machine, "outil": outil, "chemin": chemin or None,
                    "relire": bool(data.get("relire"))}, resultat=None, now=clock.now())
    fin = asyncio.get_event_loop().time() + attente_s
    a = await adb.action(db, aid)
    while a.etat in OPEN_STATES and asyncio.get_event_loop().time() < fin:
        await asyncio.sleep(not_s)
        a = await adb.action(db, aid)
    if never_taken(a.etat):
        # Nobody took it: cancel it, so that a machine coming back does not
        # list a folder nobody is waiting for.
        await adb.finish_action(db, aid, CANCELLED,
                                  {"detail": "the host did not respond in time"},
                                  clock.now(), (REQUESTED,))
    if a.etat in OPEN_STATES:
        raise AgoraError(504, "poste_lent",
                         why=f"The host service on {machine} did not return the listing within "
                             f"{attente_s:.0f} s.", what_to_do="Retry.", id=aid)
    r = a.resultat or {}
    if not reussie(a.etat):
        raise AgoraError(422, "parcours_refuse",
                         why=f"Host refused: {r.get('detail') or r.get('statut')}.",
                         what_to_do="Choose a folder under an allowed root.", id=aid)
    return {"action_id": aid, "machine": machine, "outil": outil,
            "racines": list(offer.racines),
            **{k: r.get(k) for k in ("chemin", "parent", "racine", "entrees", "tronque",
                                     "a_approuver", "depot")}}
