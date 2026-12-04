"""The interface fallback does not cover the v1 routes (410 naming the v2 equivalent),
`/api/v2/…` is refused with an exact `what_to_do`, the 405 says what the method does not
(the token). Pure tests: no server, no database.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_chemins_552.py
"""

import re
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2 import chemins, errors  # noqa: E402

STATIC = Path(__file__).resolve().parents[2] / "sentinel_agora" / "v2" / "static"


def _vues_du_front():
    """The first screen segments that `app.js` declares (const VIEWS)."""
    src = (STATIC / "js" / "app.js").read_text(encoding="utf-8")
    bloc = re.search(r"const VIEWS = \{(.*?)\};", src, re.S).group(1)
    cles = re.findall(r"""(?:^|,)\s*(?:'([^']*)'|([A-Za-z_]\w*))\s*:""", bloc)
    return [a or b for a, b in cles]


class ClassementDesChemins(unittest.TestCase):
    def test_tous_les_ecrans_du_front_restent_des_ecrans(self):
        tetes = _vues_du_front()
        self.assertIn("threads", tetes)
        self.assertIn("network", tetes)
        for tete in tetes:
            with self.subTest(tete=tete):
                self.assertEqual(chemins.classer("/" + tete), "ecran")

    def test_ecrans_a_sous_chemins(self):
        # Former French addresses stay screens: they are redirected, or served by the fallback.
        for c in ("/", "/threads", "/threads/118", "/threads/118/files", "/document/134/124",
                  "/network", "/usage", "/sessions", "/sessions/alien", "/enrollments",
                  "/machines", "/machine-tokens", "/people", "/logins", "/fils/118",
                  "/reseau", "/pourtoi", "/inconnu-du-front"):
            with self.subTest(chemin=c):
                self.assertEqual(chemins.classer(c), "ecran")

    def test_aucune_tete_v1_ne_recouvre_un_ecran(self):
        for tete in _vues_du_front():
            self.assertNotIn(tete, chemins.V1_RETIREES)

    def test_v1_retire(self):
        for c in ("/health", "/conversations", "/conversations/12",
                  "/conversations/12/ack", "/conversations/12/messages",
                  "/onboarding", "/onboarding/claude", "/ack",
                  "/me/requests", "/pulse", "/inbox"):
            with self.subTest(chemin=c):
                self.assertEqual(chemins.classer(c), "v1")
                self.assertTrue(chemins.equivalent_v2(c))

    def test_api_et_reserves(self):
        for c in ("/api", "/api/threads", "/v2/threads", "/static/agora.css",
                  "/docs", "/openapi.json", "/sw.js"):
            with self.subTest(chemin=c):
                self.assertEqual(chemins.classer(c), "api")

    def test_pas_de_faux_ami_par_prefixe_de_texte(self):
        # `/healthy` is not `/health`; `/ackermann` is not `/ack`.
        self.assertEqual(chemins.classer("/healthy"), "ecran")
        self.assertEqual(chemins.classer("/ackermann"), "ecran")
        self.assertEqual(chemins.classer("/conversationsX"), "ecran")

    def test_equivalents_nomment_la_route_v2(self):
        self.assertIn("/api/health", chemins.equivalent_v2("/health"))
        self.assertIn("/api/threads", chemins.equivalent_v2("/conversations"))
        self.assertIn("/api/threads", chemins.equivalent_v2("/conversations/12/ack"))
        self.assertIn("/api/capabilities.md", chemins.equivalent_v2("/onboarding/claude"))
        self.assertIn("/api/threads", chemins.equivalent_v2("/ack"))
        self.assertIsNone(chemins.equivalent_v2("/fils/12"))


class RefusV1(unittest.TestCase):
    def test_corps_410(self):
        corps = chemins.refus_v1("GET", "/health")
        self.assertEqual(corps["error"], "agora_v1_retiree")
        self.assertIn("GET /health", corps["why"])
        self.assertIn("v1", corps["why"])
        self.assertIn("/api/health", corps["what_to_do"])
        self.assertEqual(set(corps) & {"error", "why", "what_to_do"},
                         {"error", "why", "what_to_do"})


class PrefixeDouble(unittest.TestCase):
    def test_detecte_les_prefixes_cumules(self):
        self.assertEqual(chemins.prefixe_double("/v2/v2/openapi.json"), "/openapi.json")
        self.assertEqual(chemins.prefixe_double("/v2/api/threads"), "/threads")
        self.assertEqual(chemins.prefixe_double("/v2/v2/v2/threads/1"), "/threads/1")
        self.assertEqual(chemins.prefixe_double("/v2/v2"), "")

    def test_ne_touche_pas_aux_chemins_normaux(self):
        for c in ("/v2/threads", "/v2/openapi.json", "/v2/apiary", "/v2/v2x", "/v2",
                  "/fils/1"):
            with self.subTest(chemin=c):
                self.assertIsNone(chemins.prefixe_double(c))

    def test_aiguillage_ne_change_pas(self):
        # /api/v2/X is rewritten as /v2/v2/X, which the 404 recognizes.
        self.assertEqual(chemins.aiguiller("/api/v2/openapi.json"),
                         ("reecrire", "/v2/v2/openapi.json"))

    def test_corps_404_nomme_le_bon_chemin(self):
        corps = errors.corps_404("GET", "/v2/v2/openapi.json")
        self.assertEqual(corps["error"], "inconnu")
        self.assertEqual(corps["what_to_do"],
                         "A single prefix: /api/openapi.json or /v2/openapi.json.")

    def test_corps_404_ordinaire_inchange(self):
        corps = errors.corps_404("GET", "/v2/zzz")
        self.assertIn("Check the path", corps["what_to_do"])
        self.assertEqual(corps["id"], "/v2/zzz")


class Refus405(unittest.TestCase):
    def test_sans_jeton_le_dit(self):
        corps = errors.corps_405("GET", "/v2/sessions", "POST", avec_jeton=False)
        self.assertEqual(corps["error"], "methode_non_permise")
        self.assertIn("POST", corps["what_to_do"])
        self.assertIn("X-Agora-Token", corps["what_to_do"])
        self.assertIn("sans_jeton", corps["what_to_do"])

    def test_avec_jeton_pas_de_rappel(self):
        corps = errors.corps_405("GET", "/v2/sessions", "POST", avec_jeton=True)
        self.assertNotIn("X-Agora-Token", corps["what_to_do"])
        self.assertIn("POST", corps["what_to_do"])

    def test_sans_allow(self):
        corps = errors.corps_405("PUT", "/v2/x", None, avec_jeton=True)
        self.assertIn("openapi.json", corps["what_to_do"])


if __name__ == "__main__":
    unittest.main()
