"""The model arbiter: pick the best (model, subscription) pair at equivalent
intelligence level according to:
1. the perishable short-term window (`5h`, the leading signal);
2. any lead over the linear pace of the week (`semaine`), plus a strong safety
   brake above `70 %` of the week;
3. the in-flight load of open sessions on each provider between two quota
   readings (capped at `30` points), weighted by a caution factor tied to how
   often the provider is read (`×1.3` on Anthropic, read every 30 min, versus
   `×1` on Z.ai / Google, read every 15 min, then 5 min from `5h >= 60 %`).

Pure: no database, no network. All tuning constants are grouped at the top of
this module so they can be read, justified and adjusted at a glance.
"""

from __future__ import annotations

from dataclasses import dataclass, field
from datetime import datetime
from typing import Any, Iterable, Mapping, Optional

from ..clock import parse

# =============================================================================
# TUNING OF THE ARBITRATION ENGINE (owner decisions)
# =============================================================================

# 1. Weighting `5h` versus `semaine` (week):
#    - The `5h` window resets every 5 hours (perishable capacity): it is the
#      direct base of the pressure (`POIDS_5H = 1.0`).
#    - The week (7 days = 168 h) only adds a penalty in normal regime IF usage
#      is ahead of the linear progress through the week:
#      `avance = max(0, semaine - 100 * ecoule / 7j)`, weighted by
#      `POIDS_AVANCE_SEMAINE` (1.0). So an account at 45 % in mid-week does not
#      mask a nearly empty `5h` window, but an account far ahead of its week
#      gives way earlier.
#    - If the weekly reset date `remise_le` is unknown while `5h` is present,
#      light fallback `semaine * POIDS_SEMAINE_SANS_REMISE` (0.25).
#    - If ONLY the week (or `cycle`) is measured (no active `5h`, e.g.
#      Anthropic), it is worth `semaine * POIDS_SEMAINE_SEULE` (0.85) below
#      70 %, so that at equal usage `5h` (70 %) always presses more than a week
#      (70 % -> 59.5).
#    - Above `SEUIL_FREIN_SEMAINE` (70 %), weekly safety brake: floor
#      `70 + (semaine - 70) * POIDS_SURCHAUFFE_SEMAINE` (1.5 -> 85 at 80 %,
#      100 at 90 %, 115 at 100 %), guaranteeing a slow-down before the week is
#      exhausted.
WEIGHT_5H: float = 1.0
WEEK_DURATION_S: float = 7 * 86400.0
WEEK_AHEAD_WEIGHT: float = 1.0
WEEK_WEIGHT_NO_RESET: float = 0.25
WEEK_ONLY_WEIGHT: float = 0.85
WEEK_BRAKE_THRESHOLD: float = 70.0
WEEK_OVERHEAT_WEIGHT: float = 1.5

# Backward compatibility for callers that read PRESSION_FENETRES.
PRESSION_FENETRES: dict[str, float] = {"5h": WEIGHT_5H, "semaine": WEEK_ONLY_WEIGHT}

# 2. In-flight load per open session (against a herd effect between two
#    readings), capped at `CHARGE_EN_VOL_MAX_PTS` (30 points) so that an active
#    fleet never smothers a subscription whose week is still fresh, with a
#    caution factor according to the quota refresh interval:
#    - Z.ai / Google: read every 15 min (5 min from 5h >= 60 %) -> caution 1.0
#    - Anthropic: reading frozen at 30 min (429 limit of the usage API)
#      -> caution 1.3
ACTIVE_SESSION_LOAD_PTS: float = 6.0   # session `en_tour`/`travaille`, just born (< 3 min) or spawn in progress
IDLE_SESSION_LOAD_PTS: float = 2.0    # warm session between two turns (message < 15 min), dormant watches excluded
IN_FLIGHT_LOAD_MAX_PTS: float = 30.0
ACTIVE_BIRTH_WINDOW_S: float = 180.0
WARM_SESSION_WINDOW_S: float = 900.0
ACCOUNT_REST_MAX: int = 5
PROVIDER_CAUTION_FACTOR: dict[str, float] = {
    "anthropic": 1.3,
}

# 3. Backup accounts are excluded from everyday arbitration, except at the
#    small-hands rank: there a backup account is a candidate like any other
#    (OpenRouter's free models, for instance, take the light work off the paid
#    subscriptions).
DEFAULT_FALLBACK: frozenset[str] = frozenset({"cursor", "openrouter", "mistral", "openai"})
SMALL_HANDS_RANK: int = 10

# 4. Accounts whose models are not listed in the catalogue but declared by the
#    machine (its tool's `modeles`): the arbiter takes them from the machine's
#    offer, kept to what `offer_model_allowed` lets through.
OFFER_CATALOGUE_PROVIDERS: frozenset[str] = frozenset({"openrouter", "mistral", "xai", "openai"})

# 5. Providers whose accounts do not guarantee Zero Data Retention (ZDR).
#    Any provider outside this set is treated as ZDR-compliant.
NON_ZDR_PROVIDERS: frozenset[str] = frozenset({"openrouter", "mistral", "xai", "openai"})

# Feature gate: OpenRouter's free models are eligible for automatic arbitration
# on repositories marked as not requiring ZDR in the Machines screen, while
# repositories requiring ZDR (the default) exclude `NON_ZDR_PROVIDERS`.
OPENROUTER_AUTO_LAUNCH: bool = True

# Feature gate: Mistral credit is pay-as-you-go; keep it closed to automatic
# arbitration until a real session is validated and the owner enables it.
# Explicit `--tool vibe` launches remain allowed (subject to ZDR).
MISTRAL_AUTO_LAUNCH: bool = False

# Feature gate: xAI (Grok Build) is excluded from ZDR-required repositories and
# held out of automatic arbitration until a real session is validated on a
# disposable repository (`--tool grok` remains usable on ZDR-exempt repos).
XAI_AUTO_LAUNCH: bool = False

# Feature gate: the free ChatGPT account (Codex) is a backup, without ZDR, and
# is held out of automatic arbitration until a real session is validated.
# Explicit `--tool codex` launches remain allowed (subject to ZDR).
OPENAI_AUTO_LAUNCH: bool = False

# Mapping from subscription to catalogue key prefixes (kept for legacy callers).
PREFIXES_OF_PROVIDER: dict[str, tuple[str, ...]] = {
    "anthropic": ("claude-",),
    "google": ("gemini-",),
    "zai": ("glm-",),
}

# Default spawn tool per provider (fallback when a caller omits an explicit tool).
DEFAULT_TOOL_OF_PROVIDER: dict[str, str] = {
    "anthropic": "claude-code",
    "google": "gemini",
    "zai": "zcode",
    "cursor": "cursor-agent",
    "openrouter": "opencode",
    "mistral": "vibe",
    "xai": "grok",
    "openai": "codex",
}

# Reverse mapping for scope resolution when only a tool name is known.
_PROVIDER_OF_TOOL: dict[str, str] = {
    "claude-code": "anthropic",
    "gemini": "google",
    "zcode": "zai",
    "cursor-agent": "cursor",
    "cursor-ide": "cursor",
    "opencode": "openrouter",
    "vibe": "mistral",
    "grok": "xai",
    "codex": "openai",
}

# Feature gate: Claude models served through Antigravity (`gemini` + `claude-*`)
# are scored against the `claude-gpt` quota scope and proposed for automatic
# launch since a real session passed end-to-end validation (welcome sheet,
# commands, measured context).
CLAUDE_VIA_ANTIGRAVITY_AUTO_LAUNCH: bool = True
ANTIGRAVITY_CLAUDE_PREFIXES: tuple[str, ...] = ("claude-opus-", "claude-sonnet-")


def _bare_model(model_id: Optional[str]) -> str:
    s = (model_id or "").strip().lower()
    if "/" in s:
        s = s.rsplit("/", 1)[-1]
    return s


def scopes_for_model(tool: Optional[str], model_id: Optional[str],
                     provider: Optional[str] = None) -> tuple[str, ...]:
    """Returns the quota scopes that apply to a `(tool, model)` pair, ordered
    from account-wide (`""`) to model-family scope. Pure."""
    prov = (provider or _PROVIDER_OF_TOOL.get((tool or "").strip().lower()) or "").strip().lower()
    m = _bare_model(model_id)
    if prov == "anthropic":
        if m.startswith("claude-fable"):
            return ("", "fable")
        if m.startswith("claude-opus"):
            return ("", "opus")
        if m.startswith("claude-sonnet"):
            return ("", "sonnet")
        return ("",)
    if prov == "google":
        if m.startswith(("claude-", "gpt-")):
            return ("", "claude-gpt")
        return ("", "gemini")
    return ("",)


def candidate_specs(provider: str, *,
                    include_antigravity_claude: bool = CLAUDE_VIA_ANTIGRAVITY_AUTO_LAUNCH
                    ) -> tuple[tuple[str, tuple[str, ...], bool], ...]:
    """Returns `(tool, model_prefixes, auto_launch)` specs for a provider.
    Claude models on Antigravity (`gemini` + `claude-*`) are listed with
    `auto_launch = include_antigravity_claude` so they can be scored without
    being proposed for automatic launch until enabled. Pure."""
    if provider == "anthropic":
        return (("claude-code", ("claude-",), True),)
    if provider == "google":
        return (
            ("gemini", ("gemini-",), True),
            # Antigravity serves Claude Opus and Sonnet, not Fable nor Haiku.
            ("gemini", ANTIGRAVITY_CLAUDE_PREFIXES, bool(include_antigravity_claude)),
        )
    if provider == "zai":
        return (("zcode", ("glm-",), True),)
    if provider == "cursor":
        return (("cursor-agent", (), True),)
    if provider == "openrouter":
        return (("opencode", (), bool(OPENROUTER_AUTO_LAUNCH)),)
    if provider == "mistral":
        return (("vibe", (), bool(MISTRAL_AUTO_LAUNCH)),)
    if provider == "xai":
        return (("grok", (), bool(XAI_AUTO_LAUNCH)),)
    if provider == "openai":
        return (("codex", (), bool(OPENAI_AUTO_LAUNCH)),)
    return ()


def provider_guarantees_zdr(provider: Optional[str]) -> bool:
    """Whether `provider` is deemed to guarantee Zero Data Retention (ZDR).
    Providers in `NON_ZDR_PROVIDERS` return False; all other subscriptions are
    treated as ZDR-compliant. Pure."""
    return (provider or "").strip().lower() not in NON_ZDR_PROVIDERS


def offer_model_allowed(provider: Optional[str], model_id: Optional[str]) -> bool:
    """Whether a model declared by a machine may be chosen for an account
    whose catalogue is the machine's offer: OpenRouter's key is capped at $0,
    so only its `:free` variants. Pure."""
    m = (model_id or "").strip().lower()
    if not m:
        return False
    if (provider or "").strip().lower() == "openrouter":
        return m.endswith(":free")
    return True

SATURATION_THRESHOLD: float = 100.0
# The level for the work no other model can do: asked for by name only, never
# used as a fallback for another level, and never replaced by another model.
RESERVED_RANK: int = 50
MAX_ARBITRABLE_RANK: int = RESERVED_RANK
LEVELS_ROLES: dict[int, str] = {
    10: "petite main",
    20: "agent",
    30: "coordinateur",
    40: "expert",
    RESERVED_RANK: "no one else",
}

# A model ranked one notch under a level belongs to that level, rated below
# its exact members: it is tried once every exact member is at the wall or
# near it, never before an available one.
SUB_LEVEL_NOTCH: int = 1


def level_of_rank(rang: Optional[int]) -> Optional[int]:
    """The arbitration level a catalogue rank serves: itself for a level, the
    level right above it for a notch under one, None for any other rank (kept
    out of automatic arbitration). Pure."""
    if not isinstance(rang, int):
        return None
    if rang in LEVELS_ROLES:
        return rang
    if rang + SUB_LEVEL_NOTCH in LEVELS_ROLES:
        return rang + SUB_LEVEL_NOTCH
    return None


def role_of_rank(rang: Optional[int]) -> str:
    """The name of the level a rank serves (a notch under a level: that
    level). Pure."""
    niveau = level_of_rank(rang)
    return LEVELS_ROLES[niveau] if niveau is not None else f"rang {rang}"


def _dt(v: Any) -> Optional[datetime]:
    if v is None or isinstance(v, datetime):
        return v
    try:
        return parse(str(v))
    except (TypeError, ValueError):
        return None


def factor_prudence(provider: Optional[str]) -> float:
    """Caution multiplier tied to the provider's quota refresh interval (`1.3`
    on Anthropic at 30 min, `1.0` elsewhere). Pure."""
    return float(PROVIDER_CAUTION_FACTOR.get(provider or "", 1.0))


def classify_in_flight_session(*, en_tour: bool, activity_state: Optional[str] = None,
                           started_at: Optional[str] = None,
                           last_message_at: Optional[str] = None,
                           now: Optional[datetime] = None) -> str:
    """Classifies an open session as:
    - `'active'`: `en_tour`, `activite_etat == 'travaille'`, or spawned less
      than `FENETRE_NAISSANCE_ACTIVE_S` ago (3 min, before its first reading);
    - `'repos'` (resting): between two turns but warm (spoke or started less
      than `FENETRE_SESSION_TIEDE_S` = 15 min ago);
    - `'dormante'` (dormant): a watch, or a session kept idle waiting for a
      human answer (> 15 min without turn or message): no LLM quota consumed,
      so it must neither skew arbitration nor lower the preventive threshold.
    Note: `sessions.activite_le` timestamps the last state *report* (even
    `inactif`) and must never be mistaken for an active turn. Pure."""
    if en_tour or (activity_state or "").strip().lower() == "travaille":
        return "active"
    if now is None:
        return "dormante"
    dt_start = _dt(started_at)
    if dt_start is not None and 0.0 <= (now - dt_start).total_seconds() <= ACTIVE_BIRTH_WINDOW_S:
        return "active"
    for raw in (last_message_at, started_at):
        dt = _dt(raw)
        if dt is not None and 0.0 <= (now - dt).total_seconds() <= WARM_SESSION_WINDOW_S:
            return "repos"
    return "dormante"


def _weekly_penalty(week_usage: float, week_reset: Optional[str], now: Optional[datetime],
                 *, with_5h: bool) -> tuple[float, float]:
    """Returns `(contribution_courante, frein_surchauffe)` of a weekly window:
    - `frein_surchauffe` (overheat brake) applies as soon as
      `u_sem > SEUIL_FREIN_SEMAINE` (`70 %`);
    - `contribution_courante` is the penalty for being ahead of the calendar
      if `avec_5h` and `remise_sem`/`now` are known, otherwise `u_sem * 0.25`
      (with `5h`) or `u_sem * 0.85` (without `5h`). Pure."""
    brake = (WEEK_BRAKE_THRESHOLD + (week_usage - WEEK_BRAKE_THRESHOLD) * WEEK_OVERHEAT_WEIGHT
             if week_usage > WEEK_BRAKE_THRESHOLD else 0.0)
    if not with_5h:
        return week_usage * WEEK_ONLY_WEIGHT, brake
    dt_rem = _dt(week_reset)
    if now is not None and dt_rem is not None:
        remaining_s = (dt_rem - now).total_seconds()
        if 0.0 < remaining_s <= WEEK_DURATION_S:
            elapsed_pct = 100.0 * (WEEK_DURATION_S - remaining_s) / WEEK_DURATION_S
            avance = max(0.0, week_usage - elapsed_pct)
            return avance * WEEK_AHEAD_WEIGHT, brake
    return week_usage * WEEK_WEIGHT_NO_RESET, brake


@dataclass(frozen=True)
class Account:
    """A subscription as seen by the arbiter: its provider, its measured quotas
    (`fenetre -> utilisation` in %), the reset dates if known
    (`fenetre -> ISO`), the number of sessions open on it (`actives` /
    `repos`) at instant `now`, and optional per-scope sub-accounts (`scopes`)."""
    provider: str
    quotas: Mapping[str, Optional[float]]
    remises: Mapping[str, Optional[str]] = field(default_factory=dict)
    sessions_actives: int = 0
    sessions_repos: int = 0
    now: Optional[datetime] = None
    scopes: Mapping[str, "Account"] = field(default_factory=dict)

    def _matched_scopes(self, applicable: Iterable[str]) -> list["Account"]:
        if not self.scopes:
            return []
        matched = [self.scopes[sc] for sc in applicable if sc in self.scopes]
        if matched:
            return matched
        if "" in self.scopes:
            return [self.scopes[""]]
        return list(self.scopes.values())

    def pressure_for(self, applicable: Iterable[str],
                     poids: Optional[Mapping[str, float]] = None) -> float:
        """Maximum pressure across all applicable quota scopes. Falls back to
        the flat account pressure when no per-scope buckets exist. Pure."""
        matched = self._matched_scopes(applicable)
        if matched:
            return max(sub.pressure(poids) for sub in matched)
        return self.pressure(poids)

    def is_saturated_for(self, applicable: Iterable[str]) -> bool:
        """True if any applicable quota scope is saturated (>= 100 %). Pure."""
        matched = self._matched_scopes(applicable)
        if matched:
            return any(sub.is_saturated() for sub in matched)
        return self.is_saturated()

    def valid_quotas(self) -> dict[str, float]:
        """Measured windows that are positive and not outdated (if `now` and
        `remises` are given, an old window whose `remise_le <= now` is ignored).
        Pure."""
        out: dict[str, float] = {}
        for f, u in (self.quotas or {}).items():
            if u is None or not isinstance(u, (int, float)) or u < 0:
                continue
            if self.now is not None and self.remises:
                rem = _dt(self.remises.get(f))
                if rem is not None and rem <= self.now:
                    continue
            out[f] = float(u)
        return out

    def in_flight_load(self) -> float:
        """Extra pressure caused by the sessions really active or warm on this
        provider, weighted by its caution factor and capped at
        `CHARGE_EN_VOL_MAX_PTS` (30 points). Pure."""
        act = max(0, int(self.sessions_actives))
        rep = min(ACCOUNT_REST_MAX, max(0, int(self.sessions_repos)))
        if not act and not rep:
            return 0.0
        raw = factor_prudence(self.provider) * (
            act * ACTIVE_SESSION_LOAD_PTS + rep * IDLE_SESSION_LOAD_PTS
        )
        return min(IN_FLIGHT_LOAD_MAX_PTS, raw)

    def pressure(self, poids: Optional[Mapping[str, float]] = None) -> float:
        """Overall pressure of the account:
        `pression_quotas(5h, semaine, cycle) + charge_en_vol()`.
        When per-scope sub-accounts are present and no flat quotas are set,
        returns the maximum pressure across its scopes. Pure."""
        if self.scopes and not self.quotas:
            return max((sub.pressure(poids) for sub in self.scopes.values()), default=0.0)
        valides = self.valid_quotas()
        if not valides:
            return self.in_flight_load()
        if poids is not None and dict(poids) != PRESSION_FENETRES:
            base = max((u * poids.get(f, 1.0) for f, u in valides.items()), default=0.0)
            return base + self.in_flight_load()

        five_hour_usage = valides.get("5h")
        week_usage = valides.get("semaine")
        others_list = [u for f, u in valides.items() if f not in ("5h", "semaine")]

        candidates: list[float] = []
        if five_hour_usage is not None:
            current = five_hour_usage * WEIGHT_5H
            if week_usage is not None:
                week_contribution, week_brake = _weekly_penalty(
                    week_usage, (self.remises or {}).get("semaine"), self.now, with_5h=True)
                current += week_contribution
                candidates.append(week_brake)
            candidates.append(current)
        elif week_usage is not None:
            week_contribution, week_brake = _weekly_penalty(
                week_usage, (self.remises or {}).get("semaine"), self.now, with_5h=False)
            candidates.extend((week_contribution, week_brake))

        if others_list:
            candidates.append(max(others_list))

        base = max(candidates) if candidates else 0.0
        return base + self.in_flight_load()

    def is_saturated(self) -> bool:
        """True as soon as an active window reaches the ceiling (100 %). Pure."""
        if self.scopes and not self.quotas:
            return any(sub.is_saturated() for sub in self.scopes.values())
        return any(u >= SATURATION_THRESHOLD for u in self.valid_quotas().values())


@dataclass(frozen=True)
class AvailableModel:
    """A `(tool, model)` candidate an account can serve: its catalogue key,
    rank, provider account, capabilities, explicit spawn tool, and applicable
    quota scopes."""
    id: str
    rang: Optional[int]
    compte: str            # the provider of the subscription that carries it
    capacites: frozenset[str] = frozenset()   # ex. {"video", "image"}
    outil: str = ""
    portees: tuple[str, ...] = ()


@dataclass(frozen=True)
class Arbiter:
    """The decision rule, adjustable: optional window weights, excluded accounts
    (backup and manual-only), rank tolerance."""
    poids_fenetres: Optional[Mapping[str, float]] = None
    secours: frozenset[str] = DEFAULT_FALLBACK
    manuel_seulement: frozenset[str] = frozenset()
    tolerance_rang: int = 0

    def eligibles(self, modeles: Iterable[AvailableModel]) -> list[AvailableModel]:
        """The models served, backup and manual-only accounts left out. Pure."""
        return [m for m in modeles
                if m.compte not in self.secours and m.compte not in self.manuel_seulement]

    def category(self, modeles: Iterable[AvailableModel], rang: int,
               capacites: frozenset[str] = frozenset()) -> list[AvailableModel]:
        """The equivalents of a requested level: equal rank (within
        `tolerance_rang`) plus the notch rated under it, capabilities covered,
        manual-only accounts ALWAYS excluded (even at small-hands rank), backup
        excluded except at the small-hands rank. Pure."""
        bottom, top = rang - self.tolerance_rang, rang + self.tolerance_rang
        pool = [m for m in modeles if m.compte not in self.manuel_seulement]
        if rang != SMALL_HANDS_RANK:
            pool = [m for m in pool if m.compte not in self.secours]
        return [m for m in pool
                if m.rang is not None and (bottom <= m.rang <= top
                                           or level_of_rank(m.rang) == rang)
                and capacites <= m.capacites
                and (m.compte not in self.secours or m.rang == SMALL_HANDS_RANK)]

    def _scopes_of(self, m: AvailableModel) -> tuple[str, ...]:
        return m.portees or scopes_for_model(m.outil or None, m.id, m.compte)

    def _pressure_of(self, account_name: str, comptes: Mapping[str, Account]) -> float:
        if account_name not in comptes:
            return 0.0
        return comptes[account_name].pressure(self.poids_fenetres)

    def _pressure_of_model(self, m: AvailableModel, comptes: Mapping[str, Account]) -> float:
        if m.compte not in comptes:
            return 0.0
        return comptes[m.compte].pressure_for(self._scopes_of(m), self.poids_fenetres)

    def _is_saturated_model(self, m: AvailableModel, comptes: Mapping[str, Account]) -> bool:
        if m.compte not in comptes:
            return False
        return comptes[m.compte].is_saturated_for(self._scopes_of(m))

    def _is_notch_of(self, m: AvailableModel, rang: int) -> bool:
        """Whether `m` is the model rated a notch under the level `rang`
        (neither an exact member of it, nor a member of another level). Pure."""
        return m.rang is not None and m.rang != rang and level_of_rank(m.rang) == rang

    def _state_key(self, m: AvailableModel, comptes: Mapping[str, Account],
                   preventifs: frozenset[AvailableModel]) -> tuple:
        """Away from the wall first, then away from the preventive threshold
        (`preventifs`: the models that reached it). Pure."""
        return (1 if self._is_saturated_model(m, comptes) else 0,
                1 if m in preventifs else 0)

    def _level_key(self, m: AvailableModel, comptes: Mapping[str, Account], rang: int,
                   preventifs: frozenset[AvailableModel]) -> tuple:
        """Sort key among the members of the requested level: the states, then
        the exact members before the notch rated under the level, then least
        pressed, then closest rank. Pure."""
        return (*self._state_key(m, comptes, preventifs),
                1 if self._is_notch_of(m, rang) else 0,
                self._pressure_of_model(m, comptes),
                abs((m.rang or rang) - rang))

    def _fallback_key(self, m: AvailableModel, comptes: Mapping[str, Account], rang: int,
                      preventifs: frozenset[AvailableModel]) -> tuple:
        """Sort key among the members of the other levels: the states, then the
        closest level first (the notch of a level comes after its exact
        ranks), then least pressed. Pure."""
        return (*self._state_key(m, comptes, preventifs),
                abs((m.rang or rang) - rang),
                self._pressure_of_model(m, comptes))

    def _mention(self, m: AvailableModel, rang: int, preventifs: frozenset[AvailableModel]) -> str:
        """What places a candidate after another one in the trace: at the
        preventive threshold, or rated a notch under the level. Pure."""
        if self._is_notch_of(m, rang):
            return " — one notch below level"
        if m in preventifs:
            return " — preventive"
        return ""

    def choose(self, modeles: Iterable[AvailableModel], comptes: Mapping[str, Account],
                rang: int, capacites: frozenset[str] = frozenset(),
                preventifs: frozenset[AvailableModel] = frozenset()
                ) -> Optional[tuple[AvailableModel, float]]:
        """The `(tool, model, account)` candidate the requested level serves,
        in the order of `_level_key`: an unsaturated candidate always comes
        before a saturated one, a candidate away from its preventive threshold
        before one that reached it, and a notch under the level after the exact
        members away from theirs. Returns None without an equivalent. Pure."""
        category = sorted(
            self.category(modeles, rang, capacites),
            key=lambda m: self._level_key(m, comptes, rang, preventifs),
        )
        if not category:
            return None
        m = category[0]
        return m, self._pressure_of_model(m, comptes)

    def fold(self, modeles: Iterable[AvailableModel], comptes: Mapping[str, Account],
              rang: int, capacites: frozenset[str] = frozenset(),
              preventifs: frozenset[AvailableModel] = frozenset()
              ) -> Optional[tuple[AvailableModel, float]]:
        """Best fallback outside the requested level (e.g. level 40 saturated
        -> unsaturated level 30): the order of `_fallback_key` on the members
        of the other levels. The reserved level has no fallback and serves as
        none. Pure."""
        if rang == RESERVED_RANK:
            return None
        voisins = [
            m for m in self.eligibles(modeles)
            if level_of_rank(m.rang) not in (None, RESERVED_RANK) and level_of_rank(m.rang) != rang
            and capacites <= m.capacites
        ]
        if not voisins:
            return None
        voisins.sort(key=lambda m: self._fallback_key(m, comptes, rang, preventifs))
        m = voisins[0]
        return m, self._pressure_of_model(m, comptes)

    def explanation(self, modeles: Iterable[AvailableModel],
                    comptes: Mapping[str, Account], rang: int,
                    capacites: frozenset[str] = frozenset(),
                    preventifs: frozenset[AvailableModel] = frozenset()) -> str:
        """The line that is displayed or logged: the choice, its pressure,
        saturation and fallback to a neighbouring level if any, and the
        discarded equivalents with their pressure. Pure."""
        choisi = self.choose(modeles, comptes, rang, capacites, preventifs)
        if choisi is None:
            return f"no equivalent at rank {rang}" + (
                f" with {sorted(capacites)}" if capacites else "")
        m, p = choisi
        sature = self._is_saturated_model(m, comptes)
        if sature:
            lignes = [f"{m.id} ({m.compte}, pressure {p:.0f} — saturated)"]
            rep = self.fold(modeles, comptes, rang, capacites, preventifs)
            if rep is not None:
                rm, rp = rep
                lignes.append(f"fallback {role_of_rank(rm.rang)}: {rm.id} ({rm.compte}, pressure {rp:.0f})")
        else:
            lignes = [f"{m.id} ({m.compte}, pressure {p:.0f}{self._mention(m, rang, preventifs)})"]
        trie = sorted(
            self.category(modeles, rang, capacites),
            key=lambda x: self._level_key(x, comptes, rang, preventifs),
        )
        for other_one in trie[1:]:
            if other_one.compte in comptes:
                lignes.append(f"discarded {other_one.id} ({other_one.compte}, pressure "
                              f"{self._pressure_of_model(other_one, comptes):.0f}"
                              f"{self._mention(other_one, rang, preventifs)})")
        return "; ".join(lignes)
