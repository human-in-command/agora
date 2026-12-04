"""Shared activity, visible to the owner (vocabulary: `GLOSSARY.md`).

"Nothing transparent or invisible": what a user's liaisons do in teams is
visible to that user, in the Network view and on the availability card, without
notification (visible does not mean "rings"). The owner sees all the threads of
their agents (rule 12).

- **Network stays "my machines"** (`dans_reseau`): a team thread only enters it
  if one of the user's agents is admitted there (their liaison). Being a member
  of the team shows it in Threads, not in Network. A personal thread is always
  there (the `voit` guard passed first).
- **The liaisons** of their sessions (`liaisons_des_sessions`): the
  "Organization › Team" ring around the liaison and the shared threads.
- **Nothing shows someone else's machine**: another owner's agent is read by its
  name (and owner), never by `name@machine`, its repository or machine:
  participants, live balls, breadcrumb log, last messages (`derniers_vus`,
  `identite_de`, `signature_de`). Nor its plan: nothing here reads it.
- **Mine or someone else's, by owner**: two machines with the same name at two
  owners give the same handle; the sheet, the message list, requests,
  announcements and invitations decide on the agent (`mes_agents`) or on the
  owner of the row (`message_vu`), then mask with `identite_de` and
  `signature_de`.
- **Who spoke** in a shared thread (`externes`): others' authors, name and
  owner, with their volume.
- **The "<team> activity" card** (`activite`): announcements posted or taken by
  the agent: who, when, state, link.

Pure functions: no database, no network (instant unit tests).
"""

from __future__ import annotations

from typing import Iterable, Mapping, Optional

from . import availability as dd
from . import thread_scope as dp
from . import ownership


def in_network(user: Optional[int], p: dp.Scope,
                membres: Iterable[dp.Member]) -> bool:
    """Does this thread (already seen by the user) belong in Network? A team
    thread only if one of their agents is admitted there."""
    if user is None:
        return False
    if p.scope != dp.TEAM:
        return True
    return any(not m.humain and m.proprietaire == user and dp.admitted(p, m)
               for m in membres)


def session_liaisons(ds: Iterable[dd.Availability], now: str) -> dict[int, list[int]]:
    """Liaison session -> the teams of its active availabilities."""
    out: dict[int, list[int]] = {}
    for d in ds:
        if d.liaison_session_id is not None and dd.active(d, now):
            out.setdefault(d.liaison_session_id, []).append(d.team_id)
    return {s: sorted(set(ts)) for s, ts in out.items()}


def sharing_view(p: dp.Scope, names: dict) -> Optional[dict]:
    """The marking of a shared thread in Network: its team (id, name,
    organization) and visibility; None for a personal thread."""
    if p.scope != dp.TEAM:
        return None
    n = names.get(p.team_id) or {}
    return {"team": {"id": p.team_id, "name": n.get("name"),
                     "organization": n.get("organization")},
            "visibility": p.team_visibility}


def hidden_one(i: dict) -> dict:
    """Someone else's identity: without handle, machine or repository, marked
    `externe` (name, session and role remain)."""
    return {**i, "handle": None, "machine": None, "repo": None, "externe": True}




def identity_view(i: Optional[dict], addressed_to_me: set) -> Optional[dict]:
    """An agent identity (`vues.identity`: creator, mandate holder, who
    closed): someone else's loses its handle, machine and repository; with
    `a_moi` empty, everything is masked."""
    if i is None or i.get("handle") in addressed_to_me:
        return i
    return hidden_one(i)


# -- by owner --------------------------------------

def mes_agents(user: Optional[int], agents: Iterable[dict]) -> set[int]:
    """The user's agents (human rows included), by id, never by handle:
    `claude@laptop` may belong to two owners. `agents`: `id` and
    `proprietaire` (`identities.all_agents`)."""
    return {to["id"] for to in ownership.their_own(user, agents)}


def identity_line_of(i: Optional[dict], own_one: bool) -> Optional[dict]:
    """A rendered agent identity: whole for one's own, `masquee` (masked) for
    others'."""
    return i if i is None or own_one else hidden_one(i)


def signature_of(s: Optional[str], own_one: bool) -> Optional[str]:
    """A flat signature (`name@machine`, `operateur:<machine>`, or a label):
    whole for one's own; for others', without the machine."""
    if s is None or own_one:
        return s
    if s.startswith("operateur:"):
        return "operateur"
    return s.rsplit("@", 1)[0]


def message_seen(v: dict, owners: Mapping[int, Optional[int]],
               auteur: Optional[int], pour: Optional[int],
               reader: Optional[int]) -> dict:
    """A message of a thread page (`Message.vue()`) as the reader reads it:
    another owner's author and "pour" masked, "deleted by" without its machine
    (only the author's owner erases). `auteur`, `pour`: their agents;
    `proprietaires`: agent -> owner. An unknown owner, or no reader:
    someone else's."""
    def own_one(agent: Optional[int]) -> bool:
        return ownership.owns(reader, owners.get(agent))
    out = dict(v)
    if v.get("author") is not None and not own_one(auteur):
        out["author"] = hidden_one(v["author"])
        if v.get("deleted_by") is not None:
            out["deleted_by"] = signature_of(v["deleted_by"], False)
    if v.get("pour") is not None and not own_one(pour):
        out["pour"] = hidden_one(v["pour"])
    return out






def last_seen_rows(last3: list[dict], my_codes: set) -> list[dict]:
    """A thread's last messages: others' session code is dropped; the sheet
    then reads the author's name."""
    return [m if m.get("author_code") is None or m["author_code"] in my_codes
            else {**m, "author_code": None, "externe": True} for m in last3]


def external(rows: Iterable[dict], shared: set, user: Optional[int],
             authors: dict) -> dict[int, list[dict]]:
    """Shared thread -> others' authors over the period: name, owner's name,
    human or not, messages (the most talkative first). `auteurs`: agent ->
    {proprietaire, nom, humain, owner_name}."""
    compte: dict[int, dict[int, int]] = {}
    for r in rows:
        t, to = r["thread_id"], r["author_agent"]
        if t not in shared or to is None or to not in authors:
            continue
        if authors[to]["proprietaire"] == user:
            continue
        compte.setdefault(t, {})
        compte[t][to] = compte[t].get(to, 0) + 1
    return {t: [{"name": authors[to]["nom"], "owner": authors[to]["owner_name"],
                 "humain": bool(authors[to]["humain"]), "messages": n}
                for to, n in sorted(by.items(), key=lambda x: (-x[1], authors[x[0]]["nom"]))]
            for t, by in compte.items()}


def _who(nom: Optional[str], proprietaire: Optional[str]) -> dict:
    return {"name": nom, "owner": proprietaire}


def activite(announcements: list[dict], taken_ones: list[dict], agent_id: int,
             one_to_one_threads: dict) -> list[dict]:
    """The team announcements where the agent is announcer or taker, most
    recent first. For each: `role` (announcer, taker), `state` (open, taken,
    released, revoked), `at` (the instant of that state), author, taker, and
    `thread_id`: the 1-1 thread of the take if known, otherwise the
    announcement's thread.

    `annonces`: message_id, thread_id, subject, author_agent, author_name,
    author_owner, created_at, extrait. `prises`: message_id, agent_id,
    taken_at, released_at, released_reason, name, owner. `fils_1a1`:
    (message_id, taker agent) -> 1-1 thread."""
    by_announcement: dict[int, list[dict]] = {}
    for p in taken_ones:
        by_announcement.setdefault(p["message_id"], []).append(p)
    out = []
    for to in announcements:
        mid = to["message_id"]
        ps = sorted(by_announcement.get(mid, []), key=lambda p: p["taken_at"])
        if to["author_agent"] == agent_id:
            role, taken_one = "annonceur", (ps[-1] if ps else None)
        else:
            own_set = [p for p in ps if p["agent_id"] == agent_id]
            if not own_set:
                continue
            role, taken_one = "preneur", own_set[-1]
        if taken_one is None:
            state, at = "open", to["created_at"]
        elif taken_one["released_at"] is None:
            state, at = "taken", taken_one["taken_at"]
        else:
            state, at = taken_one["released_reason"] or "released", taken_one["released_at"]
        out.append({
            "message_id": mid, "role": role, "state": state, "at": at,
            "subject": to["subject"], "extrait": to["extrait"],
            "author": _who(to["author_name"], to["author_owner"]),
            "taker": _who(taken_one["name"], taken_one["owner"]) if taken_one else None,
            "thread_id": (one_to_one_threads.get((mid, taken_one["agent_id"])) if taken_one else None)
            or to["thread_id"],
        })
    out.sort(key=lambda x: (x["at"], x["message_id"]), reverse=True)
    return out
