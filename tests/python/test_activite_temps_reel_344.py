"""Real-time fingerprint `activite_rev` of open sessions (pure test)."""

from __future__ import annotations

from datetime import datetime, timezone
import unittest

from sentinel_agora.v2.services.activity import lines_fingerprint


class TestActiviteTempsReel344(unittest.TestCase):
    def setUp(self) -> None:
        self.now = datetime(2026, 11, 27, 0, 30, 0, tzinfo=timezone.utc)
        self.frais = "2026-11-27T00:29:55.000000Z"

    def test_change_au_debut_et_a_la_fin_d_un_tour_mais_pas_au_rappel_identique(self) -> None:
        base = [{
            "id": 4175,
            "activite_etat": "inactif",
            "activite_detail": None,
            "activite_le": self.frais,
            "en_tour": 0,
            "mesure_le": self.frais,
            "agent_type": "gemini",
            "proprietaire": 1,
        }]
        r0 = lines_fingerprint(base, 1, self.now)
        # Identical reminder at a new second: same fingerprint (no useless GET /api/activite)
        r0_bis = lines_fingerprint([{**base[0], "activite_le": "2026-11-27T00:29:59.000000Z"}], 1, self.now)
        self.assertEqual(r0, r0_bis)

        # Turn start: fingerprint changes immediately
        en_travail = [{**base[0], "activite_etat": "travaille", "activite_detail": "tour", "en_tour": 1}]
        r1 = lines_fingerprint(en_travail, 1, self.now)
        self.assertNotEqual(r0, r1)

        # Session whose activite_etat is unknown but en_tour=1: detected too
        via_en_tour = [{**base[0], "activite_etat": "inconnu", "en_tour": 1}]
        r2 = lines_fingerprint(via_en_tour, 1, self.now)
        self.assertNotEqual(r0, r2)

    def test_filtre_par_proprietaire_et_exclut_les_humains(self) -> None:
        rows = [
            {"id": 10, "activite_etat": "travaille", "activite_detail": "tour",
             "activite_le": self.frais, "en_tour": 1, "mesure_le": self.frais,
             "agent_type": "claude-code", "proprietaire": 2},
            {"id": 11, "activite_etat": "travaille", "activite_detail": "tour",
             "activite_le": self.frais, "en_tour": 1, "mesure_le": self.frais,
             "agent_type": "humain", "proprietaire": 1},
        ]
        self.assertEqual(lines_fingerprint(rows, 1, self.now), "")
        self.assertEqual(lines_fingerprint(rows, 2, self.now), "10:travaille:tour:1")


if __name__ == "__main__":
    unittest.main()
