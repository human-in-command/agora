"""Part 1: working documents made of blocks: model and gestures.

Pure rules (`domain/decks.py`): bounds of title, text and caption, shape of an addition and a
modification according to the block type, expected version (409 `version_perimee` returning
the current state), archived block, rights (block owner; move: the document's owner too),
order after an addition or a move. Then the shape of the v56 schema (SQL text, without opening
a database) and the route registration. Neither database nor server.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_travail_565.py
"""

import inspect
import sys
import unittest
from pathlib import Path


sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import decks as T  # noqa: E402
from sentinel_agora.v2.domain import events as ev  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402


def refus(fn, *a, **k) -> RefusDomaine:
    try:
        fn(*a, **k)
    except RefusDomaine as e:
        return e
    raise AssertionError("aucun refus")


class Titre(unittest.TestCase):

    def test_espaces_replies(self):
        self.assertEqual(T.clean_title("  Plan   de\nrecette "), "Plan de recette")

    def test_vide_ou_trop_long(self):
        for raw in ("", "   ", "x" * (T.TITLE_MAX + 1)):
            with self.subTest(n=len(raw)):
                e = refus(T.clean_title, raw)
                self.assertEqual((e.status, e.body["error"]), (422, "champ_invalide"))
                self.assertEqual(e.body["fields"][0]["name"], "title")


class Ajout(unittest.TestCase):

    def test_texte(self):
        self.assertEqual(T.validate_addition("texte", "## Besoin\nUn texte.", None, None),
                         {"type": "texte", "contenu": "## Besoin\nUn texte.",
                          "piece_id": None, "legende": None})

    def test_texte_garde_les_octets(self):
        brut = "  a\n\n  b  \n"
        self.assertEqual(T.validate_addition("texte", brut, None, None)["contenu"], brut)

    def test_texte_vide_ou_trop_long(self):
        for raw in (None, "", " \n\t", "x" * (T.CONTENT_MAX + 1)):
            with self.subTest(raw=(raw or "")[:5]):
                e = refus(T.validate_addition, "texte", raw, None, None)
                self.assertEqual(e.body["fields"][0]["name"], "contenu")

    def test_texte_refuse_piece_et_legende(self):
        self.assertEqual(refus(T.validate_addition, "texte", "a", 3, None).body["fields"][0]["name"],
                         "piece")
        self.assertEqual(refus(T.validate_addition, "texte", "a", None, "x").body["fields"][0]["name"],
                         "legende")

    def test_piece_avec_legende(self):
        self.assertEqual(T.validate_addition("piece", None, 13, "  Capture   de l'écran "),
                         {"type": "piece", "contenu": None, "piece_id": 13,
                          "legende": "Capture de l'écran"})

    def test_piece_sans_legende(self):
        self.assertIsNone(T.validate_addition("piece", None, 13, "  ")["legende"])

    def test_piece_refuse_contenu_et_exige_la_piece(self):
        self.assertEqual(refus(T.validate_addition, "piece", "a", 13, None).body["fields"][0]["name"],
                         "contenu")
        self.assertEqual(refus(T.validate_addition, "piece", None, None, None).body["fields"][0]["name"],
                         "piece")

    def test_legende_trop_longue(self):
        e = refus(T.validate_addition, "piece", None, 1, "x" * (T.CAPTION_MAX + 1))
        self.assertEqual(e.body["fields"][0]["name"], "legende")

    def test_type_inconnu(self):
        self.assertEqual(refus(T.validate_addition, "image", "a", None, None).body["fields"][0]["name"],
                         "type")


class Modification(unittest.TestCase):

    def test_texte(self):
        self.assertEqual(T.validate_edit("texte", "neuf", None), {"contenu": "neuf"})

    def test_texte_refuse_legende_et_exige_le_contenu(self):
        self.assertEqual(refus(T.validate_edit, "texte", "a", "x").body["fields"][0]["name"],
                         "legende")
        self.assertEqual(refus(T.validate_edit, "texte", None, None).body["fields"][0]["name"],
                         "contenu")

    def test_piece_change_la_legende_ou_l_efface(self):
        self.assertEqual(T.validate_edit("piece", None, " Neuve "), {"legende": "Neuve"})
        self.assertEqual(T.validate_edit("piece", None, ""), {"legende": None})

    def test_piece_refuse_le_contenu_et_exige_la_legende(self):
        self.assertEqual(refus(T.validate_edit, "piece", "a", "x").body["fields"][0]["name"],
                         "contenu")
        self.assertEqual(refus(T.validate_edit, "piece", None, None).body["fields"][0]["name"],
                         "legende")


BLOC = {"id": 412, "thread_id": 88, "document_id": 7, "version": 4, "archived_at": None,
        "owner_agent": 5, "updated_by_name": "nexus"}


class Version(unittest.TestCase):

    def test_la_bonne_version_passe(self):
        T.check_version(BLOC, 4, {"id": 412, "version": 4})

    def test_ecart_409_avec_l_etat_courant(self):
        vue = {"id": 412, "version": 4, "contenu": "courant"}
        e = refus(T.check_version, BLOC, 3, vue)
        self.assertEqual((e.status, e.body["error"]), (409, "version_perimee"))
        self.assertEqual(e.body["bloc"], vue)
        self.assertEqual((e.body["version_attendue"], e.body["version_courante"]), (3, 4))
        self.assertIn("version 4", e.body["why"])
        self.assertIn("agora block read 88 412", e.body["what_to_do"])
        self.assertIn("--version 4", e.body["what_to_do"])

    def test_archive_409(self):
        e = refus(T.reject_si_archive, dict(BLOC, archived_at="2026-10-09T20:00:00Z"))
        self.assertEqual((e.status, e.body["error"]), (409, "bloc_archive"))
        T.reject_si_archive(BLOC)


class Droits(unittest.TestCase):

    def test_le_proprietaire_ecrit(self):
        self.assertTrue(T.can_write(5, 5))
        self.assertFalse(T.can_write(6, 5))
        self.assertFalse(T.can_write(None, 5))

    def test_deplacer_proprietaire_du_bloc_ou_du_document(self):
        self.assertTrue(T.can_move(5, owner_block=5, owner_doc=9))
        self.assertTrue(T.can_move(9, owner_block=5, owner_doc=9))
        self.assertFalse(T.can_move(6, owner_block=5, owner_doc=9))

    def test_refus_pas_proprietaire(self):
        e = T.refusal_not_owner(BLOC, "modifier")
        self.assertEqual((e.status, e.body["error"]), (403, "pas_proprietaire"))
        self.assertEqual((e.body["thread_id"], e.body["id"]), (88, 412))


class Ordre(unittest.TestCase):

    def test_insertion_en_fin_par_defaut(self):
        self.assertEqual(T.insertion_rank([3, 1, 2], None), 3)

    def test_insertion_en_tete_et_apres(self):
        self.assertEqual(T.insertion_rank([3, 1, 2], 0), 0)
        self.assertEqual(T.insertion_rank([3, 1, 2], 1), 2)

    def test_insertion_apres_un_inconnu(self):
        self.assertEqual(refus(T.insertion_rank, [3, 1], 9).body["fields"][0]["name"], "apres")

    def test_deplacer(self):
        self.assertEqual(T.order_after_move([1, 2, 3, 4], 4, 0), [4, 1, 2, 3])
        self.assertEqual(T.order_after_move([1, 2, 3, 4], 1, 3), [2, 3, 1, 4])
        self.assertEqual(T.order_after_move([1, 2, 3, 4], 2, 4), [1, 3, 4, 2])

    def test_deplacer_apres_soi_ou_un_inconnu(self):
        for apres in (2, 9):
            with self.subTest(apres=apres):
                e = refus(T.order_after_move, [1, 2, 3], 2, apres)
                self.assertEqual(e.body["fields"][0]["name"], "apres")

    def test_positions_denses(self):
        self.assertEqual(T.positions([4, 1, 2]), {4: 1, 1: 2, 2: 3})


class Ligne(unittest.TestCase):

    def test_ouverture_d_un_document_de_travail(self):
        self.assertEqual(
            ev.texte("document", {"par": "agent", "qui": "nexus@sentinel", "titre": "Plan",
                                  "travail": True}),
            'Deck "Plan" opened by nexus@sentinel')

    def test_depot_inchange(self):
        self.assertEqual(ev.texte("document", {"par": "agent", "qui": "x", "titre": "R"}),
                         'Document "R" deposited by x')


class Schema(unittest.TestCase):

    def test_version_56_et_tables(self):
        from sentinel_agora.v2.db import schema, decks as dt
        self.assertGreaterEqual(schema.VERSION, 56)  # part 2: v57 follows
        for t in ("documents_travail", "blocs", "blocs_versions"):
            self.assertIn(t, schema.TABLES)
            self.assertIn(f"CREATE TABLE {t} ", schema.full_sql())
        self.assertEqual(dt.TABLES_V56, ("documents_travail", "blocs", "blocs_versions"))
        bloc = "".join(s + ";\n" for s in dt.SQL_V56)
        self.assertEqual(schema.full_sql_v56(), schema.full_sql_v55() + bloc)

    def test_les_check_suivent_le_domaine(self):
        from sentinel_agora.v2.db import decks as dt
        sql = "\n".join(dt.SQL_V56)
        self.assertIn("type IN ('texte','piece')", sql)
        self.assertIn(f"length(title) BETWEEN 1 AND {T.TITLE_MAX}", sql)
        self.assertIn(f"length(contenu) BETWEEN 1 AND {T.CONTENT_MAX}", sql)
        self.assertIn(f"length(legende) BETWEEN 1 AND {T.CAPTION_MAX}", sql)
        # Welcome the following parts without rebuilding: section, status, owner, archive.
        for col in ("section", "statut", "owner_agent", "archived_at", "position"):
            self.assertIn(col, sql)

    def test_la_chaine_migre_55_vers_56(self):
        from sentinel_agora.v2.db import schema
        src = inspect.getsource(schema.ensure)
        self.assertIn("_migrate_55_56", src)
        self.assertIn("PRAGMA user_version = 56", inspect.getsource(schema._migrate_55_56))


class Routes(unittest.TestCase):

    def test_routes_enregistrees(self):
        from sentinel_agora.v2.routes import decks as rt
        vues = {(m, r.path) for r in rt.router.routes for m in r.methods}
        attendu = {
            ("POST", "/api/v3/threads/{thread_id}/decks"),
            ("GET", "/api/v3/threads/{thread_id}/decks"),
            ("GET", "/api/v3/threads/{thread_id}/decks/{document_id}"),
            ("POST", "/api/v3/threads/{thread_id}/decks/{document_id}/blocks"),
            ("GET", "/api/v3/threads/{thread_id}/blocks/{block_id}"),
            ("GET", "/api/v3/threads/{thread_id}/blocks/{block_id}/versions"),
            ("PATCH", "/api/v3/threads/{thread_id}/blocks/{block_id}"),
            ("POST", "/api/v3/threads/{thread_id}/blocks/{block_id}/move"),
            ("POST", "/api/v3/threads/{thread_id}/blocks/{block_id}/archive"),
        }
        self.assertLessEqual(attendu, vues)  # part 2: status and remarks are added

    def test_version_obligatoire_dans_les_corps(self):
        from sentinel_agora.v2.routes import decks as rt
        for corps in (rt.EditBody, rt.MoveBody, rt.ArchiveBody):
            with self.subTest(corps=corps.__name__):
                self.assertTrue(corps.model_fields["version"].is_required())

    def test_branchees_dans_l_application(self):
        from sentinel_agora.v2 import app
        self.assertIn("decks.router", inspect.getsource(app))


if __name__ == "__main__":
    unittest.main()
