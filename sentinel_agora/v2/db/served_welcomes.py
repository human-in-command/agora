"""The welcome served to each session (v76): the text the machine's connector
actually served to the tool at startup (full sheet, short sheet for lack of
room, or one line), measured against the tool's cap. One row per session: the
latest welcome replaces the previous one.

Nothing recomposes it: it is what the tool received, not what the sheet would
render now. It is read back with `agora fiche --servie` (`GET
/v2/sessions/{id}/accueil`); the connector pushes it (`PUT
/v2/poste/sessions/{id}/accueil`).
"""

from __future__ import annotations

from typing import Optional

# The text kept at most: a served sheet holds in ~5,000 characters, a sheet the
# tool does not bound (unknown cap) may go further.
TEXTE_MAX = 64000
TOOL_MAX = 40
SOURCE_MAX = 20

# One statement per line: the migration runs them one by one in ITS
# transaction, a new database receives them in the full script.
SQL_V76 = (
    f"""CREATE TABLE accueils_servis (
    session_id          INTEGER PRIMARY KEY REFERENCES sessions(id),
    outil               TEXT NOT NULL CHECK (length(outil) BETWEEN 1 AND {TOOL_MAX}),
    source              TEXT NOT NULL CHECK (length(source) BETWEEN 1 AND {SOURCE_MAX}),
    texte               TEXT NOT NULL CHECK (length(texte) <= {TEXTE_MAX}),
    caracteres          INTEGER NOT NULL CHECK (caracteres >= 0),
    octets              INTEGER NOT NULL CHECK (octets >= 0),
    plafond_caracteres  INTEGER NOT NULL CHECK (plafond_caracteres >= 0),
    plafond_octets      INTEGER NOT NULL CHECK (plafond_octets >= 0),
    courte              INTEGER NOT NULL CHECK (courte IN (0, 1)),
    servi_le            TEXT NOT NULL
) STRICT""",
)

TABLES_V76 = ("accueils_servis",)
COLUMNS = ("session_id", "outil", "source", "texte", "caracteres", "octets",
            "plafond_caracteres", "plafond_octets", "courte", "servi_le")
# The same columns as the table names them, in the same order.
_STORED = ("session_id", "tool", "source", "body", "characters", "bytes",
           "max_characters", "max_bytes", "short", "served_at")


async def replace_existing(db, session_id: int, to: dict, served_at: str) -> None:
    """Sets the served welcome of the session (already validated), replacing the
    previous one if there was one.
    """
    value_list = (session_id, to["outil"], to["source"], to["texte"], to["caracteres"], to["octets"],
               to["plafond_caracteres"], to["plafond_octets"], int(bool(to["courte"])), served_at)
    await db.write(
        f"INSERT OR REPLACE INTO served_welcomes ({', '.join(_STORED)}) "
        f"VALUES ({', '.join('?' for _ in COLUMNS)})", value_list)


async def of_session(db, session_id: int) -> Optional[dict]:
    """The served welcome of the session, None if the connector has not pushed
    any.
    """
    r = await db.fetchone(
        f"SELECT {', '.join(f'{s} AS {c}' for s, c in zip(_STORED, COLUMNS))} FROM served_welcomes WHERE session_id = ?", (session_id,))
    if r is None:
        return None
    return {**r, "courte": bool(r["courte"])}
