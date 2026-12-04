"""The display of a send (v67): the message column and the sender's defaults. Pure
rules: `domain/affichage.py`.

Three columns added with ALTER, NULL everywhere at migration:

- `messages.affichage`: that of the message that carries an attachment,
  announces a document or a review deck, frozen at send time. NULL: an earlier
  message, read as `ligne`, or a message that carries nothing;
- `users.affichage`: the user's preference, the default of what their human
  sends from the interface (`/v2/ui/moi/affichage`);
- `agents.affichage`: an agent's default, for all its sessions
  (`/v2/moi/affichage`, `agora affichage`).

A NULL default means `ligne`.
"""

from __future__ import annotations

from typing import Optional

_CHECK = "CHECK (affichage IS NULL OR affichage IN ('ligne','grand'))"

SQL_V67 = (
    f"ALTER TABLE messages ADD COLUMN affichage TEXT {_CHECK}",
    f"ALTER TABLE users ADD COLUMN affichage TEXT {_CHECK}",
    f"ALTER TABLE agents ADD COLUMN affichage TEXT {_CHECK}",
)


async def default_human(db, user_id: Optional[int]) -> Optional[str]:
    if user_id is None:
        return None
    row = await db.fetchone("SELECT display AS affichage FROM users WHERE id = ?", (user_id,))
    return row["affichage"] if row else None


async def set_human(db, user_id: int, affichage: str) -> None:
    await db.write("UPDATE users SET display = ? WHERE id = ?", (affichage, user_id))


async def default_agent(db, agent_id: Optional[int]) -> Optional[str]:
    if agent_id is None:
        return None
    row = await db.fetchone("SELECT display AS affichage FROM agents WHERE id = ?", (agent_id,))
    return row["affichage"] if row else None


async def set_agent(db, agent_id: int, affichage: str) -> None:
    await db.write("UPDATE agents SET display = ? WHERE id = ?", (affichage, agent_id))
