"""The thresholds of the instance (freshness and conduct) and the reminders they
give on writing (they sit below the services; they used to live in
`routes/threads.py`, which keeps the names).

The thresholds come from `contexte.courant()`; read again on each call, nothing
is frozen at import.
"""

from typing import Optional

from .. import clock, context
from ..config import FreshnessConfig
from ..db import threads as tdb
from ..domain import conduct, thread_rules, freshness
from ..domain import provisional_name
from ..domain.thread_row import Thread
from ..errors import AgoraError


def freshness_config() -> FreshnessConfig:
    return context.current().freshness


def tier_of(t: Thread) -> str:
    """The tier shown for a thread, now (computed, never stored). Delegates to
    `Fil.palier`: a single implementation of the computation, shared by all the
    views that call it (directly, or through this factory, unchanged for its
    callers).
    """
    return t.palier(clock.now_dt(), freshness_config())


def freshness_reminders(t: dict) -> list[dict]:
    """Freshness reminders to return on writing (`fil_tiede`)."""
    r = freshness.reminder(tier_of(t))
    return [r] if r else []


async def write_reminders(db, t: dict, agent_id: int, session_id: Optional[int],
                          content: Optional[str] = None,
                          summary: Optional[str] = None,
                          extra: Optional[list] = None,
                          *, is_question: bool = False) -> list[dict]:
    """The reminders of a write, one at a time, the most important first (§3.4).
    To be called BEFORE recording the message: the run of a single author
    counts the message to come, and the burst is measured against the previous
    message. 422 `journal_refuse` if `conduct.journal_refuse_at > 0` and
    reached (0 by default: we signal, we do not refuse). `content` and
    `summary`: `trop_long` reminder; without `content`, the rule does not
    apply. `extra`: reminders computed by the caller, candidates in the same
    sort (`question_trop_pauvre`). `is_question`: the write is a question asked
    to the human (`agora question`).
    """
    cfg = context.current().conduct
    auteur = (agent_id, session_id)  # the session, not the agent alone
    depth = max(cfg.journal_threshold, cfg.journal_refuse_at, 1)
    limit = depth + 3  # covers the initial acknowledgement + attached question + the previous interlocutor
    now_dt = clock.now_dt()
    recent = await tdb.recent_agent_messages(db, t.id, limit)
    since = conduct.seconds_for_burst(recent, auteur, now_dt, is_question=is_question)
    long_ = (conduct.long_reminder(len(content), bool((summary or "").strip()), cfg.long_over)
             if content is not None else None)
    run = conduct.journal_run_messages(recent, auteur, limit=limit, is_question=is_question)
    if conduct.journal_refused(run, cfg.journal_refuse_at):
        raise AgoraError(
            422, "journal_refuse",
            why=f"{run} consecutive messages from the same author in thread {t.id} without "
                "a reply: Agora is a channel, not a log.",
            what_to_do="Wait for a reply. Operation reports belong in the changelog or "
                       "the issue tracker.", thread_id=t.id, run=run)
    but_rem = None
    goal = getattr(t, "goal", None)
    if goal:
        eb = (await tdb.goals_state(db, [t.id])).get(t.id) or {}
        old = thread_rules.goal_is_old(
            goal, eb.get("but_le"), eb.get("messages_depuis", 0), now_dt)
        but_rem = conduct.but_old_reminder(
            t.id, old, thread_rules.goal_short_date(eb.get("but_le")))
    return conduct.select([long_, conduct.journal_reminder(run, cfg.journal_threshold),
                           conduct.burst_reminder(since, cfg.burst_window_s),
                           but_rem, *freshness_reminders(t), *(extra or [])])


# The last "provisional name" reminder of each session, in process memory
# (`domain/nom_provisoire.Rappels`).
_PROVISIONAL_NAMES = provisional_name.Reminders()


def reminder_name_provisional(session_id: Optional[int], role: Optional[str],
                          code: Optional[str]) -> Optional[dict]:
    """The `nom_provisoire` reminder of a successful write (`agora ecrire`, `agora
    demander`): on the first message of a session without a role, then at most
    once per hour. Outside the sort of conduct reminders (one at a time): it
    says who writes, not how.
    """
    return _PROVISIONAL_NAMES.pour(session_id, role, code, clock.now_dt())
