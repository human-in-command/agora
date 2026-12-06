"""Session activity and token counts. Pure.

- **Activity** is an axis separate from reachability (`domain/pulse`): a
  session is working (`travaille`, a turn in progress), waiting (`attend`:
  a permission, a question), inactive (`inactif`), or unknown (`inconnu`).
  The connector reports it through `PUT /v2/poste/activite`, for the sessions
  of ITS machine, with a short detail ("tour", "commande", "dialog open",
  never any content) and `depuis`. Reliability is not sent along: it is that
  of the `agora/session.activity.read` capability the connector declared for
  the session.
- **Tokens** are CUMULATIVE counters since the start of the session (input
  excluding cache, output, cache read, cache written, requests): the server
  computes the differences, so a lost send loses nothing. A session's first
  send starts from zero: everything is credited (the startup cache write and
  the first calls are part of it), except for a relaunch on the same
  conversation, which starts from the counters of the relaunched session
  (`db/activity.poser`). A counter going backwards (rewritten transcript,
  lost state) resets the baseline without crediting anything.
- **The per-minute table** (`activite_minutes`) receives token differences at
  the minute of reception, and the time spent working, spread minute by minute
  between two sends (`repartir`), capped at `TRAVAIL_MAX_S`: a silent host
  does not keep a session working.
"""

from __future__ import annotations

import re
from dataclasses import dataclass
from datetime import datetime, timedelta
from typing import Any, Mapping, Optional

from ..clock import format_dt, parse
from . import permission_wait as dpa

STATES = ("travaille", "attend", "inactif", "inconnu")
WORKING = "travaille"
CAP_ACTIVITY = "agora/session.activity.read"
CAP_TOKENS = "agora/session.tokens.read"
TOKEN_FIELDS = ("entree", "sortie", "cache_lu", "cache_ecrit", "requetes")

DETAIL_MAX = 40
# A detail is a word or two, never text from the conversation.
RE_DETAIL = re.compile(r"[a-z][a-z _-]{0,38}[a-z]|[a-z]")
TOKENS_CEILING = 10 ** 15
# The connector repeats the activity at least every 2 min (and every minute
# while tokens are moving): beyond that, time is no longer credited.
WORK_MAX_S = 150
# Same as a measure (`domain/metrics.PERIMEE_RECEPTION_S`): 5 missed sends.
STALE_S = 600
# The per-minute table is kept for 7 days.
MINUTES_KEPT_DAYS = 7


class InvalidActivity(ValueError):
    """`problemes` : liste `{champ, probleme}`."""

    def __init__(self, problemes: list[dict]):
        super().__init__("; ".join(f"{p['champ']} : {p['probleme']}" for p in problemes))
        self.problemes = problemes


@dataclass(frozen=True)
class Activity:
    etat: str
    detail: Optional[str] = None
    depuis: Optional[str] = None
    # The tool and command of a pending permission (optional block); only for
    # the "For You" card, never stored in a column.
    permission: Optional[dpa.Permission] = None


@dataclass(frozen=True)
class Tokens:
    entree: int
    sortie: int
    cache_lu: int
    cache_ecrit: int
    requetes: Optional[int] = None

    def vue(self) -> dict:
        out = {"entree": self.entree, "sortie": self.sortie, "cache_lu": self.cache_lu,
               "cache_ecrit": self.cache_ecrit}
        if self.requetes is not None:
            out["requetes"] = self.requetes
        return out


def read_activity(data: Optional[Mapping[str, Any]]) -> Optional[Activity]:
    """Validates the `activite` block (None: absent). Raises `InvalidActivity`."""
    if data is None:
        return None
    problemes: list[dict] = []
    etat = data.get("etat")
    if etat not in STATES:
        problemes.append({"champ": "activite.etat", "probleme": "one of " + ", ".join(STATES)})
    detail = data.get("detail")
    if detail is not None and (not isinstance(detail, str) or not RE_DETAIL.fullmatch(detail)):
        problemes.append({"champ": "activite.detail",
                          "probleme": f"a short label of 1 to {DETAIL_MAX} characters "
                                      "(lowercase, space, _ and -)"})
    depuis = data.get("depuis")
    if depuis is not None:
        try:
            if not isinstance(depuis, str):
                raise ValueError
            depuis = format_dt(parse(depuis))
        except ValueError:
            problemes.append({"champ": "activite.depuis", "probleme": "readable ISO 8601 date"})
    if problemes:
        raise InvalidActivity(problemes)
    return Activity(etat, detail, depuis, dpa.read_permission(data.get("permission")))


def read_tokens(data: Optional[Mapping[str, Any]]) -> Optional[Tokens]:
    """Validates the `tokens` block (None: absent): integers from 0 to
    `TOKENS_PLAFOND`, `requetes` optional. Raises `ActiviteInvalide`."""
    if data is None:
        return None
    problemes: list[dict] = []
    vals: dict[str, Optional[int]] = {}
    for k in TOKEN_FIELDS:
        v = data.get(k)
        if v is None and k == "requetes":
            vals[k] = None
            continue
        if isinstance(v, bool) or not isinstance(v, int) or not 0 <= v <= TOKENS_CEILING:
            problemes.append({"champ": f"tokens.{k}", "probleme": f"entier de 0 a {TOKENS_CEILING}"})
            continue
        vals[k] = v
    if problemes:
        raise InvalidActivity(problemes)
    return Tokens(**vals)


def capability_declared(capabilities: Optional[Mapping], cap: str) -> Optional[str]:
    """The reliability of `cap` if the connector declared it present for the
    session (`sessions.capacites`, key `poste`), otherwise None."""
    host = (capabilities or {}).get("poste") if isinstance(capabilities, Mapping) else None
    pres = host.get("presentes") if isinstance(host, Mapping) else None
    c = pres.get(cap) if isinstance(pres, Mapping) else None
    if not isinstance(c, Mapping):
        return None
    return c.get("fiabilite") or "suppose"


def capability_refusal(activity_row: Optional[Activity], tokens: Optional[Tokens],
                    capabilities: Optional[Mapping]) -> Optional[dict]:
    """A block without its capability declared present for the session is
    refused (`capacite_non_declaree`); so is an empty send
    (`envoi_vide`)."""
    if activity_row is None and tokens is None:
        return {"code": "envoi_vide", "raison": "neither activity nor tokens"}
    lacking = [cap for block_row, cap in ((activity_row, CAP_ACTIVITY), (tokens, CAP_TOKENS))
              if block_row is not None and capability_declared(capabilities, cap) is None]
    if lacking:
        return {"code": "capacite_non_declaree",
                "raison": "capability not declared present for the session "
                          f"(PUT /v2/poste/sessions/mesures): {', '.join(lacking)}"}
    return None


def gaps(before_value: Optional[Tokens], after_value: Tokens) -> Optional[Tokens]:
    """What was consumed between two sends. Without a baseline (`avant` None,
    first send), the baseline is zero: everything is credited. None: a counter
    going backwards, the baseline is reset without crediting anything."""
    if before_value is None:
        before_value = Tokens(0, 0, 0, 0, 0)
    pairs = [(getattr(before_value, k), getattr(after_value, k)) for k in TOKEN_FIELDS[:4]]
    if any(b < a for a, b in pairs):
        return None
    req = None
    if before_value.requetes is not None and after_value.requetes is not None:
        if after_value.requetes < before_value.requetes:
            return None
        req = after_value.requetes - before_value.requetes
    return Tokens(*(b - a for a, b in pairs), requetes=req)


def minute(dt: datetime) -> str:
    """The key of a minute: `YYYY-MM-DDTHH:MMZ`, in UTC."""
    return format_dt(dt)[:16] + "Z"


def _minute_start(dt: datetime) -> datetime:
    return dt.replace(second=0, microsecond=0)


def distribute(start: datetime, end_value: datetime, max_s: float = WORK_MAX_S) -> dict[str, int]:
    """The time from `debut` to `fin`, capped at `max_s`, spread by minute
    (whole seconds, empty minutes omitted)."""
    if end_value <= start:
        return {}
    end_value = min(end_value, start + timedelta(seconds=max_s))
    out: dict[str, int] = {}
    t = start
    while t < end_value:
        edge = _minute_start(t) + timedelta(minutes=1)
        s = int(round((min(edge, end_value) - t).total_seconds()))
        if s > 0:
            out[minute(t)] = out.get(minute(t), 0) + s
        t = edge
    return out


def credited_work(previous_state: Optional[str], before_at: Optional[str],
                    now: datetime) -> dict[str, int]:
    """The time worked since the previous send, if the session was
    working."""
    if previous_state != WORKING or not before_at:
        return {}
    try:
        return distribute(parse(before_at), now)
    except ValueError:
        return {}


def minute_lines(work: Mapping[str, int], gap: Optional[Tokens],
                   now: datetime) -> dict[str, dict]:
    """The increments of the per-minute table: `{minute: {travail_s, entree,
    sortie, cache_lu, cache_ecrit, requetes}}` (nothing to write: empty)."""
    out: dict[str, dict] = {m: {"travail_s": s} for m, s in work.items() if s > 0}
    if gap is not None:
        vals = {k: getattr(gap, k) or 0 for k in TOKEN_FIELDS}
        if any(vals.values()):
            out.setdefault(minute(now), {}).update(vals)
    return out


def age_s(at: Optional[str], now: datetime) -> Optional[int]:
    if not at:
        return None
    try:
        return max(0, int((now - parse(at)).total_seconds()))
    except ValueError:
        return None


def activity_view(row: Mapping, now: datetime) -> Optional[dict]:
    """The activity served from a session row (None: never reported). An
    activity too old for a live session is served as `inconnu`, with
    `perimee` and its age: a silent host does not prove it is working."""
    etat = row.get("activite_etat")
    if etat is None:
        return None
    age = age_s(row.get("activite_le"), now)
    stale = row.get("ended_at") is None and age is not None and age > STALE_S
    return {"etat": "inconnu" if stale else etat,
            "detail": None if stale else row.get("activite_detail"),
            "depuis": row.get("activite_depuis"),
            "age_s": age, "perimee": stale,
            "fiabilite": capability_declared(row.get("capacites"), CAP_ACTIVITY)}


def tokens_view(row: Mapping) -> Optional[dict]:
    """The cumulative counters of a session row (None: never reported)."""
    if row.get("tokens_le") is None:
        return None
    out = {k: row.get(f"tokens_{k}") for k in TOKEN_FIELDS}
    if out["requetes"] is None:
        del out["requetes"]
    out["le"] = row.get("tokens_le")
    return out


def slices(lines: list[Mapping], start: datetime, end_value: datetime, step_min: int) -> list[dict]:
    """A session's timeline: from `debut` to `fin` in slices of `pas_min`
    minutes, the rows of `activite_minutes` summed per slice (empty slices
    omitted)."""
    base = _minute_start(start)
    out: dict[int, dict] = {}
    for r in lines:
        try:
            t = parse(r["minute"])
        except (KeyError, TypeError, ValueError):
            continue
        if t < base or t >= end_value:
            continue
        i = int((t - base).total_seconds() // 60) // step_min
        acc = out.setdefault(i, {"debut": minute(base + timedelta(minutes=i * step_min)),
                                 "travail_s": 0, **{k: 0 for k in TOKEN_FIELDS}})
        for k in ("travail_s", *TOKEN_FIELDS):
            acc[k] += r.get(k) or 0
    return [out[i] for i in sorted(out)]
