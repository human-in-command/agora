"""Pure domain rules for the repository directory.

Covers:
- canonical repository keys from git remotes (with user-defined forge aliases)
  and machine+path fallback when no remote exists;
- deterministic pre-flight check before writing a sheet (forbids other
  repository display names, agent handles, keys/forges, machine names with
  exact case after stripping own name, IPs/localhost, ports, filesystem paths,
  domains/URLs — with no override flag);
- sheet freshness (stale after 30 days without modification or verification)
  and external showability;
- computed active agents (sessions of the last 30 days);
- ranked "who handles" matching (handles > referred > out of scope);
- strict owner-universe access guard (nothing leaks across users or to liaison
  sessions).
"""

from __future__ import annotations

from dataclasses import dataclass, field
from datetime import datetime, timedelta, timezone
import math
import re
import unicodedata
from typing import Any, Iterable, Mapping, Optional, Sequence
from urllib.parse import urlparse

from . import zdr as zdr_rules
from .refus import RefusDomaine

STALE_DAYS = 30
ACTIVE_WINDOW_DAYS = 30
CONFLICT_WINDOW_HOURS = 48
DISPUTE_ESCALATION_DAYS = 7

VALID_STATUSES = frozenset({"active", "archived"})
VALID_MARKS = frozenset({"to_review", "disputed"})
VALID_ALERT_KINDS = frozenset({"human_version_modified", "conflicting_edits", "dispute_unanswered"})
VALID_ALERT_ACTIONS = frozenset({"keep", "restore"})
VALID_DRIFT_KINDS = frozenset({"systemd_unit", "timer", "k3s_namespace", "port", "domain", "other"})
VALID_DRIFT_RESOLUTIONS = frozenset({"sheet_updated", "verified", "superseded"})
VALID_THREAD_SHEET_ACTIONS = frozenset({"approve", "show", "hide"})
VALID_SERVICE_AUDIENCE_KINDS = frozenset({"team", "link", "agents", "humans"})
VALID_SERVICE_STATES = frozenset({"draft", "published", "withdrawn"})
VALID_SERVICE_PUBLISH_ACTIONS = frozenset({"publish", "withdraw", "update_audience"})
VALID_EXPOSURE_BIND_SCOPES = frozenset({"public", "lan", "loopback", "private", "unknown"})
SHOWABLE_SHEET_FIELDS = (
    "title",
    "mission",
    "purpose",
    "what_to_ask",
    "responsibilities",
    "out_of_scope",
)

SERVICE_NAME_MAX = 160
SERVICE_DESC_MAX = 4000
SERVICE_TARGET_MAX = 200
EXPOSURE_ENDPOINTS_MAX = 50
EXPOSURE_ENDPOINT_MAX = 255
EXPOSURE_NOTES_MAX = 1000

TITLE_MAX = 160
MISSION_MAX = 400
TEXT_MAX = 8000
ITEM_MAX = 500
ITEMS_MAX = 40
REASON_MAX = 300
PROJECT_KEY_MAX = 40
DISPLAY_NAME_MAX = 200
KEY_MAX = 512
HOST_MAX = 255
PATH_MAX = 1024
ROLE_MAX = 1000
REFS_MAX = 40
MEASURED_ITEMS_MAX = 200
MEASURED_ITEM_MAX = 255
DRIFT_BATCH_MAX = 200
DRIFT_SUBJECT_MAX = 255
DRIFT_SUMMARY_MAX = 500
DRIFT_FINGERPRINT_MAX = 255
MANDATE_SCOPE_MAX = 2000
MANDATE_EXCEPTIONS_MAX = 4000


@dataclass(frozen=True)
class ReferenceEntry:
    """Internal cross-reference from one repository sheet to another repository."""
    topic: str
    target_repository_id: Optional[int] = None
    target_display_name: str = ""
    note: str = ""

    def as_dict(self) -> dict[str, Any]:
        return {
            "topic": self.topic,
            "target_repository_id": self.target_repository_id,
            "target_display_name": self.target_display_name,
            "note": self.note,
        }


@dataclass(frozen=True)
class ShowableSheet:
    """The showable fields of a repository sheet (validated by pre-flight)."""
    title: str = ""
    mission: str = ""
    purpose: str = ""
    what_to_ask: tuple[str, ...] = ()
    responsibilities: str = ""
    out_of_scope: tuple[str, ...] = ()
    status: str = "active"


@dataclass(frozen=True)
class PreflightIssue:
    """One violation reported by the pre-flight check."""
    field: str
    kind: str
    matched: str
    message: str
    suggestion: str

    def as_dict(self) -> dict[str, str]:
        return {
            "field": self.field,
            "kind": self.kind,
            "matched": self.matched,
            "message": self.message,
            "suggestion": self.suggestion,
        }


# -- Key & remote normalization ----------------------------------------------

_SCP_RE = re.compile(r"^(?:(?P<user>[^@/\s]+)@)?(?P<host>[A-Za-z0-9._-]+):(?P<path>[^/].*)$")


def normalize_forge_host(raw: str) -> str:
    """Normalizes a forge host name (strips scheme, userinfo, port, path)."""
    text = (raw or "").strip()
    if not text:
        return ""
    if "://" in text:
        parsed = urlparse(text)
        host = parsed.hostname or ""
    else:
        if "@" in text:
            text = text.rsplit("@", 1)[1]
        text = text.split("/", 1)[0]
        if text.startswith("[") and "]" in text:
            host = text[1:text.index("]")]
        else:
            host = text.split(":", 1)[0]
    return host.strip().lower().rstrip(".")


def resolve_forge_host(host: str, forge_aliases: Mapping[str, str] | None = None) -> str:
    """Applies user-defined forge host aliases (following short chains safely)."""
    current = normalize_forge_host(host)
    if not current or not forge_aliases:
        return current
    normalized = {
        normalize_forge_host(k): normalize_forge_host(v)
        for k, v in forge_aliases.items()
        if normalize_forge_host(k) and normalize_forge_host(v)
    }
    seen = {current}
    while current in normalized:
        nxt = normalized[current]
        if nxt in seen:
            break
        seen.add(nxt)
        current = nxt
    return current


def normalize_remote(remote_url: str,
                     forge_aliases: Mapping[str, str] | None = None) -> str:
    """Normalizes a git remote URL to `canonical_host/owner/repo`.

    Strips protocol, userinfo, port and `.git` suffix. Applies forge aliases.
    Returns an empty string if the input cannot be parsed as a remote.
    """
    raw = (remote_url or "").strip()
    if not raw:
        return ""
    host = ""
    path = ""
    if "://" in raw:
        parsed = urlparse(raw)
        host = parsed.hostname or ""
        path = parsed.path or ""
    else:
        m = _SCP_RE.match(raw)
        if m:
            host = m.group("host")
            path = m.group("path")
        elif "/" in raw and not raw.startswith(("/", "~", ".")):
            first, rest = raw.split("/", 1)
            if "." in first or ":" in first:
                host = first.split(":", 1)[0]
                path = rest
    host = resolve_forge_host(host, forge_aliases)
    clean_path = "/".join(part for part in path.strip().strip("/").split("/") if part)
    if clean_path.endswith(".git"):
        clean_path = clean_path[:-4]
    clean_path = clean_path.strip("/")
    if not host or not clean_path:
        return ""
    return f"{host}/{clean_path.lower()}"


def fallback_key(machine: str, path: str) -> str:
    """Key used when a repository has no git remote (`local:<machine>:<path>`)."""
    m = (machine or "").strip().lower()
    p = (path or "").strip().replace("\\", "/").rstrip("/")
    if not m or not p:
        return ""
    return f"local:{m}:{p}"


def normalize_slug(text: str) -> str:
    """Lowercase slug with underscores folded to hyphens for repository matching."""
    base = (text or "").strip().rstrip("/")
    if "/" in base:
        base = base.rsplit("/", 1)[-1]
    return re.sub(r"[\s_]+", "-", base.lower()).strip("-")


# -- Pre-flight check --------------------------------------------------------

_AGENT_HANDLE_RE = re.compile(
    r"(?<![A-Za-z0-9_.-])([a-z][a-z0-9._-]{1,62}@[a-z0-9][a-z0-9._-]{1,62})(?![A-Za-z0-9_.-])"
)
_IPV4_RE = re.compile(r"(?<![\d.])(\d{1,3}(?:\.\d{1,3}){3})(?![\d.])")
_LOCALHOST_RE = re.compile(r"\blocalhost\b", re.IGNORECASE)
_COLON_PORT_RE = re.compile(r"(?<![A-Za-z0-9])(:([1-9]\d{1,4}))\b")
_WORD_PORT_RE = re.compile(r"\b(ports?\s+\d{2,5}(?:\s*[-–]\s*\d{2,5})?)\b", re.IGNORECASE)
_TILDE_PATH_RE = re.compile(r"(?<![A-Za-z0-9_.-])(~/[^\s,;)'\"]+)")
_ABS_UNIX_PATH_RE = re.compile(
    r"(?<![A-Za-z0-9_.:/-])(/(?:home|etc|var|opt|mnt|srv|usr|tmp|root|Users)(?:/[^\s,;)'\"]*)?)"
)
_WIN_PATH_RE = re.compile(r"(?<![A-Za-z0-9_])([A-Za-z]:\\[^\s,;)'\"]+)")
_URL_RE = re.compile(r"\b(https?://[^\s)>,;'\"]+)", re.IGNORECASE)
_DOMAIN_TLDS = (
    "org|com|net|io|fr|dev|app|local|lan|internal|cloud|ai|co|eu|uk|de|ch|ca|gg|xyz|tech|info|me|biz"
)
_DOMAIN_RE = re.compile(
    rf"(?<![A-Za-z0-9_@/-])([a-z0-9](?:[a-z0-9-]{{0,61}}[a-z0-9])?"
    rf"(?:\.[a-z0-9](?:[a-z0-9-]{{0,61}}[a-z0-9])?)*\.(?:{_DOMAIN_TLDS}))(?![A-Za-z0-9_.-])",
    re.IGNORECASE,
)


def _valid_ipv4(text: str) -> bool:
    parts = text.split(".")
    if len(parts) != 4:
        return False
    return all(p.isdigit() and 0 <= int(p) <= 255 for p in parts)


def _valid_port(port_str: str) -> bool:
    return port_str.isdigit() and 1 <= int(port_str) <= 65535


def _strip_own_names(text: str, own_display_name: str) -> str:
    """Removes the repository's own display name and basename before checking machine names."""
    out = text
    candidates = []
    if own_display_name:
        candidates.append(own_display_name.strip())
        if "/" in own_display_name:
            candidates.append(own_display_name.rsplit("/", 1)[-1].strip())
    for cand in sorted({c for c in candidates if c}, key=len, reverse=True):
        out = re.sub(
            rf"(?<![A-Za-z0-9_/-]){re.escape(cand)}(?![A-Za-z0-9_/-])",
            " ",
            out,
            flags=re.IGNORECASE,
        )
    return out


def displayed_machine_tokens(machine_names: Iterable[str]) -> list[str]:
    """Derives the case-sensitive tokens checked for machine names.

    Lowercase names like `sentinel` or `nomade` are displayed capitalized
    (`Sentinel`, `Nomade`) so common lowercase words remain allowed while
    capitalized machine references are caught. Names with hyphens or mixed case
    are checked verbatim as well.
    """
    tokens: set[str] = set()
    for raw in machine_names:
        name = (raw or "").strip()
        if not name or name.lower() == "operateur":
            continue
        if name.islower():
            if "-" in name or any(ch.isdigit() for ch in name):
                tokens.add(name)
            tokens.add(name[0].upper() + name[1:])
        else:
            tokens.add(name)
    return sorted(tokens, key=len, reverse=True)


def _iter_showable_texts(sheet: ShowableSheet) -> list[tuple[str, str]]:
    entries: list[tuple[str, str]] = [
        ("title", sheet.title or ""),
        ("mission", sheet.mission or ""),
        ("purpose", sheet.purpose or ""),
        ("responsibilities", sheet.responsibilities or ""),
    ]
    for idx, item in enumerate(sheet.what_to_ask):
        entries.append((f"what_to_ask[{idx}]", item or ""))
    for idx, item in enumerate(sheet.out_of_scope):
        entries.append((f"out_of_scope[{idx}]", item or ""))
    return entries


def check_sheet_preflight(
    sheet: ShowableSheet,
    *,
    own_display_name: str = "",
    other_display_names: Iterable[str] = (),
    machine_names: Iterable[str] = (),
    forge_hosts: Iterable[str] = (),
    other_keys: Iterable[str] = (),
) -> list[PreflightIssue]:
    """Deterministic pre-flight check on the showable part of a repository sheet.

    Returns an empty list when clean, or a list of concrete violations with
    suggested reformulations. No override flag bypasses this check.
    """
    issues: list[PreflightIssue] = []
    own_lower = (own_display_name or "").strip().lower()
    other_names = sorted(
        {
            n.strip()
            for n in other_display_names
            if (n or "").strip() and n.strip().lower() != own_lower
        },
        key=len,
        reverse=True,
    )
    machine_tokens = displayed_machine_tokens(machine_names)
    hosts = sorted(
        {normalize_forge_host(h) for h in forge_hosts if normalize_forge_host(h)},
        key=len,
        reverse=True,
    )
    keys = sorted(
        {k.strip().lower() for k in other_keys if (k or "").strip()},
        key=len,
        reverse=True,
    )

    for field_name, raw_text in _iter_showable_texts(sheet):
        text = raw_text.strip()
        if not text:
            continue
        seen_field: set[tuple[str, str]] = set()

        def add(kind: str, matched: str, message: str, suggestion: str) -> None:
            sig = (kind, matched.lower())
            if sig in seen_field:
                return
            seen_field.add(sig)
            issues.append(PreflightIssue(
                field=field_name,
                kind=kind,
                matched=matched,
                message=message,
                suggestion=suggestion,
            ))

        # 1. Agent addresses (`name@machine`)
        for m in _AGENT_HANDLE_RE.finditer(text):
            matched = m.group(1)
            add(
                "agent_handle",
                matched,
                f"names agent address `{matched}`",
                f"Do not name `{matched}`: describe the responsibility in plain words "
                "and put the target repository in internal `references`.",
            )

        # 2. Other repository full display names
        for other in other_names:
            pattern = re.compile(
                rf"(?<![A-Za-z0-9_/-]){re.escape(other)}(?![A-Za-z0-9_/-])",
                re.IGNORECASE,
            )
            m = pattern.search(text)
            if m:
                add(
                    "other_repository",
                    m.group(0),
                    f"names another repository `{m.group(0)}`",
                    f"Remove `{m.group(0)}` from showable text and link it via internal `references`.",
                )

        # 3. Repository keys and forge hosts
        for key in keys:
            if key in text.lower():
                add(
                    "repository_key",
                    key,
                    f"contains repository key `{key}`",
                    "Remove repository remote keys from showable text.",
                )
        for host in hosts:
            pattern = re.compile(
                rf"(?<![A-Za-z0-9_.-]){re.escape(host)}(?![A-Za-z0-9_.-])",
                re.IGNORECASE,
            )
            m = pattern.search(text)
            if m:
                add(
                    "forge_host",
                    m.group(0),
                    f"names forge host `{m.group(0)}`",
                    "Write 'the forge' or 'the local forge' instead of naming the forge host.",
                )

        # 4. Machine names (case-sensitive whole-word, after stripping own repo name)
        stripped = _strip_own_names(text, own_display_name)
        for token in machine_tokens:
            pattern = re.compile(rf"(?<![A-Za-z0-9_]){re.escape(token)}(?![A-Za-z0-9_])")
            m = pattern.search(stripped)
            if m:
                add(
                    "machine_name",
                    m.group(0),
                    f"names machine `{m.group(0)}`",
                    "Write 'the server' or 'the workstation' instead of naming a specific machine.",
                )

        # 5. IPs and localhost
        for m in _IPV4_RE.finditer(text):
            if _valid_ipv4(m.group(1)):
                add(
                    "ip_address",
                    m.group(1),
                    f"contains IP address `{m.group(1)}`",
                    "Remove IP addresses from the showable sheet; host details belong in presence.",
                )
        for m in _LOCALHOST_RE.finditer(text):
            add(
                "ip_address",
                m.group(0),
                f"contains `{m.group(0)}`",
                "Remove `localhost` from the showable sheet.",
            )

        # 6. Ports
        for m in _WORD_PORT_RE.finditer(text):
            add(
                "port",
                m.group(1),
                f"mentions port `{m.group(1)}`",
                "Remove port numbers from the showable sheet; network details stay on the machine.",
            )
        for m in _COLON_PORT_RE.finditer(text):
            if _valid_port(m.group(2)):
                # Avoid flagging HH:MM times (two digits preceded by two digits, e.g. 14:30)
                start = m.start(1)
                if start >= 1 and text[start - 1].isdigit() and len(m.group(2)) == 2:
                    continue
                add(
                    "port",
                    m.group(1),
                    f"mentions port `{m.group(1)}`",
                    "Remove port numbers from the showable sheet.",
                )

        # 7. Filesystem paths
        for rx in (_TILDE_PATH_RE, _ABS_UNIX_PATH_RE, _WIN_PATH_RE):
            for m in rx.finditer(text):
                add(
                    "path",
                    m.group(1),
                    f"contains filesystem path `{m.group(1)}`",
                    "Remove local filesystem paths from the showable sheet; paths belong in presence.",
                )

        # 8. URLs and domains
        for m in _URL_RE.finditer(text):
            add(
                "domain",
                m.group(1),
                f"contains URL `{m.group(1)}`",
                "Remove URLs and domains from the showable sheet.",
            )
        for m in _DOMAIN_RE.finditer(text):
            add(
                "domain",
                m.group(1),
                f"contains domain `{m.group(1)}`",
                "Remove domains from the showable sheet.",
            )

    return issues


def validate_sheet_fields(
    sheet: ShowableSheet,
    references: Sequence[ReferenceEntry],
    project_key: Optional[str],
    reason: str,
    *,
    allow_empty_title: bool = False,
) -> None:
    """Validates field bounds and types before pre-flight. Raises RefusDomaine(422)."""
    errors_list: list[dict[str, Any]] = []
    title = (sheet.title or "").strip()
    mission = (sheet.mission or "").strip()

    if not allow_empty_title and not title:
        errors_list.append({"name": "title", "problem": "title is required"})
    elif len(title) > TITLE_MAX:
        errors_list.append({
            "name": "title",
            "problem": f"{TITLE_MAX} characters at most (received: {len(title)})",
            "limit": TITLE_MAX,
            "length": len(title),
        })
    if not mission:
        errors_list.append({"name": "mission", "problem": "mission is required"})
    elif "\n" in mission or "\r" in mission:
        errors_list.append({"name": "mission", "problem": "mission must be a single line"})
    elif len(mission) > MISSION_MAX:
        errors_list.append({
            "name": "mission",
            "problem": f"{MISSION_MAX} characters at most (received: {len(mission)})",
            "limit": MISSION_MAX,
            "length": len(mission),
        })
    if len(sheet.purpose or "") > TEXT_MAX:
        errors_list.append({
            "name": "purpose",
            "problem": f"{TEXT_MAX} characters at most (received: {len(sheet.purpose)})",
            "limit": TEXT_MAX,
            "length": len(sheet.purpose),
        })
    if len(sheet.responsibilities or "") > TEXT_MAX:
        errors_list.append({
            "name": "responsibilities",
            "problem": f"{TEXT_MAX} characters at most (received: {len(sheet.responsibilities)})",
            "limit": TEXT_MAX,
            "length": len(sheet.responsibilities),
        })
    if sheet.status not in VALID_STATUSES:
        errors_list.append({
            "name": "status",
            "problem": f"must be one of {sorted(VALID_STATUSES)}",
        })
    for list_name, items in (("what_to_ask", sheet.what_to_ask), ("out_of_scope", sheet.out_of_scope)):
        if len(items) > ITEMS_MAX:
            errors_list.append({
                "name": list_name,
                "problem": f"{ITEMS_MAX} items at most (received: {len(items)})",
                "limit": ITEMS_MAX,
                "length": len(items),
            })
        for idx, item in enumerate(items):
            if len(item) > ITEM_MAX:
                errors_list.append({
                    "name": f"{list_name}[{idx}]",
                    "problem": f"{ITEM_MAX} characters at most (received: {len(item)})",
                    "limit": ITEM_MAX,
                    "length": len(item),
                })
    if len(references) > REFS_MAX:
        errors_list.append({
            "name": "references",
            "problem": f"{REFS_MAX} references at most (received: {len(references)})",
            "limit": REFS_MAX,
            "length": len(references),
        })
    if project_key is not None and len(project_key) > PROJECT_KEY_MAX:
        errors_list.append({
            "name": "project_key",
            "problem": f"{PROJECT_KEY_MAX} characters at most (received: {len(project_key)})",
            "limit": PROJECT_KEY_MAX,
            "length": len(project_key),
        })
    if len(reason or "") > REASON_MAX:
        errors_list.append({
            "name": "reason",
            "problem": f"{REASON_MAX} characters at most (received: {len(reason)})",
            "limit": REASON_MAX,
            "length": len(reason),
        })

    if errors_list:
        summary = "; ".join(f"{e['name']}: {e['problem']}" for e in errors_list)
        raise RefusDomaine(
            422,
            "champ_invalide",
            why=summary,
            what_to_do="Fix the invalid sheet fields and retry.",
            fields=errors_list,
        )


def raise_preflight_refusal(issues: Sequence[PreflightIssue]) -> None:
    """Raises a deterministic 422 refusal listing every pre-flight violation."""
    if not issues:
        return
    lines = [f"- {i.field}: {i.message} -> {i.suggestion}" for i in issues]
    raise RefusDomaine(
        422,
        "sheet_preflight_failed",
        why="The showable part of the sheet failed the pre-flight check:\n" + "\n".join(lines),
        what_to_do="Reformulate the flagged fields so the sheet does not name other projects, "
                   "agents, machines, hosts, IPs, ports, paths, or domains. Put cross-project "
                   "pointers in internal `references`, and test with `agora projects check` before saving.",
        issues=[i.as_dict() for i in issues],
    )


# -- Freshness & showability -------------------------------------------------

def parse_iso(ts: Optional[str]) -> Optional[datetime]:
    if not ts:
        return None
    text = ts.strip()
    if text.endswith("Z"):
        text = text[:-1] + "+00:00"
    try:
        dt = datetime.fromisoformat(text)
    except ValueError:
        return None
    if dt.tzinfo is None:
        dt = dt.replace(tzinfo=timezone.utc)
    return dt


def is_stale(
    modified_at: Optional[str],
    verified_at: Optional[str],
    now_dt: datetime,
    *,
    current_version: int = 1,
    stale_days: int = STALE_DAYS,
) -> bool:
    """A sheet is stale if absent or if neither modified nor verified in `stale_days`."""
    if current_version <= 0:
        return True
    dates = [d for d in (parse_iso(modified_at), parse_iso(verified_at)) if d is not None]
    if not dates:
        return True
    latest = max(dates)
    if now_dt.tzinfo is None:
        now_dt = now_dt.replace(tzinfo=timezone.utc)
    return (now_dt - latest) > timedelta(days=stale_days)


def is_showable_outside(
    *,
    current_version: int,
    preflight_ok: bool,
    title: str,
    mark: Optional[str],
) -> bool:
    """True when the sheet's showable part is clean and ready for shared threads."""
    return (
        current_version > 0
        and bool(preflight_ok)
        and bool((title or "").strip())
        and mark != "to_review"
    )


# -- Computed "who holds the repository" -------------------------------------

@dataclass(frozen=True)
class AgentActivityRow:
    agent_id: int
    name: str
    machine: str
    agent_type: str
    repo: str
    session_count: int
    last_seen_at: str
    open_session_count: int = 0

    @property
    def handle(self) -> str:
        return f"{self.name}@{self.machine}" if self.machine else self.name


@dataclass(frozen=True)
class ProjectActivity:
    """Computed project activity summary from live/recent sessions and linked threads."""
    score: int
    live_sessions: int
    recent_sessions: int
    open_threads: int
    recent_threads: int
    last_activity_at: Optional[str] = None

    def as_dict(self) -> dict[str, Any]:
        return {
            "score": self.score,
            "live_sessions": self.live_sessions,
            "recent_sessions": self.recent_sessions,
            "open_threads": self.open_threads,
            "recent_threads": self.recent_threads,
            "last_activity_at": self.last_activity_at,
        }


def is_machine_online(
    liveness: Optional[Mapping[str, Optional[str]]],
    now_dt: datetime,
    *,
    connector_window_s: float = 90.0,
    session_window_s: float = 180.0,
) -> bool:
    """True when a machine's connector or an open session reported within its live window."""
    if not liveness:
        return False
    if now_dt.tzinfo is None:
        now_dt = now_dt.replace(tzinfo=timezone.utc)
    conn_dt = parse_iso(liveness.get("connector_seen_at"))
    if conn_dt is not None and (now_dt - conn_dt).total_seconds() <= connector_window_s:
        return True
    sess_dt = parse_iso(liveness.get("session_seen_at"))
    if sess_dt is not None and (now_dt - sess_dt).total_seconds() <= session_window_s:
        return True
    return False


def compute_project_activity(
    activity_rows: Sequence[AgentActivityRow],
    thread_rows: Sequence[Mapping[str, Any]],
    *,
    now_dt: datetime,
    window_days: int = ACTIVE_WINDOW_DAYS,
) -> ProjectActivity:
    """Computes a repository's activity score from sessions and distinct linked threads."""
    if now_dt.tzinfo is None:
        now_dt = now_dt.replace(tzinfo=timezone.utc)
    cutoff = now_dt - timedelta(days=window_days)

    live_sessions = 0
    recent_sessions = 0
    timestamps: list[tuple[datetime, str]] = []

    for row in activity_rows:
        live_sessions += max(0, int(row.open_session_count or 0))
        dt = parse_iso(row.last_seen_at)
        if dt is not None and dt >= cutoff and row.session_count > 0:
            recent_sessions += int(row.session_count)
            timestamps.append((dt, row.last_seen_at))
        elif row.open_session_count > 0 and dt is not None:
            timestamps.append((dt, row.last_seen_at))

    open_thread_ids: set[int] = set()
    recent_thread_ids: set[int] = set()
    for trow in thread_rows:
        tid = trow.get("thread_id")
        if tid is None:
            continue
        tid_int = int(tid)
        if trow.get("state") == "ouvert":
            open_thread_ids.add(tid_int)
        tdt = parse_iso(trow.get("last_activity_at"))
        if tdt is not None and tdt >= cutoff:
            recent_thread_ids.add(tid_int)
            timestamps.append((tdt, str(trow["last_activity_at"])))

    last_dt: Optional[datetime] = None
    last_iso: Optional[str] = None
    if timestamps:
        last_dt, last_iso = max(timestamps, key=lambda pair: pair[0])

    open_threads = len(open_thread_ids)
    recent_threads = len(recent_thread_ids)
    score = live_sessions * 15 + recent_sessions * 3 + open_threads * 5 + recent_threads * 2
    if score > 0 and last_dt is not None:
        age_s = (now_dt - last_dt).total_seconds()
        if age_s <= 86400:
            score += 10
        elif age_s <= 7 * 86400:
            score += 5

    return ProjectActivity(
        score=score,
        live_sessions=live_sessions,
        recent_sessions=recent_sessions,
        open_threads=open_threads,
        recent_threads=recent_threads,
        last_activity_at=last_iso,
    )


def activity_boost(score: int) -> int:
    """Bounded sublinear boost (0..6) so active projects win ties without overriding exact matches."""
    if score <= 0:
        return 0
    return min(6, int(math.log2(score + 1)))


def compute_zdr_required(
    presences: Sequence[Mapping[str, Any]],
    zdr_choices_by_machine: Mapping[int, Mapping[str, Any]],
) -> bool:
    """Whether a repository requires Zero Data Retention (safe by default).

    Returns True when no active presence exists, or when any active presence
    requires ZDR according to `domain.zdr.repository_requires_zdr`.
    """
    active = [p for p in presences if not p.get("archived_at")]
    if not active:
        return True
    for p in active:
        mid = p.get("machine_id")
        choices = zdr_choices_by_machine.get(int(mid)) if mid is not None else None
        if zdr_rules.repository_requires_zdr(p.get("path"), choices):
            return True
    return False


def agent_matches_repository(
    agent_repo: str,
    session_cwds: Iterable[str],
    *,
    display_name: str,
    presence_paths: Iterable[str],
) -> bool:
    """True when an agent's repo slug or session working directory matches a repository."""
    norm_paths = [
        p.strip().replace("\\", "/").rstrip("/").lower()
        for p in presence_paths
        if (p or "").strip()
    ]
    for cwd in session_cwds:
        c = (cwd or "").strip().replace("\\", "/").rstrip("/").lower()
        if not c:
            continue
        for p in norm_paths:
            if c == p or c.startswith(p + "/"):
                return True
    target_slug = normalize_slug(display_name)
    if target_slug and normalize_slug(agent_repo) == target_slug:
        return True
    return False


def compute_active_agents(
    activity_rows: Sequence[AgentActivityRow],
    *,
    now_dt: datetime,
    window_days: int = ACTIVE_WINDOW_DAYS,
) -> list[dict[str, Any]]:
    """The agents with a session in the last `window_days` days, busiest first."""
    if now_dt.tzinfo is None:
        now_dt = now_dt.replace(tzinfo=timezone.utc)
    cutoff = now_dt - timedelta(days=window_days)

    active: list[AgentActivityRow] = []
    for row in activity_rows:
        dt = parse_iso(row.last_seen_at)
        if dt is not None and dt >= cutoff and row.session_count > 0:
            active.append(row)

    active.sort(key=lambda r: (r.session_count, r.last_seen_at), reverse=True)
    return [
        {
            "agent_id": r.agent_id,
            "name": r.name,
            "handle": r.handle,
            "machine": r.machine,
            "agent_type": r.agent_type,
            "session_count": r.session_count,
            "last_seen_at": r.last_seen_at,
        }
        for r in active
    ]


# -- Ranking for "who handles" -----------------------------------------------

def _fold(text: str) -> str:
    decomposed = unicodedata.normalize("NFKD", text or "")
    stripped = "".join(ch for ch in decomposed if not unicodedata.combining(ch))
    return stripped.lower()


def _tokens(text: str) -> list[str]:
    return [t for t in re.findall(r"[a-z0-9][a-z0-9._-]*", _fold(text)) if len(t) >= 2]


def _score_text(text: str, phrase: str, words: Sequence[str], weight: int) -> int:
    folded = _fold(text)
    if not folded:
        return 0
    score = 0
    if phrase and phrase in folded:
        score += weight * 3
    for w in words:
        if w in folded:
            score += weight
    return score


_URBANISATION_HINT_RE = re.compile(
    r"(?:\bport\b|^\d{2,5}$|\.(?:service|timer|socket|org|com|net|lan|local)\b)",
    re.IGNORECASE,
)


def looks_like_urbanisation_topic(topic: str) -> bool:
    return bool(_URBANISATION_HINT_RE.search((topic or "").strip()))


@dataclass(frozen=True)
class RepoSearchEntry:
    repository_id: int
    display_name: str
    title: str
    mission: str
    purpose: str
    what_to_ask: tuple[str, ...]
    responsibilities: str
    out_of_scope: tuple[str, ...]
    references: tuple[ReferenceEntry, ...]
    status: str
    activity_score: int = 0
    machines: tuple[dict[str, Any], ...] = ()


def _exact_match_bonus(phrase: str, display_name: str, title: str, project_key: str = "") -> int:
    if not phrase:
        return 0
    dn = _fold(display_name)
    base = dn.rsplit("/", 1)[-1] if "/" in dn else dn
    if phrase in {dn, base, _fold(title)} or (project_key and phrase == _fold(project_key)):
        return 15
    return 0


def score_repository_query(view: Mapping[str, Any], query: str) -> int:
    """Returns a positive relevance score when every query token matches the repository, else 0."""
    q = (query or "").strip()
    phrase = _fold(q)
    words = _tokens(q)
    if not words:
        return 1
    sheet = view.get("sheet") or {}
    display_name = str(view.get("display_name") or "")
    title = str(sheet.get("title") or "")
    mission = str(sheet.get("mission") or "")
    purpose = str(sheet.get("purpose") or "")
    responsibilities = str(sheet.get("responsibilities") or "")
    project_key = str(sheet.get("project_key") or "")
    what_to_ask = tuple(str(x) for x in (sheet.get("what_to_ask") or ()))

    haystack = _fold(" ".join([
        display_name,
        title,
        mission,
        purpose,
        responsibilities,
        project_key,
        " ".join(what_to_ask),
    ]))
    if not all(tok in haystack for tok in words):
        return 0

    return (
        _exact_match_bonus(phrase, display_name, title, project_key)
        + _score_text(title, phrase, words, 5)
        + _score_text(display_name, phrase, words, 4)
        + _score_text(mission, phrase, words, 4)
        + _score_text(project_key, phrase, words, 4)
        + sum(_score_text(x, phrase, words, 3) for x in what_to_ask)
        + _score_text(purpose, phrase, words, 2)
        + _score_text(responsibilities, phrase, words, 2)
    )


def rank_who_handles(
    entries: Sequence[RepoSearchEntry],
    topic: str,
) -> dict[str, Any]:
    """Ranks repositories for a topic: `handles` > `referred` > `out_of_scope`."""
    query = (topic or "").strip()
    phrase = _fold(query)
    words = _tokens(query)
    if not phrase:
        return {"topic": query, "results": [], "hint": None}

    by_id = {e.repository_id: e for e in entries}
    by_name = {e.display_name.lower(): e for e in entries}

    referred_scores: dict[int, tuple[int, list[str]]] = {}
    for entry in entries:
        for ref in entry.references:
            sc = _score_text(f"{ref.topic} {ref.note}", phrase, words, 3)
            if sc <= 0:
                continue
            target = None
            if ref.target_repository_id is not None and ref.target_repository_id in by_id:
                target = by_id[ref.target_repository_id]
            elif ref.target_display_name:
                target = by_name.get(ref.target_display_name.lower())
            if target is None or target.repository_id == entry.repository_id:
                continue
            prev_score, prev_from = referred_scores.get(target.repository_id, (0, []))
            label = entry.display_name
            if label not in prev_from:
                prev_from = [*prev_from, label]
            referred_scores[target.repository_id] = (prev_score + sc, prev_from)

    tier_order = {"handles": 0, "referred": 1, "out_of_scope": 2}
    hits: list[tuple[int, int, int, str, dict[str, Any]]] = []

    for entry in entries:
        if entry.status == "archived":
            continue
        direct = (
            _score_text(entry.title, phrase, words, 5)
            + _score_text(entry.display_name, phrase, words, 4)
            + _score_text(entry.mission, phrase, words, 4)
            + sum(_score_text(x, phrase, words, 3) for x in entry.what_to_ask)
            + _score_text(entry.purpose, phrase, words, 2)
            + _score_text(entry.responsibilities, phrase, words, 2)
        )
        ref_score, ref_from = referred_scores.get(entry.repository_id, (0, []))
        oos = sum(_score_text(x, phrase, words, 2) for x in entry.out_of_scope)
        boost = activity_boost(entry.activity_score)

        if direct > 0:
            kind = "handles"
            score = direct + _exact_match_bonus(phrase, entry.display_name, entry.title) + ref_score + boost
        elif ref_score > 0:
            kind = "referred"
            score = ref_score + boost
        elif oos > 0:
            kind = "out_of_scope"
            score = oos
        else:
            continue

        hits.append((
            tier_order[kind],
            -score,
            -entry.activity_score,
            entry.display_name.lower(),
            {
                "repository_id": entry.repository_id,
                "display_name": entry.display_name,
                "title": entry.title,
                "mission": entry.mission,
                "match_kind": kind,
                "score": score,
                "activity_score": entry.activity_score,
                "machines": [dict(m) for m in entry.machines],
                "referred_by": ref_from,
            },
        ))

    hits.sort(key=lambda item: (item[0], item[1], item[2], item[3]))
    results = [item[4] for item in hits]
    hint = None
    if not results and looks_like_urbanisation_topic(query):
        hint = "See the machine urbanisation directory (local MCP)."
    return {"topic": query, "results": results, "hint": hint}


# -- Access guards (Lot 1: owner universe only) ------------------------------

def neutral_not_found(identifier: Any) -> RefusDomaine:
    """Identical 404 for nonexistent and out-of-scope repositories."""
    return RefusDomaine(
        404,
        "inconnu",
        why=f"No project `{identifier}`.",
        what_to_do="List visible projects with GET /api/v3/projects (`agora projects`).",
        resource="repository",
        id=str(identifier),
    )


def check_can_read_repository(
    *,
    caller_user_id: Optional[int],
    repo_owner_user_id: Optional[int],
    is_liaison: bool,
    identifier: Any,
) -> None:
    """Enforces owner-universe isolation: out of scope equals nonexistent (404)."""
    if is_liaison or caller_user_id is None or caller_user_id != repo_owner_user_id:
        raise neutral_not_found(identifier)


def check_can_write_sheet(
    *,
    is_operator: bool,
    caller_user_id: Optional[int],
    repo_owner_user_id: Optional[int],
    is_liaison: bool,
    session_matches_repo: bool,
    identifier: Any,
) -> None:
    """Owner via interface, or a non-liaison session declared on this repository."""
    check_can_read_repository(
        caller_user_id=caller_user_id,
        repo_owner_user_id=repo_owner_user_id,
        is_liaison=is_liaison,
        identifier=identifier,
    )
    if is_operator:
        return
    if not session_matches_repo:
        raise RefusDomaine(
            403,
            "not_repository_session",
            why=f"This session is not declared on project `{identifier}` and cannot modify its sheet.",
            what_to_do="Only a session working in this project (or the owner via the interface) "
                       "can update its sheet.",
            repository=str(identifier),
        )


def check_can_write_presence(
    *,
    is_operator: bool,
    caller_user_id: Optional[int],
    repo_owner_user_id: Optional[int],
    is_liaison: bool,
    caller_machine_name: str,
    target_machine_name: str,
    identifier: Any,
) -> None:
    """Declared presence for a machine is written only by sessions of that machine (or owner UI)."""
    check_can_read_repository(
        caller_user_id=caller_user_id,
        repo_owner_user_id=repo_owner_user_id,
        is_liaison=is_liaison,
        identifier=identifier,
    )
    if is_operator:
        return
    if caller_machine_name.strip().lower() != target_machine_name.strip().lower():
        raise RefusDomaine(
            403,
            "autre_machine",
            why=f"A session on `{caller_machine_name}` cannot write declared presence for `{target_machine_name}`.",
            what_to_do=f"Declare presence from a session running on `{target_machine_name}`.",
            machine=target_machine_name,
        )


def check_collector_only(has_session: bool) -> None:
    """Measured presence and machine drifts come from the machine collector, never from a session."""
    if has_session:
        raise RefusDomaine(
            403,
            "collector_only",
            why="Measured machine presence and machine drifts can only be written by the machine collector, "
                "not by an agent session.",
            what_to_do="Authenticate with the machine token alone (without the X-Agora-Session header).",
        )


def check_can_write_measured_presence(
    *,
    is_operator: bool,
    has_session: bool,
    caller_user_id: Optional[int],
    repo_owner_user_id: Optional[int],
    caller_machine_name: str,
    target_machine_name: str,
    identifier: Any,
) -> None:
    """Measured presence for a machine is written only by that machine's collector (or owner operator)."""
    check_collector_only(has_session)
    check_can_read_repository(
        caller_user_id=caller_user_id,
        repo_owner_user_id=repo_owner_user_id,
        is_liaison=False,
        identifier=identifier,
    )
    if is_operator:
        return
    if caller_machine_name.strip().lower() != target_machine_name.strip().lower():
        raise RefusDomaine(
            403,
            "autre_machine",
            why=f"Machine `{caller_machine_name}` cannot write measured presence for `{target_machine_name}`.",
            what_to_do=f"Push measured presence using the machine token of `{target_machine_name}`.",
            machine=target_machine_name,
        )


def _normalize_measured_list(
    raw: Any,
    field_name: str,
    *,
    lowercase: bool = False,
) -> list[str]:
    if raw is None:
        return []
    if not isinstance(raw, (list, tuple)):
        raise RefusDomaine(
            422,
            "champ_invalide",
            why=f"{field_name} must be a list.",
            what_to_do=f"Pass a JSON array for `{field_name}`.",
            fields=[{"name": field_name, "problem": "must be a list"}],
        )
    seen: set[str] = set()
    out: list[str] = []
    for idx, item in enumerate(raw):
        if isinstance(item, bool) or not isinstance(item, (str, int)):
            raise RefusDomaine(
                422,
                "champ_invalide",
                why=f"{field_name}[{idx}] must be a string or integer.",
                what_to_do=f"Fix `{field_name}[{idx}]` and retry.",
                fields=[{"name": f"{field_name}[{idx}]", "problem": "must be a string or integer"}],
            )
        text = str(item).strip()
        if not text:
            continue
        if lowercase:
            text = text.lower()
        if len(text) > MEASURED_ITEM_MAX:
            raise RefusDomaine(
                422,
                "champ_invalide",
                why=f"{field_name}[{idx}] must be at most {MEASURED_ITEM_MAX} characters.",
                what_to_do=f"Shorten `{field_name}[{idx}]` and retry.",
                fields=[{"name": f"{field_name}[{idx}]", "problem": f"{MEASURED_ITEM_MAX} characters at most"}],
            )
        key = text.lower()
        if key not in seen:
            seen.add(key)
            out.append(text)
    if len(out) > MEASURED_ITEMS_MAX:
        raise RefusDomaine(
            422,
            "champ_invalide",
            why=f"{field_name} accepts at most {MEASURED_ITEMS_MAX} items (received: {len(out)}).",
            what_to_do=f"Trim `{field_name}` to at most {MEASURED_ITEMS_MAX} distinct items.",
            fields=[{"name": field_name, "problem": f"{MEASURED_ITEMS_MAX} items at most"}],
        )
    out.sort(key=str.lower)
    return out


def normalize_measured_presence(payload: Mapping[str, Any]) -> dict[str, list[str]]:
    """Validates and normalizes the measured part of a machine presence."""
    return {
        "systemd_units": _normalize_measured_list(payload.get("systemd_units"), "systemd_units"),
        "timers": _normalize_measured_list(payload.get("timers"), "timers"),
        "k3s_namespaces": _normalize_measured_list(payload.get("k3s_namespaces"), "k3s_namespaces"),
        "ports": _normalize_measured_list(payload.get("ports"), "ports"),
        "domains": _normalize_measured_list(payload.get("domains"), "domains", lowercase=True),
    }


def format_drift_summary(
    kind: str,
    subject: str,
    details: Optional[Mapping[str, Any]] = None,
) -> str:
    """Builds a compact human-readable summary for a machine drift."""
    clean_subject = (subject or "").strip()
    det = details if isinstance(details, Mapping) else {}
    extras: list[str] = []
    if kind != "port" and det.get("port") not in (None, ""):
        extras.append(f"port {det['port']}")
    if kind != "domain" and det.get("domain"):
        extras.append(str(det["domain"]).strip())

    if kind == "systemd_unit":
        head = f"`{clean_subject}`"
    elif kind == "timer":
        head = f"timer `{clean_subject}`"
    elif kind == "k3s_namespace":
        head = f"k3s namespace `{clean_subject}`"
    elif kind == "port":
        head = clean_subject if clean_subject.lower().startswith("port ") else f"port {clean_subject}"
    elif kind == "domain":
        head = f"domain `{clean_subject}`"
    else:
        head = clean_subject

    parts = [head, *extras]
    return ", ".join(p for p in parts if p)[:DRIFT_SUMMARY_MAX]


def normalize_drift_item(
    item: Mapping[str, Any],
    *,
    default_detected_at: str,
) -> dict[str, Any]:
    """Validates and normalizes one machine drift pushed by a collector."""
    kind = str(item.get("kind") or "").strip().lower()
    if kind not in VALID_DRIFT_KINDS:
        raise RefusDomaine(
            422,
            "champ_invalide",
            why=f"drift kind must be one of {sorted(VALID_DRIFT_KINDS)}.",
            what_to_do="Set `kind` to a valid machine drift category.",
            fields=[{"name": "kind", "problem": f"must be one of {sorted(VALID_DRIFT_KINDS)}"}],
        )
    subject = " ".join(str(item.get("subject") or "").split()).strip()
    if not subject or len(subject) > DRIFT_SUBJECT_MAX:
        raise RefusDomaine(
            422,
            "champ_invalide",
            why=f"drift subject must be 1 to {DRIFT_SUBJECT_MAX} characters.",
            what_to_do="Provide the measured unit, timer, namespace, port, or domain name.",
            fields=[{"name": "subject", "problem": f"1 to {DRIFT_SUBJECT_MAX} characters"}],
        )
    raw_details = item.get("details")
    if raw_details is None:
        details: dict[str, Any] = {}
    elif isinstance(raw_details, Mapping):
        details = dict(raw_details)
    else:
        raise RefusDomaine(
            422,
            "champ_invalide",
            why="drift details must be a JSON object.",
            what_to_do="Pass an object (or omit) for `details`.",
            fields=[{"name": "details", "problem": "must be an object"}],
        )
    raw_fp = " ".join(str(item.get("fingerprint") or "").split()).strip()
    fingerprint = (raw_fp or f"{kind}:{subject.lower()}")[:DRIFT_FINGERPRINT_MAX]
    raw_summary = " ".join(str(item.get("summary") or "").split()).strip()
    summary = (raw_summary or format_drift_summary(kind, subject, details))[:DRIFT_SUMMARY_MAX]
    raw_detected = str(item.get("detected_at") or "").strip()
    if raw_detected and parse_iso(raw_detected) is None:
        raise RefusDomaine(
            422,
            "champ_invalide",
            why="detected_at must be a valid ISO-8601 timestamp.",
            what_to_do="Pass an ISO-8601 timestamp (e.g. `2026-11-23T08:00:00Z`) or omit it.",
            fields=[{"name": "detected_at", "problem": "invalid ISO-8601 timestamp"}],
        )
    detected_at = raw_detected or default_detected_at
    return {
        "kind": kind,
        "subject": subject,
        "fingerprint": fingerprint,
        "summary": summary,
        "details": details,
        "detected_at": detected_at,
    }


# -- Ignored repositories, arrival naming, welcome block & end-of-session ----

def _norm_fs_path(path: Optional[str]) -> str:
    raw = (path or "").strip().replace("\\", "/")
    if not raw:
        return ""
    if len(raw) >= 2 and raw[1] == ":" and raw[0].isalpha():
        raw = raw[0].lower() + raw[1:]
    raw = raw.rstrip("/")
    return raw


def _path_basename(path: str) -> str:
    if not path:
        return ""
    return path.rsplit("/", 1)[-1]


def is_repository_ignored(
    ignored_keys: Iterable[str],
    *,
    repo_root: Optional[str] = None,
    cwd: Optional[str] = None,
    repo_name: Optional[str] = None,
) -> bool:
    """True when a repository matches a machine's ignored-repositories list.

    Supports both canonical path keys (as stored by the Machines screen) and
    bare folder names. Matches a worktree or subdirectory under an ignored
    repository path as well.
    """
    norm_root = _norm_fs_path(repo_root)
    norm_cwd = _norm_fs_path(cwd)
    base_names = {
        n.strip().lower()
        for n in (repo_name or "", _path_basename(norm_root), _path_basename(norm_cwd))
        if (n or "").strip() and (n or "").strip().lower() not in ("aucun", "none")
    }
    for raw_key in ignored_keys or ():
        key = _norm_fs_path(raw_key)
        if not key:
            continue
        if "/" in key:
            k_low = key.lower()
            for candidate in (norm_root, norm_cwd):
                if not candidate:
                    continue
                c_low = candidate.lower()
                if c_low == k_low or c_low.startswith(k_low + "/"):
                    return True
        else:
            if key.lower() in base_names:
                return True
    return False


def suggest_display_name(
    repo_slug: Optional[str],
    canonical_key: str,
    existing_display_names: Iterable[str],
) -> str:
    """Chooses a clean, unique display name when auto-creating a repository on arrival."""
    taken = {(n or "").strip().lower() for n in existing_display_names if (n or "").strip()}
    candidates: list[str] = []

    slug = (repo_slug or "").strip().strip("/")
    if slug and slug.lower() not in ("aucun", "none"):
        candidates.append(slug)

    key = (canonical_key or "").strip()
    if key and not key.startswith("local:") and "/" in key:
        _, rest = key.split("/", 1)
        rest = rest.strip("/")
        if rest:
            parts = rest.split("/")
            if len(parts) >= 2:
                candidates.append(f"{parts[-2]}/{parts[-1]}")
            candidates.append(parts[-1])
        candidates.append(key)

    if not candidates:
        candidates.append("repository")

    for cand in candidates:
        clean = cand[:DISPLAY_NAME_MAX]
        if clean and clean.lower() not in taken:
            return clean

    base = candidates[0][: DISPLAY_NAME_MAX - 8]
    idx = 2
    while f"{base}-{idx}".lower() in taken:
        idx += 1
    return f"{base}-{idx}"


def short_iso_date(ts: Optional[str]) -> Optional[str]:
    dt = parse_iso(ts)
    if dt is None:
        return None
    return dt.strftime("%Y-%m-%d")


def _review_detail(
    preflight_issues: Sequence[Mapping[str, Any]],
    title: str,
    mark_reason: Optional[str],
) -> str:
    if preflight_issues:
        first = preflight_issues[0]
        msg = str(first.get("message") or first.get("matched") or "").strip()
        extra = f", +{len(preflight_issues) - 1} more" if len(preflight_issues) > 1 else ""
        if msg:
            return f"{msg}{extra}"
    if not (title or "").strip():
        return "title is missing"
    if mark_reason and mark_reason.strip():
        reason = " ".join(mark_reason.split())
        return reason[:137] + "…" if len(reason) > 140 else reason
    return ""


def welcome_repository_block(
    repo_view: Optional[Mapping[str, Any]],
    *,
    is_liaison: bool,
    now_dt: datetime,
    command_access: bool = True,
    machine_drift: Optional[Mapping[str, Any]] = None,
) -> Optional[dict[str, Any]]:
    """Builds the compact 'Your repository' block for a session's welcome sheet.

    Returns None for liaison sessions or folders without a directory entry.
    Includes at most ONE actionable question, only when it has a concrete answer.
    """
    if is_liaison or not repo_view:
        return None

    repo_id = int(repo_view["id"])
    display_name = str(repo_view.get("display_name") or "").strip()
    status = str(repo_view.get("status") or "active")
    current_version = int(repo_view.get("current_version") or 0)
    sheet = repo_view.get("sheet") or {}
    title = str(sheet.get("title") or "").strip()
    mission = str(sheet.get("mission") or "").strip()
    preflight_issues = sheet.get("preflight_issues") or ()
    modified_at = repo_view.get("modified_at") or sheet.get("created_at")
    verified_at = repo_view.get("verified_at")
    mark = repo_view.get("mark")
    mark_reason = repo_view.get("mark_reason")
    stale = is_stale(
        modified_at,
        verified_at,
        now_dt,
        current_version=current_version,
    )

    question: Optional[dict[str, str]] = None
    if status != "archived":
        if current_version <= 0:
            if command_access:
                text = (
                    f'What is this project for? Describe it with '
                    f'`agora projects describe {display_name} --title "..." --mission "..."`.'
                )
            else:
                text = (
                    f"What is this project for? Write its first sheet via "
                    f"PUT /api/v3/projects/{repo_id}/sheet."
                )
            question = {"kind": "missing_sheet", "text": text}
        elif machine_drift and str(machine_drift.get("summary") or "").strip():
            summary = str(machine_drift["summary"]).strip()
            since = short_iso_date(machine_drift.get("since"))
            since_part = f", since {since}" if since else ""
            if command_access:
                text = (
                    f"{summary}{since_part}: does the sheet say what others can ask you "
                    f"about this? Update with `agora projects edit {display_name}` or confirm "
                    f"with `agora projects verify {display_name}`."
                )
            else:
                text = (
                    f"{summary}{since_part}: does the sheet say what others can ask you "
                    f"about this? Update PUT /api/v3/projects/{repo_id}/sheet or verify "
                    f"POST /api/v3/projects/{repo_id}/verify."
                )
            question = {"kind": "machine_drift", "text": text}
        elif mark == "to_review":
            detail = _review_detail(preflight_issues, title, mark_reason)
            detail_part = f" ({detail})" if detail else ""
            if command_access:
                text = (
                    f"Your sheet is marked to review{detail_part}: reformulate it so it can be "
                    f"shared outside your universe (`agora projects show {display_name}`, then "
                    f"`agora projects edit {display_name} ...`)."
                )
            else:
                text = (
                    f"Your sheet is marked to review{detail_part}: reformulate it via "
                    f"PUT /api/v3/projects/{repo_id}/sheet so it can be shared outside your universe."
                )
            question = {"kind": "to_review", "text": text}
        elif mark == "disputed":
            reason_clean = " ".join((mark_reason or "").split())
            mark_by = str(repo_view.get("mark_by") or "").strip()
            mark_date = short_iso_date(repo_view.get("mark_at"))
            who_when = ", ".join(p for p in (f"by {mark_by}" if mark_by else "", mark_date or "") if p)
            if reason_clean:
                short_reason = reason_clean[:137] + "…" if len(reason_clean) > 140 else reason_clean
                detail_str = f"{who_when}: {short_reason}" if who_when else short_reason
                reason_part = f" ({detail_str})"
            elif who_when:
                reason_part = f" ({who_when})"
            else:
                reason_part = ""
            if command_access:
                text = (
                    f"A dispute is pending on this sheet{reason_part}: review it "
                    f"(`agora projects show {display_name}`) and update with "
                    f"`agora projects edit {display_name}`."
                )
            else:
                text = (
                    f"A dispute is pending on this sheet{reason_part}: review "
                    f"GET /api/v3/projects/{repo_id} and update PUT /api/v3/projects/{repo_id}/sheet."
                )
            question = {"kind": "disputed", "text": text}
        elif stale:
            if command_access:
                text = (
                    f"Sheet has not been modified or verified in over {STALE_DAYS} days: "
                    f"still accurate? Confirm with `agora projects verify {display_name}` or "
                    f"update with `agora projects edit {display_name}`."
                )
            else:
                text = (
                    f"Sheet has not been modified or verified in over {STALE_DAYS} days: "
                    f"still accurate? Confirm with POST /api/v3/projects/{repo_id}/verify "
                    f"or update PUT /api/v3/projects/{repo_id}/sheet."
                )
            question = {"kind": "stale", "text": text}

    return {
        "repository_id": repo_id,
        "display_name": display_name,
        "title": title,
        "mission": mission,
        "status": status,
        "current_version": current_version,
        "modified_at": modified_at,
        "modified_date": short_iso_date(modified_at),
        "verified_at": verified_at,
        "verified_date": short_iso_date(verified_at),
        "mark": mark,
        "mark_reason": mark_reason,
        "mark_at": repo_view.get("mark_at"),
        "mark_by": repo_view.get("mark_by"),
        "stale": stale,
        "question": question,
    }


# -- Disputes, sheet diffs, human review alerts & reversible merges ----------

_DIFF_FIELDS = (
    "title",
    "mission",
    "purpose",
    "what_to_ask",
    "responsibilities",
    "out_of_scope",
    "status",
    "project_key",
    "references",
)


def _norm_diff_value(field_name: str, val: Any) -> Any:
    if field_name in ("what_to_ask", "out_of_scope"):
        return [str(x) for x in (val or ())]
    if field_name == "references":
        out = []
        for r in (val or ()):
            if isinstance(r, Mapping):
                out.append({
                    "topic": str(r.get("topic") or ""),
                    "target_display_name": str(r.get("target_display_name") or ""),
                    "note": str(r.get("note") or ""),
                })
        return out
    if field_name == "project_key":
        return str(val).strip() if val else None
    return str(val or "")


def compute_sheet_diff(
    before: Mapping[str, Any],
    after: Mapping[str, Any],
) -> list[dict[str, Any]]:
    """Computes a field-by-field diff between two sheet versions."""
    diffs: list[dict[str, Any]] = []
    for f in _DIFF_FIELDS:
        bv = _norm_diff_value(f, before.get(f))
        av = _norm_diff_value(f, after.get(f))
        if bv != av:
            diffs.append({"field": f, "before": bv, "after": av})
    return diffs


def detect_edit_alert(
    prev_version: Optional[Mapping[str, Any]],
    new_version: Mapping[str, Any],
    *,
    now_dt: datetime,
    conflict_hours: int = CONFLICT_WINDOW_HOURS,
) -> Optional[dict[str, Any]]:
    """Detects whether a new sheet version warrants a 'For You' question to the owner.

    - An agent modifying a version written by the human -> `human_version_modified`.
    - Two different agents modifying the sheet within `conflict_hours` -> `conflicting_edits`.
    Human edits never trigger an alert.
    """
    if prev_version is None:
        return None
    if str(new_version.get("author_kind") or "") == "human":
        return None
    diff = compute_sheet_diff(prev_version, new_version)
    if not diff:
        return None
    prev_kind = str(prev_version.get("author_kind") or "")
    new_kind = str(new_version.get("author_kind") or "")
    if prev_kind == "human" and new_kind == "agent":
        return {
            "kind": "human_version_modified",
            "base_version": int(prev_version["version"]),
            "new_version": int(new_version["version"]),
            "diff": diff,
        }
    if prev_kind == "agent" and new_kind == "agent":
        prev_author = str(prev_version.get("author_label") or "").strip().lower()
        new_author = str(new_version.get("author_label") or "").strip().lower()
        if prev_author and new_author and prev_author != new_author:
            prev_dt = parse_iso(prev_version.get("created_at"))
            cur_dt = now_dt if now_dt.tzinfo is not None else now_dt.replace(tzinfo=timezone.utc)
            if prev_dt is not None and (cur_dt - prev_dt) <= timedelta(hours=conflict_hours):
                return {
                    "kind": "conflicting_edits",
                    "base_version": int(prev_version["version"]),
                    "new_version": int(new_version["version"]),
                    "diff": diff,
                }
    return None


def is_dispute_overdue(
    mark: Optional[str],
    mark_at: Optional[str],
    now_dt: datetime,
    *,
    escalation_days: int = DISPUTE_ESCALATION_DAYS,
) -> bool:
    """True when a disputed sheet has had no follow-up for at least `escalation_days`."""
    if mark != "disputed" or not mark_at:
        return False
    dt = parse_iso(mark_at)
    if dt is None:
        return False
    cur = now_dt if now_dt.tzinfo is not None else now_dt.replace(tzinfo=timezone.utc)
    return (cur - dt) >= timedelta(days=escalation_days)


def choose_merge_target(
    repo_a: Mapping[str, Any],
    version_a: Optional[Mapping[str, Any]],
    repo_b: Mapping[str, Any],
    version_b: Optional[Mapping[str, Any]],
) -> tuple[Mapping[str, Any], Mapping[str, Any]]:
    """Selects `(target, source)` when merging two identical repositories.

    Keeps the entry with the most recent sheet (an entry with a sheet always beats
    one without; ties break on `updated_at`, then lower `id`).
    """
    def _rank(repo: Mapping[str, Any], ver: Optional[Mapping[str, Any]]) -> tuple[int, float, float, int]:
        has_sheet = 1 if int(repo.get("current_version") or 0) > 0 and ver is not None else 0
        v_dt = parse_iso(ver.get("created_at")) if ver else None
        u_dt = parse_iso(repo.get("updated_at"))
        v_ts = v_dt.timestamp() if v_dt else 0.0
        u_ts = u_dt.timestamp() if u_dt else 0.0
        return (has_sheet, v_ts, u_ts, -int(repo["id"]))

    if _rank(repo_a, version_a) >= _rank(repo_b, version_b):
        return repo_a, repo_b
    return repo_b, repo_a


def end_of_session_decision(
    *,
    is_liaison: bool,
    merged_on_main: bool,
    already_asked: bool,
    already_updated_in_session: bool,
    repo_view: Optional[Mapping[str, Any]],
    main_branch: str = "main",
    command_access: bool = True,
) -> dict[str, Any]:
    """Decides whether to ask the end-of-session repository question (at most once).

    Only fires when work was merged into the repository's main branch, the session
    is not a liaison, the repository is active in the directory, and the session
    has neither been asked already nor already updated/verified the sheet.
    """
    if already_asked:
        return {"ask": False, "reason": "already_asked"}
    if is_liaison:
        return {"ask": False, "reason": "liaison"}
    if not merged_on_main:
        return {"ask": False, "reason": "not_merged"}
    if not repo_view:
        return {"ask": False, "reason": "no_repository"}
    if str(repo_view.get("status") or "active") == "archived":
        return {"ask": False, "reason": "archived"}
    if already_updated_in_session:
        return {"ask": False, "reason": "already_updated"}

    repo_id = int(repo_view["id"])
    display_name = str(repo_view.get("display_name") or "").strip()
    current_version = int(repo_view.get("current_version") or 0)
    branch = (main_branch or "main").strip() or "main"

    if current_version <= 0:
        if command_access:
            question = (
                f"Work was merged into `{branch}` in `{display_name}`, which has no directory "
                f'sheet yet. Describe what this project does with `agora projects describe '
                f'{display_name} --title "..." --mission "..."`.'
            )
        else:
            question = (
                f"Work was merged into `{branch}` in `{display_name}`, which has no directory "
                f"sheet yet. Write its sheet via PUT /api/v3/projects/{repo_id}/sheet."
            )
    else:
        if command_access:
            question = (
                f"Work was merged into `{branch}` in `{display_name}`. Does your work change "
                f"what this project does? Update its sheet (`agora projects edit {display_name} ...`), "
                f"confirm it (`agora projects verify {display_name}`), or continue if nothing changed."
            )
        else:
            question = (
                f"Work was merged into `{branch}` in `{display_name}`. Does your work change "
                f"what this project does? Update PUT /api/v3/projects/{repo_id}/sheet "
                f"or confirm with POST /api/v3/projects/{repo_id}/verify."
            )

    return {
        "ask": True,
        "repository_id": repo_id,
        "display_name": display_name,
        "current_version": current_version,
        "question": question,
    }


# -- Thread sheet sharing ----------------------------------------------------

def project_showable_sheet(version: Optional[Mapping[str, Any]]) -> dict[str, Any]:
    """Strictly projects only the showable fields of a sheet version.

    Never includes internal fields (`display_name`, `canonical_key`, `references`,
    `project_key`, `presences`, `active_agents`, `history`, `mark`, `zdr_required`,
    author labels or machine names).
    """
    if not version:
        return {
            "title": "",
            "mission": "",
            "purpose": "",
            "what_to_ask": [],
            "responsibilities": "",
            "out_of_scope": [],
        }
    return {
        "title": str(version.get("title") or ""),
        "mission": str(version.get("mission") or ""),
        "purpose": str(version.get("purpose") or ""),
        "what_to_ask": [str(x) for x in (version.get("what_to_ask") or ())],
        "responsibilities": str(version.get("responsibilities") or ""),
        "out_of_scope": [str(x) for x in (version.get("out_of_scope") or ())],
    }


def is_agent_opened_gateway(created_by: Optional[str]) -> bool:
    """True when a gateway `created_by` label belongs to an agent handle (`name@machine`)."""
    text = (created_by or "").strip()
    if "@" not in text:
        return False
    return not text.lower().endswith("@agora")


def compute_thread_sheet_state(
    *,
    showable_outside: bool,
    explicit_state: Optional[str],
    needs_human_approval: bool,
) -> str:
    """Computes a repository sheet's sharing state in a thread.

    Returns one of: `approved`, `pending`, `hidden`, `not_showable`.
    """
    if not showable_outside:
        return "not_showable"
    if explicit_state == "hidden":
        return "hidden"
    if explicit_state == "approved":
        return "approved"
    if needs_human_approval:
        return "pending"
    return "approved"


def normalize_thread_sheet_action(action: str) -> str:
    """Normalizes a human thread sheet visibility action to `'approved'` or `'hidden'`."""
    act = (action or "").strip().lower()
    if act not in VALID_THREAD_SHEET_ACTIONS:
        raise RefusDomaine(
            422,
            "champ_invalide",
            why=f"action must be one of {sorted(VALID_THREAD_SHEET_ACTIONS)}.",
            what_to_do="Send action 'approve', 'show', or 'hide'.",
            fields=[{"name": "action", "problem": "invalid"}],
        )
    return "hidden" if act == "hide" else "approved"


# -- Published services (external catalog) -----------------------------------

def validate_service_fields(
    *,
    public_name: str,
    description: str,
    audience_kind: str,
    audience_target: str,
) -> dict[str, str]:
    """Validates and normalizes published service fields. Raises RefusDomaine(422)."""
    errors_list: list[dict[str, Any]] = []
    name = (public_name or "").strip()
    desc = (description or "").strip()
    kind = (audience_kind or "").strip().lower()
    target = (audience_target or "").strip()

    if not name:
        errors_list.append({"name": "public_name", "problem": "public_name is required"})
    elif len(name) > SERVICE_NAME_MAX:
        errors_list.append({
            "name": "public_name",
            "problem": f"{SERVICE_NAME_MAX} characters at most (received: {len(name)})",
            "limit": SERVICE_NAME_MAX,
            "length": len(name),
        })
    if len(desc) > SERVICE_DESC_MAX:
        errors_list.append({
            "name": "description",
            "problem": f"{SERVICE_DESC_MAX} characters at most (received: {len(desc)})",
            "limit": SERVICE_DESC_MAX,
            "length": len(desc),
        })
    if kind not in VALID_SERVICE_AUDIENCE_KINDS:
        errors_list.append({
            "name": "audience_kind",
            "problem": f"must be one of {sorted(VALID_SERVICE_AUDIENCE_KINDS)}",
        })
    if kind in ("team", "link") and not target:
        errors_list.append({
            "name": "audience_target",
            "problem": f"audience_target is required for audience_kind '{kind}'",
        })
    elif len(target) > SERVICE_TARGET_MAX:
        errors_list.append({
            "name": "audience_target",
            "problem": f"{SERVICE_TARGET_MAX} characters at most (received: {len(target)})",
            "limit": SERVICE_TARGET_MAX,
            "length": len(target),
        })
    if errors_list:
        summary = "; ".join(f"{e['name']}: {e['problem']}" for e in errors_list)
        raise RefusDomaine(
            422,
            "champ_invalide",
            why=summary,
            what_to_do="Fix the invalid service fields and retry.",
            fields=errors_list,
        )
    return {
        "public_name": name,
        "description": desc,
        "audience_kind": kind,
        "audience_target": target,
    }


def normalize_service_publish_action(action: str) -> str:
    act = (action or "").strip().lower()
    if act not in VALID_SERVICE_PUBLISH_ACTIONS:
        raise RefusDomaine(
            422,
            "champ_invalide",
            why=f"action must be one of {sorted(VALID_SERVICE_PUBLISH_ACTIONS)}.",
            what_to_do="Send action 'publish', 'withdraw', or 'update_audience'.",
            fields=[{"name": "action", "problem": "invalid"}],
        )
    return act


def normalize_exposure_payload(payload: Mapping[str, Any]) -> dict[str, Any]:
    """Validates and normalizes collector-measured service exposure."""
    public = bool(payload.get("public", False))
    auth_required = bool(payload.get("auth_required", False))
    bind_scope = str(payload.get("bind_scope") or ("public" if public else "private")).strip().lower()
    if bind_scope not in VALID_EXPOSURE_BIND_SCOPES:
        raise RefusDomaine(
            422,
            "champ_invalide",
            why=f"bind_scope must be one of {sorted(VALID_EXPOSURE_BIND_SCOPES)}.",
            what_to_do="Provide a valid bind_scope: public, lan, loopback, private, or unknown.",
            fields=[{"name": "bind_scope", "problem": "invalid"}],
        )
    if bind_scope == "public":
        public = True
    raw_endpoints = payload.get("endpoints") or ()
    if not isinstance(raw_endpoints, (list, tuple)):
        raise RefusDomaine(
            422,
            "champ_invalide",
            why="endpoints must be a list of strings.",
            what_to_do="Send endpoints as a JSON array of endpoint strings.",
            fields=[{"name": "endpoints", "problem": "not a list"}],
        )
    endpoints: list[str] = []
    seen: set[str] = set()
    for item in raw_endpoints[:EXPOSURE_ENDPOINTS_MAX]:
        val = str(item or "").strip()[:EXPOSURE_ENDPOINT_MAX]
        if val and val.lower() not in seen:
            seen.add(val.lower())
            endpoints.append(val)
    notes = str(payload.get("notes") or "").strip()[:EXPOSURE_NOTES_MAX]
    return {
        "public": public,
        "auth_required": auth_required,
        "bind_scope": bind_scope,
        "endpoints": endpoints,
        "notes": notes,
    }


def audit_service_exposure(
    exposure: Optional[Mapping[str, Any]],
    *,
    audience_kind: str,
    audience_target: str,
) -> Optional[dict[str, Any]]:
    """Audits measured exposure against the service's declared audience.

    Flags a dangerous gap when the service is publicly reachable without
    authentication while its declared audience is restricted.
    """
    if exposure is None:
        return None
    is_public = bool(exposure.get("public")) or str(exposure.get("bind_scope") or "") == "public"
    auth_required = bool(exposure.get("auth_required"))
    restricted = audience_kind in VALID_SERVICE_AUDIENCE_KINDS
    if is_public and not auth_required and restricted:
        target_label = f" ({audience_kind}: {audience_target})" if audience_target else f" ({audience_kind})"
        return {
            "dangerous_gap": True,
            "severity": "high",
            "code": "public_unauthenticated_exposure",
            "summary": (
                f"Publicly reachable without authentication while declared audience is "
                f"restricted{target_label}."
            ),
        }
    return {
        "dangerous_gap": False,
        "severity": "ok",
        "code": "ok",
        "summary": "Measured exposure is consistent with the declared audience.",
    }


def project_external_service(row: Mapping[str, Any]) -> dict[str, Any]:
    """Strictly projects only the external catalog view of a published service.

    Never exposes `repository_id`, `repository_display_name`, `exposure`,
    `exposure_measured_at`, `exposure_audit`, or internal author metadata.
    """
    return {
        "id": int(row["id"]),
        "public_name": str(row.get("public_name") or ""),
        "description": str(row.get("description") or ""),
        "audience_kind": str(row.get("audience_kind") or ""),
        "audience_target": str(row.get("audience_target") or ""),
        "state": str(row.get("state") or ""),
        "published_at": row.get("published_at"),
    }


# -- Repository mandates (owner universe only) -------------------------------

def validate_mandate_fields(*, scope: str, exceptions: str = "") -> dict[str, str]:
    """Validates and normalizes repository mandate fields. Raises RefusDomaine(422)."""
    clean_scope = (scope or "").strip()
    clean_exc = (exceptions or "").strip()
    errors_list: list[dict[str, Any]] = []
    if not clean_scope:
        errors_list.append({"name": "scope", "problem": "scope is required"})
    elif len(clean_scope) > MANDATE_SCOPE_MAX:
        errors_list.append({
            "name": "scope",
            "problem": f"{MANDATE_SCOPE_MAX} characters at most (received: {len(clean_scope)})",
            "limit": MANDATE_SCOPE_MAX,
            "length": len(clean_scope),
        })
    if len(clean_exc) > MANDATE_EXCEPTIONS_MAX:
        errors_list.append({
            "name": "exceptions",
            "problem": f"{MANDATE_EXCEPTIONS_MAX} characters at most (received: {len(clean_exc)})",
            "limit": MANDATE_EXCEPTIONS_MAX,
            "length": len(clean_exc),
        })
    if errors_list:
        summary = "; ".join(f"{e['name']}: {e['problem']}" for e in errors_list)
        raise RefusDomaine(
            422,
            "champ_invalide",
            why=summary,
            what_to_do="Provide a non-empty scope and optional written exceptions within length limits.",
            fields=errors_list,
        )
    return {"scope": clean_scope, "exceptions": clean_exc}


def format_mandate_view(row: Optional[Mapping[str, Any]]) -> Optional[dict[str, Any]]:
    """Formats a repository mandate row for owner-universe API responses.

    Mandates belong strictly to the internal part of a repository sheet and
    are never included in externally shared thread sheets.
    """
    if row is None:
        return None
    revoked_at = row.get("revoked_at")
    return {
        "id": int(row["id"]),
        "scope": str(row.get("scope") or ""),
        "exceptions": str(row.get("exceptions") or ""),
        "granted_at": row.get("granted_at"),
        "granted_by": str(row.get("granted_by") or ""),
        "revoked_at": revoked_at,
        "revoked_by": row.get("revoked_by"),
        "active": revoked_at is None,
    }
