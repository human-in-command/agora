"""Strict reader for the frozen ceilings declared as constants in `tests/front/architecture.test.mjs`.

It fails closed: a declaration it cannot read exactly is reported, never skipped, so a ceiling
cannot be raised by writing it in a form the parser ignores.
"""

from __future__ import annotations

import re

_DECL = re.compile(r"^(?:export\s+)?(const|let|var)\s+([A-Z][A-Z0-9_]*)\s*=\s*(.*)$")
_SCALAR = re.compile(r"^(\d+);\s*(?://.*)?$")
_TABLE_OPEN = re.compile(r"^\{\s*(?://.*)?$")
_TABLE_EMPTY = re.compile(r"^\{\};\s*(?://.*)?$")
_TABLE_CLOSE = re.compile(r"^\};\s*(?://.*)?$")
_ENTRY = re.compile(r"""^\s*(?:'([^'\\]+)'|"([^"\\]+)"|([A-Za-z_][\w.\-]*))\s*:\s*(\d+)\s*,?\s*(?://.*)?$""")


def parse(text: str | None) -> tuple[dict[tuple[str, ...], int], dict[str, str], list[str]]:
    """Return (entries, kinds, problems).

    entries: (NAME,) -> n for a scalar, (NAME, key) -> n for a table entry.
    kinds: NAME -> "scalar", "table" or "other" for every upper-case declaration.
    problems: unreadable lines inside a FROZEN_* table.
    """
    entries: dict[tuple[str, ...], int] = {}
    kinds: dict[str, str] = {}
    problems: list[str] = []
    lines = (text or "").split("\n")
    i = 0
    while i < len(lines):
        decl = _DECL.match(lines[i])
        i += 1
        if not decl:
            continue
        keyword, name, rest = decl.groups()
        rest = rest.strip()
        scalar = _SCALAR.match(rest)
        if keyword == "const" and scalar:
            entries[(name,)] = int(scalar.group(1))
            kinds[name] = "scalar"
        elif keyword == "const" and _TABLE_EMPTY.match(rest):
            kinds[name] = "table"
        elif keyword == "const" and _TABLE_OPEN.match(rest):
            kinds[name] = "table"
            while i < len(lines) and not _TABLE_CLOSE.match(lines[i]):
                body = lines[i]
                entry = _ENTRY.match(body)
                if entry:
                    entries[(name, entry.group(1) or entry.group(2) or entry.group(3))] = int(entry.group(4))
                elif body.strip() and not body.lstrip().startswith("//") and name.startswith("FROZEN_"):
                    problems.append(f"{name}: unreadable line {body.strip()[:50]!r}")
                i += 1
            if i >= len(lines):
                problems.append(f"{name}: table never closed with '}};' at column 0")
            i += 1
        else:
            kinds[name] = "other"
    return entries, kinds, problems


def compare(base_text: str | None, head_text: str) -> tuple[dict, dict, list[str]]:
    """Parse both sides; report a watched constant (present on the base) whose declaration changed form."""
    base_entries, base_kinds, _ = parse(base_text)
    head_entries, head_kinds, problems = parse(head_text)
    for name, kind in sorted(base_kinds.items()):
        if kind != "other" and head_kinds.get(name) != kind:
            problems.append(f"{name}: declaration is no longer a plain {kind} the check can read")
    return base_entries, head_entries, problems
