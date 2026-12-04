"""Local accounts (link, unlink) and quotas, pushed by the connector. Split out of
`services/capabilities.py`.
"""

from __future__ import annotations

import re
from datetime import timedelta
from typing import Optional

from ... import clock
from ...db import capabilities as cdb
from ...domain import capabilities as dc
from ...domain import guard
from ...domain import shared_reading as lp
from ...domain import ownership
from ...errors import AgoraError
from .inventory import EXCLUDED, RE_NOM, machine_choice, decided_by, chosen_state
from .vocabulary import vocabulary_value

# A stable account identifier given by the provider (never a token):
# `anthropic:<organization>:<account>`.
RE_IDENTIFIANT = re.compile(r"^[a-z][a-z0-9_-]{0,39}(:[A-Za-z0-9._-]{1,80}){1,4}$")

QUOTA = "agora/account.quota.read"
RELIABILITIES = ("officiel", "observe", "suppose")      # from the strongest to the weakest
# An account whose quota one machine cannot read stays "readable" if another
# machine measured it less than this long ago (two machines, one expired
# token).
HANDOFF_ERROR_S = 3600   # 60 min, like PERIME_S in the front end
# The machine that holds each account's read slot (the back-off after a 429 is
# kept in the database: `cdb.poser_recul`).
SLOTS = lp.Slots()
# The reason told to the connector for an account without identity.
UNREAD_IDENTITY = ("identité du compte non lue par le connecteur : aucun compte créé")


async def _attached(db, key_value: str, owner: int) -> bool:
    """Does the local key `cle` lead, through an alias set by the user, to an
    account (and not to a local account of its own)?
    """
    return (await cdb.account_of_key(db, key_value, owner) is not None
            and await cdb.own_local_account(db, key_value, owner) is None)


async def attach(db, op, source_id: int, target_id: int) -> dict:
    """The user says that a LOCAL account (without a provider identifier) is the
    same as another account of the same provider: it is linked to it (what its
    machine pushes will now go to the target; machines and windows merged, the
    freshest wins). Refusals: unknown account (404; also someone else's
    account: both belong to the user `op` acts for), account identified by its
    provider, different provider or itself (409).
    """
    every_one = {c["id"]: c for c in ownership.their_own(getattr(op, "user_id", None),
                                                    await cdb.account_rows(db))}
    src, dst = every_one.get(source_id), every_one.get(target_id)
    if src is None or dst is None:
        raise AgoraError(404, "inconnu", why="Unknown account.",
                         what_to_do="List accounts: GET /v2/postes.")
    if source_id == target_id or src["provider"] != dst["provider"]:
        raise AgoraError(409, "rattachement_impossible",
                         why="An account can only be attached to ANOTHER account from the same provider.",
                         what_to_do="Choose an account from the same provider.")
    if cdb.local_machine(src["cle"]) is None:
        raise AgoraError(409, "compte_identifie",
                         why="This account is identified by its provider: it cannot be attached "
                             "(two different IDs mean two different accounts).",
                         what_to_do="Only attach a host-local account.")
    try:
        r = await cdb.attach(db, source_id, target_id, clock.now(), decided_by(op))
    except LookupError:
        raise AgoraError(404, "inconnu", why="Account disappeared in the meantime.",
                         what_to_do="Reload the Hosts view.") from None
    return {"compte_id": r["compte_id"], "machine": r["machine"], "rattache": True}


async def detach_session(db, op, account_id: int, machine: str) -> dict:
    """Undoes a link: the local account of `machine` becomes its own again
    (recreated at its next quota read). 404 if nothing was linked, or if the
    account does not belong to the user `op` acts for.
    """
    to_it = any(c["id"] == account_id for c in ownership.their_own(
        getattr(op, "user_id", None), await cdb.account_rows(db)))
    if not to_it or not await cdb.detach_session(db, account_id, machine):
        raise AgoraError(404, "inconnu",
                         why=f"No local account on {machine} is attached to account {account_id}.",
                         what_to_do="List accounts: GET /v2/postes.")
    return {"compte_id": account_id, "machine": machine, "detache": True}


async def set_manual_only(db, op, account_id: int, manual_only: bool) -> dict:
    """Marks or unmarks an account as manual-only (excluded from automatic
    arbitration, reachable only via explicit `--tool`). 404 if the account does
    not exist or does not belong to the user `op` acts for.
    """
    mine = any(c["id"] == account_id for c in ownership.their_own(
        getattr(op, "user_id", None), await cdb.account_rows(db)))
    if not mine:
        raise AgoraError(404, "inconnu", why="Unknown account.",
                         what_to_do="List accounts: GET /api/v3/machines.")
    state = "confirmed" if manual_only else "excluded"
    await cdb.set_account_choice(db, account_id, "manual_only", state, clock.now(), decided_by(op))
    return {"compte_id": account_id, "manuel_seulement": bool(manual_only)}


def reliability_min(*values: Optional[str]) -> str:
    """The weakest of the given reliabilities (the read may lower that of the
    implementation, an estimate, never raise it). Pure.
    """
    rangs = [RELIABILITIES.index(v) for v in values if v in RELIABILITIES]
    return RELIABILITIES[max(rangs)] if rangs else "suppose"


def reset_value(v) -> Optional[str]:
    """A reset date (ISO, with or without time zone) in Agora's format, or None if
    absent or unreadable. Pure.
    """
    if not isinstance(v, str) or not v.strip():
        return None
    try:
        return clock.format_dt(clock.parse(v))
    except ValueError:
        return None


def windows_to_set(cap: dc.Capability, machine: str, quotas: list[dict],
                     reliability_reading: Optional[str]) -> list[dict]:
    """The `quotas` rows of a collection: source = machine + means declared by the
    adapter, reliability = its own, lowered if the read says so. Pure.
    """
    reliab = reliability_min(cap.fiabilite, reliability_reading)
    source = f"{machine} : {cap.via or 'agora'}"[:200]
    return [{"scope": dc.normalize_scope(q.get("scope")), "fenetre": q["fenetre"],
             "utilisation": q["utilisation"], "remise_le": reset_value(q.get("remise_le")),
             "source": source, "fiabilite": reliab}
            for q in quotas]


async def declare_accounts(db, config, machine_id: int, machine: str, items: list[dict]) -> dict:
    """The connector pushes what it read from the machine's accounts: its
    account-scope capabilities (present, absent), the STABLE identifier of the
    account when the provider gives one (never a token), figures and reasons.
    Badly named provider or tool, capability outside the vocabulary: 422,
    nothing is written. Secret guard on free texts.
    """
    voc = vocabulary_value()
    problemes, decls = [], []
    for i, it in enumerate(items):
        if not RE_NOM.match(it["provider"]):
            problemes.append({"name": f"comptes[{i}].provider",
                              "problem": "nom de fournisseur : minuscules, chiffres, - et _"})
        for o in it.get("outils") or []:
            if not RE_NOM.match(o):
                problemes.append({"name": f"comptes[{i}].outils",
                                  "problem": f"nom d'outil illisible : {o!r}"})
        for j, q in enumerate(it.get("quotas") or []):
            sc = dc.normalize_scope(q.get("scope"))
            if sc and not dc.RE_QUOTA_SCOPE.match(sc):
                problemes.append({"name": f"comptes[{i}].quotas[{j}].scope",
                                  "problem": "quota scope must use lowercase letters, digits, . _ -"})
        ident = it.get("identifiant")
        if ident is not None and not RE_IDENTIFIANT.match(ident):
            problemes.append({"name": f"comptes[{i}].identifiant",
                              "problem": "identifiant stable du fournisseur attendu "
                                         "(<fournisseur>:<id>…), jamais un jeton"})
        elif ident is not None and cdb.refused_identifier(it["provider"], ident):
            # It starts with its provider, and does not take the shape of a
            # local account (`<f>:machine:<poste>`, set by Agora).
            problemes.append({"name": f"comptes[{i}].identifiant",
                              "problem": cdb.refused_identifier(it["provider"], ident)})
        try:
            decls.append(dc.read_declaration(
                voc, {"presentes": it.get("presentes") or {}, "absentes": it.get("absentes") or {},
                      "contrat": it.get("contrat")}, ("compte",), clock.now()))
        except dc.InvalidDeclaration as e:
            decls.append(None)
            problemes += [{"name": f"comptes[{i}].{p['champ']}", "problem": p["probleme"]}
                          for p in e.problemes]
    if problemes:
        raise AgoraError(
            422, "comptes_refuses",
            why="Some accounts are malformed (provider, tool, identifier, or capability).",
            what_to_do="Only push simple names, the stable provider identifier, and "
                       "account-scoped capabilities from the vocabulary (GET /v2/capacites). "
                       "Nothing was written.",
            fields=problemes)
    texts = {}
    for i, it in enumerate(items):
        for k in ("libelle", "plan", "erreur", "provider_libelle"):
            if isinstance(it.get(k), str):
                texts[f"comptes[{i}].{k}"] = it[k]
    guard.guard_text(texts, machine, f"poste {machine}")
    now = clock.now()
    out = []
    # The key of each account (stable identifier, otherwise local to the
    # machine) and the owner's choice for THIS machine; an excluded account is
    # not written (a connector lagging behind a choice would still have read
    # it).
    choice_m = await machine_choice(db, machine_id)
    # The machine's accounts are those of the owner of ITS machine (designated
    # by its id, never by its name).
    owner = await cdb.machine_owner(db, machine_id)
    pushed_ones = set()
    for it, decl in zip(items, decls):
        key_value = cdb.account_key(it["provider"], it.get("identifiant"), machine)
        if not it.get("identifiant") and not await _attached(db, key_value, owner):
            # Without the account's identity (an older connector still pushing
            # `<f>:machine:<poste>`), no account is created or fed, except the
            # local account the user linked to a real account (its alias leads
            # there). Its view on the old local account goes away with
            # `nettoyer_postes`.
            out.append({"provider": it["provider"], "libelle": it["libelle"], "quotas": [],
                        "erreur": None, "ignore": UNREAD_IDENTITY})
            continue
        pushed_ones.add(key_value)
        state = chosen_state(choice_m, "compte", key_value)
        if state == EXCLUDED:
            out.append({"provider": it["provider"], "libelle": it["libelle"], "quotas": [],
                        "erreur": None, "ignore": "compte exclu par le propriétaire pour ce poste"})
            continue
        cap = decl.presentes.get(QUOTA)
        error = it.get("erreur")
        # The machine did not read, Agora told it to (`prochaine_lecture`):
        # neither error nor window, the latest measurements stay.
        deferred = bool(it.get("differe")) and cap is not None
        if cap is None:
            error = decl.absentes.get(QUOTA) or error or "le connecteur ne déclare pas la lecture des quotas"
        quotas = [] if error or cap is None or deferred else windows_to_set(
            cap, machine, it.get("quotas") or [], it.get("fiabilite"))
        if error is None and not quotas and not deferred:
            error = "aucune fenêtre lue"
        presentes = {k: c.vue() for k, c in decl.presentes.items()}
        absentes = dict(decl.absentes)
        if deferred:
            presentes[QUOTA] = cap.vue()
        elif error is None:
            presentes[QUOTA] = {**cap.vue(), "fiabilite": quotas[0]["fiabilite"]}
        else:
            recent_one = await cdb.latest_metric(
                db, await cdb.account_of_key(db, key_value, owner))
            if cap is not None and recent_one and \
                    (clock.now_dt() - clock.parse(recent_one)).total_seconds() < HANDOFF_ERROR_S:
                presentes[QUOTA] = cap.vue()        # another machine still reads it
            else:
                presentes.pop(QUOTA, None)
                absentes[QUOTA] = error
        cid = await cdb.put_account(
            db, key_value, it["provider"], it["libelle"], it["type"], machine,
            list(it.get("outils") or []), it.get("plan"), error, presentes, absentes, quotas,
            now, extra={"contrat": decl.contrat, "identifiant": it.get("identifiant"),
                        "provider_libelle": it.get("provider_libelle")},
            state=state, owner=owner,
            # A deferred read does not erase the error of the machine's last
            # read; without it, between two 429s, the header lost the cause and
            # only showed the struck-out measurement.
            keep_error=deferred)
        if it.get("identifiant"):
            # The local account of THIS machine at this provider, from before
            # the provider identified it: this is the same account. It is
            # merged into it (machines, windows, links of the user), without
            # keeping its key.
            local_key_loc = cdb.local_key(it["provider"], machine)
            local = await cdb.own_local_account(db, local_key_loc, owner)
            if local is not None and local != cid:
                by = "Agora (compte identifié par son fournisseur)"
                try:
                    await cdb.attach(db, local, cid, now, by, alias=False)
                except LookupError:
                    pass
                # What the user had chosen for the local account holds for this
                # one.
                await cdb.carry_choice(db, machine_id, "compte", local_key_loc, key_value, now, by)
        # The back-off shared after a 429, and when to read again; kept in the
        # database, and only one machine receives the slot.
        now_dt = clock.now_dt()
        backoff = await cdb.account_backoff(db, cid)
        if error == lp.REASON_429:
            backoff = lp.after_429(backoff, now_dt)
            await cdb.put_backoff(db, cid, backoff)
        elif quotas and backoff is not None:
            backoff = None
            await cdb.put_backoff(db, cid, None)
        main_one, hosts = await cdb.account_main(db, cid)
        if main_one and main_one != machine:
            # Only the primary machine reads the quota; another waits for it to
            # stop declaring the account (it would take over).
            following_one = dc.main_end(hosts, main_one)
        else:
            if not deferred:
                SLOTS.free_up(cid)       # its read is done (measurement or error)
            latest = await cdb.latest_metric(db, cid)
            u_5h = next((float(q["utilisation"]) for q in quotas
                         if q.get("fenetre") == "5h"
                         and isinstance(q.get("utilisation"), (int, float))), None)
            if u_5h is None:
                u_5h = await cdb.account_usage_5h(db, cid)
            allowed = lp.next_reading(clock.parse(latest) if latest else None,
                                           lp.end_backoff(backoff), it["provider"],
                                           usage_5h=u_5h)
            following_one = SLOTS.next_one(cid, machine, allowed, now_dt,
                                           request=deferred and bool(it.get("demande")))
        out.append({"provider": it["provider"], "libelle": it["libelle"], "compte_id": cid,
                    "etat": state,
                    "prochaine_lecture": clock.format_dt(following_one) if following_one else None,
                    "quotas": [{k: q[k] for k in ("scope", "fenetre", "utilisation", "remise_le",
                                                  "fiabilite")} for q in quotas],
                    "erreur": error})
    # The connector pushes ALL the accounts of its machine: those it no longer
    # reads lose their view (except an account excluded by the user, to be
    # restored).
    kept_ones = {k for k, v in (choice_m.get("compte") or {}).items() if v == "exclu"}
    await cdb.clean_hosts(db, machine, pushed_ones, kept_ones, owner)
    # As soon as a critical window is received (>= preventive threshold 90 %),
    # alert the threads at the wall and trigger the automatic cross-tool
    # switch; below the threshold (nominal case), short-circuit immediately
    # without reading the quota and session tables again on the machine's HTTP
    # call.
    if owner is not None and _pushed_critical_quotas(out):
        from .. import credit_failover
        await credit_failover.after_quotas(db, owner)
    return {"machine": machine, "mesure_le": now, "comptes": out}


def _pushed_critical_quotas(rendered_accounts: list[dict]) -> bool:
    """True if at least one freshly pushed window can trigger a credit switch:
    from the dynamic `5h` floor (`68 %`) on a `5h` window, or from
    `SEUIL_PREVENTIF` (`90 %`) on the other windows. Pure.
    """
    from ...domain import credit_failover as dbc
    for c in rendered_accounts:
        for q in (c.get("quotas") or ()):
            u = q.get("utilisation")
            if not isinstance(u, (int, float)):
                continue
            threshold = (dbc.PREVENTIVE_THRESHOLD_5H_FLOOR
                     if q.get("fenetre") == "5h" else dbc.PREVENTIVE_THRESHOLD)
            if float(u) >= threshold:
                return True
    return False


async def report_out_of_credit(db, machine_id: int, machine: str, *,
                                 provider: str, fenetre: str = "5h",
                                 scope: Optional[str] = None,
                                 reprise_le: Optional[str] = None,
                                 detail: Optional[str] = None,
                                 session_id: Optional[int] = None) -> dict:
    """A connector reports a 429 / exhausted plan live (`POST
    /api/v3/connector/out-of-credit`). Immediately sets the account's
    `(scope, window)` to 100 % then runs `credit_failover.after_quotas`.
    """
    if not RE_NOM.match(provider or ""):
        raise AgoraError(422, "champ_invalide",
                         why="provider: invalid provider name.",
                         what_to_do="Simple name (e.g. zai, anthropic, google).")
    fen = (fenetre or "5h").strip()[:30] or "5h"
    sc = dc.normalize_scope(scope)
    if sc and not dc.RE_QUOTA_SCOPE.match(sc):
        raise AgoraError(422, "champ_invalide",
                         why="scope: invalid quota scope.",
                         what_to_do="Lowercase letters, digits, . _ - (or empty).")
    if detail:
        guard.guard_text({"detail": detail[:200]}, machine, f"poste {machine}")
    owner = await cdb.machine_owner(db, machine_id)
    now = clock.now()
    rem = reset_value(reprise_le)
    source = f"{machine} : 429 en direct" + (f" ({detail[:80]})" if detail else "")
    cid = (await cdb.report_exhaustion(db, owner, provider, fen, rem, source[:200],
                                         machine, now, scope=sc)
           if owner is not None else None)
    toggle = None
    if owner is not None and cid is not None:
        from .. import credit_failover
        toggle = await credit_failover.after_quotas(
            db, owner, session_id=session_id, provider=provider)
    return {"ok": True, "compte_id": cid, "provider": provider, "scope": sc, "fenetre": fen,
            "remise_le": rem, "bascule": toggle}


def main_of(decl: dict) -> Optional[str]:
    """The primary machine of an account, if it still declares it (in its
    `postes`). Pure.
    """
    p = (decl or {}).get("principale")
    hosts = (decl or {}).get("postes")
    return p if isinstance(hosts, dict) and isinstance(hosts.get(p), dict) else None


def account_view(c: dict, quotas: list[dict], alias: Optional[list[dict]] = None,
                 *, manual_only: bool = False) -> dict:
    """An account as the machines view displays it: its windows (with `officiel`:
    the source's reliability says so; `machine`: the machine that measured it,
    the freshest winning), its readability (yes, or no and why), whether it is
    identified by its provider or local to a machine (`local_a`), the machines
    that consume it (state: the owner's choice for that machine), whether it is
    restricted to manual selection (`manuel_seulement`), and the local accounts
    the user linked to it. Neither its key nor the provider's identifier is
    shown. Pure (vocabulary aside).
    """
    decl = c.get("capacites") or {}
    absent = (decl.get("absentes") or {}).get(QUOTA)
    present = QUOTA in (decl.get("presentes") or {})
    hosts = decl.get("postes") if isinstance(decl.get("postes"), dict) else {}
    key_value = c.get("cle") or ""
    local_at = cdb.local_machine(key_value)
    attached_ones = [a for a in alias or [] if a.get("compte_id") == c["id"]]
    by_alias = {a["machine"] for a in attached_ones}
    return {
        "id": c["id"], "provider": c["provider"],
        "provider_libelle": decl.get("provider_libelle") or c["provider"],
        "libelle": c["libelle"], "type": c["type"], "cree_le": c["cree_le"],
        "plan": decl.get("plan"),
        "manuel_seulement": bool(manual_only),
        # The stable identifier is the account's key: the view only says that
        # it exists (neither token, nor email, nor identifier).
        "identifiant_stable": bool(key_value) and local_at is None and ":ancien:" not in key_value,
        "local_a": local_at,
        # The machine that reads its quota and under which the Machines screen
        # shows it (None: not set yet, older account).
        "principale": main_of(decl),
        "quota_lisible": {"etat": "oui" if present and not absent else "non",
                          "raison": absent or (None if present else "aucun poste ne le lit")},
        "postes": [{"machine": m, "outils": p.get("outils") or [], "vu_le": p.get("vu_le"),
                    "erreur": p.get("erreur"), "etat": p.get("etat") or "detecte",
                    "rattache": m in by_alias}
                   for m, p in sorted(hosts.items()) if isinstance(p, dict)],
        "rattaches": [{"machine": a["machine"], "pose_le": a["pose_le"],
                       "pose_par": a["pose_par"]} for a in attached_ones],
        "quotas": [{**{k: q[k] for k in q if k != "compte_id"},
                    "officiel": q["fiabilite"] == "officiel",
                    "unite": "montant" if q["fenetre"].startswith("solde") else "pourcent"}
                   for q in quotas if q["compte_id"] == c["id"]],
        "declaration": {k: v for k, v in decl.items() if k not in ("identifiant", "postes", "recul")},
    }


# -- the header quotas (those of the user) ---

# Precautionary cap for the history: the real need (2 h of 5 h window, four
# series) fits in a few hundred points; the database purge (7 days) bounds the
# whole table to ~20,000 rows.
HISTORY_MAX = 10000


async def _my_accounts(db, user_id: Optional[int]) -> list[dict]:
    return ownership.their_own(user_id, await cdb.account_rows(db))


async def quotas_of(db, user_id: Optional[int]) -> dict:
    """The user's tool accounts and their quota windows, for the header indicator:
    exactly the account view of "Machines" (`vue_compte`), without the machines
    or the sessions. Nothing is computed here: the last real measurement of
    each window and its time, nothing estimated. Someone else's plan is never
    there (glossary §4).
    """
    quotas = await cdb.quotas(db)
    manual_ids = await cdb.manual_only_account_ids(db)
    return {"now": clock.format_dt(clock.now_dt()),
            "comptes": [account_view(c, quotas, manual_only=(c["id"] in manual_ids))
                        for c in await _my_accounts(db, user_id)]}


async def history_of(db, user_id: Optional[int], since_min: int) -> dict:
    """The quota measurements received over the last `depuis_min` minutes for the
    user's accounts, a flat list `mesures` from oldest to newest,
    `HISTORIQUE_MAX` points at most (the bound applies before the limit). Each
    point is a measurement really received from the connector, nothing
    estimated.
    """
    now = clock.now_dt()
    since = clock.format_dt(now - timedelta(minutes=since_min))
    ids = [c["id"] for c in await _my_accounts(db, user_id)]
    return {"now": clock.format_dt(now), "depuis_min": since_min,
            "mesures": await cdb.history(db, since, HISTORY_MAX, account_rows=ids)}
