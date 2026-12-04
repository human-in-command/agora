"""Agora's capability model.

A capability is what Agora can ask of a session, its host or its account, and
what each can do about it. The principle: one method per capability; where it
is not possible, Agora knows that this tool cannot do it (for instance cannot
compact).

- **the vocabulary** (`capacites.yaml`) only says what each capability is:
  label, level (the interface that carries it: machine, tool, provider), scope
  (what it is declared on: session, installation, machine, account) and the
  contract method that carries it. No per-tool or per-provider value remains in
  the core;
- **the connector of each machine declares** (never the agent) what its
  adapters implement, by introspection: for each capability, "yes" (means,
  reliability, precision) or "no, because …";
- **here, the intersection**: for a session, each capability is what the
  declaration of ITS scope says: the session (declared by its machine's
  connector), the installation of its tool on its machine, its machine, its
  account. Nothing declared: "no: not declared" (a break accepted by the user:
  display only, delivery does not depend on it).

Everything here is pure: no database, no file, no network. The vocabulary file
is read by `services/capabilities.py`. Instant unit tests (`test_capacites.py`).
"""

from __future__ import annotations

import re
from dataclasses import dataclass, field
from datetime import datetime, timedelta
from types import MappingProxyType
from typing import Any, Iterable, Literal, Mapping, Optional

from .. import clock
from . import metrics as dm
from .launch import RE_MODE, key_repository, under_root
from . import tools as do

RELIABILITIES = ("officiel", "observe", "suppose")
LEVELS = ("machine", "outil", "fournisseur")
SCOPES = ("session", "installation", "machine", "compte")
SCOPE_LEVEL = {"session": "outil", "installation": "outil", "machine": "machine",
                    "compte": "fournisseur"}
# The connector contract this server understands (`contrat` in the Go client,
# `connector/internal/contrat`).
CONTRACT_KEY = 1
YES, NO = "oui", "non"
# Capability identifier: `agora/<domain>.<action>[.<precision>]`.
RE_ID = re.compile(r"^agora/[a-z][a-z_]*(\.[a-z][a-z_]*)+$")
RE_METHODE = re.compile(r"^Adaptateur(Machine|Outil|Fournisseur)\.[a-z][a-z_]*$")
# A version as a tool returns it ("2.1.280", "0.16.9", "3.14.4-1").
RE_VERSION = re.compile(r"^[0-9A-Za-z][0-9A-Za-z._+~-]{0,39}$")
REASON_MAX = 200
TEXTE_MAX = 200
# The SUB-CAPABILITIES of a present capability (`modes`): a short list of
# identifiers the connector declares inside the entry itself
# (`presentes.<id>.modes`), not one more capability in the vocabulary, which
# would break the agreement with the Go contract. The meaning of a mode is
# specific to its capability (e.g. `agora/session.terminate`: `cle`, `pid`: the
# host finds a session it did not spawn by its key or its pid). A mode unknown to
# the server is kept (the connector may be newer) and ignored. `RE_MODE` lives in
# `domain/lancement` (spawn modes are re-read there).
MODES_MAX = 8


class InvalidVocabulary(ValueError):
    """The vocabulary file does not hold up: the service refuses to start (a
    wrong vocabulary would make every view lie)."""


class InvalidDeclaration(ValueError):
    """A refused connector declaration: `problemes` is the list
    `{champ, probleme, code}` (code: `capacite_inconnue`,
    `capacite_hors_portee`, `champ_invalide`)."""

    def __init__(self, problemes: list[dict]):
        super().__init__("; ".join(f"{p['champ']} : {p['probleme']}" for p in problemes))
        self.problemes = problemes

    @property
    def code(self) -> str:
        codes = {p["code"] for p in self.problemes}
        for c in ("capacite_inconnue", "capacite_hors_portee"):
            if c in codes:
                return c
        return "champ_invalide"


def _frozen(d: Mapping) -> Mapping:
    return MappingProxyType(dict(d))


# -- the objects -----------------------------------------------------------------------

@dataclass(frozen=True)
class Capability:
    """A present capability: by which means, with which reliability, and a
    precision measured by the connector ("through its delivery process,
    PID 4242")."""
    id: str
    via: Optional[str] = None
    fiabilite: str = "observe"
    precision: Optional[str] = None
    # The declared sub-capabilities (see `RE_MODE`).
    modes: tuple[str, ...] = ()

    def vue(self) -> dict:
        out: dict[str, Any] = {"fiabilite": self.fiabilite}
        if self.via is not None:
            out["via"] = self.via
        if self.precision is not None:
            out["precision"] = self.precision
        if self.modes:
            out["modes"] = list(self.modes)
        return out


def read_modes(v) -> tuple[str, ...]:
    """The modes of a stored entry (already validated on write); an unreadable
    shape means "no mode". Pure."""
    if not isinstance(v, (list, tuple)):
        return ()
    return tuple(m for m in v if isinstance(m, str) and RE_MODE.match(m))[:MODES_MAX]


@dataclass(frozen=True)
class Definition:
    """The vocabulary: a capability Agora knows."""
    id: str
    libelle: str
    niveau: str
    portee: str
    methode: str


@dataclass(frozen=True)
class Vocabulary:
    version: int
    definitions: Mapping[str, Definition]   # in file order
    # The context window per model (key in lower case), kept until `lister_modeles`
    # exists.
    modeles: Mapping[str, dm.Model] = field(default_factory=lambda: _frozen({}))

    def of_scope(self, *scopes: str) -> tuple[str, ...]:
        return tuple(d.id for d in self.definitions.values() if d.portee in scopes)

    def vue(self) -> dict:
        """The shape served by `GET /v2/capacites`."""
        return {
            "version": self.version,
            "contrat": CONTRACT_KEY,
            "capacites": [{"id": d.id, "libelle": d.libelle, "niveau": d.niveau,
                           "portee": d.portee, "methode": d.methode}
                          for d in self.definitions.values()],
            "modeles": [{"id": m.id, "fenetre": m.fenetre, "fiabilite": m.fiabilite,
                         "source": m.source} for m in self.modeles.values()],
        }


@dataclass(frozen=True)
class Declaration:
    """What the connector declares for a scope (a session, an installation, a
    machine, an account): present (objects), absent (reasons), the connector
    contract, and for a tool its version."""
    presentes: Mapping[str, Capability] = field(default_factory=lambda: _frozen({}))
    absentes: Mapping[str, str] = field(default_factory=lambda: _frozen({}))
    contrat: Optional[int] = None
    outil: Optional[str] = None
    version: Optional[str] = None
    declare_le: Optional[str] = None

    def to_json(self) -> dict:
        """The stored shape, read back by `depuis_json`."""
        return {"contrat": self.contrat, "outil": self.outil, "version": self.version,
                "declare_le": self.declare_le,
                "presentes": {k: c.vue() for k, c in self.presentes.items()},
                "absentes": dict(self.absentes)}

    @staticmethod
    def from_json(data: Optional[Mapping]) -> Optional["Declaration"]:
        """Reads back a stored declaration without revalidating it (it was on
        write); an unreadable shape means "nothing declared"."""
        if not isinstance(data, Mapping):
            return None
        pres = data.get("presentes") or {}
        abs_ = data.get("absentes") or {}
        if not isinstance(pres, Mapping) or not isinstance(abs_, Mapping):
            return None
        presentes = {}
        for k, v in pres.items():
            v = v if isinstance(v, Mapping) else {}
            presentes[k] = Capability(id=k, via=v.get("via"),
                                    fiabilite=v.get("fiabilite") or "observe",
                                    precision=v.get("precision"),
                                    modes=read_modes(v.get("modes")))
        contrat = data.get("contrat")
        return Declaration(presentes=_frozen(presentes),
                           absentes=_frozen({k: str(v) for k, v in abs_.items()}),
                           contrat=contrat if isinstance(contrat, int) else None,
                           outil=data.get("outil"), version=data.get("version"),
                           declare_le=data.get("declare_le"))


# The key of `sessions.capacites` where the connector stores its declaration of
# the session (used for measures first, then for the whole session scope). Other
# keys are ignored.
HOST_KEY = "poste"


def host_of(data: Optional[Mapping]) -> Optional[Mapping]:
    """`sessions.capacites` -> the connector's declaration, None if absent.
    Pure."""
    poste = data.get(HOST_KEY) if isinstance(data, Mapping) else None
    return poste if isinstance(poste, Mapping) else None


@dataclass(frozen=True)
class SessionView:
    """What the computation knows about a session: its type, whether it is
    closed, and what its machine's connector declares for it (`poste`)."""
    agent_type: str
    terminee: bool = False
    session_id: Optional[int] = None
    poste: Optional[Declaration] = None
    machine: Optional[str] = None


@dataclass(frozen=True)
class Installation:
    """A tool on a host as the connector declares it: version, inventory state
    (`detecte`, `confirme`, `exclu`), capabilities."""
    id: int
    machine: str
    outil: str
    version: Optional[str] = None
    declaration: Optional[Declaration] = None
    etat: Optional[str] = None
    mesure_le: Optional[str] = None


@dataclass(frozen=True)
class Machine:
    id: int
    nom: str
    declaration: Optional[Declaration] = None


@dataclass(frozen=True)
class Account:
    id: int
    provider: str
    libelle: str
    type: Literal["abonnement", "api"]
    declaration: Optional[Declaration] = None


@dataclass(frozen=True)
class State:
    """The state of a capability for a session: "yes" with the retained
    object, or "no" with the reason and the scope that decided (`niveau`)."""
    id: str
    etat: Literal["oui", "non"]
    capacite: Optional[Capability] = None
    raison: Optional[str] = None
    niveau: Optional[str] = None

    @property
    def oui(self) -> bool:
        return self.etat == YES

    def vue(self) -> dict:
        if self.oui:
            return {"etat": YES, **(self.capacite.vue() if self.capacite else {})}
        return {"etat": NO, "raison": self.raison, "niveau": self.niveau}


# -- the vocabulary --------------------------------------------------------------------

def _body(v, or_: str, problemes: list, required_flag: bool = False) -> Optional[str]:
    if v is None:
        if required_flag:
            problemes.append(f"{or_} : obligatoire")
        return None
    if not isinstance(v, (str, int, float)) or not str(v).strip():
        problemes.append(f"{or_} : texte attendu")
        return None
    return str(v).strip()


def load_vocabulary(data: Any) -> Vocabulary:
    """Validates and freezes the vocabulary read from the file; raises
    `VocabulaireInvalide` with ALL the problems found. A section of the old
    format (`outils`, `fournisseurs`: per-tool values) is refused."""
    problemes: list[str] = []
    if not isinstance(data, Mapping):
        raise InvalidVocabulary("la racine du vocabulaire doit etre une table")
    for k in data:
        if k not in ("version", "capacites", "modeles"):
            problemes.append(f"{k} : section inconnue (le vocabulaire ne porte que version, "
                             "capacites, modeles ; les valeurs par outil vivent dans les "
                             "adaptateurs)")
    version = data.get("version")
    if not isinstance(version, int) or isinstance(version, bool) or version < 2:
        problemes.append(f"version : entier >= 2 attendu (lu : {version!r})")
        version = 0
    definitions: dict[str, Definition] = {}
    raw = data.get("capacites")
    if not isinstance(raw, Mapping) or not raw:
        problemes.append("capacites : table non vide attendue")
        raw = {}
    for cid, v in raw.items():
        or_ = f"capacites.{cid}"
        if not isinstance(cid, str) or not RE_ID.match(cid):
            problemes.append(f"{or_} : identifiant invalide (agora/<domaine>.<geste>)")
            continue
        v = v if isinstance(v, Mapping) else {}
        for k in v:
            if k not in ("libelle", "niveau", "portee", "methode"):
                problemes.append(f"{or_} : champ inconnu {k!r}")
        niveau, portee, methode = v.get("niveau"), v.get("portee"), v.get("methode")
        if niveau not in LEVELS:
            problemes.append(f"{or_}.niveau : l'un de {', '.join(LEVELS)} (lu : {niveau!r})")
        if portee not in SCOPES:
            problemes.append(f"{or_}.portee : l'une de {', '.join(SCOPES)} (lu : {portee!r})")
        elif niveau in LEVELS and SCOPE_LEVEL[portee] != niveau:
            problemes.append(f"{or_} : une capacite de portee {portee} est de niveau "
                             f"{SCOPE_LEVEL[portee]}, pas {niveau}")
        if not isinstance(methode, str) or not RE_METHODE.match(methode):
            problemes.append(f"{or_}.methode : Adaptateur<Niveau>.<methode> attendu "
                             f"(lu : {methode!r})")
        definitions[cid] = Definition(
            id=cid, libelle=_body(v.get("libelle"), f"{or_}.libelle", problemes,
                                   required_flag=True) or cid,
            niveau=str(niveau), portee=str(portee), methode=str(methode))
    modeles = dm.load_models(data.get("modeles"), RELIABILITIES, problemes)
    if problemes:
        raise InvalidVocabulary("vocabulaire des capacites invalide : " + " ; ".join(problemes))
    return Vocabulary(version=version, definitions=_frozen(definitions), modeles=_frozen(modeles))


# -- a connector declaration ------------------------------------------------------

def read_declaration(vocab: Vocabulary, data: Mapping, scopes: Iterable[str],
                     now_value: Optional[str] = None) -> Declaration:
    """Validates what the connector declares for a scope: `{contrat?, outil?,
    version?, presentes?: {id: {via?, fiabilite?, precision?, modes?}},
    absentes?: {id: raison}}`. A capability unknown to the vocabulary is
    refused (`capacite_inconnue`), as is a capability of another scope
    (`capacite_hors_portee`). A reason is reduced to one line of `RAISON_MAX`
    characters."""
    scopes = tuple(scopes)
    problemes: list[dict] = []

    def pb(field_name: str, problem_value: str, code: str = "champ_invalide") -> None:
        problemes.append({"champ": field_name, "probleme": problem_value, "code": code})

    def known_value(field_name: str, cid: str) -> bool:
        d = vocab.definitions.get(cid)
        if d is None:
            pb(field_name, "capacite inconnue du vocabulaire (GET /v2/capacites)", "capacite_inconnue")
            return False
        if d.portee not in scopes:
            pb(field_name, f"capacite de portee {d.portee}, pas {' ou '.join(scopes)}",
               "capacite_hors_portee")
            return False
        return True

    version = data.get("version")
    if version is not None and (not isinstance(version, str) or not RE_VERSION.match(version)):
        pb("version", f"version illisible : {version!r}")
        version = None
    contrat = data.get("contrat")
    if contrat is not None and (isinstance(contrat, bool) or not isinstance(contrat, int)):
        pb("contrat", f"entier attendu (lu : {contrat!r})")
        contrat = None
    presentes: dict[str, Capability] = {}
    for cid, v in (data.get("presentes") or {}).items():
        if not known_value(f"presentes.{cid}", cid):
            continue
        v = v if isinstance(v, Mapping) else {}
        reliab = v.get("fiabilite") or "observe"
        if reliab not in RELIABILITIES:
            pb(f"presentes.{cid}.fiabilite", f"l'une de {', '.join(RELIABILITIES)}")
            continue
        fields = {}
        for c in ("via", "precision"):
            x = v.get(c)
            if x is not None and (not isinstance(x, str) or len(x) > TEXTE_MAX):
                pb(f"presentes.{cid}.{c}", f"texte de {TEXTE_MAX} caracteres au plus")
                x = None
            fields[c] = x
        modes = v.get("modes")
        if modes is not None:
            if (not isinstance(modes, list) or len(modes) > MODES_MAX
                    or not all(isinstance(m, str) and RE_MODE.match(m) for m in modes)):
                pb(f"presentes.{cid}.modes",
                   f"une liste de {MODES_MAX} identifiants au plus ([a-z][a-z0-9_]*)")
                modes = None
        fields["modes"] = tuple(dict.fromkeys(modes or ()))
        presentes[cid] = Capability(id=cid, fiabilite=reliab, **fields)
    absentes: dict[str, str] = {}
    for cid, raison in (data.get("absentes") or {}).items():
        if not known_value(f"absentes.{cid}", cid):
            continue
        if cid in presentes:
            pb(f"absentes.{cid}", "a la fois presente et absente")
            continue
        r = " ".join(str(raison).split())[:REASON_MAX] if isinstance(raison, str) else ""
        if not r:
            pb(f"absentes.{cid}", "une raison, sur une ligne")
            continue
        absentes[cid] = r
    if problemes:
        raise InvalidDeclaration(problemes)
    outil = data.get("outil")
    return Declaration(presentes=_frozen(presentes), absentes=_frozen(absentes), contrat=contrat,
                       outil=outil if isinstance(outil, str) else None, version=version,
                       declare_le=now_value)


# -- the computation: the intersection ----------------------------------------------------------

UNDECLARED = {
    "session": ("non déclarée : le connecteur de sa machine ne déclare pas cette session "
                "(connecteur absent ou arrêté)"),
    "installation": "non déclarée : aucun connecteur ne déclare cet outil sur ce poste",
    "machine": "non déclarée : aucun connecteur sur ce poste",
    "compte": "aucun compte rattaché à la session",
}


def _according_to(d: Definition, decl: Optional[Declaration], without: str) -> State:
    """What ONE declaration says about a capability; `sans`: the reason when
    nothing is declared."""
    def no(raison: str) -> State:
        return State(d.id, NO, raison=raison, niveau=d.portee)

    if decl is None:
        return no(without)
    if decl.contrat != CONTRACT_KEY:
        return no("déclaration d'avant le contrat actuel (contrat "
                   f"{decl.contrat if decl.contrat is not None else 'absent'}, attendu "
                   f"{CONTRACT_KEY}) : en attente du connecteur de la machine")
    if d.id in decl.absentes:
        return no(decl.absentes[d.id])
    if d.id in decl.presentes:
        return State(d.id, YES, capacite=decl.presentes[d.id])
    return no("non déclarée par le connecteur")


def _state(d: Definition, s: SessionView, installation: Optional[Installation],
          machine: Optional[Machine], account: Optional[Account]) -> State:
    if s.terminee:
        return State(d.id, NO, raison="la session est terminée", niveau="session")
    if d.portee == "session":
        return _according_to(d, s.poste, UNDECLARED["session"])
    if d.portee == "installation":
        return _according_to(d, installation.declaration if installation else None,
                      UNDECLARED["installation"])
    if d.portee == "machine":
        return _according_to(d, machine.declaration if machine else None, UNDECLARED["machine"])
    if account is None:
        return State(d.id, NO, raison=UNDECLARED["compte"], niveau="compte")
    return _according_to(d, account.declaration, "le connecteur ne déclare pas ce compte")


def effective_capabilities(vocab: Vocabulary, session: SessionView,
                         installation: Optional[Installation] = None,
                         machine: Optional[Machine] = None,
                         account: Optional[Account] = None) -> tuple[State, ...]:
    """The effective capabilities of a session: for each capability of the
    vocabulary, in its order, "yes" or "no, because". Pure."""
    return tuple(_state(d, session, installation, machine, account)
                 for d in vocab.definitions.values())


def declared_states(vocab: Vocabulary, decl: Optional[Declaration], portee: str) -> dict:
    """The view `{id: {etat, …}}` of ONE declaration (a machine, an
    installation), for the capabilities of its scope. Pure."""
    return {d.id: _according_to(d, decl, UNDECLARED[portee]).vue()
            for d in vocab.definitions.values() if d.portee == portee}


def vue(states: Iterable[State]) -> dict:
    """The full shape: `{id: {etat, …object | raison, niveau}}`."""
    return {e.id: e.vue() for e in states}


def summary(states: Iterable[State]) -> dict:
    """The short shape (participants of a thread): `{oui: [ids],
    non: {id: raison}}`."""
    states = tuple(states)
    return {"oui": [e.id for e in states if e.oui],
            "non": {e.id: e.raison for e in states if not e.oui}}


# -- warn before inviting or writing -------------------------------
#
# What the user must know BEFORE inviting a session or writing to it: it will not
# be woken up (capability `agora/session.wake.push` is "no"), it has paused its
# push, or the agent has no open session. Informative.

WAKEUP = "agora/session.wake.push"
# Reason of the wake-up of a cursor-ide session served by hooks (not a delivery
# failure). The warning reuses this sentence, without "ne sera pas reveillee"
# (will not be woken up) or "aucun livreur" (no delivery process).
IDE_TURN = "reçoit au prochain tour de l'IDE"


def target_name(name: str, code: Optional[str] = None, role: Optional[str] = None) -> str:
    """The short name of a target in a warning: `nom « role »` (otherwise
    `« code »`) for a session, the agent name alone otherwise."""
    sess = role or code
    return f"{name} « {sess} »" if sess else name


def wakeup_warning(nom: str, agent_type: str, summary_: Optional[dict], *,
                         on_pause: bool = False, sessionless: bool = False) -> Optional[str]:
    """One line, or None if nothing prevents the wake-up. `resume_`: the short
    shape of capabilities (`resume`); None: a human, or a target nothing is
    known about (never warned). In order: no open session (nothing is known
    about the next one), then never woken up (with the reason the connector
    gives), then the pause."""
    if summary_ is None:
        return None
    if sessionless:
        return f"{nom} n'a aucune session ouverte : il ne lira qu'à sa prochaine session"
    no = summary_.get("non") or {}
    if WAKEUP in no:
        raison = no.get(WAKEUP)
        # Hooks deliver on the next turn. That is not "aucun livreur a l'ecoute" (no
        # delivery process listening).
        if raison == IDE_TURN:
            return f"{nom} {IDE_TURN}"
        return f"{nom} ne sera pas réveillée par Agora" + (f" : {raison}" if raison else "")
    if on_pause:
        return f"{nom} est en pause (poussée suspendue) : ne sera pas réveillé avant sa reprise"
    return None


# -- neither reachable nor spawnable: not invitable --------------------------
#
# The user expected such agents not to be selectable in the pickers. An agent
# WITHOUT an open session is only invitable if the tool of its installation can
# be spawned by its machine's connector (capability `agora/host.session.spawn` is
# "yes"); otherwise nobody would ever read the invitation. An open session, or a
# human, is not concerned. Source of truth: the installation's declaration, never
# a list of tools ("not declared" counts as "no").

SPAWN = "agora/host.session.spawn"


def installation_state(vocab: Vocabulary, cid: str,
                      installation: Optional[Installation]) -> Optional[State]:
    """The state of an installation-scope capability for a tool on a host,
    outside any session; None if the vocabulary does not know it or if it is
    not installation-scoped. Pure."""
    d = vocab.definitions.get(cid)
    if d is None or d.portee != "installation":
        return None
    return _according_to(d, installation.declaration if installation else None,
                  UNDECLARED["installation"])


def unavailable(agent_type: str, outil: str, machine: str, *, sessionless: bool,
                 spawn: Optional[State]) -> Optional[str]:
    """Why an agent is not invitable, in one line; None if it is (human,
    application, open session, or spawnable tool). An application writes on
    its own and is never woken up or spawned, so its invitation need not be
    read. `lancer`: the state of `LANCER` for its installation
    (`etat_installation`); None (capability absent from the vocabulary) counts
    as "no". Pure."""
    if agent_type in ("humain", "application") or not sessionless:
        return None
    if spawn is not None and spawn.oui:
        return None
    raison = (spawn.raison if spawn is not None
              else f"capacité {SPAWN} absente du vocabulaire d'Agora")
    return (f"aucune session ouverte, et {outil} ne peut pas être lancé par Agora sur "
            f"{machine} : {raison}")


# -- accounts: key, identifier, merge (pure functions, no database here)
# ------------------------------------------------

RESERVED_SEGMENTS = ("machine", "ancien")
RE_SEGMENT = re.compile(r"^[A-Za-z0-9._-]{1,80}$")


def local_key(provider: str, machine: str) -> str:
    """The key of an account the provider does not identify: local to the
    host."""
    return f"{provider}:machine:{machine}"


def local_machine(key_value: Optional[str]) -> Optional[str]:
    """The host of a local account key (`<f>:machine:<poste>`), otherwise
    None."""
    p = (key_value or "").split(":", 2)
    return p[2] if len(p) == 3 and p[1] == "machine" and p[2] else None


def account_key(provider: str, identifier: Optional[str], machine: str) -> str:
    """The key of an account pushed by `machine`: the provider's stable
    identifier if it gives one, otherwise the key local to the host."""
    return identifier or local_key(provider, machine)


def refused_identifier(provider: str, identifier: Optional[str]) -> Optional[str]:
    """Why an identifier pushed by a connector is refused (None: it holds up):
    it starts with its provider, its segments are simple, and it does not take
    a shape only Agora sets (`<f>:machine:…`). Pure."""
    if identifier is None:
        return None
    parts = identifier.split(":")
    if parts[0] != provider or not 2 <= len(parts) <= 5:
        return f"identifiant attendu sous la forme {provider}:<id>…"
    if parts[1] in RESERVED_SEGMENTS:
        return f"« {provider}:{parts[1]}:… » est reserve a Agora (compte local)"
    if not all(RE_SEGMENT.match(x) for x in parts[1:]):
        return "segments de l'identifiant : lettres, chiffres, . _ -"
    return None


def _date(v) -> str:
    return str(v or "")


# The main machine of an account. An account seen by several machines is attached
# to only one: the one that reads its quota and under which the Machines screen
# shows it. Rule: the current main machine stays as long as it still declares the
# account (seen less than RELEVE ago); otherwise the first machine that declares
# it takes over. With no main machine set yet (accounts from before this rule),
# the machine that made the last measure, if alive; otherwise the one declaring
# it.
SUCCESSOR = timedelta(minutes=30)


def live_main(hosts: dict, machine: Optional[str], now: datetime) -> bool:
    """Does machine `machine` still declare the account (its view in `postes`
    is less than RELEVE old)? Pure."""
    p = (hosts or {}).get(machine) if machine else None
    if not isinstance(p, dict) or not p.get("vu_le"):
        return False
    try:
        return now - clock.parse(p["vu_le"]) < SUCCESSOR
    except ValueError:
        return False


def main_machine(hosts: dict, in_place: Optional[str], latest_metric: Optional[str],
                       machine: str, now: datetime) -> str:
    """The main machine after a declaration by `machine` (already in
    `postes`): `en_place` (current one) if alive, otherwise `derniere_mesure`
    (older accounts) if alive, otherwise `machine`. Pure."""
    for m in (in_place, None if in_place else latest_metric):
        if m and live_main(hosts, m, now):
            return m
    return machine


def main_end(hosts: dict, main_one: Optional[str]) -> Optional[datetime]:
    """When another machine will be able to take over the account: the main
    one's last view + RELEVE; None if unreadable. Pure."""
    p = (hosts or {}).get(main_one) if main_one else None
    try:
        return clock.parse(p["vu_le"]) + SUCCESSOR if isinstance(p, dict) else None
    except (KeyError, TypeError, ValueError):
        return None


BROWSER = "agora/host.fs.browse"
REASON_ROOTS = "aucune racine confirmée par le propriétaire dans la vue Postes d'Agora"


def bound_roots(decl, confirmed_ones: Iterable[str]) -> Optional[dict]:
    """A machine's declaration, its roots reduced to those the user confirmed;
    without a root, the browser goes to "no". Pure (used by
    `services/capabilities.borner_machine`)."""
    if not isinstance(decl, dict):
        return None
    confirmed_ones = set(confirmed_ones)
    out = dict(decl)
    racines = [r for r in decl.get("racines") or [] if r in confirmed_ones]
    presentes = dict(decl.get("presentes") or {})
    absentes = dict(decl.get("absentes") or {})
    if not racines and BROWSER in presentes:
        presentes.pop(BROWSER)
        absentes[BROWSER] = REASON_ROOTS
    out.update(racines=racines, presentes=presentes, absentes=absentes)
    return out


def merge_hosts(a: dict, b: dict) -> dict:
    """The hosts of two merged accounts: for each host, its most recent view
    (`vu_le`). Pure."""
    out = {m: dict(p) for m, p in (a or {}).items()}
    for m, p in (b or {}).items():
        if m not in out or _date(p.get("vu_le")) > _date(out[m].get("vu_le")):
            out[m] = dict(p)
    return out


RE_QUOTA_SCOPE = re.compile(r"^[a-z0-9][a-z0-9._-]{0,39}$")
# Grace period before purging a quota window that disappeared from successful reads.
QUOTA_PURGE_GRACE = timedelta(hours=6)


def normalize_scope(value: Optional[str]) -> str:
    """Normalizes a quota scope to lowercase (`""` for account-wide limits). Pure."""
    if value is None:
        return ""
    return str(value).strip().lower()


def quotas_to_purge(existing: Iterable[Mapping], received: Iterable[Mapping],
                    now: datetime, grace: timedelta = QUOTA_PURGE_GRACE) -> list[tuple[str, str]]:
    """Returns sorted `(scope, window)` pairs to delete after a successful quota
    read: any existing limit absent from `received` whose reset time has already
    passed (`resets_at <= now`) or whose last measurement lags behind `now` by
    more than `grace` (6 h). Never purges when `received` is empty. Pure."""
    received_list = list(received or ())
    if not received_list:
        return []
    seen = {(normalize_scope(q.get("scope")), str(q["fenetre"])) for q in received_list}
    stale: list[tuple[str, str]] = []
    for row in existing or ():
        key = (normalize_scope(row.get("scope")), str(row["fenetre"]))
        if key in seen:
            continue
        expired = False
        reset_raw = row.get("remise_le")
        if reset_raw:
            try:
                if clock.parse(str(reset_raw)) <= now:
                    expired = True
            except ValueError:
                pass
        if not expired:
            measured_raw = row.get("mesure_le")
            if measured_raw:
                try:
                    if (now - clock.parse(str(measured_raw))) > grace:
                        expired = True
                except ValueError:
                    pass
        if expired:
            stale.append(key)
    return sorted(set(stale))


def merge_quotas(a: list[dict], b: list[dict]) -> list[dict]:
    """The windows of two merged accounts: for each `(scope, window)`, the
    freshest measure (`mesure_le`), with its machine. Pure; ordered by
    `(scope, window)`."""
    by: dict[tuple[str, str], dict] = {}
    for q in list(a or []) + list(b or []):
        sc = normalize_scope(q.get("scope"))
        key = (sc, q["fenetre"])
        if key not in by or _date(q.get("mesure_le")) > _date(by[key].get("mesure_le")):
            entry = dict(q)
            if "scope" in entry or sc:
                entry["scope"] = sc
            by[key] = entry
    return [by[k] for k in sorted(by)]


# -- per-repository approval ----------------------------------------
#
# The tools whose connector itself sets trust in a repository (claude-code:
# `hasTrustDialogAccepted`; cursor-agent: `--trust`). For them, spawning in a
# repository and giving it trust is only allowed if the repository's box is
# ticked (choice `depot`, key: `lancement.cle_depot`).
TRUST_TOOLS = do.with_("confiance_depot")   # the tool's sheet
# A confirmed root may carry the option "trust new repositories" (choice
# `racine_confiance`, key: the root): every repository under it is approved
# without any action, even if created later, except a repository explicitly
# unticked (`exclu`).
#
# Who ticked, for a repository taken over from Claude Code's trust list.
BY_CLAUDE_TRUST = "reprise de la confiance de Claude Code"


def already_approved_repositories(installations: Iterable[Mapping]) -> list[tuple[int, str]]:
    """The initial state of the boxes (database migration): the repositories
    Claude Code already trusted on a host, as its connector last declared them
    (`depots_detail`, `a_approuver` false: read in Claude Code's trust file by
    the older connector). Neither cursor-agent (its trust came from the root),
    nor an absent or excluded tool. -> [(machine_id, cle)], without
    duplicates, in order. Pure."""
    out, seen_ones = [], set()
    for i in installations or []:
        decl = i.get("capacites")
        if i.get("outil") != "claude-code" or not isinstance(decl, Mapping) \
                or decl.get("etat") in ("absent", "exclu"):
            continue
        for d in decl.get("depots_detail") or []:
            if not isinstance(d, Mapping) or d.get("a_approuver") is not False:
                continue
            key_value = key_repository(d.get("chemin"))
            if key_value is not None and (i["machine_id"], key_value) not in seen_ones:
                seen_ones.add((i["machine_id"], key_value))
                out.append((i["machine_id"], key_value))
    return out


def trusted_roots(choice_of_machine: Optional[Mapping]) -> list[str]:
    """The confirmed roots that carry the option "trust new repositories".
    Pure."""
    c = choice_of_machine or {}
    option = c.get("racine_confiance") or {}
    return [r for r, e in (c.get("racine") or {}).items()
            if e == "confirme" and option.get(r) == "confirme"]


def repository_approval(key_value: Optional[str], choice_of_machine: Optional[Mapping]
                      ) -> tuple[bool, Optional[str]]:
    """Is the repository with key `cle` (`cle_depot`) approved? -> (approved,
    the root that approves it without action, or None). Its box is
    authoritative (`confirme` yes, `exclu` no); without a box, it is approved
    if under a trust root (`racines_de_confiance`; by path components,
    case-insensitive on Windows). Pure."""
    if not key_value:
        return False, None
    etat = ((choice_of_machine or {}).get("depot") or {}).get(key_value)
    if etat in ("confirme", "exclu"):
        return etat == "confirme", None
    r = under_root(key_value, trusted_roots(choice_of_machine))
    return (True, r) if r is not None else (False, None)


def repository_to_approve(outil: str, repository_details: Iterable[Mapping], repository: str, folder: str,
                      choice_of_machine: Optional[Mapping]) -> Optional[dict]:
    """Does a spawn of `outil` in `depot` (its declared name) or `dossier`
    target an unapproved repository? -> `{depot, cle, chemin}`, or None. Also
    None when Agora cannot tell: a tool that does not set trust, a repository
    without a declared path, a directory outside every declared repository
    (the host then decides from the git root). A directory counts as the
    declared repository that contains it (the deepest one). Pure."""
    if outil not in TRUST_TOOLS:
        return None
    aimed = None
    if repository:
        aimed = next((d for d in repository_details or [] if isinstance(d, Mapping)
                     and d.get("nom") == repository), None)
    elif folder:
        cd = key_repository(folder)
        list_candidates = [d for d in repository_details or [] if isinstance(d, Mapping)
                     and cd and key_repository(d.get("chemin"))
                     and under_root(cd, [key_repository(d.get("chemin"))]) is not None]
        aimed = max(list_candidates, key=lambda d: len(key_repository(d.get("chemin"))), default=None)
    key_value = key_repository(aimed.get("chemin")) if aimed else None
    if key_value is None or repository_approval(key_value, choice_of_machine)[0]:
        return None
    return {"depot": aimed.get("nom"), "cle": key_value, "chemin": aimed.get("chemin")}
