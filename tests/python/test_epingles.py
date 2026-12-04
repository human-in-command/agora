"""Thread pins, per user. Pure rule (`domain/pins.py`): who may pin or unpin a thread. The
marks (Pinned, Waiting with a note, Background): which mark and which note are valid; v46.
Neither database nor server.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_epingles.py
"""

import sys
import unittest
from pathlib import Path


sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import pins as E  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402


class QuiPeutEpingler(unittest.TestCase):

    def refus(self, **kw):
        with self.assertRaises(RefusDomaine) as cm:
            E.decide_pin(thread_id=12, **kw)
        return cm.exception

    def test_l_utilisateur_qui_voit_le_fil_epingle(self):
        self.assertIsNone(E.decide_pin(operator=True, user_id=1, sees=True, thread_id=12))

    def test_un_agent_n_epingle_pas(self):
        r = self.refus(operator=False, user_id=1, sees=True)
        self.assertEqual((r.status, r.body["error"]), (403, "reserve_a_l_humain"))

    def test_un_agent_n_apprend_rien_du_fil(self):
        # The agent's refusal comes before scope: the answer is the same, whether the thread exists and
        # is visible to it or not.
        a = self.refus(operator=False, user_id=1, sees=True)
        b = self.refus(operator=False, user_id=1, sees=False)
        self.assertEqual((a.status, a.body), (b.status, b.body))

    def test_sans_utilisateur_personne_a_qui_l_epingle(self):
        r = self.refus(operator=True, user_id=None, sees=True)
        self.assertEqual((r.status, r.body["error"]), (403, "pas_d_utilisateur"))

    def test_un_fil_hors_portee_est_inconnu(self):
        r = self.refus(operator=True, user_id=1, sees=False)
        self.assertEqual((r.status, r.body["error"]), (404, "inconnu"))
        self.assertEqual(r.body["why"], "No thread 12.")
        self.assertEqual((r.body["resource"], r.body["id"]), ("thread", 12))


class QuelleMarque(unittest.TestCase):
    """One mark per thread and per user, as chosen; the note ("waiting for: ...") only on
    « En attente ».
    """

    def refus(self, kind, note=None):
        with self.assertRaises(RefusDomaine) as cm:
            E.validate_marker(kind, note)
        return cm.exception

    def test_les_trois_marques(self):
        self.assertEqual(E.MARKERS, ("epingle", "attente", "fond"))
        for k in E.MARKERS:
            self.assertEqual(E.validate_marker(k, None), (k, None))

    def test_une_marque_inconnue_est_refusee(self):
        for k in ("", "Epingle", "calme", None, 3):
            r = self.refus(k)
            self.assertEqual((r.status, r.body["error"]), (422, "champ_invalide"))
            self.assertEqual(r.body["fields"][0]["name"], "kind")

    def test_la_note_d_une_attente(self):
        self.assertEqual(E.validate_marker("attente", "Connexion VPN Acme"),
                         ("attente", "Connexion VPN Acme"))

    def test_la_note_est_une_ligne_sans_blancs_superflus(self):
        self.assertEqual(E.validate_marker("attente", "  le retour\n de   Clara \t"),
                         ("attente", "le retour de Clara"))

    def test_une_note_vide_n_est_pas_une_note(self):
        for n in ("", "   ", "\n"):
            self.assertEqual(E.validate_marker("attente", n), ("attente", None))
            self.assertEqual(E.validate_marker("fond", n), ("fond", None))

    def test_la_note_tient_en_120_caracteres(self):
        self.assertEqual(E.validate_marker("attente", "x" * 120), ("attente", "x" * 120))
        r = self.refus("attente", "x" * 121)
        self.assertEqual((r.status, r.body["error"]), (422, "champ_invalide"))
        self.assertEqual(r.body["fields"][0]["name"], "note")

    def test_la_borne_se_mesure_apres_nettoyage(self):
        self.assertEqual(E.validate_marker("attente", "  " + "x" * 120 + "  ")[1], "x" * 120)

    def test_pas_de_note_hors_attente(self):
        for k in ("epingle", "fond"):
            r = self.refus(k, "une note")
            self.assertEqual((r.status, r.body["error"]), (422, "champ_invalide"))
            self.assertEqual(r.body["fields"][0]["name"], "note")

    def test_une_note_qui_n_est_pas_un_texte(self):
        r = self.refus("attente", 12)
        self.assertEqual(r.body["fields"][0]["name"], "note")


class Schema(unittest.TestCase):
    """v45 then v46: the table is born from the block of the 44 -> 45 migration and is rebuilt by
    that of 45 -> 46, fresh database included (schema text only: no database opened).
    """

    def test_la_base_neuve_passe_par_les_blocs_v45_puis_v46(self):
        from sentinel_agora.v2.db import pins, schema
        self.assertGreaterEqual(schema.VERSION, 46)
        v45 = "".join(s + ";\n" for s in pins.SQL_V45)
        v46 = "".join(s + ";\n" for s in pins.SQL_V46)
        # v47 follows (attachments, test_pieces.py).
        self.assertTrue(schema.full_sql_v46().endswith(v45 + v46))
        self.assertIn(v45 + v46, schema.full_sql())
        self.assertIn("thread_pins", schema.TABLES)

    def test_v46_le_type_et_la_note(self):
        from sentinel_agora.v2.db import pins
        neuve = pins.SQL_V46[0]
        self.assertIn("kind       TEXT NOT NULL DEFAULT 'epingle' "
                      "CHECK (kind IN ('epingle','attente','fond'))", neuve)
        self.assertIn("CHECK (note IS NULL OR (kind = 'attente' AND length(note) <= 120))", neuve)
        self.assertIn("PRIMARY KEY (user_id, thread_id)", neuve)
        self.assertTrue(neuve.rstrip().endswith("STRICT"))
        # The same three marks as the domain.
        from sentinel_agora.v2.domain import pins as dom
        self.assertIn("(" + ",".join(f"'{k}'" for k in dom.MARKERS) + ")", neuve)
        self.assertIn(str(dom.NOTE_MAX), neuve)

    def test_v46_l_epingle_existante_devient_epingle(self):
        from sentinel_agora.v2.db import pins
        reprise = pins.SQL_V46[1]
        self.assertIn("SELECT user_id, thread_id, 'epingle', NULL, pinned_at FROM thread_pins", reprise)
        self.assertEqual(pins.SQL_V46[2:], ("DROP TABLE thread_pins",
                                                "ALTER TABLE thread_pins_neuve RENAME TO thread_pins"))

    def test_v45_une_ligne_par_utilisateur_et_fil_stricte(self):
        from sentinel_agora.v2.db import pins
        table = pins.SQL_V45[0]
        self.assertIn("PRIMARY KEY (user_id, thread_id)", table)
        self.assertIn("REFERENCES users(id)", table)
        self.assertIn("REFERENCES threads(id)", table)
        self.assertTrue(table.rstrip().endswith("STRICT"))
        self.assertNotIn("agent", table)


if __name__ == "__main__":
    unittest.main()
