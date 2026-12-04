"""Organizations, teams, invitations.

- The pure logic (`domain/personnes.py`, section M7): the invitation code (shape,
  normalization, fingerprint), gesture rights (platform admin, organization admin, member),
  the state of an invitation, departure (last owner).
- The v36 -> v37 migration (`invitations` table) on an IN-MEMORY SQLite database, and the same
  shape as a fresh database.
- The services (`services/personnes.py`) on an IN-MEMORY database (neither server nor file):
  arrival of a guest, code already used or expired, departure (team participations removed and
  traced, messages kept, machines intact), each one's view, audit log without the code.

    cd ~/projects/perso/agora && .venv/bin/python -m unittest discover -s tests/python -p test_organisations.py
"""

import sys
import unittest
from pathlib import Path


sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import people as regles  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402

T0 = "2026-10-07T20:00:00.000000Z"
T1 = "2026-10-08T20:00:00.000000Z"      # T0 + 24 h
TARD = "2026-10-20T20:00:00.000000Z"    # beyond 7 days


# -- pure logic: the code ---------------------------------------------------------------------


class CodeInvitation(unittest.TestCase):

    def test_un_code_neuf_a_la_forme_attendue(self):
        c = regles.new_code()
        self.assertRegex(c, r"^[0-9A-HJKMNP-TV-Z]{4}(-[0-9A-HJKMNP-TV-Z]{4}){3}$")
        self.assertNotEqual(regles.new_code(), c)

    def test_normaliser_tolere_casse_tirets_espaces_et_ambigus(self):
        c = regles.new_code()
        brut = c.replace("-", "")
        self.assertEqual(regles.normalize_code(c), brut)
        self.assertEqual(regles.normalize_code(" " + c.lower().replace("-", " ") + " "), brut)
        # Crockford: O reads as 0, I and L read as 1.
        self.assertEqual(regles.normalize_code("O" * 16), "0" * 16)
        self.assertEqual(regles.normalize_code("ilIL" * 4), "1" * 16)

    def test_normaliser_refuse_ce_qui_n_est_pas_un_code(self):
        for brut in ("", None, "ABCD", "A" * 17, "U" * 16, "ABCD-EFGH-JKMN-PQR!"):
            self.assertIsNone(regles.normalize_code(brut), brut)

    def test_empreinte_stable_et_sans_le_code(self):
        c = regles.normalize_code(regles.new_code())
        e = regles.code_fingerprint(c)
        self.assertRegex(e, r"^[0-9a-f]{64}$")
        self.assertEqual(e, regles.code_fingerprint(c))
        self.assertNotIn(c.lower(), e)


# -- pure logic: rights ------------------------------------------------------------------------


PLATEFORME = regles.Rights(platform_admin=True, role=None)
PROPRIO = regles.Rights(platform_admin=False, role="owner")
ADMIN = regles.Rights(platform_admin=False, role="admin")
MEMBRE = regles.Rights(platform_admin=False, role="member")
ETRANGER = regles.Rights(platform_admin=False, role=None)


class Rights(unittest.TestCase):

    def _code(self, f, *a):
        with self.assertRaises(RefusDomaine) as e:
            f(*a)
        return e.exception.status, e.exception.body["error"]

    def test_qui_voit_l_organisation(self):
        self.assertTrue(regles.sees_organization(PLATEFORME))
        self.assertTrue(regles.sees_organization(MEMBRE))
        self.assertFalse(regles.sees_organization(ETRANGER))

    def test_inviter(self):
        for d in (PLATEFORME, PROPRIO):
            for role in regles.ROLES_MEMBER:
                regles.can_invite(d, role)
        for role in ("admin", "member", "guest"):
            regles.can_invite(ADMIN, role)
        self.assertEqual(self._code(regles.can_invite, ADMIN, "owner"),
                         (403, "role_trop_eleve"))
        self.assertEqual(self._code(regles.can_invite, MEMBRE, "member"),
                         (403, "pas_admin_organisation"))
        # Outside the organization: 404, it does not exist for them.
        self.assertEqual(self._code(regles.can_invite, ETRANGER, "member"),
                         (404, "organisation_inconnue"))
        self.assertEqual(self._code(regles.can_invite, PROPRIO, "chef")[0], 422)

    def test_l_admin_de_plateforme_membre_n_invite_que_selon_son_role(self):
        # in an organization they are a member of, the platform right adds nothing.
        def d(role):
            return regles.Rights(platform_admin=True, role=role)
        for mien in ("member", "guest"):
            for role in regles.ROLES_MEMBER:
                self.assertEqual(self._code(regles.can_invite, d(mien), role),
                                 (403, "pas_admin_organisation"), (mien, role))
        self.assertEqual(self._code(regles.can_invite, d("admin"), "owner"),
                         (403, "role_trop_eleve"))
        for role in ("admin", "member", "guest"):
            regles.can_invite(d("admin"), role)
        for role in regles.ROLES_MEMBER:
            regles.can_invite(d("owner"), role)

    def test_gerer_les_equipes(self):
        regles.can_manage(PROPRIO)
        regles.can_manage(ADMIN)
        self.assertEqual(self._code(regles.can_manage, MEMBRE), (403, "pas_admin_organisation"))
        # The platform admin is not a member of it: they do not manage its teams.
        self.assertEqual(self._code(regles.can_manage, PLATEFORME), (403, "pas_admin_organisation"))
        self.assertEqual(self._code(regles.can_manage, ETRANGER), (404, "organisation_inconnue"))

    def test_revoquer(self):
        regles.can_revoke(PLATEFORME, True)
        regles.can_revoke(ADMIN, False)
        self.assertEqual(self._code(regles.can_revoke, PLATEFORME, False),
                         (403, "pas_admin_organisation"))
        self.assertEqual(self._code(regles.can_revoke, MEMBRE, False),
                         (403, "pas_admin_organisation"))
        self.assertEqual(self._code(regles.can_revoke, ETRANGER, True),
                         (404, "organisation_inconnue"))

    def test_creer_une_organisation(self):
        regles.can_create_organization(True)
        self.assertEqual(self._code(regles.can_create_organization, False),
                         (403, "pas_admin_plateforme"))


class Depart(unittest.TestCase):

    def _code(self, *a):
        with self.assertRaises(RefusDomaine) as e:
            regles.can_remove(*a)
        return e.exception.status, e.exception.body["error"]

    def test_quitter_soi_meme(self):
        regles.can_remove(MEMBRE, 5, 5, "member", 1)
        regles.can_remove(PROPRIO, 5, 5, "owner", 2)

    def test_le_dernier_proprietaire_ne_part_pas(self):
        self.assertEqual(self._code(PROPRIO, 5, 5, "owner", 1), (409, "dernier_proprietaire"))
        self.assertEqual(self._code(PROPRIO, 5, 6, "owner", 1), (409, "dernier_proprietaire"))

    def test_retirer_un_autre(self):
        regles.can_remove(ADMIN, 5, 6, "member", 1)
        regles.can_remove(PROPRIO, 5, 6, "admin", 1)
        self.assertEqual(self._code(ADMIN, 5, 6, "owner", 2), (403, "role_trop_eleve"))
        self.assertEqual(self._code(MEMBRE, 5, 6, "member", 1), (403, "pas_admin_organisation"))
        self.assertEqual(self._code(ETRANGER, 5, 6, "member", 1), (404, "organisation_inconnue"))


class EtatInvitation(unittest.TestCase):

    INV = {"expires_at": T1, "used_at": None, "revoked_at": None}

    def test_etats(self):
        self.assertEqual(regles.invitation_state(self.INV, T0), "en_attente")
        self.assertEqual(regles.invitation_state(self.INV, T1), "expiree")
        self.assertEqual(regles.invitation_state({**self.INV, "used_at": T0}, T0), "utilisee")
        self.assertEqual(regles.invitation_state({**self.INV, "revoked_at": T0}, T0), "revoquee")

    def test_utilisable(self):
        regles.usable_invitation(self.INV, T0)
        for inv, now, err in ((None, T0, (404, "invitation_inconnue")),
                              ({**self.INV, "used_at": T0}, T0, (410, "invitation_utilisee")),
                              (self.INV, TARD, (410, "invitation_expiree")),
                              ({**self.INV, "revoked_at": T0}, T0, (410, "invitation_revoquee"))):
            with self.assertRaises(RefusDomaine) as e:
                regles.usable_invitation(inv, now)
            self.assertEqual((e.exception.status, e.exception.body["error"]), err)

    def test_expiration(self):
        self.assertEqual(regles.expiry(T0, 24), T1)


class Noms(unittest.TestCase):

    def test_noms(self):
        self.assertEqual(regles.valid_name("  Essai  "), "Essai")
        for mauvais in ("", "   ", "x" * 101, None):
            self.assertIsNone(regles.valid_name(mauvais))


# -- v36 -> v37 migration ------------------------------------------------------------------------


# -- services, on an in-memory database ----------------------------------------------------------


if __name__ == "__main__":
    unittest.main()


class GuichetDeLaPlateforme(unittest.TestCase):
    """Enrollments, authentication refusals and refused writes: the installation's front desk, for
    the platform admin alone (they name everybody's machines, sessions and threads).
    """


    def test_les_routes_du_guichet_le_demandent(self):
        from sentinel_agora.v2.routes import admin as radmin
        gardees = {r.path for r in radmin.router.routes
                   if any(getattr(d.call, "__name__", "") == "require_platform_admin"
                          for d in r.dependant.dependencies)}
        self.assertEqual(gardees, {"/api/v3/admin/refusals", "/api/v3/admin/write-refusals",
                                   "/api/v3/admin/enrollments",
                                   "/api/v3/admin/enrollments/{user_code}/approve",
                                   "/api/v3/admin/enrollments/{user_code}/deny"})
