"""Settings of a session (role, push pause, availability). See
`services/sessions/__init__.py` for the overview of the package.
"""

from typing import Optional

from ... import clock
from ...db import identities, messages, threads
from ...domain import events as ev
from ...errors import champ_invalide, field
from ._common import clean_note, clean_role, wakeup_of, role_taken_error, session_view


async def _log_rename(db, session_id: int, old_one: Optional[str], role: str,
                            by: str, who: str) -> None:
    """A renaming is read in each thread where the session participates: typed
    system line `renommage`, waking nobody (a thread life event does not start
    a turn).
    """
    s = await identities.get_session(db, session_id)
    if s is None:
        return
    data = {"par": by, "qui": who, "session": f"{s.name}@{s.machine}#{s.code}",
            "role": role}
    if old_one:
        data["ancien"] = old_one
    line = ev.texte("renommage", data)
    thread_rows = await threads.session_threads(db, s.agent_id, session_id)
    now = clock.now()
    async with db.transaction() as con:
        for tid in thread_rows:
            await messages.insert_system(con, tid, line, now,
                                         caused_by_agent=s.agent_id,
                                         caused_by_session=session_id,
                                         event="renommage", event_data=data)


async def patch_row(db, config, session_id: int, handle: str, body,
                  by: str = "agent") -> dict:
    """Sets ITS session (`body`: the route's `SessionPatchBody`; `handle`: that of
    the caller's session, the route translates its `SessionAuth`); an absent
    field changes nothing, a body without a changeable field is refused. A
    renaming (`role` set) leaves its line in the session's threads; `par`: who
    renames ("agent", "human": the interface door passes it).
    """
    came = body.model_fields_set
    changeables = {"role", "push_paused", "presence", "presence_note"}
    if not came & changeables:
        raise champ_invalide(
            why="Nothing to change: `role`, `push_paused`, `presence`, and/or `presence_note` "
                "are expected.",
            what_to_do="Send at least one of these fields; an empty body changes nothing.",
            fields=field("role|push_paused|presence|presence_note", "at least one of the four"))
    role = None
    if "role" in came:
        role = clean_role(body.role, handle)
        before_value = await identities.get_session(db, session_id)
        try:
            await identities.set_role(db, session_id, role)
        except identities.RoleTaken as e:
            raise role_taken_error(e.holder, role, handle) from None
        if role is not None and ev.renommage_utile(before_value.role if before_value else None, role):
            await _log_rename(db, session_id, before_value.role if before_value else None,
                                    role, by, handle)
    if "push_paused" in came:
        await identities.set_push_paused(db, session_id, bool(body.push_paused),
                                         clock.now())
    if "presence" in came or "presence_note" in came:
        note = (clean_note(body.presence_note, handle)
                if "presence_note" in came else None)
        if "presence" in came:
            await identities.set_presence(
                db, session_id, body.presence,
                note if body.presence is not None else None, clock.now())
        else:
            current = await identities.get_session(db, session_id)
            if current.presence is None and note is not None:
                raise champ_invalide(
                    why="presence_note: a note accompanies a presence, and the session "
                        "has not declared one.",
                    what_to_do="Send the presence with the note: {\"presence\": "
                               "\"occupee\", \"presence_note\": \"…\"}.",
                    fields=field("presence_note", "missing presence"))
            if current.presence is not None:
                await identities.set_presence_note(db, session_id, note, clock.now())
    view = session_view(await identities.get_session(db, session_id),
                        await wakeup_of(db, session_id, config.pulse.window_s))
    if "role" in came:
        view["role_cleared"] = role is None
    return view
