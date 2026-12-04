"""A session's measures.

What the HOST TOOLING measures of a live session and reports to Agora: current
model, consumed context, window (if a file gives it), and whether the session is
in the middle of a turn or resting. The rule: if it is a capability, it must
come from the hook or from the tooling on the host, not from the agent
declaring it. The host service (the `agora` client) reads the local files of
ALL the sessions of its machine (registry and transcript for Claude Code, local
database for ZCode) and pushes, through the machine route
`PUT /v2/poste/sessions/mesures`, the measure AND the measuring capabilities of
each session. Nothing is injected into the session; measuring costs the model
nothing.

Everything here is pure: no database, no file, no network (instant tests,
`test_mesures.py`).

- **The capability comes from the host's declaration**, never from the stored
  measure: `agora/session.context.read`, `.model.read`, `.busy.read` are only
  "yes" if the host service declares them for the session
  (`domain/capabilities`, `SessionVue.poste`); a measure is only accepted for a
  capability declared present in the same send (`trier_envoi`).
- **The window is not invented**: the one the HOST declares for the served
  model (source `poste`: the `modeles` catalogue of the session's tool
  installation, read by the connector at the tool's source), otherwise the one
  the adapter read (source `adaptateur`), otherwise the catalogue's for that
  model (table `modeles` of `capacites.yaml`, with its reliability), otherwise
  unknown: the gauge then shows the absolute value, without percentage.
- **In the middle of a turn**: `en_tour` holds as long as the measure is fresh
  (`fraiche_s`); the host repeats it during a long turn. An outdated measure
  says nothing any more (a stopped host does not prove the session is working).
- **Outdated measure**: the host repeats every measure at least every two
  minutes; beyond `PERIMEE_RECEPTION_S` for a live session, the view says
  `perimee` (outdated) with its age (`age_s`), never as a fresh figure. The
  VALUE itself has its own age (`valeur_perimee`, `PERIMEE_VALEUR_S`): a
  12-hour-old value is greyed out.
- **Its age, as stated by the host**: the measured value is that of the LAST
  assistant message of the transcript (Claude) or of the last `main_turn`
  request (ZCode); after a compaction it is the footprint of the compaction
  itself, and the figure can be old. The host therefore sends `mesure_du`:
  when the value was taken. `mesure_le` remains the RECEPTION at Agora (it is
  what says `perimee`: a silent host); the age displayed is that of
  `mesure_du`, falling back to reception when the host does not say (older
  connector).
- **Compaction observed**: a context that drops by at least half between two
  measures is a compaction (or a /clear): the open request to compact the
  session closes by itself.
"""

from __future__ import annotations

import re
from dataclasses import dataclass
from datetime import datetime, timedelta
from typing import Any, Iterable, Mapping, Optional

from ..clock import parse
from . import ownership
from . import tools as do

# A model identifier as a tool writes it: "claude-opus-5-5",
# "claude-opus-5-5[1m]", "GLM-5.3", "zai/GLM-5.3-Flash".
RE_MODELE = re.compile(r"^[A-Za-z0-9][A-Za-z0-9._:/@+\[\]-]{0,99}$")
CONTEXT_CEILING = 100_000_000      # beyond: absurd measure, refused
# Claude Code suffix that states the one-million window ("[1m]").
SUFFIXE_1M = "[1m]"
WINDOW_1M = 1_000_000
RE_DATE = re.compile(r"^(.+)-\d{8}$")
# Compaction observed: the context drops below this share of the previous one.
FALLBACK = 0.5

# The capabilities each measure field proves (the capability turns "yes" when the
# measure arrives).
CAP_CONTEXT = "agora/session.context.read"
CAP_MODEL = "agora/session.model.read"
CAP_TURN = "agora/session.busy.read"
CAP_COMPACT = "agora/session.compact.trigger"
# The action type of the request to compact (table `actions`).
COMPACT_TYPE = "compacter"
# The measuring capabilities that only the host service declares for a session,
# and the measure field each covers.
CAPS_METRIC = (CAP_CONTEXT, CAP_MODEL, CAP_TURN)
CAP_OF_FIELD = {"modele": CAP_MODEL, "contexte_utilise": CAP_CONTEXT,
                "contexte_max": CAP_CONTEXT, "en_tour": CAP_TURN,
                # The date of the value goes with the context.
                "mesure_du": CAP_CONTEXT,
                # The measurement contract goes with the context.
                "nature": CAP_CONTEXT, "etat": CAP_CONTEXT, "raison": CAP_CONTEXT}
# A measure older than this, for a live session, is outdated (the host repeats it
# every 2 min at most: 5 missed sends).
STALE_RECEPTION_S = 600
# The age of the VALUE beyond which the gauge is greyed out: the measure says when
# it was taken (`mesure_du`), and a 12-hour-old value (observed with Cursor) no
# longer reads as fresh. One hour for now.
STALE_VALUE_S = 3600


class InvalidMetric(ValueError):
    """`problemes` : liste `{champ, probleme}`."""

    def __init__(self, problemes: list[dict]):
        super().__init__("; ".join(f"{p['champ']} : {p['probleme']}" for p in problemes))
        self.problemes = problemes


@dataclass(frozen=True)
class Model:
    """A model's catalogue entry: its context window, where it comes from, and
    how reliable it is."""
    id: str
    fenetre: int
    fiabilite: str
    source: Optional[str] = None


# A reasoning level ("max", "high"…); the same pattern as
# `domain/relais.RE_RAISONNEMENT` and the database CHECK.
RE_RAISONNEMENT = re.compile(r"[A-Za-z0-9_][A-Za-z0-9_-]{0,39}")


@dataclass(frozen=True)
class Metric:
    modele: Optional[str] = None
    contexte_utilise: Optional[int] = None
    contexte_max: Optional[int] = None
    en_tour: Optional[bool] = None
    # When the value was taken, as stated by the host (ISO).
    mesure_du: Optional[str] = None
    # The served reasoning level (ZCode), which the successor of a handoff takes over
    # along with the model.
    raisonnement: Optional[str] = None
    # The measurement contract: the nature of the value (a cumulative total is never
    # compared to a window) and the failure stated by the adapter (the read failed on
    # its side: the reason is reported, bounded).
    nature: Optional[str] = None
    etat: Optional[str] = None
    raison: Optional[str] = None


@dataclass(frozen=True)
class Window:
    valeur: Optional[int]
    source: Optional[str]          # adaptateur | catalogue | None (inconnue)
    fiabilite: Optional[str]
    note: Optional[str] = None


def read_metric(data: Mapping[str, Any]) -> Metric:
    """Validates a measure sent by an adapter (all fields optional; an absent
    or null field means "not measured"). Raises `MesureInvalide`."""
    problemes: list[dict] = []

    def pb(field_name: str, problem_value: str) -> None:
        problemes.append({"champ": field_name, "probleme": problem_value})

    modele = data.get("modele")
    if modele is not None and (not isinstance(modele, str) or not RE_MODELE.match(modele)):
        pb("modele", "identifiant de modele de 1 a 100 caracteres (lettres, chiffres, . _ : / @ + - [ ])")
        modele = None

    def integer(name_value: str, mini: int) -> Optional[int]:
        v = data.get(name_value)
        if v is None:
            return None
        if isinstance(v, bool) or not isinstance(v, int) or v < mini or v > CONTEXT_CEILING:
            pb(name_value, f"entier de {mini} a {CONTEXT_CEILING}")
            return None
        return v

    used = integer("contexte_utilise", 0)
    maxi = integer("contexte_max", 1)
    turn = data.get("en_tour")
    if turn is not None and not isinstance(turn, bool):
        pb("en_tour", "booleen")
        turn = None
    of_ = data.get("mesure_du")
    if of_ is not None:
        # An unreadable date refuses its element, never a silently swallowed date.
        if not isinstance(of_, str):
            pb("mesure_du", "date ISO 8601 (texte)")
            of_ = None
        else:
            try:
                parse(of_)
            except ValueError:
                pb("mesure_du", "date ISO 8601 lisible")
                of_ = None
    raisonnement = data.get("raisonnement")
    if raisonnement is not None and (not isinstance(raisonnement, str)
                                     or not RE_RAISONNEMENT.fullmatch(raisonnement)):
        pb("raisonnement", "niveau de raisonnement de 1 a 40 caracteres (lettres, chiffres, _ -)")
        raisonnement = None
    # The measurement contract.
    nature = data.get("nature")
    if nature is not None and nature not in ("remplissage", "cumul"):
        pb("nature", "remplissage ou cumul")
        nature = None
    etat = data.get("etat")
    if etat is not None and etat not in ("ok", "echec"):
        pb("etat", "ok ou echec")
        etat = None
    raison = data.get("raison")
    if raison is not None and (not isinstance(raison, str) or not 1 <= len(raison) <= 300):
        pb("raison", "phrase de 1 a 300 caracteres")
        raison = None
    if etat == "echec" and not raison:
        pb("raison", "une mesure d'echec dit sa raison")
    if problemes:
        raise InvalidMetric(problemes)
    return Metric(modele=modele, contexte_utilise=used, contexte_max=maxi,
                  en_tour=turn, mesure_du=of_, raisonnement=raisonnement,
                  nature=nature, etat=etat, raison=raison)


def load_models(raw: Any, reliabilities: tuple, problemes: list) -> dict[str, Model]:
    """The `modeles` table of the catalogue: `id: {fenetre, fiabilite,
    source?}`. Problems are appended to the caller's list (whole
    catalogue)."""
    out: dict[str, Model] = {}
    if raw is None:
        return out
    if not isinstance(raw, Mapping):
        problemes.append("modeles : table attendue")
        return out
    for mid, v in raw.items():
        or_ = f"modeles.{mid}"
        if not isinstance(mid, str) or not RE_MODELE.match(mid):
            problemes.append(f"{or_} : identifiant de modele invalide")
            continue
        v = v if isinstance(v, Mapping) else {}
        for k in v:
            if k not in ("fenetre", "fiabilite", "source"):
                problemes.append(f"{or_} : champ inconnu {k!r}")
        fen = v.get("fenetre")
        if isinstance(fen, bool) or not isinstance(fen, int) or fen < 1:
            problemes.append(f"{or_}.fenetre : entier >= 1 attendu (lu : {fen!r})")
            continue
        reliab = v.get("fiabilite")
        if reliab not in reliabilities:
            problemes.append(f"{or_}.fiabilite : l'une de {', '.join(reliabilities)} (lu : {reliab!r})")
            continue
        src = v.get("source")
        if src is not None and (not isinstance(src, str) or not src.strip()):
            problemes.append(f"{or_}.source : texte attendu")
            src = None
        out[mid.lower()] = Model(id=mid, fenetre=fen, fiabilite=reliab,
                                  source=src.strip() if src else None)
    return out


def _shapes(m: str) -> list[str]:
    """The forms under which to look up a model identifier: itself, without
    its provider prefix ("zai/GLM-5.3"), then both without their date suffix
    ("claude-haiku-4-5-20251001" -> "claude-haiku-4-5"). Shared by the
    built-in catalogue and the declared one."""
    out = [m]
    if "/" in m:
        out.append(m.rsplit("/", 1)[1])
    return out + [d.group(1) for c in out if (d := RE_DATE.match(c))]


def catalog_model(modele: Optional[str], models: Mapping[str, Model]) -> Optional[Model]:
    """The catalogue entry of a measured model: exact (case-insensitive), then
    without provider prefix ("zai/GLM-5.3"), then without date suffix
    ("claude-haiku-4-5-20251001" -> "claude-haiku-4-5")."""
    if not modele:
        return None
    m = modele.lower()
    if m.endswith(SUFFIXE_1M):
        m = m[:-len(SUFFIXE_1M)]
    # A dated snapshot ("claude-haiku-4-5-20251001"): its model. Another variant
    # ("GLM-5.3-Turbo") does not inherit a neighbouring window.
    for c in _shapes(m):
        if c in models:
            return models[c]
    return None


def declared_window(modele: Optional[str],
                     declares: Optional[Iterable[Mapping]]) -> Optional[int]:
    """The window the HOST declares for this model, in the catalogue of its
    tool's installation (`[{id, fenetre}]`, the capabilities JSON). Matching is
    that of `modele_du_catalogue` (case, "[1m]" suffix, provider prefix, date
    suffix), in BOTH directions: the served model may be only the last segment
    of the declared identifier ("GLM-5.3" served, "account:…/GLM-5.3" declared:
    the ZCode dialect). An entry without a window, an unreadable shape:
    nothing, never invented. Pure."""
    if not modele or not declares:
        return None
    m = modele.lower()
    if m.endswith(SUFFIXE_1M):
        m = m[:-len(SUFFIXE_1M)]
    shapes = set(_shapes(m))
    for d in declares:
        if not isinstance(d, Mapping):
            continue
        fen = d.get("fenetre")
        if isinstance(fen, bool) or not isinstance(fen, int) or fen < 1:
            continue
        did = d.get("id")
        if isinstance(did, str) and any(f in shapes for f in _shapes(did.lower())):
            return fen
    return None


# Model families: the window by PATTERN on the normalized identifier (lower case,
# without provider prefix, level suffix, "[1m]" or date). Each entry cites its
# source: nothing invented (the "[1m]" suffix alone is an official Claude Code
# marker). Level variants ("-medium" at Cursor) serve the same window as their
# family.
RE_NIVEAU = re.compile(r"-(low|medium|high|xhigh|max)$")

WINDOW_FAMILIES: tuple[tuple[re.Pattern, int, str, str], ...] = (
    (re.compile(r"^claude-(sonnet|opus|fable)-5"), 1_000_000, "officiel",
     "documentation de l'API Anthropic (Current Models, 24/06/2026)"),
    (re.compile(r"^claude-haiku-5"), 1_000_000, "officiel",
     "documentation de l'API Anthropic (Current Models, 24/06/2026)"),
    (re.compile(r"^glm-5"), 1_000_000, "observe",
     "zcode-builtin.json (compactage automatique a 966 000), rapport ZCode de l'etude 2"),
)


def family_window(modele: Optional[str]) -> Optional[Window]:
    """The window of the model's FAMILY, by pattern on the normalized
    identifier: the exact catalogue does not know
    "claude-sonnet-5-5-medium" (a variant inherits nothing, by design), its
    family does. Each entry cites its source. Pure."""
    if not modele:
        return None
    m = modele.lower()
    if m.endswith(SUFFIXE_1M):
        m = m[:-len(SUFFIXE_1M)]
    shapes: list[str] = []
    for c in _shapes(m):
        shapes.append(RE_NIVEAU.sub("", c))
    for reason, window_, fiabilite, source in WINDOW_FAMILIES:
        for c in shapes:
            if reason.match(c):
                return Window(window_, "famille", fiabilite, source)
    return None


# The DEFAULT nature of the value, when the connector does not state it (an older
# connector in service): checked at the source per adapter. Cursor-agent: the CLI
# only gives the cumulative usage of a turn's calls, and the client adds each turn
# without seeing compactions: always a cumulative total. codex: "cumul" out of
# caution: `thread/tokenUsage/updated` carries a `total` (the session) and a
# `last` (the last call), never seen with a value for lack of an account, so no
# percentage (nor automatic handoff) until the connector itself says
# "remplissage" (fill level) of a verified value.
# `nature_mesure` of the tool sheet.
NATURE_BY_TOOL: dict[str, str] = do.table("nature_mesure")


def fenetre(modele: Optional[str], contexte_max: Optional[int],
            models: Mapping[str, Model],
            declares: Optional[Iterable[Mapping]] = None) -> Window:
    """The single chain (the first that answers, with its source stated): what
    the ADAPTER read (`contexte_max`), otherwise what the HOST declares for
    this model (catalogue of its tool's installation), otherwise Claude Code's
    "[1m]" suffix, otherwise the exact catalogue, otherwise the model's FAMILY
    by pattern (a level variant serves its family's window), otherwise
    unknown: stated, never silent."""
    if contexte_max:
        return Window(contexte_max, "adaptateur", "observe")
    declared_one = declared_window(modele, declares)
    if declared_one is not None:
        # The host does not state its reliability (the connector reads the tool's source
        # without returning it): the gauge only shows the source.
        return Window(declared_one, "poste", None)
    if modele and modele.lower().endswith(SUFFIXE_1M):
        return Window(WINDOW_1M, "modele", "officiel",
                       "suffixe [1m] de Claude Code : fenêtre d'un million")
    input_count = catalog_model(modele, models)
    if input_count is not None:
        return Window(input_count.fenetre, "catalogue", input_count.fiabilite, input_count.source)
    family = family_window(modele)
    if family is not None:
        return family
    return Window(None, None, None,
                   "fenêtre inconnue (ni mesurée, ni au catalogue, ni de famille connue pour ce modèle)"
                   if modele else None)


def _dt(v) -> Optional[datetime]:
    if v is None or isinstance(v, datetime):
        return v
    return parse(v)


def fresh_in_turn(en_tour, metric_at, now: datetime, fresh_s: float) -> bool:
    """Is the session in the middle of a turn NOW: `en_tour` measured true,
    and the measure less than `fraiche_s` old (the connector repeats it during
    a turn; a dead connector lets it age)."""
    if not en_tour:
        return False
    t = _dt(metric_at)
    return t is not None and t > now - timedelta(seconds=float(fresh_s))


def percentage(used: Optional[int], maxi: Optional[int]) -> Optional[int]:
    if used is None or not maxi:
        return None
    return int(round(100.0 * used / maxi))


def vue(row: Mapping, models: Mapping[str, Model], now: datetime,
        fresh_s: float,
        declares: Optional[Iterable[Mapping]] = None) -> Optional[dict]:
    """The served shape (session view, participants, hosts, pulse). The four
    states are never silent: a FAILED measure returns its state line (with the
    reason, no 0 % gauge); a CUMULATIVE value never gives a percentage; an
    outdated value says so (greyed out by the interface). None: the session
    never measured anything and nothing failed: no gauge (only if the session
    declares the measure). `declares`: the catalogue the host declares for the
    session's tool, when the caller has it."""
    etat = row.get("mesure_etat")
    if etat == "echec":
        return {
            "modele": row.get("modele"),
            "nature": row.get("nature") or "remplissage",
            "etat": "echec",
            "raison": row.get("mesure_raison"),
            "mesure_le": row.get("mesure_le"),
            "contexte_utilise": None,
            "contexte_max": None,
            "pourcentage": None,
        }
    if row.get("mesure_le") is None:
        return None
    f = fenetre(row.get("modele"), row.get("contexte_max"), models, declares)
    used = row.get("contexte_utilise")
    turn = row.get("en_tour")
    # The age of the VALUE (as stated by the host), falling back to reception for a
    # connector that does not say.
    of_ = row.get("mesure_du") or row.get("mesure_le")
    # The nature of the value: stated by the connector, otherwise by the tool (an
    # older connector does not say: cursor's value is a cumulative total by
    # construction). A cumulative total is never compared to a window: no percentage,
    # the raw value reads "cumul".
    nature = row.get("nature") or NATURE_BY_TOOL.get(row.get("agent_type")) or "remplissage"
    pct = None
    if nature != "cumul":
        pct = percentage(used, f.valeur)
        if pct is not None and pct > 100:
            # A value above its window is not a fill level (probably a cumulative total):
            # never "225 %".
            pct = None
    return {
        "modele": row.get("modele"),
        "nature": nature,
        "etat": etat or "ok",
        "raison": row.get("mesure_raison"),
        "contexte_utilise": used,
        "contexte_max": f.valeur,
        "contexte_max_source": f.source,
        "contexte_max_fiabilite": f.fiabilite,
        "contexte_max_note": f.note,
        "pourcentage": pct,
        # Raw measure (the last value sent) and what it is worth now (outdated: None; we
        # no longer know).
        "en_tour_mesure": None if turn is None else bool(turn),
        "en_tour": (fresh_in_turn(turn, row.get("mesure_le"), now, fresh_s)
                    if turn is not None else None),
        "mesure_le": row.get("mesure_le"),
        # When the value was taken, and its age: that is what is displayed; `perimee`
        # remains about RECEPTION (a silent host).
        "mesure_du": row.get("mesure_du"),
        "age_s": age_s(of_, now),
        "perimee": stale(row, now),
        # The value itself is outdated (greyed out by the interface): a 12-hour-old value
        # no longer reads as fresh.
        "valeur_perimee": (a := age_s(of_, now)) is not None and a > STALE_VALUE_S,
    }


def age_s(metric_at, now: datetime) -> Optional[int]:
    """The age of a measure, in seconds (None: never measured, or
    unreadable)."""
    t = _dt(metric_at)
    return None if t is None else max(0, int((now - t).total_seconds()))


def ageless(vue: Optional[dict]) -> Optional[dict]:
    """The view of a measure without `age_s`: the age moves every second,
    which prevented the 304 of interface reads; the client recomputes it from
    `mesure_du`/`mesure_le` with its corrected clock. The sessions API
    (`/v2/sessions/{id}/capacites`, read by the connector) keeps `age_s`.
    Pure."""
    if vue is None:
        return None
    return {k: v for k, v in vue.items() if k != "age_s"}


def stale(row: Mapping, now: datetime,
            stale_s: float = STALE_RECEPTION_S) -> bool:
    """Is the measure of a LIVE session too old to read as fresh? An ended
    session keeps its last measure as is."""
    if row.get("ended_at") is not None:
        return False
    a = age_s(row.get("mesure_le"), now)
    return a is not None and a > stale_s


# -- the host service's send --------------------------------------------

def sort_upload(item: Mapping, session: Optional[Mapping], machine_id: int,
                allowed_ones: tuple = CAPS_METRIC, *,
                proprietaire: Optional[int] = None) -> Optional[dict]:
    """Is an element of `PUT /v2/poste/sessions/mesures` acceptable? None:
    yes; otherwise the explicit refusal `{code, raison}`. `session`: the
    session's row (`machine_id`, `proprietaire`, `ended_at`), None if it does
    not exist; `machine_id` and `proprietaire`: the token's machine and its
    user; `permises`: the capabilities a connector declares for a session (all
    those of session scope in the vocabulary). Pure.

    - a session of the token's machine, recognized by its IDENTIFIER (two
      users may each have a machine "sentinel"); someone else's session is
      `inconnue`, word for word like a non-existent session (nothing can be
      enumerated); a session of another machine of the same user,
      `autre_machine`;
    - still open (`session_terminee`);
    - the connector only declares session-scope capabilities for a session
      (`capacite_hors_poste`);
    - every measured field must be covered by a capability the send declares
      present (`capacite_non_declaree`)."""
    sid = item.get("session_id")
    unknown_one = {"code": "inconnue", "raison": f"session {sid} inconnue d'Agora"}
    if session is None:
        return unknown_one
    if session.get("machine_id") != machine_id:
        if not ownership.owns(proprietaire, session.get("proprietaire")):
            return unknown_one
        return {"code": "autre_machine",
                "raison": f"la session {sid} n'est pas une session de cette machine : un "
                          "poste ne mesure que les sessions de sa machine"}
    if session.get("ended_at") is not None:
        return {"code": "session_terminee", "raison": f"la session {sid} est terminée"}
    present_ones = item.get("presentes") or {}
    missing = item.get("absentes") or {}
    outside = sorted(c for c in (*present_ones, *missing) if c not in allowed_ones)
    if outside:
        return {"code": "capacite_hors_poste",
                "raison": "le connecteur ne déclare pour une session que "
                          f"{', '.join(allowed_ones)} (lu : {', '.join(outside)})"}
    metrics = item.get("mesures") or {}
    lacking = sorted({CAP_OF_FIELD[k] for k, v in metrics.items()
                     if v is not None and k in CAP_OF_FIELD and CAP_OF_FIELD[k] not in present_ones})
    if lacking:
        return {"code": "capacite_non_declaree",
                "raison": "mesure refusée : capacité non déclarée présente dans le même envoi "
                          f"({', '.join(lacking)})"}
    return None


def own_request(type_: Optional[str], user: Optional[int],
                  proprietaire: Optional[int]) -> bool:
    """A compaction request is only seen and closed by the owner of its
    session. `type_`: the action's (None: it does not exist); `proprietaire`:
    that of the target session. False: the same 404 as a non-existent
    request."""
    return type_ == COMPACT_TYPE and ownership.owns(user, proprietaire)


def compaction_observed(before_value: Optional[int], after_value: Optional[int]) -> bool:
    """The context dropped by at least half: compaction (or /clear)."""
    return bool(before_value) and after_value is not None and after_value < before_value * FALLBACK


def _thousands(n: int) -> str:
    return f"{n:,}".replace(",", " ")


def size_value(used: Optional[int], maxi: Optional[int]) -> str:
    """« 870 000 / 1 000 000 (87 %) », or « 870 000 tokens » without a
    window."""
    if used is None:
        return "contexte non mesuré"
    if maxi:
        return f"{_thousands(used)} / {_thousands(maxi)} ({percentage(used, maxi)} %)"
    return f"{_thousands(used)} tokens (fenêtre inconnue)"


def session_line(who: str, used: Optional[int], maxi: Optional[int]) -> str:
    """The line dropped into the session (breadcrumb, at most 200 characters):
    what is asked of it and why. It is the human who types /compact, the
    session has nothing to run."""
    t = f"Ton contexte : {size_value(used, maxi)}. " if used is not None else ""
    return (f"{who} demande un compactage. {t}Termine l'étape en cours proprement ; "
            "c'est l'humain qui tapera /compact.")[:200]


def human_line(name_value: str, used: Optional[int], maxi: Optional[int]) -> str:
    """What "For You" tells the human."""
    p = percentage(used, maxi)
    if p is not None:
        return f"La session {name_value} approche de {p} % de son contexte : tape /compact dans la session."
    if used is not None:
        return (f"La session {name_value} a {_thousands(used)} tokens de contexte (fenêtre inconnue) : "
                "tape /compact dans la session.")
    return f"Compactage demandé pour la session {name_value} : tape /compact dans la session."
