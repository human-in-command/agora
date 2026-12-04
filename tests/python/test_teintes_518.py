"""A session's shade in a thread is that of its repository in the Network view. Neither database
nor server.

- **The thread sheet's `teintes` field** (`domain/teintes.vue`): the user's repository slots
  and the handoff links (successor -> handed off); neither someone else's slots nor links;
  without a user, nothing.
- **Server / front agreement**: the output of `domain/teintes.vue` is read by `teintes-pur.js`
  (replayed by node); the sheet (`thread_view`) does set the `teintes` key, and the front's
  palette has the size of `vue_reseau.PALETTE`. The field enters no route body (the sheet is a
  dict, without a response model): the test pins the key and its shape.

    cd ~/projects/perso/agora && .venv/bin/python -m unittest discover -s tests/python -p test_teintes_518.py
"""

import json
import sys
import unittest
from pathlib import Path

ICI = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ICI))

from sentinel_agora.v2.domain import hues as T  # noqa: E402


class Forme(unittest.TestCase):
    def test_cases_et_liens(self):
        v = T.vue({"lien": 1, "forge": 4},
                  [{"releve_code": "rel", "de_code": "anc", "de_repo": "lien"}])
        self.assertEqual(v, {"cases": {"lien": 1, "forge": 4}, "couleurs": {},
                             "releves": {"rel": {"de": "anc", "repo": "lien"}}})

    def test_rien(self):
        self.assertEqual(T.vue({}, []), {"cases": {}, "couleurs": {}, "releves": {}})
        self.assertEqual(T.vue(None, None), {"cases": {}, "couleurs": {}, "releves": {}})

    def test_un_lien_sans_code_est_ecarte(self):
        v = T.vue({}, [{"releve_code": None, "de_code": "a", "de_repo": "x"},
                       {"releve_code": "r", "de_code": None, "de_repo": "x"}])
        self.assertEqual(v["releves"], {})

    def test_un_depot_sans_nom_ou_case_invalide_est_ecarte(self):
        v = T.vue({"": 1, "ok": 2, "mauvais": None, "texte": "3"}, [])
        self.assertEqual(v["cases"], {"ok": 2})

    def test_json(self):
        json.dumps(T.vue({"a": 0}, [{"releve_code": "r", "de_code": "a", "de_repo": None}]))

    def test_depot_de_la_relayee_inconnu_garde_le_lien(self):
        v = T.vue({}, [{"releve_code": "r", "de_code": "a", "de_repo": None}])
        self.assertEqual(v["releves"], {"r": {"de": "a", "repo": None}})


class Autrui(unittest.TestCase):
    def test_sans_utilisateur_rien(self):
        self.assertEqual(T.pour(None, {"a": 1}, [{"releve_code": "r", "de_code": "a",
                                                  "de_repo": "a", "proprietaire": 3}]),
                         {"cases": {}, "couleurs": {}, "releves": {}})

    def test_les_liens_d_autrui_sont_ecartes(self):
        liens = [{"releve_code": "r1", "de_code": "a1", "de_repo": "secret", "proprietaire": 9},
                 {"releve_code": "r2", "de_code": "a2", "de_repo": "mien", "proprietaire": 3}]
        v = T.pour(3, {"mien": 0}, liens)
        self.assertEqual(list(v["releves"]), ["r2"])
        self.assertNotIn("secret", json.dumps(v))


if __name__ == "__main__":
    unittest.main()
