"""No system line is written (hence delivered) in a closed or archived thread, except the closing
and reopening events themselves. PURE tests: neither database nor server (the source text is
enough for the wiring).
"""

import inspect
import pathlib
import re
import unittest

from sentinel_agora.v2.domain import events as ev


class Regle(unittest.TestCase):

    def test_fil_ouvert_tout_s_ecrit(self):
        for e in ev.EVENEMENTS:
            self.assertTrue(ev.ligne_permise(e, "ouvert", False), e)

    def test_fil_ferme_ou_archive_rien_sauf_cycle(self):
        for etat, archive in (("ferme", False), ("archive", True), ("ouvert", True),
                              ("archive", False)):
            for e in ev.EVENEMENTS:
                attendu = e in ("fermeture", "fermeture_froid", "reouverture")
                self.assertEqual(ev.ligne_permise(e, etat, archive), attendu, (e, etat, archive))

    def test_exceptions_listees(self):
        self.assertEqual(set(ev.EVENEMENTS_DE_CYCLE),
                         {"fermeture", "fermeture_froid", "reouverture"})

    def test_depart_et_fin_de_session_se_taisent(self):
        self.assertFalse(ev.ligne_permise("retrait", "ferme", False))
        self.assertFalse(ev.ligne_permise("invitation", "ferme", False))
        self.assertFalse(ev.ligne_permise("renommage", "archive", True))

    def test_etat_inconnu_ou_absent_se_tait(self):
        self.assertFalse(ev.ligne_permise("retrait", None, False))
        self.assertFalse(ev.ligne_permise("retrait", "autre", False))


class Branchement(unittest.TestCase):
    RACINE = pathlib.Path(ev.__file__).resolve().parents[1]

    def test_insert_system_applique_la_regle(self):
        from sentinel_agora.v2.db.messages import messages as m
        src = inspect.getsource(m.insert_system)
        self.assertIn("ligne_permise", src)
        self.assertLess(src.index("ligne_permise"), src.index("INSERT INTO messages"))
        self.assertIn("return None", src)

    def test_aucune_autre_ecriture_de_ligne_systeme(self):
        """Only `insert_system` inserts a message of kind system."""
        hors = []
        for p in self.RACINE.rglob("*.py"):
            t = p.read_text()
            if re.search(r"VALUES \(\?, 'systeme'", t) and p.name != "messages.py":
                hors.append(str(p))
        self.assertEqual(hors, [])

    def test_arreter_reveil_distingue_arret_et_ligne(self):
        from sentinel_agora.v2.db import wakeups
        self.assertIn("SANS_LIGNE", inspect.getsource(wakeups.stop_all))


if __name__ == "__main__":
    unittest.main()
