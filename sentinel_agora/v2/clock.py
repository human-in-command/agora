"""A single, injectable clock (§0 and §6.1 of the design).

Every server timestamp goes through `now()`. Format: ISO 8601 UTC to the
microsecond, `Z` suffix (`2026-09-24T18:02:00.000000Z`): lexicographic order is
chronological order, which allows comparing in SQL.

Fake clock, for tests only: if `AGORA_V2_CLOCK_FILE` is set AND the
configuration carries `testing.fake_clock: true`, `now()` re-reads that file on
every call. It contains an ISO timestamp; empty or absent means the real time.
The variable set without `testing.fake_clock: true` makes startup refuse
(`check_startup`): no fake clock in service by accident.
"""

import os
from datetime import date, datetime, timezone
from typing import Optional
from zoneinfo import ZoneInfo

ENV = "AGORA_V2_CLOCK_FILE"
FORMAT = "%Y-%m-%dT%H:%M:%S.%fZ"
PARIS = ZoneInfo("Europe/Paris")  # The user's, not the server's (UTC); a
                                  # single constant, re-exported by the modules
                                  # that used to define their own (periods, invitations,
                                  # conduct, requests, welcome sheet).

_fake_file: Optional[str] = None


class ClockRefused(RuntimeError):
    pass


def check_startup(fake_clock_allowed: bool) -> Optional[str]:
    """To call at startup. Returns the clock file used, or None.

    Raises `ClockRefused` if the variable is set without the configuration's
    permission.
    """
    global _fake_file
    path = os.environ.get(ENV)
    if path and not fake_clock_allowed:
        raise ClockRefused(
            f"{ENV} est defini ({path}) mais la configuration ne porte pas "
            "`testing.fake_clock: true`. Une horloge truquee n'est admise qu'en "
            f"test : retirer {ENV} de l'environnement du service.")
    _fake_file = path if (path and fake_clock_allowed) else None
    return _fake_file


def format_dt(dt: datetime) -> str:
    return dt.astimezone(timezone.utc).strftime(FORMAT)


def parse(value: str) -> datetime:
    """Accepts `...Z` or an explicit offset; without a time zone it is UTC."""
    v = value.strip()
    if v.endswith("Z"):
        v = v[:-1] + "+00:00"
    dt = datetime.fromisoformat(v)
    if dt.tzinfo is None:
        dt = dt.replace(tzinfo=timezone.utc)
    return dt


def now_dt() -> datetime:
    if _fake_file:
        try:
            with open(_fake_file) as f:
                content = f.read().strip()
        except FileNotFoundError:
            content = ""
        if content:
            return parse(content)
    return datetime.now(timezone.utc)


def now() -> str:
    return format_dt(now_dt())


def is_fake() -> bool:
    return _fake_file is not None


def hm(value: Optional[str], today: Optional[date] = None) -> str:
    """Short time, in Paris time (a single utility): `HH:MM` if `value` is
    dated today (`today`, or computed here if absent), otherwise `DD/MM HH:MM`.
    `value` absent -> "?"."""
    if not value:
        return "?"
    dt = parse(value).astimezone(PARIS)
    if today is None:
        today = now_dt().astimezone(PARIS).date()
    return dt.strftime("%H:%M") if dt.date() == today else dt.strftime("%d/%m %H:%M")
