"""(server) cursor-agent declares its whole catalog (256 models measured, labels up to 48
characters). No more launch MODES (`plan`, `ask`: read only, removed on the user's
decision): an older machine that still declares them is read, its modes ignored; a `mode`
sent at spawn is refused with the reason; a handoff of an old session spawned in `ask` starts
without a mode. Pure tests (neither database nor server), the service mocked.

    .venv/bin/python -m unittest discover -s tests/python -p test_modeles_modes_cursor_583.py
"""

import asyncio
import importlib
import json
import sys
import unittest
from datetime import datetime, timezone
from pathlib import Path
from types import SimpleNamespace
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from pydantic import ValidationError  # noqa: E402

from sentinel_agora.v2.domain import launch as dl  # noqa: E402
from sentinel_agora.v2.actor import Actor  # noqa: E402
from sentinel_agora.v2.errors import AgoraError  # noqa: E402
from sentinel_agora.v2.routes import messages  # noqa: E402,F401 breaks the requests <-> messages cycle
from sentinel_agora.v2.routes import machines, ui  # noqa: E402
from machine_bodies import installation  # noqa: E402

NOW = datetime(2026, 10, 9, 20, 0, tzinfo=timezone.utc)

# The real output of `cursor-agent models` (excerpt): the longest label.
LONG = "Claude Fable 5.1 1M Extra High Thinking (NO ZDR)"
MESURES = 256


def _catalogue(n=MESURES):
    out = [{"id": "auto", "libelle": "Auto", "defaut": True},
           {"id": "claude-fable-5-thinking-xhigh", "libelle": LONG}]
    out += [f"m-{i}" for i in range(n - len(out))]
    return out


def _inst(modes=("plan", "ask"), outil="cursor-agent"):
    spawn = {"via": "cursor-agent -p"}
    if modes is not None:
        spawn["modes"] = list(modes)
    return {"id": 1, "machine": "sentinel", "outil": outil, "mesure_le": NOW,
            "capacites": {"presentes": {dl.TYPE_LAUNCH: spawn, dl.TYPE_TERMINATE: {}},
                          "depots": ["ws"], "modeles": _catalogue(5)}}


def _offre(**kw):
    return dl.offers([_inst(**kw)], NOW, 90, lambda v: v)[0]


class CatalogueEntier(unittest.TestCase):
    def test_tout_le_catalogue_mesure_passe(self):
        self.assertGreaterEqual(dl.MODELS_MAX, MESURES)
        self.assertGreaterEqual(dl.LABEL_MODEL_MAX, len(LONG))
        l = dl.models_declared(_catalogue())
        self.assertEqual(len(l), MESURES)
        self.assertEqual(l[1]["libelle"], LONG)
        self.assertTrue(l[0]["defaut"])

    def test_la_route_accepte_le_corps_entier(self):
        corps = {"outil": "cursor-agent", "version": "2026.10.01-abc1234",
                 "presentes": {dl.TYPE_LAUNCH: {"via": "cursor-agent -p", "fiabilite": "observe",
                                                "modes": ["plan", "ask"]}},
                 "modeles": _catalogue()}
        it = installation(json.loads(json.dumps(corps)))
        self.assertEqual(len(it.models), MESURES)
        self.assertEqual(it.models[1].label, LONG)
        self.assertEqual(it.present[dl.TYPE_LAUNCH].modes, ["plan", "ask"])
        with self.assertRaises(ValidationError):
            installation({"outil": "cursor-agent",
                          "modeles": _catalogue(dl.MODELS_MAX + 1)})


class OffreSansModes(unittest.TestCase):
    """An older machine still declares `plan` and `ask`: the declaration goes through (the route),
    the offer keeps nothing of them.
    """

    def test_modes_d_un_ancien_poste_ignores(self):
        o = _offre()
        self.assertFalse(hasattr(o, "modes"))
        self.assertNotIn("modes", o.vue())

    def test_sans_modes(self):
        self.assertNotIn("modes", _offre(modes=None, outil="claude-code").vue())


class GardeFouMode(unittest.TestCase):
    def test_absent_le_plein_agent(self):
        for m in (None, "", "  "):
            self.assertIsNone(dl.reject_mode(m))

    def test_tout_mode_refuse_avec_la_raison(self):
        for m in ("plan", " ask ", "debug", 3):
            with self.assertRaises(dl.Refusal) as cm:
                dl.reject_mode(m)
            self.assertEqual((cm.exception.code, cm.exception.statut), ("mode_retire", 422))
            self.assertEqual(cm.exception.why_text,
                             "spawn modes have been removed (decision of 20/10): "
                             "every spawned session runs as a full agent")


class RouteLancement(unittest.TestCase):
    """The bodies still read `mode`: an old client receives the refusal that says so, not a 422
    about shape.
    """

    def test_lancer_des_agents(self):
        b = machines.LaunchIn(machine="sentinel", tool="cursor-agent", repository="ws", role="r",
                            model="gpt-5.3-codex", mode="plan")
        self.assertEqual((b.model, b.mode), ("gpt-5.3-codex", "plan"))
        self.assertIsNone(machines.LaunchIn(machine="s", tool="o", repository="d", role="r").mode)

    def test_lancer_de_l_interface(self):
        b = ui.operations.UiLaunchBody(machine="sentinel", tool="cursor-agent", repository="ws",
                                   role="r", mode="ask")
        self.assertEqual(b.mode, "ask")


def _config():
    return SimpleNamespace(actions=SimpleNamespace(actif=True,
                                                   modeles_par_defaut={},
                                                   efforts_par_defaut={}, efforts_par_modele={}),
                           messages=SimpleNamespace(content_max=32000))


class LancerRefuseLeMode(unittest.TestCase):
    """`services/lancement.lancer`: a `mode` is refused (422 `mode_retire`, the reason in `why`)
    before any action; without it, nothing changes.
    """

    def preparer(self, data):
        lancer = importlib.import_module("sentinel_agora.v2.services.launch.launching")
        acteur = Actor("agent", 1, None, "agora-claude@sentinel")
        inst = {"id": 1, "machine": "sentinel", "outil": "cursor-agent", "proprietaire": 1,
                "machine_id": 3, "capacites": _inst()["capacites"]}
        with mock.patch("sentinel_agora.v2.services.availability.launch_guard",
                        mock.AsyncMock()), \
                mock.patch.object(lancer, "owner_of", mock.AsyncMock(return_value=1)), \
                mock.patch.object(lancer, "check_machine", mock.AsyncMock()), \
                mock.patch.object(lancer.cdb, "installations", mock.AsyncMock(return_value=[inst])), \
                mock.patch.object(lancer.cdb, "choice", mock.AsyncMock(return_value=[])), \
                mock.patch.object(lancer, "offers", mock.AsyncMock(return_value=[_offre()])), \
                mock.patch.object(lancer.adb, "create_action", mock.AsyncMock()) as create_record:
            try:
                return asyncio.run(lancer._preparer(None, _config(), acteur, None, data)), create_record
            finally:
                self.create_record = create_record

    def test_un_mode_refuse(self):
        data = {"machine": "sentinel", "outil": "cursor-agent", "depot": "ws", "role": "r",
                "mode": "ask"}
        with self.assertRaises(AgoraError) as cm:
            self.preparer(data)
        self.assertEqual((cm.exception.status, cm.exception.body["error"]), (422, "mode_retire"))
        self.assertIn(dl.REMOVED_MODES, cm.exception.body["why"])
        self.create_record.assert_not_awaited()

    def test_sans_mode_il_part(self):
        pret, _ = self.preparer({"machine": "sentinel", "outil": "cursor-agent", "depot": "ws",
                                 "role": "r", "mode": "  "})
        self.assertEqual(pret["cible"], "ws")
        self.assertNotIn("mode", pret)


class ReleveSansMode(unittest.TestCase):
    """`services/relais._preparer`: the handoff of an old session spawned in `ask` (parameters of
    its spawn) starts without a mode.
    """

    def test_ancienne_en_ask(self):
        from sentinel_agora.v2.services import handoffs as srel
        row = SimpleNamespace(capacites=None, agent_type="cursor-agent", machine="sentinel",
                              proprietaire=1, cwd=None, repo="ws", role="Relue", code="ws-c",
                              modele=None, raisonnement=None)
        launch_row = SimpleNamespace(parametres={"machine": "sentinel", "outil": "cursor-agent",
                                           "depot": "ws", "mode": "ask"}, profondeur=1)
        with mock.patch("sentinel_agora.v2.services.launch._common.offers",
                        mock.AsyncMock(return_value=[_offre()])):
            params = asyncio.run(srel._preparer(None, _config(), row, launch_row))
        self.assertEqual((params["outil"], params["depot"]), ("cursor-agent", "ws"))
        self.assertNotIn("mode", params)


class CommandeLancer(unittest.TestCase):
    def test_option_modele_sans_mode(self):
        g = json.loads((Path(__file__).resolve().parents[2] / "connector" / "grammaire.json")
                       .read_text())
        cmds = g["commandes"] if isinstance(g, dict) else g
        lancer = next(c for c in cmds if c["nom"] == "lancer")
        opts = {o["nom"]: o for o in lancer["opts"]}
        self.assertEqual(opts["modele"]["drapeaux"], ["--modele"])
        self.assertFalse(opts["modele"]["requis"])
        self.assertNotIn("mode", opts)


if __name__ == "__main__":
    unittest.main()
