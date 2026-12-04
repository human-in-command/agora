"""Scheduled wake-ups of a thread (the user's decision).

A wake-up is a THREAD MESSAGE written by Agora at the stated time: a system
line (event `reveil`, author "Agora") with no action causing it (`caused_by_*`
NULL), hence delivered to ALL participants like any line, including the session
that set it (it is only excluded from the SET line, which is its own action). A
session whose conversation is dead is relaunched by the connector, as for any
message.

- `poser`: a participating session of an open thread (`agora reveil`);
- `lister` (`agora reveils`, thread sheet) and `vue`;
- `retirer`: the session that set it or any other participant (it wakes them
  all: anyone may stop it, the line says who), and the human from the
  interface;
- `passer`: one pass of the loop: every due wake-up rings (thread line,
  "delivered to N sessions": the listening sessions in whose inbox the line is
  put) or stops (closed or archived thread, nobody left to deliver to), a
  single catch-up occurrence after a service stop;
- `arreter_du_fil`: closing a thread stops its wake-ups (called by
  `fils.fermer`);
- `boucle`: every 60 s, in the application lifecycle, next to the sweeper
  (`sweeper.lifespan`). A first pass at startup.

What was "effectively dropped" is read afterwards (`recus`): the sessions whose
thread receipt has passed the line.
"""

from __future__ import annotations

import asyncio
import logging
from datetime import datetime
from typing import Optional

from .. import clock
from ..actor import Actor
from ..db import identities
from ..db import wakeups as rdb
from ..db.threads import thread_scope as pdb
from ..domain import events as ev
from ..domain import guard
from ..domain import wakeups as dr
from ..domain.thread_row import Thread
from ..domain.thread_rules import (motifs, not_participant, who_signs, refuse_if_archived,
                                 without_machine)
from ..domain.sharing import signature_of
from ..domain.participant import Participant
from ..errors import AgoraError

logger = logging.getLogger("agora.v2.reveils")

INTERVAL_S = 60  # the loop cadence: the granularity of deadlines


def _dt(v: Optional[str]) -> Optional[datetime]:
    return clock.parse(v) if v else None


def vue(r: dict, my: set, now: Optional[datetime] = None) -> dict:
    """A returned wake-up (thread sheet, `agora reveils`, API): its dates in UTC
    and, for the eyes, its readable cadence; who set it, in full for oneself,
    without someone else's machine (`domain/partage.signature_de`).
    """
    now = now or clock.now_dt()
    plan = dr.Plan(_dt(r["premier_a"]), r["intervalle_s"], _dt(r["fin_a"]),
                   dr.days_of_csv(r.get("jours")))
    return {
        "numero": r["numero"], "thread_id": r["thread_id"], "texte": r["texte"],
        "etat": r["etat"], "premier_a": r["premier_a"], "intervalle_s": r["intervalle_s"],
        "fin_a": r["fin_a"], "prochain_a": r["prochain_a"], "fois": r["fois"],
        "fois_max": dr.max_count(plan.premier, plan.intervalle_s, plan.fin, plan.jours),
        "jours": list(plan.jours) if plan.jours else None,
        "dernier_a": r["dernier_a"], "dernier_livre_a": r["dernier_livre_a"],
        "pose_par": signature_of(identities.handle(r["pose_par_nom"], r["pose_par_machine"],
                                                   r.get("pose_par_type")),
                                 r["pose_par_agent"] in my),
        "pose_par_session": r["pose_par_code"], "pose_le": r["pose_le"],
        "fin_raison": r["fin_raison"], "fini_le": r["fini_le"],
        "cadence": dr.cadence_view(plan, now, _dt(r["prochain_a"])),
        "fin": dr.readable_end(r["etat"], r["fin_raison"]),
        "fini": dr.quand(_dt(r["fini_le"]), now) if r["fini_le"] else None,
        "prochain": dr.quand(_dt(r["prochain_a"]), now) if r["prochain_a"] else None,
    }


async def list_all(db, t: Thread, my: set, tous: bool = False) -> list[dict]:
    now = clock.now_dt()
    return [vue(r, my, now) for r in await rdb.of_thread(db, t.id, tous)]


async def prochains(db, tids: list[int]) -> dict[int, dict]:
    """The next active wake-up of each thread of a page, as a light read ({a,
    texte}): the thread list and "For You" only show the date, the clock and
    the badge; the thread sheet stays the only full view.
    """
    return await rdb.next_of_threads(db, tids)


async def finished_ones(db, t: Thread, my: set) -> list[dict]:
    """The wake-ups finished, removed or stopped in the last 24 h."""
    now = clock.now_dt()
    return [vue(r, my, now)
            for r in await rdb.recently_terminated(db, t.id, dr.since_termines(now))]


def planifier(body: dict, now_dt: datetime) -> dr.Plan:
    """The plan of a set or preview body (`PoseBody`, `ApercuBody`): a single
    reading of the words, for setting and for preview.
    """
    return dr.planifier(now_dt, dans=body.get("dans"), a=body.get("a"), le=body.get("le"),
                        toutes=body.get("toutes"), jusqu_a=body.get("jusqu_a"),
                        chaque=body.get("chaque"), fois=body.get("fois"))


def preview(body: dict, now_dt: Optional[datetime] = None) -> dict:
    """What this body would set, writing nothing: same refusals as setting (422
    `champ_invalide`, field named).
    """
    return dr.preview(planifier(body, now_dt or clock.now_dt()), now_dt or clock.now_dt())


def refusal_set(caller_actor: Actor, t: Thread, me: Optional[Participant]) -> None:
    """Who may set a wake-up in `t` (the interface human too, in any thread they
    see, as for removal): a participating session, or the user's human row;
    never the operator alone (no identity to attach it to). The thread must be
    open.
    """
    if caller_actor.is_agent:
        if caller_actor.session_id is None:
            raise AgoraError(403, "reserve_aux_sessions",
                             why="A wake-up must be set by a participating session of the thread.",
                             what_to_do="agora wake <thread> <text> --in 30m from the session.")
        if me is None:
            raise not_participant(t)
    elif not caller_actor.is_human:
        raise AgoraError(403, "reserve_aux_sessions",
                         why="A wake-up must be set by a participating session of the thread, or by "
                             "the human from the interface.",
                         what_to_do="agora wake <thread> <text> --in 30m from the session.")
    refuse_if_archived(t)
    if not t.is_ouvert:
        raise AgoraError(409, "fil_ferme", why=f"Thread {t.id} is closed: a wake-up would "
                         "ring for nobody.",
                         what_to_do=f"Reopen it first (agora reopen {t.id} <reason>).",
                         thread_id=t.id)


async def poser(db, config, caller_actor: Actor, t: Thread, me: Optional[Participant],
                body: dict) -> dict:
    """Sets a wake-up in thread `t` on behalf of a participating session or the
    interface human (`refus_pose`). `corps`: `texte`, and `dans` | `a` | `le`,
    `toutes`, `jusqu_a` (the words of the command, parsed here:
    `domain/reveils.planifier`). Returns the wake-up view, the set line and
    `ligne`, the sentence to display.
    """
    refusal_set(caller_actor, t, me)
    texte = dr.validate_body(body.get("texte"), config.messages.content_max)
    guard.guard_text({"texte": texte}, caller_actor.handle, str(t.id), motifs=motifs(config))
    now_dt = clock.now_dt()
    plan = planifier(body, now_dt)
    cadence = dr.cadence(plan, now_dt)
    qui = who_signs(caller_actor, t)

    def body_fn(numero: int) -> tuple[str, dict]:
        data = {"quoi": "pose", "n": numero, "texte": texte, "qui": qui, "cadence": cadence}
        return ev.texte("reveil", data), data

    now = clock.format_dt(now_dt)
    numero, mid = await rdb.poser(db, t.id, texte, clock.format_dt(plan.premier),
                                  plan.intervalle_s, clock.format_dt(plan.fin),
                                  caller_actor.agent_id, caller_actor.session_id, now, body_fn,
                                  dr.days_csv(plan.jours))
    r = await rdb.one(db, t.id, numero)
    return {"reveil": vue(r, {caller_actor.agent_id}, now_dt), "system_message_id": mid,
            "ligne": f"réveil {numero} posé dans le fil {t.id} : {cadence}"}


async def retirer(db, caller_actor: Actor, t: Thread, me: Optional[Participant], numero: int) -> dict:
    """Removes wake-up `numero` of the thread: a participating session (the one
    that set it or another: it wakes them all), or the human through the
    interface (human or operator `acteur`, thread read right checked by the
    route). The line says who; the removing session does not receive it.
    """
    if caller_actor.is_agent and me is None:
        raise not_participant(t)
    r = await rdb.one(db, t.id, numero)
    if r is None:
        raise AgoraError(404, "inconnu", why=f"No wake-up {numero} in thread {t.id}.",
                         what_to_do=f"List them: agora wakes {t.id}.", thread_id=t.id,
                         numero=numero)
    if r["etat"] != "actif":
        raise AgoraError(409, "reveil_termine",
                         why=f"Wake-up {numero} of thread {t.id} is no longer active "
                             f"({r['etat']}, {r['fin_raison']}).",
                         what_to_do="Nothing to remove.", thread_id=t.id, numero=numero)
    qui = who_signs(caller_actor, t) or "l'opérateur"
    by = qui + (" (par l'interface)" if not caller_actor.is_agent else "")
    data = {"quoi": "arret", "n": numero, "raison": f"retiré par {by}", "cause": "retire"}
    mid = await rdb.stop_all(db, r["id"], "retire", "retire", ev.texte("reveil", data), data,
                            clock.now(), caused_by_agent=caller_actor.agent_id,
                            caused_by_session=caller_actor.session_id)
    if mid is None:  # stopped or finished meanwhile (the loop)
        raise AgoraError(409, "reveil_termine", why=f"Wake-up {numero} just stopped.",
                         what_to_do="Nothing to remove.", thread_id=t.id, numero=numero)
    return {"thread_id": t.id, "numero": numero, "retire": True,
            "system_message_id": mid or None}


async def _arreter(db, r: dict, raison: str, now: str,
                   caller_actor: Optional[Actor] = None) -> Optional[int]:
    data = {"quoi": "arret", "n": r["numero"], "raison": dr.REASONS[raison], "cause": raison}
    return await rdb.stop_all(db, r["id"], "arrete", raison, ev.texte("reveil", data), data, now,
                             caused_by_agent=caller_actor.agent_id if caller_actor else None,
                             caused_by_session=caller_actor.session_id if caller_actor else None)


async def stop_of_thread(db, thread_id: int, raison: str = "fil_ferme",
                         caller_actor: Optional[Actor] = None) -> list[int]:
    """The active wake-ups of the thread stopped (closing: the line is caused by
    whoever closes, like the closing line). Returns the stopped numbers.
    """
    now = clock.now()
    out = []
    for r in await rdb.of_thread(db, thread_id):
        if await _arreter(db, r, raison, now, caller_actor) is not None:
            out.append(r["numero"])
    return out


async def recipients(db, thread_id: int) -> tuple[list[dict], list[dict]]:
    """(all, listening): the open agent sessions whose inbox receives a thread
    line (out-of-scope ones removed, `db/delivery/inbox.hors_portee`), and
    among them those where it will be dropped: push not suspended.
    """
    toutes = []
    for d in await rdb.recipients(db, thread_id, identities.HUMAN_TYPE):
        if thread_id in await pdb.refused_threads(db, d["agent_id"], [thread_id], d["session_id"]):
            continue
        toutes.append(d)
    ecoute = [d for d in toutes if d["push_paused_at"] is None]
    return toutes, ecoute


async def jouer(db, r: dict, now_dt: datetime) -> Optional[str]:
    """The due wake-up `r` (its `rdb.dus` row): rings or stops. Returns what
    happened (`occurrence`, `arret`), or None (race lost).
    """
    now = clock.format_dt(now_dt)
    toutes, ecoute = await recipients(db, r["thread_id"])
    raison = dr.shutdown_of(r["etat_fil"], len(toutes))
    if raison is not None:
        return "arret" if await _arreter(db, r, raison, now) is not None else None
    expected_at = _dt(r["prochain_a"])
    prochain = dr.following(_dt(r["premier_a"]), r["intervalle_s"], _dt(r["fin_a"]), now_dt,
                           dr.days_of_csv(r.get("jours")))
    # Who set it, named as in any thread line (without machine in a team
    # thread, `domain/thread_rules.nom_dans`).
    qui = identities.handle(r["pose_par_nom"], r["pose_par_machine"], r.get("pose_par_type"))
    if r["scope_fil"] == "team":
        qui = without_machine(qui)
    data = {"quoi": "occurrence", "n": r["numero"], "texte": r["texte"], "qui": qui,
            "livre_a": len(ecoute), "prochain": dr.quand(prochain, now_dt) if prochain else None,
            "retard": dr.readable_delay(expected_at, now_dt)}
    mid = await rdb.jouer(db, r["id"], r["prochain_a"], ev.texte("reveil", data), data,
                          clock.format_dt(prochain) if prochain else None, len(ecoute), now)
    return "occurrence" if mid is not None else None


async def skip(db, now_dt: Optional[datetime] = None) -> dict:
    """One pass of the loop: the wake-ups left active on a thread that no longer
    is stop, then each due wake-up rings or stops. Returns the counts; an error
    on one wake-up is logged, the others go on.
    """
    now_dt = now_dt or clock.now_dt()
    now = clock.format_dt(now_dt)
    comptes = {"occurrence": 0, "arret": 0}
    for r in await rdb.on_closed_threads(db):
        raison = dr.shutdown_of(r["etat_fil"], 1)
        if raison and await _arreter(db, r, raison, now) is not None:
            comptes["arret"] += 1
    for r in await rdb.dus(db, now):
        try:
            done_flag = await jouer(db, r, now_dt)
        except asyncio.CancelledError:
            raise
        except Exception:  # noqa: BLE001 — a faulty wake-up does not stop the others
            logger.exception("reveils : reveil %s du fil %s en echec", r["numero"], r["thread_id"])
            continue
        if done_flag:
            comptes[done_flag] += 1
    return comptes


async def boucle(db, intervalle_s: float = INTERVAL_S, *,
                 delai_initial_s: float = 0.0) -> None:
    """Every `intervalle_s` seconds, one pass; the first right away by default
    (the service may have been stopped during a deadline: it is played once,
    late, and says so). An error in one pass is logged, not fatal.
    """
    from ._loop import periodic_loop

    async def _not() -> None:
        c = await skip(db)
        if c["occurrence"] or c["arret"]:
            logger.info("reveils : %d occurrence(s), %d arret(s)", c["occurrence"], c["arret"])

    await periodic_loop(_not, intervalle_s, log=logger, nom="reveils",
                            delai_initial_s=delai_initial_s)
