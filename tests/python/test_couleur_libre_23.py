"""The free color of a repository.

- the v77 -> v78 migration adds `repo_colors.couleur`, NULL everywhere: each repository keeps
  its slot, its signature and its owner; the CHECK only admits lowercase `#rrggbb`;
- `PUT /v2/ui/reseau/couleur`: `{repo, slot}` as before, or `{repo, couleur}` (normalized to
  lowercase); an invalid color, both fields or none: refused; a slot erases the color (back
  to the palette); the color does not change the slot, and a repository without a row receives
  the least shared slot;
- `color_hex` next to `color_slot`: Network view, `GET /v2/postes`, a thread's sheet
  (`teintes.couleurs`), `depart` event.

An in-memory database, no server: the route is called directly, with the caller the
authentication dependency would have built.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_couleur_libre_23.py
"""

import sys
import unittest
from pathlib import Path

from pydantic import ValidationError

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import leave as dq  # noqa: E402
from sentinel_agora.v2.domain import hues  # noqa: E402
from sentinel_agora.v2.routes.ui import operations  # noqa: E402


class Corps(unittest.TestCase):
    def test_case_ou_couleur(self):
        self.assertEqual(operations.UiColorBody(repo="agora", slot=13).slot, 13)
        b = operations.UiColorBody(repo="agora", color="#A0B1C2")
        self.assertEqual((b.slot, b.color), (None, "#a0b1c2"))

    def test_couleur_invalide_refusee(self):
        for valeur in ("a0b1c2", "#a0b1c", "#a0b1c2ff", "#g0b1c2", "rouge", "", " #a0b1c2"):
            with self.assertRaises(ValidationError, msg=valeur):
                operations.UiColorBody(repo="agora", color=valeur)

    def test_l_une_ou_l_autre(self):
        with self.assertRaises(ValidationError):
            operations.UiColorBody(repo="agora")
        with self.assertRaises(ValidationError):
            operations.UiColorBody(repo="agora", slot=1, color="#a0b1c2")
        with self.assertRaises(ValidationError):
            operations.UiColorBody(repo="agora", slot=None, color=None)

    def test_la_docstring_dit_le_contrat(self):
        doc = operations.ui_color.__doc__
        for attendu in ("{repo, slot}", "{repo, couleur}", "#rrggbb", "color_hex", "efface"):
            self.assertIn(attendu, doc)


class Vues(unittest.TestCase):
    def test_teintes_d_un_fil(self):
        v = hues.pour(1, {"agora": 3}, [], {"agora": "#c0ffee", "": "#000000", "x": 3})
        self.assertEqual(v["cases"], {"agora": 3})
        self.assertEqual(v["couleurs"], {"agora": "#c0ffee"})
        self.assertEqual(hues.pour(None, {"agora": 3}, [], {"agora": "#c0ffee"})["couleurs"], {})
        self.assertEqual(hues.vue({"agora": 3}, [])["couleurs"], {})

    def test_depart(self):
        q = dq.qui(handle="a@m", nom="a@m#r", role="r", code="c", repo="agora", color_slot=3,
                   equipe=False, color_hex="#c0ffee")
        self.assertEqual((q["color_slot"], q["color_hex"]), (3, "#c0ffee"))
        q = dq.qui(handle="a@m", nom="a@m#r", role="r", code="c", repo="agora", color_slot=3,
                   equipe=True, color_hex="#c0ffee")
        self.assertEqual((q["color_slot"], q["color_hex"]), (None, None))
        q = dq.qui(handle="a@m", nom="a@m", role=None, code=None, repo="agora", color_slot=3,
                   equipe=False)
        self.assertIsNone(q["color_hex"])


if __name__ == "__main__":
    unittest.main()
