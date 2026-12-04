"""API routes for the directory of projects (native `/api/v3`).

- Agent & operator routes (`tags=["agents"]`): list/search projects, exact
  lookup by id or display name, ranked `who-handles`, create a project, dry-run
  pre-flight check, write versioned sheet, verify sheet, declare machine
  presence, inspect version history.
- Interface-only owner routes (`tags=["interface"]`): UI overview, detail with
  full history, owner sheet edit, version rollback, 
  key/alias management, forge host aliases.

The stored data and the JSON fields keep the word "repository" (the tables,
`canonical_key`, `repository_id`): only what is read changed, the addresses and
the sentences.
"""

from __future__ import annotations

from typing import Any, Optional

from fastapi import APIRouter, Depends, Query, Request
from pydantic import BaseModel, ConfigDict, Field

from ..auth import (
    SESSION_HEADER,
    MachineAuth,
    SessionAuth,
    own_session,
    require_machine,
    require_operator,
    require_session,
    require_session_or_operator,
)
from ..db import availability as adb
from ..db import identities
from ..domain import gateway as dp
from ..errors import AgoraError
from ..services import gateways as gateways_svc
from ..services import repositories as svc
from .threads import readable as thread_readable
from .ui._common import load_thread as ui_load_thread

router = APIRouter()

# The directory is called "projects". Each route is declared under its current
# address and, as it had another one, under that former address too: same
# handler, kept out of the published spec. A client or a connector that still
# calls the former name is answered the same way.
PREFIX = "/api/v3/projects"
UI_PREFIX = "/api/v3/ui/projects"
FORMER_ADDRESSES = {PREFIX: "/api/v3/repositories",
                    UI_PREFIX: "/api/v3/ui/repositories"}


def former_address(path: str) -> Optional[str]:
    """The former address of a route of the directory, or None when it has none."""
    for current, former in FORMER_ADDRESSES.items():
        if path == current or path.startswith(current + "/"):
            return former + path[len(current):]
    return None


def _route(method: str, path: str, **options):
    """Declares a route under `path`, and under its former address when it has one."""
    def declare(handler):
        getattr(router, method)(path, **options)(handler)
        former = former_address(path)
        if former is not None:
            getattr(router, method)(former, include_in_schema=False, **options)(handler)
        return handler
    return declare


class ReferenceIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    topic: str = Field("", max_length=300)
    target_repository_id: Optional[int] = None
    target_display_name: str = Field("", max_length=200)
    note: str = Field("", max_length=300)


class RepositoryCreateIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    display_name: str = Field(..., min_length=1, max_length=200)
    remote: str = Field("", max_length=512)
    path: str = Field("", max_length=1024)
    role: str = Field("", max_length=1000)
    machine: str = Field("", max_length=100)
    status: str = Field("active", max_length=20)


class SheetWriteIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    base_version: Optional[int] = Field(None, ge=0)
    title: str = Field("", max_length=160)
    mission: str = Field("", max_length=400)
    purpose: str = Field("", max_length=8000)
    what_to_ask: list[str] = Field(default_factory=list)
    responsibilities: str = Field("", max_length=8000)
    out_of_scope: list[str] = Field(default_factory=list)
    status: str = Field("active", max_length=20)
    references: list[ReferenceIn] = Field(default_factory=list)
    project_key: Optional[str] = Field(None, max_length=40)
    reason: str = Field("", max_length=300)


class PresenceIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    path: str = Field(..., min_length=1, max_length=1024)
    role: str = Field("", max_length=1000)


class RestoreVersionIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    reason: str = Field("", max_length=300)


class RepositoryKeysIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    canonical_key: str = Field(..., min_length=1, max_length=512)
    key_aliases: list[str] = Field(default_factory=list)


class ForgeAliasIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    alias_host: str = Field(..., min_length=1, max_length=255)
    canonical_host: str = Field(..., min_length=1, max_length=255)


class SessionEndCheckIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    merged_on_main: bool = False
    main_branch: str = Field("main", max_length=120)
    commits_count: int = Field(0, ge=0)
    command_access: bool = True


class DisputeSheetIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    reason: str = Field(..., min_length=1, max_length=300)


class DeclareSameIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    first_repository_id: int = Field(..., ge=1)
    second_repository_id: int = Field(..., ge=1)


class ResolveAlertIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    action: str = Field(..., min_length=1, max_length=20)
    reason: str = Field("", max_length=300)


class MeasuredPresenceIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    systemd_units: list[str] = Field(default_factory=list)
    timers: list[str] = Field(default_factory=list)
    k3s_namespaces: list[str] = Field(default_factory=list)
    ports: list[str | int] = Field(default_factory=list)
    domains: list[str] = Field(default_factory=list)
    path: str = Field("", max_length=1024)
    measured_at: Optional[str] = Field(None, max_length=64)


class DriftItemIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    repository_id: Optional[int] = Field(None, ge=1)
    display_name: str = Field("", max_length=200)
    canonical_key: str = Field("", max_length=512)
    path: str = Field("", max_length=1024)
    kind: str = Field(..., min_length=1, max_length=40)
    subject: str = Field(..., min_length=1, max_length=255)
    fingerprint: str = Field("", max_length=255)
    summary: str = Field("", max_length=500)
    details: dict[str, Any] = Field(default_factory=dict)
    detected_at: Optional[str] = Field(None, max_length=64)


class DriftsPushIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    machine: str = Field("", max_length=100)
    drifts: list[DriftItemIn] = Field(default_factory=list)


class ThreadSheetVisibilityIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    action: str = Field(..., min_length=1, max_length=20)


class ServiceCreateIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    repository_id: int = Field(..., ge=1)
    public_name: str = Field(..., min_length=1, max_length=160)
    description: str = Field("", max_length=4000)
    audience_kind: str = Field(..., min_length=1, max_length=20)
    audience_target: str = Field("", max_length=200)


class ServicePublishIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    action: str = Field("publish", min_length=1, max_length=20)
    audience_kind: Optional[str] = Field(None, max_length=20)
    audience_target: Optional[str] = Field(None, max_length=200)
    public_name: Optional[str] = Field(None, max_length=160)
    description: Optional[str] = Field(None, max_length=4000)


class ServiceExposureIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    public: bool = False
    auth_required: bool = False
    bind_scope: str = Field("", max_length=32)
    endpoints: list[str] = Field(default_factory=list)
    notes: str = Field("", max_length=1000)
    measured_at: Optional[str] = Field(None, max_length=64)


class RepositoryMandateIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    scope: str = Field(..., min_length=1, max_length=2000)
    exceptions: str = Field("", max_length=4000)


def _require_interface_owner(m: MachineAuth) -> MachineAuth:
    if m.kind != "interface" or not m.is_operator or m.user_id is None:
        raise AgoraError(
            403,
            "interface_seulement",
            why="Only the human owner through the web interface can grant, modify, or revoke a repository mandate.",
            what_to_do="Manage repository mandates from the Projects screen in the web interface.",
        )
    return m


def _has_session_header(request: Request) -> bool:
    return bool((request.headers.get(SESSION_HEADER) or "").strip())


async def _is_liaison_header(db, request: Request) -> bool:
    raw = (request.headers.get(SESSION_HEADER) or "").strip()
    if not raw:
        return False
    row = None
    if raw.isdigit():
        row = await identities.get_session(db, int(raw))
    elif identities.RE_SESSION_CODE.match(raw):
        row = await identities.get_session_by_code(db, raw)
    if row is None:
        return False
    return await adb.is_liaison(db, row.id)


# -- Agent / session routes --------------------------------------------------

@_route("get", "/api/v3/projects", tags=["agents"])
async def list_repositories(
    request: Request,
    q: str = Query("", max_length=200),
    status: Optional[str] = Query(None, max_length=20),
    auth: SessionAuth = Depends(require_session_or_operator),
):
    """List or filter visible repositories in the caller's universe."""
    db = request.app.state.db
    caller = await svc.caller_from_session_auth(db, auth)
    return await svc.list_repositories(db, caller, query=q, status=status)


@_route("get", "/api/v3/projects/who-handles", tags=["agents"])
async def who_handles(
    request: Request,
    topic: str = Query("", max_length=200),
    auth: SessionAuth = Depends(require_session_or_operator),
):
    """Find which repository handles a topic, ranked: handles > referred > out of scope."""
    db = request.app.state.db
    caller = await svc.caller_from_session_auth(db, auth)
    return await svc.who_handles(db, caller, topic)


@_route("get", "/api/v3/projects/by-name", tags=["agents"])
async def get_repository_by_name(
    request: Request,
    name: str = Query(..., min_length=1, max_length=200),
    auth: SessionAuth = Depends(require_session_or_operator),
):
    """Read one repository by exact display name (neutral 404 if absent or out of scope)."""
    db = request.app.state.db
    caller = await svc.caller_from_session_auth(db, auth)
    return await svc.get_repository_by_name(db, caller, name)


@_route("get", "/api/v3/projects/summary", tags=["agents"])
async def projects_summary(
    request: Request,
    status: str = Query("active", max_length=20),
    machine: Optional[str] = Query(None, max_length=100),
    m: MachineAuth = Depends(require_machine),
):
    """Compact list of the machine owner's projects for the machine collector."""
    db = request.app.state.db
    liaison = await _is_liaison_header(db, request)
    return await svc.projects_summary(db, m, is_liaison=liaison, status=status, machine=machine)


@_route("post", "/api/v3/projects/drifts", tags=["agents"])
async def push_drifts(
    body: DriftsPushIn,
    request: Request,
    m: MachineAuth = Depends(require_machine),
):
    """Push newly measured machine drifts (deduplicated per novelty; collector-only)."""
    db = request.app.state.db
    return await svc.push_drifts(
        db,
        m,
        has_session=_has_session_header(request),
        drifts=[d.model_dump() for d in body.drifts],
        machine_override=body.machine,
    )


@_route("post", "/api/v3/projects", tags=["agents"])
async def create_repository(
    body: RepositoryCreateIn,
    request: Request,
    auth: SessionAuth = Depends(require_session_or_operator),
):
    """Register a repository in the caller's universe."""
    db = request.app.state.db
    caller = await svc.caller_from_session_auth(db, auth)
    return await svc.create_repository(
        db,
        caller,
        display_name=body.display_name,
        remote=body.remote,
        path=body.path,
        role=body.role,
        machine=body.machine,
        status=body.status,
    )


@_route("post", "/api/v3/projects/same", tags=["agents"])
async def declare_same(
    body: DeclareSameIn,
    request: Request,
    auth: SessionAuth = Depends(require_session_or_operator),
):
    """Declare two directory entries to be the same repository (reversible merge)."""
    db = request.app.state.db
    caller = await svc.caller_from_session_auth(db, auth)
    return await svc.declare_same(
        db, caller, body.first_repository_id, body.second_repository_id
    )


@_route("post", "/api/v3/projects/{repo_id}/dispute", tags=["agents"])
async def dispute_sheet(
    repo_id: int,
    body: DisputeSheetIn,
    request: Request,
    auth: SessionAuth = Depends(require_session_or_operator),
):
    """Dispute a repository sheet with a concrete reason."""
    db = request.app.state.db
    caller = await svc.caller_from_session_auth(db, auth)
    return await svc.dispute_sheet(db, caller, repo_id, reason=body.reason)


@_route("post", "/api/v3/projects/{repo_id}/unmerge", tags=["agents"])
async def unmerge_repository(
    repo_id: int,
    request: Request,
    auth: SessionAuth = Depends(require_session_or_operator),
):
    """Revert a previous merge of `repo_id` into another repository."""
    db = request.app.state.db
    caller = await svc.caller_from_session_auth(db, auth)
    return await svc.unmerge_repository(db, caller, repo_id)


@_route("get", "/api/v3/projects/{repo_id}", tags=["agents"])
async def get_repository(
    repo_id: int,
    request: Request,
    auth: SessionAuth = Depends(require_session_or_operator),
):
    """Read a repository sheet, active agents and declared presences."""
    db = request.app.state.db
    caller = await svc.caller_from_session_auth(db, auth)
    return await svc.get_repository(db, caller, repo_id)


@_route("put", "/api/v3/projects/{repo_id}/sheet", tags=["agents"])
async def write_sheet(
    repo_id: int,
    body: SheetWriteIn,
    request: Request,
    auth: SessionAuth = Depends(require_session_or_operator),
):
    """Write a new sheet version (optimistic concurrency + deterministic pre-flight)."""
    db = request.app.state.db
    caller = await svc.caller_from_session_auth(db, auth)
    return await svc.write_sheet(db, caller, repo_id, body.model_dump())


@_route("post", "/api/v3/projects/{repo_id}/sheet/check", tags=["agents"])
async def check_sheet(
    repo_id: int,
    body: SheetWriteIn,
    request: Request,
    auth: SessionAuth = Depends(require_session_or_operator),
):
    """Run the pre-flight check on a candidate sheet without saving it."""
    db = request.app.state.db
    caller = await svc.caller_from_session_auth(db, auth)
    return await svc.check_sheet(db, caller, repo_id, body.model_dump())


@_route("post", "/api/v3/projects/{repo_id}/verify", tags=["agents"])
async def verify_sheet(
    repo_id: int,
    request: Request,
    auth: SessionAuth = Depends(require_session_or_operator),
):
    """Stamp the current sheet as verified without modifying its content."""
    db = request.app.state.db
    caller = await svc.caller_from_session_auth(db, auth)
    return await svc.verify_sheet(db, caller, repo_id)


@_route("put", "/api/v3/projects/{repo_id}/presences/{machine}", tags=["agents"])
async def write_presence(
    repo_id: int,
    machine: str,
    body: PresenceIn,
    request: Request,
    auth: SessionAuth = Depends(require_session_or_operator),
):
    """Declare this repository's local path and role on a machine."""
    db = request.app.state.db
    caller = await svc.caller_from_session_auth(db, auth)
    return await svc.write_presence(db, caller, repo_id, machine, path=body.path, role=body.role)


@_route("put", "/api/v3/projects/{repo_id}/presences/{machine}/measured", tags=["agents"])
async def write_measured_presence(
    repo_id: int,
    machine: str,
    body: MeasuredPresenceIn,
    request: Request,
    m: MachineAuth = Depends(require_machine),
):
    """Store the collector-measured part of a repository's presence on a machine."""
    db = request.app.state.db
    return await svc.write_measured_presence(
        db,
        m,
        has_session=_has_session_header(request),
        repo_id=repo_id,
        machine_name=machine,
        payload=body.model_dump(),
    )


@_route("get", "/api/v3/projects/{repo_id}/versions", tags=["agents"])
async def list_versions(
    repo_id: int,
    request: Request,
    auth: SessionAuth = Depends(require_session_or_operator),
):
    """List all historical versions of a repository's sheet."""
    db = request.app.state.db
    caller = await svc.caller_from_session_auth(db, auth)
    return await svc.list_versions(db, caller, repo_id)


@_route("get", "/api/v3/projects/{repo_id}/versions/{version}", tags=["agents"])
async def get_version(
    repo_id: int,
    version: int,
    request: Request,
    auth: SessionAuth = Depends(require_session_or_operator),
):
    """Read one historical version of a repository's sheet."""
    db = request.app.state.db
    caller = await svc.caller_from_session_auth(db, auth)
    return await svc.get_version(db, caller, repo_id, version)


@router.get("/api/v3/forge-aliases", tags=["agents"])
async def list_forge_aliases(
    request: Request,
    auth: SessionAuth = Depends(require_session_or_operator),
):
    """List the caller's forge host aliases."""
    db = request.app.state.db
    caller = await svc.caller_from_session_auth(db, auth)
    return await svc.list_forge_aliases(db, caller)


@router.post("/api/v3/sessions/{session_id}/repository-end-check", tags=["agents"])
async def session_repository_end_check(
    session_id: int,
    body: SessionEndCheckIn,
    request: Request,
    auth: SessionAuth = Depends(require_session),
):
    """Ask the at-most-once end-of-session repository question when work merged on main."""
    own_session(session_id, auth)
    db = request.app.state.db
    caller = await svc.caller_from_session_auth(db, auth)
    return await svc.check_session_end(
        db,
        caller,
        auth.row,
        merged_on_main=body.merged_on_main,
        main_branch=body.main_branch,
        command_access=body.command_access,
    )


# -- Interface (owner) routes ------------------------------------------------

@_route("get", "/api/v3/ui/projects", tags=["interface"])
async def ui_list_repositories(
    request: Request,
    q: str = Query("", max_length=200),
    status: Optional[str] = Query(None, max_length=20),
    op: MachineAuth = Depends(require_operator),
):
    """Full repository directory overview for the web interface."""
    return await svc.ui_overview(request.app.state.db, svc.caller_from_operator(op), query=q, status=status)


@_route("get", "/api/v3/ui/projects/{repo_id}", tags=["interface"])
async def ui_get_repository(
    repo_id: int,
    request: Request,
    op: MachineAuth = Depends(require_operator),
):
    """Detailed repository view with complete version history for the web interface."""
    return await svc.get_repository(
        request.app.state.db, svc.caller_from_operator(op), repo_id, include_versions=True
    )


@_route("post", "/api/v3/ui/projects", tags=["interface"])
async def ui_create_repository(
    body: RepositoryCreateIn,
    request: Request,
    op: MachineAuth = Depends(require_operator),
):
    """Create a repository from the web interface."""
    return await svc.create_repository(
        request.app.state.db,
        svc.caller_from_operator(op),
        display_name=body.display_name,
        remote=body.remote,
        path=body.path,
        role=body.role,
        machine=body.machine,
        status=body.status,
    )


@_route("put", "/api/v3/ui/projects/{repo_id}/sheet", tags=["interface"])
async def ui_write_sheet(
    repo_id: int,
    body: SheetWriteIn,
    request: Request,
    op: MachineAuth = Depends(require_operator),
):
    """Save a new sheet version from the web interface (subject to the same pre-flight)."""
    return await svc.write_sheet(
        request.app.state.db, svc.caller_from_operator(op), repo_id, body.model_dump()
    )


@_route("post", "/api/v3/ui/projects/{repo_id}/sheet/check", tags=["interface"])
async def ui_check_sheet(
    repo_id: int,
    body: SheetWriteIn,
    request: Request,
    op: MachineAuth = Depends(require_operator),
):
    """Dry-run pre-flight check from the web interface."""
    return await svc.check_sheet(
        request.app.state.db, svc.caller_from_operator(op), repo_id, body.model_dump()
    )


@_route("post", "/api/v3/ui/projects/{repo_id}/sheet/{version}/restore", tags=["interface"])
async def ui_restore_version(
    repo_id: int,
    version: int,
    body: RestoreVersionIn,
    request: Request,
    op: MachineAuth = Depends(require_operator),
):
    """Restore a previous sheet version (appends a new version keeping full history)."""
    return await svc.restore_version(
        request.app.state.db, svc.caller_from_operator(op), repo_id, version, reason=body.reason
    )


@_route("post", "/api/v3/ui/projects/{repo_id}/verify", tags=["interface"])
async def ui_verify_sheet(
    repo_id: int,
    request: Request,
    op: MachineAuth = Depends(require_operator),
):
    """Stamp the current sheet as verified from the web interface."""
    return await svc.verify_sheet(request.app.state.db, svc.caller_from_operator(op), repo_id)


@_route("post", "/api/v3/ui/projects/{repo_id}/dispute", tags=["interface"])
async def ui_dispute_sheet(
    repo_id: int,
    body: DisputeSheetIn,
    request: Request,
    op: MachineAuth = Depends(require_operator),
):
    """Mark a repository sheet as disputed from the web interface."""
    return await svc.dispute_sheet(
        request.app.state.db, svc.caller_from_operator(op), repo_id, reason=body.reason
    )


@_route("post", "/api/v3/ui/projects/same", tags=["interface"])
async def ui_declare_same(
    body: DeclareSameIn,
    request: Request,
    op: MachineAuth = Depends(require_operator),
):
    """Merge two duplicate repository entries from the web interface (reversible)."""
    return await svc.declare_same(
        request.app.state.db,
        svc.caller_from_operator(op),
        body.first_repository_id,
        body.second_repository_id,
    )


@_route("post", "/api/v3/ui/projects/{repo_id}/unmerge", tags=["interface"])
async def ui_unmerge_repository(
    repo_id: int,
    request: Request,
    op: MachineAuth = Depends(require_operator),
):
    """Revert a previous merge from the web interface."""
    return await svc.unmerge_repository(
        request.app.state.db, svc.caller_from_operator(op), repo_id
    )


@_route("post", "/api/v3/ui/projects/alerts/{alert_id}/resolve", tags=["interface"])
async def ui_resolve_alert(
    alert_id: int,
    body: ResolveAlertIn,
    request: Request,
    op: MachineAuth = Depends(require_operator),
):
    """Resolve a 'For You' project sheet alert (keep current or restore previous version)."""
    return await svc.resolve_alert(
        request.app.state.db,
        svc.caller_from_operator(op),
        alert_id,
        action=body.action,
        reason=body.reason,
    )


@_route("put", "/api/v3/ui/projects/{repo_id}/keys", tags=["interface"])
async def ui_update_keys(
    repo_id: int,
    body: RepositoryKeysIn,
    request: Request,
    op: MachineAuth = Depends(require_operator),
):
    """Correct the canonical key and alternate key aliases of a repository."""
    return await svc.update_keys(
        request.app.state.db,
        svc.caller_from_operator(op),
        repo_id,
        canonical_key=body.canonical_key,
        key_aliases=body.key_aliases,
    )


@_route("put", "/api/v3/ui/projects/{repo_id}/presences/{machine}", tags=["interface"])
async def ui_write_presence(
    repo_id: int,
    machine: str,
    body: PresenceIn,
    request: Request,
    op: MachineAuth = Depends(require_operator),
):
    """Declare or edit a repository's presence on a machine from the web interface."""
    return await svc.write_presence(
        request.app.state.db,
        svc.caller_from_operator(op),
        repo_id,
        machine,
        path=body.path,
        role=body.role,
    )


@_route("post", "/api/v3/ui/projects/{repo_id}/mandate", tags=["interface"])
async def ui_set_mandate(
    repo_id: int,
    body: RepositoryMandateIn,
    request: Request,
    m: MachineAuth = Depends(require_machine),
):
    """Grant or modify a repository mandate (human owner in the web interface only)."""
    op = _require_interface_owner(m)
    return await svc.set_repository_mandate(
        request.app.state.db,
        svc.caller_from_operator(op),
        repo_id,
        scope=body.scope,
        exceptions=body.exceptions,
    )


@_route("delete", "/api/v3/ui/projects/{repo_id}/mandate", tags=["interface"])
async def ui_revoke_mandate(
    repo_id: int,
    request: Request,
    m: MachineAuth = Depends(require_machine),
):
    """Revoke the active repository mandate (human owner in the web interface only)."""
    op = _require_interface_owner(m)
    return await svc.revoke_repository_mandate(
        request.app.state.db,
        svc.caller_from_operator(op),
        repo_id,
    )


@router.get("/api/v3/ui/forge-aliases", tags=["interface"])
async def ui_list_forge_aliases(
    request: Request,
    op: MachineAuth = Depends(require_operator),
):
    """List the owner's forge host aliases."""
    return await svc.list_forge_aliases(request.app.state.db, svc.caller_from_operator(op))


@router.post("/api/v3/ui/forge-aliases", tags=["interface"])
async def ui_upsert_forge_alias(
    body: ForgeAliasIn,
    request: Request,
    op: MachineAuth = Depends(require_operator),
):
    """Create or update a forge host alias."""
    return await svc.upsert_forge_alias(
        request.app.state.db,
        svc.caller_from_operator(op),
        alias_host=body.alias_host,
        canonical_host=body.canonical_host,
    )


@router.delete("/api/v3/ui/forge-aliases/{alias_id}", tags=["interface"])
async def ui_delete_forge_alias(
    alias_id: int,
    request: Request,
    op: MachineAuth = Depends(require_operator),
):
    """Delete a forge host alias."""
    return await svc.delete_forge_alias(
        request.app.state.db, svc.caller_from_operator(op), alias_id
    )


# -- Thread sheet sharing routes ---------------------------------------------

@router.get("/api/v3/threads/{thread_id}/sheets", tags=["agents"])
async def list_thread_sheets(
    thread_id: int,
    request: Request,
):
    """List repository sheets of the owner's agents present in `thread_id`.

    Strictly internal to the owner (operator and their own non-liaison agents).
    Code-gateway guests (`X-Agora-Passerelle`), liaison sessions, and other
    users receive an empty list (`{"items": [], "count": 0}`) and never see
    any directory sheet.
    """
    db = request.app.state.db
    gw_token = (request.headers.get(dp.HEADER) or "").strip()
    if gw_token and not (request.headers.get("X-Agora-Token") or "").strip():
        p = await gateways_svc.guest(db, gw_token)
        if int(p["thread_id"]) != thread_id:
            raise AgoraError(
                404,
                "inconnu",
                why=f"Thread {thread_id} was not found.",
                what_to_do="A code gateway only gives access to its own thread.",
            )
        return {"items": [], "count": 0}

    m = await require_machine(request)
    auth = await require_session_or_operator(request, m)
    if auth.session_id is None:
        await ui_load_thread(db, thread_id, user_id=m.user_id)
        viewer_uid = m.user_id
        is_liaison = False
    else:
        await thread_readable(db, thread_id, auth)
        viewer_uid = m.user_id
        is_liaison = await adb.is_liaison(db, auth.session_id)
    return await svc.list_thread_sheets(
        db,
        thread_id,
        viewer_user_id=viewer_uid,
        is_operator_ui=False,
        is_liaison=is_liaison,
    )


@router.get("/api/v3/ui/threads/{thread_id}/sheets", tags=["interface"])
async def ui_list_thread_sheets(
    thread_id: int,
    request: Request,
    op: MachineAuth = Depends(require_operator),
):
    """List thread sheets with owner management states (approved/pending/hidden/not_showable)."""
    db = request.app.state.db
    await ui_load_thread(db, thread_id, user_id=op.user_id)
    return await svc.list_thread_sheets(
        db, thread_id, viewer_user_id=op.user_id, is_operator_ui=True
    )


@router.post("/api/v3/ui/threads/{thread_id}/sheets/{repo_id}", tags=["interface"])
async def ui_set_thread_sheet_visibility(
    thread_id: int,
    repo_id: int,
    body: ThreadSheetVisibilityIn,
    request: Request,
    op: MachineAuth = Depends(require_operator),
):
    """Approve, show, or hide one of the owner's repository sheets in `thread_id` (human only)."""
    db = request.app.state.db
    await ui_load_thread(db, thread_id, user_id=op.user_id)
    return await svc.set_thread_sheet_visibility(
        db, svc.caller_from_operator(op), thread_id, repo_id, action=body.action
    )


# -- Published services (external catalog) routes ----------------------------

@router.get("/api/v3/services/published", tags=["agents"])
async def collector_list_published_services(
    request: Request,
    m: MachineAuth = Depends(require_machine),
):
    """List the machine owner's published services for exposure auditing (collector-only)."""
    return await svc.list_published_services_for_collector(
        request.app.state.db, m, has_session=_has_session_header(request)
    )


@router.get("/api/v3/services", tags=["agents"])
async def list_services(
    request: Request,
    repository_id: Optional[int] = Query(None, ge=1),
    state: Optional[str] = Query(None, max_length=20),
    auth: SessionAuth = Depends(require_session_or_operator),
):
    """Context-filtered list of services (owner universe + published services targeting caller)."""
    db = request.app.state.db
    caller = await svc.caller_from_session_auth(db, auth)
    return await svc.list_services(
        db, caller, repository_id=repository_id, state=state, owner_only=False
    )


@router.post("/api/v3/services", status_code=201, tags=["agents"])
async def create_service_draft(
    body: ServiceCreateIn,
    request: Request,
    auth: SessionAuth = Depends(require_session_or_operator),
):
    """Create a service draft (`state = 'draft'`; agents can never publish)."""
    db = request.app.state.db
    caller = await svc.caller_from_session_auth(db, auth)
    return await svc.create_service_draft(
        db,
        caller,
        repository_id=body.repository_id,
        public_name=body.public_name,
        description=body.description,
        audience_kind=body.audience_kind,
        audience_target=body.audience_target,
    )


@router.put("/api/v3/services/{service_id}/exposure", tags=["agents"])
async def write_service_exposure(
    service_id: int,
    body: ServiceExposureIn,
    request: Request,
    m: MachineAuth = Depends(require_machine),
):
    """Write dated measured exposure and compute dangerous-gap audit (collector-only)."""
    return await svc.write_service_exposure(
        request.app.state.db,
        m,
        has_session=_has_session_header(request),
        service_id=service_id,
        payload=body.model_dump(),
    )


@router.get("/api/v3/ui/services", tags=["interface"])
async def ui_list_services(
    request: Request,
    repository_id: Optional[int] = Query(None, ge=1),
    state: Optional[str] = Query(None, max_length=20),
    op: MachineAuth = Depends(require_operator),
):
    """List the owner's services for the web interface."""
    return await svc.list_services(
        request.app.state.db,
        svc.caller_from_operator(op),
        repository_id=repository_id,
        state=state,
        owner_only=True,
    )


@router.post("/api/v3/ui/services", status_code=201, tags=["interface"])
async def ui_create_service_draft(
    body: ServiceCreateIn,
    request: Request,
    op: MachineAuth = Depends(require_operator),
):
    """Create a service draft from the web interface."""
    return await svc.create_service_draft(
        request.app.state.db,
        svc.caller_from_operator(op),
        repository_id=body.repository_id,
        public_name=body.public_name,
        description=body.description,
        audience_kind=body.audience_kind,
        audience_target=body.audience_target,
    )


@router.post("/api/v3/ui/services/{service_id}/publish", tags=["interface"])
async def ui_publish_service(
    service_id: int,
    body: ServicePublishIn,
    request: Request,
    op: MachineAuth = Depends(require_operator),
):
    """Publish, update audience of, or withdraw a service (human operator only)."""
    return await svc.publish_service(
        request.app.state.db,
        svc.caller_from_operator(op),
        service_id,
        action=body.action,
        audience_kind=body.audience_kind,
        audience_target=body.audience_target,
        public_name=body.public_name,
        description=body.description,
    )
