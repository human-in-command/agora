"""The pure part of reversible migrations: inverses, plan and SQL rewriting.

What a migration does to data is proven by `migration.rehearse` on a copy of the
database, not here.
"""

import unittest

from sentinel_agora.v2.compat import migration
from sentinel_agora.v2.compat.migration import (AddCheckValue, AddColumn, AddColumnToUnique,
                                                ConvertValues, CreateTable, DropColumn,
                                                DropColumnFromUnique, DropTable, Migration,
                                                MigrationError, RemoveCheckValue, RenameColumn,
                                                RenameJsonKeys, RenameTable)

MIGRATION = Migration(1, 2, (
    ConvertValues("fils", "etat", {"ouvert": "open", "ferme": "closed"}),
    RenameJsonKeys("notes", "donnees", {"fil": "thread"}),
    RenameColumn("fils", "etat", "state"),
    RenameTable("fils", "threads"),
))


class StepsTest(unittest.TestCase):
    def test_every_step_has_an_exact_inverse(self):
        for step in MIGRATION.steps:
            self.assertEqual(step.inverse().inverse(), step)
        self.assertEqual(
            [s.inverse() for s in reversed(MIGRATION.steps)],
            [RenameTable("threads", "fils"), RenameColumn("fils", "state", "etat"),
             RenameJsonKeys("notes", "donnees", {"thread": "fil"}),
             ConvertValues("fils", "etat", {"open": "ouvert", "closed": "ferme"})])

    def test_ambiguous_mapping_has_no_inverse(self):
        with self.assertRaisesRegex(MigrationError, "cannot be reversed"):
            ConvertValues("fils", "etat", {"a": "x", "b": "x"}).inverse()

    def test_plan_follows_the_tables_of_names(self):
        plan = migration.plan(1, 2, {"reveils": ["id", "etat", "fait_le"],
                                     "blocs_propositions": ["motif", "raison"]})
        kinds = [type(s).__name__ for s in plan.steps]
        self.assertEqual(kinds[0], "ConvertValues")
        self.assertEqual(kinds[-1], "RenameTable")
        self.assertIn(RenameTable("reveils", "wakeups"), plan.steps)
        self.assertIn(RenameColumn("reveils", "etat", "state"), plan.steps)
        self.assertIn(RenameColumn("blocs_propositions", "raison", "decision_reason"), plan.steps)


class RewriteTest(unittest.TestCase):
    def test_only_the_literals_of_the_column(self):
        sql = ("CREATE TABLE t (a TEXT DEFAULT 'x' CHECK (a IN ('x','y')), "
               "b TEXT CHECK (b IN ('x')), CHECK (a NOT IN ('y') OR b = 'x'), "
               "CHECK (a != 'x'))")
        self.assertEqual(
            migration.rewrite_literals(sql, "a", {"x": "X", "y": "Y"}),
            "CREATE TABLE t (a TEXT DEFAULT 'X' CHECK (a IN ('X','Y')), "
            "b TEXT CHECK (b IN ('x')), CHECK (a NOT IN ('Y') OR b = 'x'), "
            "CHECK (a != 'X'))")

    def test_add_column_and_unique_steps_invert_cleanly(self):
        add = AddColumn("quota_history", "scope", "TEXT NOT NULL DEFAULT ''")
        self.assertEqual(add.inverse(), DropColumn("quota_history", "scope", "TEXT NOT NULL DEFAULT ''"))
        self.assertEqual(add.inverse().inverse(), add)

        uniq = AddColumnToUnique(
            "quotas", "scope", "TEXT NOT NULL DEFAULT '' CHECK (length(scope) <= 40)",
            ("tool_account_id", "window"), ("tool_account_id", "scope", "window"))
        self.assertIsInstance(uniq.inverse(), DropColumnFromUnique)
        self.assertEqual(uniq.inverse().inverse(), uniq)

    def test_rewrite_add_and_drop_column_unique_round_trip(self):
        base = (
            'CREATE TABLE quotas (id INTEGER PRIMARY KEY, "tool_account_id" INTEGER NOT NULL, '
            '"window" TEXT NOT NULL, machine TEXT, UNIQUE ("tool_account_id", "window")) STRICT'
        )
        added = migration.rewrite_add_column_unique(
            base, "scope", "TEXT NOT NULL DEFAULT '' CHECK (length(scope) <= 40)",
            ("tool_account_id", "window"), ("tool_account_id", "scope", "window"))
        self.assertIn('"scope" TEXT NOT NULL DEFAULT \'\' CHECK (length(scope) <= 40)', added)
        self.assertIn('UNIQUE ("tool_account_id", "scope", "window")', added)
        restored = migration.rewrite_drop_column_unique(
            added, "scope", ("tool_account_id", "window"), ("tool_account_id", "scope", "window"))
        self.assertEqual(restored, base)

    def test_add_and_remove_check_value_round_trip(self):
        step = AddCheckValue("inventory_choices", "kind", "repository_zdr")
        self.assertEqual(step.inverse(), RemoveCheckValue("inventory_choices", "kind", "repository_zdr"))
        self.assertEqual(step.inverse().inverse(), step)

        base = (
            'CREATE TABLE "inventory_choices" (id INTEGER PRIMARY KEY, '
            '"kind" TEXT NOT NULL CHECK ("kind" IN (\'outil\',\'racine\',\'compte\',\'depot\',\'racine_confiance\')), '
            '"state" TEXT NOT NULL CHECK ("state" IN (\'confirme\',\'exclu\'))) STRICT'
        )
        widened = migration.rewrite_add_check_value(base, "kind", "repository_zdr")
        self.assertIn("'racine_confiance','repository_zdr')", widened)
        self.assertIn("'confirme','exclu'", widened)
        restored = migration.rewrite_remove_check_value(widened, "kind", "repository_zdr")
        self.assertEqual(restored, base)
        with self.assertRaises(MigrationError):
            migration.rewrite_add_check_value(widened, "kind", "repository_zdr")
        with self.assertRaises(MigrationError):
            migration.rewrite_remove_check_value(base, "kind", "repository_zdr")

    def test_create_and_drop_table_steps_invert_cleanly(self):
        step = CreateTable(
            "demo_items",
            "CREATE TABLE demo_items (id INTEGER PRIMARY KEY) STRICT",
            ("CREATE INDEX ix_demo_items ON demo_items(id)",),
        )
        inv = step.inverse()
        self.assertIsInstance(inv, DropTable)
        self.assertEqual(inv.inverse(), step)

    def test_directory_session_lifecycle_migration_109_to_110_inverts_cleanly(self):
        from sentinel_agora.v2.compat import migrations

        m = migrations.DIRECTORY_SESSION_LIFECYCLE
        self.assertEqual((m.from_version, m.to_version), (109, 110))
        for step in m.steps:
            self.assertEqual(step.inverse().inverse(), step)

    def test_tool_account_choices_migration_110_to_111_inverts_cleanly(self):
        from sentinel_agora.v2.compat import migrations

        m = migrations.TOOL_ACCOUNT_CHOICES
        self.assertEqual((m.from_version, m.to_version), (110, 111))
        for step in m.steps:
            self.assertEqual(step.inverse().inverse(), step)

    def test_repository_disputes_and_merges_migration_112_to_113_inverts_cleanly(self):
        from sentinel_agora.v2.compat import migrations

        m = migrations.REPOSITORY_DISPUTES_AND_MERGES
        self.assertEqual((m.from_version, m.to_version), (112, 113))
        for step in m.steps:
            self.assertEqual(step.inverse().inverse(), step)

    def test_repository_measured_and_drifts_migration_113_to_114_inverts_cleanly(self):
        from sentinel_agora.v2.compat import migrations

        m = migrations.REPOSITORY_MEASURED_AND_DRIFTS
        self.assertEqual((m.from_version, m.to_version), (113, 114))
        for step in m.steps:
            self.assertEqual(step.inverse().inverse(), step)

    def test_repository_sharing_and_services_migration_114_to_115_inverts_cleanly(self):
        from sentinel_agora.v2.compat import migrations

        m = migrations.REPOSITORY_SHARING_AND_SERVICES
        self.assertEqual((m.from_version, m.to_version), (114, 115))
        self.assertEqual(len(m.steps), 2)
        for step in m.steps:
            self.assertEqual(step.inverse().inverse(), step)

    def test_repository_mandates_migration_115_to_116_inverts_cleanly(self):
        from sentinel_agora.v2.compat import migrations

        m = migrations.REPOSITORY_MANDATES
        self.assertEqual((m.from_version, m.to_version), (115, 116))
        self.assertEqual(migrations.LATEST, 116)
        self.assertEqual(len(m.steps), 1)
        for step in m.steps:
            self.assertEqual(step.inverse().inverse(), step)


if __name__ == "__main__":
    unittest.main()
