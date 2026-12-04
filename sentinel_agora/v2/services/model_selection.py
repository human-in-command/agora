"""Server-side arbitration: the pressure on the subscriptions (their measured
quotas + the in-flight load of the already open sessions) and the arbiter's
recommendation per intelligence level.

The decision lives in `domain/arbitrage_modeles.py` (pure, tested); here we
read the database (the owner's accounts, quotas and open sessions) and return
the view.
"""

from __future__ import annotations

from datetime import timedelta
import json
from typing import Optional

from .. import clock
from ..db.capabilities.accounts import (
    account_rows as read_accounts,
    manual_only_account_ids as read_manual_only_ids,
    quotas as read_quotas,
    open_sessions_for_arbitration,
    pending_spawns_for_arbitration,
)
from ..domain import capabilities as dc
from ..domain import credit_failover as dbc
from ..domain import model_selection as arb
from ..domain import model_descriptions as cat
from ..domain import launch as dl
from ..domain import tools as do

# Single source in `domain/model_selection.py`.
PREFIXES_OF_PROVIDER = arb.PREFIXES_OF_PROVIDER
PROVIDER_OF_TOOL: dict[str, str] = do.table("fournisseur")

LEVELS = (10, 20, 30, 40, arb.RESERVED_RANK)


async def _load_by_bucket(db, proprietaire: int, now_dt
                          ) -> tuple[dict[str, tuple[int, int]], dict[tuple[str, str], tuple[int, int]]]:
    """Counts active and warm open sessions plus pending spawns both per
    provider and per `(provider, scope)` bucket. Dormant sessions count 0."""
    rows = await open_sessions_for_arbitration(db, proprietaire)
    by_provider: dict[str, list[int]] = {}
    by_scope: dict[tuple[str, str], list[int]] = {}
    for r in rows or ():
        cap_raw = r.get("capacites")
        if isinstance(cap_raw, str):
            try:
                cap = json.loads(cap_raw)
            except ValueError:
                cap = None
        else:
            cap = cap_raw
        outil = dl.tool_of_session(cap, r.get("agent_type"))
        prov = PROVIDER_OF_TOOL.get(outil or "")
        if not prov:
            continue
        state_vol = arb.classify_in_flight_session(
            en_tour=bool(r.get("en_tour")),
            activity_state=r.get("activite_etat"),
            started_at=r.get("started_at"),
            last_message_at=r.get("dernier_message_le"),
            now=now_dt,
        )
        idx = 0 if state_vol == "active" else (1 if state_vol == "repos" else -1)
        if idx < 0:
            continue
        by_provider.setdefault(prov, [0, 0])[idx] += 1
        for sc in arb.scopes_for_model(outil, r.get("modele"), prov):
            by_scope.setdefault((prov, sc), [0, 0])[idx] += 1

    since_spawns = clock.format_dt(now_dt - timedelta(seconds=arb.ACTIVE_BIRTH_WINDOW_S))
    for sp in (await pending_spawns_for_arbitration(db, proprietaire, since_spawns)) or ():
        outil = str(sp.get("outil") or "").strip()
        prov = PROVIDER_OF_TOOL.get(outil)
        if not prov:
            continue
        by_provider.setdefault(prov, [0, 0])[0] += 1
        for sc in arb.scopes_for_model(outil, sp.get("modele"), prov):
            by_scope.setdefault((prov, sc), [0, 0])[0] += 1
    return (
        {p: (v[0], v[1]) for p, v in by_provider.items()},
        {k: (v[0], v[1]) for k, v in by_scope.items()},
    )


async def vue(db, proprietaire: Optional[int]) -> dict:
    """The pressure on the owner's accounts (and per quota scope) and, per
    catalog level, the arbiter's recommendation (tool, model, account,
    pressure, explanation). Empty without a database, account, or quota."""
    empty_one = {"comptes": [], "niveaux": {}}
    if db is None or proprietaire is None:
        return empty_one
    tous = await read_accounts(db)
    account_rows = {c["provider"]: c for c in tous if c.get("proprietaire") == proprietaire}
    if not account_rows:
        return empty_one
    by_account: dict[int, list[dict]] = {}
    for q in await read_quotas(db):
        by_account.setdefault(q["compte_id"], []).append(q)
    if not any(by_account.get(c["id"]) for c in account_rows.values()):
        return empty_one

    now_dt = clock.now_dt()
    charges_prov, charges_scope = await _load_by_bucket(db, proprietaire, now_dt)
    manual_ids = await read_manual_only_ids(db)
    manual_providers = frozenset(p for p, c in account_rows.items() if c["id"] in manual_ids)

    a = arb.Arbiter(manuel_seulement=manual_providers)
    arbiters: dict[str, arb.Account] = {}
    for p, c in account_rows.items():
        rows_c = by_account.get(c["id"], [])
        by_sc: dict[str, list[dict]] = {}
        for q in rows_c:
            sc = dc.normalize_scope(q.get("scope"))
            by_sc.setdefault(sc, []).append(q)
        scopes_map: dict[str, arb.Account] = {}
        for sc, sc_rows in by_sc.items():
            act, rep = charges_scope.get((p, sc), (0, 0))
            scopes_map[sc] = arb.Account(
                p,
                {q["fenetre"]: q["utilisation"] for q in sc_rows},
                remises={q["fenetre"]: q.get("remise_le") for q in sc_rows},
                sessions_actives=act,
                sessions_repos=rep,
                now=now_dt,
            )
        p_act, p_rep = charges_prov.get(p, (0, 0))
        arbiters[p] = arb.Account(
            p, {}, scopes=scopes_map,
            sessions_actives=p_act, sessions_repos=p_rep, now=now_dt,
        )

    seen_ids = []
    for p, c in account_rows.items():
        acc = arbiters[p]
        portees_view = {
            sc: {
                "pression": round(sub.pressure(), 1),
                "sature": sub.is_saturated(),
                "sessions_actives": sub.sessions_actives,
                "sessions_repos": sub.sessions_repos,
            }
            for sc, sub in sorted(acc.scopes.items())
        }
        seen_ids.append({
            "provider": p,
            "libelle": c["libelle"],
            "fenetres": by_account.get(c["id"], []),
            "pression": round(acc.pressure(), 1),
            "sature": acc.is_saturated(),
            "secours": p in a.secours,
            "manuel_seulement": p in manual_providers,
            "sessions_actives": charges_prov.get(p, (0, 0))[0],
            "sessions_repos": charges_prov.get(p, (0, 0))[1],
            "portees": portees_view,
        })

    modeles: list[arb.AvailableModel] = []
    for p in account_rows:
        for outil, prefixes, auto_launch in arb.candidate_specs(p):
            if not auto_launch or not prefixes:
                continue
            entries = cat.for_catalog(
                [{"id": cle} for cle in cat.all_keys() if cle.startswith(prefixes)])
            for cle, welcome_sheet in entries.items():
                modeles.append(arb.AvailableModel(
                    cle, welcome_sheet.get("rang"), p,
                    outil=outil,
                    portees=arb.scopes_for_model(outil, cle, p),
                ))

    # The models a new launch keeps away from (at their preventive threshold):
    # the view then recommends what the launch will really take.
    preventifs = dbc.models_at_threshold(seen_ids, modeles, now_dt)

    levels = {}
    for rang in LEVELS:
        choisi = a.choose(modeles, arbiters, rang, preventifs=preventifs)
        if choisi:
            m, p = choisi
            sature = a._is_saturated_model(m, arbiters)
            entree = {
                "role": arb.LEVELS_ROLES.get(rang, str(rang)),
                "modele": m.id, "compte": m.compte,
                "outil": m.outil or arb.DEFAULT_TOOL_OF_PROVIDER.get(m.compte, ""),
                "pression": round(p, 1),
                "sature": sature,
                "explication": a.explanation(modeles, arbiters, rang, preventifs=preventifs),
            }
            if sature:
                rep = a.fold(modeles, arbiters, rang, preventifs=preventifs)
                if rep is not None:
                    rm, rp = rep
                    entree["repli"] = {
                        "modele": rm.id, "compte": rm.compte,
                        "outil": rm.outil or arb.DEFAULT_TOOL_OF_PROVIDER.get(rm.compte, ""),
                        "rang": rm.rang,
                        "role": arb.role_of_rank(rm.rang),
                        "pression": round(rp, 1),
                    }
            levels[rang] = entree
    return {"comptes": seen_ids, "niveaux": levels}


def explanation_of_view(arbitration_view: Optional[dict], model_id: Optional[str],
                        rang: Optional[int] = None) -> Optional[str]:
    """Arbitration trace for the rank of `modele_id`, or for the requested
    `rang` when the choice served another level than the model's own, read
    from an already computed view (at choice time, without a new query). Pure.
    """
    if rang is None:
        welcome_sheet = cat.describe_model(model_id)
        rang = welcome_sheet.get("rang") if welcome_sheet else None
    if rang not in LEVELS or not isinstance(arbitration_view, dict):
        return None
    entree = (arbitration_view.get("niveaux") or {}).get(rang)
    return entree.get("explication") if entree else None


async def explanation_for_model(db, proprietaire: Optional[int],
                                  model_id: Optional[str]) -> Optional[str]:
    """Arbitration trace for the rank of `modele_id` (posted on the handoff line
    in the thread). None if the model is unknown or without measured quotas.
    """
    welcome_sheet = cat.describe_model(model_id)
    rang = welcome_sheet.get("rang") if welcome_sheet else None
    if rang not in LEVELS:
        return None
    return explanation_of_view(await vue(db, proprietaire), model_id)
