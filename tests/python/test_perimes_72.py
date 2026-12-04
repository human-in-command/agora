"""What is outdated on the machine is reported.

The connector finds the skills and guides that describe the old Agora (a machine's
`sentinel-agora`; another's `regles.md`) and declares them with each installation (`perimes` of
`PUT /v2/poste/installations`). The server:

- accepts them on the route layer (`PerimeIn`, extra=forbid: forgotten, the whole declaration
  fell with a 422, as in an earlier incident);
- keeps them in the installation's `capacites` JSON, like `modeles` (no column, no migration);
- shows them in the session's sheet (its skills, and the guides of ITS repository or its
  parents, not those of other repositories), three at most then « +N autres : agora etat ».

An in-memory database, no server: the services are called directly.

    ~/projects/perso/agora/.venv/bin/python -m unittest discover -s tests/python -p test_perimes_72.py
"""

import json
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from pydantic import ValidationError  # noqa: E402

from sentinel_agora.v2.domain import stale as dp  # noqa: E402
from sentinel_agora.v2.presentation import welcome_sheet  # noqa: E402
from sentinel_agora.v2.routes import machines  # noqa: E402
from machine_bodies import host_body, installation  # noqa: E402

HOME = "/home/alice"
AGORA = f"{HOME}/projects/perso/agora"
MEDIA = f"{HOME}/projects/perso/media-server"
GOLDEN = Path(__file__).resolve().parents[2] / "connector/internal/connector/testdata/installations-383.json"

# The EXACT shape the connector declares (`vuePerimes`, Go connector).
SKILL = {"genre": "skill", "chemin": f"{HOME}/.claude/skills/sentinel-agora/SKILL.md",
         "depot": None, "lignes": [7, 8], "motifs": ["agora-hook", ".config/agora/token"]}
REGLES = {"genre": "guide", "chemin": f"{MEDIA}/AGENT_GUIDES/regles.md", "depot": MEDIA,
          "lignes": [849, 851, 860, 865],
          "motifs": ["agora-watch", "/presence?agent=", "AGORA_AUTHOR"]}
LOBBY = {"genre": "guide", "chemin": f"{HOME}/projects/AGENTS.md", "depot": MEDIA,
         "lignes": [12], "motifs": ["X-Agora-Agent"]}


def _corps(perimes, outil="claude-code"):
    return {"outil": outil, "version": "2.1.280", "etat": "confirme", "presentes": {},
            "absentes": {}, "permission": "bypassPermissions", "modeles": [],
            "depots": [{"nom": "agora", "chemin": AGORA, "source": "racine", "a_approuver": False},
                       {"nom": "media-server", "chemin": MEDIA, "source": "racine",
                        "a_approuver": False}],
            "perimes": perimes}


class Route(unittest.TestCase):
    """`perimes` in `InstallationIn` (extra=forbid)."""

    def test_le_corps_du_connecteur_passe(self):
        it = installation(_corps([SKILL, REGLES, LOBBY]))
        self.assertEqual([p.kind for p in it.stale], ["skill", "guide", "guide"])
        self.assertEqual(it.stale[1].lines, [849, 851, 860, 865])
        self.assertIsNone(it.stale[0].repository)

    def test_le_golden_go_passe(self):
        """The body `CorpsDeclaration` serializes (golden of the Go test) carries `perimes`; the whole
        machine goes through the route.
        """
        corps = json.loads(GOLDEN.read_text())
        self.assertTrue(all("perimes" in i for i in corps["installations"]))
        machines.HostIn(**host_body(corps))

    def test_sans_perimes_toujours_acceptee(self):
        corps = {k: v for k, v in _corps([]).items() if k != "perimes"}
        self.assertEqual(installation(corps).stale, [])

    def test_refus(self):
        for nom, p in {"champ intrus": {**SKILL, "contenu": "…"},
                       "genre inconnu": {**SKILL, "genre": "readme"},
                       "chemin vide": {**SKILL, "chemin": ""},
                       "ligne nulle": {**REGLES, "lignes": [0]},
                       "ligne texte": {**REGLES, "lignes": ["849"]},
                       "11 lignes": {**REGLES, "lignes": list(range(1, 12))}}.items():
            with self.assertRaises(ValidationError, msg=nom):
                installation(_corps([p]))
        with self.assertRaises(ValidationError, msg="51 fichiers"):
            installation(_corps([{**SKILL, "chemin": f"/x/{i}"} for i in range(51)]))


class Declares(unittest.TestCase):
    def test_normalises(self):
        brut = [SKILL, SKILL, {"genre": "x", "chemin": "/a"}, "texte",
                {**REGLES, "lignes": [3, True, -1, 4], "motifs": ["a", "", 3]}]
        self.assertEqual(dp.declarations(brut), [
            SKILL, {**REGLES, "lignes": [3, 4], "motifs": ["a"]}])
        self.assertEqual(dp.declarations(None), [])

    def test_pour_session(self):
        tous = [SKILL, REGLES, LOBBY]
        chemins = lambda d: [p["chemin"] for p in dp.for_session(tous, d)]  # noqa: E731
        self.assertEqual(chemins(MEDIA), [SKILL["chemin"], REGLES["chemin"], LOBBY["chemin"]])
        self.assertEqual(chemins(MEDIA + "/src"), chemins(MEDIA))
        # Another repository under ~/projects: the lobby (its parent), not regles.md.
        self.assertEqual(chemins(AGORA), [SKILL["chemin"], LOBBY["chemin"]])
        # media-server-bis is not under media-server.
        self.assertNotIn(REGLES["chemin"], chemins(MEDIA + "-bis"))
        # Without a known folder: the skills only.
        self.assertEqual(chemins(None), [SKILL["chemin"]])
        # A Windows machine.
        win = {"genre": "guide", "chemin": "C:\\Users\\l\\x\\AGENTS.md", "depot": "C:\\Users\\l\\x",
               "lignes": [1], "motifs": ["agora-hook"]}
        self.assertEqual(len(dp.for_session([win], "C:\\Users\\l\\x\\sous")), 1)


# -- the database ----------------------------------------------------------------------------


class Rendu(unittest.TestCase):
    def test_au_dela_de_trois(self):
        perimes = [{**REGLES, "chemin": f"{MEDIA}/{i}.md"} for i in range(5)]
        lignes = welcome_sheet._stale(perimes)
        self.assertEqual(len(lignes), 5)
        self.assertEqual(lignes[-1], "  - +2 others: agora etat")
        self.assertEqual(welcome_sheet._stale(perimes[:4])[-1], "  - +1 other: agora etat")
        self.assertEqual(welcome_sheet._stale([]), [])

    def test_160_caracteres_au_plus(self):
        for p in (REGLES, SKILL, {**REGLES, "chemin": "/home/l/" + "x" * 300 + "/AGENTS.md"},
                  {**REGLES, "motifs": [m * 3 for m in REGLES["motifs"]] * 3}):
            ligne = welcome_sheet.stale_line(p)
            self.assertLessEqual(len(ligne), welcome_sheet.STALE_LINE_MAX, ligne)
            self.assertTrue(ligne.endswith("; the sheet is authoritative."), ligne)
        self.assertEqual(welcome_sheet.stale_line(SKILL),
                         "  - ~/.claude/skills/sentinel-agora/SKILL.md l. 7-8: old Agora "
                         "(agora-hook, .config/agora/token); the sheet is authoritative.")
        self.assertIn("a skill of the old Agora",
                      welcome_sheet.stale_line({**SKILL, "lignes": [], "motifs": []}))


if __name__ == "__main__":
    unittest.main()
