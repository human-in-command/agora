"""Incident: the `modes` sub-capability of `agora/session.terminate`, accepted by the domain but
forgotten in the ROUTE model (`extra=forbid`): the connector's whole declaration was refused
with a 422. Test on the route layer, without server or database.

    .venv/bin/python -m unittest discover -s tests/python -p test_declaration_modes.py
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from pydantic import ValidationError  # noqa: E402

from sentinel_agora.v2.routes import messages  # noqa: E402,F401 breaks the requests <-> messages cycle
from sentinel_agora.v2.routes import machines  # noqa: E402
from machine_bodies import installation  # noqa: E402


class ModesALaRoute(unittest.TestCase):
    def test_installation_avec_modes_acceptee(self):
        it = installation({"outil": "claude-code", "presentes": {
            "agora/session.terminate": {"via": "claude stop <job>", "fiabilite": "observe",
                                        "modes": ["cle", "pid"]}}})
        self.assertEqual(it.present["agora/session.terminate"].modes, ["cle", "pid"])

    def test_sans_modes_inchange(self):
        c = machines.CapabilityConnectorIn(via="x")
        self.assertNotIn("modes", c.model_dump(exclude_none=True))

    def test_champ_inconnu_toujours_refuse(self):
        with self.assertRaises(ValidationError):
            machines.CapabilityConnectorIn(via="x", inconnu=1)


if __name__ == "__main__":
    unittest.main()
