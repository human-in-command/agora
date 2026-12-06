"""The helpers shared by several files of this package: the window and the switch
of actions (configuration), the offers of the live machines, the typed system
line, a target's name and an action's view. See
`services/lancement/__init__.py` for the overview of the package.
"""

from dataclasses import replace
from typing import Optional

from ... import clock, context
from ...actor import Actor, owner_of  # noqa: F401 (re-exported)
from ...db import capabilities as cdb
from ...db import identities, messages
from ...domain import capabilities as dc
from ...domain import events as ev
from ...domain import launch as dl
from ...domain.action import Action
from ...domain.session import Session
from ...errors import AgoraError


def fenetre() -> float:
    return float(context.current().actions.poste_vivant_s)


def actif() -> bool:
    return bool(context.current().actions.actif)


def refus(r: dl.Refusal, **extra) -> AgoraError:
    if r.code == "zdr_required":
        advice = ("Choose a ZDR-compliant tool, let Agora arbitrate automatically, or mark "
                  "this project as not requiring ZDR in the Machines screen.")
    else:
        advice = ("See machines that can spawn: agora machines; "
                  "safeguards: service README, \"Spawn a session\".")
    return AgoraError(r.statut, r.code, why=f"Spawn refused: {r.why_text}.",
                      what_to_do=advice, **extra)


async def offers_vivantes(db) -> list[dl.Offer]:
    """The offers of ALL the live machines. The folder browser is a capability of
    the MACHINE (`machines.capacites`, declared by its connector). Each offer
    of a tool that sets trust carries its ticked repositories that its
    discovery no longer declares.
    """
    machines = {m["id"]: m.get("capacites") for m in await cdb.machines(db)}
    installations = await cdb.installations(db)
    chosen: dict = {}
    for r in await cdb.choice(db):
        if r["genre"] == "depot":
            chosen.setdefault(r["machine_id"], {})[r["cle"]] = r["etat"]
    machine_of = {i["id"]: i["machine_id"] for i in installations}
    return [replace(o, manquants=dl.missing_repositories(
                o.depots_detail, chosen.get(machine_of.get(o.installation_id))))
            if o.outil in dc.TRUST_TOOLS else o
            for o in dl.offers(installations, clock.now_dt(), fenetre(),
                               lambda v: clock.parse(v) if v else None, machines)]


async def offers(db, user: Optional[int]) -> list[dl.Offer]:
    """The offers of the machines of `utilisateur` only: one only spawns on one's
    own machines.
    """
    return dl.offers_of(user, await offers_vivantes(db))


async def no_offer_reason(db, machine: str, outil: str,
                           proprietaire: Optional[int]) -> str:
    """Why `machine` (of `proprietaire`) does not spawn `outil`, for the refusal
    `pas_de_poste`.
    """
    inst = next((i for i in await cdb.installations(db)
                 if i["machine"] == machine and i["outil"] == outil
                 and i.get("proprietaire") == proprietaire), None)
    machines = {m["id"]: m.get("capacites") for m in await cdb.machines(db)}
    return dl.no_offer_reason(inst, clock.now_dt(), fenetre(),
                                lambda v: clock.parse(v) if v else None, machines,
                                machine=machine, outil=outil)


async def indisponibles(db, user: Optional[int], offers_: list) -> list[dict]:
    """The declared tools of the machines of `utilisateur` that do not spawn, with
    their reason (spawn panel).
    """
    machines = {m["id"]: m.get("capacites") for m in await cdb.machines(db)}
    return dl.indisponibles(user, await cdb.installations(db), offers_, clock.now_dt(),
                            fenetre(), lambda v: clock.parse(v) if v else None, machines)


def machine_unknown(machine: str) -> AgoraError:
    """A machine that does not belong to the caller is unknown (404, rule 9: no
    enumeration).
    """
    return AgoraError(404, "inconnu", why=f"Unknown machine {machine}.",
                      what_to_do="See your machines: agora machines.", resource="machine",
                      id=machine)


async def check_machine(db, user: Optional[int], machine: str) -> None:
    """404 if `machine` is not a machine of `utilisateur`."""
    if not dl.own_machine(user, await cdb.machines(db), machine):
        raise machine_unknown(machine)


async def choice_by_kind(db, machine_id: int,
                          cache: Optional[dict[int, dict]] = None) -> dict:
    """The inventory choices of `machine_id` grouped `{kind: {key: state}}`, with
    optional caching by `machine_id` for the duration of one action.
    """
    if cache is not None and machine_id in cache:
        return cache[machine_id]
    cm: dict = {}
    for r in await cdb.choice(db, machine_id):
        cm.setdefault(r["genre"], {})[r["cle"]] = r["etat"]
    if cache is not None:
        cache[machine_id] = cm
    return cm


async def repository_to_approve_offer(
    db, offer: dl.Offer, *, depot: str = "", dossier: str = "",
    installations: Optional[list[dict]] = None,
    choice_cache: Optional[dict[int, dict]] = None,
) -> Optional[dict]:
    """Checks whether the repository or folder targeted by `offre` still requires
    the human's approval (`dc.depot_a_approuver`). Returns the dict of the
    repository to approve, or `None` if it is approved.
    """
    toutes = installations if installations is not None else await cdb.installations(db)
    inst = next((i for i in toutes if i["id"] == offer.installation_id), None)
    if inst is None:
        return None
    cm = await choice_by_kind(db, inst["machine_id"], choice_cache)
    return dc.repository_to_approve(offer.outil, offer.depots_detail, depot, dossier, cm)


def where_text(p: dict, depot: Optional[str] = None) -> str:
    """"repository X" or "folder /path"."""
    if p.get("dossier"):
        return f"folder {p['dossier']}"
    return f"repository {depot or p.get('depot')}"


def nom_session(row: Session) -> str:
    """Delegates to `domain.capabilities.nom_cible`."""
    return dc.target_name(identities.handle(row.name, row.machine), row.code, row.role)


async def line(db, thread_id: Optional[int], event: str, data: dict,
                caller_actor: Optional[Actor]) -> None:
    """The typed system line of the thread (`event`, derived text)."""
    if thread_id is None:
        return
    async with db.transaction() as con:
        await insert_line(con, thread_id, event, data, caller_actor)


async def insert_line(con, thread_id: int, event: str, data: dict,
                        caller_actor: Optional[Actor]) -> None:
    """`ligne`, inside the caller's transaction (the `lancement` line is written
    with its action and the brief message).
    """
    await messages.insert_system(con, thread_id, ev.texte(event, data), clock.now(),
                                 caused_by_agent=caller_actor.agent_id if caller_actor else None,
                                 caused_by_session=caller_actor.session_id if caller_actor else None,
                                 event=event, event_data=data)


def action_view(a: Action) -> dict:
    """`Action` types the columns common to both generations of actions (the newer
    one here); the returned shape (spawn) does not change: see
    `domain/action.py` for the merge deferred to later. `a` is already an
    `Action`, returned by `db/actions.py` (no longer a dict to rebuild here).
    """
    act = a
    p, r = act.parametres or {}, act.resultat or {}
    return {"id": act.id, "type": act.type, "etat": act.etat,
            "demandeur": act.demandeur_handle, "demandeur_kind": act.demandeur_kind,
            "profondeur": act.profondeur, "fil": act.fil_origine,
            "machine": p.get("machine"), "outil": p.get("outil"), "depot": p.get("depot"),
            "dossier": p.get("dossier"),
            "role": p.get("role"), "session_id": r.get("session_id") or act.cible_session,
            # The message where the brief is posted in the thread.
            "brief_msg": p.get("brief_msg"),
            "detail": r.get("detail"), "url": r.get("url"),
            "demande_le": act.demande_le, "fini_le": act.fini_le}
