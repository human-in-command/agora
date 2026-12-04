"""Read access to `names.json`, the tables of old and new names.

Each contract category has two parts: `renamed` (old name to new name) and
`unchanged` (names that keep their spelling). A name in neither part is unknown,
which the completeness check reports: nothing is renamed or kept by default.

A flat table is a glossary, not a translation rule: two old names may share a
new one, and some words mean two things. What is actually translated on a route
is what its rule declares (see `adapter`).
"""

from __future__ import annotations

import json
from functools import lru_cache
from pathlib import Path

PATH = Path(__file__).with_name("names.json")

CATEGORIES = ("path_segments", "query_params", "fields", "refusal_codes",
              "enum_values", "system_events")


@lru_cache(maxsize=None)
def load(path: Path = PATH) -> dict:
    return json.loads(path.read_text(encoding="utf-8"))


def renamed(category: str) -> dict[str, str]:
    return load()[category]["renamed"]


def is_known(category: str, old: str) -> bool:
    table = load()[category]
    return old in table["renamed"] or old in table["unchanged"]


def new_name(category: str, old: str) -> str:
    """The new spelling of `old`; KeyError for a name the tables do not list."""
    table = load()[category]
    if old in table["renamed"]:
        return table["renamed"][old]
    if old in table["unchanged"]:
        return old
    raise KeyError(f"{category}: unknown name {old!r}")


def column_name(table: str, column: str) -> str:
    """The new name of a column; a per-table override wins over the common one."""
    database = load()["database"]
    override = database["column_overrides"].get(f"{table}.{column}")
    if override:
        return override
    return database["columns"].get(column, column)


def table_name(table: str) -> str:
    return load()["database"]["tables"].get(table, table)


def problems(data: dict | None = None) -> list[str]:
    """Internal contradictions of the tables (empty when they are sound)."""
    data = load() if data is None else data
    out = []
    for category in CATEGORIES:
        table = data[category]
        both = sorted(set(table["renamed"]) & set(table["unchanged"]))
        out += [f"{category}: {name!r} is both renamed and unchanged" for name in both]
        out += [f"{category}: {old!r} is listed as renamed to itself"
                for old, new in table["renamed"].items() if old == new]
    for domain, values in data["value_domains"].items():
        targets = list(values.values())
        out += [f"value_domains: {domain} maps two values to {new!r}"
                for new in sorted({t for t in targets if targets.count(t) > 1})]
    tables = list(data["database"]["tables"].values())
    out += [f"database: two tables renamed to {new!r}"
            for new in sorted({t for t in tables if tables.count(t) > 1})]
    return out
