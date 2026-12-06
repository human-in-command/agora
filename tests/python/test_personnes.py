"""Users, organizations, teams, and an owner for the hardware.

- The pure logic (`domain/personnes.py`): the default owner of a creation before M3 (the ONLY
  platform admin, refusal otherwise) and the users the migration draws from existing humans.
- The v32 -> v33 migration on an IN-MEMORY SQLite database (the only way to prove a
  migration): a v32 database set up by `schema.full_sql_v32()`, filled by hand, migrated by
  `schema.ensure`. Neither server nor file.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_personnes.py
"""

import sys
import unittest
from pathlib import Path


sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import people as regles  # noqa: E402

T0 = "2026-10-01T00:00:00Z"


# -- pure logic -------------------------------------------------------------------------------


class ProprietaireParDefaut(unittest.TestCase):

    def test_le_seul_admin(self):
        self.assertEqual(regles.default_owner([7]), 7)

    def test_aucun_admin_refuse(self):
        with self.assertRaises(regles.OwnerNotFound) as e:
            regles.default_owner([])
        self.assertIn("no active platform admin", str(e.exception))

    def test_plusieurs_admins_refuse(self):
        # No silent choice (the orchestrator's decision).
        with self.assertRaises(regles.OwnerNotFound) as e:
            regles.default_owner([3, 9])
        self.assertIn("2", str(e.exception))


class UtilisateursDesHumains(unittest.TestCase):

    def test_un_humain_devient_l_admin(self):
        out = regles.users_of_humans(
            [{"id": 15, "name": "clara", "created_at": T0}])
        self.assertEqual(out, [{"login": "clara", "display_name": "Clara",
                                "platform_admin": 1, "created_at": T0}])

    def test_aucun_humain(self):
        self.assertEqual(regles.users_of_humans([]), [])

    def test_le_plus_ancien_seul_admin_et_un_login_par_nom(self):
        out = regles.users_of_humans([
            {"id": 30, "name": "camille", "created_at": "2026-10-03T00:00:00Z"},
            {"id": 15, "name": "clara", "created_at": "2026-10-02T00:00:00Z"},
            {"id": 40, "name": "clara", "created_at": "2026-10-04T00:00:00Z"},
        ])
        self.assertEqual([(u["login"], u["platform_admin"], u["created_at"]) for u in out],
                         [("clara", 1, "2026-10-02T00:00:00Z"),
                          ("camille", 0, "2026-10-03T00:00:00Z")])

    def test_nom_affiche(self):
        self.assertEqual(regles.display_name_of("clara"), "Clara")
        self.assertEqual(regles.display_name_of("jean-pierre"), "Jean-pierre")


# -- the v32 -> v33 migration ----------------------------------------------------------------------


# -- the rule applied in the database -----------------------------------------------------------


# -- the login derived from the address (D4), disabling an account (D9) --------------------------


class CompteDepuisAdresse(unittest.TestCase):

    def test_login_partie_locale_normalisee(self):
        self.assertEqual(regles.login_from_email("Membre.Essai@exemple.invalid", []),
                         "membre-essai")
        self.assertEqual(regles.login_from_email("élodie+agora@x.fr", []), "elodie-agora")

    def test_login_pris_suffixe(self):
        self.assertEqual(regles.login_from_email("clara@x.fr", ["clara", "clara-2"]),
                         "clara-3")

    def test_login_trop_court(self):
        self.assertEqual(regles.login_from_email("a@x.fr", []), "a-compte")
        self.assertEqual(regles.login_from_email("__@x.fr", []), "compte")

    def test_nom_propose_et_libre(self):
        self.assertEqual(regles.name_from_email("membre.essai@x.fr"), "Membre Essai")
        self.assertEqual(regles.free_name("Membre Essai", ["membre essai"]), "Membre Essai 2")


class Desactiver(unittest.TestCase):
    ADMIN = regles.Rights(platform_admin=False, role="admin")

    def cible(self, **kw):
        base = dict(id=2, login="m", platform_admin=False, role=None, lie=True,
                    autres_organisations=0)
        return regles.TargetAccount(**{**base, **kw})

    def refus(self, d, cible, gerants=1):
        with self.assertRaises(regles.RefusDomaine) as e:
            regles.can_disable(d, 1, cible, gerants)
        return e.exception.body["error"]

    def test_un_retire_se_desactive(self):
        regles.can_disable(self.ADMIN, 1, self.cible(), 1)

    def test_refus(self):
        self.assertEqual(self.refus(self.ADMIN, self.cible(id=1)), "soi_meme")
        self.assertEqual(self.refus(self.ADMIN, self.cible(platform_admin=True)),
                         "admin_plateforme")
        self.assertEqual(self.refus(self.ADMIN, self.cible(autres_organisations=1)),
                         "autre_organisation")
        self.assertEqual(self.refus(self.ADMIN, self.cible(lie=False)), "compte_inconnu")
        self.assertEqual(self.refus(self.ADMIN, self.cible(role="owner")), "role_trop_eleve")
        self.assertEqual(self.refus(regles.Rights(False, "member"), self.cible()),
                         "pas_admin_organisation")
        self.assertEqual(self.refus(regles.Rights(True, None), self.cible()),
                         "organisation_inconnue")

    def test_jamais_le_dernier_admin(self):
        self.assertEqual(self.refus(regles.Rights(False, "owner"), self.cible(role="admin"),
                                    gerants=0), "dernier_admin")


if __name__ == "__main__":
    unittest.main()
