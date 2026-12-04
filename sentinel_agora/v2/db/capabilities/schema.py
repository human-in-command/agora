"""The capability model in the database (migration v19; migrations v24 and v25).
Split out of `db/capabilities.py`: schema and column migrations only.

The VOCABULARY (what each capability is) is not here: it lives in a versioned
file (`v2/capacites.yaml`). The database keeps what each machine's connector
declares and measures, by scope:

- `machines.capacites` (v24): the machine: machine-scope capabilities, roots,
  inventory (tools, roots, accounts: detected, confirmed, excluded), connector
  version;
- `installations`: a tool on a machine (machine x tool), its measured version
  and what the connector declares (JSON: installation-scope capabilities,
  state, repositories, permission); `mesure_le`: its last wait for actions
  (alive);
- `comptes`: a GLOBAL account at a provider (subscription or API), key `cle`
  (v25): the provider's stable identifier, or `<provider>:machine:<poste>` for
  an account the provider does not identify (local to the machine); its
  declared capabilities and the machines that consume it;
- `comptes_alias` (v25): the local accounts the user linked to another account
  ("same account as thinkpad's"); key (owner_user_id, cle) since v42;
- `choix_inventaire` (v25): what the user confirmed or excluded from each
  machine's inventory (tool, root, account); without a row, the element is "to
  confirm";
- `quotas`: the windows of an account (5 h, week, balance), with the source,
  the machine that measured (v25) and the reliability of the measurement;
- on `sessions`: `installation_id`, `compte_id`, `capacites` (`poste` key: what
  the connector declares about the session, JSON), and the session measurements
  `modele`, `contexte_utilise`, `contexte_max`, `en_tour`, `mesure_le` (the
  reception) and `mesure_du` (when the value was taken, as told by the
  machine);
- `actions`: the queue of Agora's requests to a layer (spawn a session,
  measure, compact…), created empty. Guards validated by the user: any actor
  may request (`demandeur_kind`), everything is traced (the row stays,
  `profondeur` counts the cascade: it no longer bounds anything), general
  switch (`actions.actif`, off by default).

**Isolated block**: everything this model adds to the schema is here, in one
block (`SCHEMA` for the tables, `SESSIONS_ALTERS` for the `sessions` columns,
added at the end of the table). A new database receives them after the full
schema (`schema.full_sql`), hence the shape of a migrated database, column for
column. Migration v18 -> v19 (`migrer`) is removed: production is beyond it.
"""

from __future__ import annotations

# (migration v25) An account is GLOBAL, identified by its `cle`: the provider's
# stable identifier (`anthropic:<org>:<account>`, `zai:<id>`), never a token;
# failing that, `<provider>:machine:<poste>` (account local to the machine,
# which the user can link to another). No more `(provider, libelle)`
# uniqueness: two distinct "Claude" accounts remain two accounts. A new
# database receives this shape directly (migration v24 -> v25, which rebuilt
# the table, is removed: production has been at 25).
ACCOUNTS_TABLE = """CREATE TABLE IF NOT EXISTS comptes (
    id         INTEGER PRIMARY KEY,
    provider   TEXT NOT NULL CHECK (length(provider) BETWEEN 1 AND 40),
    libelle    TEXT NOT NULL CHECK (length(libelle) BETWEEN 1 AND 100),
    type       TEXT NOT NULL CHECK (type IN ('abonnement','api')),
    capacites  TEXT CHECK (capacites IS NULL OR json_valid(capacites)),
    cree_le    TEXT NOT NULL,
    cle        TEXT NOT NULL UNIQUE CHECK (length(cle) BETWEEN 3 AND 300)
) STRICT"""

# One statement per element (pattern of `PRESETS_SQL`): a new database receives
# them in the script. Order: accounts before installations (reference), actions
# last.
SCHEMA_SQL = (
    ACCOUNTS_TABLE,
    """CREATE TABLE IF NOT EXISTS installations (
    id         INTEGER PRIMARY KEY,
    machine_id INTEGER NOT NULL REFERENCES machines(id),
    outil      TEXT NOT NULL CHECK (length(outil) BETWEEN 1 AND 40),
    version    TEXT CHECK (version IS NULL OR length(version) BETWEEN 1 AND 40),
    compte_id  INTEGER REFERENCES comptes(id),
    capacites  TEXT CHECK (capacites IS NULL OR json_valid(capacites)),
    mesure_le  TEXT,
    UNIQUE (machine_id, outil)
) STRICT""",
    """CREATE TABLE IF NOT EXISTS quotas (
    id          INTEGER PRIMARY KEY,
    compte_id   INTEGER NOT NULL REFERENCES comptes(id),
    fenetre     TEXT NOT NULL CHECK (length(fenetre) BETWEEN 1 AND 40),
    utilisation REAL CHECK (utilisation IS NULL OR utilisation >= 0),
    remise_le   TEXT,
    mesure_le   TEXT NOT NULL,
    source      TEXT NOT NULL CHECK (length(source) BETWEEN 1 AND 200),
    fiabilite   TEXT NOT NULL CHECK (fiabilite IN ('officiel','observe','suppose')),
    UNIQUE (compte_id, fenetre)
) STRICT""",
    """CREATE TABLE IF NOT EXISTS actions (
    id                 INTEGER PRIMARY KEY,
    type               TEXT NOT NULL CHECK (length(type) BETWEEN 1 AND 40),
    cible_session      INTEGER REFERENCES sessions(id),
    cible_installation INTEGER REFERENCES installations(id),
    cible_compte       INTEGER REFERENCES comptes(id),
    demandeur_kind     TEXT NOT NULL CHECK (demandeur_kind IN ('agent','humain','operateur')),
    demandeur_agent    INTEGER REFERENCES agents(id),
    demandeur_session  INTEGER REFERENCES sessions(id),
    demandeur_handle   TEXT NOT NULL,
    fil_origine        INTEGER REFERENCES threads(id),
    parent_action      INTEGER REFERENCES actions(id),
    profondeur         INTEGER NOT NULL CHECK (profondeur >= 1),
    etat               TEXT NOT NULL DEFAULT 'demandee'
                       CHECK (etat IN ('demandee','refusee','en_cours','faite','echouee','annulee')),
    parametres         TEXT CHECK (parametres IS NULL OR json_valid(parametres)),
    resultat           TEXT CHECK (resultat IS NULL OR json_valid(resultat)),
    demande_le         TEXT NOT NULL,
    fini_le            TEXT,
    CHECK (cible_session IS NOT NULL OR cible_installation IS NOT NULL
           OR cible_compte IS NOT NULL)
) STRICT""",
    """CREATE INDEX IF NOT EXISTS ix_actions_etat ON actions(etat, demande_le)""",
)
SCHEMA = "".join(stmt + ";\n" for stmt in SCHEMA_SQL)

# The `sessions` columns, at the end of the table (same rank in the new
# database and in the migrated one). (name, definition)
SESSIONS_COLUMNS = (
    ("installation_id", "INTEGER REFERENCES installations(id)"),
    ("compte_id", "INTEGER REFERENCES comptes(id)"),
    ("capacites", "TEXT CHECK (capacites IS NULL OR json_valid(capacites))"),
    ("modele", "TEXT CHECK (modele IS NULL OR length(modele) BETWEEN 1 AND 100)"),
    ("contexte_utilise", "INTEGER CHECK (contexte_utilise IS NULL OR contexte_utilise >= 0)"),
    ("contexte_max", "INTEGER CHECK (contexte_max IS NULL OR contexte_max > 0)"),
    ("en_tour", "INTEGER CHECK (en_tour IS NULL OR en_tour IN (0,1))"),
    ("mesure_le", "TEXT"),
    # When the VALUE was taken, as told by the machine: `mesure_le` stays the
    # reception (only it says `perimee`: a silent machine).
    ("mesure_du", "TEXT"),
)
SESSIONS_ALTERS = tuple(f"ALTER TABLE sessions ADD COLUMN {name_value} {defn}"
                        for name_value, defn in SESSIONS_COLUMNS)
TABLES = ("comptes", "installations", "quotas", "actions")

# For the new database: the same block, run after the full schema.
FULL_SQL = SCHEMA + "".join(stmt + ";\n" for stmt in SESSIONS_ALTERS)

# (migration v24) What the CONNECTOR declares about its machine: machine-scope
# capabilities (`agora/host.fs.browse`), roots, inventory (tools, roots,
# accounts: detected / confirmed / excluded), connector version. A column at
# the end of the table, NULL everywhere; a new database receives it last
# (`schema.full_sql`), the shape of a migrated database.
MACHINES_COLONNE = ("capacites", "TEXT CHECK (capacites IS NULL OR json_valid(capacites))")
MACHINES_ALTER = f"ALTER TABLE machines ADD COLUMN {MACHINES_COLONNE[0]} {MACHINES_COLONNE[1]}"
MACHINES_SQL = MACHINES_ALTER + ";\n"


# (Migration 23 -> 24 that set this column is removed: production has been at
# 24.)


# -- confirmation and global accounts (migration v25) ----------------
#
# - `choix_inventaire`: what the user confirmed or excluded, per machine, from
#   the inventory its connector detects (kind `outil`: the tool name; `racine`:
#   the path; `compte`: the account key as THAT machine pushes it). Without a
#   row: "to confirm" (detected). The connector reads these choices back (`GET
#   /v2/poste/configuration`) and applies them.
# - `comptes_alias`: a LOCAL account (without a provider identifier) the user
#   linked to another account; what its machine pushes goes to the targeted
#   account.
# - `quotas.machine`: the machine that measured the window (the freshest wins,
#   shown with its machine).
# (v59) The `depot` kind (the approval box of a repository, key: its normalized
# path, `domain/lancement.cle_depot`). The CHECK follows `GENRES`; a new
# database takes it as is, migration 58 -> 59 rebuilds the table (`SQL_V59`).
# `racine_confiance` (same v59): the "trust new repositories" option of a root
# (key: the root, like the `racine` kind).
# Historical v59 kinds kept in `_CHOICE_COLUMNS` for fresh databases before
# reversible migrations (`compat/migrations.py`) widen the CHECK constraint.
_V59_KINDS = ("outil", "racine", "compte", "depot", "racine_confiance")
KINDS = _V59_KINDS + ("repository_zdr",)
_CHOICE_COLUMNS = """(
    id         INTEGER PRIMARY KEY,
    machine_id INTEGER NOT NULL REFERENCES machines(id),
    genre      TEXT NOT NULL CHECK (genre IN (""" + ",".join(f"'{g}'" for g in _V59_KINDS) + """)),
    cle        TEXT NOT NULL CHECK (length(cle) BETWEEN 1 AND 1024),
    etat       TEXT NOT NULL CHECK (etat IN ('confirme','exclu')),
    decide_le  TEXT NOT NULL,
    decide_par TEXT NOT NULL CHECK (length(decide_par) BETWEEN 1 AND 100),
    UNIQUE (machine_id, genre, cle)
) STRICT"""
CHOICE_TABLE = "CREATE TABLE IF NOT EXISTS choix_inventaire " + _CHOICE_COLUMNS
TOOL_ACCOUNT_CHOICES_SQL = """CREATE TABLE IF NOT EXISTS tool_account_choices (
    tool_account_id INTEGER NOT NULL REFERENCES tool_accounts(id) ON DELETE CASCADE,
    kind            TEXT NOT NULL CHECK (kind IN ('manual_only')),
    state           TEXT NOT NULL CHECK (state IN ('confirmed','excluded')),
    decided_at      TEXT NOT NULL,
    decided_by      TEXT NOT NULL CHECK (length(decided_by) BETWEEN 1 AND 100),
    PRIMARY KEY (tool_account_id, kind)
) STRICT"""
ALIAS_TABLE = """CREATE TABLE IF NOT EXISTS comptes_alias (
    cle       TEXT PRIMARY KEY CHECK (length(cle) BETWEEN 3 AND 300),
    compte_id INTEGER NOT NULL REFERENCES comptes(id),
    machine   TEXT NOT NULL CHECK (length(machine) BETWEEN 1 AND 63),
    pose_le   TEXT NOT NULL,
    pose_par  TEXT NOT NULL CHECK (length(pose_par) BETWEEN 1 AND 100)
) STRICT"""
QUOTAS_COLONNE = ("machine", "TEXT CHECK (machine IS NULL OR length(machine) BETWEEN 1 AND 63)")
QUOTAS_ALTER = f"ALTER TABLE quotas ADD COLUMN {QUOTAS_COLONNE[0]} {QUOTAS_COLONNE[1]}"
V25_TABLES = ("choix_inventaire", "comptes_alias")
# The new database: the same block, last (the shape of a migrated database).
V25_SQL = "".join(s + ";\n" for s in (QUOTAS_ALTER, CHOICE_TABLE, ALIAS_TABLE))

# (migration v42) An alias belongs to the owner of the account it targets, and
# its key is only unique at theirs. Two users who each have a machine of the
# same name have the same local key (`<provider>:machine:<poste>`): with `cle`
# alone as primary key, the second one's link overwrote the first one's alias.
# The table is rebuilt (SQLite does not change a primary key in place); each
# alias receives the owner of its account. The same statements for the new
# database (its table is empty) and for the migration.
ALIAS_V42 = """CREATE TABLE comptes_alias_neuve (
    owner_user_id INTEGER NOT NULL REFERENCES users(id),
    cle           TEXT NOT NULL CHECK (length(cle) BETWEEN 3 AND 300),
    compte_id     INTEGER NOT NULL REFERENCES comptes(id),
    machine       TEXT NOT NULL CHECK (length(machine) BETWEEN 1 AND 63),
    pose_le       TEXT NOT NULL,
    pose_par      TEXT NOT NULL CHECK (length(pose_par) BETWEEN 1 AND 100),
    PRIMARY KEY (owner_user_id, cle)
) STRICT"""
SQL_V42 = (
    ALIAS_V42,
    "INSERT INTO comptes_alias_neuve (owner_user_id, cle, compte_id, machine, pose_le, "
    "pose_par) SELECT c.owner_user_id, a.cle, a.compte_id, a.machine, a.pose_le, a.pose_par "
    "FROM comptes_alias a JOIN comptes c ON c.id = a.compte_id",
    "DROP TABLE comptes_alias",
    "ALTER TABLE comptes_alias_neuve RENAME TO comptes_alias",
)

# (v53) The served reasoning level, measured by the connector (ZCode: `variant`
# of its last turn), which a handoff successor takes over along with the model.
# At the end of the table, new database as migrated (the v53 block is run last
# by `schema.full_sql`). The pattern: `domain/metrics.RE_RAISONNEMENT`.
SQL_V53 = (
    "ALTER TABLE sessions ADD COLUMN raisonnement TEXT "
    "CHECK (raisonnement IS NULL OR length(raisonnement) BETWEEN 1 AND 40)",
)

# (migration v59) `choix_inventaire` rebuilt for the kinds `depot` and
# `racine_confiance` (nothing references it; rows taken over as is).
SQL_V59 = (
    "CREATE TABLE choix_inventaire_v59 " + _CHOICE_COLUMNS,
    "INSERT INTO choix_inventaire_v59 (id, machine_id, genre, cle, etat, decide_le, decide_par) "
    "SELECT id, machine_id, genre, cle, etat, decide_le, decide_par FROM choix_inventaire",
    "DROP TABLE choix_inventaire",
    "ALTER TABLE choix_inventaire_v59 RENAME TO choix_inventaire",
)
CHOICE_STATES = ("confirme", "exclu")
# The pure functions on an account key and the merge of two joined accounts now
# live in `domain/capabilities.py`. Re-exported here: the public names remain
# importable for existing callers (`services/capabilities.py`,
# `test_comptes_globaux.py`).
from ...domain.capabilities import (  # noqa: E402  (after the schema constants)
    BROWSER, REASON_ROOTS, RESERVED_SEGMENTS, RE_SEGMENT,
    local_key, local_machine, account_key, refused_identifier,
    bound_roots, merge_hosts, merge_quotas,
)
