"""Which server file belongs to which renaming lot.

`lots.json` assigns every server Python file to exactly one server lot (S1,
S2, S3, S4a, S4b, S5, run in that order), or to `shared`: files several
domains depend on, edited in the shared step and then by one lot at a time. Renaming a function still changes its callers in
other lots' files, which is why the server lots run one after the other.

Tests move with the module they cover and are not listed.
"""

from __future__ import annotations

import json
from pathlib import Path

PATH = Path(__file__).with_name("lots.json")
SERVER_ROOT = "sentinel_agora"


def load(path: Path = PATH) -> dict[str, list[str]]:
    return json.loads(path.read_text(encoding="utf-8"))


def duplicates(lots: dict[str, list[str]]) -> list[str]:
    seen, twice = set(), set()
    for files in lots.values():
        for name in files:
            (twice if name in seen else seen).add(name)
    return sorted(twice)


def gaps(lots: dict[str, list[str]], files: list[str]) -> tuple[list[str], list[str]]:
    """`(files no lot holds, listed files that no longer exist)` for the server
    files given; run before starting a lot, since the tree keeps moving."""
    listed = {name for names in lots.values() for name in names
              if name.startswith(SERVER_ROOT + "/")}
    present = set(files)
    return sorted(present - listed), sorted(listed - present)


def server_files(repository: Path) -> list[str]:
    root = repository / SERVER_ROOT
    return sorted(p.relative_to(repository).as_posix() for p in root.rglob("*.py")
                  if not {"compat", "static", "__pycache__"} & set(p.parts))


def main() -> int:
    repository = Path(__file__).resolve().parents[3]
    lots = load()
    unassigned, vanished = gaps(lots, server_files(repository))
    for title, names in (("assigned twice", duplicates(lots)),
                         ("not assigned", unassigned), ("no longer exists", vanished)):
        for name in names:
            print(f"{title}: {name}")
    return 1 if duplicates(lots) or unassigned or vanished else 0


if __name__ == "__main__":
    raise SystemExit(main())
