"""Working documents made of blocks (v56): the tables and their accesses. The
rules (bounds, expected version, rights, order) are pure: `domain/decks.py`.

- `documents_travail`: the document, attached to a thread: title, owner (the
  agent who opened it). The archive of the whole document is `archive_le` /
  `archive_par` (v60), not `archived_at` (planned column, not written; blocks
  keep their own).
- `blocs`: stable identifier (the id), position (dense, 1..n, archived ones
  included: an archived block keeps its place), type `texte` (Markdown) or
  `piece` (a thread attachment, with its caption), author, owner, last write,
  current version, archive. `section` and `statut` wait for later parts (NULL,
  without CHECK: their values will be decided in the domain, no rebuild to
  expect). `thread_id` is copied from the document: the block is found and
  guarded by its thread.
- `blocs_versions`: each write (add, edit, move, archiving) leaves the block's
  state after it, under its version. Nothing is erased.

(v57) `blocs_versions` rebuilt: its action CHECK knows `statut`, and each
version keeps the block status after it; earlier blocks (NULL status) become
`a_voir` ("to review"), like a new block. The table `blocs_remarques`: remarks
on a block (human or agent), attached to the block and copied from its thread,
without version: they do not change the block. (v61) A global remark has NULL
`bloc_id` and is attached to the document (`document_id`).

(v65) `blocs` admits the type `section` and loses the column `section` (never
written); `blocs_versions` knows the action `restauration` and
`proposition_id`; `blocs_propositions` keeps the proposals on another's block
(`domain/proposals.py`). (v65) `documents_travail.choix`, the choices of a
document to decide (NULL: the default ones).

(v66) `blocs_remarques.ancre` and `ancre_version`, the passage a block remark
targets and the block version at its creation (`domain/anchors.py`). "Resolved"
(v67): `resolue_le` and `resolue_par` (`domain/resolution.py`).

Every write of an existing block happens in ONE transaction that re-reads the
block and submits it to `verifier` (expected version, archived, rights) before
writing: the read and write are atomic (BEGIN IMMEDIATE, under the write lock),
two writes on the same version do not both pass.
"""

from __future__ import annotations

import json
import os
from pathlib import Path
from typing import Callable, Iterable, Optional

from . import messages
from . import attachments as dpieces
from .window import window_id
from ..domain import proposals as dp
from ..domain import decks as dt
from ..domain.declaration import HUMAN_TYPE

# One statement per line: the migration runs them one by one in ITS
# transaction, a new database receives them in the full script.
SQL_V56 = (
    f"""CREATE TABLE documents_travail (
    id              INTEGER PRIMARY KEY,
    thread_id       INTEGER NOT NULL REFERENCES threads(id),
    title           TEXT NOT NULL CHECK (length(title) BETWEEN 1 AND {dt.TITLE_MAX}),
    owner_agent     INTEGER NOT NULL REFERENCES agents(id),
    created_session INTEGER REFERENCES sessions(id),
    created_at      TEXT NOT NULL,
    archived_at     TEXT,
    archived_by     INTEGER REFERENCES agents(id)
) STRICT""",
    "CREATE INDEX ix_documents_travail_fil ON documents_travail(thread_id, id)",
    f"""CREATE TABLE blocs (
    id              INTEGER PRIMARY KEY,
    document_id     INTEGER NOT NULL REFERENCES documents_travail(id),
    thread_id       INTEGER NOT NULL REFERENCES threads(id),
    position        INTEGER NOT NULL CHECK (position >= 1),
    type            TEXT NOT NULL CHECK (type IN ('texte','piece')),
    contenu         TEXT CHECK (contenu IS NULL OR length(contenu) BETWEEN 1 AND {dt.CONTENT_MAX}),
    piece_id        INTEGER REFERENCES pieces(id),
    legende         TEXT CHECK (legende IS NULL OR length(legende) BETWEEN 1 AND {dt.CAPTION_MAX}),
    section         TEXT,
    statut          TEXT,
    version         INTEGER NOT NULL CHECK (version >= 1),
    created_by      INTEGER NOT NULL REFERENCES agents(id),
    created_session INTEGER REFERENCES sessions(id),
    created_at      TEXT NOT NULL,
    owner_agent     INTEGER NOT NULL REFERENCES agents(id),
    updated_by      INTEGER NOT NULL REFERENCES agents(id),
    updated_session INTEGER REFERENCES sessions(id),
    updated_at      TEXT NOT NULL,
    archived_at     TEXT,
    archived_by     INTEGER REFERENCES agents(id),
    -- Motifs de la garde anti-secrets couverts par l'echappatoire, en JSON
    -- (patron de `documents.secret_like`), cumules au fil des versions.
    secret_like     TEXT,
    CHECK ((type = 'texte' AND contenu IS NOT NULL AND piece_id IS NULL AND legende IS NULL)
        OR (type = 'piece' AND contenu IS NULL AND piece_id IS NOT NULL))
) STRICT""",
    "CREATE INDEX ix_blocs_document ON blocs(document_id, position)",
    f"""CREATE TABLE blocs_versions (
    bloc_id         INTEGER NOT NULL REFERENCES blocs(id),
    version         INTEGER NOT NULL CHECK (version >= 1),
    geste           TEXT NOT NULL CHECK (geste IN ({', '.join(repr(g) for g in dt.OPERATIONS_V57)})),
    contenu         TEXT,
    piece_id        INTEGER REFERENCES pieces(id),
    legende         TEXT,
    position        INTEGER NOT NULL,
    archive         INTEGER NOT NULL CHECK (archive IN (0, 1)),
    par_agent       INTEGER NOT NULL REFERENCES agents(id),
    par_session     INTEGER REFERENCES sessions(id),
    le              TEXT NOT NULL,
    PRIMARY KEY (bloc_id, version)
) STRICT""",
)

TABLES_V56 = ("documents_travail", "blocs", "blocs_versions")

# The columns of `blocs_versions` from before v57, taken over as is.
_VERSIONS_COLS_V56 = ("bloc_id", "version", "geste", "contenu", "piece_id", "legende",
                      "position", "archive", "par_agent", "par_session", "le")

# Nothing references `blocs_versions`, it is rebuilt through a new table
# (SQLite does not change a CHECK in place). The same statements for the
# migration and for the new database (which starts from the v56 shape, empty).
SQL_V57 = (
    f"""CREATE TABLE blocs_versions_v57 (
    bloc_id         INTEGER NOT NULL REFERENCES blocs(id),
    version         INTEGER NOT NULL CHECK (version >= 1),
    geste           TEXT NOT NULL CHECK (geste IN ({', '.join(repr(g) for g in dt.OPERATIONS_V57)})),
    contenu         TEXT,
    piece_id        INTEGER REFERENCES pieces(id),
    legende         TEXT,
    position        INTEGER NOT NULL,
    archive         INTEGER NOT NULL CHECK (archive IN (0, 1)),
    -- Le statut du bloc apres cette version (sans CHECK, comme
    -- `blocs.statut` : la liste vit dans `domain/decks.STATUTS`).
    statut          TEXT,
    par_agent       INTEGER NOT NULL REFERENCES agents(id),
    par_session     INTEGER REFERENCES sessions(id),
    le              TEXT NOT NULL,
    PRIMARY KEY (bloc_id, version)
) STRICT""",
    f"INSERT INTO blocs_versions_v57 ({', '.join(_VERSIONS_COLS_V56)}, statut) "
    f"SELECT {', '.join(_VERSIONS_COLS_V56)}, '{dt.STATUS_NEW}' FROM blocs_versions",
    "DROP TABLE blocs_versions",
    "ALTER TABLE blocs_versions_v57 RENAME TO blocs_versions",
    f"UPDATE blocs SET statut = '{dt.STATUS_NEW}' WHERE statut IS NULL",
    f"""CREATE TABLE blocs_remarques (
    id              INTEGER PRIMARY KEY,
    bloc_id         INTEGER NOT NULL REFERENCES blocs(id),
    thread_id       INTEGER NOT NULL REFERENCES threads(id),
    texte           TEXT NOT NULL CHECK (length(texte) BETWEEN 1 AND {dt.REMARK_MAX}),
    par_agent       INTEGER NOT NULL REFERENCES agents(id),
    par_session     INTEGER REFERENCES sessions(id),
    le              TEXT NOT NULL,
    -- Motifs de la garde anti-secrets couverts par l'echappatoire, en JSON.
    secret_like     TEXT
) STRICT""",
    "CREATE INDEX ix_blocs_remarques_bloc ON blocs_remarques(bloc_id, id)",
)

TABLES_V57 = ("blocs_remarques",)

# (v61) A remark may target no block. SQLite does not remove a NOT NULL through
# ALTER: the table is rebuilt, the rows taken over (same id, same block,
# `document_id` taken from the block). Nothing references `blocs_remarques`.
SQL_V61 = (
    f"""CREATE TABLE blocs_remarques_v61 (
    id              INTEGER PRIMARY KEY,
    -- NULL : remarque globale du document, sans bloc.
    bloc_id         INTEGER REFERENCES blocs(id),
    document_id     INTEGER NOT NULL REFERENCES documents_travail(id),
    thread_id       INTEGER NOT NULL REFERENCES threads(id),
    texte           TEXT NOT NULL CHECK (length(texte) BETWEEN 1 AND {dt.REMARK_MAX}),
    par_agent       INTEGER NOT NULL REFERENCES agents(id),
    par_session     INTEGER REFERENCES sessions(id),
    le              TEXT NOT NULL,
    secret_like     TEXT
) STRICT""",
    "INSERT INTO blocs_remarques_v61 (id, bloc_id, document_id, thread_id, texte, par_agent, "
    "par_session, le, secret_like) SELECT r.id, r.bloc_id, b.document_id, r.thread_id, r.texte, "
    "r.par_agent, r.par_session, r.le, r.secret_like FROM blocs_remarques r "
    "JOIN blocs b ON b.id = r.bloc_id",
    "DROP TABLE blocs_remarques",
    "ALTER TABLE blocs_remarques_v61 RENAME TO blocs_remarques",
    "CREATE INDEX ix_blocs_remarques_bloc ON blocs_remarques(bloc_id, id)",
    "CREATE INDEX ix_blocs_remarques_document ON blocs_remarques(document_id, id)",
)

# (v62) `nature` on the working document, and the mapping
# `documents.travail_id`. Additive: earlier working documents are `trancher` by
# default. The rebuild of `blocs` (the content CHECK moves to `CONTENU_MAX`) is
# not in `full_sql`: a new database already creates `blocs` with the right cap
# (`SQL_V56`). It only serves the migration of a database where the CHECK is
# still at 32,000.
SQL_V62 = (
    f"ALTER TABLE documents_travail ADD COLUMN nature TEXT NOT NULL "
    f"DEFAULT '{dt.NATURE_SETTLE}' "
    f"CHECK (nature IN ({', '.join(repr(n) for n in dt.NATURE_KINDS)}))",
    "ALTER TABLE documents ADD COLUMN travail_id INTEGER REFERENCES documents_travail(id)",
)

_BLOCK_COLS = (
    "id", "document_id", "thread_id", "position", "type", "contenu", "piece_id",
    "legende", "section", "statut", "version", "created_by", "created_session",
    "created_at", "owner_agent", "updated_by", "updated_session", "updated_at",
    "archived_at", "archived_by", "secret_like",
)

_CREATE_BLOCKS_V62 = next(
    s for s in SQL_V56 if s.startswith("CREATE TABLE blocs (")
).replace("CREATE TABLE blocs (", "CREATE TABLE blocs_v62 (", 1)

SQL_V62_BLOCKS = (
    _CREATE_BLOCKS_V62,
    f"INSERT INTO blocs_v62 ({', '.join(_BLOCK_COLS)}) "
    f"SELECT {', '.join(_BLOCK_COLS)} FROM blocs",
    "DROP TABLE blocs",
    "ALTER TABLE blocs_v62 RENAME TO blocs",
    "CREATE INDEX ix_blocs_document ON blocs(document_id, position)",
)

# (v60) The archive of the whole document, additive. NULL: live. `archive_par`:
# the displayed name at the time of the action. Distinct from `archived_at`
# (planned column, not written) and from a block's archive.
SQL_V60 = (
    "ALTER TABLE documents_travail ADD COLUMN archive_le TEXT",
    "ALTER TABLE documents_travail ADD COLUMN archive_par TEXT",
)

# (v65) `blocs` rebuilt: the `section` type (a text, without attachment or
# caption; its bounds live in the domain) and no more `section` column, never
# written. `blocs_versions` rebuilt KEEPING ITS ROWIDs (the marker of
# `lectures_travail`): the action `restauration` and `proposition_id`, the
# proposal a version applies. `blocs_propositions`: the proposals on another's
# block. The migration runs `SQL_V65_PROPOSITIONS` and `SQL_V65_COPIE`,
# compares the copies with the original tables, then `SQL_V65_BASCULE`; a new
# database receives the same statements (`SQL_V65`) on empty tables.
_BLOCK_COLS_V65 = tuple(c for c in _BLOCK_COLS if c != "section")
_VERSIONS_COLS_V57 = (*_VERSIONS_COLS_V56[:-3], "statut", *_VERSIONS_COLS_V56[-3:])

SQL_V65_COPY = (
    f"""CREATE TABLE blocs_v65 (
    id              INTEGER PRIMARY KEY,
    document_id     INTEGER NOT NULL REFERENCES documents_travail(id),
    thread_id       INTEGER NOT NULL REFERENCES threads(id),
    position        INTEGER NOT NULL CHECK (position >= 1),
    type            TEXT NOT NULL CHECK (type IN ('texte','piece','{dt.TYPE_SECTION}')),
    contenu         TEXT CHECK (contenu IS NULL OR length(contenu) BETWEEN 1 AND {dt.CONTENT_MAX}),
    piece_id        INTEGER REFERENCES pieces(id),
    legende         TEXT CHECK (legende IS NULL OR length(legende) BETWEEN 1 AND {dt.CAPTION_MAX}),
    -- Sans CHECK : la liste vit dans `domain/decks.STATUTS` ; NULL pour
    -- une section, qui ne se tranche pas.
    statut          TEXT,
    version         INTEGER NOT NULL CHECK (version >= 1),
    created_by      INTEGER NOT NULL REFERENCES agents(id),
    created_session INTEGER REFERENCES sessions(id),
    created_at      TEXT NOT NULL,
    owner_agent     INTEGER NOT NULL REFERENCES agents(id),
    updated_by      INTEGER NOT NULL REFERENCES agents(id),
    updated_session INTEGER REFERENCES sessions(id),
    updated_at      TEXT NOT NULL,
    archived_at     TEXT,
    archived_by     INTEGER REFERENCES agents(id),
    secret_like     TEXT,
    CHECK ((type IN ('texte','{dt.TYPE_SECTION}') AND contenu IS NOT NULL AND piece_id IS NULL
            AND legende IS NULL)
        OR (type = 'piece' AND contenu IS NULL AND piece_id IS NOT NULL))
) STRICT""",
    f"INSERT INTO blocs_v65 ({', '.join(_BLOCK_COLS_V65)}) "
    f"SELECT {', '.join(_BLOCK_COLS_V65)} FROM blocs",
    f"""CREATE TABLE blocs_versions_v65 (
    bloc_id         INTEGER NOT NULL REFERENCES blocs(id),
    version         INTEGER NOT NULL CHECK (version >= 1),
    geste           TEXT NOT NULL CHECK (geste IN ({', '.join(repr(g) for g in dt.OPERATIONS)})),
    contenu         TEXT,
    piece_id        INTEGER REFERENCES pieces(id),
    legende         TEXT,
    position        INTEGER NOT NULL,
    archive         INTEGER NOT NULL CHECK (archive IN (0, 1)),
    statut          TEXT,
    -- La proposition que cette version applique, ou NULL.
    proposition_id  INTEGER REFERENCES blocs_propositions(id),
    par_agent       INTEGER NOT NULL REFERENCES agents(id),
    par_session     INTEGER REFERENCES sessions(id),
    le              TEXT NOT NULL,
    PRIMARY KEY (bloc_id, version)
) STRICT""",
    f"INSERT INTO blocs_versions_v65 (rowid, {', '.join(_VERSIONS_COLS_V57)}) "
    f"SELECT rowid, {', '.join(_VERSIONS_COLS_V57)} FROM blocs_versions",
)

SQL_V65_SWITCH = (
    "DROP TABLE blocs",
    "ALTER TABLE blocs_v65 RENAME TO blocs",
    "CREATE INDEX ix_blocs_document ON blocs(document_id, position)",
    "DROP TABLE blocs_versions",
    "ALTER TABLE blocs_versions_v65 RENAME TO blocs_versions",
)

SQL_V65_PROPOSALS = (
    f"""CREATE TABLE blocs_propositions (
    id               INTEGER PRIMARY KEY,
    bloc_id          INTEGER NOT NULL REFERENCES blocs(id),
    document_id      INTEGER NOT NULL REFERENCES documents_travail(id),
    thread_id        INTEGER NOT NULL REFERENCES threads(id),
    geste            TEXT NOT NULL CHECK (geste IN ({', '.join(repr(g) for g in dp.OPERATIONS)})),
    -- Le texte propose (bloc texte ou section) ; la legende proposee (bloc
    -- piece, NULL : l'effacer). Rien pour un archivage.
    contenu          TEXT CHECK (contenu IS NULL OR length(contenu) BETWEEN 1 AND {dt.CONTENT_MAX}),
    legende          TEXT CHECK (legende IS NULL OR length(legende) BETWEEN 1 AND {dt.CAPTION_MAX}),
    motif            TEXT CHECK (motif IS NULL OR length(motif) BETWEEN 1 AND {dp.REASON_MAX}),
    -- La version du bloc que le proposant a lue.
    version_base     INTEGER NOT NULL CHECK (version_base >= 1),
    etat             TEXT NOT NULL CHECK (etat IN ({', '.join(repr(e) for e in dp.STATES)})),
    par_agent        INTEGER NOT NULL REFERENCES agents(id),
    par_session      INTEGER REFERENCES sessions(id),
    le               TEXT NOT NULL,
    -- Qui l'a acceptee, refusee ou retiree, et quand.
    decide_par       INTEGER REFERENCES agents(id),
    decide_session   INTEGER REFERENCES sessions(id),
    decide_le        TEXT,
    raison           TEXT CHECK (raison IS NULL OR length(raison) BETWEEN 1 AND {dp.REASON_MAX}),
    -- La version du bloc ecrite par l'acceptation.
    version_resultat INTEGER CHECK (version_resultat IS NULL OR version_resultat > version_base),
    secret_like      TEXT,
    CHECK ((etat = '{dp.OPEN}') = (decide_le IS NULL AND decide_par IS NULL)),
    CHECK ((etat = '{dp.ACCEPTED}') = (version_resultat IS NOT NULL)),
    CHECK (geste = 'modification' OR (contenu IS NULL AND legende IS NULL))
) STRICT""",
    "CREATE INDEX ix_blocs_propositions_bloc ON blocs_propositions(bloc_id, id)",
    "CREATE INDEX ix_blocs_propositions_document ON blocs_propositions(document_id, etat, id)",
    "CREATE UNIQUE INDEX ux_blocs_propositions_ouverte ON blocs_propositions(bloc_id, par_agent) "
    f"WHERE etat = '{dp.OPEN}'",
)

# The choices of a document to decide, in JSON (`[{cle, libelle, reprise}]`).
# NULL: the default choices, the earlier ones (kept, to redo, discarded);
# already set statuses remain valid.
SQL_V65_CHOICE = (
    "ALTER TABLE documents_travail ADD COLUMN choix TEXT "
    "CHECK (choix IS NULL OR json_valid(choix))",
)

# (The user's decision: nothing is deleted, everything is archived.) An
# attachment is archived, a message is hidden: hidden by default, retrievable.
# `archive_par`: the handle of whoever did it, like `documents.archive_par`.
SQL_V65_ARCHIVES = (
    "ALTER TABLE pieces ADD COLUMN archive_le TEXT",
    "ALTER TABLE pieces ADD COLUMN archive_par TEXT",
    "ALTER TABLE messages ADD COLUMN archive_le TEXT",
    "ALTER TABLE messages ADD COLUMN archive_par TEXT",
)

# `blocs_propositions` first: the copy of `blocs_versions` references it, and
# SQLite refuses to insert into it (even zero rows) as long as it does not
# exist.
SQL_V65 = (SQL_V65_PROPOSALS + SQL_V65_COPY + SQL_V65_SWITCH + SQL_V65_CHOICE
           + SQL_V65_ARCHIVES)

# (original table, its copy, the columns they must have equal): the migration
# compares them before `SQL_V65_BASCULE`.
COPIES_V65 = (
    ("blocs", "blocs_v65", _BLOCK_COLS_V65),
    ("blocs_versions", "blocs_versions_v65", ("rowid", *_VERSIONS_COLS_V57)),
)

TABLES_V65 = ("blocs_propositions",)

# (v66) The anchor of a block remark, additive. `ancre`: `{citation, avant,
# apres}` as JSON, the passage as rendered on screen; `ancre_version`: the
# block version at the creation of the remark. NULL everywhere: a remark
# without anchor (all earlier ones, the global ones).
SQL_V66 = (
    "ALTER TABLE blocs_remarques ADD COLUMN ancre TEXT "
    "CHECK (ancre IS NULL OR json_valid(ancre))",
    "ALTER TABLE blocs_remarques ADD COLUMN ancre_version INTEGER "
    "CHECK (ancre_version IS NULL OR ancre_version >= 1)",
)

# "Resolved" (v67): a resolved remark, additive. `resolue_le`: the instant of
# the action; `resolue_par`: who did it, the displayed name at the time of the
# action (like `archive_par`). NULL: open.
SQL_V67 = (
    "ALTER TABLE blocs_remarques ADD COLUMN resolue_le TEXT",
    "ALTER TABLE blocs_remarques ADD COLUMN resolue_par TEXT",
)

# (v68) A section may carry an attachment (the context image, shown next to its
# text) and its caption. The `blocs` table is rebuilt IDENTICALLY, only the
# type CHECK changes: a section keeps its content, its attachment and caption
# are optional (the caption only with the attachment); `texte` and `piece` keep
# their exclusions.
SQL_V68_COPY = (
    f"""CREATE TABLE blocs_v68 (
    id              INTEGER PRIMARY KEY,
    document_id     INTEGER NOT NULL REFERENCES documents_travail(id),
    thread_id       INTEGER NOT NULL REFERENCES threads(id),
    position        INTEGER NOT NULL CHECK (position >= 1),
    type            TEXT NOT NULL CHECK (type IN ('texte','piece','{dt.TYPE_SECTION}')),
    contenu         TEXT CHECK (contenu IS NULL OR length(contenu) BETWEEN 1 AND {dt.CONTENT_MAX}),
    piece_id        INTEGER REFERENCES pieces(id),
    legende         TEXT CHECK (legende IS NULL OR length(legende) BETWEEN 1 AND {dt.CAPTION_MAX}),
    -- Sans CHECK : la liste vit dans `domain/decks.STATUTS` ; NULL pour
    -- une section, qui ne se tranche pas.
    statut          TEXT,
    version         INTEGER NOT NULL CHECK (version >= 1),
    created_by      INTEGER NOT NULL REFERENCES agents(id),
    created_session INTEGER REFERENCES sessions(id),
    created_at      TEXT NOT NULL,
    owner_agent     INTEGER NOT NULL REFERENCES agents(id),
    updated_by      INTEGER NOT NULL REFERENCES agents(id),
    updated_session INTEGER REFERENCES sessions(id),
    updated_at      TEXT NOT NULL,
    archived_at     TEXT,
    archived_by     INTEGER REFERENCES agents(id),
    secret_like     TEXT,
    CHECK ((type = 'texte' AND contenu IS NOT NULL AND piece_id IS NULL AND legende IS NULL)
        OR (type = '{dt.TYPE_SECTION}' AND contenu IS NOT NULL
            AND (legende IS NULL OR piece_id IS NOT NULL))
        OR (type = 'piece' AND contenu IS NULL AND piece_id IS NOT NULL))
) STRICT""",
    f"INSERT INTO blocs_v68 ({', '.join(_BLOCK_COLS_V65)}) "
    f"SELECT {', '.join(_BLOCK_COLS_V65)} FROM blocs",
)

SQL_V68_SWITCH = (
    "DROP TABLE blocs",
    "ALTER TABLE blocs_v68 RENAME TO blocs",
    "CREATE INDEX ix_blocs_document ON blocs(document_id, position)",
)

SQL_V68 = SQL_V68_COPY + SQL_V68_SWITCH

# (v81) Who the document is for (`humain` or `agents`, a note between agents).
# Via ALTER: the DEFAULT only serves to set the column, every write states its
# value (`domain/decks.resoudre_destinataire`). The migration then
# reclassifies the earlier rows (`SQL_V81_REPRISE`); a new database is empty
# and does not need it.
SQL_V81 = (
    "ALTER TABLE documents_travail ADD COLUMN destinataire TEXT NOT NULL DEFAULT 'humain' "
    "CHECK (destinataire IN ('humain','agents'))",
)

# (v98) The pin of a document or review deck in its thread, shared between the
# human and all the thread's agents. NULL: not pinned.
SQL_V98 = (
    "ALTER TABLE documents_travail ADD COLUMN epingle_le TEXT",
    "ALTER TABLE documents_travail ADD COLUMN epingle_par TEXT",
)

# Earlier documents receive the default rule: `agents` if no human row
# participates in their thread and they are not to be decided (a review deck to
# decide is always for the human). Sorting by titles belongs to a later part.
SQL_V81_RESUME = (
    "UPDATE documents_travail SET destinataire = 'agents' "
    "WHERE nature <> 'trancher' AND NOT EXISTS ("
    "SELECT 1 FROM thread_participants p JOIN agents a ON a.id = p.agent_id "
    "WHERE p.thread_id = documents_travail.thread_id AND a.agent_type = ?)",
)

# (original table, its copy, the columns they must have equal): the migration
# compares them before `SQL_V68_BASCULE`.
COPIES_V68 = (("blocs", "blocs_v68", _BLOCK_COLS_V65),)


def _ident(alias: str, prefix: str, session: Optional[str] = None) -> str:
    """The identity columns of a joined agent (`<prefix>_name`, ...), read by
    `vues.identity_prefixed`.
    """
    cols = (f"{alias}a.name AS {prefix}_name, {alias}a.agent_type AS {prefix}_type, "
            f"{alias}a.repo AS {prefix}_repo, {alias}m.name AS {prefix}_machine")
    if session:
        cols += (f", {alias}s.code AS {prefix}_session_code, "
                 f"{alias}s.role AS {prefix}_session_role")
    return cols


def _joined(alias: str, agent_col: str, session_col: Optional[str] = None) -> str:
    sql = (f" LEFT JOIN agents {alias}a ON {alias}a.id = {agent_col}"
           f" LEFT JOIN machines {alias}m ON {alias}m.id = {alias}a.machine_id")
    if session_col:
        sql += f" LEFT JOIN sessions {alias}s ON {alias}s.id = {session_col}"
    return sql


# The non-archived blocks of document `d`, sections included: `nb_blocs` of a
# thread, `blocs` of the Documents view (db/deck_reading).
BLOCKS_ALIVE = ("(SELECT count(*) FROM blocks b WHERE b.document_id = d.id "
                 "AND b.archived_at IS NULL)")

# Every column of `decks`, under the names the services read.
_DOC_OWN_COLS = (
    "d.id, d.thread_id, d.title, d.owner_agent, d.created_session, d.created_at, "
    "d.unused_archived_at AS archived_at, d.unused_archived_by AS archived_by, "
    "d.archived_at AS archive_le, d.archived_by AS archive_par, d.nature, "
    "d.choice AS choix, d.audience AS destinataire, d.pinned_at AS epingle_le, "
    "d.pinned_by AS epingle_par, ")

_DOC_COLS = (_DOC_OWN_COLS + _ident("o", "owner", "s") + ", "
             f"{BLOCKS_ALIVE} AS blocs_vivants, "
             "(SELECT max(b.updated_at) FROM blocks b WHERE b.document_id = d.id) AS bloc_modifie_le")
_DOC_FROM = "decks d" + _joined("o", "d.owner_agent", "d.created_session")

# Every column of `blocks`, under the names the services read.
_BLOCK_OWN_COLS = (
    "b.id, b.document_id, b.thread_id, b.position, b.type, b.content AS contenu, "
    "b.piece_id, b.caption AS legende, b.status AS statut, b.version, b.created_by, "
    "b.created_session, b.created_at, b.owner_agent, b.updated_by, b.updated_session, "
    "b.updated_at, b.archived_at, b.archived_by, b.secret_like, ")

_BLOCK_COLS = (_BLOCK_OWN_COLS + _ident("c", "author", "s") + ", " + _ident("o", "owner") + ", "
              + _ident("u", "updated_by", "s") + ", "
              "p.name AS piece_nom, p.type AS piece_type, p.size AS piece_taille, "
              "pm.deleted_at AS piece_supprimee_le")
_BLOCK_FROM = ("blocks b" + _joined("c", "b.created_by", "b.created_session")
              + _joined("o", "b.owner_agent") + _joined("u", "b.updated_by", "b.updated_session")
              + " LEFT JOIN attachments p ON p.id = b.piece_id"
              " LEFT JOIN messages pm ON pm.id = p.message_id")

# Every column of `block_versions`, under the names the services read.
_VERSION_OWN_COLS = (
    "v.block_id AS bloc_id, v.version, v.operation AS geste, v.content AS contenu, "
    "v.piece_id, v.caption AS legende, v.position, v.archived AS archive, "
    "v.status AS statut, v.proposal_id AS proposition_id, v.by_agent AS par_agent, "
    "v.by_session AS par_session, v.at AS le, ")

_VERSION_COLS = _VERSION_OWN_COLS + _ident("u", "par", "s")
_VERSION_FROM = "block_versions v" + _joined("u", "v.by_agent", "v.by_session")

# The current version of the targeted block, and its text when an anchor is to
# be searched (changed version), otherwise NULL, so as not to copy a
# 100,000-character block per remark.
# Every column of `block_remarks`, under the names the services read.
_REMARK_OWN_COLS = (
    "r.id, r.block_id AS bloc_id, r.document_id, r.thread_id, r.body AS texte, "
    "r.by_agent AS par_agent, r.by_session AS par_session, r.at AS le, r.secret_like, "
    "r.anchor AS ancre, r.anchor_version AS ancre_version, "
    "r.resolved_on AS resolue_le, r.resolved_by AS resolue_par, ")

_REMARK_COLS = (_REMARK_OWN_COLS + _ident("u", "par", "s") + ", rb.version AS bloc_version, "
                  "CASE WHEN r.anchor IS NOT NULL AND rb.version IS NOT r.anchor_version "
                  "THEN coalesce(rb.content, rb.caption) END AS bloc_texte")
_REMARK_FROM = ("block_remarks r" + _joined("u", "r.by_agent", "r.by_session")
                  + " LEFT JOIN blocks rb ON rb.id = r.block_id")

# The block state AFTER the write, copied under its version (a single
# statement: nothing to reconstruct in Python).
_INSERT_VERSION = (
    "INSERT INTO block_versions (block_id, version, operation, content, piece_id, caption, position, "
    "archived, status, by_agent, by_session, at) SELECT id, version, ?, content AS contenu, piece_id, "
    "caption AS legende, position, archived_at IS NOT NULL, status AS statut, ?, ?, ? FROM blocks WHERE id = ?")


async def _one(con, sql: str, params=()) -> Optional[dict]:
    cur = await con.execute(sql, params)
    row = await cur.fetchone()
    await cur.close()
    return dict(row) if row is not None else None


async def _order(con, document_id: int) -> list[int]:
    cur = await con.execute(
        "SELECT id FROM blocks WHERE document_id = ? ORDER BY position, id", (document_id,))
    ids = [r[0] for r in await cur.fetchall()]
    await cur.close()
    return ids


_ORDER_TYPES = ("SELECT id, type, archived_at IS NOT NULL AS archive FROM blocks "
                "WHERE document_id = ? ORDER BY position, id")


async def _order_types(con, document_id: int) -> list[tuple[int, str, bool]]:
    """(id, type, archived) by position: what is needed to find the sections."""
    cur = await con.execute(_ORDER_TYPES, (document_id,))
    rows = [(r[0], r[1], bool(r[2])) for r in await cur.fetchall()]
    await cur.close()
    return rows


async def order_types(db, document_id: int) -> list[tuple[int, str, bool]]:
    """`_ordre_types` outside a transaction, for reading."""
    rows = await db.fetchall(_ORDER_TYPES, (document_id,))
    return [(r["id"], r["type"], bool(r["archive"])) for r in rows]


async def _set_order(con, ordre: list[int]) -> None:
    """Sets the dense positions of `ordre` (only those that change are written;
    the version of shifted blocks does not move: only the moved block has been
    written).
    """
    for bid, pos in dt.positions(ordre).items():
        await con.execute("UPDATE blocks SET position = ? WHERE id = ? AND position <> ?",
                          (pos, bid, pos))


def _reasons(avant: Optional[str], new_ones: list[str]) -> Optional[str]:
    all_items = sorted(set(json.loads(avant) if avant else []) | set(new_ones))
    return json.dumps(all_items) if all_items else None


# -- documents
# ----------------------------------------------------------------------------


async def create_document(db, thread_id: int, title: str, agent_id: int,
                         session_id: Optional[int], system_line: str, now: str,
                         event_data: dict, nature: str = dt.NATURE_SETTLE,
                         choix: Optional[list[dict]] = None,
                         affichage: Optional[str] = None,
                         destinataire: str = dt.RECIPIENT_HUMAN,
                         pinned_at: Optional[str] = None,
                         pinned_by: Optional[str] = None) -> tuple[int, int]:
    """Opens the document and writes its system line (event `document`) in the
    same transaction. `choix`: None, the default ones. `affichage`: that of the
    line. `destinataire`: already resolved by
    `domain/decks.resoudre_destinataire`. Returns (document id, message id).
    """
    async with db.transaction() as con:
        cur = await con.execute(
            "INSERT INTO decks (thread_id, title, owner_agent, created_session, "
            "created_at, choice, nature, audience, pinned_at, pinned_by) "
            "VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
            (thread_id, title, agent_id, session_id, now,
             json.dumps(choix, ensure_ascii=False) if choix else None, nature, destinataire,
             pinned_at, pinned_by))
        doc_id = cur.lastrowid
        # The document number in the line values: the interface makes a link to
        # the Documents view of it (the text does not change).
        mid = await messages.insert_system(con, thread_id, system_line, now,
                                           caused_by_agent=agent_id,
                                           caused_by_session=session_id,
                                           event="document",
                                           event_data={**event_data, "document": doc_id},
                                           affichage=affichage)
    return doc_id, mid


async def insert_read(con, thread_id: int, title: str, content: str, agent_id: int,
                       session_id: Optional[int], secret_like: list, now: str,
                       archived_at: Optional[str] = None,
                       archived_by: Optional[str] = None,
                       destinataire: Optional[str] = None,
                       pinned_at: Optional[str] = None,
                       pinned_by: Optional[str] = None) -> int:
    """A `lire` document and its text block (version 1), inside the caller's
    transaction. No thread line: the Markdown deposit writes it.
    `destinataire`: already resolved; None (the takeover of migration 61 -> 62,
    before the column exists): the column is not written, migration 80 -> 81
    classifies these rows. Returns the working document id.
    """
    columns, value_list = "", ()
    if destinataire is not None:
        columns += ", audience"
        value_list = (*value_list, destinataire)
    if pinned_at is not None or pinned_by is not None:
        columns += ", pinned_at, pinned_by"
        value_list = (*value_list, pinned_at, pinned_by)
    cur = await con.execute(
        "INSERT INTO decks (thread_id, title, owner_agent, created_session, "
        f"created_at, archived_at, archived_by, nature{columns}) "
        f"VALUES (?, ?, ?, ?, ?, ?, ?, ?{', ?' * len(value_list)})",
        (thread_id, title, agent_id, session_id, now, archived_at, archived_by, dt.NATURE_READ,
         *value_list))
    deck_id = cur.lastrowid
    await _insert_block(
        con, deck_id, thread_id,
        {"type": "texte", "contenu": content, "piece_id": None, "legende": None},
        None, agent_id, session_id, secret_like, now)
    return deck_id


async def resume_markdown(con) -> int:
    """Each `documents` row becomes a `lire` document of one block, same thread,
    author, session, date, title, content and archive. `documents.content`
    stays (vestige); `travail_id` receives the link. Returns the number of
    documents taken over. The block cap is already that of `CONTENU_MAX` (the
    table was rebuilt before).
    """
    cur = await con.execute(
        "SELECT id, thread_id, title, content, created_by, created_session, secret_like, "
        "created_at, archive_le, archive_par FROM documents ORDER BY id")
    rows = await cur.fetchall()
    await cur.close()
    for (did, thread_id, title, content, created_by, created_session, secret_like,
         created_at, archived_at, archived_by) in rows:
        reasons = json.loads(secret_like) if secret_like else []
        deck_id = await insert_read(
            con, thread_id, title, content, created_by, created_session, reasons, created_at,
            archived_at, archived_by)
        await con.execute("UPDATE documents SET travail_id = ? WHERE id = ?", (deck_id, did))
    return len(rows)


async def resume_doc_view(con) -> int:
    """The `regard_doc` messages become global remarks of the migrated document
    (NULL `bloc_id`). The link on the message stays. Returns the number of
    remarks written. A deleted message is not taken over.
    """
    cur = await con.execute(
        "INSERT INTO blocs_remarques (bloc_id, document_id, thread_id, texte, par_agent, "
        "par_session, le, secret_like) "
        "SELECT NULL, d.travail_id, m.thread_id, m.content, m.author_agent, m.author_session, "
        "m.created_at, m.secret_like FROM messages m "
        "JOIN documents d ON d.id = m.regard_doc "
        "WHERE m.regard_doc IS NOT NULL AND m.deleted_at IS NULL")
    return cur.rowcount


async def headers_to_convert(con) -> list[int]:
    """(v65) The "to review" text blocks of documents to decide that the screen
    shows as a header (`dt.convertible_en_section`). Those of documents to read
    stay text; an already decided header keeps the human's decision.
    """
    cur = await con.execute(
        "SELECT b.id, b.type, b.contenu FROM blocs b "
        "JOIN documents_travail d ON d.id = b.document_id "
        f"WHERE d.nature = '{dt.NATURE_SETTLE}' AND b.type = 'texte' "
        f"AND b.statut = '{dt.STATUS_NEW}' ORDER BY b.id")
    rows = await cur.fetchall()
    await cur.close()
    return [r[0] for r in rows if dt.convertible_to_section(r[1], r[2])]


async def convert_headers(con, ids: list[int]) -> int:
    """These blocks become sections, without status. Neither version nor history:
    the text does not change, the type is not written in `blocs_versions`.
    Returns the number of converted blocks.
    """
    if not ids:
        return 0
    cur = await con.execute(
        f"UPDATE blocs SET type = '{dt.TYPE_SECTION}', statut = NULL "
        f"WHERE type = 'texte' AND id IN ({', '.join('?' * len(ids))})", tuple(ids))
    return cur.rowcount


async def set_archive(db, thread_id: int, document_id: int, at: Optional[str],
                        by: Optional[str], system_line: str, now: str,
                        caused_by_agent: Optional[int], caused_by_session: Optional[int],
                        event_data: dict) -> bool:
    """Sets or lifts the document archive (`le` None: restore) if the state
    changes, and then writes the system line. Already in the target state:
    nothing, no line. Returns True if a line was written.
    """
    if at is None:
        sql = ("UPDATE decks SET archived_at = NULL, archived_by = NULL "
               "WHERE id = ? AND thread_id = ? AND archived_at IS NOT NULL")
        params = (document_id, thread_id)
    else:
        sql = ("UPDATE decks SET archived_at = ?, archived_by = ?, "
               "pinned_at = NULL, pinned_by = NULL "
               "WHERE id = ? AND thread_id = ? AND archived_at IS NULL")
        params = (at, by, document_id, thread_id)
    async with db.transaction() as con:
        cur = await con.execute(sql, params)
        if cur.rowcount != 1:
            return False
        # the `documents` row that points here follows the same archive.
        await con.execute(
            "UPDATE documents SET archived_at = ?, archived_by = ? WHERE deck_id = ?",
            (at, by, document_id))
        await messages.insert_system(con, thread_id, system_line, now,
                                     caused_by_agent=caused_by_agent,
                                     caused_by_session=caused_by_session,
                                     event="document", event_data=event_data)
    return True


async def set_pin(db, thread_id: int, document_id: int, at: Optional[str],
                        by: Optional[str], system_line: str, now: str,
                        caused_by_agent: Optional[int], caused_by_session: Optional[int],
                        event_data: dict) -> bool:
    """Sets or removes the pin of a live working document (`le` None: unpin) if
    the state changes, and writes the silent system line. Already in the target
    state: nothing. Returns True if a line was written.
    """
    if at is None:
        sql = ("UPDATE decks SET pinned_at = NULL, pinned_by = NULL "
               "WHERE id = ? AND thread_id = ? AND pinned_at IS NOT NULL")
        params: tuple = (document_id, thread_id)
    else:
        sql = ("UPDATE decks SET pinned_at = ?, pinned_by = ? "
               "WHERE id = ? AND thread_id = ? AND archived_at IS NULL AND pinned_at IS NULL")
        params = (at, by, document_id, thread_id)
    async with db.transaction() as con:
        cur = await con.execute(sql, params)
        if cur.rowcount != 1:
            return False
        await messages.insert_system(con, thread_id, system_line, now,
                                     caused_by_agent=caused_by_agent,
                                     caused_by_session=caused_by_session,
                                     event="document", event_data=event_data)
    return True


async def thread_pins(db, thread_id: int) -> list[dict]:
    """All the pinned live documents and review decks of the thread, in pinning
    order, with `document_id` (if it comes from a Markdown deposit `agora
    document <thread> <id>`) and `travail_id` (`agora assemblage lire`).
    """
    return await db.fetchall(
        "SELECT t.id AS travail_id, d.id AS document_id, t.title, t.nature, t.audience AS destinataire, "
        "t.pinned_at AS epingle_le, t.pinned_by AS epingle_par, "
        "(SELECT count(*) FROM blocks b WHERE b.document_id = t.id AND b.archived_at IS NULL) AS nb_blocs, "
        "(SELECT coalesce(max(b.version), 1) FROM blocks b WHERE b.document_id = t.id AND b.archived_at IS NULL) AS version "
        "FROM decks t LEFT JOIN documents d ON d.deck_id = t.id "
        "WHERE t.thread_id = ? AND t.archived_at IS NULL AND t.pinned_at IS NOT NULL "
        "ORDER BY t.pinned_at ASC, t.id ASC",
        (thread_id,))


async def set_recipient(db, thread_id: int, document_id: int, destinataire: str) -> bool:
    """Files the document (`humain` or `agents`). Returns True if the value
    changed, False if the document already had it: nothing is written.
    """
    async with db.transaction() as con:
        cur = await con.execute(
            "UPDATE decks SET audience = ? "
            "WHERE id = ? AND thread_id = ? AND audience <> ?",
            (destinataire, document_id, thread_id, destinataire))
        return cur.rowcount == 1


# A working document deposited before `depuis`
# (`domain/participant.lit_depuis`) does not exist for this reader, nor its
# blocks nor its proposals.
_DOC_SINCE = ("(? IS NULL OR (SELECT dd.created_at FROM decks dd "
               "WHERE dd.id = {doc}) >= ?)")


async def page_documents(db, thread_id: int, after: Optional[int], limit: int,
                         without_archives: bool = False,
                         since: Optional[str] = None) -> tuple[list[dict], int, bool]:
    """The thread's working documents by increasing id. `sans_archives`
    (`?archives=0`): omit the archived ones. `depuis`: those deposited from
    that instant. (rows, total, there are more).
    """
    filter_clause = " AND d.archived_at IS NULL" if without_archives else ""
    params: tuple = ()
    if since is not None:
        filter_clause += " AND d.created_at >= ?"
        params = (since,)
    total = (await db.fetchone(
        f"SELECT count(*) AS n FROM decks d WHERE d.thread_id = ?{filter_clause}",
        (thread_id, *params)))["n"]
    op, direction, bound = window_id(after, False)
    rows = await db.fetchall(
        f"SELECT {_DOC_COLS} FROM {_DOC_FROM} WHERE d.thread_id = ?{filter_clause} AND d.id {op} ? "
        f"ORDER BY d.id {direction} LIMIT {limit + 1}", (thread_id, *params, bound))
    return rows[:limit], total, len(rows) > limit


async def blocks_to_see(db, document_ids: list[int]) -> list[dict]:
    """In one query, the live "to review" blocks of the documents, without a
    human's remark on the block (it handles it). `document_id`, `type`,
    `contenu`: the domain discards the headers (`dt.compter_a_voir`).
    """
    if not document_ids:
        return []
    marks = ", ".join("?" * len(document_ids))
    # The text is only read to tell a heading from a block to decide. A heading starts
    # with `#` and holds at most `HEADER_MAX` characters after its first line: a longer
    # block cannot be one, so the others come back without their text (megabytes of
    # it otherwise, on every call). Over-selecting is safe, the domain rule decides.
    return await db.fetchall(
        "SELECT b.document_id, b.type, CASE WHEN b.type = 'texte' AND "
        "octet_length(b.content) <= 4096 AND ltrim(b.content, ' ' || char(9, 10, 11, 12, 13, 160)) LIKE '#%' "
        "THEN b.content END AS contenu FROM blocks b "
        f"WHERE b.document_id IN ({marks}) AND b.archived_at IS NULL "
        f"AND b.status = '{dt.STATUS_NEW}' AND NOT EXISTS ("
        "SELECT 1 FROM block_remarks r JOIN agents a ON a.id = r.by_agent "
        "WHERE r.block_id = b.id AND a.agent_type = ?)",
        (*document_ids, HUMAN_TYPE))


async def linked_views(db, deck_ids: list[int]) -> dict[int, int]:
    """The old number (`documents.id`) linked to each working document: the
    earlier Markdown deposit, whose thread remarks (`regard_doc`) still carry
    the number. The oldest wins if there were several (it does not happen: a
    deposit opens its document): the one the front end kept when re-reading the
    list from most recent to oldest. Returns {travail_id: regard}.
    """
    if not deck_ids:
        return {}
    marks = ", ".join("?" * len(deck_ids))
    rows = await db.fetchall(
        f"SELECT deck_id AS travail_id, min(id) AS regard FROM documents "
        f"WHERE deck_id IN ({marks}) GROUP BY deck_id", deck_ids)
    return {r["travail_id"]: r["regard"] for r in rows}


async def document(db, thread_id: int, document_id: int,
                   since: Optional[str] = None) -> Optional[dict]:
    """A working document of the thread; None if there is none such (or if it was
    deposited before `depuis`).
    """
    return await db.fetchone(
        f"SELECT {_DOC_COLS} FROM {_DOC_FROM} WHERE d.id = ? AND d.thread_id = ? "
        f"AND {_DOC_SINCE.format(doc='d.id')}",
        (document_id, thread_id, since, since))


async def blocks(db, document_id: int, archives: bool) -> list[dict]:
    """The document's blocks in order; `archives`: the archived ones too."""
    guard = "" if archives else " AND b.archived_at IS NULL"
    return await db.fetchall(
        f"SELECT {_BLOCK_COLS} FROM {_BLOCK_FROM} WHERE b.document_id = ?{guard} "
        "ORDER BY b.position, b.id", (document_id,))


# -- blocks
# --------------------------------------------------------------------------------


async def block(db, thread_id: int, bloc_id: int,
               since: Optional[str] = None) -> Optional[dict]:
    """A block of the thread; None if there is none such (or if its document was
    deposited before `depuis`).
    """
    return await db.fetchone(
        f"SELECT {_BLOCK_COLS} FROM {_BLOCK_FROM} WHERE b.id = ? AND b.thread_id = ? "
        f"AND {_DOC_SINCE.format(doc='b.document_id')}",
        (bloc_id, thread_id, since, since))


async def versions(db, bloc_id: int) -> list[dict]:
    """A block's history, from version 1 to the current one."""
    return await db.fetchall(
        f"SELECT {_VERSION_COLS} FROM {_VERSION_FROM} WHERE v.block_id = ? ORDER BY v.version",
        (bloc_id,))


async def _insert_block(con, document_id: int, thread_id: int, field_names: dict,
                        apres: Optional[int], agent_id: int, session_id: Optional[int],
                        secret_like: list[str], now: str) -> int:
    """The block (version 1, status `a_voir`, none for a section) in its place and
    its first version, inside the caller's transaction. Returns its id.
    """
    ordre = await _order(con, document_id)
    rank = dt.insertion_rank(ordre, apres)
    cur = await con.execute(
        "INSERT INTO blocks (document_id, thread_id, position, type, content, piece_id, "
        "caption, status, version, created_by, created_session, created_at, owner_agent, "
        "updated_by, updated_session, updated_at, secret_like) "
        "VALUES (?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?, ?, ?, ?, ?, ?)",
        (document_id, thread_id, len(ordre) + 1, field_names["type"], field_names["contenu"],
         field_names["piece_id"], field_names["legende"], dt.status_initial(field_names["type"]), agent_id,
         session_id, now, agent_id, agent_id, session_id, now, _reasons(None, secret_like)))
    bid = cur.lastrowid
    await _set_order(con, ordre[:rank] + [bid] + ordre[rank:])
    await con.execute(_INSERT_VERSION, ("ajout", agent_id, session_id, now, bid))
    return bid


async def add_to(db, document_id: int, thread_id: int, field_names: dict, apres: Optional[int],
                  agent_id: int, session_id: Optional[int], secret_like: list[str],
                  now: str) -> int:
    """Adds a block (version 1, status `a_voir`) in its place (at the end, at the
    head (`apres` 0) or after a block) and its first version. Returns its id.
    """
    async with db.transaction() as con:
        return await _insert_block(con, document_id, thread_id, field_names, apres, agent_id,
                                   session_id, secret_like, now)


# The last file-addition line of this author on this document: the only one the
# new addition may extend.
_LAST_LINE_FILES = (
    "SELECT id, caused_by_agent, event, event_data FROM messages "
    "WHERE thread_id = ? AND kind = 'systeme' AND event = 'document' AND deleted_at IS NULL "
    "AND json_extract(event_data, '$.fichiers') IS NOT NULL "
    "AND json_extract(event_data, '$.document') = ? AND caused_by_agent = ? "
    "ORDER BY id DESC LIMIT 1")


async def deposit_file(db, document_id: int, thread_id: int, piece: dict, received_one: Path,
                          dossier: Path, legende: Optional[str], apres: Optional[int],
                          agent_id: int, session_id: Optional[int], secret_like: list[str],
                          now: str, line) -> dict:
    """A file deposited directly into the document, in ONE transaction: the
    attachment without a carrier message (`piece`: name, type, size, sha256),
    its `piece` block (version 1, in its place), then the thread line:
    `ligne(derniere, bloc_id)` (the service, pure rules) returns `(values,
    text, group)` from this author's last addition line on this document
    (`derniere`, or None); grouped, that line is rewritten, otherwise a new
    line is written (event `document`). The received file takes its final name
    just before commit. Returns `{piece_id, bloc_id, ligne_id, regroupee}`.
    """
    async with db.transaction() as con:
        pid = await dpieces.inserer(con, thread_id, agent_id, piece["nom"], piece["type"],
                                    piece["taille"], piece["sha256"], now, session_id)
        field_names = {"type": "piece", "contenu": None, "piece_id": pid, "legende": legende}
        bid = await _insert_block(con, document_id, thread_id, field_names, apres, agent_id,
                                  session_id, secret_like, now)
        last = await _one(con, _LAST_LINE_FILES, (thread_id, document_id, agent_id))
        value_list, texte, group_up = line(last, bid)
        if group_up:
            mid = last["id"]
            await messages.system_update(con, mid, texte, value_list)
        else:
            mid = await messages.insert_system(con, thread_id, texte, now,
                                               caused_by_agent=agent_id,
                                               caused_by_session=session_id,
                                               event="document", event_data=value_list)
        os.replace(received_one, dpieces.file(dossier, pid))
    return {"piece_id": pid, "bloc_id": bid, "ligne_id": mid, "regroupee": bool(group_up)}


async def _write(db, thread_id: int, bloc_id: int, check: Callable[[dict], None],
                  operation: str, agent_id: int, session_id: Optional[int], now: str,
                  write, apres=None) -> None:
    """The pattern of writes on an existing block: re-read the block INSIDE the
    transaction, submit it to `verifier` (which raises the refusal), apply
    `ecriture(con, row)`, raise the version, copy the state under it.
    `apres(con, row)`: what the caller additionally writes in the same
    transaction, once the version is raised (`row`: the previous block).
    """
    async with db.transaction() as con:
        row = await _one(con, f"SELECT {_BLOCK_COLS} FROM {_BLOCK_FROM} "
                             "WHERE b.id = ? AND b.thread_id = ?", (bloc_id, thread_id))
        if row is None:
            raise LookupError(bloc_id)
        check(row)
        await write(con, row)
        await con.execute(
            "UPDATE blocks SET version = version + 1, updated_by = ?, updated_session = ?, "
            "updated_at = ? WHERE id = ?", (agent_id, session_id, now, bloc_id))
        await con.execute(_INSERT_VERSION, (operation, agent_id, session_id, now, bloc_id))
        if apres is not None:
            await apres(con, row)


# The columns of `blocks` that carry a block's editable fields.
_BLOCK_COLUMN = {"contenu": "content", "legende": "caption", "statut": "status"}


async def edit(db, thread_id: int, bloc_id: int, check, changes: dict,
                   agent_id: int, session_id: Optional[int], secret_like: list[str],
                   now: str, to_resume: Iterable[str] = ("a_refaire",)) -> None:
    """The text (`texte` block or section) or the caption (`piece` block)."""
    async def write(con, row):
        # A "to redo" block (a rework choice) that is edited goes back to "to
        # review".
        field_names = {**changes, "statut": dt.status_after_edit(row["statut"], to_resume)}
        cols = ", ".join(f"{_BLOCK_COLUMN[k]} = ?" for k in field_names)
        await con.execute(f"UPDATE blocks SET {cols}, secret_like = ? WHERE id = ?",
                          (*field_names.values(), _reasons(row["secret_like"], secret_like), bloc_id))
    await _write(db, thread_id, bloc_id, check, "modification", agent_id, session_id, now,
                  write)


async def replace_body(db, thread_id: int, bloc_id: int, check, contenu: str,
                          agent_id: int, session_id: Optional[int], now: str, apres) -> int:
    """The text of a `texte` block becomes its next version (action
    `modification`), and `apres(con, row)` writes the rest of the update
    (title, thread line) in the same transaction. Returns the number of the new
    version.
    """
    async def write(con, row):
        await con.execute(
            "UPDATE blocks SET content = ?, status = ? WHERE id = ?",
            (contenu, dt.status_after_edit(row["statut"], ("a_refaire",)), bloc_id))
    version = {}

    async def continuation(con, row):
        version["v"] = row["version"] + 1
        await apres(con, row, version["v"])
    await _write(db, thread_id, bloc_id, check, "modification", agent_id, session_id, now,
                  write, continuation)
    return version["v"]


async def body_of(db, deck_id: int) -> Optional[dict]:
    """The text block that carries the text of a `lire` document (the first one,
    as in the read of `db/documents`); None if there is none.
    """
    return await db.fetchone(
        f"SELECT {_BLOCK_COLS} FROM {_BLOCK_FROM} WHERE b.document_id = ? AND b.type = 'texte' "
        "ORDER BY b.position, b.id LIMIT 1", (deck_id,))


async def move(db, thread_id: int, bloc_id: int, check, apres: int,
                   agent_id: int, session_id: Optional[int], now: str,
                   avec_blocs: bool = False) -> None:
    """Places the block after `apres` (0: at the head); the others shift.
    `avec_blocs`: the section and its blocks, after section `apres` and its
    blocks (0: before the first section). Only the section takes a version: the
    blocks that follow it shift like the others.
    """
    async def write(con, row):
        if avec_blocs:
            ordre = await _order_types(con, row["document_id"])
            new = dt.order_after_section_move(ordre, bloc_id, apres)
        else:
            new = dt.order_after_move(await _order(con, row["document_id"]), bloc_id,
                                              apres)
        await _set_order(con, new)
    await _write(db, thread_id, bloc_id, check, "deplacement", agent_id, session_id, now,
                  write)


async def restore(db, thread_id: int, bloc_id: int, check,
                    agent_id: int, session_id: Optional[int], now: str) -> None:
    """The archived block becomes live again, in its place (action
    `restauration`).
    """
    async def write(con, row):
        await con.execute("UPDATE blocks SET archived_at = NULL, archived_by = NULL WHERE id = ?",
                          (bloc_id,))
    await _write(db, thread_id, bloc_id, check, "restauration", agent_id, session_id, now,
                  write)


async def archiver(db, thread_id: int, bloc_id: int, check,
                   agent_id: int, session_id: Optional[int], now: str) -> None:
    """Archives the block: it keeps its content, place and history, and is no
    longer written.
    """
    async def write(con, row):
        await con.execute("UPDATE blocks SET archived_at = ?, archived_by = ? WHERE id = ?",
                          (now, agent_id, bloc_id))
    await _write(db, thread_id, bloc_id, check, "archivage", agent_id, session_id, now,
                  write)


# -- status and remarks
# ----------------------------------------------------------


async def set_status(db, thread_id: int, bloc_id: int, check, statut: str,
                       agent_id: int, now: str, line: Optional[dict] = None) -> None:
    """The block status, decided by the human (`agent_id`: their human row,
    without session): one more version, action `statut`. `ligne`: `{event,
    data, texte}` of the thread line saying the decision, written in the same
    transaction; silent (LIGNES_SANS_LIVRAISON), it wakes nobody beyond the
    delivery line.
    """
    async def write(con, row):
        await con.execute("UPDATE blocks SET status = ? WHERE id = ?", (statut, bloc_id))
        if line:
            await messages.insert_system(con, thread_id, line["texte"], now,
                                         caused_by_agent=agent_id,
                                         event=line["event"], event_data=line["data"])
    await _write(db, thread_id, bloc_id, check, "statut", agent_id, None, now, write)


async def add_remark(db, document_id: int, thread_id: int, texte: str, agent_id: int,
                           session_id: Optional[int], secret_like: list[str], now: str,
                           bloc_id: Optional[int] = None, ancre: Optional[dict] = None,
                           line: Optional[dict] = None,
                           anchor_version: Optional[int] = None) -> int:
    """A remark on the document. `bloc_id` None: global. The block, if any, does
    not change. `ancre`: the targeted passage, kept with the block version read
    in the same statement, or `ancre_version` if given (the reply takes over
    the anchor of the targeted remark, version included). `ligne`: `{event,
    data, texte}` of the thread line saying the human's remark, written in the
    same transaction. Returns its id.
    """
    to_whom = json.dumps(ancre, ensure_ascii=False) if ancre is not None else None
    async with db.transaction() as con:
        cur = await con.execute(
            "INSERT INTO block_remarks (block_id, document_id, thread_id, body, by_agent, "
            "by_session, at, secret_like, anchor, anchor_version) "
            "VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, "
            "CASE WHEN ? IS NULL THEN NULL "
            "ELSE coalesce(?, (SELECT version FROM blocks WHERE id = ?)) END)",
            (bloc_id, document_id, thread_id, texte, agent_id, session_id, now,
             _reasons(None, secret_like), to_whom, to_whom, anchor_version, bloc_id))
        if line:
            await messages.insert_system(con, thread_id, line["texte"], now,
                                         caused_by_agent=agent_id,
                                         caused_by_session=session_id,
                                         event=line["event"], event_data=line["data"])
        return cur.lastrowid


async def remark(db, remarque_id: int) -> Optional[dict]:
    return await db.fetchone(f"SELECT {_REMARK_COLS} FROM {_REMARK_FROM} WHERE r.id = ?",
                             (remarque_id,))


async def set_resolution(db, remarque_id: int, at: Optional[str], by: Optional[str]) -> bool:
    """Resolves the remark (`le`, `par`) or reopens it (`le` None) if its state
    changes; returns False if it was already in it.
    """
    if at is None:
        sql = ("UPDATE block_remarks SET resolved_on = NULL, resolved_by = NULL "
               "WHERE id = ? AND resolved_on IS NOT NULL")
        params: tuple = (remarque_id,)
    else:
        sql = ("UPDATE block_remarks SET resolved_on = ?, resolved_by = ? "
               "WHERE id = ? AND resolved_on IS NULL")
        params = (at, by, remarque_id)
    async with db.transaction() as con:
        cur = await con.execute(sql, params)
        return cur.rowcount == 1


async def remarks(db, block_ids: list[int]) -> dict[int, list[dict]]:
    """The remarks of these blocks, by block, in the order they came."""
    if not block_ids:
        return {}
    marks = ", ".join("?" * len(block_ids))
    out: dict[int, list[dict]] = {b: [] for b in block_ids}
    for r in await db.fetchall(f"SELECT {_REMARK_COLS} FROM {_REMARK_FROM} "
                               f"WHERE r.block_id IN ({marks}) ORDER BY r.id", tuple(block_ids)):
        out[r["bloc_id"]].append(r)
    return out


async def remarks_globales(db, document_id: int) -> list[dict]:
    """The global remarks of the document (without a block), in the order they
    came.
    """
    return await db.fetchall(f"SELECT {_REMARK_COLS} FROM {_REMARK_FROM} "
                             "WHERE r.document_id = ? AND r.block_id IS NULL ORDER BY r.id",
                             (document_id,))


async def page_remarks(db, document_id: int, thread_id: int, after: Optional[int],
                         limit: int) -> tuple[list[dict], int, bool]:
    """The document's remarks, global and block ones, by increasing id. (rows,
    total, there are more).
    """
    total = (await db.fetchone(
        "SELECT count(*) AS n FROM block_remarks WHERE document_id = ? AND thread_id = ?",
        (document_id, thread_id)))["n"]
    op, direction, bound = window_id(after, False)
    rows = await db.fetchall(
        f"SELECT {_REMARK_COLS} FROM {_REMARK_FROM} "
        f"WHERE r.document_id = ? AND r.thread_id = ? AND r.id {op} ? "
        f"ORDER BY r.id {direction} LIMIT {limit + 1}",
        (document_id, thread_id, bound))
    return rows[:limit], total, len(rows) > limit


# -- proposals
# -----------------------------------------------------------------

# Every column of `block_proposals`, under the names the services read.
_PROPOSAL_OWN_COLS = (
    "pr.id, pr.block_id AS bloc_id, pr.document_id, pr.thread_id, "
    "pr.operation AS geste, pr.content AS contenu, pr.caption AS legende, "
    "pr.reason AS motif, pr.version_base, pr.state AS etat, pr.by_agent AS par_agent, "
    "pr.by_session AS par_session, pr.at AS le, pr.decided_by AS decide_par, "
    "pr.decided_session AS decide_session, pr.decided_at AS decide_le, "
    "pr.decision_reason AS raison, pr.result_version AS version_resultat, "
    "pr.secret_like, ")

_PROPOSAL_COLS = (_PROPOSAL_OWN_COLS + _ident("u", "par", "s") + ", " + _ident("x", "decide", "s")
                     + ", b.version AS bloc_version, b.type AS bloc_type, "
                     "b.owner_agent AS bloc_owner")
_PROPOSAL_FROM = ("block_proposals pr JOIN blocks b ON b.id = pr.block_id"
                     + _joined("u", "pr.by_agent", "pr.by_session")
                     + _joined("x", "pr.decided_by", "pr.decided_session"))

_INSERT_VERSION_PROPOSAL = (
    "INSERT INTO block_versions (block_id, version, operation, content, piece_id, caption, position, "
    "archived, status, by_agent, by_session, at, proposal_id) SELECT id, version, ?, "
    "content AS contenu, piece_id, caption AS legende, position, archived_at IS NOT NULL, status AS statut, ?, ?, ?, ? "
    "FROM blocks WHERE id = ?")


async def proposal(db, thread_id: int, proposition_id: int,
                      since: Optional[str] = None) -> Optional[dict]:
    """A proposal of the thread, with the current version of its block; None if
    there is none such (or if its document was deposited before `depuis`).
    """
    return await db.fetchone(
        f"SELECT {_PROPOSAL_COLS} FROM {_PROPOSAL_FROM} WHERE pr.id = ? AND pr.thread_id = ? "
        f"AND {_DOC_SINCE.format(doc='b.document_id')}",
        (proposition_id, thread_id, since, since))


async def version_of(db, bloc_id: int, version: int) -> Optional[dict]:
    """The block as it was at that version (the base of a proposal)."""
    return await db.fetchone(
        "SELECT content AS contenu, caption AS legende FROM block_versions WHERE block_id = ? AND version = ?",
        (bloc_id, version))


async def page_proposals(db, document_id: int, thread_id: int, etat: Optional[str],
                            after: Optional[int], limit: int) -> tuple[list[dict], int, bool]:
    """The document's proposals, by increasing id; `etat`: only those. (rows,
    total, there are more).
    """
    guard, params = ("", ()) if etat is None else (" AND pr.state = ?", (etat,))
    total = (await db.fetchone(
        f"SELECT count(*) AS n FROM block_proposals pr WHERE pr.document_id = ? "
        f"AND pr.thread_id = ?{guard}", (document_id, thread_id, *params)))["n"]
    op, direction, bound = window_id(after, False)
    rows = await db.fetchall(
        f"SELECT {_PROPOSAL_COLS} FROM {_PROPOSAL_FROM} "
        f"WHERE pr.document_id = ? AND pr.thread_id = ?{guard} AND pr.id {op} ? "
        f"ORDER BY pr.id {direction} LIMIT {limit + 1}",
        (document_id, thread_id, *params, bound))
    return rows[:limit], total, len(rows) > limit


async def open_ones(db, block_ids: list[int]) -> dict[int, list[int]]:
    """The open proposals of these blocks, by block (increasing ids)."""
    if not block_ids:
        return {}
    marks = ", ".join("?" * len(block_ids))
    out: dict[int, list[int]] = {}
    for r in await db.fetchall(
            f"SELECT id, block_id AS bloc_id FROM block_proposals WHERE state = '{dp.OPEN}' "
            f"AND block_id IN ({marks}) ORDER BY id", tuple(block_ids)):
        out.setdefault(r["bloc_id"], []).append(r["id"])
    return out


async def _block_written(con, thread_id: int, bloc_id: int) -> dict:
    row = await _one(con, f"SELECT {_BLOCK_COLS} FROM {_BLOCK_FROM} "
                         "WHERE b.id = ? AND b.thread_id = ?", (bloc_id, thread_id))
    if row is None:
        raise LookupError(bloc_id)
    return row


async def _insert_proposal(con, row: dict, field_names: dict, motif: Optional[str],
                               agent_id: int, session_id: Optional[int], secret_like: list[str],
                               now: str) -> int:
    cur = await con.execute(
        "INSERT INTO block_proposals (block_id, document_id, thread_id, operation, content, "
        "caption, reason, version_base, state, by_agent, by_session, at, secret_like) "
        "VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
        (row["id"], row["document_id"], row["thread_id"], field_names["geste"], field_names["contenu"],
         field_names["legende"], motif, row["version"], dp.OPEN, agent_id, session_id, now,
         _reasons(None, secret_like)))
    return cur.lastrowid


async def _apply_change(con, p: dict, row: dict, agent_id: int, session_id: Optional[int],
                     now: str, to_resume: Iterable[str]) -> int:
    """Writes proposal `p` on block `row`: one more version, signed by whoever
    accepts it, attached to `p`. Returns the written version.
    """
    if p["geste"] == dp.ARCHIVING:
        await con.execute("UPDATE blocks SET archived_at = ?, archived_by = ? WHERE id = ?",
                          (now, agent_id, row["id"]))
    else:
        field_name = "legende" if row["type"] == "piece" else "contenu"
        new_ones = json.loads(p["secret_like"]) if p["secret_like"] else []
        await con.execute(
            f"UPDATE blocks SET {_BLOCK_COLUMN[field_name]} = ?, status = ?, secret_like = ? WHERE id = ?",
            (p[field_name], dt.status_after_edit(row["statut"], to_resume),
             _reasons(row["secret_like"], new_ones), row["id"]))
    await con.execute(
        "UPDATE blocks SET version = version + 1, updated_by = ?, updated_session = ?, "
        "updated_at = ? WHERE id = ?", (agent_id, session_id, now, row["id"]))
    await con.execute(_INSERT_VERSION_PROPOSAL,
                      (p["geste"], agent_id, session_id, now, p["id"], row["id"]))
    return row["version"] + 1


async def _close_out(con, proposition_id: int, etat: str, agent_id: int, session_id: Optional[int],
                 now: str, raison: Optional[str] = None,
                 version_result: Optional[int] = None) -> None:
    await con.execute(
        "UPDATE block_proposals SET state = ?, decided_by = ?, decided_session = ?, "
        "decided_at = ?, decision_reason = ?, result_version = ? WHERE id = ? AND state = ?",
        (etat, agent_id, session_id, now, raison, version_result, proposition_id, dp.OPEN))


async def propose(db, thread_id: int, bloc_id: int, check: Callable[[dict], None],
                   field_names: dict, motif: Optional[str], agent_id: int, session_id: Optional[int],
                   secret_like: list[str], now: str) -> tuple[int, Optional[int]]:
    """An open proposal on the block, at its current version (re-read INSIDE the
    transaction and submitted to `verifier`). The still open proposal of the
    same proposer on this block is withdrawn (replaced). Returns (its id, that
    of the replaced one or None).
    """
    async with db.transaction() as con:
        row = await _block_written(con, thread_id, bloc_id)
        check(row)
        avant = await _one(con, "SELECT id FROM block_proposals WHERE block_id = ? "
                               "AND by_agent = ? AND state = ?", (bloc_id, agent_id, dp.OPEN))
        if avant is not None:
            await _close_out(con, avant["id"], dp.WITHDRAWN, agent_id, session_id, now,
                         dp.REASON_SUPERSEDED)
        pid = await _insert_proposal(con, row, field_names, motif, agent_id, session_id,
                                         secret_like, now)
    return pid, avant["id"] if avant else None


async def decide(db, thread_id: int, proposition_id: int,
                  check: Callable[[dict, dict], None], etat: str, agent_id: int,
                  session_id: Optional[int], now: str, raison: Optional[str] = None,
                  to_resume: Iterable[str] = ("a_refaire",)) -> None:
    """Accepts, refuses or withdraws the proposal: it and its block are re-read
    INSIDE the transaction and submitted to `verifier(p, bloc)`. Accepted, it
    is written on the block (`_appliquer`).
    """
    async with db.transaction() as con:
        p = await _one(con, f"SELECT {_PROPOSAL_COLS} FROM {_PROPOSAL_FROM} "
                           "WHERE pr.id = ? AND pr.thread_id = ?", (proposition_id, thread_id))
        if p is None:
            raise LookupError(proposition_id)
        row = await _block_written(con, thread_id, p["bloc_id"])
        check(p, row)
        version = None
        if etat == dp.ACCEPTED:
            version = await _apply_change(con, p, row, agent_id, session_id, now, to_resume)
        await _close_out(con, proposition_id, etat, agent_id, session_id, now, raison, version)


async def correct(db, thread_id: int, bloc_id: int, check: Callable[[dict], None],
                   field_names: dict, motif: Optional[str], agent_id: int, secret_like: list[str],
                   now: str, to_resume: Iterable[str] = ("a_refaire",)) -> int:
    """The human's correction (`agent_id`: their human row, without session): a
    proposal accepted in the same action, written on the block. Returns its id.
    """
    async with db.transaction() as con:
        row = await _block_written(con, thread_id, bloc_id)
        check(row)
        pid = await _insert_proposal(con, row, field_names, motif, agent_id, None, secret_like,
                                         now)
        p = {"id": pid, "geste": field_names["geste"], "contenu": field_names["contenu"],
             "legende": field_names["legende"], "secret_like": _reasons(None, secret_like)}
        version = await _apply_change(con, p, row, agent_id, None, now, to_resume)
        await _close_out(con, pid, dp.ACCEPTED, agent_id, None, now, version_result=version)
    return pid


# -- the human's last feedback --------------------------------------------


async def feedback_human(db, thread_id: int, document_id: int) -> Optional[str]:
    """When the human last sent their feedback on this document ("Send my feedback
    to the thread", "Validate", "I have decided"): the date of the thread line
    these actions write; None otherwise.
    """
    rows = await db.fetchall(
        "SELECT created_at FROM messages WHERE thread_id = ? AND event = 'document' "
        "AND json_extract(event_data, '$.document') = ? "
        "AND json_extract(event_data, '$.travail') "
        "AND (json_extract(event_data, '$.retours') OR json_extract(event_data, '$.fini')) "
        "ORDER BY id DESC LIMIT 1", (thread_id, document_id))
    return rows[0]["created_at"] if rows else None


async def blocks_since(db, document_id: int, since: str) -> list[int]:
    """The live blocks an agent added, edited or restored after `depuis` (a move
    or a remark do not count).
    """
    rows = await db.fetchall(
        "SELECT DISTINCT b.id FROM blocks b JOIN block_versions v ON v.block_id = b.id "
        "JOIN agents a ON a.id = v.by_agent "
        "WHERE b.document_id = ? AND b.archived_at IS NULL AND v.at > ? "
        "AND v.operation IN ('ajout', 'modification', 'restauration') AND a.agent_type <> ? "
        "ORDER BY b.id", (document_id, since, HUMAN_TYPE))
    return [r["id"] for r in rows]
