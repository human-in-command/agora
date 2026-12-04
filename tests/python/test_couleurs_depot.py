"""The scene color of a repository lives in the database: table `repo_colors` (v29 -> v30
migration), plus the YAML table `interface.agent_colors`, removed from agora.yaml.

What is pinned here, without database: the bodies of the door (a stray body is refused, not
interpreted; the slot is bounded to the palette). The YAML without the table still loads.
"""

import sys
import tempfile
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from pydantic import ValidationError

from sentinel_agora.v2.config import load_config
from sentinel_agora.v2.routes.ui.operations import UiColorBody
from sentinel_agora.v2.services import network_view


# The interface acts on behalf of the signed-in user (`clara`, the fixture's first user), like
# `auth.interface_operator`.


# -- the v29 -> v30 migration ----------------------------------------------------------------------


# -- setting through the interface (the route, called as FastAPI would) ---------------------------


# -- the bodies of the door ------------------------------------------------------------------------


class CorpsDeLaPorte(unittest.TestCase):
    """An ambiguous or stray body is refused, not interpreted."""

    def test_case_bornee_au_palet(self):
        for slot in range(network_view.PALETTE):
            self.assertEqual(UiColorBody.model_validate(
                {"repo": "lien", "slot": slot}).slot, slot)
        for slot in (-1, network_view.PALETTE, 99):
            with self.assertRaises(ValidationError):
                UiColorBody.model_validate({"repo": "lien", "slot": slot})

    def test_champs_inconnus_ou_depot_vide_refuses(self):
        with self.assertRaises(ValidationError):
            UiColorBody.model_validate({"repo": "lien", "slot": 1, "au_hasard": True})
        with self.assertRaises(ValidationError):
            UiColorBody.model_validate({"repo": "", "slot": 0})
        with self.assertRaises(ValidationError):
            UiColorBody.model_validate({"slot": 0})


# -- slot assignment (14 shades, one per repository) -----------------------------------------------


class _Cases:
    """`repo_colors` in memory, in place of the queries of `schema_db`."""

    def __init__(self, cases, choisies=()):
        self.cases = dict(cases)
        self.choisies = set(choisies)

    async def cases_depots(self, db, uid):
        return dict(self.cases)

    async def cases_auto(self, db, uid):
        return {r for r in self.cases if r not in self.choisies}

    async def attribuer_cases(self, db, posees, uid):
        for r, c in posees.items():
            self.cases.setdefault(r, c)

    async def reattribuer_cases(self, db, revues, uid):
        for r, c in revues.items():
            if r not in self.choisies:
                self.cases[r] = c


class AttributionDesCases(unittest.TestCase):

    def lire(self, base, repos):
        import asyncio
        avant = network_view.schema_db
        network_view.schema_db = base
        try:
            return asyncio.run(network_view._color_slots(None, repos, user_id=1))
        finally:
            network_view.schema_db = avant

    def test_les_depots_qui_partageaient_une_teinte_en_prennent_chacun_une(self):
        base = _Cases({"a": 0, "b": 0, "c": 1, "d": 1})
        cases = self.lire(base, {"a", "b", "c", "d"})
        self.assertEqual(len(set(cases[r] for r in "abcd")), 4)
        self.assertEqual((cases["a"], cases["c"]), (0, 1))   # the first keeps its own
        self.assertEqual(base.cases, cases)                  # it is written

    def test_une_case_choisie_a_la_main_ne_bouge_jamais(self):
        base = _Cases({"a": 2, "b": 2}, choisies={"a", "b"})
        self.assertEqual(self.lire(base, {"a", "b"}), {"a": 2, "b": 2})

    def test_la_case_auto_cede_a_la_case_choisie(self):
        base = _Cases({"auto": 3, "main": 3}, choisies={"main"})
        cases = self.lire(base, {"auto", "main"})
        self.assertEqual(cases["main"], 3)
        self.assertNotEqual(cases["auto"], 3)

    def test_palet_plein_rien_ne_bouge(self):
        repos = {f"r{i:02d}" for i in range(network_view.PALETTE + 2)}
        base = _Cases({r: i % network_view.PALETTE for i, r in enumerate(sorted(repos))})
        avant = dict(base.cases)
        self.assertEqual(self.lire(base, repos), avant)


# -- the YAML without the table ------------------------------------------------------------------


class YamlSansLaTable(unittest.TestCase):

    def test_la_configuration_tolere_l_absence(self):
        # agora.yaml no longer has `interface.agent_colors`: the section keeps its default (empty
        # table) and loading goes through.
        with tempfile.TemporaryDirectory() as tmp:
            chemin = Path(tmp) / "agora.yaml"
            chemin.write_text("api:\n  port: 7821\ninterface: {}\n", encoding="utf-8")
            config = load_config(str(chemin))
        self.assertEqual(config.interface.agent_colors, {})


if __name__ == "__main__":
    unittest.main()
