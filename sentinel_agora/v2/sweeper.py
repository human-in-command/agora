"""Agora v2 periodic sweeper (§1.3, §3.2).

Applies freshness effects (cold closing, archiving) to threads nobody consults:
without it a forgotten thread would only be closed, and its participants
notified, on the next access. It goes through the same `rafraichir` as thread
access (`services/thread_access.py`): effects are idempotent, two triggers emit only
one notification, and a restarted sweeper replays nothing.

A first pass at startup (the service may have been stopped for days), then every
`freshness.sweep_interval_s` seconds; 0 disables it. An error in a pass is
logged, not fatal: the next one retries.

It also expires sessions (§2.4): an open session without any call for
`sessions.expire_after_h` is ended (`expiree`); a type may have its own delay
(`sessions.by_type`: a tool without a session-end event, like ZCode, expires
earlier). Same cadence as freshness: at this scale of delay, 10 minutes late
change nothing.

Finally it closes actions nothing else will close: a spawn or end taken by a dead
host service, or never taken, is marked failed with its reason and a line in the
source thread (`services/lancement.expirer_orphelines`); a compaction request
whose session has ended is closed (`services/metrics.fermer_sessions_finies`),
like the card of a pending permission
(`services/permission_wait.fermer_sessions_finies`).

And pending invitations past due without a session
(`services/invitations.expirer`): a line in the thread says so. And availabilities
whose expiry has passed (`services/availability.expirer`): withdrawn as by their
owner.

The same life cycle carries the scheduled wake-up loop
(`services/reveils.boucle`), in its own task, every 60 s: the sweeper runs every
10 minutes, too slow for "in 20 min". It does not depend on
`freshness.sweep_interval_s`: a disabled sweeper still lets wake-ups ring.

Likewise the loop of entrusted secrets (`services/secrets.boucle`, 60 s): erasure
at 24 h or when the remaining recipients have ended, and purge of the WAL.

The loop of filing signs (`services/deck_reading.boucle`, 60 s): the grouped
breadcrumb sign to the author when the human files their documents, two minutes
after the action.

The loop ending spawned sessions left without an open thread
(`services/end_without_thread.boucle`, 60 s, `sessions.fin_sans_fil_min`).

The same pass purges the refusal and sign-in tables (`auth_refusals`,
`ui_logins`, `ui_login_limits`: one row per IP, endless growth otherwise): beyond
`purge.garde_j` days (90 by default), then beyond `purge.plafond` rows per table.
An active attempt lock never goes, nor a "new IP" alert not yet seen
(`db/personnes/connexion.py`).
"""

import asyncio
import contextlib
import logging
import time
from datetime import timedelta
from typing import Optional

from .compat import wiring
from . import clock, context, telemetry
from .db import identities
from .db import machines as mdb
from .db.people import connexion as cdb
from .domain import pulse as pulse_rules
from .services.launch import silent as launch_silent
from .services import (thread_access, activity, credit_failover, availability, thread_actions, end_without_thread,
                       invitations, launch, deck_reading, metrics, gateways,
                       permission_wait, permission_request, handoffs, wakeups, secrets)

logger = logging.getLogger("agora.v2.sweeper")


async def sweep_once(db, config) -> int:
    """One pass: returns the number of effects recorded (freshness,
    expirations)."""
    n = await thread_access.refresh_due(db)
    if n:
        logger.info("balayeur : %d effet(s) de fraicheur enregistre(s)", n)
    now = clock.now_dt()
    by_type = config.sessions.by_type
    cutoffs = {t: clock.format_dt(pulse_rules.expiry_cutoff(now, v["expire_after_h"]))
               for t, v in by_type.items()}
    cutoff = pulse_rules.expiry_cutoff(now, config.sessions.expire_after_h)
    expired = await identities.expire_idle(db, clock.format_dt(cutoff), clock.format_dt(now),
                                           cutoffs)
    if expired:
        # One line: the delays applied (global, then per type) say which ended what.
        delays = "".join(f", {t} {v['expire_after_h']:g} h" for t, v in by_type.items())
        logger.info("balayeur : session(s) expiree(s) sans appel (delai %s h%s) : %s",
                    config.sessions.expire_after_h, delays, ", ".join(map(str, expired)))
        # An expired session is an end: it leaves the threads where it participated at
        # session level.
        await thread_actions.end_of_sessions(db, expired)
    orphans = await launch.expire_orphans(db, config)
    if orphans:
        logger.info("balayeur : action(s) de poste passee(s) en echec : %s",
                    ", ".join(map(str, orphans)))
    compactions = await metrics.fermer_sessions_finies(db)
    if compactions:
        logger.info("balayeur : demande(s) de compactage fermee(s), session terminee : %s",
                    ", ".join(map(str, compactions)))
    # The card of a pending permission, session ended.
    permissions = await permission_wait.fermer_sessions_finies(db)
    if permissions:
        logger.info("balayeur : carte(s) de permission en attente fermee(s), session "
                    "terminee : %s", ", ".join(map(str, permissions)))
    # A permission request past due, or whose session has ended.
    requests = await permission_request.sweep(db)
    if requests:
        logger.info("balayeur : demande(s) de permission fermee(s) (echue ou session "
                    "terminee) : %s", ", ".join(map(str, requests)))
    overdue_rows = await invitations.expirer(db)
    if overdue_rows:
        logger.info("balayeur : invitation(s) en attente expiree(s) sans session : %s",
                    ", ".join(map(str, overdue_rows)))
    # An expired availability is withdrawn (its liaison leaves the team's threads,
    # system line included).
    availability_rows = await availability.expirer(db)
    if availability_rows:
        logger.info("balayeur : mise(s) a disposition expiree(s) : %s",
                    ", ".join(map(str, availability_rows)))
    # A handoff without a note, or whose successor has not declared itself, at its due
    # date: abandoned, the previous one stays.
    abandons = await handoffs.expirer(db, config)
    # (gentle end) the previous sessions that were waiting for the end of their turn are
    # terminated when resting or after 5 min of waiting.
    finies = await handoffs.finish_pending(db, config)
    if finies:
        logger.info("balayeur : fin douce des anciennes : %s", ", ".join(map(str, finies)))
    if abandons:
        logger.info("balayeur : relais abandonne(s) : %s", ", ".join(map(str, abandons)))
    # The per-minute activity table keeps 7 days.
    minutes = await activity.purger(db)
    if minutes:
        logger.info("balayeur : %d minute(s) d'activite de plus de %d jours retiree(s)",
                    minutes, activity.da.MINUTES_KEPT_DAYS)
    # The refusal and sign-in tables, one row per IP without end before: duration then
    # ceiling; an active lock never goes (the purge functions keep it).
    purge = config.purge
    before = clock.format_dt(now - timedelta(days=purge.garde_j))
    lignes = (await mdb.purge_refusals(db, before, purge.plafond)
              + await cdb.purge_journal(db, before, purge.plafond)
              + await cdb.purge_limits(db, before, time.time(), purge.plafond))
    if lignes:
        logger.info("balayeur : %d ligne(s) de refus ou de connexion de plus de %g jours "
                    "retiree(s) (plafond %d lignes par table)", lignes, purge.garde_j,
                    purge.plafond)
    return (n + len(expired) + len(orphans) + len(compactions) + len(overdue_rows)
            + len(availability_rows) + len(abandons))


async def run(db, config, interval_s: float) -> None:
    while True:
        try:
            t0 = time.perf_counter()
            effects = await sweep_once(db, config)
            telemetry.CURRENT.record_background_task(
                "sweeper",
                (time.perf_counter() - t0) * 1000.0,
                f"effets={effects}",
            )
        except asyncio.CancelledError:
            raise
        except Exception:
            logger.exception("balayeur : passage en echec, nouvel essai dans %ss", interval_s)
        await asyncio.sleep(interval_s)


def loop_offsets(count_n: int, period_s: float = 60.0) -> tuple[float, ...]:
    """Spreads `nb` periodic loops over `periode_s` so that they do not all
    wake at the same instant on the SQLite write lock. The first (`0.0`) leaves
    at once (e.g. wake-ups due during a stop)."""
    if count_n <= 0:
        return ()
    step_s = period_s / count_n
    return tuple(round(i * step_s, 2) for i in range(count_n))


@contextlib.asynccontextmanager
async def lifespan(app):
    """Starts the sweeper with the application, stops it with it."""
    config = context.current()
    chemin_db = getattr(app.state.db, "path", None)
    telemetry.CURRENT.configure_journal(chemin_db)
    task_telemetry: Optional[asyncio.Task] = None
    if telemetry.CURRENT.journal_path is not None:
        task_telemetry = asyncio.create_task(
            telemetry.server_probe_loop(telemetry.CURRENT),
            name="agora-v2-telemetrie",
        )
    interval = float(config.freshness.sweep_interval_s)
    task: Optional[asyncio.Task] = None
    if interval > 0:
        task = asyncio.create_task(run(app.state.db, config, interval),
                                   name="agora-v2-sweeper")
        logger.info("balayeur : toutes les %ss", interval)
    else:
        logger.info("balayeur coupe (freshness.sweep_interval_s = 0)")
    # Offsets the 7 loops of 60 s over the minute (avoids the simultaneous peak on
    # `write_lock`). `reveils` stays at 0 s so it rings from boot.
    d0, d1, d2, d3, d4, d5, d6 = loop_offsets(7, float(wakeups.INTERVAL_S))
    task_wakeups = asyncio.create_task(
        wakeups.boucle(app.state.db, delai_initial_s=d0), name="agora-v2-reveils")
    logger.info("reveils : toutes les %ss", wakeups.INTERVAL_S)
    task_secrets = asyncio.create_task(
        secrets.boucle(app.state.db, delai_initial_s=d1), name="agora-v2-secrets")
    task_filings = asyncio.create_task(
        deck_reading.boucle(app.state.db, delai_initial_s=d2), name="agora-v2-rangements")
    task_threadless = asyncio.create_task(
        end_without_thread.boucle(app.state.db, config, delai_initial_s=d3),
        name="agora-v2-fin-sans-fil")
    task_silent = asyncio.create_task(
        launch_silent.boucle(app.state.db, delai_initial_s=d4),
        name="agora-v2-lancements-muets")
    task_gateways = asyncio.create_task(
        gateways.boucle(app.state.db, delai_initial_s=d5), name="agora-v2-passerelles")
    task_credit = asyncio.create_task(
        credit_failover.boucle(app.state.db, config, delai_initial_s=d6),
        name="agora-v2-bascule-credit")
    calls = getattr(app.state, "calls", None)
    calls_task = (asyncio.create_task(wiring.save_loop(calls), name="agora-v2-calls")
                  if calls is not None else None)
    try:
        yield
    finally:
        if calls_task is not None:
            calls_task.cancel()
            with contextlib.suppress(asyncio.CancelledError):
                await calls_task
            await wiring.save(calls)
        for t in (task_telemetry, task, task_wakeups, task_secrets, task_filings,
                  task_threadless, task_silent, task_gateways, task_credit):
            if t is not None:
                t.cancel()
                with contextlib.suppress(asyncio.CancelledError):
                    await t
        telemetry.CURRENT.close_journal()
