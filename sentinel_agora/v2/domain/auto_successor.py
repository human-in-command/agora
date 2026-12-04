"""Automatic handoff above a context threshold (owner decision).

The server already receives each session's context every 10 s
(`services/metrics._poser`) and already knows how to hand off a session
(`services/relais`). When the owning user's setting is on, a session whose
context exceeds the threshold is handed off: the request goes out in their name
(`demandeur_kind = humain`), marked `auto` (`relais.declencheur`), with the
context and threshold of the moment.

The setting is PER USER: on or off (off by default), and the threshold (300,000
tokens by default, bounded from 150,000 to 900,000). Tools are not configurable:
Claude Code and ZCode, never Cursor (its measure is a cumulative total, not a
fill level). One exception per session: "Do not hand off automatically", set by
the human from the session's ⋯ menu (or by itself at the second abandoned
automatic handoff in a row).

The conditions (`refus`) only look at measured facts: neither agents' text,
role, nor any team rule.

Pure functions: no database, no clock (`now` is passed)."""

from __future__ import annotations

from datetime import datetime, timedelta
from typing import Any, Iterable, Mapping, Optional

from ..clock import PARIS, parse
from .refus import champ_invalide, field
from . import tools as do

MANUEL, AUTO = "manuel", "auto"
DECLENCHEURS = (MANUEL, AUTO)

DEFAULT_THRESHOLD = 300_000
THRESHOLD_MIN = 150_000
THRESHOLD_MAX = 900_000
# The thresholds the interface offers (header menu); any integer within the bounds
# is accepted by the API.
PROPOSED_THRESHOLDS = (150_000, 200_000, 250_000, 300_000, 400_000, 500_000, 600_000)

# The tools that can be handed off: their measure is a fill level. Never Cursor.
# `releve_auto` of the tool sheet.
TOOLS = do.with_("releve_auto")

# The hard ceiling: a session that never finishes its turn is handed off anyway
# beyond threshold x PLAFOND.
CAP = 1.3
# A measure whose value is more than an hour old triggers nothing
# (`domain/metrics.PERIMEE_VALEUR_S`); reception itself is fresh since the measure
# just arrived.
VALUE_MAX_S = 3600

# Anti-loop. The ceiling of "3 automatic handoffs per lineage per 24 h" has been
# removed.
AFTER_RETURN = timedelta(minutes=30)       # not before 30 min after a successor's return
AFTER_ABANDONMENT = timedelta(hours=1)         # no new attempt for 1 h after an abandonment
AFTER_REFUSAL = timedelta(hours=1)           # nor 1 h after a refusal by the machinery
INTERVAL = timedelta(minutes=1)          # at most one automatic handoff per minute
# At the second abandoned automatic handoff in a row, the exception is set on the
# session.
CONSECUTIVE_ABANDONMENTS = 2

# The gentle end of the previous session: it is only terminated between two turns,
# the wait bounded to 5 min.
SOFT_END_MAX = timedelta(minutes=5)


# -- the setting ------------------------------------------------------------------------------

def setting(actif: Any, seuil: Any, on_quota: Any = False) -> dict:
    """The setting as the database keeps it (NULL columns: the defaults)."""
    s = seuil if isinstance(seuil, int) and THRESHOLD_MIN <= seuil <= THRESHOLD_MAX else DEFAULT_THRESHOLD
    return {"actif": bool(actif), "seuil": s, "on_quota": bool(on_quota)}


def validate_setting(actif: Any, seuil: Any, on_quota: Any = None) -> dict:
    """What the human sets (`PUT /v2/ui/reglages/releve-auto`): boolean `actif`
    and/or bounded integer `seuil`; an absent field (None) keeps its value.
    Refusal 422 `champ_invalide`. `on_quota` (boolean) is the separate switch
    for the hand-off to another tool when quota runs out. Returns
    `{actif?, seuil?, on_quota?}`."""
    out: dict = {}
    if actif is not None:
        if not isinstance(actif, bool):
            raise champ_invalide(why="actif: expected a boolean (true: enabled).",
                                 what_to_do="actif: true or false.",
                                 fields=field("actif", "boolean"))
        out["actif"] = actif
    if seuil is not None:
        if isinstance(seuil, bool) or not isinstance(seuil, int) \
                or not THRESHOLD_MIN <= seuil <= THRESHOLD_MAX:
            raise champ_invalide(
                why=f"seuil: a token count between {THRESHOLD_MIN} and {THRESHOLD_MAX}.",
                what_to_do=f"seuil: for example {DEFAULT_THRESHOLD} (300 k).",
                fields=[{"name": "seuil", "problem": "out of bounds", "min": THRESHOLD_MIN,
                         "max": THRESHOLD_MAX}])
        out["seuil"] = seuil
    if on_quota is not None:
        if not isinstance(on_quota, bool):
            raise champ_invalide(why="on_quota: expected a boolean (true: enabled).",
                                 what_to_do="on_quota: true or false.",
                                 fields=field("on_quota", "boolean"))
        out["on_quota"] = on_quota
    if not out:
        raise champ_invalide(why="Nothing to change: neither actif, seuil nor on_quota provided.",
                             what_to_do="Send actif (boolean) and/or seuil (tokens).",
                             fields=field("actif", "missing"))
    return out


def k(n: Optional[int]) -> str:
    """« 312 k »: a number of tokens in thousands, rounded."""
    if n is None:
        return "?"
    return f"{int(round(n / 1000))} k"


# -- triggering --------------------------------------------------------------------------

def _dt(v) -> Optional[datetime]:
    if v is None or isinstance(v, datetime):
        return v
    try:
        return parse(v)
    except (TypeError, ValueError):
        return None


def readable_metric(*, outil: Optional[str], nature: Optional[str], etat: Optional[str],
                     contexte: Optional[int], mesure_du, now: datetime) -> bool:
    """Can the measure trigger (conditions 1 and 2, without the threshold): a
    tool that can be handed off, a `remplissage` measure that is `ok`, a known
    value less than an hour old. Pure."""
    if outil not in TOOLS:
        return False
    if (nature or "remplissage") != "remplissage" or (etat or "ok") != "ok":
        return False
    if not isinstance(contexte, int) or contexte <= 0:
        return False
    of = _dt(mesure_du)
    return of is None or (now - of).total_seconds() <= VALUE_MAX_S


def above(contexte: int, seuil: int, en_tour: Optional[bool]) -> bool:
    """Condition 3: above the threshold AND the turn finished (`en_tour` false
    or unknown): the request arrives between two turns, without cutting a tool;
    in the middle of a turn, only beyond the hard ceiling (threshold x 1.3).
    Pure."""
    if contexte <= seuil:
        return False
    if en_tour:
        return contexte > seuil * CAP
    return True


def refus(*, actif: bool, exclue: bool, launched_by_agora: bool, session_terminated: bool,
          handoff_active: bool, now: datetime, already_relayed: bool = False, feedback_at=None,
          last_abandonment_at=None, refusal_at=None,
          last_auto_at=None) -> Optional[str]:
    """The reason NOT to hand off (a short code, for the log), or None: hand
    off. Conditions 1, 4, 5 and 6 (measure and threshold: `mesure_relevable`,
    `au_dessus`). Pure.

    - `actif`: the owning user's setting;
    - `deja_relayee`: the session has a completed handoff (manual or automatic)
      and is not over yet: handed off, it is waiting for its (gentle) end;
      handing it off again would request a handoff doomed to abandonment;
    - `exclue`: the session's exception;
    - `lancee_par_agora`: the session will be ended by its host (`decision_fin`
      = `terminer`): a terminal or application session is excluded;
    - `retour_le`: when the session, if it is a successor, said it was back
      (failing that, the end of its handoff);
    - `dernier_abandon_le`: the session's last abandoned handoff;
    - `refus_le`: the last refusal by the machinery (`demander` refused);
    - `derniere_auto_le`: the last automatic handoff requested, all sessions
      (one per minute)."""
    if not actif:
        return "arret"
    if session_terminated:
        return "session_terminee"
    if already_relayed:
        return "deja_relayee"
    if exclue:
        return "exclue"
    if not launched_by_agora:
        return "hors_lancement"
    if handoff_active:
        return "relais_en_cours"
    r = _dt(feedback_at)
    if r is not None and now < r + AFTER_RETURN:
        return "retour_recent"
    a = _dt(last_abandonment_at)
    if a is not None and now < a + AFTER_ABANDONMENT:
        return "abandon_recent"
    f = _dt(refusal_at)
    if f is not None and now < f + AFTER_REFUSAL:
        return "refus_recent"
    d = _dt(last_auto_at)
    if d is not None and now < d + INTERVAL:
        return "une_par_minute"
    return None


def consecutive_abandons(last_ones: Iterable[Mapping]) -> int:
    """How many of the session's latest handoffs (most recent first) are
    abandoned automatic ones, in a row. Pure."""
    n = 0
    for r in last_ones:
        if r.get("etat") != "abandonne" or r.get("declencheur") != AUTO:
            break
        n += 1
    return n


# -- the lines ------------------------------------------------------------------------------

def line_request(*, contexte: int, seuil: int, delay_min: float) -> str:
    """What Agora writes to the session whose automatic handoff is requested
    (breadcrumb, 200 characters): that it is automatic, why, and what it must do
    (finish its call, its sub-agents, copy the durable instructions, the handoff
    note)."""
    d = f"{int(delay_min)}" if float(delay_min) == int(delay_min) else f"{delay_min:g}"
    # The line reminds to copy the durable instructions. Write for yourself after a
    # memory gap, re-read your latest messages first; the rest (durable instructions)
    # is in the template.
    return (f"Relève automatique : ton contexte {k(contexte)} dépasse le seuil de {k(seuil)}. "
            "Écris pour toi après un trou de mémoire, relis tes derniers messages, attends "
            f"tes sous-agents. Sous {d} min : agora aide passation.")[:200]


def mention(contexte: Optional[int], seuil: Optional[int]) -> str:
    """« relève automatique, 312 k > 300 k »: what the line « X relayée par
    Y » says of an automatic handoff."""
    if contexte and seuil:
        return f"relève automatique, {k(contexte)} > {k(seuil)}"
    return "relève automatique"


def reason_abandonment(raison: str, of_continuation: int) -> str:
    """The reason of an abandoned automatic handoff; at the second in a row, it
    says the exception is set."""
    if of_continuation >= CONSECUTIVE_ABANDONMENTS:
        return (f"{raison} ; {of_continuation}e abandon de suite d'une relève automatique : "
                "relève automatique coupée pour cette session")
    return raison


# -- the gentle end of the previous session -----------------------------------------------------------------

def end_wait(*, en_tour: bool, pending_since, now: datetime) -> bool:
    """Must we still wait to terminate the previous session? Yes as long as it
    is in the middle of a turn (fresh measure) and the wait has not exceeded 5
    min. Pure."""
    if not en_tour:
        return False
    d = _dt(pending_since)
    return d is None or now < d + SOFT_END_MAX


# -- the daily counter -------------------------------------------------------------------------

def start_of_day(now: datetime) -> datetime:
    """Midnight in Paris, the day of `now` (the "today" counter)."""
    loc = now.astimezone(PARIS)
    return loc.replace(hour=0, minute=0, second=0, microsecond=0)
