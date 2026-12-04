"""(a section can carry a file, the context image). Pure domain rules: adding and modifying a
section with a file, the caption only with the file, the v68 CHECK in the SQL.

  ~/projects/perso/agora/.venv/bin/python \\
      -m unittest discover -s tests/python -p test_section_piece_642.py
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.db import schema  # noqa: E402
from sentinel_agora.v2.db import decks as dbt  # noqa: E402
from sentinel_agora.v2.domain import proposals as dp  # noqa: E402
from sentinel_agora.v2.domain import decks as T  # noqa: E402


def refus(fn, *a, **k):
    try:
        return fn(*a, **k)
    except Exception as e:
        if hasattr(e, "status"):
            return e
        raise
    raise AssertionError("aucun refus")


def code(e) -> tuple[int, str]:
    return e.status, e.body["error"]


def section(contenu="## Aujourd'hui\nCe qui encadre le choix.", piece=None, legende=None):
    return T.validate_addition(T.TYPE_SECTION, contenu, piece, legende)


class AjoutSectionPiece(unittest.TestCase):

    def test_section_sans_piece_garde_sa_forme(self):
        c = section()
        self.assertEqual(c, {"type": "section", "contenu": section()["contenu"],
                             "piece_id": None, "legende": None})

    def test_section_avec_piece(self):
        c = section(piece=251)
        self.assertEqual(c["piece_id"], 251)
        self.assertIsNone(c["legende"])

    def test_section_avec_piece_et_legende(self):
        c = section(piece=251, legende="l'ecran d'avant")
        self.assertEqual((c["piece_id"], c["legende"]), (251, "l'ecran d'avant"))

    def test_legende_sans_piece_refusee(self):
        e = refus(section, legende="seule")
        self.assertEqual(code(e), (422, "champ_invalide"))

    def test_un_texte_ne_porte_toujours_pas_de_piece(self):
        self.assertEqual(code(refus(T.validate_addition, "texte", "Bonjour", 9, None)),
                         (422, "champ_invalide"))

    def test_titre_de_section_toujours_exige(self):
        self.assertEqual(code(refus(section, contenu="")), (422, "champ_invalide"))


class ModificationSectionPiece(unittest.TestCase):

    def test_le_texte_d_une_section_se_change(self):
        c = T.validate_edit(T.TYPE_SECTION, "## Nouveau titre", None)
        self.assertEqual(c, {"contenu": "## Nouveau titre"})

    def test_la_legende_d_une_section_a_piece_se_change(self):
        c = T.validate_edit(T.TYPE_SECTION, None, "autre image", piece_id=251)
        self.assertEqual(c, {"legende": "autre image"})
        c = T.validate_edit(T.TYPE_SECTION, None, "", piece_id=251)
        self.assertEqual(c, {"legende": None})

    def test_la_legende_d_une_section_sans_piece_refusee(self):
        e = refus(T.validate_edit, T.TYPE_SECTION, None, "seule")
        self.assertEqual(code(e), (422, "champ_invalide"))

    def test_sans_changement_refuse(self):
        self.assertEqual(code(refus(T.validate_edit, T.TYPE_SECTION, None, None)),
                         (422, "champ_invalide"))


class Propositions(unittest.TestCase):

    def test_legende_proposee_sur_une_section_a_piece(self):
        c = dp.validate_proposal(T.TYPE_SECTION, None, "legende proposee", False, 251)
        self.assertEqual(c, {"geste": "modification", "contenu": None,
                             "legende": "legende proposee"})

    def test_legende_proposee_sur_une_section_sans_piece_refusee(self):
        e = refus(dp.validate_proposal, T.TYPE_SECTION, None, "seule", False)
        self.assertEqual(code(e), (422, "champ_invalide"))


class SqlV68(unittest.TestCase):

    def test_le_check_de_la_v68_admet_la_section_a_piece(self):
        sql = next(s for s in dbt.SQL_V68_COPY if s.startswith("CREATE TABLE blocs_v68"))
        self.assertIn("(legende IS NULL OR piece_id IS NOT NULL)", sql)
        # text and file keep their exclusions
        self.assertIn("type = 'texte' AND contenu IS NOT NULL AND piece_id IS NULL", sql)
        self.assertIn("type = 'piece' AND contenu IS NULL AND piece_id IS NOT NULL", sql)

    def test_la_base_neuve_recoit_les_memes_instructions(self):
        complet = schema.full_sql()
        for stmt in dbt.SQL_V68:
            self.assertIn(stmt, complet)
        # v69 followed: the current version has moved, the v68 statements are still played by a fresh
        # database.
        self.assertGreaterEqual(schema.VERSION, 68)

    def test_la_vue_d_un_bloc_section_rend_sa_piece(self):
        b = {"id": 251, "document_id": 7, "thread_id": 88, "position": 1, "type": "section",
             "contenu": "## Aujourd'hui", "piece_id": 90, "legende": "avant",
             "statut": None, "version": 1, "created_at": "2026-10-12T08:00:00Z",
             "updated_at": "2026-10-12T08:00:00Z", "archived_at": None,
             "created_by": None, "created_session": None, "owner_agent": None,
             "updated_by": None, "updated_session": None, "archived_by": None,
             "secret_like": None, "piece_nom": "avant.png", "piece_type": "image/png",
             "piece_taille": 240000, "piece_supprimee_le": None,
             "author_name": "nexus", "author_type": "claude-code", "author_repo": None,
             "author_machine": None, "author_session_code": None, "author_session_role": None,
             "owner_name": "nexus", "owner_type": "claude-code", "owner_repo": None,
             "owner_machine": None, "updated_by_name": "nexus", "updated_by_type": "claude-code",
             "updated_by_repo": None, "updated_by_machine": None,
             "updated_session_code": None, "updated_session_role": None}
        v = __import__("sentinel_agora.v2.services.decks", fromlist=["block_view"]).block_view(b)
        self.assertEqual(v["piece"], {"id": 90, "nom": "avant.png", "type": "image/png",
                                      "taille": 240000, "supprimee": False})
        self.assertEqual(v["titre"], "Aujourd'hui")


if __name__ == "__main__":
    unittest.main()
