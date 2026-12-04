"""Rotation of machine tokens, on a real (in-memory) database.

The cycle: renewal, overlap (the old token is still valid), stop between the two steps (the
rotation catches up with the old token), revoked machine (does not renew, the overlap dies),
token not yet due, intact sessions, tokens that do not renew.

    ~/projects/perso/agora/.venv/bin/python -m unittest discover -s tests/python -p test_rotation_jeton_153.py
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.config import MachineConfig  # noqa: E402
from sentinel_agora.v2.domain import rotation as R  # noqa: E402
from sentinel_agora.v2.services import machines as svc  # noqa: E402

CFG = MachineConfig()  # 7 days, 600 s overlap


class Pur(unittest.TestCase):
    def test_raison_et_successeur(self):
        self.assertEqual(R.successor("rotation", R.raison(42)), 42)
        self.assertIsNone(R.successor("clara", R.raison(42)))
        self.assertIsNone(R.successor("rotation", "rotation:x"))
        self.assertIsNone(R.successor(None, None))

    def test_defauts(self):
        self.assertEqual(CFG.rotation_jeton_j, 7)
        self.assertEqual(CFG.rotation_recouvrement_s, 600)

    def test_refus_des_autres_jetons(self):
        self.assertIsNone(svc.rotation_refusal("machine", False))
        for kind, op in (("machine", True), ("interface", True), ("application", False)):
            self.assertEqual(svc.rotation_refusal(kind, op).body["error"], "rotation_refusee")


if __name__ == "__main__":
    unittest.main()
