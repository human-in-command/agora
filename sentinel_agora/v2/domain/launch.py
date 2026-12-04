"""Spawn a session from a thread, and end it.

- a GENERIC Agora action: "spawn a session of such tool, in such repository,
  with such role (and a brief), from such thread". HOW the tool spawns it is a
  detail of its connector, on the host;
- only a host that installed the host service (the `agora` client) declares
  `agora/host.session.spawn` (and `agora/session.terminate`): without it, no
  button;
- safeguards: any actor can spawn, everything is recorded (table `actions`,
  system line in the thread), general switch `actions.actif`. Owner decision
  ("I prefer everything to be allowed and restricted afterwards", as long as
  everything is recorded): no more depth limit; a session spawned by Agora
  spawns others, and the cascade stays recorded (`profondeur`, depth).

Everything here is pure (no database, no network): instant unit tests
(`test_lancement.py`). The service (`services/lancement.py`) reads the database
and applies.
"""

from __future__ import annotations

import posixpath
import re
from dataclasses import dataclass
from datetime import datetime, timedelta
from typing import Callable, Iterable, Mapping, Optional

from .. import clock
from . import model_descriptions as dm
from . import integration as di
from . import tools as do
from .action import IN_PROGRESS, OPEN_STATES, DONE, REJECTED, never_taken
from .declaration import ROLE_MAX  # single constant (re-exported).
from .metrics import RE_MODELE
from .ownership import their_own, owns
from .refus import RefusDomaine

TYPE_LAUNCH = "agora/host.session.spawn"
TYPE_TERMINATE = "agora/session.terminate"
# List the subdirectories under the host's allowed roots (directory browser of
# the "spawn…" panel). An action like the others (recorded in `actions`), without
# a source thread; executed by the host service itself, not by the tool adapter.
TYPE_BROWSE = "agora/host.fs.browse"
# Change the reasoning effort of a LIVE session: it takes effect on the next
# turn, the tool applies it to its engine (zcode: session/setThoughtLevel). Same
# pattern as terminate: the tool key (`sessions.session_key`) designates the
# target, `cible_session` the Agora session.
TYPE_EFFORT = "agora/session.effort.set"
TYPES = (TYPE_LAUNCH, TYPE_TERMINATE, TYPE_BROWSE, TYPE_EFFORT)
# The actions shown under the participants of a thread.
TYPES_THREAD = (TYPE_LAUNCH, TYPE_TERMINATE)

# The brief's ceiling follows that of a message: it goes as an argument of the
# spawn command line, within the wake-up budget. It is read from the
# configuration (`messages.content_max`) and arrives here as an argument: the
# domain stays pure, like `actif`.
# A repository name as the host declares it (key of its configuration).
RE_REPOSITORY = re.compile(r"^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$")
PATH_MAX = 1024
REPOSITORY_SOURCES = ("configuration", "session", "racine")

# A tool's model catalogue, as the connector declares it in its installation. A
# model is written in its tool's dialect (Claude Code: the Anthropic identifier
# "claude-opus-5-5"; ZCode: "providerId/modelId"): the same `RE_MODELE` as the
# `sessions.modele` measure, so that what is requested at spawn can be matched in
# what is served. A described entry carries a short label and the tool's default;
# a bare string, the common case, gives the identifier. cursor-agent declares the
# whole catalogue of its account (256 models measured, labels up to 48
# characters, "(NO ZDR)" included): the earlier bounds (32, 40) kept an eighth of
# it.
MODELS_MAX = 300
LABEL_MODEL_MAX = 60
# The shape of any sub-capability (`modes` of a present capability;
# `domain/capabilities` takes it from here). There are no SPAWN modes any more
# (cursor-agent's `plan` and `ask` were removed); those of
# `agora/session.terminate` remain.
RE_MODE = re.compile(r"^[a-z][a-z0-9_]{0,19}$")
# The reason for refusing a `mode` still sent at spawn (an older client), by
# owner decision. The string returned names nobody (glossary, `test_audit_s8`).
REMOVED_MODES = ("spawn modes have been removed (decision of 20/10): "
                 "every spawned session runs as a full agent")
# The context window the host declares for a model: the reasonable bound of the
# measure ceiling (`CONTEXTE_PLAFOND` of `domain/metrics`: a window IS a maximum
# context), a safeguard for the route as for normalization.
MODEL_WINDOW_MAX = 100_000_000

# A refused action stays shown under the participants during this window, long
# enough to act (relaunch, look), then folds away: the thread already keeps the
# trace (typed system line).
WINDOW_REFUSAL_S = 3600  # one hour, a simple window


def actionable(etat: str, fini_le: Optional[str], now: datetime,
                parse: Callable[[str], datetime]) -> bool:
    """A thread action shows under the participants only as long as it is
    ACTIONABLE: open (requested, running on the host), or refused less than an
    hour ago. Finished or old traces fold away: the thread itself already tells
    them, each spawn and each end writes its typed system line there. Pure:
    `parse` reads `fini_le` (the clock does not enter `domain`)."""
    if etat in OPEN_STATES:
        return True
    if etat != REJECTED or fini_le is None:
        return False
    return (now - parse(fini_le)).total_seconds() <= WINDOW_REFUSAL_S


class Refusal(ValueError):
    """A refused spawn or end: `code` (API error), `pourquoi` (why)."""

    def __init__(self, code: str, why_text: str, statut: int = 422):
        super().__init__(why_text)
        self.code = code
        self.why_text = why_text
        self.statut = statut


def own_roles(roles, refs: Iterable[str]) -> dict:
    """The roles passed along with the participants of a new thread,
    `{ref: role}`: one ref per agent WITHOUT an open session, that Agora will
    spawn into the thread. One line, at most ROLE_MAX (the spawn's role becomes
    the session's name); a ref outside `refs` is refused: a role is only set
    for a requested participant. Pure."""
    if not roles:
        return {}
    if not isinstance(roles, Mapping):
        raise Refusal("champ_invalide", "roles: {ref: role}, expected an object")
    autorisees = set(refs)
    out: dict = {}
    for ref, role in roles.items():
        if not isinstance(ref, str) or ref not in autorisees:
            raise Refusal("champ_invalide",
                        f"roles: \"{ref}\" is not one of the requested participants.")
        r = role.strip() if isinstance(role, str) else ""
        if not r or len(r) > ROLE_MAX or "\n" in r or "\r" in r:
            raise Refusal("champ_invalide",
                        f"roles[{ref}]: one line, {ROLE_MAX} characters at most.")
        out[ref] = r
    return out


def own_models(modeles, refs: Iterable[str]) -> dict:
    """The models chosen when spawning the sessions Agora will spawn at thread
    creation, `{ref: model}`: the same contract as `roles_propres`: one ref per
    agent WITHOUT an open session that Agora will spawn into the thread; the
    model in the tool's dialect (`RE_MODELE`). `""` (explicit empty) is allowed
    and keeps the TOOL's default; an absent ref gets Agora's default. Pure."""
    if not modeles:
        return {}
    if not isinstance(modeles, Mapping):
        raise Refusal("champ_invalide", "modeles: {ref: model}, expected an object")
    autorisees = set(refs)
    out: dict = {}
    for ref, modele in modeles.items():
        if not isinstance(ref, str) or ref not in autorisees:
            raise Refusal("champ_invalide",
                        f"modeles: \"{ref}\" is not one of the requested participants.")
        m = modele.strip() if isinstance(modele, str) else None
        if m == "":
            out[ref] = ""
            continue
        if not m or len(m) > 100 or not RE_MODELE.match(m):
            raise Refusal("champ_invalide",
                        f"modeles[{ref}]: a tool model identifier "
                        "(1 to 100 characters, no spaces)")
        out[ref] = m
    return out


def reject_modes(modes) -> None:
    """The `modes` (`{ref: mode}`) an older client still passes at thread
    creation. Absent, or every value empty or blank: nothing (the full agent,
    which is what they meant); a mode set: the `mode_retire` refusal
    (`refuser_mode`). Pure."""
    if not modes:
        return
    if not isinstance(modes, Mapping):
        raise Refusal("champ_invalide", "modes: removed, omit this field")
    for mode in modes.values():
        reject_mode(mode)


@dataclass(frozen=True)
class Offer:
    """What a host can spawn: an installed tool that declares
    `host.session.spawn`, its allowed repositories, and whether it can
    terminate."""
    installation_id: int
    machine: str
    outil: str
    depots: tuple[str, ...]
    terminer: bool
    permission: Optional[str] = None
    via: Optional[str] = None
    # The detail of the repositories (name, path, source, a_approuver), the roots of
    # the browser, and whether it can browse.
    depots_detail: tuple = ()
    racines: tuple[str, ...] = ()
    parcourir: bool = False
    # The tool's model catalogue (normalized `{id, libelle, defaut, fenetre?}`);
    # empty: the tool declared no choice, only the tool's default is offered. The
    # declared window, for the context gauge of the tool's sessions.
    modeles: tuple[dict, ...] = ()
    # The owner of the host's machine (never shown: one only sees one's own offers).
    proprietaire: Optional[int] = None
    # The integration level (`domain/integration.niveau`).
    niveau: int = 0
    # The keys of the ticked repositories that the tool's last discovery no longer
    # declares (`depots_manquants`), never shown: a spawn towards them is refused
    # `depot_manquant`.
    manquants: tuple[str, ...] = ()

    def vue(self, defauts: Optional[Mapping] = None) -> dict:
        """`modele_agora`, Agora's default model for the tool (`defauts`:
        `actions.modeles_par_defaut`) if it is in this host's catalogue,
        otherwise None."""
        return {"installation_id": self.installation_id, "machine": self.machine,
                "outil": self.outil, "depots": list(self.depots),
                "depots_detail": [dict(d) for d in self.depots_detail],
                "racines": list(self.racines), "parcourir": self.parcourir,
                "terminer": self.terminer, "permission": self.permission, "via": self.via,
                "modeles": [dict(m) for m in self.modeles],
                "modele_agora": model_agora(self.outil, defauts, self.modeles),
                **di.fields(self.outil, self.niveau)}


# A Windows path with a drive letter, `C:\…` or `C:/…` (never
# `\\server\…`, `\\?\…` nor `C:relative`).
RE_READER = re.compile(r"[A-Za-z]:[\\/]")
_WINDOWS_FORBIDDEN = set('<>:"|?*')


def windows_path(v) -> Optional[str]:
    """An absolute Windows path already canonical in form (drive letter,
    backslashes or not, no empty component, `.` or `..`, no trailing separator
    except at the drive root, no control character or character forbidden by
    NTFS); None otherwise. Keeps the original writing. Pure."""
    if not isinstance(v, str) or len(v) > PATH_MAX or not RE_READER.match(v):
        return None
    if any(ord(c) < 32 for c in v):
        return None
    reste = v[3:]
    if reste and any(p in ("", ".", "..") or _WINDOWS_FORBIDDEN & set(p)
                     for p in re.split(r"[\\/]", reste)):
        return None
    return v


def absolute_path(v) -> bool:
    """The minimal shape of a host path: POSIX (`/…`, the former test,
    unchanged) or clean Windows. Pure."""
    return isinstance(v, str) and (v.startswith("/") or windows_path(v) is not None)


def _windows_key(c: str) -> str:
    return c.replace("/", "\\").casefold()


def clean_path(v) -> Optional[str]:
    """An absolute path already canonical in form (no `..`, `.`, `//`,
    trailing `/` or control character); None otherwise. Pure: does not touch
    the disk (the host resolves links). Windows drive-letter paths too
    (`chemin_windows`)."""
    if not isinstance(v, str) or not v or len(v) > PATH_MAX:
        return None
    if RE_READER.match(v):
        return windows_path(v)
    if any(ord(c) < 32 for c in v) or not v.startswith("/"):
        return None
    if posixpath.normpath(v) != v or v.startswith("//"):
        return None
    return v


def key_repository(chemin) -> Optional[str]:
    """The key of a repository in the host's choices (kind `depot`): its clean
    path (`chemin_propre`); on Windows, backslashes and lower case (NTFS
    ignores case: `CleWindows` of the connector). Never `/` or a drive root.
    None if unreadable. Pure."""
    c = clean_path(chemin)
    if c is None or c == "/" or (RE_READER.match(c) and len(c) <= 3):
        return None
    return c.replace("/", "\\").lower() if RE_READER.match(c) else c


def under_root(chemin: str, racines: Iterable[str]) -> Optional[str]:
    """The root (among `racines`) that contains `chemin`, or None. Compared by
    components (`/home/a` does not contain `/home/ab`). Pure. Two Windows paths
    compare case-insensitively, both slashes being equivalent; a Windows path
    is never under a POSIX root, nor the reverse."""
    windows = RE_READER.match(chemin) is not None
    for r in racines:
        if (RE_READER.match(r) is not None) != windows:
            continue
        if windows:
            c, k = _windows_key(chemin), _windows_key(r)
            if c == k or c.startswith(k.rstrip("\\") + "\\"):
                return r
        elif chemin == r or chemin.startswith(r.rstrip("/") + "/"):
            return r
    return None


def missing_repositories(depots_detail: Iterable[Mapping], chosen_repositories: Optional[Mapping]
                     ) -> tuple[str, ...]:
    """The keys of the ticked repositories (`confirme` among the host's `depot`
    choices, by `cle_depot` key) that no row of `depots_detail` (the last
    discovery) declares: deleted, moved, or outside discovery. Their box stays;
    they come back if they reappear. Sorted. Pure."""
    declarations = {key_repository(d.get("chemin")) for d in depots_detail or []
                if isinstance(d, Mapping)}
    return tuple(sorted(k for k, e in (chosen_repositories or {}).items()
                        if e == "confirme" and k not in declarations))


def repository_manquant(depot: str, dossier: str, offer: Offer) -> Optional[str]:
    """The key of the missing repository (`offre.manquants`) a spawn targets,
    or None. By its name (the last component of the key, compared like
    `depot_permis`); by a directory inside it, unless a deeper declared
    repository contains it. Pure."""
    if depot:
        cible = _repository_key(depot)
        return next((k for k in offer.manquants
                     if _repository_key(re.split(r"[\\/]", k)[-1]) == cible), None)
    cd = key_repository(dossier)
    if cd is None:
        return None
    missing_one = max((k for k in offer.manquants if under_root(cd, [k]) is not None),
                 key=len, default=None)
    if missing_one is None:
        return None
    declared = max((k for k in (key_repository(d.get("chemin")) for d in offer.depots_detail
                               if isinstance(d, Mapping))
                   if k and under_root(cd, [k]) is not None), key=len, default="")
    return missing_one if len(missing_one) > len(declared) else None


def refusal_manquant(key_value: str, machine: str) -> Refusal:
    return Refusal("depot_manquant",
                 f"repository {key_value} is ticked on {machine} but missing from the host's "
                 "latest discovery (deleted or moved?): it is no longer offered for spawning. "
                 "Its checkbox is kept: it will return if it reappears", 409)


def declared_repositories(raw: Iterable) -> tuple[list[str], list[dict]]:
    """The host's declaration -> (names, detail). An older host sends names
    only; a newer one sends objects {nom, chemin, source, a_approuver}. Names
    outside `RE_DEPOT`, duplicates and malformed paths are discarded. Pure."""
    names, detail = [], []
    for d in raw or []:
        if isinstance(d, str):
            d = {"nom": d}
        if not isinstance(d, Mapping):
            continue
        nom = d.get("nom")
        if not isinstance(nom, str) or not RE_REPOSITORY.match(nom) or nom in names:
            continue
        chemin = clean_path(d.get("chemin")) if d.get("chemin") is not None else None
        source = d.get("source") if d.get("source") in REPOSITORY_SOURCES else None
        names.append(nom)
        detail.append({"nom": nom, "chemin": chemin, "source": source,
                       "a_approuver": bool(d.get("a_approuver"))})
    return names, detail


def roots_declarees(raw: Iterable) -> list[str]:
    """The browser's roots as the host declares them: canonical absolute paths,
    without duplicates, never `/` (the whole disk). Pure."""
    out = []
    for r in raw or []:
        r = clean_path(r)
        if r and r != "/" and r not in out:
            out.append(r)
    return out


def models_declared(raw: Iterable) -> list[dict]:
    """The host's declaration -> the normalized catalogue `[{id, libelle,
    defaut, fenetre}]`, in the connector's order, at most `MODELES_MAX`
    entries. An entry: the identifier alone (string), or a table `{id,
    libelle?, defaut?, fenetre?}`. Unreadable entries (id outside
    `RE_MODELE`, unknown shape) and duplicates are discarded; only the FIRST
    default wins. A bounded integer `fenetre` (`1 .. FENETRE_MODELE_MAX`) is
    kept as is, any other value (null, boolean, out of bounds) is discarded.
    Tolerant like `depots_declares`: a partly unreadable catalogue does not
    refuse an older connector's declaration. Pure."""
    out: list[dict] = []
    seen_ids: set[str] = set()
    default_taken = False
    if isinstance(raw, str) or not isinstance(raw, (list, tuple)):
        return out
    for m in raw:
        if isinstance(m, str):
            m = {"id": m}
        if not isinstance(m, Mapping):
            continue
        mid = m.get("id")
        if not isinstance(mid, str) or not RE_MODELE.match(mid) or mid in seen_ids:
            continue
        libelle = m.get("libelle")
        libelle = (libelle.strip()[:LABEL_MODEL_MAX]
                   if isinstance(libelle, str) and libelle.strip() else None)
        defaut = bool(m.get("defaut")) and not default_taken
        default_taken = default_taken or bool(m.get("defaut"))
        fen = m.get("fenetre")
        fen = (fen if not isinstance(fen, bool) and isinstance(fen, int)
               and 1 <= fen <= MODEL_WINDOW_MAX else None)
        # Connectors <= 0.1.169 evaluated `modelMatch` as a substring on zcode-builtin
        # rev >= 48 (`glm-5` overrode `GLM-5.4` with 200,000 instead of the real window
        # of 1,000,000).
        if fen == 200_000 and dm.key_base_model(mid) == "glm-5.4":
            fen = 1_000_000
        out.append({"id": mid, "libelle": libelle, "defaut": defaut,
                    "fenetre": fen})
        seen_ids.add(mid)
        if len(out) >= MODELS_MAX:
            break
    return out


def reject_mode(mode) -> None:
    """There is no spawn mode any more (cursor-agent's `plan`, `ask` used to be
    offered). Absent, empty or blank: nothing, the session starts as a full
    agent; any other `mode` (an older client): the `mode_retire` refusal (422),
    never silently ignored. Pure."""
    if mode is None or (isinstance(mode, str) and not mode.strip()):
        return
    raise Refusal("mode_retire", REMOVED_MODES)


# The reasoning levels a spawn can request, by tool family. claude-code: those of
# `claude --effort` (CLI 2.1); zcode: any well-formed level, which the tool
# checks against what the model serves (`selectionModele`); an absent family has
# none at spawn (cursor-agent: the level goes with the chosen model). codex: the
# efforts that `model/list` of Codex 0.167 serves ("low…max/ultra"; the middle
# levels are taken from claude, not verified one by one). The protocol types
# effort as free text and each model serves its own: another level ("minimal",
# "none") stays refused until an account has shown it.
# The `efforts` of the families in the tool sheet (`domain/tools.FAMILLES`).
LEVELS_REASONING: Mapping[str, Optional[tuple[str, ...]]] = {
    f: (None if d["efforts"] == "libre" else tuple(d["efforts"]))
    for f, d in do.FAMILIES.items() if "efforts" in d}
RE_REASONING = re.compile(r"^[A-Za-z0-9_][A-Za-z0-9_-]{0,39}$")


def check_reasoning(outil: str, niveau) -> Optional[str]:
    """The reasoning level of a spawn: absent or empty: None (the tool's
    default); otherwise a level the tool's family accepts
    (`NIVEAUX_RAISONNEMENT`), or the `raisonnement_non_permis` refusal.
    Pure."""
    if niveau is None or (isinstance(niveau, str) and not niveau.strip()):
        return None
    n = niveau.strip() if isinstance(niveau, str) else ""
    fam = di.famille(outil)
    if fam not in LEVELS_REASONING:
        raise Refusal("raisonnement_non_permis",
                    f"{outil} does not accept a reasoning level at spawn: "
                    "omit `--effort`, or use another model")
    allowed = LEVELS_REASONING[fam]
    if not RE_REASONING.match(n) or (allowed is not None and n not in allowed):
        raise Refusal("raisonnement_non_permis",
                    f"level \"{niveau}\" is not a valid level for {outil}"
                    + (f" ({', '.join(allowed)})" if allowed else ""))
    return n


# Levels a given model serves, when narrower than its tool family's list (the
# base model key, as `model_descriptions.key_base_model` returns it). A model
# absent here accepts everything its family accepts. GLM has no "medium";
# Flash only turns thinking on or off.
MODEL_LEVELS: Mapping[str, tuple[str, ...]] = {
    "glm-5.4": ("low", "high", "max"),
    "glm-5.3": ("low", "high", "max"),
    "glm-5.3-flash": ("disabled", "enabled"),
}


def model_levels(outil: str, modele) -> Optional[tuple[str, ...]]:
    """The closed list of levels `modele` serves under `outil`, or None when
    nothing narrows the tool family's rule. Pure."""
    if not isinstance(modele, str) or not modele.strip():
        return None
    return MODEL_LEVELS.get(dm.key_base_model(modele))


def check_model_reasoning(outil: str, modele, niveau) -> Optional[str]:
    """`check_reasoning` plus the model's own list: a level the model does not
    serve is refused (`raisonnement_non_permis`). Pure."""
    n = check_reasoning(outil, niveau)
    allowed = model_levels(outil, modele)
    if n is not None and allowed is not None and n not in allowed:
        raise Refusal("raisonnement_non_permis",
                      f"level \"{n}\" is not served by model {modele} "
                      f"({', '.join(allowed)})")
    return n


def effort_of_catalogue(key_catalogue, modele, outil: str) -> Optional[str]:
    """The reasoning level an arbitration key asks for when the launched model
    id does not carry it (`glm-5.3-high` resolved to `GLM-5.3` -> `high`),
    limited to a model that lists its own levels. None when the default effort
    applies. Pure."""
    if not isinstance(key_catalogue, str) or not isinstance(modele, str):
        return None
    demande = dm.RE_EFFORT_SUFFIX.search(dm.key_model_without_account(key_catalogue))
    if demande is None or dm.RE_EFFORT_SUFFIX.search(dm.key_model_without_account(modele)):
        return None
    if model_levels(outil, modele) is None:
        return None
    try:
        return check_model_reasoning(outil, modele, demande.group(0)[1:].lower())
    except Refusal:
        return None


def _model_entry(table, modele) -> Optional[str]:
    """The level a `model: level` table sets for `modele` (exact id first,
    then the same model without account prefix and effort suffix). Pure."""
    if not isinstance(table, Mapping) or not isinstance(modele, str) or not modele.strip():
        return None
    if modele in table:
        return table[modele]
    key = dm.key_model_without_account(modele)
    for k, v in table.items():
        if isinstance(k, str) and dm.key_model_without_account(k) == key:
            return v
    return None


def default_effort(outil: str, modele, par_outil: Optional[Mapping],
                   par_modele: Optional[Mapping]) -> Optional[str]:
    """Agora's default effort level for a spawn of `modele` under `outil`:
    the per-model default, else the per-tool one, else None (the tool's own
    default). `par_modele` is `{tool: {model: level}}`, `par_outil`
    `{tool: level}`. A model default the model cannot serve is skipped, so a
    stale entry never fails a spawn. Pure."""
    entry = _model_entry((par_modele or {}).get(outil), modele)
    if entry is not None:
        try:
            if check_model_reasoning(outil, modele, entry) is not None:
                return entry.strip()
        except Refusal:
            pass
    return (par_outil or {}).get(outil)


# Owner decision: "open a session on such repo" means on the repo, not in a
# worktree. A claude-code session therefore starts WITHOUT isolation
# (`--settings` `worktree.bgIsolation: none`, on the host); isolation is an
# option (`--isolation worktree`), chosen by the scheduler when several agents
# work on the same repository.
ISOLATIONS = ("worktree", "aucune")


def check_isolation(outil: str, valeur) -> Optional[str]:
    """The isolation of a spawn: absent or empty: None (the default: none);
    `aucune`: None too (the default, stated); `worktree`: `worktree`. Specific
    to claude-code (Claude Code sets a worktree for background sessions): any
    value given to another tool is refused (`isolation_non_permise`), never
    ignored. Any other value: `isolation_invalide`. Pure."""
    if valeur is None or (isinstance(valeur, str) and not valeur.strip()):
        return None
    v = valeur.strip() if isinstance(valeur, str) else ""
    if v not in ISOLATIONS:
        raise Refusal("isolation_invalide",
                    f"unknown isolation \"{valeur}\": {' or '.join(ISOLATIONS)}")
    if not do.famille(outil).get("isolation"):
        raise Refusal("isolation_non_permise",
                    f"{outil} has no spawn isolation: `--isolation` is specific to "
                    "claude-code (without this option, the session starts on the repository)")
    return None if v == "aucune" else v


def isolation_successor(parametres: Optional[Mapping]) -> Optional[str]:
    """The isolation of the successor: that of the previous session's spawn
    (`worktree`), otherwise None. Pure."""
    return "worktree" if (parametres or {}).get("isolation") == "worktree" else None


# The families that can change the effort of a LIVE session. zcode only, v1: its
# engine accepts session/setThoughtLevel during a conversation (the Go base of
# the feature, contract PoseRaisonnement); claude-code only knows it at spawn,
# cursor ties the level to the model. The FAMILY decides (di.famille): a zcode
# renamed tomorrow would get it for free.
WARM_EFFORT_FAMILIES = tuple(f for f, d in do.FAMILIES.items() if d.get("effort_chaud"))


def warm_effort(outil: Optional[str]) -> bool:
    """Can the tool change the effort of a live session? The family decides
    (`FAMILLES_EFFORT_CHAUD`). Pure."""
    return di.famille(outil) in WARM_EFFORT_FAMILIES


def warm_effort_refusal(outil: str) -> Refusal:
    """Why `outil` does not change its effort live: claude sets it at spawn
    (the successor takes it over as is), others (cursor) tie it to the model.
    Pure."""
    if di.famille(outil) in LEVELS_REASONING:
        return Refusal("raisonnement_non_permis",
                     f"the effort of a {outil} session is set at spawn, not live; "
                     "its successor inherits it as is")
    return Refusal("raisonnement_non_permis",
                 f"the reasoning level of {outil} is tied to the model chosen at spawn "
                 "(another level requires another model)")


def check_warm_effort(outil: str, niveau) -> str:
    """The new reasoning level of a live session: mandatory (a change without a
    level means nothing), the family must be able to set it live
    (`effort_chaud`), then the same contract as at spawn
    (`verifier_raisonnement`: free text for zcode, the tool checks against the
    served model, its error comes back from the host). Pure."""
    n = niveau.strip() if isinstance(niveau, str) else ""
    if not n:
        raise Refusal("champ_invalide",
                    "raisonnement: the new level is required (empty or missing: nothing "
                    "to change)")
    if not warm_effort(outil):
        raise warm_effort_refusal(outil)
    return check_reasoning(outil, n)


def effort_possible(installation: Optional[Mapping], now: datetime, fenetre_s: float,
                    read_date) -> bool:
    """Can the host of this installation change the effort: capability
    `agora/session.effort.set` declared present, and a live host service (its
    last wait, `mesure_le`, less than `fenetre_s` ago); the pattern of
    `terminaison`. Pure."""
    if installation is None:
        return False
    presentes = (installation.get("capacites") or {}).get("presentes") or {}
    if TYPE_EFFORT not in presentes:
        return False
    return _alive(read_date(installation.get("mesure_le")), now, fenetre_s)


def model_allowed(modele, catalogue: Iterable[Mapping]) -> Optional[str]:
    """The EXACT catalogue identifier matching `modele` (after trimming), or
    None. Pure; like `depot_permis` without case tolerance: a model identifier
    is technical, "GLM-5.3" is not "glm-5.3". If `modele` is a base key (e.g.
    `gemini-4-neon`) without an exact entry, resolves the matching variant of
    the catalogue (the host's default, otherwise `-medium`, otherwise the first
    variant)."""
    m = (modele or "").strip() if isinstance(modele, str) else ""
    if not m:
        return None
    inputs = [e for e in (catalogue or ()) if isinstance(e, Mapping) and isinstance(e.get("id"), str)]
    for e in inputs:
        if e["id"] == m:
            return m
    from .model_descriptions import key_base_model
    if m == key_base_model(m):
        variantes = [e for e in inputs
                     if e["id"].startswith(f"{m}-") and key_base_model(e["id"]) == m]
        if variantes:
            defaut = next((e["id"] for e in variantes if e.get("defaut")), None)
            if defaut:
                return defaut
            medium = next((e["id"] for e in variantes if e["id"] == f"{m}-medium"), None)
            return medium or variantes[0]["id"]
    return None


def model_agora(outil, defauts: Optional[Mapping],
                 catalogue: Iterable[Mapping]) -> Optional[str]:
    """Agora's default model for `outil` (table `actions.modeles_par_defaut`),
    if it is in the catalogue the host declares; otherwise None: the tool then
    serves its own, without error. Pure."""
    if not isinstance(defauts, Mapping):
        return None
    return model_allowed(defauts.get(outil), catalogue)


# Where a spawn's model comes from, as data of its `lancement` line
# (`modele_source`): Agora's default, an explicit choice, automatic arbitration,
# or no imposed model (the tool serves its own).
AGORA_MODEL, REQUESTED_MODEL, TOOL_MODEL, ARBITRATION_MODEL = (
    "agora", "demande", "outil", "arbitrage")


def _alive(seen_at: Optional[datetime], now: datetime, fenetre_s: float) -> bool:
    return seen_at is not None and (now - seen_at).total_seconds() <= fenetre_s


def offers(installations: Iterable[Mapping], now: datetime, fenetre_s: float,
           read_date, machines: Optional[Mapping] = None) -> list[Offer]:
    """The installations that offer spawning: `host.session.spawn` declared
    present, at least one repository (or the browser), and a live connector
    (its last wait for actions, `mesure_le`, less than `fenetre_s` ago). A
    host that is off offers nothing: the button does not promise what nobody
    will do. `machines`: `{machine_id: declaration}` of the connector (the
    browser `agora/host.fs.browse` and its roots belong to the MACHINE)."""
    out = []
    for i in installations:
        decl = i.get("capacites") or {}
        presentes = decl.get("presentes") or {}
        if TYPE_LAUNCH not in presentes:
            continue
        names, detail = declared_repositories(decl.get("depots_detail") or decl.get("depots") or [])
        dm_ = (machines or {}).get(i.get("machine_id")) or {}
        racines = tuple(roots_declarees(dm_.get("racines") or []))
        parcourir = TYPE_BROWSE in (dm_.get("presentes") or {}) and bool(racines)
        if (not names and not parcourir) \
                or not _alive(read_date(i.get("mesure_le")), now, fenetre_s):
            continue
        out.append(Offer(installation_id=i["id"], machine=i["machine"], outil=i["outil"],
                         depots=tuple(names), terminer=TYPE_TERMINATE in presentes,
                         permission=decl.get("permission"),
                         via=(presentes.get(TYPE_LAUNCH) or {}).get("via"),
                         depots_detail=tuple(detail), racines=racines if parcourir else (),
                         parcourir=parcourir,
                         # The catalogue, re-normalized on read (an older declaration has none). Removed
                         # models (Argon) are discarded.
                         modeles=tuple(dm.without_removed(models_declared(decl.get("modeles") or []))),
                         proprietaire=i.get("proprietaire"), niveau=di.niveau(decl)))
    return out


def sort_offers(offers_: Iterable[Offer]) -> list[Offer]:
    """By machine, then the order of `domain/integration.cle`."""
    return sorted(offers_, key=lambda o: (o.machine, *di.key_value(o.outil, o.niveau)))


# -- why a host does not spawn ---------------------------------------

def no_offer_reason(inst: Optional[Mapping], now: datetime, fenetre_s: float, read_date,
                      machines: Optional[Mapping] = None, *, machine: str,
                      outil: str) -> str:
    """Why `machine` does not spawn `outil`, in one sentence with the action to
    fix it: the same rule as `offres`, read the other way round. Found in beta
    testing: a laptop's connector was alive but "claude binary not found"; the
    refusal said "no live host service", and the real reason was only in
    `agora postes --json`. Pure."""
    if inst is None or not (inst.get("capacites") or {}):
        return (f"aucun connecteur n'a déclaré {outil} sur {machine} (outil absent, ou "
                f"poste pas encore installé : agora installer sur {machine})")
    seen = read_date(inst.get("mesure_le"))
    if seen is None:
        return (f"le connecteur de {machine} ne s'est jamais manifesté (service arrêté ? "
                f"agora etat sur {machine})")
    if not _alive(seen, now, fenetre_s):
        minutes = int((now - seen).total_seconds() // 60)
        return (f"le connecteur de {machine} ne s'est pas manifesté depuis {minutes} min "
                f"(poste éteint ou service arrêté ? agora etat sur {machine})")
    decl = inst.get("capacites") or {}
    if TYPE_LAUNCH not in (decl.get("presentes") or {}):
        why_text = (decl.get("absentes") or {}).get(TYPE_LAUNCH) or "sans raison déclarée"
        return (f"le connecteur de {machine} est vivant, mais {outil} n'y sait pas lancer de "
                f"session : {why_text} (agora etat sur {machine} dit quoi faire)")
    names, _ = declared_repositories(decl.get("depots_detail") or decl.get("depots") or [])
    dm_ = (machines or {}).get(inst.get("machine_id")) or {}
    parcourir = TYPE_BROWSE in (dm_.get("presentes") or {}) and bool(
        roots_declarees(dm_.get("racines") or []))
    if not names and not parcourir:
        return (f"{outil} sur {machine} n'a aucun projet découvert ni dossier à parcourir "
                f"(confirmer ses racines dans la vue Postes)")
    return f"{outil} sur {machine} ne lance pas pour l'instant"


def indisponibles(user: Optional[int], installations: Iterable[Mapping],
                  offers_: Iterable[Offer], now: datetime, fenetre_s: float, read_date,
                  machines: Optional[Mapping] = None) -> list[dict]:
    """The DECLARED tools of `utilisateur`'s hosts that do not offer spawning,
    and why: the web interface shows them greyed out with their reason instead
    of hiding them. An installation never declared (no capabilities) is not
    listed. Each carries `famille`, `niveau`, `deprecie`, in the order of
    `trier_offres`. Pure."""
    ont = {(o.machine, o.outil) for o in offers_}
    out = []
    for i in installations:
        if not i.get("capacites") or (i.get("machine"), i.get("outil")) in ont:
            continue
        if not owns(user, i.get("proprietaire")):
            continue
        out.append({"machine": i["machine"], "outil": i["outil"],
                    "raison": no_offer_reason(i, now, fenetre_s, read_date, machines,
                                                machine=i["machine"], outil=i["outil"]),
                    **di.fields(i["outil"], di.niveau(i.get("capacites")))})
    return sorted(out, key=lambda d: (d["machine"], *di.key_value(d["outil"], d["niveau"])))


# -- on whose machines ---------------------------------------------------------
#
# One only spawns, browses and terminates on one's own machines: a machine
# belongs to the user who created its installation code or approved its
# enrollment (`domain/propriete.possede`). Someone else's machine is unknown (404,
# rule 9: no enumeration). The delegated right (`access_grant`) is not
# implemented here.

def offers_of(user: Optional[int], offers: Iterable[Offer]) -> list[Offer]:
    """The offers of `utilisateur`'s hosts (none without a user)."""
    return their_own(user, offers, lambda o: o.proprietaire)


def own_machine(user: Optional[int], machines: Iterable[Mapping], nom: str) -> bool:
    """Does `nom` designate a machine of `utilisateur`? (`machines`: rows
    `{name, proprietaire}`.) Names are unique per owner."""
    return any(m.get("name") == nom and owns(user, m.get("proprietaire"))
               for m in machines)


def check_launch_scope(scope: str) -> None:
    """A spawn starts from a personal thread. From a team thread, the
    `fil_d_equipe` refusal: a session only enters one through its liaison,
    which will apply it; a message of shared origin spawns nothing."""
    if scope != "personal":
        raise Refusal("fil_d_equipe", "a spawn cannot start from a team thread (making an "
                                    "agent available comes through its liaison)", 409)


@dataclass(frozen=True)
class NewThread:
    """A closed-type (`ferme`) thread opened by a spawn.

    At creation, the only participant is the spawner, at session level (the
    service records it as creator). `membres` is empty: no other session is
    invited. `lancer_d_office` is false: the pending spawn is not called
    (`composition._lancer_attentes`, the one that starts "invited to thread
    #N" when a whole agent is invited).

    The spawned session joins when it declares itself. It is the second
    participant: the `participants_insuffisants` guard does not apply (an
    ordinary closed thread would require it from creation)."""

    sujet: str
    but: Optional[str] = None
    type_: str = "ferme"
    membres: tuple = ()
    lancer_d_office: bool = False


def launch_opening_data(qui: str) -> dict:
    """The `ouverture` event of a thread created by a spawn. No `avec`: the
    spawned session has no name yet. The text: « Fil ouvert par X pour y
    lancer une session »."""
    return {"par": "agent", "qui": qui, "type": "ferme", "lancement": True}


def thread_new(sujet: str, but: Optional[str] = None) -> NewThread:
    """Subject (3 to 200) and optional goal (one line, at most 300). Raises
    `RefusDomaine` `champ_invalide`. Does not raise
    `participants_insuffisants`."""
    from . import guard
    from .thread_rules import validate_goal
    if not isinstance(sujet, str):
        sujet = ""
    subject_net = guard.sujet(sujet)
    goal = None
    if isinstance(but, str) and but.strip():
        goal = validate_goal(but)
    return NewThread(sujet=subject_net, but=goal)


def profondeur(launch_of_requester: Optional[Mapping]) -> int:
    """The depth of a request: 1 for a person, the web interface or a session
    opened by hand; that of the action that spawned the requesting session,
    plus one, otherwise. It bounds nothing any more; the `profondeur` column
    records the cascade of spawns."""
    if launch_of_requester is None:
        return 1
    return int(launch_of_requester.get("profondeur") or 1) + 1


def check_folder(offer: Optional[Offer], dossier: str) -> str:
    """A directory chosen in the browser: the host can browse, the path is
    absolute, canonical in form, under one of the roots it declares. Agora does
    not resolve it (it has no disk): the host checks again on the real path
    (links resolved)."""
    if offer is None or not offer.parcourir:
        raise Refusal("pas_de_navigateur",
                    "this host does not declare agora/host.fs.browse: only its repositories "
                    "are allowed", 409)
    own = clean_path(dossier)
    if own is None:
        raise Refusal("dossier_invalide",
                    "dossier: expected an absolute path, without \"..\" or trailing \"/\"")
    if under_root(own, offer.racines) is None:
        raise Refusal("hors_racines",
                    f"folder \"{own}\" is not under any allowed root of the host "
                    f"({', '.join(offer.racines)})")
    return own


def _repository_key(nom) -> str:
    """The comparison key of a repository name: lower case, dashes folded to
    underscores ("Nexus", "nexus", "source-matrix" and "source_matrix" name the
    same repository). Pure."""
    return (nom or "").strip().lower().replace("-", "_")


def repository_allowed(depot, depots: Iterable[str]) -> Optional[str]:
    """The EXACT name of the declared repository matching `depot`, or None. An
    identity may carry "nexus" while the host declares "Nexus", or
    "source-matrix" while it declares "source_matrix": case and
    dash/underscore do not tell two repositories apart (but "nexus" is not
    "nexus2"). Pure: the HOST's name wins, only it knows where it is."""
    cible = _repository_key(depot)
    if not cible:
        return None
    for d in depots or ():
        if _repository_key(d) == cible:
            return d
    return None


def check_launch(*, actif: bool, offer: Optional[Offer], machine: str,
                       outil: str, depot: str,
                       role: str, brief: str, thread_state: str, brief_max: int,
                       dossier: str = "", modele: Optional[str] = None,
                       defaut: Optional[str] = None,
                       without_offer: Optional[str] = None,
                       choice_of_machine: Optional[Mapping] = None,
                       ) -> tuple[str, str, str, Optional[str], str]:
    """The safeguards of a spawn, in order; returns the cleaned (depot, role,
    brief, modele, source), modele None = the tool's default; source:
    `MODELE_AGORA`, `MODELE_DEMANDE` or `MODELE_OUTIL`; or raises `Refus`. The
    switch first: that is what gets recorded as `refusee`. No more depth limit:
    the cascade of spawns is free, recorded by the `profondeur` column. With
    `dossier` (instead of a repository): the first element returned is the
    checked directory. A repository is resolved by `depot_permis`: the name
    returned is the exact one the host declares. `modele`: optional, empty =
    the tool's default; explicit, it must be in the catalogue declared by the
    tool's host (refusal `modele_hors_catalogue`). `modele` None (no choice)
    receives `defaut`, Agora's default model for the tool, if it is in the
    host's catalogue (otherwise None, no refusal); explicit `""` keeps the
    tool's default. `brief_max`: the brief's ceiling in characters, read by the
    service from the configuration (`messages.content_max`). `sans_offre`: why
    there is no offer, stated by the `pas_de_poste` refusal
    (`raison_sans_offre`)."""
    if not actif:
        raise Refusal("actions_coupees",
                    "the master actions switch (actions.actif) is off", 409)
    if thread_state == "archive":
        raise Refusal("fil_archive", "the thread is archived (read-only)", 409)
    if offer is None:
        # The real reason (`raison_sans_offre`) when it is known.
        raise Refusal("pas_de_poste",
                    without_offer or f"no live host service can spawn {outil} on {machine}",
                    409)
    depot, dossier = (depot or "").strip(), (dossier or "").strip()
    if depot and dossier:
        raise Refusal("champ_invalide", "a repository OR a folder, not both")
    if dossier:
        depot = check_folder(offer, dossier)
        missing_one = repository_manquant("", depot, offer)
        if missing_one:
            raise refusal_manquant(missing_one, machine)
        from . import zdr
        zdr.check_tool_allowed(
            outil, dossier=depot, depots_details=(offer.depots_detail,),
            choice_of_machine=choice_of_machine, target_label=depot)
    else:
        # Resolve by key (case, dash/underscore) and return the EXACT name the host
        # declares: that is what goes to the host and into the thread line.
        resolu = repository_allowed(depot, offer.depots)
        if resolu is None:
            missing_one = repository_manquant(depot, "", offer)
            if missing_one:
                raise refusal_manquant(missing_one, machine)
            listing_rows = ", ".join(offer.depots[:12]) + (" …" if len(offer.depots) > 12 else "")
            raise Refusal("depot_non_permis",
                        f"repository \"{depot}\" is not in the list allowed on {machine} "
                        f"({listing_rows or 'no discovered repository'})")
        depot = resolu
        from . import zdr
        zdr.check_tool_allowed(
            outil, depot=depot, depots_details=(offer.depots_detail,),
            choice_of_machine=choice_of_machine, target_label=depot)
    # The model, against the catalogue of the tool's host (the target is settled; the
    # host checks again on its side).
    source = REQUESTED_MODEL
    if modele is None:
        # No choice: Agora's default, if it is in the catalogue; otherwise the tool's
        # (None), without error.
        modele = model_allowed(defaut, offer.modeles) or ""
        source = AGORA_MODEL
    modele = (modele or "").strip() if isinstance(modele, str) else ""
    if modele:
        resolu = model_allowed(modele, offer.modeles)
        if resolu is None:
            ids = [str(e.get("id")) for e in offer.modeles if isinstance(e, Mapping)]
            if not ids:
                raise Refusal("modele_hors_catalogue",
                            f"no model declared for {outil} on {machine}: without `modele`, "
                            "the tool's default applies")
            listing_rows = ", ".join(ids[:12]) + (" …" if len(ids) > 12 else "")
            raise Refusal("modele_hors_catalogue",
                        f"model \"{modele}\" is not in the catalogue declared by {machine} "
                        f"for {outil} ({listing_rows})")
        modele = resolu
    else:
        modele, source = None, TOOL_MODEL
    role = (role or "").strip()
    if not role or len(role) > ROLE_MAX or "\n" in role or "\r" in role:
        raise Refusal("champ_invalide",
                    f"role: required, one line, {ROLE_MAX} characters at most")
    brief = (brief or "").strip()
    if len(brief) > brief_max:
        raise Refusal("champ_invalide", f"brief: {brief_max} characters at most")
    return depot, role, brief, modele, source


# -- light pre-flight for long briefs ------------------------------------

BRIEF_PREFLIGHT_MAX = 2500
BRIEF_PREFLIGHT_TTL_S = 600.0
BRIEF_PREFLIGHT_CACHE_MAX = 256


class PreflightBrief:
    """Short memory of the briefs that triggered the pre-flight, so that a
    client without the `--confirmer` flag can also confirm by sending the same
    brief again within the window (`BRIEF_PREFLIGHT_TTL_S`). Pure: `now` is
    provided by the caller."""

    def __init__(self, ttl_s: float = BRIEF_PREFLIGHT_TTL_S,
                 max_inputs: int = BRIEF_PREFLIGHT_CACHE_MAX) -> None:
        self._ttl_s = float(ttl_s)
        self._max = int(max_inputs)
        self._seen: dict[tuple, datetime] = {}

    def _purge(self, now: datetime) -> None:
        exp = [k for k, seen_at in self._seen.items()
               if (now - seen_at).total_seconds() > self._ttl_s]
        for k in exp:
            self._seen.pop(k, None)
        while len(self._seen) > self._max:
            self._seen.pop(next(iter(self._seen)))

    def already_warned_or_record(self, key_actor: tuple, brief: str, now: datetime) -> bool:
        """True if `cle_acteur` already received the pre-flight for this same
        `brief` within the window (consumes the entry); otherwise records it
        and returns False."""
        import hashlib
        self._purge(now)
        empreinte = hashlib.sha256(brief.encode("utf-8")).hexdigest()
        key_value = (key_actor, empreinte)
        seen_at = self._seen.pop(key_value, None)
        if seen_at is not None and (now - seen_at).total_seconds() <= self._ttl_s:
            return True
        self._seen[key_value] = now
        return False


def check_brief_preflight(*, brief: str, confirmer: bool, memoire: Optional[PreflightBrief],
                          key_actor: tuple, now: datetime,
                          seuil: int = BRIEF_PREFLIGHT_MAX,
                          thread_id: Optional[int] = None) -> None:
    """Beyond `seuil` characters without explicit confirmation, asks the agent
    to check that it has not copied static context (spec, documentation, task
    detail or repository guides) instead of recording it on its durable medium
    and referencing it. Passes if `confirmer` is true or if the same brief has
    just been sent again after the warning."""
    texte = (brief or "").strip()
    if len(texte) <= seuil or confirmer:
        return
    if memoire is not None and memoire.already_warned_or_record(key_actor, texte, now):
        return
    extra = {"longueur": len(texte), "seuil": seuil}
    if thread_id is not None:
        extra["thread_id"] = thread_id
    raise RefusDomaine(
        409, "brief_a_verifier",
        why=(f"Pre-flight: this brief is {len(texte)} characters (review threshold: "
             f"{seuil}). Have you verified that static project context (specifications, "
             "documentation, task details, or repository guides) is already stored on its "
             "durable medium and merely referenced here rather than copied? The spawned "
             "session works on the repository and can read it."),
        what_to_do=("If static context is copied here: store it on its durable medium first, "
                    "tighten the brief around references, file scope, and expected result, "
                    "then spawn again. If already verified and this length is needed, confirm "
                    "as is with --confirm (\"confirm\": true) or by resending the same command."),
        **extra)


def check_agent_tool_preflight(*, tool_request: Optional[str],
                                model_request: Optional[str],
                                confirmer: bool,
                                memoire: Optional[PreflightBrief],
                                key_actor: tuple,
                                now: datetime,
                                summary_credits: str,
                                operation: str = "lancement",
                                thread_id: Optional[int] = None) -> None:
    """Owner decision: an instructive 409 pre-flight refusal when an agent pins
    `--outil` or `--modele` instead of letting Agora arbitrate on available
    credit.

    - Without measured quotas (`not resume_credits`) or with `confirmer=True`:
      passes.
    - If the agent sends exactly the same choice again after the warning within
      the TTL window (`memoire`): passes (a conscious override).
    - Otherwise: raises 409 `choix_outil_a_confirmer`, showing the actual live
      gap between quotas and the recommended command."""
    o = (tool_request or "").strip()
    has_tool = bool(o and o.lower() != "auto")
    has_model = model_request is not None
    if (not has_tool and not has_model) or confirmer or not (summary_credits or "").strip():
        return
    signature = f"{operation}:outil={o}|modele={model_request!r}"
    if memoire is not None and memoire.already_warned_or_record(key_actor, signature, now):
        return
    details = []
    if has_tool:
        details.append(f"--tool {o}")
    if has_model:
        details.append(f"--model {model_request!r}")
    request_txt = " ".join(details)
    extra: dict = {"choix_demande": request_txt, "credits": summary_credits}
    if thread_id is not None:
        extra["thread_id"] = thread_id
    if operation == "relais":
        que_do = (
            "By default, hand off without --tool or --model (agora handoff <session>): "
            "Agora automatically picks the best pair of the equivalent class based on "
            "available credits. If the human explicitly asked for this tool or model, "
            "confirm with --confirm (or resend the same command)."
        )
    else:
        que_do = (
            "By default, omit --tool and --model and delegate by cognitive class: "
            "agora spawn ... --level <helper|agent|coordinator|expert> (Agora picks "
            "the least loaded subscription). If the human explicitly asked for this tool "
            "or model, or for a targeted tool test, add --confirm."
        )
    raise RefusDomaine(
        409, "choix_outil_a_confirmer",
        why=(f"Pre-flight: you are explicitly requesting `{request_txt}` from an agent instead "
             f"of letting Agora arbitrate credits. Current subscription state: "
             f"{summary_credits}. Are you sure this is an explicit instruction from the human "
             "or a targeted test of this tool?"),
        what_to_do=que_do,
        **extra,
    )


def role_on_attach(role_session: Optional[str], parametres: Optional[Mapping]) -> Optional[str]:
    """The role to give a session attached to its spawn, or None. A
    `claude --bg` session is born from a reserve of the Claude Code daemon,
    which does not pass it the environment of its spawn: the connector declares
    it without a role as long as it cannot match it to its spawn. The role
    requested at spawn only fills an empty role: as at declaration, an
    attachment never replaces the session's role."""
    if (role_session or "").strip():
        return None
    role = (parametres or {}).get("role")
    if not isinstance(role, str) or not role.strip():
        return None
    return role.strip()


def launch_folder(parametres: Optional[Mapping], capacites: Optional[Mapping]) -> Optional[str]:
    """The directory in which a spawn gives birth to its session: its
    `dossier`, or the path the host declares for its `depot` (the
    installation's declaration, `depots_declares`); None if unknown (an older
    host only declares names). Pure."""
    p = parametres or {}
    if p.get("dossier"):
        return clean_path(p["dossier"])
    depot = p.get("depot")
    decl = capacites or {}
    _, detail = declared_repositories(decl.get("depots_detail") or decl.get("depots") or [])
    return next((d["chemin"] for d in detail if d["nom"] == depot and d["chemin"]), None)


def reason_birth(a, inst: Optional[Mapping], *, machine_id: int, agent_type: str,
                     cwd: Optional[str]) -> Optional[str]:
    """Why action `a`, which the session announces at declaration (`action`),
    does not give it birth: None if it does. It takes a spawn (`TYPE_LANCER`),
    taken or done, not attached yet, whose installation is on the token's
    machine and serves the session's agent type, and whose directory contains
    the session's `cwd`. `a`: the `Action` (or None, unknown); `inst`: its
    installation (`db.capabilities.installation`). Pure."""
    if a is None:
        return "action inconnue"
    if a.type != TYPE_LAUNCH:
        return f"action {a.id} : pas un lancement"
    if inst is None or inst.get("machine_id") != machine_id:
        return f"action {a.id} : lancement d'une autre machine"
    if inst.get("outil") != agent_type:
        return f"action {a.id} : lancement de {inst.get('outil')}, pas de {agent_type}"
    if a.etat not in (IN_PROGRESS, DONE):
        return f"action {a.id} : {a.etat}"
    sid = (a.resultat or {}).get("session_id")
    if sid is not None:
        return f"action {a.id} : deja rattachee a la session {sid}"
    dossier = launch_folder(a.parametres, inst.get("capacites"))
    if dossier is None:
        return f"action {a.id} : dossier du lancement inconnu"
    c = clean_path(cwd)
    if c is None or under_root(c, [dossier]) is None:
        return f"action {a.id} : la session ({cwd}) est hors du dossier du lancement ({dossier})"
    return None


def consigne(*, thread_ident: Optional[int], sujet: str, requester: str, brief: str,
             brief_message: Optional[int] = None) -> str:
    """The first message of the spawned session, the same whatever the tool:
    the brief, and who it comes from. Nothing else: the "Naissance" block of
    the welcome sheet says where the session comes from (role, thread).
    `brief_msg`: the number of the message where the brief is deposited in the
    thread (absent: no pointer). Without a brief, one line pointing to the
    thread. Never empty nor starting with a dash (`claude --bg` would take it
    for an option)."""
    if thread_ident is None:
        # A spawn without a source thread (the liaison of an availability).
        return f"Brief de {requester} :\n\n{brief}" if brief else \
            f"Lancée par {requester}, sans brief ni fil d'origine."
    if not brief:
        return (f"Lancée par {requester} depuis le fil {thread_ident} « {sujet} », sans brief : "
                f"lis le fil (`agora lire {thread_ident}`) et fais ce qu'il demande.")
    referral = f" (msg {brief_message})" if brief_message is not None else ""
    return f"Brief de {requester}, fil {thread_ident} « {sujet} »{referral} :\n\n{brief}"


SUMMARY_BRIEF_MAX = 200    # the `summary` of a message (routes/messages.py)


def summary_brief(role: str, outil: str, machine: str) -> str:
    """The one-line summary of the message in which a spawn's brief is
    deposited in its thread: the web interface shows it folded. Pure."""
    r = f"Brief de lancement : « {role} » ({outil}, {machine})"
    return r if len(r) <= SUMMARY_BRIEF_MAX else r[:SUMMARY_BRIEF_MAX - 1] + "…"


def nom_session(role: str, action_id: int) -> str:
    """The name given to the session in its tool (session list, app):
    `agora-<action>-<short role>`, without spaces."""
    court = re.sub(r"[^A-Za-z0-9_-]+", "-", role).strip("-").lower()[:30]
    return f"agora-{action_id}" + (f"-{court}" if court else "")


def kinds_end(*, kind: str, lineage_chain: Iterable[int], session_target: int,
               launch: Optional[Mapping]) -> set[str]:
    """What the caller is with regard to the session to terminate (kinds of
    `policy`): `humain`, `operateur`, `soi` (the session itself, or the one
    that succeeds it: `lignee` is the caller's lineage), `lanceur` (the session
    that requested the spawn, same rule). An agent that is neither has no
    kind."""
    if kind in ("humain", "operateur"):
        return {kind}
    lineage_chain = set(lineage_chain)
    kinds = set()
    if session_target in lineage_chain:
        kinds.add("soi")
    if launch is not None and launch.get("demandeur_session") in lineage_chain:
        kinds.add("lanceur")
    return kinds


# -- terminate: three modes -------------------------------------------
#
# Decisions: "terminate" KILLS THE PROCESS everywhere, including a session
# spawned outside Agora (desktop app, Remote Control); a session whose process is
# already dead is closed in Agora only; no automatic closing of live sessions.

PROCESSUS, AGORA_ONLY, NO = "processus", "agora_seul", "non"
MODES_END = (PROCESSUS, AGORA_ONLY, NO)
# The sub-capabilities of `agora/session.terminate` (`presentes.<id>.modes`,
# `domain/capabilities.RE_MODE`) that say how the host finds a session it did NOT
# spawn: by its session key (`cle`), by its pid (`pid`). Without one of them,
# the host can only terminate what it spawned.
MODE_KEY, MODE_PID = "cle", "pid"
MODES_OUTSIDE_LAUNCH = (MODE_KEY, MODE_PID)
# The states (`domain/pulse.session_state`) of a session that receives nothing.
SILENT_STATES = ("injoignable", "inactive")


@dataclass(frozen=True)
class ModeEnd:
    """What "terminate" would do with this session NOW:
    - `processus`: the host can stop the process; `via` says how (`lancement`:
      it spawned it, `cle` or `pid`: it finds it) and `installation_id` which
      tool of which host will receive the action;
    - `agora_seul`: process dead or not wakeable, the session is closed in
      Agora only (no action towards a host);
    - `non`: impossible, `code` (API error), `raison`, `statut`."""
    mode: str
    via: Optional[str] = None
    installation_id: Optional[int] = None
    code: Optional[str] = None
    raison: Optional[str] = None
    statut: int = 409

    def vue(self) -> dict:
        out: dict = {"mode": self.mode}
        if self.mode == PROCESSUS:
            out["via"] = self.via
        if self.mode == AGORA_ONLY:
            out["raison"] = self.raison
        if self.mode == NO:
            out.update({"code": self.code, "raison": self.raison})
        return out


def termination(installation: Optional[Mapping], now: datetime, fenetre_s: float,
                read_date) -> Optional[tuple[str, ...]]:
    """What the host of this installation can terminate: None if it does not
    declare `agora/session.terminate` or if its host service no longer answers
    (last wait `mesure_le` older than `fenetre_s`); otherwise the declared
    sub-capabilities (`modes`, possibly empty: it then only terminates what it
    spawned). Pure."""
    if installation is None:
        return None
    presentes = (installation.get("capacites") or {}).get("presentes") or {}
    if TYPE_TERMINATE not in presentes:
        return None
    if not _alive(read_date(installation.get("mesure_le")), now, fenetre_s):
        return None
    entree = presentes.get(TYPE_TERMINATE)
    raw = entree.get("modes") if isinstance(entree, Mapping) else None
    if not isinstance(raw, (list, tuple)):
        return ()
    return tuple(m for m in raw if isinstance(m, str))


def tool_of_session(capacites: Optional[Mapping], agent_type: Optional[str]) -> Optional[str]:
    """A session's tool, to find its installation (`sessions.installation_id`
    is never set): the one the connector declares for it
    (`capacites.poste.outil`), otherwise its agent type. Pure."""
    poste = (capacites or {}).get("poste") if isinstance(capacites, Mapping) else None
    outil = poste.get("outil") if isinstance(poste, Mapping) else None
    return outil if isinstance(outil, str) and outil else agent_type


def processus_mort(etat: str, wakeup_declared: Optional[bool]) -> bool:
    """Is a session's process dead (or not wakeable)? Yes if it receives
    nothing (`injoignable`, `inactive`) AND nothing says otherwise: its
    machine's connector declares its wake-up absent (`reveil_declare` False:
    "process not found"), or declares nothing about it (None). A session whose
    connector declares the wake-up (True: it can resume it, `claude --resume`)
    is never dead. Pure."""
    return etat in SILENT_STATES and wakeup_declared is not True


def mode_end(*, actif: bool, session_terminated: bool, dead_row: bool,
             launch: Optional[Mapping], terminate_launch: Optional[tuple],
             installation_session: Optional[int], terminate_session: Optional[tuple],
             session_key: Optional[str], pid: Optional[int]) -> ModeEnd:
    """A session's end mode (see `ModeFin`), in order: ended -> `non`; dead
    process -> `agora_seul` (even with the switch off: it is not a host
    action); switch off -> `non`; spawned by Agora and its host can terminate
    (`terminer_lancement` not None) -> `processus` via `lancement`; the host of
    its session declares `cle` (and the key is known) or `pid` (and the pid is
    known) -> `processus` via that mode; otherwise `non`. `terminer_*`: what
    `terminaison` returns for the spawn's installation, and for the session's.
    Pure."""
    if session_terminated:
        return ModeEnd(NO, code="session_close", raison="la session est déjà terminée")
    if dead_row:
        return ModeEnd(AGORA_ONLY, raison="processus mort ou non réveillable : la session "
                                          "est fermée dans Agora seulement")
    if not actif:
        return ModeEnd(NO, code="actions_coupees",
                       raison="l'interrupteur général des actions (actions.actif) est coupé")
    if launch is not None and terminate_launch is not None:
        return ModeEnd(PROCESSUS, via="lancement",
                       installation_id=launch.get("cible_installation"))
    if terminate_session is not None:
        if MODE_KEY in terminate_session and session_key:
            return ModeEnd(PROCESSUS, via=MODE_KEY, installation_id=installation_session)
        if MODE_PID in terminate_session and pid:
            return ModeEnd(PROCESSUS, via=MODE_PID, installation_id=installation_session)
    if launch is not None:
        return ModeEnd(NO, code="pas_de_poste",
                       raison="le service de poste ne déclare pas agora/session.terminate, "
                              "ou ne répond plus")
    if terminate_session is None:
        return ModeEnd(NO, code="pas_lancee",
                       raison="session non lancée par Agora, et aucun service de poste vivant "
                              "ne déclare agora/session.terminate pour son outil sur sa machine")
    if not any(m in terminate_session for m in MODES_OUTSIDE_LAUNCH):
        return ModeEnd(NO, code="pas_lancee",
                       raison="session non lancée par Agora : le poste ne sait arrêter que ce "
                              "qu'il a lancé (sous-capacité « cle » ou « pid » de "
                              "agora/session.terminate non déclarée)")
    return ModeEnd(NO, code="pas_lancee",
                   raison="session non lancée par Agora : ni sa clé de session ni son pid ne "
                          "sont connus d'Agora, le poste ne peut pas la retrouver")


def end_launch_by_key(*, render: Optional[Mapping], session_key: Optional[str],
                          installation: Optional[Mapping]) -> bool:
    """Does the end of a spawned session whose spawn returned no `job` (expired
    after being taken: the host never returned its result) go through the
    session key? Yes if the key is known and the spawn's installation declares
    the "cle" sub-capability of agora/session.terminate: the Claude Code host
    refuses to stop a spawn without a job ("job identifier missing"), but finds
    the conversation by its key (termination outside the spawn). A spawn that
    returned its job keeps the stop by job. Pure."""
    if (render or {}).get("job") or not session_key or installation is None:
        return False
    presentes = (installation.get("capacites") or {}).get("presentes") or {}
    entree = presentes.get(TYPE_TERMINATE)
    modes = entree.get("modes") if isinstance(entree, Mapping) else None
    return isinstance(modes, (list, tuple)) and MODE_KEY in modes


def name_launch(action_id) -> str:
    """How thread lines name a session that never declared itself: by the action
    that spawned it."""
    return f"lancée par l'action {action_id}"


def check_launch_end(*, actif: bool, launch: Optional[Mapping],
                           terminate_launch: Optional[tuple],
                           ends: Iterable[Mapping]) -> str:
    """Stop, by its action, a spawn whose session never declared itself (a
    declared session is resolved first, by the service, and ended like
    `agora terminer <session>`). Returns the job to stop, or raises `Refus`:
    `lancement_inconnu` (404: not a spawn action), `actions_coupees`,
    `lancement_non_fait` (nothing was spawned), `lancement_sans_job` (the host
    returned no job), `deja_arretee` (an end requested, running or done),
    `pas_de_poste` (host silent or without termination). `fins`: the end
    actions already created for this spawn (`etat`). Pure."""
    if launch is None or launch.get("type") != TYPE_LAUNCH:
        raise Refusal("lancement_inconnu", "this action is not a session spawn", 404)
    resultat = launch.get("resultat") or {}
    if not actif:
        raise Refusal("actions_coupees",
                    "the master actions switch (actions.actif) is off", 409)
    if launch.get("etat") != "faite":
        raise Refusal("lancement_non_fait",
                    f"the spawn did not start anything (state {launch.get('etat')})", 409)
    job = resultat.get("job")
    if not isinstance(job, str) or not job:
        raise Refusal("lancement_sans_job", "the host returned no job for this spawn", 409)
    if any(f.get("etat") in ("demandee", "en_cours", "faite") for f in ends):
        raise Refusal("deja_arretee", "stopping this spawn is already requested or done", 409)
    if terminate_launch is None:
        raise Refusal("pas_de_poste",
                    "the host service does not declare agora/session.terminate, or no longer responds",
                    409)
    return job


def check_end(fin: ModeEnd) -> ModeEnd:
    """The `non` mode raises `Refus` (code, reason, status); the other two are
    returned as they are."""
    if fin.mode == NO:
        raise Refusal(fin.code or "non", fin.raison or "cannot terminate", fin.statut)
    return fin


def state_result(statut: str) -> str:
    """The status returned by the host (`fait`, `refuse`, `echoue`,
    `non_pris_en_charge`) -> the action's state."""
    return "faite" if statut == "fait" else "echouee"


# -- orphaned actions ----------------------------------
#
# The host service executes its actions one after the other, without waiting in
# the meantime: its last wait (`installations.mesure_le`) therefore ages during
# an execution. The Claude Code adapter bounds its own at 90 s (`claude --bg`) +
# 20 s (session key) + 20 s (Remote Control address): EXECUTION_S leaves this
# margin, and a little more, before concluding that the host is dead. DELAI_MAX_S
# bounds everything else: a live host that lost the result of an action (the POST
# of the result failed and it does not replay it), or an action never taken.

EXECUTION_S = 300
DELAY_MAX_S = 15 * 60


def _duration(s: float) -> str:
    s = int(s)
    return f"{s // 60} min" if s >= 120 else f"{s} s"


def expiry(*, etat: str, demande_le: datetime, poste_vu_le: Optional[datetime],
               now: datetime, poste_vivant_s: float, execution_s: float = EXECUTION_S,
               delay_max_s: float = DELAY_MAX_S, machine: str = "") -> Optional[str]:
    """Must a spawn or end action still open be marked failed? Returns the
    reason (one sentence readable in the thread), or None.

    - the host service has given no sign of life for
      `poste_vivant_s + execution_s` (it may be executing another action: its
      margin): it is dead, the action will be neither taken nor returned;
    - otherwise, the action is older than `delai_max_s` since requested: never
      taken, or taken and never returned."""
    if etat not in OPEN_STATES:
        return None
    poste = f"le service de poste de {machine}" if machine else "le service de poste"
    silence = None if poste_vu_le is None else (now - poste_vu_le).total_seconds()
    if silence is None or silence > poste_vivant_s + execution_s:
        depuis = "" if silence is None else f" depuis {_duration(silence)}"
        continuation = ("personne ne l'a prise" if never_taken(etat)
                 else "elle a été prise mais jamais rendue")
        return f"{poste} ne donne plus signe de vie{depuis} : {continuation}"
    age = (now - demande_le).total_seconds()
    if age > delay_max_s:
        if never_taken(etat):
            return f"aucun service de poste ne l'a prise en {_duration(age)}"
        return f"{poste} l'a prise mais n'a rendu aucun résultat en {_duration(age)}"
    return None


# -- late attachment of a spawn that was never returned ---------------
#
# A session spawned by Agora may have NO returned spawn: the host TOOK the action
# without ever returning it (stuck loop) and the sweeper above failed it, while
# the conversation itself was alive and declared itself with its key. Or the
# reverse: the host returned `fait` with the key AFTER the session's declaration,
# too late for `lancement_attendu`. For "terminate" (and the "Sessions" view,
# which reads the same computation), the session is then attached to its spawn
# after the fact: a CLOSED action that no session claims (`resultat.session_id`
# absent) and that carries proof that the host had it in hand: session key
# returned, or swept as "taken, never returned".
# `db.actions.lancements_sans_session` already provides this material; the
# function below chooses.

# After a taken action expires, the connector may still declare the conversation
# it spawned: the same margin as an execution.
ATTACH_MARGIN_S = float(EXECUTION_S)


def orphan_launch(*, installation_id: Optional[int], session_key: Optional[str],
                       started_at: Optional[str], candidates: Iterable[Mapping],
                       parse: Callable[[str], datetime]) -> Optional[Mapping]:
    """The spawn of a session without a returned spawn, among the candidate
    actions, or None. The returned session key first (the host's proof,
    whatever the installation); otherwise, on the SAME installation, the action
    whose window (request -> finish, plus the declaration margin) contains the
    session's start, closest to that start. An action already claimed by a
    session, or without any sign that the host had it in hand (neither key
    returned nor swept as "taken, never returned"), is never picked up. Pure:
    `parse` reads dates (the clock does not enter `domain`)."""
    by_key: Optional[Mapping] = None
    fenetre: Optional[tuple[float, Mapping]] = None
    for a in candidates:
        res = a.get("resultat") or {}
        if res.get("session_id") is not None:
            continue
        key_value = res.get("session_key")
        taken = bool(res.get("expiree")) and res.get("etat_avant") == "en_cours"
        if key_value is None and not taken:
            continue
        if session_key and key_value == session_key:
            if by_key is None or a["id"] > by_key["id"]:
                by_key = a
            continue
        start = parse(started_at) if started_at else None
        demande = parse(a["demande_le"]) if a.get("demande_le") else None
        done = parse(a["fini_le"]) if a.get("fini_le") else None
        if (installation_id is None or a.get("cible_installation") != installation_id
                or start is None or demande is None or done is None):
            continue
        if demande <= start <= done + timedelta(seconds=ATTACH_MARGIN_S):
            gap = (start - demande).total_seconds()
            if fenetre is None or gap < fenetre[0]:
                fenetre = (gap, a)
    return by_key or (fenetre[1] if fenetre else None)


# -- the directory browser ------------------------------------------

INPUTS_MAX = 500
BROWSE_WAIT_S = 12.0


def browse_result(donnees: Mapping, racines: Iterable[str]) -> dict:
    """What the host returns for `agora/host.fs.browse` -> the view served to
    the web interface. The host is authoritative for the disk; Agora only keeps
    what is well formed AND under a declared root (an entry leaving the roots
    is discarded, not displayed). Pure."""
    racines = list(racines)
    chemin = clean_path(donnees.get("chemin")) if donnees.get("chemin") else None
    if chemin is not None and under_root(chemin, racines) is None:
        chemin = None
    parent = clean_path(donnees.get("parent")) if donnees.get("parent") else None
    if parent is not None and under_root(parent, racines) is None:
        parent = None
    inputs = []
    for e in (donnees.get("entrees") or [])[:INPUTS_MAX]:
        if not isinstance(e, Mapping):
            continue
        c = clean_path(e.get("chemin"))
        nom = e.get("nom")
        if c is None or under_root(c, racines) is None or not isinstance(nom, str):
            continue
        inputs.append({"nom": nom[:255], "chemin": c, "depot": bool(e.get("depot")),
                        "a_approuver": bool(e.get("a_approuver"))})
    return {"chemin": chemin, "parent": parent,
            "racine": under_root(chemin, racines) if chemin else None,
            "entrees": inputs,
            "tronque": bool(donnees.get("tronque")) or len(donnees.get("entrees") or []) > INPUTS_MAX,
            "a_approuver": bool(donnees.get("a_approuver")),
            "depot": bool(donnees.get("depot"))}


# -- the live spawned sessions of a lineage ------------------------------------
#
# The owner's rule: each coordinator terminates the sessions it spawned as soon
# as their batch is delivered. The spawner, or its successor, which inherits the
# right (`genres_fin`, the lineage), must see them without reading a handoff:
# `agora moi` lists them, the successor's instructions quote them.

# The line of the successor's instructions fits in its reserve
# (`domain.relais.RESERVE_CONSIGNE`): 6 spawned sessions quoted, roles shortened.
CITED_LAUNCHED_MAX = 6
LAUNCHED_ROLE_MAX = 30


def _newest(*dates: Optional[str]) -> Optional[str]:
    """The most recent of the readable dates (`mesure_du` comes from the
    connector: its format is not the database's, instants are compared)."""
    views = []
    for d in dates:
        if not d:
            continue
        try:
            views.append((clock.parse(d), d))
        except (TypeError, ValueError):
            continue
    return max(views)[1] if views else None


def _age_s(le: Optional[str], now: datetime) -> Optional[int]:
    if not le:
        return None
    try:
        return max(0, int((now - clock.parse(le)).total_seconds()))
    except (TypeError, ValueError):
        return None


def lancees_vivantes(rows: Iterable[Mapping], lineage_chain: Iterable[int],
                     now: datetime) -> list[dict]:
    """The rows of `db.actions.lancees_vivantes` as a view: action number, the
    session (if it declared itself), its role, the thread it came from, since
    when, its last activity (message written or turn; failing that, its start),
    and their ages in seconds at `now` (the client reads them at a glance). A
    session of the lineage itself (a successor requested by a previous one) is
    not a spawned session to terminate: excluded. Pure."""
    lineage_chain = set(lineage_chain)
    out = []
    for r in rows:
        sid = r.get("session_id")
        if sid is not None and sid in lineage_chain:
            continue
        thread = r.get("fil_origine")
        activite = ((_newest(r.get("message_le"), r.get("mesure_du"))
                     or r.get("started_at")) if sid is not None else None)
        out.append({
            "action_id": r["action_id"],
            "session_id": sid,
            "code": r.get("code"),
            "role": r.get("role") or r.get("role_demande"),
            "fil": {"id": thread, "sujet": r.get("sujet")} if thread is not None else None,
            "depuis": r.get("demande_le"),
            "depuis_s": _age_s(r.get("demande_le"), now),
            # Without a declared session: the host is still spawning it.
            "declaree": sid is not None,
            "derniere_activite": activite,
            "activite_s": _age_s(activite, now),
        })
    return out


def line_launched(launched_rows: Iterable[Mapping]) -> Optional[str]:
    """One line for the successor's instructions: the previous session's spawned
    sessions still alive, which the successor will terminate when their batch
    is delivered. None without any. Pure."""
    launched_rows = list(launched_rows)
    if not launched_rows:
        return None
    def role(r: str) -> str:
        return r if len(r) <= LAUNCHED_ROLE_MAX else r[:LAUNCHED_ROLE_MAX - 1].rstrip() + "…"
    cites = [f"n° {l['action_id']}" + (f" « {role(l['role'])} »" if l.get("role") else "")
             for l in launched_rows[:CITED_LAUNCHED_MAX]]
    if len(launched_rows) > CITED_LAUNCHED_MAX:
        cites.append(f"… et {len(launched_rows) - CITED_LAUNCHED_MAX} autres")
    return ("Ses sessions lancées encore vivantes, à garder au repos tant qu'un retour ou "
            "suivi est possible puis à terminer une fois le sujet clos "
            "(agora terminer --action <n> ; agora moi les montre) : "
            + ", ".join(cites) + ".")
