"""Pure tests of the human's optional comment when closing a session (interface). The only pure
logic is the text derived from the `fin_demandee` and `fin_faite` events: without a comment,
the text is to the character the former one (agents read it); with one, the comment is
quoted. (The comment itself is cleaned by `nettoyer_motif`, already proven, and carried by
the action; no database here.)

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_commentaire_fin_671.py   (from the repository root)
"""

import unittest

from sentinel_agora.v2.domain import events as ev

NOM = "nexus-claude@sentinel « dev »"


class FinsCommentees(unittest.TestCase):

    def test_sans_commentaire_texte_inchange(self):
        """Empty: nothing invented, the text is that of earlier versions."""
        self.assertEqual(ev.texte("fin_demandee", {"qui": "Clara", "session": NOM, "action": 4}),
                         f"Termination requested by Clara for session {NOM} (action #4).")
        self.assertEqual(ev.texte("fin_faite", {"session": NOM, "action": 4}),
                         f"Session {NOM} terminated from Agora (action #4).")

    def test_avec_commentaire(self):
        self.assertEqual(
            ev.texte("fin_demandee", {"qui": "Clara", "session": NOM, "action": 4,
                                      "commentaire": "travail terminé"}),
            f'Termination requested by Clara for session {NOM} (action #4) — "travail terminé".')
        self.assertEqual(
            ev.texte("fin_faite", {"session": NOM, "action": 4, "commentaire": "à tort"}),
            f'Session {NOM} terminated from Agora (action #4) — "à tort".')

    def test_commentaire_vide_non_cite(self):
        """An empty string in the data does not leave an orphan dash."""
        self.assertEqual(
            ev.texte("fin_demandee", {"qui": "Clara", "session": NOM, "action": 4,
                                      "commentaire": ""}),
            f"Termination requested by Clara for session {NOM} (action #4).")


if __name__ == "__main__":
    unittest.main()
