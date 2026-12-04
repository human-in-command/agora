"""`tools/agora-rename`: token renaming, refusals and the tree proof."""

import importlib.util
import json
import unittest
from importlib.machinery import SourceFileLoader
from pathlib import Path

TOOL = Path(__file__).resolve().parents[2] / "tools" / "agora-rename"
_loader = SourceFileLoader("agora_rename", str(TOOL))
tool = importlib.util.module_from_spec(importlib.util.spec_from_loader("agora_rename", _loader))
_loader.exec_module(tool)

SOURCE = '''"""Docstring: etat stays."""
from . import ancien
from .ancien import lire as relire

class Etat:
    etat: str = "etat"  # etat in a comment

    async def lire(self, etat, *autres):
        global compte
        try:
            return f"{{x}} {self.etat!r} {ancien.lire(etat=etat)}"
        except OSError as erreur:
            return erreur
'''
NAMES = {"etat": "state", "Etat": "State", "lire": "read", "ancien": "former",
         "relire": "reread", "erreur": "error", "compte": "account", "autres": "others"}


class RenameTest(unittest.TestCase):
    def test_only_identifiers_change(self):
        out = tool.rename_source(SOURCE, NAMES)
        self.assertIn('"""Docstring: etat stays."""', out)
        self.assertIn('state: str = "etat"  # etat in a comment', out)
        self.assertIn("from .former import read as reread", out)
        self.assertIn('f"{{x}} {self.state!r} {former.read(state=state)}"', out)
        self.assertTrue(tool.same_behaviour(SOURCE, out, NAMES))

    def test_proof_rejects_any_other_change(self):
        out = tool.rename_source(SOURCE, NAMES)
        self.assertFalse(tool.same_behaviour(SOURCE, out.replace('= "etat"', '= "state"'), NAMES))
        self.assertFalse(tool.same_behaviour(SOURCE, out.replace("return error", "return None"),
                                             NAMES))
        self.assertTrue(tool.same_behaviour(SOURCE, out.replace("# etat", "# state"), NAMES))

    def test_captures(self):
        source = "def f(etat):\n    state = 1\n    return etat, state\n"
        self.assertEqual(len(tool.captures(source, {"etat": "state"})), 1)
        self.assertEqual(len(tool.captures("a = b = 1\n", {"a": "c", "b": "c"})), 1)
        self.assertEqual(len(tool.captures("genre = 1\n", {"genre": "type"})), 1)
        self.assertEqual(tool.captures("x = 1\n", {"etat": "state"}), [])

    def test_contract_names_and_strings(self):
        source = ('class In(BaseModel):\n    genre: str\n\n'
                  '@router.get("/x")\ndef f(depuis: int = 0):\n'
                  '    return "WHERE genre = :genre"\n')
        names = {"genre": "kind", "depuis": "since"}
        self.assertEqual([n for n, _ in tool.contract_uses(source, names)], ["genre", "depuis"])
        self.assertEqual(tool.string_mentions(source, names), [(6, "genre")])

    def test_map_is_checked(self):
        with self.assertRaises(tool.RenameError):
            tool.load_map(json.loads('{"names": {"a": "class"}}'))
        with self.assertRaises(tool.RenameError):
            tool.load_map({"names": {"a b": "c"}})

    def test_names_of_one_file(self):
        mapping = tool.load_map({"names": {"etat": "state"},
                                 "files": {"a.py": {"lire": "read"}}})
        self.assertEqual(tool.names_for(mapping, "a.py"), {"etat": "state", "lire": "read"})
        self.assertEqual(tool.names_for(mapping, "b.py"), {"etat": "state"})
        with self.assertRaises(tool.RenameError):
            tool.load_map({"files": {"a.py": {"x": "class"}}})

    def test_a_module_renamed_in_imports_only(self):
        source = ("from ..domain import relais as dr\n"
                  "from .relais import lire\n"
                  "delay = config.relais.delay + dr.lire(lire)\n")
        path, modules = "pkg/services/a.py", {"pkg.domain.relais": "handoffs",
                                              "pkg.services.relais": "handoffs"}
        renamed = tool.rename_source(source, {}, path, modules)
        self.assertEqual(renamed, "from ..domain import handoffs as dr\n"
                                  "from .handoffs import lire\n"
                                  "delay = config.relais.delay + dr.lire(lire)\n")
        self.assertTrue(tool.same_behaviour(source, renamed, {}, path, modules))
        self.assertFalse(tool.same_behaviour(
            source, renamed.replace("config.relais", "config.handoffs"), {}, path, modules))

    def test_an_unaliased_module_import_needs_the_name_too(self):
        source, modules = "from . import relais\n", {"pkg.relais": "handoffs"}
        self.assertEqual(len(tool.unbound_imports(source, "pkg/a.py", {}, modules)), 1)
        self.assertEqual(tool.unbound_imports(source, "pkg/a.py", {"relais": "handoffs"},
                                              modules), [])


if __name__ == "__main__":
    unittest.main()
