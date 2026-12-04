""""What can be expected from each tool" (the user's request: "we have to see application by
application which things will be possible in terms of reading, sending, automatic wake-up.
And it is true that it would be good for it to be displayed properly.").

The sentence comes from the deduced wake-up (`domain/pulse.reveil`) through a PURE function
(`domain/pulse.attente`): never the mechanics (neither push, nor polling, nor relay), and
NOTHING when the deduced wake-up is not enough to tell: the connector refuses for another
reason, a deliverer is expected, a session is ended. The recipient line of the response to a
write (`recipient_line`) then says, for a recipient that never wakes up, when it will really
read.

PURE tests: neither database, nor server, nor network.
"""

import sys
import unittest
from datetime import datetime, timedelta, timezone
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import capabilities as dc  # noqa: E402
from sentinel_agora.v2.domain import pulse  # noqa: E402

NOW = datetime(2026, 11, 3, 12, 0, tzinfo=timezone.utc)

# The retained sentences, one per nature of tool (nothing invented: each states a fact that the
# deduced wake-up establishes).
REVEIL = "se réveille seul à chaque message"
SANS_REVEIL = "lit quand on le lui demande, ne se réveille pas"
IDE = "lit ses messages au prochain tour de l'IDE"


def rv(mode="poussee", source="connecteur", oui=True, raison=None):
    return pulse.Wakeup(mode, source, oui, raison=raison)


class Attente(unittest.TestCase):
    """The sentence, for each deduced wake-up that we can read for real."""

    def test_declaree_par_le_connecteur(self):
        # A claude-code served by its connector's stream.
        self.assertEqual(pulse.waiting(rv(), "claude-code"), REVEIL)

    def test_un_livreur_qui_bat(self):
        # Without a declaration, a beating deliverer (the ZCode watch).
        self.assertEqual(pulse.waiting(rv(source="pouls"), "zcode"), REVEIL)

    def test_l_ide_cursor_lit_au_prochain_tour(self):
        # IDE hooks: declared "yes" by the connector, but delivered at each turn; the agent type
        # decides (source = declaration too, claimed without a written declaration).
        self.assertEqual(pulse.waiting(rv(), "cursor-ide"), IDE)
        self.assertEqual(pulse.waiting(rv("poussee", "hooks", False, dc.IDE_TURN),
                                       None), IDE)

    def test_une_application_lit_elle_meme(self):
        # The mode set at declaration: an application (Nexus), a client that reads by itself.
        self.assertEqual(pulse.waiting(rv("sondage", "declaration", False,
                                          pulse.REASON_POLL), "application"),
                         SANS_REVEIL)

    def test_rien_quand_on_ne_sait_pas(self):
        # The connector refuses the wake-up for another reason (« processus introuvable », « a sa
        # prochaine invite »): a sentence would tell the mechanics or lie.
        self.assertIsNone(pulse.waiting(rv("sondage", "connecteur", False,
                                           "session absente du registre local"),
                                        "claude-code"))
        # Set to "poussee", without a deliverer: transient, the state already speaks.
        self.assertIsNone(pulse.waiting(rv("poussee", "declaration", False,
                                           pulse.REASON_WITHOUT_DELIVERER), "claude-code"))
        # Ended, and no wake-up at all.
        self.assertIsNone(pulse.waiting(rv("sondage", "terminee", False,
                                           pulse.REASON_ENDED), "claude-code"))
        self.assertIsNone(pulse.waiting(None, "claude-code"))

    def test_jamais_la_mecanique(self):
        # The need: "without ever showing the mechanics (neither push, nor polling, nor relay)".
        interdits = ("poussée", "poussee", "sondage", "relais", "livreur",
                     "connecteur", "hook")
        for phrase in (REVEIL, SANS_REVEIL, IDE):
            for mot in interdits:
                self.assertNotIn(mot, phrase.lower())


class LigneDestinataire(unittest.TestCase):
    """The response to a write: an unreachable recipient whose tool never wakes up will not listen
    "again".
    """

    def test_injoignable_qui_se_reveille(self):
        ligne = pulse.recipient_line(pulse.UNREACHABLE, NOW)
        self.assertIn("il le lira quand sa session ecoutera de nouveau", ligne)
        # Wake-up "yes": the line does not change.
        self.assertIn("ecoutera de nouveau",
                      pulse.recipient_line(pulse.UNREACHABLE, NOW, wakeup=rv()))

    def test_injoignable_sans_reveil(self):
        ligne = pulse.recipient_line(pulse.UNREACHABLE, NOW,
                                     wakeup=rv("sondage", "declaration", False,
                                               pulse.REASON_POLL))
        self.assertIn("ne se réveille pas", ligne)
        self.assertIn("quand on le lui demandera", ligne)
        self.assertNotIn("ecoutera de nouveau", ligne)

    def test_les_autres_etats_ne_bougent_pas(self):
        for etat, attendu in ((pulse.INTERFACE, "lira dans Pour toi"),
                              (pulse.AT_LISTENING, "remis maintenant"),
                              (pulse.BUSY, "a la fin"),
                              (pulse.NO_SESSION, "prochaine session")):
            self.assertIn(attendu, pulse.recipient_line(
                etat, NOW, wakeup=rv("sondage", "declaration", False,
                                     pulse.REASON_POLL)))


class LeReveilDeduitNouveau(unittest.TestCase):
    """The columns added to the network window: the declaration extracted in SQL feeds the deduced
    wake-up there, as in the pulse.
    """

    def test_declaration_lue_depuis_les_colonnes_sql(self):
        r = {"wake_mode": "poussee", "ended_at": None, "livreur": "connecteur",
             "adapter": "claude-code", "last_pulse_at": None,
             "reveil_contrat": 1,
             "reveil_oui": '{"via": "socket de messagerie", "fiabilite": "observe"}',
             "reveil_non": None}
        self.assertTrue(pulse.wakeup(NOW, r, 120.0).oui)
        self.assertEqual(pulse.waiting(pulse.wakeup(NOW, r, 120.0), "claude-code"),
                         REVEIL)

    def test_sans_les_colonnes_le_mode_pose_suffit(self):
        # An application of the window: "sondage" set, nothing declared.
        r = {"wake_mode": "sondage", "ended_at": None, "livreur": None,
             "adapter": "nexus", "last_pulse_at": None,
             "reveil_contrat": None, "reveil_oui": None, "reveil_non": None}
        self.assertEqual(pulse.waiting(pulse.wakeup(NOW, r, 120.0), "application"),
                         SANS_REVEIL)


if __name__ == "__main__":
    unittest.main()
