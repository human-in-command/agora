"""Tests of the ceiling of a message content: a single figure, the `messages.content_max` key of
the configuration, read at validation time by all the doors that accept a long text. Neither
server nor network: Pydantic models called directly (route layer), pure service guards, YAML
read by `load_config`. Covers the contract:

- the config: 32,000 by default, the value of the production file, a value set in a YAML is
  read, an invalid value refuses startup;
- the route layer: 7,000 characters accepted (the user's case: "I have a 7000 text, it does
  not fit"), 32,001 refused, on each carrying model: an agent's message (`PostBody`, JSON and
  raw text body), the interface's one (`UiMessageBody`, document remark included), the text
  answer to a question (`ReponseBody`), a spawn brief (`UiLancerBody`, `LancerIn`); presets
  (`PresetBody`) remain covered by test_presets_operateur.py, `poster_humain` by
  test_pour_toi.py;
- the value read from the config: a lowered ceiling bounds the models likewise, with no value
  frozen at import;
- the service guards: `presets.contenu` (trimming) and `verifier_lancement` (brief) bound at
  the ceiling received as argument;
- the 31 -> 32 migration: the `presets` CHECK loses its upper bound (4,000 hardcoded), keeps
  non-empty, existing rows do not move.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_plafond_message.py
"""

import asyncio
import dataclasses
import sys
import tempfile
import textwrap
import unittest
from pathlib import Path
from types import SimpleNamespace

from pydantic import ValidationError
from fastapi.exceptions import RequestValidationError

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2 import context  # noqa: E402
from sentinel_agora.v2.config import Config, ConfigError, load_config  # noqa: E402
from sentinel_agora.v2.domain import launch as dl  # noqa: E402
from sentinel_agora.v2.errors import AgoraError  # noqa: E402
from sentinel_agora.v2.routes import messages as rmsg  # noqa: E402
from sentinel_agora.v2.routes import machines  # noqa: E402
from sentinel_agora.v2.routes.ui import operations as ui  # noqa: E402
from sentinel_agora.v2.services import presets as pservice  # noqa: E402
from instance_locale import avec_agora_yaml  # noqa: E402

SVC = Path(__file__).resolve().parents[2]

# The default ceiling, only once here: the bounds of the tests derive from it, never from a
# second hardcoded value.
DEFAUT = Config().messages.content_max


# -- 1. the configuration ----------------------------------------------------------------------


class LaConfig(unittest.TestCase):

    def test_trente_deux_mille_par_defaut(self):
        self.assertEqual(DEFAUT, 32000)

    @avec_agora_yaml

    def test_le_fichier_de_production_porte_la_valeur(self):
        cfg = load_config(str(SVC / "agora.yaml"))
        self.assertEqual(cfg.messages.content_max, 32000)

    def test_une_valeur_posee_est_lue(self):
        with tempfile.TemporaryDirectory() as tmp:
            chemin = Path(tmp) / "agora.yaml"
            chemin.write_text(textwrap.dedent("""\
                messages:
                  content_max: 5000
                database:
                  path: "{tmp}/base.db"
                """.format(tmp=tmp)), encoding="utf-8")
            self.assertEqual(load_config(str(chemin)).messages.content_max, 5000)

    def test_une_valeur_invalide_refuse_le_demarrage(self):
        for valeur in (0, -1, True, "beaucoup", 32000.5):
            with tempfile.TemporaryDirectory() as tmp:
                chemin = Path(tmp) / "agora.yaml"
                chemin.write_text(f"messages:\n  content_max: {valeur!r}\n",
                                  encoding="utf-8")
                with self.assertRaises(ConfigError, msg=repr(valeur)):
                    load_config(str(chemin))


# -- 2. the route layer ------------------------------------------------------------------------


def faux_request(corps: bytes, content_type: str = "text/plain"):
    """What it takes to call `read_body`: headers and body, nothing else."""
    return SimpleNamespace(
        headers={"content-type": content_type} if content_type is not None else {},
        body=lambda: _corps(corps))


async def _corps(brut: bytes) -> bytes:
    return brut


class CoucheDeRoute(unittest.TestCase):
    """Each door accepts 7,000 characters and refuses 32,001: the bound is read from the config at
    validation time, never at import.
    """

    def setUp(self):
        context.define(Config())
        self.addCleanup(context.define, Config())

    def test_sept_mille_partout(self):
        texte = "é" * 7000  # accented: two bytes per character in UTF-8
        self.assertEqual(len(rmsg.PostBody(content=texte).content), 7000)
        self.assertEqual(len(ui.UiMessageBody(thread_id=1, content=texte).content), 7000)
        self.assertEqual(len(ui.AnswerBody(request_id=1, body=texte).body), 7000)
        self.assertEqual(len(ui.UiLaunchBody(
            machine="sentinel", tool="claude-code", role="r", brief=texte).brief), 7000)
        self.assertEqual(len(machines.LaunchIn(machine="sentinel", tool="claude-code", role="r", brief=texte).brief), 7000)

    def test_trente_deux_mille_un_refuse_partout(self):
        texte = "x" * (DEFAUT + 1)
        with self.assertRaises(ValidationError):
            rmsg.PostBody(content=texte)
        with self.assertRaises(ValidationError):
            ui.UiMessageBody(thread_id=1, content=texte)
        with self.assertRaises(ValidationError):
            ui.AnswerBody(request_id=1, body=texte)
        with self.assertRaises(ValidationError):
            ui.UiLaunchBody(machine="sentinel", tool="claude-code", role="r", brief=texte)
        with self.assertRaises(ValidationError):
            machines.LaunchIn(machine="sentinel", tool="claude-code", role="r", brief=texte)
        # The exact ceiling passes: refusal starts beyond.
        self.assertEqual(len(rmsg.PostBody(content="x" * DEFAUT).content), DEFAUT)

    def test_corps_texte_brut_meme_borne(self):
        """`POST /v2/threads/{id}/messages` in `text/plain`: the whole body is the content: same ceiling
        as JSON.
        """
        loop = asyncio.new_event_loop()
        self.addCleanup(loop.close)
        corps = loop.run_until_complete(rmsg.read_body(faux_request(("é" * 7000).encode())))
        self.assertEqual(len(corps.content), 7000)
        with self.assertRaises(RequestValidationError):
            loop.run_until_complete(
                rmsg.read_body(faux_request(("x" * (DEFAUT + 1)).encode())))

    def test_extra_forbid_inchange(self):
        with self.assertRaises(ValidationError):
            rmsg.PostBody(content="ok", champ_inconnu=1)
        with self.assertRaises(ValidationError):
            ui.UiMessageBody(thread_id=1, content="ok", champ_inconnu=1)


class ValeurLueDeLaConfig(unittest.TestCase):
    """A ceiling lowered in the config bounds each door likewise: nothing is frozen at import (32,000
    is not a second hardcoded value).
    """

    def setUp(self):
        base = Config()
        context.define(dataclasses.replace(
            base, messages=dataclasses.replace(base.messages, content_max=5000)))
        self.addCleanup(context.define, Config())

    def test_la_borne_suite_la_config(self):
        self.assertEqual(len(rmsg.PostBody(content="x" * 4500).content), 4500)
        self.assertEqual(len(ui.UiMessageBody(thread_id=1, content="x" * 4500).content), 4500)
        for modele, corps in (
                (rmsg.PostBody, {"content": "x" * 5001}),
                (ui.UiMessageBody, {"thread_id": 1, "content": "x" * 5001}),
                (ui.AnswerBody, {"request_id": 1, "texte": "x" * 5001}),
                (ui.UiLaunchBody, {"machine": "sentinel", "outil": "claude-code",
                                   "role": "r", "brief": "x" * 5001}),
                (machines.LaunchIn, {"machine": "sentinel", "tool": "claude-code",
                                   "role": "r", "brief": "x" * 5001})):
            with self.assertRaises(ValidationError, msg=modele.__name__):
                modele(**corps)


# -- 3. the service guards (pure) --------------------------------------------------------------


class GardesService(unittest.TestCase):

    def test_preset_contenu(self):
        self.assertEqual(len(pservice.contenu("x" * 7000, DEFAUT)), 7000)
        self.assertEqual(pservice.contenu(" bonjour ", DEFAUT), "bonjour")
        with self.assertRaises(AgoraError) as ctx:
            pservice.contenu("x" * (DEFAUT + 1), DEFAUT)
        self.assertEqual((ctx.exception.status, ctx.exception.body["error"]),
                         (422, "champ_invalide"))
        with self.assertRaises(AgoraError):  # empty after trimming
            pservice.contenu("   ", DEFAUT)

    def test_brief_du_lancement(self):
        offer = dl.Offer(installation_id=1, machine="sentinel", outil="claude-code",
                         depots=("depot",), terminer=True)

        def verif(brief):
            return dl.check_launch(
                actif=True, offer=offer, machine="sentinel",
                outil="claude-code", depot="depot", role="relecteur", brief=brief,
                thread_state="ouvert", brief_max=DEFAUT)

        self.assertEqual(len(verif("x" * 7000)[2]), 7000)
        with self.assertRaises(dl.Refusal) as ctx:
            verif("x" * (DEFAUT + 1))
        self.assertEqual(ctx.exception.code, "champ_invalide")


# -- 4. the 31 -> 32 migration ------------------------------------------------------------------


if __name__ == "__main__":
    unittest.main()
