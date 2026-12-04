"""The inventory pushed by the connector, and the owner's choices: confirm,
exclude. Split out of `services/capabilities.py`.

Decision: no wizard; the connector DETECTS, the Machines view SHOWS, the user
CONFIRMS or EXCLUDES in one click. An element without a choice is "to confirm"
(`detecte`):
- tool: its sessions are served, but no action (spawn, terminate) until it is
  confirmed; excluded, it is neither served nor declared;
- root: only a confirmed root serves (discovery of the repositories under it,
  browser, spawning in a folder); excluded, nothing under it;
- account: read and shown "to confirm"; excluded, it is not read;
- repository: the approval box of a repository for the tools whose connector
  sets trust (`dc.OUTILS_CONFIANCE`): ticked (`confirme`), one spawns there and
  the connector grants it trust; otherwise (no choice, or `exclu`: unticked),
  refusal before any spawn.
The choice is kept here and goes back down to the connector (`configuration`);
it also bounds, right away, what the connector had declared (an action that is
no longer allowed is no longer offered, even before it redeclares).
"""

from __future__ import annotations

import hashlib
import json
import re
from typing import Callable, Iterable, Mapping, NamedTuple, Optional

from ... import clock
from ...domain import capabilities as dc
from ...domain import ownership
from ...domain import launch as dl
from ...domain import zdr
from ...domain.launch import PATH_MAX  # Single constant.
from ...db import capabilities as cdb
from ...db import ignored_repositories as ignored_db
from ...errors import AgoraError, champ_invalide
from .vocabulary import vocabulary_value

RE_NOM = re.compile(r"^[a-z][a-z0-9_-]{0,39}$")
INVENTORY_STATES = ("detecte", "confirme", "exclu")
DETECTED, CONFIRMED, EXCLUDED = INVENTORY_STATES
# `absent`: the tool is no longer declared by the connector (uninstalled): not
# a choice of the owner, but the same `etat` field (installations only:
# `borner_installation`, `marquer_installations_absentes`). Named here, next to
# `ETATS_INVENTAIRE`, for the callers outside this module that compared the
# literal by hand (`services/capabilities/postes.py`).
ABSENT = "absent"

TOOL_OPERATIONS = ("agora/host.session.spawn", "agora/session.terminate")
REASON_TO_CONFIRM = ("outil détecté sur ce poste, à confirmer par le propriétaire dans la vue "
                      "Postes d'Agora")
REASON_EXCLUDED = "outil exclu par le propriétaire dans la vue Postes d'Agora"
REASON_ABSENT = "outil absent de la dernière déclaration du connecteur"

# Who chose, for a choice sent back by the binary at installation time (the
# user in front of the machine's local page, or in text).
BY_INSTALLATION = "l'installation"
HOST_CHOICE_MAX = 500     # elements of one send (tools + roots + accounts + repositories)


def read_inventory(raw) -> tuple[Optional[dict], list[str]]:
    """The inventory pushed by the connector: tools, roots, accounts, each
    `detecte` | `confirme` | `exclu`. Informative: an unreadable element is set
    aside (returned), never refused. Pure.
    """
    if raw is None:
        return None, []
    if not isinstance(raw, dict):
        return None, ["inventaire : objet attendu"]
    discarded, out = [], {"outils": [], "racines": [], "comptes": []}
    for o in raw.get("outils") or []:
        if not isinstance(o, dict) or not RE_NOM.match(str(o.get("outil") or "")) \
                or o.get("etat") not in INVENTORY_STATES:
            discarded.append("inventaire.outils : element illisible")
            continue
        v = o.get("version")
        out["outils"].append({"outil": o["outil"], "etat": o["etat"],
                              "installe": bool(o.get("installe")),
                              "version": v if isinstance(v, str) and dc.RE_VERSION.match(v)
                              else None,
                              "source_version": str(o.get("source_version") or "")[:80] or None})
    for r in raw.get("racines") or []:
        if not isinstance(r, dict) or not isinstance(r.get("chemin"), str) \
                or not dl.absolute_path(r["chemin"]) or r.get("etat") not in INVENTORY_STATES:
            discarded.append("inventaire.racines : element illisible")
            continue
        out["racines"].append({"chemin": r["chemin"][:1024], "etat": r["etat"]})
    for c in raw.get("comptes") or []:
        if not isinstance(c, dict) or not RE_NOM.match(str(c.get("fournisseur") or "")) \
                or c.get("etat") not in INVENTORY_STATES:
            discarded.append("inventaire.comptes : element illisible")
            continue
        out["comptes"].append({"fournisseur": c["fournisseur"],
                               "libelle": str(c.get("libelle") or "")[:100] or None,
                               "etat": c["etat"],
                               "identifiant_stable": bool(c.get("identifiant_stable"))})
    return out, discarded


async def declare_machine(db, machine_id: int, data: dict) -> list[dict]:
    """What the connector declares about ITS machine: its machine-scope
    capabilities (present, absent), its contract and version, its roots, its
    inventory. Unknown capability or another scope: 422, nothing is written.
    Returns what was set aside (unreadable inventory).
    """
    voc = vocabulary_value()
    m = data.get("machine") or {}
    try:
        decl = dc.read_declaration(voc, {**m, "contrat": data.get("contrat")}, ("machine",),
                                   clock.now())
    except dc.InvalidDeclaration as e:
        raise AgoraError(
            422, e.code, why=f"Machine declaration refused: {e}.",
            what_to_do="Only declare machine-scoped capabilities from the vocabulary "
                       "(GET /v2/capacites). Nothing was written.",
            fields=[{"name": p["champ"], "problem": p["probleme"]} for p in e.problemes]
        ) from None
    inventory, discarded = read_inventory(data.get("inventaire"))
    co = data.get("connecteur") if isinstance(data.get("connecteur"), dict) else {}
    out = {**decl.to_json(),
           "connecteur": {"version": str(co.get("version") or "")[:20] or None,
                          "empreinte": str(co.get("empreinte") or "")[:20] or None},
           "racines": [r for r in (data.get("racines") or [])
                       if dl.absolute_path(r)][:20],
           "inventaire": inventory}
    await cdb.put_machine(db, machine_id, out)
    return [{"field": "inventaire", "why": e} for e in discarded]


def choice_table(rows: Iterable[Mapping]) -> dict:
    """The rows of `choix_inventaire` -> `{machine_id: {kind: {key: state}}}`.
    Pure.
    """
    out: dict = {}
    for r in rows or []:
        out.setdefault(r["machine_id"], {}).setdefault(r["genre"], {})[r["cle"]] = r["etat"]
    return out


def chosen_state(choice_of_machine: Optional[Mapping], kind: str, cle) -> str:
    """`confirme` or `exclu` if the user said so, otherwise `detecte` (to
    confirm). Pure.
    """
    v = ((choice_of_machine or {}).get(kind) or {}).get(cle)
    return v if v in cdb.CHOICE_STATES else "detecte"


def host_configuration(machine: str, choice_of_machine: Optional[Mapping]) -> dict:
    """What the connector reads back (`GET /v2/poste/configuration`): the user's
    choices for ITS machine, and a short `version` that changes with them (the
    long-poll of actions compares it to return right away). Pure.
    """
    c = choice_of_machine or {}
    out = {"machine": machine,
           "outils": dict(sorted((c.get("outil") or {}).items())),
           "racines": dict(sorted((c.get("racine") or {}).items())),
           "comptes": dict(sorted((c.get("compte") or {}).items())),
           # The repository boxes, by key (`dl.cle_depot`).
           "depots": dict(sorted((c.get("depot") or {}).items())),
           # B: the "trust new repositories" option, per root.
           "racines_confiance": dict(sorted((c.get("racine_confiance") or {}).items()))}
    out["version"] = hashlib.sha256(json.dumps(out, sort_keys=True, ensure_ascii=False)
                                    .encode()).hexdigest()[:12]
    return out


def approval_by_choice(decl: Optional[Mapping], tool: Optional[str],
                            choice_of_machine: Optional[Mapping]):
    """The declaration of a tool that sets trust (`dc.OUTILS_CONFIANCE`), every
    repository "to approve" unless its box is ticked: the box is authoritative,
    whatever the connector computed. Another tool, or nothing to bound: `decl`
    as is. Pure.
    """
    if tool not in dc.TRUST_TOOLS or not isinstance(decl, Mapping) \
            or not isinstance(decl.get("depots_detail"), list):
        return decl
    return {**decl, "depots_detail": [
        {**d, "a_approuver": not dc.repository_approval(dl.key_repository(d.get("chemin")),
                                                       choice_of_machine)[0]}
        if isinstance(d, Mapping) else d
        for d in decl["depots_detail"]]}


def _name_of(cle: str) -> str:
    return re.split(r"[\\/]", cle)[-1]


def host_repositories(installations: Iterable[Mapping], choice_of_machine: Optional[Mapping],
                    ignored_rows: Iterable[str] = ()) -> list[dict]:
    """The repositories of a machine and their box, for the Machines view: those
    declared by its tools that set trust (neither absent nor excluded),
    gathered by key (case-insensitive on Windows), plus those that have a box
    without being declared (`declare` false: it can still be unticked). Each
    one: `cle` (what the action sends back), `chemin` and `nom` (as declared),
    `outils`, `etat` (the box: `confirme`, `exclu`, `detecte`), `coche`
    (approved: the box or its root), `par_racine` (the trusted root that
    approves it without an action, otherwise None), `manquant` (ticked but
    absent from the last discovery). A repository known only by its box has
    only its key: `chemin` and `nom` come from it (on Windows, in lowercase).
    `ignore` (the key is in `ignores`, the repositories the user no longer
    wants to see "to approve"; independent of the box). Sorted by key. Pure.
    """
    ignored_rows = set(ignored_rows or ())
    by: dict[str, dict] = {}
    for i in installations or []:
        decl = i.get("capacites")
        if i.get("outil") not in dc.TRUST_TOOLS or not isinstance(decl, Mapping) \
                or decl.get("etat") in (EXCLUDED, ABSENT):
            continue
        for d in decl.get("depots_detail") or []:
            cle = dl.key_repository(d.get("chemin")) if isinstance(d, Mapping) else None
            if cle is None:
                continue
            e = by.setdefault(cle, {"cle": cle, "chemin": d["chemin"],
                                     "nom": d.get("nom") or _name_of(cle), "outils": []})
            if i["outil"] not in e["outils"]:
                e["outils"].append(i["outil"])
    for cle in ((choice_of_machine or {}).get("depot") or {}):
        by.setdefault(cle, {"cle": cle, "chemin": cle, "nom": _name_of(cle), "outils": []})
    out = []
    for cle in sorted(by):
        e = by[cle]
        approved, root = dc.repository_approval(cle, choice_of_machine)
        etat = chosen_state(choice_of_machine, "depot", cle)
        out.append({**e, "outils": sorted(e["outils"]), "etat": etat, "coche": approved,
                    "par_racine": root, "declare": bool(e["outils"]),
                    "ignore": cle in ignored_rows,
                    "manquant": etat == CONFIRMED and not e["outils"],
                    "zdr_required": zdr.repository_requires_zdr(cle, choice_of_machine)})
    return out


def _remove(presentes: dict, absentes: dict, ids: Iterable[str], reason: str,
             force: bool = False) -> None:
    """Sets the capabilities `ids` to "no, reason" (those that were "yes", or all
    if `forcer`).
    """
    for cid in ids:
        if cid in presentes or force:
            presentes.pop(cid, None)
            absentes[cid] = reason


def bound_installation(decl: Optional[Mapping], etat: str,
                        caps_installation: Iterable[str]) -> Optional[dict]:
    """The declaration of a tool (stored, or as the connector sends it), bounded
    by the owner's choice: `confirme`, as is; `detecte`, its actions (spawn,
    terminate) become "no, to confirm"; `exclu` (or `absent`: no longer
    declared), all its capabilities "no" and no repositories. The state
    follows. Pure.
    """
    if decl is None:
        return None
    out = dict(decl)
    presentes = dict(out.get("presentes") or {})
    absentes = dict(out.get("absentes") or {})
    if etat == "detecte":
        _remove(presentes, absentes, TOOL_OPERATIONS, REASON_TO_CONFIRM)
    elif etat in ("exclu", "absent"):
        _remove(presentes, absentes, caps_installation,
                 REASON_EXCLUDED if etat == "exclu" else REASON_ABSENT, force=True)
        for k in ("depots", "depots_detail"):
            if k in out:
                out[k] = []
    out.update(presentes=presentes, absentes=absentes, etat=etat)
    return out


def inventory_by_choice(inv: Optional[Mapping], choice_of_machine: Optional[Mapping]
                           ) -> Optional[dict]:
    """The connector's inventory, the states of its tools and roots told by the
    owner's choices (accounts go through their key). Pure.
    """
    if not isinstance(inv, Mapping):
        return None
    out = dict(inv)
    out["outils"] = [{**o, "etat": chosen_state(choice_of_machine, "outil", o.get("outil"))}
                     for o in inv.get("outils") or [] if isinstance(o, Mapping)]
    out["racines"] = [{**r, "etat": chosen_state(choice_of_machine, "racine", r.get("chemin")),
                       # B: the "trust new repositories" option.
                       "confiance_nouveaux": chosen_state(choice_of_machine, "racine_confiance",
                                                         r.get("chemin")) == CONFIRMED}
                      for r in inv.get("racines") or [] if isinstance(r, Mapping)]
    return out


def bound_machine(decl: Optional[Mapping], choice_of_machine: Optional[Mapping]) -> Optional[dict]:
    """What the connector declares about its machine, bounded by the user's
    choices: only the confirmed roots remain; without a confirmed root, the
    browser becomes "no"; the inventory states the chosen states. Pure.
    """
    if decl is None:
        return None
    confirmed_ones = [r for r, e in ((choice_of_machine or {}).get("racine") or {}).items()
                  if e == "confirme"]
    out = cdb.bound_roots(dict(decl), confirmed_ones)
    if "inventaire" in out:
        out["inventaire"] = inventory_by_choice(out.get("inventaire"), choice_of_machine)
    return out


def under_a_root(file_path, roots: Iterable[str]) -> bool:
    """Is `chemin` one of the `racines`, or below one (by components)? Pure."""
    if not isinstance(file_path, str):
        return False
    return dl.under_root(file_path, roots) is not None  # Windows too


def bound_host_body(data: dict, choice_of_machine: Optional[Mapping],
                       caps_installation: Iterable[str]) -> dict:
    """`PUT /v2/poste/installations`, before writing: the state of each tool is
    the one the user chose (not the one the connector believes), its actions
    bounded; unconfirmed roots drop out, and the repositories found under them;
    the browser follows. A connector lagging behind a choice (or older than the
    inventory feature) cannot offer anything more. Pure.
    """
    caps = tuple(caps_installation)
    confirmed_ones = [r for r, e in ((choice_of_machine or {}).get("racine") or {}).items()
                  if e == "confirme"]
    out = dict(data)
    out["installations"] = []
    for o in data.get("installations") or []:
        b = bound_installation(o, chosen_state(choice_of_machine, "outil", o.get("outil")), caps)
        b = dict(approval_by_choice(b, o.get("outil"), choice_of_machine))
        b["depots"] = [d for d in b.get("depots") or []
                       if not isinstance(d, Mapping) or d.get("source") != "racine"
                       or under_a_root(d.get("chemin"), confirmed_ones)]
        out["installations"].append(b)
    m = bound_machine({**(data.get("machine") or {}), "racines": data.get("racines") or [],
                        "inventaire": data.get("inventaire")}, choice_of_machine)
    out["racines"] = m["racines"]
    out["inventaire"] = m["inventaire"]
    if data.get("machine") is not None:
        out["machine"] = {"presentes": m["presentes"], "absentes": m["absentes"]}
    return out


def account_by_choice(row: Mapping, choice: Mapping, machines_by_name: Mapping) -> dict:
    """An account (row of `db/capabilities.comptes`), the state of each machine that
    consumes it told by the owner's choice for THAT machine (under the key that
    machine pushes). Pure.
    """
    decl = row.get("capacites") if isinstance(row.get("capacites"), Mapping) else None
    if not decl or not isinstance(decl.get("postes"), Mapping):
        return dict(row)
    hosts = {}
    for m, p in decl["postes"].items():
        if isinstance(p, Mapping):
            cm = choice.get(machines_by_name.get(m)) or {}
            hosts[m] = {**p, "etat": chosen_state(cm, "compte", p.get("cle") or row.get("cle"))}
    return {**row, "capacites": {**decl, "postes": hosts}}


def decided_by(op) -> str:
    """Who chose: the user signed in to the interface (their displayed name, never
    a hardcoded first name), otherwise the named operator.
    """
    if getattr(op, "kind", None) == "interface":
        return getattr(op, "user_name", None) or op.machine
    return f"opérateur {op.machine}"


def _readable_root(file_path) -> bool:
    if dl.RE_READER.match(file_path if isinstance(file_path, str) else ""):
        return dl.windows_path(file_path) is not None
    return (isinstance(file_path, str) and file_path.startswith("/") and "\0" not in file_path
            and len(file_path) <= PATH_MAX and ".." not in file_path.split("/")
            and (file_path == "/" or not file_path.endswith("/")))


def _readable_account(cle) -> bool:
    return isinstance(cle, str) and 3 <= len(cle) <= 300 and "\0" not in cle


class InventoryKind(NamedTuple):
    """A kind of element of a machine's inventory (`outil`, `racine`, `compte`):
    how to validate the form of a key, and list those the inventory declared by
    the connector already knows. A single registry instead of the `if genre ==
    ...` that were repeated in `choisir` and `lire_choix_du_poste`.

    `compte` has no `connus`: its key is not an input to check against the
    inventory, it is resolved from `compte_id` (see `choisir`);
    `_poser_et_borner` does not go into this registry either, it does not
    distribute one-to-one per kind (the machine is bounded for `outil` AND
    `racine`, installations only for `outil`, accounts only for `compte`).

    `identifie_par_compte`: true for `compte` only: the element is designated
    by `compte_id`, not by `cle` (avoids a hand-written `genre == "compte"`
    outside this module, notably in routes/postes.py).
    """
    valide: Callable[[str], bool]
    connus: Optional[Callable[[Mapping], set]]
    identifie_par_compte: bool = False


INVENTORY_KINDS: dict[str, InventoryKind] = {
    "outil": InventoryKind(
        valide=lambda cle: bool(RE_NOM.match(cle)),
        connus=lambda inv: {o.get("outil") for o in inv.get("outils") or []
                            if isinstance(o, dict)}),
    "racine": InventoryKind(
        valide=_readable_root,
        connus=lambda inv: {r.get("chemin") for r in inv.get("racines") or []
                            if isinstance(r, dict)}),
    "compte": InventoryKind(valide=_readable_account, connus=None, identifie_par_compte=True),
    # Known repositories come from the installations (see `choisir`).
    "depot": InventoryKind(valide=lambda cle: dl.key_repository(cle) is not None, connus=None),
    # Per-repository ZDR requirement (`confirme` or absent = required, `exclu` = not required).
    "repository_zdr": InventoryKind(valide=lambda cle: dl.key_repository(cle) is not None, connus=None),
    # B: the option of a root, designated like it.
    "racine_confiance": InventoryKind(
        valide=_readable_root,
        connus=lambda inv: {r.get("chemin") for r in inv.get("racines") or []
                            if isinstance(r, dict)}),
}


async def configuration(db, machine_id: int, machine: str) -> dict:
    """`GET /v2/poste/configuration`: the owner's choices for THIS machine."""
    choice = choice_table(await cdb.choice(db, machine_id)).get(machine_id)
    return host_configuration(machine, choice)


async def dismiss_repository(db, op, machine: str, cle: str, dismiss: bool) -> dict:
    """The user ignores (or stops ignoring) a repository proposed by a machine.
    Same guard as `choisir`: the machine is the user's (404 otherwise), the
    repository must be known to its inventory (declared, or with a box; 404
    otherwise); an already ignored repository stays ignored. Ignoring approves
    nothing: the box is untouched.
    """
    uid = getattr(op, "user_id", None)
    m = await cdb.machine_by_name(db, machine, uid) if uid is not None else None
    if m is None:
        raise AgoraError(404, "inconnu", why=f"Unknown machine {machine}.",
                         what_to_do="List hosts: GET /v2/postes.", machine=machine)
    if not INVENTORY_KINDS["depot"].valide(cle):
        raise champ_invalide(why="Unreadable project path.",
                             what_to_do="Send the project `cle` as returned by GET /v2/postes "
                                        "(`postes[].depots[].cle`).")
    cle = dl.key_repository(cle)
    ign = (await cdb.ignored_repository_rows(db, m["id"])).get(m["id"], set())
    connus = {d["cle"] for d in host_repositories(
        [i for i in await cdb.installations(db) if i["machine_id"] == m["id"]],
        await machine_choice(db, m["id"]), ign)}
    if cle not in connus and cle not in ign:
        raise AgoraError(404, "inconnu",
                         why=f"{machine} has no project `{cle}` in its inventory.",
                         what_to_do="List host projects: GET /v2/postes.", machine=machine)
    now, by = clock.now(), decided_by(op)
    if dismiss:
        await ignored_db.dismiss(db, m["id"], cle, now, by)
    else:
        await ignored_db.stop_dismissing(db, m["id"], cle)
    return {"machine": machine, "cle": cle, "ignore": dismiss}


async def machine_choice(db, machine_id: int) -> dict:
    return choice_table(await cdb.choice(db, machine_id)).get(machine_id) or {}


async def mark_missing_installations(db, machine_id: int, declares: Iterable[str]) -> list[str]:
    """A tool the connector no longer declares (uninstalled): its capabilities
    become "no" and it offers nothing more (its last declaration no longer
    promises an action nobody will perform). Returns the marked tools.
    """
    declares, caps, marked = set(declares), vocabulary_value().of_scope("installation"), []
    async with db.transaction() as con:
        d = await cdb.machine_declarations(con, machine_id)
        new_ones = {}
        for iid, i in d["installations"].items():
            decl = i.get("capacites")
            if i["outil"] in declares or not isinstance(decl, dict) \
                    or decl.get("etat") == "absent":
                continue
            new_ones[iid] = bound_installation(decl, "absent", caps)
            marked.append(i["outil"])
        if new_ones:
            await cdb.write_declarations(con, machine_id, None, new_ones, {})
    return marked


async def choose(db, op, machine: str, kind: str, etat: str, cle: Optional[str] = None,
                  compte_id: Optional[int] = None) -> dict:
    """The user confirms or excludes an element of a machine's inventory (`genre`
    outil | racine, `cle`: the tool name, the root path; `compte`, `compte_id`:
    an account this machine consumes). The choice is kept and right away bounds
    what the connector had declared; the connector reads it back and applies
    it. Element unknown to the machine's inventory: 404. The machine and the
    account are those of the user `op` acts for; someone else's are unknown
    (404).
    """
    uid = getattr(op, "user_id", None)
    m = await cdb.machine_by_name(db, machine, uid) if uid is not None else None
    if m is None:
        raise AgoraError(404, "inconnu", why=f"Unknown machine {machine}.",
                         what_to_do="List hosts: GET /v2/postes.", machine=machine)
    if kind not in cdb.KINDS or etat not in cdb.CHOICE_STATES:
        raise champ_invalide(why="genre: outil, racine, compte, depot, racine_confiance, or "
                                 "repository_zdr; etat: confirme or exclu.",
                             what_to_do="Resend with these values.")
    decl_m = m.get("capacites") or {}
    inv = decl_m.get("inventaire") if isinstance(decl_m.get("inventaire"), dict) else {}
    already = await machine_choice(db, m["id"])
    reg = INVENTORY_KINDS[kind]
    if kind == "outil":
        if not cle or not reg.valide(cle):
            raise champ_invalide(why="Unreadable tool name.",
                                 what_to_do="Provide the tool name as shown in the view.")
        connus = reg.connus(inv)
        connus |= {i["outil"] for i in await cdb.installations(db) if i["machine_id"] == m["id"]}
    elif kind in ("racine", "racine_confiance"):
        if not reg.valide(cle):
            raise champ_invalide(why="Unreadable root path.",
                                 what_to_do="Provide an absolute path without `..`, as shown in the view.")
        connus = reg.connus(inv) | set(already.get("racine") or {})
    elif kind in ("depot", "repository_zdr"):
        if not reg.valide(cle):
            raise champ_invalide(why="Unreadable project path.",
                                 what_to_do="Send the project `cle` as returned by GET /v2/postes "
                                            "(`postes[].depots[].cle`).")
        cle = dl.key_repository(cle)
        connus = {d["cle"] for d in host_repositories(
            [i for i in await cdb.installations(db) if i["machine_id"] == m["id"]], already)}
    else:
        account = next((c for c in await cdb.account_rows(db) if c["id"] == compte_id
                       and ownership.owns(uid, c["proprietaire"])), None)
        p = (((account or {}).get("capacites") or {}).get("postes") or {}).get(machine)
        cle = (p.get("cle") or account["cle"]) if isinstance(p, dict) else None
        connus = {cle} if cle else set()
        if cle is None:
            raise AgoraError(404, "inconnu",
                             why=f"Account {compte_id} is not used by {machine}.",
                             what_to_do="List host accounts: GET /v2/postes.",
                             machine=machine, compte_id=compte_id)
    if cle not in connus and cle not in (already.get(kind) or {}):
        raise AgoraError(404, "inconnu",
                         why=f"{machine} has no {kind} item `{cle}` in its inventory.",
                         what_to_do="List host inventory: GET /v2/postes.",
                         machine=machine)
    now, by = clock.now(), decided_by(op)
    caps = vocabulary_value().of_scope("installation")
    async with db.transaction() as con:
        await _set_and_bound(con, m["id"], machine, kind, cle, etat, now, by, caps)
    out = {"machine": machine, "genre": kind, "etat": etat, "decide_le": now, "decide_par": by}
    if kind == "compte":
        out["compte_id"] = compte_id
    else:
        out["cle"] = cle
    return out


async def _set_and_bound(con, machine_id: int, machine: str, kind: str, cle: str,
                           etat: str, now: str, by: str, caps) -> None:
    """Keeps a choice and right away bounds what the connector had declared,
    INSIDE the caller's transaction (`choisir`, `choix_du_poste`).
    """
    await cdb.put_choice(con, machine_id, kind, cle, etat, now, by)
    cm = choice_table(await cdb.choice_con(con, machine_id)).get(machine_id) or {}
    d = await cdb.machine_declarations(con, machine_id)
    inst, accts, mach = {}, {}, None
    if kind == "outil":
        for iid, i in d["installations"].items():
            if i["outil"] == cle and isinstance(i.get("capacites"), dict) \
                    and i["capacites"].get("etat") != "absent":
                inst[iid] = bound_installation(i["capacites"], etat, caps)
    if kind in ("depot", "racine", "racine_confiance"):
        for iid, i in d["installations"].items():
            b = approval_by_choice(i.get("capacites"), i["outil"], cm)
            if b is not i.get("capacites"):
                inst[iid] = b
    if kind in ("outil", "racine") and isinstance(d["machine"], dict):
        mach = bound_machine(d["machine"], cm)
    if kind == "compte":
        for cid, decl in d["comptes"].items():
            p = (decl.get("postes") or {}).get(machine)
            if isinstance(p, dict) and p.get("cle") == cle:
                accts[cid] = {**decl, "postes": {**decl["postes"],
                                                machine: {**p, "etat": etat}}}
    await cdb.write_declarations(con, machine_id, mach, inst, accts)
    if kind == "outil" and etat == "exclu":
        # Excluded: the connector no longer declares its sessions.
        await cdb.forget_tool_sessions(con, machine_id, cle)


def read_host_choice(tools: Mapping[str, str], roots: Mapping[str, str],
                        account_rows: Mapping[str, str], repositories: Optional[Mapping[str, str]] = None,
                        trust_roots: Optional[Mapping[str, str]] = None
                        ) -> list[tuple[str, str, str]]:
    """The choices sent back by the installation -> [(kind, key, state)], in the
    order tools, roots, accounts, repositories (key normalized,
    `dl.cle_depot`), root options (`racine_confiance`). Pure; raises
    `AgoraError` 422 on the first unreadable element (nothing is kept). Unlike
    a choice from the interface, an element still absent from the inventory is
    accepted: the machine knows itself, and at installation time its connector
    has not declared yet.
    """
    out = []
    for kind, d in (("outil", tools), ("racine", roots), ("compte", account_rows),
                     ("depot", repositories), ("racine_confiance", trust_roots)):
        valide = INVENTORY_KINDS[kind].valide
        for cle, etat in (d or {}).items():
            if etat not in cdb.CHOICE_STATES:
                raise champ_invalide(why=f"{kind} `{cle}`: state {etat!r}, expected confirme or exclu.",
                                     what_to_do="Resend with confirme or exclu.")
            if not valide(cle):
                raise champ_invalide(why=f"Unreadable {kind}: {cle!r}.",
                                     what_to_do="Tool: its name; root: an absolute path without `..`; "
                                                "account: its key as pushed by the connector; "
                                                "repository or root option: its absolute path.")
            out.append((kind, dl.key_repository(cle) if kind == "depot" else cle, etat))
    if len(out) > HOST_CHOICE_MAX:
        raise champ_invalide(why=f"{len(out)} items, at most {HOST_CHOICE_MAX}.",
                             what_to_do="Send fewer items.")
    return out


async def host_choice(db, machine_id: int, machine: str,
                         choice: list[tuple[str, str, str]]) -> dict:
    """`PUT /v2/poste/choix`: the choices made at installation, kept like those of
    the Machines view (same effect as `choisir`), traced "by the installation",
    in one transaction.
    """
    now = clock.now()
    caps = vocabulary_value().of_scope("installation")
    async with db.transaction() as con:
        for kind, cle, etat in choice:
            await _set_and_bound(con, machine_id, machine, kind, cle, etat, now,
                                   BY_INSTALLATION, caps)
    return {"machine": machine, "gardes": len(choice), "decide_le": now,
            "decide_par": BY_INSTALLATION}
