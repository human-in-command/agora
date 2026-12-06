"""Assembles the v2 schema (§1) and sets it on a new database.

Versions of `PRAGMA user_version`:
- 0, empty database: complete creation at the current version (50).
- (history) 15 -> 16 (foundation of the refactoring): `messages.event` (closed
  list of domain/events.py, CHECK) and `messages.event_data` (JSON) added with
  ALTER, NULL everywhere. Migration removed, production has been at 16.
- (history) 16 -> 17 (declared availability of a session): `sessions.presence`,
  `presence_note`, `presence_at` with ALTER. Migration removed, production has
  been at 17.
- (history) 17 -> 18 ("for" a session): `messages.pour_session` with ALTER.
  Migration removed, production has been at 18.
- (history) 18 -> 19 (foundation of the capability model): tables `comptes`,
  `installations`, `quotas`, `actions` and `sessions` columns (block in
  `db/capabilities.py`). Migration removed, production has been at 19.
- (history) 19 -> 20 (journal of refused writes): table `write_refusals`.
  Migration removed, production has been at 20.
- (history) 20 -> 21 (pending invitations and entry requests): tables
  `pending_invitations` and `entry_requests` (block in `db/invitations.py`).
  Migration removed, production has been at 21.
- (history) 21 -> 22 (machine system): columns `machines.systeme` (JSON) and
  `sessions.shell`, NULL everywhere (block in `db/systeme.py`). Migration
  removed, production has been at 22.
- (history) 22 -> 23: table `messages` rebuilt
  (`messages.reconstruire_messages`, kept for the next new event: the pattern
  stays). Migration removed, production has been at 23.
- (history) 23 -> 24: column `machines.capacites` (JSON): what the machine's
  connector declares about it. Migration removed, production has been at 24.
- (history) 24 -> 25 (confirmation by the user and global accounts): table
  `comptes` rebuilt (key `cle`), tables `choix_inventaire` and `comptes_alias`,
  column `quotas.machine`. Migration removed, production has been at 25.
- (history) 25 -> 26 (delivery by the connector): columns `sessions.livreur`
  (`relais` by default, or `connecteur`) and `sessions.livreur_le`, with ALTER
  (block in `db/connector_delivery.py`). Migration removed, production has been at 26.
- (history) 26 -> 27 (installation code of the Go client): table
  `installation_codes` and its index (block in `db/installation.py`). Migration
  removed, production has been at 27.
- 27: **migration** to 28: no production row used the modes `fin_de_tour`/`api`
  any more (checked read-only before writing this block): removed from the
  CHECKs of `sessions.wake_mode`, `thread_receipts.mode` and
  `request_statuses.received_mode` (`breadcrumbs.received_mode` never had this
  CHECK: nothing to remove there). `sessions.livreur`: `relais` (historical
  default, "not claimed yet") becomes NULL, which is now its default (CHECK `IS
  NULL OR = 'connecteur'`). `sessions.capacites`: the earlier keys still
  present next to `poste` on some rows are removed (only `poste`
  (`domain.capabilities.CLE_POSTE`) is ever read). Three tables rebuilt in ONE
  transaction (`sessions`, `thread_receipts`, `request_statuses`: SQLite does
  not modify a CHECK in place), foreign keys disabled during the rebuild
  (`sessions` is referenced by many tables), checked before committing (pattern
  of 24 -> 25). Block `_migrate_27_28` below.
- (14 -> 15: full identity; migration removed, production has been at 15.)
- (13 -> 14: the `presets` table; migration removed, production is at 14.
  `PRESETS_SQL` stays here, SQL held in a single place.)
- 28: **migration** to 29: column `sessions.mesure_du` with ALTER (when the
  VALUE was taken, as told by the machine: `mesure_le` stays the reception),
  and `breadcrumbs.kind` knows `signe` (the deliberate action of `agora signe`,
  the only one to pass the mute, removed in v54): the table is rebuilt, its
  CHECK cannot be modified in place (pattern of 27 -> 28, shorter: nothing
  references `breadcrumbs`). Block `_migrate_28_29` below.
- 29: **migration** to 30: table `repo_colors`: the scene color of a repository
  leaves the `interface.agent_colors` table of the YAML for the database.
  `services/vue_reseau.py` reads it and attributes on the fly the smallest free
  box to a repository seen without a row (persistent, stable insertion); `PUT
  /v2/ui/reseau/couleur` sets the interface's. Seeded with the four production
  entries of the YAML, brought back to boxes 0..3 of the palette of reseau.js
  (1..4 before). Nothing references the table: a single transaction,
  interrupted it leaves nothing. Block `_migrate_29_30` below.
- 30: **migration** to 31: table `quotas_historique`: every quota measurement
  received from the connector leaves a row there (account, window, utilization,
  remise_le, measurement time), purged beyond 7 days as we go
  (`db/capabilities/accounts.py`), served to the header by `GET
  /v2/ui/quotas/historique`. The table `quotas` stays the STATE (the last
  measurement per window), the history is the journal. Nothing references the
  table, nothing to seed: a single transaction, interrupted it leaves nothing
  (pattern of `_migrate_29_30`). Block `_migrate_30_31` below.
- 31: **migration** to 32: table `presets` rebuilt without the upper-bound
  CHECK on `content` (1..4000 hardcoded): the cap of a content now lives in the
  configuration (`messages.content_max`, 32,000 by default), which SQL cannot
  read; the CHECK only keeps non-empty, as the title keeps its bound of 100 (it
  is not settable). Nothing references the table: a single transaction,
  interrupted it leaves nothing (pattern of `_migrate_28_29`, shorter). Block
  `_migrate_31_32` below.
- 32: **migration** to 33 (multi-user work; glossary): the people tables
  (`db/personnes/`: `platform_settings`, `users`, `organizations`,
  `memberships`, `teams`, `team_members`, `audit_log`); one user per human
  identity (`domain.personnes.utilisateurs_des_humains`: the oldest is platform
  admin, owner of their organization named like them, member of its team
  "Général"); `owner_user_id NOT NULL` on `machines`, `comptes`, `presets`,
  `repo_colors` (everything that exists goes to the admin), per-owner
  uniqueness; `agents` gains `user_id` (CHECK: human type <=> non-NULL
  `user_id`) and loses `broadcast_subscribed` (read by nothing since broadcast
  was removed). The human KEEPS their machine: no read changes. Five tables
  rebuilt (SQLite does not add a NOT NULL column nor change a uniqueness in
  place) in ONE transaction, foreign keys disabled outside a transaction
  (pattern of `_migrate_27_28`); before committing, the counts (agents,
  participations, messages by author, sessions, and the rows of rebuilt tables)
  must be identical and foreign key violations must not increase. A database
  that has material but no human is refused (nobody to give it to). A new
  database receives the same block (`full_sql` = `full_sql_v32` + `_V33_DDL`):
  the same shape as a migrated database, by construction. Block
  `_migrate_32_33`.
- 33: **migration** to 34 (per-user sign-in): tables `auth_factors` and
  `ui_sessions` (`db/personnes/schema.py`, `SQL_V34`), `owner_user_id` (NULL)
  on `installation_codes` and `enrollments` with ALTER. The earlier interface
  code (`interface-code.json`: salt and scrypt fingerprint, never the code)
  becomes the "code" factor of the only platform admin, and the still valid
  sessions of `<code_file>.sessions.json` (same salt, not expired) become
  theirs: their code, URL and browser sessions do not change. The files are
  only read (never again afterwards). A code file present but unreadable, or
  without a single admin to give it to: refusal, nothing is written. One
  transaction. The file path comes from the configuration (`ensure(con,
  code_file=...)`, passed by `Database`); without a path, nothing is taken
  over. Block `_migrate_33_34`.
- 34: **migration** to 35 (thread scope and single access guard): `threads`
  rebuilt (referenced everywhere: foreign keys disabled outside a transaction,
  pattern of `_migrate_27_28`) with `scope` (`personal|team`), `owner_user_id`
  (personal thread) or `team_id` (team thread) (a CHECK requires exactly one of
  the two depending on the scope) and the CHECK of `type` without `broadcast`:
  threads of that type (archived) become `ferme`, their `louis_quote` kept.
  Each thread becomes personal to its creator's owner (the user of a human row,
  the owner of an agent's machine): no hardcoded name. A thread whose creator
  has no owner: refusal, nothing is written. Before committing, identical
  counts of threads, participations, messages and documents, foreign key
  violations not increasing. A new database receives the same block (`full_sql`
  = `full_sql_v34` + `_V35_DDL`). Rules: `domain/thread_scope.py`. Block
  `_migrate_34_35`.
- 35: **migration** to 36 (question to a human, no more hardcoded displayed
  name): `ALTER TABLE ... RENAME COLUMN` of the three `louis_*` columns:
  `threads.louis_quote` -> `human_quote`, `decisions.said_by_louis` ->
  `said_by_human`, `mandate_transfers.louis_spoke_at` -> `human_spoke_at` (no
  rebuild: data, CHECKs and indexes follow). A new database receives the same
  block (`full_sql_v36` = `full_sql_v35` + `_V36_DDL`). Block `_migrate_35_36`.
- 36: **migration** to 37 (organizations, teams, invitations): table
  `invitations` and its index (`db/personnes/schema.py`, `SQL_V37`): the code's
  fingerprint, never the code. Nothing to take over or seed: one transaction,
  identical counts of the people tables before committing. A new database
  receives the same block (`full_sql` = `full_sql_v36` + `SQL_V37`). Block
  `_migrate_36_37`.
- 37: **migration** to 38 (enrollment and spawn tied to the owner). No new
  column: the owner of an installation code or enrollment is `owner_user_id`
  since v34. Rows from before v34 (NULL) receive the only platform admin (the
  rule of `proprietaire_par_defaut`, no hardcoded name): the fallback no longer
  serves history. Rows without an owner but no single admin to give them to:
  refusal, nothing is written. One transaction; identical counts of both
  tables, no more row without an owner before committing. A new database has
  nothing to fill (`full_sql` = `full_sql_v37`). Block `_migrate_37_38`.
- 38: **migration** to 39 (availability and liaison): table `availabilities`
  and its indexes (`db/availability.py`, `SQL_V39`). Nothing to take over or
  seed: one transaction, identical counts of neighbor tables before committing.
  A new database receives the same block (`full_sql` = `full_sql_v38` +
  `SQL_V39`). Block `_migrate_38_39`.
- 39: **migration** to 40 (announcement and take): tables `announcements` and
  `announcement_takes` and their indexes (`db/announcements.py`, `SQL_V40`): the
  partial unique index on the current take settles two simultaneous takes.
  Nothing to take over or seed: one transaction, identical counts of neighbor
  tables before committing. A new database receives the same block (`full_sql`
  = `full_sql_v39` + `SQL_V40`). Block `_migrate_39_40`.
- 40: **migration** to 41 (1-1 thread between liaisons):
  `threads.team_visibility` (`team|participants`, default `team`) with `ALTER
  TABLE ADD COLUMN` (`db/threads/schema.py`, `SQL_V41`); all existing threads
  stay `team`. One transaction, identical counts of neighbor tables before
  committing. A new database receives the same block (`full_sql` =
  `full_sql_v40` + `SQL_V41`). Block `_migrate_40_41`.
- 41: **migration** to 42: `comptes_alias` rebuilt (`db/capabilities/schema.py`,
  `SQL_V42`), primary key (owner_user_id, cle) instead of the key alone: two
  users who each have a machine of the same name have the same local key. Each
  alias receives the owner of the account it targets; an alias whose account is
  missing has nobody to return to: refusal, nothing is written. One
  transaction; identical counts of neighbor tables and aliases before
  committing. A new database receives the same block (`full_sql` =
  `full_sql_v41` + `SQL_V42`). Block `_migrate_41_42`.
- 42: **migration** to 43: `announcement_takes.liaison_thread_id` (the take's
  1-1 thread, opened in the same transaction) with `ALTER TABLE ADD COLUMN`
  (`db/announcements.py`, `SQL_V43`); existing takes find their thread as it was set
  up then (`REPRISE_V43`: by the subject "Annonce N"). One transaction,
  identical counts of neighbor tables before committing. A new database
  receives the same block (`full_sql` = `full_sql_v42` + `SQL_V43`). Block
  `_migrate_42_43`.
- 43: **migration** to 44 (last traces of broadcast): `breadcrumbs` rebuilt
  without `broadcast` in the CHECK of `kind` (`db/delivery/schema.py`,
  `SQL_V44`); entries of that kind are not taken over (33 in production, the
  last one in September), and the AUTOINCREMENT counter keeps its value (no
  already served id is reused). Nothing references the table. One transaction;
  neighbor table counts are identical and those of `breadcrumbs` drop by the
  `broadcast` entries alone before committing. A new database receives the same
  block (`full_sql` = `full_sql_v43` + `SQL_V44`). Block `_migrate_43_44`. The
  texts of `threads.type` and `agents.broadcast_subscribed` in the schema
  modules are the original shape, rebuilt by migrations 33 and 35.
- 44: **migration** to 45 (thread pins): table `thread_pins` (user x thread,
  primary key on both, STRICT; `db/pins.py`, `SQL_V45`). Nothing to take
  over or seed: one transaction, identical neighbor table counts and no foreign
  key violated before committing. A new database receives the same block
  (`full_sql` = `full_sql_v44` + `SQL_V45`). Block `_migrate_44_45`.
- 45: **migration** to 46 (thread marks): `thread_pins` rebuilt with `kind`
  (`epingle`, `attente`, `fond`; CHECK, default `epingle`) and `note` (only on
  `attente`, 120 characters at most; CHECK): `db/pins.py`, `SQL_V46`. Each
  existing pin becomes `epingle`, same set date. Nothing references the table.
  One transaction; neighbor table and `thread_pins` counts are identical, all
  rows are `epingle` without note and no foreign key is violated before
  committing. A new database receives the same block (`full_sql` =
  `full_sql_v45` + `SQL_V46`). Block `_migrate_45_46`.
- 46: **migration** to 47 (attachments): table `pieces` (thread, carrier
  message, name, type recognized from content, size, fingerprint, author, date;
  STRICT, CHECK on type and bounds: `db/attachments.py`, `SQL_V47`). The bytes live
  on disk, not in the database. Nothing to take over or seed: one transaction,
  identical neighbor table counts, empty table and no foreign key violated
  before committing. A new database receives the same block (`full_sql` =
  `full_sql_v46` + `SQL_V47`). Block `_migrate_46_47`.
- 47: **migration** to 48 (Agora exposed over public HTTPS): tables `ui_logins`
  (journal of interface sign-ins) and `ui_login_limits` (counters of the
  attempt limit, per IP and safety net), column `ui_sessions.code_court`
  (default 0): block in `db/personnes/schema.py`, `SQL_V48`. Nothing to take
  over: the "code" factors (`auth_factors`) are not touched, earlier codes
  remain valid; open sessions stay open. One transaction; counts and content of
  `auth_factors` (table fingerprint, never read in plaintext), counts of
  `ui_sessions` and neighbor tables identical, new tables empty and no foreign
  key violated before committing. A new database receives the same block
  (`full_sql_v48` = `full_sql_v47` + `SQL_V48`). Block `_migrate_47_48`.
- 48: **migration** to 49 (scheduled wake-ups of a thread): table `reveils`
  (thread, number in the thread, text, first deadline, interval, end, next
  deadline, count, who set it, state and end reason; STRICT, CHECK:
  `db/reveils.py`, `SQL_V49`), and table `messages` rebuilt for the event
  `reveil` in the CHECK of `event` (`messages.reconstruire_messages`, pattern
  of 22 -> 23: foreign keys disabled OUTSIDE a transaction, checked before
  committing). One transaction; counts of `messages` and neighbor tables
  identical, `reveils` born empty, no additional foreign key violation before
  committing. A new database receives the same block (`full_sql` =
  `full_sql_v48` + `SQL_V49`) and the up-to-date CHECK of `messages`. Block
  `_migrate_48_49`.
- 49: **migration** to 50 (secret entrusted from the interface): tables
  `secrets` (the announcing message, the note, who, when, deadline, recipients
  and receipts, erasure and its reason), `secret_clairs` (the plaintext alone,
  deleted at erasure) and `secret_destinataires` (the sessions frozen at send,
  and when each received it): `db/secrets.py`, `SQL_V50`. Nothing to take over:
  the tables are born empty. One transaction; identical neighbor table counts,
  new tables empty and no foreign key violated before committing. A new
  database receives the same block (`full_sql` = `full_sql_v49` + `SQL_V50`).
  Block `_migrate_49_50`.
- 50: **migration** to 51 (ZIP archives as attachments): `pieces` rebuilt with
  `application/zip` in the CHECK of `type` (`db/attachments.py`, `SQL_V51`); the
  only change: same columns copied as is, same index. Nothing references the
  table; foreign keys therefore stay active. One transaction; identical
  neighbor table and `pieces` counts, identical `pieces` content (row
  fingerprint), the CHECK carries `application/zip` and no foreign key is
  violated before committing. A new database receives the same block
  (`full_sql` = `full_sql_v50` + `SQL_V51`). Block `_migrate_50_51`.
- 51: **migration** to 52 (table `relais`). Block `_migrate_51_52`.
- 52: **migration** to 53 (`sessions.raisonnement`). Block `_migrate_52_53`.
- 53: **migration** to 54 (mute disappears): each mute of `thread_mutes`
  becomes a departure from the thread according to the pure plan of
  `domain/mutes.convertir` (open thread: departure and line "X a quitté le
  fil"; closed thread: departure without a line; archived thread: nothing; the
  last participant stays; the creator hands over creation), then the table is
  dropped (`delivery.SQL_V54`). Safeguards: the removed participations are
  exactly those of the plan, one more row in `messages` per announced
  departure, no more `thread_mutes`, no additional foreign key violation. New
  database: `full_sql` = `full_sql_v53` + `SQL_V54`. Block `_migrate_53_54`.
- 54: **migration** to 55 (schedulable wake-ups): `reveils` rebuilt
  (`reveils.SQL_V55`) for the column `jours` ("every Monday at 09:00") and a
  text at the cap of a message; rows taken over as is. Safeguards: same rows
  (counts and identifiers), column and index present, no additional foreign key
  violation. New database: `full_sql` = `full_sql_v54` + `SQL_V55`. Block
  `_migrate_54_55`.
- 55: **migration** to 56 (working documents made of blocks): tables
  `documents_travail`, `blocs` and `blocs_versions` (`travail.SQL_V56`), born
  empty. Nothing references them, nothing to take over. Safeguards: neighbor
  tables keep their counts, the three tables and their indexes are there,
  empty, no additional foreign key violation. New database: `full_sql` =
  `full_sql_v55` + `SQL_V56`. Block `_migrate_55_56`.
- 56: **migration** to 57 (decision and remarks per block): `blocs_versions`
  rebuilt (`travail.SQL_V57`: the action `statut`, the column `statut`; rows
  taken over, status `a_voir`), blocks without status become `a_voir`, table
  `blocs_remarques` born empty. Nothing references `blocs_versions`: one
  transaction, foreign keys active. Safeguards: same neighbor counts and same
  versions (number and sum of numbers), no more block without status, remarks
  empty, no more temporary table, no additional foreign key violation. New
  database: `full_sql` = `full_sql_v56` + `SQL_V57`. Block `_migrate_56_57`.
- 57: **migration** to 58 (voluntary departure from a thread, with its reason,
  becomes the event `depart`): table `messages` rebuilt for `depart` in the
  CHECK of `event` (`messages.reconstruire_messages`, pattern of 48 -> 49).
  Rows are taken over as is (earlier departures remain `retrait`). Safeguards:
  identical counts of `messages` and neighbor tables, the CHECK carries
  `depart`, no additional foreign key violation. New database: `full_sql`
  unchanged (the CHECK there follows `EVENEMENTS_EN_BASE`). Block
  `_migrate_57_58`.
- 58: **migration** to 59 (per-repository approval): `choix_inventaire` rebuilt
  for the kinds `depot` and `racine_confiance` in the CHECK
  (`capacites.SQL_V59`, rows taken over as is; nothing references it), then the
  initial state of the boxes: each repository Claude Code already trusted on a
  machine (last declaration of claude-code, `a_approuver` false) starts ticked
  (`confirme`, decided by "reprise de la confiance de Claude Code").
  Safeguards: identical neighbor counts, old rows taken over (number and sum of
  ids), new rows = repositories taken over, the CHECK carries `depot`, no more
  temporary table, no additional foreign key violation. New database:
  `full_sql` unchanged (the CHECK there follows `capacites.GENRES`). Block
  `_migrate_58_59`.
- 59: **migration** to 60 (archive a whole document): `archive_le` and
  `archive_par` added with ALTER to `documents` and `documents_travail`
  (`documents.SQL_V60`, `travail.SQL_V60`), NULL everywhere. Nothing is taken
  over or rebuilt. Safeguards: identical neighbor counts, same documents
  (number and sum of ids), the four columns are there and empty, no additional
  foreign key violation. New database: `full_sql` = v59 shape + the four
  ALTERs. Block `_migrate_59_60`.
- 60: **migration** to 61 (global remark): `blocs_remarques` rebuilt
  (`travail.SQL_V61`) for a nullable `bloc_id` and a mandatory `document_id`.
  SQLite does not remove a NOT NULL through ALTER: the rows are taken over
  (same id, same block, document taken from the block). Nothing references the
  table. Safeguards: identical neighbor counts, same remarks (number, sum of
  ids, sum of blocks), each earlier remark keeps its block and that block's
  document, `bloc_id` nullable, `document_id` mandatory and filled, indexes
  present, no more temporary table, no additional foreign key violation. New
  database: `full_sql` = v60 shape + `SQL_V61`. Block `_migrate_60_61`.
- 61: **migration** to 62 (a single document object): `nature` on
  `documents_travail` (`trancher` for the existing ones, `lire` for each
  Markdown taken over), `documents.travail_id` to that document, `blocs`
  rebuilt for a content up to 100,000 (`travail.SQL_V62_BLOCS`; foreign keys
  disabled outside a transaction, the table is referenced). Each Markdown
  becomes a `lire` document of one text block (same thread, author, session,
  date, title, content, archive). Non-deleted `regard_doc` become global
  remarks. Nothing is erased: `documents.content` stays, `event_data` is not
  rewritten. Safeguards: earlier counts and sums unchanged, contents equal,
  `foreign_key_check` identical, `user_version` 62. New database: `full_sql` =
  v61 shape + the two ALTERs (`SQL_V62`); its `CREATE TABLE blocs` already has
  the cap. Block `_migrate_61_62`.
- 62: **migration** to 63 (retire a machine from the view):
  `machines.retired_at` added with ALTER, NULL everywhere. Nothing is taken
  over. Safeguards: identical neighbor table counts, same machines (number and
  sum of ids), the column is there and empty, no additional foreign key
  violation. New database: `full_sql` = v62 shape + the ALTER. Block
  `_migrate_62_63`.
- 63: **migration** to 64 (a human's visit to a working document): table
  `lectures_travail`, seeded for each user with a human row and each existing
  document, at the marker of the moment (`vu_le`: the migration time),
  otherwise the whole corpus would be "new" at deployment. Safeguards:
  identical neighbor table counts, one row per (human user, document), no
  additional foreign key violation. New database: `full_sql` = v63 shape +
  `lecture_travail.SQL_V64`, empty. Block `_migrate_63_64`.
- 64: **migration** to 65 (sections and proposals). `blocs` rebuilt
  (`travail.SQL_V65`): the `section` type, no more `section` column (never
  written). `blocs_versions` rebuilt keeping its rowids (the marker of
  `lectures_travail`): the action `restauration` and `proposition_id`. Table
  `blocs_propositions`, empty. `documents_travail.choix`, NULL everywhere: the
  default choices. `archive_le` and `archive_par` on `pieces` and `messages`
  (nothing is deleted, everything is archived), NULL everywhere. Foreign keys
  disabled outside a transaction (`blocs` is referenced). The "to review"
  headers of documents to decide (the screen's rule,
  `domain/decks.convertible_en_section`) become sections without status,
  without a version; those of documents to read stay text. Safeguards: each
  copy equals its original table row by row (rowid included for versions),
  identical neighbor table counts, no more `section` column, the CHECKs know
  `section` and `restauration`, indexes present, no more temporary table,
  `foreign_key_check` identical. New database: `full_sql` = v64 shape +
  `travail.SQL_V65`. Block `_migrate_64_65`.
- 65: **migration** to 66 (the remark anchored on a passage): `ancre` and
  `ancre_version` added with ALTER to `blocs_remarques` (`travail.SQL_V66`),
  NULL everywhere. Nothing is taken over or rebuilt. Safeguards: identical
  neighbor counts, same remarks (number and sum of ids), the two columns are
  there and empty, no additional foreign key violation. New database:
  `full_sql` = v65 shape + the two ALTERs. Block `_migrate_65_66`.
- 66: **migration** to 67 (the display of a send, `ligne` or `grand`):
  `affichage` added with ALTER to `messages` (frozen at send), `users` (the
  user's preference) and `agents` (an agent's default): `affichage.SQL_V67`;
  and "Resolved": `resolue_le` and `resolue_par` added to `blocs_remarques`
  (`travail.SQL_V67`). NULL everywhere. Nothing is taken over or rebuilt.
  Safeguards: identical neighbor counts, same messages and same remarks (number
  and sum of ids), the five columns are there and empty (`COLONNES_V67`), no
  additional foreign key violation. New database: `full_sql` = v66 shape + the
  five ALTERs. Block `_migrate_66_67`.
- 67: **migration** to 68 (a section may carry an attachment, the context
  image): table `blocs` rebuilt IDENTICALLY (`travail.SQL_V68`), only the type
  CHECK changes: a section keeps its content, its `piece_id` and `legende` are
  optional (the caption only with the attachment); `texte` and `piece` keep
  their exclusions. Nothing is taken over: the copy must equal the original
  table row by row. `blocs` is referenced (`blocs_versions`,
  `blocs_propositions`, `blocs_remarques`, `lectures_travail`): foreign keys
  disabled outside a transaction (pattern of 64 -> 65, without conversion or
  extra version). Safeguards: each copy equals its original table row by row,
  identical neighbor table counts, the CHECK carries the section with
  attachment, index `ix_blocs_document` present, no more temporary table,
  `foreign_key_check` identical. New database: `full_sql` = v67 shape +
  `travail.SQL_V68`. Block `_migrate_67_68`.
- 68: **migration** to 69 (the human's feedback on a review deck block, in the
  thread): `messages` rebuilt for the events `bloc_statut` and `bloc_remarque`
  (`messages.reconstruire_messages`, pattern of 57 -> 58). Nothing else:
  existing rows are taken over identically (number and sum of ids). Safeguards:
  identical neighbor counts, both events in the CHECK of `event`, no additional
  foreign key violation. New database: `full_sql` unchanged (table `messages`
  is already set with the current CHECK). Block `_migrate_68_69`.
- 69: **migration** to 70 (the human's remark on a whole document, in the
  thread): `messages` rebuilt for the event `document_remarque`
  (`messages.reconstruire_messages`, pattern of 57 -> 58). Nothing else:
  existing rows are taken over identically (number and sum of ids). Safeguards:
  identical neighbor counts, the event in the CHECK of `event`, no additional
  foreign key violation. New database: `full_sql` unchanged (table `messages`
  is already set with the current CHECK). Block `_migrate_69_70`.
- 70: **migration** to 71 (session activity and tokens): ten columns added with
  ALTER to `sessions` (current activity state, cumulative counters and their
  date), NULL everywhere, and the per-minute table `activite_minutes`, empty
  (`activite.SQL_V71`). Nothing is taken over or rebuilt. Safeguards: identical
  neighbor counts, same sessions (number and sum of ids), the ten columns are
  there and empty (`activite.COLONNES_V71`), no additional foreign key
  violation. New database: `full_sql` = v70 shape + `activite.SQL_V71`. Block
  `_migrate_70_71`.
- 71: **migration** to 72 (an attachment of any type): `pieces` rebuilt, only
  the CHECK of `type` changes: it admits the generic file
  `application/octet-stream` (`pieces.SQL_V72`, same columns copied by name,
  archives included, same index). `pieces` is referenced (`blocs`,
  `blocs_versions`): foreign keys disabled outside a transaction (pattern of 67
  -> 68). Safeguards: the copy equals the original row by row (`EXCEPT` in both
  directions, same counts), identical neighbor counts, the generic type in the
  CHECK, index present, no more temporary table, `foreign_key_check` identical.
  New database: `full_sql` = v71 shape + `pieces.SQL_V72`. Block
  `_migrate_71_72`.
- 72: **migration** to 73 (emoji reactions on a message): table `reactions`
  (one row per message, user and emoji; empty, `reactions.SQL_V73`), and
  `breadcrumbs` rebuilt, only the CHECK of `kind` changes: it admits
  `reaction`, the notification to the author agent (`delivery.SQL_V73`, pattern
  of 43 -> 44, all entries taken over). Safeguards: the copy equals the
  original row by row (`EXCEPT` in both directions, same counts), identical
  neighbor counts, AUTOINCREMENT counter restored, `reaction` in the CHECK,
  indexes present, `reactions` empty, no more temporary table,
  `foreign_key_check` identical. New database: `full_sql` = v72 shape +
  `delivery.SQL_V73` + `reactions.SQL_V73`. Block `_migrate_72_73`.
- 73: **migration** to 74 (an agent session reacts too, `agora reagir`):
  `reactions` rebuilt (`reactions.SQL_V74`, pattern of 72 -> 73): `user_id`
  optional, `session_id` added, one or the other (CHECK), one reaction per
  (message, session, emoji) in addition to (message, user, emoji). All
  reactions taken over identically. Safeguards: the copy equals the original
  row by row (`EXCEPT` in both directions, same counts), identical neighbor
  counts, `session_id` and the CHECK present, index present, no more temporary
  table, `foreign_key_check` identical. New database: `full_sql` = v73 shape +
  `reactions.SQL_V74`. Block `_migrate_73_74`.
- 74: **migration** to 75 (a thread's access, `libre` or `invitation`): column
  `threads.acces` with `ALTER TABLE ADD COLUMN` (`db/threads/schema.py`,
  `SQL_V75`, pattern of 40 -> 41), `NOT NULL DEFAULT 'invitation'`, CHECK
  (`libre`, `invitation`). ALL existing threads become `invitation` (none
  becomes free); it is creation that sets `libre`, for a personal thread.
  Safeguards: same counts in neighbor tables, no free thread after the
  migration. New database: `full_sql` = v74 shape + `threads.SQL_V75`. Block
  `_migrate_74_75`.
- 75: **migration** to 76 (the welcome served to each session, `agora fiche
  --servie`): table `accueils_servis` (`db/accueils_servis.py`, `SQL_V76`), one
  row per session, empty at migration. Safeguards: same counts in neighbor
  tables, the table present and empty. New database: `full_sql` = v75 shape +
  `accueils_servis.SQL_V76`. Block `_migrate_75_76`.
- 76: **migration** to 77 (the relaunch question disappears, the user's
  decision): sessions still in `relaunch_state = 'question'` become
  `sans_objet`; `relance` and `parallele` do not move. No structure changes
  (the CHECK keeps `question`, never set again): a new database is the v76
  shape. Safeguards: same counts in neighbor tables, no session in `question`,
  as many `relance` and `parallele` as before. Block `_migrate_76_77`.
- 77: **migration** to 78 (a repository's free color): column
  `repo_colors.couleur` with `ALTER TABLE ADD COLUMN` (`REPO_COLORS_SQL_V78`,
  pattern of 74 -> 75), lowercase `#rrggbb` or NULL (CHECK). NULL everywhere at
  migration: each repository keeps its box. Once set, it overrides `slot`,
  which stays the fallback box. Safeguards: same counts in neighbor tables, the
  same rows of `repo_colors` (repository, box, signature, owner), no color set.
  New database: `full_sql` = v77 shape + `REPO_COLORS_SQL_V78`. Block
  `_migrate_77_78`.
- 78: **migration** to 79 (live effort change): table `messages` rebuilt for
  the event `effort` (`messages.reconstruire_messages`, pattern of 69 -> 70):
  the effort change of a live session, a line without delivery. Nothing else:
  no data changes. Safeguards: same counts in neighbor tables, `messages` keeps
  its rows (number and sum of ids), the CHECK of `event` carries the event, no
  additional foreign key violation. New database: `messages.SCHEMA` follows
  `EVENEMENTS_EN_BASE`. Block `_migrate_78_79`.
- 79: **migration** to 80 (the measurement contract): columns `sessions.nature`
  (fill or cumulative), `sessions.mesure_etat` (ok or failure) and
  `sessions.mesure_raison` (the failure sentence, 300 characters at most), with
  ALTER: a session's measurement now says what it is worth and why it is
  missing. Nothing else: no data changes. Safeguards: same counts in neighbor
  tables, the three columns are there and empty. New database: the same ALTERs
  after the CREATE (`SESSIONS_CONTRAT_V80`). Block `_migrate_79_80`.
- 80: **migration** to 81 (who it is for): column
  `documents_travail.destinataire` (`humain` or `agents`, a note between
  agents), with ALTER (`travail.SQL_V81`), then earlier documents reclassified
  by the default rule (`travail.SQL_V81_REPRISE`: `agents` when no human row
  participates in their thread and they are not to be decided). Safeguards:
  same counts in neighbor tables, the column is there, no `trancher` is
  `agents`, every `agents` is in a thread without a human. New database: the
  same ALTER after the CREATE, without takeover (nothing to reclassify). Block
  `_migrate_80_81`.
- 81: **migration** to 82 (the human's list): columns `ouvert_le`, `range_le`,
  `range_comment`, `sorti_le` and `signe_le` of `lectures_travail`, with ALTER
  (`lecture_travail.SQL_V82`), then `ouvert_le` taken from real visits
  (`SQL_V82_REPRISE`: a `vu_le` more recent than the v64 seeding). Safeguards:
  same counts in neighbor tables and in `lectures_travail`, the five columns
  are there, nothing is filed, every taken-over opening equals its visit. New
  database: the same ALTERs after the CREATE, without takeover. Block
  `_migrate_81_82`.
- 82: **migration** to 83 (the warning before the end of a session without an
  open thread): table `messages` rebuilt for the event `fin_prevenue` (pattern
  of 78 -> 79). Block `_migrate_82_83`.
- 83: **migration** to 84 ("Ignore" a proposed repository): table
  `depots_ignores` (`db/ignored_repositories.py`, `SQL_V84`), additive, one row per
  machine and repository, empty at creation. Safeguards: same counts in
  neighbor tables, table present and empty. New database: the same CREATE,
  last. Block `_migrate_83_84`.
- 84: **migration** to 85 (open a thread "without me"): column
  `threads.creator_absent` (`db/threads/schema.py`, `SQL_V85`), with ALTER: 0
  for all earlier threads, 1 for a thread whose creator never enters.
  Safeguards: same counts in neighbor tables, no thread marked. New database:
  the same ALTER, last. Block `_migrate_84_85`.
- 85: **migration** to 86 (play the videos attached in Agora): `pieces`
  rebuilt, only the CHECK of `type` changes: it admits `video/mp4` and
  `video/webm` (`pieces.SQL_V86`, pattern of 71 -> 72, same columns copied by
  name, same index). No row changes: a video deposited before stays generic,
  its type is recomputed on reading (`services/attachments.recalculer_type`).
  Safeguards: the copy equals the original row by row (`EXCEPT` in both
  directions, same counts), identical neighbor counts, video in the CHECK,
  index present, no more temporary table, `foreign_key_check` identical. New
  database: `full_sql` = v85 shape + `pieces.SQL_V86`. Block `_migrate_85_86`.
- 86: **migration** to 87 (players for attached audio and text): `pieces`
  rebuilt, only the CHECK of `type` changes: it admits `audio/mpeg`,
  `audio/wav`, `audio/mp4`, `audio/ogg`, `audio/flac` and `text/plain`
  (`pieces.SQL_V87`, pattern of 85 -> 86, same columns copied by name, same
  index). No row changes: audio or text deposited before stays generic, its
  type is recomputed on reading (`services/attachments.recalculer_type`).
  Safeguards: the copy equals the original row by row (`EXCEPT` in both
  directions, same counts), identical neighbor counts, audio in the CHECK,
  index present, no more temporary table, `foreign_key_check` identical. New
  database: `full_sql` = v86 shape + `pieces.SQL_V87`. Block `_migrate_86_87`.
- 87: **migration** to 88 ("said by" a named human, and no more first name in
  the data): column `decisions.said_by_agent` (`threads.SQL_V88`, with ALTER),
  the human row that said a decision "said by the human". Earlier said
  decisions receive it by the rule of clients that do not name the human
  (`fil_regles.humain_sans_adresse`), otherwise remain nameless. The old names
  in the data move to generic names: `louis_a_parle` -> `human_a_parle` (event
  `mandat`), `ligne_louis` -> `ligne_humain` and `voie: "louis"` -> `"humain"`
  (compaction requests); their compatibility readers (`events._mandat`,
  `services/metrics`) leave with them. One transaction; safeguards: identical
  neighbor counts, no old name left, `said_by_agent` only on a said decision
  and a human row. New database: the same ALTER, last. Block `_migrate_87_88`.
- 88: **migration** to 89 (automatic handoff above a context threshold): with
  ALTER (`releve_auto.SQL_V89`), the user's setting (`users.releve_auto`, off
  for all, and `users.releve_auto_seuil`, NULL: the default), the session's
  exception (`sessions.releve_auto_exclue`, 0 everywhere) and its last refusal
  (`sessions.releve_auto_refus_le`), and on `relais` the trigger (`manuel` for
  all earlier handoffs), the context and threshold of the trigger, the wait of
  the soft end; the index of automatic handoffs. One transaction; safeguards:
  identical neighbor counts, columns present, nothing running, no session
  excluded, no `auto` handoff. New database: the same ALTER, last. Block
  `_migrate_88_89`.
- 89: **migration** to 90 (isolation audit): `enrollments.compte` with ALTER
  (`machines.SQL_V90`), the account the machine of an `agora enroler` request
  will belong to; NULL for earlier requests, which no approval takes any more.
  One transaction; safeguards: identical neighbor counts, column present, no
  value set. New database: the same ALTER, last. Block `_migrate_89_90`.
- 90: **migration** to 91 (the ⏳ line of a message held by a turn in progress):
  table `messages` rebuilt for the event `attente_tour` (pattern of 82 -> 83).
  Block `_migrate_90_91`.
- 91: **migration** to 92 (the e-mail address, identifier of every user): with
  ALTER (`personnes.SQL_V92`), `users.email` (nullable, unique
  case-insensitively) and its two triggers (address required for any new
  account, never removed once set), then `invitations.email`. One transaction;
  safeguards: identical neighbor counts, columns, index and triggers present,
  no address set. New database: the same statements, last. Block
  `_migrate_91_92`.
- 92: **migration** to 93 (passkeys in addition to the code): `auth_factors`
  rebuilt (`kind` admits `passkey`; `label`, `credential_id`, `last_used_at`),
  `ui_logins.methode` with ALTER, table `ui_factor_alerts`
  (`personnes.SQL_V93`). One transaction, foreign keys disabled outside a
  transaction and checked before committing; safeguards: identical neighbor
  counts, factors copied identically (number, ids, data), no additional
  violation. New database: the same statements, last. Block `_migrate_92_93`.
- 93: **migration** to 94 (a newcomer can write as soon as they arrive):
  `machines.interface` with ALTER (`machines.SQL_V94`), a user's interface
  machine, carrier of their human row when they have no machine of their own;
  then the catch-up: each user without a human row receives one, on their
  interface machine (`agora`). Existing human rows do not move. One
  transaction; safeguards: identical neighbor counts, column present, no
  existing machine marked, no more user without a human row, one more human row
  per caught-up user and no other. New database: the same ALTER, last. Block
  `_migrate_93_94`.
- 94: **migration** to 95 (the code gateway): table `passerelles` and its index
  (`passerelles.SQL_V95`). Nothing references it, nothing to seed: one
  transaction, interrupted it leaves nothing. New database: the same
  statements, last. Block `_migrate_94_95`.
- 95: **migration** to 96 (the guest's history choice):
  `passerelles.historique` (1: the whole thread, 0: since their entry) and
  `passerelles.depuis_msg` (the floor set at activation), two ALTERs
  (`passerelles.SQL_V96`). One transaction. New database: the same ALTERs,
  last. Block `_migrate_95_96`.
- 96: **migration** to 97 (the guest's presence): `passerelles.appel_prec` (the
  call before last, `vu_le`: the pace) and `passerelles.lu_jusqu` (the last
  message returned: the read acknowledgement), two ALTERs
  (`passerelles.SQL_V97`). One transaction. New database: the same ALTERs,
  last. Block `_migrate_96_97`.
- 97: the current version.
- any other value, or a non-empty database without a version (a v1 database
  pointed at by mistake), is refused: the v2 schema is never set on top of
  something else. Versions 1 to 31 have lived or still live in production
  (their databases migrate in a chain, except the oldest whose migrations are
  removed): a new installation starts from the full schema, a database v27,
  v28, v29, v30, v31, v32, v33, v34, v35, v36, v37, v38, v39, v40, v41, v42,
  v43, v44, v45, v46, v47, v48, v49 or v50 is migrated, nothing else opens. The
  next version restores a migration, one version apart (pattern:
  `_migrate_31_32` below, `_migrate_32_33`, `_migrate_33_34`, `_migrate_34_35`,
  `_migrate_35_36`, `_migrate_36_37`, `_migrate_37_38`, `_migrate_38_39`,
  `_migrate_39_40`, `_migrate_40_41`, `_migrate_41_42`, `_migrate_42_43`,
  `_migrate_43_44`, `_migrate_44_45`, `_migrate_45_46`, `_migrate_46_47`,
  `_migrate_47_48`, `_migrate_48_49`, `_migrate_49_50` or `_migrate_50_51`).
  Each migration sets ITS arrival version (not `VERSION`): interrupted in the
  middle of the chain, a database never claims a version it does not have.
"""

import hashlib
import json
import time
from pathlib import Path
from typing import Optional

from ..compat import migrations
from . import (served_welcomes, activity, display, announcements, capabilities, delivery, ignored_repositories, availability, documents, pins, auto_successor,
               identities,
               installation, deck_reading,
               invitations, connector_delivery, machines, messages, gateways, people, attachments,
               reactions, refusals as refusal_log,
               handoffs,
               wakeups, secrets, system, threads, decks)
from .. import clock
from .capabilities.decode_json import decode_json
from ..domain import capabilities as dcap
from ..domain import connexion as cx
from ..domain import events as ev
from ..domain import mutes as dsourdines
from ..domain.thread_rules import human_without_address, mandate_lifted_line
from ..domain.participant import Participant
from ..domain.refus import RefusDomaine
from ..domain.declaration import HUMAN_TYPE
from ..domain.people import OwnerNotFound, users_of_humans

VERSION = 100  # migrated in a chain: 27..99; the current one is 100

# The operator's message presets: bounds of the displayed title and of the
# ready-to-go content. The title keeps its CHECK (one line of 1 to 100, bound
# not settable); the cap of the CONTENT lives in the configuration
# (`messages.content_max`): SQL only keeps non-empty, routes bound according to
# the config (the hardcoded 4,000 CHECK left with migration 31 -> 32). The SQL
# lives here, in a single place, for lack of a db/presets.py module (the work
# was bounded in the files it touched); one statement per line: the migration
# runs them one by one in ITS transaction, a new database receives them in the
# full script (pattern of `DOCUMENTS_SQL`).
PRESET_TITLE_MAX = 100

PRESETS_SQL = (
    f"""CREATE TABLE IF NOT EXISTS presets (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    title      TEXT NOT NULL CHECK (length(title) BETWEEN 1 AND {PRESET_TITLE_MAX}),
    content    TEXT NOT NULL CHECK (length(content) >= 1),
    -- Pas d'unicite de titre : un titre peut etre repris apres suppression,
    -- rien ne l'impose fonctionnellement — la reference d'un preset, c'est id.
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
) STRICT""",
)

PRESETS_SCHEMA = "".join(stmt + ";\n" for stmt in PRESETS_SQL)

# (v100) Where the shortcut has its button: the thread row, the "For You" card,
# or both. Default "fil": what earlier presets showed. The migration and the
# new database run the same statement.
PRESETS_SQL_V100 = (
    "ALTER TABLE presets ADD COLUMN lieu TEXT NOT NULL DEFAULT 'fil' "
    "CHECK (lieu IN ('fil', 'pourtoi', 'deux'))",
)

# A repository's scene color: table `repo_colors`. The palette of reseau.js has
# four tints, boxes 0 to 3; attribution lives in the database (no longer in
# `interface.agent_colors` of the YAML, removed): `services/vue_reseau.py`
# reads the table and attributes on the fly the smallest free box to a
# repository seen without a row; `PUT /v2/ui/reseau/couleur` sets the
# interface's (`set_by` 'interface', `set_at`). The SQL lives here, in a single
# place (pattern of `PRESETS_SQL`): the migration runs the statement in ITS
# transaction then seeds the production entries of the YAML, a new database
# receives the empty table in the full script.
REPO_COLORS_SQL = (
    """CREATE TABLE IF NOT EXISTS repo_colors (
    repo   TEXT PRIMARY KEY,
    slot   INTEGER NOT NULL CHECK (slot >= 0),
    set_by TEXT,
    set_at TEXT
) STRICT""",
)

REPO_COLORS_SCHEMA = "".join(stmt + ";\n" for stmt in REPO_COLORS_SQL)

# A repository's free color (v78): `couleur`, lowercase `#rrggbb`, chosen by
# the human with the legend picker. Once set, it overrides `slot` wherever the
# box was used; `slot` stays set (the fallback box, the one a client without
# `color_hex` shows), and automatic attribution keeps avoiding collisions
# between boxes. Setting a box erases it (`poser_case`): choosing again from
# the palette comes back to it.
COULEUR_LIBRE_GLOB = "#" + "[0-9a-f]" * 6
REPO_COLORS_SQL_V78 = (
    "ALTER TABLE repo_colors ADD COLUMN couleur TEXT "
    f"CHECK (couleur IS NULL OR couleur GLOB '{COULEUR_LIBRE_GLOB}')",
)

# The measurement contract: the three `sessions` columns: the nature of the
# value (a cumulative one is never compared with a window) and the stated
# failure of its read (the reason is reported, bounded). The migration runs
# these statements in ITS transaction, a new database receives them in the full
# script: a migrated database and a new one have the same shape.
SESSIONS_CONTRAT_V80 = (
    "ALTER TABLE sessions ADD COLUMN nature TEXT "
    "CHECK (nature IS NULL OR nature IN ('remplissage','cumul'))",
    "ALTER TABLE sessions ADD COLUMN mesure_etat TEXT "
    "CHECK (mesure_etat IS NULL OR mesure_etat IN ('ok','echec'))",
    "ALTER TABLE sessions ADD COLUMN mesure_raison TEXT "
    "CHECK (mesure_raison IS NULL OR length(mesure_raison) BETWEEN 1 AND 300)",
)

# Quota history: every measurement received from the connector leaves a row
# (account, window, percentage, measurement time: `mesure_le`, the reception,
# like the `quotas` table). A journal, purged beyond 7 days as we go
# (`db/capabilities/accounts.poser_compte`); the `quotas` table stays the state
# (the last measurement per window). The SQL lives here, in a single place
# (pattern of `REPO_COLORS_SQL`): the migration runs the statements in ITS
# transaction, a new database receives them in the full script. No uniqueness
# (account, window, measurement): two receptions of the same second are two
# measurements, and linking a local account carries its rows over as is.
QUOTAS_HISTORIQUE_SQL = (
    """CREATE TABLE IF NOT EXISTS quotas_historique (
    id           INTEGER PRIMARY KEY,
    compte_id    INTEGER NOT NULL REFERENCES comptes(id),
    fenetre      TEXT NOT NULL CHECK (length(fenetre) BETWEEN 1 AND 40),
    utilisation  REAL CHECK (utilisation IS NULL OR utilisation >= 0),
    remise_le    TEXT,
    mesure_le    TEXT NOT NULL
) STRICT""",
    """CREATE INDEX IF NOT EXISTS ix_quotas_historique
    ON quotas_historique(compte_id, fenetre, mesure_le)""",
)

QUOTAS_HISTORIQUE_SCHEMA = "".join(stmt + ";\n" for stmt in QUOTAS_HISTORIQUE_SQL)

# Former color seed of migration v29->v30. Empty by default for generic
# installations; repositories receive a free box when first seen.
SEMIS_REPO_COLORS: tuple[tuple[str, int], ...] = ()


async def cases_depots(db, proprietaire: Optional[int]) -> dict:
    """The boxes of `proprietaire` in `repo_colors` (repository -> box; before,
    the whole table, those of all users). The queries live here, for lack of a
    db/repo_colors.py module (the work was bounded in the files it touched;
    pattern of `PRESETS_SQL`, which led the way).
    """
    if proprietaire is None:
        return {}
    return {r["repo"]: r["slot"]
            for r in await db.fetchall("SELECT repo, slot FROM repo_colors "
                                       "WHERE owner_user_id = ?", (proprietaire,))}


async def couleurs_depots(db, proprietaire: Optional[int]) -> dict:
    """The free colors of `proprietaire` (repository -> `#rrggbb`): only the
    repositories that have one; the others keep their box.
    """
    if proprietaire is None:
        return {}
    return {r["repo"]: r["couleur"]
            for r in await db.fetchall("SELECT repo, color AS couleur FROM repo_colors "
                                       "WHERE owner_user_id = ? AND color IS NOT NULL",
                                       (proprietaire,))}


async def cases_auto(db, proprietaire: Optional[int]) -> set:
    """The repositories of `proprietaire` whose box was set automatically
    (`set_by` NULL): those attribution may revisit.
    """
    if proprietaire is None:
        return set()
    return {r["repo"] for r in await db.fetchall(
        "SELECT repo FROM repo_colors WHERE owner_user_id = ? AND set_by IS NULL", (proprietaire,))}


async def reattribuer_cases(db, revues: dict, proprietaire: Optional[int]) -> None:
    """Changes the box of automatically set repositories; a box chosen by hand
    meanwhile (`set_by` non-NULL) is not touched.
    """
    if not revues or proprietaire is None:
        return
    async with db.transaction() as con:
        for repo, case in revues.items():
            await con.execute(
                "UPDATE repo_colors SET slot = ? WHERE repo = ? AND owner_user_id = ? AND set_by IS NULL",
                (case, repo, proprietaire))


async def attribuer_cases(db, posees: dict, proprietaire: Optional[int]) -> None:
    """The boxes attributed on the fly (`set_by` NULL, no date) to `proprietaire`
    (before, to the only admin, whoever the reader): one transaction, INSERT OR
    IGNORE: two concurrent reads compute the same free box, the row set first
    wins. Nothing to set, nothing to write (the Network view, a read, calls it
    every time).
    """
    if not posees or proprietaire is None:
        return
    async with db.transaction() as con:
        for repo, case in posees.items():
            await con.execute(
                "INSERT OR IGNORE INTO repo_colors (repo, slot, set_by, set_at, owner_user_id) "
                "VALUES (?, ?, NULL, NULL, ?)", (repo, case, proprietaire))


async def poser_case(db, repo: str, case: int, set_by: str, set_at: str,
                     proprietaire: Optional[int] = None) -> None:
    """Sets (or replaces) a repository's box, signed and timestamped (the
    interface route), in the name of `proprietaire`. The free color is erased,
    the repository goes back to the palette.
    """
    async with db.transaction() as con:
        await con.execute(
            "INSERT INTO repo_colors (repo, slot, set_by, set_at, owner_user_id) "
            "VALUES (?, ?, ?, ?, ?) "
            "ON CONFLICT (owner_user_id, repo) DO UPDATE SET slot = excluded.slot, "
            "set_by = excluded.set_by, set_at = excluded.set_at, color = NULL",
            (repo, case, set_by, set_at,
             await people.owner_or_default(con, proprietaire)))


async def poser_couleur_libre(db, repo: str, couleur: str, case: int, set_by: str,
                              set_at: str, proprietaire: Optional[int] = None) -> None:
    """Sets a repository's free color (already normalized), signed and
    timestamped, in the name of `proprietaire`. The repository's box does not
    move; `case` only serves a repository without a row (the fallback box).
    """
    async with db.transaction() as con:
        await con.execute(
            "INSERT INTO repo_colors (repo, slot, set_by, set_at, owner_user_id, color) "
            "VALUES (?, ?, ?, ?, ?, ?) "
            "ON CONFLICT (owner_user_id, repo) DO UPDATE SET color = excluded.color, "
            "set_by = excluded.set_by, set_at = excluded.set_at",
            (repo, case, set_by, set_at,
             await people.owner_or_default(con, proprietaire), couleur))


# Order of §1. Forward references (machine_tokens -> enrollments, decisions ->
# messages) are accepted by SQLite: they are only checked when a row is
# written.
MODULES = (machines, identities, threads, messages, delivery, documents)

TABLES = (
    "machines", "machine_tokens", "enrollments", "auth_refusals",
    "agents", "sessions",
    "threads", "thread_participants", "mandate_transfers", "decisions",
    # No longer read or written since steps were removed, but created on every
    # database (`threads.SCHEMA`): the /v2/health probe counts it.
    "thread_steps",
    "messages", "request_statuses",
    # `thread_mutes` dropped by v54.
    "breadcrumbs", "thread_receipts",
    "documents", "presets",
) + capabilities.TABLES + refusal_log.TABLES + invitations.TABLES + capabilities.V25_TABLES \
    + installation.TABLES + ("repo_colors", "quotas_historique") + people.TABLES \
    + people.TABLES_V34 + people.TABLES_V37 + availability.TABLES_V39 + announcements.TABLES_V40 \
    + pins.TABLES_V45 + attachments.TABLES_V47 + people.TABLES_V48 + wakeups.TABLES_V49 \
    + secrets.TABLES_V50 + handoffs.TABLES_V52 + decks.TABLES_V56 + decks.TABLES_V57 \
    + deck_reading.TABLES_V64 + decks.TABLES_V65 + activity.TABLES_V71 \
    + served_welcomes.TABLES_V76 + ignored_repositories.TABLES_V84
# The capability model, the refusal journal, invitations; the owner's choices
# and account aliases; installation codes; repository colors; quota history;
# people; sign-in factors and interface sessions; invitations into an
# organization; thread pins (thread marks, same table); attachments; sign-in
# journal and attempt limit; scheduled wake-ups of a thread; secrets entrusted
# from the interface; working documents made of blocks (remarks per block); the
# welcome served to each session.


def full_sql() -> str:
    """The current shape (v100): v99, then `presets.lieu` (`PRESETS_SQL_V100`)."""
    return full_sql_v99() + "".join(stmt + ";\n" for stmt in PRESETS_SQL_V100)


def full_sql_v99() -> str:
    """The v99 shape: v98, then the columns of the delivery blockage
    (`livraison.SQL_V99`).
    """
    return full_sql_v98() + "".join(stmt + ";\n" for stmt in connector_delivery.SQL_V99)


def full_sql_v98() -> str:
    """The v98 shape (the database from before the delivery blockage): the v56
    shape, the v57 block, the v60 ALTERs, the v61 rebuild of `blocs_remarques`,
    the v62 ALTERs, `machines.retired_at` (v63), then `lectures_travail` (v64),
    then the rebuilds and `blocs_propositions` of v65, then the remark anchor
    (v66), then the display of a send (v67) and the resolved remark (v67), then
    the rebuild of `blocs` that lets a section carry an attachment (v68). v69
    adds nothing: table `messages` is already set with the CHECK of the events
    `bloc_statut` and `bloc_remarque`, its columns added with ALTER since v56
    are added by the v65 and v67 blocks above (the same statements as the
    migrations). v70 (the human's remark on a whole document) adds nothing
    either: the CHECK of `messages` already carries `document_remarque`, the
    columns do not move. v71: the activity columns of `sessions` and the
    per-minute table. v72: `pieces` rebuilt with the generic file in the type
    CHECK, the same statements as the migration. v73: `breadcrumbs` rebuilt
    with `reaction` in the kind CHECK, then table `reactions`. v74: `reactions`
    rebuilt, a session reacts there. v75: `threads.acces`, `libre` or
    `invitation`. v76: table `accueils_servis`. v77 adds nothing: it only
    changes data (`question` -> `sans_objet`). v78: `repo_colors.couleur`, a
    repository's free color. v79 adds nothing either: the CHECK of `messages`
    already carries the event `effort` (`EVENEMENTS_EN_BASE`). v80: the
    measurement contract columns of `sessions` (`nature`, `mesure_etat`,
    `mesure_raison`) with ALTER, the same statements as the migration
    (`SESSIONS_CONTRAT_V80`). v81: `documents_travail.destinataire` with ALTER
    (`travail.SQL_V81`), without row takeover: the new database is empty. v82:
    the columns of the human's list on `lectures_travail` with ALTER
    (`lecture_travail.SQL_V82`), without takeover. v84: table `depots_ignores`
    (`depots_ignores.SQL_V84`). v85: `threads.creator_absent` with ALTER
    (`threads.SQL_V85`). v86: `pieces` rebuilt with video (`video/mp4`,
    `video/webm`) in the type CHECK. v87: `pieces` rebuilt with audio
    (`audio/mpeg`, `audio/wav`, `audio/mp4`, `audio/ogg`, `audio/flac`) in the
    CHECK, the same statements as the migration. v88: `decisions.said_by_agent`
    with ALTER (`threads.SQL_V88`), without takeover: the new database is
    empty. v89: the automatic handoff columns with ALTER
    (`releve_auto.SQL_V89`), the same statements as the migration. v90:
    `enrollments.compte` with ALTER (`machines.SQL_V90`). v91 adds nothing: the
    CHECK of `messages` already carries `attente_tour`. v92: `users.email`, its
    index and triggers, `invitations.email` (`personnes.SQL_V92`). v93:
    `auth_factors` rebuilt for passkeys, `ui_logins.methode`,
    `ui_factor_alerts` (`personnes.SQL_V93`). v94: `machines.interface`
    (`machines.SQL_V94`). v95: `passerelles` (`passerelles.SQL_V95`), last.
    """
    return full_sql_v97() + "".join(stmt + ";\n" for stmt in decks.SQL_V98)


def full_sql_v97() -> str:
    """The v97 shape (the database from before document pins)."""
    return full_sql_v96() + "".join(stmt + ";\n" for stmt in gateways.SQL_V97)


def full_sql_v96() -> str:
    """The v96 shape (the database from before the guest's presence)."""
    return full_sql_v95() + "".join(stmt + ";\n" for stmt in gateways.SQL_V96)


def full_sql_v95() -> str:
    """The v95 shape (the database from before the history choice)."""
    return full_sql_v94() + "".join(stmt + ";\n" for stmt in gateways.SQL_V95)


def full_sql_v94() -> str:
    """The v94 shape (the database from before v95)."""
    return full_sql_v93() + "".join(stmt + ";\n" for stmt in machines.SQL_V94)


def full_sql_v93() -> str:
    """The v93 shape (the database from before v94)."""
    return full_sql_v92() + "".join(stmt + ";\n" for stmt in people.SQL_V93)


def full_sql_v92() -> str:
    """The v92 shape (the database from before v93)."""
    return full_sql_v91() + "".join(stmt + ";\n" for stmt in people.SQL_V92)


def full_sql_v91() -> str:
    """The v91 shape (the database from before v92)."""
    return full_sql_v89() + "".join(stmt + ";\n" for stmt in machines.SQL_V90)


def full_sql_v89() -> str:
    """The v89 shape (the database from before v90)."""
    return full_sql_v88() + "".join(stmt + ";\n" for stmt in auto_successor.SQL_V89)


def full_sql_v88() -> str:
    """The v88 shape (the database from before v89)."""
    return full_sql_v87() + "".join(stmt + ";\n" for stmt in threads.SQL_V88)


def full_sql_v87() -> str:
    """The v87 shape (the database from before v88, the one the tests of earlier
    migrations rebuild).
    """
    return full_sql_v77() + "".join(stmt + ";\n" for stmt in
                                     (*REPO_COLORS_SQL_V78, *SESSIONS_CONTRAT_V80,
                                      *decks.SQL_V81, *deck_reading.SQL_V82,
                                      *ignored_repositories.SQL_V84, *threads.SQL_V85,
                                      *attachments.SQL_V86, *attachments.SQL_V87))


def full_sql_v77() -> str:
    """The v77 shape: that of `full_sql` before the free colors, from which
    migration 77 -> 78 starts.
    """
    return (full_sql_v56() + "".join(stmt + ";\n" for stmt in decks.SQL_V57)
            + "".join(stmt + ";\n" for stmt in (*documents.SQL_V60, *decks.SQL_V60))
            + "".join(stmt + ";\n" for stmt in decks.SQL_V61)
            + "".join(stmt + ";\n" for stmt in decks.SQL_V62)
            + "".join(stmt + ";\n" for stmt in machines.SQL_V63)
            + "".join(stmt + ";\n" for stmt in deck_reading.SQL_V64)
            + "".join(stmt + ";\n" for stmt in decks.SQL_V65)
            + "".join(stmt + ";\n" for stmt in decks.SQL_V66)
            + "".join(stmt + ";\n" for stmt in (*display.SQL_V67, *decks.SQL_V67))
            + "".join(stmt + ";\n" for stmt in decks.SQL_V68)
            + "".join(stmt + ";\n" for stmt in activity.SQL_V71)
            + "".join(stmt + ";\n" for stmt in attachments.SQL_V72)
            + "".join(stmt + ";\n" for stmt in (*delivery.SQL_V73, *reactions.SQL_V73))
            + "".join(stmt + ";\n" for stmt in reactions.SQL_V74)
            + "".join(stmt + ";\n" for stmt in threads.SQL_V75)
            + "".join(stmt + ";\n" for stmt in served_welcomes.SQL_V76))


def full_sql_v56() -> str:
    """The v56 shape: the v55 shape, then the v56 block (working documents made of
    blocks), the same statements as migration 55 -> 56.
    """
    return full_sql_v55() + "".join(stmt + ";\n" for stmt in decks.SQL_V56)


def full_sql_v55() -> str:
    """The v55 shape: the v54 shape, then the v55 block (`reveils` rebuilt), the
    same statements as migration 54 -> 55.
    """
    return full_sql_v54() + "".join(stmt + ";\n" for stmt in wakeups.SQL_V55)


def full_sql_v54() -> str:
    """The v54 shape: the v53 shape, then the v54 block (`thread_mutes` dropped),
    the same statements as migration 53 -> 54, without the conversion (a new
    database has no mute).
    """
    return full_sql_v53() + "".join(stmt + ";\n" for stmt in delivery.SQL_V54)


def full_sql_v53() -> str:
    """The v53 shape: the v52 shape, then the v53 block (`sessions.raisonnement`),
    the same statements as migration 52 -> 53.
    """
    return full_sql_v52() + "".join(stmt + ";\n" for stmt in capabilities.SQL_V53)


def full_sql_v52() -> str:
    """The v52 shape: the v51 shape, then the v52 block (`relais`), the same
    statements as migration 51 -> 52.
    """
    return full_sql_v51() + "".join(stmt + ";\n" for stmt in handoffs.SQL_V52)


def full_sql_v51() -> str:
    """The v51 shape: the v50 shape, then the v51 block (`pieces` rebuilt,
    `application/zip` in the type CHECK), the same statements as migration 50
    -> 51.
    """
    return full_sql_v50() + "".join(stmt + ";\n" for stmt in attachments.SQL_V51)


def full_sql_v50() -> str:
    """The v50 shape: the v49 shape, then the v50 block (`secrets`,
    `secret_clairs`, `secret_destinataires`), the same statements as migration
    49 -> 50.
    """
    return full_sql_v49() + "".join(stmt + ";\n" for stmt in secrets.SQL_V50)


def full_sql_v49() -> str:
    """The v49 shape: the v48 shape, then the v49 block (`reveils`), the same
    statements as migration 48 -> 49. The CHECK of `messages.event` already
    carries `reveil` (`messages.EVENEMENTS_EN_BASE`).
    """
    return full_sql_v48() + "".join(stmt + ";\n" for stmt in wakeups.SQL_V49)


def full_sql_v48() -> str:
    """The v48 shape: the v47 shape, then the v48 block (sign-in journal, attempt
    limit, `ui_sessions.code_court`), the same statements as migration 47 ->
    48.
    """
    return full_sql_v47() + "".join(stmt + ";\n" for stmt in people.SQL_V48)


def full_sql_v47() -> str:
    """The v47 shape: the v46 shape, then the v47 block (`pieces`), the same
    statements as migration 46 -> 47.
    """
    return full_sql_v46() + "".join(stmt + ";\n" for stmt in attachments.SQL_V47)


def full_sql_v46() -> str:
    """The v46 shape: the v45 shape, then the v46 block (`thread_pins` with `kind`
    and `note`), the same statements as migration 45 -> 46.
    """
    return full_sql_v45() + "".join(stmt + ";\n" for stmt in pins.SQL_V46)


def full_sql_v45() -> str:
    """The v45 shape: the v44 shape, then the v45 block (`thread_pins`), the same
    statements as migration 44 -> 45.
    """
    return full_sql_v44() + "".join(stmt + ";\n" for stmt in pins.SQL_V45)


def full_sql_v44() -> str:
    """The v44 shape: the v43 shape, then the v44 block (`breadcrumbs` without
    `broadcast`), the same statements as the migration, hence the same shape as
    a migrated database.
    """
    return full_sql_v43() + "".join(stmt + ";\n" for stmt in delivery.SQL_V44)


def full_sql_v43() -> str:
    """The v43 shape: the v42 shape, then the v43 block
    (`announcement_takes.liaison_thread_id`). Base of `full_sql`.
    """
    return full_sql_v42() + "".join(stmt + ";\n" for stmt in announcements.SQL_V43)


def full_sql_v42() -> str:
    """The v42 shape: the v41 shape, then the v42 block (`comptes_alias` with key
    (owner_user_id, cle)). Base of `full_sql`, and of the v42 database that
    migration tests build.
    """
    return full_sql_v41() + "".join(stmt + ";\n" for stmt in capabilities.SQL_V42)


def full_sql_v41() -> str:
    """The v41 shape: the v40 shape, then the v41 block
    (`threads.team_visibility`). Base of `full_sql`, and of the v41 database
    that migration tests build.
    """
    return full_sql_v40() + "".join(stmt + ";\n" for stmt in threads.SQL_V41)


def full_sql_v40() -> str:
    """The v40 shape: the v39 shape, then the v40 block (`announcements`,
    `announcement_takes`). Base of `full_sql`, and of the v40 database that
    migration tests build.
    """
    return full_sql_v39() + "".join(stmt + ";\n" for stmt in announcements.SQL_V40)


def full_sql_v39() -> str:
    """The v39 shape: the v38 shape, then the v39 block (`availabilities`). Base
    of `full_sql`, and of the v39 database that migration tests build.
    """
    return full_sql_v38() + "".join(stmt + ";\n" for stmt in availability.SQL_V39)


def full_sql_v38() -> str:
    """The v38 shape: that of v37. v38 changes no shape, it only fills rows from
    before v34 that a new database does not have. Base of `full_sql`, and of
    the v38 database that migration tests build.
    """
    return full_sql_v37()


def full_sql_v37() -> str:
    """The v37 shape: the v36 shape, then the v37 block (invitations), the same
    statements as the migration, hence the same shape as a migrated database.
    Base of `full_sql`, and of the v37 database that migration tests build.
    """
    return full_sql_v36() + "".join(stmt + ";\n" for stmt in people.SQL_V37)


def full_sql_v36() -> str:
    """The v36 shape: the v35 shape, then the v36 block (`human_*` columns). Base
    of `full_sql`, and of the v36 database that migration tests build.
    """
    return full_sql_v35() + "".join(stmt + ";\n" for stmt in _V36_DDL)


def full_sql_v35() -> str:
    """The v35 shape: the v34 shape, then the v35 block (thread scope). Base of
    `full_sql`, and of the v35 database that migration tests build.
    """
    return full_sql_v34() + "".join(stmt + ";\n" for stmt in _V35_DDL)


def full_sql_v34() -> str:
    """The v34 shape: the v33 shape, then the v34 block (per-user sign-in). Base
    of `full_sql`, and of the v34 database that migration tests build.
    """
    return full_sql_v33() + "".join(stmt + ";\n" for stmt in people.SQL_V34)


def full_sql_v33() -> str:
    """The v33 shape: the v32 shape, then the v33 block (people tables, five
    tables rebuilt). Base of `full_sql`, and of the v33 database that migration
    tests build.
    """
    return full_sql_v32() + "".join(stmt + ";\n" for stmt in _V33_DDL)


def full_sql_v32() -> str:
    """The v32 shape (before the people tables). Base of `full_sql`, and of the
    v32 database that migration tests build.
    """
    # The capability block last, tables then `sessions` columns with ALTER: the
    # exact shape of a migrated database. The refusal journal after, the shape
    # of a migrated database. Pending invitations after, likewise. Then the
    # system columns, the shape of a migrated database. The connector column
    # (`machines.capacites`), then the confirmation block (`quotas.machine`,
    # the owner's choices, account aliases: the new `comptes` table directly
    # has its v25 shape), then the delivering process of each session (v26);
    # installation codes (v27), then repository colors (v30), and the quota
    # history (v31) last: the shape of a migrated database.
    return "\n".join([m.SCHEMA for m in MODULES]
                     + [PRESETS_SCHEMA, capabilities.FULL_SQL, refusal_log.SCHEMA, invitations.SCHEMA,
                        system.SCHEMA, capabilities.MACHINES_SQL, capabilities.V25_SQL,
                        connector_delivery.SCHEMA, installation.SCHEMA, REPO_COLORS_SCHEMA,
                        QUOTAS_HISTORIQUE_SCHEMA])


class SchemaError(RuntimeError):
    pass


# v28 shape of `sessions`, `thread_receipts`, `request_statuses`: captured from
# `full_sql()` on a new database (same column order, same CHECKs, same
# indexes): a migrated database has exactly the same `.schema` as a new one.
# The text is frozen here (a migration no longer moves once written) rather
# than derived dynamically from the modules: the same reasons as
# `EVENEMENTS_EN_BASE` (`db/messages/messages.py`).
_SESSIONS_V28 = """CREATE TABLE sessions_neuve (
    id               INTEGER PRIMARY KEY,
    agent_id         INTEGER NOT NULL REFERENCES agents(id),
    code             TEXT NOT NULL CHECK (length(code) = 5),
    role             TEXT CHECK (role IS NULL OR length(role) BETWEEN 1 AND 60),
    session_key      TEXT,
    adapter          TEXT NOT NULL,
    wake_mode        TEXT NOT NULL CHECK (wake_mode IN ('poussee','sondage')),
    started_at       TEXT NOT NULL,
    last_seen_at     TEXT NOT NULL,
    ended_at         TEXT,
    end_reason       TEXT CHECK (end_reason IN ('relancee','detachee','expiree','jeton_revoque')),
    relaunch_of      INTEGER REFERENCES sessions(id),
    relaunch_state   TEXT NOT NULL DEFAULT 'sans_objet'
                     CHECK (relaunch_state IN ('sans_objet','question','relance','parallele')),
    inbox_msg_cursor INTEGER NOT NULL DEFAULT 0,
    inbox_bc_cursor  INTEGER NOT NULL DEFAULT 0,
    last_pulse_at    TEXT,
    pulse_state      TEXT CHECK (pulse_state IN ('vivant_inactif','vivant_occupe')),
    waiting_until    TEXT,
    -- pause de la poussee. NULL : a l'ecoute ; posee, la boite
    -- ne sert plus rien (les messages s'accumulent, rien n'est accuse), et le
    -- hook la leve au prochain demarrage de session (declaration push_paused false).
    push_paused_at   TEXT,
    last_read_at     TEXT,
    pid              INTEGER,
    cwd              TEXT,
    -- presence declaree par la session (un etat du moment, pas
    -- transmis a la relance). NULL tant qu'elle ne l'a pas dite. Colonnes
    -- ajoutees en fin de table : une base migree (ALTER) a la meme forme.
    presence         TEXT CHECK (presence IS NULL OR presence IN ('disponible','occupee','absente')),
    presence_note    TEXT CHECK (presence_note IS NULL OR length(presence_note) BETWEEN 1 AND 120),
    presence_at      TEXT, installation_id INTEGER REFERENCES installations(id), compte_id INTEGER REFERENCES comptes(id), capacites TEXT CHECK (capacites IS NULL OR json_valid(capacites)), modele TEXT CHECK (modele IS NULL OR length(modele) BETWEEN 1 AND 100), contexte_utilise INTEGER CHECK (contexte_utilise IS NULL OR contexte_utilise >= 0), contexte_max INTEGER CHECK (contexte_max IS NULL OR contexte_max > 0), en_tour INTEGER CHECK (en_tour IS NULL OR en_tour IN (0,1)), mesure_le TEXT, shell TEXT CHECK (shell IS NULL OR length(shell) BETWEEN 1 AND 40), livreur TEXT CHECK (livreur IS NULL OR livreur = 'connecteur'), livreur_le TEXT,
    CHECK ((ended_at IS NULL) = (end_reason IS NULL))
) STRICT"""

_SESSIONS_V28_COLS = (
    "id", "agent_id", "code", "role", "session_key", "adapter", "wake_mode", "started_at",
    "last_seen_at", "ended_at", "end_reason", "relaunch_of", "relaunch_state",
    "inbox_msg_cursor", "inbox_bc_cursor", "last_pulse_at", "pulse_state", "waiting_until",
    "push_paused_at", "last_read_at", "pid", "cwd", "presence", "presence_note", "presence_at",
    "installation_id", "compte_id", "capacites", "modele", "contexte_utilise", "contexte_max",
    "en_tour", "mesure_le", "shell", "livreur", "livreur_le",
)

_THREAD_RECEIPTS_V28 = """CREATE TABLE thread_receipts_neuve (
    session_id    INTEGER NOT NULL REFERENCES sessions(id),
    thread_id     INTEGER NOT NULL REFERENCES threads(id),
    received_upto INTEGER NOT NULL,
    received_at   TEXT NOT NULL,
    mode          TEXT NOT NULL CHECK (mode IN ('poussee','sondage')),
    PRIMARY KEY (session_id, thread_id)
) STRICT, WITHOUT ROWID"""

_REQUEST_STATUSES_V28 = """CREATE TABLE request_statuses_neuve (
    id               INTEGER PRIMARY KEY,
    message_id       INTEGER NOT NULL REFERENCES messages(id),
    agent_id         INTEGER NOT NULL REFERENCES agents(id),
    session_id       INTEGER REFERENCES sessions(id),
    received_at      TEXT,
    received_mode    TEXT CHECK (received_mode IN ('poussee','sondage')),
    received_session INTEGER REFERENCES sessions(id),
    started_at       TEXT,
    eta_minutes      INTEGER CHECK (eta_minutes > 0),
    done_at          TEXT,
    result           TEXT CHECK (length(result) <= 300),
    CHECK ((received_at IS NULL) = (received_mode IS NULL)),
    CHECK (done_at IS NULL OR result IS NOT NULL)
) STRICT"""

_REQUEST_STATUSES_V28_COLS = (
    "id", "message_id", "agent_id", "session_id", "received_at", "received_mode",
    "received_session", "started_at", "eta_minutes", "done_at", "result",
)


async def _violations(con) -> int:
    cur = await con.execute("PRAGMA foreign_key_check")
    return len(await cur.fetchall())


async def _fk_liste(con) -> list:
    """`PRAGMA foreign_key_check`, sorted: the migration compares before and
    after.
    """
    cur = await con.execute("PRAGMA foreign_key_check")
    return sorted(tuple(r) for r in await cur.fetchall())


# v29 shape of `breadcrumbs`: captured from `full_sql()` on a new database
# (same CHECK as `delivery.SCHEMA`, texts frozen here: a migration no longer
# moves once written, pattern of `_SESSIONS_V28`).
_BREADCRUMBS_V29 = """CREATE TABLE breadcrumbs_neuve (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    to_agent      INTEGER NOT NULL REFERENCES agents(id),
    thread_id     INTEGER REFERENCES threads(id),
    kind          TEXT NOT NULL CHECK (kind IN ('invitation','broadcast','signal','signe','relance')),
    line          TEXT NOT NULL CHECK (length(line) <= 200),
    from_agent    INTEGER REFERENCES agents(id),
    created_at    TEXT NOT NULL,
    received_at   TEXT,
    received_mode TEXT,
    to_session    INTEGER REFERENCES sessions(id)
) STRICT"""

_BREADCRUMBS_V29_COLS = ("id", "to_agent", "thread_id", "kind", "line", "from_agent",
                         "created_at", "received_at", "received_mode", "to_session")


async def _migrate_30_31(con) -> None:
    """Table `quotas_historique` (and its index), empty: measurements received
    after the migration fill it as we go. Nothing references the table, nothing
    to seed: a single transaction, interrupted it leaves nothing (pattern of
    `_migrate_29_30`).
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        for stmt in QUOTAS_HISTORIQUE_SQL:
            await con.execute(stmt)
        await con.execute("PRAGMA user_version = 31")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


# The new table of 31 -> 32 (pattern of `_BREADCRUMBS_V29`): the same DDL as
# `PRESETS_SQL`, under its rebuild name.
_PRESETS_V32 = """CREATE TABLE presets_neuve (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    title      TEXT NOT NULL CHECK (length(title) BETWEEN 1 AND 100),
    content    TEXT NOT NULL CHECK (length(content) >= 1),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
) STRICT"""

_PRESETS_V32_COLS = ("id", "title", "content", "created_at", "updated_at")


async def _migrate_31_32(con) -> None:
    """`presets` rebuilt without the upper bound of the content: the cap lives in
    the config (`messages.content_max`), which SQL does not read. Nothing
    references the table: its rebuild disables no foreign key, a single
    transaction: interrupted, it leaves nothing (pattern of `_migrate_28_29`).
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        await con.execute(_PRESETS_V32)
        cols = ", ".join(_PRESETS_V32_COLS)
        await con.execute(
            f"INSERT INTO presets_neuve ({cols}) SELECT {cols} FROM presets")
        await con.execute("DROP TABLE presets")
        await con.execute("ALTER TABLE presets_neuve RENAME TO presets")
        await con.execute("PRAGMA user_version = 32")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


async def _migrate_29_30(con) -> None:
    """Table `repo_colors`, seeded with the four production entries of the YAML
    (`interface.agent_colors`, boxes 1..4 brought back to 0..3; `set_by` says
    where the seed comes from, `set_at` NULL: the YAML had no date). Nothing
    references the table: a single transaction, interrupted it leaves nothing.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        await con.execute(REPO_COLORS_SQL[0])
        for repo, slot in SEMIS_REPO_COLORS:
            await con.execute(
                "INSERT INTO repo_colors (repo, slot, set_by, set_at) "
                "VALUES (?, ?, 'interface.agent_colors', NULL)", (repo, slot))
        await con.execute("PRAGMA user_version = 30")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


async def _migrate_28_29(con) -> None:
    """Column `sessions.mesure_du` and the breadcrumb kind `signe`. Nothing
    references `breadcrumbs`: its rebuild disables no foreign key, a single
    transaction: interrupted, it leaves nothing.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        await con.execute("ALTER TABLE sessions ADD COLUMN mesure_du TEXT")
        await con.execute(_BREADCRUMBS_V29)
        cols = ", ".join(_BREADCRUMBS_V29_COLS)
        await con.execute(
            f"INSERT INTO breadcrumbs_neuve ({cols}) SELECT {cols} FROM breadcrumbs")
        await con.execute("DROP TABLE breadcrumbs")
        await con.execute("ALTER TABLE breadcrumbs_neuve RENAME TO breadcrumbs")
        await con.execute("CREATE INDEX ix_breadcrumbs_dest ON breadcrumbs(to_agent, id)")
        await con.execute("CREATE INDEX ix_breadcrumbs_time ON breadcrumbs(created_at)")
        await con.execute(delivery.BREADCRUMBS_SESSION_INDEX)
        await con.execute("PRAGMA user_version = 29")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


async def _migrate_27_28(con) -> None:
    """`sessions` is rebuilt (referenced by many tables), so foreign keys are
    disabled OUTSIDE a transaction and checked before committing (pattern of 24
    -> 25). `thread_receipts` and `request_statuses` follow the same action for
    their CHECK. A single transaction: interrupted, it leaves nothing.
    """
    avant = await _violations(con)
    await con.execute("PRAGMA foreign_keys = OFF")
    try:
        await con.execute("BEGIN IMMEDIATE")
        try:
            await con.execute(_SESSIONS_V28)
            cols = ", ".join(_SESSIONS_V28_COLS)
            capacites_expr = (
                "CASE WHEN capacites IS NULL THEN NULL "
                "WHEN (SELECT COUNT(*) FROM json_each(capacites)) > 1 "
                "THEN json_object('poste', json(json_extract(capacites, '$.poste'))) "
                "ELSE capacites END")
            livreur_expr = "CASE WHEN livreur = 'relais' THEN NULL ELSE livreur END"
            select_cols = ", ".join(
                capacites_expr if c == "capacites" else
                livreur_expr if c == "livreur" else c
                for c in _SESSIONS_V28_COLS)
            await con.execute(
                f"INSERT INTO sessions_neuve ({cols}) SELECT {select_cols} FROM sessions")
            await con.execute("DROP TABLE sessions")
            await con.execute("ALTER TABLE sessions_neuve RENAME TO sessions")
            await con.execute("CREATE UNIQUE INDEX ux_sessions_code ON sessions(code)")
            await con.execute(
                "CREATE UNIQUE INDEX ux_sessions_cle_ouverte ON sessions(agent_id, session_key)\n"
                "    WHERE session_key IS NOT NULL AND ended_at IS NULL")
            await con.execute(
                "CREATE INDEX ix_sessions_agent ON sessions(agent_id, ended_at)")

            await con.execute(_THREAD_RECEIPTS_V28)
            await con.execute(
                "INSERT INTO thread_receipts_neuve (session_id, thread_id, received_upto, "
                "received_at, mode) SELECT session_id, thread_id, received_upto, received_at, "
                "mode FROM thread_receipts")
            await con.execute("DROP TABLE thread_receipts")
            await con.execute("ALTER TABLE thread_receipts_neuve RENAME TO thread_receipts")

            await con.execute(_REQUEST_STATUSES_V28)
            rcols = ", ".join(_REQUEST_STATUSES_V28_COLS)
            await con.execute(
                f"INSERT INTO request_statuses_neuve ({rcols}) SELECT {rcols} "
                "FROM request_statuses")
            await con.execute("DROP TABLE request_statuses")
            await con.execute("ALTER TABLE request_statuses_neuve RENAME TO request_statuses")
            await con.execute(
                "CREATE UNIQUE INDEX ux_requests_scope ON request_statuses(message_id, "
                "agent_id, COALESCE(session_id, 0))")
            await con.execute(
                "CREATE INDEX ix_requests_attente ON request_statuses(agent_id, session_id, "
                "done_at)")

            apres = await _violations(con)
            if apres > avant:
                raise SchemaError(f"migration 27 -> 28 : {apres - avant} violation(s) de cle "
                                  "etrangere apres la reconstruction")
            await con.execute("PRAGMA user_version = 28")
        except BaseException:
            await con.execute("ROLLBACK")
            raise
        else:
            await con.execute("COMMIT")
    finally:
        await con.execute("PRAGMA foreign_keys = ON")


# The v33 shape of the five rebuilt tables, frozen here (a migration no longer
# moves once written, pattern of `_SESSIONS_V28`). Same columns, in the same
# order, as the v32 shape (columns added with ALTER included), plus the owner
# column at the end of the table.
# - `machines`, `comptes`, `presets`, `repo_colors`: `owner_user_id NOT NULL`
#   (rule 1 of the glossary: hardware belongs to a user, never to an
#   organization or a team); uniqueness of the name, key, repository PER owner.
#   As long as there is only one owner (every creation goes to the only
#   platform admin), reads by name, key or repository remain unambiguous;
#   bounding them to the owner is the work of later parts.
# - `agents`: `user_id` (the user of a human identity), CHECK human type <=>
#   non-NULL `user_id`; `machine_id` stays NOT NULL (the human keeps their
#   machine: their address stays `name@machine`); `broadcast_subscribed`
#   disappears (broadcast was removed).
_MACHINES_V33 = """CREATE TABLE machines_neuve (
    id            INTEGER PRIMARY KEY,
    name          TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 63),
    kind          TEXT NOT NULL CHECK (kind IN ('machine','application')),
    is_operator   INTEGER NOT NULL DEFAULT 0 CHECK (is_operator IN (0,1)),
    created_at    TEXT NOT NULL,
    systeme       TEXT CHECK (systeme IS NULL OR json_valid(systeme)),
    capacites     TEXT CHECK (capacites IS NULL OR json_valid(capacites)),
    owner_user_id INTEGER NOT NULL REFERENCES users(id),
    UNIQUE (owner_user_id, name)
) STRICT"""

_COMPTES_V33 = """CREATE TABLE comptes_neuve (
    id            INTEGER PRIMARY KEY,
    provider      TEXT NOT NULL CHECK (length(provider) BETWEEN 1 AND 40),
    libelle       TEXT NOT NULL CHECK (length(libelle) BETWEEN 1 AND 100),
    type          TEXT NOT NULL CHECK (type IN ('abonnement','api')),
    capacites     TEXT CHECK (capacites IS NULL OR json_valid(capacites)),
    cree_le       TEXT NOT NULL,
    cle           TEXT NOT NULL CHECK (length(cle) BETWEEN 3 AND 300),
    owner_user_id INTEGER NOT NULL REFERENCES users(id),
    UNIQUE (owner_user_id, cle)
) STRICT"""

_PRESETS_V33 = """CREATE TABLE presets_neuve (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    title         TEXT NOT NULL CHECK (length(title) BETWEEN 1 AND 100),
    content       TEXT NOT NULL CHECK (length(content) >= 1),
    created_at    TEXT NOT NULL,
    updated_at    TEXT NOT NULL,
    owner_user_id INTEGER NOT NULL REFERENCES users(id)
) STRICT"""

_REPO_COLORS_V33 = """CREATE TABLE repo_colors_neuve (
    repo          TEXT NOT NULL,
    slot          INTEGER NOT NULL CHECK (slot >= 0),
    set_by        TEXT,
    set_at        TEXT,
    owner_user_id INTEGER NOT NULL REFERENCES users(id),
    PRIMARY KEY (owner_user_id, repo)
) STRICT"""

_AGENTS_V33 = f"""CREATE TABLE agents_neuve (
    id           INTEGER PRIMARY KEY,
    machine_id   INTEGER NOT NULL REFERENCES machines(id),
    agent_type   TEXT NOT NULL,
    name         TEXT NOT NULL CHECK (length(name) BETWEEN 2 AND 63),
    repo         TEXT NOT NULL,
    created_at   TEXT NOT NULL,
    last_seen_at TEXT NOT NULL,
    user_id      INTEGER REFERENCES users(id),
    UNIQUE (machine_id, name),
    CHECK ((agent_type = '{HUMAN_TYPE}') = (user_id IS NOT NULL))
) STRICT"""

# (table, DDL of the v33 shape, columns taken from the v32 shape)
_RECONSTRUITES_V33 = (
    ("machines", _MACHINES_V33,
     ("id", "name", "kind", "is_operator", "created_at", "systeme", "capacites")),
    ("comptes", _COMPTES_V33,
     ("id", "provider", "libelle", "type", "capacites", "cree_le", "cle")),
    ("presets", _PRESETS_V33, ("id", "title", "content", "created_at", "updated_at")),
    ("repo_colors", _REPO_COLORS_V33, ("repo", "slot", "set_by", "set_at")),
    ("agents", _AGENTS_V33,
     ("id", "machine_id", "agent_type", "name", "repo", "created_at", "last_seen_at")),
)
_A_PROPRIETAIRE_V33 = ("machines", "comptes", "presets", "repo_colors")


def _remplacer(table: str) -> tuple:
    return (f"DROP TABLE {table}", f"ALTER TABLE {table}_neuve RENAME TO {table}")


# The v33 block without data: a new database runs it as is (its v32 tables are
# empty), the migration runs it with the row copy.
_V33_DDL = people.SQL + tuple(
    stmt for table, ddl, _ in _RECONSTRUITES_V33 for stmt in (ddl, *_remplacer(table)))


async def _un(con, sql: str, params=()):
    cur = await con.execute(sql, params)
    return (await cur.fetchone())[0]


async def _garde_fous_v33(con) -> dict:
    """What must not move (agents, participations, messages by author, sessions),
    plus the rows of the rebuilt tables and each agent's machine.
    """
    async def toutes(sql):
        cur = await con.execute(sql)
        return [tuple(r) for r in await cur.fetchall()]
    return {
        "agents": await toutes("SELECT id, machine_id, agent_type, name FROM agents ORDER BY id"),
        "participations": await _un(con, "SELECT count(*) FROM thread_participants"),
        "messages_par_auteur": await toutes(
            "SELECT author_agent, count(*) FROM messages GROUP BY author_agent ORDER BY 1"),
        "sessions": await _un(con, "SELECT count(*) FROM sessions"),
        **{t: await _un(con, f"SELECT count(*) FROM {t}") for t in _A_PROPRIETAIRE_V33},
    }


async def _migrate_32_33(con) -> None:
    """The people tables, one user per human, an owner for the hardware,
    `agents.user_id`. `machines` and `agents` are referenced by many tables:
    foreign keys disabled OUTSIDE a transaction, checked before committing
    (pattern of `_migrate_27_28`). A single transaction: interrupted, it leaves
    nothing.
    """
    avant_violations = await _violations(con)
    await con.execute("PRAGMA foreign_keys = OFF")
    try:
        await con.execute("BEGIN IMMEDIATE")
        try:
            avant = await _garde_fous_v33(con)
            for stmt in people.SQL:
                await con.execute(stmt)
            cur = await con.execute(
                "SELECT id, name, created_at FROM agents WHERE agent_type = ?", (HUMAN_TYPE,))
            humains = [dict(zip(("id", "name", "created_at"), r)) for r in await cur.fetchall()]
            admin = None
            for u in users_of_humans(humains):
                uid = await people.set_user(
                    con, u["login"], u["display_name"], bool(u["platform_admin"]),
                    u["created_at"])
                if u["platform_admin"]:
                    admin = uid
                    await people.set_organization(
                        con, uid, u["display_name"], u["created_at"])
            if admin is None and any(avant[t] for t in _A_PROPRIETAIRE_V33):
                raise SchemaError(
                    "migration 32 -> 33 : aucune identite humaine, donc aucun utilisateur a "
                    "qui donner les machines, comptes, presets et couleurs existants")
            for table, ddl, cols in _RECONSTRUITES_V33:
                await con.execute(ddl)
                liste = ", ".join(cols)
                if table == "agents":
                    await con.execute(
                        f"INSERT INTO agents_neuve ({liste}, user_id) SELECT {liste}, "
                        "CASE WHEN agent_type = ? THEN (SELECT u.id FROM users u "
                        "WHERE u.login = agents.name) END FROM agents", (HUMAN_TYPE,))
                else:
                    await con.execute(
                        f"INSERT INTO {table}_neuve ({liste}, owner_user_id) "
                        f"SELECT {liste}, ? FROM {table}", (admin,))
                for stmt in _remplacer(table):
                    await con.execute(stmt)
            apres = await _garde_fous_v33(con)
            if apres != avant:
                ecarts = sorted(k for k in avant if avant[k] != apres.get(k))
                raise SchemaError(f"migration 32 -> 33 : comptes changes ({', '.join(ecarts)})")
            apres_violations = await _violations(con)
            if apres_violations > avant_violations:
                raise SchemaError(
                    f"migration 32 -> 33 : {apres_violations - avant_violations} violation(s) "
                    "de cle etrangere apres la reconstruction")
            await con.execute("PRAGMA user_version = 33")
        except BaseException:
            await con.execute("ROLLBACK")
            raise
        else:
            await con.execute("COMMIT")
    finally:
        await con.execute("PRAGMA foreign_keys = ON")


def _lire_fichiers_d_avant(code_file: Optional[Path]) -> tuple[Optional[dict], list]:
    """The "code" factor and sessions to take over from the pre-v34 files; (None,
    []) without a code file. A code file present but unreadable: `SchemaError`
    (a code is never made to disappear silently). An unreadable sessions file:
    no session taken over, as the previous read did (the user signs in again).
    """
    if code_file is None:
        return None, []
    code_file = Path(code_file)
    try:
        brut = code_file.read_text()
    except FileNotFoundError:
        return None, []
    except OSError as e:
        raise SchemaError(f"migration 33 -> 34 : {code_file} illisible ({e.strerror})")
    try:
        facteur = cx.factor_of_file(json.loads(brut))
    except ValueError:
        facteur = None
    if facteur is None:
        raise SchemaError(f"migration 33 -> 34 : {code_file} n'a pas la forme d'un code "
                          "d'interface (sel et empreinte scrypt)")
    try:
        data = json.loads(code_file.with_name(code_file.name + ".sessions.json").read_text())
    except (OSError, ValueError):
        data = {}
    return facteur, cx.resumed_sessions(data, facteur["salt"], time.time())


async def _migrate_33_34(con, code_file: Optional[Path]) -> None:
    """The two sign-in tables, the owner of installation codes and enrollments,
    then the takeover of the previous interface code and sessions. No table
    rebuilt: foreign keys active. A single transaction: interrupted or refused,
    it leaves nothing.
    """
    facteur, sessions = _lire_fichiers_d_avant(code_file)
    avant_violations = await _violations(con)
    await con.execute("BEGIN IMMEDIATE")
    try:
        for stmt in people.SQL_V34:
            await con.execute(stmt)
        if facteur is not None:
            try:
                admin = await people.default_owner(con)
            except OwnerNotFound as e:
                raise SchemaError(f"migration 33 -> 34 : le code de l'interface n'a personne "
                                  f"a qui revenir ({e})") from None
            now = clock.now()
            await people.connexion.set_code(con, admin, facteur, now)
            for token_hash, expires_at in sessions:
                # The columns as they were named at this version of the schema.
                await con.execute(
                    "INSERT INTO ui_sessions (token_hash, user_id, created_at, expires_at) "
                    "VALUES (?, ?, ?, ?)", (token_hash, admin, now, expires_at))
        if await _violations(con) > avant_violations:
            raise SchemaError("migration 33 -> 34 : violation de cle etrangere")
        await con.execute("PRAGMA user_version = 34")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


# The v35 shape of `threads`, frozen here (a migration no longer moves once
# written, pattern of `_SESSIONS_V28`). Same columns, in the same order, as the
# v34 shape, plus the scope at the end of the table; the CHECK of `type` loses
# `broadcast` (and the one that required its quote).
_THREADS_V35 = """CREATE TABLE threads_neuve (
    id               INTEGER PRIMARY KEY,
    type             TEXT NOT NULL CHECK (type IN ('ferme')),
    subject          TEXT NOT NULL CHECK (length(subject) BETWEEN 3 AND 200),
    created_by       INTEGER NOT NULL REFERENCES agents(id),
    created_session  INTEGER REFERENCES sessions(id),
    created_at       TEXT NOT NULL,
    state            TEXT NOT NULL DEFAULT 'ouvert' CHECK (state IN ('ouvert','ferme','archive')),
    closed_at        TEXT,
    closed_by        INTEGER REFERENCES agents(id),
    closed_reason    TEXT CHECK (closed_reason IN ('volontaire','froid','operateur')),
    conclusion       TEXT,
    reopened_at      TEXT,
    archived_at      TEXT,
    last_message_id  INTEGER,
    last_activity_at TEXT NOT NULL,
    mandate_mode     TEXT NOT NULL DEFAULT 'flottant' CHECK (mandate_mode IN ('flottant','fixe')),
    mandate_holder   INTEGER REFERENCES agents(id),
    mandate_since    TEXT,
    refers_to        INTEGER REFERENCES threads(id),
    louis_quote      TEXT,
    goal             TEXT CHECK (goal IS NULL OR length(goal) BETWEEN 1 AND 300),
    mandate_session  INTEGER REFERENCES sessions(id),
    scope            TEXT NOT NULL CHECK (scope IN ('personal','team')),
    owner_user_id    INTEGER REFERENCES users(id),
    team_id          INTEGER REFERENCES teams(id),
    CHECK (state <> 'ouvert' OR closed_at IS NULL),
    CHECK (closed_reason IS NOT 'volontaire' OR conclusion IS NOT NULL),
    CHECK (mandate_mode <> 'fixe' OR mandate_holder IS NOT NULL),
    CHECK ((scope = 'personal' AND owner_user_id IS NOT NULL AND team_id IS NULL)
        OR (scope = 'team' AND team_id IS NOT NULL AND owner_user_id IS NULL))
) STRICT"""

_THREADS_V34_COLS = (
    "id", "type", "subject", "created_by", "created_session", "created_at", "state",
    "closed_at", "closed_by", "closed_reason", "conclusion", "reopened_at", "archived_at",
    "last_message_id", "last_activity_at", "mandate_mode", "mandate_holder", "mandate_since",
    "refers_to", "louis_quote", "goal", "mandate_session",
)

# The v35 block without data: a new database runs it as is (its v34 `threads`
# table is empty), the migration runs it with the row copy.
_V35_DDL = (
    _THREADS_V35, *_remplacer("threads"),
    "CREATE INDEX ix_threads_etat ON threads(state, last_activity_at)",
    threads.MANDATE_SESSION_INDEX,
    "CREATE INDEX ix_threads_proprietaire ON threads(owner_user_id) "
    "WHERE owner_user_id IS NOT NULL",
    "CREATE INDEX ix_threads_equipe ON threads(team_id) WHERE team_id IS NOT NULL",
)

# The owner of a thread's creator (`domain/thread_scope.Membre.proprietaire`): the
# user of a human row, otherwise the owner of its machine.
_PROPRIETAIRE_DU_CREATEUR = (
    "(SELECT CASE WHEN a.user_id IS NOT NULL THEN a.user_id ELSE mc.owner_user_id END "
    "FROM agents a JOIN machines mc ON mc.id = a.machine_id WHERE a.id = threads.created_by)")


async def _garde_fous_v35(con) -> dict:
    """What must not move: the threads and what is attached to them."""
    return {t: await _un(con, f"SELECT count(*) FROM {t}")
            for t in ("threads", "thread_participants", "messages", "documents",
                      "decisions", "breadcrumbs")}


async def _migrate_34_35(con) -> None:
    """`threads` rebuilt with its scope: each thread becomes personal to its
    creator's owner, `broadcast` threads become `ferme`. `threads` is
    referenced by many tables: foreign keys disabled OUTSIDE a transaction,
    checked before committing (pattern of `_migrate_27_28`). A single
    transaction: interrupted or refused, it leaves nothing.
    """
    avant_violations = await _violations(con)
    await con.execute("PRAGMA foreign_keys = OFF")
    try:
        await con.execute("BEGIN IMMEDIATE")
        try:
            avant = await _garde_fous_v35(con)
            orphelins = await _un(
                con, f"SELECT count(*) FROM threads WHERE {_PROPRIETAIRE_DU_CREATEUR} IS NULL")
            if orphelins:
                raise SchemaError(
                    f"migration 34 -> 35 : {orphelins} fil(s) dont le createur n'a pas de "
                    "proprietaire (createur disparu ?) : personne a qui les donner")
            await con.execute(_THREADS_V35)
            cols = ", ".join(_THREADS_V34_COLS)
            select_cols = ", ".join(
                "CASE WHEN type = 'broadcast' THEN 'ferme' ELSE type END" if c == "type" else c
                for c in _THREADS_V34_COLS)
            await con.execute(
                f"INSERT INTO threads_neuve ({cols}, scope, owner_user_id, team_id) "
                f"SELECT {select_cols}, 'personal', {_PROPRIETAIRE_DU_CREATEUR}, NULL "
                "FROM threads")
            for stmt in _V35_DDL[1:]:
                await con.execute(stmt)
            apres = await _garde_fous_v35(con)
            if apres != avant:
                ecarts = sorted(k for k in avant if avant[k] != apres.get(k))
                raise SchemaError(f"migration 34 -> 35 : comptes changes ({', '.join(ecarts)})")
            apres_violations = await _violations(con)
            if apres_violations > avant_violations:
                raise SchemaError(
                    f"migration 34 -> 35 : {apres_violations - avant_violations} violation(s) "
                    "de cle etrangere apres la reconstruction")
            await con.execute("PRAGMA user_version = 35")
        except BaseException:
            await con.execute("ROLLBACK")
            raise
        else:
            await con.execute("COMMIT")
    finally:
        await con.execute("PRAGMA foreign_keys = ON")


# the three `louis_*` columns become `human_*` (decision); a rename, not a
# rebuild.
_V36_DDL = (
    "ALTER TABLE threads RENAME COLUMN louis_quote TO human_quote",
    "ALTER TABLE decisions RENAME COLUMN said_by_louis TO said_by_human",
    "ALTER TABLE mandate_transfers RENAME COLUMN louis_spoke_at TO human_spoke_at",
)


async def _migrate_35_36(con) -> None:
    """The three renames in ONE transaction: interrupted, it leaves nothing.
    Counts do not move.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = await _garde_fous_v35(con)
        for stmt in _V36_DDL:
            await con.execute(stmt)
        if await _garde_fous_v35(con) != avant:
            raise SchemaError("migration 35 -> 36 : comptes changes")
        await con.execute("PRAGMA user_version = 36")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


# the counts that must not move.
_TABLES_PERSONNES_V36 = ("users", "organizations", "memberships", "teams", "team_members",
                         "audit_log", "auth_factors", "ui_sessions")


async def _comptes_personnes(con) -> dict:
    out = {}
    for table in _TABLES_PERSONNES_V36:
        cur = await con.execute(f"SELECT count(*) FROM {table}")
        out[table] = (await cur.fetchone())[0]
    return out


async def _migrate_36_37(con) -> None:
    """Table `invitations` in ONE transaction: interrupted, it leaves nothing.
    Counts do not move.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = (await _garde_fous_v35(con), await _comptes_personnes(con))
        for stmt in people.SQL_V37:
            await con.execute(stmt)
        if (await _garde_fous_v35(con), await _comptes_personnes(con)) != avant:
            raise SchemaError("migration 36 -> 37 : comptes changes")
        await con.execute("PRAGMA user_version = 37")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


# the two tables whose owner gets set.
_A_PROPRIETAIRE_V38 = ("installation_codes", "enrollments")


async def _sans_proprietaire_v38(con) -> int:
    return sum([await _un(con, f"SELECT count(*) FROM {t} WHERE owner_user_id IS NULL")
                for t in _A_PROPRIETAIRE_V38])


async def _migrate_37_38(con) -> None:
    """The only platform admin becomes the owner of installation codes and
    enrollments from before v34 (`owner_user_id` NULL); nothing else moves. One
    transaction: interrupted or refused, it leaves nothing.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _A_PROPRIETAIRE_V38}
        if await _sans_proprietaire_v38(con):
            try:
                admin = await people.default_owner(con)
            except OwnerNotFound as e:
                raise SchemaError(f"migration 37 -> 38 : des codes d'installation ou des "
                                  f"enrolements n'ont personne a qui revenir ({e})") from None
            for t in _A_PROPRIETAIRE_V38:
                await con.execute(
                    f"UPDATE {t} SET owner_user_id = ? WHERE owner_user_id IS NULL", (admin,))
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _A_PROPRIETAIRE_V38}
        if apres != avant or await _sans_proprietaire_v38(con):
            raise SchemaError("migration 37 -> 38 : comptes changes ou lignes sans proprietaire")
        await con.execute("PRAGMA user_version = 38")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


_VOISINES_V39 = ("agents", "sessions", "teams", "team_members", "threads",
                 "thread_participants", "audit_log", "actions")


async def _migrate_38_39(con) -> None:
    """Table `availabilities` in ONE transaction: interrupted, it leaves nothing.
    Neighbor table counts do not move.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V39}
        for stmt in availability.SQL_V39:
            await con.execute(stmt)
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V39}
        if apres != avant:
            raise SchemaError("migration 38 -> 39 : comptes changes")
        await con.execute("PRAGMA user_version = 39")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


_VOISINES_V40 = ("teams", "threads", "messages", "request_statuses", "availabilities",
                 "agents", "sessions")


async def _migrate_39_40(con) -> None:
    """Tables `announcements` and `announcement_takes` in ONE transaction:
    interrupted, it leaves nothing. Neighbor table counts do not move.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V40}
        for stmt in announcements.SQL_V40:
            await con.execute(stmt)
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V40}
        if apres != avant:
            raise SchemaError("migration 39 -> 40 : comptes changes")
        await con.execute("PRAGMA user_version = 40")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


_VOISINES_V41 = ("threads", "thread_participants", "messages", "announcements",
                 "announcement_takes", "teams")


async def _migrate_40_41(con) -> None:
    """Column `threads.team_visibility` in ONE transaction: interrupted, it leaves
    nothing. Counts do not move, and all existing threads stay visible to their
    team.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V41}
        for stmt in threads.SQL_V41:
            await con.execute(stmt)
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V41}
        caches = await _un(con, "SELECT count(*) FROM threads WHERE team_visibility <> 'team'")
        if apres != avant or caches:
            raise SchemaError("migration 40 -> 41 : comptes changes ou fils caches")
        await con.execute("PRAGMA user_version = 41")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


_VOISINES_V42 = ("users", "comptes", "quotas", "installations", "comptes_alias")


async def _migrate_41_42(con) -> None:
    """`comptes_alias` rebuilt in ONE transaction, each alias to the owner of its
    account: interrupted or refused, it leaves nothing. Nothing references
    `comptes_alias`: foreign keys stay active.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V42}
        orphelins = await _un(con, "SELECT count(*) FROM comptes_alias a WHERE NOT EXISTS "
                                   "(SELECT 1 FROM comptes c WHERE c.id = a.compte_id)")
        if orphelins:
            raise SchemaError(f"migration 41 -> 42 : {orphelins} alias de compte visent un "
                              "compte absent, personne a qui les donner")
        for stmt in capabilities.SQL_V42:
            await con.execute(stmt)
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V42}
        cur = await con.execute("PRAGMA foreign_key_check(comptes_alias)")
        if apres != avant or await cur.fetchall():
            raise SchemaError("migration 41 -> 42 : comptes changes ou alias sans proprietaire")
        await con.execute("PRAGMA user_version = 42")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


_VOISINES_V44 = ("agents", "sessions", "threads", "messages")
_VOISINES_V43 = ("threads", "messages", "announcements", "announcement_takes")


async def _migrate_42_43(con) -> None:
    """Column `announcement_takes.liaison_thread_id` and the takeover of existing
    takes in ONE transaction: interrupted, it leaves nothing. Counts do not
    move, and the column only targets existing threads.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V43}
        for stmt in announcements.SQL_V43:
            await con.execute(stmt)
        await con.execute(announcements.RESUME_V43)
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V43}
        cur = await con.execute("PRAGMA foreign_key_check(announcement_takes)")
        if apres != avant or await cur.fetchall():
            raise SchemaError("migration 42 -> 43 : comptes changes ou fil 1-1 absent")
        await con.execute("PRAGMA user_version = 43")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


async def _migrate_43_44(con) -> None:
    """`breadcrumbs` rebuilt without `broadcast` in the CHECK of `kind`, the 33
    entries of that kind dropped (decision). Nothing references the table;
    foreign keys therefore stay active. ONE transaction: interrupted, it leaves
    nothing. Safeguards before committing: neighbor tables keep their counts,
    `breadcrumbs` only loses its `broadcast` entries, the AUTOINCREMENT counter
    has not gone back (an already served id is not reused) and no foreign key
    is violated.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V44}
        total = await _un(con, "SELECT count(*) FROM breadcrumbs")
        retirees = await _un(con, "SELECT count(*) FROM breadcrumbs WHERE kind = 'broadcast'")
        seq = await _un(con, "SELECT seq FROM sqlite_sequence WHERE name = 'breadcrumbs'")
        for stmt in delivery.SQL_V44:
            await con.execute(stmt)
        if seq is not None:
            await con.execute("DELETE FROM sqlite_sequence WHERE name = 'breadcrumbs'")
            await con.execute("INSERT INTO sqlite_sequence (name, seq) VALUES ('breadcrumbs', ?)",
                              (seq,))
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V44}
        reste = await _un(con, "SELECT count(*) FROM breadcrumbs")
        cur = await con.execute("PRAGMA foreign_key_check(breadcrumbs)")
        if apres != avant or reste != total - retirees or await cur.fetchall():
            raise SchemaError("migration 43 -> 44 : comptes changes ou cle etrangere violee")
        await con.execute("PRAGMA user_version = 44")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


_VOISINES_V45 = ("users", "threads", "thread_participants")


async def _migrate_44_45(con) -> None:
    """Table `thread_pins` in ONE transaction: interrupted, it leaves nothing.
    Nothing to take over: the table is born empty, neighbor table counts do not
    move.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V45}
        for stmt in pins.SQL_V45:
            await con.execute(stmt)
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V45}
        epinglees = await _un(con, "SELECT count(*) FROM thread_pins")
        cur = await con.execute("PRAGMA foreign_key_check(thread_pins)")
        if apres != avant or epinglees or await cur.fetchall():
            raise SchemaError("migration 44 -> 45 : comptes changes ou epingles inattendues")
        await con.execute("PRAGMA user_version = 45")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


_VOISINES_V46 = ("users", "threads", "thread_participants")


async def _migrate_45_46(con) -> None:
    """`thread_pins` rebuilt with `kind` and `note` in ONE transaction:
    interrupted, it leaves nothing. Nothing references the table; foreign keys
    therefore stay active. Safeguards before committing: neighbor tables and
    `thread_pins` keep their counts, each taken-over row is `epingle` without a
    note, and no foreign key is violated.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V46}
        epingles_avant = await _un(con, "SELECT count(*) FROM thread_pins")
        for stmt in pins.SQL_V46:
            await con.execute(stmt)
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V46}
        reprises = await _un(con, "SELECT count(*) FROM thread_pins "
                                  "WHERE kind = 'epingle' AND note IS NULL")
        total = await _un(con, "SELECT count(*) FROM thread_pins")
        cur = await con.execute("PRAGMA foreign_key_check(thread_pins)")
        if apres != avant or total != epingles_avant or reprises != total or await cur.fetchall():
            raise SchemaError("migration 45 -> 46 : comptes changes, marque inattendue "
                              "ou cle etrangere violee")
        await con.execute("PRAGMA user_version = 46")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


_VOISINES_V47 = ("threads", "messages", "agents")


async def _migrate_46_47(con) -> None:
    """Table `pieces` in ONE transaction: interrupted, it leaves nothing. Nothing
    to take over: the table is born empty, neighbor table counts do not move.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V47}
        for stmt in attachments.SQL_V47:
            await con.execute(stmt)
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V47}
        nees = await _un(con, "SELECT count(*) FROM pieces")
        cur = await con.execute("PRAGMA foreign_key_check(pieces)")
        if apres != avant or nees or await cur.fetchall():
            raise SchemaError("migration 46 -> 47 : comptes changes ou pieces inattendues")
        await con.execute("PRAGMA user_version = 47")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


_VOISINES_V48 = ("users", "auth_factors", "ui_sessions", "auth_refusals")


async def _empreinte_facteurs(con) -> str:
    """The sha-256 fingerprint of the content of `auth_factors`, to prove that the
    migration does not touch it without ever extracting a value from it.
    """
    cur = await con.execute(
        "SELECT id, user_id, kind, data, created_at FROM auth_factors ORDER BY id")
    h = hashlib.sha256()
    for r in await cur.fetchall():
        h.update(repr(tuple(r)).encode())
    return h.hexdigest()


async def _migrate_47_48(con) -> None:
    """The sign-in journal, the attempt limit counters and
    `ui_sessions.code_court` in ONE transaction: interrupted, it leaves
    nothing. Nothing to take over: the tables are born empty, "code" factors
    and sessions do not move.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V48}
        facteurs = await _empreinte_facteurs(con)
        for stmt in people.SQL_V48:
            await con.execute(stmt)
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V48}
        nees = sum([await _un(con, f"SELECT count(*) FROM {t}") for t in people.TABLES_V48])
        marquees = await _un(con, "SELECT count(*) FROM ui_sessions WHERE code_court <> 0")
        violations = []
        for t in people.TABLES_V48 + ("ui_sessions",):
            cur = await con.execute(f"PRAGMA foreign_key_check({t})")
            violations += await cur.fetchall()
        if (apres != avant or nees or marquees or violations
                or await _empreinte_facteurs(con) != facteurs):
            raise SchemaError("migration 47 -> 48 : comptes ou facteurs changes, "
                              "ou lignes inattendues")
        await con.execute("PRAGMA user_version = 48")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


_VOISINES_V50 = ("threads", "messages", "sessions", "agents")


async def _migrate_49_50(con) -> None:
    """The secret tables in ONE transaction: interrupted, it leaves nothing.
    Nothing to take over: the tables are born empty, neighbor table counts do
    not move.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V50}
        for stmt in secrets.SQL_V50:
            await con.execute(stmt)
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V50}
        nees = sum([await _un(con, f"SELECT count(*) FROM {t}") for t in secrets.TABLES_V50])
        violations = []
        for t in secrets.TABLES_V50:
            cur = await con.execute(f"PRAGMA foreign_key_check({t})")
            violations += await cur.fetchall()
        if apres != avant or nees or violations:
            raise SchemaError("migration 49 -> 50 : comptes changes ou lignes inattendues")
        await con.execute("PRAGMA user_version = 50")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


_VOISINES_V51 = ("threads", "messages", "agents", "sessions")


async def _empreinte_pieces(con) -> str:
    """The sha-256 fingerprint of the rows of `pieces`, column by column, to prove
    that the rebuild copies them as is.
    """
    cur = await con.execute(
        f"SELECT {', '.join(attachments.COLS_V51)} FROM pieces ORDER BY id")
    h = hashlib.sha256()
    for r in await cur.fetchall():
        h.update(repr(tuple(r)).encode())
    return h.hexdigest()


async def _migrate_50_51(con) -> None:
    """`pieces` rebuilt with `application/zip` in the type CHECK, in ONE
    transaction: interrupted or refused, it leaves nothing. Nothing references
    the table; foreign keys therefore stay active (pattern of
    `_migrate_45_46`). Safeguards before committing: neighbor tables and
    `pieces` keep their counts, the rows of `pieces` are identical
    (fingerprint), the CHECK carries `application/zip`, and no foreign key of
    `pieces` is violated.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V51}
        nb_avant = await _un(con, "SELECT count(*) FROM pieces")
        empreinte = await _empreinte_pieces(con)
        for stmt in attachments.SQL_V51:
            await con.execute(stmt)
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V51}
        nb_apres = await _un(con, "SELECT count(*) FROM pieces")
        sql = await _un(con, "SELECT sql FROM sqlite_schema WHERE type = 'table' "
                             "AND name = 'pieces'")
        index = await _un(con, "SELECT count(*) FROM sqlite_schema WHERE type = 'index' "
                               "AND name = 'ix_pieces_fil' AND tbl_name = 'pieces'")
        cur = await con.execute("PRAGMA foreign_key_check(pieces)")
        if (apres != avant or nb_apres != nb_avant or index != 1
                or "'application/zip'" not in (sql or "")
                or await _empreinte_pieces(con) != empreinte or await cur.fetchall()):
            raise SchemaError("migration 50 -> 51 : comptes ou pieces changes, CHECK ou "
                              "index absent, ou cle etrangere violee")
        await con.execute("PRAGMA user_version = 51")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


_VOISINES_V52 = ("threads", "messages", "agents", "sessions", "actions")


async def _migrate_52_53(con) -> None:
    """Column `sessions.raisonnement` (the measured reasoning level, which a
    handoff successor takes over) in ONE transaction: one ALTER, nothing to
    take over. Safeguards before committing: neighbor tables keep their counts,
    the column is there, empty.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V52}
        for stmt in capabilities.SQL_V53:
            await con.execute(stmt)
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V52}
        cur = await con.execute("SELECT count(*) FROM pragma_table_info('sessions') "
                                "WHERE name = 'raisonnement'")
        colonne = (await cur.fetchone())[0]
        remplies = await _un(con, "SELECT count(*) FROM sessions WHERE raisonnement IS NOT NULL")
        if apres != avant or colonne != 1 or remplies:
            raise SchemaError("migration 52 -> 53 : comptes changes, colonne absente ou "
                              "deja remplie")
        await con.execute("PRAGMA user_version = 53")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


async def _plan_v54(con) -> list:
    """The mute conversion plan: the rows of `thread_mutes`, and for each thread
    concerned its state, mandate and participations (identity joined, like
    `threads.participants`).
    """
    cur = await con.execute("SELECT thread_id, agent_id, session_id FROM thread_mutes")
    mutes = [dsourdines.Mute(r[0], r[1], r[2]) for r in await cur.fetchall()]
    fils = {}
    for tid in sorted({s.thread_id for s in mutes}):
        cur = await con.execute(
            "SELECT state, scope, mandate_holder, mandate_session FROM threads WHERE id = ?",
            (tid,))
        t = await cur.fetchone()
        if t is None:
            continue
        cur = await con.execute(
            "SELECT p.agent_id, p.session_id, p.role, p.joined_at, a.name, mc.name, "
            "a.agent_type, sc.code, sc.role FROM thread_participants p "
            "JOIN agents a ON a.id = p.agent_id JOIN machines mc ON mc.id = a.machine_id "
            "LEFT JOIN sessions sc ON sc.id = p.session_id "
            "WHERE p.thread_id = ? ORDER BY p.joined_at, a.id", (tid,))
        lignes = tuple(Participant(agent_id=r[0], session_id=r[1], role=r[2], joined_at=r[3],
                                   name=r[4], machine=r[5], agent_type=r[6],
                                   session_code=r[7], session_role=r[8])
                       for r in await cur.fetchall())
        fils[tid] = dsourdines.ThreadToConvert(tid, t[0], t[1], t[2], t[3], lignes)
    return dsourdines.convert(mutes, fils)


async def _migrate_53_54(con) -> dict:
    """Mutes become departures, then `thread_mutes` is dropped, in ONE
    transaction: interrupted or refused, it leaves nothing. Each departure
    follows the pure plan (`_plan_v54`): with its line "X a quitté le fil"
    (event `retrait`, without actor) through the common withdrawal path, or
    without a line (`threads.retirer_lignes_in`). Safeguards before committing:
    `thread_participants` loses exactly the rows of the plan, `messages` gains
    exactly one row per announced departure, `thread_mutes` no longer exists,
    no additional foreign key violation. Returns the counts of the plan (the
    trial run on a copy displays them).
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant_violations = await _violations(con)
        parts_avant = await _un(con, "SELECT count(*) FROM thread_participants")
        msgs_avant = await _un(con, "SELECT count(*) FROM messages")
        plan = await _plan_v54(con)
        now = clock.now()
        for d in plan:
            if d.issue != "depart":
                continue
            s = d.sourdine
            succ = d.successeur
            nouveau = (succ.agent_id, succ.session_id) if succ is not None else None
            if not d.ligne_du_fil:
                await threads.remove_lines_in(con, s.thread_id, s.agent_id, s.session_id,
                                                nouveau)
                continue
            data = dsourdines.event_data(d.retire, d.nom_successeur, d.mandat_leve)
            lift = (mandate_lifted_line(d.retire, "a quitté le fil (sa sourdine devient un "
                                      "départ)") if d.mandat_leve else None)
            await threads.remove_participant_in(
                con, s.thread_id, s.agent_id, d.retire, None, ev.texte("retrait", data), now,
                session_id=s.session_id, lift_mandate=lift, event_data=data,
                new_creator=nouveau)
        for stmt in delivery.SQL_V54:
            await con.execute(stmt)
        comptes = dsourdines.comptes(plan)
        retirees = sum(len(d.lignes) for d in plan if d.issue == "depart")
        parts_apres = await _un(con, "SELECT count(*) FROM thread_participants")
        msgs_apres = await _un(con, "SELECT count(*) FROM messages")
        reste = await _un(con, "SELECT count(*) FROM sqlite_schema WHERE name = 'thread_mutes'")
        if (parts_avant - parts_apres != retirees
                or msgs_apres - msgs_avant != comptes["lignes_du_fil"] or reste
                or await _violations(con) > avant_violations):
            raise SchemaError("migration 53 -> 54 : participations ou lignes du fil hors du "
                              "plan, table thread_mutes restante, ou cle etrangere violee")
        await con.execute("PRAGMA user_version = 54")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")
    return {**comptes, "participations_retirees": retirees}


_VOISINES_V54 = ("threads", "messages", "agents", "sessions")


async def _migrate_54_55(con) -> None:
    """`reveils` rebuilt (`reveils.SQL_V55`: column `jours`, text at the cap of a
    message) in ONE transaction: interrupted or refused, it leaves nothing. No
    table references `reveils` (no foreign keys to disable). Safeguards before
    committing: neighbor tables keep their counts, `reveils` keeps its rows
    (same number, same identifiers), `jours` is there, empty, the index is
    recreated, no additional foreign key violation.
    """
    avant_violations = await _violations(con)
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V54}
        lignes = await _un(con, "SELECT count(*) FROM reveils")
        somme = await _un(con, "SELECT coalesce(sum(id), 0) FROM reveils")
        for stmt in wakeups.SQL_V55:
            await con.execute(stmt)
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V54}
        lignes_apres = await _un(con, "SELECT count(*) FROM reveils")
        somme_apres = await _un(con, "SELECT coalesce(sum(id), 0) FROM reveils")
        colonne = await _un(con, "SELECT count(*) FROM pragma_table_info('reveils') "
                                 "WHERE name = 'jours'")
        remplies = await _un(con, "SELECT count(*) FROM reveils WHERE jours IS NOT NULL")
        index = await _un(con, "SELECT count(*) FROM sqlite_schema WHERE type = 'index' "
                               "AND name = 'ix_reveils_echeance' AND tbl_name = 'reveils'")
        reste = await _un(con, "SELECT count(*) FROM sqlite_schema WHERE name = 'reveils_v55'")
        if (apres != avant or lignes_apres != lignes or somme_apres != somme or colonne != 1
                or remplies or index != 1 or reste or await _violations(con) > avant_violations):
            raise SchemaError("migration 54 -> 55 : comptes changes, reveils perdus, colonne ou "
                              "index absents, reste de la table temporaire, ou cle etrangere "
                              "violee")
        await con.execute("PRAGMA user_version = 55")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


_VOISINES_V56 = ("threads", "messages", "agents", "sessions", "documents", "pieces")
_INDEX_V56 = ("ix_documents_travail_fil", "ix_blocs_document")


async def _migrate_55_56(con) -> None:
    """The tables of working documents made of blocks (`travail.SQL_V56`) in ONE
    transaction: interrupted or refused, it leaves nothing. Nothing to take
    over or rebuild. Safeguards before committing: neighbor tables keep their
    counts, the three tables are born empty with their indexes, no additional
    foreign key violation.
    """
    avant_violations = await _violations(con)
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V56}
        for stmt in decks.SQL_V56:
            await con.execute(stmt)
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V56}
        nees = sum([await _un(con, f"SELECT count(*) FROM {t}") for t in decks.TABLES_V56])
        tables = await _un(con, "SELECT count(*) FROM sqlite_schema WHERE type = 'table' AND name IN "
                                f"({', '.join('?' * len(decks.TABLES_V56))})", decks.TABLES_V56)
        index = await _un(con, "SELECT count(*) FROM sqlite_schema WHERE type = 'index' AND name IN "
                               f"({', '.join('?' * len(_INDEX_V56))})", _INDEX_V56)
        if (apres != avant or nees or tables != len(decks.TABLES_V56)
                or index != len(_INDEX_V56) or await _violations(con) > avant_violations):
            raise SchemaError("migration 55 -> 56 : comptes changes, lignes inattendues, table ou "
                              "index absents, ou cle etrangere violee")
        await con.execute("PRAGMA user_version = 56")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


_VOISINES_V57 = ("threads", "messages", "agents", "sessions", "documents_travail", "blocs")


async def _migrate_56_57(con) -> None:
    """`blocs_versions` rebuilt (action `statut`, column `statut`), blocks without
    status become `a_voir`, table `blocs_remarques` (`travail.SQL_V57`), in ONE
    transaction: interrupted or refused, it leaves nothing. Nothing references
    `blocs_versions` (no foreign keys to disable). Safeguards before
    committing: neighbor tables keep their counts, `blocs_versions` keeps its
    rows (number and sum of version numbers), no more block without status,
    column and index are there, `blocs_remarques` born empty, no more temporary
    table, no additional foreign key violation.
    """
    avant_violations = await _violations(con)
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V57}
        lignes = await _un(con, "SELECT count(*) FROM blocs_versions")
        somme = await _un(con, "SELECT coalesce(sum(bloc_id * 100000 + version), 0) "
                               "FROM blocs_versions")
        for stmt in decks.SQL_V57:
            await con.execute(stmt)
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V57}
        lignes_apres = await _un(con, "SELECT count(*) FROM blocs_versions")
        somme_apres = await _un(con, "SELECT coalesce(sum(bloc_id * 100000 + version), 0) "
                                     "FROM blocs_versions")
        sans_statut = await _un(con, "SELECT count(*) FROM blocs WHERE statut IS NULL")
        colonne = await _un(con, "SELECT count(*) FROM pragma_table_info('blocs_versions') "
                                 "WHERE name = 'statut'")
        nees = await _un(con, "SELECT count(*) FROM blocs_remarques")
        index = await _un(con, "SELECT count(*) FROM sqlite_schema WHERE type = 'index' "
                               "AND name = 'ix_blocs_remarques_bloc'")
        reste = await _un(con, "SELECT count(*) FROM sqlite_schema "
                               "WHERE name = 'blocs_versions_v57'")
        if (apres != avant or lignes_apres != lignes or somme_apres != somme or sans_statut
                or colonne != 1 or nees or index != 1 or reste
                or await _violations(con) > avant_violations):
            raise SchemaError("migration 56 -> 57 : comptes changes, versions perdues, bloc sans "
                              "statut, colonne ou index absents, lignes inattendues, reste de la "
                              "table temporaire, ou cle etrangere violee")
        await con.execute("PRAGMA user_version = 57")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


async def _migrate_51_52(con) -> None:
    """Table `relais` (hand off a session) in ONE transaction: interrupted or
    refused, it leaves nothing. Nothing to take over or rebuild: the thread
    line "X relayée par Y" is an `invitation` event (no CHECK of `messages` to
    change). Safeguards before committing: neighbor tables keep their counts,
    `relais` is born empty with its partial unique index, no foreign key
    violated.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V52}
        for stmt in handoffs.SQL_V52:
            await con.execute(stmt)
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V52}
        nees = await _un(con, "SELECT count(*) FROM relais")
        index = await _un(con, "SELECT count(*) FROM sqlite_schema WHERE type = 'index' "
                               "AND name = 'ux_relais_actif' AND tbl_name = 'relais'")
        cur = await con.execute("PRAGMA foreign_key_check(relais)")
        if apres != avant or nees or index != 1 or await cur.fetchall():
            raise SchemaError("migration 51 -> 52 : comptes changes, lignes inattendues, index "
                              "absent ou cle etrangere violee")
        await con.execute("PRAGMA user_version = 52")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


_VOISINES_V49 = ("threads", "thread_participants", "messages", "request_statuses",
                  "decisions", "documents", "pieces", "thread_receipts")


async def _migrate_48_49(con) -> None:
    """Table `reveils`, and `messages` rebuilt for the event `reveil`
    (`messages.reconstruire_messages`), in ONE transaction: interrupted or
    refused, it leaves nothing. `messages` is referenced by several tables:
    foreign keys disabled OUTSIDE a transaction (SQLite requires it), checked
    before committing (pattern of `_migrate_34_35`). Safeguards: identical
    counts of `messages` and neighbor tables, `reveils` empty, the CHECK of
    `event` carries `reveil`, no additional foreign key violation.
    """
    avant_violations = await _violations(con)
    await con.execute("PRAGMA foreign_keys = OFF")
    try:
        await con.execute("BEGIN IMMEDIATE")
        try:
            avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V49}
            await messages.rebuild_messages(con)
            for stmt in wakeups.SQL_V49:
                await con.execute(stmt)
            apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V49}
            nes = await _un(con, "SELECT count(*) FROM reveils")
            sql = await _un(con, "SELECT sql FROM sqlite_schema WHERE type = 'table' "
                                 "AND name = 'messages'")
            if apres != avant or nes or "reveil" not in (
                    messages.check_events_of(sql) or ()):
                ecarts = sorted(k for k in avant if avant[k] != apres.get(k))
                raise SchemaError(f"migration 48 -> 49 : comptes changes ({', '.join(ecarts)}), "
                                  "reveils inattendus ou evenement absent du CHECK")
            apres_violations = await _violations(con)
            if apres_violations > avant_violations:
                raise SchemaError(
                    f"migration 48 -> 49 : {apres_violations - avant_violations} violation(s) "
                    "de cle etrangere apres la reconstruction")
            await con.execute("PRAGMA user_version = 49")
        except BaseException:
            await con.execute("ROLLBACK")
            raise
        else:
            await con.execute("COMMIT")
    finally:
        await con.execute("PRAGMA foreign_keys = ON")


async def _migrate_57_58(con) -> None:
    """`messages` rebuilt for the event `depart`
    (`messages.reconstruire_messages`), in ONE transaction: interrupted or
    refused, it leaves nothing. Foreign keys disabled OUTSIDE a transaction,
    checked before committing (pattern of `_migrate_48_49`). Safeguards:
    identical counts of `messages` and neighbor tables, the CHECK of `event`
    carries `depart`, no additional foreign key violation.
    """
    avant_violations = await _violations(con)
    await con.execute("PRAGMA foreign_keys = OFF")
    try:
        await con.execute("BEGIN IMMEDIATE")
        try:
            avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V49}
            await messages.rebuild_messages(con)
            apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V49}
            sql = await _un(con, "SELECT sql FROM sqlite_schema WHERE type = 'table' "
                                 "AND name = 'messages'")
            if apres != avant or "depart" not in (messages.check_events_of(sql) or ()):
                ecarts = sorted(k for k in avant if avant[k] != apres.get(k))
                raise SchemaError(f"migration 57 -> 58 : comptes changes ({', '.join(ecarts)}) "
                                  "ou evenement absent du CHECK")
            apres_violations = await _violations(con)
            if apres_violations > avant_violations:
                raise SchemaError(
                    f"migration 57 -> 58 : {apres_violations - avant_violations} violation(s) "
                    "de cle etrangere apres la reconstruction")
            await con.execute("PRAGMA user_version = 58")
        except BaseException:
            await con.execute("ROLLBACK")
            raise
        else:
            await con.execute("COMMIT")
    finally:
        await con.execute("PRAGMA foreign_keys = ON")


_VOISINES_V59 = ("machines", "installations", "comptes", "comptes_alias")


async def _migrate_58_59(con) -> None:
    """`choix_inventaire` rebuilt for the kind `depot` (`capacites.SQL_V59`), then
    the repositories Claude Code already trusted become ticked
    (`domain.capabilities.depots_deja_approuves`), in ONE transaction: interrupted
    or refused, it leaves nothing. Nothing references `choix_inventaire`.
    Safeguards before committing: neighbor tables keep their counts, old rows
    are taken over (number and sum of ids), the new ones are the repositories
    taken over, the CHECK carries `depot`, no more temporary table, no
    additional foreign key violation.
    """
    avant_violations = await _violations(con)
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V59}
        lignes = await _un(con, "SELECT count(*) FROM choix_inventaire")
        somme = await _un(con, "SELECT coalesce(sum(id), 0) FROM choix_inventaire")
        for stmt in capabilities.SQL_V59:
            await con.execute(stmt)
        cur = await con.execute("SELECT machine_id, outil, capacites FROM installations "
                                "ORDER BY machine_id, id")
        installations = [{"machine_id": r[0], "outil": r[1], "capacites": decode_json(r[2])}
                         for r in await cur.fetchall()]
        now, reprises = clock.now(), 0
        for machine_id, cle in dcap.already_approved_repositories(installations):
            cur = await con.execute(
                "INSERT INTO choix_inventaire (machine_id, genre, cle, etat, decide_le, decide_par) "
                "VALUES (?, 'depot', ?, 'confirme', ?, ?) "
                "ON CONFLICT(machine_id, genre, cle) DO NOTHING",
                (machine_id, cle, now, dcap.BY_CLAUDE_TRUST))
            reprises += cur.rowcount
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V59}
        anciennes = await _un(con, "SELECT count(*) FROM choix_inventaire WHERE genre != 'depot'")
        somme_apres = await _un(con, "SELECT coalesce(sum(id), 0) FROM choix_inventaire "
                                     "WHERE genre != 'depot'")
        nouvelles = await _un(con, "SELECT count(*) FROM choix_inventaire WHERE genre = 'depot'")
        sql = await _un(con, "SELECT sql FROM sqlite_schema WHERE type = 'table' "
                             "AND name = 'choix_inventaire'")
        reste = await _un(con, "SELECT count(*) FROM sqlite_schema "
                               "WHERE name = 'choix_inventaire_v59'")
        if (apres != avant or anciennes != lignes or somme_apres != somme
                or nouvelles != reprises or "'depot'" not in (sql or "") or reste
                or await _violations(con) > avant_violations):
            raise SchemaError("migration 58 -> 59 : comptes changes, choix perdus, depots repris "
                              "inattendus, genre absent du CHECK, reste de la table temporaire, "
                              "ou cle etrangere violee")
        await con.execute("PRAGMA user_version = 59")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


_VOISINES_V60 = ("threads", "messages", "agents", "sessions", "documents",
                 "documents_travail", "blocs")
_TABLES_V60 = ("documents", "documents_travail")


async def _migrate_59_60(con) -> None:
    """`archive_le` and `archive_par` on `documents` and `documents_travail`
    (`documents.SQL_V60`, `travail.SQL_V60`), in ONE transaction: interrupted
    or refused, it leaves nothing. Additive: ALTER, NULL everywhere, nothing to
    take over. Safeguards before committing: neighbor tables keep their counts,
    documents keep their rows (number and sum of ids), the four columns are
    there and empty, no additional foreign key violation.
    """
    avant_violations = await _violations(con)
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V60}
        sommes = {t: await _un(con, f"SELECT coalesce(sum(id), 0) FROM {t}") for t in _TABLES_V60}
        for stmt in (*documents.SQL_V60, *decks.SQL_V60):
            await con.execute(stmt)
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V60}
        sommes_apres = {t: await _un(con, f"SELECT coalesce(sum(id), 0) FROM {t}")
                        for t in _TABLES_V60}
        colonnes = 0
        remplies = 0
        for table in _TABLES_V60:
            colonnes += await _un(
                con, f"SELECT count(*) FROM pragma_table_info('{table}') "
                     "WHERE name IN ('archive_le', 'archive_par')")
            remplies += await _un(
                con, f"SELECT count(*) FROM {table} "
                     "WHERE archive_le IS NOT NULL OR archive_par IS NOT NULL")
        if (apres != avant or sommes_apres != sommes or colonnes != 4 or remplies
                or await _violations(con) > avant_violations):
            raise SchemaError("migration 59 -> 60 : comptes changes, documents perdus, "
                              "colonnes absentes ou deja remplies, ou cle etrangere violee")
        await con.execute("PRAGMA user_version = 60")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


_VOISINES_V61 = ("threads", "messages", "agents", "sessions", "documents_travail", "blocs",
                 "blocs_remarques")


async def _migrate_60_61(con) -> None:
    """`blocs_remarques` rebuilt (`travail.SQL_V61`): nullable `bloc_id` (global
    remark) and mandatory `document_id`, taken from the block, in ONE
    transaction. SQLite does not remove a NOT NULL through ALTER; nothing
    references the table, the rows are taken over. Interrupted or refused, it
    leaves nothing. Safeguards before committing: neighbor tables keep their
    counts, remarks keep their number, the sum of their ids and the sum of
    their blocks, none has lost its block or that block's document, `bloc_id`
    is nullable, `document_id` is mandatory and filled, both indexes are there,
    no more temporary table, no additional foreign key violation.
    """
    avant_violations = await _violations(con)
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V61}
        lignes = await _un(con, "SELECT count(*) FROM blocs_remarques")
        somme_id = await _un(con, "SELECT coalesce(sum(id), 0) FROM blocs_remarques")
        somme_bloc = await _un(con, "SELECT coalesce(sum(bloc_id), 0) FROM blocs_remarques")
        for stmt in decks.SQL_V61:
            await con.execute(stmt)
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V61}
        somme_id_apres = await _un(con, "SELECT coalesce(sum(id), 0) FROM blocs_remarques")
        somme_bloc_apres = await _un(con, "SELECT coalesce(sum(bloc_id), 0) FROM blocs_remarques")
        sans_bloc = await _un(con, "SELECT count(*) FROM blocs_remarques WHERE bloc_id IS NULL")
        sans_document = await _un(
            con, "SELECT count(*) FROM blocs_remarques WHERE document_id IS NULL")
        decroches = await _un(
            con, "SELECT count(*) FROM blocs_remarques r JOIN blocs b ON b.id = r.bloc_id "
                 "WHERE r.document_id != b.document_id OR r.thread_id != b.thread_id")
        rattaches = await _un(
            con, "SELECT count(*) FROM blocs_remarques r JOIN blocs b ON b.id = r.bloc_id")
        bloc_notnull = await _un(
            con, 'SELECT "notnull" FROM pragma_table_info(\'blocs_remarques\') '
                 "WHERE name = 'bloc_id'")
        doc_notnull = await _un(
            con, 'SELECT "notnull" FROM pragma_table_info(\'blocs_remarques\') '
                 "WHERE name = 'document_id'")
        index_bloc = await _un(
            con, "SELECT count(*) FROM sqlite_schema WHERE type = 'index' "
                 "AND name = 'ix_blocs_remarques_bloc'")
        index_doc = await _un(
            con, "SELECT count(*) FROM sqlite_schema WHERE type = 'index' "
                 "AND name = 'ix_blocs_remarques_document'")
        reste = await _un(con, "SELECT count(*) FROM sqlite_schema "
                               "WHERE name = 'blocs_remarques_v61'")
        if (apres != avant or somme_id_apres != somme_id or somme_bloc_apres != somme_bloc
                or sans_bloc or sans_document or decroches or rattaches != lignes
                or bloc_notnull or doc_notnull != 1 or index_bloc != 1 or index_doc != 1
                or reste or await _violations(con) > avant_violations):
            raise SchemaError("migration 60 -> 61 : comptes changes, remarques perdues ou "
                              "decrochees, bloc encore obligatoire, document absent, index "
                              "absent, reste de la table temporaire, ou cle etrangere violee")
        await con.execute("PRAGMA user_version = 61")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


_FIGES_V62 = ("threads", "messages", "agents", "sessions", "pieces", "breadcrumbs", "documents")


async def _migrate_61_62(con) -> None:
    """A Markdown document becomes a `lire` working document of one text block.
    `documents` stays, with `travail_id`. The `regard_doc` become global
    remarks. One transaction: interrupted or refused, it leaves nothing.
    `blocs` is rebuilt (the content CHECK): foreign keys disabled outside a
    transaction, SQLite requires it. `event_data`, attachments and the delivery
    trail do not move.
    """
    from ..domain import decks as dtr
    avant_fk = await _fk_liste(con)
    await con.execute("PRAGMA foreign_keys = OFF")
    try:
        await con.execute("BEGIN IMMEDIATE")
        try:
            avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _FIGES_V62}
            somme_docs = await _un(con, "SELECT coalesce(sum(id), 0) FROM documents")
            somme_contenu = await _un(con, "SELECT coalesce(sum(length(content)), 0) FROM documents")
            n_docs = avant["documents"]
            max_travail = await _un(con, "SELECT coalesce(max(id), 0) FROM documents_travail")
            n_travail = await _un(con, "SELECT count(*) FROM documents_travail")
            somme_travail = await _un(con, "SELECT coalesce(sum(id), 0) FROM documents_travail")
            max_bloc = await _un(con, "SELECT coalesce(max(id), 0) FROM blocs")
            n_blocs = await _un(con, "SELECT count(*) FROM blocs")
            somme_blocs = await _un(con, "SELECT coalesce(sum(id), 0) FROM blocs")
            somme_pieces_bloc = await _un(con, "SELECT coalesce(sum(piece_id), 0) FROM blocs")
            somme_texte = await _un(con, "SELECT coalesce(sum(length(contenu)), 0) FROM blocs")
            n_versions = await _un(con, "SELECT count(*) FROM blocs_versions")
            max_rem = await _un(con, "SELECT coalesce(max(id), 0) FROM blocs_remarques")
            n_rem = await _un(con, "SELECT count(*) FROM blocs_remarques")
            somme_rem = await _un(con, "SELECT coalesce(sum(id), 0) FROM blocs_remarques")
            somme_rem_bloc = await _un(con, "SELECT coalesce(sum(bloc_id), 0) FROM blocs_remarques")
            somme_pieces = await _un(con, "SELECT coalesce(sum(id), 0) FROM pieces")
            n_evt = await _un(con, "SELECT count(*) FROM messages WHERE event = 'document'")
            somme_evt = await _un(
                con, "SELECT coalesce(sum(length(event_data)), 0) FROM messages "
                     "WHERE event = 'document'")
            n_regard = await _un(
                con, "SELECT count(*) FROM messages "
                     "WHERE regard_doc IS NOT NULL AND deleted_at IS NULL")
            orphelins = await _un(
                con, "SELECT count(*) FROM messages m LEFT JOIN documents d ON d.id = m.regard_doc "
                     "WHERE m.regard_doc IS NOT NULL AND m.deleted_at IS NULL AND d.id IS NULL")
            fils = await _un(
                con, "SELECT count(*) FROM messages m JOIN documents d ON d.id = m.regard_doc "
                     "WHERE m.deleted_at IS NULL AND m.thread_id != d.thread_id")
            illisibles = await _un(
                con, "SELECT count(*) FROM messages WHERE regard_doc IS NOT NULL "
                     "AND deleted_at IS NULL AND (author_agent IS NULL "
                     "OR length(content) < 1 OR length(content) > ?)", (dtr.REMARK_MAX,))
            trop_longs = await _un(
                con, "SELECT count(*) FROM documents WHERE length(content) > ?", (dtr.CONTENT_MAX,))
            if orphelins or fils or illisibles or trop_longs:
                raise SchemaError(
                    "migration 61 -> 62 : regard_doc orphelin, d'un autre fil, trop long "
                    "ou sans auteur, ou document au-dela du plafond d'un bloc")
            for stmt in (*decks.SQL_V62, *decks.SQL_V62_BLOCKS):
                await con.execute(stmt)
            repris = await decks.resume_markdown(con)
            await decks.resume_doc_view(con)
            apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _FIGES_V62}
            decroches = await _un(
                con, "SELECT count(*) FROM documents d JOIN documents_travail t "
                     "ON t.id = d.travail_id WHERE t.nature != 'lire' OR t.thread_id != d.thread_id "
                     "OR t.title != d.title OR t.owner_agent != d.created_by "
                     "OR t.created_at != d.created_at "
                     "OR NOT (t.created_session IS d.created_session) "
                     "OR NOT (t.archive_le IS d.archive_le) OR NOT (t.archive_par IS d.archive_par)")
            sans_lien = await _un(con, "SELECT count(*) FROM documents WHERE travail_id IS NULL")
            contenus = await _un(
                con, "SELECT count(*) FROM documents d JOIN blocs b "
                     "ON b.document_id = d.travail_id AND b.type = 'texte' AND b.position = 1 "
                     "WHERE b.contenu != d.content")
            pas_un_bloc = await _un(
                con, "SELECT count(*) FROM documents d WHERE "
                     "(SELECT count(*) FROM blocs b WHERE b.document_id = d.travail_id) != 1")
            anciens_travail = await _un(
                con, "SELECT count(*) FROM documents_travail WHERE id <= ? AND nature != 'trancher'",
                (max_travail,))
            n_lire = await _un(
                con, "SELECT count(*) FROM documents_travail WHERE nature = 'lire'")
            vieux_blocs = await _un(
                con, "SELECT count(*) FROM blocs WHERE id <= ?", (max_bloc,))
            somme_vieux = await _un(
                con, "SELECT coalesce(sum(id), 0) FROM blocs WHERE id <= ?", (max_bloc,))
            pieces_vieux = await _un(
                con, "SELECT coalesce(sum(piece_id), 0) FROM blocs WHERE id <= ?", (max_bloc,))
            texte_vieux = await _un(
                con, "SELECT coalesce(sum(length(contenu)), 0) FROM blocs WHERE id <= ?", (max_bloc,))
            texte_neuf = await _un(
                con, "SELECT coalesce(sum(length(contenu)), 0) FROM blocs WHERE id > ?", (max_bloc,))
            versions_vieilles = await _un(
                con, "SELECT count(*) FROM blocs_versions WHERE bloc_id <= ?", (max_bloc,))
            versions_neuves = await _un(
                con, "SELECT count(*) FROM blocs_versions WHERE bloc_id > ?", (max_bloc,))
            rem_vieilles = (
                await _un(con, "SELECT count(*) FROM blocs_remarques WHERE id <= ?", (max_rem,)),
                await _un(con, "SELECT coalesce(sum(id), 0) FROM blocs_remarques WHERE id <= ?",
                          (max_rem,)),
                await _un(con, "SELECT coalesce(sum(bloc_id), 0) FROM blocs_remarques WHERE id <= ?",
                          (max_rem,)),
            )
            globales = await _un(
                con, "SELECT count(*) FROM blocs_remarques WHERE bloc_id IS NULL AND id > ?",
                (max_rem,))
            remarques_manquantes = await _un(
                con, "SELECT count(*) FROM messages m JOIN documents d ON d.id = m.regard_doc "
                     "WHERE m.deleted_at IS NULL AND NOT EXISTS ("
                     "SELECT 1 FROM blocs_remarques r WHERE r.bloc_id IS NULL "
                     "AND r.document_id = d.travail_id AND r.texte = m.content "
                     "AND r.par_agent = m.author_agent AND r.le = m.created_at "
                     "AND r.thread_id = m.thread_id)")
            somme_pieces_apres = await _un(con, "SELECT coalesce(sum(id), 0) FROM pieces")
            n_evt_apres = await _un(con, "SELECT count(*) FROM messages WHERE event = 'document'")
            somme_evt_apres = await _un(
                con, "SELECT coalesce(sum(length(event_data)), 0) FROM messages "
                     "WHERE event = 'document'")
            n_regard_apres = await _un(
                con, "SELECT count(*) FROM messages "
                     "WHERE regard_doc IS NOT NULL AND deleted_at IS NULL")
            somme_docs_apres = await _un(con, "SELECT coalesce(sum(id), 0) FROM documents")
            somme_contenu_apres = await _un(
                con, "SELECT coalesce(sum(length(content)), 0) FROM documents")
            somme_travail_apres = await _un(
                con, "SELECT coalesce(sum(id), 0) FROM documents_travail WHERE id <= ?",
                (max_travail,))
            n_travail_apres = await _un(
                con, "SELECT count(*) FROM documents_travail WHERE id <= ?", (max_travail,))
            sql_blocs = await _un(
                con, "SELECT sql FROM sqlite_schema WHERE type = 'table' AND name = 'blocs'")
            reste = await _un(
                con, "SELECT count(*) FROM sqlite_schema WHERE name = 'blocs_v62'")
            index_bloc = await _un(
                con, "SELECT count(*) FROM sqlite_schema WHERE type = 'index' "
                     "AND name = 'ix_blocs_document'")
            if (apres != avant or repris != n_docs or somme_docs_apres != somme_docs
                    or somme_contenu_apres != somme_contenu or sans_lien or decroches
                    or contenus or pas_un_bloc or anciens_travail or n_lire != n_docs
                    or n_travail_apres != n_travail or somme_travail_apres != somme_travail
                    or vieux_blocs != n_blocs or somme_vieux != somme_blocs
                    or pieces_vieux != somme_pieces_bloc or texte_vieux != somme_texte
                    or texte_neuf != somme_contenu or versions_vieilles != n_versions
                    or versions_neuves != n_docs or rem_vieilles != (n_rem, somme_rem, somme_rem_bloc)
                    or globales != n_regard or remarques_manquantes
                    or somme_pieces_apres != somme_pieces or n_evt_apres != n_evt
                    or somme_evt_apres != somme_evt or n_regard_apres != n_regard
                    or str(dtr.CONTENT_MAX) not in (sql_blocs or "") or reste or index_bloc != 1
                    or await _fk_liste(con) != avant_fk):
                raise SchemaError(
                    "migration 61 -> 62 : comptes changes, contenu perdu, lien manquant, "
                    "remarque decrochee, plafond absent, reste de table temporaire, "
                    "ou foreign_key_check different")
            await con.execute("PRAGMA user_version = 62")
        except BaseException:
            await con.execute("ROLLBACK")
            raise
        else:
            await con.execute("COMMIT")
    finally:
        await con.execute("PRAGMA foreign_keys = ON")


_VOISINES_V63 = ("machines", "machine_tokens", "enrollments", "agents")


async def _migrate_62_63(con) -> None:
    """`machines.retired_at` (`machines.SQL_V63`), in ONE transaction: interrupted
    or refused, it leaves nothing. Additive: ALTER, NULL everywhere, nothing to
    take over. Safeguards before committing: neighbor tables keep their counts,
    machines keep their rows (number and sum of ids), the column is there and
    empty, no additional foreign key violation.
    """
    avant_violations = await _violations(con)
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V63}
        somme = await _un(con, "SELECT coalesce(sum(id), 0) FROM machines")
        for stmt in machines.SQL_V63:
            await con.execute(stmt)
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V63}
        somme_apres = await _un(con, "SELECT coalesce(sum(id), 0) FROM machines")
        colonne = await _un(
            con, "SELECT count(*) FROM pragma_table_info('machines') "
                 "WHERE name = 'retired_at'")
        remplies = await _un(
            con, "SELECT count(*) FROM machines WHERE retired_at IS NOT NULL")
        if (apres != avant or somme_apres != somme or colonne != 1 or remplies
                or await _violations(con) > avant_violations):
            raise SchemaError("migration 62 -> 63 : comptes changes, machines perdues, "
                              "colonne absente ou deja remplie, ou cle etrangere violee")
        await con.execute("PRAGMA user_version = 63")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


_VOISINES_V64 = ("users", "agents", "documents_travail", "blocs", "blocs_versions",
                 "blocs_remarques")


async def _migrate_63_64(con) -> None:
    """Table `lectures_travail` (`lecture_travail.SQL_V64`) and its seeding, in
    ONE transaction: interrupted or refused, it leaves nothing. Each user with
    a human row receives, for each existing working document, a marker at the
    state of the moment. Safeguards before committing: neighbor tables keep
    their counts, as many markers as (human users x documents), all at the
    migration time, no additional foreign key violation.
    """
    avant_violations = await _violations(con)
    now = clock.now()
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V64}
        humains = await _un(con, "SELECT count(DISTINCT user_id) FROM agents "
                                 "WHERE agent_type = ? AND user_id IS NOT NULL", (HUMAN_TYPE,))
        for stmt in deck_reading.SQL_V64:
            await con.execute(stmt)
        await deck_reading.prime(con, now)
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V64}
        n = await _un(con, "SELECT count(*) FROM lectures_travail")
        a_l_heure = await _un(con, "SELECT count(*) FROM lectures_travail WHERE vu_le = ?",
                              (now,))
        if (apres != avant or n != humains * avant["documents_travail"] or a_l_heure != n
                or await _violations(con) > avant_violations):
            raise SchemaError("migration 63 -> 64 : comptes changes, reperes manquants ou "
                              "en trop, ou cle etrangere violee")
        await con.execute("PRAGMA user_version = 64")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


_VOISINES_V65 = ("threads", "messages", "agents", "sessions", "pieces", "documents",
                 "documents_travail", "blocs_remarques", "lectures_travail", "breadcrumbs")
_INDEX_V65 = ("ix_blocs_document", "ix_blocs_propositions_bloc",
              "ix_blocs_propositions_document", "ux_blocs_propositions_ouverte")


async def _migrate_64_65(con) -> None:
    """`blocs_propositions`, then `blocs` and `blocs_versions` rebuilt, then
    `documents_travail.choix`, `archive_le` and `archive_par` on `pieces` and
    `messages`; all of `travail.SQL_V65`, then the headers of documents to
    decide converted into sections (`travail.convertir_entetes`), in ONE
    transaction: interrupted or refused, it leaves nothing. `blocs` is
    referenced: foreign keys disabled outside a transaction, SQLite requires
    it. Before replacing a table, its copy must equal it row by row (`EXCEPT`
    in both directions, same counts; rowid included for `blocs_versions`, whose
    largest `lectures_travail` keeps). Safeguards before committing: neighbor
    tables with the same counts, no more `section` column, `proposition_id`,
    `choix` and the archive columns present, no choice set, nothing archived,
    as many sections without status as converted headers, up-to-date CHECK of
    type and action, indexes present, proposals empty, no more temporary table,
    `foreign_key_check` identical.
    """
    avant_fk = await _fk_liste(con)
    await con.execute("PRAGMA foreign_keys = OFF")
    try:
        await con.execute("BEGIN IMMEDIATE")
        try:
            avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V65}
            rowid_max = await _un(con, "SELECT coalesce(max(rowid), 0) FROM blocs_versions")
            for stmt in (*decks.SQL_V65_PROPOSALS, *decks.SQL_V65_COPY):
                await con.execute(stmt)
            comptes = {}
            for origine, copie, cols in decks.COPIES_V65:
                liste = ", ".join(cols)
                n = await _un(con, f"SELECT count(*) FROM {origine}")
                ecarts = (
                    await _un(con, f"SELECT count(*) FROM (SELECT {liste} FROM {origine} "
                                   f"EXCEPT SELECT {liste} FROM {copie})"),
                    await _un(con, f"SELECT count(*) FROM (SELECT {liste} FROM {copie} "
                                   f"EXCEPT SELECT {liste} FROM {origine})"))
                if n != await _un(con, f"SELECT count(*) FROM {copie}") or any(ecarts):
                    raise SchemaError(f"migration 64 -> 65 : la copie de {origine} differe "
                                      "de la table d'origine")
                comptes[origine] = n
            for stmt in (*decks.SQL_V65_SWITCH, *decks.SQL_V65_CHOICE,
                         *decks.SQL_V65_ARCHIVES):
                await con.execute(stmt)
            entetes = await decks.headers_to_convert(con)
            converties = await decks.convert_headers(con, entetes)
            sections = await _un(con, "SELECT count(*) FROM blocs WHERE type = 'section' "
                                      "AND statut IS NULL")
            apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V65}
            recomptes = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in comptes}
            rowid_apres = await _un(con, "SELECT coalesce(max(rowid), 0) FROM blocs_versions")
            colonnes = {
                (t, c): await _un(con, f"SELECT count(*) FROM pragma_table_info('{t}') "
                                       "WHERE name = ?", (c,))
                for t, c in (("blocs", "section"), ("blocs_versions", "proposition_id"),
                             ("documents_travail", "choix"), ("pieces", "archive_le"),
                             ("pieces", "archive_par"), ("messages", "archive_le"),
                             ("messages", "archive_par"))}
            choix = await _un(
                con, "SELECT count(*) FROM documents_travail WHERE choix IS NOT NULL")
            archives = (await _un(con, "SELECT count(*) FROM pieces WHERE archive_le IS NOT NULL")
                        + await _un(con, "SELECT count(*) FROM messages "
                                         "WHERE archive_le IS NOT NULL"))
            sql_blocs = await _un(
                con, "SELECT sql FROM sqlite_schema WHERE type = 'table' AND name = 'blocs'")
            sql_versions = await _un(
                con, "SELECT sql FROM sqlite_schema WHERE type = 'table' "
                     "AND name = 'blocs_versions'")
            index = await _un(
                con, f"SELECT count(*) FROM sqlite_schema WHERE type = 'index' "
                     f"AND name IN ({', '.join('?' * len(_INDEX_V65))})", _INDEX_V65)
            propositions = await _un(con, "SELECT count(*) FROM blocs_propositions")
            reste = await _un(
                con, "SELECT count(*) FROM sqlite_schema "
                     "WHERE name IN ('blocs_v65', 'blocs_versions_v65')")
            if (apres != avant or recomptes != comptes or rowid_apres != rowid_max
                    or colonnes != {("blocs", "section"): 0,
                                    ("blocs_versions", "proposition_id"): 1,
                                    ("documents_travail", "choix"): 1,
                                    ("pieces", "archive_le"): 1, ("pieces", "archive_par"): 1,
                                    ("messages", "archive_le"): 1,
                                    ("messages", "archive_par"): 1}
                    or choix or archives or converties != len(entetes) or sections != converties
                    or "'section'" not in (sql_blocs or "")
                    or "'restauration'" not in (sql_versions or "")
                    or index != len(_INDEX_V65) or propositions or reste
                    or await _fk_liste(con) != avant_fk):
                raise SchemaError(
                    "migration 64 -> 65 : comptes changes, rowid des versions deplaces, "
                    "colonne en trop ou absente, choix poses, pieces ou messages deja "
                    "archives, en-tetes mal convertis, "
                    "CHECK pas a jour, index "
                    "absent, propositions non vides, reste de table temporaire, ou "
                    "foreign_key_check different")
            await con.execute("PRAGMA user_version = 65")
        except BaseException:
            await con.execute("ROLLBACK")
            raise
        else:
            await con.execute("COMMIT")
    finally:
        await con.execute("PRAGMA foreign_keys = ON")


_VOISINES_V66 = ("threads", "messages", "agents", "sessions", "documents_travail", "blocs",
                 "blocs_versions", "blocs_remarques")


async def _migrate_65_66(con) -> None:
    """`ancre` and `ancre_version` on `blocs_remarques` (`travail.SQL_V66`), in
    ONE transaction: interrupted or refused, it leaves nothing. Additive:
    ALTER, NULL everywhere, nothing to take over. Safeguards before committing:
    neighbor tables keep their counts, remarks keep their rows (number and sum
    of ids), the two columns are there and empty, no additional foreign key
    violation.
    """
    avant_violations = await _violations(con)
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V66}
        somme = await _un(con, "SELECT coalesce(sum(id), 0) FROM blocs_remarques")
        for stmt in decks.SQL_V66:
            await con.execute(stmt)
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V66}
        somme_apres = await _un(con, "SELECT coalesce(sum(id), 0) FROM blocs_remarques")
        colonnes = await _un(
            con, "SELECT count(*) FROM pragma_table_info('blocs_remarques') "
                 "WHERE name IN ('ancre', 'ancre_version')")
        remplies = await _un(
            con, "SELECT count(*) FROM blocs_remarques "
                 "WHERE ancre IS NOT NULL OR ancre_version IS NOT NULL")
        if (apres != avant or somme_apres != somme or colonnes != 2 or remplies
                or await _violations(con) > avant_violations):
            raise SchemaError("migration 65 -> 66 : comptes changes, remarques perdues, "
                              "colonnes absentes ou deja remplies, ou cle etrangere violee")
        await con.execute("PRAGMA user_version = 66")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


_VOISINES_V67 = ("threads", "messages", "users", "agents", "sessions", "pieces", "documents",
                 "documents_travail", "blocs", "blocs_remarques")
# The neighbors of the `blocs` rebuild (v68): counts must stay the same on both
# sides.
_VOISINES_V68 = ("documents_travail", "pieces", "blocs", "blocs_versions",
                 "blocs_propositions", "blocs_remarques", "lectures_travail")
_INDEX_V68 = ("ix_blocs_document",)


async def _migrate_67_68(con) -> None:
    """Table `blocs` rebuilt identically (`travail.SQL_V68`), only the type CHECK
    changes: a section may carry an attachment (and its caption). In ONE
    transaction: interrupted or refused, it leaves nothing. `blocs` is
    referenced: foreign keys disabled outside a transaction, SQLite requires
    it. Before replacing the table, its copy must equal it row by row (`EXCEPT`
    in both directions, same counts). Safeguards before committing: neighbor
    tables with the same counts, the new CHECK in the table's sql, index
    present, no more temporary table, `foreign_key_check` identical.
    """
    avant_fk = await _fk_liste(con)
    await con.execute("PRAGMA foreign_keys = OFF")
    try:
        await con.execute("BEGIN IMMEDIATE")
        try:
            avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V68}
            for stmt in decks.SQL_V68_COPY:
                await con.execute(stmt)
            comptes = {}
            for origine, copie, cols in decks.COPIES_V68:
                liste = ", ".join(cols)
                n = await _un(con, f"SELECT count(*) FROM {origine}")
                ecarts = (
                    await _un(con, f"SELECT count(*) FROM (SELECT {liste} FROM {origine} "
                                   f"EXCEPT SELECT {liste} FROM {copie})"),
                    await _un(con, f"SELECT count(*) FROM (SELECT {liste} FROM {copie} "
                                   f"EXCEPT SELECT {liste} FROM {origine})"))
                if n != await _un(con, f"SELECT count(*) FROM {copie}") or any(ecarts):
                    raise SchemaError(f"migration 67 -> 68 : la copie de {origine} differe "
                                      "de la table d'origine")
                comptes[origine] = n
            for stmt in decks.SQL_V68_SWITCH:
                await con.execute(stmt)
            apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V68}
            recomptes = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in comptes}
            sql_blocs = await _un(
                con, "SELECT sql FROM sqlite_schema WHERE type = 'table' AND name = 'blocs'")
            index = await _un(
                con, f"SELECT count(*) FROM sqlite_schema WHERE type = 'index' "
                     f"AND name IN ({', '.join('?' * len(_INDEX_V68))})", _INDEX_V68)
            reste = await _un(
                con, "SELECT count(*) FROM sqlite_schema WHERE name = 'blocs_v68'")
            if (apres != avant or recomptes != comptes
                    or "(legende IS NULL OR piece_id IS NOT NULL)" not in (sql_blocs or "")
                    or index != len(_INDEX_V68) or reste
                    or await _fk_liste(con) != avant_fk):
                raise SchemaError(
                    "migration 67 -> 68 : comptes changes, copie differente de la table "
                    "d'origine, CHECK pas a jour, index absent, reste de table temporaire, "
                    "ou foreign_key_check different")
            await con.execute("PRAGMA user_version = 68")
        except BaseException:
            await con.execute("ROLLBACK")
            raise
        else:
            await con.execute("COMMIT")
    finally:
        await con.execute("PRAGMA foreign_keys = ON")
# The columns v67 adds, (table, column), all NULL on arrival.
COLONNES_V67 = (("messages", "affichage"), ("users", "affichage"), ("agents", "affichage"),
                ("blocs_remarques", "resolue_le"), ("blocs_remarques", "resolue_par"))


async def _migrate_66_67(con) -> None:
    """`affichage` on `messages`, `users` and `agents` (`affichage.SQL_V67`);
    "Resolved": `resolue_le` and `resolue_par` on `blocs_remarques`
    (`travail.SQL_V67`). In ONE transaction: interrupted or refused, it leaves
    nothing. Additive: ALTER, NULL everywhere, nothing to take over. Safeguards
    before committing: neighbor tables keep their counts, messages and remarks
    their rows (number and sum of ids), the five columns are there and empty,
    no additional foreign key violation.
    """
    avant_violations = await _violations(con)
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V67}
        somme = [await _un(con, f"SELECT coalesce(sum(id), 0) FROM {t}")
                 for t in ("messages", "blocs_remarques")]
        for stmt in (*display.SQL_V67, *decks.SQL_V67):
            await con.execute(stmt)
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V67}
        somme_apres = [await _un(con, f"SELECT coalesce(sum(id), 0) FROM {t}")
                       for t in ("messages", "blocs_remarques")]
        colonnes = 0
        remplies = 0
        for table, col in COLONNES_V67:
            colonnes += await _un(
                con, f"SELECT count(*) FROM pragma_table_info('{table}') WHERE name = '{col}'")
            remplies += await _un(
                con, f"SELECT count(*) FROM {table} WHERE {col} IS NOT NULL")
        if (apres != avant or somme_apres != somme or colonnes != len(COLONNES_V67)
                or remplies or await _violations(con) > avant_violations):
            raise SchemaError("migration 66 -> 67 : comptes changes, messages ou remarques "
                              "perdus, colonnes absentes ou deja remplies, ou cle etrangere "
                              "violee")
        await con.execute("PRAGMA user_version = 67")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


async def _migrate_68_69(con) -> None:
    """(68 is that of `blocs`.) `messages` rebuilt for the events `bloc_statut`
    and `bloc_remarque` (`messages.reconstruire_messages`, pattern of 57 ->
    58), in ONE transaction: interrupted or refused, it leaves nothing. Foreign
    keys disabled OUTSIDE a transaction, checked before committing. Safeguards:
    identical counts of `messages` and neighbor tables (number and sum of ids),
    the CHECK of `event` carries both events, no additional foreign key
    violation.
    """
    avant_violations = await _violations(con)
    await con.execute("PRAGMA foreign_keys = OFF")
    try:
        await con.execute("BEGIN IMMEDIATE")
        try:
            avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V67}
            somme = await _un(con, "SELECT coalesce(sum(id), 0) FROM messages")
            await messages.rebuild_messages(con)
            apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V67}
            somme_apres = await _un(con, "SELECT coalesce(sum(id), 0) FROM messages")
            sql = await _un(con, "SELECT sql FROM sqlite_schema WHERE type = 'table' "
                                 "AND name = 'messages'")
            check = messages.check_events_of(sql) or ()
            if (apres != avant or somme_apres != somme
                    or "bloc_statut" not in check or "bloc_remarque" not in check):
                ecarts = sorted(k for k in avant if avant[k] != apres.get(k))
                raise SchemaError(f"migration 68 -> 69 : comptes changes ({', '.join(ecarts)}), "
                                  "messages perdus ou evenements absents du CHECK")
            apres_violations = await _violations(con)
            if apres_violations > avant_violations:
                raise SchemaError(
                    f"migration 68 -> 69 : {apres_violations - avant_violations} violation(s) "
                    "de cle etrangere apres la reconstruction")
            await con.execute("PRAGMA user_version = 69")
        except BaseException:
            await con.execute("ROLLBACK")
            raise
        else:
            await con.execute("COMMIT")
    finally:
        await con.execute("PRAGMA foreign_keys = ON")


async def _migrate_69_70(con) -> None:
    """`messages` rebuilt for the event `document_remarque`
    (`messages.reconstruire_messages`, pattern of 57 -> 58), in ONE
    transaction: interrupted or refused, it leaves nothing. Foreign keys
    disabled OUTSIDE a transaction, checked before committing. Safeguards:
    identical counts of `messages` and neighbor tables (number and sum of ids),
    the CHECK of `event` carries the event, no additional foreign key
    violation.
    """
    avant_violations = await _violations(con)
    await con.execute("PRAGMA foreign_keys = OFF")
    try:
        await con.execute("BEGIN IMMEDIATE")
        try:
            avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V67}
            somme = await _un(con, "SELECT coalesce(sum(id), 0) FROM messages")
            await messages.rebuild_messages(con)
            apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V67}
            somme_apres = await _un(con, "SELECT coalesce(sum(id), 0) FROM messages")
            sql = await _un(con, "SELECT sql FROM sqlite_schema WHERE type = 'table' "
                                 "AND name = 'messages'")
            check = messages.check_events_of(sql) or ()
            if (apres != avant or somme_apres != somme
                    or "document_remarque" not in check):
                ecarts = sorted(k for k in avant if avant[k] != apres.get(k))
                raise SchemaError(f"migration 69 -> 70 : comptes changes ({', '.join(ecarts)}), "
                                  "messages perdus ou evenement absent du CHECK")
            apres_violations = await _violations(con)
            if apres_violations > avant_violations:
                raise SchemaError(
                    f"migration 69 -> 70 : {apres_violations - avant_violations} violation(s) "
                    "de cle etrangere apres la reconstruction")
            await con.execute("PRAGMA user_version = 70")
        except BaseException:
            await con.execute("ROLLBACK")
            raise
        else:
            await con.execute("COMMIT")
    finally:
        await con.execute("PRAGMA foreign_keys = ON")


async def _migrate_70_71(con) -> None:
    """Session activity and tokens (`activite.SQL_V71`). In ONE transaction:
    interrupted or refused, it leaves nothing. Additive: ALTER, NULL
    everywhere, one new empty table. Safeguards before committing: neighbor
    tables keep their counts, sessions their rows (number and sum of ids), the
    ten columns are there and empty, the per-minute table is there and empty,
    no additional foreign key violation.
    """
    avant_violations = await _violations(con)
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V67}
        somme = await _un(con, "SELECT coalesce(sum(id), 0) FROM sessions")
        for stmt in activity.SQL_V71:
            await con.execute(stmt)
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V67}
        somme_apres = await _un(con, "SELECT coalesce(sum(id), 0) FROM sessions")
        colonnes = remplies = 0
        for col in activity.COLUMNS_V71:
            colonnes += await _un(
                con, f"SELECT count(*) FROM pragma_table_info('sessions') WHERE name = '{col}'")
            remplies += await _un(con, f"SELECT count(*) FROM sessions WHERE {col} IS NOT NULL")
        minutes = await _un(con, "SELECT count(*) FROM activite_minutes")
        if (apres != avant or somme_apres != somme or colonnes != len(activity.COLUMNS_V71)
                or remplies or minutes or await _violations(con) > avant_violations):
            raise SchemaError("migration 70 -> 71 : comptes changes, sessions perdues, colonnes "
                              "absentes ou deja remplies, table par minute non vide, ou cle "
                              "etrangere violee")
        await con.execute("PRAGMA user_version = 71")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


# The neighbors of the `pieces` rebuild (v72): counts must stay the same on
# both sides.
_VOISINES_V72 = ("threads", "messages", "agents", "sessions", "pieces", "documents",
                 "documents_travail", "blocs", "blocs_versions")


async def _migrate_71_72(con) -> None:
    """Table `pieces` rebuilt identically (`pieces.SQL_V72`), only the type CHECK
    changes: it admits the generic file `application/octet-stream`. In ONE
    transaction: interrupted or refused, it leaves nothing. `pieces` is
    referenced (`blocs`, `blocs_versions`): foreign keys disabled outside a
    transaction, SQLite requires it. Before replacing the table, its copy must
    equal it row by row (`EXCEPT` in both directions, same counts). Safeguards
    before committing: neighbor tables with the same counts, the generic type
    in the table's sql, index present, no more temporary table,
    `foreign_key_check` identical.
    """
    avant_fk = await _fk_liste(con)
    await con.execute("PRAGMA foreign_keys = OFF")
    try:
        await con.execute("BEGIN IMMEDIATE")
        try:
            avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V72}
            for stmt in attachments.SQL_V72_COPY:
                await con.execute(stmt)
            liste = ", ".join(attachments.COLS_V72)
            n = await _un(con, "SELECT count(*) FROM pieces")
            ecarts = (
                await _un(con, f"SELECT count(*) FROM (SELECT {liste} FROM pieces "
                               f"EXCEPT SELECT {liste} FROM pieces_v72)"),
                await _un(con, f"SELECT count(*) FROM (SELECT {liste} FROM pieces_v72 "
                               f"EXCEPT SELECT {liste} FROM pieces)"))
            if n != await _un(con, "SELECT count(*) FROM pieces_v72") or any(ecarts):
                raise SchemaError("migration 71 -> 72 : la copie de pieces differe de la "
                                  "table d'origine")
            for stmt in attachments.SQL_V72_SWITCH:
                await con.execute(stmt)
            apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V72}
            sql_pieces = await _un(
                con, "SELECT sql FROM sqlite_schema WHERE type = 'table' AND name = 'pieces'")
            index = await _un(
                con, "SELECT count(*) FROM sqlite_schema WHERE type = 'index' "
                     "AND name = 'ix_pieces_fil' AND tbl_name = 'pieces'")
            reste = await _un(
                con, "SELECT count(*) FROM sqlite_schema WHERE name = 'pieces_v72'")
            if (apres != avant
                    or "'application/octet-stream'" not in (sql_pieces or "")
                    or index != 1 or reste
                    or await _fk_liste(con) != avant_fk):
                raise SchemaError(
                    "migration 71 -> 72 : comptes changes, generique absent du CHECK, index "
                    "absent, reste de table temporaire, ou foreign_key_check different")
            await con.execute("PRAGMA user_version = 72")
        except BaseException:
            await con.execute("ROLLBACK")
            raise
        else:
            await con.execute("COMMIT")
    finally:
        await con.execute("PRAGMA foreign_keys = ON")


# The neighbors of v73: counts must stay the same on both sides (`breadcrumbs`
# is rebuilt, compared separately row by row).
_VOISINES_V73 = ("threads", "messages", "agents", "sessions", "users", "thread_participants")


async def _migrate_72_73(con) -> None:
    """Table `reactions` (empty, `reactions.SQL_V73`) and `breadcrumbs` rebuilt
    identically, only the kind CHECK changes: it admits `reaction`
    (`delivery.SQL_V73`, pattern of 43 -> 44). Nothing references
    `breadcrumbs`: foreign keys stay active. In ONE transaction: interrupted or
    refused, it leaves nothing. Before replacing the table, its copy must equal
    it row by row (`EXCEPT` in both directions, same counts). Safeguards before
    committing: neighbor tables with the same counts, AUTOINCREMENT counter
    restored (an already served id is not reused), `reaction` in the CHECK, the
    three indexes of `breadcrumbs` and that of `reactions` present, `reactions`
    empty, no more temporary table, `foreign_key_check` identical.
    """
    avant_fk = await _fk_liste(con)
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V73}
        seq = await _un(con, "SELECT seq FROM sqlite_sequence WHERE name = 'breadcrumbs'")
        copie, bascule = delivery.SQL_V73[:2], delivery.SQL_V73[2:]
        for stmt in copie:
            await con.execute(stmt)
        liste = ", ".join(delivery.BREADCRUMBS_COLS)
        n = await _un(con, "SELECT count(*) FROM breadcrumbs")
        ecarts = (
            await _un(con, f"SELECT count(*) FROM (SELECT {liste} FROM breadcrumbs "
                           f"EXCEPT SELECT {liste} FROM breadcrumbs_neuve)"),
            await _un(con, f"SELECT count(*) FROM (SELECT {liste} FROM breadcrumbs_neuve "
                           f"EXCEPT SELECT {liste} FROM breadcrumbs)"))
        if n != await _un(con, "SELECT count(*) FROM breadcrumbs_neuve") or any(ecarts):
            raise SchemaError("migration 72 -> 73 : la copie de breadcrumbs differe de la "
                              "table d'origine")
        for stmt in bascule:
            await con.execute(stmt)
        if seq is not None:
            await con.execute("DELETE FROM sqlite_sequence WHERE name = 'breadcrumbs'")
            await con.execute("INSERT INTO sqlite_sequence (name, seq) VALUES ('breadcrumbs', ?)",
                              (seq,))
        for stmt in reactions.SQL_V73:
            await con.execute(stmt)
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V73}
        sql_b = await _un(
            con, "SELECT sql FROM sqlite_schema WHERE type = 'table' AND name = 'breadcrumbs'")
        index = await _un(
            con, "SELECT count(*) FROM sqlite_schema WHERE type = 'index' AND name IN "
                 "('ix_breadcrumbs_dest', 'ix_breadcrumbs_time', 'ix_breadcrumbs_session', "
                 "'ix_reactions_fil')")
        seq_apres = await _un(con, "SELECT seq FROM sqlite_sequence WHERE name = 'breadcrumbs'")
        reste = await _un(
            con, "SELECT count(*) FROM sqlite_schema WHERE name = 'breadcrumbs_neuve'")
        if (apres != avant or await _un(con, "SELECT count(*) FROM breadcrumbs") != n
                or (seq is not None and seq_apres != seq)
                or "'reaction'" not in (sql_b or "") or index != 4 or reste
                or await _un(con, "SELECT count(*) FROM reactions")
                or await _fk_liste(con) != avant_fk):
            raise SchemaError(
                "migration 72 -> 73 : comptes changes, compteur recule, reaction absente du "
                "CHECK, index absent, reactions non vide, reste de table temporaire, ou "
                "foreign_key_check different")
        await con.execute("PRAGMA user_version = 73")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


# The neighbors of v74: same counts on both sides (`reactions` is rebuilt,
# compared separately row by row).
_VOISINES_V74 = ("threads", "messages", "agents", "sessions", "users", "breadcrumbs")


async def _migrate_73_74(con) -> None:
    """`reactions` rebuilt (`reactions.SQL_V74`): `user_id` optional, `session_id`
    added, one or the other; all reactions taken over identically. Nothing
    references `reactions`: foreign keys stay active. In ONE transaction:
    interrupted or refused, it leaves nothing. Before replacing the table, its
    copy must equal it row by row (`EXCEPT` in both directions, same counts).
    Safeguards before committing: neighbor tables with the same counts,
    `session_id` and the CHECK in the table, its index present, no more
    temporary table, `foreign_key_check` identical.
    """
    avant_fk = await _fk_liste(con)
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V74}
        copie, bascule = reactions.SQL_V74[:2], reactions.SQL_V74[2:]
        for stmt in copie:
            await con.execute(stmt)
        liste = ", ".join(reactions.COLS_V73)
        n = await _un(con, "SELECT count(*) FROM reactions")
        ecarts = (
            await _un(con, f"SELECT count(*) FROM (SELECT {liste} FROM reactions "
                           f"EXCEPT SELECT {liste} FROM reactions_neuve)"),
            await _un(con, f"SELECT count(*) FROM (SELECT {liste} FROM reactions_neuve "
                           f"EXCEPT SELECT {liste} FROM reactions)"))
        if n != await _un(con, "SELECT count(*) FROM reactions_neuve") or any(ecarts):
            raise SchemaError("migration 73 -> 74 : la copie de reactions differe de la "
                              "table d'origine")
        for stmt in bascule:
            await con.execute(stmt)
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V74}
        sql_r = await _un(
            con, "SELECT sql FROM sqlite_schema WHERE type = 'table' AND name = 'reactions'")
        index = await _un(
            con, "SELECT count(*) FROM sqlite_schema WHERE type = 'index' "
                 "AND name = 'ix_reactions_fil'")
        reste = await _un(
            con, "SELECT count(*) FROM sqlite_schema WHERE name = 'reactions_neuve'")
        if (apres != avant or await _un(con, "SELECT count(*) FROM reactions") != n
                or "session_id" not in (sql_r or "")
                or "(user_id IS NULL) <> (session_id IS NULL)" not in (sql_r or "")
                or index != 1 or reste
                or await _un(con, "SELECT count(*) FROM reactions WHERE session_id IS NOT NULL")
                or await _fk_liste(con) != avant_fk):
            raise SchemaError(
                "migration 73 -> 74 : comptes changes, session_id ou CHECK absent, index "
                "absent, reste de table temporaire, ou foreign_key_check different")
        await con.execute("PRAGMA user_version = 74")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


# The neighbors of v75: same counts on both sides.
_VOISINES_V75 = ("threads", "thread_participants", "messages", "agents", "sessions", "users")


async def _migrate_74_75(con) -> None:
    """Column `threads.acces` in ONE transaction: interrupted, it leaves nothing.
    Counts do not move, and all existing threads stay on `invitation` (the
    column default): none becomes free. Safeguards before committing: same
    counts in neighbor tables, no `libre` thread.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V75}
        for stmt in threads.SQL_V75:
            await con.execute(stmt)
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V75}
        libres = await _un(con, "SELECT count(*) FROM threads WHERE acces <> 'invitation'")
        if apres != avant or libres:
            raise SchemaError("migration 74 -> 75 : comptes changes ou fils libres")
        await con.execute("PRAGMA user_version = 75")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


# The neighbors of v76: same counts on both sides.
_VOISINES_V76 = ("sessions", "machines", "agents", "threads", "messages")


async def _migrate_75_76(con) -> None:
    """Table `accueils_servis` in ONE transaction: interrupted, it leaves nothing.
    Safeguards before committing: same counts in neighbor tables, table present
    and empty.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V76}
        for stmt in served_welcomes.SQL_V76:
            await con.execute(stmt)
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V76}
        if apres != avant or await _un(con, "SELECT count(*) FROM accueils_servis"):
            raise SchemaError("migration 75 -> 76 : comptes changes ou accueils_servis non vide")
        await con.execute("PRAGMA user_version = 76")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


# The neighbors of v77: same counts on both sides.
_VOISINES_V77 = ("sessions", "agents", "threads", "thread_participants", "messages")
_ETATS_GARDES_V77 = ("relance", "parallele")


async def _migrate_76_77(con) -> None:
    """The sessions still in `question` (the relaunch question has disappeared)
    become `sans_objet`, in ONE transaction: interrupted, it leaves nothing.
    Safeguards before committing: same counts in neighbor tables, no more
    `question`, `relance` and `parallele` intact.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V77}
        gardes = {e: await _un(con, "SELECT count(*) FROM sessions WHERE relaunch_state = ?", (e,))
                  for e in _ETATS_GARDES_V77}
        await con.execute("UPDATE sessions SET relaunch_state = 'sans_objet' "
                          "WHERE relaunch_state = 'question'")
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V77}
        restes = await _un(con, "SELECT count(*) FROM sessions WHERE relaunch_state = 'question'")
        gardes_apres = {e: await _un(con, "SELECT count(*) FROM sessions WHERE relaunch_state = ?",
                                     (e,)) for e in _ETATS_GARDES_V77}
        if apres != avant or restes or gardes_apres != gardes:
            raise SchemaError("migration 76 -> 77 : comptes changes, `question` restante ou "
                              "`relance`/`parallele` touchees")
        await con.execute("PRAGMA user_version = 77")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


# The neighbors of v78: same counts on both sides.
_VOISINES_V78 = ("users", "machines", "agents", "sessions", "threads", "messages")
_LIGNES_V78 = ("SELECT owner_user_id, repo, slot, set_by, set_at FROM repo_colors "
               "ORDER BY owner_user_id, repo")


async def _migrate_77_78(con) -> None:
    """Column `repo_colors.couleur` in ONE transaction: interrupted, it leaves
    nothing. Safeguards before committing: same counts in neighbor tables, the
    same rows of `repo_colors` (owner, repository, box, signature) and no color
    set.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V78}
        cases = [tuple(r) for r in await (await con.execute(_LIGNES_V78)).fetchall()]
        for stmt in REPO_COLORS_SQL_V78:
            await con.execute(stmt)
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V78}
        cases_apres = [tuple(r) for r in await (await con.execute(_LIGNES_V78)).fetchall()]
        posees = await _un(con, "SELECT count(*) FROM repo_colors WHERE couleur IS NOT NULL")
        if apres != avant or cases_apres != cases or posees:
            raise SchemaError("migration 77 -> 78 : comptes ou cases changes, ou couleur posee")
        await con.execute("PRAGMA user_version = 78")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


async def _migrate_78_79(con) -> None:
    """`messages` rebuilt for the event `effort`
    (`messages.reconstruire_messages`, pattern of 69 -> 70), in ONE
    transaction: interrupted or refused, it leaves nothing. Foreign keys
    disabled OUTSIDE a transaction, checked before committing. Safeguards:
    identical counts of `messages` and neighbor tables (number and sum of ids),
    the CHECK of `event` carries the event, no additional foreign key
    violation.
    """
    avant_violations = await _violations(con)
    await con.execute("PRAGMA foreign_keys = OFF")
    try:
        await con.execute("BEGIN IMMEDIATE")
        try:
            avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V67}
            somme = await _un(con, "SELECT coalesce(sum(id), 0) FROM messages")
            await messages.rebuild_messages(con)
            apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V67}
            somme_apres = await _un(con, "SELECT coalesce(sum(id), 0) FROM messages")
            sql = await _un(con, "SELECT sql FROM sqlite_schema WHERE type = 'table' "
                                 "AND name = 'messages'")
            check = messages.check_events_of(sql) or ()
            if (apres != avant or somme_apres != somme
                    or "effort" not in check):
                ecarts = sorted(k for k in avant if avant[k] != apres.get(k))
                raise SchemaError(f"migration 78 -> 79 : comptes changes ({', '.join(ecarts)}), "
                                  "messages perdus ou evenement absent du CHECK")
            apres_violations = await _violations(con)
            if apres_violations > avant_violations:
                raise SchemaError(
                    f"migration 78 -> 79 : {apres_violations - avant_violations} violation(s) "
                    "de cle etrangere apres la reconstruction")
            await con.execute("PRAGMA user_version = 79")
        except BaseException:
            await con.execute("ROLLBACK")
            raise
        else:
            await con.execute("COMMIT")
    finally:
        await con.execute("PRAGMA foreign_keys = ON")


_VOISINES_V80 = ("threads", "messages", "agents", "sessions")


async def _migrate_79_80(con) -> None:
    """(The measurement contract.) Columns `sessions.nature`,
    `sessions.mesure_etat` and `sessions.mesure_raison` with ALTER, in ONE
    transaction: interrupted or refused, it leaves nothing. Additive: ALTER,
    NULL everywhere, nothing to take over. Safeguards before committing:
    neighbor tables keep their counts, the three columns are there, empty.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V80}
        for stmt in SESSIONS_CONTRAT_V80:
            await con.execute(stmt)
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V80}
        colonnes = await _un(
            con, "SELECT count(*) FROM pragma_table_info('sessions') "
                 "WHERE name IN ('nature', 'mesure_etat', 'mesure_raison')")
        remplies = await _un(
            con, "SELECT count(*) FROM sessions WHERE nature IS NOT NULL "
                 "OR mesure_etat IS NOT NULL OR mesure_raison IS NOT NULL")
        if apres != avant or colonnes != 3 or remplies:
            raise SchemaError("migration 79 -> 80 : comptes changes, colonnes absentes "
                              "ou deja remplies")
        await con.execute("PRAGMA user_version = 80")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


_VOISINES_V81 = ("threads", "messages", "agents", "sessions", "documents_travail", "blocs")


async def _migrate_80_81(con) -> None:
    """(Who it is for.) Column `documents_travail.destinataire` with ALTER, then
    earlier documents reclassified by the default rule
    (`travail.SQL_V81_REPRISE`), in ONE transaction: interrupted or refused, it
    leaves nothing. Safeguards before committing: neighbor tables keep their
    counts, the column is there, no review deck to decide is `agents`, no
    `agents` has a human in its thread.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V81}
        for stmt in decks.SQL_V81:
            await con.execute(stmt)
        for stmt in decks.SQL_V81_RESUME:
            await con.execute(stmt, (HUMAN_TYPE,))
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V81}
        colonne = await _un(
            con, "SELECT count(*) FROM pragma_table_info('documents_travail') "
                 "WHERE name = 'destinataire'")
        trancher_agents = await _un(
            con, "SELECT count(*) FROM documents_travail "
                 "WHERE nature = 'trancher' AND destinataire <> 'humain'")
        agents_avec_humain = await _un(
            con, "SELECT count(*) FROM documents_travail d WHERE d.destinataire = 'agents' "
                 "AND EXISTS (SELECT 1 FROM thread_participants p JOIN agents a "
                 "ON a.id = p.agent_id WHERE p.thread_id = d.thread_id "
                 "AND a.agent_type = ?)", (HUMAN_TYPE,))
        if apres != avant or colonne != 1 or trancher_agents or agents_avec_humain:
            raise SchemaError("migration 80 -> 81 : comptes changes, colonne absente ou "
                              "destinataires incoherents avec la regle par defaut")
        await con.execute("PRAGMA user_version = 81")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


_VOISINES_V82 = ("threads", "documents_travail", "lectures_travail", "blocs", "users")
_COLONNES_V82 = ("ouvert_le", "range_le", "range_comment", "sorti_le", "signe_le")


async def _migrate_81_82(con) -> None:
    """(The human's list.) The five columns of `lectures_travail` with ALTER, then
    `ouvert_le` taken from real visits (`lecture_travail.SQL_V82_REPRISE`), in
    ONE transaction: interrupted or refused, it leaves nothing. Safeguards
    before committing: neighbor tables keep their counts, the columns are
    there, nothing is filed or signalled, every taken-over opening is a visit
    more recent than the seeding.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V82}
        for stmt in deck_reading.SQL_V82:
            await con.execute(stmt)
        for stmt in deck_reading.SQL_V82_RESUME:
            await con.execute(stmt)
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V82}
        colonnes = await _un(
            con, "SELECT count(*) FROM pragma_table_info('lectures_travail') WHERE name IN "
                 f"({', '.join('?' * len(_COLONNES_V82))})", _COLONNES_V82)
        ranges = await _un(
            con, "SELECT count(*) FROM lectures_travail WHERE range_le IS NOT NULL "
                 "OR range_comment IS NOT NULL OR sorti_le IS NOT NULL OR signe_le IS NOT NULL")
        ouvertures = await _un(
            con, "SELECT count(*) FROM lectures_travail WHERE ouvert_le IS NOT NULL AND ("
                 "ouvert_le <> vu_le OR vu_le <= (SELECT min(vu_le) FROM lectures_travail))")
        if apres != avant or colonnes != len(_COLONNES_V82) or ranges or ouvertures:
            raise SchemaError("migration 81 -> 82 : comptes changes, colonnes absentes ou "
                              "liste de l'humain deja remplie")
        await con.execute("PRAGMA user_version = 82")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


_VOISINES_V84 = ("machines", "choix_inventaire", "installations", "threads", "users")


async def _migrate_83_84(con) -> None:
    """Table `depots_ignores` in ONE transaction: interrupted, it leaves nothing.
    Safeguards before committing: same counts in neighbor tables, table present
    and empty.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V84}
        for stmt in ignored_repositories.SQL_V84:
            await con.execute(stmt)
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V84}
        if apres != avant or await _un(con, "SELECT count(*) FROM depots_ignores"):
            raise SchemaError("migration 83 -> 84 : comptes changes ou depots_ignores non vide")
        await con.execute("PRAGMA user_version = 84")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


# The neighbors of v85: same counts on both sides.
_VOISINES_V85 = ("threads", "thread_participants", "messages", "agents", "sessions")


async def _migrate_84_85(con) -> None:
    """Column `threads.creator_absent` in ONE transaction: interrupted, it leaves
    nothing. All existing threads stay at 0 (the column default): no absent
    creator: a thread "without me" can only be created after the migration.
    Safeguards before committing: same counts in neighbor tables, no thread
    marked.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V85}
        for stmt in threads.SQL_V85:
            await con.execute(stmt)
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V85}
        marques = await _un(con, "SELECT count(*) FROM threads WHERE creator_absent <> 0")
        if apres != avant or marques:
            raise SchemaError("migration 84 -> 85 : comptes changes ou createur absent")
        await con.execute("PRAGMA user_version = 85")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


# The neighbors of the `pieces` rebuild (v86): the same as v72.
_VOISINES_V86 = _VOISINES_V72


async def _migrate_85_86(con) -> None:
    """Table `pieces` rebuilt identically (`pieces.SQL_V86`), only the type CHECK
    changes: it admits video (`video/mp4`, `video/webm`). In ONE transaction:
    interrupted or refused, it leaves nothing. `pieces` is referenced (`blocs`,
    `blocs_versions`): foreign keys disabled outside a transaction, SQLite
    requires it. Before replacing the table, its copy must equal it row by row
    (`EXCEPT` in both directions, same counts). Safeguards before committing:
    neighbor tables with the same counts, video in the table's sql, index
    present, no more temporary table, `foreign_key_check` identical.
    """
    avant_fk = await _fk_liste(con)
    await con.execute("PRAGMA foreign_keys = OFF")
    try:
        await con.execute("BEGIN IMMEDIATE")
        try:
            avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V86}
            for stmt in attachments.SQL_V86_COPY:
                await con.execute(stmt)
            liste = ", ".join(attachments.COLS_V86)
            n = await _un(con, "SELECT count(*) FROM pieces")
            ecarts = (
                await _un(con, f"SELECT count(*) FROM (SELECT {liste} FROM pieces "
                               f"EXCEPT SELECT {liste} FROM pieces_v86)"),
                await _un(con, f"SELECT count(*) FROM (SELECT {liste} FROM pieces_v86 "
                               f"EXCEPT SELECT {liste} FROM pieces)"))
            if n != await _un(con, "SELECT count(*) FROM pieces_v86") or any(ecarts):
                raise SchemaError("migration 85 -> 86 : la copie de pieces differe de la "
                                  "table d'origine")
            for stmt in attachments.SQL_V86_SWITCH:
                await con.execute(stmt)
            apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V86}
            sql_pieces = await _un(
                con, "SELECT sql FROM sqlite_schema WHERE type = 'table' AND name = 'pieces'")
            index = await _un(
                con, "SELECT count(*) FROM sqlite_schema WHERE type = 'index' "
                     "AND name = 'ix_pieces_fil' AND tbl_name = 'pieces'")
            reste = await _un(
                con, "SELECT count(*) FROM sqlite_schema WHERE name = 'pieces_v86'")
            if (apres != avant
                    or "'video/mp4'" not in (sql_pieces or "")
                    or index != 1 or reste
                    or await _fk_liste(con) != avant_fk):
                raise SchemaError(
                    "migration 85 -> 86 : comptes changes, video absente du CHECK, index "
                    "absent, reste de table temporaire, ou foreign_key_check different")
            await con.execute("PRAGMA user_version = 86")
        except BaseException:
            await con.execute("ROLLBACK")
            raise
        else:
            await con.execute("COMMIT")
    finally:
        await con.execute("PRAGMA foreign_keys = ON")


# The neighbors of the `pieces` rebuild (v87): the same as v72.
_VOISINES_V87 = _VOISINES_V72


async def _migrate_86_87(con) -> None:
    """Table `pieces` rebuilt identically (`pieces.SQL_V87`), only the type CHECK
    changes: it admits audio (`audio/mpeg`, `audio/wav`, `audio/mp4`,
    `audio/ogg`, `audio/flac`). In ONE transaction: interrupted or refused, it
    leaves nothing. `pieces` is referenced (`blocs`, `blocs_versions`): foreign
    keys disabled outside a transaction, SQLite requires it. Before replacing
    the table, its copy must equal it row by row (`EXCEPT` in both directions,
    same counts). Safeguards before committing: neighbor tables with the same
    counts, audio in the table's sql, index present, no more temporary table,
    `foreign_key_check` identical.
    """
    avant_fk = await _fk_liste(con)
    await con.execute("PRAGMA foreign_keys = OFF")
    try:
        await con.execute("BEGIN IMMEDIATE")
        try:
            avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V87}
            for stmt in attachments.SQL_V87_COPY:
                await con.execute(stmt)
            liste = ", ".join(attachments.COLS_V87)
            n = await _un(con, "SELECT count(*) FROM pieces")
            ecarts = (
                await _un(con, f"SELECT count(*) FROM (SELECT {liste} FROM pieces "
                               f"EXCEPT SELECT {liste} FROM pieces_v87)"),
                await _un(con, f"SELECT count(*) FROM (SELECT {liste} FROM pieces_v87 "
                               f"EXCEPT SELECT {liste} FROM pieces)"))
            if n != await _un(con, "SELECT count(*) FROM pieces_v87") or any(ecarts):
                raise SchemaError("migration 86 -> 87 : la copie de pieces differe de la "
                                  "table d'origine")
            for stmt in attachments.SQL_V87_SWITCH:
                await con.execute(stmt)
            apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V87}
            sql_pieces = await _un(
                con, "SELECT sql FROM sqlite_schema WHERE type = 'table' AND name = 'pieces'")
            index = await _un(
                con, "SELECT count(*) FROM sqlite_schema WHERE type = 'index' "
                     "AND name = 'ix_pieces_fil' AND tbl_name = 'pieces'")
            reste = await _un(
                con, "SELECT count(*) FROM sqlite_schema WHERE name = 'pieces_v87'")
            if (apres != avant
                    or "'audio/mpeg'" not in (sql_pieces or "")
                    or index != 1 or reste
                    or await _fk_liste(con) != avant_fk):
                raise SchemaError(
                    "migration 86 -> 87 : comptes changes, audio absent du CHECK, index "
                    "absent, reste de table temporaire, ou foreign_key_check different")
            await con.execute("PRAGMA user_version = 87")
        except BaseException:
            await con.execute("ROLLBACK")
            raise
        else:
            await con.execute("COMMIT")
    finally:
        await con.execute("PRAGMA foreign_keys = ON")


# (v88) The neighbors: same counts on both sides.
_VOISINES_V88 = ("decisions", "messages", "actions", "threads", "thread_participants", "agents")

# The old names carrying the human's first name, in the data (the columns shed
# it in v36): the time key in the `mandat` event and, in the parameters of a
# compaction request, the channel and its line.
_V88_RENOMMAGES = (
    "UPDATE messages SET event_data = json_remove(json_set(event_data, '$.human_a_parle', "
    "json_extract(event_data, '$.louis_a_parle')), '$.louis_a_parle') "
    "WHERE event_data IS NOT NULL AND json_type(event_data, '$.louis_a_parle') IS NOT NULL",
    "UPDATE actions SET parametres = json_remove(json_set(parametres, '$.ligne_humain', "
    "json_extract(parametres, '$.ligne_louis')), '$.ligne_louis') "
    "WHERE parametres IS NOT NULL AND json_type(parametres, '$.ligne_louis') IS NOT NULL",
    "UPDATE actions SET parametres = json_set(parametres, '$.voie', 'humain') "
    "WHERE parametres IS NOT NULL AND json_extract(parametres, '$.voie') = 'louis'",
)

# What must no longer remain after v88.
_V88_RESTES = (
    "SELECT count(*) FROM messages WHERE event_data IS NOT NULL "
    "AND json_type(event_data, '$.louis_a_parle') IS NOT NULL",
    "SELECT count(*) FROM actions WHERE parametres IS NOT NULL "
    "AND (json_type(parametres, '$.ligne_louis') IS NOT NULL "
    "OR json_extract(parametres, '$.voie') = 'louis')",
)


async def _humains_v88(con, tid: int, proprietaire) -> tuple[list, list]:
    """The humans participating in thread `tid` and, if there are none, the human
    rows of its owner, as `(agent_id, address)`: the shape of
    `fil_regles.humain_sans_adresse`.
    """
    cur = await con.execute(
        "SELECT DISTINCT a.id, a.name FROM thread_participants tp "
        "JOIN agents a ON a.id = tp.agent_id WHERE tp.thread_id = ? AND a.agent_type = ? "
        "ORDER BY a.id", (tid, HUMAN_TYPE))
    du_fil = [(r[0], f"{r[1]}@agora") for r in await cur.fetchall()]
    if du_fil or proprietaire is None:
        return du_fil, []
    cur = await con.execute(
        "SELECT id, name FROM agents WHERE user_id = ? AND agent_type = ? ORDER BY id",
        (proprietaire, HUMAN_TYPE))
    return du_fil, [(r[0], f"{r[1]}@agora") for r in await cur.fetchall()]


async def _migrate_87_88(con) -> None:
    """In ONE transaction (interrupted or refused, it leaves nothing): column
    `decisions.said_by_agent` (`threads.SQL_V88`, added only if missing);
    earlier "said by the human" decisions receive their human by the rule of
    clients that do not name them (`fil_regles.humain_sans_adresse`: the only
    human of the thread, failing that the owner's only human row; several:
    nothing, the decision stays nameless); the old names in the data move to
    generic names (`_V88_RENOMMAGES`). Safeguards before committing: same
    neighbor counts, no old name left, `said_by_agent` set only on a said
    decision and on a human row.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V88}
        cur = await con.execute("SELECT name FROM pragma_table_info('decisions')")
        if "said_by_agent" not in {r[0] for r in await cur.fetchall()}:
            for stmt in threads.SQL_V88:
                await con.execute(stmt)
        cur = await con.execute(
            "SELECT d.id, d.thread_id, t.owner_user_id FROM decisions d "
            "JOIN threads t ON t.id = d.thread_id "
            "WHERE d.said_by_human = 1 AND d.said_by_agent IS NULL ORDER BY d.id")
        for did, tid, proprietaire in await cur.fetchall():
            du_fil, du_proprietaire = await _humains_v88(con, tid, proprietaire)
            try:
                humain = human_without_address(tid, du_fil, du_proprietaire)
            except RefusDomaine:
                humain = None
            if humain is not None:
                await con.execute("UPDATE decisions SET said_by_agent = ? WHERE id = ?",
                                  (humain, did))
        for stmt in _V88_RENOMMAGES:
            await con.execute(stmt)
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V88}
        restes = [await _un(con, q) for q in _V88_RESTES]
        mal_poses = await _un(
            con, "SELECT count(*) FROM decisions d LEFT JOIN agents a ON a.id = d.said_by_agent "
                 "WHERE d.said_by_agent IS NOT NULL "
                 "AND (d.said_by_human <> 1 OR a.agent_type IS NOT ?)", (HUMAN_TYPE,))
        if apres != avant or any(restes) or mal_poses:
            raise SchemaError("migration 87 -> 88 : comptes changes, ancien nom restant ou "
                              "humain mal pose sur une decision")
        await con.execute("PRAGMA user_version = 88")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


# (v89) The neighbors: same counts on both sides.
_VOISINES_V89 = ("users", "sessions", "relais", "agents", "messages")


async def _migrate_88_89(con) -> None:
    """The automatic handoff columns (`releve_auto.SQL_V89`) in ONE transaction:
    interrupted, it leaves nothing. Nothing changes for existing data: the
    setting is off for every user, no session is excluded, all earlier handoffs
    are `manuel`. Safeguards before committing: same neighbor counts, columns
    present, nothing running or automatic.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V89}
        for stmt in auto_successor.SQL_V89:
            await con.execute(stmt)
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V89}
        manquantes = []
        for table, cols in auto_successor.COLUMNS_V89.items():
            cur = await con.execute(f"SELECT name FROM pragma_table_info('{table}')")
            presentes = {r[0] for r in await cur.fetchall()}
            manquantes += [f"{table}.{c}" for c in cols if c not in presentes]
        poses = (await _un(con, "SELECT count(*) FROM users WHERE releve_auto <> 0 "
                                "OR releve_auto_seuil IS NOT NULL")
                 + await _un(con, "SELECT count(*) FROM sessions WHERE releve_auto_exclue <> 0 "
                                  "OR releve_auto_refus_le IS NOT NULL")
                 + await _un(con, "SELECT count(*) FROM relais WHERE declencheur <> 'manuel' "
                                  "OR contexte_declenche IS NOT NULL OR fin_attente_le IS NOT NULL"))
        if apres != avant or manquantes or poses:
            raise SchemaError("migration 88 -> 89 : comptes changes, colonne manquante "
                              f"({', '.join(manquantes) or 'aucune'}) ou valeur posee")
        await con.execute("PRAGMA user_version = 89")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


# (v90) The neighbors: same counts on both sides.
_VOISINES_V90 = ("enrollments", "machines", "machine_tokens", "users")


async def _migrate_89_90(con) -> None:
    """(Isolation audit.) `enrollments.compte` (`machines.SQL_V90`) in ONE
    transaction: interrupted, it leaves nothing. Nothing changes for existing
    data: earlier requests have no account (NULL), approval refuses them.
    Safeguards before committing: same neighbor counts, column present, no
    value set.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V90}
        for stmt in machines.SQL_V90:
            await con.execute(stmt)
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V90}
        cur = await con.execute("SELECT name FROM pragma_table_info('enrollments')")
        presente = "compte" in {r[0] for r in await cur.fetchall()}
        poses = await _un(con, "SELECT count(*) FROM enrollments WHERE compte IS NOT NULL")
        if apres != avant or not presente or poses:
            raise SchemaError("migration 89 -> 90 : comptes changes, colonne "
                              "`enrollments.compte` absente ou valeur posee")
        await con.execute("PRAGMA user_version = 90")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


async def _migrate_90_91(con) -> None:
    """`messages` rebuilt for the event `attente_tour`
    (`messages.reconstruire_messages`, pattern of 82 -> 83), in ONE
    transaction: interrupted or refused, it leaves nothing. Foreign keys
    disabled OUTSIDE a transaction, checked before committing. Safeguards:
    identical counts of `messages` and neighbor tables (number and sum of ids),
    the CHECK of `event` carries the event, no additional foreign key
    violation.
    """
    avant_violations = await _violations(con)
    await con.execute("PRAGMA foreign_keys = OFF")
    try:
        await con.execute("BEGIN IMMEDIATE")
        try:
            avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V67}
            somme = await _un(con, "SELECT coalesce(sum(id), 0) FROM messages")
            await messages.rebuild_messages(con)
            apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V67}
            somme_apres = await _un(con, "SELECT coalesce(sum(id), 0) FROM messages")
            sql = await _un(con, "SELECT sql FROM sqlite_schema WHERE type = 'table' "
                                 "AND name = 'messages'")
            check = messages.check_events_of(sql) or ()
            if (apres != avant or somme_apres != somme
                    or "attente_tour" not in check):
                ecarts = sorted(k for k in avant if avant[k] != apres.get(k))
                raise SchemaError(f"migration 90 -> 91 : comptes changes ({', '.join(ecarts)}), "
                                  "messages perdus ou evenement absent du CHECK")
            apres_violations = await _violations(con)
            if apres_violations > avant_violations:
                raise SchemaError(
                    f"migration 90 -> 91 : {apres_violations - avant_violations} violation(s) "
                    "de cle etrangere apres la reconstruction")
            await con.execute("PRAGMA user_version = 91")
        except BaseException:
            await con.execute("ROLLBACK")
            raise
        else:
            await con.execute("COMMIT")
    finally:
        await con.execute("PRAGMA foreign_keys = ON")


# (v92) The neighbors: same counts on both sides.
_VOISINES_V92 = ("users", "invitations", "auth_factors", "ui_sessions", "memberships")


async def _migrate_91_92(con) -> None:
    """`users.email`, its case-insensitive unique index, its two triggers and
    `invitations.email` (`personnes.SQL_V92`) in ONE transaction: interrupted,
    it leaves nothing. Nothing changes for existing data: no address is
    invented (NULL everywhere), nobody is signed out. Safeguards before
    committing: same neighbor counts, columns, index and triggers present, no
    address set.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V92}
        for stmt in people.SQL_V92:
            await con.execute(stmt)
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V92}
        colonnes = []
        for t in ("users", "invitations"):
            cur = await con.execute(f"SELECT name FROM pragma_table_info('{t}')")
            colonnes.append("email" in {r[0] for r in await cur.fetchall()})
        cur = await con.execute(
            "SELECT name FROM sqlite_schema WHERE type IN ('index', 'trigger') "
            "AND name IN ('ux_users_email', 'tr_users_email_requise', 'tr_users_email_gardee')")
        objets = {r[0] for r in await cur.fetchall()}
        poses = (await _un(con, "SELECT count(*) FROM users WHERE email IS NOT NULL")
                 + await _un(con, "SELECT count(*) FROM invitations WHERE email IS NOT NULL"))
        if apres != avant or not all(colonnes) or len(objets) != 3 or poses:
            raise SchemaError("migration 91 -> 92 : comptes changes, colonne, index ou "
                              "declencheur `email` absent, ou adresse posee")
        await con.execute("PRAGMA user_version = 92")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


# (v93) The neighbors: same counts on both sides.
_VOISINES_V93 = ("users", "ui_sessions", "ui_logins", "invitations", "memberships")


async def _facteurs_signature(con) -> tuple:
    """Number, sum of ids and fingerprint of the factors (id, user_id, kind, data,
    created_at): the rebuild copies them identically.
    """
    cur = await con.execute(
        "SELECT count(*), coalesce(sum(id), 0), "
        "coalesce(group_concat(id || '|' || user_id || '|' || kind || '|' || data || '|' "
        "|| created_at, char(10)), '') FROM (SELECT * FROM auth_factors ORDER BY id)")
    n, somme, texte = await cur.fetchone()
    return n, somme, hashlib.sha256(texte.encode()).hexdigest()


async def _migrate_92_93(con) -> None:
    """`auth_factors` rebuilt for the `passkey` factor, `ui_logins.methode`,
    `ui_factor_alerts` (`personnes.SQL_V93`), in ONE transaction: interrupted
    or refused, it leaves nothing. Everyone's code is copied as is: nobody is
    signed out. Foreign keys disabled OUTSIDE a transaction, checked before
    committing. Safeguards: identical neighbor counts, identical factors
    (number, ids, data), `passkey` in the CHECK, the alert table present, no
    additional foreign key violation.
    """
    avant_violations = await _violations(con)
    await con.execute("PRAGMA foreign_keys = OFF")
    try:
        await con.execute("BEGIN IMMEDIATE")
        try:
            avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V93}
            facteurs = await _facteurs_signature(con)
            for stmt in people.SQL_V93:
                await con.execute(stmt)
            apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V93}
            facteurs_apres = await _facteurs_signature(con)
            sql = await _un(con, "SELECT sql FROM sqlite_schema WHERE type = 'table' "
                                 "AND name = 'auth_factors'") or ""
            alertes = await _un(con, "SELECT count(*) FROM sqlite_schema WHERE type = 'table' "
                                     "AND name = 'ui_factor_alerts'")
            if (apres != avant or facteurs_apres != facteurs or "'passkey'" not in sql
                    or alertes != 1):
                ecarts = sorted(k for k in avant if avant[k] != apres.get(k))
                raise SchemaError(f"migration 92 -> 93 : comptes changes ({', '.join(ecarts)}), "
                                  "facteurs changes, `passkey` absent du CHECK ou table "
                                  "d'alertes absente")
            apres_violations = await _violations(con)
            if apres_violations > avant_violations:
                raise SchemaError(
                    f"migration 92 -> 93 : {apres_violations - avant_violations} violation(s) "
                    "de cle etrangere apres la reconstruction")
            await con.execute("PRAGMA user_version = 93")
        except BaseException:
            await con.execute("ROLLBACK")
            raise
        else:
            await con.execute("COMMIT")
    finally:
        await con.execute("PRAGMA foreign_keys = ON")


# (v94) The neighbors: same counts on both sides.
_VOISINES_V94 = ("users", "machine_tokens", "sessions", "memberships", "team_members")

# the users without a human row.
_SANS_HUMAIN_V94 = (f"FROM users u WHERE NOT EXISTS (SELECT 1 FROM agents a "
                    f"WHERE a.user_id = u.id AND a.agent_type = '{HUMAN_TYPE}')")


async def _migrate_93_94(con) -> None:
    """`machines.interface` (`machines.SQL_V94`), then the catch-up: each user
    without a human row receives their interface machine (`agora`, theirs,
    without a token) and their human row on it (their login, repository
    `aucun`): without it, the interface can neither open a thread nor join it
    on their behalf (409 `pas_d_humain`). Existing human rows do not move. ONE
    transaction: interrupted, it leaves nothing. Safeguards before committing:
    same neighbor counts, column present, no earlier machine marked, as many
    more machines and human rows as users caught up, no more user without a
    human row.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V94}
        nb_machines = await _un(con, "SELECT count(*) FROM machines")
        nb_humains = await _un(con, "SELECT count(*) FROM agents WHERE agent_type = ?",
                               (HUMAN_TYPE,))
        a_rattraper = await _un(con, f"SELECT count(*) {_SANS_HUMAIN_V94}")
        for stmt in machines.SQL_V94:
            await con.execute(stmt)
        now = clock.now()
        await con.execute(
            "INSERT INTO machines (name, kind, is_operator, created_at, owner_user_id, "
            f"interface) SELECT ?, 'application', 0, ?, u.id, 1 {_SANS_HUMAIN_V94}",
            (machines.INTERFACE_MACHINE, now))
        await con.execute(
            "INSERT INTO agents (machine_id, agent_type, name, repo, created_at, "
            "last_seen_at, user_id) "
            "SELECT m.id, ?, u.login, ?, ?, ?, u.id FROM users u "
            "JOIN machines m ON m.owner_user_id = u.id AND m.interface = 1 "
            "WHERE NOT EXISTS (SELECT 1 FROM agents a WHERE a.user_id = u.id "
            "AND a.agent_type = ?)",
            (HUMAN_TYPE, identities.REPO_NONE, now, now, HUMAN_TYPE))
        apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V94}
        cur = await con.execute("SELECT name FROM pragma_table_info('machines')")
        presente = "interface" in {r[0] for r in await cur.fetchall()}
        if (apres != avant or not presente
                or await _un(con, "SELECT count(*) FROM machines") != nb_machines + a_rattraper
                or await _un(con, "SELECT count(*) FROM agents WHERE agent_type = ?",
                             (HUMAN_TYPE,)) != nb_humains + a_rattraper
                or await _un(con, f"SELECT count(*) {_SANS_HUMAIN_V94}")
                or await _un(con, "SELECT count(*) FROM machines WHERE interface = 1")
                != a_rattraper):
            raise SchemaError("migration 93 -> 94 : comptes changes, colonne "
                              "`machines.interface` absente, ou rattrapage des lignes "
                              "humaines incomplet")
        await con.execute("PRAGMA user_version = 94")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


async def _migrate_94_95(con) -> None:
    """Table `passerelles` (`passerelles.SQL_V95`). Nothing references it: one
    transaction, interrupted it leaves nothing.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        for stmt in gateways.SQL_V95:
            await con.execute(stmt)
        await con.execute("PRAGMA user_version = 95")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


async def _migrate_95_96(con) -> None:
    """`passerelles.historique` and `passerelles.depuis_msg`
    (`passerelles.SQL_V96`): one transaction, interrupted it leaves nothing.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        for stmt in gateways.SQL_V96:
            await con.execute(stmt)
        await con.execute("PRAGMA user_version = 96")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


async def _migrate_96_97(con) -> None:
    """`passerelles.appel_prec` and `passerelles.lu_jusqu`
    (`passerelles.SQL_V97`): one transaction, interrupted it leaves nothing.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        for stmt in gateways.SQL_V97:
            await con.execute(stmt)
        await con.execute("PRAGMA user_version = 97")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


async def _migrate_97_98(con) -> None:
    """`documents_travail.epingle_le` and `documents_travail.epingle_par`
    (`travail.SQL_V98`): additive with ALTER, NULL everywhere, in one
    transaction.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        for stmt in decks.SQL_V98:
            await con.execute(stmt)
        await con.execute("PRAGMA user_version = 98")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


async def _migrate_98_99(con) -> None:
    """`sessions.livraison_bloquee` and `sessions.livraison_bloquee_a`
    (`livraison.SQL_V99`): additive with ALTER, NULL everywhere, in one
    transaction.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        for stmt in connector_delivery.SQL_V99:
            await con.execute(stmt)
        await con.execute("PRAGMA user_version = 99")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


async def _migrate_99_100(con) -> None:
    """`presets.lieu` (`PRESETS_SQL_V100`): additive with ALTER, "fil" everywhere,
    in one transaction.
    """
    await con.execute("BEGIN IMMEDIATE")
    try:
        for stmt in PRESETS_SQL_V100:
            await con.execute(stmt)
        await con.execute("PRAGMA user_version = 100")
    except BaseException:
        await con.execute("ROLLBACK")
        raise
    else:
        await con.execute("COMMIT")


async def _objects(con) -> int:
    cur = await con.execute(
        "SELECT count(*) FROM sqlite_schema WHERE name NOT LIKE 'sqlite_%'")
    return (await cur.fetchone())[0]


async def _migrate_82_83(con) -> None:
    """`messages` rebuilt for the event `fin_prevenue`
    (`messages.reconstruire_messages`, pattern of 69 -> 70), in ONE
    transaction: interrupted or refused, it leaves nothing. Foreign keys
    disabled OUTSIDE a transaction, checked before committing. Safeguards:
    identical counts of `messages` and neighbor tables (number and sum of ids),
    the CHECK of `event` carries the event, no additional foreign key
    violation.
    """
    avant_violations = await _violations(con)
    await con.execute("PRAGMA foreign_keys = OFF")
    try:
        await con.execute("BEGIN IMMEDIATE")
        try:
            avant = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V67}
            somme = await _un(con, "SELECT coalesce(sum(id), 0) FROM messages")
            await messages.rebuild_messages(con)
            apres = {t: await _un(con, f"SELECT count(*) FROM {t}") for t in _VOISINES_V67}
            somme_apres = await _un(con, "SELECT coalesce(sum(id), 0) FROM messages")
            sql = await _un(con, "SELECT sql FROM sqlite_schema WHERE type = 'table' "
                                 "AND name = 'messages'")
            check = messages.check_events_of(sql) or ()
            if (apres != avant or somme_apres != somme
                    or "fin_prevenue" not in check):
                ecarts = sorted(k for k in avant if avant[k] != apres.get(k))
                raise SchemaError(f"migration 82 -> 83 : comptes changes ({', '.join(ecarts)}), "
                                  "messages perdus ou evenement absent du CHECK")
            apres_violations = await _violations(con)
            if apres_violations > avant_violations:
                raise SchemaError(
                    f"migration 82 -> 83 : {apres_violations - avant_violations} violation(s) "
                    "de cle etrangere apres la reconstruction")
            await con.execute("PRAGMA user_version = 83")
        except BaseException:
            await con.execute("ROLLBACK")
            raise
        else:
            await con.execute("COMMIT")
    finally:
        await con.execute("PRAGMA foreign_keys = ON")


async def ensure(con, code_file: Optional[Path] = None) -> str:
    """Sets the schema if the database is empty, migrates a database of the
    previous version (in a chain: 27 -> 28 -> ... -> 91 -> 92 -> 93); returns
    'created', 'present' or 'migrated'. `code_file`: the previous interface code
    file from before v34 (`interface.code_path`), which migration 33 -> 34
    takes over.
    """
    cur = await con.execute("PRAGMA user_version")
    version = (await cur.fetchone())[0]
    # Reversible migrations (`compat.migrations`) come after the chain below.
    if version == migrations.target(VERSION):
        return "present"
    if VERSION <= version < migrations.target(VERSION):
        await migrations.upgrade(con, version)
        return "migrated"
    migree = False
    if version == 27:
        await _migrate_27_28(con)
        version, migree = 28, True
    if version == 28:
        await _migrate_28_29(con)
        version, migree = 29, True
    if version == 29:
        await _migrate_29_30(con)
        version, migree = 30, True
    if version == 30:
        await _migrate_30_31(con)
        version, migree = 31, True
    if version == 31:
        await _migrate_31_32(con)
        version, migree = 32, True
    if version == 32:
        await _migrate_32_33(con)
        version, migree = 33, True
    if version == 33:
        await _migrate_33_34(con, code_file)
        version, migree = 34, True
    if version == 34:
        await _migrate_34_35(con)
        version, migree = 35, True
    if version == 35:
        await _migrate_35_36(con)
        version, migree = 36, True
    if version == 36:
        await _migrate_36_37(con)
        version, migree = 37, True
    if version == 37:
        await _migrate_37_38(con)
        version, migree = 38, True
    if version == 38:
        await _migrate_38_39(con)
        version, migree = 39, True
    if version == 39:
        await _migrate_39_40(con)
        version, migree = 40, True
    if version == 40:
        await _migrate_40_41(con)
        version, migree = 41, True
    if version == 41:
        await _migrate_41_42(con)
        version, migree = 42, True
    if version == 42:
        await _migrate_42_43(con)
        version, migree = 43, True
    if version == 43:
        await _migrate_43_44(con)
        version, migree = 44, True
    if version == 44:
        await _migrate_44_45(con)
        version, migree = 45, True
    if version == 45:
        await _migrate_45_46(con)
        version, migree = 46, True
    if version == 46:
        await _migrate_46_47(con)
        version, migree = 47, True
    if version == 47:
        await _migrate_47_48(con)
        version, migree = 48, True
    if version == 48:
        await _migrate_48_49(con)
        version, migree = 49, True
    if version == 49:
        await _migrate_49_50(con)
        version, migree = 50, True
    if version == 50:
        await _migrate_50_51(con)
        version, migree = 51, True
    if version == 51:
        await _migrate_51_52(con)
        version, migree = 52, True
    if version == 52:
        await _migrate_52_53(con)
        version, migree = 53, True
    if version == 53:
        await _migrate_53_54(con)
        version, migree = 54, True
    if version == 54:
        await _migrate_54_55(con)
        version, migree = 55, True
    if version == 55:
        await _migrate_55_56(con)
        version, migree = 56, True
    if version == 56:
        await _migrate_56_57(con)
        version, migree = 57, True
    if version == 57:
        await _migrate_57_58(con)
        version, migree = 58, True
    if version == 58:
        await _migrate_58_59(con)
        version, migree = 59, True
    if version == 59:
        await _migrate_59_60(con)
        version, migree = 60, True
    if version == 60:
        await _migrate_60_61(con)
        version, migree = 61, True
    if version == 61:
        await _migrate_61_62(con)
        version, migree = 62, True
    if version == 62:
        await _migrate_62_63(con)
        version, migree = 63, True
    if version == 63:
        await _migrate_63_64(con)
        version, migree = 64, True
    if version == 64:
        await _migrate_64_65(con)
        version, migree = 65, True
    if version == 65:
        await _migrate_65_66(con)
        version, migree = 66, True
    if version == 66:
        await _migrate_66_67(con)
        version, migree = 67, True
    if version == 67:
        await _migrate_67_68(con)
        version, migree = 68, True
    if version == 68:
        await _migrate_68_69(con)
        version, migree = 69, True
    if version == 69:
        await _migrate_69_70(con)
        version, migree = 70, True
    if version == 70:
        await _migrate_70_71(con)
        version, migree = 71, True
    if version == 71:
        await _migrate_71_72(con)
        version, migree = 72, True
    if version == 72:
        await _migrate_72_73(con)
        version, migree = 73, True
    if version == 73:
        await _migrate_73_74(con)
        version, migree = 74, True
    if version == 74:
        await _migrate_74_75(con)
        version, migree = 75, True
    if version == 75:
        await _migrate_75_76(con)
        version, migree = 76, True
    if version == 76:
        await _migrate_76_77(con)
        version, migree = 77, True
    if version == 77:
        await _migrate_77_78(con)
        version, migree = 78, True
    if version == 78:
        await _migrate_78_79(con)
        version, migree = 79, True
    if version == 79:
        await _migrate_79_80(con)
        version, migree = 80, True
    if version == 80:
        await _migrate_80_81(con)
        version, migree = 81, True
    if version == 81:
        await _migrate_81_82(con)
        version, migree = 82, True
    if version == 82:
        await _migrate_82_83(con)
        version, migree = 83, True
    if version == 83:
        await _migrate_83_84(con)
        version, migree = 84, True
    if version == 84:
        await _migrate_84_85(con)
        version, migree = 85, True
    if version == 85:
        await _migrate_85_86(con)
        version, migree = 86, True
    if version == 86:
        await _migrate_86_87(con)
        version, migree = 87, True
    if version == 87:
        await _migrate_87_88(con)
        version, migree = 88, True
    if version == 88:
        await _migrate_88_89(con)
        version, migree = 89, True
    if version == 89:
        await _migrate_89_90(con)
        version, migree = 90, True
    if version == 90:
        await _migrate_90_91(con)
        version, migree = 91, True
    if version == 91:
        await _migrate_91_92(con)
        version, migree = 92, True
    if version == 92:
        await _migrate_92_93(con)
        version, migree = 93, True
    if version == 93:
        await _migrate_93_94(con)
        version, migree = 94, True
    if version == 94:
        await _migrate_94_95(con)
        version, migree = 95, True
    if version == 95:
        await _migrate_95_96(con)
        version, migree = 96, True
    if version == 96:
        await _migrate_96_97(con)
        version, migree = 97, True
    if version == 97:
        await _migrate_97_98(con)
        version, migree = 98, True
    if version == 98:
        await _migrate_98_99(con)
        version, migree = 99, True
    if version == 99:
        await _migrate_99_100(con)
        version, migree = 100, True
    if migree:
        await migrations.upgrade(con, VERSION)
        return "migrated"
    objets = await _objects(con)
    if version != 0 or objets:
        raise SchemaError(
            f"base refusee : user_version = {version}, {objets} objet(s) present(s). "
            f"Agora v2 attend une base neuve, une base v2 (user_version = {VERSION}) "
            f"ou une base v27/v28/v29/v30/v31/v32/v33/v34/v35/v36/v37/v38/v39/v40/v41/v42/v43/v44/v45/v46/v47/v48/v49/v50/v51/v52/v53/v54/v55/v56/v57/v58/v59/v60/v61/v62/v63/v64/v65/v66/v67/v68/v69/v70/v71/v72/v73/v74/v75/v76/v77/v78/v79/v80/v81/v82/v83/v84/v85/v86/v87/v88/v89/v90/v91/v92/v93/v94/v95/v96/v97/v98 a migrer. Une base v1 (sans version) ne "
            "s'ouvre pas en v2 ; pour la base de test, la supprimer.")
    try:
        await con.executescript(
            "BEGIN;\n" + full_sql() + f"\nPRAGMA user_version = {VERSION};\nCOMMIT;")
    except Exception:
        if con.in_transaction:
            await con.execute("ROLLBACK")
        raise
    await migrations.upgrade(con, VERSION)
    return "created"
