"""One only erases what one wrote oneself.

Pure tests of the decision (no database, no server):
- an agent only erases messages of its agent (same author agent, all its sessions), never
  those of another agent of the same owner nor those of the human;
- the human, through the interface, only erases their human rows;
- the operator (token, without session) keeps the administration rule: the messages of its
  user;
- a system line is never erased.
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2 import policy  # noqa: E402
from sentinel_agora.v2.domain.thread_row import Thread  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402
from sentinel_agora.v2.errors import AgoraError  # noqa: E402
from sentinel_agora.v2.services import messages as smsg  # noqa: E402

U, V = 1, 2                 # two users
AGENT_A, AGENT_B = 10, 11   # two agents of the same owner U
HUMAIN_U = 12               # U's human row
FIL = Thread(id=12, state="ouvert", type="ferme", created_by=7, closed_reason=None,
          closed_at=None, owner_user_id=U)


def peut(porte, utilisateur, appelant, auteur, *, humain=False, proprio=U):
    return policy.can_erase_message(utilisateur, proprio, porte=porte,
                                       agent_appelant=appelant, auteur_agent=auteur,
                                       auteur_humain=humain)


class Agent(unittest.TestCase):
    def test_efface_son_message(self):
        self.assertTrue(peut("agent", U, AGENT_A, AGENT_A))

    def test_pas_le_message_d_un_autre_agent_du_meme_proprietaire(self):
        self.assertFalse(peut("agent", U, AGENT_A, AGENT_B))

    def test_pas_la_ligne_de_l_humain(self):
        self.assertFalse(peut("agent", U, AGENT_A, HUMAIN_U, humain=True))

    def test_pas_le_message_d_un_autre_proprietaire(self):
        self.assertFalse(peut("agent", U, AGENT_A, AGENT_B, proprio=V))

    def test_sans_agent_appelant_ou_sans_auteur_non(self):
        self.assertFalse(peut("agent", U, None, None))


class Interface(unittest.TestCase):
    def test_efface_sa_ligne_humaine(self):
        self.assertTrue(peut("interface", U, None, HUMAIN_U, humain=True))

    def test_pas_le_message_d_un_agent_de_son_proprietaire(self):
        self.assertFalse(peut("interface", U, None, AGENT_A))

    def test_pas_la_ligne_humaine_d_un_autre(self):
        self.assertFalse(peut("interface", V, None, HUMAIN_U, humain=True))

    def test_sans_utilisateur_non(self):
        self.assertFalse(peut("interface", None, None, HUMAIN_U, humain=True))


class Operateur(unittest.TestCase):
    def test_garde_l_administration_de_son_utilisateur(self):
        self.assertTrue(peut("operateur", U, None, AGENT_A))
        self.assertTrue(peut("operateur", U, None, HUMAIN_U, humain=True))

    def test_pas_ceux_d_un_autre_utilisateur(self):
        self.assertFalse(peut("operateur", V, None, AGENT_A))

    def test_porte_inconnue_non(self):
        self.assertFalse(peut("autre", U, AGENT_A, AGENT_A))


def refus(**k):
    try:
        smsg.decide_erasure(U, U, FIL, 5, **k)
    except (RefusDomaine, AgoraError) as e:
        return e.status, e.body["error"]
    return None


class Decision(unittest.TestCase):
    def test_refus_pas_auteur(self):
        self.assertEqual(refus(porte="agent", agent_appelant=AGENT_A, auteur_agent=AGENT_B),
                         (403, "pas_auteur"))
        self.assertEqual(refus(porte="interface", auteur_agent=AGENT_A),
                         (403, "pas_auteur"))

    def test_accord(self):
        self.assertIsNone(refus(porte="agent", agent_appelant=AGENT_A, auteur_agent=AGENT_A))
        self.assertIsNone(refus(porte="interface", auteur_agent=HUMAIN_U, auteur_humain=True))
        self.assertIsNone(refus(porte="operateur", auteur_agent=AGENT_A))

    def test_ligne_systeme_jamais(self):
        for porte in ("agent", "interface", "operateur"):
            self.assertEqual(refus(porte=porte, systeme=True), (409, "ligne_systeme"))


if __name__ == "__main__":
    unittest.main()
