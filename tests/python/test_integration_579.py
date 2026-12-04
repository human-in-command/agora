"""A tool's integration level (derived from spawn and terminate), its family, the deprecated
state (cursor-ide), the order of tool lists and the resolution of a family name at spawn.
Pure tests: neither database nor server.

    .venv/bin/python -m unittest discover -s tests/python -p test_integration_579.py
"""

import importlib
import sys
import unittest
from datetime import datetime, timezone
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import integration as di  # noqa: E402
from sentinel_agora.v2.domain import launch as dl  # noqa: E402
# The module, not the `postes` function that the package re-exports under that name.
vp = importlib.import_module("sentinel_agora.v2.services.capabilities.hosts")

NOW = datetime(2026, 10, 10, 9, 0, tzinfo=timezone.utc)
SPAWN, TERM = dl.TYPE_LAUNCH, dl.TYPE_TERMINATE


def _decl(*caps):
    return {"presentes": {c: {} for c in caps}, "depots": ["ws"]}


def _inst(id_, outil, *caps, machine="sentinel", vu=NOW):
    return {"id": id_, "machine": machine, "outil": outil, "mesure_le": vu,
            "capacites": _decl(*caps), "proprietaire": 1}


class Niveau(unittest.TestCase):
    def test_les_poids_suivent_les_identifiants_du_lancement(self):
        self.assertEqual(dict(di.WEIGHTS), {SPAWN: 4, TERM: 2})

    def test_derive_des_capacites_presentes(self):
        self.assertEqual(di.niveau(_decl(SPAWN, TERM)), 6)
        self.assertEqual(di.niveau(_decl(SPAWN)), 4)
        self.assertEqual(di.niveau(_decl(TERM)), 2)
        self.assertEqual(di.niveau(_decl()), 0)

    def test_les_absentes_et_les_autres_capacites_ne_comptent_pas(self):
        d = {"presentes": {"agora/session.wake.push": {}}, "absentes": {SPAWN: "non"}}
        self.assertEqual(di.niveau(d), 0)

    def test_sans_declaration_zero(self):
        for d in (None, {}, {"presentes": None}, {"presentes": []}, "x"):
            self.assertEqual(di.niveau(d), 0)

    def test_cursor_agent_au_dessus_de_cursor_ide(self):
        # The declarations of the two Cursor adapters (agent.go, ide.go).
        agent = _decl(SPAWN, TERM)
        ide = {"presentes": {"agora/session.wake.push": {}},
               "absentes": {SPAWN: "l'IDE ne se lance pas à distance", TERM: "x"}}
        self.assertGreater(di.niveau(agent), di.niveau(ide))


class FamilleEtDeprecie(unittest.TestCase):
    def test_familles(self):
        self.assertEqual(di.famille("cursor-agent"), "cursor")
        self.assertEqual(di.famille("cursor-ide"), "cursor")
        self.assertEqual(di.famille("claude-code"), "claude")
        self.assertEqual(di.famille("zcode"), "zcode")
        self.assertEqual(di.famille("autre"), "autre")

    def test_seul_cursor_ide_est_deprecie(self):
        self.assertTrue(di.deprecated("cursor-ide"))
        for o in ("cursor-agent", "claude-code", "zcode", "autre", None):
            self.assertFalse(di.deprecated(o))

    def test_champs(self):
        self.assertEqual(di.fields("cursor-ide", 0),
                         {"famille": "cursor", "niveau": 0, "deprecie": True})


class Ordre(unittest.TestCase):
    def test_non_deprecie_d_abord_puis_niveau_puis_nom(self):
        items = [("cursor-ide", 6), ("zcode", 4), ("cursor-agent", 6), ("claude-code", 6),
                 ("autre", 0)]
        tri = di.sort_rows(items, lambda x: x[0], lambda x: x[1])
        self.assertEqual([o for o, _ in tri],
                         ["claude-code", "cursor-agent", "zcode", "autre", "cursor-ide"])

    def test_un_deprecie_passe_apres_meme_un_niveau_inferieur(self):
        tri = di.sort_rows([("cursor-ide", 6), ("x", 0)], lambda x: x[0], lambda x: x[1])
        self.assertEqual(tri[0][0], "x")


class Offres(unittest.TestCase):
    def _offres(self, insts):
        return dl.offers(insts, NOW, 90, lambda v: v)

    def test_l_offre_porte_niveau_famille_deprecie(self):
        o = self._offres([_inst(1, "cursor-agent", SPAWN, TERM)])[0]
        self.assertEqual(o.niveau, 6)
        v = o.vue()
        self.assertEqual((v["famille"], v["niveau"], v["deprecie"]), ("cursor", 6, False))

    def test_tri_par_machine_puis_ordre(self):
        insts = [_inst(1, "zcode", SPAWN, machine="b"), _inst(2, "claude-code", SPAWN, TERM, machine="b"),
                 _inst(3, "cursor-agent", SPAWN, machine="a")]
        tri = dl.sort_offers(self._offres(insts))
        self.assertEqual([(o.machine, o.outil) for o in tri],
                         [("a", "cursor-agent"), ("b", "claude-code"), ("b", "zcode")])

    def test_indisponibles_portent_les_champs_et_suivent_l_ordre(self):
        insts = [_inst(1, "cursor-ide"), _inst(2, "zcode", TERM)]
        out = dl.indisponibles(1, insts, [], NOW, 90, lambda v: v)
        self.assertEqual([d["outil"] for d in out], ["zcode", "cursor-ide"])
        self.assertEqual((out[1]["famille"], out[1]["niveau"], out[1]["deprecie"]),
                         ("cursor", 0, True))
        self.assertIn("raison", out[0])


class Resoudre(unittest.TestCase):
    def _offres(self, insts):
        return dl.offers(insts, NOW, 90, lambda v: v)

    def test_la_famille_cursor_choisit_cursor_agent(self):
        offers = self._offres([_inst(1, "cursor-agent", SPAWN, TERM),
                               _inst(2, "claude-code", SPAWN, TERM)])
        self.assertEqual(di.resolve_one("cursor", "sentinel", offers), "cursor-agent")
        self.assertEqual(di.resolve_one("claude", "sentinel", offers), "claude-code")

    def test_cursor_ide_deprecie_ne_passe_qu_apres(self):
        # A cursor-ide able to spawn (future connector) stays second.
        offers = self._offres([_inst(1, "cursor-ide", SPAWN, TERM),
                               _inst(2, "cursor-agent", SPAWN)])
        self.assertEqual(di.resolve_one("cursor", "sentinel", offers), "cursor-agent")

    def test_un_deprecie_seul_est_retenu(self):
        offers = self._offres([_inst(1, "cursor-ide", SPAWN)])
        self.assertEqual(di.resolve_one("cursor", "sentinel", offers), "cursor-ide")

    def test_un_nom_d_outil_exact_se_garde(self):
        offers = self._offres([_inst(1, "cursor-agent", SPAWN)])
        for nom in ("cursor-agent", "cursor-ide", "zcode", "inconnu"):
            self.assertEqual(di.resolve_one(nom, "sentinel", offers), nom)

    def test_aucun_outil_de_la_famille_ne_lance_sur_ce_poste(self):
        offers = self._offres([_inst(1, "cursor-agent", SPAWN, machine="autre"),
                               _inst(2, "claude-code", SPAWN)])
        self.assertIsNone(di.resolve_one("cursor", "sentinel", offers))

    def test_raison_de_famille(self):
        r = di.family_reason("cursor", "sentinel", {"cursor-ide": "ne lance pas"})
        self.assertIn("cursor-ide : ne lance pas", r)
        r = di.family_reason("cursor", "sentinel", {})
        self.assertIn("cursor-agent, cursor-ide", r)


class VuePostes(unittest.TestCase):
    def test_installations_et_inventaire_ordonnes(self):
        poste = {"installations": [
                    {"outil": "cursor-ide", **di.fields("cursor-ide", 0)},
                    {"outil": "cursor-agent", **di.fields("cursor-agent", 6)}],
                 "inventaire": {"outils": [{"outil": "cursor-ide", "etat": "confirme"},
                                           {"outil": "zcode", "etat": "detecte"},
                                           {"outil": "cursor-agent", "etat": "confirme"}],
                                "racines": []}}
        vp.order_tools(poste)
        self.assertEqual([i["outil"] for i in poste["installations"]],
                         ["cursor-agent", "cursor-ide"])
        outils = poste["inventaire"]["outils"]
        self.assertEqual([o["outil"] for o in outils], ["cursor-agent", "zcode", "cursor-ide"])
        self.assertEqual(outils[1]["niveau"], 0)
        self.assertTrue(outils[2]["deprecie"])
        self.assertEqual(outils[0]["etat"], "confirme")

    def test_sans_inventaire(self):
        poste = {"installations": [], "inventaire": None}
        vp.order_tools(poste)
        self.assertIsNone(poste["inventaire"])


if __name__ == "__main__":
    unittest.main()
