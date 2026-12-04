"""A tool added through its sheet alone (`domain/tools.py`) appears everywhere the others
appear, server side. The per-tool tables are derived from the sheet at import: the trial sets
the dummy sheet in a separate process, before any other import, so as to leave nothing to the
other tests.

    .venv/bin/python -m unittest discover -s tests/python -p test_fiche_outil_214.py
"""

import unittest


class ModuleInterface(unittest.TestCase):
    """`static/js/outils.js` is derived from the sheet: the committed file is what `module_js()`
    produces, and carries only what the interface displays.
    """

    def test_a_jour(self):
        from sentinel_agora.v2.domain import tools as do
        self.assertEqual(do.MODULE_JS.read_text(encoding="utf-8"), do.module_js(),
                         f"static/js/outils.js n'est plus celui de la fiche : lancer `{do.COMMAND}`")

    def test_rien_que_l_affichage(self):
        from sentinel_agora.v2.domain import tools as do
        texte = do.module_js()
        for secret in ("hotes", "consigne", "confiance_depot", "moteur", "permission", "claude.ai"):
            self.assertNotIn(secret, texte)

    def test_un_outil_un_nom(self):
        """a single name field, in the sheet as in the derived interface; icons no longer have a name of
        their own.
        """
        from sentinel_agora.v2.domain import tools as do
        from sentinel_agora.v2.domain.tool_connection import tool_name
        from sentinel_agora.v2.presentation.welcome_sheet import tool_label
        for t, f in do.TOOLS.items():
            noms = [c for c in f if c.startswith("nom") and c not in ("nom_dans_le_nom", "nom_libre")]
            self.assertEqual(noms, ["nom"], t)
            self.assertNotIn("libelle", f, t)
            self.assertEqual((tool_label(t), tool_name(t)), (f["nom"], f["nom"]), t)
        for i in do.ICONS.values():
            self.assertEqual(set(i), {"compte"})
        texte = do.module_js()
        for ancien in ("libelle", "nom_activite", "nom_court"):
            self.assertNotIn(ancien, texte)
        self.assertEqual(tool_label("inconnu"), "inconnu")
        self.assertEqual(tool_name("inconnu"), "inconnu")

    def test_les_noms(self):
        """the decision of 13/11."""
        from sentinel_agora.v2.domain import tools as do
        self.assertEqual({t: do.name_value(t) for t in do.TOOLS}, {
            "claude-code": "Claude Code", "claude-desktop": "Claude (application)",
            "codex": "Codex", "cursor": "Cursor", "cursor-agent": "Cursor",
            "cursor-ide": "Cursor (IDE)", "zcode": "ZCode", "copilot": "Copilot",
            "gemini": "Gemini", "opencode": "OpenCode", "vibe": "Mistral Vibe",
            "grok": "Grok Build",
            "application": "application"})

    def test_icones_connues(self):
        from sentinel_agora.v2.domain import tools as do
        for t, f in do.TOOLS.items():
            self.assertIn(f.get("icone", "autre"), do.ICONS, t)
            self.assertIn(f.get("compte", "autre"), do.TOOL_ACCOUNTS, t)
        for i in do.ICONS.values():
            self.assertIn(i["compte"], do.TOOL_ACCOUNTS)


if __name__ == "__main__":
    unittest.main()
