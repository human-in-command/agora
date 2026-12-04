"""A disabled account: its machines and agents stop.

Pure tests, without database or server: the token refusal (`auth.refus_compte_desactive`) and
the recall of long waits (`auth.deconnexion`), which falls when the owner has just been
disabled.
"""

import asyncio
import sys
import unittest
from pathlib import Path
from types import SimpleNamespace

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2 import auth  # noqa: E402


class Refus(unittest.TestCase):

    def test_compte_desactive_refuse(self):
        e = auth.refus_compte_desactive(False, "suspended", "portable")
        self.assertEqual((e.status, e.body["error"]), (403, "compte_desactive"))
        self.assertIn("reactivate", e.body["what_to_do"])

    def test_actif_ou_operateur_non_concernes(self):
        self.assertIsNone(auth.refus_compte_desactive(False, "active", "portable"))
        self.assertIsNone(auth.refus_compte_desactive(False, None, "portable"))
        self.assertIsNone(auth.refus_compte_desactive(True, "suspended", "operateur"))


class AttenteLongue(unittest.TestCase):

    def _parti(self, m, deconnecte=False):
        async def is_disconnected():
            return deconnecte
        return asyncio.run(auth.deconnexion(SimpleNamespace(is_disconnected=is_disconnected), m)())

    def test_tombe_a_la_desactivation_et_reprend(self):
        m = SimpleNamespace(is_operator=False, user_id=4242)
        self.assertFalse(self._parti(m))
        auth.couper_compte(4242)
        try:
            self.assertTrue(self._parti(m))
            # the operator token and the other owners do not move
            self.assertFalse(self._parti(SimpleNamespace(is_operator=True, user_id=4242)))
            self.assertFalse(self._parti(SimpleNamespace(is_operator=False, user_id=7)))
        finally:
            auth.rendre_compte(4242)
        self.assertFalse(self._parti(m))
        self.assertTrue(self._parti(m, deconnecte=True))


if __name__ == "__main__":
    unittest.main()
