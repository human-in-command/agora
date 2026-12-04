"""The e-mail address, identifier of each user. Pure tests: the shape of an address, the account
an identifier designates (address or login), the v92 SQL. No database opened, no
application.
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.db.people import schema as ps  # noqa: E402
from sentinel_agora.v2.domain import connexion as cx  # noqa: E402
from sentinel_agora.v2.domain import people as dp  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402


def compte(uid, login, email=None):
    return cx.ToolAccount(uid, login, login.title(), {}, email)


class FormeAdresse(unittest.TestCase):

    def test_normalisee_en_minuscules(self):
        self.assertEqual(dp.valid_email("  Camille.Essai@Exemple.TEST "),
                         "camille.essai@exemple.test")

    def test_refusees(self):
        for brut in (None, "", "camille", "@exemple.test", "camille@", "camille@exemple",
                     "a@b@exemple.test", "cam ille@exemple.test", "camille@exemple..test",
                     "camille@.test", "x" * 250 + "@exemple.test"):
            self.assertIsNone(dp.valid_email(brut), brut)

    def test_refus_422_absent_ou_format(self):
        with self.assertRaises(RefusDomaine) as ctx:
            dp.email_or_refusal("  ")
        self.assertEqual(ctx.exception.status, 422)
        self.assertEqual(ctx.exception.body["fields"][0]["problem"], "absent")
        with self.assertRaises(RefusDomaine) as ctx:
            dp.email_or_refusal("camille")
        self.assertEqual(ctx.exception.body["fields"][0]["problem"], "format")

    def test_adresse_prise_409(self):
        self.assertEqual(dp.address_taken_err("camille@exemple.test").status, 409)


class DesignerParAdresse(unittest.TestCase):

    def setUp(self):
        self.louis = compte(1, "clara", "clara@exemple.test")
        self.essai = compte(2, "essai", "essai@exemple.test")
        self.ancien = compte(3, "ancien")   # an older account, without an address

    def test_adresse_sans_casse(self):
        comptes = [self.louis, self.essai]
        self.assertIs(cx.designate(comptes, " Essai@Exemple.test "), self.essai)

    def test_login_pendant_la_transition(self):
        self.assertIs(cx.designate([self.louis, self.essai, self.ancien], "ancien"), self.ancien)
        self.assertIs(cx.designate([self.louis, self.essai], "clara"), self.louis)

    def test_adresse_inconnue(self):
        self.assertIsNone(cx.designate([self.louis, self.ancien], "camille@exemple.test"))

    def test_un_login_avec_arobase_ne_designe_pas_un_login(self):
        # `clara@agora` is an agent address, not the account's address.
        self.assertIsNone(cx.designate([self.louis, self.essai], "clara@agora"))

    def test_identifiant_long_pas_tronque_au_login(self):
        long = "a" * 70 + "@exemple.test"
        c = compte(4, "long", long)
        self.assertIs(cx.designate([self.louis, c], long), c)


class SqlV92(unittest.TestCase):

    def test_colonnes_index_declencheurs(self):
        sql = "\n".join(ps.SQL_V92)
        self.assertIn("ALTER TABLE users ADD COLUMN email", sql)
        self.assertIn("ALTER TABLE invitations ADD COLUMN email", sql)
        self.assertIn("ON users(lower(email)) WHERE email IS NOT NULL", sql)
        for t in ps.TRIGGERS_V92:
            self.assertIn(f"CREATE TRIGGER {t}", sql)
        self.assertIn("BEFORE INSERT ON users\nWHEN NEW.email IS NULL", sql)
        self.assertIn("WHEN OLD.email IS NOT NULL AND NEW.email IS NULL", sql)


if __name__ == "__main__":
    unittest.main()
