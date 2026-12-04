"""Who still calls which contract.

One entry per dialect, route template, machine and connector version, with the
number of calls and the first and last day seen. The old contract is removed
only once it has been silent long enough, so the counts survive restarts: they
are saved to a JSON file, replaced atomically.

Routes are templates (`/v2/threads/{thread_id}`), never concrete paths: no
identifier is recorded and the number of entries stays bounded.
"""

from __future__ import annotations

import json
import os
import tempfile
from datetime import datetime, timedelta
from pathlib import Path
from typing import NamedTuple, Optional

UNKNOWN = "unknown"


class Key(NamedTuple):
    dialect: str
    method: str
    route: str
    machine: str
    version: str


class CallCounter:
    def __init__(self, path: Optional[Path] = None):
        self.path = path
        self.entries: dict[Key, dict] = {}
        self.dirty = False
        if path is not None and path.exists():
            self._load(path)

    def record(self, dialect: str, method: str, route: str, now: datetime,
               machine: Optional[str] = None, version: Optional[str] = None) -> None:
        key = Key(dialect, method, route, machine or UNKNOWN, (version or UNKNOWN)[:40])
        stamp = now.isoformat(timespec="seconds")
        entry = self.entries.get(key)
        if entry is None:
            self.entries[key] = {"count": 1, "first": stamp, "last": stamp}
        else:
            entry["count"] += 1
            entry["last"] = max(entry["last"], stamp)
        self.dirty = True

    def snapshot(self) -> list[dict]:
        return [{**key._asdict(), **entry} for key, entry in sorted(self.entries.items())]

    def recent(self, dialect: str, now: datetime, days: int = 7) -> list[dict]:
        """The entries of a dialect seen during the last `days`: an empty list
        is the condition for removing it."""
        limit = (now - timedelta(days=days)).isoformat(timespec="seconds")
        return [e for e in self.snapshot() if e["dialect"] == dialect and e["last"] >= limit]

    def save(self) -> None:
        rows = self.take()
        if rows is not None:
            self.write(rows)

    def take(self) -> Optional[list[dict]]:
        """What is left to save, or None. Call it where `record` is called;
        `write` may then run in another thread."""
        if self.path is None or not self.dirty:
            return None
        self.dirty = False
        return self.snapshot()

    def write(self, rows: list[dict]) -> None:
        try:
            self.path.parent.mkdir(parents=True, exist_ok=True)
            handle, temporary = tempfile.mkstemp(dir=self.path.parent, prefix=self.path.name)
            try:
                with os.fdopen(handle, "w", encoding="utf-8") as stream:
                    json.dump(rows, stream)
                os.replace(temporary, self.path)
            finally:
                if os.path.exists(temporary):
                    os.unlink(temporary)
        except OSError:
            self.dirty = True
            raise

    def _load(self, path: Path) -> None:
        try:
            for row in json.loads(path.read_text(encoding="utf-8")):
                key = Key(*(row[name] for name in Key._fields))
                self.entries[key] = {name: row[name] for name in ("count", "first", "last")}
        except (ValueError, KeyError, TypeError):
            # An unreadable file must not stop the server; keep it for inspection
            # instead of overwriting it at the next save.
            self.entries.clear()
            os.replace(path, path.with_name(path.name + ".unreadable"))
