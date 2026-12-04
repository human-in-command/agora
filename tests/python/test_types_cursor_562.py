"""The connector's two Cursor tools declare themselves under their own agent type, `cursor-ide`
(IDE hooks) and `cursor-agent` (the CLI spawned by the connector); Agora admits them, by
default and in the service configuration. Pure tests: the configuration is read, without
database or server.
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora import naming  # noqa: E402
from sentinel_agora.v2 import config  # noqa: E402
from instance_locale import avec_agora_yaml  # noqa: E402

TYPES = ("cursor-ide", "cursor-agent")


class TypesCursor(unittest.TestCase):
    def test_admis_par_defaut(self):
        for t in TYPES:
            self.assertIs(config.DEFAULT_AGENT_TYPES.get(t), True, t)

    @avec_agora_yaml

    def test_admis_par_la_configuration_du_service(self):
        cfg = config.load_config(str(Path(__file__).resolve().parents[2] / "agora.yaml"))
        for t in TYPES:
            self.assertIs(cfg.agent_types.get(t), True, t)
        self.assertIs(cfg.agent_types.get("cursor"), True)

    def test_nom_derive(self):
        self.assertEqual(naming.derived_name("cursor-ide", "controlwindows"), "controlwindows-cursor-ide")
        self.assertEqual(naming.derived_name("cursor-agent", "controlwindows"), "controlwindows-cursor-agent")


if __name__ == "__main__":
    unittest.main()
