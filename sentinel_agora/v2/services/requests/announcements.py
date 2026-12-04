"""The announcement and the take: launch an announcement (the request targets the
whole team), take it, give it back, and its `announcement` block in the view of
a request. The rules are pure (`domain/announcements.py`); here we read, decide
through them, write. See `services/demandes/__init__.py` for the overview of
the package.

Two doors for the volunteer: an agent session (`agora prendre`, `agora rendre`:
the liaison listening to the team) and the human through the interface ("I'll
take it", member of the team). No system line on the take: the state is read on
the request ("taken by …"). The take opens the 1-1 thread between the volunteer
and the announcer (`fils.ouvrir_entre_liaisons`), whose invitation notifies the
announcer; the response returns it (`liaison_thread_id`). The take and the
thread are in a single transaction, the thread id kept on the take; a thread
that does not open leaves the announcement up for grabs.
"""

from __future__ import annotations

from typing import Optional

from ... import clock
from ...actor import Actor
from ...db import announcements as adb
from ...db import availability as ddb
from ...db import identities
from ...db import messages as mdb
from ...db import threads as tdb
from ...db.threads import thread_scope as pdb
from ...domain import announcements as da
from ...domain import sharing as dpart
from ...domain import ownership
from ...domain.thread_row import Thread
from ...views import identity
from .. import thread_actions


async def targeted_team(db, t: Thread, acteur: Actor, spec) -> int:
    """`request.announcement`: the thread's team, if the author is the liaison of
    an active availability open for that team.
    """
    ds = await ddb.of_the_session(db, acteur.session_id) if acteur.session_id else []
    return da.decide_announcement(scope=t.scope, team_id=t.team_id, recipients=spec.recipients,
                              question=spec.question, dispositions=ds,
                              session_id=acteur.session_id, now=clock.now(),
                              team_visibility=t.team_visibility)


async def _voluntary(db, acteur: Actor, team_id: int, user_id: Optional[int]) -> da.Voluntary:
    if acteur.is_human:
        return da.Voluntary(agent_id=acteur.agent_id, session_id=None, humain=True,
                             member=team_id in set(await pdb.equipes(db, user_id)),
                             nom=acteur.signataire)
    ds = await ddb.of_the_session(db, acteur.session_id) if acteur.session_id else []
    now = clock.now()
    return da.Voluntary(agent_id=acteur.agent_id, session_id=acteur.session_id, humain=False,
                         teams_listening=da.listening_teams(ds, acteur.session_id, now),
                         opening_teams=da.teams_opening(ds, acteur.session_id, now),
                         nom=acteur.handle)


async def _load(db, message_id: int):
    """(the request, its announcement row, its thread); 404 if it is not an
    announcement, like a nonexistent request.
    """
    m = await mdb.get(db, message_id)
    row = (await adb.announcements(db, [message_id])).get(message_id) if m is not None else None
    if m is None or not m.est_demande or row is None:
        raise da.unknown_one(message_id)
    return m, row, await tdb.get(db, m.thread_id)


def _visible(v: da.Voluntary, team_id: int) -> bool:
    return v.member if v.humain else team_id in (v.teams_listening | v.opening_teams)


async def prendre(db, acteur: Actor, message_id: int,
                  user_id: Optional[int] = None, *, lecteur: Optional[int]) -> dict:
    """Volunteer: the take is unique, the database settles two simultaneous takes
    (the second: 409 `deja_prise`).
    """
    m, row, t = await _load(db, message_id)
    v = await _voluntary(db, acteur, row["team_id"], user_id)
    a = da.Announcement(message_id=message_id, team_id=row["team_id"], author_agent=m.author_agent,
                   fil_state=t.state, supprimee=m.deleted_at is not None,
                   retiree=m.retire_a is not None)
    da.decide_take(a, v, adb.taken_row(row))
    # The take and the 1-1 thread in one transaction. The announcer enters
    # through the heir of the session that wrote the announcement: resumed or
    # relaunched since, it is the one that holds the liaison.
    auteur = (m.author_agent, await identities.heir(db, m.author_session)
              if m.author_session is not None else None)
    ouvrir, invite = await thread_actions.open_between_liaisons(
        db, t, message_id, m.content, auteur, (v.agent_id, v.session_id), humain=v.humain)
    pris, tid = await adb.take_and_open(db, message_id, v.agent_id, v.session_id,
                                            clock.now(), ouvrir)
    if not pris:
        winner = adb.taken_row(await adb.prise_en_cours(db, message_id))
        raise da.already_taken(message_id, winner or da.Claim(0, None, "", "?"), v)
    await invite(tid)
    out = await vue(db, m.thread_id, message_id, v.agent_id, v.session_id, lecteur=lecteur)
    out["liaison_thread_id"] = tid
    return out


async def rendre(db, acteur: Actor, message_id: int, user_id: Optional[int] = None, *,
                 lecteur: Optional[int]) -> dict:
    """The taker gives back their take: the announcement is "up for grabs" again."""
    m, row, _ = await _load(db, message_id)
    v = await _voluntary(db, acteur, row["team_id"], user_id)
    p = adb.taken_row(row)
    if not da.to_it(p, v) and not _visible(v, row["team_id"]):
        raise da.unknown_one(message_id)
    da.decide_release(message_id, v, p)
    if not await adb.rendre(db, message_id, v.agent_id, v.session_id, clock.now()):
        da.decide_release(message_id, v, adb.taken_row(await adb.prise_en_cours(db, message_id)))
    return await vue(db, m.thread_id, message_id, v.agent_id, v.session_id, lecteur=lecteur)


def block(r: dict, agent_id: Optional[int], session_id: Optional[int],
         humans: frozenset = frozenset(), *, to_self: bool) -> dict:
    """The `announcement` block from a row of `db/announcements.annonces`. `a_soi`:
    does the taker belong to the reader? Someone else's is read by its name
    (displayed name, session), without handle, machine or repository.
    """
    p = adb.taken_row(r)
    qui = None
    if p is not None:
        qui = dpart.identity_line_of(
            identity(r, r["session_id"], r.get("session_code"), r.get("session_role")), to_self)
        qui["display_name"] = r.get("display_name")
    return da.vue({"id": r["team_id"], "name": r["team_name"]}, p, qui, agent_id, session_id,
                  humans)


async def blocks(db, message_ids: list[int], agent_id: Optional[int],
                session_id: Optional[int], humans: frozenset = frozenset(), *,
                lecteur: Optional[int]) -> dict[int, dict]:
    """Message -> `announcement` block, for the announcements among these
    messages. `humains`: the human rows of the interface reader (`mine`);
    `lecteur`: the user on whose behalf we read.
    """
    rows = await adb.announcements(db, message_ids)
    qui = await pdb.authors(db, [r["agent_id"] for r in rows.values()])
    return {mid: block(r, agent_id, session_id, humans, to_self=ownership.owns(
                lecteur, (qui.get(r["agent_id"]) or (None, None))[0]))
            for mid, r in rows.items()}


async def vue(db, thread_id: int, message_id: int, agent_id: Optional[int],
              session_id: Optional[int], *, lecteur: Optional[int]) -> dict:
    """The response of a take or a give-back: the request, its thread, the state."""
    humans = frozenset({agent_id}) if session_id is None and agent_id is not None else frozenset()
    b = (await blocks(db, [message_id], agent_id, session_id, humans,
                     lecteur=lecteur))[message_id]
    return {"request_id": message_id, "thread_id": thread_id, "announcement": b}
