""""Resolved": a remark, on a block or global, is resolved and reopened. The human (any remark),
the agent author of the remark or the owner of the block (of the document, for a global one);
otherwise 403 `pas_auteur`. Already in the target state: nothing changes, `deja: true`. Pure
rules, views, schema, routes and grammar: neither database nor server (the migration is proven
on a copy of the database).

  ~/projects/perso/agora/.venv/bin/python \\
      -m unittest discover -s tests/python -p test_resolue_634.py
"""

import inspect
import json
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.db import schema  # noqa: E402
from sentinel_agora.v2.db import decks as dbt  # noqa: E402
from sentinel_agora.v2.domain import resolution as R  # noqa: E402
from sentinel_agora.v2.routes import decks as rt  # noqa: E402
from sentinel_agora.v2.services import decks as st  # noqa: E402

GRAMMAIRE = Path(__file__).resolve().parents[2] / "connector" / "grammaire.json"


class Droits(unittest.TestCase):

    def test_l_humain_toute_remarque(self):
        self.assertTrue(R.can(True, 1, 2, 3))
        self.assertTrue(R.can(True, None, None, None))

    def test_l_auteur_de_la_remarque(self):
        self.assertTrue(R.can(False, 7, 7, 3))

    def test_le_proprietaire_du_bloc_ou_du_document(self):
        self.assertTrue(R.can(False, 3, 7, 3))

    def test_un_autre_agent(self):
        self.assertFalse(R.can(False, 9, 7, 3))
        self.assertFalse(R.can(False, None, None, None))

    def test_le_refus(self):
        e = R.not_author_refusal(88, 5, R.RESOLVE)
        self.assertEqual((e.status, e.body["error"]), (403, "pas_auteur"))
        self.assertEqual(R.unknown_refusal(88, 5).status, 404)


class Deja(unittest.TestCase):

    def test_resoudre(self):
        self.assertFalse(R.already(R.RESOLVE, None))
        self.assertTrue(R.already(R.RESOLVE, "2026-10-10T14:00:00Z"))

    def test_rouvrir(self):
        self.assertTrue(R.already(R.REOPEN, None))
        self.assertFalse(R.already(R.REOPEN, "2026-10-10T14:00:00Z"))

    def test_geste_inconnu(self):
        with self.assertRaises(ValueError):
            R.already("effacer", None)


def _remarque(**k) -> dict:
    r = {"id": 5, "bloc_id": 412, "texte": "flou", "par_session": None, "le": "t",
         "secret_like": None, "ancre": None}
    r.update(k)
    return r


class Vues(unittest.TestCase):

    def test_ouverte(self):
        for vue in (st.remark_view, st.remark_thread_view):
            v = vue(_remarque())
            self.assertIsNone(v["resolue_le"])
            self.assertIsNone(v["resolue_par"])

    def test_resolue(self):
        for vue in (st.remark_view, st.remark_thread_view):
            v = vue(_remarque(resolue_le="2026-10-10T14:00:00Z", resolue_par="Clara"))
            self.assertEqual((v["resolue_le"], v["resolue_par"]),
                             ("2026-10-10T14:00:00Z", "Clara"))


class Schema(unittest.TestCase):

    def test_deux_colonnes_dans_la_v67(self):
        # v68 then v69 followed: the current version has moved, the ALTERs of v67 are still played by a
        # fresh database.
        self.assertGreaterEqual(schema.VERSION, 67)
        sql = "\n".join(dbt.SQL_V67)
        for col in ("resolue_le", "resolue_par"):
            self.assertIn(f"ALTER TABLE blocs_remarques ADD COLUMN {col} TEXT", sql)
            self.assertIn(("blocs_remarques", col), schema.COLONNES_V67)
        self.assertIn("".join(s + ";\n" for s in dbt.SQL_V67), schema.full_sql())

    def test_meme_migration(self):
        src = inspect.getsource(schema._migrate_66_67)
        for attendu in ("travail.SQL_V67", "affichage.SQL_V67", "COLONNES_V67",
                        "blocs_remarques", "user_version = 67", "ROLLBACK"):
            self.assertIn(attendu, src)
        self.assertIn("blocs_remarques", schema._VOISINES_V67)

    def test_ecriture_conditionnelle(self):
        src = inspect.getsource(dbt.set_resolution)
        self.assertIn("resolved_on IS NULL", src)
        self.assertIn("resolved_on IS NOT NULL", src)
        self.assertIn("rowcount", src)


class Routes(unittest.TestCase):

    def test_quatre_portes(self):
        chemins = {r.path for r in rt.router.routes}
        for porte in ("/api/v3/threads/{thread_id}", "/api/v3/ui/threads/{thread_id}"):
            for geste in ("resolve", "reopen"):
                self.assertIn(f"{porte}/remarks/{{remark_id}}/{geste}", chemins)

    def test_sans_corps(self):
        rt.EmptyBody()
        with self.assertRaises(Exception):
            rt.EmptyBody(motif="x")


class Grammaire(unittest.TestCase):

    def test_gestes_du_bloc(self):
        g = json.loads(GRAMMAIRE.read_text(encoding="utf-8"))
        bloc = next(c for c in g["commandes"] if c["nom"] == "bloc")
        choix = bloc["args"][0]["choix"]
        for geste in R.OPERATIONS:
            self.assertIn(geste, choix)
        self.assertIn("agora block resolve", bloc["exemple"])
        self.assertIn("(resolved)", bloc["exemple"])


if __name__ == "__main__":
    unittest.main()
