"""`agora relais --modele / --effort`: the successor's model and effort, chosen at handoff
(provided: they replace the old one's; absent: nothing changes; outside the catalog or unknown
level: the spawn refusals). Pure rules (`domain/relais.py`, `domain/lancement.py`) and the
thread line (`domain/events`). Neither database nor server.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_relais_modele_263.py
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import events as ev  # noqa: E402
from sentinel_agora.v2.domain import launch as dl  # noqa: E402
from sentinel_agora.v2.domain import handoffs as R  # noqa: E402

CAT = ({"id": "claude-opus-5-5"}, {"id": "claude-sonnet-5-5"})
OFFRE = dl.Offer(installation_id=1, machine="sentinel", outil="claude-code",
                 depots=("agora",), terminer=True, modeles=CAT)


def _modele_verifie(modele):
    """The requested model, through the spawn guard (like `_preparer`)."""
    return dl.check_launch(actif=True, offer=OFFRE, machine="sentinel",
                                 outil="claude-code", depot="agora", role="relève",
                                 brief="", thread_state="ouvert", brief_max=32000,
                                 modele=modele)[3]


class ChoixReleve(unittest.TestCase):
    def test_absents_l_heritage(self):
        choix = R.choice_successor(outil="claude-code")
        self.assertEqual(choix, {})
        self.assertEqual(R.successor_model_effort(choix, model_herite="claude-opus-5-5",
                                                reasoning_herite="max"),
                         ("claude-opus-5-5", "max"))
        self.assertIsNone(R.mention_choice(choix))

    def test_fournis_ils_remplacent(self):
        choix = R.choice_successor(outil="claude-code", modele=" claude-sonnet-5-5 ",
                               raisonnement="medium")
        m, r = R.successor_model_effort(choix, model_herite="claude-opus-5-5",
                                      reasoning_herite="max")
        self.assertEqual((m, r), ("claude-sonnet-5-5", "medium"))
        self.assertEqual(_modele_verifie(m), "claude-sonnet-5-5")
        self.assertEqual(R.mention_choice(choix), "modèle claude-sonnet-5-5, effort medium")

    def test_un_seul_fourni(self):
        choix = R.choice_successor(outil="claude-code", raisonnement="low")
        self.assertEqual(R.successor_model_effort(choix, model_herite="claude-opus-5-5",
                                                reasoning_herite="max"),
                         ("claude-opus-5-5", "low"))
        self.assertEqual(R.mention_choice(choix), "effort low")

    def test_vide_le_defaut_de_l_outil(self):
        choix = R.choice_successor(outil="claude-code", modele="", raisonnement="")
        self.assertEqual(R.successor_model_effort(choix, model_herite="claude-opus-5-5",
                                                reasoning_herite="max"), ("", None))
        self.assertEqual(R.mention_choice(choix),
                         "modèle par défaut de l’outil, effort par défaut de l’outil")

    def test_modele_hors_catalogue(self):
        choix = R.choice_successor(outil="claude-code", modele="gpt-9")
        m, _ = R.successor_model_effort(choix, model_herite="claude-opus-5-5",
                                      reasoning_herite=None)
        with self.assertRaises(dl.Refusal) as c:
            _modele_verifie(m)
        self.assertEqual(c.exception.code, "modele_hors_catalogue")

    def test_effort_inconnu(self):
        with self.assertRaises(dl.Refusal) as c:
            R.choice_successor(outil="claude-code", raisonnement="turbo")
        self.assertEqual(c.exception.code, "raisonnement_non_permis")
        with self.assertRaises(dl.Refusal):
            R.choice_successor(outil="cursor-agent", raisonnement="high")


class LigneDuFil(unittest.TestCase):
    def test_sans_choix_inchangee(self):
        d = R.successor_data("a#x", "b#y")
        self.assertNotIn("modele", d)
        self.assertEqual(ev.texte("invitation", d), "a#x handed off to b#y (handoff)")

    def test_avec_choix(self):
        d = R.successor_data("a#x", "b#y", choix={"modele": "claude-sonnet-5-5",
                                                  "raisonnement": "high"})
        self.assertEqual(ev.texte("invitation", d),
                         "a#x handed off to b#y (handoff; modèle claude-sonnet-5-5, "
                         "effort high)")

    def test_consigne_le_dit(self):
        c = R.consigne(requester="Clara", old_session="a#x", handoff_note="P", thread_rows=[],
                       choix={"raisonnement": "high"})
        self.assertIn("Choisis pour toi au relais : effort high.", c)
        self.assertNotIn("Choisis pour toi",
                         R.consigne(requester="Clara", old_session="a#x", handoff_note="P", thread_rows=[]))


if __name__ == "__main__":
    unittest.main()
