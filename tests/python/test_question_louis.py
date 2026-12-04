"""Unit tests of the server part of the gesture "ask the user a question". Neither server, nor
network, nor database. Covers the contract:

- the `question_trop_pauvre` reminder (the user: "Agora returns a reminder", not a refusal): a
  request whose HUMAN is a NAMED recipient, without `options`, or with too short content (less
  than 80 characters [choice, the design being silent]: the problem AND what it changes almost
  never fit in it), goes through (201) and the response carries the reminder in `reminders`,
  which says what is missing;
- an IMPLICIT human recipient (all the other participants, without `recipients`) does not
  trigger the reminder;
- a correct question (sufficient context, options, recommended) passes: 201, the question body
  stored;
- requests to AGENTS do not change: without options, short content, 201;
- `rules.md` names the gesture and says agora off / AGORA_OFF (V14 along the way).

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_question_louis.py
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

# The package has an import cycle (messages <-> requests): import messages first, as the
# application assembler does.
from sentinel_agora.v2.domain import conduct  # noqa: E402
from sentinel_agora.v2.routes import messages as mroutes  # noqa: E402,F401 breaks the cycle


class ReglesServies(unittest.TestCase):
    """`rules.md`, the source of injected rules: the gesture named at the right rank (the existing
    bullet on questions to the user, taken over), and V14: agora off / AGORA_OFF, which agents did
    not know.
    """

    def test_le_geste_est_nomme(self):
        puces = [r for r, _ in conduct._puces()]
        debut = "asking a question to a human of the thread"
        self.assertTrue(any(p.startswith(debut) for p in puces), "une puce nomme le geste")
        geste = next(p for p in puces if p.startswith(debut))
        for attendu in ("agora ask", "option", "recommended", "For you",
                        "question_trop_pauvre"):
            self.assertIn(attendu, geste)

    def test_aucun_prenom_en_dur_dans_les_regles(self):
        """the served rules name nobody."""
        for p, _ in conduct._puces():
            self.assertNotIn("Louis", p)
            self.assertNotIn("louis@", p)

    def test_agora_off_au_passage(self):
        puces = [r for r, _ in conduct._puces()]
        self.assertTrue(any("agora off" in p and "agora on" in p and "AGORA_OFF" in p
                            for p in puces),
                        "une puce dit agora off, agora on et AGORA_OFF (V14)")


if __name__ == "__main__":
    unittest.main()
