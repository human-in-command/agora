"""Scheduled wake-ups of a thread: the rules, without database or network.

A wake-up is a MESSAGE OF THE THREAD written by Agora at the set time (event
`reveil`, `domain/events.py`), delivered like any system line to ALL participants
(owner decision). One-off or periodic; no arbitrary limit (finest interval one
minute, the loop's cadence; no default count or maximum per thread); a mandatory
END for a periodic one, however far.

Here:
- parsing what the command gives (`--dans 30m`, `--a 14:00`,
  `--le 09/10 14:00`, `--toutes 20m`, `--jusqu-a 18:00|3h|2ans`), times in Paris
  time, returned in UTC;
- the next due date (`suivante`), on the GRID `first + k x interval`: after a
  service stop, only one catch-up occurrence is played, the next is the next
  grid point after now;
- automatic stop (`arret_du`): closed or archived thread, or nobody left to
  deliver to;
- the readable pieces of the lines (cadence, lateness, durations).

Scheduling "for a human": `--chaque lun,jeu --a 09:00` (weekdays, Paris time:
the wall-clock time holds across daylight saving changes, which the grid
`first + k x interval` cannot do), an end by number of occurrences (`--fois 8`,
instead of `--jusqu-a`), a text as long as a message (a preset), and a plain
preview before confirming (`apercu`). The minute remains the finest step.

Refusals: 422 `champ_invalide` (`domain/refus.py`), naming the faulty field
(`dans`, `a`, `le`, `toutes`, `jusqu_a`, `texte`).
"""

from __future__ import annotations

import math
import re
from itertools import islice
from dataclasses import dataclass
from datetime import date, datetime, time, timedelta, timezone
from typing import Optional

from ..clock import PARIS, format_dt
from .refus import champ_invalide, field

# The loop's cadence (services/reveils.py): the clock granularity, hence the finest
# interval.
INTERVAL_MIN_S = 60
# The wake-up text: the ceiling of a message (`messages.content_max`, the default;
# the service passes the configured one), since a preset goes in as is.
# `TEXTE_BASE_MAX`: the database CHECK, wide so the table need not be rebuilt if
# `content_max` rises (see handoffs).
BODY_MAX = 32000
BODY_BASE_MAX = 200_000
# The number of occurrences one may request (`--fois`).
FOIS_MAX = 10_000
# Below this an occurrence is not "late" (the loop runs every 60 s, so a due date
# falls up to a minute after the set time).
RETARD_TOLERE_S = 120

STATES = ("actif", "fini", "retire", "arrete")
REASONS = {
    "fil_ferme": "fil fermé",
    "fil_archive": "fil archivé",
    "sans_destinataire": "plus personne à qui livrer",
}

# The thread sheet keeps finished, removed or stopped wake-ups for this long (the
# "Wake-ups" card lists them, folded).
TERMINATED_HOURS = 24

_UNITES = (  # order matters: long words before their prefixes
    ("minutes", 60), ("minute", 60), ("mins", 60), ("min", 60), ("mn", 60),
    ("hours", 3600), ("hour", 3600), ("hrs", 3600), ("hr", 3600),
    ("months", 30 * 86400), ("month", 30 * 86400), ("mois", 30 * 86400), ("mos", 30 * 86400), ("mo", 30 * 86400),
    ("weeks", 7 * 86400), ("week", 7 * 86400), ("wks", 7 * 86400), ("wk", 7 * 86400), ("sem", 7 * 86400),
    ("years", 365 * 86400), ("year", 365 * 86400), ("yrs", 365 * 86400), ("yr", 365 * 86400),
    ("ans", 365 * 86400), ("an", 365 * 86400),
    ("days", 86400), ("day", 86400),
    ("y", 365 * 86400), ("a", 365 * 86400),
    ("m", 60), ("h", 3600), ("j", 86400), ("d", 86400), ("w", 7 * 86400),
)
_HOUR_UNITS = ("h", "hr", "hrs", "hour", "hours")
_CHUNK = re.compile(r"(\d+)\s*(" + "|".join(u for u, _ in _UNITES) + r")")
_HOUR = re.compile(r"^(\d{1,2})\s*(?:[:h]\s*(\d{2})?)$")


def _refusal(field_name: str, why_text: str, what: str):
    return champ_invalide(why=why_text, what_to_do=what, fields=field(field_name, why_text))


def analyser_duration(v, field_name: str = "duree") -> int:
    """« 30m », « 2h », « 1h30 », « 3d », « 2w », « 6mo », « 2y » (and
    French equivalents « 3j », « 2sem », « 6mois », « 2ans », plus
    combinations like « 1d2h ») -> seconds. No seconds nor bare number: the
    minute is the granularity."""
    s = str(v or "").strip().lower().replace(" ", "")
    total, i, unite_prec = 0, 0, None
    while i < len(s):
        m = _CHUNK.match(s, i)
        if m is None:
            # « 1h30 »: bare minutes after hours.
            nu = re.fullmatch(r"(\d{1,2})", s[i:])
            if nu and unite_prec in _HOUR_UNITS:
                total += int(nu.group(1)) * 60
                i = len(s)
                break
            total = 0
            break
        n, u = int(m.group(1)), m.group(2)
        total += n * dict(_UNITES)[u]
        unite_prec, i = u, m.end()
    if not s or i < len(s) or total < INTERVAL_MIN_S:
        raise _refusal(field_name, f"{field_name}: unreadable or zero duration ({v!r})",
                     "A duration: 30m, 2h, 1h30, 3d, 2w, 6mo, 2y (minute granularity at finest).")
    return total


def readable_duration(s: int) -> str:
    """« 20 min », « 1 h 30 », « 1 j 2 h »: two units at most, to the minute."""
    m = int(s) // 60
    j, m = divmod(m, 1440)
    h, m = divmod(m, 60)
    if j:
        return f"{j} j" + (f" {h} h" if h else "")
    if h:
        return f"{h} h" + (f" {m:02d}" if m else "")
    return f"{max(m, 1)} min"


def _paris(d: date, t: time) -> datetime:
    return datetime.combine(d, t, tzinfo=PARIS).astimezone(timezone.utc)


def _hour(s: str, field_name: str) -> Optional[time]:
    m = _HOUR.match(s.strip())
    if m is None:
        return None
    h, mi = int(m.group(1)), int(m.group(2) or 0)
    if h > 23 or mi > 59:
        raise _refusal(field_name, f"{field_name}: invalid time ({s!r})", "A time: 14:00, 9h05.")
    return time(h, mi)


def analyser_hour(v, now: datetime, field_name: str = "a") -> datetime:
    """« 14:00 », « 14h », « 9h05 » (Paris time): today if still to come,
    tomorrow otherwise."""
    t = _hour(str(v or ""), field_name)
    if t is None:
        raise _refusal(field_name, f"{field_name}: unreadable time ({v!r})", "A time: 14:00, 9h05.")
    day = now.astimezone(PARIS).date()
    dt = _paris(day, t)
    return dt if dt > now else _paris(day + timedelta(days=1), t)


_DATE_ISO = re.compile(r"^(\d{4})-(\d{1,2})-(\d{1,2})(?:[ T](.+))?$")
_DATE_FR = re.compile(r"^(\d{1,2})/(\d{1,2})(?:/(\d{4}))?(?:[ T](.+))?$")


def analyser_date(v, now: datetime, field_name: str, end_of_day: bool = False) -> datetime:
    """A Paris date and time: « 2026-10-09 14:00 », « 09/10 14:00 »,
    « 09/10/2026 14h » (a "T" or a space between the two), or a time alone
    (`analyser_heure`). Without a year, the current one, or the next if the date
    has passed. Without a time: refused, except for an end (`fin_de_jour`:
    23:59)."""
    s = str(v or "").strip()
    if _HOUR.match(s):
        return analyser_hour(s, now, field_name)
    iso, fr = _DATE_ISO.match(s), _DATE_FR.match(s)
    if iso:
        a, mo, j, reste, annee_dite = int(iso[1]), int(iso[2]), int(iso[3]), iso[4], True
    elif fr:
        j, mo, reste = int(fr[1]), int(fr[2]), fr[4]
        annee_dite = fr[3] is not None
        a = int(fr[3]) if annee_dite else now.astimezone(PARIS).year
    else:
        raise _refusal(field_name, f"{field_name}: unreadable date ({v!r})",
                     "A date: 09/10 14:00, 09/10/2026 14:00 or 2026-10-09 14:00 (Paris time).")
    if reste is not None:
        t = _hour(reste, field_name)
        if t is None:
            raise _refusal(field_name, f"{field_name}: unreadable time ({reste!r})", "A time: 14:00, 9h05.")
    elif end_of_day:
        t = time(23, 59)
    else:
        raise _refusal(field_name, f"{field_name}: missing time ({v!r})",
                     "Date and time: 09/10 14:00 (Paris time).")
    try:
        dt = _paris(date(a, mo, j), t)
        if not annee_dite and dt <= now:
            dt = _paris(date(a + 1, mo, j), t)
    except ValueError:
        raise _refusal(field_name, f"{field_name}: invalid date ({v!r})",
                     "An existing date: 09/10 14:00.") from None
    return dt


def analyser_end(v, now: datetime, field_name: str = "jusqu_a") -> datetime:
    """The end: a duration from now (« 3h », « 2y », « 2ans »), or a date (without a
    time: end of day). A time is written with a colon (« 18:00 »): « 3h » or
    « 18h30 » are durations."""
    s = str(v or "").strip()
    if ":" not in s and "/" not in s and "-" not in s \
            and _CHUNK.match(s.lower().replace(" ", "")):
        return now + timedelta(seconds=analyser_duration(s, field_name))
    return analyser_date(s, now, field_name, end_of_day=True)


_DAYS = ("lundi", "mardi", "mercredi", "jeudi", "vendredi", "samedi", "dimanche")
_DAYS_EN = ("monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday")
_DAY_ALIASES = {"tues": 2, "weds": 3, "thur": 4, "thurs": 4}
_DAY_PHRASES = (
    (re.compile(r"\bevery\s+day\b"), "everyday"),
    (re.compile(r"\ball\s+days\b"), "everyday"),
    (re.compile(r"\bweek\s+days?\b"), "weekdays"),
    (re.compile(r"\bwork(?:ing)?\s+days?\b"), "weekdays"),
    (re.compile(r"\bbusiness\s+days?\b"), "weekdays"),
    (re.compile(r"\bweek\s+ends?\b"), "weekend"),
)
_GROUPS = {
    "jours": (1, 2, 3, 4, 5, 6, 7), "tous": (1, 2, 3, 4, 5, 6, 7), "jour": (1, 2, 3, 4, 5, 6, 7),
    "everyday": (1, 2, 3, 4, 5, 6, 7), "daily": (1, 2, 3, 4, 5, 6, 7),
    "all": (1, 2, 3, 4, 5, 6, 7), "days": (1, 2, 3, 4, 5, 6, 7), "day": (1, 2, 3, 4, 5, 6, 7),
    "ouvres": (1, 2, 3, 4, 5), "ouvrés": (1, 2, 3, 4, 5), "ouvrables": (1, 2, 3, 4, 5),
    "semaine": (1, 2, 3, 4, 5),
    "weekdays": (1, 2, 3, 4, 5), "weekday": (1, 2, 3, 4, 5),
    "workdays": (1, 2, 3, 4, 5), "workday": (1, 2, 3, 4, 5),
    "weekend": (6, 7), "week-end": (6, 7), "weekends": (6, 7), "we": (6, 7),
}


def analyser_days(v) -> tuple:
    """The days of an "each" / "chaque": « mon », « monday », « mon,thu »,
    « mon and thu », « weekdays », « every day », « weekend », as well as
    French forms (« lun », « lundi », « ouvres », « jours ») -> ISO numbers
    (1 = Monday … 7 = Sunday), sorted, without duplicates."""
    raw = str(v or "").strip().lower()
    for pat, repl in _DAY_PHRASES:
        raw = pat.sub(repl, raw)
    tokens = [t for t in re.split(r"[,;/\s]+", raw) if t and t not in ("et", "and")]
    found_ones = set()
    for t in tokens:
        if t in _GROUPS:
            found_ones.update(_GROUPS[t])
            continue
        if t in _DAY_ALIASES:
            found_ones.add(_DAY_ALIASES[t])
            continue
        matched = False
        for names in (_DAYS_EN, _DAYS):
            for i, nom in enumerate(names, 1):
                if t == nom or t == nom[:3]:
                    found_ones.add(i)
                    matched = True
                    break
            if matched:
                break
        if not matched:
            raise _refusal("chaque", f"each: unreadable day ({t!r})",
                         "Days: mon, tue, wed, thu, fri, sat, sun (or monday...), "
                         "comma-separated; or weekdays, weekend, daily.")
    if not found_ones:
        raise _refusal("chaque", "each: no day specified", "--each mon,thu (time with --to 09:00).")
    return tuple(sorted(found_ones))


def days_csv(jours) -> Optional[str]:
    """The days as the database keeps them: « 1,3 »."""
    return ",".join(str(j) for j in jours) if jours else None


def days_of_csv(v) -> Optional[tuple]:
    return tuple(int(x) for x in str(v).split(",")) if v else None


def readable_days(jours) -> str:
    """« chaque lundi », « chaque lundi et jeudi », « chaque lundi, mercredi et
    vendredi », « chaque jour ouvré », « chaque week-end », « chaque jour »."""
    j = tuple(sorted(jours))
    if j == (1, 2, 3, 4, 5, 6, 7):
        return "chaque jour"
    if j == (1, 2, 3, 4, 5):
        return "chaque jour ouvré"
    if j == (6, 7):
        return "chaque week-end"
    names = [_DAYS[x - 1] for x in j]
    return "chaque " + (names[0] if len(names) == 1
                        else ", ".join(names[:-1]) + " et " + names[-1])


@dataclass(frozen=True)
class Plan:
    premier: datetime
    intervalle_s: Optional[int]
    fin: datetime
    # ISO days (1 = Monday … 7 = Sunday) of a "every Monday at 09:00" wake-up; None:
    # one-off or "every N".
    jours: Optional[tuple] = None


def _fois(v) -> Optional[int]:
    """`fois` (times): the number of occurrences, an integer from 1 to
    `FOIS_MAX` (a number written as text by the command is read). None: not
    requested."""
    if v is None or v == "":
        return None
    if isinstance(v, bool):
        n = None
    elif isinstance(v, int):
        n = v
    else:
        t = str(v).strip()
        n = int(t) if t.isdigit() else None
    if n is None or not 1 <= n <= FOIS_MAX:
        raise _refusal("fois", f"times: an occurrence count from 1 to {FOIS_MAX} ({v!r})",
                     "--times 8: the wake-up rings 8 times at most.")
    return n


def _hour_of(dt: datetime) -> time:
    p = dt.astimezone(PARIS)
    return time(p.hour, p.minute)


def _occurrences(premier: datetime, jours: tuple):
    """The occurrences of an "every <days>" wake-up: the Paris time of
    `premier`, each day of the list, from `premier` (included)."""
    hour_of_day = _hour_of(premier)
    d = premier.astimezone(PARIS).date()
    while True:
        if d.isoweekday() in jours:
            yield _paris(d, hour_of_day)
        d += timedelta(days=1)


def _end(now: datetime, premier: datetime, interval: Optional[int], jours: Optional[tuple],
         jusqu_a, fois: Optional[int]) -> datetime:
    """The end of a periodic wake-up: a date or duration (`jusqu_a`) OR a number
    of occurrences (`fois`), not both, one of the two."""
    if jusqu_a not in (None, "") and fois is not None:
        raise _refusal("jusqu_a", "one end, not two: --until or --times",
                     "--until 18:00 (a date) or --times 8 (a number of occurrences).")
    if fois is not None:
        if jours:
            try:
                return next(islice(_occurrences(premier, jours), fois - 1, None))
            except OverflowError:
                raise _refusal("fois", "times: the last occurrence falls too far ahead",
                             "Use fewer occurrences.") from None
        try:
            return premier + timedelta(seconds=(fois - 1) * interval)
        except OverflowError:
            raise _refusal("fois", "times: the last occurrence falls too far ahead",
                         "Use fewer occurrences, or a shorter interval.") from None
    if jusqu_a in (None, ""):
        raise _refusal("jusqu_a", "a recurring wake-up requires an end",
                     "--until 18:00, 09/10, 3h, 2y, or --times 8: as far ahead as needed.")
    fin = analyser_end(jusqu_a, now)
    if fin < premier:
        raise _refusal("jusqu_a", "the end precedes the first due time",
                     "Choose an end after the first due time.")
    return fin


def planifier(now: datetime, *, dans=None, a=None, le=None, toutes=None,
              jusqu_a=None, chaque=None, fois=None) -> Plan:
    """The plan of a wake-up from the command. Exactly one first due date
    (`dans`, `a` or `le`), in the future; `toutes` (at least one minute) or
    `chaque` (weekdays, with `a` for the time) require an end, `jusqu_a` or
    `fois` (the number of occurrences), not before the first due date. Without
    repetition the wake-up rings once: its end is its only due date (`jusqu_a`
    is then irrelevant, ignored; `fois` is refused)."""
    count_n = _fois(fois)
    if chaque not in (None, ""):
        if dans not in (None, "") or le not in (None, ""):
            raise _refusal("dans|a|le", "\"each\" goes with a time: --to 09:00, without --in or --at",
                         "--each mon,thu --to 09:00 --times 8.")
        if toutes not in (None, ""):
            raise _refusal("toutes", "--every and --each are mutually exclusive",
                         "Every N minutes or hours, or each weekday at a given time.")
        if a in (None, ""):
            raise _refusal("a", "\"each\" requires a time",
                         "--each mon,thu --to 09:00 (Paris time).")
        jours = analyser_days(chaque)
        t = _hour(str(a), "a")
        if t is None:
            raise _refusal("a", f"to: unreadable time ({a!r})", "A time: 09:00, 9h05.")
        day = now.astimezone(PARIS).date()
        premier = next(x for x in islice(_occurrences(_paris(day, t), jours), 9) if x > now)
        return Plan(premier, None, _end(now, premier, None, jours, jusqu_a, count_n), jours)
    quand = [(k, x) for k, x in (("dans", dans), ("a", a), ("le", le)) if x not in (None, "")]
    if len(quand) != 1:
        raise _refusal("dans|a|le", "exactly one first due time is required",
                     "--in 30m, --to 14:00 or --at 09/10 14:00.")
    k, x = quand[0]
    if k == "dans":
        premier = now + timedelta(seconds=analyser_duration(x, "dans"))
    elif k == "a":
        premier = analyser_hour(x, now, "a")
    else:
        premier = analyser_date(x, now, "le")
        if premier <= now:
            raise _refusal("le", f"at: due time is already in the past ({x!r})",
                         "A future date (Paris time).")
    if toutes in (None, ""):
        if count_n is not None:
            raise _refusal("fois", "times: without repetition, a wake-up rings once",
                         "Add --every 20m (or --each mon --to 09:00), or omit --times.")
        return Plan(premier, None, premier)
    interval = analyser_duration(toutes, "toutes")
    return Plan(premier, interval, _end(now, premier, interval, None, jusqu_a, count_n))


def following(premier: datetime, intervalle_s: Optional[int], fin: datetime,
             apres: datetime, jours: Optional[tuple] = None) -> Optional[datetime]:
    """The due date following `apres` (the instant it is played): the first
    point of the grid `first + k x interval` strictly after, if not past the
    end; None: that was the last (or a one-off). A service stopped across
    several due dates therefore replays only one. `jours` ("every Monday at
    09:00"): the first day of the list, at the Paris time of `premier`,
    strictly after."""
    if jours:
        if apres < premier:
            return premier
        hour_of_day = _hour_of(premier)
        d = apres.astimezone(PARIS).date()
        for i in range(9):
            j = d + timedelta(days=i)
            if j.isoweekday() in jours:
                t = _paris(j, hour_of_day)
                if t > apres:
                    return t if t <= fin else None
        return None
    if not intervalle_s:
        return None
    if apres < premier:
        return premier
    k = math.floor((apres - premier).total_seconds() / intervalle_s) + 1
    t = premier + timedelta(seconds=k * intervalle_s)
    return t if t <= fin else None


def max_count(premier: datetime, intervalle_s: Optional[int], fin: datetime,
               jours: Optional[tuple] = None) -> int:
    """The maximum number of occurrences (what the wake-up costs, stated when
    set)."""
    if jours:
        hour_of_day = _hour_of(premier)
        d, last_one = premier.astimezone(PARIS).date(), fin.astimezone(PARIS).date()
        n = 0
        while d <= last_one:
            if d.isoweekday() in jours and premier <= _paris(d, hour_of_day) <= fin:
                n += 1
            d += timedelta(days=1)
        return n
    if not intervalle_s:
        return 1
    return 1 + math.floor((fin - premier).total_seconds() / intervalle_s)


def shutdown_of(state_thread: str, recipient_count: int) -> Optional[str]:
    """The reason to stop a wake-up at its due date (a key of `RAISONS`), or
    None: it rings. The thread first (closed, archived), then no open agent
    session left to deliver to (everyone left, only the human remains). A paused
    session counts: it may listen again; the occurrence then says "nobody
    listening"."""
    if state_thread == "archive":
        return "fil_archive"
    if state_thread != "ouvert":
        return "fil_ferme"
    if recipient_count <= 0:
        return "sans_destinataire"
    return None


def readable_delay(expected_at: datetime, joue: datetime) -> Optional[str]:
    """« 25 min » if the occurrence lands clearly after its time (service
    stopped, late loop); None otherwise."""
    s = (joue - expected_at).total_seconds()
    return readable_duration(s) if s >= RETARD_TOLERE_S else None


def quand(dt: datetime, now: datetime) -> str:
    """« 20:40 » the same day (Paris time), « 09/10 14:00 » the same year,
    « 07/10/2028 20:00 » beyond."""
    p, n = dt.astimezone(PARIS), now.astimezone(PARIS)
    if p.date() == n.date():
        return p.strftime("%H:%M")
    return p.strftime("%d/%m %H:%M") if p.year == n.year else p.strftime("%d/%m/%Y %H:%M")


def readable_period(s: int) -> str:
    """« chaque minute », « toutes les 20 min », « chaque heure », « chaque
    jour », « tous les 7 jours », « toutes les 1 h 30 »."""
    s = int(s)
    if s == 60:
        return "chaque minute"
    if s == 3600:
        return "chaque heure"
    if s == 86400:
        return "chaque jour"
    if s % 86400 == 0:
        return f"tous les {s // 86400} jours"
    return f"toutes les {readable_duration(s)}"


def _cadence_without_account(p: Plan, now: datetime) -> str:
    q = quand(p.premier, now)
    if not p.intervalle_s and not p.jours:
        return f"une fois, {'le' if '/' in q else 'à'} {q}"
    if p.jours:
        what = f"{readable_days(p.jours)} à {_hour_of(p.premier).strftime('%H:%M')}"
    else:
        what = readable_period(p.intervalle_s)
    return f"{what}, de {q} à {quand(p.fin, now)}"


def cadence(p: Plan, now: datetime) -> str:
    """The cadence stated when set: « une fois, à 21:00 » / « une fois, le 09/10
    14:00 »; « toutes les 20 min, de 20:20 à 23:00 (9 occurrences au plus) »,
    « chaque jour, de … à 07/10/2028 20:00 (730 occurrences au plus) »,
    « chaque lundi à 09:00, de 12/10 09:00 à 30/11 23:59 (8 occurrences au
    plus) »."""
    if not p.intervalle_s and not p.jours:
        return _cadence_without_account(p, now)
    n = max_count(p.premier, p.intervalle_s, p.fin, p.jours)
    return f"{_cadence_without_account(p, now)} ({n} occurrence{'s' if n > 1 else ''} au plus)"


def cadence_view(p: Plan, now: datetime, prochain: Optional[datetime]) -> str:
    """The cadence stated by the view (thread sheet, `agora reveils`): a
    repeating wake-up whose start has passed no longer repeats its start date
    (it would be taken for a due date "in the past"): « chaque jour ouvré à
    15:45, jusqu'au 12/02/2027 23:59 (66 restantes au plus) », counted from the
    next ring. Start in the future, one-off wake-up or no next ring:
    `cadence`."""
    if (not p.intervalle_s and not p.jours) or p.premier >= now or prochain is None:
        return cadence(p, now)
    if p.jours:
        what = f"{readable_days(p.jours)} à {_hour_of(p.premier).strftime('%H:%M')}"
    else:
        what = readable_period(p.intervalle_s)
    f = quand(p.fin, now)
    n = max_count(prochain, p.intervalle_s, p.fin, p.jours)
    return (f"{what}, jusqu'{'au' if '/' in f else 'à'} {f} "
            f"({n} restante{'s' if n > 1 else ''} au plus)")


def preview(p: Plan, now: datetime) -> dict:
    """What the web interface shows before confirming: the plain summary, the
    first due date, the end and the maximum number of occurrences: the same
    words as the line written when set."""
    n = max_count(p.premier, p.intervalle_s, p.fin, p.jours)
    unique = not p.intervalle_s and not p.jours
    base = _cadence_without_account(p, now)
    return {"cadence": cadence(p, now),
            "resume": base if unique else f"{base} ({n} fois au plus)",
            "premier": quand(p.premier, now), "fin": quand(p.fin, now), "nombre": n}


def validate_body(v, maximum: int = BODY_MAX) -> str:
    """The text, 1 to `maximum` characters (the ceiling of a message: a preset
    fits). Blanks within a line are collapsed; the newlines of a preset stay,
    with at most one empty line in a row."""
    s = str(v or "").replace("\r\n", "\n").replace("\r", "\n")
    s = "\n".join(re.sub(r"[ \t\f\v]+", " ", line).strip() for line in s.split("\n"))
    s = re.sub(r"\n{3,}", "\n\n", s).strip()
    if not s:
        raise _refusal("texte", "text: what the wake-up should say is empty",
                     "Provide text saying what to do when the wake-up rings.")
    if len(s) > maximum:
        raise _refusal("texte", f"text: {maximum} characters at most (received: {len(s)})",
                     "Shorten it; put details in a thread message.")
    return s


def since_termines(now: datetime) -> str:
    """The bound (UTC, database format) below which a finished wake-up is no
    longer listed in the thread sheet."""
    return format_dt(now - timedelta(hours=TERMINATED_HOURS))


def readable_end(etat: str, end_reason: Optional[str]) -> Optional[str]:
    """How a wake-up ended: « terminé » (the last occurrence rang), « retiré »,
    « arrêté : fil fermé »; None if active."""
    if etat == "fini":
        return "terminé"
    if etat == "retire":
        return "retiré"
    if etat == "arrete":
        return "arrêté : " + REASONS.get(end_reason or "", end_reason or "raison inconnue")
    return None
