"""Effort at spawn in the interface: the `raisonnement` field of `UiLancerBody`
(POST /v2/ui/threads/<id>/lancer, the same data as `LancerIn` of the agent API), passed to
the service that checks it (422 `raisonnement_non_permis`) and applies Agora's default
(`actions.efforts_par_defaut`) to any spawn that comes without it; and the offers of
GET /v2/ui/lancement (and of the thread's route, `vue_nue` is the same) that present it:
`effort_defaut`, the default resolved per tool, and `efforts`: the closed list of levels
(claude-code), None (zcode: a free field), [] (cursor: no field). Pure: neither database nor
server.

    .venv/bin/python -m unittest discover -s tests/python -p test_effort_lancement_ui_95.py
"""

import asyncio
import importlib
import sys
import unittest
from datetime import datetime, timezone
from pathlib import Path
from types import SimpleNamespace
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from pydantic import ValidationError  # noqa: E402

from sentinel_agora.v2 import context  # noqa: E402
from sentinel_agora.v2.actor import Actor  # noqa: E402
from sentinel_agora.v2.domain import launch as dl  # noqa: E402
from sentinel_agora.v2.errors import AgoraError  # noqa: E402
from sentinel_agora.v2.routes import messages  # noqa: E402,F401 breaks the requests <-> messages cycle
from sentinel_agora.v2.routes import ui  # noqa: E402
from sentinel_agora.v2.services import thread_access, availability  # noqa: E402
from sentinel_agora.v2.services.launch import views  # noqa: E402
from sentinel_agora.v2.compat import routes as v3  # noqa: E402
# The MODULE, not the `lancer` function that the package re-exports under that name.
lancer_mod = importlib.import_module("sentinel_agora.v2.services.launch.launching")

NOW = datetime(2026, 10, 26, 12, 0, tzinfo=timezone.utc)
LOUIS = Actor("humain", 1, None, "clara@sentinel")


def _inst(outil="claude-code", id_=1):
    return {"id": id_, "machine_id": 1, "machine": "sentinel", "outil": outil,
            "mesure_le": NOW, "proprietaire": 1,
            "capacites": {"presentes": {dl.TYPE_LAUNCH: {}, dl.TYPE_TERMINATE: {}},
                          "depots_detail": [{"nom": "depot", "chemin": "/w/depot",
                                             "source": "configuration",
                                             "a_approuver": False}],
                          "permission": "bypassPermissions"}}


def _offre(outil="claude-code"):
    return dl.offers([_inst(outil)], NOW, 90, lambda v: v)[0]


def _config(efforts=None):
    return SimpleNamespace(
        actions=SimpleNamespace(actif=True,
                                efforts_par_defaut=efforts or {},
                                efforts_par_modele={},
                                modeles_par_defaut={}),
        messages=SimpleNamespace(content_max=32000))


def _requete():
    return SimpleNamespace(app=SimpleNamespace(state=SimpleNamespace(db="db")))


def _vue_action(id_=7):
    """The action re-read (`adb.action`), as `action_vue` reads it."""
    return SimpleNamespace(id=id_, type=dl.TYPE_LAUNCH, etat="demandee",
                           demandeur_handle=LOUIS.handle, demandeur_kind="humain",
                           profondeur=1, fil_origine=3,
                           parametres={}, resultat={}, cible_session=None,
                           cible_installation=1, demande_le=NOW, fini_le=None)


class _Tx:
    """The db: a transaction that returns any connection."""

    async def __aenter__(self):
        return object()

    async def __aexit__(self, *exc):
        return False


DB_TX = SimpleNamespace(transaction=lambda: _Tx())


# -- the route body -----------------------------------------------------------------------


class CorpsRoute(unittest.TestCase):
    """`raisonnement`, optional, 40 characters at most, like `LancerIn` (routes/postes.py)."""

    def test_facultatif_et_borne(self):
        b = ui.operations.UiLaunchBody(machine="sentinel", tool="claude-code",
                                   repository="depot", role="relecteur",
                                   reasoning="high")
        self.assertEqual(b.reasoning, "high")
        self.assertIsNone(ui.operations.UiLaunchBody(
            machine="sentinel", tool="claude-code", repository="depot",
            role="relecteur").reasoning)
        self.assertEqual(ui.operations.UiLaunchBody(
            machine="sentinel", tool="claude-code", repository="depot",
            role="relecteur", reasoning="x" * 40).reasoning, "x" * 40)

    def test_trop_long_et_intrus_refuses(self):
        with self.assertRaises(ValidationError):
            ui.operations.UiLaunchBody(machine="sentinel", tool="claude-code",
                                   repository="depot", role="relecteur",
                                   reasoning="x" * 41)
        with self.assertRaises(ValidationError):
            ui.operations.UiLaunchBody(machine="sentinel", tool="claude-code",
                                   repository="depot", role="relecteur", intrus=1)


class LeChampPasseAuService(unittest.TestCase):
    """The route passes the body as is to the service (`lancer`), which alone decides: pattern of
    the interface routes, pure test doubles.
    """

    def test_avec_le_champ(self):
        qui = LOUIS
        body = ui.operations.UiLaunchBody(machine="sentinel", tool="claude-code",
                                      repository="depot", role="relecteur",
                                      reasoning="high")
        with mock.patch.object(ui.operations.actor, "from_interface",
                               mock.AsyncMock(return_value=qui)), \
                mock.patch.object(ui.operations.launch_svc, "start_launch",
                                  mock.AsyncMock(return_value={"id": 5})) as start_launch:
            rendu = asyncio.run(ui.operations.ui_start_launch(3, _requete(), body,
                                                    op=SimpleNamespace(user_id=1)))
        self.assertEqual(rendu, {"id": 5})
        start_launch.assert_awaited_once_with(
            "db", context.current(), qui, 3,
            {"machine": "sentinel", "outil": "claude-code", "depot": "depot",
             "dossier": None, "role": "relecteur", "brief": None, "modele": None,
             "mode": None, "raisonnement": "high", "isolation": None},
            user_id=1)

    def test_sans_le_champ(self):
        body = ui.operations.UiLaunchBody(machine="sentinel", tool="claude-code",
                                      repository="depot", role="relecteur")
        with mock.patch.object(ui.operations.actor, "from_interface",
                               mock.AsyncMock(return_value=LOUIS)), \
                mock.patch.object(ui.operations.launch_svc, "start_launch",
                                  mock.AsyncMock(return_value={"id": 6})) as start_launch:
            asyncio.run(ui.operations.ui_start_launch(3, _requete(), body, op=SimpleNamespace(user_id=1)))
        self.assertIsNone(start_launch.await_args.args[4]["raisonnement"])


# -- the service: check and default --------------------------------------------------------


class ServiceLance(unittest.TestCase):
    """The real service (`_preparer`), its database reads replaced: a malformed level is refused
    (422), a spawn without the field receives Agora's default for the tool.
    """

    def setUp(self):
        self.offre = _offre()
        p = [
            mock.patch.object(lancer_mod, "owner_of",
                              mock.AsyncMock(return_value=1)),
            mock.patch.object(lancer_mod, "check_machine", mock.AsyncMock()),
            mock.patch.object(lancer_mod, "offers",
                              mock.AsyncMock(return_value=[self.offre])),
            mock.patch.object(lancer_mod.cdb, "installations",
                              mock.AsyncMock(return_value=[_inst()])),
            mock.patch.object(lancer_mod.cdb, "choice", mock.AsyncMock(return_value=[
                {"genre": "depot", "cle": "/w/depot", "etat": "confirme"}])),
            mock.patch.object(lancer_mod.tdb, "get",
                              mock.AsyncMock(return_value=SimpleNamespace(state="ouvert"))),
            mock.patch.object(lancer_mod.pdb, "portee",
                              mock.AsyncMock(return_value=SimpleNamespace(scope="personal"))),
            mock.patch.object(availability, "launch_guard", mock.AsyncMock()),
            mock.patch.object(thread_access, "in_scope", mock.AsyncMock(return_value=True)),
        ]
        for x in p:
            x.start()
            self.addCleanup(x.stop)

    def _lance(self, db="db", **data):
        corps = {"machine": "sentinel", "outil": "claude-code", "depot": "depot",
                 "role": "relecteur", "brief": None, "dossier": None, "modele": None}
        corps.update(data)
        return lancer_mod.start_launch(db, _config(efforts={"claude-code": "medium"}),
                                 LOUIS, 3, corps, user_id=1)

    def test_niveau_mal_forme_refuse(self):
        with self.assertRaises(AgoraError) as cm:
            asyncio.run(self._lance(raisonnement="deux mots"))
        self.assertEqual(cm.exception.status, 422)
        self.assertEqual(cm.exception.body["error"], "raisonnement_non_permis")

    def test_niveau_hors_liste_refuse(self):
        # claude-code: the closed list; « enormous » is not part of it.
        with self.assertRaises(AgoraError) as cm:
            asyncio.run(self._lance(raisonnement="enormous"))
        self.assertEqual(cm.exception.body["error"], "raisonnement_non_permis")

    def test_sans_champ_le_defaut_d_agora(self):
        with mock.patch.object(lancer_mod, "insert_line", mock.AsyncMock()) as ligne, \
                mock.patch.object(lancer_mod.adb, "insert_action",
                                  mock.AsyncMock(return_value=7)) as action, \
                mock.patch.object(lancer_mod.adb, "action",
                                  mock.AsyncMock(return_value=_vue_action(7))):
            asyncio.run(self._lance(db=DB_TX))
        # The action carries the resolved effort: Agora's default for the tool.
        self.assertEqual(action.await_args.kwargs["parametres"]["raisonnement"], "medium")
        self.assertEqual(ligne.await_args.args[3]["raisonnement"], "medium")

    def test_champ_explicite_garde_le_defaut(self):
        with mock.patch.object(lancer_mod, "insert_line", mock.AsyncMock()), \
                mock.patch.object(lancer_mod.adb, "insert_action",
                                  mock.AsyncMock(return_value=8)) as action, \
                mock.patch.object(lancer_mod.adb, "action",
                                  mock.AsyncMock(return_value=_vue_action(8))):
            asyncio.run(self._lance(db=DB_TX, raisonnement="xhigh"))
        self.assertEqual(action.await_args.kwargs["parametres"]["raisonnement"], "xhigh")


# -- the offers carry the default and the levels --------------------------------------------


class LesOffresPortentLEffort(unittest.TestCase):
    """`vue_nue` (GET /v2/ui/lancement, and the thread's route: it calls it): each offer carries
    `effort_defaut` (Agora's default resolved per tool) and `efforts`: the closed list
    (claude-code), None (zcode: free field), [] (cursor: no field).
    """

    def call_row(self):
        offres3 = dl.offers([_inst("claude-code", 1), _inst("zcode", 2),
                             _inst("cursor-agent", 3)], NOW, 90, lambda v: v)
        cfg = _config(efforts={"claude-code": "medium", "zcode": "high"})
        req = _requete()
        op = SimpleNamespace(user_id=1)
        with mock.patch.object(views, "offers", mock.AsyncMock(return_value=offres3)), \
                mock.patch.object(views, "indisponibles",
                                  mock.AsyncMock(return_value=[])), \
                mock.patch.object(views, "actif", lambda: True), \
                mock.patch.object(views.adb, "thread_actions",
                                  mock.AsyncMock(return_value=[])), \
                mock.patch.object(views, "context",
                                  SimpleNamespace(current=lambda: cfg)), \
                mock.patch.object(ui.operations, "load_thread", mock.AsyncMock()):
            nu = asyncio.run(ui.operations.ui_bare_launch(req, op=op))
            thread_row = asyncio.run(ui.operations.ui_launch(1, req, op=op))
        return nu, thread_row

    def test_par_outil(self):
        nu, _ = self.call_row()
        nu = v3.rule("GET", "/api/v3/ui/launch").response.to_old(nu)
        by = {o["outil"]: o for o in nu["offres"]}
        self.assertEqual(by["claude-code"]["efforts"],
                         ["low", "medium", "high", "xhigh", "max"])
        self.assertEqual(by["claude-code"]["effort_defaut"], "medium")
        # zcode: any well-formed level, a free field, prefilled.
        self.assertIsNone(by["zcode"]["efforts"])
        self.assertEqual(by["zcode"]["effort_defaut"], "high")
        # cursor: the level comes with the chosen model, no field.
        self.assertEqual(by["cursor-agent"]["efforts"], [])
        self.assertIsNone(by["cursor-agent"]["effort_defaut"])

    def test_la_route_du_fil_pareille(self):
        nu, thread_row = self.call_row()
        self.assertEqual(thread_row["actions"], [])
        self.assertEqual(nu, {k: v for k, v in thread_row.items() if k != "actions"})


if __name__ == "__main__":
    unittest.main()
