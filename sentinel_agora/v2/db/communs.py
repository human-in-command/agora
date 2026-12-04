"""SQL fragments shared between modules of `db/` (the join `agents JOIN machines`
was copied some fifty times across some fifteen files of `db/`).

A neutral module, without state or logic: only query fragments as constants, so
that every module of `db/` that joins an agent to its machine writes the same
thing. The other modules of `db/` can use it the same way.
"""

from __future__ import annotations

# `agents a JOIN machines m ON m.id = a.machine_id`: the machine alias is
# always `m` (or `mc` in a context that already has an `m`); a caller needing
# another alias writes the join itself.
AGENTS_MACHINES = "agents a JOIN machines m ON m.id = a.machine_id"

# The most frequent shape: a session, its agent, its machine. The agent and
# machine of a session `s` already in the query.
JOINT_AGENT_DE_SESSION = "JOIN agents a ON a.id = s.agent_id JOIN machines m ON m.id = a.machine_id"

SESSIONS_AGENTS_MACHINES = f"FROM sessions s {JOINT_AGENT_DE_SESSION}"

# The owner of an agent `a` whose machine is `m`: the user of its human row,
# otherwise that of its machine (rule 1 of the glossary; the same expression as
# `db/threads/thread_scope`, alias `m`). A session belongs to its agent's owner.
PROPRIETAIRE_AGENT = "CASE WHEN a.user_id IS NOT NULL THEN a.user_id ELSE m.owner_user_id END"
