"""The role of a session spawned by Agora. A `claude --bg` session is born from a pool of the
Claude Code daemon, which does not pass on the environment of its spawn: the connector
declares it without a role as long as it does not know its key. When the session is attached
to its spawn, Agora then sets the role requested at spawn, only if it has none (an attachment
never replaces the role a session gave itself).

PURE tests: neither database, nor server, nor network.
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain.launch import role_on_attach  # noqa: E402


class RoleAuRattachement(unittest.TestCase):
    def test_role_vide_recoit_celui_du_lancement(self):
        self.assertEqual(role_on_attach(None, {"role": "Lien — retrait"}), "Lien — retrait")
        self.assertEqual(role_on_attach("  ", {"role": " relecteur "}), "relecteur")

    def test_role_deja_pose_garde(self):
        self.assertIsNone(role_on_attach("pilote", {"role": "relecteur"}))

    def test_lancement_sans_role(self):
        for p in ({}, {"role": None}, {"role": ""}, {"role": "  "}, None, {"role": 3}):
            self.assertIsNone(role_on_attach(None, p), p)


if __name__ == "__main__":
    unittest.main()
