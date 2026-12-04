"""An account's main machine (pure functions)."""

import unittest
from datetime import datetime, timedelta, timezone

from sentinel_agora.v2.domain import capabilities as dc
from sentinel_agora.v2.services.capabilities.accounts import main_of

NOW = datetime(2026, 11, 18, 12, 0, tzinfo=timezone.utc)


def vu(minutes: int) -> dict:
    return {"vu_le": (NOW - timedelta(minutes=minutes)).isoformat()}


class MachinePrincipale(unittest.TestCase):
    def test_en_place_vivante_reste(self):
        postes = {"sentinel": vu(5), "alien": vu(0)}
        self.assertEqual(dc.main_machine(postes, "sentinel", "alien", "alien", NOW), "sentinel")

    def test_en_place_disparue_reprise_par_celle_qui_declare(self):
        postes = {"sentinel": vu(31), "alien": vu(0)}
        self.assertEqual(dc.main_machine(postes, "sentinel", None, "alien", NOW), "alien")
        self.assertEqual(dc.main_machine({"alien": vu(0)}, "sentinel", None, "alien", NOW),
                         "alien")

    def test_sans_principale_la_derniere_mesure_si_vivante(self):
        postes = {"sentinel": vu(10), "alien": vu(0)}
        self.assertEqual(dc.main_machine(postes, None, "sentinel", "alien", NOW), "sentinel")
        postes["sentinel"] = vu(40)
        self.assertEqual(dc.main_machine(postes, None, "sentinel", "alien", NOW), "alien")

    def test_fin_principale(self):
        self.assertEqual(dc.main_end({"sentinel": vu(10)}, "sentinel"),
                         NOW + timedelta(minutes=20))
        self.assertIsNone(dc.main_end({}, "sentinel"))

    def test_principale_de_seulement_si_elle_declare(self):
        self.assertEqual(main_of({"principale": "a", "postes": {"a": {}}}), "a")
        self.assertIsNone(main_of({"principale": "a", "postes": {"b": {}}}))
        self.assertIsNone(main_of({}))


if __name__ == "__main__":
    unittest.main()
