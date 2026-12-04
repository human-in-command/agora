"""The directory of threads for an agent session, and the request to the
creator to be let in.

An agent only reads the threads it takes part in. To find a thread it is not
in, it consults the **directory**: the threads its owner sees, and nothing
more (glossary rule 8: never more rights than the owner;
`domain/thread_scope.voit`, rule 12 included). A thread outside that scope is not
listed, and stays a 404 everywhere else.

For each thread, the directory only gives **metadata** (`CHAMPS`): number,
subject, goal, state, scope, participants, creator, last activity. Never the
content: no message, no excerpt, no counter, no open request. Being listed
neither makes anyone read, receive nor wake up.

`entree` says what the session can do with a thread: already be in it, get in
on its own (`libre`: an open personal thread within its scope), ask to get in
(the scope would admit it: `domain/thread_scope.admis`), or nothing by itself (a
team thread: only through an availability, rule 4).

The join request goes to the thread's **creator**, who invites or not
(`destinataire_demande`): their session through the breadcrumb trail (its
latest heir after a relaunch; the whole agent if it is closed), or the "For
You" card if it is a human (`demandes_a_montrer`). Other participants are not
notified.

Pure functions: no database, no network.
"""

from __future__ import annotations

from dataclasses import dataclass
from datetime import datetime, timedelta
from typing import Iterable, Optional

from . import thread_scope as dp

# `entree`: what the session can do with the thread.
IN_THE_THREAD, ASK, AVAILABILITY_SETUP = "participant", "demander", "mise_a_disposition"
FREE = "libre"   # an open thread is joined on one's own (`agora rejoindre`)

# The channel of the join request.
BREADCRUMBS, FOR_YOU = "ariane", "pour_toi"


def participe(lignes: Iterable[tuple], agent_id: int, session_id: Optional[int]) -> bool:
    """Does the session take part? `lignes`: the (agent, session) pairs of
    the thread; a row at agent level (session None) covers its sessions."""
    return any(to == agent_id and (s is None or s == session_id) for to, s in lignes)


def entree(p: dp.Scope, m: dp.Member, participates_: bool, free: bool = False) -> str:
    """`libre`: the thread is open (`domain/access`); it only counts for a
    personal thread that the scope opens to the session."""
    if participates_:
        return IN_THE_THREAD
    if not dp.admitted(p, m):
        return AVAILABILITY_SETUP
    return FREE if free and p.scope == dp.PERSONAL else ASK


def participant_seen(identite: dict, role: Optional[str]) -> dict:
    """A participant in the directory: its identity (already masked if it
    belongs to someone else) and its role in the thread, with no speaking
    volume or presence."""
    guard = ("handle", "name", "machine", "agent_type", "repo", "session_id",
             "session_code", "session_role", "externe")
    return {**{k: identite[k] for k in guard if k in identite}, "role": role}


def line(*, id: int, subject: Optional[str], goal: Optional[str], state: str,
          palier: Optional[str], portee: dict, participants: list,
          created_by: Optional[dict], last_activity_at: Optional[str], entree: str) -> dict:
    """A directory row: `CHAMPS`, nothing else. `portee`: the shape of
    `domain/thread_scope.vue` (`scope`, `team`, `team_visibility`)."""
    return {"id": id, "subject": subject, "goal": goal, "state": state, "palier": palier,
            "scope": portee.get("scope"), "team": portee.get("team"),
            "team_visibility": portee.get("team_visibility"),
            "participants": participants, "created_by": created_by,
            "last_activity_at": last_activity_at, "entree": entree}


@dataclass(frozen=True)
class Recipient:
    """Who receives the request: `canal` ARIANE (breadcrumb: the agent, and
    its session or None for the whole agent) or POUR_TOI ("For You";
    `agent_id`: the creator's human row, whose user reads that screen)."""
    canal: str
    agent_id: int
    session_id: Optional[int] = None


def recipient_request(*, creator_agent: Optional[int], creator_human: bool,
                         heir_session: Optional[int],
                         session_close: bool) -> Optional[Recipient]:
    """Who the join request goes to: the thread's creator, and nobody else.
    `session_heritiere`: the creating session (or the one that succeeded it
    after a relaunch), None for a creator at agent level; `session_close`: it
    has ended. None: the thread has no known creator."""
    if creator_agent is None:
        return None
    if creator_human:
        return Recipient(FOR_YOU, creator_agent)
    if heir_session is None or session_close:
        return Recipient(BREADCRUMBS, creator_agent)
    return Recipient(BREADCRUMBS, creator_agent, heir_session)


def requests_to_show(rows: Iterable[dict], now: datetime, window_h: float) -> list[dict]:
    """The join requests that "For You" shows the human creator: the latest of
    each session in each thread, as long as the session has not got in
    (`participe`), has not ended (`close`: nobody to invite), the thread is not
    archived (`archive`) and the request is less than `fenetre_h` hours old
    (`created_at`, datetime); oldest first. A request has no state: inviting
    makes it disappear, doing nothing lets it expire."""
    last: dict[tuple, dict] = {}
    for r in rows:
        k = (r["thread_id"], r["session_id"])
        if k not in last or (r["created_at"], r["id"]) > (last[k]["created_at"],
                                                                last[k]["id"]):
            last[k] = r
    limiter = now - timedelta(hours=window_h)
    guard = [r for r in last.values()
             if not r["participe"] and not r["close"] and not r["archive"]
             and r["created_at"] >= limiter]
    return sorted(guard, key=lambda r: (r["created_at"], r["id"]))


def ignorable_request(r: dict, human_ids: Iterable[int]) -> bool:
    """Who can ignore or refuse a join request from "For You": the thread's
    creator (`createur`) or a human co-participant of the thread
    (`humain_participe`), through one of their human rows (`humains`)."""
    hs = set(human_ids)
    if not hs:
        return False
    if r.get("createur") is not None and r["createur"] in hs:
        return True
    return bool(r.get("humain_participe"))
