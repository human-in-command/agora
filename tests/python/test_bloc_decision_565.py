"""Part 2: decision and remarks per block.

Pure rules (`domain/decks.py`): a block's status (`a_voir`, `retenu`, `ecarte`,
`a_refaire`), decided by the human alone (an agent gets a clear refusal); the remark on a
block (bounds); whom to wake up (the block's author only, never the one performing the
gesture) and the Ariane line that notifies them. Then the shape of the v57 schema (SQL text,
without opening a database), the route registration (agent and interface) and the
connector's grammar. Neither database nor server.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_bloc_decision_565.py
"""

import inspect
import json
import sys
import unittest
from pathlib import Path


sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import decks as T  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402
from sentinel_agora.v2.presentation.breadcrumbs import ARIANE_LINE_MAX  # noqa: E402


def refus(fn, *a, **k) -> RefusDomaine:
    try:
        fn(*a, **k)
    except RefusDomaine as e:
        return e
    raise AssertionError("aucun refus")


class Statut(unittest.TestCase):

    def test_les_quatre_statuts_et_le_neuf(self):
        self.assertEqual(T.STATUSES, ("a_voir", "retenu", "ecarte", "a_refaire"))
        self.assertEqual(T.STATUS_NEW, "a_voir")
        self.assertEqual(set(T.STATUS_LABELS), set(T.STATUSES))

    def test_le_geste_statut_s_ecrit_dans_l_historique(self):
        self.assertIn("statut", T.OPERATIONS)

    def test_valider(self):
        for s in T.STATUSES:
            self.assertEqual(T.validate_status(s), s)

    def test_inconnu(self):
        for raw in (None, "", "valide", "RETENU"):
            with self.subTest(raw=raw):
                e = refus(T.validate_status, raw)
                self.assertEqual((e.status, e.body["error"]), (422, "champ_invalide"))
                self.assertEqual(e.body["fields"][0]["name"], "statut")

    def test_un_agent_recoit_un_refus_clair(self):
        e = T.refusal_reserved_status(88, 412)
        self.assertEqual((e.status, e.body["error"]), (403, "statut_reserve_humain"))
        self.assertIn("human", e.body["why"])
        self.assertIn("agora block remark 88 412", e.body["what_to_do"])
        self.assertEqual((e.body["thread_id"], e.body["id"]), (88, 412))


class Remarque(unittest.TestCase):

    def test_bords_retires_texte_garde(self):
        self.assertEqual(T.clean_remark("  À reprendre :\n- le titre\n "),
                         "À reprendre :\n- le titre")

    def test_vide_ou_trop_long(self):
        for raw in (None, "", " \n ", "x" * (T.REMARK_MAX + 1)):
            with self.subTest(n=len(raw or "")):
                e = refus(T.clean_remark, raw)
                self.assertEqual(e.body["fields"][0]["name"], "texte")

    def test_au_plafond(self):
        self.assertEqual(len(T.clean_remark("x" * T.REMARK_MAX)), T.REMARK_MAX)


class QuiReveiller(unittest.TestCase):
    """`qui_reveiller(author, the author's session, caller, rows)`: `rows`, the author's
    participations in the thread (None: the whole agent, otherwise one session).
    """

    def test_soi_meme_personne(self):
        self.assertIsNone(T.whom_to_wake(5, 50, 5, [None]))

    def test_auteur_parti_du_fil_personne(self):
        self.assertIsNone(T.whom_to_wake(5, 50, 9, []))

    def test_la_session_qui_a_ecrit_le_bloc(self):
        self.assertEqual(T.whom_to_wake(5, 50, 9, [51, 50]), (5, 50))

    def test_participation_de_l_agent_entier(self):
        self.assertEqual(T.whom_to_wake(5, 50, 9, [None]), (5, None))
        self.assertEqual(T.whom_to_wake(5, 50, 9, [51, None]), (5, None))

    def test_une_autre_session_de_l_auteur(self):
        self.assertEqual(T.whom_to_wake(5, 50, 9, [53, 52]), (5, 52))

    def test_humain_appelant(self):
        # The human (their human row) is never the author of a block.
        self.assertEqual(T.whom_to_wake(5, None, 2, [None]), (5, None))


class Lignes(unittest.TestCase):

    def test_remarque(self):
        self.assertEqual(
            T.line_remark("Clara", 412, 88, "Plan de recette"),
            "Remarque de Clara sur ton bloc #412, fil #88 « Plan de recette » — "
            "agora bloc lire 88 412 : GET /v2/threads/88")

    def test_statut(self):
        self.assertEqual(
            T.line_status("Clara", 412, "a_refaire", 88, "Plan"),
            "Clara a mis ton bloc #412 « à refaire », fil #88 « Plan » — "
            "agora bloc lire 88 412 : GET /v2/threads/88")

    def test_bornees(self):
        for ligne in (T.line_remark("x" * 50, 412, 88, "s" * 400),
                      T.line_status("x" * 50, 412, "ecarte", 88, "s" * 400)):
            self.assertLessEqual(len(ligne), ARIANE_LINE_MAX)
            self.assertTrue(ligne.endswith("agora bloc lire 88 412 : GET /v2/threads/88"))


class Schema(unittest.TestCase):

    def test_version_57(self):
        from sentinel_agora.v2.db import schema, decks as dt
        self.assertGreaterEqual(schema.VERSION, 57)  # v58 follows
        self.assertIn("blocs_remarques", schema.TABLES)
        self.assertEqual(dt.TABLES_V57, ("blocs_remarques",))
        bloc = "".join(s + ";\n" for s in dt.SQL_V57)
        # v60 (archive columns) is added after.
        self.assertTrue(schema.full_sql().startswith(schema.full_sql_v56() + bloc))

    def test_le_bloc_v57(self):
        from sentinel_agora.v2.db import decks as dt
        sql = "\n".join(dt.SQL_V57)
        # The history knows the `statut` gesture and keeps the status of each version; older blocks
        # become `a_voir`.
        self.assertIn("'statut'", sql)
        self.assertIn("CREATE TABLE blocs_versions_v57 ", sql)
        self.assertIn("DROP TABLE blocs_versions", sql)
        self.assertIn("ALTER TABLE blocs_versions_v57 RENAME TO blocs_versions", sql)
        self.assertIn("UPDATE blocs SET statut = 'a_voir' WHERE statut IS NULL", sql)
        self.assertIn("CREATE TABLE blocs_remarques ", sql)
        self.assertIn(f"length(texte) BETWEEN 1 AND {T.REMARK_MAX}", sql)

    def test_la_chaine_migre_56_vers_57(self):
        from sentinel_agora.v2.db import schema
        self.assertIn("_migrate_56_57", inspect.getsource(schema.ensure))
        self.assertIn("PRAGMA user_version = 57", inspect.getsource(schema._migrate_56_57))

    def test_un_bloc_neuf_est_a_voir(self):
        from sentinel_agora.v2.db import decks as dt
        # The insertion lives in `_inserer_bloc`, shared by the addition and the deposit of a file
        # into the document. The new status comes from the type (a section has none).
        self.assertIn("dt.status_initial", inspect.getsource(dt._insert_block))
        self.assertEqual(T.status_initial("texte"), "a_voir")
        self.assertEqual(T.status_initial("piece"), "a_voir")
        self.assertIn("_insert_block", inspect.getsource(dt.add_to))


class Routes(unittest.TestCase):

    def _vues(self):
        from sentinel_agora.v2.routes import decks as rt
        return {(m, r.path): r for r in rt.router.routes for m in r.methods}

    def test_routes_du_lot_2(self):
        vues = self._vues()
        for cle in (("POST", "/api/v3/threads/{thread_id}/blocks/{block_id}/remarks"),
                    ("POST", "/api/v3/threads/{thread_id}/blocks/{block_id}/status"),
                    ("POST", "/api/v3/ui/threads/{thread_id}/blocks/{block_id}/status"),
                    ("POST", "/api/v3/ui/threads/{thread_id}/blocks/{block_id}/remarks")):
            self.assertIn(cle, vues)

    def test_l_interface_par_l_operateur(self):
        from sentinel_agora.v2.auth import require_operator
        vues = self._vues()
        for path in ("/api/v3/ui/threads/{thread_id}/blocks/{block_id}/status",
                     "/api/v3/ui/threads/{thread_id}/blocks/{block_id}/remarks"):
            deps = [d.call for d in vues[("POST", path)].dependant.dependencies]
            self.assertIn(require_operator, deps, path)

    def test_corps(self):
        from sentinel_agora.v2.routes import decks as rt
        self.assertTrue(rt.StatusBody.model_fields["version"].is_required())
        self.assertTrue(rt.StatusBody.model_fields["status"].is_required())
        self.assertTrue(rt.RemarkBody.model_fields["body"].is_required())
        # An agent slipping a status into a modification receives the clear refusal, not a 422 about
        # shape.
        self.assertIn("status", rt.EditBody.model_fields)


class Grammaire(unittest.TestCase):

    def _cmd(self, nom):
        g = json.loads((Path(__file__).resolve().parents[2] / "connector" / "grammaire.json")
                       .read_text(encoding="utf-8"))
        return next(c for c in g["commandes"] if c["nom"] == nom)

    def test_bloc_remarque(self):
        bloc = self._cmd("bloc")
        self.assertIn("remarque", bloc["args"][0]["choix"])
        self.assertEqual(bloc["texte"], "facultatif")
        self.assertIn("agora block remark", bloc["exemple"])

    def test_lectures_permises_aux_sous_agents(self):
        self.assertEqual(self._cmd("travail")["gestes_lecture"], ["liste", "lire"])
        self.assertEqual(self._cmd("bloc")["gestes_lecture"], ["lire"])
        for nom in ("travail", "bloc"):
            self.assertTrue(self._cmd(nom)["ecrit"])


if __name__ == "__main__":
    unittest.main()
