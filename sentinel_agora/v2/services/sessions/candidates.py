""""Who am I": `GET /v2/sessions/candidates`. See `services/sessions/__init__.py`
for the overview of the package.
"""

from typing import Optional

from .... import naming
from ... import clock
from ...db import identities
from ...domain import pulse as pulse_rules


async def list_candidates(db, config, machine_id: int, agent_type: Optional[str],
                    repo: Optional[str], limit: int, offset: int) -> tuple[list, int]:
    """The live (non-closed) sessions of this machine (filtered by `agent_type`
    and `repo`, normalized as at declaration), most recent first, with their
    code, role, adapter and their 3 latest messages. Returns `(items, total)`.
    """
    repo_n = naming.normalize_repository(repo.strip()) if repo and repo.strip() else None
    total = await identities.who_count(db, machine_id, agent_type, repo_n)
    rows = await identities.who_page(db, machine_id, agent_type, repo_n, limit, offset)
    now, window = clock.now_dt(), config.pulse.window_s
    items = []
    for r in rows:
        inactive = config.sessions.inactive_after_min(r.agent_type)
        msgs = [{
            "id": x["id"],
            "thread": {"id": x["thread_id"], "subject": x["thread_subject"]},
            "created_at": x["created_at"],
            "line": " ".join(x["content"].split("\n", 1)[0].split())[:120],
        } for x in await identities.last_messages(db, r.id)]
        # `pulse_rules.reveil`/`session_state` stay generic (Mapping): bridge
        # through `vars()`.
        rm = vars(r)
        items.append({
            "session_id": r.id, "code": r.code, "role": r.role,
            "started_at": r.started_at, "last_seen_at": r.last_seen_at,
            "last_pulse_at": r.last_pulse_at, "adapter": r.adapter,
            # The deduced mode (connector declaration, delivering process that
            # beats, otherwise the set mode).
            "wake_mode": pulse_rules.wakeup(now, rm, window).mode,
            "state": pulse_rules.session_state(now, rm, window, inactive),
            "identity": {"handle": identities.handle(r.name, r.machine),
                         "name": r.name, "machine": r.machine,
                         "agent_type": r.agent_type, "repo": r.repo},
            "messages": msgs,
        })
    return items, total
