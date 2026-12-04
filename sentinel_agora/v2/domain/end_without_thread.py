"""The end of a spawned session that no longer has any open thread. Pure.

The problem: a session spawned by Agora finishes its work and closes its thread
(or leaves it), but nobody ends it: it stays open, alone, hanging on a closed
thread, and clutters the Network view. The rule: Agora then asks for its
termination, by the path of `agora terminer`.

What decides (the criteria of the "To clean up" list of the Sessions screen,
reused without inventing any: `static/js/sessions-pur.js`, `rangerSessions`):

- **no open thread**: the `sans_fil_ouvert` computation of the Sessions view
  (`services/lancement/liste.vue_session`): no open thread in which the session
  takes part, under its own name or through its agent's row;
- **never while working**: a session that is working or waiting (the activity
  KNOWN from the host, `travaille` / `attend`), otherwise in the middle of a
  turn, busy, or active less than `ACTIVE_MIN` minutes ago, is never touched;
  a known `inactif` activity wins over recency, as on screen.

Extra safeguards specific to an automatic end:

- only a session **spawned** by Agora (`lancee`): not one opened by hand, nor a
  liaison (availability), nor a human;
- only a session that **had** a thread: a spawned session not yet in its thread
  has not "lost" its last one;
- only the `processus` end mode: the host stops the process. A session whose
  process is dead (`agora_seul`) stays in "To clean up": closing a trace in the
  database is the user's choice, not an automatism;
- neither an end already requested, nor a handoff in progress (the handoff ends
  the old one);
- **a grace period**: the session must have been without an open thread, and
  not working, for `grace_min` minutes in a row. A thread reopened during the
  grace, or a session that goes back to work, resets the clock.

The default grace is 30 minutes (`GRACE_MIN`, the owner's decision: warn in the
thread first, then wait 30 min). At the start of the grace, the first time the
session is seen without an open thread AND quiet, once per period, Agora WARNS
(service: a `fin_prevenue` line in the thread the spawn came from, if open, and
a breadcrumb to the session itself). A reopened thread or a return to work
resets the clock AND the warning: it will be given again in the next period.
"""

from __future__ import annotations

from dataclasses import dataclass
from datetime import datetime, timedelta
from typing import Optional

from .launch import PROCESSUS

GRACE_MIN = 30.0
# The age of the last activity under which a session is "working" when the host
# says nothing about it: `overview.thread_active_min`, 10 min.
ACTIVE_MIN = 10.0

REASON = "plus aucun fil ouvert"

# The verdicts of a pass, for the log and the tests.
WAIT = "attendre"        # no open thread, the grace is running (the service warns at the start)
TERMINER = "terminer"
NOT_CONCERNED = "pas_concernee"

WORKING_ACTIVITIES = ("travaille", "attend")


@dataclass(frozen=True)
class Facts:
    """What is known about an open session, read from the database by the
    service."""
    open_one: bool
    humain: bool
    liaison: bool
    launched_row: bool
    had_a_thread: bool
    without_open_thread: bool
    end_mode: str                      # `domain.lancement.mode_fin`: processus / agora_seul / non
    end_requested: bool
    in_handoff: bool
    activite: Optional[str]            # `travaille` / `attend` / `inactif` if KNOWN from the host
    en_tour: bool                      # in the middle of a turn (fresh measure) or state "occupee" (busy)
    derniere_activite: Optional[datetime]


def at_work(f: Facts, now: datetime, active_min: float = ACTIVE_MIN) -> bool:
    """"Working": the known activity decides when it exists (`inactif`: not
    working, whatever the recency); otherwise in a turn, or active less than
    `active_min` minutes ago."""
    if f.activite is not None:
        return f.activite in WORKING_ACTIVITIES
    if f.en_tour:
        return True
    return (f.derniere_activite is not None
            and now - f.derniere_activite < timedelta(minutes=active_min))


def concerned(f: Facts) -> bool:
    """Does the session fall under the rule, whatever the instant?"""
    return (f.open_one and not f.humain and not f.liaison and f.launched_row and f.had_a_thread
            and f.without_open_thread and not f.end_requested and not f.in_handoff
            and f.end_mode == PROCESSUS)


def decide(f: Facts, depuis: Optional[datetime], now: datetime, grace_min: float,
            active_min: float = ACTIVE_MIN) -> tuple[str, Optional[datetime]]:
    """The verdict of a pass and the session's new clock. `depuis`: the instant
    it was seen without an open thread AND not working (None: not yet). Returns
    `(verdict, depuis)`; `depuis` is None when nothing is running.

    The warning WAKES the session it warns (its breadcrumb goes through the
    connector's wake-up), and the turn of that wake-up makes it "working" for a
    moment. Resetting the clock for that wake restarted the period on every
    return to quiet, and the grace never expired (62 warnings in 11 hours were
    observed). That wake no longer counts: only activity LATER than the active
    window following the warning, a real return to work, which always moves
    forward, resets the clock (and the warning with it, for the next period).
    The activity KNOWN from the host still wins: declared `inactif`, never
    working, grace runs straight (sessions with a live job do not even take
    this path)."""
    if not concerned(f) or grace_min <= 0:
        return NOT_CONCERNED, None
    if at_work(f, now, active_min):
        # Wait for the end of the turn: the grace only runs once the session is quiet
        # again, so that a reopened thread has time to be reopened.
        if depuis is not None and not notice_trail(f, depuis, active_min):
            # Work later than the warning's wake: reset.
            return WAIT, None
        return WAIT, depuis
    depuis = depuis or now
    if now - depuis >= timedelta(minutes=grace_min):
        return TERMINER, depuis
    return WAIT, depuis


def notice_trail(f: Facts, depuis: datetime, active_min: float) -> bool:
    """Is the fresh activity of a "working" session that of the warning's
    wake-up, occurring within the active window following it? Without an
    activity timestamp it is not attributed to the warning: nothing is reset
    without proof of later work. Pure."""
    return (f.derniere_activite is None
            or f.derniere_activite <= depuis + timedelta(minutes=active_min))

