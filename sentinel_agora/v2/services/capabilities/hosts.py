"""The Machines view: machines -> connector, machine capabilities, inventory,
installations -> open sessions, accounts and quotas. Split out of
`services/capabilities.py`.
"""

from __future__ import annotations

from typing import Iterable, Mapping, Optional

from ... import clock
from ...db import capabilities as cdb
from ...domain import capabilities as dc
from ...domain import model_descriptions as dm
from ...domain import integration as di
from ...domain import launch as dl
from ...domain import ownership
from ...domain import pulse as pulse_rules
from .accounts import main_of, account_view
from .effective import levels, account_by_host, session_view_of
from .inventory import (ABSENT, DETECTED, host_repositories, chosen_state,
                         inventory_by_choice, choice_table)
from .vocabulary import vocabulary_value


def _connector(m: dict, installations: list[dict], now, alive_s: float) -> Optional[dict]:
    """A machine's connector, if it has declared: its version, when, and whether
    it is waiting for its actions (alive). Pure.
    """
    decl = m.get("capacites")
    if not isinstance(decl, dict):
        return None
    seen_ids = [i["mesure_le"] for i in installations if i.get("mesure_le")]
    seen = max(seen_ids) if seen_ids else None
    co = decl.get("connecteur") or {}
    return {"version": co.get("version"), "empreinte": co.get("empreinte"),
            "contrat": decl.get("contrat"), "declare_le": decl.get("declare_le"), "vu_le": seen,
            "vivant": bool(seen) and (now - clock.parse(seen)).total_seconds() <= alive_s}


def to_confirm(inventaire: Optional[Mapping], machine_accounts: Iterable[Mapping],
                machine: str, absent_ones: Iterable[str] = ()) -> int:
    """What awaits the user on a machine: installed tools (still declared: not
    `absents`), roots and accounts still "to confirm" (without a choice). Pure.
    """
    inv_ = inventaire if isinstance(inventaire, Mapping) else {}
    absent_ones = set(absent_ones)
    n = sum(1 for o in inv_.get("outils") or []
            if o.get("etat") == DETECTED and o.get("installe") and o.get("outil") not in absent_ones)
    n += sum(1 for r in inv_.get("racines") or [] if r.get("etat") == DETECTED)
    for c in machine_accounts:
        p = ((c.get("capacites") or {}).get("postes") or {}).get(machine)
        if isinstance(p, Mapping) and (p.get("etat") or DETECTED) == DETECTED:
            n += 1
    return n


def repositories_to_tick(depots: Iterable[Mapping]) -> int:
    """The repositories of a machine that are not approved (neither ticked nor
    under a trusted root), among those its tools declare. Separate from
    `a_confirmer`: a machine often has dozens of repositories. An ignored
    repository no longer counts. Pure.
    """
    return sum(1 for d in depots
               if d.get("declare") and not d.get("coche") and not d.get("ignore"))


def missing_repositories(depots: Iterable[Mapping]) -> int:
    """The ticked repositories of a machine that its last discovery no longer
    declares. Pure.
    """
    return sum(1 for d in depots if d.get("manquant"))


def order_tools(poste: dict) -> None:
    """The installations and tools of a machine's inventory carry `famille`,
    `niveau`, `deprecie`, and follow the order of `domain/integration.cle`. An
    inventory tool without an installation has level 0. Modifies `poste` in
    place. Pure.
    """
    poste["installations"] = di.sort_rows(poste["installations"], lambda i: i["outil"],
                                      lambda i: i["niveau"])
    inv = poste.get("inventaire")
    if not isinstance(inv, dict) or not isinstance(inv.get("outils"), list):
        return
    levels_ = {i["outil"]: i["niveau"] for i in poste["installations"]}
    outils = [{**o, **di.fields(o.get("outil"), levels_.get(o.get("outil"), 0))}
              for o in inv["outils"]]
    poste["inventaire"] = {**inv, "outils": di.sort_rows(outils, lambda o: o.get("outil"),
                                                     lambda o: o["niveau"])}


async def hosts(db, config, *, user_id: Optional[int]) -> dict:
    """Machines -> connector, machine capabilities, inventory (states: the owner's
    choices), installations -> open sessions, with the effective capabilities
    of each session; the global accounts and their quotas, and what awaits the
    user on each machine (`a_confirmer`). Only the machines (hence their
    installations and sessions) and tool accounts of the user `user_id`
    (`domain/propriete`). Each installation carries `modele_agora`, Agora's
    default for its tool if it is in its catalog (the rule of the "Spawn"
    offer), otherwise None.
    """
    voc = vocabulary_value()
    inst, acct, mach = await levels(db)
    # The computation of a session's capabilities reads all the machines
    # (`niveaux`); the view only shows theirs.
    my_machines = ownership.their_own(user_id, mach.values())
    my_accounts = {c["id"]: c for c in ownership.their_own(user_id, acct.values())}
    quotas = await cdb.quotas(db)
    alias = await cdb.alias(db)
    choice = choice_table(await cdb.choice(db))
    ignored_rows = await cdb.ignored_repository_rows(db)
    now, window = clock.now_dt(), config.pulse.window_s
    by_machine: dict[int, dict] = {}
    for m in my_machines:
        decl = m.get("capacites") if isinstance(m.get("capacites"), dict) else None
        installations = [i for i in inst.values() if i["machine_id"] == m["id"]]
        by_machine[m["id"]] = {
            "machine": m["name"], "kind": m["kind"],
            "systeme": m.get("systeme"),
            # The connector, what it declares about the machine.
            "connecteur": _connector(m, installations, now, float(config.actions.poste_vivant_s)),
            "capacites": dc.declared_states(voc, dc.Declaration.from_json(decl), "machine"),
            "racines": (decl or {}).get("racines") or [],
            # The inventory states are the owner's choices.
            "inventaire": inventory_by_choice((decl or {}).get("inventaire"),
                                                      choice.get(m["id"])),
            "installations": [], "sessions": []}
    for i in inst.values():
        poste = by_machine.get(i["machine_id"])
        if poste is not None:
            d = dict(i["capacites"] or {})
            mods = dm.without_removed(dl.models_declared(d.get("modeles") or []))
            if "modeles" in d:
                d["modeles"] = mods
            poste["installations"].append({
                "id": i["id"], "outil": i["outil"], "version": i["version"],
                "etat": d.get("etat") if d.get("etat") == ABSENT else chosen_state(
                    choice.get(i["machine_id"]), "outil", i["outil"]),
                "compte_id": i["compte_id"], "mesure_le": i["mesure_le"],
                "capacites": dc.declared_states(voc, dc.Declaration.from_json(d),
                                               "installation"),
                "declaration": d,
                # The model that starts without `--modele`, if it is Agora's;
                # None: the tool's (`defaut` of the catalog). The catalog
                # normalized again, like `dl.offres`.
                "modele_agora": dl.model_agora(
                    i["outil"], config.actions.modeles_par_defaut, mods),
                "descriptions_modeles": dm.for_catalog(mods),
                **di.fields(i["outil"], di.niveau(d))})
    from .. import network_view   # deferred import (vue_reseau imports this package)
    open_rows = [r for r in await cdb.sessions_ouvertes(db) if r.machine_id in by_machine]
    # The repository's color box, that of the Network view; null without a
    # repository or a user.
    colors = await network_view._color_slots(db, {r.repo for r in open_rows}, user_id=user_id)
    # The repository's free color, which overrides the box.
    libres = await network_view.free_colors(db, user_id=user_id) if open_rows else {}
    for r in open_rows:
        poste = by_machine[r.machine_id]
        inactive = config.sessions.inactive_after_min(r.agent_type)
        compte = acct.get(r.compte_id) or account_by_host(acct, r.machine, r.agent_type,
                                                          proprietaire=r.proprietaire)
        # `pulse_rules.session_state` stays generic (Mapping): bridge through
        # `vars()`, not a reimplementation of the Mapping protocol on
        # `Session`.
        poste["sessions"].append({
            **session_view_of(r, inst, acct, mach),
            "role": r.role, "repo": r.repo, "adapter": r.adapter,
            "color_slot": colors.get(r.repo), "color_hex": libres.get(r.repo),
            "name": r.name, "machine": r.machine,
            "state": pulse_rules.session_state(now, vars(r), window, inactive),
            "presence": r.presence, "presence_note": r.presence_note,
            "presence_at": r.presence_at, "started_at": r.started_at,
            # "Paused" is one of the four states shown.
            "push_paused_at": r.push_paused_at,
            "last_seen_at": r.last_seen_at,
            "compte_id": compte["id"] if compte else r.compte_id,
            "shell": r.shell,
        })
    # The accounts each machine consumes (excluded ones included: the user can
    # restore them). An account seen by several machines is only shown under
    # its primary machine; the others do not multiply it (neither a row nor "to
    # confirm").
    for c in my_accounts.values():
        principale = main_of(c.get("capacites") or {})
        for m in ((c.get("capacites") or {}).get("postes") or {}):
            if principale and m != principale:
                continue
            for poste in by_machine.values():
                if poste["machine"] == m:
                    poste.setdefault("comptes", []).append(c["id"])
    # The repositories and their box (tools that set trust).
    for mid, poste in by_machine.items():
        poste["depots"] = host_repositories([i for i in inst.values() if i["machine_id"] == mid],
                                          choice.get(mid), ignored_rows.get(mid, ()))
        poste["depots_a_cocher"] = repositories_to_tick(poste["depots"])
        poste["depots_manquants"] = missing_repositories(poste["depots"])
    for poste in by_machine.values():
        order_tools(poste)
        poste.setdefault("comptes", [])
        poste["a_confirmer"] = to_confirm(
            poste["inventaire"], [acct[i] for i in poste["comptes"]], poste["machine"],
            [i["outil"] for i in poste["installations"] if i["etat"] == ABSENT])
    manual_ids = await cdb.manual_only_account_ids(db)
    return {
        "vocabulaire_version": voc.version,
        "now": clock.format_dt(now),
        "postes": sorted(by_machine.values(), key=lambda p: p["machine"]),
        "comptes": [account_view(c, quotas, alias, manual_only=(c["id"] in manual_ids))
                    for c in my_accounts.values()],
    }
