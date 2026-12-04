"""The sweeper: orphaned actions. See `services/lancement/__init__.py` for the
overview of the package.
"""

from ... import clock
from ...db import actions as adb
from ...db import capabilities as cdb
from ...domain.action import FAILED
from ...domain import launch as dl
from ._common import line, nom_session


async def expire_orphans(db, config) -> list[int]:
    """Marks as failed the open spawns and ends that nobody will return any more
    (`domain/lancement.expiration`): reason in the result, system line in the
    origin thread. Called by the sweeper; idempotent (the update is conditional
    on the state read).
    """
    now_dt = clock.now_dt()
    alive = float(config.actions.poste_vivant_s)
    out = []
    for a in await adb.open_with_machine(db, dl.TYPES):
        seen = a.poste_vu_le
        raison = dl.expiry(etat=a.etat, demande_le=clock.parse(a.demande_le),
                               poste_vu_le=clock.parse(seen) if seen else None, now=now_dt,
                               poste_vivant_s=alive, machine=a.machine or "")
        if raison is None:
            continue
        resultat = {**(a.resultat or {}), "statut": "expire", "detail": raison[:500],
                    "expiree": True, "etat_avant": a.etat}
        if not await adb.finish_action(db, a.id, FAILED, resultat, clock.now(),
                                         (a.etat,)):
            continue                # returned or taken meanwhile: the machine is authoritative
        out.append(a.id)
        # A handoff follows its spawn or the end of its former session
        # (deferred import: services.relais imports this package).
        from .. import handoffs as handoff_svc
        if a.type == dl.TYPE_LAUNCH:
            await line(db, a.fil_origine, "lancement_echec",
                       {"action": a.id, "raison": raison}, None)
            await handoff_svc.launch_failed(db, a.id, raison)
        elif a.type == dl.TYPE_EFFORT:
            # The machine never returned the change: the request line retracts
            # itself (same event, waking nobody).
            from .effort import lines_failure
            await lines_failure(db, a, raison)
        else:
            await handoff_svc.end_echouee(db, a.id)
            row = await cdb.session(db, a.cible_session) if a.cible_session else None
            if row:
                nom = nom_session(row)
            elif a.cible_session is None and (a.parametres or {}).get("lancement"):
                nom = dl.name_launch(a.parametres["lancement"])
            else:
                nom = f"n° {a.cible_session}"
            await line(db, a.fil_origine, "fin_echec",
                       {"session": nom, "raison": raison, "action": a.id}, None)
    return out
