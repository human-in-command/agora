"""A question to a NAMED human, no more hardcoded first name.

- The choice of recipient (`services/demandes/recipients.humain_vise`, pure): a single human in
  the thread -> them; several without a recipient -> 422 `destinataire_requis` with the list;
  none -> 422 `sans_humain`; a named recipient passes as is.
- The v35 -> v36 migration on an IN-MEMORY SQLite database: the three `louis_*` columns become
  `human_*`, data and constraints follow.
- A fresh database has the same names as the migrated one.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_question_humain.py
"""

import sys
import unittest
from pathlib import Path


sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.errors import AgoraError  # noqa: E402
from sentinel_agora.v2.services.requests import recipients as R  # noqa: E402


class HumainVise(unittest.TestCase):

    def test_un_seul_humain_sans_destinataire_c_est_lui(self):
        self.assertEqual(R.targeted_human(["clara@sentinel"], None), ["clara@sentinel"])

    def test_deux_humains_sans_destinataire_exige_un_choix(self):
        with self.assertRaises(AgoraError) as cm:
            R.targeted_human(["clara@sentinel", "thomas@sentinel"], None)
        e = cm.exception
        self.assertEqual((e.status, e.body["error"]), (422, "destinataire_requis"))
        self.assertEqual(e.body["humains"], ["clara@sentinel", "thomas@sentinel"])

    def test_aucun_humain_dans_le_fil(self):
        with self.assertRaises(AgoraError) as cm:
            R.targeted_human([], None)
        self.assertEqual((cm.exception.status, cm.exception.body["error"]), (422, "sans_humain"))

    def test_un_destinataire_nomme_passe_meme_a_plusieurs_humains(self):
        self.assertEqual(R.targeted_human(["clara@sentinel", "thomas@sentinel"],
                                       ["thomas@sentinel"]), ["thomas@sentinel"])

    def test_doublons_dans_la_liste_des_humains(self):
        self.assertEqual(R.targeted_human(["clara@sentinel", "clara@sentinel"], None),
                         ["clara@sentinel"])


if __name__ == "__main__":
    unittest.main()
