"""Part 1 (server): the model catalog the machine declares per installation (tool), the model
chosen at spawn, the served model exposed in the views. Three levels:

- the ROUTE LAYER (pattern of `test_declaration_modes.py`), with the EXACT body the connector
  sends: two real 422 incidents (`mesures.mesure_du`, `modes`) came from a field accepted by
  the domain but forgotten in the Pydantic `extra=forbid` model;
- the pure DOMAIN: catalog normalization, model guard at spawn, models per ref at thread
  creation;

    .venv/bin/python -m unittest discover -s tests/python -p test_catalogue_modeles.py
"""

import asyncio
import json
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
from sentinel_agora.v2.routes import machines, ui  # noqa: E402
from sentinel_agora.v2.services.thread_actions import composition  # noqa: E402
from machine_bodies import host_body, installation  # noqa: E402


NOW = datetime(2026, 10, 6, 12, 0, tzinfo=timezone.utc)

# The catalog the connector will declare for Claude Code: bare strings (the common case) and
# one described entry (short label, default): both shapes, like `depots` (names alone or
# objects).
CATALOGUE = ["claude-opus-5-5",
             {"id": "claude-sonnet-5-5", "libelle": "Sonnet 5.5", "defaut": True},
             "claude-haiku-4-5-20251001"]

# The same catalog, each described entry carrying its context WINDOW (read at the source by the
# connector), and a second ZCode installation in its dialect, for the gauge of a session served
# as « GLM-5.3 » while the catalog declares « account:…/GLM-5.3 ». Values DISTINCT from those
# of the hardcoded catalog (capacites.yaml): a test that goes through the fallback by mistake
# would prove nothing.
CATALOGUE_FENETRES = [
    {"id": "claude-opus-5-5", "fenetre": 2_000_000},
    {"id": "claude-sonnet-5-5", "libelle": "Sonnet 5.5", "defaut": True,
     "fenetre": 1_000_000},
    {"id": "claude-haiku-4-5-20251001", "fenetre": 200_000},
    "claude-fable-5-1"]

# The EXACT body of an installation declared by the connector (the one
# `PUT /v2/poste/installations` assembles), `modeles` included.
CORPS_CONNECTEUR = {
    "outil": "claude-code", "version": "2.1.280", "etat": "confirme",
    "presentes": {"agora/host.session.spawn": {"via": "claude --bg",
                                               "fiabilite": "observe"},
                  "agora/session.terminate": {"via": "claude stop <job>",
                                              "modes": ["cle", "pid"]}},
    "absentes": {},
    "depots": [{"nom": "sentinel-control", "chemin": "/home/alice/sentinel-control",
                "source": "configuration", "a_approuver": False}],
    "permission": "bypassPermissions",
    "modeles": CATALOGUE,
}

# The body of the complete machine, two tools, declared windows: the one the tests with a
# database replayed (removed).

LOUIS = Actor("humain", 1, None, "clara@sentinel")


# -- the route layer: the connector's exact body ------------------------------------


class CorpsGoDuConnecteur(unittest.TestCase):
    """Part 2: the body the GO CONNECTOR sends, replayed as is against the route model. The golden
    is not written by hand: the Go test `TestCorpsInstallationExact` (connector) serializes
    `CorpsDeclaration` (throwaway HOME, static fallback on the Claude Code side, fake built-in ×
    vault on the ZCode side) and freezes it in
    `connector/internal/connector/testdata/installations-383.json`. A shape drift there breaks the
    Go test; this test says whether the server accepts it.
    """

    GOLDEN = Path(__file__).resolve().parents[2] / (
        "connector/internal/connector/testdata/installations-383.json")

    def test_le_corps_go_passe_la_route(self):
        corps = json.loads(self.GOLDEN.read_text())
        p = machines.HostIn(**host_body(corps))
        self.assertEqual([i.tool for i in p.installations], ["claude-code", "zcode"])
        # Claude Code: the connector's static fallback, each described entry carrying its measured
        # window (no more bare strings: the window describes them).
        claude = p.installations[0]
        self.assertTrue(claude.models)
        self.assertTrue(all(isinstance(m, machines.ModelIn) for m in claude.models))
        self.assertIn("claude-opus-5-5", [m.id for m in claude.models])
        fenetres = {m.id: m.window for m in claude.models}
        self.assertEqual(fenetres["claude-opus-5-5"], 1_000_000)
        self.assertEqual(fenetres["claude-opus-4-5-20251101"], 200_000)
        self.assertEqual(fenetres["claude-haiku-4-5-20251001"], 200_000)
        # ZCode: the providerId/modelId dialect, a described entry carrying the default (the model of
        # the CLI's config) and the windows of the built-in's modelRules, the other bare with its
        # window.
        zcode = p.installations[1]
        self.assertEqual([m if isinstance(m, str) else m.id for m in zcode.models],
                         ["account:zai-individual-coding-plan/GLM-5.3",
                          "account:zai-individual-coding-plan/GLM-5.3-Flash"])
        self.assertTrue(zcode.models[0].default)
        self.assertIsInstance(zcode.models[1], machines.ModelIn)
        self.assertEqual([m.window for m in zcode.models], [1_000_000, 1_000_000])
        # and the declared catalog matches the one the domain retains (on the golden's raw form:
        # modeles_declares reads JSON, not the objects already parsed by the route)
        self.assertEqual([m["id"] for m in dl.models_declared(
            corps["installations"][0]["modeles"])], [m.id for m in claude.models])
        self.assertEqual([m["id"] for m in dl.models_declared(
            corps["installations"][1]["modeles"])],
            ["account:zai-individual-coding-plan/GLM-5.3",
             "account:zai-individual-coding-plan/GLM-5.3-Flash"])
        self.assertTrue(dl.models_declared(
            corps["installations"][1]["modeles"])[0]["defaut"])
        self.assertEqual(dl.models_declared(
            corps["installations"][1]["modeles"])[0]["fenetre"], 1_000_000)


class RouteDeclaration(unittest.TestCase):
    """`modeles` in `InstallationIn` (extra=forbid): the `modes` incident, for the model catalog."""

    def test_installation_avec_catalogue_acceptee(self):
        it = installation(CORPS_CONNECTEUR)
        self.assertEqual(it.models[0], "claude-opus-5-5")
        self.assertEqual(it.models[1].id, "claude-sonnet-5-5")
        self.assertTrue(it.models[1].default)

    def test_sans_modeles_toujours_acceptee(self):
        corps = {k: v for k, v in CORPS_CONNECTEUR.items() if k != "modeles"}
        it = installation(corps)
        self.assertEqual(it.models, [])

    def test_sans_fenetre_toujours_acceptee(self):
        # Proof by the negative: a described entry without a window (an older connector, or a model
        # whose source says nothing) remains acceptable: the declared window is optional.
        corps = {**CORPS_CONNECTEUR,
                 "modeles": [{"id": "claude-opus-5-5", "libelle": "Opus"},
                             {"id": "claude-sonnet-5-5", "fenetre": None}]}
        it = installation(corps)
        self.assertEqual([m.window for m in it.models], [None, None])

    def test_fenetre_acceptee(self):
        """A described entry carries its window: the exact body the connector sends, on the route layer
        (extra=forbid: the pattern of the `mesure_du` and `modes` 422 incidents).
        """
        corps = {**CORPS_CONNECTEUR, "modeles": CATALOGUE_FENETRES}
        it = installation(corps)
        self.assertEqual([(m if isinstance(m, str) else m.id,
                           None if isinstance(m, str) else m.window)
                          for m in it.models],
                         [("claude-opus-5-5", 2_000_000),
                          ("claude-sonnet-5-5", 1_000_000),
                          ("claude-haiku-4-5-20251001", 200_000),
                          ("claude-fable-5-1", None)])

    def test_fenetre_hors_bornes_refusee(self):
        for fenetre in (0, -1, 10 ** 9, True, "1M", 1_000_000.5):
            corps = {**CORPS_CONNECTEUR,
                     "modeles": [{"id": "claude-opus-5-5", "fenetre": fenetre}]}
            with self.assertRaises(ValidationError, msg=repr(fenetre)):
                installation(corps)

    def test_champ_intrus_refuse(self):
        corps = {**CORPS_CONNECTEUR, "catalogue": ["x"]}
        with self.assertRaises(ValidationError):
            installation(corps)

    def test_champ_intrus_dans_une_entree_refuse(self):
        corps = {**CORPS_CONNECTEUR,
                 "modeles": [{"id": "claude-opus-5-5", "inconnu": 1}]}
        with self.assertRaises(ValidationError):
            installation(corps)


class RouteLancement(unittest.TestCase):
    """`modele` optional at the three spawn doors."""

    def test_lancer_des_agents(self):
        b = machines.LaunchIn(machine="sentinel", tool="claude-code",
                            repository="sentinel-control", role="relecteur",
                            model="claude-opus-5-5")
        self.assertEqual(b.model, "claude-opus-5-5")
        with self.assertRaises(ValidationError):
            machines.LaunchIn(machine="sentinel", tool="claude-code",
                            repository="sentinel-control", role="relecteur", intrus=1)

    def test_lancer_de_l_interface(self):
        b = ui.operations.UiLaunchBody(machine="sentinel", tool="claude-code",
                                   repository="sentinel-control", role="relecteur",
                                   model="claude-opus-5-5")
        self.assertEqual(b.model, "claude-opus-5-5")
        with self.assertRaises(ValidationError):
            ui.operations.UiLaunchBody(machine="sentinel", tool="claude-code",
                                  repository="sentinel-control", role="relecteur", intrus=1)

    def test_creation_de_fil_avec_lancements(self):
        b = ui.operations.UiThreadBody(
            subject="Sujet", participants=["sentinel-control-zcode@sentinel"],
            roles={"sentinel-control-zcode@sentinel": "contrôleur"},
            models={"sentinel-control-zcode@sentinel": "GLM-5.3"})
        self.assertEqual(b.models, {"sentinel-control-zcode@sentinel": "GLM-5.3"})
        self.assertEqual(ui.operations.UiThreadBody(subject="Sujet").models, {})
        with self.assertRaises(ValidationError):
            ui.operations.UiThreadBody(subject="Sujet", intrus=1)


# -- the domain ------------------------------------------------------------------------------


class ModelesDeclares(unittest.TestCase):
    """`dl.modeles_declares`: catalog normalization (pattern of `depots_declares`: tolerant, an
    older connector breaks nothing).
    """

    def test_chaines_et_entrees_decrites(self):
        self.assertEqual(
            dl.models_declared(CATALOGUE),
            [{"id": "claude-opus-5-5", "libelle": None, "defaut": False, "fenetre": None},
             {"id": "claude-sonnet-5-5", "libelle": "Sonnet 5.5", "defaut": True,
              "fenetre": None},
             {"id": "claude-haiku-4-5-20251001", "libelle": None, "defaut": False,
              "fenetre": None}])

    def test_dialecte_zcode(self):
        self.assertEqual(dl.models_declared(
            ["account:zai-individual-coding-plan/GLM-5.3",
             "account:zai-individual-coding-plan/GLM-5.3-Flash"]),
            [{"id": "account:zai-individual-coding-plan/GLM-5.3",
              "libelle": None, "defaut": False, "fenetre": None},
             {"id": "account:zai-individual-coding-plan/GLM-5.3-Flash",
              "libelle": None, "defaut": False, "fenetre": None}])

    def test_doublon_et_defauts(self):
        # The first default wins (never two `defaut: true` entries returned); a duplicate id does not
        # enter twice.
        self.assertEqual(dl.models_declared(
            [{"id": "a", "defaut": True}, {"id": "b", "defaut": True}, "a"]),
            [{"id": "a", "libelle": None, "defaut": True, "fenetre": None},
             {"id": "b", "libelle": None, "defaut": False, "fenetre": None}])

    def test_fenetres_gardees_et_ecartees(self):
        """The declared window is kept as is; an unreadable window (bool, zero, out of bounds) is
        discarded, never refused: the tolerance of `depots_declares`.
        """
        self.assertEqual(
            dl.models_declared([{"id": "m", "fenetre": 1_000_000},
                                 {"id": "n", "fenetre": None},
                                 {"id": "o", "fenetre": True},
                                 {"id": "p", "fenetre": 0},
                                 {"id": "q", "fenetre": 10 ** 9},
                                 {"id": "r", "fenetre": "1M"}]),
            [{"id": "m", "libelle": None, "defaut": False, "fenetre": 1_000_000},
             {"id": "n", "libelle": None, "defaut": False, "fenetre": None},
             {"id": "o", "libelle": None, "defaut": False, "fenetre": None},
             {"id": "p", "libelle": None, "defaut": False, "fenetre": None},
             {"id": "q", "libelle": None, "defaut": False, "fenetre": None},
             {"id": "r", "libelle": None, "defaut": False, "fenetre": None}])

    def test_illisibles_ecartes(self):
        # Id outside the model dialect (RE_MODELE, that of `sessions.modele`), entry without id, shapes
        # neither str nor table: discarded, never refused.
        for brut in ([None, 3, {}, " ", "x y; rm", "x" * 101], "pas une liste"):
            self.assertEqual(dl.models_declared(brut), [])
        self.assertEqual(dl.models_declared(None), [])

    def test_idempotent_sur_la_forme_stockee(self):
        stocke = dl.models_declared(CATALOGUE)
        self.assertEqual(dl.models_declared(stocke), stocke)
        stocke = dl.models_declared(CATALOGUE_FENETRES)
        self.assertEqual(dl.models_declared(stocke), stocke)


def _inst(modeles=(), catalogue_declare=True):
    cap = {"presentes": {dl.TYPE_LAUNCH: {}, dl.TYPE_TERMINATE: {}},
           "depots": ["sentinel-control"], "permission": "bypassPermissions"}
    if catalogue_declare:
        cap["modeles"] = list(modeles) if modeles else []
    return {"id": 1, "machine": "sentinel", "outil": "claude-code",
            "mesure_le": NOW, "capacites": cap}


def _offre(**kw):
    modeles = kw.pop("modeles", ["claude-opus-5-5", "claude-sonnet-5-5"])
    return dl.offers([_inst(modeles=modeles,
                            catalogue_declare=kw.pop("catalogue_declare", True))],
                     NOW, 90, lambda v: v)[0]


class OffrePorteLeCatalogue(unittest.TestCase):
    def test_loffre_rend_le_catalogue(self):
        o = _offre(modeles=[{"id": "GLM-5.3", "libelle": "GLM 5.3", "defaut": True},
                            "GLM-5.3-Flash"])
        self.assertEqual(o.vue()["modeles"],
                         [{"id": "GLM-5.3", "libelle": "GLM 5.3", "defaut": True,
                           "fenetre": None},
                          {"id": "GLM-5.3-Flash", "libelle": None, "defaut": False,
                           "fenetre": None}])
        o = _offre(modeles=[{"id": "GLM-5.3", "fenetre": 1_000_000}])
        self.assertEqual(o.vue()["modeles"],
                         [{"id": "GLM-5.3", "libelle": None, "defaut": False,
                           "fenetre": 1_000_000}])

    def test_sans_catalogue_offerte_quand_meme(self):
        o = _offre(catalogue_declare=False)
        self.assertEqual(o.vue()["modeles"], [])


class GardeFouModele(unittest.TestCase):
    """`verifier_lancement` returns (repository, role, brief, model, source): absent or empty = the
    tool's default (None); outside the catalog = clear refusal.
    """

    def _verif(self, **kw):
        base = dict(actif=True, offer=_offre(),
                    machine="sentinel", outil="claude-code",
                    depot="sentinel-control", role="relecteur",
                    brief="", thread_state="ouvert", brief_max=32000)
        base.update(kw)
        return dl.check_launch(**base)

    def test_absent_le_defaut_de_l_outil(self):
        self.assertEqual(self._verif()[3], None)
        self.assertEqual(self._verif(modele="   ")[3], None)

    def test_du_catalogue_rendu_tel_que_declare(self):
        self.assertEqual(self._verif(modele=" claude-sonnet-5-5 ")[3],
                         "claude-sonnet-5-5")

    def test_hors_catalogue_refuse(self):
        with self.assertRaises(dl.Refusal) as cm:
            self._verif(modele="glm-4")
        self.assertEqual(cm.exception.code, "modele_hors_catalogue")
        self.assertIn("catalogue", cm.exception.why_text)

    def test_aucun_catalogue_refuse_aussi(self):
        # A machine that declares nothing offers no choice: the tool's default remains the only
        # possibility.
        with self.assertRaises(dl.Refusal) as cm:
            self._verif(offer=_offre(catalogue_declare=False), modele="claude-opus-5-5")
        self.assertEqual(cm.exception.code, "modele_hors_catalogue")

    def test_apres_le_depot_avant_le_role(self):
        # The repository decides first (it is the target), the model before the role.
        with self.assertRaises(dl.Refusal) as cm:
            self._verif(depot="../etc", modele="glm-4")
        self.assertEqual(cm.exception.code, "depot_non_permis")


class ModelesPropres(unittest.TestCase):
    """`dl.modeles_propres`: the model per participant ref, like the roles: a ref outside the
    participants, an invalid shape: refusal.
    """

    REFS = ["sentinel-control-zcode@sentinel"]

    def test_valide(self):
        self.assertEqual(dl.own_models(
            {"sentinel-control-zcode@sentinel": "GLM-5.3"}, self.REFS),
            {"sentinel-control-zcode@sentinel": "GLM-5.3"})
        self.assertEqual(dl.own_models(None, self.REFS), {})
        self.assertEqual(dl.own_models({}, self.REFS), {})

    def test_ref_hors_participants_refusee(self):
        for modeles in ({"inconnu@sentinel": "GLM-5.3"}, "pas une table"):
            with self.assertRaises(dl.Refusal) as cm:
                dl.own_models(modeles, self.REFS)
            self.assertEqual(cm.exception.code, "champ_invalide")

    def test_modele_illisible_refuse(self):
        # "" (or blank) is no longer unreadable: it keeps the tool's default
        # (test_modele_agora_686).
        for modele in ("x" * 101, "x y; rm", 3, None):
            with self.assertRaises(dl.Refusal) as cm:
                dl.own_models({"sentinel-control-zcode@sentinel": modele},
                                   self.REFS)
            self.assertEqual(cm.exception.code, "champ_invalide")


# -- utilities -------------------------------------------------------------------------------


def run(coro):
    return asyncio.run(coro)


# -- the window declared by the machine, end to end ----------------------------------------


# -- thread creation passes on the chosen model (per ref) ------------------------------------


class CreationDeFilAvecLancements(unittest.TestCase):
    """« Nouveau fil » (POST /v2/ui/threads) spawns the pending participants: the model chosen per
    ref follows the same path as the role. Pure test doubles (pattern of
    `test_invitation_lance.py`).
    """

    REF = "sentinel-control-zcode@sentinel"

    def setUp(self):
        from sentinel_agora.v2.domain.identity import Target, Identity
        self.cible = Target(Identity("sentinel-control-zcode", "sentinel", "zcode",
                                    "sentinel-control"), agent_id=7)
        p = [
            mock.patch.object(composition.thread_actions, "motifs", lambda config: ()),
            mock.patch.object(composition.guard, "guard_text"),
            mock.patch.object(composition.participants, "resolve_sessions",
                              mock.AsyncMock(return_value=[self.cible])),
            mock.patch.object(composition.capabilities, "refuse_unavailable",
                              mock.AsyncMock()),
            # The scope guard reads the database; here, admitted.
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
            refs=[self.REF], sujet="Sujet", but=None, **kw))

    def test_le_modele_par_ref_arrive_au_lancement(self):
        self.open_new(roles={self.REF: "contrôleur"},
                    modeles={self.REF: "GLM-5.3"})
        composition.launch.start_launch.assert_awaited_once_with(
            "db", "config", LOUIS, 35,
            {"machine": "sentinel", "outil": "zcode", "depot": "sentinel-control",
             "role": "contrôleur", "historique": True, "modele": "GLM-5.3"},
            user_id=None)

    def test_sans_modeles_le_defaut_de_l_outil(self):
        self.open_new(roles={self.REF: "contrôleur"})
        self.assertIsNone(
            composition.launch.start_launch.await_args.args[4]["modele"])

    def test_ref_hors_participants_refusee_avant_toute_creation(self):
        with self.assertRaises(AgoraError) as cm:
            self.open_new(modeles={"inconnu@sentinel": "GLM-5.3"})
        self.assertEqual(cm.exception.body["error"], "champ_invalide")
        composition.tdb.create.assert_not_awaited()
        composition.launch.start_launch.assert_not_awaited()


if __name__ == "__main__":
    unittest.main()
