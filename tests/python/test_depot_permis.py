"""An identity carries « nexus » or « source-matrix » when the machine declares « Nexus » /
« source_matrix »: spawning wrongly refused with « dépôt non permis ». What is pinned here,
neither database nor network: the comparison key of a repository name
(`domain.lancement.depot_permis`, pure), and the guard that returns the machine's EXACT name
(`verifier_lancement`). The resolved name goes to the machine (action parameters) and to the
thread (system line): only the machine knows where it is.
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import launch as dl


def _offre(depots):
    return dl.Offer(installation_id=1, machine="sentinel", outil="claude-code",
                    depots=tuple(depots), terminer=True)


def _verif(offer, depot):
    return dl.check_launch(actif=True, offer=offer,
                                 machine="sentinel", outil="claude-code", depot=depot,
                                 role="relecteur", brief="", thread_state="ouvert",
                                 brief_max=32000)  # config


class DepotPermis(unittest.TestCase):
    """Case and hyphen/underscore do not distinguish two repositories; the name returned is the
    exact one the machine declares.
    """

    def test_casse_indifferente_rend_le_nom_du_poste(self):
        self.assertEqual(dl.repository_allowed("nexus", ("Nexus",)), "Nexus")
        self.assertEqual(dl.repository_allowed("NEXUS", ("Nexus",)), "Nexus")
        self.assertEqual(dl.repository_allowed(" Nexus ", ("Nexus",)), "Nexus")

    def test_tiret_ou_souligne(self):
        self.assertEqual(dl.repository_allowed("source-matrix", ("source_matrix",)),
                         "source_matrix")
        self.assertEqual(dl.repository_allowed("source_matrix", ("source-matrix",)),
                         "source-matrix")

    def test_introuvable_rend_none(self):
        self.assertIsNone(dl.repository_allowed("inconnu", ("Nexus", "source_matrix")))
        self.assertIsNone(dl.repository_allowed("", ("Nexus",)))
        self.assertIsNone(dl.repository_allowed("nexus", ()))

    def test_nexus_nest_pas_nexus2(self):
        self.assertIsNone(dl.repository_allowed("nexus", ("nexus2",)))
        self.assertIsNone(dl.repository_allowed("nexus2", ("nexus",)))


class VerifierLancementDepot(unittest.TestCase):
    """The guard resolves through `depot_permis`: accepted with the resolved name, refused only if
    nothing is found (message unchanged).
    """

    def test_accepte_nexus_contre_nexus_declare(self):
        self.assertEqual(_verif(_offre(("Nexus",)), "nexus"),
                         ("Nexus", "relecteur", "", None, "outil"))

    def test_accepte_source_matrix_avec_tiret(self):
        self.assertEqual(_verif(_offre(("source_matrix",)), "Source-Matrix")[0],
                         "source_matrix")

    def test_introuvable_refuse_comme_avant(self):
        with self.assertRaises(dl.Refusal) as cm:
            _verif(_offre(("Nexus",)), "inconnu")
        self.assertEqual(cm.exception.code, "depot_non_permis")
        self.assertIn("is not in the list", cm.exception.why_text)


if __name__ == "__main__":
    unittest.main()
