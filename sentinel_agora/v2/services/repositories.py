"""Service layer for the repository directory (Lot 1).

Bridges the pure domain rules (`domain/repositories.py`) and the SQLite store
(`db/repositories.py`). Enforces strict owner-universe isolation: liaison
sessions and other users see nothing (empty lists, neutral 404).
"""

from __future__ import annotations

from dataclasses import dataclass
from datetime import timedelta
import sqlite3
from typing import Any, Mapping, Optional, Sequence

from .. import clock, context
from ..auth import MachineAuth, SessionAuth
from ..db import availability as adb
from ..db import capabilities as cdb
from ..db import identities
from ..db import repositories as rdb
from ..domain import repositories as dom
from ..domain.session import Session
from ..errors import AgoraError


@dataclass(frozen=True)
class Caller:
    user_id: Optional[int]
    is_operator: bool
    is_liaison: bool
    author_kind: str
    author_label: str
    is_interface: bool = False
    session_id: Optional[int] = None
    agent_id: Optional[int] = None
    agent_repo: str = ""
    machine_id: int = 0
    machine_name: str = ""
    cwd: str = ""
    repo_root: str = ""
    repository_id: Optional[int] = None


async def caller_from_session_auth(db, auth: SessionAuth) -> Caller:
    m = auth.machine
    if m.is_operator:
        label = m.user_login or m.user_name or m.machine or "owner"
        return Caller(
            user_id=m.user_id,
            is_operator=True,
            is_liaison=False,
            author_kind="human",
            author_label=label,
            is_interface=(m.kind == "interface"),
            machine_id=m.machine_id,
            machine_name=m.machine,
        )
    liaison = await adb.is_liaison(db, auth.session_id)
    row = auth.row
    agent_name = getattr(row, "agent_name", None) or getattr(row, "name", None) or ""
    agent_repo = getattr(row, "repo", None) or ""
    cwd = getattr(row, "cwd", None) or ""
    repo_root = getattr(row, "repo_root", None) or ""
    repository_id = getattr(row, "repository_id", None)
    if not agent_name and auth.agent_id is not None and m.user_id is not None:
        ag = await rdb.owner_agent_by_id(db, m.user_id, auth.agent_id)
        if ag is not None:
            agent_name = ag["name"]
            agent_repo = ag["repo"]
    handle = f"{agent_name}@{m.machine}" if agent_name else m.machine
    return Caller(
        user_id=m.user_id,
        is_operator=False,
        is_liaison=liaison,
        author_kind="agent",
        author_label=handle,
        session_id=auth.session_id,
        agent_id=auth.agent_id,
        agent_repo=agent_repo,
        machine_id=m.machine_id,
        machine_name=m.machine,
        cwd=cwd,
        repo_root=repo_root,
        repository_id=repository_id,
    )


def caller_from_operator(op: MachineAuth) -> Caller:
    label = op.user_login or op.user_name or op.machine or "owner"
    return Caller(
        user_id=op.user_id,
        is_operator=True,
        is_liaison=False,
        author_kind="human",
        author_label=label,
        is_interface=(op.kind == "interface"),
        machine_id=op.machine_id,
        machine_name=op.machine,
    )


async def _owner_preflight_context(db, owner_user_id: int, own_repo_id: Optional[int]) -> dict[str, Any]:
    all_repos = await rdb.list_repositories(db, owner_user_id)
    aliases_map = await rdb.list_all_key_aliases(db, owner_user_id)
    forge_rows = await rdb.list_forge_aliases(db, owner_user_id)
    machines = await rdb.owner_machines(db, owner_user_id)

    other_display_names: list[str] = []
    other_keys: list[str] = []
    forge_hosts: set[str] = set()
    for f in forge_rows:
        forge_hosts.add(f["alias_host"])
        forge_hosts.add(f["canonical_host"])
    for r in all_repos:
        if not r["canonical_key"].startswith("local:") and "/" in r["canonical_key"]:
            forge_hosts.add(r["canonical_key"].split("/", 1)[0])
        if r["id"] != own_repo_id:
            other_display_names.append(r["display_name"])
            if not r["canonical_key"].startswith("local:"):
                other_keys.append(r["canonical_key"])
            for ak in aliases_map.get(r["id"], ()):
                if not ak.startswith("local:"):
                    other_keys.append(ak)
                if not ak.startswith("local:") and "/" in ak:
                    forge_hosts.add(ak.split("/", 1)[0])

    return {
        "all_repos": all_repos,
        "other_display_names": other_display_names,
        "other_keys": other_keys,
        "forge_hosts": sorted(forge_hosts),
        "machine_names": [m["name"] for m in machines],
        "forge_alias_map": {f["alias_host"]: f["canonical_host"] for f in forge_rows},
    }


def _machine_alive_windows() -> tuple[float, float]:
    """Returns (connector_window_s, session_window_s) from active config or defaults."""
    try:
        cfg = context.current()
        return float(cfg.actions.poste_vivant_s), float(cfg.pulse.window_s)
    except Exception:
        return 90.0, 180.0


def _enrich_presences(
    presences: Sequence[dict],
    machine_liveness: Mapping[int, Mapping[str, Optional[str]]],
    now_dt,
    alive_windows: tuple[float, float],
) -> list[dict]:
    conn_w, sess_w = alive_windows
    out: list[dict] = []
    for p in presences:
        mid = p.get("machine_id")
        online = dom.is_machine_online(
            machine_liveness.get(int(mid)) if mid is not None else None,
            now_dt,
            connector_window_s=conn_w,
            session_window_s=sess_w,
        )
        out.append({**p, "machine_online": online})
    return out


def _activity_rows_for_repo(
    owner_activity: Sequence[dict],
    display_name: str,
    presence_paths: Sequence[str],
) -> list[dom.AgentActivityRow]:
    matched: list[dom.AgentActivityRow] = []
    for row in owner_activity:
        cwds = [c for c in (row.get("cwds") or "").split(",") if c]
        if dom.agent_matches_repository(
            row.get("repo") or "",
            cwds,
            display_name=display_name,
            presence_paths=presence_paths,
        ):
            matched.append(dom.AgentActivityRow(
                agent_id=row["agent_id"],
                name=row["name"],
                machine=row["machine"],
                agent_type=row["agent_type"],
                repo=row["repo"],
                session_count=int(row["session_count"] or 0),
                last_seen_at=row["last_seen_at"],
                open_session_count=int(row.get("open_session_count") or 0),
            ))
    return matched


async def _build_repo_view(
    db,
    repo: dict,
    *,
    version: Optional[dict],
    presences: Sequence[dict],
    key_aliases: Sequence[str],
    owner_activity: Sequence[dict],
    now_dt,
    owner_threads: Sequence[dict] = (),
    machine_liveness: Mapping[int, Mapping[str, Optional[str]]] = (),
    zdr_choices: Mapping[int, Mapping[str, Any]] = (),
    alive_windows: tuple[float, float] = (90.0, 180.0),
    drifts: Sequence[dict] = (),
    mandate: Optional[dict] = None,
    include_versions: bool = False,
) -> dict[str, Any]:
    presence_paths = [p["path"] for p in presences if not p.get("archived_at")]
    matched_rows = _activity_rows_for_repo(owner_activity, repo["display_name"], presence_paths)
    matched_agent_ids = {r.agent_id for r in matched_rows}
    matched_threads = [t for t in owner_threads if t.get("agent_id") in matched_agent_ids]

    active_agents = dom.compute_active_agents(matched_rows, now_dt=now_dt)
    project_activity = dom.compute_project_activity(matched_rows, matched_threads, now_dt=now_dt)
    enriched_presences = _enrich_presences(presences, machine_liveness, now_dt, alive_windows)
    zdr_required = dom.compute_zdr_required(presences, zdr_choices)

    modified_at = version["created_at"] if version else None
    stale = dom.is_stale(
        modified_at,
        repo["verified_at"],
        now_dt,
        current_version=int(repo["current_version"]),
    )
    showable = dom.is_showable_outside(
        current_version=int(repo["current_version"]),
        preflight_ok=bool(version["preflight_ok"]) if version else False,
        title=(version["title"] if version else ""),
        mark=repo["mark"],
    )

    out: dict[str, Any] = {
        "id": repo["id"],
        "display_name": repo["display_name"],
        "canonical_key": repo["canonical_key"],
        "key_aliases": list(key_aliases),
        "status": repo["status"],
        "current_version": int(repo["current_version"]),
        "modified_at": modified_at,
        "verified_at": repo["verified_at"],
        "verified_by": repo["verified_by"],
        "mark": repo["mark"],
        "mark_reason": repo["mark_reason"],
        "mark_at": repo.get("mark_at"),
        "mark_by": repo.get("mark_by"),
        "merged_into_id": repo.get("merged_into_id"),
        "stale": stale,
        "showable_outside": showable,
        "zdr_required": zdr_required,
        "activity_score": project_activity.score,
        "activity": project_activity.as_dict(),
        "sheet": version,
        "active_agents": active_agents,
        "presences": enriched_presences,
        "drifts": list(drifts),
        "mandate": dom.format_mandate_view(mandate),
        "created_at": repo["created_at"],
        "updated_at": repo["updated_at"],
    }
    if include_versions:
        out["versions"] = await rdb.list_versions(db, repo["id"])
        out["mandate_history"] = [
            dom.format_mandate_view(m)
            for m in await rdb.list_mandate_history(db, repo["id"])
        ]
        merges = await rdb.list_active_merges_for_target(db, repo["id"])
        merged_entries = []
        for m in merges:
            merged_entries.append({
                "merge_id": m["merge_id"],
                "id": m["source_repository_id"],
                "display_name": m["display_name"],
                "canonical_key": m["canonical_key"],
                "current_version": int(m["current_version"]),
                "merged_at": m["merged_at"],
                "merged_by": m["merged_by"],
                "versions": await rdb.list_versions(db, m["source_repository_id"]),
            })
        out["merged_repositories"] = merged_entries
    return out


async def list_repositories(
    db,
    caller: Caller,
    *,
    query: str = "",
    status: Optional[str] = None,
) -> dict[str, Any]:
    if caller.is_liaison or caller.user_id is None:
        return {"items": [], "count": 0}
    now_dt = clock.now_dt()
    since_iso = (now_dt - timedelta(days=dom.ACTIVE_WINDOW_DAYS)).isoformat()
    alive_windows = _machine_alive_windows()
    repos = await rdb.list_repositories(db, caller.user_id)
    versions = await rdb.latest_versions_for_owner(db, caller.user_id)
    presences_map = await rdb.list_presences_for_owner(db, caller.user_id)
    aliases_map = await rdb.list_all_key_aliases(db, caller.user_id)
    drifts_map = await rdb.list_open_drifts_for_owner(db, caller.user_id)
    mandates_map = await rdb.list_active_mandates_for_owner(db, caller.user_id)
    activity = await rdb.owner_agent_activity(db, caller.user_id, since_iso)
    owner_threads = await rdb.owner_agent_threads(db, caller.user_id, since_iso)
    machine_liveness = await rdb.owner_machine_liveness(db, caller.user_id)
    zdr_choices = await rdb.owner_zdr_choices(db, caller.user_id)

    q = (query or "").strip()
    scored_items: list[tuple[tuple, dict[str, Any]]] = []
    for repo in repos:
        if status and status in dom.VALID_STATUSES and repo["status"] != status:
            continue
        view = await _build_repo_view(
            db,
            repo,
            version=versions.get(repo["id"]),
            presences=presences_map.get(repo["id"], ()),
            key_aliases=aliases_map.get(repo["id"], ()),
            owner_activity=activity,
            owner_threads=owner_threads,
            machine_liveness=machine_liveness,
            zdr_choices=zdr_choices,
            alive_windows=alive_windows,
            now_dt=now_dt,
            drifts=drifts_map.get(repo["id"], ()),
            mandate=mandates_map.get(repo["id"]),
        )
        act_score = int(view.get("activity_score") or 0)
        status_rank = 0 if view["status"] == "active" else 1
        last_at = (view.get("activity") or {}).get("last_activity_at") or ""
        last_dt = dom.parse_iso(last_at)
        last_ts = last_dt.timestamp() if last_dt is not None else 0.0
        if q:
            rel = dom.score_repository_query(view, q)
            if rel <= 0:
                continue
            combined = rel + dom.activity_boost(act_score)
            sort_key = (status_rank, -combined, -rel, -act_score, view["display_name"].lower())
        else:
            sort_key = (status_rank, -act_score, -last_ts, view["display_name"].lower())
        scored_items.append((sort_key, view))

    scored_items.sort(key=lambda pair: pair[0])
    items = [pair[1] for pair in scored_items]
    out: dict[str, Any] = {"items": items, "count": len(items)}
    notice = await _confidentiality_notice_for_caller(db, caller)
    if notice is not None:
        out["confidentiality_notice"] = notice
    return out


async def ui_overview(db, caller: Caller, *, query: str = "", status: Optional[str] = None) -> dict[str, Any]:
    data = await list_repositories(db, caller, query=query, status=status)
    forge_aliases = await rdb.list_forge_aliases(db, caller.user_id) if caller.user_id else []
    raw_machines = await rdb.owner_machines(db, caller.user_id) if caller.user_id else []
    liveness = await rdb.owner_machine_liveness(db, caller.user_id) if caller.user_id else {}
    now_dt = clock.now_dt()
    conn_w, sess_w = _machine_alive_windows()
    machines = [
        {
            **m,
            "online": dom.is_machine_online(
                liveness.get(int(m["id"])),
                now_dt,
                connector_window_s=conn_w,
                session_window_s=sess_w,
            ),
        }
        for m in raw_machines
    ]
    items = data["items"]
    return {
        "items": items,
        "count": len(items),
        "summary": {
            "total": len(items),
            "active": sum(1 for x in items if x["status"] == "active"),
            "archived": sum(1 for x in items if x["status"] == "archived"),
            "without_sheet": sum(1 for x in items if x["current_version"] == 0),
            "to_review": sum(1 for x in items if x["mark"] == "to_review"),
            "disputed": sum(1 for x in items if x["mark"] == "disputed"),
            "stale": sum(1 for x in items if x["stale"] and x["current_version"] > 0),
        },
        "forge_aliases": forge_aliases,
        "machines": machines,
    }


async def get_repository(
    db,
    caller: Caller,
    repo_id: int,
    *,
    include_versions: bool = False,
) -> dict[str, Any]:
    repo = await rdb.get_repository(db, repo_id)
    if repo is None:
        raise dom.neutral_not_found(repo_id)
    dom.check_can_read_repository(
        caller_user_id=caller.user_id,
        repo_owner_user_id=repo["owner_user_id"],
        is_liaison=caller.is_liaison,
        identifier=repo_id,
    )
    active = await rdb.resolve_active_repository(db, repo)
    view = await _hydrate_single(db, active or repo, include_versions=include_versions)
    notice = await _confidentiality_notice_for_caller(db, caller)
    if notice is not None:
        view["confidentiality_notice"] = notice
    return view


async def get_repository_by_name(
    db,
    caller: Caller,
    display_name: str,
    *,
    include_versions: bool = False,
) -> dict[str, Any]:
    name = (display_name or "").strip()
    if caller.is_liaison or caller.user_id is None or not name:
        raise dom.neutral_not_found(name or "-")
    repo = await rdb.get_repository_by_name(db, caller.user_id, name)
    if repo is None:
        raise dom.neutral_not_found(name)
    view = await _hydrate_single(db, repo, include_versions=include_versions)
    notice = await _confidentiality_notice_for_caller(db, caller)
    if notice is not None:
        view["confidentiality_notice"] = notice
    return view


async def _hydrate_single(db, repo: dict, *, include_versions: bool) -> dict[str, Any]:
    now_dt = clock.now_dt()
    since_iso = (now_dt - timedelta(days=dom.ACTIVE_WINDOW_DAYS)).isoformat()
    alive_windows = _machine_alive_windows()
    version = (
        await rdb.get_version(db, repo["id"], int(repo["current_version"]))
        if int(repo["current_version"]) > 0
        else None
    )
    presences = await rdb.list_presences(db, repo["id"])
    aliases = [a["alias_key"] for a in await rdb.list_key_aliases(db, repo["id"])]
    drifts = await rdb.list_open_drifts(db, repo["id"])
    mandate = await rdb.get_active_mandate(db, repo["id"])
    activity = await rdb.owner_agent_activity(db, repo["owner_user_id"], since_iso)
    owner_threads = await rdb.owner_agent_threads(db, repo["owner_user_id"], since_iso)
    machine_liveness = await rdb.owner_machine_liveness(db, repo["owner_user_id"])
    zdr_choices = await rdb.owner_zdr_choices(db, repo["owner_user_id"])
    return await _build_repo_view(
        db,
        repo,
        version=version,
        presences=presences,
        key_aliases=aliases,
        owner_activity=activity,
        owner_threads=owner_threads,
        machine_liveness=machine_liveness,
        zdr_choices=zdr_choices,
        alive_windows=alive_windows,
        now_dt=now_dt,
        drifts=drifts,
        mandate=mandate,
        include_versions=include_versions,
    )


async def who_handles(db, caller: Caller, topic: str) -> dict[str, Any]:
    if caller.is_liaison or caller.user_id is None:
        return {"topic": (topic or "").strip(), "results": [], "hint": None}
    listed = await list_repositories(db, caller)
    entries: list[dom.RepoSearchEntry] = []
    for item in listed["items"]:
        sheet = item.get("sheet")
        if not sheet:
            continue
        refs = tuple(
            dom.ReferenceEntry(
                topic=str(r.get("topic") or ""),
                target_repository_id=r.get("target_repository_id"),
                target_display_name=str(r.get("target_display_name") or ""),
                note=str(r.get("note") or ""),
            )
            for r in (sheet.get("references") or ())
            if isinstance(r, dict)
        )
        machines = tuple(
            {
                "machine": str(p.get("machine") or ""),
                "online": bool(p.get("machine_online")),
            }
            for p in (item.get("presences") or ())
            if not p.get("archived_at") and p.get("machine")
        )
        entries.append(dom.RepoSearchEntry(
            repository_id=item["id"],
            display_name=item["display_name"],
            title=sheet.get("title") or "",
            mission=sheet.get("mission") or "",
            purpose=sheet.get("purpose") or "",
            what_to_ask=tuple(sheet.get("what_to_ask") or ()),
            responsibilities=sheet.get("responsibilities") or "",
            out_of_scope=tuple(sheet.get("out_of_scope") or ()),
            references=refs,
            status=item["status"],
            activity_score=int(item.get("activity_score") or 0),
            machines=machines,
        ))
    result = dom.rank_who_handles(entries, topic)
    notice = listed.get("confidentiality_notice")
    if notice:
        result["confidentiality_notice"] = notice
    return result


def _normalize_references(
    raw_refs: Sequence[Any],
    repos_by_id: dict[int, dict],
    repos_by_name: dict[str, dict],
) -> list[dict[str, Any]]:
    out: list[dict[str, Any]] = []
    for item in raw_refs or ():
        if not isinstance(item, dict):
            continue
        topic = str(item.get("topic") or "").strip()
        note = str(item.get("note") or "").strip()
        tid = item.get("target_repository_id")
        tname = str(item.get("target_display_name") or "").strip()
        if tid is not None and int(tid) in repos_by_id:
            target = repos_by_id[int(tid)]
            tid = target["id"]
            tname = target["display_name"]
        elif tname and tname.lower() in repos_by_name:
            target = repos_by_name[tname.lower()]
            tid = target["id"]
            tname = target["display_name"]
        else:
            tid = None
        if not topic and not tname:
            continue
        out.append({
            "topic": topic[:300],
            "target_repository_id": tid,
            "target_display_name": tname[:200],
            "note": note[:300],
        })
    return out


def _session_matches_repo(caller: Caller, repo: dict, presences: Sequence[dict]) -> bool:
    if caller.is_operator:
        return True
    if caller.repository_id is not None and caller.repository_id == repo["id"]:
        return True
    paths = [p["path"] for p in presences if not p.get("archived_at")]
    cwds = [p for p in (caller.repo_root, caller.cwd) if p]
    return dom.agent_matches_repository(
        caller.agent_repo,
        cwds,
        display_name=repo["display_name"],
        presence_paths=paths,
    )


async def create_repository(
    db,
    caller: Caller,
    *,
    display_name: str,
    remote: str = "",
    path: str = "",
    role: str = "",
    machine: str = "",
    status: str = "active",
) -> dict[str, Any]:
    if caller.is_liaison or caller.user_id is None:
        raise AgoraError(
            403, "hors_portee",
            why="This session cannot register a project in the personal directory.",
            what_to_do="Use a working session in the owner's universe or the web interface.",
        )
    disp = (display_name or "").strip().strip("/")
    if not disp or len(disp) > dom.DISPLAY_NAME_MAX:
        raise AgoraError(
            422, "champ_invalide",
            why=f"display_name must be 1 to {dom.DISPLAY_NAME_MAX} characters.",
            what_to_do="Provide a valid project display name (e.g. `personal/app`).",
        )
    if status not in dom.VALID_STATUSES:
        raise AgoraError(
            422, "champ_invalide",
            why=f"status must be one of {sorted(dom.VALID_STATUSES)}.",
            what_to_do="Use `active` or `archived`.",
        )
    ctx = await _owner_preflight_context(db, caller.user_id, None)
    target_machine_name = (machine or caller.machine_name or "").strip()
    target_path = (path or caller.cwd or "").strip()
    canonical_key = dom.normalize_remote(remote, ctx["forge_alias_map"]) if remote.strip() else ""
    if not canonical_key:
        if target_machine_name and target_path:
            canonical_key = dom.fallback_key(target_machine_name, target_path)
        else:
            canonical_key = f"local:{(target_machine_name or 'manual').lower()}:{disp.lower()}"

    existing = (
        await rdb.get_repository_by_key(db, caller.user_id, canonical_key)
        or await rdb.get_repository_by_name(db, caller.user_id, disp)
    )
    if existing is not None:
        raise AgoraError(
            409, "repository_exists",
            why=f"Project `{existing['display_name']}` is already registered (id {existing['id']}).",
            what_to_do=f"Update its sheet via PUT /api/v3/projects/{existing['id']}/sheet.",
            repository_id=existing["id"],
            display_name=existing["display_name"],
        )

    now = clock.now()
    try:
        repo = await rdb.create_repository(
            db,
            owner_user_id=caller.user_id,
            canonical_key=canonical_key,
            display_name=disp,
            status=status,
            now=now,
        )
    except sqlite3.IntegrityError:
        raise AgoraError(
            409, "repository_exists",
            why=f"A project with name `{disp}` or key `{canonical_key}` already exists.",
            what_to_do="Read the existing project and update its sheet.",
        ) from None

    if target_path and target_machine_name:
        mrow = await rdb.owner_machine_by_name(db, caller.user_id, target_machine_name)
        if mrow is not None:
            await rdb.upsert_presence(
                db,
                repository_id=repo["id"],
                machine_id=mrow["id"],
                path=target_path[:dom.PATH_MAX],
                role=(role or "").strip()[:dom.ROLE_MAX],
                now=now,
                by=caller.author_label,
            )
    return await _hydrate_single(db, repo, include_versions=False)


def _sheet_from_payload(payload: dict[str, Any]) -> tuple[dom.ShowableSheet, list[dom.ReferenceEntry]]:
    sheet = dom.ShowableSheet(
        title=str(payload.get("title") or "").strip(),
        mission=" ".join(str(payload.get("mission") or "").split()),
        purpose=str(payload.get("purpose") or "").strip(),
        what_to_ask=tuple(str(x).strip() for x in (payload.get("what_to_ask") or ()) if str(x).strip()),
        responsibilities=str(payload.get("responsibilities") or "").strip(),
        out_of_scope=tuple(str(x).strip() for x in (payload.get("out_of_scope") or ()) if str(x).strip()),
        status=str(payload.get("status") or "active").strip(),
    )
    refs = [
        dom.ReferenceEntry(
            topic=str(r.get("topic") or "").strip(),
            target_repository_id=r.get("target_repository_id"),
            target_display_name=str(r.get("target_display_name") or "").strip(),
            note=str(r.get("note") or "").strip(),
        )
        for r in (payload.get("references") or ())
        if isinstance(r, dict)
    ]
    return sheet, refs


async def check_sheet(
    db,
    caller: Caller,
    repo_id: int,
    payload: dict[str, Any],
) -> dict[str, Any]:
    repo = await rdb.get_repository(db, repo_id)
    if repo is None:
        raise dom.neutral_not_found(repo_id)
    dom.check_can_read_repository(
        caller_user_id=caller.user_id,
        repo_owner_user_id=repo["owner_user_id"],
        is_liaison=caller.is_liaison,
        identifier=repo_id,
    )
    sheet, refs = _sheet_from_payload(payload)
    project_key = str(payload.get("project_key") or "").strip() or None
    reason = str(payload.get("reason") or "").strip()
    dom.validate_sheet_fields(sheet, refs, project_key, reason)
    ctx = await _owner_preflight_context(db, repo["owner_user_id"], repo["id"])
    issues = dom.check_sheet_preflight(
        sheet,
        own_display_name=repo["display_name"],
        other_display_names=ctx["other_display_names"],
        machine_names=ctx["machine_names"],
        forge_hosts=ctx["forge_hosts"],
        other_keys=ctx["other_keys"],
    )
    return {
        "ok": len(issues) == 0,
        "issues": [i.as_dict() for i in issues],
    }


async def write_sheet(
    db,
    caller: Caller,
    repo_id: int,
    payload: dict[str, Any],
) -> dict[str, Any]:
    repo = await rdb.get_repository(db, repo_id)
    if repo is None:
        raise dom.neutral_not_found(repo_id)
    presences = await rdb.list_presences(db, repo["id"])
    dom.check_can_write_sheet(
        is_operator=caller.is_operator,
        caller_user_id=caller.user_id,
        repo_owner_user_id=repo["owner_user_id"],
        is_liaison=caller.is_liaison,
        session_matches_repo=_session_matches_repo(caller, repo, presences),
        identifier=repo["display_name"],
    )
    sheet, refs = _sheet_from_payload(payload)
    project_key = str(payload.get("project_key") or "").strip() or None
    reason = str(payload.get("reason") or "").strip()
    dom.validate_sheet_fields(sheet, refs, project_key, reason)

    base_version = payload.get("base_version")
    if base_version is None or not isinstance(base_version, int) or base_version < 0:
        raise AgoraError(
            422, "champ_invalide",
            why="base_version is required (0 for a first sheet, or the current version number).",
            what_to_do="Read the project first and pass its current_version as base_version.",
        )

    ctx = await _owner_preflight_context(db, repo["owner_user_id"], repo["id"])
    issues = dom.check_sheet_preflight(
        sheet,
        own_display_name=repo["display_name"],
        other_display_names=ctx["other_display_names"],
        machine_names=ctx["machine_names"],
        forge_hosts=ctx["forge_hosts"],
        other_keys=ctx["other_keys"],
    )
    dom.raise_preflight_refusal(issues)

    repos_by_id = {r["id"]: r for r in ctx["all_repos"]}
    repos_by_name = {r["display_name"].lower(): r for r in ctx["all_repos"]}
    norm_refs = _normalize_references(payload.get("references") or (), repos_by_id, repos_by_name)

    prev_version = await rdb.get_version(db, repo["id"], base_version) if base_version > 0 else None

    now = clock.now()
    now_dt = clock.now_dt()
    ok, new_ver, actual_version = await rdb.append_sheet_version(
        db,
        repository_id=repo["id"],
        expected_base_version=base_version,
        title=sheet.title,
        mission=sheet.mission,
        purpose=sheet.purpose,
        what_to_ask=sheet.what_to_ask,
        responsibilities=sheet.responsibilities,
        out_of_scope=sheet.out_of_scope,
        status=sheet.status,
        references=norm_refs,
        project_key=project_key,
        author_kind=caller.author_kind,
        author_label=caller.author_label,
        author_agent_id=caller.agent_id,
        author_session_id=caller.session_id,
        author_machine=caller.machine_name or None,
        reason=reason,
        preflight_ok=True,
        preflight_issues=(),
        restored_from=None,
        mark=None,
        mark_reason=None,
        now=now,
    )
    if not ok:
        latest = await rdb.get_version(db, repo["id"], actual_version) if actual_version > 0 else None
        raise AgoraError(
            409, "version_perimee",
            why=f"Sheet version changed concurrently: expected base_version {base_version}, "
                f"current version is {actual_version}.",
            what_to_do="Read the latest sheet version, reconcile your changes, and retry with the new base_version.",
            current_version=actual_version,
            sheet=latest,
        )
    if caller.author_kind == "human":
        await rdb.resolve_open_alerts_for_repo(
            db,
            repo["id"],
            resolved_at=now,
            resolved_by=caller.author_label,
            resolution="superseded",
        )
    else:
        await rdb.resolve_open_alerts_for_repo(
            db,
            repo["id"],
            resolved_at=now,
            resolved_by=caller.author_label,
            resolution="superseded",
            kinds=("dispute_unanswered",),
        )
        alert_spec = dom.detect_edit_alert(prev_version, new_ver, now_dt=now_dt)
        if alert_spec is not None:
            await rdb.create_alert(
                db,
                owner_user_id=repo["owner_user_id"],
                repository_id=repo["id"],
                kind=alert_spec["kind"],
                base_version=alert_spec["base_version"],
                new_version=alert_spec["new_version"],
                actor_label=caller.author_label,
                reason=reason,
                diff=alert_spec["diff"],
                dispute_at=None,
                now=now,
            )
    await rdb.resolve_open_drifts_for_repo(
        db,
        repo["id"],
        resolved_at=now,
        resolved_by=caller.author_label,
        resolution="sheet_updated",
    )
    updated_repo = await rdb.get_repository(db, repo["id"])
    return await _hydrate_single(db, updated_repo, include_versions=False)


async def verify_sheet(db, caller: Caller, repo_id: int) -> dict[str, Any]:
    repo = await rdb.get_repository(db, repo_id)
    if repo is None:
        raise dom.neutral_not_found(repo_id)
    presences = await rdb.list_presences(db, repo["id"])
    dom.check_can_write_sheet(
        is_operator=caller.is_operator,
        caller_user_id=caller.user_id,
        repo_owner_user_id=repo["owner_user_id"],
        is_liaison=caller.is_liaison,
        session_matches_repo=_session_matches_repo(caller, repo, presences),
        identifier=repo["display_name"],
    )
    if int(repo["current_version"]) <= 0:
        raise AgoraError(
            409, "aucune_version",
            why=f"Project `{repo['display_name']}` has no sheet to verify yet.",
            what_to_do="Write a first sheet version before verifying it.",
        )
    now = clock.now()
    await rdb.stamp_verified(db, repo["id"], now, caller.author_label)
    await rdb.resolve_open_drifts_for_repo(
        db,
        repo["id"],
        resolved_at=now,
        resolved_by=caller.author_label,
        resolution="verified",
    )
    updated = await rdb.get_repository(db, repo["id"])
    return await _hydrate_single(db, updated, include_versions=False)


async def restore_version(
    db,
    caller: Caller,
    repo_id: int,
    target_version: int,
    reason: str = "",
    *,
    _resolve_alerts: bool = True,
) -> dict[str, Any]:
    repo = await rdb.get_repository(db, repo_id)
    if repo is None:
        raise dom.neutral_not_found(repo_id)
    dom.check_can_read_repository(
        caller_user_id=caller.user_id,
        repo_owner_user_id=repo["owner_user_id"],
        is_liaison=False,
        identifier=repo_id,
    )
    source = await rdb.get_version(db, repo["id"], target_version)
    if source is None:
        raise AgoraError(
            404, "aucune_version",
            why=f"Project `{repo['display_name']}` has no version {target_version}.",
            what_to_do="Check the version list before restoring.",
        )
    sheet = dom.ShowableSheet(
        title=source["title"],
        mission=source["mission"],
        purpose=source["purpose"],
        what_to_ask=tuple(source["what_to_ask"]),
        responsibilities=source["responsibilities"],
        out_of_scope=tuple(source["out_of_scope"]),
        status=source["status"],
    )
    ctx = await _owner_preflight_context(db, repo["owner_user_id"], repo["id"])
    issues = dom.check_sheet_preflight(
        sheet,
        own_display_name=repo["display_name"],
        other_display_names=ctx["other_display_names"],
        machine_names=ctx["machine_names"],
        forge_hosts=ctx["forge_hosts"],
        other_keys=ctx["other_keys"],
    )
    pf_ok = len(issues) == 0 and bool(sheet.title.strip())
    mark = None if pf_ok else "to_review"
    mark_reason = (
        None
        if pf_ok
        else f"Restored from v{target_version} with {len(issues)} pre-flight issue(s) or empty title"
    )
    now = clock.now()
    note = (reason or "").strip() or f"Restored from v{target_version}"
    ok, _, actual = await rdb.append_sheet_version(
        db,
        repository_id=repo["id"],
        expected_base_version=int(repo["current_version"]),
        title=sheet.title,
        mission=sheet.mission,
        purpose=sheet.purpose,
        what_to_ask=sheet.what_to_ask,
        responsibilities=sheet.responsibilities,
        out_of_scope=sheet.out_of_scope,
        status=sheet.status,
        references=source["references"],
        project_key=source["project_key"],
        author_kind="human",
        author_label=caller.author_label,
        author_agent_id=None,
        author_session_id=None,
        author_machine=None,
        reason=note[:dom.REASON_MAX],
        preflight_ok=pf_ok,
        preflight_issues=[i.as_dict() for i in issues],
        restored_from=target_version,
        mark=mark,
        mark_reason=mark_reason,
        now=now,
    )
    if not ok:
        raise AgoraError(
            409, "version_perimee",
            why=f"Concurrent sheet change (current version is {actual}).",
            what_to_do="Reload the sheet and retry the restore.",
            current_version=actual,
        )
    if _resolve_alerts:
        await rdb.resolve_open_alerts_for_repo(
            db,
            repo["id"],
            resolved_at=now,
            resolved_by=caller.author_label,
            resolution="superseded",
        )
    await rdb.resolve_open_drifts_for_repo(
        db,
        repo["id"],
        resolved_at=now,
        resolved_by=caller.author_label,
        resolution="sheet_updated",
    )
    updated = await rdb.get_repository(db, repo["id"])
    return await _hydrate_single(db, updated, include_versions=True)


async def update_keys(
    db,
    caller: Caller,
    repo_id: int,
    *,
    canonical_key: str,
    key_aliases: Sequence[str],
) -> dict[str, Any]:
    repo = await rdb.get_repository(db, repo_id)
    if repo is None:
        raise dom.neutral_not_found(repo_id)
    dom.check_can_read_repository(
        caller_user_id=caller.user_id,
        repo_owner_user_id=repo["owner_user_id"],
        is_liaison=False,
        identifier=repo_id,
    )
    ctx = await _owner_preflight_context(db, repo["owner_user_id"], repo["id"])
    raw_key = (canonical_key or "").strip()
    norm_key = dom.normalize_remote(raw_key, ctx["forge_alias_map"]) or raw_key
    if not norm_key or len(norm_key) > dom.KEY_MAX:
        raise AgoraError(
            422, "champ_invalide",
            why=f"canonical_key must be 1 to {dom.KEY_MAX} characters.",
            what_to_do="Provide a valid project key or remote.",
        )
    norm_aliases: list[str] = []
    seen = {norm_key.lower()}
    for ak in key_aliases or ():
        s = (ak or "").strip()
        if not s:
            continue
        nk = dom.normalize_remote(s, ctx["forge_alias_map"]) or s
        if nk.lower() not in seen and len(nk) <= dom.KEY_MAX:
            seen.add(nk.lower())
            norm_aliases.append(nk)
    try:
        await rdb.update_repository_keys(
            db, repo["id"], repo["owner_user_id"], norm_key, norm_aliases, clock.now()
        )
    except sqlite3.IntegrityError:
        raise AgoraError(
            409, "repository_exists",
            why="That key or alias is already assigned to another project.",
            what_to_do="Use a unique key and unique aliases.",
        ) from None
    updated = await rdb.get_repository(db, repo["id"])
    return await _hydrate_single(db, updated, include_versions=True)


async def write_presence(
    db,
    caller: Caller,
    repo_id: int,
    machine_name: str,
    *,
    path: str,
    role: str = "",
) -> dict[str, Any]:
    repo = await rdb.get_repository(db, repo_id)
    if repo is None:
        raise dom.neutral_not_found(repo_id)
    dom.check_can_write_presence(
        is_operator=caller.is_operator,
        caller_user_id=caller.user_id,
        repo_owner_user_id=repo["owner_user_id"],
        is_liaison=caller.is_liaison,
        caller_machine_name=caller.machine_name,
        target_machine_name=machine_name,
        identifier=repo["display_name"],
    )
    mrow = await rdb.owner_machine_by_name(db, repo["owner_user_id"], machine_name)
    if mrow is None:
        raise AgoraError(
            404, "machine_invalide",
            why=f"No machine `{machine_name}` in your universe.",
            what_to_do="Use the name of one of your enrolled machines.",
            machine=machine_name,
        )
    clean_path = (path or "").strip()
    if not clean_path or len(clean_path) > dom.PATH_MAX:
        raise AgoraError(
            422, "champ_invalide",
            why=f"path must be 1 to {dom.PATH_MAX} characters.",
            what_to_do="Provide the local filesystem path of the project on this machine.",
        )
    clean_role = (role or "").strip()
    if len(clean_role) > dom.ROLE_MAX:
        raise AgoraError(
            422, "champ_invalide",
            why=f"role must be at most {dom.ROLE_MAX} characters.",
            what_to_do="Shorten the declared presence role.",
        )
    presence = await rdb.upsert_presence(
        db,
        repository_id=repo["id"],
        machine_id=mrow["id"],
        path=clean_path,
        role=clean_role,
        now=clock.now(),
        by=caller.author_label,
    )
    return {"presence": presence}


async def list_versions(db, caller: Caller, repo_id: int) -> dict[str, Any]:
    repo = await rdb.get_repository(db, repo_id)
    if repo is None:
        raise dom.neutral_not_found(repo_id)
    dom.check_can_read_repository(
        caller_user_id=caller.user_id,
        repo_owner_user_id=repo["owner_user_id"],
        is_liaison=caller.is_liaison,
        identifier=repo_id,
    )
    versions = await rdb.list_versions(db, repo["id"])
    return {"repository_id": repo["id"], "display_name": repo["display_name"], "versions": versions}


async def get_version(db, caller: Caller, repo_id: int, version: int) -> dict[str, Any]:
    repo = await rdb.get_repository(db, repo_id)
    if repo is None:
        raise dom.neutral_not_found(repo_id)
    dom.check_can_read_repository(
        caller_user_id=caller.user_id,
        repo_owner_user_id=repo["owner_user_id"],
        is_liaison=caller.is_liaison,
        identifier=repo_id,
    )
    v = await rdb.get_version(db, repo["id"], version)
    if v is None:
        raise AgoraError(
            404, "aucune_version",
            why=f"Project `{repo['display_name']}` has no version {version}.",
            what_to_do="List versions with GET /api/v3/projects/{id}/versions.",
        )
    return v


# -- Forge aliases -----------------------------------------------------------

async def list_forge_aliases(db, caller: Caller) -> dict[str, Any]:
    if caller.is_liaison or caller.user_id is None:
        return {"items": []}
    return {"items": await rdb.list_forge_aliases(db, caller.user_id)}


async def upsert_forge_alias(
    db, caller: Caller, *, alias_host: str, canonical_host: str
) -> dict[str, Any]:
    ah = dom.normalize_forge_host(alias_host)
    ch = dom.normalize_forge_host(canonical_host)
    if not ah or not ch:
        raise AgoraError(
            422, "champ_invalide",
            why="Both alias_host and canonical_host are required.",
            what_to_do="Provide two valid hostnames (e.g. an IP and its canonical domain).",
        )
    if ah == ch:
        raise AgoraError(
            422, "champ_invalide",
            why="alias_host and canonical_host must differ.",
            what_to_do="Map an alternate host to its distinct canonical forge host.",
        )
    row = await rdb.upsert_forge_alias(db, caller.user_id, ah, ch, clock.now(), caller.author_label)
    return {"alias": row}


async def delete_forge_alias(db, caller: Caller, alias_id: int) -> dict[str, Any]:
    deleted = await rdb.delete_forge_alias(db, caller.user_id, alias_id)
    if not deleted:
        raise AgoraError(
            404, "inconnu",
            why=f"No forge alias {alias_id}.",
            what_to_do="List forge aliases before deleting.",
            resource="forge_alias",
            id=alias_id,
        )
    return {"deleted": True, "id": alias_id}


# -- Session arrival, welcome block & end-of-session prompt ------------------

async def _forge_alias_map(db, owner_user_id: int) -> dict[str, str]:
    rows = await rdb.list_forge_aliases(db, owner_user_id)
    return {r["alias_host"]: r["canonical_host"] for r in rows}


async def _find_existing_for_session(
    db,
    *,
    owner_user_id: int,
    machine_id: int,
    machine_name: str,
    normalized_remote: str,
    repo_root: str,
    cwd: str,
) -> Optional[dict]:
    if normalized_remote:
        found = await rdb.get_repository_by_key(db, owner_user_id, normalized_remote)
        if found is not None:
            return found
    for path in (repo_root, cwd):
        if not path:
            continue
        found = await rdb.get_repository_by_presence_path(db, owner_user_id, machine_id, path)
        if found is not None:
            return found
        fb = dom.fallback_key(machine_name, path)
        if fb:
            found = await rdb.get_repository_by_key(db, owner_user_id, fb)
            if found is not None:
                return found
    return None


async def resolve_on_session_arrival(
    db,
    *,
    machine_id: int,
    machine_name: str,
    session_id: int,
    agent_handle: str,
    repo_slug: str,
    cwd: Optional[str],
    repo_remote: Optional[str],
    repo_root: Optional[str],
) -> Optional[dict]:
    """Resolves or registers a repository when a session declares itself.

    - Liaison sessions never touch the owner's repository directory.
    - Ignored repositories (for this machine) are skipped completely.
    - Worktrees are resolved through `repo_root` (the main git root), so their
      ephemeral path never creates a duplicate entry or overwrites presence.
    - Folders without a git remote that are not already registered are treated
      as plain working folders (neither created nor prompted).
    """
    if await adb.is_liaison(db, session_id):
        return None
    owner_user_id = await rdb.owner_of_machine(db, machine_id)
    if owner_user_id is None:
        return None

    clean_cwd = (cwd or "").strip()
    clean_root = (repo_root or "").strip()
    ignored_map = await cdb.ignored_repository_rows(db, machine_id)
    if dom.is_repository_ignored(
        ignored_map.get(machine_id, ()),
        repo_root=clean_root,
        cwd=clean_cwd,
        repo_name=repo_slug,
    ):
        await identities.set_session_repository(db, session_id, None)
        return None

    forge_map = await _forge_alias_map(db, owner_user_id)
    norm_remote = dom.normalize_remote(repo_remote or "", forge_map)
    now = clock.now()

    repo = await _find_existing_for_session(
        db,
        owner_user_id=owner_user_id,
        machine_id=machine_id,
        machine_name=machine_name,
        normalized_remote=norm_remote,
        repo_root=clean_root,
        cwd=clean_cwd,
    )

    if repo is not None:
        if norm_remote and str(repo["canonical_key"]).startswith("local:"):
            await rdb.upgrade_local_key(
                db, repo["id"], owner_user_id, norm_remote, repo["canonical_key"], now
            )
            repo = await rdb.get_repository(db, repo["id"]) or repo
    elif norm_remote:
        all_repos = await rdb.list_repositories(db, owner_user_id)
        display_name = dom.suggest_display_name(
            repo_slug,
            norm_remote,
            (r["display_name"] for r in all_repos),
        )
        try:
            repo = await rdb.create_repository(
                db,
                owner_user_id=owner_user_id,
                canonical_key=norm_remote,
                display_name=display_name,
                status="active",
                now=now,
            )
        except sqlite3.IntegrityError:
            repo = await rdb.get_repository_by_key(db, owner_user_id, norm_remote)

    if repo is None:
        await identities.set_session_repository(db, session_id, None)
        return None

    presence_path = clean_root or (clean_cwd if norm_remote else "")
    if presence_path:
        await rdb.ensure_presence_from_session(
            db,
            repository_id=repo["id"],
            machine_id=machine_id,
            path=presence_path[:dom.PATH_MAX],
            now=now,
            by=agent_handle[:120],
        )
    await identities.set_session_repository(db, session_id, repo["id"])
    return repo


async def _resolve_repo_for_existing_session(db, session: Session) -> Optional[dict]:
    if session.machine_id is None:
        return None
    owner_user_id = await rdb.owner_of_machine(db, session.machine_id)
    if owner_user_id is None:
        return None
    ignored_map = await cdb.ignored_repository_rows(db, session.machine_id)
    if dom.is_repository_ignored(
        ignored_map.get(session.machine_id, ()),
        repo_root=session.repo_root,
        cwd=session.cwd,
        repo_name=session.repo,
    ):
        return None
    if session.repository_id is not None:
        repo = await rdb.get_repository(db, session.repository_id)
        if repo is not None and repo["owner_user_id"] == owner_user_id:
            return await rdb.resolve_active_repository(db, repo) or repo
    forge_map = await _forge_alias_map(db, owner_user_id)
    norm_remote = dom.normalize_remote(session.repo_remote or "", forge_map)
    return await _find_existing_for_session(
        db,
        owner_user_id=owner_user_id,
        machine_id=session.machine_id,
        machine_name=session.machine or "",
        normalized_remote=norm_remote,
        repo_root=(session.repo_root or "").strip(),
        cwd=(session.cwd or "").strip(),
    )


async def welcome_repository_for_session(
    db,
    session: Session,
    *,
    command_access: bool = True,
) -> Optional[dict[str, Any]]:
    """Builds the 'Your repository' block for a session's welcome sheet."""
    if await adb.is_liaison(db, session.id):
        return None
    repo = await _resolve_repo_for_existing_session(db, session)
    if repo is None:
        return None
    view = await _hydrate_single(db, repo, include_versions=False)
    open_drifts = view.get("drifts") or []
    machine_drift = None
    if open_drifts:
        ordered = sorted(
            open_drifts,
            key=lambda d: (0 if session.machine_id and d.get("machine_id") == session.machine_id else 1, d.get("detected_at") or "", int(d.get("id") or 0)),
        )
        lead = ordered[0]
        summary = str(lead.get("summary") or "").strip()
        if len(ordered) > 1 and summary:
            summary = f"{summary} (+{len(ordered) - 1} more)"
        machine_drift = {
            "id": lead["id"],
            "summary": summary,
            "since": lead.get("detected_at"),
            "machine": lead.get("machine") or "",
            "kind": lead.get("kind") or "",
            "subject": lead.get("subject") or "",
        }
    return dom.welcome_repository_block(
        view,
        is_liaison=False,
        now_dt=clock.now_dt(),
        command_access=command_access,
        machine_drift=machine_drift,
    )


async def check_session_end(
    db,
    caller: Caller,
    session: Session,
    *,
    merged_on_main: bool,
    main_branch: str = "main",
    command_access: bool = True,
) -> dict[str, Any]:
    """Evaluates and atomically claims the at-most-once end-of-session question."""
    if session.end_prompt_at is not None:
        return {"ask": False, "reason": "already_asked"}
    if caller.is_liaison:
        return {"ask": False, "reason": "liaison"}
    repo = await _resolve_repo_for_existing_session(db, session)
    touched = False
    if repo is not None:
        touched = await rdb.session_touched_sheet(
            db, repo["id"], session.id, caller.author_label, session.started_at
        )
    decision = dom.end_of_session_decision(
        is_liaison=caller.is_liaison,
        merged_on_main=merged_on_main,
        already_asked=session.end_prompt_at is not None,
        already_updated_in_session=touched,
        repo_view=repo,
        main_branch=main_branch,
        command_access=command_access,
    )
    if not decision.get("ask"):
        return decision
    claimed = await identities.claim_end_prompt(db, session.id, clock.now())
    if not claimed:
        return {"ask": False, "reason": "already_asked"}
    return decision


# -- Disputes, "For You" alerts & reversible repository merges ---------------

async def dispute_sheet(
    db,
    caller: Caller,
    repo_id: int,
    *,
    reason: str,
) -> dict[str, Any]:
    """Marks a repository's sheet as disputed with a reason and timestamp.

    Callable by any non-liaison session (or owner) in the same owner's universe,
    especially sessions working on other repositories. Every session working on
    the disputed repository sees the dispute in its welcome block; correcting
    the sheet clears the mark.
    """
    repo = await rdb.get_repository(db, repo_id)
    if repo is None:
        raise dom.neutral_not_found(repo_id)
    dom.check_can_read_repository(
        caller_user_id=caller.user_id,
        repo_owner_user_id=repo["owner_user_id"],
        is_liaison=caller.is_liaison,
        identifier=repo_id,
    )
    active = await rdb.resolve_active_repository(db, repo) or repo
    if int(active["current_version"]) <= 0:
        raise AgoraError(
            409, "aucune_version",
            why=f"Project `{active['display_name']}` has no sheet to dispute yet.",
            what_to_do="Wait until a sheet is written before disputing it.",
        )
    clean_reason = " ".join((reason or "").split()).strip()
    if not clean_reason or len(clean_reason) > dom.REASON_MAX:
        raise AgoraError(
            422, "champ_invalide",
            why=f"reason must be 1 to {dom.REASON_MAX} characters.",
            what_to_do="Explain concretely what is inaccurate on this sheet.",
        )
    now = clock.now()
    await rdb.set_mark(
        db,
        active["id"],
        mark="disputed",
        mark_reason=clean_reason,
        mark_at=now,
        mark_by=caller.author_label,
        now=now,
    )
    updated = await rdb.get_repository(db, active["id"])
    return await _hydrate_single(db, updated, include_versions=False)


async def declare_same(
    db,
    caller: Caller,
    repo_a_id: int,
    repo_b_id: int,
) -> dict[str, Any]:
    """Declares two repositories in the same owner's universe to be the same repository.

    Keeps the entry with the most recent sheet, retains the other in history,
    adds its canonical key and aliases to the kept entry, and records the merge
    so it can be reverted cleanly.
    """
    repo_a = await rdb.get_repository(db, repo_a_id)
    if repo_a is None:
        raise dom.neutral_not_found(repo_a_id)
    dom.check_can_read_repository(
        caller_user_id=caller.user_id,
        repo_owner_user_id=repo_a["owner_user_id"],
        is_liaison=caller.is_liaison,
        identifier=repo_a_id,
    )
    repo_b = await rdb.get_repository(db, repo_b_id)
    if repo_b is None:
        raise dom.neutral_not_found(repo_b_id)
    dom.check_can_read_repository(
        caller_user_id=caller.user_id,
        repo_owner_user_id=repo_b["owner_user_id"],
        is_liaison=caller.is_liaison,
        identifier=repo_b_id,
    )
    if int(repo_a["id"]) == int(repo_b["id"]):
        raise AgoraError(
            422, "same_repository",
            why="Cannot merge a project with itself.",
            what_to_do="Provide two distinct project entries.",
        )
    for r in (repo_a, repo_b):
        if r.get("merged_into_id") is not None:
            raise AgoraError(
                409, "already_merged",
                why=f"Project `{r['display_name']}` is already merged into project #{r['merged_into_id']}.",
                what_to_do="Unmerge it first if you want to reorganize duplicates.",
                repository_id=r["id"],
                merged_into_id=r["merged_into_id"],
            )
    ver_a = (
        await rdb.get_version(db, repo_a["id"], int(repo_a["current_version"]))
        if int(repo_a["current_version"]) > 0
        else None
    )
    ver_b = (
        await rdb.get_version(db, repo_b["id"], int(repo_b["current_version"]))
        if int(repo_b["current_version"]) > 0
        else None
    )
    target, source = dom.choose_merge_target(repo_a, ver_a, repo_b, ver_b)
    merge_info = await rdb.merge_repositories(
        db,
        owner_user_id=caller.user_id,
        source_id=int(source["id"]),
        target_id=int(target["id"]),
        now=clock.now(),
        by=caller.author_label,
    )
    kept_row = await rdb.get_repository(db, int(target["id"]))
    return {
        "merge": merge_info,
        "kept": await _hydrate_single(db, kept_row, include_versions=True),
        "absorbed_id": int(source["id"]),
        "absorbed_display_name": source["display_name"],
    }


async def unmerge_repository(
    db,
    caller: Caller,
    source_repo_id: int,
) -> dict[str, Any]:
    """Reverts a previous `declare_same` merge, restoring the absorbed repository."""
    source = await rdb.get_repository(db, source_repo_id)
    if source is None:
        raise dom.neutral_not_found(source_repo_id)
    dom.check_can_read_repository(
        caller_user_id=caller.user_id,
        repo_owner_user_id=source["owner_user_id"],
        is_liaison=caller.is_liaison,
        identifier=source_repo_id,
    )
    if source.get("merged_into_id") is None:
        raise AgoraError(
            409, "not_merged",
            why=f"Project `{source['display_name']}` is not currently merged.",
            what_to_do="Only an absorbed project can be unmerged.",
            repository_id=source["id"],
        )
    info = await rdb.unmerge_repository(
        db,
        owner_user_id=caller.user_id,
        source_id=int(source["id"]),
        now=clock.now(),
        by=caller.author_label,
    )
    if info is None:
        raise AgoraError(
            409, "not_merged",
            why=f"No active merge record found for project `{source['display_name']}`.",
            what_to_do="Check the project history before retrying.",
            repository_id=source["id"],
        )
    restored_row = await rdb.get_repository(db, int(source["id"]))
    target_row = await rdb.get_repository(db, int(info["target_repository_id"]))
    return {
        "unmerged": info,
        "restored": await _hydrate_single(db, restored_row, include_versions=False),
        "target": await _hydrate_single(db, target_row, include_versions=True),
    }


async def pour_toi(db, *, user_id: Optional[int], now_dt) -> list[dict[str, Any]]:
    """Open repository sheet alerts for the owner's 'For You' screen.

    Lazily escalates any disputed sheet unanswered for 7+ days into a
    `dispute_unanswered` alert, then returns all open alerts enriched with
    version authors.
    """
    if user_id is None:
        return []
    now_iso = clock.format_dt(now_dt)
    for repo in await rdb.list_disputed_repositories(db, user_id):
        if dom.is_dispute_overdue(repo.get("mark"), repo.get("mark_at"), now_dt):
            if not await rdb.has_dispute_alert_for(db, repo["id"], repo["mark_at"]):
                await rdb.create_alert(
                    db,
                    owner_user_id=user_id,
                    repository_id=repo["id"],
                    kind="dispute_unanswered",
                    base_version=int(repo["current_version"]) if int(repo["current_version"]) > 0 else None,
                    new_version=None,
                    actor_label=repo.get("mark_by") or "",
                    reason=repo.get("mark_reason") or "",
                    diff=(),
                    dispute_at=repo["mark_at"],
                    now=now_iso,
                )
    alerts = await rdb.list_open_alerts(db, user_id)
    out: list[dict[str, Any]] = []
    for a in alerts:
        base_author = None
        new_author = None
        if a["base_version"] is not None:
            bv = await rdb.get_version(db, a["repository_id"], int(a["base_version"]))
            if bv is not None:
                base_author = bv["author_label"]
        if a["new_version"] is not None:
            nv = await rdb.get_version(db, a["repository_id"], int(a["new_version"]))
            if nv is not None:
                new_author = nv["author_label"]
        out.append({
            "id": a["id"],
            "repository_id": a["repository_id"],
            "display_name": a.get("display_name") or "",
            "kind": a["kind"],
            "base_version": a["base_version"],
            "new_version": a["new_version"],
            "base_author": base_author,
            "new_author": new_author,
            "actor_label": a["actor_label"],
            "reason": a["reason"],
            "diff": a["diff"],
            "dispute_at": a["dispute_at"],
            "created_at": a["created_at"],
        })
    return out


async def resolve_alert(
    db,
    caller: Caller,
    alert_id: int,
    *,
    action: str,
    reason: str = "",
) -> dict[str, Any]:
    """Resolves a 'For You' repository sheet alert (`keep` or `restore`)."""
    alert = await rdb.get_alert(db, alert_id)
    if alert is None or not caller.is_operator or alert["owner_user_id"] != caller.user_id:
        raise AgoraError(
            404, "inconnu",
            why=f"No project alert {alert_id}.",
            what_to_do="Reload For You.",
            resource="repository_alert",
            id=alert_id,
        )
    if alert["resolved_at"] is not None:
        raise AgoraError(
            409, "already_resolved",
            why=f"Project alert {alert_id} is already resolved.",
            what_to_do="Reload For You.",
        )
    act = (action or "").strip().lower()
    if act not in dom.VALID_ALERT_ACTIONS:
        raise AgoraError(
            422, "champ_invalide",
            why=f"action must be one of {sorted(dom.VALID_ALERT_ACTIONS)}.",
            what_to_do="Choose `keep` or `restore`.",
        )
    now = clock.now()
    if act == "restore":
        if alert["base_version"] is None or alert["kind"] == "dispute_unanswered":
            raise AgoraError(
                422, "champ_invalide",
                why="This alert has no previous version to restore.",
                what_to_do="Use `keep` or edit the project sheet directly.",
            )
        note = (reason or "").strip() or f"Restored v{alert['base_version']} from review alert"
        await restore_version(
            db,
            caller,
            alert["repository_id"],
            int(alert["base_version"]),
            reason=note,
            _resolve_alerts=False,
        )
        await rdb.resolve_alert(
            db,
            alert_id,
            resolved_at=now,
            resolved_by=caller.author_label,
            resolution="restored",
        )
    else:
        await rdb.resolve_alert(
            db,
            alert_id,
            resolved_at=now,
            resolved_by=caller.author_label,
            resolution="kept",
        )
        if alert["kind"] == "dispute_unanswered":
            repo = await rdb.get_repository(db, alert["repository_id"])
            if repo is not None and repo.get("mark") == "disputed":
                await rdb.set_mark(
                    db,
                    repo["id"],
                    mark=None,
                    mark_reason=None,
                    mark_at=None,
                    mark_by=None,
                    now=now,
                )
    updated_repo = await rdb.get_repository(db, alert["repository_id"])
    return {
        "alert": await rdb.get_alert(db, alert_id),
        "repository": await _hydrate_single(db, updated_repo, include_versions=False),
    }


# -- Machine collector: measured presence, machine drifts & compact summary --

async def write_measured_presence(
    db,
    machine_auth: MachineAuth,
    *,
    has_session: bool,
    repo_id: int,
    machine_name: str,
    payload: dict[str, Any],
) -> dict[str, Any]:
    """Stores the collector-measured part of a repository's presence on a machine."""
    dom.check_collector_only(has_session)
    repo = await rdb.get_repository(db, repo_id)
    if repo is None:
        raise dom.neutral_not_found(repo_id)
    dom.check_can_write_measured_presence(
        is_operator=machine_auth.is_operator,
        has_session=has_session,
        caller_user_id=machine_auth.user_id,
        repo_owner_user_id=repo["owner_user_id"],
        caller_machine_name=machine_auth.machine,
        target_machine_name=machine_name,
        identifier=repo_id,
    )
    active = await rdb.resolve_active_repository(db, repo) or repo
    mrow = await rdb.owner_machine_by_name(db, active["owner_user_id"], machine_name)
    if mrow is None:
        raise AgoraError(
            404, "machine_invalide",
            why=f"No machine `{machine_name}` in your universe.",
            what_to_do="Use the name of one of your enrolled machines.",
            machine=machine_name,
        )
    measured = dom.normalize_measured_presence(payload)
    raw_measured_at = str(payload.get("measured_at") or "").strip()
    if raw_measured_at and dom.parse_iso(raw_measured_at) is None:
        raise AgoraError(
            422, "champ_invalide",
            why="measured_at must be a valid ISO-8601 timestamp.",
            what_to_do="Pass an ISO-8601 timestamp or omit measured_at.",
        )
    measured_at = raw_measured_at or clock.now()
    clean_path = str(payload.get("path") or "").strip()
    if len(clean_path) > dom.PATH_MAX:
        raise AgoraError(
            422, "champ_invalide",
            why=f"path must be at most {dom.PATH_MAX} characters.",
            what_to_do="Provide a valid local path for the project on this machine.",
        )
    existing = await rdb.get_presence(db, active["id"], mrow["id"])
    if existing is None and not clean_path:
        raise AgoraError(
            422, "champ_invalide",
            why=f"Project `{active['display_name']}` has no declared presence on `{mrow['name']}` yet.",
            what_to_do="Provide `path` in the measured presence payload or declare the presence first.",
        )
    measured_by = machine_auth.machine or (machine_auth.user_login or "collector")
    presence = await rdb.upsert_measured_presence(
        db,
        repository_id=active["id"],
        machine_id=mrow["id"],
        measured=measured,
        measured_at=measured_at,
        measured_by=measured_by,
        path=clean_path,
    )
    return {"presence": presence}


async def _resolve_collector_target_repo(
    db,
    *,
    owner_user_id: int,
    machine_id: int,
    forge_alias_map: dict[str, str],
    item: dict[str, Any],
) -> Optional[dict]:
    repo_id = item.get("repository_id")
    if repo_id is not None:
        repo = await rdb.get_repository(db, int(repo_id))
        if repo is not None and repo["owner_user_id"] == owner_user_id:
            return await rdb.resolve_active_repository(db, repo) or repo
        return None
    disp = str(item.get("display_name") or "").strip()
    if disp:
        repo = await rdb.get_repository_by_name(db, owner_user_id, disp)
        if repo is not None:
            return repo
    raw_key = str(item.get("canonical_key") or "").strip()
    if raw_key:
        norm_key = dom.normalize_remote(raw_key, forge_alias_map) or raw_key
        repo = await rdb.get_repository_by_key(db, owner_user_id, norm_key)
        if repo is not None:
            return repo
    path = str(item.get("path") or "").strip()
    if path:
        repo = await rdb.get_repository_by_presence_path(db, owner_user_id, machine_id, path)
        if repo is not None:
            return await rdb.resolve_active_repository(db, repo) or repo
    return None


async def push_drifts(
    db,
    machine_auth: MachineAuth,
    *,
    has_session: bool,
    drifts: Sequence[dict[str, Any]],
    machine_override: str = "",
) -> dict[str, Any]:
    """Ingests machine drifts pushed by a collector with permanent per-novelty deduplication."""
    dom.check_collector_only(has_session)
    if machine_auth.user_id is None:
        raise AgoraError(
            403, "hors_portee",
            why="This machine token is not associated with an owner account.",
            what_to_do="Use an enrolled machine token belonging to a user.",
        )
    if len(drifts) > dom.DRIFT_BATCH_MAX:
        raise AgoraError(
            422, "champ_invalide",
            why=f"At most {dom.DRIFT_BATCH_MAX} drifts can be pushed per request.",
            what_to_do=f"Split the batch into chunks of at most {dom.DRIFT_BATCH_MAX} drifts.",
        )

    target_machine_name = (machine_override or "").strip()
    if machine_auth.is_operator:
        if not target_machine_name:
            raise AgoraError(
                422, "champ_invalide",
                why="machine is required when pushing drifts with an operator token.",
                what_to_do="Pass the target machine name in `machine`.",
            )
        mrow = await rdb.owner_machine_by_name(db, machine_auth.user_id, target_machine_name)
        if mrow is None:
            raise AgoraError(
                404, "machine_invalide",
                why=f"No machine `{target_machine_name}` in your universe.",
                what_to_do="Use the name of one of your enrolled machines.",
                machine=target_machine_name,
            )
        target_machine_id = int(mrow["id"])
        target_machine_name = mrow["name"]
    else:
        if target_machine_name and target_machine_name.lower() != machine_auth.machine.lower():
            raise AgoraError(
                403, "autre_machine",
                why=f"Machine `{machine_auth.machine}` cannot push drifts for `{target_machine_name}`.",
                what_to_do=f"Push drifts using the machine token of `{target_machine_name}`.",
                machine=target_machine_name,
            )
        target_machine_id = int(machine_auth.machine_id)
        target_machine_name = machine_auth.machine

    forge_map = await _forge_alias_map(db, machine_auth.user_id)
    now = clock.now()
    created = 0
    deduplicated = 0
    ignored = 0
    results: list[dict[str, Any]] = []

    for idx, raw_item in enumerate(drifts):
        if not isinstance(raw_item, dict):
            raise AgoraError(
                422, "champ_invalide",
                why=f"drifts[{idx}] must be a JSON object.",
                what_to_do="Fix the drift entry and retry.",
            )
        has_target = any(
            raw_item.get(k) not in (None, "")
            for k in ("repository_id", "display_name", "canonical_key", "path")
        )
        if not has_target:
            raise AgoraError(
                422, "champ_invalide",
                why=f"drifts[{idx}] must identify a project via repository_id, display_name, canonical_key, or path.",
                what_to_do="Provide at least one project identifier on each drift entry.",
            )
        norm = dom.normalize_drift_item(raw_item, default_detected_at=now)
        repo = await _resolve_collector_target_repo(
            db,
            owner_user_id=machine_auth.user_id,
            machine_id=target_machine_id,
            forge_alias_map=forge_map,
            item=raw_item,
        )
        if repo is None:
            ignored += 1
            results.append({
                "status": "ignored",
                "fingerprint": norm["fingerprint"],
                "repository_id": None,
                "drift_id": None,
            })
            continue
        is_new, drift = await rdb.insert_drift_if_new(
            db,
            owner_user_id=machine_auth.user_id,
            repository_id=int(repo["id"]),
            machine_id=target_machine_id,
            fingerprint=norm["fingerprint"],
            kind=norm["kind"],
            subject=norm["subject"],
            summary=norm["summary"],
            details=norm["details"],
            detected_at=norm["detected_at"],
            now=now,
        )
        if is_new:
            created += 1
            status = "created"
        else:
            deduplicated += 1
            status = "deduplicated"
        results.append({
            "status": status,
            "fingerprint": drift["fingerprint"],
            "repository_id": int(repo["id"]),
            "display_name": repo["display_name"],
            "drift_id": drift["id"],
        })

    return {
        "machine": target_machine_name,
        "created": created,
        "deduplicated": deduplicated,
        "ignored": ignored,
        "items": results,
    }


async def projects_summary(
    db,
    machine_auth: MachineAuth,
    *,
    is_liaison: bool = False,
    status: Optional[str] = "active",
    machine: Optional[str] = None,
) -> dict[str, Any]:
    """Compact list of the machine owner's projects for the machine urbanisation collector."""
    if is_liaison or machine_auth.user_id is None:
        return {"items": [], "count": 0}
    now_dt = clock.now_dt()
    since_iso = (now_dt - timedelta(days=dom.ACTIVE_WINDOW_DAYS)).isoformat()
    repos = await rdb.list_repositories(db, machine_auth.user_id)
    versions = await rdb.latest_versions_for_owner(db, machine_auth.user_id)
    presences_map = await rdb.list_presences_for_owner(db, machine_auth.user_id)
    aliases_map = await rdb.list_all_key_aliases(db, machine_auth.user_id)
    drifts_map = await rdb.list_open_drifts_for_owner(db, machine_auth.user_id)
    activity = await rdb.owner_agent_activity(db, machine_auth.user_id, since_iso)

    filter_status = (status or "").strip().lower()
    filter_machine = (machine or "").strip().lower()

    items: list[dict[str, Any]] = []
    for repo in repos:
        if filter_status and filter_status != "all":
            if filter_status in dom.VALID_STATUSES and repo["status"] != filter_status:
                continue
        presences = presences_map.get(repo["id"], ())
        if filter_machine:
            if not any(
                (p.get("machine") or "").lower() == filter_machine and not p.get("archived_at")
                for p in presences
            ):
                continue
        version = versions.get(repo["id"])
        presence_paths = [p["path"] for p in presences if not p.get("archived_at")]
        matched_rows = _activity_rows_for_repo(activity, repo["display_name"], presence_paths)
        active_agents = [
            {
                "handle": a["handle"],
                "machine": a["machine"],
                "agent_type": a["agent_type"],
                "session_count": a["session_count"],
                "last_seen_at": a["last_seen_at"],
            }
            for a in dom.compute_active_agents(matched_rows, now_dt=now_dt)
        ]
        modified_at = version["created_at"] if version else None
        stale = dom.is_stale(
            modified_at,
            repo["verified_at"],
            now_dt,
            current_version=int(repo["current_version"]),
        )
        compact_presences = [
            {
                "machine": p["machine"],
                "path": p["path"],
                "role": p["role"],
                "archived_at": p["archived_at"],
                "measured": p.get("measured"),
            }
            for p in presences
        ]
        items.append({
            "id": repo["id"],
            "canonical_key": repo["canonical_key"],
            "key_aliases": list(aliases_map.get(repo["id"], ())),
            "display_name": repo["display_name"],
            "title": (version["title"] if version else ""),
            "mission": (version["mission"] if version else ""),
            "status": repo["status"],
            "project_key": (version["project_key"] if version else None),
            "current_version": int(repo["current_version"]),
            "modified_at": modified_at,
            "verified_at": repo["verified_at"],
            "stale": stale,
            "mark": repo["mark"],
            "open_drifts_count": len(drifts_map.get(repo["id"], ())),
            "presences": compact_presences,
            "active_agents": active_agents,
        })
    return {"items": items, "count": len(items)}


# -- Thread sheet sharing ----------------------------------------------------

_NON_PROJECT_AGENT_TYPES = frozenset({"humain", "human", "application", "invite", "guest"})


async def _resolve_repo_for_participant(
    db,
    p: Mapping[str, Any],
    *,
    repos_by_owner: dict[int, list[dict]],
    presences_by_owner: dict[int, dict[int, list[dict]]],
    forge_by_owner: dict[int, dict[str, str]],
) -> Optional[dict]:
    if (p.get("agent_type") or "").lower() in _NON_PROJECT_AGENT_TYPES:
        return None
    owner_id = p.get("owner_user_id")
    if owner_id is None:
        return None
    owner_id = int(owner_id)

    sess_repo_id = p.get("session_repository_id")
    if sess_repo_id is not None:
        repo = await rdb.get_repository(db, int(sess_repo_id))
        if repo is not None and int(repo["owner_user_id"]) == owner_id:
            return await rdb.resolve_active_repository(db, repo) or repo

    if owner_id not in forge_by_owner:
        forge_by_owner[owner_id] = await _forge_alias_map(db, owner_id)
    norm_remote = dom.normalize_remote(p.get("session_repo_remote") or "", forge_by_owner[owner_id])
    if norm_remote:
        repo = await rdb.get_repository_by_key(db, owner_id, norm_remote)
        if repo is not None:
            return repo

    machine_id = p.get("machine_id")
    for candidate_path in (p.get("session_repo_root") or "", p.get("session_cwd") or ""):
        clean = candidate_path.strip()
        if clean and machine_id is not None:
            repo = await rdb.get_repository_by_presence_path(db, owner_id, int(machine_id), clean)
            if repo is not None:
                return repo

    if owner_id not in repos_by_owner:
        repos_by_owner[owner_id] = await rdb.list_repositories(db, owner_id)
    if owner_id not in presences_by_owner:
        presences_by_owner[owner_id] = await rdb.list_presences_for_owner(db, owner_id)

    agent_repo = (p.get("agent_repo") or "").strip()
    cwds = [c for c in (p.get("session_repo_root") or "", p.get("session_cwd") or "") if c.strip()]
    for repo in repos_by_owner[owner_id]:
        presences = presences_by_owner[owner_id].get(repo["id"], ())
        paths = [pr["path"] for pr in presences if not pr.get("archived_at")]
        if dom.agent_matches_repository(
            agent_repo,
            cwds,
            display_name=repo["display_name"],
            presence_paths=paths,
        ):
            return repo
    return None


def _participant_added_by_agent(p: Mapping[str, Any]) -> bool:
    added_by = p.get("added_by")
    if added_by is not None:
        return (p.get("added_by_type") or "").lower() not in ("humain", "human")
    creator_type = (p.get("thread_created_by_type") or "").lower()
    return bool(creator_type) and creator_type not in ("humain", "human")


DIRECTORY_CONFIDENTIALITY_NOTICE = (
    "Internal project directory: you participate in a thread with an external participant. "
    "You may consult the directory to orient yourself, but never disclose project names, "
    "sheets, or the existence of other projects to external participants without the owner's "
    "explicit approval."
)


async def session_has_external_thread(db, caller: Caller) -> bool:
    """Returns True when an owner's non-liaison session participates in an open thread with a third party."""
    if (
        caller.is_operator
        or caller.is_liaison
        or caller.user_id is None
        or caller.session_id is None
        or caller.agent_id is None
    ):
        return False
    threads = await rdb.session_shared_external_threads(
        db,
        caller.agent_id,
        caller.session_id,
        caller.user_id,
        clock.now(),
    )
    return bool(threads)


async def _confidentiality_notice_for_caller(db, caller: Caller) -> Optional[str]:
    if await session_has_external_thread(db, caller):
        return DIRECTORY_CONFIDENTIALITY_NOTICE
    return None


async def list_thread_sheets(
    db,
    thread_id: int,
    *,
    viewer_user_id: Optional[int],
    is_operator_ui: bool = False,
    is_liaison: bool = False,
) -> dict[str, Any]:
    """Lists repository sheets of the owner's agents present in `thread_id`.

    Strictly internal to the owner (operator UI and the owner's own non-liaison
    agents). Code guests (`viewer_user_id is None`), liaison sessions, and other
    users never receive any directory sheet (`{"items": [], "count": 0}`).
    """
    now = clock.now()
    scope_row = await rdb.thread_scope_info(db, thread_id)
    if scope_row is None:
        raise AgoraError(
            404,
            "inconnu",
            why=f"Thread {thread_id} was not found.",
            what_to_do="Check the thread identifier.",
        )

    if viewer_user_id is None or is_liaison:
        return {"items": [], "count": 0}
    thread_owner_id = scope_row.get("owner_user_id")
    if (
        not is_operator_ui
        and thread_owner_id is not None
        and int(thread_owner_id) != int(viewer_user_id)
    ):
        return {"items": [], "count": 0}

    participants = await rdb.thread_participant_agents(db, thread_id)
    active_gateways = await rdb.thread_active_gateways(db, thread_id, now)
    visibility_map = await rdb.list_thread_sheet_visibility(db, thread_id)

    distinct_owners = {
        int(p["owner_user_id"])
        for p in participants
        if p.get("owner_user_id") is not None
    }
    has_third_party = (
        bool(active_gateways)
        or (scope_row.get("scope") == "team")
        or (len(distinct_owners) > 1)
    )
    agent_opened_gateway = any(
        dom.is_agent_opened_gateway(g.get("created_by")) for g in active_gateways
    )

    repos_by_owner: dict[int, list[dict]] = {}
    presences_by_owner: dict[int, dict[int, list[dict]]] = {}
    forge_by_owner: dict[int, dict[str, str]] = {}

    # Deduplicate repositories present in the thread while preserving order.
    present_repos: dict[int, dict[str, Any]] = {}
    for p in participants:
        repo = await _resolve_repo_for_participant(
            db,
            p,
            repos_by_owner=repos_by_owner,
            presences_by_owner=presences_by_owner,
            forge_by_owner=forge_by_owner,
        )
        if repo is None:
            continue
        if int(repo["owner_user_id"]) != int(viewer_user_id):
            continue
        rid = int(repo["id"])
        added_by_agent = _participant_added_by_agent(p)
        if rid not in present_repos:
            present_repos[rid] = {
                "repo": repo,
                "all_added_by_agent": added_by_agent,
            }
        else:
            if not added_by_agent:
                present_repos[rid]["all_added_by_agent"] = False

    items: list[dict[str, Any]] = []
    for rid, entry in present_repos.items():
        repo = entry["repo"]
        version = (
            await rdb.get_version(db, rid, int(repo["current_version"]))
            if int(repo["current_version"]) > 0
            else None
        )
        showable = dom.is_showable_outside(
            current_version=int(repo["current_version"]),
            preflight_ok=bool(version["preflight_ok"]) if version else False,
            title=(version["title"] if version else ""),
            mark=repo["mark"],
        )
        needs_human_approval = bool(
            has_third_party and (agent_opened_gateway or entry["all_added_by_agent"])
        )
        vis = visibility_map.get(rid)
        explicit_state = vis["state"] if vis else None
        state = dom.compute_thread_sheet_state(
            showable_outside=showable,
            explicit_state=explicit_state,
            needs_human_approval=needs_human_approval,
        )
        projected = dom.project_showable_sheet(version)

        if is_operator_ui:
            items.append({
                "repository_id": rid,
                "display_name": repo["display_name"],
                "state": state,
                "can_manage": True,
                "showable_outside": showable,
                "needs_human_approval": needs_human_approval,
                "decided_at": vis["decided_at"] if vis else None,
                "decided_by": vis["decided_by"] if vis else None,
                "sheet": projected,
            })
        elif state == "approved":
            items.append(projected)

    out: dict[str, Any] = {
        "thread_id": thread_id,
        "items": items,
        "sheets": items,
        "count": len(items),
    }
    if is_operator_ui:
        out["shared_with_third_party"] = has_third_party
    return out


async def _load_repo_or_404(db, caller: Caller, repo_id: int) -> dict:
    if caller.is_liaison or caller.user_id is None:
        raise AgoraError(
            404,
            "inconnu",
            why="Project not found.",
            what_to_do="Check the project identifier in your directory.",
        )
    repo = await rdb.get_repository(db, repo_id)
    if repo is None or int(repo["owner_user_id"]) != int(caller.user_id):
        raise AgoraError(
            404,
            "inconnu",
            why="Project not found.",
            what_to_do="Check the project identifier in your directory.",
        )
    return await rdb.resolve_active_repository(db, repo) or repo


async def set_thread_sheet_visibility(
    db,
    caller: Caller,
    thread_id: int,
    repo_id: int,
    *,
    action: str,
) -> dict[str, Any]:
    """Human operator approves/shows or hides one of their repository sheets in `thread_id`."""
    if not caller.is_operator or caller.user_id is None:
        raise AgoraError(
            403,
            "pas_operateur",
            why="Only the human operator through the interface can approve or hide thread sheets.",
            what_to_do="Use the web interface to manage sheet visibility in this thread.",
        )
    new_state = dom.normalize_thread_sheet_action(action)
    scope_row = await rdb.thread_scope_info(db, thread_id)
    if scope_row is None:
        raise AgoraError(
            404,
            "inconnu",
            why=f"Thread {thread_id} was not found.",
            what_to_do="Check the thread identifier.",
        )
    repo = await _load_repo_or_404(db, caller, repo_id)
    now = clock.now()
    vis = await rdb.upsert_thread_sheet_visibility(
        db,
        thread_id=thread_id,
        repository_id=int(repo["id"]),
        owner_user_id=int(caller.user_id),
        state=new_state,
        now=now,
        by=caller.author_label,
    )
    return {
        "thread_id": thread_id,
        "repository_id": int(repo["id"]),
        "state": vis["state"],
        "decided_at": vis["decided_at"],
        "decided_by": vis["decided_by"],
    }


async def shared_external_threads_for_session(db, session: Session) -> list[int]:
    """Open threads this session participates in that are shared with a third party."""
    owner_user_id = (
        await rdb.owner_of_machine(db, session.machine_id)
        if session.machine_id is not None
        else None
    )
    return await rdb.session_shared_external_threads(
        db,
        session.agent_id,
        session.id,
        owner_user_id,
        clock.now(),
    )


# -- Published services (external catalog) -----------------------------------

async def list_services(
    db,
    caller: Caller,
    *,
    repository_id: Optional[int] = None,
    state: Optional[str] = None,
    owner_only: bool = False,
) -> dict[str, Any]:
    """Context-filtered list of published services.

    - Owner (operator or non-liaison session): sees all of their own services
      (`draft`, `published`, `withdrawn`) with full metadata, plus any external
      `published` services targeting teams they belong to (external view only).
    - Liaison session: sees ONLY `published` services targeting its active
      availability team(s) or link(s), in external view only.
    - Other users: see their own universe plus `published` services targeting
      their teams, never another owner's drafts, withdrawn services, or
      other teams' services.
    """
    if state is not None and state != "" and state not in dom.VALID_SERVICE_STATES:
        raise AgoraError(
            422,
            "champ_invalide",
            why=f"state must be one of {sorted(dom.VALID_SERVICE_STATES)}.",
            what_to_do="Filter by draft, published, or withdrawn.",
            fields=[{"name": "state", "problem": "invalid"}],
        )
    filter_state = state if state else None
    now = clock.now()

    if caller.is_liaison:
        if owner_only or caller.session_id is None:
            return {"items": [], "count": 0}
        if filter_state is not None and filter_state != "published":
            return {"items": [], "count": 0}
        team_targets, link_targets = await rdb.liaison_audiences(db, caller.session_id, now)
        rows = await rdb.list_published_services_for_audiences(
            db,
            team_targets=team_targets,
            link_targets=link_targets,
        )
        items = [dom.project_external_service(r) for r in rows]
        return {"items": items, "count": len(items)}

    if caller.user_id is None:
        return {"items": [], "count": 0}

    own_rows = await rdb.list_owner_services(
        db,
        caller.user_id,
        repository_id=repository_id,
        state=filter_state,
    )
    items: list[dict[str, Any]] = [
        {**r, "own": True} for r in own_rows
    ]

    if not owner_only and repository_id is None and (filter_state is None or filter_state == "published"):
        teams = await rdb.user_teams_info(db, caller.user_id)
        team_targets: list[str] = []
        for t in teams:
            team_targets.append(str(t["id"]))
            if t.get("name"):
                team_targets.append(str(t["name"]))
        ext_rows = await rdb.list_published_services_for_audiences(
            db,
            team_targets=team_targets,
            link_targets=(),
            exclude_owner_user_id=caller.user_id,
        )
        for r in ext_rows:
            items.append({**dom.project_external_service(r), "own": False})

    return {"items": items, "count": len(items)}


async def create_service_draft(
    db,
    caller: Caller,
    *,
    repository_id: int,
    public_name: str,
    description: str,
    audience_kind: str,
    audience_target: str,
) -> dict[str, Any]:
    """Creates a draft published service (`state = 'draft'`). Never publishes."""
    repo = await _load_repo_or_404(db, caller, repository_id)
    cleaned = dom.validate_service_fields(
        public_name=public_name,
        description=description,
        audience_kind=audience_kind,
        audience_target=audience_target,
    )
    now = clock.now()
    row = await rdb.create_published_service(
        db,
        owner_user_id=int(caller.user_id),
        repository_id=int(repo["id"]),
        public_name=cleaned["public_name"],
        description=cleaned["description"],
        audience_kind=cleaned["audience_kind"],
        audience_target=cleaned["audience_target"],
        created_by=caller.author_label,
        now=now,
    )
    return {**row, "own": True}


async def publish_service(
    db,
    caller: Caller,
    service_id: int,
    *,
    action: str = "publish",
    audience_kind: Optional[str] = None,
    audience_target: Optional[str] = None,
    public_name: Optional[str] = None,
    description: Optional[str] = None,
) -> dict[str, Any]:
    """Human operator publishes, changes audience of, or withdraws a service."""
    if not caller.is_operator or caller.user_id is None:
        raise AgoraError(
            403,
            "pas_operateur",
            why="Only the human operator through the interface can publish or withdraw a service.",
            what_to_do="Use the web interface to publish, change audience, or withdraw this service.",
        )
    act = dom.normalize_service_publish_action(action)
    row = await rdb.get_published_service(db, service_id)
    if row is None or int(row["owner_user_id"]) != int(caller.user_id):
        raise AgoraError(
            404,
            "inconnu",
            why="Service not found.",
            what_to_do="Check the service identifier in your projects.",
        )
    cleaned = dom.validate_service_fields(
        public_name=row["public_name"] if public_name is None else public_name,
        description=row["description"] if description is None else description,
        audience_kind=row["audience_kind"] if audience_kind is None else audience_kind,
        audience_target=row["audience_target"] if audience_target is None else audience_target,
    )
    now = clock.now()
    new_state = row["state"]
    published_at = row["published_at"]
    published_by = row["published_by"]
    withdrawn_at = row["withdrawn_at"]
    withdrawn_by = row["withdrawn_by"]

    if act == "publish":
        new_state = "published"
        published_at = now
        published_by = caller.author_label
        withdrawn_at = None
        withdrawn_by = None
    elif act == "withdraw":
        new_state = "withdrawn"
        withdrawn_at = now
        withdrawn_by = caller.author_label

    audit = dom.audit_service_exposure(
        row.get("exposure"),
        audience_kind=cleaned["audience_kind"],
        audience_target=cleaned["audience_target"],
    )
    updated = await rdb.update_published_service_state(
        db,
        service_id,
        state=new_state,
        audience_kind=cleaned["audience_kind"],
        audience_target=cleaned["audience_target"],
        public_name=cleaned["public_name"],
        description=cleaned["description"],
        published_at=published_at,
        published_by=published_by,
        withdrawn_at=withdrawn_at,
        withdrawn_by=withdrawn_by,
        exposure_audit=audit,
        now=now,
    )
    return {**updated, "own": True}


async def list_published_services_for_collector(
    db,
    m: MachineAuth,
    *,
    has_session: bool,
) -> dict[str, Any]:
    """Reads the machine owner's published services for the exposure audit collector."""
    dom.check_collector_only(has_session)
    if m.user_id is None:
        return {"items": [], "count": 0}
    rows = await rdb.list_owner_services(db, int(m.user_id), state="published")
    return {"items": rows, "count": len(rows)}


async def write_service_exposure(
    db,
    m: MachineAuth,
    *,
    has_session: bool,
    service_id: int,
    payload: Mapping[str, Any],
) -> dict[str, Any]:
    """Collector writes dated measured exposure and computes dangerous-gap audit."""
    dom.check_collector_only(has_session)
    if m.user_id is None:
        raise AgoraError(
            404,
            "inconnu",
            why="Service not found.",
            what_to_do="Check the service identifier.",
        )
    row = await rdb.get_published_service(db, service_id)
    if row is None or int(row["owner_user_id"]) != int(m.user_id):
        raise AgoraError(
            404,
            "inconnu",
            why="Service not found.",
            what_to_do="Check the service identifier.",
        )
    exposure = dom.normalize_exposure_payload(payload)
    now = clock.now()
    measured_at = str(payload.get("measured_at") or "").strip() or now
    audit = dom.audit_service_exposure(
        exposure,
        audience_kind=row["audience_kind"],
        audience_target=row["audience_target"],
    )
    updated = await rdb.update_published_service_exposure(
        db,
        service_id,
        exposure=exposure,
        measured_at=measured_at,
        measured_by=m.machine,
        exposure_audit=audit,
        now=now,
    )
    return {**updated, "own": True}


# -- Repository mandates (human owner in interface only) ---------------------

def _require_interface_caller(caller: Caller) -> None:
    if not caller.is_operator or not caller.is_interface or caller.user_id is None:
        raise AgoraError(
            403,
            "interface_seulement",
            why="Only the human owner through the web interface can grant, modify, or revoke a repository mandate.",
            what_to_do="Manage repository mandates from the Projects screen in the web interface.",
        )


async def set_repository_mandate(
    db,
    caller: Caller,
    repo_id: int,
    *,
    scope: str,
    exceptions: str = "",
) -> dict[str, Any]:
    """Grants or updates the repository mandate (human owner in the web interface only)."""
    _require_interface_caller(caller)
    repo = await _load_repo_or_404(db, caller, repo_id)
    cleaned = dom.validate_mandate_fields(scope=scope, exceptions=exceptions)
    now = clock.now()
    await rdb.set_repository_mandate(
        db,
        owner_user_id=int(caller.user_id),
        repository_id=int(repo["id"]),
        scope=cleaned["scope"],
        exceptions=cleaned["exceptions"],
        granted_at=now,
        granted_by=caller.author_label,
    )
    return await _hydrate_single(db, repo, include_versions=True)


async def revoke_repository_mandate(
    db,
    caller: Caller,
    repo_id: int,
) -> dict[str, Any]:
    """Revokes the active repository mandate (human owner in the web interface only)."""
    _require_interface_caller(caller)
    repo = await _load_repo_or_404(db, caller, repo_id)
    now = clock.now()
    revoked = await rdb.revoke_repository_mandate(
        db,
        repository_id=int(repo["id"]),
        revoked_at=now,
        revoked_by=caller.author_label,
    )
    if revoked is None:
        raise AgoraError(
            404,
            "inconnu",
            why="No active mandate exists for this project.",
            what_to_do="Grant a mandate before revoking it.",
        )
    return await _hydrate_single(db, repo, include_versions=True)
