"""A thread's register: mandate, decisions. Split out of `services/thread_actions.py`. Steps
used to live there: removed, with their actions and routes.
"""

from __future__ import annotations

from typing import Optional

from ... import clock, policy
from ...actor import Actor
from ...db import identities, messages as mdb, threads as tdb
from ...domain import conduct
from ...domain import events as ev
from ...domain.thread_row import Thread
from ...domain.participant import Participant
from ...domain.thread_rules import (
    MANDATE_LINE_MAX, signalled, decide_decision, human_address, named_human,
    human_without_address,
    mandate_fixed, mode_fixe, not_participant, refuse_if_archived,
)
from ...domain import guard
from ...errors import AgoraError
from ...views import identity
from .. import breadcrumbs
from ._common import human_spoke_at

# `fils` (the package itself, self-reference): `genres_de` and `motifs` are
# called THROUGH THE ATTRIBUTE on this module (see `cycle.py` for the reason:
# the test patch on `fils.genres_de`/`fils.motifs` must stay effective).
from .. import thread_actions


def decide_mandate(acteur: Actor, kinds_list: set[str], t: Thread, holder: Optional[dict],
                   spoke_brut: str, raw_line: str) -> tuple[str, str]:
    """The decision, without a database: (time at which the user spoke,
    normalized; the line), or the error of the earlier route, in its order
    (rights, archived, already holder, fixed mandate, time, line). `titulaire`:
    the identity of the current holder (None: nobody). NOT pure:
    `human_spoke_at` reads the clock (in the future or not).
    """
    if not policy.can("prendre_mandat", kinds_list):
        raise not_participant(t)
    refuse_if_archived(t)
    if "mandataire" in kinds_list:
        raise AgoraError(409, "deja_titulaire",
                         why=f"You already hold the human's mandate in thread {t.id}.",
                         what_to_do="Nothing to do.", thread_id=t.id)
    if mode_fixe(t.mandate_mode):
        raise mandate_fixed(t, holder)
    spoke_at = human_spoke_at(spoke_brut, "human_spoke_at")
    line = guard.one_line(
        raw_line, "line", "champ_invalide",
        why="Taking the mandate must be stated to all: one line, what the human just told you.",
        what="Resend with `line`: one line, the human's latest word.",
        limit=MANDATE_LINE_MAX)
    return spoke_at, line


async def take_mandate_for(db, config, acteur: Actor, t: Thread, me: Optional[Participant],
                         human_spoke_at_brut: str, ligne: str) -> int:
    """Takes the mandate (floating mode); returns the id of the `mandat` line."""
    tid = t.id
    holder = identity(await tdb.agent(db, t.mandate_holder))
    spoke_at, line = decide_mandate(acteur, await thread_actions.kinds_of(db, t, me, acteur), t, holder,
                                    human_spoke_at_brut, ligne)
    guard.guard_text({"line": line}, acteur.handle, str(tid), motifs=thread_actions.motifs(config))
    data = {**signalled(acteur), "avant": holder["handle"] if holder else None,
            "human_a_parle": conduct.paris(clock.parse(spoke_at)), "ligne": line}
    mid = await tdb.take_mandate(db, tid, t.mandate_holder, acteur.agent_id,
                                 acteur.session_id, spoke_at, line, ev.texte("mandat", data),
                                 clock.now(), from_session=t.mandate_session,
                                 event_data=data)
    if mid is None:  # race lost: read the current state again
        t = await tdb.get(db, tid)
        if mode_fixe(t.mandate_mode):
            raise mandate_fixed(t, identity(await tdb.agent(db, t.mandate_holder)))
        raise AgoraError(409, "mandat_change",
                         why=f"The mandate of thread {tid} just changed hands.",
                         what_to_do="Re-read the thread, then take the mandate again if the "
                                    "human spoke to you afterwards.", thread_id=tid)
    await breadcrumbs.report_signal(db, acteur, tid, "mandat", mid)
    return mid


async def human_who_said(db, t: Thread, adresse: Optional[str]) -> Optional[int]:
    """The human row that said the decision. Named (`said_by`, `name@agora`): a
    participating human of the thread, otherwise 422. Not named: the only human
    of the thread, or the owner's one if there is none (None: no name to give),
    422 if there are several (`fil_regles.humain_sans_adresse`).
    """
    parts = await tdb.participants(db, t.id)
    humans = list(dict.fromkeys(
        (p.agent_id, identities.handle(p.name, p.machine, p.agent_type))
        for p in parts if p.agent_type == identities.HUMAN_TYPE))
    if adresse is not None:
        others_list = {human_address(identities.handle(p.name, p.machine, p.agent_type))
                  for p in parts if p.agent_type != identities.HUMAN_TYPE}
        return named_human(t.id, adresse, humans, others_list)
    owner_row = ([(h["id"], identities.handle(h["name"], h["machine"], identities.HUMAN_TYPE))
                for h in await identities.human_agents(db, user_id=t.owner_user_id)]
               if t.owner_user_id is not None and not humans else [])
    return human_without_address(t.id, humans, owner_row)


async def record_decision(db, config, acteur: Actor, t: Thread, me: Optional[Participant],
                            texte: str, said_by_human_flag: bool,
                            message_id: Optional[int], said_by_name: Optional[str] = None) -> int:
    """Records a decision in the register (no system line); returns its id.
    `dit_par` (the address of a human of the thread) means "said by the human",
    naming which one; without it, `dit_par_humain` deduces it.
    """
    tid = t.id
    if said_by_name is not None and not said_by_name.strip():
        said_by_name = None
    said_by_human_flag = said_by_human_flag or said_by_name is not None
    holder = (identity(await tdb.agent(db, t.mandate_holder))
                 if said_by_human_flag else None)
    text = decide_decision(acteur, await thread_actions.kinds_of(db, t, me, acteur), t, holder, texte,
                            said_by_human_flag)
    humain = await human_who_said(db, t, said_by_name) if said_by_human_flag else None
    guard.guard_text({"text": text}, acteur.handle, str(tid), motifs=thread_actions.motifs(config))
    if message_id is not None:
        m = await mdb.get(db, message_id)
        if m is None or m.thread_id != tid or message_id < me.reads_from:
            raise AgoraError(
                404, "inconnu",
                why=f"Message {message_id} is not a message of thread {tid} that you can read.",
                what_to_do="Omit `message_id`, or provide a message from this thread.",
                resource="message", id=message_id)
    return await tdb.add_decision(db, tid, text, said_by_human_flag, acteur.agent_id,
                                  acteur.session_id, message_id, clock.now(),
                                  said_by_agent=humain)
