"""Pure unit regression tests for pre-launch invariants.

No database, no FastAPI app startup, no subprocesses, no sleeps.
"""

import re
import unittest
from pathlib import Path

from sentinel_agora.v2 import errors
from sentinel_agora.v2.compat import names, routes as compat_routes

ROOT = Path(__file__).resolve().parents[2]


class RefusalCodesEnglishTests(unittest.TestCase):
    def test_known_french_refusal_codes_translate_to_english(self):
        expected = {
            "inconnu": "not_found",
            "methode_non_permise": "method_not_allowed",
            "champ_invalide": "invalid_field",
            "session_inconnue": "unknown_session",
            "raisonnement_non_permis": "reasoning_not_allowed",
            "erreur_http": "http_error",
            "erreur_interne": "internal_error",
        }
        for old, new in expected.items():
            self.assertEqual(names.new_name("refusal_codes", old), new)

    def test_no_french_refusal_code_left_in_unchanged(self):
        unchanged = names.load()["refusal_codes"]["unchanged"]
        french_markers = re.compile(
            r"(?:^|_)(?:inconnu|inconnue|invalide|methode|permis|permise|"
            r"champ|erreur|interne|jeton|fil|piece|poste|demande|relais|"
            r"reveil|deja|sans|pas|trop|aucun|ferme|ouvert|raisonnement)(?:$|_)"
        )
        offenders = [code for code in unchanged if french_markers.search(code)]
        self.assertEqual(offenders, [], f"French refusal codes left in unchanged: {offenders}")

    def test_refusal_as_served_translates_http_errors_on_v3_only(self):
        cases = [
            ("GET", "/api/v3/does-not-exist", errors.corps_404("GET", "/api/v3/does-not-exist"), "not_found"),
            ("POST", "/api/v3/health", errors.corps_405("POST", "/api/v3/health", "GET", False), "method_not_allowed"),
            ("GET", "/api/v3/health", {"error": "erreur_http", "why": "w", "what_to_do": "t"}, "http_error"),
            ("GET", "/api/v3/health", {"error": "erreur_interne", "why": "w", "what_to_do": "t"}, "internal_error"),
        ]
        for method, path, body, want in cases:
            served = compat_routes.refusal_as_served({"method": method, "path": path}, body)
            self.assertEqual(served["error"], want, f"{method} {path}: {served}")

        v2_404 = errors.corps_404("GET", "/v2/does-not-exist")
        self.assertEqual(
            compat_routes.refusal_as_served({"method": "GET", "path": "/v2/does-not-exist"}, v2_404)["error"],
            "inconnu",
        )
        v2_405 = errors.corps_405("POST", "/v2/health", "GET", False)
        self.assertEqual(
            compat_routes.refusal_as_served({"method": "POST", "path": "/v2/health"}, v2_405)["error"],
            "methode_non_permise",
        )

    def test_error_handlers_route_http_and_unexpected_through_refusal_as_served(self):
        src = (ROOT / "sentinel_agora" / "v2" / "errors.py").read_text(encoding="utf-8")
        self.assertGreaterEqual(
            src.count("compat_routes.refusal_as_served("),
            6,
            "All exception handlers (AgoraError, validation, 404, 405, http, unexpected) must use refusal_as_served",
        )


class ReleaseAndDeployTests(unittest.TestCase):
    def test_docker_entrypoint_strips_leading_v_from_version(self):
        text = (ROOT / "docker-entrypoint.sh").read_text(encoding="utf-8")
        self.assertIn('VER="${VER#v}"', text)

    def test_release_workflow_sanitizes_version_and_smoke_tests_container(self):
        text = (ROOT / ".github" / "workflows" / "release.yml").read_text(encoding="utf-8")
        self.assertNotIn("AGORA_VERSION=${{ github.ref_name }}", text)
        self.assertIn("Verify container boots healthy", text)

    def test_compose_prod_uses_quay_minio(self):
        text = (ROOT / "docker-compose.prod.yml").read_text(encoding="utf-8")
        self.assertIn("quay.io/minio/minio", text)
        self.assertIsNone(re.search(r"image:\s+minio/minio", text))


class UiAndSiteRegressionTests(unittest.TestCase):
    def test_setup_form_width_prevents_placeholder_truncation(self):
        css = (ROOT / "sentinel_agora" / "v2" / "static" / "agora.css").read_text(encoding="utf-8")
        match = re.search(r"#setup-form\.lock-box\s*\{[^}]*max-width:\s*(\d+)px", css)
        self.assertIsNotNone(match, "#setup-form.lock-box must declare max-width in px")
        self.assertGreaterEqual(int(match.group(1)), 400)

    def test_site_404_links_back_home(self):
        page = ROOT / "site" / "404.html"
        if not page.exists():
            self.skipTest("site/404.html not present in repository")
        html = page.read_text(encoding="utf-8")
        self.assertRegex(html, r'href=["\'](?:\./|/|index\.html|https?://[^"\']+)["\']')

    def test_network_scene_uses_palette_editorial_without_undefined_theme_helpers(self):
        js = (ROOT / "sentinel_agora" / "v2" / "static" / "js" / "network-scene.js").read_text(encoding="utf-8")
        self.assertNotIn("isEditorialTheme", js)
        self.assertNotIn("isLightTheme", js)
        self.assertIn("paletteScene().editorial", js)


class LaunchPolishV015Tests(unittest.TestCase):
    def test_token_file_hint_uses_english_token_path(self):
        from sentinel_agora.v2 import auth
        self.assertEqual(auth.TOKEN_FILE_HINT, "~/.agora/token")

    def test_error_and_welcome_hints_do_not_recommend_v2_prefix(self):
        c404 = errors.corps_404("GET", "/api/v3/nope")
        self.assertNotIn("/v2", c404["what_to_do"])
        c405 = errors.corps_405("POST", "/api/v3/health", None, False)
        self.assertNotIn("/v2", c405["what_to_do"])
        self.assertIn("~/.agora/token", c405["what_to_do"])

    def test_agora_publier_startup_logs_are_english(self):
        src = (ROOT / "tools" / "agora-publier").read_text(encoding="utf-8")
        self.assertNotIn("version courante :", src)
        self.assertNotIn("publie :", src)
        self.assertIn("current version:", src)
        self.assertIn("published:", src)

    def test_enroll_checks_account_existence_before_issuing_device_code(self):
        from sentinel_agora.v2.db import Database, people as people_db
        src = (ROOT / "sentinel_agora" / "v2" / "services" / "machines.py").read_text(encoding="utf-8")
        self.assertTrue(hasattr(Database, "fetchone"))
        self.assertTrue(hasattr(people_db, "account_exists"))
        self.assertIn("people_db.account_exists", src)
        self.assertNotIn("db.read(", src)
        self.assertNotIn("db.fetchone(", src)
        self.assertIn("compte_inconnu", src)


if __name__ == "__main__":
    unittest.main()
