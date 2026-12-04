"""The `what_to_do` of a refusal received by an agent says what to do in `agora` commands, never
in HTTP routes: an agent only has the command.

The guard sweeps the server's `AgoraError`/`RefusDomaine`: no `what_to_do` quotes a route of
the `agora` client (those of grammaire.json: threads, requests, me, sessions, pulse, postes,
ariane, capacites, moi). Out of scope, excluded by name below, remain the refusals specific to
the human's interface and to the connector: their texts address whoever does not act by command
(the human clicks, the connector pushes), and the human does not type commands.
"""

import ast
import pathlib
import re
import unittest

V2 = pathlib.Path(__file__).resolve().parents[2] / "sentinel_agora" / "v2"

# The routes called by the agora command (connector/grammaire.json): an agent refusal no longer
# quotes them in what_to_do.
ROUTE_AGENT = re.compile(
    r"\b(?:GET|POST|PUT|PATCH|DELETE)? ?/v2/"
    r"(?:threads|requests|me|sessions|pulse|postes|ariane|capacites|moi)\b")

# Refusals of the human's interface or of the connector: their texts may quote a route (the
# gesture does not exist as a command). The routes/ui/ folder is excluded by default; these
# functions serve the same doors.
HORS_CHAMP = {
    ("domain/previews.py", "refusal_unavailable"),        # thumbnails: only the interface requests them
    ("services/capabilities/accounts.py", "attach"),     # Machines view (operator)
    ("services/capabilities/accounts.py", "detach_session"),      # Machines view (operator)
    ("services/capabilities/accounts.py", "declare_accounts"),  # connector (machine token)
    ("services/capabilities/inventory.py", "dismiss_repository"),  # Machines view (operator)
    ("services/capabilities/inventory.py", "choose"),    # Machines view (operator)
    ("services/capabilities/inventory.py", "declare_machine"),  # connector (machine token)
    ("services/availability.py", "_prepare_launch"),  # availability: interface
    ("services/launch/connector_side.py", "declare_host"),  # connector (machine token)
    ("services/messages.py", "human_who_writes"),       # the human writes through the interface
}


def _texte(noeud):
    """The text of a literal or f-string `what_to_do` (an adjacent f-string counts as one text: the
    variable pieces become {…}).
    """
    try:
        return ast.literal_eval(noeud)
    except Exception:
        if isinstance(noeud, ast.JoinedStr):
            return "".join(str(v.value) if isinstance(v, ast.Constant) else "{…}"
                           for v in noeud.values)
        return None


def refus_citant_une_route_agent():
    for f in sorted(V2.rglob("*.py")):
        rel = str(f.relative_to(V2))
        if "static" in f.parts or "__pycache__" in f.parts or rel.startswith("routes/ui/"):
            continue
        # a single traversal of the tree, read twice.
        noeuds = list(ast.walk(ast.parse(f.read_text())))
        englobantes = [(n.lineno, n.name) for n in noeuds
                       if isinstance(n, (ast.FunctionDef, ast.AsyncFunctionDef))]
        for n in noeuds:
            if not isinstance(n, ast.Call):
                continue
            nom = getattr(n.func, "id", "") or getattr(n.func, "attr", "")
            if nom not in ("AgoraError", "RefusDomaine"):
                continue
            for kw in n.keywords:
                if kw.arg != "what_to_do":
                    continue
                texte = _texte(kw.value)
                if texte and ROUTE_AGENT.search(texte):
                    fonction = max((ln, nm) for ln, nm in englobantes if ln <= n.lineno)[1]
                    if (rel, fonction) in HORS_CHAMP:
                        continue
                    yield f"{rel}:{n.lineno} ({fonction})", " ".join(texte.split())[:120]


class WhatToDoEnCommandes(unittest.TestCase):
    def test_aucun_refus_ne_cite_une_route_du_client_agora(self):
        trouves = list(refus_citant_une_route_agent())
        self.assertEqual(
            trouves, [],
            "des what_to_do citent une route du client agora au lieu d'une commande :\n"
            + "\n".join(f"  {ou} : {texte}" for ou, texte in trouves))


if __name__ == "__main__":
    unittest.main()
