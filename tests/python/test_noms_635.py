"""Names. A "document" is a single file; a "review deck" (`assemblage`) is what used to be called
a "working document" (blocks, to read or to decide). Only the words that are read change: help,
outputs, system and Ariane lines, refusals, LEXIQUE. The `/travail/…` routes, the fields and
the tables remain. `agora assemblage` is the command name; `agora travail` stays, hidden, with
the same gestures. Neither database nor server.

  ~/projects/perso/agora/.venv/bin/python \\
      -m unittest discover -s tests/python -p test_noms_635.py
"""

import io
import json
import sys
import tokenize
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import events as ev  # noqa: E402
from sentinel_agora.v2.domain import decks as dt  # noqa: E402

ICI = Path(__file__).resolve().parents[2]
GRAMMAIRE = ICI / "connector" / "grammaire.json"
V2 = ICI / "sentinel_agora" / "v2"
ANCIENS = ("document de travail", "documents de travail", "agora travail")


def _commandes() -> dict:
    return {c["nom"]: c for c in json.loads(GRAMMAIRE.read_text(encoding="utf-8"))["commandes"]}


class Commandes(unittest.TestCase):

    def setUp(self):
        self.cmds = _commandes()

    def test_assemblage_listee_travail_cachee(self):
        a, t = self.cmds["assemblage"], self.cmds["travail"]
        self.assertFalse(self.cmds["doc"]["cachee"])
        self.assertTrue(a["cachee"])
        self.assertTrue(t["cachee"])
        for cle in ("famille", "args", "opts", "texte", "ecrit", "gestes_lecture"):
            self.assertEqual(a[cle], t[cle], cle)
        self.assertIn("former name", t["resume"])
        self.assertIn("agora deck", t["exemple"])

    def test_genre_assemblage_et_son_ancien_nom(self):
        for nom in ("archiver-document", "restaurer-document"):
            c = self.cmds[nom]
            self.assertEqual(c["args"][1]["choix"], ["document", "assemblage"])
            self.assertEqual(c["alias"], {"travail": "assemblage"})

    def test_plus_de_travail_dans_l_aide_visible(self):
        for nom, c in self.cmds.items():
            if c["cachee"]:
                continue
            texte = json.dumps(c, ensure_ascii=False).lower()
            for ancien in ANCIENS:
                self.assertNotIn(ancien, texte, nom)

    def test_le_document_reste_un_fichier(self):
        self.assertIn("Markdown document", self.cmds["deposer"]["resume"])
        self.assertIn("a single file", self.cmds["assemblage"]["exemple"])


def _chaines(chemin: Path):
    """The module's strings, without its docstrings or comments: a string alone on its line after a
    `def`, a `class` or at the head is a docstring.
    """
    jetons = list(tokenize.generate_tokens(io.StringIO(chemin.read_text(encoding="utf-8"))
                                           .readline))
    utiles = [j for j in jetons if j.type not in (tokenize.NL, tokenize.COMMENT,
                                                  tokenize.INDENT, tokenize.DEDENT)]
    for i, j in enumerate(utiles):
        if j.type == getattr(tokenize, "FSTRING_MIDDLE", None):
            yield j.start[0], j.string
            continue
        if j.type != tokenize.STRING:
            continue
        avant = utiles[i - 1] if i else None
        if avant is None or avant.type == tokenize.NEWLINE or avant.string == ":":
            if j.string.lstrip("rbfu").startswith(('"""', "'''")):
                continue
        yield j.start[0], j.string


class Textes(unittest.TestCase):

    def test_aucun_texte_lu_ne_dit_document_de_travail(self):
        trouves = []
        for chemin in sorted(V2.rglob("*.py")):
            for ligne, chaine in _chaines(chemin):
                if any(a in chaine.lower() for a in ANCIENS):
                    trouves.append(f"{chemin.relative_to(V2)}:{ligne}")
        self.assertEqual(trouves, [])

    def test_ligne_d_ouverture(self):
        self.assertEqual(ev.texte("document", {"par": "agent", "qui": "x", "titre": "P",
                                               "travail": True}),
                         'Deck "P" opened by x')

    def test_ariane_d_une_remarque_globale(self):
        ligne = dt.line_remark_globale("Clara", 12, 88, "Sujet")
        self.assertIn("sur ton assemblage #12", ligne)
        self.assertIn("agora assemblage lire 88 12", ligne)


class Lexique(unittest.TestCase):

    def test_les_deux_mots(self):
        lex = (ICI / "LEXIQUE.md").read_text(encoding="utf-8")
        self.assertIn("| **Assemblage** |", lex)
        self.assertIn("| **Document** | `document` | Un fichier seul", lex)
        self.assertIn("| document de travail (à blocs) | **assemblage**", lex)


if __name__ == "__main__":
    unittest.main()
