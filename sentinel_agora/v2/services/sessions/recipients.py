"""The state of each recipient of a message, also used by `routes/messages.py`.
See `services/sessions/__init__.py` for the overview of the package.
"""

from typing import Optional

from ... import clock
from ...db import identities, threads as tdb
from ...domain import pulse as pulse_rules
from .. import tool_connection as tool_connection_svc


async def recipients_status(db, thread_id: int, author_agent: int,
                            recipients: Optional[list[tuple[int, Optional[int]]]], config,
                            author_session: Optional[int] = None) -> list[dict]:
    """The state of each recipient of a message (vision §6: the sender immediately
    sees that a recipient has no live session). `recipients`: those of the
    request, identities `(agent_id, session_id)`; None: all the other
    participation rows of the thread.

    By participating identity: a session row only counts ITS session (open or
    not), an agent-level row all the open sessions of the agent; a sister
    session of the author is a recipient like any other. The row carries
    `session_code` when the recipient is a session.

    A recipient of type `humain` has no session, never, by construction: they
    read through the interface ("For You", 5 s cadence). Their state is
    `interface` (not `sans_session`, which suggested the messages would wait
    for a session that will never come) and their line simply says where they
    will read.
    """
    if recipients is None:
        recipients = list(dict.fromkeys(
            (p.agent_id, p.session_id) for p in await tdb.participants(db, thread_id)
            if not (p.agent_id == author_agent
                    and (p.session_id is None or p.session_id == author_session))))
    now, window = clock.now_dt(), config.pulse.window_s
    out = []
    by_agent = {a["id"]: a for a in await identities.liveness_of(db, [a for a, _ in recipients])}
    # The tool cut off on the recipient's machine.
    cuts = await tool_connection_svc.by_tool(db) if by_agent else {}
    for aid, sid in recipients:
        a = by_agent.get(aid)
        if a is None:
            continue
        if a["agent_type"] == identities.HUMAN_TYPE:
            out.append({
                "handle": identities.handle(a["name"], a["machine"]),
                "session_code": None,
                "state": pulse_rules.INTERFACE,
                # No session, hence not "live" in the sense of sessions, but
                # nothing is hanging: the line says where it is read.
                "live": False,
                "line": pulse_rules.recipient_line(pulse_rules.INTERFACE, now),
                "sessions_open": 0,
                "sessions_listening": 0,
                # Nothing usable: a human leaves no sign of session life, their
                # agent `last_seen_at` would be a false lead.
                "last_seen_at": None,
            })
            continue
        sessions = a["sessions"] if sid is None else [r for r in a["sessions"] if r.id == sid]
        code = None
        if sid is not None:
            mark = await identities.session_mark(db, sid)
            code = mark.code if mark else None
        inactive = config.sessions.inactive_after_min(a["agent_type"])
        cut = cuts.get((a.get("machine_id"), a["agent_type"]))
        states = [pulse_rules.session_state(
            now, {**vars(r), "deconnexion": cut["texte"]} if cut else vars(r),
            window, inactive) for r in sessions]
        state = pulse_rules.agent_state(states)
        seen = max((r.last_seen_at for r in sessions), default=None)
        # An unreachable recipient whose tool never wakes up (an application, a
        # client that reads on its own) will never listen "again": the line
        # says when it will really read. The wake-up of the session that states
        # the state (the rows of `liveness_of` carry the declaration extracted
        # in SQL). The delivery blockage of the session that states the state.
        blocked_one = next((r.livraison_bloquee for r, st in zip(sessions, states)
                        if st == state and r.livraison_bloquee), None)
        rv = None
        if state == pulse_rules.UNREACHABLE:
            best = next((r for r, st in zip(sessions, states)
                         if st == pulse_rules.UNREACHABLE), None)
            if best is not None:
                rv = pulse_rules.wakeup(now, vars(best), window)
        out.append({
            "handle": identities.handle(a["name"], a["machine"]), "session_code": code,
            "state": state,
            "live": state == pulse_rules.AT_LISTENING,
            "line": pulse_rules.recipient_line(state, now, seen, wakeup=rv,
                                               disconnection=cut["texte"] if cut else None,
                                               blocked_one=blocked_one),
            "sessions_open": len(sessions),
            "sessions_listening": states.count(pulse_rules.AT_LISTENING),
            "last_seen_at": seen,
        })
    return out
