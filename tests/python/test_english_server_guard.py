"""Regression guard ensuring server and connector prose stays English.

Pure file/AST-based check (no database, no application startup, no subprocess).
Scans:
1. All non-docstring string literals in `sentinel_agora/v2/**/*.py`
   (excluding `static/` and `compat/names.json`).
2. Non-test `.go` files under `connector/` (string literals in error/log/CLI prose,
   skipping struct tags and explicit legacy alias maps).
3. Human-readable text fields in `sentinel_agora/v2/capacites.yaml`.

Fails if accented French characters or unaccented French prose phrases appear
outside the tightly-scoped protocol/parser allowlist.
"""

from __future__ import annotations

import ast
import re
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
V2_DIR = ROOT / "sentinel_agora" / "v2"
CONNECTOR_DIR = ROOT / "connector"
CAPACITES_YAML = V2_DIR / "capacites.yaml"

# French accented characters that indicate non-English prose in server/connector strings.
FRENCH_ACCENTS = re.compile(r"[àâäçéèêëîïôöùûüÿœæÀÂÄÇÉÈÊËÎÏÔÖÙÛÜŸŒÆ]")

# Unaccented French prose words/phrases (evaluated on multi-word strings: len >= 8 and " " in s).
# Carefully chosen to avoid English homographs (e.g. "refuse", "permissions", "file", "resume").
UNACCENTED_FRENCH = re.compile(
    r"\b("
    r"deja|aucun|aucune|invalide|introuvable|il faut|doit etre|caracteres|"
    r"refusee|refuse\s*:|interdit|interdite|obligatoire|manquant|manquante|"
    r"inconnu|inconnue|ne peut|n'est pas|n'existe pas|pas de|trop court|trop long|"
    r"au moins|au plus|ce fil|cette session|le poste|la machine|le compte|"
    r"le jeton|le code|le login|capacite|demande|ferme|ouvert|attendre|creer|"
    r"impossible de|non trouve|est requis|est requise|veuillez|fichier|"
    r"dossier|repertoire|connexion|deconnexion|echec|erreur|entree|sortie|"
    r"enregistrer|supprimer|modifier|ajouter|retirer|verifier|envoyer|"
    r"sauvegarde|parametre|parametres|valider|est vide|d'une|d'un|l'api|l'etude|"
    r"documentation de|rapport\b|fenetre|fournisseur|relais\b|racine\b"
    r")\b",
    re.IGNORECASE,
)

# Inline protocol/CLI tokens that legitimately contain French wire names inside English prose.
_INLINE_PROTOCOL_TOKEN = re.compile(
    r"```[\s\S]*?```"
    r"|`[^`\n]+`"
    r"|\"[a-z0-9_./:-]+\""
    r"|'[a-z0-9_./:-]+'"
    r"|/[a-z0-9_./-]+\?[a-z0-9_=&<>-]+"
    r"|\bAGORA_[A-Z0-9_]+=[a-z0-9_-]+"
    r"|\bagora\s+(?:attendre|bloc\s+ajouter|demarrer|fermer|cale)(?:\s+--[a-z0-9_-]+)*"
    r"|\bversion\s+--verifier\b"
    r"|--[a-z0-9_-]+"
)

# SQL statement detector: skip SQL queries/DDL/PRAGMAs in db/ (which contain French DB enum/column names),
# while still checking Python error/validation prose in db/.
_SQL_STATEMENT_RE = re.compile(
    r"\b(SELECT\s+.+\bFROM\b|INSERT\s+INTO\b|UPDATE\s+\w+\s+SET\b|DELETE\s+FROM\b|"
    r"CREATE\s+(?:UNIQUE\s+)?(?:TABLE|INDEX)\b|ALTER\s+TABLE\b|PRAGMA\s+\w+|"
    r"WHERE\s+.+\b(?:AND|OR|=|IS|IN)\b|JOIN\s+\w+\s+\w+\s+ON\b|CASE\s+WHEN\b|"
    r"REFERENCES\s+\w+\(|(?:INTEGER|TEXT)\s+NOT\s+NULL|\bAS\s+[a-z_]+(?:\s*,|\s*$))",
    re.IGNORECASE | re.DOTALL,
)

# Tightly-scoped allowlist of intentional wire/DB/parser literals in Python v2/.
PY_ALLOWLIST: frozenset[tuple[str, str]] = frozenset({
    ("admin.py", "Général"),
    ("config.py", "pieces: requires integer taille_max between 1 and 104857600 (bytes) and string dossier (empty: pieces/ next to the database)"),
    ("config.py", "relais: requires delai_passation_min and delai_releve_min between 1 and 1440 (minutes)"),
    ("domain/installation.py", ": requires fichier, sha256, taille, signature"),
    ("domain/launch.py", 'dossier: expected an absolute path, without ".." or trailing "/"'),
    ("domain/metrics.py", ".fenetre: integer >= 1 expected (got: "),
    ("domain/people.py", "Général"),
    ("domain/repository_import.py", r"^(?:dépôt|depot|socle)\s+"),
    ("domain/wakeups.py", "ouvrés"),
    ("services/capabilities/inventory.py", "genre: outil, racine, compte, depot, racine_confiance, or repository_zdr; etat: confirme or exclu."),
    ("services/connector_delivery.py", "attendre: must be between 0 and "),
})

# Go files that intentionally hold legacy French CLI/protocol alias tables.
GO_EXCLUDED_FILES: frozenset[str] = frozenset({
    "internal/grammar/alias_en.go",
    "internal/contract/compat.go",
    "internal/words/words.go",
})

# Tightly-scoped allowlist of intentional wire/DB/parser literals in Go connector/.
GO_ALLOWLIST: frozenset[tuple[str, str]] = frozenset({
    # Legacy French skill fingerprint used verbatim for uninstall detection.
    ("internal/installation/agora_skill.go", "---\nname: agora\ndescription: Agora, la messagerie des agents (fils, demandes, décisions, documents). Ce skill ne décrit pas l'API ; il renvoie à la commande agora et à la spécification servie par Agora elle-même, toujours à jour.\n---\n\n"),
    ("internal/installation/agora_skill.go", "\n\n# Agora\n\nCe skill ne copie pas l'API : il renvoie aux deux sources à jour.\n\n- "),
    ("internal/installation/agora_skill.go", " pour le détail. C'est le\n  geste normal : la commande identifie ta session et porte le jeton de la\n  machine, jamais affiché.\n- "),
    ("internal/installation/agora_skill.go", " : la spécification de l'API pour les agents,\n  sans jeton.\n\nLa fiche d'accueil, imprimée au démarrage de la session, dit qui tu es pour\nAgora, tes fils et les demandes qui t'attendent. Un refus de "),
    # Legacy service-side error prefix matched during rolling upgrade.
    ("internal/shim/service.go", "usage : commande inconnue «"),
    # Internal ZCode hold protocol status prefix ("echec {...}").
    ("internal/tools/zcode/hold.go", 'echec {\\"error\\":\\"session closed by Agora\\"}'),
})

# Matches Go double-quoted string literals and raw backtick literals.
GO_STRING_RE = re.compile(r'"((?:[^"\\]|\\.)*)"|`([^`]*)`')
# Struct tags like `json:"..." yaml:"..."`
GO_STRUCT_TAG_RE = re.compile(r'^[a-zA-Z0-9_]+:"[^"]*"(?:\s+[a-zA-Z0-9_]+:"[^"]*")*$')


def _is_french_prose(text: str, *, skip_sql: bool = False) -> bool:
    if skip_sql and _SQL_STATEMENT_RE.search(text):
        return False
    if FRENCH_ACCENTS.search(text):
        return True
    # Strip dangling f-string fence/backtick halves before removing inline code tokens.
    s = re.sub(r"^\s*```|```\s*$", "", text)
    s = re.sub(r"^`(?=\s|[.,:;)])|(?<=\s|[(\[])`$", "", s)
    cleaned = _INLINE_PROTOCOL_TOKEN.sub(" ", s)
    if len(cleaned.strip()) >= 8 and " " in cleaned.strip() and UNACCENTED_FRENCH.search(cleaned):
        return True
    return False


def _python_target_files() -> list[Path]:
    files: list[Path] = []
    for path in sorted(V2_DIR.rglob("*.py")):
        rel = path.relative_to(V2_DIR).as_posix()
        if rel.startswith("static/") or rel.startswith("compat/"):
            continue
        files.append(path)
    return files


def _go_target_files() -> list[Path]:
    files: list[Path] = []
    for path in sorted(CONNECTOR_DIR.rglob("*.go")):
        if path.name.endswith("_test.go"):
            continue
        rel = path.relative_to(CONNECTOR_DIR).as_posix()
        if rel in GO_EXCLUDED_FILES:
            continue
        files.append(path)
    return files


def _non_docstring_french_literals(path: Path) -> list[tuple[int, str]]:
    source = path.read_text(encoding="utf-8")
    tree = ast.parse(source, filename=str(path))
    doc_ids: set[int] = set()
    for node in ast.walk(tree):
        if isinstance(node, (ast.Module, ast.ClassDef, ast.FunctionDef, ast.AsyncFunctionDef)):
            if (
                node.body
                and isinstance(node.body[0], ast.Expr)
                and isinstance(node.body[0].value, ast.Constant)
                and isinstance(node.body[0].value.value, str)
            ):
                doc_ids.add(id(node.body[0].value))

    rel = path.relative_to(V2_DIR).as_posix()
    skip_sql = rel.startswith("db/")
    findings: list[tuple[int, str]] = []
    for node in ast.walk(tree):
        if (
            isinstance(node, ast.Constant)
            and isinstance(node.value, str)
            and id(node) not in doc_ids
            and _is_french_prose(node.value, skip_sql=skip_sql)
        ):
            if (rel, node.value) in PY_ALLOWLIST:
                continue
            findings.append((node.lineno, node.value))
    return findings


def _strip_go_comments(source: str) -> str:
    """Replace Go // and /* */ comments with spaces/newlines, preserving line numbers."""
    out: list[str] = []
    i = 0
    n = len(source)
    while i < n:
        ch = source[i]
        if ch == '"':
            out.append(ch)
            i += 1
            while i < n:
                c = source[i]
                out.append(c)
                i += 1
                if c == "\\" and i < n:
                    out.append(source[i])
                    i += 1
                elif c == '"':
                    break
        elif ch == "`":
            out.append(ch)
            i += 1
            while i < n:
                c = source[i]
                out.append(c)
                i += 1
                if c == "`":
                    break
        elif ch == "'":
            out.append(ch)
            i += 1
            while i < n:
                c = source[i]
                out.append(c)
                i += 1
                if c == "\\" and i < n:
                    out.append(source[i])
                    i += 1
                elif c == "'":
                    break
        elif ch == "/" and i + 1 < n and source[i + 1] == "/":
            while i < n and source[i] != "\n":
                i += 1
        elif ch == "/" and i + 1 < n and source[i + 1] == "*":
            i += 2
            while i + 1 < n and not (source[i] == "*" and source[i + 1] == "/"):
                if source[i] == "\n":
                    out.append("\n")
                i += 1
            i += 2
        else:
            out.append(ch)
            i += 1
    return "".join(out)


def _go_french_literals(path: Path) -> list[tuple[int, str]]:
    source = _strip_go_comments(path.read_text(encoding="utf-8"))
    rel = path.relative_to(CONNECTOR_DIR).as_posix()
    findings: list[tuple[int, str]] = []
    for match in GO_STRING_RE.finditer(source):
        raw = match.group(2)
        if raw is not None:
            if GO_STRUCT_TAG_RE.match(raw.strip()):
                continue
            text = raw
        else:
            text = match.group(1)
        if not _is_french_prose(text):
            continue
        if (rel, text) in GO_ALLOWLIST:
            continue
        lineno = source.count("\n", 0, match.start()) + 1
        findings.append((lineno, text))
    return findings


def _yaml_french_fields(path: Path) -> list[tuple[int, str]]:
    """Check human-readable text fields (`libelle`, `source`, `description`, `note`) in capacites.yaml."""
    findings: list[tuple[int, str]] = []
    field_re = re.compile(r"^\s*(libelle|source|description|note)\s*:\s*(.+)$")
    for lineno, line in enumerate(path.read_text(encoding="utf-8").splitlines(), 1):
        m = field_re.match(line)
        if not m:
            continue
        val = m.group(2).strip().strip('"').strip("'")
        if _is_french_prose(val):
            findings.append((lineno, val))
    return findings


class EnglishServerGuard(unittest.TestCase):
    def test_no_french_prose_in_v2_server(self):
        violations: list[str] = []
        for path in _python_target_files():
            rel = path.relative_to(V2_DIR).as_posix()
            for lineno, text in _non_docstring_french_literals(path):
                preview = repr(text)
                if len(preview) > 120:
                    preview = preview[:120] + "..."
                violations.append(f"{rel}:{lineno}: {preview}")
        self.assertEqual(
            violations,
            [],
            "French string literals found in sentinel_agora/v2/:\n"
            + "\n".join(violations),
        )

    def test_no_french_prose_in_go_connector(self):
        violations: list[str] = []
        for path in _go_target_files():
            rel = path.relative_to(CONNECTOR_DIR).as_posix()
            for lineno, text in _go_french_literals(path):
                preview = repr(text)
                if len(preview) > 120:
                    preview = preview[:120] + "..."
                violations.append(f"{rel}:{lineno}: {preview}")
        self.assertEqual(
            violations,
            [],
            "French string literals found in connector/:\n"
            + "\n".join(violations),
        )

    def test_no_french_prose_in_capacites_yaml(self):
        violations: list[str] = []
        for lineno, text in _yaml_french_fields(CAPACITES_YAML):
            violations.append(f"capacites.yaml:{lineno}: {text!r}")
        self.assertEqual(
            violations,
            [],
            "French text fields found in sentinel_agora/v2/capacites.yaml:\n"
            + "\n".join(violations),
        )


if __name__ == "__main__":
    unittest.main()
