"""The pre-flight of an addition to an already decided review deck, without database or
application.
"""

import unittest

from sentinel_agora.v2.domain import decks as dt


class DejaTranche377(unittest.TestCase):

    def test_refus_previent_et_dit_comment_confirmer(self):
        r = dt.refusal_already_settled(88, 7, "2026-11-27T14:20:00.000000Z")
        self.assertEqual((r.status, r.body["error"]), (409, "assemblage_deja_tranche"))
        self.assertIn("27/11 15:20", r.body["why"])  # Paris time
        self.assertIn("new deck", r.body["why"])
        self.assertIn("--confirm", r.body["what_to_do"])
        self.assertIn("agora deck open 88", r.body["what_to_do"])


if __name__ == "__main__":
    unittest.main()
