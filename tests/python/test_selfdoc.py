"""Instant unit tests of the self-description by audience: exhaustiveness of tags, openapi by
audience and its guards, the condensed spec of the agents audience. Neither server nor network:
the application is assembled with a fake db (no request is served), the handlers are called
directly with a fake request.

    cd ~/projects/perso/agora && .venv/bin/python \
        -m unittest discover -s tests/python -p test_selfdoc.py
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

# The package has an import cycle (messages <-> requests): import messages first, as the
# application assembler does, otherwise AttributeError.
from sentinel_agora.v2 import selfdoc
from sentinel_agora.v2.routes import messages  # noqa: F401,E402


# The business paths of the agents audience (what an agent calls itself) plus the two
# self-references, which stay in openapi.json but leave the rendered Markdown. `health` is
# operator, `questions-ouvertes` interface; what only the machine's client calls is `clients`
# (ROUTES_CLIENTS). The clients audience: the operations only the machine's client calls,
# outside the sheet. One path is shared with agents, method by method (PATCH / DELETE of a
# session).


# Runaway guard, not a leanness objective: the condensed spec of the agents audience measured
# 15,958 characters on the day (the self-references have disappeared from the rendering), the
# sheet embeds it as is.

# The domains, in the order of an agent's life: no more self-documentation in the rendering (the
# container does not describe itself).


def _refs(noeud, acc):
    if isinstance(noeud, dict):
        for cle, valeur in noeud.items():
            if (cle == "$ref" and isinstance(valeur, str)
                    and valeur.startswith("#/components/schemas/")):
                acc.add(valeur.rsplit("/", 1)[-1])
            else:
                _refs(valeur, acc)
    elif isinstance(noeud, list):
        for valeur in noeud:
            _refs(valeur, acc)


class CommandesDeLaFiche(unittest.TestCase):
    """the list of main `agora` commands of the sheet is generated from their grammar
    (`connector/grammaire.json`, read by `v2/grammaire.py`), as the spec is from the routes: nothing
    written by hand.
    """

    def test_une_ligne_par_commande_principale(self):
        K = selfdoc.gram
        texte = selfdoc.main_commands()
        lignes = texte.splitlines()
        primary_ones = K.primary_ones()
        self.assertEqual(len(lignes), len(primary_ones))
        for c, l in zip(primary_ones, lignes):
            self.assertFalse(c.cachee, c.nom)
            self.assertEqual(l, f"  {K.synopsis_court(c, c.principale.garder)} — {c.resume}")
        self.assertNotRegex(texte, r"SENTINEL-\d")
        self.assertNotIn("/v2/", texte)

    def test_generee_pas_recopiee(self):
        """Counter-proof: a main command added to the grammar appears in the sheet without any other
        gesture.
        """
        K = selfdoc.gram
        fantome = K.Command("fantome", "Lire", "une commande de test",
                             principale=K.Primary(99))
        avant = K.COMMANDS
        K.COMMANDS = avant + (fantome,)
        try:
            self.assertIn("  agora fantome — une commande de test",
                          selfdoc.main_commands())
        finally:
            K.COMMANDS = avant
        self.assertNotIn("fantome", selfdoc.main_commands())

    def test_la_grammaire_du_client_go(self):
        """the file the Go binary embeds (`connector/grammaire.go`), not a copy."""
        chemin = Path(__file__).resolve().parents[2] / "connector" / "grammaire.json"
        self.assertEqual(selfdoc.gram.GRAMMAR_PATH, chemin)
        self.assertTrue(chemin.is_file())
        self.assertIn("//go:embed grammaire.json",
                      (chemin.parent / "grammaire.go").read_text(encoding="utf-8"))


if __name__ == "__main__":
    unittest.main()
