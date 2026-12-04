"""Zero Data Retention (ZDR) boundary rules: per-(machine, repository) choices,
folder resolution, arbitration candidate filtering, forced-tool refusal, and
inventory view wiring. Pure unit tests without database or application."""

import tempfile
import unittest
from datetime import datetime, timezone
from pathlib import Path

from sentinel_agora.v2.compat import routes as compat_routes
from sentinel_agora.v2.config import load_config
from sentinel_agora.v2.domain import credit_failover as dbc
from sentinel_agora.v2.domain import launch as dl
from sentinel_agora.v2.domain import model_selection as arb
from sentinel_agora.v2.domain import zdr
from sentinel_agora.v2.routes import machines as machines_routes
from sentinel_agora.v2.services.capabilities import inventory as inv

NOW = datetime(2026, 11, 28, 23, 0, 0, tzinfo=timezone.utc)
FUTURE = "2026-11-29T05:00:00Z"
FREE = "openrouter/nvidia/nemotron-3.5-super-vl:free"
PERSONAL_PATH = "/home/alice/projects/personal/personal-app"
NESTED_PRO_PATH = "/home/alice/projects/personal/personal-app/nested-client"
CLIENT_PATH = "/home/alice/projects/pro/client-app"
WIN_PERSONAL = "c:\\sources\\personal\\app"

EXEMPT_CHOICE = {
    "repository_zdr": {
        PERSONAL_PATH: "exclu",
        CLIENT_PATH: "confirme",
        WIN_PERSONAL: "exclu",
    }
}


def _offer(tool: str = "opencode", *, depots_detail=None, parcourir: bool = True):
    detail = tuple(depots_detail if depots_detail is not None else (
        {"nom": "personal-app", "chemin": PERSONAL_PATH,
         "source": "session", "a_approuver": False},
        {"nom": "nested-client", "chemin": NESTED_PRO_PATH,
         "source": "session", "a_approuver": False},
        {"nom": "client-app", "chemin": CLIENT_PATH,
         "source": "session", "a_approuver": False},
        {"nom": "legacy-no-path", "chemin": None,
         "source": "session", "a_approuver": False},
    ))
    return dl.Offer(
        installation_id=1,
        machine="workstation",
        outil=tool,
        depots=tuple(d["nom"] for d in detail),
        terminer=True,
        depots_detail=detail,
        racines=("/home/alice",) if parcourir else (),
        parcourir=parcourir,
        modeles=({"id": FREE},) if tool == "opencode" else ({"id": "claude-sonnet-5-5"},),
    )


def _arbitration_view(*, zai_5h: float = 40.0, openrouter_day: float = 5.0):
    return {"comptes": [
        {"provider": "zai", "libelle": "GLM", "pression": zai_5h, "sature": False, "secours": False,
         "fenetres": [{"fenetre": "5h", "utilisation": zai_5h, "remise_le": FUTURE}]},
        {"provider": "openrouter", "libelle": "OpenRouter (OpenCode)", "pression": openrouter_day,
         "sature": openrouter_day >= 100, "secours": True,
         "fenetres": [{"fenetre": "jour", "utilisation": openrouter_day, "remise_le": FUTURE}]},
    ]}


def _machine_offers():
    return [
        {"outil": "zcode", "modeles": [{"id": "glm-5.3-flash"}, {"id": "glm-5.4"}]},
        {"outil": "opencode", "modeles": [{"id": FREE}]},
    ]


class TestZdrProvidersAndChoices(unittest.TestCase):
    def test_provider_and_tool_zdr_status(self):
        self.assertIn("openrouter", arb.NON_ZDR_PROVIDERS)
        self.assertFalse(zdr.provider_guarantees_zdr("openrouter"))
        self.assertFalse(zdr.provider_guarantees_zdr("OpenRouter"))
        self.assertFalse(zdr.tool_guarantees_zdr("opencode"))
        for provider in ("anthropic", "google", "zai", "cursor"):
            self.assertTrue(zdr.provider_guarantees_zdr(provider))
        # The free ChatGPT account (Codex) is a non-ZDR backup.
        self.assertFalse(zdr.provider_guarantees_zdr("openai"))
        self.assertFalse(zdr.tool_guarantees_zdr("codex"))
        for tool in ("claude-code", "gemini", "zcode", "cursor-agent"):
            self.assertTrue(zdr.tool_guarantees_zdr(tool))

    def test_repository_requires_zdr_safe_by_default(self):
        # Explicitly excluded -> ZDR not required.
        self.assertFalse(zdr.repository_requires_zdr(PERSONAL_PATH, EXEMPT_CHOICE))
        self.assertFalse(zdr.repository_requires_zdr(PERSONAL_PATH + "/", EXEMPT_CHOICE))
        # Explicitly confirmed or absent -> ZDR required.
        self.assertTrue(zdr.repository_requires_zdr(CLIENT_PATH, EXEMPT_CHOICE))
        self.assertTrue(zdr.repository_requires_zdr("/home/alice/projects/personal/other", EXEMPT_CHOICE))
        self.assertTrue(zdr.repository_requires_zdr(PERSONAL_PATH, {}))
        self.assertTrue(zdr.repository_requires_zdr(PERSONAL_PATH, None))
        # Invalid or root paths always require ZDR.
        for bad in (None, "", "/", "C:\\", "relative/path", "/home/alice/../etc"):
            self.assertTrue(zdr.repository_requires_zdr(bad, EXEMPT_CHOICE))

    def test_windows_key_normalization_and_isolation(self):
        self.assertFalse(zdr.repository_requires_zdr("C:/Sources/Personal/App/", EXEMPT_CHOICE))
        self.assertFalse(zdr.repository_requires_zdr("c:\\sources\\personal\\app", EXEMPT_CHOICE))
        self.assertTrue(zdr.repository_requires_zdr("C:\\Sources\\Personal\\other", EXEMPT_CHOICE))
        win_detail = ({"nom": "app", "chemin": "C:\\Sources\\Personal\\App"},)
        self.assertFalse(zdr.launch_requires_zdr(
            dossier="c:/sources/personal/app/src", depots_details=[win_detail],
            choice_of_machine=EXEMPT_CHOICE))
        self.assertTrue(zdr.launch_requires_zdr(
            dossier="c:/sources/personal/app2", depots_details=[win_detail],
            choice_of_machine=EXEMPT_CHOICE))

    def test_launch_and_session_classification(self):
        detail = _offer().depots_detail
        # Declared repo marked exempt (case and dash/underscore folded).
        self.assertFalse(zdr.launch_requires_zdr(
            depot="personal_app", depots_details=[detail], choice_of_machine=EXEMPT_CHOICE))
        # Declared repo without choice or explicitly required -> ZDR required.
        self.assertTrue(zdr.launch_requires_zdr(
            depot="client-app", depots_details=[detail], choice_of_machine=EXEMPT_CHOICE))
        self.assertTrue(zdr.launch_requires_zdr(
            depot="personal-app", depots_details=[detail], choice_of_machine={}))
        # Declared repo without a path or undeclared repo -> ZDR required.
        self.assertTrue(zdr.launch_requires_zdr(
            depot="legacy-no-path", depots_details=[detail], choice_of_machine=EXEMPT_CHOICE))
        self.assertTrue(zdr.launch_requires_zdr(
            depot="undeclared-repo", depots_details=[detail], choice_of_machine=EXEMPT_CHOICE))
        # Folder inside an exempt declared repo -> ZDR not required.
        self.assertFalse(zdr.launch_requires_zdr(
            dossier=PERSONAL_PATH + "/sub/dir", depots_details=[detail],
            choice_of_machine=EXEMPT_CHOICE))
        # Deepest declared repository wins: nested ZDR-required repo stays protected.
        self.assertTrue(zdr.launch_requires_zdr(
            dossier=NESTED_PRO_PATH + "/src", depots_details=[detail],
            choice_of_machine=EXEMPT_CHOICE))
        # Folder outside every declared repository ALWAYS requires ZDR.
        self.assertTrue(zdr.launch_requires_zdr(
            dossier="/home/alice/projects/personal/scratch", depots_details=[detail],
            choice_of_machine=EXEMPT_CHOICE))
        self.assertTrue(zdr.launch_requires_zdr(
            dossier="/home/alice/projects/personal/personal-app-extra", depots_details=[detail],
            choice_of_machine=EXEMPT_CHOICE))
        # Conflicting paths across installations stay safe (ZDR required).
        conflict = ({"nom": "personal-app", "chemin": "/home/alice/projects/pro/personal-app"},)
        self.assertTrue(zdr.launch_requires_zdr(
            depot="personal-app", depots_details=[detail, conflict],
            choice_of_machine=EXEMPT_CHOICE))

        # Session classification for handoffs and credit failover.
        self.assertFalse(zdr.session_requires_zdr(
            cwd=PERSONAL_PATH, repo="personal-app",
            depots_details=[detail], choice_of_machine=EXEMPT_CHOICE))
        self.assertFalse(zdr.session_requires_zdr(
            cwd=PERSONAL_PATH + "/.claude/worktrees/feature", repo="personal-app",
            depots_details=[detail], choice_of_machine=EXEMPT_CHOICE))
        self.assertFalse(zdr.session_requires_zdr(
            cwd=None, repo="personal-app", depots_details=[detail],
            choice_of_machine=EXEMPT_CHOICE))
        self.assertTrue(zdr.session_requires_zdr(
            cwd=CLIENT_PATH, repo="client-app",
            depots_details=[detail], choice_of_machine=EXEMPT_CHOICE))
        self.assertTrue(zdr.session_requires_zdr(
            cwd=None, repo="client-app", depots_details=[detail],
            choice_of_machine=EXEMPT_CHOICE))
        self.assertTrue(zdr.session_requires_zdr(
            cwd=None, repo="aucun", depots_details=[detail],
            choice_of_machine=EXEMPT_CHOICE))
        # Folder outside declared repos requires ZDR even when paired with an exempt repo name.
        self.assertTrue(zdr.session_requires_zdr(
            cwd="/home/alice/projects/personal/outside", repo="personal-app",
            depots_details=[detail], choice_of_machine=EXEMPT_CHOICE))
        # Exempt cwd paired with a ZDR-requiring repository still requires ZDR.
        self.assertTrue(zdr.session_requires_zdr(
            cwd=PERSONAL_PATH, repo="client-app",
            depots_details=[detail], choice_of_machine=EXEMPT_CHOICE))


class TestZdrInventoryAndContract(unittest.TestCase):
    def test_host_repositories_exposes_zdr_required(self):
        inst = [{
            "machine_id": 1,
            "outil": "claude-code",
            "capacites": {
                "etat": "confirme",
                "depots": ["personal-app", "client-app"],
                "depots_detail": [
                    {"nom": "personal-app", "chemin": PERSONAL_PATH, "source": "racine"},
                    {"nom": "client-app", "chemin": CLIENT_PATH, "source": "racine"},
                ],
            },
        }]
        by_key = {d["cle"]: d for d in inv.host_repositories(inst, EXEMPT_CHOICE)}
        self.assertFalse(by_key[PERSONAL_PATH]["zdr_required"])
        self.assertTrue(by_key[CLIENT_PATH]["zdr_required"])

        # Default (empty choices): every repository requires ZDR.
        default_by_key = {d["cle"]: d for d in inv.host_repositories(inst, {})}
        self.assertTrue(default_by_key[PERSONAL_PATH]["zdr_required"])
        self.assertTrue(default_by_key[CLIENT_PATH]["zdr_required"])

    def test_choice_model_and_v3_contract(self):
        body = machines_routes.ChoiceIn(
            machine="sentinel", kind="repository_zdr", state="excluded", key=PERSONAL_PATH)
        stored = compat_routes.stored_body("POST", "/api/v3/ui/machines/choices", body)
        self.assertEqual((stored.genre, stored.etat, stored.cle),
                         ("repository_zdr", "exclu", PERSONAL_PATH))

        rule = compat_routes.rule("GET", "/api/v3/machines")
        stored_view = {
            "now": "2026-11-28T23:00:00Z",
            "vocabulaire_version": 1,
            "postes": [{
                "machine": "sentinel",
                "depots": [{
                    "cle": PERSONAL_PATH, "chemin": PERSONAL_PATH, "nom": "personal-app",
                    "outils": ["claude-code"], "etat": "confirme", "coche": True,
                    "par_racine": None, "declare": True, "ignore": False, "manquant": False,
                    "zdr_required": False,
                }],
            }],
            "comptes": [],
        }
        served = rule.response.to_new(stored_view)
        self.assertFalse(served["machines"][0]["repositories"][0]["zdr_required"])
        self.assertEqual(rule.response.to_old(served), stored_view)

    def test_config_no_longer_carries_zdr_exempt_roots(self):
        with tempfile.TemporaryDirectory() as tmp:
            cfg_file = Path(tmp) / "agora.yaml"
            cfg_file.write_text("{}\n")
            cfg = load_config(str(cfg_file))
            self.assertFalse(hasattr(cfg, "zdr"))


class TestZdrArbitrationAndRefusal(unittest.TestCase):
    def test_openrouter_auto_launch_enabled_and_filtered_by_zdr(self):
        self.assertTrue(arb.OPENROUTER_AUTO_LAUNCH)
        # Default (zdr_required=True) excludes OpenRouter even at small-hands rank.
        c_default = dbc.choose_best_candidate(
            rang=10, arbitration_preview=_arbitration_view(),
            offers_machine=_machine_offers(), now=NOW)
        self.assertEqual(c_default["provider"], "zai")

        c_req = dbc.choose_best_candidate(
            rang=10, arbitration_preview=_arbitration_view(),
            offers_machine=_machine_offers(), now=NOW, zdr_required=True)
        self.assertEqual(c_req["provider"], "zai")

        # Exempt repository (zdr_required=False) picks OpenRouter at small-hands rank.
        c_exempt = dbc.choose_best_candidate(
            rang=10, arbitration_preview=_arbitration_view(),
            offers_machine=_machine_offers(), now=NOW, zdr_required=False)
        self.assertEqual((c_exempt["provider"], c_exempt["outil"], c_exempt["modele"]),
                         ("openrouter", "opencode", FREE))

    def test_target_switch_respects_zdr(self):
        view = _arbitration_view(zai_5h=100.0, openrouter_day=5.0)
        self.assertIsNone(dbc.target_switch(
            tool_actuel="zcode", model_actuel="glm-5.3-flash",
            provider_exclu="zai", arbitration_preview=view,
            offers_machine=_machine_offers(), now=NOW, zdr_required=True))
        sw = dbc.target_switch(
            tool_actuel="zcode", model_actuel="glm-5.3-flash",
            provider_exclu="zai", arbitration_preview=view,
            offers_machine=_machine_offers(), now=NOW, zdr_required=False)
        self.assertIsNotNone(sw)
        self.assertEqual((sw["provider"], sw["outil"], sw["modele"]),
                         ("openrouter", "opencode", FREE))

    def test_forced_opencode_refused_on_zdr_repo_and_folder(self):
        offer = _offer("opencode")
        base = dict(actif=True, offer=offer, machine="workstation", outil="opencode",
                    role="helper", brief="check", thread_state="ouvert", brief_max=4000)

        # Repository requiring ZDR -> 422 zdr_required.
        with self.assertRaises(dl.Refusal) as ctx:
            dl.check_launch(**base, depot="client-app", choice_of_machine=EXEMPT_CHOICE)
        self.assertEqual(ctx.exception.statut, 422)
        self.assertEqual(ctx.exception.code, "zdr_required")
        self.assertIn("zero data retention", ctx.exception.why_text.lower())
        self.assertNotIn("exempt_roots", ctx.exception.why_text)

        # Repository without a declared path -> 422 zdr_required.
        with self.assertRaises(dl.Refusal) as ctx:
            dl.check_launch(**base, depot="legacy-no-path", choice_of_machine=EXEMPT_CHOICE)
        self.assertEqual((ctx.exception.statut, ctx.exception.code), (422, "zdr_required"))

        # Folder outside every declared repository -> 422 zdr_required.
        with self.assertRaises(dl.Refusal) as ctx:
            dl.check_launch(**base, depot="", dossier="/home/alice/projects/personal/scratch",
                            choice_of_machine=EXEMPT_CHOICE)
        self.assertEqual((ctx.exception.statut, ctx.exception.code), (422, "zdr_required"))
        self.assertIn("outside a declared repository", ctx.exception.why_text)

        # Empty choices (default) refuses even a personal repository.
        with self.assertRaises(dl.Refusal) as ctx:
            dl.check_launch(**base, depot="personal-app")
        self.assertEqual((ctx.exception.statut, ctx.exception.code), (422, "zdr_required"))

        # Exempt repository and subfolder inside it are allowed.
        cible, *_ = dl.check_launch(**base, depot="personal-app", choice_of_machine=EXEMPT_CHOICE)
        self.assertEqual(cible, "personal-app")
        cible_dir, *_ = dl.check_launch(
            **base, depot="", dossier=PERSONAL_PATH + "/src",
            choice_of_machine=EXEMPT_CHOICE)
        self.assertEqual(cible_dir, PERSONAL_PATH + "/src")

        # ZDR-compliant tools remain allowed on ZDR-requiring repositories without choices.
        cc_offer = _offer("claude-code")
        cible_cc, *_ = dl.check_launch(
            actif=True, offer=cc_offer, machine="workstation", outil="claude-code",
            depot="client-app", role="helper", brief="check",
            thread_state="ouvert", brief_max=4000)
        self.assertEqual(cible_cc, "client-app")


if __name__ == "__main__":
    unittest.main()
