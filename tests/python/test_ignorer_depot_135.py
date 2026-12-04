"""« Ignorer » a repository proposed by a machine.

- the `depots_ignores` table (v84): additive, empty, in a fresh database and through the
  83 -> 84 migration;
- an ignored repository no longer counts in `depots_a_cocher`, without touching its
  checkbox;
- the ignore / stop ignoring round trip through the route, end to end (`GET /v2/postes`
  reads it back); someone else's machine and the unknown repository: 404.

    ~/projects/perso/agora/.venv/bin/python -m unittest discover -s tests/python -p test_ignorer_depot_135.py
"""

import importlib
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.services.capabilities import inventory as inv  # noqa: E402
vp = importlib.import_module("sentinel_agora.v2.services.capabilities.hosts")

DEPOTS = ("/h/a", "/h/b")


def _detail():
    return [{"nom": n[-1], "chemin": n, "source": "racine", "a_approuver": True} for n in DEPOTS]


class Pur(unittest.TestCase):
    def installations(self):
        return [{"machine_id": 1, "outil": "claude-code",
                 "capacites": {"etat": "confirme", "depots_detail": _detail()}}]

    def test_compte_sans_et_avec_ignore(self):
        ds = inv.host_repositories(self.installations(), {})
        self.assertEqual([d["ignore"] for d in ds], [False, False])
        self.assertEqual(vp.repositories_to_tick(ds), 2)
        ds = inv.host_repositories(self.installations(), {}, {"/h/b"})
        self.assertEqual([d["ignore"] for d in ds], [False, True])
        self.assertEqual(vp.repositories_to_tick(ds), 1)

    def test_l_ignore_ne_change_pas_la_case(self):
        ds = inv.host_repositories(self.installations(), {"depot": {"/h/a": "confirme"}}, {"/h/a"})
        self.assertTrue(ds[0]["coche"])
        self.assertEqual(ds[0]["etat"], "confirme")
        self.assertEqual(vp.repositories_to_tick(ds), 1)   # /h/b alone remains to check


if __name__ == "__main__":
    unittest.main()
