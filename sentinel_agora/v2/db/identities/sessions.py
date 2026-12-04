"""Sessions: the life cycle of a session (short code and role), §1.2 of the
design.

- The 4-field identity: machine (taken from the token, never declared), type,
  name, repository. A name designates a single identity on a machine:
  redeclaring it with another type or repository raises `NameTaken`.
- A session is declared once. The same `session_key` still open: attachment
  (same session). The same `session_key` whose session is closed (detached,
  expired): automatic resume (see `declare`).
- Otherwise, the session is born new (`sans_objet`), with new cursors, whatever
  the other open sessions of the identity. The relaunch question (`question`,
  then `answer_relaunch`: `relance` or `parallele`) has disappeared; after a
  crash, the session is invited into its threads again. The columns
  `relaunch_of`/`relaunch_state` stay: resume (above) and handoff (`relayer`)
  set them to `relance`, the lineage (`lineage`, `heir`) reads them.
- **Session code**: 5 pronounceable letters, set when the row is created,
  unique across the whole database, never reused. An attachment keeps its code;
  a resume or handoff successor creates a row, hence a new code. The role is an
  optional short text, set at declaration or by the session itself.
- **Role, usual name**: unique among the OPEN sessions of the same agent,
  compared ignoring case and accents (`domain.declaration.normaliser_role`); it
  serves as an address (`handle#role`, `db/threads.resolve_participant_ref`)
  and follows a resume or successor (`_transmettre_role`, `relayer`). The code
  stays the internal identifier. **Declared availability**: `presence`,
  `presence_note`, `presence_at` (migration v17), a state of the moment, never
  passed on.

The decisions (name conflict, role to set, cursors of a new session) are PURE,
in `domain/declaration.py`: called here, never reimplemented. What remains in
`db`: read the exact state inside the transaction, write, return objects.

Split out of `db/identities.py`.
"""

from typing import Mapping, Optional

from ...domain.declaration import (  # noqa: F401  reexportes par le paquet
    CODE_CONSONANTS,
    CODE_VOWELS,
    PRESENCE_NOTE_MAX,
    PRESENCES,
    RE_SESSION_CODE,
    ROLE_MAX,
    NameTaken,
    RoleTaken,
    find_role_holder,
    name_conflicts,
    new_session_cursors,
    random_code,
    resolve_role_on_declare,
)
from ...domain.session import Session
from .. import communs


class CodeExhausted(RuntimeError):
    """No free code left: the 200,000 combinations are taken (database to purge)."""


# What the connector of its machine declares about a session's wake-up (the
# capability `agora/session.wake.push` of its declaration, `poste` key of
# `sessions.capacites`, written by `db/capabilities.set_session_poste`), extracted
# in SQL: `domain/pulse.reveil` deduces the mode without re-reading the whole
# declaration. `json_valid` first: a damaged column counts as "nothing
# declared", never an SQL error. The identifier is that of the vocabulary
# (`domain/capabilities.REVEIL`).
_WAKEUP_CAP = "agora/session.wake.push"


def wakeup_cols(t: str = "s.") -> str:
    """The columns `reveil_contrat`, `reveil_oui` (JSON object as text) and
    `reveil_non` (reason), for table alias `t` (`""` without alias).
    """
    c = f"{t}capabilities"

    def ex(file_path: str, name_value: str) -> str:
        return f"CASE WHEN json_valid({c}) THEN json_extract({c}, '{file_path}') END AS {name_value}"
    return ", ".join((ex("$.poste.contrat", "reveil_contrat"),
                      ex(f'$.poste.presentes."{_WAKEUP_CAP}"', "reveil_oui"),
                      ex(f'$.poste.absentes."{_WAKEUP_CAP}"', "reveil_non")))


_SESSION_COLS = (
    "s.id, s.agent_id, s.code, s.role, s.session_key, s.adapter, s.wake_mode, "
    "s.started_at, s.last_seen_at, "
    "s.ended_at, s.end_reason, s.relaunch_of, s.relaunch_state, s.inbox_msg_cursor, "
    "s.inbox_bc_cursor, s.last_pulse_at, s.push_paused_at, s.pid, s.cwd, "
    "s.repo_remote, s.repo_root, s.repository_id, s.end_prompt_at, "
    "s.presence, s.presence_note, s.presence_at, s.deliverer AS livreur, "
    "s.delivery_blocked AS livraison_bloquee, s.delivery_blocked_at AS livraison_bloquee_a, "
    "a.name, a.agent_type, a.repo, a.machine_id, m.name AS machine")
_SESSION_FROM = communs.SESSIONS_AGENTS_MACHINES


async def _fetchone(con, sql: str, params=()) -> Optional[dict]:
    cur = await con.execute(sql, params)
    r = await cur.fetchone()
    return dict(r) if r is not None else None


async def _forward(con, old_id: int, new_id: int, open_only: bool = False) -> None:
    """Resume or successor: session `new_id` inherits EVERYTHING `old_id` held,
    inside the caller's transaction: the full identity passes from one to the
    other:
    - the per-thread acknowledgements (maximum per thread) and the inbox cursor
      (as before, formerly `_copy_cursors`);
    - its participations (`thread_participants`) and request rows
      (`request_statuses`); no more mute to pass on;
    - its delivery entries NOT received (`breadcrumbs.to_session`);
    - its rights: `threads.created_session` and `threads.mandate_session`;
    - the messages that designate it (`messages.pour_session`): "for" it stays
      "for" it, under its new number;
    - the liaison it holds (`availabilities.liaison_session_id`, non-withdrawn
      availabilities) and its current announcement takes
      (`announcement_takes.session_id`): without them, the resumed liaison is
      no longer admitted into its team's threads and no longer gives back its
      take.
    `ouverts_seulement` (handoff): participations and requests of closed or
    archived threads do not pass: the successor does not enter them. A row the
    new session already holds (same thread, same request) is not doubled: the
    former one's goes, keeping the `createur` role if it was theirs. A session
    opened in parallel never calls this: it inherits nothing.
    """
    old_s = await _fetchone(con, "SELECT agent_id FROM sessions WHERE id = ?", (old_id,))
    new_s = await _fetchone(con, "SELECT agent_id FROM sessions WHERE id = ?", (new_id,))
    old_agent = old_s["agent_id"] if old_s else None
    new_agent = new_s["agent_id"] if new_s else None
    inter_agent = old_agent is not None and new_agent is not None and old_agent != new_agent
    await con.execute(
        "INSERT INTO thread_receipts (session_id, thread_id, received_upto, received_at, mode) "
        "SELECT ?, thread_id, received_upto, received_at, mode FROM thread_receipts "
        "WHERE session_id = ? "
        "ON CONFLICT (session_id, thread_id) DO UPDATE SET "
        "  received_upto = max(received_upto, excluded.received_upto), "
        "  received_at = CASE WHEN excluded.received_upto > received_upto "
        "                     THEN excluded.received_at ELSE received_at END, "
        "  mode = CASE WHEN excluded.received_upto > received_upto "
        "              THEN excluded.mode ELSE mode END",
        (new_id, old_id))
    await con.execute(
        "UPDATE sessions SET inbox_msg_cursor = o.inbox_msg_cursor, "
        "inbox_bc_cursor = CASE WHEN ? THEN min(sessions.inbox_bc_cursor, o.inbox_bc_cursor) "
        "                       ELSE o.inbox_bc_cursor END "
        "FROM (SELECT inbox_msg_cursor, inbox_bc_cursor FROM sessions WHERE id = ?) AS o "
        "WHERE sessions.id = ?", (1 if inter_agent else 0, old_id, new_id))
    # Participations: the creator role follows, even if the new one already had
    # a member row in the thread.
    await con.execute(
        "UPDATE thread_participants SET role = 'createur' WHERE session_id = ? "
        "AND thread_id IN (SELECT thread_id FROM thread_participants "
        "WHERE session_id = ? AND role = 'createur')", (new_id, old_id))
    open_ids = "SELECT id FROM threads WHERE state = 'ouvert'"
    is_open_flag = {
        "thread_participants": f" AND thread_id IN ({open_ids})",
        "request_statuses":
            " AND message_id IN (SELECT m.id FROM messages m JOIN threads t ON t.id = m.thread_id "
            "WHERE t.state = 'ouvert')"}
    for table in ("thread_participants", "request_statuses"):
        filtered = is_open_flag[table] if open_only else ""
        if inter_agent:
            await con.execute(
                f"UPDATE OR IGNORE {table} SET agent_id = ?, session_id = ? WHERE session_id = ?"
                + filtered, (new_agent, new_id, old_id))
            await con.execute(f"DELETE FROM {table} WHERE session_id = ?" + filtered, (old_id,))
        else:
            await con.execute(f"UPDATE OR IGNORE {table} SET session_id = ? WHERE session_id = ?"
                              + filtered, (new_id, old_id))
            if not open_only:
                await con.execute(f"DELETE FROM {table} WHERE session_id = ?", (old_id,))
    if inter_agent:
        thread_filter = f" AND id IN ({open_ids})" if open_only else ""
        await con.execute(
            "UPDATE breadcrumbs SET to_agent = ?, to_session = ? WHERE to_session = ? "
            "AND received_at IS NULL", (new_agent, new_id, old_id))
        await con.execute(
            "UPDATE threads SET created_by = ?, created_session = ? WHERE created_session = ?"
            + thread_filter, (new_agent, new_id, old_id))
        await con.execute(
            "UPDATE threads SET mandate_holder = ?, mandate_session = ? WHERE mandate_session = ?"
            + thread_filter, (new_agent, new_id, old_id))
        await con.execute(
            "UPDATE messages SET for_agent = ?, for_session = ? WHERE for_session = ?",
            (new_agent, new_id, old_id))
    else:
        await con.execute(
            "UPDATE breadcrumbs SET to_session = ? WHERE to_session = ? AND received_at IS NULL",
            (new_id, old_id))
        await con.execute("UPDATE threads SET created_session = ? WHERE created_session = ?",
                          (new_id, old_id))
        await con.execute("UPDATE threads SET mandate_session = ? WHERE mandate_session = ?",
                          (new_id, old_id))
        await con.execute("UPDATE messages SET for_session = ? WHERE for_session = ?",
                          (new_id, old_id))
        await con.execute("UPDATE availabilities SET liaison_session_id = ? "
                          "WHERE liaison_session_id = ? AND revoked_at IS NULL", (new_id, old_id))
        await con.execute("UPDATE announcement_takes SET session_id = ? "
                          "WHERE session_id = ? AND released_at IS NULL", (new_id, old_id))
    await _forward_role(con, old_id, new_id)


async def _forward_role(con, old_id: int, new_id: int) -> None:
    """The role (the session's usual name) follows a resume or relaunch, if the
    new session does not already have one and no OTHER open session of the
    agent carries it (a resume happens after the former one closed: the name
    may have been taken meanwhile). Availability does not follow: it is a state
    of the moment.
    """
    old = await _fetchone(con, "SELECT role FROM sessions WHERE id = ?", (old_id,))
    new = await _fetchone(con, "SELECT agent_id, role FROM sessions WHERE id = ?", (new_id,))
    if not old or not new or not old["role"] or new["role"]:
        return
    if await role_holder(con, new["agent_id"], old["role"], exclude=(old_id, new_id)):
        return
    await con.execute("UPDATE sessions SET role = ? WHERE id = ?", (old["role"], new_id))


async def role_holder(con, agent_id: int, role: Optional[str],
                      exclude: tuple = ()) -> Optional[dict]:
    """The open session of the agent that already carries `role`; None if none, or
    if `role` is empty. The read (SQL) is here; the comparison (ignoring case
    and accents) is the pure decision `domain.declaration.find_role_holder`.
    Inside the caller's transaction: the read and the following write are under
    the same lock.
    """
    if not (role or "").strip():
        return None
    cur = await con.execute(
        "SELECT id, code, role FROM sessions WHERE agent_id = ? AND ended_at IS NULL "
        "AND role IS NOT NULL ORDER BY id", (agent_id,))
    rows = await cur.fetchall()
    return find_role_holder([dict(r) for r in rows], role, exclude)


async def mint_code(con) -> str:
    """A short pronounceable code, unique across the whole database (the pure
    candidate comes from `domain.declaration.random_code`). Called inside the
    transaction that creates the session (or the migration): the unique index
    has the last word.
    """
    for _ in range(200):
        code = random_code()
        cur = await con.execute("SELECT 1 FROM sessions WHERE code = ?", (code,))
        if await cur.fetchone() is None:
            return code
    raise CodeExhausted(
        "plus de code de session libre : les 200 000 combinaisons sont prises "
        "(base a epurer avec l'operateur)")


async def declare(db, machine_id: int, agent_type: str, name: str, repo: str,
                  session_key: Optional[str], adapter: str, wake_mode: str,
                  pid: Optional[int], cwd: Optional[str], now: str,
                  role: Optional[str] = None,
                  repo_remote: Optional[str] = None,
                  repo_root: Optional[str] = None) -> dict:
    """Declares a session, in one transaction. Returns `{"outcome":
    "rattachee"|"reprise"|"creee", "session_id", "relaunch_of", "role_taken"}`.

    The announced role is only set if free among the agent's open sessions;
    taken, it is not applied and `role_taken` names the session carrying it
    (`{id, code, role}`, None otherwise): the declaration does not fail for all
    that (the hook must never leave a session without a declaration). An
    attachment never replaces the role the session gave itself: the
    announcement only fills an empty role (the hook redeclares on every resume
    and compaction with `AGORA_ROLE`), decided by
    `domain.declaration.resolve_role_on_declare`.

    - `rattachee`: the same `session_key` has an open session; that is it. Only
      pid, cwd and the role (if announced) are updated; the recorded adapter
      and wake mode never change (an MCP client attached to a hook's session
      does not degrade it to polling).
    - `reprise`: the same `session_key` only has closed sessions (detached on
      exit, expired, revoked token; not `relancee`: its cursors are already
      with its successor): that is `claude --resume`, which keeps its
      session_id. The new session takes over the cursors of the most recent
      one, without a question (`relaunch_state = 'relance'`, `relaunch_of`). [a
      choice, the design being silent]
    - `creee`: new session. New cursors (§2.4), `sans_objet`: no more relaunch
      question, even if the identity has other open sessions.

    Each created row receives a new code; an attachment keeps its own. Raises
    `NameTaken` if the name exists on the machine with another type or
    repository.
    """
    async with db.transaction() as con:
        agent = await _fetchone(
            con, "SELECT id, agent_type, repo, name, created_at FROM agents "
                 "WHERE machine_id = ? AND name = ?", (machine_id, name))
        if agent is None:
            cur = await con.execute(
                "INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at) "
                "VALUES (?, ?, ?, ?, ?, ?)", (machine_id, agent_type, name, repo, now, now))
            agent_id = cur.lastrowid
        else:
            if name_conflicts(agent, agent_type, repo):
                raise NameTaken(agent)
            agent_id = agent["id"]
            await con.execute("UPDATE agents SET last_seen_at = ? WHERE id = ?", (now, agent_id))

        if session_key is not None:
            same = await _fetchone(
                con, "SELECT id, relaunch_state, role FROM sessions WHERE agent_id = ? "
                     "AND session_key = ? AND ended_at IS NULL", (agent_id, session_key))
            if same is not None:
                holder = (await role_holder(con, agent_id, role, exclude=(same["id"],))
                          if role is not None and not same["role"] else None)
                role_to_write, taken = resolve_role_on_declare(same["role"], role, holder)
                # absent pid and cwd (a client that does not know them): keep
                # its own.
                await con.execute(
                    "UPDATE sessions SET pid = coalesce(?, pid), cwd = coalesce(?, cwd), "
                    "repo_remote = coalesce(?, repo_remote), repo_root = coalesce(?, repo_root), "
                    "role = coalesce(role, ?), last_seen_at = ? WHERE id = ?",
                    (pid, cwd, repo_remote, repo_root, role_to_write, now, same["id"]))
                return {"outcome": "rattachee", "session_id": same["id"],
                        "relaunch_of": None, "role_taken": taken}

        # Cursors of a new session (§2.4): messages at the last existing id;
        # delivery just before the first entry not received by the agent: those
        # addressed to the whole agent (an entry targeting another session is
        # not for it; a resume receives the former one's cursor with its
        # entries through `_transmettre`).
        row = await _fetchone(con, "SELECT coalesce(max(id), 0) AS n FROM messages")
        max_message_id = row["n"]
        row = await _fetchone(
            con, "SELECT min(id) AS first_unreceived FROM breadcrumbs "
                 "WHERE to_agent = ? AND to_session IS NULL AND received_at IS NULL", (agent_id,))
        first_unreceived = row["first_unreceived"]
        row = await _fetchone(con, "SELECT coalesce(max(id), 0) AS n FROM breadcrumbs")
        max_breadcrumb_id = row["n"]
        msg_cursor, bc_cursor = new_session_cursors(max_message_id, first_unreceived,
                                                     max_breadcrumb_id)

        # A role already carried by an open session of the agent is not set (a
        # successor takes it over when the former one yields it).
        holder = await role_holder(con, agent_id, role) if role is not None else None
        role_to_write, taken = resolve_role_on_declare(None, role, holder)
        code = await mint_code(con)
        cur = await con.execute(
            "INSERT INTO sessions (agent_id, code, role, session_key, adapter, wake_mode, "
            "started_at, last_seen_at, inbox_msg_cursor, inbox_bc_cursor, pid, cwd, "
            "repo_remote, repo_root) "
            "VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
            (agent_id, code, role_to_write, session_key, adapter, wake_mode, now, now,
             msg_cursor, bc_cursor, pid, cwd, repo_remote, repo_root))
        sid = cur.lastrowid

        if session_key is not None:
            prev = await _fetchone(
                con, "SELECT id FROM sessions WHERE agent_id = ? AND session_key = ? "
                     "AND end_reason IN ('detachee','expiree','jeton_revoque') AND id <> ? "
                 "ORDER BY id DESC LIMIT 1",
                (agent_id, session_key, sid))
            if prev is not None:
                await _forward(con, prev["id"], sid)
                await con.execute(
                    "UPDATE sessions SET relaunch_of = ?, relaunch_state = 'relance' WHERE id = ?",
                    (prev["id"], sid))
                return {"outcome": "reprise", "session_id": sid, "relaunch_of": prev["id"],
                        "role_taken": taken}

        return {"outcome": "creee", "session_id": sid, "relaunch_of": None, "role_taken": taken}


async def get_session(db, session_id: int) -> Optional[Session]:
    """The session, its agent and its machine; None if it does not exist."""
    row = await db.fetchone(f"SELECT {_SESSION_COLS} {_SESSION_FROM} WHERE s.id = ?",
                            (session_id,))
    return Session.depuis_row(row) if row is not None else None


async def wakeup_of(db, session_id: int) -> Optional[dict]:
    """What is needed to deduce the wake-up of ONE session, read again right now
    (`domain/pulse.reveil` and its effective mode): end, mode set at
    declaration, wait and pulse, delivering process, and what the connector of
    its machine declares about its wake-up. None if it does not exist.
    """
    return await db.fetchone(
        "SELECT s.id, s.ended_at, s.wake_mode, s.waiting_until, s.last_pulse_at, "
        f"s.pulse_state, s.deliverer AS livreur, s.delivery_blocked AS livraison_bloquee, {wakeup_cols()} FROM sessions s WHERE s.id = ?",
        (session_id,))


async def lineage(db, session_id: int) -> set[int]:
    """The session and those it is the heir of by relaunch or resume
    (`relaunch_of` with `relaunch_state = 'relance'`, going up). Serves the
    rights attached to a past write (the author of a request withdraws it from
    the session that succeeded theirs).
    """
    rows = await db.fetchall(
        "WITH RECURSIVE l(id) AS (SELECT ? UNION "
        "SELECT s.relaunch_of FROM sessions s JOIN l ON s.id = l.id "
        "WHERE s.relaunch_state = 'relance' AND s.relaunch_of IS NOT NULL) "
        "SELECT id FROM l", (session_id,))
    return {r["id"] for r in rows}


async def open_sessions(db, agent_id: int) -> list[Session]:
    """The open sessions of an agent (resolving an invitation to a session),
    oldest first, with what is needed to designate them (code, role, last
    sign).
    """
    rows = await db.fetchall(
        "SELECT id, code, role, started_at, last_seen_at, last_pulse_at, presence, "
        "presence_note FROM sessions WHERE agent_id = ? AND ended_at IS NULL ORDER BY id",
        (agent_id,))
    return [Session.depuis_row(r) for r in rows]


async def get_session_by_code(db, code: str) -> Optional[Session]:
    """The session designated by its short code; None if there is none."""
    row = await db.fetchone(f"SELECT {_SESSION_COLS} {_SESSION_FROM} WHERE s.code = ?",
                            (code,))
    return Session.depuis_row(row) if row is not None else None


async def open_sessions_with_role(db) -> list[dict]:
    """`{id, code, role}` of all the OPEN sessions that have a role, all agents
    together: a simple read, without comparison (ignoring case and accents:
    `domain.declaration.find_role_holder`, service side). Serves to designate a
    session by its role alone, without an agent prefix (`agora terminer`,
    resolved by `services.participants.resolve_session_ref`).
    """
    rows = await db.fetchall(
        "SELECT id, code, role FROM sessions WHERE ended_at IS NULL AND role IS NOT NULL")
    return [dict(r) for r in rows]


async def open_session_by_key(db, session_key: str, machine_id: int) -> Optional[int]:
    """The id of the OPEN session of this machine declared under this
    `session_key`, if there is one (to attach a spawn action to the session
    that has just declared itself; moved out of `services/lancement.py`, no
    more SQL outside `db`).
    """
    row = await db.fetchone(
        "SELECT s.id FROM sessions s JOIN agents a ON a.id = s.agent_id "
        "WHERE s.session_key = ? AND a.machine_id = ? AND s.ended_at IS NULL",
        (session_key, machine_id))
    return row["id"] if row else None


async def session_mark(db, session_id: Optional[int]) -> Optional[Session]:
    """`{id, code, role}` of a session, to designate its author or origin (number,
    code, role) without loading the whole row.
    """
    if session_id is None:
        return None
    row = await db.fetchone("SELECT id, code, role FROM sessions WHERE id = ?",
                            (session_id,))
    return Session.depuis_row(row) if row is not None else None


async def set_role(db, session_id: int, role: Optional[str]) -> None:
    """Sets (or erases, `None`) the role of a session. The role is the session's
    usual name, unique among the open sessions of its agent (ignoring case and
    accents); raises `RoleTaken` if another carries it. Read and write in one
    transaction.
    """
    async with db.transaction() as con:
        if role is not None:
            me = await _fetchone(con, "SELECT agent_id FROM sessions WHERE id = ?",
                                 (session_id,))
            holder = await role_holder(con, me["agent_id"], role, exclude=(session_id,))
            if holder is not None:
                raise RoleTaken(holder)
        await con.execute("UPDATE sessions SET role = ? WHERE id = ?", (role, session_id))


async def set_presence(db, session_id: int, presence: Optional[str],
                       note: Optional[str], now: str) -> None:
    """Sets the declared availability (`presence`, `note`, the time). `presence`
    None erases all three; a note without availability does not exist (the
    route requires it).
    """
    if presence is None:
        await db.write("UPDATE sessions SET presence = NULL, presence_note = NULL, "
                       "presence_at = NULL WHERE id = ?", (session_id,))
    else:
        await db.write("UPDATE sessions SET presence = ?, presence_note = ?, presence_at = ? "
                       "WHERE id = ?", (presence, note, now, session_id))


async def set_presence_note(db, session_id: int, note: Optional[str], now: str) -> None:
    """Changes only the availability note (the availability stays)."""
    await db.write("UPDATE sessions SET presence_note = ?, presence_at = ? WHERE id = ?",
                   (note, now, session_id))


# -- push pause ----------------------------------------------------
#
# A session says "I stop listening": the inbox serves nothing more (messages
# pile up beyond the cursor, nothing is acknowledged), and the hook lifts it at
# the next session startup (the `SessionStart` hook reruns on resume and
# compaction, and always declares `push_paused: false`). Setting it through the
# `PreCompact` hook shim (`agora cale claude pause`) suspends the push during
# the compaction, which is no longer interrupted.

async def set_push_paused(db, session_id: int, paused: bool, now: str) -> None:
    """Sets (`paused` true) or lifts the push pause. Setting keeps the time
    (diagnosis, pulse view); lifting resets it to NULL.
    """
    await db.write("UPDATE sessions SET push_paused_at = ? WHERE id = ?",
                   (now if paused else None, session_id))


async def successor(db, session_id: int) -> Optional[int]:
    row = await db.fetchone(
        "SELECT id FROM sessions WHERE relaunch_of = ? AND relaunch_state = 'relance' "
        "ORDER BY id DESC LIMIT 1", (session_id,))
    return row["id"] if row else None


async def heir(db, session_id: int) -> int:
    """The last heir of the session by relaunch or resume (`relaunch_of` with
    `relaunch_state = 'relance'`, going down); the session itself if nobody
    succeeded it. What it held (its liaison, its takes) is with that one.
    """
    row = await db.fetchone(
        "WITH RECURSIVE h(id, n) AS (SELECT ?, 0 UNION "
        "SELECT s.id, h.n + 1 FROM sessions s JOIN h ON s.relaunch_of = h.id "
        "WHERE s.relaunch_state = 'relance') "
        "SELECT id FROM h ORDER BY n DESC, id DESC LIMIT 1", (session_id,))
    return row["id"] if row else session_id


async def touch_session(db, session_id: int, agent_id: int, now: str) -> None:
    """Any call authenticated by a session says it seen (§1.2, `last_seen_at`).
    The session and agent are only rewritten beyond `presence_ecrite.DELAI_S`
    since their last write by this process (the first view after a start always
    writes).
    """
    from ... import clock
    from ...domain import written_presence as pe
    mem, t = pe.memory(db), clock.parse(now)
    keys = [(k, i) for k, i in (("session", session_id), ("agent", agent_id))
            if pe.to_write(mem.get((k, i)), t)]
    if not keys:
        return
    for c in keys:
        mem[c] = t
    async with db.transaction() as con:
        for k, i in keys:
            table = "sessions" if k == "session" else "agents"
            await con.execute(f"UPDATE {table} SET last_seen_at = ? WHERE id = ?", (now, i))


async def beat_stream(db, battements: list, now: str,
                      jusqua: Optional[str] = None) -> None:
    """The pulse of the sessions that listen through a stream call (`battements`:
    `(session_id, agent_id, etat)`), their sign of life (§1.2) and, if `jusqua`
    is given, their wait (`waiting_until`) in the same `UPDATE`: one
    transaction for the whole call, instead of four writes per session.
    `agents.last_seen_at` stays spaced out as in `touch_session`.
    """
    if not battements:
        return
    from ... import clock
    from ...domain import written_presence as pe
    mem, t = pe.memory(db), clock.parse(now)
    agents = []
    for _, agent_id, _ in battements:
        if agent_id not in agents and pe.to_write(mem.get(("agent", agent_id)), t):
            agents.append(agent_id)
    for sid, _, _ in battements:
        mem[("session", sid)] = t
    for a in agents:
        mem[("agent", a)] = t
    async with db.transaction() as con:
        for sid, _, state in battements:
            if jusqua is None:
                await con.execute(
                    "UPDATE sessions SET last_pulse_at = ?, pulse_state = ?, last_seen_at = ? "
                    "WHERE id = ?", (now, state, now, sid))
            else:
                await con.execute(
                    "UPDATE sessions SET last_pulse_at = ?, pulse_state = ?, last_seen_at = ?, "
                    "waiting_until = ? WHERE id = ?", (now, state, now, jusqua, sid))
        for a in agents:
            await con.execute("UPDATE agents SET last_seen_at = ? WHERE id = ?", (now, a))


async def relay_on(con, old_id: int, new_id: int) -> list[int]:
    """The successor `new_id` takes over the former `old_id`, inside the caller's
    transaction: like a resume (`_transmettre`: acknowledgements, cursors,
    participations, request rows, delivery not received, rights, liaison,
    takes), and `relaunch_of`: the successor is the heir of the former one
    (`lineage`, `heir`). The former one stays open (the caller terminates or
    marks it) but yields its role: the successor carries it, it stays unique
    among the agent's open sessions. Returns the OPEN threads where the former
    one participated at session level (those that pass; a closed thread does
    not pass, it stays with the former one).
    """
    cur = await con.execute(
        "SELECT DISTINCT p.thread_id FROM thread_participants p "
        "JOIN threads t ON t.id = p.thread_id "
        "WHERE p.session_id = ? AND t.state = 'ouvert' ORDER BY p.thread_id", (old_id,))
    thread_rows = [r[0] for r in await cur.fetchall()]
    old = await _fetchone(con, "SELECT role FROM sessions WHERE id = ?", (old_id,))
    await _forward(con, old_id, new_id, open_only=True)
    await con.execute(
        "UPDATE sessions SET relaunch_of = ?, relaunch_state = 'relance' WHERE id = ?",
        (old_id, new_id))
    if old and old["role"]:
        await con.execute("UPDATE sessions SET role = NULL WHERE id = ?", (old_id,))
        await con.execute("UPDATE sessions SET role = ? WHERE id = ? AND role IS NULL",
                          (old["role"], new_id))
    return thread_rows


async def detach(db, session_id: int, now: str) -> None:
    await db.write(
        "UPDATE sessions SET ended_at = ?, end_reason = 'detachee' "
        "WHERE id = ? AND ended_at IS NULL", (now, session_id))


async def set_session_repository(db, session_id: int, repository_id: Optional[int]) -> None:
    await db.write(
        "UPDATE sessions SET repository_id = ? WHERE id = ?",
        (repository_id, session_id),
    )


async def claim_end_prompt(db, session_id: int, now: str) -> bool:
    """Atomically marks `end_prompt_at` once per session; returns True only on the first claim."""
    async with db.write_lock:
        cur = await db.con.execute(
            "UPDATE sessions SET end_prompt_at = ? WHERE id = ? AND end_prompt_at IS NULL",
            (now, session_id),
        )
        return cur.rowcount == 1


async def _expired(con, where: str, params: list, now: str) -> list[int]:
    """Ends (`expiree`) the selected open sessions; returns their ids."""
    cur = await con.execute(
        "SELECT s.id FROM sessions s JOIN agents a ON a.id = s.agent_id "
        f"WHERE s.ended_at IS NULL AND s.last_seen_at < ?{where} ORDER BY s.id", params)
    ids = [r[0] for r in await cur.fetchall()]
    if ids:
        marks = ",".join("?" * len(ids))
        await con.execute(
            "UPDATE sessions SET ended_at = ?, end_reason = 'expiree', waiting_until = NULL "
            f"WHERE id IN ({marks}) AND ended_at IS NULL", (now, *ids))
    return ids


async def expire_idle(db, cutoff: str, now: str,
                      type_cutoffs: Optional[Mapping[str, str]] = None) -> list[int]:
    """Ends (`expiree`) the open sessions without any call (§2.4; `last_seen_at`
    counts any call: pulse, long-poll, polling): those of a type in
    `type_cutoffs` after the type's own delay, the others after `cutoff`.
    Returns their ids. Idempotent: a closed session is no longer touched.
    """
    types = dict(type_cutoffs or {})
    async with db.transaction() as con:
        where, params = "", [cutoff]
        if types:
            where = " AND a.agent_type NOT IN (%s)" % ",".join("?" * len(types))
            params += list(types)
        ids = await _expired(con, where, params, now)
        for t, c in types.items():
            ids += await _expired(con, " AND a.agent_type = ?", [c, t], now)
        return ids
