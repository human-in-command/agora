"""`agora lancer --effort <level>`: the reasoning level of the spawned session, `raisonnement`
field of the spawn. claude-code: a level of `claude --effort`; zcode: any well-formed level
(the tool checks it against the model); a tool without a level at spawn (cursor-agent) is
refused. The level goes into the action's `parametres`, where a handoff takes it over. Pure
tests: neither database nor server.

    .venv/bin/python -m unittest discover -s tests/python -p test_effort_lancer_53.py
"""

import json
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from pydantic import ValidationError  # noqa: E402

from sentinel_agora.v2.domain import launch as dl  # noqa: E402
from sentinel_agora.v2.domain import handoffs as dr  # noqa: E402
from sentinel_agora.v2.routes import messages  # noqa: E402,F401 breaks the requests <-> messages cycle
from sentinel_agora.v2.routes import machines  # noqa: E402


class VerifierRaisonnement(unittest.TestCase):
    def test_absent_le_defaut_de_l_outil(self):
        for v in (None, "", "  "):
            self.assertIsNone(dl.check_reasoning("claude-code", v))
            self.assertIsNone(dl.check_reasoning("cursor-agent", v))

    def test_claude_ses_niveaux(self):
        for n in ("low", "medium", "high", "xhigh", "max"):
            self.assertEqual(dl.check_reasoning("claude-code", n), n)
        self.assertEqual(dl.check_reasoning("claude-code", " low "), "low")

    def test_claude_hors_niveaux_refuse(self):
        for n in ("LOW", "minimal", "--max", "x" * 41):
            with self.assertRaises(dl.Refusal) as cm:
                dl.check_reasoning("claude-code", n)
            self.assertEqual((cm.exception.code, cm.exception.statut),
                             ("raisonnement_non_permis", 422))
        with self.assertRaises(dl.Refusal) as cm:
            dl.check_reasoning("claude-code", "minimal")
        self.assertIn("low, medium, high, xhigh, max", cm.exception.why_text)

    def test_zcode_tout_niveau_bien_forme(self):
        self.assertEqual(dl.check_reasoning("zcode", "high"), "high")
        self.assertEqual(dl.check_reasoning("zcode", "max"), "max")
        with self.assertRaises(dl.Refusal):
            dl.check_reasoning("zcode", "-p")

    def test_outil_sans_niveau_refuse(self):
        with self.assertRaises(dl.Refusal) as cm:
            dl.check_reasoning("cursor-agent", "high")
        self.assertEqual(cm.exception.code, "raisonnement_non_permis")
        self.assertIn("cursor-agent", cm.exception.why_text)


class RouteLancement(unittest.TestCase):
    def test_le_corps_porte_le_niveau(self):
        b = machines.LaunchIn(machine="s", tool="claude-code", repository="d", role="r",
                            reasoning="low")
        self.assertEqual(b.reasoning, "low")
        self.assertIsNone(machines.LaunchIn(machine="s", tool="o", repository="d", role="r").reasoning)
        with self.assertRaises(ValidationError):
            machines.LaunchIn(machine="s", tool="o", repository="d", role="r", reasoning="x" * 41)


class ReleveGardeLeNiveau(unittest.TestCase):
    def test_le_niveau_du_lancement(self):
        self.assertEqual(dr.reasoning_successor(None, {"raisonnement": "low"}), "low")


class CommandeLancer(unittest.TestCase):
    def test_option_effort(self):
        g = json.loads((Path(__file__).resolve().parents[2] / "connector" / "grammaire.json")
                       .read_text())
        cmds = g["commandes"] if isinstance(g, dict) else g
        lancer = next(c for c in cmds if c["nom"] == "lancer")
        opts = {o["nom"]: o for o in lancer["opts"]}
        self.assertEqual(opts["effort"]["drapeaux"], ["--effort"])
        self.assertFalse(opts["effort"]["requis"])


if __name__ == "__main__":
    unittest.main()
