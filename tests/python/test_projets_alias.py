"""The directory of projects answers under its current addresses (`/api/v3/projects…`,
`/api/v3/ui/projects…`) and under its former ones (`/api/v3/repositories…`): the same
handler, the same methods, the former ones kept out of the published spec. The sentences an
agent reads cite the current command and addresses. The screen itself lives at `/projects`
and its former addresses lead there. Pure: route tables, domain functions and the sources of
the front end; no server, no database.

    .venv/bin/python -m unittest discover -s tests/python -p test_projets_alias.py
"""

import re
import sys
import unittest
from datetime import datetime, timezone
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.compat import routes as compat  # noqa: E402
from sentinel_agora.v2.domain import repositories as dom  # noqa: E402
from sentinel_agora.v2.routes import machines as rm  # noqa: E402
from sentinel_agora.v2.routes import repositories as rr  # noqa: E402
from sentinel_agora.v2.routes.ui import static_files as sf  # noqa: E402

STATIC = Path(__file__).resolve().parents[2] / "sentinel_agora" / "v2" / "static"
CURRENT = ("/api/v3/projects", "/api/v3/ui/projects")
FORMER = ("/api/v3/repositories", "/api/v3/ui/repositories")


def _under(path, prefixes):
    return any(path == p or path.startswith(p + "/") for p in prefixes)


def _routes(router, prefixes):
    """`{path: (methods, endpoint)}` of the routes of `router` under `prefixes`, in order."""
    return {r.path: (frozenset(r.methods), r.endpoint) for r in router.routes
            if _under(r.path, prefixes)}


class AdressesDuRepertoire(unittest.TestCase):

    ATTENDUES = (
        "/api/v3/projects", "/api/v3/projects/who-handles", "/api/v3/projects/by-name",
        "/api/v3/projects/summary", "/api/v3/projects/drifts",
        "/api/v3/projects/same",
        "/api/v3/projects/{repo_id}", "/api/v3/projects/{repo_id}/sheet",
        "/api/v3/projects/{repo_id}/sheet/check", "/api/v3/projects/{repo_id}/verify",
        "/api/v3/projects/{repo_id}/dispute", "/api/v3/projects/{repo_id}/unmerge",
        "/api/v3/projects/{repo_id}/presences/{machine}",
        "/api/v3/projects/{repo_id}/presences/{machine}/measured",
        "/api/v3/projects/{repo_id}/versions",
        "/api/v3/projects/{repo_id}/versions/{version}",
        "/api/v3/ui/projects", "/api/v3/ui/projects/same",
        "/api/v3/ui/projects/alerts/{alert_id}/resolve",
        "/api/v3/ui/projects/{repo_id}", "/api/v3/ui/projects/{repo_id}/sheet",
        "/api/v3/ui/projects/{repo_id}/sheet/check",
        "/api/v3/ui/projects/{repo_id}/sheet/{version}/restore",
        "/api/v3/ui/projects/{repo_id}/verify",
        "/api/v3/ui/projects/{repo_id}/dispute", "/api/v3/ui/projects/{repo_id}/unmerge",
        "/api/v3/ui/projects/{repo_id}/keys", "/api/v3/ui/projects/{repo_id}/presences/{machine}",
        "/api/v3/ui/projects/{repo_id}/mandate",
    )

    def test_chaque_adresse_actuelle_a_son_ancienne(self):
        actuelles = _routes(rr.router, CURRENT)
        self.assertEqual(set(actuelles), set(self.ATTENDUES))
        for chemin in actuelles:
            ancienne = rr.former_address(chemin)
            self.assertIsNotNone(ancienne, chemin)
            self.assertTrue(_under(ancienne, FORMER))
            self.assertEqual(rr.former_address(ancienne), None)

    def test_meme_traitement_sous_les_deux_noms(self):
        routes = _routes(rr.router, CURRENT + FORMER)
        for chemin, (methodes, traitement) in routes.items():
            if not _under(chemin, CURRENT):
                continue
            with self.subTest(chemin=chemin):
                ancienne = routes.get(rr.former_address(chemin))
                self.assertIsNotNone(ancienne)
                self.assertEqual(ancienne, (methodes, traitement))

    def test_aucune_ancienne_sans_jumelle_actuelle(self):
        routes = _routes(rr.router, CURRENT + FORMER)
        anciennes = {p for p in routes if _under(p, FORMER)}
        jumelles = {rr.former_address(p) for p in routes if _under(p, CURRENT)}
        self.assertEqual(anciennes, jumelles)

    def test_les_anciennes_restent_hors_specification_publiee(self):
        for r in rr.router.routes:
            if not _under(r.path, CURRENT + FORMER):
                continue
            with self.subTest(chemin=r.path):
                self.assertEqual(r.include_in_schema, _under(r.path, CURRENT))

    def test_les_chemins_litteraux_avant_les_parametres(self):
        chemins = [r.path for r in rr.router.routes]
        for litteral, parametre in (("/api/v3/projects/who-handles", "/api/v3/projects/{repo_id}"),
                                   ("/api/v3/projects/by-name", "/api/v3/projects/{repo_id}"),
                                   ("/api/v3/projects/summary", "/api/v3/projects/{repo_id}"),
                                   ("/api/v3/projects/drifts", "/api/v3/projects/{repo_id}"),
                                   ("/api/v3/repositories/who-handles", "/api/v3/repositories/{repo_id}"),
                                   ("/api/v3/repositories/by-name", "/api/v3/repositories/{repo_id}"),
                                   ("/api/v3/repositories/summary", "/api/v3/repositories/{repo_id}"),
                                   ("/api/v3/repositories/drifts", "/api/v3/repositories/{repo_id}")):
            with self.subTest(litteral=litteral):
                self.assertLess(chemins.index(litteral), chemins.index(parametre))

    def test_les_autres_familles_de_routes_sont_indemnes(self):
        # The forge aliases and the session question never carried the name.
        chemins = [r.path for r in rr.router.routes]
        self.assertIn("/api/v3/forge-aliases", chemins)
        self.assertIn("/api/v3/ui/forge-aliases", chemins)
        self.assertIn("/api/v3/sessions/{session_id}/repository-end-check", chemins)
        # Each declared once per method: no former address to keep answering.
        for methode, chemin in (("GET", "/api/v3/forge-aliases"), ("GET", "/api/v3/ui/forge-aliases"),
                                ("POST", "/api/v3/ui/forge-aliases")):
            fois = sum(1 for r in rr.router.routes if r.path == chemin and methode in r.methods)
            self.assertEqual(fois, 1, (methode, chemin))

    def test_la_adresse_hors_repertoire_n_a_pas_d_ancienne(self):
        self.assertIsNone(rr.former_address("/api/v3/forge-aliases"))
        self.assertIsNone(rr.former_address("/api/v3/projects-other"))
        self.assertIsNone(rr.former_address("/api/v3/ui/machines/projects/dismiss"))


class IgnorerUnProjetPropose(unittest.TestCase):

    def test_l_ancienne_adresse_reste_servie(self):
        routes = _routes(rm.router, ("/api/v3/ui/machines/projects/dismiss",
                                     "/api/v3/ui/machines/repositories/dismiss"))
        self.assertEqual(routes.get(rm.DISMISS), routes.get(rm.FORMER_DISMISS))
        self.assertEqual(routes[rm.DISMISS][0], frozenset({"POST"}))

    def test_la_regle_de_l_ancien_dialecte_vise_l_adresse_actuelle(self):
        regles = {(r.method, r.old_path): r.new_path for r in compat.registry().rules()}
        self.assertEqual(regles.get(("POST", "/v2/ui/postes/depots/ignorer")),
                         "/api/v3/ui/machines/projects/dismiss")


class PhrasesAdressee_aux_agents(unittest.TestCase):

    def test_le_bloc_d_accueil_nomme_la_commande_actuelle(self):
        now = datetime(2026, 11, 29, 12, 0, tzinfo=timezone.utc)
        sans_fiche = {"id": 8, "display_name": "perso/new", "status": "active", "current_version": 0}
        texte = dom.welcome_repository_block(sans_fiche, is_liaison=False, 
                                             now_dt=now)["question"]["text"]
        self.assertIn("agora projects describe perso/new", texte)
        self.assertNotIn("agora repos ", texte)

    def test_sans_acces_aux_commandes_l_adresse_actuelle(self):
        now = datetime(2026, 11, 29, 12, 0, tzinfo=timezone.utc)
        sans_fiche = {"id": 8, "display_name": "perso/new", "status": "active", "current_version": 0}
        texte = dom.welcome_repository_block(sans_fiche, is_liaison=False, 
                                             now_dt=now, command_access=False)["question"]["text"]
        self.assertIn("PUT /api/v3/projects/8/sheet", texte)
        self.assertNotIn("/api/v3/repositories/", texte)

    def test_la_question_de_fin_de_session_nomme_la_commande_actuelle(self):
        decision = dom.end_of_session_decision(is_liaison=False, merged_on_main=True,
                                               already_asked=False, already_updated_in_session=False,
                                               repo_view={"id": 3, "display_name": "perso/alpha",
                                                          "status": "active", "current_version": 0})
        self.assertIn("agora projects describe perso/alpha", decision["question"])

    def test_le_refus_neutre_nomme_l_adresse_actuelle(self):
        refus = dom.neutral_not_found("perso/alpha")
        self.assertEqual(refus.body["why"], "No project `perso/alpha`.")
        self.assertIn("GET /api/v3/projects (`agora projects`)", refus.body["what_to_do"])


def _table(src, name):
    """The `{key: value}` constant `name` of a front module, keys and values as written."""
    bloc = re.search("const " + name + r" = \{(.*?)\};", src, re.S).group(1)
    morceau = r"\s*(?:'([^']*)'|([A-Za-z_]\w*))\s*"
    paires = re.findall(r"(?:^|,)" + morceau + r":" + morceau, bloc)
    return {(a or b): (c or d) for a, b, c, d in paires}


class AdressesDesEcrans(unittest.TestCase):

    def test_les_anciennes_adresses_de_projets_redirigent(self):
        self.assertEqual(sf._FORMER_SCREENS["depots"], "projects")
        self.assertEqual(sf._FORMER_SCREENS["repositories"], "projects")
        self.assertNotIn("projects", sf._FORMER_SCREENS)

    def test_le_front_et_le_serveur_partagent_la_meme_table(self):
        # The front end rewrites what never reaches the server: a link written in an
        # old message, a navigation answered by the service worker.
        src = (STATIC / "js" / "paths-pure.js").read_text(encoding="utf-8")
        self.assertEqual(_table(src, "FORMER_HEADS"), sf._FORMER_SCREENS)

    def test_le_front_ouvre_projets_a_son_adresse_actuelle(self):
        src = (STATIC / "js" / "app.js").read_text(encoding="utf-8")
        vues = _table(src, "VIEWS")
        chemins = _table(src, "PATH_OF")
        self.assertEqual(vues.get("projects"), "depots")
        self.assertEqual(chemins.get("depots"), "projects")
        self.assertNotIn("repositories", vues)

    def test_abonnements_a_son_onglet_et_son_adresse(self):
        # The tool accounts and their plans left the Machines screen for their own.
        page = (STATIC / "index.html").read_text(encoding="utf-8")
        self.assertIn('data-view="abonnements">Abonnements</button>', page)
        self.assertIn('id="view-abonnements"', page)
        self.assertNotIn('id="view-enroll"', page)
        self.assertNotIn('id="view-machines"', page)
        self.assertIn('id="view-jeton"', page)
        src = (STATIC / "js" / "app.js").read_text(encoding="utf-8")
        self.assertEqual(_table(src, "VIEWS").get("subscriptions"), "abonnements")
        self.assertEqual(_table(src, "PATH_OF").get("abonnements"), "subscriptions")
        self.assertEqual(_table(src, "VIEWS").get("admin-token"), "jeton")
        for ancienne in ("enrollments", "machine-tokens"):
            self.assertNotIn(ancienne, _table(src, "VIEWS"))
        for fichier in ("machines.js", "admin.js", "subscriptions.js"):
            self.assertIn(fichier, sf.MODULES)

    def test_l_onglet_dit_projets(self):
        page = (STATIC / "index.html").read_text(encoding="utf-8")
        self.assertIn('data-view="depots">Projets</button>', page)
        self.assertNotIn(">Dépôts<", page)
        texte = (STATIC / "js" / "i18n-pure.js").read_text(encoding="utf-8")
        for langue in ("Projets", "Projects"):
            self.assertIn(f"'nav.depots': '{langue}',", texte)
            self.assertIn(f"'repos.title': '{langue}',", texte)
            self.assertIn(f"'machines.repos': '{langue}',", texte)


if __name__ == "__main__":
    unittest.main()
