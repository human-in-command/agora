"""Global remark on a working document, and single list of remarks (global and per block) in
chronological order. An archived document refuses a new remark. Pure rules, schema and routes:
neither database nor server.

Remarks have no replies.

  ~/projects/perso/agora/.venv/bin/python \\
      -m unittest discover -s tests/python -p test_remarque_document_608.py
"""

import inspect
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.db import decks as dbt  # noqa: E402
from sentinel_agora.v2.domain import decks as T  # noqa: E402
from sentinel_agora.v2.presentation.breadcrumbs import ARIANE_LINE_MAX  # noqa: E402
from sentinel_agora.v2.services import decks as st  # noqa: E402


def _ligne(**extra):
    row = {
        "id": 7, "bloc_id": None, "texte": "à revoir dans l'ensemble",
        "le": "2026-10-10T00:20:00Z", "par_session": 3,
        "par_name": "nexus", "par_type": "claude", "par_repo": "sentinel-control",
        "par_machine": "sentinel", "par_session_code": "abcd", "par_session_role": "Lot",
        "secret_like": None,
    }
    row.update(extra)
    return row


class Liste(unittest.TestCase):

    def test_globale_sans_bloc(self):
        vue = st.remark_thread_view(_ligne())
        self.assertEqual(vue["id"], 7)
        self.assertIsNone(vue["bloc"])
        self.assertEqual(vue["texte"], "à revoir dans l'ensemble")
        self.assertEqual(vue["created_at"], "2026-10-10T00:20:00Z")
        self.assertEqual(vue["auteur"]["handle"], "nexus@sentinel")
        self.assertEqual(vue["auteur"]["session_role"], "Lot")
        self.assertNotIn("reponses", vue)

    def test_de_bloc(self):
        vue = st.remark_thread_view(_ligne(bloc_id=412))
        self.assertEqual(vue["bloc"], 412)
        self.assertNotIn("reponses", vue)

    def test_ordre_chronologique_par_document(self):
        src = inspect.getsource(dbt.page_remarks)
        self.assertIn("ORDER BY r.id", src)
        self.assertIn("r.document_id", src)
        self.assertIn("document_id", inspect.getsource(st.page_remarks))


class Reveil(unittest.TestCase):

    def test_ligne_pour_l_auteur_du_document(self):
        ligne = T.line_remark_globale("Clara", 12, 88, "Plan de recette")
        self.assertIn("Remarque de Clara sur ton assemblage #12", ligne)
        self.assertIn("agora assemblage lire 88 12", ligne)
        self.assertTrue(ligne.endswith("GET /v2/threads/88"))
        self.assertLessEqual(len(T.line_remark_globale("x" * 50, 12, 88, "s" * 400)),
                             ARIANE_LINE_MAX)

    def test_l_auteur_du_document_et_la_releve(self):
        src = inspect.getsource(st.remark_on_document)
        self.assertIn('d["owner_agent"]', src)
        self.assertIn('d["created_session"]', src)
        self.assertIn("line_remark_globale", src)
        self.assertIn("_freeze", src)
        self.assertIn("_warn", src)
        # Nobody if it is the author: the common rule (qui_reveiller).
        self.assertIsNone(T.whom_to_wake(5, 50, 5, [70], [(50, False), (70, True)]))

    def test_une_remarque_de_bloc_passe_aussi_par_le_gel(self):
        self.assertIn("_freeze", inspect.getsource(st.remark_on))


class Schema(unittest.TestCase):

    def test_version_61(self):
        from sentinel_agora.v2.db import schema
        from sentinel_agora.v2.db import decks as dt
        self.assertEqual(schema.VERSION, 100)  # v75 follows v74, v76 follows v75, v77 follows v76, v78 follows v77, v79 follows v78, v80 follows v79; v81 (for whom); v85 (creator_absent, "without me"); v86 (the attached video); v87 (the attached audio); v88 ("said by" a named human); v89 (automatic handoff); v90 (enrollment account); v91 (the ⏳ line); v92 (e-mail address); v93 (passkeys); v94 (the human without a machine); v95 (the code gateway), v96 (its history); v97 (its presence); v98 (pinned documents); v100 (the place of shortcuts)
        sql = "\n".join(dt.SQL_V61)
        self.assertIn("bloc_id         INTEGER REFERENCES blocs(id)", sql)
        self.assertNotIn("bloc_id         INTEGER NOT NULL", sql)
        self.assertIn("document_id     INTEGER NOT NULL REFERENCES documents_travail(id)", sql)
        self.assertIn("JOIN blocs b ON b.id = r.bloc_id", sql)
        self.assertIn("ix_blocs_remarques_document", sql)
        bloc = "".join(s + ";\n" for s in dt.SQL_V61)
        self.assertIn(bloc, schema.full_sql())
        src = inspect.getsource(schema._migrate_60_61)
        self.assertIn("user_version = 61", src)
        self.assertIn("SQL_V61", src)
        self.assertIn("BEGIN IMMEDIATE", src)
        self.assertIn("_migrate_60_61(con)", inspect.getsource(schema.ensure))


class Routes(unittest.TestCase):

    def _vues(self):
        from sentinel_agora.v2.routes import decks as rt
        return {(m, r.path): r for r in rt.router.routes for m in r.methods}

    def test_portes(self):
        from sentinel_agora.v2.auth import require_operator, require_session, \
            require_session_or_operator
        vues = self._vues()
        get_ = ("GET", "/api/v3/threads/{thread_id}/decks/{document_id}/remarks")
        post = ("POST", "/api/v3/threads/{thread_id}/decks/{document_id}/remarks")
        ui = ("POST", "/api/v3/ui/threads/{thread_id}/decks/{document_id}/remarks")
        self.assertIn(get_, vues)
        self.assertIn(post, vues)
        self.assertIn(ui, vues)
        self.assertNotIn(
            ("GET", "/api/v3/ui/threads/{thread_id}/decks/{document_id}/remarks"), vues)

        def deps(cle):
            return [d.call for d in vues[cle].dependant.dependencies]

        self.assertIn(require_session_or_operator, deps(get_))
        self.assertIn(require_session, deps(post))
        self.assertIn(require_operator, deps(ui))

    def test_meme_corps(self):
        from sentinel_agora.v2.routes import decks as rt
        self.assertTrue(rt.RemarkBody.model_fields["body"].is_required())
        self.assertEqual(set(rt.RemarkBody.model_fields), {"body", "anchor", "reply_ref"})


if __name__ == "__main__":
    unittest.main()
