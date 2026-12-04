"""Automatic switch to another tool when credit runs out (a dynamic
preventive threshold on the `5h` window depending on the number of parallel
sessions, plus a rescue at the wall: >= 100 % / 429), and an alert in the open
threads to break the radio silence of stuck sub-agents.

Pure functions: no database, no network, no clock (`now` is passed in). The
flow (alerts, triggering handoffs, loop) lives in
`services/bascule_credit.py`.
"""

from __future__ import annotations

from datetime import datetime
from typing import Any, Iterable, Mapping, Optional, Sequence

from ..clock import PARIS, parse
from ..clock import format_dt as clock_format
from . import model_selection as arb
from . import model_descriptions as cat
from . import tools as do
from .refus import RefusDomaine, field

# =============================================================================
# CREDIT SWITCH THRESHOLDS & DYNAMIC LOAD SHEDDING
# =============================================================================
# - On `semaine` / `cycle` (slow moving): fixed preventive threshold at 90 %.
# - On `5h` (fast moving with a fleet): dynamic threshold (owner decision):
#     * 90 % for <= 1 active session and 0 resting session (nothing wasted when
#       working solo);
#     * -4 points × facteur_prudence(provider) per active session beyond the
#       first;
#     * -1.5 points × facteur_prudence(provider) per open resting session;
#     * floor at 68 %: this produces a self-stabilizing PROGRESSIVE LOAD
#       SHEDDING (as soon as 1 or 2 sub-agents move elsewhere, the threshold
#       rises again for the remaining sessions, which finish the window
#       cleanly).
# - `ECART_STOP_LANCEMENT_5H` (5 points): for NEW spawns and context handoffs
#   (`choisir_meilleur_candidat`), an account is marked "tight" 5 points before
#   its preventive switch threshold (e.g. 85 % solo, 65 % at 6+), which steers
#   every new session to a fresher subscription.
PREVENTIVE_THRESHOLD: float = 90.0
PREVENTIVE_THRESHOLD_5H_BASE: float = 90.0
MARGIN_PER_EXTRA_ACTIVE_SESSION: float = 4.0
MARGIN_PER_IDLE_SESSION: float = 1.5
PREVENTIVE_THRESHOLD_5H_FLOOR: float = 68.0
EARLY_STOP_LAUNCH_GAP_5H: float = 5.0
WALL_THRESHOLD: float = 100.0

# Mapping provider -> preferred spawn tool on a host.
TOOL_OF_PROVIDER: dict[str, str] = {
    "anthropic": "claude-code",
    "google": "gemini",
    "zai": "zcode",
}

# Mapping provider -> key prefixes of the `descriptions_modeles` catalogue
# (single source in `domain/arbitrage_modeles.py`).
PREFIXES_OF_PROVIDER = arb.PREFIXES_OF_PROVIDER

# Reverse: tool -> provider (derived from the single sheet `domain/tools.py`).
PROVIDER_OF_TOOL: dict[str, str] = do.table("fournisseur")

# Cap on the initial brief copied into a synthetic rescue handoff.
FALLBACK_BRIEF_MAX: int = 2400

# Anti-burst: at most one credit switch launched per pass (4 cores).
INTERVAL_SWITCH_S: int = 60

# Warm-cache failover windows:
# - `WARM_HANDOFF_WINDOW_S` (5 min): a session that just spoke, started, or
#   received a message still has a warm prompt cache and can write a preventive
#   handoff cheaply; dormant sessions must never be woken.
# - `WALL_PENDING_WINDOW_S` (15 min): at the 100 % wall, an unanswered incoming
#   message or wake-up within this window means the session is blocked on a real
#   need and should be rescued.
# - `LIVE_429_WINDOW_S` (5 min): TTL for a live 429 reported for a specific
#   session by the connector.
WARM_HANDOFF_WINDOW_S: int = 300
WALL_PENDING_WINDOW_S: int = 900
LIVE_429_WINDOW_S: int = 300


def _dt(v: Any) -> Optional[datetime]:
    if v is None or isinstance(v, datetime):
        return v
    try:
        return parse(str(v))
    except (TypeError, ValueError):
        return None


def session_is_warm(*, en_tour: bool,
                    activity_state: Optional[str] = None,
                    started_at: Optional[str] = None,
                    last_own_message_at: Optional[str] = None,
                    last_incoming_at: Optional[str] = None,
                    now: datetime,
                    warm_window_s: int = WARM_HANDOFF_WINDOW_S) -> bool:
    """True when the session is actively working or just finished a turn
    (warm prompt cache): `en_tour`, `activity_state == 'travaille'`, or
    started, wrote a non-system message, or received an incoming message/wake-up
    within `warm_window_s` (5 min). Dormant sessions return False and must never
    be woken for a credit handoff. Pure."""
    if en_tour or (activity_state or "").strip().lower() == "travaille":
        return True
    for raw in (last_own_message_at, last_incoming_at, started_at):
        dt = _dt(raw)
        if dt is not None and 0.0 <= (now - dt).total_seconds() <= warm_window_s:
            return True
    return False


def session_eligible_for_failover(
    state: str, *,
    en_tour: bool,
    activity_state: Optional[str] = None,
    started_at: Optional[str] = None,
    last_own_message_at: Optional[str] = None,
    last_incoming_at: Optional[str] = None,
    now: datetime,
    has_live_429: bool = False,
    handoff_waiting: bool = False,
    warm_window_s: int = WARM_HANDOFF_WINDOW_S,
    wall_pending_window_s: int = WALL_PENDING_WINDOW_S,
) -> bool:
    """Whether a session should be acted upon by credit failover (or wall
    alerting) rather than left asleep:
    - Dormant sessions return False in both preventive and wall modes;
    - In `preventif`: True only when warm (just finished a turn / spoke /
      started / received a message within `warm_window_s`, or currently active;
      in-turn sessions are still deferred until the turn finishes);
    - In `mur`: True when warm/active, when a live 429 was reported for this
      session, when a handoff is already stuck waiting for its handoff note, or
      when an unanswered incoming message or wake-up arrived within
      `wall_pending_window_s`. Pure."""
    if session_is_warm(
        en_tour=en_tour,
        activity_state=activity_state,
        started_at=started_at,
        last_own_message_at=last_own_message_at,
        last_incoming_at=last_incoming_at,
        now=now,
        warm_window_s=warm_window_s,
    ):
        return True
    if state != "mur":
        return False
    if has_live_429 or handoff_waiting:
        return True
    dt_in = _dt(last_incoming_at)
    if dt_in is None:
        return False
    age_in = (now - dt_in).total_seconds()
    if not (0.0 <= age_in <= wall_pending_window_s):
        return False
    dt_own = _dt(last_own_message_at)
    return dt_own is None or dt_in > dt_own


def paris_reset_hour(remise_le: Optional[str], now: Optional[datetime] = None) -> Optional[str]:
    """Formats `remise_le` (ISO) as a short Paris time ("01:29" if the same day
    or within 24 h, "26/11 06:00" otherwise). None if absent or unreadable."""
    dt = _dt(remise_le)
    if dt is None:
        return None
    loc = dt.astimezone(PARIS)
    if now is not None:
        now_loc = now.astimezone(PARIS)
        if loc.date() == now_loc.date() or (dt - now).total_seconds() < 18 * 3600:
            return loc.strftime("%H:%M")
    return loc.strftime("%d/%m %H:%M")


def _short_duration(seconds_count: float) -> str:
    s = max(0, int(seconds_count))
    if s < 60:
        return f"{s} s"
    m = s // 60
    if m < 60:
        return f"{m} min"
    h, rm = divmod(m, 60)
    return f"{h} h {rm:02d}" if rm else f"{h} h"


def preventive_threshold_5h(provider: Optional[str] = None, *,
                       sessions_actives: int = 0,
                       sessions_repos: int = 0,
                       base: float = PREVENTIVE_THRESHOLD_5H_BASE,
                       plancher: float = PREVENTIVE_THRESHOLD_5H_FLOOR) -> float:
    """Dynamic preventive threshold on the `5h` window according to the number
    of parallel sessions on this provider and how often it is refreshed. Equals
    `base` (`90 %`) for <= 1 active session and no resting session, and drops
    down to `plancher` (`68 %`) as the fleet grows. Pure."""
    sup_act = max(0, int(sessions_actives) - 1)
    rep = min(arb.ACCOUNT_REST_MAX, max(0, int(sessions_repos)))
    if sup_act == 0 and rep == 0:
        return float(base)
    prudence = arb.factor_prudence(provider)
    removal = prudence * (sup_act * MARGIN_PER_EXTRA_ACTIVE_SESSION + rep * MARGIN_PER_IDLE_SESSION)
    return max(float(plancher), float(base) - removal)


def window_enabled(q: Mapping[str, Any], now: datetime) -> bool:
    """True if the quota window is valid and not outdated (an old window whose
    `remise_le` is already past, e.g. Anthropic's 5h frozen for weeks, must
    neither trigger nor mask the rest). Pure."""
    u = q.get("utilisation")
    if u is None or not isinstance(u, (int, float)) or u < 0:
        return False
    rem = _dt(q.get("remise_le"))
    if rem is not None and rem <= now:
        return False
    return True


def _filter_by_scopes(quotas_of_account: Iterable[Mapping[str, Any]],
                      scopes: Optional[Iterable[str]]) -> list[dict]:
    rows = [dict(q) for q in (quotas_of_account or ())]
    if scopes is None:
        return rows
    allowed = {str(s or "").strip().lower() for s in scopes}
    matched = [q for q in rows if str(q.get("scope") or "").strip().lower() in allowed]
    if matched:
        return matched
    general = [q for q in rows if not str(q.get("scope") or "").strip()]
    return general or rows


def state_account(quotas_of_account: Iterable[Mapping[str, Any]],
                now: datetime, *,
                preventive_threshold: float = PREVENTIVE_THRESHOLD,
                preventive_threshold_5h_value: Optional[float] = None,
                wall_threshold: float = WALL_THRESHOLD,
                scopes: Optional[Iterable[str]] = None) -> tuple[str, Optional[dict]]:
    """Evaluates the state of an account (or a subset of its quota scopes) from
    its active windows:
    - `("mur", fenetre)` (wall) if an active window reaches `seuil_mur`
      (>= 100 %);
    - `("preventif", fenetre)` if a `5h` window reaches
      `seuil_preventif_5h_val` (or `seuil_preventif` by default), or if another
      window reaches `seuil_preventif`;
    - `("ok", None)` otherwise. Pure."""
    scoped_rows = _filter_by_scopes(quotas_of_account, scopes)
    active_rows = [q for q in scoped_rows if window_enabled(q, now)]
    if not active_rows:
        return "ok", None
    order_window = {"5h": 0, "semaine": 1, "cycle": 2}
    five_hour_s = float(preventive_threshold_5h_value if preventive_threshold_5h_value is not None else preventive_threshold)

    murs = [q for q in active_rows if float(q["utilisation"]) >= wall_threshold]
    if murs:
        critique = max(
            murs,
            key=lambda q: (float(q["utilisation"]), -order_window.get(str(q.get("fenetre")), 9)),
        )
        return "mur", critique

    preventifs = [
        q for q in active_rows
        if float(q["utilisation"]) >= (five_hour_s if str(q.get("fenetre")) == "5h" else preventive_threshold)
    ]
    if preventifs:
        critique = max(
            preventifs,
            key=lambda q: (float(q["utilisation"]), -order_window.get(str(q.get("fenetre")), 9)),
        )
        return "preventif", critique
    return "ok", None


def summary_state_accounts(arbitration_preview: Optional[Mapping[str, Any]], now: datetime) -> str:
    """One-line readable summary of the actual quota state of active accounts
    (backup excluded), to inform the 409 pre-flight refusal when an agent pins
    `--outil` or `--modele` without `--confirmer`. Empty if no non-backup
    account has a measured active quota. Pure."""
    if not isinstance(arbitration_preview, Mapping):
        return ""
    chunks: list[str] = []
    for c in (arbitration_preview.get("comptes") or ()):
        if (not isinstance(c, Mapping) or c.get("secours")
                or c.get("manuel_seulement") or not c.get("provider")):
            continue
        prov = str(c["provider"])
        active_rows = [q for q in (c.get("fenetres") or ()) if window_enabled(q, now)]
        if not active_rows:
            continue
        order = {"5h": 0, "semaine": 1, "cycle": 2}
        active_rows.sort(key=lambda q: order.get(str(q.get("fenetre")), 9))
        fens = " · ".join(f"{q['fenetre']} {float(q['utilisation']):.0f} %" for q in active_rows)
        outil = TOOL_OF_PROVIDER.get(prov)
        lib = str(c.get("libelle") or prov)
        cible = f"{lib} ({outil})" if outil else lib
        pressure = float(c.get("pression") or 0.0)
        vol_act = int(c.get("sessions_actives") or 0)
        vol_txt = f", {vol_act} en vol" if vol_act else ""
        chunks.append(f"{cible} : {fens} [pression {pressure:.0f}{vol_txt}]")
    return " ; ".join(chunks)


_DESCENDING_EFFORTS: tuple[str, ...] = ("xhigh", "high", "medium", "low")


def resolve_offer_model(key_catalog: Optional[str],
                          offer_models: Iterable[Mapping[str, Any]]) -> Optional[str]:
    """Maps a catalogue key (`gemini-4-neon`, `gemini-4-neon-high`, `glm-5.4`,
    `claude-sonnet-5-5`) to a real `id` of the host's catalogue. If
    `cle_catalogue` carries an explicit effort (`-xhigh`, `-high`) absent from
    a partial catalogue, falls back by decreasing effort on the same base.
    Pure."""
    if not key_catalog or not isinstance(key_catalog, str):
        return None
    cle = key_catalog.strip().lower()
    if not cle:
        return None
    ids = [e.get("id") for e in (offer_models or ())
           if isinstance(e, Mapping) and isinstance(e.get("id"), str) and e.get("id")]
    if not ids:
        return None

    def _norm(s: str) -> str:
        return s.lower().replace(".", "-")

    key_n = _norm(cle)
    for i in ids:
        if _norm(i) == key_n:
            return i
    for i in ids:
        tail = i.rsplit("/", 1)[-1]
        if _norm(tail) == key_n:
            return i
    base_n = _norm(cat.key_base_model(cle))
    if base_n and base_n != key_n:
        suf = key_n[len(base_n) + 1:] if key_n.startswith(base_n + "-") else ""
        departure_at = _DESCENDING_EFFORTS.index(suf) if suf in _DESCENDING_EFFORTS else 0
        # The offered ids may carry an account prefix: their tail is what is compared.
        tails = [(i, _norm(i.rsplit("/", 1)[-1])) for i in ids]
        for eff in _DESCENDING_EFFORTS[departure_at:]:
            for i, tail in tails:
                if tail == f"{base_n}-{eff}":
                    return i
        for i, tail in tails:
            if tail == base_n:
                return i
    target_med = key_n + "-medium"
    for i in ids:
        if _norm(i) == target_med:
            return i
    prefix = key_n + "-"
    for i in ids:
        if _norm(i).startswith(prefix):
            return i
    return None


def rank_of_session(model_actuel: Optional[str]) -> int:
    """The normalized rank (10/20/30/40) of the session's current model, 20
    (agent) by default if unknown or old (> RANG_MAX_ARBITRABLE). A manually
    chosen model of the active range (e.g. `gemini-4-carbon` at 32) is attached
    to the closest arbitration tier (30). Pure."""
    welcome_sheet = cat.describe_model(model_actuel) if model_actuel else None
    rang = welcome_sheet.get("rang") if welcome_sheet else None
    if rang in arb.LEVELS_ROLES:
        return rang
    if isinstance(rang, int) and rang <= arb.MAX_ARBITRABLE_RANK:
        return min(arb.LEVELS_ROLES, key=lambda r: (abs(r - rang), r))
    return 20


def inherits_at_relay(model_actuel: Optional[str]) -> bool:
    """Whether an automatic relay hands `model_actuel` over as it is: False
    only for a manual choice, a model ranked inside the levels' range yet
    serving none of them (e.g. `gemini-4-carbon` at 32): the relay then takes
    the arbitration of the level it is attached to, tool changed or not. True
    for an arbitrable model, and for anything rated above the levels or
    unknown to the catalogue. Pure."""
    welcome_sheet = cat.describe_model(model_actuel) if model_actuel else None
    rang = welcome_sheet.get("rang") if welcome_sheet else None
    return not (isinstance(rang, int)
                and min(arb.LEVELS_ROLES) <= rang <= arb.MAX_ARBITRABLE_RANK
                and arb.level_of_rank(rang) is None)


def relay_takes_same_tool_model(model_actuel: Optional[str],
                                cand: Optional[Mapping[str, Any]]) -> bool:
    """Whether an automatic relay whose arbitration kept the tool takes the
    arbitrated model anyway: only when the session runs a model the relay does
    not hand over as it is (see `inherits_at_relay`). Pure."""
    if not isinstance(cand, Mapping) or not cand.get("modele") or cand.get("outil_change"):
        return False
    return not inherits_at_relay(model_actuel)


# Aliases accepted for `--niveau` at spawn.
LEVELS_ALIAS: dict[str, int] = {
    "petite-main": 10,
    "petite main": 10,
    "petite_main": 10,
    "10": 10,
    "agent": 20,
    "20": 20,
    "coordinateur": 30,
    "30": 30,
    "expert": 40,
    "40": 40,
    "no-one-else": 50,
    "no one else": 50,
    "no_one_else": 50,
    "50": 50,
}


def rank_of_level(niveau: Optional[str]) -> Optional[int]:
    """Converts a class name (`petite-main`, `agent`, `coordinateur`, `expert`,
    `no-one-else`) to a rank (10/20/30/40/50). None if absent/empty; raises 422 `champ_invalide`
    if unknown. Pure."""
    if niveau is None:
        return None
    s = str(niveau).strip().lower()
    if not s:
        return None
    if s in LEVELS_ALIAS:
        return LEVELS_ALIAS[s]
    raise RefusDomaine(
        422, "champ_invalide",
        why=f"Unknown level: {niveau!r} (expected: petite-main, agent, coordinateur, expert, no-one-else).",
        what_to_do="Choose a level among: petite-main, agent, coordinateur, expert, no-one-else.",
        fields=field("niveau", "invalid"))


def reserved_return(arbitration_preview: Mapping[str, Any], now: datetime) -> Optional[str]:
    """When the accounts serving the reserved level get their credit back: the
    latest reset among their windows at the wall, as a short Paris time. None if
    none is at the wall or no reset is known. Pure."""
    models = [(k, cat.describe_model(k) or {}) for k in cat.all_keys()]
    reserved = [k for k, sheet in models if sheet.get("rang") == arb.RESERVED_RANK]
    resets: list[datetime] = []
    for c in (arbitration_preview.get("comptes") or ()):
        prov = c.get("provider") if isinstance(c, Mapping) else None
        keys = [k for k in reserved if k.startswith(PREFIXES_OF_PROVIDER.get(prov or "", ()) or ("\0",))]
        for key in keys:
            scopes = arb.scopes_for_model(TOOL_OF_PROVIDER.get(prov), key, prov)
            for q in _filter_by_scopes(c.get("fenetres") or (), scopes):
                if window_enabled(q, now) and float(q["utilisation"]) >= WALL_THRESHOLD:
                    reset = _dt(q.get("remise_le"))
                    if reset is not None:
                        resets.append(reset)
    return paris_reset_hour(clock_format(max(resets)), now) if resets else None


def _pressure_for_scopes(account_view: Mapping[str, Any],
                         scopes: Iterable[str]) -> tuple[float, int, int]:
    """Returns `(pressure, active_sessions, idle_sessions)` for the given
    applicable scopes on an arbitration account view, falling back to the
    account-level totals when per-scope details are absent. Pure."""
    portees = account_view.get("portees")
    if isinstance(portees, Mapping) and portees:
        matched = [portees[sc] for sc in scopes if sc in portees and isinstance(portees[sc], Mapping)]
        if not matched and "" in portees and isinstance(portees[""], Mapping):
            matched = [portees[""]]
        if matched:
            pressure = max(float(s.get("pression") or 0.0) for s in matched)
            act = max(int(s.get("sessions_actives") or 0) for s in matched)
            rep = max(int(s.get("sessions_repos") or 0) for s in matched)
            return pressure, act, rep
    return (
        float(account_view.get("pression") or 0.0),
        int(account_view.get("sessions_actives") or 0),
        int(account_view.get("sessions_repos") or 0),
    )


def launch_state(account_view: Mapping[str, Any], scopes: Iterable[str],
                 now: datetime) -> str:
    """The credit state a new launch sees on the scopes of one model: `mur`,
    `preventif` or `ok`, by the rule of `choose_best_candidate` (the 5h
    threshold drops with the sessions in flight, and 5 points earlier for a
    new session). Pure."""
    _, act, rep = _pressure_for_scopes(account_view, scopes)
    five_hour_s = preventive_threshold_5h(
        account_view.get("provider"), sessions_actives=act, sessions_repos=rep,
        base=PREVENTIVE_THRESHOLD,
        plancher=min(PREVENTIVE_THRESHOLD, PREVENTIVE_THRESHOLD_5H_FLOOR))
    five_hour_s = max(50.0, five_hour_s - EARLY_STOP_LAUNCH_GAP_5H)
    etat, _ = state_account(account_view.get("fenetres") or (), now,
                            preventive_threshold=PREVENTIVE_THRESHOLD,
                            preventive_threshold_5h_value=five_hour_s, scopes=scopes)
    return etat


def models_at_threshold(comptes: Iterable[Mapping[str, Any]],
                        modeles: Iterable[arb.AvailableModel],
                        now: datetime) -> frozenset[arb.AvailableModel]:
    """The arbitrable models a new launch keeps away from, at their preventive
    threshold, read on the account view that carries them (`comptes`: the
    accounts of the arbitration view). The same catalogue key served by two
    accounts is told apart, as a launch does. Pure."""
    par_compte = {c["provider"]: c for c in (comptes or ())
                  if isinstance(c, Mapping) and c.get("provider")}
    au_seuil: list[arb.AvailableModel] = []
    for m in modeles:
        if arb.level_of_rank(m.rang) is None or m.compte not in par_compte:
            continue
        scopes = m.portees or arb.scopes_for_model(m.outil or None, m.id, m.compte)
        if launch_state(par_compte[m.compte], scopes, now) == "preventif":
            au_seuil.append(m)
    return frozenset(au_seuil)


def _offer_model_ids(modeles: Sequence[Any]) -> list[str]:
    """The identifiers of a machine offer's `modeles` (bare strings or
    `{id: ...}` entries), in order, without duplicates. Pure."""
    out: list[str] = []
    for m in modeles or ():
        mid = m.get("id") if isinstance(m, Mapping) else m
        if isinstance(mid, str) and mid.strip() and mid.strip() not in out:
            out.append(mid.strip())
    return out


def _select_candidate(*, rank_target: int,
                           arbitration_preview: Mapping[str, Any],
                           offers_machine: Sequence[Mapping[str, Any]],
                           now: datetime,
                           tool_actuel: Optional[str] = None,
                           provider_exclu: Optional[str] = None,
                           allow_preventive: bool = False,
                           round_sort_pressure: bool = False,
                           early_launch_stop: bool = False,
                           preventive_threshold: float = PREVENTIVE_THRESHOLD,
                           include_antigravity_claude: bool = arb.CLAUDE_VIA_ANTIGRAVITY_AUTO_LAUNCH,
                           zdr_required: bool = True) -> Optional[dict]:
    """Pure engine common to `choose_best_candidate` and `target_switch`:
    evaluates viable `(tool, model)` candidates on the machine (backup accounts
    excluded outside small-hands rank, non-ZDR providers excluded when
    `zdr_required` is True) against all quota scopes that apply to each model,
    and sorts by state, rank proximity and pressure. The exact ranks of a level
    come first, then the notch rated under it (rank proximity does it), then
    the members of the other levels, closest first."""
    accounts_info = {c["provider"]: c for c in (arbitration_preview.get("comptes") or ())
                    if isinstance(c, Mapping) and c.get("provider")}
    if not accounts_info:
        return None
    offers_by_tool = {o["outil"]: o for o in (offers_machine or ())
                        if isinstance(o, Mapping) and o.get("outil")}

    candidates: list[tuple[int, int, float, int, int, str, str, str, Optional[str], int, float]] = []
    for prov, c in accounts_info.items():
        if c.get("manuel_seulement"):
            continue
        backup = bool(c.get("secours"))
        if (backup and rank_target != arb.SMALL_HANDS_RANK) or (
                provider_exclu is not None and prov == provider_exclu):
            continue
        if zdr_required and not arb.provider_guarantees_zdr(prov):
            continue
        specs = arb.candidate_specs(prov, include_antigravity_claude=include_antigravity_claude)
        if not specs:
            fallback_tool = TOOL_OF_PROVIDER.get(prov)
            fallback_pref = PREFIXES_OF_PROVIDER.get(prov, ())
            specs = ((fallback_tool, fallback_pref, True),) if fallback_tool and fallback_pref else ()
        for outil, prefixes, auto_launch in specs:
            if not auto_launch or not outil or outil not in offers_by_tool:
                continue
            if provider_exclu is not None and outil == tool_actuel:
                continue
            offer = offers_by_tool[outil]
            same_tool = 0 if (tool_actuel and outil == tool_actuel) else 1
            if prov in arb.OFFER_CATALOGUE_PROVIDERS:
                keys = [k for k in _offer_model_ids(offer.get("modeles") or ())
                        if arb.offer_model_allowed(prov, k)]
            else:
                keys = [k for k in cat.all_keys() if k.startswith(prefixes)] if prefixes else []
            for cle in keys:
                welcome_sheet = cat.describe_model(cle) or {}
                r_mod = welcome_sheet.get("rang")
                level = arb.level_of_rank(r_mod)
                if level is None:
                    continue
                # The reserved level is a closed set, both ways.
                if (level == arb.RESERVED_RANK) != (rank_target == arb.RESERVED_RANK):
                    continue
                if backup and r_mod != arb.SMALL_HANDS_RANK:
                    continue
                scopes = arb.scopes_for_model(outil, cle, prov)
                pressure, act, rep = _pressure_for_scopes(c, scopes)
                five_hour_s = preventive_threshold_5h(
                    prov,
                    sessions_actives=act,
                    sessions_repos=rep,
                    base=preventive_threshold,
                    plancher=min(preventive_threshold, PREVENTIVE_THRESHOLD_5H_FLOOR),
                )
                if early_launch_stop:
                    five_hour_s = max(50.0, five_hour_s - EARLY_STOP_LAUNCH_GAP_5H)
                etat, _ = state_account(
                    c.get("fenetres") or (), now,
                    preventive_threshold=preventive_threshold,
                    preventive_threshold_5h_value=five_hour_s,
                    scopes=scopes,
                )
                if etat == "mur" or (not allow_preventive and etat != "ok"):
                    continue
                preventive_penalty = 0 if etat == "ok" else 1
                sort_pressure = round(pressure, 1) if round_sort_pressure else pressure
                mod_resolu = resolve_offer_model(cle, offer.get("modeles") or ())
                candidates.append((
                    preventive_penalty, abs(r_mod - rank_target), sort_pressure,
                    same_tool, 0 if mod_resolu else 1, prov,
                    outil, cle, mod_resolu, r_mod, pressure,
                ))

    if not candidates:
        return None
    candidates.sort(key=lambda t: t[:6])
    _, _, _, _, _, prov, outil, cle, mod_resolu, r_mod, pressure = candidates[0]
    return {
        "provider": prov,
        "outil": outil,
        "modele": mod_resolu,
        "modele_catalogue": cle,
        "pression": pressure,
        "rang": r_mod,
        "outil_change": bool(tool_actuel and outil != tool_actuel),
    }


def choose_best_candidate(*, rang: int,
                              arbitration_preview: Mapping[str, Any],
                              offers_machine: Sequence[Mapping[str, Any]],
                              now: datetime,
                              tool_actuel: Optional[str] = None,
                              preventive_threshold: float = PREVENTIVE_THRESHOLD,
                              zdr_required: bool = True) -> Optional[dict]:
    """Picks the best `(outil, modele)` pair available on the machine in class
    `rang` (or falls back to the closest rank if the class is saturated),
    according to credit pressures and in-flight load (backup accounts
    excluded outside small-hands rank; non-ZDR providers excluded when
    `zdr_required` is True, which is the safe default). Stops sending new work
    to an account 5 points before its dynamic preventive threshold if another
    one is fresh. Pure."""
    return _select_candidate(
        rank_target=rang, arbitration_preview=arbitration_preview,
        offers_machine=offers_machine, now=now,
        tool_actuel=tool_actuel, allow_preventive=True,
        round_sort_pressure=True, early_launch_stop=True,
        preventive_threshold=preventive_threshold,
        zdr_required=zdr_required,
    )


def target_switch(*, tool_actuel: Optional[str], model_actuel: Optional[str],
                  provider_exclu: str,
                  arbitration_preview: Mapping[str, Any],
                  offers_machine: Sequence[Mapping[str, Any]],
                  now: datetime,
                  preventive_threshold: float = PREVENTIVE_THRESHOLD,
                  zdr_required: bool = True) -> Optional[dict]:
    """Picks the best `(outil, modele, provider)` to switch to on the same
    machine, different from `provider_exclu`, backup accounts excluded outside
    small-hands rank, non-ZDR providers excluded when `zdr_required` is True
    (safe default), and with no active window already preventive or saturated
    (>= 100 %). Pure."""
    c = _select_candidate(
        rank_target=rank_of_session(model_actuel),
        arbitration_preview=arbitration_preview, offers_machine=offers_machine, now=now,
        tool_actuel=tool_actuel, provider_exclu=provider_exclu,
        allow_preventive=False, round_sort_pressure=False,
        early_launch_stop=False, preventive_threshold=preventive_threshold,
        zdr_required=zdr_required,
    )
    if c is None:
        return None
    return {
        "provider": c["provider"],
        "outil": c["outil"],
        "modele": c["modele"],
        "modele_catalogue": c["modele_catalogue"],
        "pression": round(c["pression"], 1),
    }


def reason_credit(*, provider_libelle: str, fenetre: str, utilisation: float,
                 mode: str) -> str:
    """Short text of the switch reason (for the system line "relayée par" in
    the thread): e.g. `bascule crédit épuisé : GLM Coding Plan 5h à 100 %`."""
    u = int(round(utilisation))
    prefix = "bascule crédit épuisé" if mode == "mur" else "bascule crédit préventive"
    return f"{prefix} : {provider_libelle} {fenetre} à {u} %"


def line_alert_thread(*, session_name: str, provider_libelle: str, fenetre: str,
                     utilisation: float, paris_reset: Optional[str],
                     tool_target: Optional[str] = None) -> str:
    """System line written in the open threads of a session stuck at the wall
    (100 % / 429), to warn its orchestrators and humans immediately."""
    u = int(round(utilisation))
    resume_at_value = f", reprise prévue {paris_reset}" if paris_reset else ""
    if tool_target:
        continuation = f" — bascule automatique vers {do.name_value(tool_target)} déclenchée"
    else:
        continuation = " — aucun autre abonnement disponible hors secours, en attente de la reprise"
    return (f"{session_name} bloquée : crédit {provider_libelle} épuisé "
            f"({fenetre} à {u} %{resume_at_value}){continuation}")


def line_request_credit(*, provider_libelle: str, fenetre: str, utilisation: float,
                         tool_target: str, delay_min: float) -> str:
    """Breadcrumb line (<= 200 characters) sent to the session on a preventive
    switch so that it deposits its handoff before the cut."""
    u = int(round(utilisation))
    d = f"{int(delay_min)}" if float(delay_min) == int(delay_min) else f"{delay_min:g}"
    txt = (f"Bascule crédit préventive : {provider_libelle} {fenetre} à {u} %. "
           f"Relève prévue sur {do.name_value(tool_target)} : dépose ta passation sous {d} min "
           "(agora aide passation).")
    return txt if len(txt) <= 200 else txt[:199] + "…"


def handoff_note_fallback(*, name_old: str, tool_old: str, provider_libelle: str,
                      fenetre: str, utilisation: float, paris_reset: Optional[str],
                      tool_target: str, model_target: Optional[str],
                      brief_initial: Optional[str] = None,
                      start_old: Optional[str] = None,
                      now: Optional[datetime] = None,
                      is_successor: bool = False,
                      actions_launched: Optional[Sequence[Mapping[str, Any]]] = None) -> str:
    """Synthetic rescue handoff built by Agora when the outgoing session is cut
    off at the wall (100 % / 429) and cannot write its own.

    Explicitly warns about the gap in history (especially if the old session
    itself came from a handoff several hours earlier), lists the sessions and
    sub-agents it had spawned during its watch, and requires a careful
    resumption with a question at the slightest doubt."""
    u = int(round(utilisation))
    resume_at_value = f" (reprise prévue {paris_reset})" if paris_reset else ""
    cible = do.name_value(tool_target) + (f" / {model_target}" if model_target else "")

    age_info = ""
    dt_deb = _dt(start_old)
    if dt_deb is not None:
        paris_start = dt_deb.astimezone(PARIS).strftime("%H:%M")
        if now is not None and now >= dt_deb:
            age_info = f" (démarrée à {paris_start}, il y a {_short_duration((now - dt_deb).total_seconds())})"
        else:
            age_info = f" (démarrée à {paris_start})"

    lignes = [
        "## ⚠️ Reprise d'urgence après coupure brutale de crédit (sans passation rédigée)",
        (f"**Attention** : ta session précédente ({name_old}, {do.name_value(tool_old)}{age_info}) "
         f"s'est arrêtée net à cause du mur de crédit **{provider_libelle}** "
         f"(fenêtre `{fenetre}` à **{u} %**{resume_at_value}). Elle n'a **pas** pu rédiger de passation "
         f"avant de s'éteindre ; tu la relèves en urgence sur **{cible}**."),
    ]
    if is_successor or age_info:
        lignes.append(
            "- **Garde-fou mémoire** : le texte d'origine reproduit tout en bas date du "
            "**démarrage** de la session coupée"
            + (" (qui était déjà elle-même une relève)" if is_successor else "")
            + " — il **ne couvre pas** ce qui a été décidé, tranché ou codé depuis !"
        )

    lignes += [
        "",
        "## Protocole impératif de reconstitution avant d'agir",
        ("1. **Reconstitue toi-même l'historique récent** : lis attentivement l'inventaire "
         "système et les 15 derniers messages joints plus bas, puis remonte plus haut si "
         "nécessaire (`agora lire <fil> -n 25` ou `--depuis <id>`)."),
        ("2. **Vérifie l'état réel sur disque et les chantiers en vol** : inspecte "
         "`git status`, `git diff` et `git log -n 5` (un tour a pu s'interrompre au milieu "
         "d'une édition), ainsi que les sous-agents listés (`agora moi`)."),
        ("3. **Dans le doute, pose la question plutôt que deviner** : publie un bref point "
         "factuel de ce que tu as reconstitué ; s'il reste la moindre ambiguïté sur une "
         "décision récente ou sur ta direction, **pose immédiatement la question** "
         "(`agora question <fil>` si tu es dans un fil avec l'humain, ou un message à ton "
         "coordinateur si tu es sous-agent) avant d'engager une action incertaine."),
    ]

    if actions_launched:
        lignes += ["", "## Sous-agents lancés par la session coupée pendant sa garde"]
        for a in list(actions_launched)[:10]:
            aid = a.get("action_id") or "?"
            role = str(a.get("role") or a.get("role_demande") or "?").strip()
            thread_ident = a.get("fil_origine")
            sujet = str(a.get("sujet") or "").strip()
            thread_txt = f" · fil #{thread_ident}" + (f" « {sujet[:40]} »" if sujet else "") if thread_ident else ""
            live_one = a.get("ended_at") is None and a.get("etat") not in ("echouee", "refusee")
            statut = "ENCORE OUVERTE" if live_one else "terminée"
            lignes.append(f"- action #{aid} « {role[:45]} »{thread_txt} — **{statut}**")

    brief = (brief_initial or "").strip()
    if brief:
        if len(brief) > FALLBACK_BRIEF_MAX:
            brief = brief[:FALLBACK_BRIEF_MAX - 1].rstrip() + "…"
        title_brief = ("## Ancienne passation / brief au démarrage de la session coupée (potentiellement daté)"
                       if is_successor else "## Brief initial au démarrage de la session coupée (vérifier l'avancement depuis)")
        lignes += ["", title_brief, brief]
    return "\n".join(lignes)
