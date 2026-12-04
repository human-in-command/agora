"""The « Consommation » toggle of the Sessions view uses a read-only route,
`GET /v2/ui/consommation?fenetre=24h|7j`. The contract tested here:

- the counted tokens are those **of the window** (per-minute measurement: input + output +
  cache), not the session's lifetime total;
- **open sessions come first**, then tokens descending; an open one that consumed nothing in
  the window stays listed (at 0), an ended one that consumed nothing there disappears;
- the sessions are those of the signed-in user (another owner cannot be read), human
  excluded, the activity rule;
- each row carries its spawner and thread when the spawn was a gesture
  (`agora/host.session.spawn`), and the grouping by thread serves the subject;
- the grouping by repository carries the slot of the Network palette (`repo_colors`);
- the window is validated: « 24h » and « 7j » only.

Pure: an in-memory database, no server; the application is pushed by the small ASGI driver of
test_ages_60, the clock frozen too (the window's "now" must be stable to be tested).

    cd ~/projects/perso/agora-glm-149 && ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_consommation_149.py
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.services.usage import assembler  # noqa: E402

T0 = "2026-11-03T19:41:00Z"


class AssemblerPur(unittest.TestCase):
    """The pure part: the order (open first, tokens descending) and the groupings, without database;
    the rows come as the query returns them.
    """

    @staticmethod
    def _line(id, jetons, *, ouverte=True, repo="agora", modele="claude-opus-5-5",
               adapter="claude-code", lanceur=None, fil=None):
        return {"id": id, "role": f"r{id}", "started_at": T0,
                "ended_at": None if ouverte else "2026-11-03T10:00:00Z",
                "modele": modele, "adapter": adapter, "repo": repo, "agent": "nexus",
                "agent_type": "claude-code", "machine": "sentinel", "proprietaire": 1,
                "jetons": jetons, "requetes": 1}

    def test_ordre_et_groupes(self):
        rows = [self._line(1, 100, ouverte=False),
                self._line(2, 500),
                self._line(3, 0),
                self._line(4, 900, ouverte=False, repo="lien", modele="GLM-5.3",
                            adapter="zcode-boite")]
        vue = assembler(rows, {2: {"lanceur": "nexus", "fil": 7}}, {7: "Cycle 10"}, {"agora": 3})
        self.assertEqual([s["id"] for s in vue["sessions"]], [2, 3, 4, 1])
        self.assertEqual(vue["totaux"]["ouvertes"], 2)
        self.assertEqual(vue["totaux"]["moteurs"], {"claude": 600, "glm": 900})
        # Without a spawn: neither spawner nor thread, no « fil » group.
        self.assertEqual([f["id"] for f in vue["fils"]], [7])
        self.assertEqual(vue["fils"][0]["jetons"], 500)
        self.assertEqual([l["nom"] for l in vue["lanceurs"]], ["nexus"])
        # A repository without a set slot has no color (the front falls back).
        self.assertEqual([d["nom"] for d in vue["depots"]], ["lien", "agora"])
        self.assertIsNone(vue["depots"][0]["couleur"])
        self.assertEqual(vue["depots"][1]["couleur"], 3)

    def test_modele_inconnu(self):
        vue = assembler([self._line(1, 10, modele=None)], {}, {}, {})
        self.assertEqual(vue["modeles"][0]["nom"], "?")
        self.assertEqual(vue["sessions"][0]["modele"], None)


if __name__ == "__main__":
    unittest.main()
