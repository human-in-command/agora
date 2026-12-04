"""What a session's tool tells it differently from Agora.

Each tool's adapter, in the connector, declares the general instructions of its tool that
contradict Agora (`contrat.EcartsOutil`); the connector sets them on each installation
(`ecarts` of `PUT /v2/poste/installations`). The server:

- accepts them on the route layer (`EcartIn`, extra=forbid: forgotten, the whole declaration
  fell with a 422, as in an earlier incident): 10 at most, 300 characters at most per field;
- keeps them in the `capacites` JSON of the installation, like `perimes` (no column, no
  migration);
- shows them in the sheet of a session of that tool, right after « Qui commande »:
  `toujours`, and `lancee` for a spawned session or a successor.

An in-memory database, no server: the services are called directly.

    ~/projects/perso/agora/.venv/bin/python -m unittest discover -s tests/python -p test_ecarts_73.py
"""

import json
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from pydantic import ValidationError  # noqa: E402

from sentinel_agora.v2.domain import gaps as de  # noqa: E402
from sentinel_agora.v2.presentation import welcome_sheet  # noqa: E402
from sentinel_agora.v2.routes import machines  # noqa: E402
import test_fiche_legere as legere  # noqa: E402
from machine_bodies import host_body, installation  # noqa: E402

GOLDEN = Path(__file__).resolve().parents[2] / "connector/internal/connector/testdata/installations-383.json"
# The EXACT deviations the connector declares (Go adapters, golden of the test
# `TestCorpsInstallationExact`).
DU_GOLDEN = {i["outil"]: i["ecarts"] for i in json.loads(GOLDEN.read_text())["installations"]}
CLAUDE = DU_GOLDEN["claude-code"]
LANCEE = {"genre": "lancee", "action": 1071, "signataire": "agora-claude@sentinel",
          "fil": {"id": 482, "subject": "TK-73 · accueil lot 4", "participant": True}}


def _corps(ecarts, outil="claude-code"):
    c = {"outil": outil, "version": "2.1.280", "etat": "confirme", "presentes": {},
         "absentes": {}, "permission": "bypassPermissions", "modeles": [], "depots": [],
         "perimes": []}
    if ecarts is not None:
        c["ecarts"] = ecarts
    return c


def _ligne(e) -> str:
    return f"  - {e['consigne']} → {e['lecture']}"


class Route(unittest.TestCase):
    """`ecarts` in `InstallationIn` (extra=forbid)."""

    def test_le_corps_du_connecteur_passe(self):
        it = installation(_corps(CLAUDE))
        self.assertEqual([e.when for e in it.gaps], ["launched", "always"])

    def test_le_golden_go_passe(self):
        corps = json.loads(GOLDEN.read_text())
        self.assertTrue(all("ecarts" in i for i in corps["installations"]))
        machines.HostIn(**host_body(corps))

    def test_sans_ecarts_toujours_acceptee(self):
        """A connector from before this version sends nothing: the declaration goes through."""
        self.assertEqual(installation(_corps(None)).gaps, [])

    def test_refus(self):
        e = CLAUDE[0]
        for nom, x in {"champ intrus": {**e, "outil": "claude-code"},
                       "quand inconnu": {**e, "quand": "parfois"},
                       "consigne vide": {**e, "consigne": ""},
                       "lecture absente": {k: v for k, v in e.items() if k != "lecture"},
                       "301 caracteres": {**e, "lecture": "x" * 301}}.items():
            with self.assertRaises(ValidationError, msg=nom):
                installation(_corps([x]))
        installation(_corps([{**e, "consigne": "x" * 300}]))
        installation(_corps([e] * 10))
        with self.assertRaises(ValidationError, msg="11 ecarts"):
            installation(_corps([e] * 11))


class Declares(unittest.TestCase):
    def test_normalises(self):
        brut = [CLAUDE[0], {"quand": "x", "consigne": "a", "lecture": "b"}, "texte",
                {"quand": "toujours", "consigne": " ", "lecture": "b"},
                {**CLAUDE[1], "en_trop": 1}]
        self.assertEqual(de.declarations(brut), [CLAUDE[0], CLAUDE[1]])
        self.assertEqual(de.declarations(None), [])
        self.assertEqual(len(de.declarations([CLAUDE[1]] * 12)), de.GAPS_MAX)

    def test_pour_session(self):
        quand = lambda g: [e["quand"] for e in de.for_session(CLAUDE, g)]  # noqa: E731
        self.assertEqual(quand("lancee"), ["lancee", "toujours"])
        self.assertEqual(quand("releve"), ["lancee", "toujours"])
        for genre in ("main", "reprise", None):
            self.assertEqual(quand(genre), ["toujours"], genre)


# -- the database ----------------------------------------------------------------------------


class Budget(unittest.TestCase):
    """Deviations are never tightened; it is the lists that give way."""

    def _lancee(self, donnees, court=False):
        d = donnees()
        d["session"]["role"] = "Accueil lot 4"
        d["naissance"] = {**LANCEE, "fil": {"id": 479, "subject": legere.SUBJECT_MAX,
                                            "participant": True}}
        d["ecarts"] = {"outil": "claude-code", "items": de.for_session(CLAUDE, "lancee")}
        return d

    def test_typique_lancee_sans_resserrement(self):
        """The typical sheet of a spawned Claude Code session, its two deviations included, fits in the
        budget: nothing is tightened there.
        """
        texte = welcome_sheet.text(self._lancee(legere.donnees_typiques), acces="commande")
        self.assertLessEqual(len(texte), welcome_sheet.WELCOME_SHEET_MAX, len(texte))
        self.assertIn(_ligne(CLAUDE[0]), texte)

    def test_maximale_lancee_sous_le_plafond(self):
        """The biggest plausible sheet of a spawned session: that of `donnees_maximales`, without a
        stated presence or suspended push (a session being born has neither).
        """
        def maximale():
            d = legere.donnees_maximales()
            d["session"].update(presence=None, presence_note=None, push_paused_at=None)
            return d
        for court in (False, True):
            texte = welcome_sheet.text(self._lancee(maximale), court=court, acces="commande")
            self.assertLessEqual(len(texte), legere.CAP, (court, len(texte)))
            for e in CLAUDE:
                self.assertIn(_ligne(e), texte)


if __name__ == "__main__":
    unittest.main()
