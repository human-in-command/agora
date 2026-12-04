"""The rights table (`policy.py`), gesture by gesture, as a truth table. The expected table is
deliberately copied here: changing a right forces changing this test, hence seeing it. PURE
unit tests.
"""

import itertools
import unittest

from sentinel_agora.v2 import policy

ATTENDU = {
    "fermer": {"createur", "operateur"},
    "rouvrir": {"participant", "operateur", "fil_libre"},
    "renommer": {"createur", "mandataire", "operateur"},
    "poser_but": {"participant", "operateur"},
    "ouvrir": {"agent", "humain"},
    "inviter": {"participant", "humain", "operateur"},
    "joindre": {"agent", "humain"},
    "regler_acces": {"createur"},
    "demander_entree": {"agent"},
    "refuser_entree": {"participant", "humain", "operateur"},
    # any participant removes a third party, the gesture stays traced.
    "retirer": {"participant", "humain", "operateur"},
    # removing oneself: any participant, the human included.
    "quitter": {"participant"},
    "prendre_mandat": {"participant"},
    "inscrire_decision": {"participant"},
    "dire_par_humain": {"mandataire"},
    "deposer": {"participant"},
    # delete a repository: a participant.
    "supprimer_depot": {"participant"},
    "poster": {"participant"},
    "poser_statut": {"destinataire"},
    "retirer_demande": {"auteur"},
    "terminer": {"humain", "operateur", "lanceur", "soi"},
    # hand off: the same kinds as terminate.
    "relayer": {"humain", "operateur", "lanceur", "soi"},
    # the copied checks that join the table.
    "lire": {"participant", "operateur", "heritier"},
    "supprimer_message": {"participant", "operateur"},
    "signaler_ariane": {"participant"},
}
CONFIRMATION = {"fermer": {"participant", "mandataire"}}


class TableDesDroits(unittest.TestCase):

    def test_la_table_est_celle_attendue(self):
        self.assertEqual({g: set(v) for g, v in policy.CAN.items()}, ATTENDU)
        self.assertEqual({g: set(v) for g, v in policy.WITH_CONFIRMATION.items()},
                         CONFIRMATION)

    def test_genres_connus(self):
        for table in (policy.CAN, policy.WITH_CONFIRMATION):
            for geste, genres in table.items():
                self.assertLessEqual(set(genres), set(policy.KINDS), geste)

    def test_verite_genre_par_genre(self):
        for geste, genre in itertools.product(ATTENDU, policy.KINDS):
            self.assertEqual(policy.can(geste, {genre}), genre in ATTENDU[geste],
                             (geste, genre))
            self.assertEqual(policy.can_with_confirmation(geste, {genre}),
                             genre in CONFIRMATION.get(geste, set()), (geste, genre))

    def test_un_genre_suffit_aucun_ne_suffit_pas(self):
        # A participating creator closes without formality; without a kind, nothing.
        self.assertTrue(policy.can("fermer", {"agent", "participant", "createur"}))
        self.assertFalse(policy.can("fermer", {"agent", "participant"}))
        self.assertTrue(policy.can_with_confirmation("fermer", {"agent", "participant"}))
        for geste in ATTENDU:
            self.assertFalse(policy.can(geste, set()), geste)
            self.assertFalse(policy.can(geste, []), geste)

    def test_geste_inconnu(self):
        self.assertFalse(policy.can("detruire", set(policy.KINDS)))
        self.assertFalse(policy.can_with_confirmation("rouvrir", set(policy.KINDS)))

    def test_l_operateur_n_ouvre_ni_n_ecrit(self):
        # never a participant or creator.
        for geste in ("ouvrir", "joindre", "poster", "deposer", "prendre_mandat",
                      "inscrire_decision"):
            self.assertFalse(policy.can(geste, {"operateur"}), geste)


if __name__ == "__main__":
    unittest.main()
