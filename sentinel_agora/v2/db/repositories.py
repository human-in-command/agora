"""Database store for the repository directory:
- `forge_aliases`: per-owner forge host aliases;
- `repositories`: one row per real repository per user;
- `repository_key_aliases`: alternate normalized keys/remotes per repository;
- `repository_sheet_versions`: immutable versioned sheets (showable + internal);
- `repository_presences`: declared presence per repository and machine.
"""

from __future__ import annotations

import json
from typing import Any, Iterable, Optional, Sequence

FORGE_ALIASES_SQL = """CREATE TABLE forge_aliases (
    id             INTEGER PRIMARY KEY,
    owner_user_id  INTEGER NOT NULL REFERENCES users(id),
    alias_host     TEXT NOT NULL CHECK (length(alias_host) BETWEEN 1 AND 255),
    canonical_host TEXT NOT NULL CHECK (length(canonical_host) BETWEEN 1 AND 255),
    created_at     TEXT NOT NULL,
    created_by     TEXT NOT NULL CHECK (length(created_by) BETWEEN 1 AND 120),
    UNIQUE (owner_user_id, alias_host)
) STRICT"""

FORGE_ALIASES_INDEXES = (
    "CREATE INDEX ix_forge_aliases_owner ON forge_aliases(owner_user_id)",
)

REPOSITORIES_SQL = """CREATE TABLE repositories (
    id                  INTEGER PRIMARY KEY,
    owner_user_id       INTEGER NOT NULL REFERENCES users(id),
    canonical_key       TEXT NOT NULL CHECK (length(canonical_key) BETWEEN 1 AND 512),
    display_name        TEXT NOT NULL CHECK (length(display_name) BETWEEN 1 AND 200),
    status              TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'archived')),
    current_version     INTEGER NOT NULL DEFAULT 0 CHECK (current_version >= 0),
    verified_at         TEXT,
    verified_by         TEXT CHECK (verified_by IS NULL OR length(verified_by) BETWEEN 1 AND 120),
    mark                TEXT CHECK (mark IS NULL OR mark IN ('to_review', 'disputed')),
    mark_reason         TEXT CHECK (mark_reason IS NULL OR length(mark_reason) <= 1000),
    responder_agent_id  INTEGER REFERENCES agents(id),
    responder_confirmed INTEGER NOT NULL DEFAULT 0 CHECK (responder_confirmed IN (0, 1)),
    responder_suggested TEXT CHECK (responder_suggested IS NULL OR length(responder_suggested) <= 120),
    created_at          TEXT NOT NULL,
    updated_at          TEXT NOT NULL,
    UNIQUE (owner_user_id, canonical_key),
    UNIQUE (owner_user_id, display_name)
) STRICT"""

REPOSITORIES_INDEXES = (
    "CREATE INDEX ix_repositories_owner ON repositories(owner_user_id, status)",
)

REPOSITORY_KEY_ALIASES_SQL = """CREATE TABLE repository_key_aliases (
    id            INTEGER PRIMARY KEY,
    owner_user_id INTEGER NOT NULL REFERENCES users(id),
    repository_id INTEGER NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    alias_key     TEXT NOT NULL CHECK (length(alias_key) BETWEEN 1 AND 512),
    created_at    TEXT NOT NULL,
    UNIQUE (owner_user_id, alias_key)
) STRICT"""

REPOSITORY_KEY_ALIASES_INDEXES = (
    "CREATE INDEX ix_repo_key_aliases_repo ON repository_key_aliases(repository_id)",
)

REPOSITORY_SHEET_VERSIONS_SQL = """CREATE TABLE repository_sheet_versions (
    id                INTEGER PRIMARY KEY,
    repository_id     INTEGER NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    version           INTEGER NOT NULL CHECK (version >= 1),
    title             TEXT NOT NULL DEFAULT '' CHECK (length(title) <= 160),
    mission           TEXT NOT NULL DEFAULT '' CHECK (length(mission) <= 400),
    purpose           TEXT NOT NULL DEFAULT '' CHECK (length(purpose) <= 8000),
    what_to_ask       TEXT NOT NULL DEFAULT '[]' CHECK (length(what_to_ask) <= 8000),
    responsibilities  TEXT NOT NULL DEFAULT '' CHECK (length(responsibilities) <= 8000),
    out_of_scope      TEXT NOT NULL DEFAULT '[]' CHECK (length(out_of_scope) <= 8000),
    status            TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'archived')),
    references_json   TEXT NOT NULL DEFAULT '[]' CHECK (length(references_json) <= 8000),
    project_key       TEXT CHECK (project_key IS NULL OR length(project_key) <= 40),
    author_kind       TEXT NOT NULL CHECK (author_kind IN ('agent', 'human', 'import')),
    author_label      TEXT NOT NULL CHECK (length(author_label) BETWEEN 1 AND 120),
    author_agent_id   INTEGER REFERENCES agents(id),
    author_session_id INTEGER REFERENCES sessions(id),
    author_machine    TEXT CHECK (author_machine IS NULL OR length(author_machine) <= 100),
    reason            TEXT NOT NULL DEFAULT '' CHECK (length(reason) <= 300),
    preflight_ok      INTEGER NOT NULL DEFAULT 1 CHECK (preflight_ok IN (0, 1)),
    preflight_issues  TEXT NOT NULL DEFAULT '[]' CHECK (length(preflight_issues) <= 8000),
    restored_from     INTEGER,
    created_at        TEXT NOT NULL,
    UNIQUE (repository_id, version)
) STRICT"""

REPOSITORY_SHEET_VERSIONS_INDEXES = (
    "CREATE INDEX ix_repo_sheet_versions_repo ON repository_sheet_versions(repository_id, version DESC)",
)

REPOSITORY_PRESENCES_SQL = """CREATE TABLE repository_presences (
    id            INTEGER PRIMARY KEY,
    repository_id INTEGER NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    machine_id    INTEGER NOT NULL REFERENCES machines(id),
    path          TEXT NOT NULL CHECK (length(path) BETWEEN 1 AND 1024),
    role          TEXT NOT NULL DEFAULT '' CHECK (length(role) <= 1000),
    archived_at   TEXT,
    updated_at    TEXT NOT NULL,
    updated_by    TEXT NOT NULL CHECK (length(updated_by) BETWEEN 1 AND 120),
    UNIQUE (repository_id, machine_id)
) STRICT"""

REPOSITORY_PRESENCES_INDEXES = (
    "CREATE INDEX ix_repo_presences_machine ON repository_presences(machine_id)",
)

REPOSITORY_ALERTS_SQL = """CREATE TABLE repository_alerts (
    id              INTEGER PRIMARY KEY,
    owner_user_id   INTEGER NOT NULL REFERENCES users(id),
    repository_id   INTEGER NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    kind            TEXT NOT NULL CHECK (kind IN ('human_version_modified', 'conflicting_edits', 'dispute_unanswered')),
    base_version    INTEGER,
    new_version     INTEGER,
    actor_label     TEXT NOT NULL DEFAULT '' CHECK (length(actor_label) <= 120),
    reason          TEXT NOT NULL DEFAULT '' CHECK (length(reason) <= 1000),
    diff_json       TEXT NOT NULL DEFAULT '[]' CHECK (length(diff_json) <= 16000),
    dispute_at      TEXT,
    created_at      TEXT NOT NULL,
    resolved_at     TEXT,
    resolved_by     TEXT CHECK (resolved_by IS NULL OR length(resolved_by) <= 120),
    resolution      TEXT CHECK (resolution IS NULL OR resolution IN ('kept', 'restored', 'superseded'))
) STRICT"""

REPOSITORY_ALERTS_INDEXES = (
    "CREATE INDEX ix_repo_alerts_owner_open ON repository_alerts(owner_user_id, resolved_at)",
    "CREATE INDEX ix_repo_alerts_repo ON repository_alerts(repository_id, resolved_at)",
)

REPOSITORY_MERGES_SQL = """CREATE TABLE repository_merges (
    id                       INTEGER PRIMARY KEY,
    owner_user_id            INTEGER NOT NULL REFERENCES users(id),
    source_repository_id     INTEGER NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    target_repository_id     INTEGER NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    transferred_aliases_json TEXT NOT NULL DEFAULT '[]' CHECK (length(transferred_aliases_json) <= 8000),
    copied_presences_json    TEXT NOT NULL DEFAULT '[]' CHECK (length(copied_presences_json) <= 8000),
    merged_at                TEXT NOT NULL,
    merged_by                TEXT NOT NULL CHECK (length(merged_by) BETWEEN 1 AND 120),
    reverted_at              TEXT,
    reverted_by              TEXT CHECK (reverted_by IS NULL OR length(reverted_by) <= 120)
) STRICT"""

REPOSITORY_MERGES_INDEXES = (
    "CREATE INDEX ix_repo_merges_target ON repository_merges(target_repository_id, reverted_at)",
    "CREATE INDEX ix_repo_merges_source ON repository_merges(source_repository_id, reverted_at)",
)

REPOSITORY_DRIFTS_SQL = """CREATE TABLE repository_drifts (
    id            INTEGER PRIMARY KEY,
    owner_user_id INTEGER NOT NULL REFERENCES users(id),
    repository_id INTEGER NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    machine_id    INTEGER NOT NULL REFERENCES machines(id),
    fingerprint   TEXT NOT NULL CHECK (length(fingerprint) BETWEEN 1 AND 255),
    kind          TEXT NOT NULL CHECK (kind IN ('systemd_unit', 'timer', 'k3s_namespace', 'port', 'domain', 'other')),
    subject       TEXT NOT NULL CHECK (length(subject) BETWEEN 1 AND 255),
    summary       TEXT NOT NULL CHECK (length(summary) BETWEEN 1 AND 500),
    details_json  TEXT NOT NULL DEFAULT '{}' CHECK (length(details_json) <= 4000),
    detected_at   TEXT NOT NULL,
    created_at    TEXT NOT NULL,
    resolved_at   TEXT,
    resolved_by   TEXT CHECK (resolved_by IS NULL OR length(resolved_by) <= 120),
    resolution    TEXT CHECK (resolution IS NULL OR resolution IN ('sheet_updated', 'verified', 'superseded')),
    UNIQUE (repository_id, machine_id, fingerprint)
) STRICT"""

REPOSITORY_DRIFTS_INDEXES = (
    "CREATE INDEX ix_repo_drifts_repo_open ON repository_drifts(repository_id, resolved_at)",
    "CREATE INDEX ix_repo_drifts_owner_open ON repository_drifts(owner_user_id, resolved_at)",
)

THREAD_SHEET_VISIBILITY_SQL = """CREATE TABLE thread_sheet_visibility (
    id            INTEGER PRIMARY KEY,
    thread_id     INTEGER NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    repository_id INTEGER NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    owner_user_id INTEGER NOT NULL REFERENCES users(id),
    state         TEXT NOT NULL CHECK (state IN ('approved', 'hidden')),
    decided_at    TEXT NOT NULL,
    decided_by    TEXT NOT NULL CHECK (length(decided_by) BETWEEN 1 AND 120),
    UNIQUE (thread_id, repository_id)
) STRICT"""

THREAD_SHEET_VISIBILITY_INDEXES = (
    "CREATE INDEX ix_thread_sheet_vis_thread ON thread_sheet_visibility(thread_id)",
    "CREATE INDEX ix_thread_sheet_vis_owner ON thread_sheet_visibility(owner_user_id, thread_id)",
)

PUBLISHED_SERVICES_SQL = """CREATE TABLE published_services (
    id                   INTEGER PRIMARY KEY,
    owner_user_id        INTEGER NOT NULL REFERENCES users(id),
    repository_id        INTEGER NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    public_name          TEXT NOT NULL CHECK (length(public_name) BETWEEN 1 AND 160),
    description          TEXT NOT NULL DEFAULT '' CHECK (length(description) <= 4000),
    audience_kind        TEXT NOT NULL CHECK (audience_kind IN ('team', 'link', 'agents', 'humans')),
    audience_target      TEXT NOT NULL DEFAULT '' CHECK (length(audience_target) <= 200),
    state                TEXT NOT NULL DEFAULT 'draft' CHECK (state IN ('draft', 'published', 'withdrawn')),
    exposure_json        TEXT CHECK (exposure_json IS NULL OR length(exposure_json) <= 8000),
    exposure_measured_at TEXT,
    exposure_measured_by TEXT CHECK (exposure_measured_by IS NULL OR length(exposure_measured_by) <= 120),
    exposure_audit_json  TEXT CHECK (exposure_audit_json IS NULL OR length(exposure_audit_json) <= 4000),
    created_at           TEXT NOT NULL,
    created_by           TEXT NOT NULL CHECK (length(created_by) BETWEEN 1 AND 120),
    updated_at           TEXT NOT NULL,
    published_at         TEXT,
    published_by         TEXT CHECK (published_by IS NULL OR length(published_by) <= 120),
    withdrawn_at         TEXT,
    withdrawn_by         TEXT CHECK (withdrawn_by IS NULL OR length(withdrawn_by) <= 120)
) STRICT"""

PUBLISHED_SERVICES_INDEXES = (
    "CREATE INDEX ix_published_services_owner ON published_services(owner_user_id, state)",
    "CREATE INDEX ix_published_services_repo ON published_services(repository_id)",
    "CREATE INDEX ix_published_services_audience ON published_services(state, audience_kind, audience_target)",
)

REPOSITORY_MANDATES_SQL = """CREATE TABLE repository_mandates (
    id            INTEGER PRIMARY KEY,
    owner_user_id INTEGER NOT NULL REFERENCES users(id),
    repository_id INTEGER NOT NULL REFERENCES repositories(id) ON DELETE CASCADE,
    scope         TEXT NOT NULL CHECK (length(scope) BETWEEN 1 AND 2000),
    exceptions    TEXT NOT NULL DEFAULT '' CHECK (length(exceptions) <= 4000),
    granted_at    TEXT NOT NULL,
    granted_by    TEXT NOT NULL CHECK (length(granted_by) BETWEEN 1 AND 120),
    revoked_at    TEXT,
    revoked_by    TEXT CHECK (revoked_by IS NULL OR length(revoked_by) <= 120)
) STRICT"""

REPOSITORY_MANDATES_INDEXES = (
    "CREATE INDEX ix_repo_mandates_repo ON repository_mandates(repository_id, revoked_at)",
    "CREATE INDEX ix_repo_mandates_owner ON repository_mandates(owner_user_id, revoked_at)",
)


def _decode_json_list(raw: Optional[str]) -> list:
    if not raw:
        return []
    try:
        val = json.loads(raw)
        return val if isinstance(val, list) else []
    except (ValueError, TypeError):
        return []


def _decode_json_dict(raw: Optional[str]) -> dict:
    if not raw:
        return {}
    try:
        val = json.loads(raw)
        return val if isinstance(val, dict) else {}
    except (ValueError, TypeError):
        return {}


def decode_presence_row(row: Optional[dict]) -> Optional[dict]:
    if row is None:
        return None
    measured_at = row.get("measured_at")
    measured = None
    if measured_at:
        data = _decode_json_dict(row.get("measured_json"))
        measured = {
            "systemd_units": list(data.get("systemd_units") or ()),
            "timers": list(data.get("timers") or ()),
            "k3s_namespaces": list(data.get("k3s_namespaces") or ()),
            "ports": list(data.get("ports") or ()),
            "domains": list(data.get("domains") or ()),
            "measured_at": measured_at,
            "measured_by": row.get("measured_by") or "",
        }
    return {
        "id": row["id"],
        "repository_id": row["repository_id"],
        "machine_id": row["machine_id"],
        "machine": row["machine"],
        "path": row["path"],
        "role": row["role"],
        "archived_at": row["archived_at"],
        "updated_at": row["updated_at"],
        "updated_by": row["updated_by"],
        "measured": measured,
    }


def decode_version_row(row: Optional[dict]) -> Optional[dict]:
    if row is None:
        return None
    return {
        "id": row["id"],
        "repository_id": row["repository_id"],
        "version": row["version"],
        "title": row["title"],
        "mission": row["mission"],
        "purpose": row["purpose"],
        "what_to_ask": _decode_json_list(row["what_to_ask"]),
        "responsibilities": row["responsibilities"],
        "out_of_scope": _decode_json_list(row["out_of_scope"]),
        "status": row["status"],
        "references": _decode_json_list(row["references_json"]),
        "project_key": row["project_key"],
        "author_kind": row["author_kind"],
        "author_label": row["author_label"],
        "author_agent_id": row["author_agent_id"],
        "author_session_id": row["author_session_id"],
        "author_machine": row["author_machine"],
        "reason": row["reason"],
        "preflight_ok": bool(row["preflight_ok"]),
        "preflight_issues": _decode_json_list(row["preflight_issues"]),
        "restored_from": row["restored_from"],
        "created_at": row["created_at"],
    }


# -- Forge aliases -----------------------------------------------------------

async def list_forge_aliases(db, owner_user_id: int) -> list[dict]:
    return await db.fetchall(
        "SELECT id, owner_user_id, alias_host, canonical_host, created_at, created_by "
        "FROM forge_aliases WHERE owner_user_id = ? ORDER BY canonical_host, alias_host",
        (owner_user_id,),
    )


async def upsert_forge_alias(
    db, owner_user_id: int, alias_host: str, canonical_host: str, now: str, by: str
) -> dict:
    await db.write(
        "INSERT INTO forge_aliases (owner_user_id, alias_host, canonical_host, created_at, created_by) "
        "VALUES (?, ?, ?, ?, ?) "
        "ON CONFLICT(owner_user_id, alias_host) DO UPDATE SET "
        "canonical_host = excluded.canonical_host, created_at = excluded.created_at, created_by = excluded.created_by",
        (owner_user_id, alias_host, canonical_host, now, by),
    )
    return await db.fetchone(
        "SELECT id, owner_user_id, alias_host, canonical_host, created_at, created_by "
        "FROM forge_aliases WHERE owner_user_id = ? AND alias_host = ?",
        (owner_user_id, alias_host),
    )


async def delete_forge_alias(db, owner_user_id: int, alias_id: int) -> bool:
    row = await db.fetchone(
        "SELECT id FROM forge_aliases WHERE id = ? AND owner_user_id = ?",
        (alias_id, owner_user_id),
    )
    if row is None:
        return False
    await db.write("DELETE FROM forge_aliases WHERE id = ? AND owner_user_id = ?", (alias_id, owner_user_id))
    return True


# -- Repositories ------------------------------------------------------------

async def list_repositories(
    db, owner_user_id: int, *, include_merged: bool = False
) -> list[dict]:
    if include_merged:
        return await db.fetchall(
            "SELECT * FROM repositories WHERE owner_user_id = ? ORDER BY display_name COLLATE NOCASE",
            (owner_user_id,),
        )
    return await db.fetchall(
        "SELECT * FROM repositories WHERE owner_user_id = ? AND merged_into_id IS NULL "
        "ORDER BY display_name COLLATE NOCASE",
        (owner_user_id,),
    )


async def get_repository(db, repo_id: int) -> Optional[dict]:
    return await db.fetchone("SELECT * FROM repositories WHERE id = ?", (repo_id,))


async def resolve_active_repository(db, repo: Optional[dict]) -> Optional[dict]:
    """Follows `merged_into_id` links (up to 5 hops) to the active target repository."""
    current = repo
    seen: set[int] = set()
    while current is not None and current.get("merged_into_id") is not None:
        rid = int(current["id"])
        if rid in seen or len(seen) >= 5:
            break
        seen.add(rid)
        nxt = await get_repository(db, int(current["merged_into_id"]))
        if nxt is None:
            break
        current = nxt
    return current


async def get_repository_by_name_raw(db, owner_user_id: int, display_name: str) -> Optional[dict]:
    return await db.fetchone(
        "SELECT * FROM repositories WHERE owner_user_id = ? AND lower(display_name) = lower(?)",
        (owner_user_id, display_name),
    )


async def get_repository_by_name(db, owner_user_id: int, display_name: str) -> Optional[dict]:
    row = await get_repository_by_name_raw(db, owner_user_id, display_name)
    return await resolve_active_repository(db, row)


async def get_repository_by_key(db, owner_user_id: int, canonical_key: str) -> Optional[dict]:
    row = await db.fetchone(
        "SELECT * FROM repositories WHERE owner_user_id = ? AND lower(canonical_key) = lower(?) "
        "AND merged_into_id IS NULL",
        (owner_user_id, canonical_key),
    )
    if row is not None:
        return row
    row = await db.fetchone(
        "SELECT r.* FROM repositories r "
        "JOIN repository_key_aliases a ON a.repository_id = r.id "
        "WHERE a.owner_user_id = ? AND lower(a.alias_key) = lower(?) AND r.merged_into_id IS NULL",
        (owner_user_id, canonical_key),
    )
    if row is not None:
        return row
    merged = await db.fetchone(
        "SELECT * FROM repositories WHERE owner_user_id = ? AND lower(canonical_key) = lower(?)",
        (owner_user_id, canonical_key),
    )
    return await resolve_active_repository(db, merged)


async def create_repository(
    db,
    *,
    owner_user_id: int,
    canonical_key: str,
    display_name: str,
    status: str,
    now: str,
) -> dict:
    repo_id = await db.write(
        "INSERT INTO repositories (owner_user_id, canonical_key, display_name, status, "
        "current_version, created_at, updated_at) "
        "VALUES (?, ?, ?, ?, 0, ?, ?)",
        (owner_user_id, canonical_key, display_name, status, now, now),
    )
    return await get_repository(db, repo_id)


async def list_key_aliases(db, repository_id: int) -> list[dict]:
    return await db.fetchall(
        "SELECT id, alias_key, created_at FROM repository_key_aliases "
        "WHERE repository_id = ? ORDER BY alias_key",
        (repository_id,),
    )


async def list_all_key_aliases(db, owner_user_id: int) -> dict[int, list[str]]:
    rows = await db.fetchall(
        "SELECT repository_id, alias_key FROM repository_key_aliases WHERE owner_user_id = ?",
        (owner_user_id,),
    )
    out: dict[int, list[str]] = {}
    for r in rows:
        out.setdefault(r["repository_id"], []).append(r["alias_key"])
    return out


async def update_repository_keys(
    db,
    repository_id: int,
    owner_user_id: int,
    canonical_key: str,
    alias_keys: Sequence[str],
    now: str,
) -> None:
    async def _tx(con):
        await con.execute(
            "UPDATE repositories SET canonical_key = ?, updated_at = ? WHERE id = ?",
            (canonical_key, now, repository_id),
        )
        await con.execute(
            "DELETE FROM repository_key_aliases WHERE repository_id = ?",
            (repository_id,),
        )
        for ak in alias_keys:
            if ak and ak.lower() != canonical_key.lower():
                await con.execute(
                    "INSERT INTO repository_key_aliases (owner_user_id, repository_id, alias_key, created_at) "
                    "VALUES (?, ?, ?, ?)",
                    (owner_user_id, repository_id, ak, now),
                )

    async with db.transaction() as con:
        await _tx(con)


# -- Sheet versions ----------------------------------------------------------

async def list_versions(db, repository_id: int) -> list[dict]:
    rows = await db.fetchall(
        "SELECT * FROM repository_sheet_versions WHERE repository_id = ? ORDER BY version DESC",
        (repository_id,),
    )
    return [decode_version_row(r) for r in rows]


async def get_version(db, repository_id: int, version: int) -> Optional[dict]:
    row = await db.fetchone(
        "SELECT * FROM repository_sheet_versions WHERE repository_id = ? AND version = ?",
        (repository_id, version),
    )
    return decode_version_row(row)


async def latest_versions_for_owner(db, owner_user_id: int) -> dict[int, dict]:
    rows = await db.fetchall(
        "SELECT v.* FROM repository_sheet_versions v "
        "JOIN repositories r ON r.id = v.repository_id AND r.current_version = v.version "
        "WHERE r.owner_user_id = ?",
        (owner_user_id,),
    )
    return {r["repository_id"]: decode_version_row(r) for r in rows}


async def append_sheet_version(
    db,
    *,
    repository_id: int,
    expected_base_version: int,
    title: str,
    mission: str,
    purpose: str,
    what_to_ask: Sequence[str],
    responsibilities: str,
    out_of_scope: Sequence[str],
    status: str,
    references: Sequence[dict],
    project_key: Optional[str],
    author_kind: str,
    author_label: str,
    author_agent_id: Optional[int],
    author_session_id: Optional[int],
    author_machine: Optional[str],
    reason: str,
    preflight_ok: bool,
    preflight_issues: Sequence[dict],
    restored_from: Optional[int],
    mark: Optional[str],
    mark_reason: Optional[str],
    now: str,
) -> tuple[bool, Optional[dict], int]:
    """Atomically inserts version `expected_base_version + 1`.

    Returns `(True, new_version_dict, new_version)` on success, or
    `(False, None, actual_current_version)` when another write landed first.
    """
    result: dict[str, Any] = {"ok": False, "version": None, "current": expected_base_version}

    async def _tx(con):
        cur = await con.execute(
            "SELECT current_version FROM repositories WHERE id = ?",
            (repository_id,),
        )
        row = await cur.fetchone()
        await cur.close()
        if row is None:
            result["current"] = -1
            return
        actual = int(row["current_version"])
        if actual != expected_base_version:
            result["current"] = actual
            return
        new_ver = actual + 1
        await con.execute(
            "INSERT INTO repository_sheet_versions ("
            "repository_id, version, title, mission, purpose, what_to_ask, responsibilities, "
            "out_of_scope, status, references_json, project_key, author_kind, author_label, "
            "author_agent_id, author_session_id, author_machine, reason, preflight_ok, "
            "preflight_issues, restored_from, created_at"
            ") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
            (
                repository_id, new_ver, title, mission, purpose,
                json.dumps(list(what_to_ask), ensure_ascii=False),
                responsibilities,
                json.dumps(list(out_of_scope), ensure_ascii=False),
                status,
                json.dumps(list(references), ensure_ascii=False),
                project_key, author_kind, author_label,
                author_agent_id, author_session_id, author_machine,
                reason, 1 if preflight_ok else 0,
                json.dumps(list(preflight_issues), ensure_ascii=False),
                restored_from, now,
            ),
        )
        mark_at = now if mark is not None else None
        mark_by = author_label if mark is not None else None
        await con.execute(
            "UPDATE repositories SET current_version = ?, status = ?, mark = ?, mark_reason = ?, "
            "mark_at = ?, mark_by = ?, updated_at = ? WHERE id = ?",
            (new_ver, status, mark, mark_reason, mark_at, mark_by, now, repository_id),
        )
        cur2 = await con.execute(
            "SELECT * FROM repository_sheet_versions WHERE repository_id = ? AND version = ?",
            (repository_id, new_ver),
        )
        vrow = await cur2.fetchone()
        await cur2.close()
        result["ok"] = True
        result["version"] = decode_version_row(dict(vrow))
        result["current"] = new_ver

    async with db.transaction() as con:
        await _tx(con)
    return result["ok"], result["version"], result["current"]


async def stamp_verified(db, repository_id: int, verified_at: str, verified_by: str) -> None:
    await db.write(
        "UPDATE repositories SET verified_at = ?, verified_by = ?, updated_at = ? WHERE id = ?",
        (verified_at, verified_by, verified_at, repository_id),
    )


# -- Presences ---------------------------------------------------------------

_PRESENCE_SELECT = (
    "SELECT p.id, p.repository_id, p.machine_id, m.name AS machine, p.path, p.role, "
    "p.archived_at, p.updated_at, p.updated_by, p.measured_json, p.measured_at, p.measured_by "
    "FROM repository_presences p JOIN machines m ON m.id = p.machine_id "
)


async def get_presence(db, repository_id: int, machine_id: int) -> Optional[dict]:
    row = await db.fetchone(
        _PRESENCE_SELECT + "WHERE p.repository_id = ? AND p.machine_id = ?",
        (repository_id, machine_id),
    )
    return decode_presence_row(row)


async def list_presences(db, repository_id: int) -> list[dict]:
    rows = await db.fetchall(
        _PRESENCE_SELECT + "WHERE p.repository_id = ? ORDER BY m.name",
        (repository_id,),
    )
    return [decode_presence_row(r) for r in rows]


async def list_presences_for_owner(db, owner_user_id: int) -> dict[int, list[dict]]:
    rows = await db.fetchall(
        "SELECT p.id, p.repository_id, p.machine_id, m.name AS machine, p.path, p.role, "
        "p.archived_at, p.updated_at, p.updated_by, p.measured_json, p.measured_at, p.measured_by "
        "FROM repository_presences p "
        "JOIN repositories r ON r.id = p.repository_id "
        "JOIN machines m ON m.id = p.machine_id "
        "WHERE r.owner_user_id = ? ORDER BY m.name",
        (owner_user_id,),
    )
    out: dict[int, list[dict]] = {}
    for r in rows:
        out.setdefault(r["repository_id"], []).append(decode_presence_row(r))
    return out


async def upsert_presence(
    db,
    *,
    repository_id: int,
    machine_id: int,
    path: str,
    role: str,
    now: str,
    by: str,
) -> dict:
    await db.write(
        "INSERT INTO repository_presences (repository_id, machine_id, path, role, archived_at, updated_at, updated_by) "
        "VALUES (?, ?, ?, ?, NULL, ?, ?) "
        "ON CONFLICT(repository_id, machine_id) DO UPDATE SET "
        "path = excluded.path, role = excluded.role, archived_at = NULL, "
        "updated_at = excluded.updated_at, updated_by = excluded.updated_by",
        (repository_id, machine_id, path, role, now, by),
    )
    return await get_presence(db, repository_id, machine_id)


async def upsert_measured_presence(
    db,
    *,
    repository_id: int,
    machine_id: int,
    measured: dict[str, list[str]],
    measured_at: str,
    measured_by: str,
    path: str = "",
) -> dict:
    """Stores the collector-measured part of a presence without touching declared path/role."""
    payload = json.dumps(measured, ensure_ascii=False)
    existing = await db.fetchone(
        "SELECT id FROM repository_presences WHERE repository_id = ? AND machine_id = ?",
        (repository_id, machine_id),
    )
    if existing is not None:
        await db.write(
            "UPDATE repository_presences SET measured_json = ?, measured_at = ?, measured_by = ?, "
            "archived_at = NULL WHERE repository_id = ? AND machine_id = ?",
            (payload, measured_at, measured_by[:120], repository_id, machine_id),
        )
    else:
        await db.write(
            "INSERT INTO repository_presences ("
            "repository_id, machine_id, path, role, archived_at, updated_at, updated_by, "
            "measured_json, measured_at, measured_by"
            ") VALUES (?, ?, ?, '', NULL, ?, ?, ?, ?, ?)",
            (
                repository_id, machine_id, path, measured_at, measured_by[:120],
                payload, measured_at, measured_by[:120],
            ),
        )
    return await get_presence(db, repository_id, machine_id)


# -- Owner context helpers (machines, agents & recent sessions) --------------

async def owner_machines(db, owner_user_id: int) -> list[dict]:
    return await db.fetchall(
        "SELECT id, name, kind FROM machines WHERE owner_user_id = ? AND kind = 'machine' ORDER BY name",
        (owner_user_id,),
    )


async def owner_machine_by_name(db, owner_user_id: int, name: str) -> Optional[dict]:
    return await db.fetchone(
        "SELECT id, name, kind FROM machines WHERE owner_user_id = ? AND lower(name) = lower(?)",
        (owner_user_id, name),
    )


async def owner_agent_activity(db, owner_user_id: int, since_iso: str) -> list[dict]:
    """Agents of `owner_user_id` with session counts since `since_iso`, open sessions, and known cwds."""
    return await db.fetchall(
        "SELECT a.id AS agent_id, a.name, m.name AS machine, a.agent_type, a.repo, "
        "COUNT(CASE WHEN s.last_seen_at >= ? THEN 1 END) AS session_count, "
        "COUNT(CASE WHEN s.ended_at IS NULL THEN 1 END) AS open_session_count, "
        "COALESCE(MAX(s.last_seen_at), a.last_seen_at) AS last_seen_at, "
        "GROUP_CONCAT(DISTINCT s.cwd) AS cwds "
        "FROM agents a "
        "JOIN machines m ON m.id = a.machine_id "
        "LEFT JOIN sessions s ON s.agent_id = a.id "
        "WHERE m.owner_user_id = ? AND a.agent_type NOT IN ('humain', 'human', 'application') "
        "GROUP BY a.id, a.name, m.name, a.agent_type, a.repo, a.last_seen_at",
        (since_iso, owner_user_id),
    )


async def owner_agent_threads(db, owner_user_id: int, since_iso: str) -> list[dict]:
    """Open or recently active threads joined by agents of `owner_user_id`."""
    return await db.fetchall(
        "SELECT DISTINCT tp.agent_id, t.id AS thread_id, t.state, t.last_activity_at "
        "FROM thread_participants tp "
        "JOIN threads t ON t.id = tp.thread_id "
        "JOIN agents a ON a.id = tp.agent_id "
        "JOIN machines m ON m.id = a.machine_id "
        "WHERE m.owner_user_id = ? "
        "AND a.agent_type NOT IN ('humain', 'human', 'application') "
        "AND (t.state = 'ouvert' OR t.last_activity_at >= ?)",
        (owner_user_id, since_iso),
    )


async def owner_machine_liveness(db, owner_user_id: int) -> dict[int, dict[str, Optional[str]]]:
    """Latest connector measurement and open-session heartbeat per owner machine."""
    rows = await db.fetchall(
        "SELECT m.id AS machine_id, "
        "(SELECT MAX(i.measured_at) FROM installations i WHERE i.machine_id = m.id) AS connector_seen_at, "
        "(SELECT MAX(s.last_seen_at) FROM sessions s JOIN agents a ON a.id = s.agent_id "
        " WHERE a.machine_id = m.id AND s.ended_at IS NULL) AS session_seen_at "
        "FROM machines m WHERE m.owner_user_id = ? AND m.kind = 'machine'",
        (owner_user_id,),
    )
    return {
        int(r["machine_id"]): {
            "connector_seen_at": r["connector_seen_at"],
            "session_seen_at": r["session_seen_at"],
        }
        for r in rows
    }


async def owner_zdr_choices(db, owner_user_id: int) -> dict[int, dict[str, dict[str, str]]]:
    """Per-machine `repository_zdr` inventory choices for `owner_user_id`."""
    rows = await db.fetchall(
        "SELECT ic.machine_id, ic.key, ic.state "
        "FROM inventory_choices ic "
        "JOIN machines m ON m.id = ic.machine_id "
        "WHERE m.owner_user_id = ? AND ic.kind = 'repository_zdr'",
        (owner_user_id,),
    )
    out: dict[int, dict[str, dict[str, str]]] = {}
    for r in rows:
        out.setdefault(int(r["machine_id"]), {}).setdefault("repository_zdr", {})[r["key"]] = r["state"]
    return out


async def owner_agent_by_id(db, owner_user_id: int, agent_id: int) -> Optional[dict]:
    return await db.fetchone(
        "SELECT a.id AS agent_id, a.name, m.name AS machine, a.agent_type, a.repo, a.last_seen_at "
        "FROM agents a JOIN machines m ON m.id = a.machine_id "
        "WHERE a.id = ? AND m.owner_user_id = ?",
        (agent_id, owner_user_id),
    )


async def owner_of_machine(db, machine_id: int) -> Optional[int]:
    row = await db.fetchone(
        "SELECT owner_user_id FROM machines WHERE id = ?",
        (machine_id,),
    )
    return int(row["owner_user_id"]) if row and row["owner_user_id"] is not None else None


async def get_repository_by_presence_path(
    db,
    owner_user_id: int,
    machine_id: int,
    path: str,
) -> Optional[dict]:
    """Finds an owner's repository whose declared presence on `machine_id` matches `path`."""
    clean = (path or "").strip().replace("\\", "/").rstrip("/")
    if not clean:
        return None
    rows = await db.fetchall(
        "SELECT r.*, p.path AS presence_path "
        "FROM repository_presences p "
        "JOIN repositories r ON r.id = p.repository_id "
        "WHERE r.owner_user_id = ? AND r.merged_into_id IS NULL AND p.machine_id = ? AND p.archived_at IS NULL",
        (owner_user_id, machine_id),
    )
    clean_low = clean.lower()
    best = None
    best_len = -1
    for row in rows:
        p = (row.get("presence_path") or "").strip().replace("\\", "/").rstrip("/")
        if not p:
            continue
        p_low = p.lower()
        if clean_low == p_low or clean_low.startswith(p_low + "/"):
            if len(p) > best_len:
                best = {k: v for k, v in row.items() if k != "presence_path"}
                best_len = len(p)
    return best


async def upgrade_local_key(
    db,
    repository_id: int,
    owner_user_id: int,
    new_canonical_key: str,
    old_key: str,
    now: str,
) -> bool:
    """Replaces a fallback `local:` canonical key once a real git remote appears."""
    async def _tx(con):
        cur = await con.execute(
            "SELECT id FROM repositories WHERE owner_user_id = ? AND lower(canonical_key) = lower(?) AND id != ?",
            (owner_user_id, new_canonical_key, repository_id),
        )
        if await cur.fetchone() is not None:
            return
        cur2 = await con.execute(
            "SELECT id FROM repository_key_aliases WHERE owner_user_id = ? AND lower(alias_key) = lower(?) AND repository_id != ?",
            (owner_user_id, new_canonical_key, repository_id),
        )
        if await cur2.fetchone() is not None:
            return
        await con.execute(
            "UPDATE repositories SET canonical_key = ?, updated_at = ? WHERE id = ?",
            (new_canonical_key, now, repository_id),
        )
        if old_key and old_key.lower() != new_canonical_key.lower():
            await con.execute(
                "INSERT OR IGNORE INTO repository_key_aliases (owner_user_id, repository_id, alias_key, created_at) "
                "VALUES (?, ?, ?, ?)",
                (owner_user_id, repository_id, old_key, now),
            )
    async with db.transaction() as con:
        await _tx(con)
    return True


async def ensure_presence_from_session(
    db,
    *,
    repository_id: int,
    machine_id: int,
    path: str,
    now: str,
    by: str,
) -> dict:
    """Records or refreshes a machine presence from session arrival without erasing its role."""
    await db.write(
        "INSERT INTO repository_presences (repository_id, machine_id, path, role, archived_at, updated_at, updated_by) "
        "VALUES (?, ?, ?, '', NULL, ?, ?) "
        "ON CONFLICT(repository_id, machine_id) DO UPDATE SET "
        "path = excluded.path, archived_at = NULL, updated_at = excluded.updated_at, "
        "updated_by = excluded.updated_by",
        (repository_id, machine_id, path, now, by),
    )
    return await get_presence(db, repository_id, machine_id)


async def session_touched_sheet(
    db,
    repository_id: int,
    session_id: int,
    author_label: str,
    started_at: Optional[str],
) -> bool:
    """True when this session already wrote a sheet version or verified the repository."""
    wrote = await db.fetchone(
        "SELECT 1 AS ok FROM repository_sheet_versions "
        "WHERE repository_id = ? AND author_session_id = ? LIMIT 1",
        (repository_id, session_id),
    )
    if wrote is not None:
        return True
    if started_at and author_label:
        verified = await db.fetchone(
            "SELECT 1 AS ok FROM repositories "
            "WHERE id = ? AND verified_at >= ? AND verified_by = ? LIMIT 1",
            (repository_id, started_at, author_label),
        )
        if verified is not None:
            return True
    return False


async def archive_presences_for_machine(con, machine_id: int, now: str, by: str) -> int:
    """Archives all active repository presences belonging to a retired machine."""
    cur = await con.execute(
        "UPDATE repository_presences SET archived_at = ?, updated_at = ?, updated_by = ? "
        "WHERE machine_id = ? AND archived_at IS NULL",
        (now, now, by, machine_id),
    )
    return cur.rowcount


# -- Marks / disputes --------------------------------------------------------

async def set_mark(
    db,
    repository_id: int,
    *,
    mark: Optional[str],
    mark_reason: Optional[str],
    mark_at: Optional[str],
    mark_by: Optional[str],
    now: str,
) -> None:
    await db.write(
        "UPDATE repositories SET mark = ?, mark_reason = ?, mark_at = ?, mark_by = ?, updated_at = ? "
        "WHERE id = ?",
        (mark, mark_reason, mark_at, mark_by, now, repository_id),
    )


async def list_disputed_repositories(db, owner_user_id: int) -> list[dict]:
    return await db.fetchall(
        "SELECT * FROM repositories WHERE owner_user_id = ? AND merged_into_id IS NULL "
        "AND mark = 'disputed' AND mark_at IS NOT NULL",
        (owner_user_id,),
    )


# -- Human review alerts ("For You") -----------------------------------------

def decode_alert_row(row: Optional[dict]) -> Optional[dict]:
    if row is None:
        return None
    out = {
        "id": row["id"],
        "owner_user_id": row["owner_user_id"],
        "repository_id": row["repository_id"],
        "kind": row["kind"],
        "base_version": row["base_version"],
        "new_version": row["new_version"],
        "actor_label": row["actor_label"],
        "reason": row["reason"],
        "diff": _decode_json_list(row["diff_json"]),
        "dispute_at": row["dispute_at"],
        "created_at": row["created_at"],
        "resolved_at": row["resolved_at"],
        "resolved_by": row["resolved_by"],
        "resolution": row["resolution"],
    }
    if "display_name" in row:
        out["display_name"] = row["display_name"]
    if "current_version" in row:
        out["current_version"] = row["current_version"]
    return out


async def create_alert(
    db,
    *,
    owner_user_id: int,
    repository_id: int,
    kind: str,
    base_version: Optional[int],
    new_version: Optional[int],
    actor_label: str,
    reason: str,
    diff: Sequence[dict],
    dispute_at: Optional[str],
    now: str,
) -> dict:
    diff_str = json.dumps(list(diff), ensure_ascii=False)
    if len(diff_str) > 16000:
        diff_str = json.dumps(list(diff)[:10], ensure_ascii=False)[:16000]
    alert_id = await db.write(
        "INSERT INTO repository_alerts ("
        "owner_user_id, repository_id, kind, base_version, new_version, actor_label, "
        "reason, diff_json, dispute_at, created_at"
        ") VALUES (?,?,?,?,?,?,?,?,?,?)",
        (
            owner_user_id, repository_id, kind, base_version, new_version,
            (actor_label or "")[:120], (reason or "")[:1000], diff_str, dispute_at, now,
        ),
    )
    row = await db.fetchone(
        "SELECT a.*, r.display_name, r.current_version "
        "FROM repository_alerts a JOIN repositories r ON r.id = a.repository_id "
        "WHERE a.id = ?",
        (alert_id,),
    )
    return decode_alert_row(row)


async def list_open_alerts(db, owner_user_id: int) -> list[dict]:
    rows = await db.fetchall(
        "SELECT a.*, r.display_name, r.current_version "
        "FROM repository_alerts a JOIN repositories r ON r.id = a.repository_id "
        "WHERE a.owner_user_id = ? AND a.resolved_at IS NULL AND r.merged_into_id IS NULL "
        "ORDER BY a.created_at DESC, a.id DESC",
        (owner_user_id,),
    )
    return [decode_alert_row(r) for r in rows]


async def get_alert(db, alert_id: int) -> Optional[dict]:
    row = await db.fetchone(
        "SELECT a.*, r.display_name, r.current_version "
        "FROM repository_alerts a JOIN repositories r ON r.id = a.repository_id "
        "WHERE a.id = ?",
        (alert_id,),
    )
    return decode_alert_row(row)


async def has_dispute_alert_for(db, repository_id: int, dispute_at: str) -> bool:
    row = await db.fetchone(
        "SELECT 1 AS ok FROM repository_alerts "
        "WHERE repository_id = ? AND kind = 'dispute_unanswered' AND dispute_at = ? LIMIT 1",
        (repository_id, dispute_at),
    )
    return row is not None


async def resolve_alert(
    db,
    alert_id: int,
    *,
    resolved_at: str,
    resolved_by: str,
    resolution: str,
) -> None:
    await db.write(
        "UPDATE repository_alerts SET resolved_at = ?, resolved_by = ?, resolution = ? "
        "WHERE id = ? AND resolved_at IS NULL",
        (resolved_at, resolved_by[:120], resolution, alert_id),
    )


async def resolve_open_alerts_for_repo(
    db,
    repository_id: int,
    *,
    resolved_at: str,
    resolved_by: str,
    resolution: str,
    kinds: Optional[Sequence[str]] = None,
) -> int:
    if kinds:
        placeholders = ",".join("?" for _ in kinds)
        await db.write(
            f"UPDATE repository_alerts SET resolved_at = ?, resolved_by = ?, resolution = ? "
            f"WHERE repository_id = ? AND resolved_at IS NULL AND kind IN ({placeholders})",
            (resolved_at, resolved_by[:120], resolution, repository_id, *kinds),
        )
        return 0
    await db.write(
        "UPDATE repository_alerts SET resolved_at = ?, resolved_by = ?, resolution = ? "
        "WHERE repository_id = ? AND resolved_at IS NULL",
        (resolved_at, resolved_by[:120], resolution, repository_id),
    )
    return 0


# -- Reversible repository merges -------------------------------------------

async def merge_repositories(
    db,
    *,
    owner_user_id: int,
    source_id: int,
    target_id: int,
    now: str,
    by: str,
) -> dict:
    """Atomically merges `source_id` into `target_id` while preserving full reversibility."""
    out: dict[str, Any] = {}

    async def _tx(con):
        cur = await con.execute(
            "SELECT * FROM repositories WHERE id IN (?, ?) AND owner_user_id = ?",
            (source_id, target_id, owner_user_id),
        )
        rows = {int(r["id"]): dict(r) for r in await cur.fetchall()}
        await cur.close()
        source = rows[source_id]
        target = rows[target_id]

        # Move existing key aliases of source to target.
        cur = await con.execute(
            "SELECT id, alias_key FROM repository_key_aliases WHERE repository_id = ?",
            (source_id,),
        )
        src_aliases = [dict(r) for r in await cur.fetchall()]
        await cur.close()

        cur = await con.execute(
            "SELECT alias_key FROM repository_key_aliases WHERE repository_id = ?",
            (target_id,),
        )
        target_alias_set = {str(r["alias_key"]).lower() for r in await cur.fetchall()}
        await cur.close()
        target_alias_set.add(str(target["canonical_key"]).lower())

        transferred_aliases: list[str] = []
        for a in src_aliases:
            ak = str(a["alias_key"])
            if ak.lower() in target_alias_set:
                await con.execute("DELETE FROM repository_key_aliases WHERE id = ?", (a["id"],))
            else:
                await con.execute(
                    "UPDATE repository_key_aliases SET repository_id = ? WHERE id = ?",
                    (target_id, a["id"]),
                )
                target_alias_set.add(ak.lower())
                transferred_aliases.append(ak)

        # Register source's canonical key as an alias on target so remote lookups resolve to target.
        src_key = str(source["canonical_key"])
        if src_key.lower() not in target_alias_set:
            await con.execute(
                "INSERT INTO repository_key_aliases (owner_user_id, repository_id, alias_key, created_at) "
                "VALUES (?, ?, ?, ?)",
                (owner_user_id, target_id, src_key, now),
            )

        # Copy presences of source on machines where target has none.
        cur = await con.execute(
            "SELECT machine_id, path, role, archived_at, measured_json, measured_at, measured_by "
            "FROM repository_presences WHERE repository_id = ?",
            (source_id,),
        )
        src_presences = [dict(r) for r in await cur.fetchall()]
        await cur.close()
        cur = await con.execute(
            "SELECT machine_id FROM repository_presences WHERE repository_id = ?",
            (target_id,),
        )
        target_machines = {int(r["machine_id"]) for r in await cur.fetchall()}
        await cur.close()

        copied_presences: list[int] = []
        for p in src_presences:
            mid = int(p["machine_id"])
            if mid not in target_machines:
                await con.execute(
                    "INSERT INTO repository_presences "
                    "(repository_id, machine_id, path, role, archived_at, updated_at, updated_by, "
                    "measured_json, measured_at, measured_by) "
                    "VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
                    (
                        target_id, mid, p["path"], p["role"], p["archived_at"], now, by[:120],
                        p.get("measured_json") or "{}", p.get("measured_at"), p.get("measured_by"),
                    ),
                )
                copied_presences.append(mid)

        await con.execute(
            "UPDATE repositories SET merged_into_id = ?, merged_at = ?, merged_by = ?, updated_at = ? "
            "WHERE id = ?",
            (target_id, now, by[:120], now, source_id),
        )
        await con.execute(
            "UPDATE repository_alerts SET resolved_at = ?, resolved_by = ?, resolution = 'superseded' "
            "WHERE repository_id = ? AND resolved_at IS NULL",
            (now, by[:120], source_id),
        )
        await con.execute(
            "UPDATE repository_drifts SET resolved_at = ?, resolved_by = ?, resolution = 'superseded' "
            "WHERE repository_id = ? AND resolved_at IS NULL",
            (now, by[:120], source_id),
        )
        cur = await con.execute(
            "INSERT INTO repository_merges ("
            "owner_user_id, source_repository_id, target_repository_id, "
            "transferred_aliases_json, copied_presences_json, merged_at, merged_by"
            ") VALUES (?, ?, ?, ?, ?, ?, ?)",
            (
                owner_user_id, source_id, target_id,
                json.dumps(transferred_aliases, ensure_ascii=False),
                json.dumps(copied_presences),
                now, by[:120],
            ),
        )
        merge_id = cur.lastrowid
        await cur.close()
        out["merge_id"] = merge_id
        out["source_repository_id"] = source_id
        out["target_repository_id"] = target_id
        out["transferred_aliases"] = transferred_aliases
        out["copied_presences"] = copied_presences
        out["merged_at"] = now
        out["merged_by"] = by[:120]

    async with db.transaction() as con:
        await _tx(con)
    return out


async def unmerge_repository(
    db,
    *,
    owner_user_id: int,
    source_id: int,
    now: str,
    by: str,
) -> Optional[dict]:
    """Reverts an active merge of `source_id`, restoring its standalone entry and aliases."""
    out: dict[str, Any] = {}

    async def _tx(con):
        cur = await con.execute(
            "SELECT * FROM repository_merges "
            "WHERE owner_user_id = ? AND source_repository_id = ? AND reverted_at IS NULL "
            "ORDER BY id DESC LIMIT 1",
            (owner_user_id, source_id),
        )
        mrow = await cur.fetchone()
        await cur.close()
        if mrow is None:
            return
        m = dict(mrow)
        target_id = int(m["target_repository_id"])

        cur = await con.execute("SELECT canonical_key FROM repositories WHERE id = ?", (source_id,))
        srow = await cur.fetchone()
        await cur.close()
        src_key = str(srow["canonical_key"]) if srow else ""

        # Remove source's canonical key alias from target.
        if src_key:
            await con.execute(
                "DELETE FROM repository_key_aliases WHERE repository_id = ? AND lower(alias_key) = lower(?)",
                (target_id, src_key),
            )

        # Move transferred aliases back to source.
        for ak in _decode_json_list(m["transferred_aliases_json"]):
            await con.execute(
                "UPDATE repository_key_aliases SET repository_id = ? "
                "WHERE repository_id = ? AND lower(alias_key) = lower(?)",
                (source_id, target_id, str(ak)),
            )

        # Remove presences that were copied onto target during the merge.
        for mid in _decode_json_list(m["copied_presences_json"]):
            await con.execute(
                "DELETE FROM repository_presences WHERE repository_id = ? AND machine_id = ?",
                (target_id, int(mid)),
            )

        await con.execute(
            "UPDATE repositories SET merged_into_id = NULL, merged_at = NULL, merged_by = NULL, updated_at = ? "
            "WHERE id = ?",
            (now, source_id),
        )
        await con.execute(
            "UPDATE repository_merges SET reverted_at = ?, reverted_by = ? WHERE id = ?",
            (now, by[:120], m["id"]),
        )
        out["merge_id"] = m["id"]
        out["source_repository_id"] = source_id
        out["target_repository_id"] = target_id
        out["reverted_at"] = now
        out["reverted_by"] = by[:120]

    async with db.transaction() as con:
        await _tx(con)
    return out or None


async def list_active_merges_for_target(db, target_id: int) -> list[dict]:
    return await db.fetchall(
        "SELECT m.id AS merge_id, m.source_repository_id, m.target_repository_id, "
        "m.merged_at, m.merged_by, r.display_name, r.canonical_key, r.current_version "
        "FROM repository_merges m JOIN repositories r ON r.id = m.source_repository_id "
        "WHERE m.target_repository_id = ? AND m.reverted_at IS NULL "
        "ORDER BY m.merged_at DESC, m.id DESC",
        (target_id,),
    )


# -- Collector machine drifts ------------------------------------------------

def decode_drift_row(row: Optional[dict]) -> Optional[dict]:
    if row is None:
        return None
    return {
        "id": row["id"],
        "owner_user_id": row["owner_user_id"],
        "repository_id": row["repository_id"],
        "machine_id": row["machine_id"],
        "machine": row.get("machine") or "",
        "fingerprint": row["fingerprint"],
        "kind": row["kind"],
        "subject": row["subject"],
        "summary": row["summary"],
        "details": _decode_json_dict(row.get("details_json")),
        "detected_at": row["detected_at"],
        "created_at": row["created_at"],
        "resolved_at": row["resolved_at"],
        "resolved_by": row["resolved_by"],
        "resolution": row["resolution"],
    }


async def insert_drift_if_new(
    db,
    *,
    owner_user_id: int,
    repository_id: int,
    machine_id: int,
    fingerprint: str,
    kind: str,
    subject: str,
    summary: str,
    details: dict[str, Any],
    detected_at: str,
    now: str,
) -> tuple[bool, dict]:
    """Inserts a machine drift if its `(repository_id, machine_id, fingerprint)` was never seen.

    Deduplication is permanent across both open and already-resolved drifts so each
    measured novelty is reported at most once.
    """
    existing = await db.fetchone(
        "SELECT d.*, m.name AS machine FROM repository_drifts d "
        "JOIN machines m ON m.id = d.machine_id "
        "WHERE d.repository_id = ? AND d.machine_id = ? AND d.fingerprint = ?",
        (repository_id, machine_id, fingerprint),
    )
    if existing is not None:
        return False, decode_drift_row(existing)
    details_str = json.dumps(details or {}, ensure_ascii=False)
    if len(details_str) > 4000:
        details_str = "{}"
    await db.write(
        "INSERT OR IGNORE INTO repository_drifts ("
        "owner_user_id, repository_id, machine_id, fingerprint, kind, subject, summary, "
        "details_json, detected_at, created_at"
        ") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
        (
            owner_user_id, repository_id, machine_id, fingerprint, kind, subject, summary,
            details_str, detected_at, now,
        ),
    )
    row = await db.fetchone(
        "SELECT d.*, m.name AS machine FROM repository_drifts d "
        "JOIN machines m ON m.id = d.machine_id "
        "WHERE d.repository_id = ? AND d.machine_id = ? AND d.fingerprint = ?",
        (repository_id, machine_id, fingerprint),
    )
    return True, decode_drift_row(row)


async def list_open_drifts(db, repository_id: int) -> list[dict]:
    rows = await db.fetchall(
        "SELECT d.*, m.name AS machine FROM repository_drifts d "
        "JOIN machines m ON m.id = d.machine_id "
        "WHERE d.repository_id = ? AND d.resolved_at IS NULL "
        "ORDER BY d.detected_at ASC, d.id ASC",
        (repository_id,),
    )
    return [decode_drift_row(r) for r in rows]


async def list_open_drifts_for_owner(db, owner_user_id: int) -> dict[int, list[dict]]:
    rows = await db.fetchall(
        "SELECT d.*, m.name AS machine FROM repository_drifts d "
        "JOIN machines m ON m.id = d.machine_id "
        "JOIN repositories r ON r.id = d.repository_id "
        "WHERE d.owner_user_id = ? AND d.resolved_at IS NULL AND r.merged_into_id IS NULL "
        "ORDER BY d.detected_at ASC, d.id ASC",
        (owner_user_id,),
    )
    out: dict[int, list[dict]] = {}
    for r in rows:
        out.setdefault(r["repository_id"], []).append(decode_drift_row(r))
    return out


async def resolve_open_drifts_for_repo(
    db,
    repository_id: int,
    *,
    resolved_at: str,
    resolved_by: str,
    resolution: str,
) -> int:
    await db.write(
        "UPDATE repository_drifts SET resolved_at = ?, resolved_by = ?, resolution = ? "
        "WHERE repository_id = ? AND resolved_at IS NULL",
        (resolved_at, resolved_by[:120], resolution, repository_id),
    )
    return 0


# -- Thread sheet sharing ----------------------------------------------------

async def list_thread_sheet_visibility(db, thread_id: int) -> dict[int, dict]:
    rows = await db.fetchall(
        "SELECT id, thread_id, repository_id, owner_user_id, state, decided_at, decided_by "
        "FROM thread_sheet_visibility WHERE thread_id = ?",
        (thread_id,),
    )
    return {int(r["repository_id"]): dict(r) for r in rows}


async def upsert_thread_sheet_visibility(
    db,
    *,
    thread_id: int,
    repository_id: int,
    owner_user_id: int,
    state: str,
    now: str,
    by: str,
) -> dict:
    await db.write(
        "INSERT INTO thread_sheet_visibility ("
        "thread_id, repository_id, owner_user_id, state, decided_at, decided_by"
        ") VALUES (?, ?, ?, ?, ?, ?) "
        "ON CONFLICT(thread_id, repository_id) DO UPDATE SET "
        "state = excluded.state, decided_at = excluded.decided_at, decided_by = excluded.decided_by",
        (thread_id, repository_id, owner_user_id, state, now, by[:120]),
    )
    return await db.fetchone(
        "SELECT id, thread_id, repository_id, owner_user_id, state, decided_at, decided_by "
        "FROM thread_sheet_visibility WHERE thread_id = ? AND repository_id = ?",
        (thread_id, repository_id),
    )


async def thread_participant_agents(db, thread_id: int) -> list[dict]:
    """Current non-human agent participants of `thread_id` with session and adder context."""
    return await db.fetchall(
        "SELECT tp.agent_id, tp.session_id, tp.added_by, "
        "a.name AS agent_name, a.agent_type, a.repo AS agent_repo, "
        "a.machine_id, m.name AS machine_name, "
        "CASE WHEN a.user_id IS NOT NULL THEN a.user_id ELSE m.owner_user_id END AS owner_user_id, "
        "adder.agent_type AS added_by_type, "
        "creator.agent_type AS thread_created_by_type, "
        "s.repository_id AS session_repository_id, s.cwd AS session_cwd, "
        "s.repo_root AS session_repo_root, s.repo_remote AS session_repo_remote "
        "FROM thread_participants tp "
        "JOIN threads t ON t.id = tp.thread_id "
        "JOIN agents a ON a.id = tp.agent_id "
        "JOIN machines m ON m.id = a.machine_id "
        "LEFT JOIN agents adder ON adder.id = tp.added_by "
        "LEFT JOIN agents creator ON creator.id = t.created_by "
        "LEFT JOIN sessions s ON s.id = tp.session_id "
        "WHERE tp.thread_id = ? "
        "ORDER BY tp.id ASC",
        (thread_id,),
    )


async def thread_active_gateways(db, thread_id: int, now: str) -> list[dict]:
    """Non-revoked, non-expired code gateways attached to `thread_id`."""
    return await db.fetchall(
        "SELECT id, thread_id, name, created_by, created_by_user, created_at, expires_on, activated_at "
        "FROM gateways "
        "WHERE thread_id = ? AND revoked_on IS NULL AND expires_on > ? "
        "ORDER BY id ASC",
        (thread_id, now),
    )


async def thread_scope_info(db, thread_id: int) -> Optional[dict]:
    return await db.fetchone(
        "SELECT id, scope, owner_user_id, team_id, team_visibility, state "
        "FROM threads WHERE id = ?",
        (thread_id,),
    )


async def session_shared_external_threads(
    db,
    agent_id: int,
    session_id: int,
    owner_user_id: Optional[int],
    now: str,
) -> list[int]:
    """Open, non-archived threads this session participates in with an external party.

    A thread counts as exposed to an external party when any of these holds:
    - its scope is `team` or it belongs to a team (`team_id IS NOT NULL`);
    - it is owned by a different user than `owner_user_id`;
    - it has a non-revoked, non-expired code gateway;
    - it has a guest participant (`agent_type` in `invite`, `guest`) or any
      human/agent participant whose owner differs from `owner_user_id`.
    """
    rows = await db.fetchall(
        "SELECT DISTINCT t.id, t.scope, t.team_id, t.owner_user_id "
        "FROM thread_participants tp "
        "JOIN threads t ON t.id = tp.thread_id "
        "WHERE tp.agent_id = ? AND (tp.session_id IS NULL OR tp.session_id = ?) "
        "AND t.state = 'ouvert' AND t.archived_at IS NULL "
        "ORDER BY t.id ASC",
        (agent_id, session_id),
    )
    if not rows:
        return []
    shared: list[int] = []
    for row in rows:
        tid = int(row["id"])
        if row["scope"] == "team" or row.get("team_id") is not None:
            shared.append(tid)
            continue
        if (
            owner_user_id is not None
            and row.get("owner_user_id") is not None
            and int(row["owner_user_id"]) != int(owner_user_id)
        ):
            shared.append(tid)
            continue
        gw = await db.fetchone(
            "SELECT 1 FROM gateways WHERE thread_id = ? AND revoked_on IS NULL AND expires_on > ? LIMIT 1",
            (tid, now),
        )
        if gw is not None:
            shared.append(tid)
            continue
        other = await db.fetchone(
            "SELECT 1 FROM thread_participants tp "
            "JOIN agents a ON a.id = tp.agent_id "
            "JOIN machines m ON m.id = a.machine_id "
            "WHERE tp.thread_id = ? "
            "AND ("
            "    a.agent_type IN ('invite', 'guest') "
            "    OR (? IS NOT NULL AND COALESCE(a.user_id, m.owner_user_id) IS NOT NULL "
            "        AND COALESCE(a.user_id, m.owner_user_id) <> ?)"
            ") LIMIT 1",
            (tid, owner_user_id, owner_user_id),
        )
        if other is not None:
            shared.append(tid)
    return shared


# -- Published services ------------------------------------------------------

def decode_service_row(row: Optional[dict]) -> Optional[dict]:
    if row is None:
        return None
    exposure = None
    if row.get("exposure_json"):
        exposure = _decode_json_dict(row.get("exposure_json"))
    exposure_audit = None
    if row.get("exposure_audit_json"):
        exposure_audit = _decode_json_dict(row.get("exposure_audit_json"))
    return {
        "id": int(row["id"]),
        "owner_user_id": int(row["owner_user_id"]),
        "repository_id": int(row["repository_id"]),
        "repository_display_name": row.get("repository_display_name") or "",
        "public_name": row["public_name"],
        "description": row["description"],
        "audience_kind": row["audience_kind"],
        "audience_target": row["audience_target"],
        "state": row["state"],
        "exposure": exposure,
        "exposure_measured_at": row.get("exposure_measured_at"),
        "exposure_measured_by": row.get("exposure_measured_by"),
        "exposure_audit": exposure_audit,
        "created_at": row["created_at"],
        "created_by": row["created_by"],
        "updated_at": row["updated_at"],
        "published_at": row.get("published_at"),
        "published_by": row.get("published_by"),
        "withdrawn_at": row.get("withdrawn_at"),
        "withdrawn_by": row.get("withdrawn_by"),
    }


_SERVICE_SELECT = (
    "SELECT s.*, r.display_name AS repository_display_name "
    "FROM published_services s "
    "JOIN repositories r ON r.id = s.repository_id "
)


async def create_published_service(
    db,
    *,
    owner_user_id: int,
    repository_id: int,
    public_name: str,
    description: str,
    audience_kind: str,
    audience_target: str,
    created_by: str,
    now: str,
) -> dict:
    sid = await db.write(
        "INSERT INTO published_services ("
        "owner_user_id, repository_id, public_name, description, audience_kind, "
        "audience_target, state, created_at, created_by, updated_at"
        ") VALUES (?, ?, ?, ?, ?, ?, 'draft', ?, ?, ?)",
        (
            owner_user_id, repository_id, public_name, description, audience_kind,
            audience_target, now, created_by[:120], now,
        ),
    )
    return await get_published_service(db, sid)


async def get_published_service(db, service_id: int) -> Optional[dict]:
    row = await db.fetchone(
        _SERVICE_SELECT + "WHERE s.id = ?",
        (service_id,),
    )
    return decode_service_row(row)


async def list_owner_services(
    db,
    owner_user_id: int,
    *,
    repository_id: Optional[int] = None,
    state: Optional[str] = None,
) -> list[dict]:
    clauses = ["s.owner_user_id = ?"]
    params: list[Any] = [owner_user_id]
    if repository_id is not None:
        clauses.append("s.repository_id = ?")
        params.append(repository_id)
    if state is not None:
        clauses.append("s.state = ?")
        params.append(state)
    rows = await db.fetchall(
        _SERVICE_SELECT + "WHERE " + " AND ".join(clauses) + " ORDER BY s.updated_at DESC, s.id DESC",
        tuple(params),
    )
    return [decode_service_row(r) for r in rows]


async def list_published_services_for_audiences(
    db,
    *,
    team_targets: Sequence[str],
    link_targets: Sequence[str],
    exclude_owner_user_id: Optional[int] = None,
) -> list[dict]:
    """Published services targeting any of the given team or link targets."""
    team_low = sorted({t.strip().lower() for t in team_targets if (t or "").strip()})
    link_low = sorted({t.strip().lower() for t in link_targets if (t or "").strip()})
    if not team_low and not link_low:
        return []
    or_parts: list[str] = []
    params: list[Any] = []
    if team_low:
        marks = ",".join("?" * len(team_low))
        or_parts.append(f"(s.audience_kind = 'team' AND lower(s.audience_target) IN ({marks}))")
        params.extend(team_low)
    if link_low:
        marks = ",".join("?" * len(link_low))
        or_parts.append(f"(s.audience_kind = 'link' AND lower(s.audience_target) IN ({marks}))")
        params.extend(link_low)
    where = f"s.state = 'published' AND ({' OR '.join(or_parts)})"
    if exclude_owner_user_id is not None:
        where += " AND s.owner_user_id <> ?"
        params.append(exclude_owner_user_id)
    rows = await db.fetchall(
        _SERVICE_SELECT + f"WHERE {where} ORDER BY s.published_at DESC, s.id DESC",
        tuple(params),
    )
    return [decode_service_row(r) for r in rows]


async def update_published_service_state(
    db,
    service_id: int,
    *,
    state: str,
    audience_kind: str,
    audience_target: str,
    public_name: str,
    description: str,
    published_at: Optional[str],
    published_by: Optional[str],
    withdrawn_at: Optional[str],
    withdrawn_by: Optional[str],
    exposure_audit: Optional[dict[str, Any]],
    now: str,
) -> Optional[dict]:
    audit_str = json.dumps(exposure_audit, ensure_ascii=False) if exposure_audit is not None else None
    await db.write(
        "UPDATE published_services SET state = ?, audience_kind = ?, audience_target = ?, "
        "public_name = ?, description = ?, published_at = ?, published_by = ?, "
        "withdrawn_at = ?, withdrawn_by = ?, exposure_audit_json = ?, updated_at = ? "
        "WHERE id = ?",
        (
            state, audience_kind, audience_target, public_name, description,
            published_at, published_by[:120] if published_by else None,
            withdrawn_at, withdrawn_by[:120] if withdrawn_by else None,
            audit_str, now, service_id,
        ),
    )
    return await get_published_service(db, service_id)


async def update_published_service_exposure(
    db,
    service_id: int,
    *,
    exposure: dict[str, Any],
    measured_at: str,
    measured_by: str,
    exposure_audit: dict[str, Any],
    now: str,
) -> Optional[dict]:
    await db.write(
        "UPDATE published_services SET exposure_json = ?, exposure_measured_at = ?, "
        "exposure_measured_by = ?, exposure_audit_json = ?, updated_at = ? WHERE id = ?",
        (
            json.dumps(exposure, ensure_ascii=False),
            measured_at,
            measured_by[:120],
            json.dumps(exposure_audit, ensure_ascii=False),
            now,
            service_id,
        ),
    )
    return await get_published_service(db, service_id)


async def user_teams_info(db, user_id: int) -> list[dict]:
    """Teams where `user_id` is a non-guest member."""
    return await db.fetchall(
        "SELECT t.id, t.name "
        "FROM team_members tm "
        "JOIN teams t ON t.id = tm.team_id "
        "JOIN memberships mb ON mb.organization_id = t.organization_id AND mb.user_id = tm.user_id "
        "WHERE tm.user_id = ? AND mb.role <> 'guest'",
        (user_id,),
    )


async def liaison_audiences(db, session_id: int, now: str) -> tuple[list[str], list[str]]:
    """Active team and link audience targets for a liaison session."""
    rows = await db.fetchall(
        "SELECT av.id AS availability_id, av.team_id, t.name AS team_name "
        "FROM availabilities av "
        "JOIN teams t ON t.id = av.team_id "
        "JOIN agents a ON a.id = av.agent_id "
        "JOIN machines mc ON mc.id = a.machine_id "
        "WHERE av.liaison_session_id = ? "
        "AND av.revoked_at IS NULL "
        "AND (av.expires_at IS NULL OR av.expires_at > ?) "
        "AND EXISTS (SELECT 1 FROM team_members tm WHERE tm.team_id = av.team_id "
        "            AND tm.user_id = mc.owner_user_id)",
        (session_id, now),
    )
    team_targets: list[str] = []
    link_targets: list[str] = []
    for r in rows:
        tid = str(r["team_id"])
        tname = (r["team_name"] or "").strip()
        aid = str(r["availability_id"])
        team_targets.append(tid)
        if tname:
            team_targets.append(tname)
        link_targets.extend([aid, f"availability:{aid}", tid])
        if tname:
            link_targets.append(tname)
    return team_targets, link_targets


# -- Repository mandates (owner universe only) -------------------------------

def decode_mandate_row(row: Optional[dict]) -> Optional[dict]:
    if row is None:
        return None
    revoked_at = row.get("revoked_at")
    return {
        "id": row["id"],
        "repository_id": row["repository_id"],
        "scope": row["scope"],
        "exceptions": row["exceptions"],
        "granted_at": row["granted_at"],
        "granted_by": row["granted_by"],
        "revoked_at": revoked_at,
        "revoked_by": row.get("revoked_by"),
        "active": revoked_at is None,
    }


async def get_active_mandate(db, repository_id: int) -> Optional[dict]:
    row = await db.fetchone(
        "SELECT * FROM repository_mandates "
        "WHERE repository_id = ? AND revoked_at IS NULL "
        "ORDER BY id DESC LIMIT 1",
        (repository_id,),
    )
    return decode_mandate_row(row)


async def list_active_mandates_for_owner(db, owner_user_id: int) -> dict[int, dict]:
    rows = await db.fetchall(
        "SELECT m.* FROM repository_mandates m "
        "JOIN repositories r ON r.id = m.repository_id "
        "WHERE m.owner_user_id = ? AND m.revoked_at IS NULL AND r.merged_into_id IS NULL "
        "ORDER BY m.id ASC",
        (owner_user_id,),
    )
    out: dict[int, dict] = {}
    for r in rows:
        out[int(r["repository_id"])] = decode_mandate_row(r)
    return out


async def list_mandate_history(db, repository_id: int) -> list[dict]:
    rows = await db.fetchall(
        "SELECT * FROM repository_mandates "
        "WHERE repository_id = ? "
        "ORDER BY id DESC",
        (repository_id,),
    )
    return [decode_mandate_row(r) for r in rows]


async def set_repository_mandate(
    db,
    *,
    owner_user_id: int,
    repository_id: int,
    scope: str,
    exceptions: str,
    granted_at: str,
    granted_by: str,
) -> dict:
    """Atomically revokes any active mandate on `repository_id` and records the new one."""
    created: dict[str, Any] = {}
    actor = (granted_by or "")[:120]

    async def _tx(con):
        await con.execute(
            "UPDATE repository_mandates SET revoked_at = ?, revoked_by = ? "
            "WHERE repository_id = ? AND revoked_at IS NULL",
            (granted_at, actor, repository_id),
        )
        cur = await con.execute(
            "INSERT INTO repository_mandates ("
            "owner_user_id, repository_id, scope, exceptions, granted_at, granted_by"
            ") VALUES (?, ?, ?, ?, ?, ?)",
            (owner_user_id, repository_id, scope, exceptions, granted_at, actor),
        )
        new_id = cur.lastrowid
        await cur.close()
        cur2 = await con.execute(
            "SELECT * FROM repository_mandates WHERE id = ?",
            (new_id,),
        )
        row = await cur2.fetchone()
        await cur2.close()
        created["row"] = decode_mandate_row(dict(row))

    async with db.transaction() as con:
        await _tx(con)
    return created["row"]


async def revoke_repository_mandate(
    db,
    *,
    repository_id: int,
    revoked_at: str,
    revoked_by: str,
) -> Optional[dict]:
    """Revokes the active mandate on `repository_id`, returning the revoked row or None."""
    result: dict[str, Any] = {"row": None}
    actor = (revoked_by or "")[:120]

    async def _tx(con):
        cur = await con.execute(
            "SELECT id FROM repository_mandates "
            "WHERE repository_id = ? AND revoked_at IS NULL "
            "ORDER BY id DESC LIMIT 1",
            (repository_id,),
        )
        active = await cur.fetchone()
        await cur.close()
        if active is None:
            return
        mid = int(active["id"])
        await con.execute(
            "UPDATE repository_mandates SET revoked_at = ?, revoked_by = ? "
            "WHERE repository_id = ? AND revoked_at IS NULL",
            (revoked_at, actor, repository_id),
        )
        cur2 = await con.execute(
            "SELECT * FROM repository_mandates WHERE id = ?",
            (mid,),
        )
        row = await cur2.fetchone()
        await cur2.close()
        result["row"] = decode_mandate_row(dict(row))

    async with db.transaction() as con:
        await _tx(con)
    return result["row"]
