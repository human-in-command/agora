"""The interface at the root (`/`, `/fils/118`), the API under `/api/…` (exact equivalent of
`/v2/…`, kept for connectors), screens as real paths. Pure tests: path routing
(`chemins.py`), the cookie, the route map read without a server, static files read from disk.
No database, no server.
"""

import json
import re
import unittest
from pathlib import Path

from starlette.responses import Response

from sentinel_agora.v2 import chemins, interface
from sentinel_agora.v2.routes import (admin, breadcrumbs, capabilities, availability, documents, enroll,
                                      stream, health, installation, messages, onboarding,
                                      people, attachments, machines, requests, wakeups, secrets,
                                      sessions, threads, ui, welcome)
from sentinel_agora.v2.routes.ui import static_files
from sentinel_agora.v2.compat import routes as v3  # noqa: E402

STATIC = Path(__file__).resolve().parents[2] / "sentinel_agora" / "v2" / "static"
ROUTEURS = (admin, breadcrumbs, capabilities, availability, documents, enroll, stream, health,
            installation, messages, onboarding, people, attachments, machines, requests,
            wakeups, secrets, sessions, threads, ui, welcome)


def _chemins(routes, prefixe=""):
    """Route paths, going down into included routers (recent FastAPI: `_IncludedRouter`, without
    `path`, carrying the inclusion prefix).
    """
    for r in routes:
        if hasattr(r, "path"):
            yield prefixe + r.path
        else:
            yield from _chemins(r.original_router.routes, prefixe + r.include_context.prefix)


def chemins_declares():
    return set(_chemins(r for m in ROUTEURS for r in m.router.routes))


class Aiguillage(unittest.TestCase):

    def test_api_est_v2(self):
        self.assertEqual(chemins.aiguiller("/api/threads"), ("reecrire", "/v2/threads"))
        self.assertEqual(chemins.aiguiller("/api"), ("reecrire", "/v2"))
        self.assertEqual(chemins.aiguiller("/api/ui/session"), ("reecrire", "/v2/ui/session"))
        self.assertEqual(chemins.aiguiller("/api/enroll/installation"),
                         ("reecrire", "/v2/enroll/installation"))

    def test_v2_et_le_reste_ne_bougent_pas(self):
        for p in ("/v2/threads", "/v2/enroll", "/v2/poste/actions", "/apix", "/", "/fils/118",
                  "/v2/ui/session", "/v2/ui/pour-toi", "/v2/ui/sw.js", "/v2/ui/version"):
            self.assertIsNone(chemins.aiguiller(p), p)

    def test_v2_ui_redirige_vers_la_racine(self):
        self.assertEqual(chemins.aiguiller("/v2/ui/"), ("rediriger", "/"))
        self.assertEqual(chemins.aiguiller("/v2/ui"), ("rediriger", "/"))
        self.assertEqual(chemins.aiguiller("/api/ui/"), ("rediriger", "/"))

    def test_anciens_statiques_redirigent_sous_static(self):
        self.assertEqual(chemins.aiguiller("/v2/ui/js/app.js"), ("rediriger", "/static/js/app.js"))
        self.assertEqual(chemins.aiguiller("/v2/ui/agora.css"), ("rediriger", "/static/agora.css"))
        self.assertEqual(chemins.aiguiller("/v2/ui/vendor/mermaid/mermaid.min.js"),
                         ("rediriger", "/static/vendor/mermaid/mermaid.min.js"))
        self.assertEqual(chemins.aiguiller("/v2/ui/manifest.webmanifest"),
                         ("rediriger", "/static/manifest.webmanifest"))

    def test_aucune_route_d_api_v2_ui_n_est_redirigee(self):
        # The screens / API collision: /v2/ui/pour-toi, /v2/ui/sessions, /v2/ui/postes… are JSON; only
        # /v2/ui[/] and the old static files redirect.
        api_ui = [r.old_path for r in v3.RULES if r.old_path.startswith("/v2/ui/")]
        self.assertGreater(len(api_ui), 40)
        for p in api_ui:
            if p == "/v2/ui/sw.js":
                continue  # the removal of the old service worker, served as is
            exemple = re.sub(r"\{[^}]+\}", "1", p)
            self.assertIsNone(chemins.aiguiller(exemple), p)

    def test_plus_aucune_route_declaree_sous_api(self):
        # `/api` only exists through rewriting: the only routes declared under it
        # are those of the new contract, `/api/v3`.
        self.assertFalse([p for p in chemins_declares()
                          if p.startswith("/api") and not p.startswith("/api/v3/")])


class CookieALaRacine(unittest.TestCase):
    CFG = type("C", (), dict(session_ttl_h=12, session_ttl_public_h=4, cookie_secure=False))

    def test_lan_path_racine(self):
        c = interface.cookie_for("http", public=False, cfg=self.CFG)
        self.assertEqual((c.nom, c.path), ("agora_interface", "/"))

    def test_poser_efface_l_ancien_path_v2(self):
        r = Response()
        interface.apply_cookie(r, interface.cookie_for("http", False, self.CFG), "x")
        lignes = [v.decode() for k, v in r.raw_headers if k == b"set-cookie"]
        self.assertTrue(any("agora_interface=x" in l and "Path=/;" in l for l in lignes), lignes)
        self.assertTrue(any("Path=/v2" in l and "Max-Age=0" in l for l in lignes), lignes)

    def test_effacer_couvre_les_deux_paths(self):
        r = Response()
        interface.clear_cookies(r)
        lignes = [v.decode() for k, v in r.raw_headers if k == b"set-cookie"]
        self.assertTrue(any(l.startswith("agora_interface=") and "Path=/v2" in l for l in lignes))
        self.assertTrue(any(l.startswith("agora_interface=") and "Path=/;" in l for l in lignes))
        self.assertTrue(any(l.startswith("__Host-agora_interface=") for l in lignes))


class Statiques(unittest.TestCase):

    def test_routes_statiques_sous_static_ou_sw_racine(self):
        servis = {r.path for r in static_files.router.routes}
        self.assertIn("/sw.js", servis)
        self.assertIn("/static/js/{nom}", servis)
        # Redirects of former screen addresses serve no file.
        hors = {r.path for r in static_files.router.routes
                if not r.path.startswith("/static/") and r.name != "redirect"}
        self.assertEqual(hors, {"/sw.js", "/api/v3/ui/sw.js", "/api/v3/ui/version", "/ui", "/ui/"})

    def test_page_et_pwa_sans_v2_ui(self):
        # Code only: comments tell the old address.
        for f in ("index.html", "pwa/sw.js", "pwa/enregistrer.js", "agora.css"):
            texte = (STATIC / f).read_text(encoding="utf-8")
            code = re.sub(r"<!--.*?-->|/\*.*?\*/|^\s*//.*$|  // .*$", "", texte, flags=re.S | re.M)
            self.assertNotIn("/v2/ui/", code, f)

    def test_manifeste_a_la_racine(self):
        m = json.loads((STATIC / "pwa" / "manifest.webmanifest").read_text(encoding="utf-8"))
        self.assertEqual((m["start_url"], m["scope"]), ("/", "/"))
        # The identity keeps its former value: an installed application stays the same one, the browser
        # updates its address.
        self.assertEqual(m["id"], "/v2/ui/")
        self.assertTrue(all(i["src"].startswith("/static/icons/") for i in m["icons"]))

    def test_le_front_appelle_api(self):
        # No code string `'/v2/…` nor navigation `#fils` in the modules.
        for p in (STATIC / "js").glob("*.js"):
            texte = p.read_text(encoding="utf-8")
            code = re.sub(r"/\*.*?\*/|^\s*//.*$", "", texte, flags=re.S | re.M)
            self.assertNotRegex(code, r"['\"`]/v2/", p.name)
            self.assertNotIn("location.hash =", code, p.name)


if __name__ == "__main__":
    unittest.main()
