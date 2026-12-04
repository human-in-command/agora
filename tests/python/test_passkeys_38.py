"""Passkeys in addition to the code. Pure tests of the rules (`domain/passkeys.py`):
availability according to the page, single-use and time-bounded ceremonies, last factor,
names, base64url, v93 SQL. No database opened, no application; the `webauthn` library is not
required.
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.db.people import schema as ps  # noqa: E402
from sentinel_agora.v2.domain import passkeys as dp  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402

RP = "agora.example.com"


class Disponible(unittest.TestCase):

    def test_https_sous_le_domaine(self):
        self.assertTrue(dp.available("https", "agora.example.com", RP))
        self.assertTrue(dp.available("https", "Agora.Example.com.", RP))
        self.assertTrue(dp.available("https", "agora.example.com:443", RP))

    def test_pas_le_lan_ni_un_autre_nom(self):
        self.assertFalse(dp.available("http", "sentinel", RP))
        self.assertFalse(dp.available("http", "agora.example.com", RP))
        self.assertFalse(dp.available("https", "sentinel", RP))
        self.assertFalse(dp.available("https", "evilagora.example.com", RP))
        self.assertFalse(dp.available("https", "agora.example.com.evil.test", RP))
        self.assertFalse(dp.available("https", "agora.example.com", ""))


class CeremoniesUsageUnique(unittest.TestCase):

    def test_prendre_une_seule_fois(self):
        c = dp.Ceremonies()
        cle, defi = c.open_new(dp.CONNECTION, 1000.0)
        self.assertEqual(len(defi), 32)
        self.assertEqual(c.take(cle, dp.CONNECTION, 1001.0).defi, defi)
        with self.assertRaises(RefusDomaine) as ctx:
            c.take(cle, dp.CONNECTION, 1001.0)
        self.assertEqual(ctx.exception.status, 410)

    def test_expire_apres_deux_minutes(self):
        c = dp.Ceremonies()
        cle, _ = c.open_new(dp.CONNECTION, 1000.0)
        with self.assertRaises(RefusDomaine):
            c.take(cle, dp.CONNECTION, 1000.0 + dp.CHALLENGE_DURATION_S)

    def test_genre_et_cle_inconnue(self):
        c = dp.Ceremonies()
        cle, _ = c.open_new(dp.INSCRIPTION, 1000.0, user_id=7, label_="Chrome")
        with self.assertRaises(RefusDomaine):
            c.take(cle, dp.CONNECTION, 1001.0)   # and it is gone
        with self.assertRaises(RefusDomaine):
            c.take(cle, dp.INSCRIPTION, 1001.0)
        with self.assertRaises(RefusDomaine):
            c.take(None, dp.INSCRIPTION, 1001.0)

    def test_inscription_garde_compte_et_nom(self):
        c = dp.Ceremonies()
        cle, _ = c.open_new(dp.INSCRIPTION, 1000.0, user_id=7, label_="Chrome Windows")
        x = c.take(cle, dp.INSCRIPTION, 1001.0)
        self.assertEqual((x.user_id, x.libelle), (7, "Chrome Windows"))

    def test_plafond_et_oubli(self):
        c = dp.Ceremonies(plafond=3)
        cles = [c.open_new(dp.CONNECTION, 1000.0)[0] for _ in range(5)]
        self.assertEqual(len(c), 3)
        with self.assertRaises(RefusDomaine):
            c.take(cles[0], dp.CONNECTION, 1001.0)   # the oldest is gone
        c.take(cles[4], dp.CONNECTION, 1001.0)
        c.open_new(dp.CONNECTION, 1000.0 + dp.CHALLENGE_DURATION_S + 1)
        self.assertEqual(len(c), 1)   # the expired ones go at the next opening


class DernierFacteur(unittest.TestCase):

    def test_jamais_le_dernier(self):
        with self.assertRaises(RefusDomaine) as ctx:
            dp.can_remove(1)
        self.assertEqual(ctx.exception.body["error"], "dernier_facteur")
        with self.assertRaises(RefusDomaine):
            dp.can_remove(0)
        dp.can_remove(2)


class Noms(unittest.TestCase):

    def test_libelle_par_defaut_et_borne(self):
        self.assertEqual(dp.libelle("  ", "Chrome Windows"), "Chrome Windows")
        self.assertEqual(dp.libelle(None, ""), "Passkey")
        self.assertEqual(dp.libelle("Télé\x00phone", "x"), "Téléphone")
        self.assertEqual(len(dp.libelle("x" * 200, "y")), dp.LABEL_MAX)

    def test_renommer_refuse_le_vide(self):
        with self.assertRaises(RefusDomaine) as ctx:
            dp.label_or_refusal(" \t")
        self.assertEqual(ctx.exception.status, 422)
        self.assertEqual(dp.label_or_refusal(" PC "), "PC")


class Base64url(unittest.TestCase):

    def test_aller_retour(self):
        for brut in (b"", b"\x00", b"\xfb\xff", bytes(range(256))):
            if brut:
                self.assertEqual(dp.from_b64url(dp.b64url(brut)), brut)
        self.assertNotIn("=", dp.b64url(b"\x00"))

    def test_refuse_ce_qui_nen_est_pas(self):
        for mauvais in ("", "a+b", "a/b", "ab=", "é"):
            with self.assertRaises(ValueError):
                dp.from_b64url(mauvais)


class Vues(unittest.TestCase):

    def test_poignee_sans_donnee_personnelle(self):
        self.assertEqual(dp.user_handle(7), b"agora-user-7")

    def test_vue_sans_la_cle(self):
        f = {"id": 3, "kind": dp.PASSKEY, "created_at": "t", "last_used_at": None,
             "label": "PC", "data": dp.passkey_data(b"\x01" * 77, 0, "aa", True, ["internal"])}
        v = dp.factor_view(f)
        self.assertEqual(v, {"id": 3, "kind": "passkey", "created_at": "t", "last_used_at": None,
                             "label": "PC", "synchronisee": True})
        self.assertEqual(dp.factor_view({"id": 1, "kind": "code", "created_at": "t"})["kind"],
                         "code")

    def test_texte_alerte(self):
        self.assertEqual(dp.alert_text("ajout", "PC"), "Passkey ajoutée : « PC »")
        self.assertEqual(dp.alert_text("retrait", None), "Passkey retirée : « Passkey »")


class SqlV93(unittest.TestCase):

    def test_reconstruction_et_tables(self):
        sql = "\n".join(ps.SQL_V93)
        self.assertIn("kind IN ('code', 'passkey')", sql)
        self.assertIn("CHECK ((kind = 'passkey') = (credential_id IS NOT NULL))", sql)
        self.assertIn("SELECT id, user_id, kind, data, created_at FROM auth_factors", sql)
        self.assertIn("ux_auth_factors_code ON auth_factors(user_id) WHERE kind = 'code'", sql)
        self.assertIn("ux_auth_factors_credential", sql)
        self.assertIn("ALTER TABLE ui_logins ADD COLUMN methode", sql)
        self.assertIn("CREATE TABLE ui_factor_alerts", sql)


if __name__ == "__main__":
    unittest.main()
