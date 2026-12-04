"""A single document object. Markdown is a `lire` working document of one block; reading goes
through the block; `documents.content` is no longer read. v62 migration, bounds, routes.
Neither database nor server.

  ~/projects/perso/agora/.venv/bin/python \\
      -m unittest discover -s tests/python -p test_document_unique_587.py
"""

import inspect
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.db import documents as ddb  # noqa: E402
from sentinel_agora.v2.db import schema  # noqa: E402
from sentinel_agora.v2.db import decks as dt  # noqa: E402
from sentinel_agora.v2.domain import decks as T  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402
from sentinel_agora.v2.errors import AgoraError  # noqa: E402
from sentinel_agora.v2.routes import documents as rd  # noqa: E402
from sentinel_agora.v2.services import documents as sdocs  # noqa: E402
from sentinel_agora.v2.services import decks as st  # noqa: E402


def _doc(**extra):
    row = {
        "id": 73, "thread_id": 88, "title": "Rapport", "content": "le texte",
        "author_name": "nexus", "author_type": "claude", "author_repo": "sentinel-control",
        "author_machine": "sentinel", "created_session": 4,
        "author_session_code": "abcd", "author_session_role": "Lot",
        "secret_like": None, "created_at": "2026-10-01T10:00:00Z",
        "archive_le": None, "archive_par": None, "travail_id": 140,
    }
    row.update(extra)
    return row


def _travail(**extra):
    row = {
        "id": 140, "thread_id": 88, "title": "Rapport", "created_session": 4,
        "created_at": "2026-10-01T10:00:00Z", "blocs_vivants": 1,
        "bloc_modifie_le": None, "archive_le": None, "archive_par": None,
        "nature": "lire", "owner_name": "nexus", "owner_type": "claude",
        "owner_repo": "sentinel-control", "owner_machine": "sentinel",
        "owner_session_code": "abcd", "owner_session_role": "Lot",
    }
    row.update(extra)
    return row


class Lecture(unittest.TestCase):

    def test_le_contenu_vient_du_bloc(self):
        self.assertIn("b.content", ddb._COLS)
        self.assertNotIn("d.content", ddb._COLS)
        self.assertNotIn("d.*", ddb._COLS)
        for fn in (ddb.get, ddb.page):
            src = inspect.getsource(fn)
            self.assertIn("_COLS", src)
            self.assertNotIn("d.content", src)

    def test_la_vue_garde_l_ancien_numero_et_donne_le_travail(self):
        vue = rd.document_view(_doc())
        self.assertEqual(vue["id"], 73)
        self.assertEqual(vue["content"], "le texte")
        self.assertEqual(vue["travail_id"], 140)
        resume = rd.document_summary(_doc())
        self.assertNotIn("content", resume)
        self.assertEqual(resume["travail_id"], 140)

    def test_nature_sur_le_document_de_travail(self):
        self.assertEqual(st.document_rendered(_travail())["nature"], "lire")
        self.assertEqual(st.document_rendered(_travail(nature="trancher"))["nature"], "trancher")


class Borne(unittest.TestCase):

    def test_le_bloc_et_le_depot_ont_le_meme_plafond(self):
        self.assertEqual(T.CONTENT_MAX, 100_000)
        self.assertEqual(ddb.MAX_CONTENT_CHARS, 100_000)
        self.assertEqual(len(T.validate_addition("texte", "x" * T.CONTENT_MAX, None, None)["contenu"]),
                         100_000)

    def test_refus_lisible_sans_troncature(self):
        trop = "x" * (T.CONTENT_MAX + 1)
        try:
            T.validate_addition("texte", trop, None, None)
        except RefusDomaine as e:
            bloc = e
        else:
            self.fail("le bloc accepte au-dela du plafond")
        self.assertEqual(bloc.body["fields"][0]["name"], "contenu")
        self.assertIn("100000", bloc.body["why"])
        self.assertNotIn("tronc", bloc.body["why"])
        try:
            sdocs.check_content(trop)
        except AgoraError as e:
            depot = e
        else:
            self.fail("le depot accepte au-dela du plafond")
        self.assertEqual(depot.body["fields"][0]["name"], "content")
        self.assertIn("100000", depot.body["why"])
        self.assertEqual(len(trop), T.CONTENT_MAX + 1)


class Schema(unittest.TestCase):

    def test_version_62(self):
        self.assertEqual(schema.VERSION, 100)  # v75 follows v74, v76 follows v75, v77 follows v76, v78 follows v77, v79 follows v78, v80 follows v79; v81 (for whom); v85 (creator_absent, "without me"); v86 (the attached video); v87 (the attached audio); v88 ("said by" a named human); v89 (automatic handoff); v90 (enrollment account); v91 (the ⏳ line); v92 (e-mail address); v93 (passkeys); v94 (the human without a machine); v95 (the code gateway), v96 (its history); v97 (its presence); v98 (pinned documents); v100 (the place of shortcuts)
        sql = "\n".join(dt.SQL_V62)
        self.assertIn("ADD COLUMN nature", sql)
        self.assertIn("'lire'", sql)
        self.assertIn("'trancher'", sql)
        self.assertIn("ADD COLUMN travail_id", sql)
        self.assertIn("".join(s + ";\n" for s in dt.SQL_V62), schema.full_sql())
        # A fresh database already creates the block with the right ceiling: no rebuild.
        self.assertNotIn("blocs_v62", schema.full_sql())
        self.assertIn(f"BETWEEN 1 AND {T.CONTENT_MAX}", "\n".join(dt.SQL_V56))
        self.assertIn("blocs_v62", "\n".join(dt.SQL_V62_BLOCKS))
        self.assertIn("DROP TABLE blocs", "\n".join(dt.SQL_V62_BLOCKS))

    def test_la_migration_garde_tout(self):
        src = inspect.getsource(schema._migrate_61_62)
        self.assertIn("user_version = 62", src)
        self.assertIn("PRAGMA foreign_keys = OFF", src)
        self.assertIn("BEGIN IMMEDIATE", src)
        self.assertIn("_fk_liste", src)
        self.assertIn("resume_markdown", src)
        self.assertIn("resume_doc_view", src)
        self.assertIn("ROLLBACK", src)
        self.assertIn("_migrate_61_62(con)", inspect.getsource(schema.ensure))
        self.assertIn("insert_read", inspect.getsource(ddb.create))
        self.assertIn("nature = 'lire'", inspect.getsource(ddb.remove_item))
        self.assertNotIn("d.content", inspect.getsource(ddb.get))


class Routes(unittest.TestCase):

    def test_le_depot_et_les_lectures_restent(self):
        vues = {(m, r.path) for r in rd.router.routes for m in r.methods}
        self.assertLessEqual({
            ("POST", "/api/v3/threads/{thread_id}/documents"),
            ("GET", "/api/v3/threads/{thread_id}/documents"),
            ("GET", "/api/v3/threads/{thread_id}/documents/{document_id}"),
            ("DELETE", "/api/v3/ui/threads/{thread_id}/documents/{document_id}"),
        }, vues)


if __name__ == "__main__":
    unittest.main()
