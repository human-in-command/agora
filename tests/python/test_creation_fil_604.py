"""At thread creation (`POST /v2/ui/threads`), each requested spawn carries `modele`, optional,
checked as by `POST …/lancer` (the offer's catalog), not a copy. `modes` are removed; a set
mode is refused before creation (422 `mode_retire`), an empty or blank mode changes nothing.
Pure: neither database nor server.

    .venv/bin/python -m unittest discover -s tests/python -p test_creation_fil_604.py
"""

import asyncio
import sys
import unittest
from datetime import datetime, timezone
from pathlib import Path
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from pydantic import ValidationError  # noqa: E402

from sentinel_agora.v2.actor import Actor  # noqa: E402
from sentinel_agora.v2.domain import launch as dl  # noqa: E402
from sentinel_agora.v2.errors import AgoraError  # noqa: E402
from sentinel_agora.v2.routes import messages  # noqa: E402,F401 breaks the requests <-> messages cycle
from sentinel_agora.v2.routes import ui  # noqa: E402
from sentinel_agora.v2.services.thread_actions import composition  # noqa: E402


REF = "sentinel-control-cursor-agent@sentinel"
LOUIS = Actor("humain", 1, None, "clara@sentinel")


def run(coro):
    return asyncio.run(coro)


class ModesRetires(unittest.TestCase):
    """`dl.refuser_modes`: `{ref: mode}` from an old interface."""

    def test_absents_ou_blancs_rien(self):
        for modes in (None, {}, {REF: ""}, {REF: "  "}, {REF: None}):
            self.assertIsNone(dl.reject_modes(modes))

    def test_un_mode_pose_refuse(self):
        for modes in ({REF: "plan"}, {REF: " ask "}, {"inconnu@sentinel": "plan"}, {REF: 3}):
            with self.assertRaises(dl.Refusal) as cm:
                dl.reject_modes(modes)
            self.assertEqual((cm.exception.code, cm.exception.statut), ("mode_retire", 422))
            self.assertEqual(cm.exception.why_text, dl.REMOVED_MODES)

    def test_forme_illisible(self):
        with self.assertRaises(dl.Refusal) as cm:
            dl.reject_modes(["plan"])
        self.assertEqual(cm.exception.code, "champ_invalide")


class Corps(unittest.TestCase):
    """The body of `POST /v2/ui/threads` still reads `modes` (for the refusal that says so, not a
    422 about shape), next to `modeles`.
    """

    def test_facultatifs(self):
        b = ui.operations.UiThreadBody(
            subject="Sujet", participants=[REF],
            models={REF: "gpt-5.3-codex"}, modes={REF: "plan"})
        self.assertEqual(b.models, {REF: "gpt-5.3-codex"})
        self.assertEqual(b.modes, {REF: "plan"})
        empty_one = ui.operations.UiThreadBody(subject="Sujet")
        self.assertEqual((empty_one.models, empty_one.modes), ({}, {}))
        with self.assertRaises(ValidationError):
            ui.operations.UiThreadBody(subject="Sujet", intrus=1)


class CreationTransmet(unittest.TestCase):
    """The creation service passes `modele` to `lancement.lancer` (which checks it), never `mode`; a
    set mode is refused before the thread is created.
    """

    def setUp(self):
        from sentinel_agora.v2.domain.identity import Target, Identity
        self.cible = Target(Identity("sentinel-control-cursor-agent", "sentinel",
                                    "cursor-agent", "sentinel-control"), agent_id=7)
        p = [
            mock.patch.object(composition.thread_actions, "motifs", lambda config: ()),
            mock.patch.object(composition.guard, "guard_text"),
            mock.patch.object(composition.participants, "resolve_sessions",
                              mock.AsyncMock(return_value=[self.cible])),
            mock.patch.object(composition.capabilities, "refuse_unavailable",
                              mock.AsyncMock()),
            mock.patch.object(composition.participants, "reject_out_of_scope",
                              mock.AsyncMock()),
            mock.patch.object(composition.tdb, "create",
                              mock.AsyncMock(return_value=35)),
            mock.patch.object(composition.tdb, "get",
                              mock.AsyncMock(return_value=None)),
            mock.patch.object(composition.launch, "start_launch",
                              mock.AsyncMock(return_value={"id": 99})),
        ]
        for x in p:
            x.start()
            self.addCleanup(x.stop)

    def open_new(self, **kw):
        return run(composition.open_by_human(
            "db", "config", LOUIS, type_=None, agent=None,
            refs=[REF], sujet="Sujet", but=None, **kw))

    def test_le_modele_arrive_au_lancement_sans_mode(self):
        self.open_new(roles={REF: "Lot 604"}, modeles={REF: "gpt-5.3-codex"}, modes={REF: "  "})
        composition.launch.start_launch.assert_awaited_once_with(
            "db", "config", LOUIS, 35,
            {"machine": "sentinel", "outil": "cursor-agent", "depot": "sentinel-control",
             "role": "Lot 604", "historique": True, "modele": "gpt-5.3-codex"},
            user_id=None)

    def test_sans_eux_pas_de_cle_mode(self):
        self.open_new(roles={REF: "Lot 604"})
        data = composition.launch.start_launch.await_args.args[4]
        self.assertIsNone(data["modele"])
        self.assertNotIn("mode", data)

    def test_un_mode_refuse_avant_creation(self):
        for modes in ({REF: "plan"}, {"inconnu@sentinel": "ask"}):
            with self.assertRaises(AgoraError) as cm:
                self.open_new(roles={REF: "Lot 604"}, modes=modes)
            self.assertEqual(cm.exception.status, 422)
            self.assertEqual(cm.exception.body["error"], "mode_retire")
            self.assertIn("full agent", cm.exception.body["why"])
        composition.tdb.create.assert_not_awaited()
        composition.launch.start_launch.assert_not_awaited()

if __name__ == "__main__":
    unittest.main()
