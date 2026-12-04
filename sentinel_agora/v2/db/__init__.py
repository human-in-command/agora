"""The SQLite layer of Agora v2: one write connection, several read connections.

Each domain module (`machines`, `identities`, `threads`, `messages`,
`delivery`) carries its `SCHEMA` and its queries, as functions that receive the
`Database`. The routes contain no SQL.

The connection is in autocommit (`isolation_level=None`): a transaction is
opened explicitly with `transaction()`. All writes take the same lock,
otherwise the write of one request could fall into the transaction opened by
another (and leave with its ROLLBACK).

Reads (`fetchone`, `fetchall`) go through a SECOND connection, read-only
(`query_only`). In WAL, it only sees what is committed: before, a read made
during another coroutine's transaction (same connection) saw its uncommitted
writes: a message read then cancelled by ROLLBACK (measured by the audit). A
read made INSIDE a transaction goes through the connection `con` that
`transaction()` returns, never through `fetchone` (which would not see the
write in progress). `:memory:` database: a single connection (a second one
would open another, empty database).

The read connection is shared by all coroutines. An open statement (between
`execute` and `close`, several `await`) keeps the read transaction there, and
its snapshot: another read launched during that time does not see what has been
committed since: the message the request has just written is absent for it
(seen: two interface sends in error for a recorded message). `read_lock` makes
reads go one by one: each opens its transaction and sees every earlier commit.

Audit: `LECTEURS` read connections, taken from a queue. The rule above holds
per connection: a read takes a free connection, carries ONE statement on it
(execute, read, close) and only returns it to the queue after the close: no
open statement remains on it when another read takes it. Two reads can thus run
together on two connections, each in its own transaction. `rcon` stays the
first reader (`admin.py`, tests). `:memory:` database: still the single
connection, under `read_lock`.

A read statement holds in ONE pass through its connection's execution thread
(`_une`, `_toutes`: execute, read, close): before, three (one wait of the loop
each, ~3 ms per read on the loaded machine, for sheets of 54 reads). `revision`
counts changes (`revision.py`); `index_perf` sets the indexes of probed reads.
"""

import asyncio
from contextlib import asynccontextmanager
from pathlib import Path
import time
from typing import Optional

import aiosqlite

from . import index_perf, schema
from .revision import Revision
from .. import telemetry

# Measured on a copy under 8 concurrent "For You" computations: a short read waited
# 34 ms at the 90th percentile with 3 connections, 5 ms with 5 (no gain beyond).
LECTEURS = 5
# One more read connection, kept for the short lookups every request starts with
# (who is calling). They used to queue behind the heavy list reads of the others,
# and so did the sending of a message and the opening of a thread.
LECTEUR_RAPIDE = 1
# In-memory pages per connection: 8 MB (the default is 2 MB, which the first
# read of a new connection pays cold) and the file read through mmap (128 MB)
# rather than copied page by page. Measured on a copy of the database: replayed
# SQL -20 to -35 %. No `synchronous = NORMAL`.
_PRAGMAS_PERF = ("PRAGMA mmap_size = 134217728", "PRAGMA cache_size = -8000")


def _une(con, sql: str, params):
    cur = con.execute(sql, params)
    try:
        return cur.fetchone()
    finally:
        # An unfinished statement would keep the read transaction open (frozen
        # snapshot, blocked WAL checkpoint).
        cur.close()


def _toutes(con, sql: str, params):
    cur = con.execute(sql, params)
    try:
        return cur.fetchall()
    finally:
        cur.close()


class Database:
    def __init__(self, path: str, code_file: Optional[Path] = None):
        """`code_file`: the interface code file from before v34
        (`interface.code_path(config)`), which migration 33 -> 34 takes over.
        Every caller that opens the production database passes it; without it,
        a v33 database migrates without taking over the code.
        """
        self.path = path
        self.code_file = code_file
        self.con: Optional[aiosqlite.Connection] = None
        self.rcon: Optional[aiosqlite.Connection] = None
        self.lecteurs: list[aiosqlite.Connection] = []
        self._libres: Optional[asyncio.Queue] = None
        self._rapides: Optional[asyncio.Queue] = None
        self.write_lock = asyncio.Lock()
        self.read_lock = asyncio.Lock()
        self.schema_state: Optional[str] = None
        self.revision = Revision()
        self.memoire: dict = {}  # `revision.garder`
        self.in_flight: dict = {}  # `revision.garder`, computations under way

    async def connect(self) -> None:
        self.con = await aiosqlite.connect(self.path, isolation_level=None)
        self.con.row_factory = aiosqlite.Row
        await self.con.execute("PRAGMA journal_mode = WAL")
        await self.con.execute("PRAGMA foreign_keys = ON")
        await self.con.execute("PRAGMA busy_timeout = 5000")
        # What is deleted is zeroed in the file (cells, free pages): an erased
        # secret does not stay readable in free space. The default of Ubuntu's
        # libsqlite3 is already ON; set here so as not to depend on it.
        await self.con.execute("PRAGMA secure_delete = ON")
        for p in _PRAGMAS_PERF:
            await self.con.execute(p)
        try:
            async with self.write_lock:
                self.schema_state = await schema.ensure(self.con, self.code_file)
                await index_perf.poser(self.con)
                await self.revision.poser(self.con)
        except BaseException:
            # A refused database does not leave its connection (and its
            # aiosqlite thread) open: the process would never stop.
            await self.close()
            raise
        if self.path == ":memory:" or self.path.startswith("file::memory:"):
            self.rcon = self.con
            return
        try:
            for _ in range(LECTEURS + LECTEUR_RAPIDE):
                c = await aiosqlite.connect(self.path, isolation_level=None)
                self.lecteurs.append(c)
                c.row_factory = aiosqlite.Row
                await c.execute("PRAGMA foreign_keys = ON")
                await c.execute("PRAGMA busy_timeout = 5000")
                await c.execute("PRAGMA query_only = ON")
                for p in _PRAGMAS_PERF:
                    await c.execute(p)
        except BaseException:
            await self.close()
            raise
        self.rcon = self.lecteurs[0]
        self._libres = asyncio.Queue()
        for c in self.lecteurs[:LECTEURS]:
            self._libres.put_nowait(c)
        self._rapides = asyncio.Queue()
        for c in self.lecteurs[LECTEURS:]:
            self._rapides.put_nowait(c)

    async def close(self) -> None:
        # Each connection has its aiosqlite thread; a single reader left open
        # and the process never stops.
        lecteurs, self.lecteurs = self.lecteurs, []
        if self.rcon is not None and self.rcon is not self.con and self.rcon not in lecteurs:
            lecteurs.append(self.rcon)
        self.rcon = None
        self._libres = None
        self._rapides = None
        try:
            for c in lecteurs:
                try:
                    await c.close()
                except Exception:  # noqa: BLE001 — close the others anyway
                    pass
        finally:
            if self.con is not None:
                await self.con.close()
                self.con = None

    # -- read ----------------------------------------------------------

    @asynccontextmanager
    async def _lecteur(self, light: bool = False):
        """A read connection of one's own for the duration of one statement.
        Without a queue (`:memory:` database, or `rcon` set by hand by a test):
        `rcon`, under `read_lock`.
        """
        libres = self._rapides if light and self._rapides is not None else self._libres
        t0 = time.perf_counter()
        if libres is None:
            async with self.read_lock:
                telemetry.record_db_wait((time.perf_counter() - t0) * 1000.0, writing=False)
                yield self.rcon
            return
        c = await libres.get()
        telemetry.record_db_wait((time.perf_counter() - t0) * 1000.0, writing=False)
        try:
            yield c
        finally:
            libres.put_nowait(c)

    async def _lire(self, fonction, sql: str, params, light: bool = False):
        async with self._lecteur(light) as c:
            t0 = time.perf_counter()
            try:
                # `_execute` / `_conn`: the aiosqlite queue, whose version is
                # pinned (requirements.lock).
                return await c._execute(fonction, c._conn, sql, params)
            finally:
                telemetry.record_db_exec((time.perf_counter() - t0) * 1000.0, writing=False, sql=sql)

    async def fetchone(self, sql: str, params=(), light: bool = False) -> Optional[dict]:
        """`light`: a short indexed lookup, read on the connection kept for those
        (never a list or a scan: it would hold back the others)."""
        row = await self._lire(_une, sql, params, light)
        return dict(row) if row is not None else None

    async def fetchall(self, sql: str, params=()) -> list[dict]:
        return [dict(r) for r in await self._lire(_toutes, sql, params)]

    # -- write ---------------------------------------------------------

    async def write(self, sql: str, params=()) -> int:
        """A single-statement write; returns lastrowid."""
        t0 = time.perf_counter()
        async with self.write_lock:
            t1 = time.perf_counter()
            telemetry.record_db_wait((t1 - t0) * 1000.0, writing=True)
            try:
                cur = await self.con.execute(sql, params)
                return cur.lastrowid
            finally:
                self.revision.publier()
                telemetry.record_db_exec((time.perf_counter() - t1) * 1000.0, writing=True, sql=sql)

    @asynccontextmanager
    async def transaction(self):
        """`async with db.transaction() as con:`: BEGIN IMMEDIATE ... COMMIT,
        ROLLBACK on exception, under the write lock.
        """
        t0 = time.perf_counter()
        async with self.write_lock:
            t1 = time.perf_counter()
            telemetry.record_db_wait((t1 - t0) * 1000.0, writing=True)
            await self.con.execute("BEGIN IMMEDIATE")
            try:
                yield self.con
            except BaseException:
                await self.con.execute("ROLLBACK")
                raise
            else:
                await self.con.execute("COMMIT")
            finally:
                self.revision.publier()
                telemetry.record_db_exec((time.perf_counter() - t1) * 1000.0, writing=True, sql="TRANSACTION")
