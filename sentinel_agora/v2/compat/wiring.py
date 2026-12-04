"""Connects the call counter to the application.

Cheap on purpose: counting is a dictionary update, the machine comes from the
authentication that already ran, the connector version from what the connector
last declared (kept in memory, so unknown right after a restart, until it
declares again), and the file is written by a background task in a thread. No
database access.
"""

from __future__ import annotations

import asyncio
import logging
from datetime import datetime, timezone
from pathlib import Path
from typing import Optional

from . import adapter, counters

logger = logging.getLogger("agora.v2.compat")

FILE_NAME = "contract-calls.json"
MACHINE_KEY = "agora.machine"
VERSION_HEADER = b"x-agora-connector-version"
WEB_INTERFACE = "web-interface"
SAVE_EVERY_S = 60.0


def counter_for(database_path: Optional[str]) -> counters.CallCounter:
    """Saved next to the database; in memory only for an in-memory database."""
    if not database_path or ":memory:" in str(database_path):
        return counters.CallCounter()
    return counters.CallCounter(Path(database_path).parent / FILE_NAME)


def note_machine(request, name: str) -> None:
    scope = getattr(request, "scope", None)
    if scope is not None:
        scope[MACHINE_KEY] = name


def _versions(app) -> dict:
    found = getattr(app.state, "connector_versions", None)
    if found is None:
        found = app.state.connector_versions = {}
    return found


def note_version(request, machine: str, version: Optional[str]) -> None:
    app = getattr(request, "app", None)
    if version and getattr(app, "state", None) is not None:
        _versions(app)[machine] = version


class Observer:
    """The `observe` hook of the adapter."""

    def __init__(self, app):
        self.app = app

    def __call__(self, rule: adapter.RouteRule, scope: dict) -> None:
        calls = getattr(self.app.state, "calls", None)
        if calls is None:
            return
        machine = scope.get(MACHINE_KEY)
        sent = next((v.decode("latin-1") for k, v in scope.get("headers", ())
                     if k == VERSION_HEADER), None)
        calls.record(adapter.DIALECT_V2, rule.method, rule.old_path,
                     datetime.now(timezone.utc), machine,
                     sent or _versions(self.app).get(machine))


async def save(calls: counters.CallCounter) -> None:
    rows = calls.take()
    if rows is None:
        return
    try:
        await asyncio.to_thread(calls.write, rows)
    except OSError:
        logger.exception("call counter not saved")


async def save_loop(calls: counters.CallCounter, every_s: float = SAVE_EVERY_S) -> None:
    while True:
        await asyncio.sleep(every_s)
        await save(calls)
