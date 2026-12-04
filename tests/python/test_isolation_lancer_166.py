"""(The user's decision) a session spawned by `agora lancer` starts ON the repository, without a
worktree; `--isolation worktree` is the option, specific to claude-code. The `isolation`
field: checked by the domain (`verifier_isolation`), carried by the route bodies, said by the
« Lancement demande » line only when requested, taken over by a handoff. Pure tests: neither
database nor server.

    .venv/bin/python -m unittest discover -s tests/python -p test_isolation_lancer_166.py
"""

import json
import sys
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from pydantic import ValidationError  # noqa: E402

from sentinel_agora.v2.errors import AgoraError  # noqa: E402
from sentinel_agora.v2.domain import events  # noqa: E402
from sentinel_agora.v2.domain import launch as dl  # noqa: E402
from sentinel_agora.v2.routes import machines  # noqa: E402
from sentinel_agora.v2.routes import ui  # noqa: E402


class VerifierIsolation(unittest.TestCase):
    def test_absente_ou_vide_le_defaut(self):
        for v in (None, "", "  "):
            for outil in ("claude-code", "zcode", "cursor-agent"):
                self.assertIsNone(dl.check_isolation(outil, v))

    def test_claude_worktree_demande(self):
        self.assertEqual(dl.check_isolation("claude-code", "worktree"), "worktree")
        self.assertEqual(dl.check_isolation("claude-code", " worktree "), "worktree")

    def test_claude_aucune_est_le_defaut(self):
        self.assertIsNone(dl.check_isolation("claude-code", "aucune"))

    def test_valeur_inconnue_refusee(self):
        for v in ("none", "WORKTREE", "--settings", 3):
            with self.assertRaises(dl.Refusal) as cm:
                dl.check_isolation("claude-code", v)
            self.assertEqual((cm.exception.code, cm.exception.statut), ("isolation_invalide", 422))
            self.assertIn("worktree or aucune", cm.exception.why_text)

    def test_autres_outils_refuses_meme_aucune(self):
        for outil in ("zcode", "cursor-agent", "cursor-ide"):
            for v in ("worktree", "aucune"):
                with self.assertRaises(dl.Refusal) as cm:
                    dl.check_isolation(outil, v)
                self.assertEqual((cm.exception.code, cm.exception.statut),
                                 ("isolation_non_permise", 422))
                self.assertIn(outil, cm.exception.why_text)


class Releve(unittest.TestCase):
    def test_la_releve_reprend_l_isolation_du_lancement(self):
        self.assertEqual(dl.isolation_successor({"isolation": "worktree"}), "worktree")

    def test_sinon_aucune(self):
        for p in (None, {}, {"isolation": None}, {"isolation": "aucune"}, {"isolation": "x"}):
            self.assertIsNone(dl.isolation_successor(p))


class Corps(unittest.TestCase):
    def test_le_corps_de_l_api_porte_l_isolation(self):
        b = machines.LaunchIn(machine="s", tool="claude-code", repository="d", role="r",
                            isolation="worktree")
        self.assertEqual(b.isolation, "worktree")
        self.assertIsNone(machines.LaunchIn(machine="s", tool="o", repository="d", role="r").isolation)
        with self.assertRaises(ValidationError):
            machines.LaunchIn(machine="s", tool="o", repository="d", role="r", isolation="x" * 21)

    def test_le_corps_de_l_interface_la_porte_aussi(self):
        self.assertIsNone(
            ui.operations.UiLaunchBody(machine="s", tool="o", role="r", repository="d").isolation)


class LigneLancement(unittest.TestCase):
    BASE = {"qui": "a@s", "outil": "claude-code", "machine": "sentinel", "ou": "dépôt agora",
            "role": "Dev", "action": 7}

    def test_sans_isolation_la_ligne_ne_la_dit_pas(self):
        t = events._lancement(dict(self.BASE))
        self.assertNotIn("isolation", t)
        self.assertNotIn("worktree", t)

    def test_isolation_demandee_dite(self):
        t = events._lancement({**self.BASE, "isolation": "worktree"})
        self.assertIn("isolation: worktree", t)
        self.assertTrue(t.endswith("."))


class Service(unittest.TestCase):
    """`lancer._preparer` (the machine spawns cursor-agent in this bench): the field is checked by
    the domain, refused for a tool without isolation, and goes into `pret` when requested.
    """

    def banc(self):
        import test_modeles_modes_cursor_583 as t583
        return t583.LancerRefuseLeMode(), t583._config()

    DATA = {"machine": "sentinel", "outil": "cursor-agent", "depot": "ws", "role": "Essai"}

    def test_refus_pour_un_outil_sans_isolation(self):
        cas, _ = self.banc()
        with self.assertRaises(AgoraError) as cm:
            cas.preparer({**self.DATA, "isolation": "worktree"})
        self.assertEqual((cm.exception.status, cm.exception.body["error"]), (422, "isolation_non_permise"))
        cas.create_record.assert_not_awaited()

    def test_valeur_inconnue_refusee(self):
        cas, _ = self.banc()
        with self.assertRaises(AgoraError) as cm:
            cas.preparer({**self.DATA, "isolation": "docker"})
        self.assertEqual(cm.exception.body["error"], "isolation_invalide")

    def test_sans_option_pret_sans_isolation(self):
        cas, _ = self.banc()
        pret, _ = cas.preparer(dict(self.DATA))
        self.assertIsNone(pret["isolation"])

    def test_worktree_demande_part_dans_pret(self):
        cas, _ = self.banc()
        reel = dl.check_isolation
        with mock.patch.object(dl, "check_isolation", lambda o, v: reel("claude-code", v)):
            pret, _ = cas.preparer({**self.DATA, "isolation": "worktree"})
        self.assertEqual(pret["isolation"], "worktree")
        with mock.patch.object(dl, "check_isolation", lambda o, v: reel("claude-code", v)):
            pret, _ = cas.preparer({**self.DATA, "isolation": "aucune"})
        self.assertIsNone(pret["isolation"])


class ReleveService(unittest.TestCase):
    """`relais._preparer`: the handoff keeps the isolation of the old session's spawn (parameters of
    its action).
    """

    def params(self, parametres):
        import asyncio
        import test_modeles_modes_cursor_583 as t583
        from sentinel_agora.v2.services import handoffs as srel
        row = SimpleNamespace(capacites=None, agent_type="cursor-agent", machine="sentinel",
                              proprietaire=1, cwd=None, repo="ws", role="Relue", code="ws-c",
                              modele=None, raisonnement=None)
        launch_row = SimpleNamespace(parametres={"machine": "sentinel", "outil": "cursor-agent",
                                           "depot": "ws", **parametres}, profondeur=1)
        with mock.patch("sentinel_agora.v2.services.launch._common.offers",
                        mock.AsyncMock(return_value=[t583._offre()])):
            return asyncio.run(srel._preparer(None, t583._config(), row, launch_row))

    def test_l_ancienne_isolee_la_releve_aussi(self):
        self.assertEqual(self.params({"isolation": "worktree"})["isolation"], "worktree")

    def test_sinon_aucune(self):
        self.assertIsNone(self.params({})["isolation"])


class Grammaire(unittest.TestCase):
    def test_option_isolation(self):
        g = json.loads((Path(__file__).resolve().parents[2] / "connector" / "grammaire.json").read_text())
        cmds = g["commandes"] if isinstance(g, dict) else g
        lancer = next(c for c in cmds if c["nom"] == "lancer")
        o = {x["nom"]: x for x in lancer["opts"]}["isolation"]
        self.assertEqual(o["drapeaux"], ["--isolation"])
        self.assertEqual(o["choix"], ["worktree", "aucune"])
        self.assertFalse(o["requis"])


if __name__ == "__main__":
    unittest.main()
