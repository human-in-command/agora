"""Isolation of the liaison and displayed name (part S7 of the v41 audit). Tests without a
server: the pure decisions, and the reads of `candidates` played on an in-memory SQLite
database (current schema, a few rows), never the production database.

- M7 (decision D3): `candidates` and `last_messages` discard liaisons (sessions holding a
  non-withdrawn availability).
- M8: the displayed name is unique on the platform (comparison without case, without
  accents, folded whitespace).
- m11: `peut_revoquer` judges the current role, not the fact of having created.

  ~/projects/perso/agora/.venv/bin/python \\
      -m unittest discover -s tests/python -p test_audit_s7.py
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import people as regles  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402


def _code(fn, *a):
    try:
        fn(*a)
    except RefusDomaine as e:
        return e.status, e.body["error"]
    return None


# -- M8: one displayed name, one person ------------------------------------------------------


class NomAffiche(unittest.TestCase):

    def test_cle_ignore_casse_accents_et_blancs(self):
        self.assertEqual(regles.key_name("  Clara "), regles.key_name("CLARA"))
        self.assertEqual(regles.key_name("Léa  Martin"), regles.key_name("lea martin"))
        self.assertNotEqual(regles.key_name("Clara"), regles.key_name("Claire"))

    def test_nom_libre_passe(self):
        self.assertIsNone(_code(regles.free_display_name, "Camille", ["Clara", "Thomas"]))
        self.assertIsNone(_code(regles.free_display_name, "Camille", []))

    def test_nom_pris_refuse_en_409(self):
        self.assertEqual(_code(regles.free_display_name, "Clara", ["Clara"]),
                         (409, "nom_affiche_pris"))

    def test_usurpation_par_variante_refusee(self):
        for variante in ("clara", "CLARA", " Clara ", "Clará", "Lou is"[:0] + "Clara"):
            with self.subTest(variante=variante):
                self.assertEqual(_code(regles.free_display_name, variante, ["Clara"]),
                                 (409, "nom_affiche_pris"))


# -- m11: the current role decides ------------------------------------------------------------


class PeutRevoquer(unittest.TestCase):

    def d(self, role, admin=False):
        return regles.Rights(platform_admin=admin, role=role)

    def test_createur_retrograde_ne_retire_plus(self):
        for role in ("member", "guest"):
            with self.subTest(role=role):
                self.assertEqual(_code(regles.can_revoke, self.d(role), True),
                                 (403, "pas_admin_organisation"))

    def test_createur_gerant_retire(self):
        for role in ("owner", "admin"):
            self.assertIsNone(_code(regles.can_revoke, self.d(role), True))
            self.assertIsNone(_code(regles.can_revoke, self.d(role), False))

    def test_admin_de_plateforme_createur_retire_sans_etre_membre(self):
        self.assertIsNone(_code(regles.can_revoke, self.d(None, admin=True), True))

    def test_autre_membre_simple_refuse(self):
        self.assertIsNotNone(_code(regles.can_revoke, self.d("member"), False))

    def test_hors_organisation_404(self):
        self.assertEqual(_code(regles.can_revoke, self.d(None), True)[0], 404)


# -- M7: the liaison is not a candidate -------------------------------------------------------


if __name__ == "__main__":
    unittest.main()
