"""A thread's view states the access (`acces`, `acces_modifiable`, `acces_motif`). Pure tests:
`domain/access.motif_immuable` and `effectif`.
"""

import dataclasses
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import access as acces, thread_rules  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402
from test_acces_692 import HUMAIN, LIBRE, SUR_INVITATION, EQUIPE  # noqa: E402


def contrat(t, participe):
    """The three fields as `thread_view` sets them."""
    motif = acces.immutable_reason(t, participe)
    return {"acces": acces.effective_value(t), "acces_modifiable": motif is None, "acces_motif": motif}


class VueAcces(unittest.TestCase):
    def test_fil_personnel_libre_participant(self):
        self.assertEqual(contrat(LIBRE, True),
                         {"acces": "libre", "acces_modifiable": True, "acces_motif": None})

    def test_fil_personnel_sur_invitation_participant(self):
        self.assertEqual(contrat(SUR_INVITATION, True),
                         {"acces": "invitation", "acces_modifiable": True, "acces_motif": None})

    def test_fil_d_equipe_jamais_modifiable(self):
        for t in (EQUIPE, dataclasses.replace(EQUIPE, acces="invitation")):
            for participe in (True, False):
                v = contrat(t, participe)
                self.assertEqual(v["acces"], "invitation")
                self.assertFalse(v["acces_modifiable"])
                self.assertEqual(v["acces_motif"], acces.REASON_TEAM)
        self.assertTrue(acces.REASON_TEAM.startswith("A team thread is never open-access"))

    def test_fil_archive(self):
        v = contrat(dataclasses.replace(LIBRE, state="archive"), True)
        self.assertEqual((v["acces"], v["acces_modifiable"], v["acces_motif"]),
                         ("libre", False, acces.REASON_ARCHIVE))

    def test_lecteur_non_participant(self):
        v = contrat(LIBRE, False)
        self.assertEqual((v["acces_modifiable"], v["acces_motif"]),
                         (False, acces.REASON_NON_PARTICIPANT))

    def test_createur_agent_n_est_pas_l_interface(self):
        # The creator agent changes the access through the sessions API; the view speaks for the
        # interface: without a human row, not modifiable.
        v = contrat(SUR_INVITATION, False)
        self.assertFalse(v["acces_modifiable"])
        self.assertIsNotNone(v["acces_motif"])

    def test_aligne_sur_decider_acces(self):
        """Modifiable <=> the human can switch to the other value."""
        cas = [(LIBRE, True), (SUR_INVITATION, True), (LIBRE, False),
               (dataclasses.replace(LIBRE, state="archive"), True),
               (dataclasses.replace(SUR_INVITATION, state="archive"), True)]
        for t, participe in cas:
            genres = {"humain"} | ({"participant"} if participe else set())
            autre = "invitation" if acces.effective_value(t) == "libre" else "libre"
            try:
                thread_rules.decide_access(HUMAIN, genres, t, autre)
                peut = True
            except RefusDomaine:
                peut = False
            self.assertEqual(peut, acces.immutable_reason(t, participe) is None, (t, participe))

    def test_equipe_decider_refuse_libre(self):
        with self.assertRaises(RefusDomaine):
            thread_rules.decide_access(HUMAIN, {"humain", "participant"}, EQUIPE, "libre")
        self.assertIsNotNone(acces.immutable_reason(EQUIPE, True))


if __name__ == "__main__":
    unittest.main()
