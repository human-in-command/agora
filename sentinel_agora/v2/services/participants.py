"""The participants of a thread: resolve a reference, target a session, remove.

These functions used to live in `routes/threads.py`, which keeps their names;
the services (`fils.py`) need them without importing a route.

The reference grammar (`name@machine#code|role`) and its error messages
(`resolve_participant_ref`, `SessionRefused`, on which `db/threads.py`
depended) live here: it reads the database (open sessions, code of a session),
it is not a pure function of `domain/`, but it is not a simple SQL query
either: a service action.

The resolved target (`resolve`, `resolve_participant_ref`, `to_session`,
`in_thread`…) used to circulate as a hand-recomposed `dict` on each read (29
occurrences): `domain.identity.Cible` now carries it, read by attributes;
`identity(x)["handle"]` (11 calls in services/) becomes `x.handle` or
`x.reference` (handle followed by `#code`).
"""

from __future__ import annotations

from dataclasses import replace
from typing import Optional

from ..db import identities
from ..db import threads as tdb
from ..db.threads import thread_scope as pdb
from ..domain import thread_scope as dp
from ..domain.declaration import find_role_holder
from ..domain.thread_row import Thread
from ..domain.thread_rules import without_machine
from ..domain.ownership import owns
from ..domain.identity import Target
from ..domain.participant import Participant
from ..domain.session import Session
from ..errors import AgoraError


class SessionRefused(Exception):
    """A `#code` or `#role` that does not designate a session of the targeted
    agent: not found, malformed, or the code of another agent's session.
    `sessions`: the open sessions of the targeted agent (`{id, code, role}`),
    so the error says which ones exist. `neutre`, the same refusal without any
    detail (neither sessions nor another agent's handle); `detaille`, whether
    the targeted agent is the caller's (`domain/thread_scope.detaille`): otherwise
    only `neutre` goes out.
    """

    def __init__(self, agent: Optional[Target], code: str, why: str,
                sessions: Optional[list] = None, neutre: Optional[str] = None,
                detailed: bool = False):
        super().__init__(code)
        self.agent, self.code, self.why = agent, code, why
        self.sessions = sessions or []
        self.neutre = neutre if neutre is not None else (
            f"aucune session de l'agent vise ne porte le code ou le role « {code} ».")
        self.detailed = detailed


def _sessions_line(sessions: list) -> str:
    """"dalor (backlog), zuxoz (no role)": the open sessions of an agent
    (`Session`) as a resolution error lists them.
    """
    if not sessions:
        return "il n'a aucune session ouverte"
    return "sessions ouvertes : " + ", ".join(
        f"{x.code} ({x.role or 'sans role'})" for x in sessions)


async def resolve_participant_ref(db, ref: str, *, portee: Optional[dp.Scope],
                                  caller: Optional[int] = None,
                                  own_ones: frozenset = frozenset()) -> list[Target]:
    """Designate a participant: `agent@machine#X`, `name#X` (session level) or
    `agent@machine` / `name` (agent level, historical behavior). X is the
    session code (closed sessions included: a removal also targets a closed
    session) OR the role of an OPEN session of the agent: its usual name,
    compared ignoring case and accents (`identities.normaliser_role`). The code
    is tried first. Returns the agent's candidates, each augmented with
    `session_id` (None: agent level; the id of the designated session: session
    level), `session_code` (the real code, even when designated by its role),
    `session_role` and, for a designated session, `session_ended` (NULL if it
    is open). Only the agents `portee` admits are candidates
    (`domain/thread_scope.designable`): another user's agent is unknown, before any
    read of its sessions; `appelant` (the user on whose behalf we resolve) says
    whether an error may detail the targeted agent (`domain/thread_scope.detaille`).
    `propres`, the caller's agents that participate in the thread (a removal
    designates them even if orphaned). Unknown or ambiguous agent: returned as
    is (0 or several candidates with `session_id` None), for the route to say.
    Raises `SessionRefused` if X does not designate a session of the targeted
    agent, with its open sessions.
    """
    r = (ref or "").strip()
    base, _, code = r.partition("#")
    base, code = base.strip(), code.strip()
    rows = await tdb.resolve_agent(db, base)
    membres = await pdb.membres(db, [row["agent_id"] for row in rows])
    plain = [Target.from_resolution(row) for row in rows
             if dp.designable(portee, membres.get(row["agent_id"]),
                              row["agent_id"] in own_ones)]
    if not code:
        if "#" in r:  # "x@machine#": split on # but nothing behind
            empty_one = f"`{r}` : le `#` y annonce un code ou un role de session, mais il est vide."
            raise SessionRefused(
                plain[0] if plain else None, "", empty_one, neutre=empty_one)
        return plain
    if len(plain) != 1:  # unknown or ambiguous: the session is not resolved before the agent
        return plain
    who = plain[0]
    detail = dp.detailed(portee, membres.get(who.agent_id), caller)
    # `get_session_by_code` (db/identities) returns the session by its code
    # whatever its agent: it serves both reads of the former code (the session
    # of THIS agent, and, below, the identity of the real holder if the code
    # belongs to another) without an SQL query of this service's own.
    session_row = await identities.get_session_by_code(db, code)
    if session_row is not None and session_row.agent_id == who.agent_id:
        # `session_ended` says whether the designated session is closed: it is
        # up to the route to decide (an invitation refuses it, a removal does
        # not).
        return [replace(who, session_id=session_row.id, session_code=session_row.code,
                       session_role=session_row.role, session_ended=session_row.ended_at)]
    # The role of an open session of the agent.
    open_ones = await identities.open_sessions(db, who.agent_id)
    cle = identities.normalize_role(code)
    by_role = [x for x in open_ones if x.role and identities.normalize_role(x.role) == cle]
    if len(by_role) == 1:
        x = by_role[0]
        return [replace(who, session_id=x.id, session_code=x.code,
                       session_role=x.role, session_ended=None)]
    handle = who.handle
    neutre = f"aucune session de {handle} ne porte le code ou le role « {code} »."
    if len(by_role) > 1:  # a duplicate from before uniqueness: do not guess
        raise SessionRefused(
            who, code,
            f"plusieurs sessions ouvertes de {handle} portent le role « {code} » — "
            + _sessions_line(open_ones) + ".", open_ones, neutre, detail)
    if session_row is not None and detail and dp.detailed(
            portee, await pdb.member(db, session_row.agent_id), caller):
        # the code exists, for a session of another agent of the caller
        # (someone else's is not named)
        raise SessionRefused(
            who, code,
            f"le code de session « {code} » est celui d'une session de "
            f"{identities.handle(session_row.name, session_row.machine)}, pas de {handle} — "
            + _sessions_line(open_ones) + ".", open_ones, neutre, detail)
    raise SessionRefused(
        who, code, neutre[:-1] + " — " + _sessions_line(open_ones) + ".",
        open_ones, neutre, detail)


def owner_session(proprietaire: Optional[int],
                            session_owner: Optional[int]) -> bool:
    """Does the session found by its number or code belong to `proprietaire`?
    Without a given owner, no bound (call without a user); otherwise someone
    else's session, or one without an owner, behaves like a nonexistent
    session.
    """
    return proprietaire is None or owns(proprietaire, session_owner)


async def resolve_session_ref(db, ref: str,
                              proprietaire: Optional[int] = None) -> Optional[Session]:
    """A session designated by its number, its code or its role among the OPEN
    sessions (`agora terminer`, which targets a single session, without an
    agent prefix, unlike `resolve_participant_ref`, for a thread participant).
    The number and code are tried first (unique across the whole database); the
    role next, by the same comparison as `find_role_holder` (ignoring case and
    accents). With `proprietaire` given, the role is only looked up among the
    sessions of their agents: a homonymous role at another user no longer hides
    theirs. Likewise the number and code, otherwise `terminer` enumerates other
    people's sessions. None if nothing matches.
    """
    r = (ref or "").strip()
    row = (await identities.get_session(db, int(r)) if r.lstrip("-").isdigit()
           else await identities.get_session_by_code(db, r))
    if row is not None:
        # The number and code are bounded like the role.
        if proprietaire is None:
            return row
        m = await pdb.member(db, row.agent_id)
        if owner_session(proprietaire, m.proprietaire if m else None):
            return row
        # someone else's code does not hide one's own role; a number, however,
        # is not looked up as a role.
    if r.lstrip("-").isdigit():
        return None
    rows = await identities.open_sessions_with_role(db)
    if proprietaire is None:
        holder = find_role_holder(rows, r)
        return await identities.get_session(db, holder["id"]) if holder else None
    cle = identities.normalize_role(r)
    for x in rows:
        if not cle or identities.normalize_role(x["role"]) != cle:
            continue
        s = await identities.get_session(db, x["id"])
        m = await pdb.member(db, s.agent_id) if s is not None else None
        if m is not None and m.proprietaire == proprietaire:
            return s
    return None


def unknown_session_ref(ref: str) -> AgoraError:
    """404 `session_inconnue`: `ref` designates neither a number, nor a code, nor
    the role of an open session.
    """
    return AgoraError(
        404, "session_inconnue",
        why=f"`{ref}` matches no open session number, code, or role.",
        what_to_do="agora pulse lists open sessions (code, role).",
        ref=ref)


def session_error(ref: str, e: SessionRefused, detailed: bool) -> AgoraError:
    """404 `session_inconnue`: `ref` does not designate a session of the targeted
    agent. Detailed (`detaille`, the agent is the caller's): the open sessions
    of the agent, with their code AND role: what is needed to replay correctly.
    Otherwise: neither sessions nor another agent's handle.
    """
    if not detailed:
        return AgoraError(
            404, "session_inconnue",
            why=f"`{ref}`: {e.neutre}",
            what_to_do="Retry with the code or role of one of the agent's sessions "
                       "(`name@machine#<code>` or `name@machine#<role>`). Without `#`, the "
                       "reference targets the whole agent.",
            ref=ref, code=e.code)
    return AgoraError(
        404, "session_inconnue",
        why=f"`{ref}`: {e.why}",
        what_to_do="Retry with the code or role of one of the agent's open sessions "
                   "(`name@machine#<code>` or `name@machine#<role>`, listed in "
                   "`sessions`), or list live sessions: agora pulse. "
                   "Without `#`, the reference targets the whole agent.",
        ref=ref, code=e.code,
        sessions=[{"session_id": x.id, "code": x.code, "role": x.role}
                  for x in e.sessions])


# -- someone else's target in a refusal --
#
# A resolution error names the target: `name@machine` if it is the reader's
# (the caller; failing that, the owner of a personal thread, where everything
# is theirs), its name alone if someone else's (`#code` and role remain, like
# someone else's recipient, `db/delivery/views.destinataire_vu`).

def reader_of(caller: Optional[int], portee: Optional[dp.Scope]) -> Optional[int]:
    """For whom a refusal is written: the caller, otherwise the owner of a
    personal thread; nobody else (everything is then someone else's). Pure.
    """
    if caller is not None:
        return caller
    if portee is not None and portee.scope == dp.PERSONAL:
        return portee.owner_user_id
    return None


def seen_by(handle: str, proprietaire: Optional[int], lecteur: Optional[int]) -> str:
    """A handle (`name@machine`, `#code` included) as `lecteur` reads it. Pure."""
    return handle if owns(lecteur, proprietaire) else without_machine(handle)


def candidates_seen(rows: list[Target], owners: dict, lecteur: Optional[int]) -> list[str]:
    """The `candidates` of a 409 `agent_ambigu`. `proprietaires`: agent -> its
    owner. Pure.
    """
    return [seen_by(r.handle, owners.get(r.agent_id), lecteur) for r in rows]


async def _to_self(db, target: Target, lecteur: Optional[int]) -> bool:
    m = await pdb.member(db, target.agent_id) if target.agent_id is not None else None
    return owns(lecteur, m.proprietaire if m is not None else None)


async def target_is_self(db, target: Target, caller: Optional[int],
                      portee: Optional[dp.Scope]) -> bool:
    """Does the target belong to the caller (or, without a caller, to the owner of
    a personal thread)? Otherwise a refusal names it without its machine.
    """
    return await _to_self(db, target, reader_of(caller, portee))


async def resolution_scope(db, *, portee: Optional[dp.Scope] = None,
                               thread_row: Optional[int] = None, acteur=None
                               ) -> tuple[Optional[dp.Scope], Optional[int]]:
    """Where a reference is resolved, and for whom. `acteur` (an `Acteur`, or
    whatever carries `agent_id`/`user_id`): the caller is the owner of its
    agent, otherwise its `user_id` (the operator). The scope: `portee` given,
    otherwise that of the thread `fil`, otherwise the personal thread the
    caller would open. None of these: None, nothing is resolved.
    """
    caller = None
    if acteur is not None:
        aid = getattr(acteur, "agent_id", None)
        if aid is not None:
            m = await pdb.member(db, aid)
            caller = m.proprietaire if m is not None else None
        else:
            caller = getattr(acteur, "user_id", None)
    if portee is None:
        if thread_row is not None:
            portee = await pdb.portee(db, thread_row)
        elif caller is not None:
            portee = dp.personal(caller)
    return portee, caller


async def resolve(db, refs: list[str], *, portee: Optional[dp.Scope] = None,
                  thread_row: Optional[int] = None, acteur=None,
                  removal: bool = False) -> list[Target]:
    """Handle or unambiguous name, plus `#code` (or `#role`) for a precise session
    -> targets (`Cible`). 404 `agent_inconnu` (all the unknown ones), 409
    `agent_ambigu` (with the candidates), 404 `session_inconnue` (the code does
    not designate a session of the targeted agent). Only among what `portee`
    admits (`portee_de_resolution`: the thread `fil`, or the personal thread
    `acteur` opens); someone else's agent receives the 404 of the unknown one
    (`domain/thread_scope.agent_inconnu`), and no error details what is not the
    caller's. `retrait`: a removal also searches among one's own participants
    of the thread `fil`, even orphaned.
    """
    portee, caller = await resolution_scope(db, portee=portee, thread_row=thread_row, acteur=acteur)
    own_ones = frozenset()
    if removal and thread_row is not None and caller is not None:
        own_ones = frozenset(dp.own_ones(caller, await pdb.membres(
            db, [p.agent_id for p in await tdb.participants(db, thread_row)])))
    found, unknown = [], []
    for ref in refs:
        try:
            rows = await resolve_participant_ref(db, ref, portee=portee, caller=caller,
                                                 own_ones=own_ones)
        except SessionRefused as e:
            raise session_error(ref, e, e.detailed) from None
        if not rows:
            unknown.append(ref)
        elif len(rows) > 1:
            membres = await pdb.membres(db, [r.agent_id for r in rows])
            raise AgoraError(
                409, "agent_ambigu",
                why=f"`{ref}` matches multiple identities.",
                what_to_do="Designate the agent by its `name@machine` handle.",
                ref=ref, candidates=candidates_seen(
                    rows, {a: m.proprietaire for a, m in membres.items()},
                    reader_of(caller, portee)))
        else:
            found.append(rows[0])
    if unknown:
        raise dp.unknown_agent(unknown)
    return found


def _session_choice(c: Session) -> dict:
    """A candidate session, as a 409 `session_a_preciser` lists it: code, role,
    last sign of life, and the reference to replay.
    """
    last = max((v for v in (c.last_pulse_at, c.last_seen_at, c.started_at) if v),
               default=None)
    return {"session_id": c.id, "code": c.code, "role": c.role,
            "last_sign_at": last}


def session_to_specify(target: Target, cands: list[Session], what: str,
                       to_self: bool = True) -> AgoraError:
    """`a_soi` false: someone else's target is named without its machine
    (`name#code`).
    """
    handle = target.handle if to_self else target.name
    choices = [{**_session_choice(c), "ref": f"{handle}#{c.code}"} for c in cands]
    return AgoraError(
        409, "session_a_preciser",
        why=f"{handle} has {len(cands)} open sessions: {what} targets a single session, which "
            "cannot be guessed.",
        what_to_do="Retry with the desired session reference (`" + handle
                   + "#<code>` or `" + handle + "#<role>`), among: " + ", ".join(c["ref"] + (f" ({c['role']})" if
                                                                   c["role"] else "")
                                                       for c in choices) + ".",
        agent=handle, sessions=choices)


def session_close(target: Target, to_self: bool = True) -> AgoraError:
    """`a_soi` false: someone else's target is named without its machine."""
    handle = target.handle if to_self else target.name
    return AgoraError(
        409, "session_close",
        why=f"Session `{target.session_code}` of {handle} is closed: it will receive "
            "nothing more.",
        what_to_do=f"Target an open session of {handle} (agora pulse --agent {handle}), "
                   "or the agent without `#code` if it only has one.",
        agent=handle, code=target.session_code)


async def to_session(db, target: Target, what: str,
                     exclude_session: Optional[int] = None,
                     lecteur: Optional[int] = None) -> Target:
    """Rule 3: an invitation targets a session. `target` (a row of `resolve`):
    - `x@m#code`: that session, provided it is open (409 `session_close`
      otherwise);
    - `x@m` of an agent with a single open session: that one; several: 409
      `session_a_preciser` with the list; none: agent level;
    - a human stays at agent level (they have no session).
    `exclude_session`: the caller's session, discarded from the candidates of
    its own agent (one does not invite oneself); if none remains, the target is
    the caller itself, which creation ignores. `lecteur`: for whom the refusals
    are written (`lecteur_de`); someone else's target loses its machine there.
    """
    if target.agent_type == identities.HUMAN_TYPE:
        return replace(target, session_id=None, session_code=None)
    if target.session_id is not None:
        if target.session_ended is not None:
            raise session_close(target, await _to_self(db, target, lecteur))
        return target
    cands = await identities.open_sessions(db, target.agent_id)
    if exclude_session is not None:
        others = [c for c in cands if c.id != exclude_session]
        if len(others) < len(cands):
            if not others:
                return replace(target, session_id=exclude_session,
                              session_code=next(c.code for c in cands
                                                if c.id == exclude_session))
            cands = others
    if len(cands) == 1:
        return replace(target, session_id=cands[0].id, session_code=cands[0].code)
    if len(cands) > 1:
        raise session_to_specify(target, cands, what, await _to_self(db, target, lecteur))
    return target


async def resolve_sessions(db, refs: list[str], what: str,
                           exclude_session: Optional[int] = None, *,
                           portee: Optional[dp.Scope] = None,
                           thread_row: Optional[int] = None, acteur=None) -> list[Target]:
    """`resolve`, then rule 3 (`to_session`) for each reference: invitations at
    creation, `POST .../participants`, 1:1 thread of the interface.
    """
    targets = await resolve(db, refs, portee=portee, thread_row=thread_row, acteur=acteur)
    portee, caller = await resolution_scope(db, portee=portee, thread_row=thread_row, acteur=acteur)
    lecteur = reader_of(caller, portee)
    return [await to_session(db, t, what, exclude_session, lecteur) for t in targets]


async def in_thread(db, t: Thread, target: Target, what: str,
                    caller: Optional[int] = None) -> tuple[int, Optional[int]]:
    """The identity targeted IN a thread: recipient of a request, target of a
    delivery signal. The candidates are the open sessions the participation
    covers (an agent-level row covers all those of the agent, a session row its
    own). `#code`: that session, open (409 `session_close` otherwise). Without
    a code: a single candidate, it is that one; several, 409
    `session_a_preciser`; none, agent level. A human stays at agent level.
    Participation itself is checked by the caller. `appelant`, the owner of
    whoever targets; the refusals name someone else's target without its
    machine (without `appelant`, only the owner of a personal thread reads in
    full).
    """
    async def to_self() -> bool:
        portee = None if caller is not None else dp.Scope(
            t.scope, owner_user_id=t.owner_user_id, team_id=t.team_id)
        return await _to_self(db, target, reader_of(caller, portee))
    if target.agent_type == identities.HUMAN_TYPE:
        return (target.agent_id, None)
    if target.session_id is not None:
        if target.session_ended is not None:
            raise session_close(target, await to_self())
        return (target.agent_id, target.session_id)
    rows = await tdb.participant_rows(db, t.id, target.agent_id)
    open_ = await identities.open_sessions(db, target.agent_id)
    if any(p.session_id is None for p in rows):
        cands = open_
    else:
        covered = {p.session_id for p in rows}
        cands = [c for c in open_ if c.id in covered]
    if len(cands) == 1:
        return (target.agent_id, cands[0].id)
    if len(cands) > 1:
        raise session_to_specify(target, cands, what, await to_self())
    return (target.agent_id, None)


def creator_identity(agent_id: int, session_id: int,
                      members: list[Target]) -> tuple[tuple[int, Optional[int]], list[Target]]:
    """The creator's identity and the retained members: the creator is always
    attached to THEIR session, including for a session <-> human 1:1. A member
    identical to the creator (same agent, same session) is ignored: one does
    not invite oneself (the former `soi_meme` refusal disappears; if nobody
    else remains, the `participants_insuffisants` guard says so). A named
    sister session remains a full member.
    """
    me = (agent_id, session_id)
    kept = [m for m in members if (m.agent_id, m.session_id) != me]
    return me, kept


def covers(target: Target, ident: tuple[Optional[int], Optional[int]]) -> bool:
    """Would removing `target` (the whole agent, or a session) take away the
    identity `ident` (creator, delegate)? The whole agent takes all its
    identities; a session only its own, or an agent-level identity of a
    historical right, which it cannot carry alone (it is then only removed with
    the whole agent, refused above).
    """
    aid, sid = ident
    if aid is None or aid != target.agent_id:
        return False
    return target.session_id is None or sid is None or sid == target.session_id


async def removal_target(db, t: Thread, target: Target) -> tuple[str, list[Participant]]:
    """The target of a removal: its handle (with `#code` for a session,
    `Cible.reference`) and its participation rows: the whole agent: all its
    rows; a session: its row. 409 `pas_participant` if nothing matches; 409
    `humain_non_retirable` for a human.
    """
    handle = target.reference
    rows = await tdb.participant_rows(db, t.id, target.agent_id)
    if target.session_id is not None:
        rows = [p for p in rows if p.session_id == target.session_id]
    if not rows:
        raise AgoraError(
            409, "pas_participant",
            why=f"{handle} is not a participant of thread {t.id}"
                + (" at this level (it participates at the whole-agent level: target it "
                   "without `#code`)." if target.session_id is not None and
                   await tdb.participant_rows(db, t.id, target.agent_id) else "."),
            what_to_do=f"Nothing to do, or target the entry as listed by the thread "
                       f"(agora thread {t.id}).", thread_id=t.id, agent=handle)
    if target.agent_type == identities.HUMAN_TYPE:
        raise AgoraError(
            409, "humain_non_retirable",
            why=f"{handle} is a human: they cannot be removed from a thread.",
            what_to_do="Close the thread when the subject no longer concerns the human; they stay.",
            thread_id=t.id)
    return handle, rows



async def reject_out_of_scope(db, targets: list[Target], *, thread_row: Optional[int] = None,
                              creator: Optional[int] = None,
                              portee: Optional[dp.Scope] = None) -> None:
    """Each target of a registration must be admitted (`domain/thread_scope.admis`) in
    the thread `fil` (invitation), or in the new thread `createur` opens
    (personal, to their owner); otherwise 404 `agent_inconnu`, with the text of
    an unknown reference (we do not say that another user's agent exists).
    Called BEFORE any effect (spawning a session included); the database checks
    again at insertion. Each target is seen from ITS session (in a team thread,
    only a liaison session is admitted); `portee`: that of a new thread that is
    not personal (a team thread).
    """
    if portee is None and thread_row is not None:
        portee = await pdb.portee(db, thread_row)
    elif portee is None:
        proprietaire = await pdb.creator_owner(db, creator)
        portee = dp.personal(proprietaire) if proprietaire is not None else None
    if portee is None:
        raise dp.not_admitted(thread_row)
    membres = await pdb.membres(db, [c.agent_id for c in targets])
    for c in targets:
        m = replace(membres.get(c.agent_id, dp.Member(None)), session=c.session_id)
        if not dp.admitted(portee, m):
            raise dp.out_of_scope(c.handle)
