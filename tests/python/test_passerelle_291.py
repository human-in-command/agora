"""The code gateway: the pure rules (no database)."""

import unittest
from datetime import datetime, timezone

from sentinel_agora.v2.domain import gateway as dp


class TestCode(unittest.TestCase):
    def test_code_recalcule_et_distinct(self):
        cle = b"k" * 32
        a, b = dp.code_by_id(cle, "sel1"), dp.code_by_id(cle, "sel2")
        self.assertEqual(a, dp.code_by_id(cle, "sel1"))
        self.assertNotEqual(a, b)
        self.assertTrue(a.startswith(dp.PREFIX_CODE) and len(a) == len(dp.PREFIX_CODE) + 26)
        self.assertNotEqual(a, dp.code_by_id(b"x" * 32, "sel1"))
        self.assertTrue(dp.code_form(a))
        self.assertFalse(dp.code_form("agora2-xyz"))

    def test_jeton_et_empreinte(self):
        j = dp.new_token()
        self.assertTrue(dp.token_form(j))
        self.assertFalse(dp.token_form(dp.code_by_id(b"k" * 32, "s")))
        self.assertEqual(len(dp.fingerprint(j)), 64)
        self.assertNotIn(j, dp.fingerprint(j))


class TestRegles(unittest.TestCase):
    def test_nom(self):
        self.assertEqual(dp.clean_name("  Jean   Dupont "), "Jean Dupont")
        self.assertEqual(dp.clean_name("Zoé O'Neil-Ba"), "Zoé O'Neil-Ba")
        for mauvais in ("J", "", "a" * 41, "Jean<script>", "x@y"):
            self.assertIsNone(dp.clean_name(mauvais), mauvais)
        self.assertEqual(dp.agent_name("Jean"), "Jean (invité)")

    def test_duree(self):
        self.assertEqual(dp.valid_duration(24), 24)
        self.assertEqual(dp.valid_duration("168"), 168)
        for mauvais in (0, 169, -1, "x", None):
            self.assertIsNone(dp.valid_duration(mauvais))

    def test_etats(self):
        base = {"expire_le": "2026-11-21T10:00:00Z", "active_le": None, "revoque_le": None}
        avant, apres = "2026-11-20T10:00:00Z", "2026-11-22T10:00:00Z"
        self.assertEqual(dp.etat(base, avant), dp.TO_ACTIVATE)
        self.assertEqual(dp.etat({**base, "active_le": avant}, avant), dp.ACTIVE)
        self.assertEqual(dp.etat(base, apres), dp.EXPIRED_INVITATION)
        self.assertEqual(dp.etat({**base, "active_le": avant, "revoque_le": avant}, avant),
                         dp.REVOKED)

    def test_echeance(self):
        t = datetime(2026, 11, 20, 10, tzinfo=timezone.utc)
        self.assertEqual(dp.due_date(t, 24).day, 21)

    def test_lien_code_dans_le_fragment(self):
        self.assertEqual(dp.link("https://agora.example/", "agp-abc"),
                         "https://agora.example/passerelle#agp-abc")

    def test_doc(self):
        d = dp.doc("https://agora.example", 385, "Agora Improvement", "Jean", "agp-abc",
                   "2026-11-21T10:00:00Z")
        for attendu in ("https://agora.example/passerelle#agp-abc", "/api/passerelle/activer",
                        "/api/passerelle/attendre", "/api/passerelle/messages",
                        "/api/passerelle/documents", dp.HEADER, "Jean (invité)",
                        "usage unique", "fil 385"):
            self.assertIn(attendu, d)

    def test_un_invite_ne_lit_pas_les_lignes_des_autres(self):
        # neither the name nor the expiry of another guest.
        def lit(donnees, autres=()):
            return dp.readable_line(donnees, 2, "Jean", set(autres))
        self.assertTrue(lit(None))
        self.assertTrue(lit({"par": "agent", "qui": "Ada"}))
        self.assertTrue(lit({"par": "passerelle", "passerelle": 2, "qui": "Jean"}))
        self.assertFalse(lit({"par": "passerelle", "passerelle": 3, "qui": "Ada"}))
        # A namesake is distinguished by the number.
        self.assertFalse(lit({"par": "passerelle", "passerelle": 3, "qui": "Jean"}, ["Jean"]))
        # An older row, without a number: by name, hidden if the name is shared.
        self.assertTrue(lit({"par": "passerelle", "qui": "Jean"}, ["Ada"]))
        self.assertFalse(lit({"par": "passerelle", "qui": "Ada"}))
        self.assertFalse(lit({"par": "passerelle", "qui": "Jean"}, ["Jean"]))


if __name__ == "__main__":
    unittest.main()
