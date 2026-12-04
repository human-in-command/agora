"""When an agent's owner leaves a team (leaving the organization, removal from the team), its
availability is WITHDRAWN, not merely inactive. Pure tests of the decision (no database): the
reason of the system line, and its text.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_depart_disposition.py
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import availability as DD  # noqa: E402
from sentinel_agora.v2.domain import events as EV  # noqa: E402
from sentinel_agora.v2.services import people as PE  # noqa: E402

DEPART = {"par": "depart", "organisation": "Acme"}
POURQUOI = "a quitté l'organisation Acme"
P = {"thread_id": 6, "agent_id": 11, "team_id": 3, "name": "claude", "machine": "laptop",
     "mandate_holder": 11}


class MotifDeSortie(unittest.TestCase):
    def test_agent_a_disposition_dit_la_disposition_retiree(self):
        m = DD.exit_reason(P, {(11, 3): "Data"}, DEPART, POURQUOI)
        self.assertEqual(m, {"par": "disposition", "equipe": "Data", "cause": POURQUOI})

    def test_agent_sans_disposition_garde_le_motif(self):
        self.assertIs(DD.exit_reason(P, {}, DEPART, POURQUOI), DEPART)

    def test_disposition_d_une_autre_equipe_ne_compte_pas(self):
        self.assertIs(DD.exit_reason(P, {(11, 4): "Autre"}, DEPART, POURQUOI), DEPART)

    def test_disposition_d_un_autre_agent_ne_compte_pas(self):
        self.assertIs(DD.exit_reason(P, {(12, 3): "Data"}, DEPART, POURQUOI), DEPART)


class LigneSysteme(unittest.TestCase):
    def _texte(self, retirees, p=P):
        _, data, _ = PE.leave_data(p, DD.exit_reason(p, retirees, DEPART, POURQUOI),
                                        POURQUOI)
        return EV.texte("retrait", data)

    def test_ligne_de_disposition_avec_la_cause(self):
        self.assertEqual(
            self._texte({(11, 3): "Data"}),
            "claude is no longer available to Data: owner a quitté "
            "l'organisation Acme; held the mandate, which is lifted")

    def test_sans_disposition_la_ligne_du_depart_est_inchangee(self):
        self.assertEqual(self._texte({}), "claude left the thread: departed organization "
                                          "Acme; held the mandate, which is lifted")

    def test_retrait_par_le_proprietaire_inchange(self):
        d = {"par": "disposition", "retire": "claude", "equipe": "Data", "proprietaire": "Clara"}
        self.assertEqual(EV.texte("retrait", d),
                         "claude is no longer available to Data (withdrawn by Clara)")

    def test_le_nom_de_la_machine_ne_fuit_pas(self):
        self.assertNotIn("laptop", self._texte({(11, 3): "Data"}))


if __name__ == "__main__":
    unittest.main()
