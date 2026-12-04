"""Parts 3 and 4: the v65 model (sections, restoring a block, proposals). Neither database nor
server: the statements and migration chain, read as is.
"""

import inspect
import unittest

from sentinel_agora.v2.db import display as dba
from sentinel_agora.v2.db import schema
from sentinel_agora.v2.db import decks as dbt
from sentinel_agora.v2.domain import proposals as dp
from sentinel_agora.v2.domain import decks as dt


def _table(stmts, nom):
    return next(s for s in stmts if s.startswith(f"CREATE TABLE {nom} ("))


class Chaine(unittest.TestCase):

    def test_v65_dans_la_chaine(self):
        self.assertEqual(schema.VERSION, 100)  # v75 follows v74, v76 follows v75, v77 follows v76, v78 follows v77, v79 follows v78, v80 follows v79; v81 (for whom); v85 (creator_absent, "without me"); v86 (the attached video); v87 (the attached audio); v88 ("said by" a named human); v89 (automatic handoff); v90 (enrollment account); v91 (the ⏳ line); v92 (e-mail address); v93 (passkeys); v94 (the human without a machine); v95 (the code gateway), v96 (its history); v97 (its presence); v98 (pinned documents); v100 (the place of shortcuts)
        src = inspect.getsource(schema._migrate_64_65)
        for attendu in ("PRAGMA foreign_keys = OFF", "BEGIN IMMEDIATE", "user_version = 65",
                        "SQL_V65_COPY", "SQL_V65_SWITCH", "SQL_V65_PROPOSALS",
                        "COPIES_V65", "EXCEPT", "_fk_liste", "PRAGMA foreign_keys = ON"):
            self.assertIn(attendu, src)
        self.assertIn("_migrate_64_65(con)", inspect.getsource(schema.ensure))
        self.assertIn("blocs_propositions", schema.TABLES)

    def test_la_base_neuve_finit_par_la_v65(self):
        # The ALTERs of v66 and v67 follow (v68 then v69 followed: a fresh database ends with other
        # blocks, we no longer look at the end).
        self.assertIn("".join(s + ";\n" for s in (*dbt.SQL_V65, *dbt.SQL_V66, *dba.SQL_V67,
                                                 *dbt.SQL_V67)),
                      schema.full_sql())
        self.assertEqual(dbt.SQL_V65,
                         dbt.SQL_V65_PROPOSALS + dbt.SQL_V65_COPY + dbt.SQL_V65_SWITCH
                         + dbt.SQL_V65_CHOICE + dbt.SQL_V65_ARCHIVES)

    def test_la_copie_est_comparee_avant_la_bascule(self):
        src = inspect.getsource(schema._migrate_64_65)
        self.assertLess(src.index("SQL_V65_PROPOSALS"), src.index("SQL_V65_COPY"))
        self.assertLess(src.index("COPIES_V65"), src.index("SQL_V65_SWITCH"))


class Blocs(unittest.TestCase):
    sql = _table(dbt.SQL_V65_COPY, "blocs_v65")

    def test_le_type_section(self):
        self.assertEqual(dt.TYPE_SECTION, "section")
        self.assertIn("type IN ('texte','piece','section')", self.sql)
        self.assertIn("type IN ('texte','section') AND contenu IS NOT NULL AND piece_id IS NULL",
                      self.sql)

    def test_plus_de_colonne_section(self):
        self.assertNotIn("section         TEXT", self.sql)
        self.assertNotIn("section", [c for c in dbt._BLOCK_COLS_V65])
        self.assertIn("statut", dbt._BLOCK_COLS_V65)

    def test_memes_bornes_que_la_v62(self):
        self.assertIn(f"BETWEEN 1 AND {dt.CONTENT_MAX}", self.sql)
        self.assertIn(f"BETWEEN 1 AND {dt.CAPTION_MAX}", self.sql)

    def test_la_bascule_remet_l_index(self):
        self.assertEqual(dbt.SQL_V65_SWITCH[:3], (
            "DROP TABLE blocs", "ALTER TABLE blocs_v65 RENAME TO blocs",
            "CREATE INDEX ix_blocs_document ON blocs(document_id, position)"))


class Versions(unittest.TestCase):
    sql = _table(dbt.SQL_V65_COPY, "blocs_versions_v65")

    def test_le_geste_restauration(self):
        self.assertEqual(dt.OPERATIONS, dt.OPERATIONS_V57 + ("restauration",))
        self.assertIn("'restauration'", self.sql)

    def test_les_formes_d_avant_ne_bougent_pas(self):
        """A v55 database migrated in chain receives the v56 and v57 CHECKs of that time."""
        for stmts, nom in ((dbt.SQL_V56, "blocs_versions"), (dbt.SQL_V57, "blocs_versions_v57")):
            sql = _table(stmts, nom)
            self.assertNotIn("restauration", sql)
            self.assertIn("'statut'", sql)

    def test_la_proposition_appliquee(self):
        self.assertIn("proposition_id  INTEGER REFERENCES blocs_propositions(id)", self.sql)

    def test_les_rowid_sont_gardes(self):
        """`lectures_travail.version_rowid_max` compares rowids."""
        copie = next(s for s in dbt.SQL_V65_COPY if s.startswith("INSERT INTO blocs_versions_v65"))
        self.assertIn("(rowid, ", copie)
        self.assertIn("SELECT rowid, ", copie)
        origine, cible, cols = dbt.COPIES_V65[1]
        self.assertEqual((origine, cible, cols[0]), ("blocs_versions", "blocs_versions_v65",
                                                     "rowid"))

    def test_toutes_les_colonnes_v57_sont_reprises(self):
        self.assertEqual(dbt._VERSIONS_COLS_V57,
                         ("bloc_id", "version", "geste", "contenu", "piece_id", "legende",
                          "position", "archive", "statut", "par_agent", "par_session", "le"))


class Propositions(unittest.TestCase):
    sql = _table(dbt.SQL_V65_PROPOSALS, "blocs_propositions")

    def test_les_valeurs(self):
        self.assertEqual(dp.OPERATIONS, ("modification", "archivage"))
        self.assertEqual(dp.STATES, ("ouverte", "acceptee", "refusee", "retiree"))
        self.assertIn("geste IN ('modification', 'archivage')", self.sql)
        self.assertIn("etat IN ('ouverte', 'acceptee', 'refusee', 'retiree')", self.sql)

    def test_une_ouverte_par_bloc_et_par_proposant(self):
        self.assertIn("CREATE UNIQUE INDEX ux_blocs_propositions_ouverte ON "
                      "blocs_propositions(bloc_id, par_agent) WHERE etat = 'ouverte'",
                      dbt.SQL_V65_PROPOSALS)

    def test_decidee_ou_ouverte(self):
        self.assertIn("CHECK ((etat = 'ouverte') = (decide_le IS NULL AND decide_par IS NULL))",
                      self.sql)
        self.assertIn("CHECK ((etat = 'acceptee') = (version_resultat IS NOT NULL))", self.sql)
        self.assertIn("version_resultat > version_base", self.sql)

    def test_un_archivage_ne_porte_pas_de_texte(self):
        self.assertIn("CHECK (geste = 'modification' OR (contenu IS NULL AND legende IS NULL))",
                      self.sql)

    def test_les_bornes(self):
        self.assertIn(f"BETWEEN 1 AND {dt.CONTENT_MAX}", self.sql)
        self.assertIn(f"BETWEEN 1 AND {dp.REASON_MAX}", self.sql)
        self.assertEqual(dp.REASON_MAX, 500)
        self.assertIn("REFERENCES blocs(id)", self.sql)
        self.assertTrue(self.sql.rstrip().endswith("STRICT"))


class Choix(unittest.TestCase):
    """the choices per document, NULL for the default choices."""

    def test_la_colonne(self):
        self.assertEqual(dbt.SQL_V65_CHOICE, (
            "ALTER TABLE documents_travail ADD COLUMN choix TEXT "
            "CHECK (choix IS NULL OR json_valid(choix))",))

    def test_la_migration_la_pose_et_la_laisse_vide(self):
        src = inspect.getsource(schema._migrate_64_65)
        self.assertIn("SQL_V65_CHOICE", src)
        self.assertIn('("documents_travail", "choix"): 1', src)
        self.assertIn("WHERE choix IS NOT NULL", src)


if __name__ == "__main__":
    unittest.main()
