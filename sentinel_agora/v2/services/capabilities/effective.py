"""The computation of a session's effective capabilities, and the views built on
it. Split out of `services/capabilities.py`.

- **Wake-up** (it comes from the delivered client, no longer from the
  configuration): the capability `agora/session.wake.push` and a session's wake
  mode are deduced together (`domain/pulse.reveil`): the declaration of its
  machine's connector when it says something about it, otherwise a delivering
  process that beats for it ("yes"), otherwise "no" with the reason
  (`effectives`).
- **Neither reachable nor spawnable**: an invitation target without a targeted
  session, whose tool cannot be spawned, is refused before the thread is
  opened.
"""

from __future__ import annotations

import asyncio
from typing import Iterable, Mapping, Optional

from ... import clock
from ...db import actions as adb
from ...db import activity as acdb
from ...db import capabilities as cdb
from ...db import identities
from ...domain import capabilities as dc
from ...domain import launch as dl
from ...domain import metrics as dm
from ...domain import ownership
from ...domain import pulse as pulse_rules
from ...domain import self_view
from ...domain.identity import Target
from ...domain.participant import Participant
from ...domain.session import Session
from ...errors import AgoraError
# Import the NAMES, not the module (`from . import vocabulaire as voc_mod`).
# `vocabulaire.py` carries a function with the same name as its module, and
# this file (`effectives.py`) itself carries the function `effectives`
# re-exported by `__init__.py`: `from . import effectives as eff`, written
# elsewhere in the package, sometimes resolves to the FUNCTION rather than the
# module depending on the import order of the submodules (the package reassigns
# its `effectives` attribute to the function as soon as `__init__.py` imports
# it). Importing the precise names avoids the ambiguity, whatever the order.
from .inventory import EXCLUDED, account_by_choice, choice_table
from .vocabulary import vocabulary_value, window_s


def session_viewed(row: Session) -> dc.SessionView:
    """A session (`db/capabilities`) -> the object of the computation."""
    return dc.SessionView(agent_type=row.agent_type, terminee=row.ended_at is not None,
                         session_id=row.id,
                         poste=dc.Declaration.from_json(dc.host_of(row.capacites)),
                         machine=row.machine)


def installation_from_row(r: Optional[dict]) -> Optional[dc.Installation]:
    if r is None:
        return None
    decl = r.get("capacites") or {}
    return dc.Installation(id=r["id"], machine=r["machine"], outil=r["outil"],
                           version=r["version"], declaration=dc.Declaration.from_json(decl),
                           etat=decl.get("etat"), mesure_le=r["mesure_le"])


def _machine(r: Optional[dict]) -> Optional[dc.Machine]:
    if r is None:
        return None
    return dc.Machine(id=r["id"], nom=r["name"],
                      declaration=dc.Declaration.from_json(r.get("capacites")))


def _account_view(r: Optional[dict]) -> Optional[dc.Account]:
    if r is None:
        return None
    return dc.Account(id=r["id"], provider=r["provider"], libelle=r["libelle"], type=r["type"],
                     declaration=dc.Declaration.from_json(r["capacites"]))


async def levels(db) -> tuple[dict, dict, dict]:
    """Installations, accounts and machines, by id; the state of each machine of
    an account follows the owner's choice.
    """
    mach = {r["id"]: r for r in await cdb.machines(db)}
    choice = choice_table(await cdb.choice(db))
    names_list = machines_by_name_and_owner(mach.values())
    return ({r["id"]: r for r in await cdb.installations(db)},
            {r["id"]: account_by_choice(r, choice, names_list.get(r["proprietaire"], {}))
             for r in await cdb.account_rows(db)},
            mach)


def machines_by_name_and_owner(machines: Iterable[Mapping]) -> dict[int, dict[str, int]]:
    """{owner: {machine name: id}}. Names are only unique per owner: an account's
    machine is looked up at the account's owner, never by name alone. Pure.
    """
    out: dict[int, dict[str, int]] = {}
    for m in machines:
        out.setdefault(m.get("proprietaire"), {})[m["name"]] = m["id"]
    return out


_EVERY_ONE = object()


def installation_of(installations: dict, machine_id: Optional[int],
                    outil: Optional[str]) -> Optional[dict]:
    """The installation of a session's tool on its machine. Pure."""
    for i in (installations or {}).values():
        if i["machine_id"] == machine_id and i["outil"] == outil:
            return i
    return None


def declared_catalog(row: Mapping, installations: Optional[dict]) -> tuple[dict, ...]:
    """The model catalog declared by the installation of the session's TOOL on ITS
    machine (`machine_id` + `agent_type` of the row), kept in the JSON of its
    capabilities: the source of the context window declared by the machine.
    Pure; empty when there is nothing.
    """
    inst = installation_of(installations or {}, row.get("machine_id"),
                           row.get("agent_type"))
    if inst is None:
        return ()
    return tuple((inst.get("capacites") or {}).get("modeles") or ())


def declared_catalog_name(installations: Optional[dict], machine: Optional[str],
                          outil: Optional[str], proprietaire=_EVERY_ONE) -> tuple[dict, ...]:
    """Same by machine and tool NAMES, for the rows that do not carry the ids (a
    "For You" action, an agent of the pulse). Pure; empty when there is
    nothing. With `proprietaire` (that of the row), only a machine of theirs
    counts: two machines with the same name at two owners are not confused;
    None finds nothing.
    """
    inst = installation_by_name(installations or {}, machine, outil, proprietaire)
    if inst is None:
        return ()
    return tuple((inst.get("capacites") or {}).get("modeles") or ())


def account_by_host(account_rows: dict, machine: Optional[str], outil: Optional[str],
                     proprietaire=_EVERY_ONE) -> Optional[dict]:
    """The account a machine says it consumes for this tool
    (`declaration.postes[machine].outils`, pushed by the connector); the most
    recently seen if there are several. Pure. With `proprietaire` (that of the
    session), only their accounts count: the machine name is not enough; None
    finds nothing. Without it, all the accounts of `comptes` (the caller has
    already bounded them).
    """
    if not machine or not outil:
        return None
    best, seen = None, ""
    for c in account_rows.values():
        if proprietaire is not _EVERY_ONE and not ownership.owns(proprietaire,
                                                               c.get("proprietaire")):
            continue
        p = ((c.get("capacites") or {}).get("postes") or {}).get(machine)
        # An account the user excluded for this machine does not count.
        if isinstance(p, dict) and outil in (p.get("outils") or []) \
                and p.get("etat") != EXCLUDED and str(p.get("vu_le") or "") >= seen:
            best, seen = c, str(p.get("vu_le") or "")
    return best


# `db/capabilities`
# (`cdb.session`/`sessions`/`sessions_ouvertes`/`sessions_mesurees`) never
# selects these 3 columns (computed in SQL from `capacites` only by
# `db/identities._reveil_cols`): `Session` still carries them, `None` by
# default (same object, union of the columns). Excluding them from the bridge
# to `pulse_rules.declaration_reveil` is necessary: its key `"reveil_contrat"
# in row` distinguishes a row that really read them (even NULL) from one that
# never selected them; `vars()` would wrongly make them present and make the
# declaration read in `capacites` be missed.
_NON_WAKEUP_COLS = ("reveil_contrat", "reveil_oui", "reveil_non")


def wakeup_of(row: Session, now=None) -> pulse_rules.Wakeup:
    """The deduced wake-up of a session (its whole declaration, its pulse, its set
    mode), right now. `pulse_rules.reveil` stays generic (Mapping): bridge
    through `vars()`, not a reimplementation of the Mapping protocol on
    `Session`, deprived of the columns `db/capabilities` never reads
    (`_SANS_REVEIL_COLS`).
    """
    rm = {k: v for k, v in vars(row).items() if k not in _NON_WAKEUP_COLS}
    return pulse_rules.wakeup(now or clock.now_dt(), rm, window_s())


def wakeup_state(rv: pulse_rules.Wakeup) -> dc.State:
    """The deduced wake-up -> the state of the capability
    `agora/session.wake.push`.
    """
    if rv.oui:
        return dc.State(dc.WAKEUP, dc.YES, capacite=dc.Capability(
            id=dc.WAKEUP, via=rv.via, fiabilite=rv.fiabilite, precision=rv.precision))
    return dc.State(dc.WAKEUP, dc.NO, raison=rv.raison, niveau="session")


def effectives(row: Session, installations: Optional[dict] = None,
               account_rows: Optional[dict] = None,
               machines: Optional[dict] = None) -> tuple[dc.State, ...]:
    """The effective capabilities of a session. The wake-up follows the deduced
    wake-up: the connector's declaration when it says so (unchanged), otherwise
    a delivering process that beats ("yes"), otherwise "no" and why.
    """
    inst = installation_of(installations or {}, row.machine_id, row.agent_type)
    acct = (account_rows or {}).get(row.compte_id) or account_by_host(
        account_rows or {}, row.machine, row.agent_type, proprietaire=row.proprietaire)
    states = dc.effective_capabilities(vocabulary_value(), session_viewed(row), installation_from_row(inst),
                                    _machine((machines or {}).get(row.machine_id)),
                                    _account_view(acct))
    rv = wakeup_of(row)
    if rv.source in ("connecteur", "terminee"):
        return states             # the declaration (or the end) has already settled it
    return tuple(wakeup_state(rv) if e.id == dc.WAKEUP else e for e in states)


def _by_connector(row: Session) -> Optional[dict]:
    """What the connector said about the session: tool, version, when."""
    p = dc.host_of(row.capacites)
    if not p:
        return None
    return {"outil": p.get("outil"), "version": p.get("version"),
            "contrat": p.get("contrat"), "declare_le": p.get("declare_le")}


def session_view_of(row: Session, installations: Optional[dict] = None,
                account_rows: Optional[dict] = None, machines: Optional[dict] = None) -> dict:
    """The view of a session's capabilities: what its connector declared (or
    nothing), and the state of each capability.
    """
    decl = _by_connector(row)
    rv = wakeup_of(row)
    return {
        "session_id": row.id, "code": row.code,
        "handle": identities.handle(row.name, row.machine),
        # The deduced mode (no longer that of the agent type).
        "agent_type": row.agent_type, "wake_mode": rv.mode, "reveil": rv.vue(),
        # What can be expected from the tool, in plain words.
        "attente": pulse_rules.waiting(rv, row.agent_type),
        "vocabulaire_version": vocabulary_value().version,
        "declaration": decl,
        "source": "connecteur" if decl else None,
        "capacites": dc.vue(effectives(row, installations, account_rows, machines)),
        # The latest measurement (None: never measured); the window declared by
        # the machine first.
        "mesures": metrics_view(vars(row), declares=declared_catalog(vars(row),
                                                                    installations)),
    }


def metrics_view(row, now=None, declares=None) -> Optional[dict]:
    """The measurements of a session or of a related row (a `Mapping` action that
    joins its columns, `services/metrics.py`), window resolved by the
    vocabulary (`domain/metrics.vue`, which stays generic); None if nothing was
    measured. `Session` is no longer a Mapping: the caller passes
    `vars(session)` when `row` is one. `declares`: the catalog declared by the
    machine for the session's tool, when the caller has it.
    """
    return dm.vue(row, vocabulary_value().modeles, now or clock.now_dt(),
                  pulse_rules.BUSY_WINDOW_S, declares)


async def of_the_session(db, session_id: int, *, user_id: Optional[int]) -> dict:
    """The effective capabilities of a session of the user `user_id`; another's
    session answers 404, like an unknown one (no enumeration).
    """
    row = await cdb.session(db, session_id)
    if row is None or not ownership.owns(user_id, row.proprietaire):
        raise AgoraError(404, "inconnu", why=f"Unknown session {session_id}.",
                         what_to_do="List live sessions: agora machines.",
                         session_id=session_id)
    inst, acct, mach = await levels(db)
    return {**session_view_of(row, inst, acct, mach), **await _self_view(db, row)}


async def lancees_vivantes(db, session_id: int) -> list[dict]:
    """The sessions spawned by this one or by the lineage it takes over from,
    still alive (`domain.lancement.lancees_vivantes`).
    """
    lineage_list = await identities.lineage(db, session_id)
    return dl.lancees_vivantes(await adb.lancees_vivantes(db, lineage_list, dl.TYPE_LAUNCH), lineage_list,
                               clock.now_dt())


async def _self_view(db, row: Session) -> dict:
    """What the session knows about itself beyond its measurements (`agora
    contexte`): its tokens, its account's quota, its effort, and its spawned
    sessions still alive (`agora moi`).
    """
    token_values = await acdb.token_values(db, row.id)
    account = self_view.account_of(ownership.their_own(row.proprietaire, await cdb.account_rows(db)),
                           row.machine, dl.tool_of_session(row.capacites, row.agent_type))
    spawn_row = await adb.session_launch(db, row.id, dl.TYPE_LAUNCH)
    return {"lancees": await lancees_vivantes(db, row.id),
            "consommation": self_view.usage(token_values or {}),
            "quota": self_view.quota(account, await cdb.quotas(db)) if account else None,
            "effort": self_view.effort(row.raisonnement, spawn_row.parametres if spawn_row else None)}


async def des_participants(db, parts: list[Participant], rows: Optional[dict] = None,
                           niv: Optional[tuple[dict, dict, dict]] = None
                           ) -> list[Optional[dict]]:
    """The short form (`{oui, non}`) for each session-precise participant; None
    for a human or an agent-level participant (nothing is known about the
    session that will read). `rows` (`cdb.sessions` of the participants'
    sessions) and `niv` (`niveaux`), already read by the caller, are neither
    read again nor decoded again.
    """
    if rows is None:
        rows = await cdb.sessions(db, [p.session_id for p in parts])
    if niv is None:
        niv = await levels(db) if rows else ({}, {}, {})
    inst, acct, mach = niv

    def judge() -> list[Optional[dict]]:
        out: list[Optional[dict]] = []
        for p in parts:
            row = rows.get(p.session_id)
            if p.agent_type == identities.HUMAN_TYPE or row is None:
                out.append(None)
            else:
                out.append(dc.summary(effectives(row, inst, acct, mach)))
        return out

    # Hundreds of sessions (the Network view over a long period): off the event
    # loop.
    return await asyncio.to_thread(judge) if len(parts) > 200 else judge()


async def participant_metrics(db, parts: list[Participant], rows: Optional[dict] = None,
                                   installations: Optional[dict] = None
                                   ) -> list[Optional[dict]]:
    """The measurements of each session-precise participant (gauge of the
    participants card), in order; None otherwise. The window declared by each
    session's machine. `rows`, `installations` (by id): already read by the
    caller, neither read again nor decoded again.
    """
    if rows is None:
        rows = await cdb.sessions(db, [p.session_id for p in parts])
    inst = installations
    if inst is None:
        inst = {r["id"]: r for r in await cdb.installations(db)} if rows else {}
    now = clock.now_dt()
    return [metrics_view(vars(rows[p.session_id]), now,
                        declares=declared_catalog(vars(rows[p.session_id]), inst))
            if p.session_id in rows else None for p in parts]


async def target_warning(db, target: Target) -> Optional[str]:
    """The warning on entry of an invitation target (a row of
    `participants.to_session`): its session if it targets one, otherwise the
    whole agent, which then has no open session. None for a human.
    """
    if target.agent_type == identities.HUMAN_TYPE:
        return None
    sid = target.session_id
    if sid is not None:
        row = await cdb.session(db, sid)
        if row is not None:
            inst, acct, mach = await levels(db)
            return dc.wakeup_warning(
                dc.target_name(row.name, row.code, row.role), row.agent_type,
                dc.summary(effectives(row, inst, acct, mach)),
                on_pause=row.push_paused_at is not None)
    return dc.wakeup_warning(target.name, target.agent_type, {}, sessionless=True)


# -- neither reachable nor spawnable
# -------------------------------------------

def installation_by_name(installations: Mapping, machine: Optional[str],
                         outil: Optional[str], proprietaire=_EVERY_ONE) -> Optional[dict]:
    """The installation of `outil` on the machine named `machine`. Pure. With
    `proprietaire`, only on a machine of theirs.
    """
    for i in (installations or {}).values():
        if proprietaire is not _EVERY_ONE and not ownership.owns(proprietaire,
                                                               i.get("proprietaire")):
            continue
        if i.get("machine") == machine and i.get("outil") == outil:
            return i
    return None


def unavailable(agent_type: str, machine: str, installations: Mapping,
                 sessionless: bool) -> Optional[str]:
    """Why an agent cannot be invited, or None: `dc.indisponible`, the spawn
    capability read in the declaration of its installation. Pure (apart from
    the loaded vocabulary). Takes `agent_type`/`machine` directly: called with
    a raw dict (`candidats`) or a `Cible` (`refuser_indisponibles`).
    """
    if agent_type == identities.HUMAN_TYPE or not sessionless:
        return None
    inst_row = installation_by_name(installations, machine, agent_type)
    return dc.unavailable(agent_type, agent_type, machine,
                           sessionless=True,
                           spawn=dc.installation_state(vocabulary_value(), dc.SPAWN,
                                                       installation_from_row(inst_row)))


def unavailable_refusal(handle: str, raison: str, thread_id: Optional[int] = None) -> AgoraError:
    extra = {"thread_id": thread_id} if thread_id is not None else {}
    return AgoraError(
        422, "ni_joignable_ni_lancable",
        why=f"{handle} is neither reachable nor spawnable: {raison.rstrip('. ')}. The invitation "
            "would never be read.",
        what_to_do=f"Start a session of {handle} on its machine (agora spawn), then invite it; "
                   "or invite an agent with an open session or whose tool can be spawned "
                   "(capability agora/host.session.spawn: agora machines).",
        agent=handle, **extra)


async def refuse_unavailable(db, targets: Iterable[Target],
                                thread_id: Optional[int] = None) -> None:
    """The targets of an invitation (rows of `participants.to_session`): 422
    `ni_joignable_ni_lancable` for the first that targets no session and whose
    tool cannot be spawned. Humans and sessions pass. Nothing is read from the
    database if there is no target to check.
    """
    to_review = [t for t in targets
              if t.agent_type != identities.HUMAN_TYPE and t.session_id is None]
    if not to_review:
        return
    inst = {r["id"]: r for r in await cdb.installations(db)}
    for t in to_review:
        raison = unavailable(t.agent_type, t.machine, inst, sessionless=True)
        if raison:
            raise unavailable_refusal(t.handle, raison, thread_id)
