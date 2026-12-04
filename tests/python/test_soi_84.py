"""What a session knows about itself (`agora contexte`: tokens, its account's quota, effort) and
medium effort by default (the user's decision). Pure rules (`domain/self_view.py`), configuration
(`actions.efforts_par_defaut`), default applied at spawn and handoff, service of
`GET /v2/sessions/{id}/capacites` with mocks. Neither database nor server.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_soi_84.py
"""

import asyncio
import importlib
import sys
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest import mock

ICI = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ICI))

from sentinel_agora.v2.config import ConfigError, load_config  # noqa: E402
from sentinel_agora.v2.domain import self_view  # noqa: E402
from sentinel_agora.v2.domain.session import Session  # noqa: E402
from instance_locale import avec_agora_yaml  # noqa: E402
# The module, not the `effectives` function that the package re-exports.
effectives = importlib.import_module("sentinel_agora.v2.services.capabilities.effective")

COMPTES = [
    {"id": 1, "provider": "anthropic", "libelle": "Claude", "proprietaire": 1,
     "capacites": {"postes": {"sentinel": {"outils": ["claude-code"]}}}},
    {"id": 3, "provider": "zai", "libelle": "GLM Coding Plan", "proprietaire": 1,
     "capacites": {"postes": {"sentinel": {"outils": ["zcode"]}}}},
]
QUOTAS = [
    {"compte_id": 1, "fenetre": "5h", "utilisation": 7.0, "remise_le": "R1", "mesure_le": "M"},
    {"compte_id": 1, "fenetre": "semaine", "utilisation": 43.0, "remise_le": "R2",
     "mesure_le": "M"},
    {"compte_id": 3, "fenetre": "5h", "utilisation": 0.1, "remise_le": "R3", "mesure_le": "M"},
]


def _yaml(test, texte):
    d = tempfile.TemporaryDirectory()
    test.addCleanup(d.cleanup)
    p = Path(d.name) / "agora.yaml"
    p.write_text("database:\n  path: /tmp/x.db\n" + texte)
    return str(p)


class Consommation(unittest.TestCase):
    def test_les_compteurs_tels_quels(self):
        row = {"tokens_entree": 264, "tokens_sortie": 48915, "tokens_cache_lu": 18988304,
               "tokens_cache_ecrit": 278025, "tokens_requetes": 123, "tokens_le": "L"}
        self.assertEqual(self_view.usage(row),
                         {"entree": 264, "sortie": 48915, "cache_lu": 18988304,
                          "cache_ecrit": 278025, "requetes": 123, "le": "L"})

    def test_negatif_jamais_envoye(self):
        self.assertIsNone(self_view.usage({"tokens_entree": None, "tokens_le": None}))
        self.assertIsNone(self_view.usage({}))


class Compte(unittest.TestCase):
    def test_le_compte_de_l_outil_sur_la_machine(self):
        self.assertEqual(self_view.account_of(COMPTES, "sentinel", "zcode")["id"], 3)
        self.assertEqual(self_view.account_of(COMPTES, "sentinel", "claude-code")["id"], 1)

    def test_negatif(self):
        for machine, outil in (("nomade", "zcode"), ("sentinel", "cursor-agent"),
                               (None, "zcode"), ("sentinel", None)):
            with self.subTest(machine=machine, outil=outil):
                self.assertIsNone(self_view.account_of(COMPTES, machine, outil))

    def test_quota_les_fenetres_du_compte_seul(self):
        q = self_view.quota(COMPTES[0], QUOTAS)
        self.assertEqual(q["compte"], "Claude")
        self.assertEqual([(f["fenetre"], f["utilisation"], f["unite"]) for f in q["fenetres"]],
                         [("5h", 7.0, "pourcent"), ("semaine", 43.0, "pourcent")])
        self.assertIsNone(self_view.quota(None, QUOTAS))
        solde = self_view.quota({"id": 9, "libelle": "API"},
                          [{"compte_id": 9, "fenetre": "solde EUR", "utilisation": 12.5}])
        self.assertEqual(solde["fenetres"][0]["unite"], "montant")


class Effort(unittest.TestCase):
    def test_mesure_puis_lancement_puis_rien(self):
        self.assertEqual(self_view.effort("max", {"raisonnement": "low"}),
                         {"niveau": "max", "source": "mesure"})
        self.assertEqual(self_view.effort(None, {"raisonnement": "medium"}),
                         {"niveau": "medium", "source": "lancement"})
        for p in (None, {}, {"raisonnement": ""}, {"raisonnement": "  "}):
            with self.subTest(p=p):
                self.assertIsNone(self_view.effort(None, p))


class Configuration(unittest.TestCase):
    @avec_agora_yaml
    def test_la_configuration_du_depot(self):
        c = load_config(str(ICI / "agora.yaml"))
        self.assertEqual(c.actions.efforts_par_defaut, {"claude-code": "medium", "zcode": "high"})

    def test_absente_la_table_est_vide(self):
        self.assertEqual(load_config(_yaml(self, "actions:\n  actif: true\n")).actions
                         .efforts_par_defaut, {})

    def test_un_niveau_refuse_par_l_outil_refuse_le_demarrage(self):
        for mauvais in ("    claude-code: enorme\n", "    cursor-agent: high\n",
                        "    claude-code: ''\n", "    '': medium\n", "    zcode: 'a b'\n"):
            with self.subTest(mauvais=mauvais), self.assertRaises(ConfigError):
                load_config(_yaml(self, "actions:\n  efforts_par_defaut:\n" + mauvais))
        with self.assertRaises(ConfigError):
            load_config(_yaml(self, "actions:\n  efforts_par_defaut: [medium]\n"))


class DefautAuLancement(unittest.TestCase):
    """`lancer._preparer`: without `--effort`, Agora's default for the tool; a requested level, or ""
    (the tool's default), wins.
    """

    def preparer(self, data, defauts):
        import test_modeles_modes_cursor_583 as t583
        from sentinel_agora.v2.domain import launch as dl
        cfg = t583._config()
        cfg.actions.efforts_par_defaut = defauts
        seen_value = {}
        reel = dl.check_reasoning

        def espion(outil, niveau):
            seen_value["niveau"] = niveau
            return reel("claude-code", niveau)

        cas = t583.LancerRefuseLeMode()
        with mock.patch.object(dl, "check_reasoning", espion), \
                mock.patch.object(t583, "_config", lambda: cfg):
            pret, _ = cas.preparer(data)
        return seen_value["niveau"], pret["raisonnement"]

    def test_sans_effort_le_defaut_agora(self):
        self.assertEqual(self.preparer({"machine": "sentinel", "outil": "cursor-agent", "depot": "ws", "role": "Essai"},
                                       {"cursor-agent": "medium"}), ("medium", "medium"))

    def test_demande_ou_vide_l_emporte(self):
        self.assertEqual(self.preparer({"machine": "sentinel", "outil": "cursor-agent", "depot": "ws", "role": "Essai", "raisonnement": "high"},
                                       {"cursor-agent": "medium"})[0], "high")
        self.assertEqual(self.preparer({"machine": "sentinel", "outil": "cursor-agent", "depot": "ws", "role": "Essai", "raisonnement": ""},
                                       {"cursor-agent": "medium"}), ("", None))

    def test_sans_table_le_defaut_de_l_outil(self):
        self.assertEqual(self.preparer({"machine": "sentinel", "outil": "cursor-agent", "depot": "ws", "role": "Essai"}, {}), (None, None))


class ServiceContexte(unittest.TestCase):
    """`effectives._self_view`: tokens, quota of the session's account, effort."""

    def soi(self, raisonnement=None, launch=None, jetons=None):
        row = Session(id=738, code="towal", role=None, agent_id=51, machine="sentinel",
                      agent_type="claude-code", proprietaire=1, raisonnement=raisonnement)
        with mock.patch.object(effectives.acdb, "token_values", mock.AsyncMock(return_value=jetons)), \
                mock.patch.object(effectives.cdb, "account_rows", mock.AsyncMock(return_value=COMPTES)), \
                mock.patch.object(effectives.cdb, "quotas", mock.AsyncMock(return_value=QUOTAS)), \
                mock.patch.object(effectives.adb, "session_launch",
                                  mock.AsyncMock(return_value=launch)), \
                mock.patch.object(effectives, "lancees_vivantes", mock.AsyncMock(return_value=[])):
            return asyncio.run(effectives._self_view(None, row))

    def test_tout(self):
        r = self.soi(launch=SimpleNamespace(parametres={"raisonnement": "medium"}),
                     jetons={"tokens_entree": 1, "tokens_sortie": 2, "tokens_cache_lu": 3,
                             "tokens_cache_ecrit": 4, "tokens_requetes": 5, "tokens_le": "L"})
        self.assertEqual(r["effort"], {"niveau": "medium", "source": "lancement"})
        self.assertEqual(r["consommation"]["sortie"], 2)
        self.assertEqual(r["quota"]["compte"], "Claude")

    def test_rien(self):
        self.assertEqual(self.soi(), {"lancees": [], "consommation": None,
                                      "quota": self_view.quota(COMPTES[0], QUOTAS), "effort": None})


if __name__ == "__main__":
    unittest.main()
