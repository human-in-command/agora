"""Reversible database migrations, and their rehearsal on a copy.

A migration is a list of steps, each with an exact inverse, so `down` is not
written by hand: it is the inverses in reverse order. Rows written after `up`
survive `down`, converted back like the others; a value or key that did not
exist before and has no old spelling makes `down` fail without changing
anything.

Four kinds of step: rename a table, rename a column, convert the values of a
column (rebuilding the table when a constraint, default or partial index spells
them out) and rename the top-level keys of a JSON column. What users wrote is
never converted: only list columns and keys whose content the server chooses.

Template for a lot:

    MIGRATION = Migration(100, 101, (
        ConvertValues("threads", "state", values.forward("threads.state")),
        RenameJsonKeys("messages", "event_data", {"fil": "thread"}),
        RenameColumn("quotas", "fenetre", "window_name"),
        RenameTable("reveils", "wakeups"),
    ))

or `plan(...)`, which derives the first, third and fourth kinds from the tables
of names. Order matters: values and keys first, under the old names.

Rehearse on a copy of the real database before putting a migration in service:

    python -m sentinel_agora.v2.compat.migration module:MIGRATION path/to/agora.db

Limits: a trigger or view of ANOTHER table that spells out a converted value is
not rewritten; check for those when writing a lot.

Uses the standard `sqlite3` module, on a connection nothing else is using.
"""

from __future__ import annotations

import hashlib
import importlib
import json
import re
import sqlite3
import sys
import tempfile
from contextlib import closing
from dataclasses import dataclass
from pathlib import Path
from typing import Mapping, Optional

from . import names


class MigrationError(RuntimeError):
    pass


def _q(identifier: str) -> str:
    return '"' + identifier.replace('"', '""') + '"'


def _literal(text: str) -> str:
    return "'" + text.replace("'", "''") + "'"


def _columns(con, table: str) -> list[str]:
    """Stored columns (generated ones cannot be written)."""
    found = [r[1] for r in con.execute(f"PRAGMA table_xinfo({_q(table)})") if r[6] == 0]
    if not found:
        raise MigrationError(f"no table {table!r}")
    return found


def _bijective(mapping: Mapping[str, str]) -> dict[str, str]:
    changed = {old: new for old, new in mapping.items() if old != new}
    if len(set(mapping.values())) != len(mapping):
        raise MigrationError(f"mapping cannot be reversed: {dict(mapping)}")
    return changed


# --- SQL text ---------------------------------------------------------------

_TOKEN = re.compile(r"--[^\n]*|/\*.*?\*/|'(?:[^']|'')*'|\"(?:[^\"]|\"\")*\"|\w+|\s+|.", re.DOTALL)


def _significant(token: str) -> bool:
    return not (token.isspace() or token.startswith(("--", "/*")))


def rewrite_literals(sql: str, column: str, mapping: Mapping[str, str]) -> str:
    """Replaces the string literals that are values of `column` in a CREATE
    statement: anywhere in its own column definition, and elsewhere only in
    `column IN (...)` and `column = ...` comparisons. Comments are left alone."""
    tokens = _TOKEN.findall(sql)
    code = [i for i, t in enumerate(tokens) if _significant(t)]

    def word(position: int) -> str:
        return tokens[code[position]].strip('"').lower() if position < len(code) else ""

    def swap(position: int) -> None:
        token = tokens[code[position]]
        if token.startswith("'"):
            value = token[1:-1].replace("''", "'")
            if value in mapping:
                targets[code[position]] = _literal(mapping[value])

    targets: dict[int, str] = {}
    depth, item_start = 0, False
    in_definition = False
    is_table = word(0) == "create" and word(1) == "table"
    for position in range(len(code)):
        token = tokens[code[position]]
        if item_start:
            in_definition = word(position) == column.lower()
            item_start = False
        if token == "(":
            depth += 1
            item_start = is_table and depth == 1
        elif token == ")":
            depth -= 1
            if depth == 0:
                in_definition = False
        elif token == "," and depth == 1 and is_table:
            item_start = True
            in_definition = False
        if in_definition:
            swap(position)
        if word(position) == column.lower():
            after = position + 1
            negated = word(after) == "not" and word(after + 1) == "in"
            if negated or (word(after) == "in" and word(after + 1) == "("):
                after += 3 if negated else 2
                while after < len(code) and word(after) != ")":
                    swap(after)
                    after += 1
            else:
                while word(after) in ("=", "!", "<", ">", "is", "not"):
                    after += 1
                if after > position + 1 and after < len(code):
                    swap(after)
    for index, text in targets.items():
        tokens[index] = text
    return "".join(tokens)


def _find_unique_clause(tokens: list[str], columns: tuple[str, ...]) -> Optional[tuple[int, int]]:
    """Returns `(start, end)` token indices of `UNIQUE (col1, col2, ...)` in
    `tokens`, ignoring whitespace, comments and double quotes; None if absent."""
    code = [i for i, t in enumerate(tokens) if _significant(t)]
    wanted = [c.lower() for c in columns]

    def word(pos: int) -> str:
        return tokens[code[pos]].strip('"').lower() if pos < len(code) else ""

    for pos in range(len(code)):
        if word(pos) != "unique" or word(pos + 1) != "(":
            continue
        cur = pos + 2
        found: list[str] = []
        while cur < len(code) and word(cur) != ")":
            w = word(cur)
            if w != ",":
                found.append(w)
            cur += 1
        if cur < len(code) and found == wanted:
            return code[pos], code[cur] + 1
    return None


def _find_column_def(tokens: list[str], column: str) -> Optional[tuple[int, int]]:
    """Returns `(start, end)` token indices of a top-level column definition
    (including its trailing comma if any) inside `CREATE TABLE (...)`."""
    code = [i for i, t in enumerate(tokens) if _significant(t)]
    target = column.lower()
    depth = 0
    item_start_pos: Optional[int] = None
    for pos in range(len(code)):
        tok = tokens[code[pos]]
        if tok == "(":
            depth += 1
            if depth == 1:
                item_start_pos = pos + 1
        elif tok == ")":
            if depth == 1 and item_start_pos is not None and item_start_pos < pos:
                if tokens[code[item_start_pos]].strip('"').lower() == target:
                    return code[item_start_pos], code[pos]
            depth -= 1
        elif tok == "," and depth == 1 and item_start_pos is not None:
            if tokens[code[item_start_pos]].strip('"').lower() == target:
                # Include the comma and any whitespace immediately after it.
                end = code[pos] + 1
                while end < len(tokens) and tokens[end].isspace():
                    end += 1
                return code[item_start_pos], end
            item_start_pos = pos + 1
    return None


def rewrite_add_column_unique(sql: str, column: str, definition: str,
                              old_unique: tuple[str, ...],
                              new_unique: tuple[str, ...]) -> str:
    """Inserts `<column> <definition>,` right before `UNIQUE (<old_unique>)` and
    widens that constraint to `UNIQUE (<new_unique>)`."""
    tokens = _TOKEN.findall(sql)
    span = _find_unique_clause(tokens, old_unique)
    if span is None:
        raise MigrationError(f"UNIQUE {old_unique!r} not found in schema")
    start, end = span
    unique_cols = ", ".join(_q(c) for c in new_unique)
    replacement = f"{_q(column)} {definition}, UNIQUE ({unique_cols})"
    return "".join(tokens[:start]) + replacement + "".join(tokens[end:])


def rewrite_drop_column_unique(sql: str, column: str,
                               old_unique: tuple[str, ...],
                               new_unique: tuple[str, ...]) -> str:
    """Inverse of `rewrite_add_column_unique`: removes `<column>`'s definition
    and restores `UNIQUE (<old_unique>)` from `UNIQUE (<new_unique>)`."""
    tokens = _TOKEN.findall(sql)
    col_span = _find_column_def(tokens, column)
    if col_span is None:
        raise MigrationError(f"column {column!r} not found in schema")
    without_col = "".join(tokens[:col_span[0]]) + "".join(tokens[col_span[1]:])
    tokens2 = _TOKEN.findall(without_col)
    u_span = _find_unique_clause(tokens2, new_unique)
    if u_span is None:
        raise MigrationError(f"UNIQUE {new_unique!r} not found in schema")
    unique_cols = ", ".join(_q(c) for c in old_unique)
    return "".join(tokens2[:u_span[0]]) + f"UNIQUE ({unique_cols})" + "".join(tokens2[u_span[1]:])


def _find_check_in(tokens: list[str], column: str) -> Optional[tuple[list[int], int]]:
    """Finds `<column> IN ('a', 'b', ...)` inside a CREATE TABLE statement.
    Returns `(literal_code_positions, close_paren_code_pos)` or None."""
    code = [i for i, t in enumerate(tokens) if _significant(t)]
    target = column.lower()

    def word(pos: int) -> str:
        return tokens[code[pos]].strip('"').lower() if pos < len(code) else ""

    for pos in range(len(code)):
        if word(pos) != target or word(pos + 1) != "in" or word(pos + 2) != "(":
            continue
        cur = pos + 3
        literals: list[int] = []
        while cur < len(code) and word(cur) != ")":
            tok = tokens[code[cur]]
            if tok.startswith("'"):
                literals.append(cur)
            cur += 1
        if cur < len(code) and literals:
            return literals, cur
    return None


def rewrite_add_check_value(sql: str, column: str, value: str) -> str:
    """Appends `value` to `<column> IN (...)` in a CREATE TABLE statement."""
    tokens = _TOKEN.findall(sql)
    code = [i for i, t in enumerate(tokens) if _significant(t)]
    found = _find_check_in(tokens, column)
    if found is None:
        raise MigrationError(f"{column!r} IN (...) constraint not found in schema")
    literals, close_pos = found
    existing = [tokens[code[p]][1:-1].replace("''", "'") for p in literals]
    if value in existing:
        raise MigrationError(f"{column!r} CHECK already lists {value!r}")
    insert_at = code[close_pos]
    return "".join(tokens[:insert_at]) + f",{_literal(value)}" + "".join(tokens[insert_at:])


def rewrite_remove_check_value(sql: str, column: str, value: str) -> str:
    """Inverse of `rewrite_add_check_value`: removes `value` from `<column> IN (...)`."""
    tokens = _TOKEN.findall(sql)
    code = [i for i, t in enumerate(tokens) if _significant(t)]
    found = _find_check_in(tokens, column)
    if found is None:
        raise MigrationError(f"{column!r} IN (...) constraint not found in schema")
    literals, _ = found
    match_idx = next(
        (idx for idx, p in enumerate(literals)
         if tokens[code[p]][1:-1].replace("''", "'") == value),
        None,
    )
    if match_idx is None:
        raise MigrationError(f"{column!r} CHECK does not list {value!r}")
    if len(literals) == 1:
        raise MigrationError(f"{column!r} CHECK cannot become empty")
    pos = literals[match_idx]
    if match_idx > 0:
        start = code[pos - 1]
        end = code[pos] + 1
    else:
        start = code[pos]
        end = code[pos + 1] + 1
        while end < len(tokens) and tokens[end].isspace():
            end += 1
    return "".join(tokens[:start]) + "".join(tokens[end:])


def _rebuild_table(con, table: str, schema: list, create_sql: str,
                   copy_columns: list[str]) -> None:
    """Rebuilds `table` with `create_sql`, copying `copy_columns` (plus `rowid`
    when not WITHOUT ROWID), then restores indexes, triggers and sequence."""
    temporary = table + "__rebuild"
    create, found = re.subn(r"^(\s*CREATE\s+TABLE\s+)(\"[^\"]+\"|\w+)",
                            lambda m: m[1] + _q(temporary), create_sql, count=1,
                            flags=re.IGNORECASE)
    if not found:
        raise MigrationError(f"cannot read the definition of {table}")
    sequence = None
    if con.execute("SELECT 1 FROM sqlite_master WHERE name = 'sqlite_sequence'").fetchone():
        sequence = con.execute("SELECT seq FROM sqlite_sequence WHERE name = ?",
                               (table,)).fetchone()
    con.execute(create)
    targets = [_q(c) for c in copy_columns]
    if not re.search(r"\bWITHOUT\s+ROWID\b", create, re.IGNORECASE):
        targets.insert(0, "rowid")
    cols_sql = ", ".join(targets)
    con.execute(f"INSERT INTO {_q(temporary)} ({cols_sql}) SELECT {cols_sql} FROM {_q(table)}")
    con.execute(f"DROP TABLE {_q(table)}")
    con.execute(f"ALTER TABLE {_q(temporary)} RENAME TO {_q(table)}")
    for kind, _, sql in schema:
        if kind != "table":
            con.execute(sql)
    if sequence is not None:
        con.execute("DELETE FROM sqlite_sequence WHERE name = ?", (table,))
        con.execute("INSERT INTO sqlite_sequence (name, seq) VALUES (?, ?)",
                    (table, sequence[0]))


# --- steps ------------------------------------------------------------------


@dataclass(frozen=True)
class CreateTable:
    """Creates a new table and its indexes; reversed by `DropTable`."""

    table: str
    sql: str
    indexes: tuple[str, ...] = ()

    def inverse(self):
        return DropTable(self.table, self.sql, self.indexes)

    def apply(self, con) -> None:
        if self.table in _tables(con):
            raise MigrationError(f"table {self.table!r} already exists")
        con.execute(self.sql)
        for stmt in self.indexes:
            con.execute(stmt)


@dataclass(frozen=True)
class DropTable:
    """Inverse of `CreateTable`: drops the table when it holds no rows."""

    table: str
    sql: str
    indexes: tuple[str, ...] = ()

    def inverse(self):
        return CreateTable(self.table, self.sql, self.indexes)

    def apply(self, con) -> None:
        if self.table not in _tables(con):
            raise MigrationError(f"no table {self.table!r}")
        if con.execute(f"SELECT 1 FROM {_q(self.table)} LIMIT 1").fetchone():
            raise MigrationError(f"{self.table} is not empty")
        con.execute(f"DROP TABLE {_q(self.table)}")


@dataclass(frozen=True)
class AddColumn:
    """Adds a column with a default value; reversed by `DropColumn`."""

    table: str
    column: str
    definition: str

    def inverse(self):
        return DropColumn(self.table, self.column, self.definition)

    def apply(self, con) -> None:
        if self.column in _columns(con, self.table):
            raise MigrationError(f"{self.table}.{self.column} already exists")
        con.execute(f"ALTER TABLE {_q(self.table)} ADD COLUMN {_q(self.column)} {self.definition}")


@dataclass(frozen=True)
class DropColumn:
    """Inverse of `AddColumn`: drops the column if no non-default value exists."""

    table: str
    column: str
    definition: str

    def inverse(self):
        return AddColumn(self.table, self.column, self.definition)

    def apply(self, con) -> None:
        if self.column not in _columns(con, self.table):
            raise MigrationError(f"no column {self.table}.{self.column}")
        if con.execute(
            f"SELECT 1 FROM {_q(self.table)} WHERE {_q(self.column)} IS NOT NULL "
            f"AND {_q(self.column)} != '' LIMIT 1"
        ).fetchone():
            raise MigrationError(f"{self.table}.{self.column} holds non-default values")
        con.execute(f"ALTER TABLE {_q(self.table)} DROP COLUMN {_q(self.column)}")


@dataclass(frozen=True)
class AddColumnToUnique:
    """Rebuilds a table to add a column with a default and include it in a
    UNIQUE constraint; reversed by `DropColumnFromUnique`."""

    table: str
    column: str
    definition: str
    old_unique: tuple[str, ...]
    new_unique: tuple[str, ...]
    rebuilds_table: bool = True

    def inverse(self):
        return DropColumnFromUnique(
            self.table, self.column, self.definition, self.old_unique, self.new_unique)

    def apply(self, con) -> None:
        existing = _columns(con, self.table)
        if self.column in existing:
            raise MigrationError(f"{self.table}.{self.column} already exists")
        schema = con.execute(
            "SELECT type, name, sql FROM sqlite_master WHERE tbl_name = ? AND sql IS NOT NULL",
            (self.table,)).fetchall()
        table_sql = next(sql for kind, _, sql in schema if kind == "table")
        new_sql = rewrite_add_column_unique(
            table_sql, self.column, self.definition, self.old_unique, self.new_unique)
        _rebuild_table(con, self.table, schema, new_sql, existing)


@dataclass(frozen=True)
class DropColumnFromUnique:
    """Inverse of `AddColumnToUnique`: rebuilds the table without `column` and
    restores the narrower UNIQUE constraint, refusing if non-default rows exist."""

    table: str
    column: str
    definition: str
    old_unique: tuple[str, ...]
    new_unique: tuple[str, ...]
    rebuilds_table: bool = True

    def inverse(self):
        return AddColumnToUnique(
            self.table, self.column, self.definition, self.old_unique, self.new_unique)

    def apply(self, con) -> None:
        existing = _columns(con, self.table)
        if self.column not in existing:
            raise MigrationError(f"no column {self.table}.{self.column}")
        if con.execute(
            f"SELECT 1 FROM {_q(self.table)} WHERE {_q(self.column)} IS NOT NULL "
            f"AND {_q(self.column)} != '' LIMIT 1"
        ).fetchone():
            raise MigrationError(f"{self.table}.{self.column} holds non-default values")
        schema = con.execute(
            "SELECT type, name, sql FROM sqlite_master WHERE tbl_name = ? AND sql IS NOT NULL",
            (self.table,)).fetchall()
        table_sql = next(sql for kind, _, sql in schema if kind == "table")
        old_sql = rewrite_drop_column_unique(
            table_sql, self.column, self.old_unique, self.new_unique)
        kept = [c for c in existing if c != self.column]
        _rebuild_table(con, self.table, schema, old_sql, kept)


@dataclass(frozen=True)
class AddCheckValue:
    """Rebuilds a table to allow an additional literal in a `<column> IN (...)`
    CHECK constraint; reversed by `RemoveCheckValue`."""

    table: str
    column: str
    value: str
    rebuilds_table: bool = True

    def inverse(self):
        return RemoveCheckValue(self.table, self.column, self.value)

    def apply(self, con) -> None:
        existing = _columns(con, self.table)
        if self.column not in existing:
            raise MigrationError(f"no column {self.table}.{self.column}")
        schema = con.execute(
            "SELECT type, name, sql FROM sqlite_master WHERE tbl_name = ? AND sql IS NOT NULL",
            (self.table,)).fetchall()
        table_sql = next(sql for kind, _, sql in schema if kind == "table")
        new_sql = rewrite_add_check_value(table_sql, self.column, self.value)
        _rebuild_table(con, self.table, schema, new_sql, existing)


@dataclass(frozen=True)
class RemoveCheckValue:
    """Inverse of `AddCheckValue`: rebuilds the table without `value` in
    `<column> IN (...)`, refusing if any row holds `value`."""

    table: str
    column: str
    value: str
    rebuilds_table: bool = True

    def inverse(self):
        return AddCheckValue(self.table, self.column, self.value)

    def apply(self, con) -> None:
        existing = _columns(con, self.table)
        if self.column not in existing:
            raise MigrationError(f"no column {self.table}.{self.column}")
        if con.execute(
            f"SELECT 1 FROM {_q(self.table)} WHERE {_q(self.column)} = ? LIMIT 1",
            (self.value,),
        ).fetchone():
            raise MigrationError(f"{self.table}.{self.column} holds {self.value!r}")
        schema = con.execute(
            "SELECT type, name, sql FROM sqlite_master WHERE tbl_name = ? AND sql IS NOT NULL",
            (self.table,)).fetchall()
        table_sql = next(sql for kind, _, sql in schema if kind == "table")
        old_sql = rewrite_remove_check_value(table_sql, self.column, self.value)
        _rebuild_table(con, self.table, schema, old_sql, existing)

@dataclass(frozen=True)
class RenameTable:
    old: str
    new: str

    def inverse(self):
        return RenameTable(self.new, self.old)

    def apply(self, con) -> None:
        con.execute(f"ALTER TABLE {_q(self.old)} RENAME TO {_q(self.new)}")


@dataclass(frozen=True)
class RenameColumn:
    table: str
    old: str
    new: str

    def inverse(self):
        return RenameColumn(self.table, self.new, self.old)

    def apply(self, con) -> None:
        con.execute(f"ALTER TABLE {_q(self.table)} RENAME COLUMN {_q(self.old)} TO {_q(self.new)}")


@dataclass(frozen=True)
class ConvertValues:
    """`mapping` lists the values of the column, old to new; identity entries
    document values that stay."""

    table: str
    column: str
    mapping: Mapping[str, str]

    def inverse(self):
        _bijective(self.mapping)
        return ConvertValues(self.table, self.column,
                             {new: old for old, new in self.mapping.items()})

    def apply(self, con) -> None:
        changed = _bijective(self.mapping)
        if self.column not in _columns(con, self.table):
            raise MigrationError(f"no column {self.table}.{self.column}")
        if not changed:
            return
        # A row already holding a target value would be indistinguishable from a
        # converted one on the way back.
        for new in set(changed.values()) - set(changed):
            if con.execute(f"SELECT 1 FROM {_q(self.table)} WHERE {_q(self.column)} = ? LIMIT 1",
                           (new,)).fetchone():
                raise MigrationError(f"{self.table}.{self.column} already holds {new!r}")
        cases = " ".join(f"WHEN {_literal(o)} THEN {_literal(n)}" for o, n in changed.items())
        expression = f"CASE {_q(self.column)} {cases} ELSE {_q(self.column)} END"
        schema = con.execute(
            "SELECT type, name, sql FROM sqlite_master WHERE tbl_name = ? AND sql IS NOT NULL",
            (self.table,)).fetchall()
        rewritten = {name: rewrite_literals(sql, self.column, changed) for _, name, sql in schema}
        if all(rewritten[name] == sql for _, name, sql in schema):
            where = ", ".join(_literal(o) for o in changed)
            con.execute(f"UPDATE {_q(self.table)} SET {_q(self.column)} = {expression} "
                        f"WHERE {_q(self.column)} IN ({where})")
        else:
            self._rebuild(con, schema, rewritten, expression)

    def _rebuild(self, con, schema, rewritten, expression) -> None:
        """The procedure SQLite documents to change a constraint: new table,
        copy, drop, rename; then indexes, triggers and the id sequence."""
        temporary = self.table + "__rebuild"
        create = next(rewritten[name] for kind, name, _ in schema if kind == "table")
        create, found = re.subn(r"^(\s*CREATE\s+TABLE\s+)(\"[^\"]+\"|\w+)",
                                lambda m: m[1] + _q(temporary), create, count=1,
                                flags=re.IGNORECASE)
        if not found:
            raise MigrationError(f"cannot read the definition of {self.table}")
        sequence = None
        if con.execute("SELECT 1 FROM sqlite_master WHERE name = 'sqlite_sequence'").fetchone():
            sequence = con.execute("SELECT seq FROM sqlite_sequence WHERE name = ?",
                                   (self.table,)).fetchone()
        con.execute(create)
        columns = _columns(con, self.table)
        targets = [_q(c) for c in columns]
        sources = [expression if c == self.column else _q(c) for c in columns]
        if not re.search(r"\bWITHOUT\s+ROWID\b", create, re.IGNORECASE):
            targets.insert(0, "rowid")
            sources.insert(0, "rowid")
        con.execute(f"INSERT INTO {_q(temporary)} ({', '.join(targets)}) "
                    f"SELECT {', '.join(sources)} FROM {_q(self.table)}")
        con.execute(f"DROP TABLE {_q(self.table)}")
        con.execute(f"ALTER TABLE {_q(temporary)} RENAME TO {_q(self.table)}")
        for kind, name, _ in schema:
            if kind != "table":
                con.execute(rewritten[name])
        if sequence is not None:
            con.execute("DELETE FROM sqlite_sequence WHERE name = ?", (self.table,))
            con.execute("INSERT INTO sqlite_sequence (name, seq) VALUES (?, ?)",
                        (self.table, sequence[0]))


@dataclass(frozen=True)
class RenameJsonKeys:
    """Top-level keys of the JSON objects stored in a column."""

    table: str
    column: str
    mapping: Mapping[str, str]

    def inverse(self):
        _bijective(self.mapping)
        return RenameJsonKeys(self.table, self.column,
                              {new: old for old, new in self.mapping.items()})

    def apply(self, con) -> None:
        changed = _bijective(self.mapping)
        rows = con.execute(f"SELECT rowid, {_q(self.column)} FROM {_q(self.table)} "
                           f"WHERE {_q(self.column)} IS NOT NULL").fetchall()
        for rowid, text in rows:
            try:
                data = json.loads(text)
            except ValueError:
                raise MigrationError(
                    f"{self.table}.{self.column} row {rowid}: not JSON") from None
            if not isinstance(data, dict):
                continue
            # A target key already there would be taken for a renamed one on the way back.
            if (set(changed.values()) - set(changed)) & data.keys():
                raise MigrationError(
                    f"{self.table}.{self.column} row {rowid}: new key already present")
            if not changed.keys() & data.keys():
                continue
            out = {changed.get(k, k): v for k, v in data.items()}
            con.execute(f"UPDATE {_q(self.table)} SET {_q(self.column)} = ? WHERE rowid = ?",
                        (json.dumps(out, ensure_ascii=False), rowid))


@dataclass(frozen=True)
class Migration:
    from_version: int
    to_version: int
    steps: tuple

    def up(self, con: sqlite3.Connection) -> None:
        self._run(con, self.steps, self.from_version, self.to_version)

    def down(self, con: sqlite3.Connection) -> None:
        inverses = tuple(step.inverse() for step in reversed(self.steps))
        self._run(con, inverses, self.to_version, self.from_version)

    @staticmethod
    def _run(con, steps, expected: int, result: int) -> None:
        """All steps or none, in one transaction."""
        found = con.execute("PRAGMA user_version").fetchone()[0]
        if found != expected:
            raise MigrationError(f"database is at version {found}, expected {expected}")
        previous = con.isolation_level
        con.isolation_level = None
        foreign_keys = con.execute("PRAGMA foreign_keys").fetchone()[0]
        legacy = con.execute("PRAGMA legacy_alter_table").fetchone()[0]
        try:
            con.execute("PRAGMA foreign_keys = OFF")
            con.execute("BEGIN IMMEDIATE")
            try:
                violations = len(con.execute("PRAGMA foreign_key_check").fetchall())
                before_counts = _counts(con)
                added_tables = {s.table for s in steps if isinstance(s, CreateTable)}
                dropped_tables = {s.table for s in steps if isinstance(s, DropTable)}
                for step in steps:
                    # A rebuild must not rewrite references to the table it drops;
                    # a real rename must.
                    rebuild = isinstance(step, ConvertValues) or getattr(step, "rebuilds_table", False)
                    con.execute(f"PRAGMA legacy_alter_table = {'ON' if rebuild else 'OFF'}")
                    step.apply(con)
                after_counts = _counts(con)
                kept_before = sorted(v for t, v in before_counts.items() if t not in dropped_tables)
                kept_after = sorted(v for t, v in after_counts.items() if t not in added_tables)
                if kept_after != kept_before:
                    raise MigrationError("row counts changed")
                if len(con.execute("PRAGMA foreign_key_check").fetchall()) > violations:
                    raise MigrationError("new foreign key violations")
                con.execute(f"PRAGMA user_version = {int(result)}")
                con.execute("COMMIT")
            except BaseException:
                con.execute("ROLLBACK")
                raise
        finally:
            con.execute(f"PRAGMA legacy_alter_table = {int(legacy)}")
            con.execute(f"PRAGMA foreign_keys = {int(foreign_keys)}")
            con.isolation_level = previous


def plan(from_version: int, to_version: int, columns_by_table: Mapping[str, list[str]],
         json_keys: Optional[Mapping[tuple[str, str], Mapping[str, str]]] = None) -> Migration:
    """The migration of the tables given (old names, with their columns) as the
    tables of names declare it. `json_keys` maps `(table, column)` to its key
    renames: those are chosen lot by lot."""
    domains = names.load()["value_domains"]
    converted, keys, columns, tables = [], [], [], []
    for table, present in columns_by_table.items():
        for column in present:
            mapping = domains.get(f"{table}.{column}")
            if mapping:
                converted.append(ConvertValues(table, column, mapping))
        # A name freed by one rename may be taken by another: free it first.
        renames = [(c, names.column_name(table, c)) for c in present]
        renames = [(old, new) for old, new in renames if old != new]
        renames.sort(key=lambda pair: pair[0] in {new for _, new in renames}, reverse=True)
        columns += [RenameColumn(table, old, new) for old, new in renames]
        if names.table_name(table) != table:
            tables.append(RenameTable(table, names.table_name(table)))
    for (table, column), mapping in (json_keys or {}).items():
        keys.append(RenameJsonKeys(table, column, mapping))
    return Migration(from_version, to_version, tuple(converted + keys + columns + tables))


# --- rehearsal --------------------------------------------------------------

def _tables(con) -> list[str]:
    return [r[0] for r in con.execute(
        "SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'")]


def _counts(con) -> dict[str, int]:
    return {t: con.execute(f"SELECT count(*) FROM {_q(t)}").fetchone()[0] for t in _tables(con)}


def _canonical_json(value):
    try:
        return json.dumps(json.loads(value), sort_keys=True, ensure_ascii=False)
    except (ValueError, TypeError):
        return value


def fingerprint(con, json_columns: frozenset = frozenset()) -> dict[tuple[str, str], str]:
    """One hash per column, of its values in rowid-independent order. JSON
    columns are compared as data, not as text."""
    out = {}
    for table in _tables(con):
        for column in _columns(con, table):
            digests = []
            for (value,) in con.execute(f"SELECT {_q(column)} FROM {_q(table)}"):
                if (table, column) in json_columns and value is not None:
                    value = _canonical_json(value)
                digests.append(hashlib.sha256(repr(value).encode("utf-8")).digest())
            out[(table, column)] = hashlib.sha256(b"".join(sorted(digests))).hexdigest()
    return out


def schema_snapshot(con) -> list[str]:
    """The schema as text, ignoring the quoting and spacing ALTER introduces."""
    out = []
    for (sql,) in con.execute("SELECT sql FROM sqlite_master WHERE sql IS NOT NULL"):
        tokens = [t.strip('"') for t in _TOKEN.findall(sql) if _significant(t)]
        out.append(" ".join(tokens))
    return sorted(out)


def _follow(migration: Migration, table: str, column: str) -> tuple[str, str, bool]:
    """Where a column of the old schema ends up, and whether its content changes."""
    changes = False
    for step in migration.steps:
        if isinstance(step, RenameTable) and step.old == table:
            table = step.new
        elif isinstance(step, RenameColumn) and (step.table, step.old) == (table, column):
            column = step.new
        elif isinstance(step, (ConvertValues, RenameJsonKeys)):
            if (step.table, step.column) == (table, column):
                changes = True
    return table, column, changes


def rehearse(database: Path, migration: Migration, workdir: Optional[Path] = None) -> dict:
    """Up then down on a copy; the database itself is only read. Raises
    MigrationError on any difference."""
    json_columns = frozenset((s.table, s.column) for s in migration.steps
                             if isinstance(s, RenameJsonKeys))
    with tempfile.TemporaryDirectory(dir=workdir) as directory:
        copy = Path(directory) / "rehearsal.db"
        source_uri = Path(database).resolve().as_uri() + "?mode=ro"
        with closing(sqlite3.connect(source_uri, uri=True)) as source, \
                closing(sqlite3.connect(copy)) as con:
            source.backup(con)
            before_schema = schema_snapshot(con)
            before = fingerprint(con, json_columns)
            migration.up(con)
            after = fingerprint(con)
            untouched = 0
            for (table, column), digest in before.items():
                new_table, new_column, changes = _follow(migration, table, column)
                if changes or table.startswith("sqlite_"):
                    continue
                if after.get((new_table, new_column)) != digest:
                    raise MigrationError(
                        f"up changed {table}.{column} (now {new_table}.{new_column})")
                untouched += 1
            migration.down(con)
            if fingerprint(con, json_columns) != before:
                raise MigrationError("down did not restore the content")
            if schema_snapshot(con) != before_schema:
                raise MigrationError("down did not restore the schema")
    return {"columns": len(before), "untouched_columns": untouched}


def main(argv: list[str]) -> int:
    if len(argv) != 2 or ":" not in argv[0]:
        print("usage: python -m sentinel_agora.v2.compat.migration module:NAME database",
              file=sys.stderr)
        return 2
    module, name = argv[0].split(":", 1)
    migration = getattr(importlib.import_module(module), name)
    print(rehearse(Path(argv[1]), migration))
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
