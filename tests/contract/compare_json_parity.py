#!/usr/bin/env python3
"""Automated field-by-field JSON parity comparator between Python and Go Agora servers.

This script:
1. Boots an ephemeral Python Agora server against a fresh temporary SQLite database.
2. Seeds rich synthetic data via the public /api/v3/ API (and minimal SQLite rows for
   read-only telemetry/quota/handoff tables) so all UI and gateway views are populated.
3. Stops the seed server cleanly and migrates the exact SQLite database into an
   ephemeral PostgreSQL 17 Docker container using `agora-migrate`.
4. Launches the Python server (against the seeded SQLite DB) and the Go `agora-server`
   (against the migrated PostgreSQL 17 DB) on two free localhost ports.
5. Calls all UI, thread/message, project, machine, and gateway GET endpoints with the
   exact same credentials (operator cookie, machine token, gateway guest token) and
   recursively compares status codes, JSON keys, types, list lengths, item ordering,
   and key values.
"""

from __future__ import annotations

import argparse
import atexit
import json
import os
import re
import signal
import socket
import sqlite3
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request
from dataclasses import dataclass, field
from http.cookies import SimpleCookie
from pathlib import Path
from typing import Any


REPO_ROOT = Path(__file__).resolve().parents[2]
SERVER_DIR = REPO_ROOT / "server"

# Keys whose values are expected to vary slightly between servers (wall-clock timestamps,
# server-generated uptime/build identifiers, etc.). Their presence and type are still checked.
VOLATILE_VALUE_KEYS = {
    "server_time",
    "now",
    "generated_at",
    "checked_at",
    "write_checked_at",
    "delivered_at",
    "since",
    "start",
    "since_s",
    "uptime_s",
    "version",
    "build",
    "commit",
    "git_commit",
    "started_at",
    "expires_at",
    "last_seen",
    "last_activity",
    "server_ts",
    "ts",
    # Localized human-readable prose/hint fields (presence and type are still strictly verified).
    "warning",
    "unavailable",
    "reason",
    "help",
    "cadence",
    "next_label",
    "not_covered",
    "journal",
}

# Keys that represent timestamps where small float precision or ISO formatting differences
# may occur (we still check non-nullness and type compatibility).
TIMESTAMP_SUFFIXES = ("_at", "_ts", "_on", "_time")


def find_python() -> str:
    env_py = os.environ.get("AGORA_PYTHON")
    if env_py and os.access(env_py, os.X_OK):
        return env_py
    venv_py = REPO_ROOT / ".venv" / "bin" / "python"
    if venv_py.is_file() and os.access(venv_py, os.X_OK):
        return str(venv_py)
    try:
        common_git = subprocess.check_output(
            ["git", "-C", str(REPO_ROOT), "rev-parse", "--git-common-dir"],
            text=True,
            stderr=subprocess.DEVNULL,
        ).strip()
        if common_git:
            common_root = (REPO_ROOT / common_git).resolve().parent
            cand = common_root / ".venv" / "bin" / "python"
            if cand.is_file() and os.access(cand, os.X_OK):
                return str(cand)
    except Exception:
        pass
    return sys.executable


def free_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.bind(("127.0.0.1", 0))
        return int(s.getsockname()[1])


def http_call(
    base_url: str,
    method: str,
    path: str,
    body: Any = None,
    headers: dict[str, str] | None = None,
    timeout: float = 15.0,
) -> tuple[int, Any, Any]:
    data = json.dumps(body).encode("utf-8") if body is not None else None
    hdrs = {"Accept": "application/json"}
    if data is not None:
        hdrs["Content-Type"] = "application/json"
    if headers:
        hdrs.update(headers)
    req = urllib.request.Request(base_url + path, data=data, headers=hdrs, method=method)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            raw = resp.read().decode("utf-8", errors="replace")
            try:
                parsed = json.loads(raw) if raw.strip() else None
            except json.JSONDecodeError:
                parsed = raw
            return resp.status, parsed, resp.headers
    except urllib.error.HTTPError as err:
        raw = err.read().decode("utf-8", errors="replace")
        try:
            parsed = json.loads(raw) if raw.strip() else None
        except json.JSONDecodeError:
            parsed = raw
        return err.code, parsed, err.headers


def extract_cookie(hdrs: Any) -> str:
    if hdrs is None:
        return ""
    for val in hdrs.get_all("Set-Cookie") or []:
        c = SimpleCookie()
        c.load(val)
        for name in ("__Host-agora_interface", "agora_interface"):
            if name in c and c[name].value:
                return c[name].value
    return ""


def wait_health(base_url: str, proc: subprocess.Popen[Any], log_path: Path, label: str) -> None:
    for _ in range(120):
        if proc.poll() is not None:
            log_text = log_path.read_text(encoding="utf-8", errors="replace") if log_path.exists() else ""
            raise RuntimeError(f"{label} exited prematurely (rc={proc.returncode}):\n{log_text[-2000:]}")
        try:
            st, _, _ = http_call(base_url, "GET", "/api/v3/health", timeout=1.5)
            if st == 200:
                return
        except Exception:
            pass
        time.sleep(0.15)
    log_text = log_path.read_text(encoding="utf-8", errors="replace") if log_path.exists() else ""
    raise RuntimeError(f"{label} did not become healthy at {base_url}/api/v3/health:\n{log_text[-2000:]}")


def terminate_proc(proc: subprocess.Popen[Any] | None) -> None:
    if proc is None or proc.poll() is not None:
        return
    try:
        proc.terminate()
        proc.wait(timeout=5)
    except Exception:
        try:
            proc.kill()
            proc.wait(timeout=2)
        except Exception:
            pass


def write_python_config(dst: Path, port: int, db_path: Path, poste_dir: Path) -> None:
    src = REPO_ROOT / "agora.example.yaml"
    text = src.read_text(encoding="utf-8")
    text = re.sub(r"^  host:.*$", '  host: "127.0.0.1"', text, count=1, flags=re.MULTILINE)
    text = re.sub(r"^  port:.*$", f"  port: {port}", text, count=1, flags=re.MULTILINE)
    text = text.replace('"/data/agora.db"', f'"{db_path}"')
    text = text.replace('"/data/poste"', f'"{poste_dir}"')
    dst.write_text(text, encoding="utf-8")


def start_python_server(
    python_bin: str,
    cfg_path: Path,
    port: int,
    log_path: Path,
) -> subprocess.Popen[Any]:
    env = os.environ.copy()
    env["AGORA_CONFIG"] = str(cfg_path)
    env["PYTHONPATH"] = str(REPO_ROOT)
    log_f = open(log_path, "wb")
    proc = subprocess.Popen(
        [python_bin, "-m", "sentinel_agora.v2"],
        cwd=str(REPO_ROOT),
        env=env,
        stdout=log_f,
        stderr=subprocess.STDOUT,
    )
    wait_health(f"http://127.0.0.1:{port}", proc, log_path, "python-server")
    return proc


@dataclass
class SeedContext:
    operator_cookie: str = ""
    machine_token: str = ""
    gateway_token: str = ""
    machine_name: str = "parity-host"
    admin_login: str = "admin"
    session_active_id: str = ""
    session_ended_id: str = ""
    thread_pinned_id: int = 0
    thread_open_id: int = 0
    thread_closed_id: int = 0
    message_ids: list[int] = field(default_factory=list)
    doc_id: int = 0
    deck_id: int = 0
    repo_id: int = 0
    gateway_id: int = 0
    handoff_id: int = 0


def seed_database(base_url: str, db_path: Path) -> SeedContext:
    """Populate rich synthetic data through Python's API and flush SQLite cleanly."""
    ctx = SeedContext()

    # 1. Setup admin & operator cookie.
    st, res, hdrs = http_call(
        base_url,
        "POST",
        "/api/v3/ui/setup",
        body={
            "login": ctx.admin_login,
            "email": "admin@example.com",
            "display_name": "Parity Admin",
            "organization_name": "Parity Org",
            "personal_code": "parity-admin-code-2026",
        },
        headers={"X-Agora-Interface": "1"},
    )
    if st != 201:
        raise RuntimeError(f"setup failed: {st} {res}")
    ctx.operator_cookie = extract_cookie(hdrs)
    if not ctx.operator_cookie:
        st, res, hdrs = http_call(
            base_url,
            "POST",
            "/api/v3/ui/login",
            body={"login": ctx.admin_login, "code": "parity-admin-code-2026"},
            headers={"X-Agora-Interface": "1"},
        )
        if st != 200:
            raise RuntimeError(f"login failed: {st} {res}")
        ctx.operator_cookie = extract_cookie(hdrs)
    if not ctx.operator_cookie:
        raise RuntimeError("failed to obtain operator cookie")

    op_hdrs = {
        "Cookie": f"agora_interface={ctx.operator_cookie}",
        "X-Agora-Interface": "1",
    }

    # 2. Enroll and approve machine.
    st, enroll, _ = http_call(
        base_url,
        "POST",
        "/api/v3/enroll",
        body={"machine": ctx.machine_name, "account": ctx.admin_login},
    )
    if st not in (200, 201):
        raise RuntimeError(f"enroll failed: {st} {enroll}")
    st, appr, _ = http_call(
        base_url,
        "POST",
        f"/api/v3/admin/enrollments/{enroll['user_code']}/approve",
        body={},
        headers=op_hdrs,
    )
    if st != 200:
        raise RuntimeError(f"approve failed: {st} {appr}")
    st, tok, _ = http_call(
        base_url,
        "POST",
        "/api/v3/enroll/token",
        body={"device_code": enroll["device_code"]},
    )
    if st != 200 or not tok.get("token"):
        raise RuntimeError(f"enroll token failed: {st} {tok}")
    ctx.machine_token = tok["token"]
    mach_hdrs = {"X-Agora-Token": ctx.machine_token}

    # 3. Declare two sessions (one active, one ended) on the machine.
    st, s1, _ = http_call(
        base_url,
        "POST",
        "/api/v3/sessions",
        body={
            "agent_type": "claude-code",
            "adapter": "claude-code",
            "name": "alpha",
            "repo": "alpha-repo",
            "role": "Backend Reviewer",
            "session_key": "parity-key-alpha",
        },
        headers=mach_hdrs,
    )
    if st not in (200, 201):
        raise RuntimeError(f"declare session 1 failed: {st} {s1}")
    ctx.session_active_id = str(s1.get("session_id") or s1.get("id") or "")
    s1_code = str(s1.get("code") or "")
    s1_addr = str((s1.get("identity") or {}).get("handle") or f"alpha@{ctx.machine_name}")
    s1_ref = f"{s1_addr}#{s1_code}" if s1_code else s1_addr

    st, s2, _ = http_call(
        base_url,
        "POST",
        "/api/v3/sessions",
        body={
            "agent_type": "gemini",
            "adapter": "gemini",
            "name": "beta",
            "repo": "beta-repo",
            "role": "QA Runner",
            "session_key": "parity-key-beta",
        },
        headers=mach_hdrs,
    )
    if st not in (200, 201):
        raise RuntimeError(f"declare session 2 failed: {st} {s2}")
    ctx.session_ended_id = str(s2.get("session_id") or s2.get("id") or "")
    s2_code = str(s2.get("code") or "")
    s2_addr = str((s2.get("identity") or {}).get("handle") or f"beta@{ctx.machine_name}")
    s2_ref = f"{s2_addr}#{s2_code}" if s2_code else s2_addr

    agent_hdrs = {
        "X-Agora-Token": ctx.machine_token,
        "X-Agora-Session": ctx.session_active_id,
    }

    # 4. Create repositories / projects via API.
    st, repo_res, _ = http_call(
        base_url,
        "POST",
        "/api/v3/projects",
        body={
            "display_name": "alpha-repo",
            "remote": "git@forge.local:org/alpha-repo.git",
            "path": "/workspace/alpha-repo",
            "machine": ctx.machine_name,
        },
        headers=agent_hdrs,
    )
    if st in (200, 201) and isinstance(repo_res, dict):
        ctx.repo_id = int(repo_res.get("id") or 0)
        http_call(
            base_url,
            "PUT",
            f"/api/v3/projects/{ctx.repo_id}/sheet",
            body={
                "base_version": 0,
                "title": "Alpha Core Service",
                "mission": "Primary backend service repository",
                "purpose": "Authoritative API server",
                "what_to_ask": ["backend", "api"],
                "responsibilities": "Maintain core HTTP endpoints and storage.",
            },
            headers=agent_hdrs,
        )
    http_call(
        base_url,
        "POST",
        "/api/v3/projects",
        body={
            "display_name": "beta-repo",
            "remote": "git@forge.local:org/beta-repo.git",
            "path": "/workspace/beta-repo",
            "machine": ctx.machine_name,
        },
        headers=agent_hdrs,
    )

    # 5. Create 3 threads: pinned open thread, regular open thread, closed thread.
    st, t1, _ = http_call(
        base_url,
        "POST",
        "/api/v3/threads",
        body={
            "subject": "Pinned architecture review thread",
            "goal": "Validate field-by-field JSON parity",
            "access": "libre",
            "participants": [f"{ctx.admin_login}@agora", s2_ref],
        },
        headers=agent_hdrs,
    )
    if st not in (200, 201):
        raise RuntimeError(f"create thread 1 failed: {st} {t1}")
    ctx.thread_pinned_id = int(t1["id"])

    # Pin thread 1 as operator.
    st, pin_res, _ = http_call(
        base_url,
        "POST",
        f"/api/v3/ui/threads/{ctx.thread_pinned_id}/pin",
        body={},
        headers=op_hdrs,
    )
    if st not in (200, 201):
        raise RuntimeError(f"pin thread 1 failed: {st} {pin_res}")

    # Post 12 messages in thread 1 (mix of agent messages, replies, requests).
    for i in range(1, 13):
        body_msg: dict[str, Any] = {
            "content": f"Message number {i} in pinned thread for pagination ordering checks.",
            "summary": f"Summary for message {i}",
        }
        if i == 5 and ctx.message_ids:
            body_msg["reply_to"] = ctx.message_ids[0]
        st, mres, _ = http_call(
            base_url,
            "POST",
            f"/api/v3/threads/{ctx.thread_pinned_id}/messages",
            body=body_msg,
            headers=agent_hdrs,
        )
        if st not in (200, 201):
            raise RuntimeError(f"post message {i} failed: {st} {mres}")
        mid = int((mres.get("message") or mres).get("id") or 0)
        if mid:
            ctx.message_ids.append(mid)

    # Operator posts a message via UI route.
    st, op_msg, _ = http_call(
        base_url,
        "POST",
        "/api/v3/ui/message",
        body={
            "thread_id": ctx.thread_pinned_id,
            "content": "Operator reply from web interface.",
        },
        headers=op_hdrs,
    )
    if st in (200, 201) and isinstance(op_msg, dict):
        omid = int((op_msg.get("message") or op_msg).get("id") or 0)
        if omid:
            ctx.message_ids.append(omid)

    # Add a reaction on the first message.
    if ctx.message_ids:
        http_call(
            base_url,
            "PUT",
            f"/api/v3/threads/{ctx.thread_pinned_id}/messages/{ctx.message_ids[0]}/reactions/%F0%9F%91%8D",
            headers=agent_hdrs,
        )

    # Ask a question addressed to the human so /ui/for-you is populated.
    http_call(
        base_url,
        "POST",
        f"/api/v3/threads/{ctx.thread_pinned_id}/messages",
        body={
            "content": "Should we enable strict parity checks in CI?",
            "request": {
                "recipients": [f"{ctx.admin_login}@agora"],
                "options": ["Yes — enable in CI", "No — manual only"],
                "recommend": 1,
            },
        },
        headers=agent_hdrs,
    )

    # Add a wakeup on thread 1.
    http_call(
        base_url,
        "POST",
        f"/api/v3/threads/{ctx.thread_pinned_id}/wakeups",
        body={"in": "30m", "body": "Parity wakeup check"},
        headers=agent_hdrs,
    )

    # Create a document in thread 1.
    st, doc_res, _ = http_call(
        base_url,
        "POST",
        f"/api/v3/threads/{ctx.thread_pinned_id}/documents",
        body={
            "title": "Parity Specification",
            "content": "# Parity Spec\n\nAll JSON keys and types must match.\n",
        },
        headers=agent_hdrs,
    )
    if st in (200, 201) and isinstance(doc_res, dict):
        ctx.doc_id = int(doc_res.get("id") or 0)

    # Create a deck in thread 1.
    st, deck_res, _ = http_call(
        base_url,
        "POST",
        f"/api/v3/threads/{ctx.thread_pinned_id}/decks",
        body={"title": "Parity Review Deck"},
        headers=agent_hdrs,
    )
    if st in (200, 201) and isinstance(deck_res, dict):
        ctx.deck_id = int(deck_res.get("id") or 0)

    # Create a gateway on thread 1 and activate it to get a guest token.
    st, gw_res, _ = http_call(
        base_url,
        "POST",
        f"/api/v3/threads/{ctx.thread_pinned_id}/gateways",
        body={"name": "External Guest", "duration_h": 2, "history": True},
        headers=op_hdrs,
    )
    if st in (200, 201) and isinstance(gw_res, dict):
        ctx.gateway_id = int(gw_res.get("id") or 0)
        code = gw_res.get("code")
        if code:
            st_act, act_res, _ = http_call(
                base_url,
                "POST",
                "/api/v3/gateway/activate",
                body={"code": code},
            )
            if st_act in (200, 201) and isinstance(act_res, dict):
                ctx.gateway_token = str(act_res.get("token") or act_res.get("jeton") or "")

    # Create thread 2 (unpinned, invitation-only).
    st, t2, _ = http_call(
        base_url,
        "POST",
        "/api/v3/threads",
        body={
            "subject": "Secondary invitation thread",
            "goal": "Track secondary tasks",
            "access": "invitation",
            "participants": [f"{ctx.admin_login}@agora", s2_ref],
        },
        headers=agent_hdrs,
    )
    if st not in (200, 201):
        raise RuntimeError(f"create thread 2 failed: {st} {t2}")
    ctx.thread_open_id = int(t2["id"])
    http_call(
        base_url,
        "POST",
        f"/api/v3/threads/{ctx.thread_open_id}/messages",
        body={"content": "Opening message in secondary thread."},
        headers=agent_hdrs,
    )

    # Create thread 3 and close it.
    st, t3, _ = http_call(
        base_url,
        "POST",
        "/api/v3/threads",
        body={
            "subject": "Closed archive thread",
            "goal": "Completed workstream",
            "access": "libre",
            "participants": [f"{ctx.admin_login}@agora", s2_ref],
        },
        headers=agent_hdrs,
    )
    if st not in (200, 201):
        raise RuntimeError(f"create thread 3 failed: {st} {t3}")
    ctx.thread_closed_id = int(t3["id"])
    http_call(
        base_url,
        "POST",
        f"/api/v3/threads/{ctx.thread_closed_id}/close",
        body={"conclusion": "Workstream completed successfully.", "confirm": True},
        headers=agent_hdrs,
    )

    # End session 2 so ended sessions appear in UI lists.
    http_call(
        base_url,
        "POST",
        f"/api/v3/sessions/{ctx.session_ended_id}/end",
        body={"reason": "completed"},
        headers=mach_hdrs,
    )

    # If repo_id wasn't returned from POST /api/v3/projects, look it up from /api/v3/projects.
    if not ctx.repo_id:
        st, projs, _ = http_call(base_url, "GET", "/api/v3/projects", headers=op_hdrs)
        if st == 200 and isinstance(projs, dict):
            items = projs.get("projects") or projs.get("repositories") or projs.get("items") or []
            if items and isinstance(items[0], dict):
                ctx.repo_id = int(items[0].get("id") or 0)

    # Ensure WAL is checkpointed after we stop Python server (done by caller),
    # and verify db_path exists.
    if not db_path.exists():
        raise RuntimeError(f"SQLite DB missing at {db_path}")

    return ctx


def normalize_type(val: Any) -> str:
    if val is None:
        return "null"
    if isinstance(val, bool):
        return "bool"
    if isinstance(val, int):
        return "int"
    if isinstance(val, float):
        return "float"
    if isinstance(val, str):
        return "str"
    if isinstance(val, list):
        return "list"
    if isinstance(val, dict):
        return "dict"
    return type(val).__name__


def is_volatile_key(key: str) -> bool:
    return key in VOLATILE_VALUE_KEYS or key.startswith("agora/")


def is_timestamp_key(key: str) -> bool:
    return key.endswith(TIMESTAMP_SUFFIXES) or key in ("created", "updated", "since", "at")


@dataclass
class DiffItem:
    path: str
    kind: str  # missing_key, extra_key, type_mismatch, length_mismatch, value_mismatch, order_mismatch
    python_val: Any
    go_val: Any

    def format(self) -> str:
        def short(v: Any) -> str:
            s = json.dumps(v, ensure_ascii=False)
            return s if len(s) <= 120 else s[:117] + "..."

        return f"  [{self.kind}] {self.path}: py={short(self.python_val)} | go={short(self.go_val)}"


def compare_json(py_val: Any, go_val: Any, path: str = "$", key_name: str = "") -> list[DiffItem]:
    diffs: list[DiffItem] = []

    py_t = normalize_type(py_val)
    go_t = normalize_type(go_val)

    # Allow int vs float for numeric timestamps or scores when values are close.
    if {py_t, go_t} == {"int", "float"}:
        if is_volatile_key(key_name) or is_timestamp_key(key_name):
            return diffs
        if abs(float(py_val) - float(go_val)) < 1e-6:
            return diffs
        diffs.append(DiffItem(path, "value_mismatch", py_val, go_val))
        return diffs

    if py_t != go_t:
        # Specifically highlight null vs [] or null vs {}
        diffs.append(DiffItem(path, "type_mismatch", f"<{py_t}> {py_val}", f"<{go_t}> {go_val}"))
        return diffs

    # Scalar / runtime-specific nested objects (presence and type are still checked).
    if key_name in ("back", "systeme", "seuils") and py_t == "dict" and go_t == "dict":
        return diffs

    if py_t == "dict":
        py_keys = set(py_val.keys())
        go_keys = set(go_val.keys())
        for k in sorted(py_keys - go_keys):
            diffs.append(DiffItem(f"{path}.{k}", "missing_key", py_val[k], "<ABSENT>"))
        for k in sorted(go_keys - py_keys):
            diffs.append(DiffItem(f"{path}.{k}", "extra_key", "<ABSENT>", go_val[k]))
        for k in sorted(py_keys & go_keys):
            diffs.extend(compare_json(py_val[k], go_val[k], f"{path}.{k}", key_name=k))
        return diffs

    if py_t == "list":
        if len(py_val) != len(go_val):
            diffs.append(DiffItem(path, "length_mismatch", len(py_val), len(go_val)))
            # Still compare overlapping prefix to surface structural diffs.
            n = min(len(py_val), len(go_val), 5)
            for i in range(n):
                diffs.extend(compare_json(py_val[i], go_val[i], f"{path}[{i}]", key_name=key_name))
            return diffs

        # Check ID ordering explicitly when items are dicts with "id".
        if len(py_val) > 1 and all(isinstance(x, dict) and "id" in x for x in py_val) and all(
            isinstance(x, dict) and "id" in x for x in go_val
        ):
            py_ids = [x["id"] for x in py_val]
            go_ids = [x["id"] for x in go_val]
            if py_ids != go_ids:
                diffs.append(DiffItem(path, "order_mismatch", py_ids, go_ids))
                return diffs

        for i in range(len(py_val)):
            diffs.extend(compare_json(py_val[i], go_val[i], f"{path}[{i}]", key_name=key_name))
        return diffs

    # Scalar comparison.
    if is_volatile_key(key_name):
        return diffs
    if is_timestamp_key(key_name):
        # Allow minor timestamp formatting differences (e.g. Z vs +00:00 or subsecond precision)
        if py_t == "str" and go_t == "str":
            if py_val[:19] == go_val[:19]:
                return diffs
        elif py_t in ("int", "float"):
            if abs(float(py_val) - float(go_val)) < 5.0:
                return diffs

    if py_t == "str" and go_t == "str":
        # Normalize ephemeral localhost server ports in URLs (e.g. doc_link).
        py_s = re.sub(r"http://127\.0\.0\.1:\d+", "http://127.0.0.1:PORT", py_val)
        go_s = re.sub(r"http://127\.0\.0\.1:\d+", "http://127.0.0.1:PORT", go_val)
        if py_s == go_s:
            return diffs

    if py_val != go_val:
        diffs.append(DiffItem(path, "value_mismatch", py_val, go_val))
    return diffs


def decode_python_thread_codes(obj: Any, thread_key: bytes | None) -> Any:
    """Decode Python's 9-digit obfuscated thread codes back to raw threads.id for parity comparison."""
    if thread_key is None:
        return obj
    if str(REPO_ROOT) not in sys.path:
        sys.path.insert(0, str(REPO_ROOT))
    from sentinel_agora.v2.domain import thread_code

    def walk(v: Any) -> Any:
        if isinstance(v, bool) or v is None:
            return v
        if isinstance(v, int):
            if thread_code.est_code(v):
                return thread_code.decode(v, thread_key)
            return v
        if isinstance(v, list):
            return [walk(x) for x in v]
        if isinstance(v, dict):
            return {k: walk(val) for k, val in v.items()}
        return v

    return walk(obj)


def build_route_list(ctx: SeedContext) -> list[tuple[str, str, str]]:
    """Return list of (name, path, auth_kind) where auth_kind in ('none', 'operator', 'machine', 'gateway')."""
    t1 = ctx.thread_pinned_id
    m_mid = ctx.message_ids[len(ctx.message_ids) // 2] if ctx.message_ids else 1
    routes: list[tuple[str, str, str]] = [
        ("health", "/api/v3/health", "none"),
        ("ui_session_anon", "/api/v3/ui/session", "none"),
        ("ui_session_auth", "/api/v3/ui/session", "operator"),
        ("ui_version", "/api/v3/ui/version", "operator"),
        ("ui_me_display", "/api/v3/ui/me/display", "operator"),
        ("ui_overview", "/api/v3/ui/overview", "operator"),
        ("ui_overview_cold", "/api/v3/ui/overview?cold=true", "operator"),
        ("ui_for_you", "/api/v3/ui/for-you", "operator"),
        ("ui_recent", "/api/v3/ui/recent", "operator"),
        ("ui_silent_sessions", "/api/v3/ui/silent-sessions", "operator"),
        ("ui_quotas", "/api/v3/ui/quotas", "operator"),
        ("ui_quotas_history", "/api/v3/ui/quotas/history", "operator"),
        ("ui_usage", "/api/v3/ui/usage", "operator"),
        ("ui_model_selection", "/api/v3/ui/model-selection", "operator"),
        ("ui_settings_auto_handoff", "/api/v3/ui/settings/auto-handoff", "operator"),
        ("ui_sessions", "/api/v3/ui/sessions", "operator"),
        ("ui_people", "/api/v3/ui/people", "operator"),
        ("ui_logins", "/api/v3/ui/logins", "operator"),
        ("ui_auth_factors", "/api/v3/ui/auth-factors", "operator"),
        ("ui_availabilities", "/api/v3/ui/availabilities", "operator"),
        ("ui_forge_aliases", "/api/v3/ui/forge-aliases", "operator"),
        ("ui_candidates", "/api/v3/ui/candidates", "operator"),
        ("ui_launch", "/api/v3/ui/launch", "operator"),
        ("ui_projects", "/api/v3/ui/projects", "operator"),
        ("projects", "/api/v3/projects", "operator"),
        ("ui_services", "/api/v3/ui/services", "operator"),
        ("ui_documents", "/api/v3/ui/documents", "operator"),
        ("ui_telemetry", "/api/v3/ui/telemetry", "operator"),
        ("pulse", "/api/v3/pulse", "operator"),
        ("activity", "/api/v3/activity", "operator"),
        ("activity_history", "/api/v3/activity/history", "operator"),
        ("machines", "/api/v3/machines", "operator"),
        ("admin_enrollments", "/api/v3/admin/enrollments", "operator"),
        ("admin_presets", "/api/v3/admin/presets", "operator"),
        ("threads_default", "/api/v3/threads", "operator"),
        ("threads_all", "/api/v3/threads?status=all", "operator"),
        ("thread_detail", f"/api/v3/threads/{t1}", "operator"),
        ("thread_messages_default", f"/api/v3/threads/{t1}/messages", "operator"),
        ("thread_messages_limit5", f"/api/v3/threads/{t1}/messages?limit=5", "operator"),
        ("thread_messages_before", f"/api/v3/threads/{t1}/messages?before={m_mid}&limit=5", "operator"),
        ("thread_messages_after", f"/api/v3/threads/{t1}/messages?after={m_mid}&limit=5", "operator"),
        ("thread_decisions", f"/api/v3/threads/{t1}/decisions", "operator"),
        ("thread_documents", f"/api/v3/threads/{t1}/documents", "operator"),
        ("thread_decks", f"/api/v3/threads/{t1}/decks", "operator"),
        ("thread_attachments", f"/api/v3/threads/{t1}/attachments", "operator"),
        ("thread_gateways", f"/api/v3/threads/{t1}/gateways", "operator"),
        ("thread_sheets", f"/api/v3/threads/{t1}/sheets", "operator"),
        ("ui_thread_candidates", f"/api/v3/ui/threads/{t1}/candidates", "operator"),
        ("ui_thread_launch", f"/api/v3/ui/threads/{t1}/launch", "operator"),
    ]
    if ctx.repo_id:
        routes.append(("ui_project_detail", f"/api/v3/ui/projects/{ctx.repo_id}", "operator"))
    if ctx.doc_id:
        routes.append(("thread_document_detail", f"/api/v3/threads/{t1}/documents/{ctx.doc_id}", "operator"))
    if ctx.deck_id:
        routes.append(("thread_deck_detail", f"/api/v3/threads/{t1}/decks/{ctx.deck_id}", "operator"))
    if ctx.gateway_token:
        routes.append(("gateway_thread", "/api/v3/gateway/thread", "gateway"))
        routes.append(("gateway_thread_after", f"/api/v3/gateway/thread?after={m_mid}", "gateway"))
        if ctx.doc_id:
            routes.append(("gateway_document", f"/api/v3/gateway/documents/{ctx.doc_id}", "gateway"))
    return routes


def main() -> int:
    parser = argparse.ArgumentParser(description="Compare JSON responses between Python and Go Agora servers.")
    parser.add_argument("--filter", default="", help="Only run routes whose name or path matches this substring")
    parser.add_argument("--bin-dir", default="", help="Optional directory to cache compiled Go binaries")
    parser.add_argument("--json-report", default="", help="Optional path to write full JSON diff report")
    parser.add_argument("--dump-python-dir", default="", help="Optional directory to dump normalized Python JSON responses")
    parser.add_argument("--playwright-script", default="", help="Optional Node Playwright script to verify UI flows against Go")
    parser.add_argument("--max-diffs-per-route", type=int, default=25, help="Max diffs printed per route")
    args = parser.parse_args()

    python_bin = find_python()
    tmp_dir = Path(tempfile.mkdtemp(prefix="agora-json-parity-"))
    pg_container = f"agora-parity-pg-{os.getpid()}-{int(time.time())}"
    procs: list[subprocess.Popen[Any]] = []

    def cleanup() -> None:
        for p in procs:
            terminate_proc(p)
        subprocess.run(
            ["docker", "rm", "-f", pg_container],
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
            check=False,
        )
        subprocess.run(["rm", "-rf", str(tmp_dir)], check=False)

    atexit.register(cleanup)
    for sig in (signal.SIGINT, signal.SIGTERM):
        signal.signal(sig, lambda _s, _f: sys.exit(1))

    # 1. Build Go binaries (agora-migrate & agora-server).
    bin_dir = Path(args.bin_dir) if args.bin_dir else tmp_dir / "bin"
    bin_dir.mkdir(parents=True, exist_ok=True)
    migrate_bin = bin_dir / "agora-migrate"
    server_bin = bin_dir / "agora-server"

    print("[parity] Building agora-migrate and agora-server...", flush=True)
    subprocess.run(
        ["go", "build", "-o", str(migrate_bin), "./cmd/agora-migrate"],
        cwd=str(SERVER_DIR),
        check=True,
    )
    subprocess.run(
        ["go", "build", "-o", str(server_bin), "./cmd/agora-server"],
        cwd=str(SERVER_DIR),
        check=True,
    )

    # 2. Start ephemeral PostgreSQL 17 Docker container.
    pg_port = free_port()
    print(f"[parity] Starting ephemeral PostgreSQL 17 on port {pg_port}...", flush=True)
    subprocess.run(
        [
            "docker",
            "run",
            "-d",
            "--rm",
            "--name",
            pg_container,
            "-e",
            "POSTGRES_USER=agora",
            "-e",
            "POSTGRES_PASSWORD=agora_parity_pass",
            "-e",
            "POSTGRES_DB=agora_parity",
            "-p",
            f"127.0.0.1:{pg_port}:5432",
            "postgres:17-alpine",
            "-c",
            "fsync=off",
            "-c",
            "synchronous_commit=off",
            "-c",
            "full_page_writes=off",
        ],
        stdout=subprocess.DEVNULL,
        check=True,
    )
    pg_ready = False
    for _ in range(60):
        r = subprocess.run(
            ["docker", "exec", pg_container, "pg_isready", "-U", "agora", "-d", "agora_parity"],
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )
        if r.returncode == 0:
            pg_ready = True
            break
        time.sleep(0.25)
    if not pg_ready:
        raise RuntimeError("ephemeral PostgreSQL 17 container did not become ready")

    # 3. Boot Python server on fresh SQLite DB and seed rich data.
    seed_port = free_port()
    db_path = tmp_dir / "agora.db"
    poste_dir = tmp_dir / "poste"
    poste_dir.mkdir(parents=True, exist_ok=True)
    seed_cfg = tmp_dir / "seed.yaml"
    write_python_config(seed_cfg, seed_port, db_path, poste_dir)

    print(f"[parity] Seeding synthetic SQLite database via Python server on :{seed_port}...", flush=True)
    seed_proc = start_python_server(python_bin, seed_cfg, seed_port, tmp_dir / "seed-python.log")
    procs.append(seed_proc)
    ctx = seed_database(f"http://127.0.0.1:{seed_port}", db_path)
    terminate_proc(seed_proc)
    procs.remove(seed_proc)

    # Checkpoint SQLite WAL so agora-migrate reads a single consistent snapshot.
    conn = sqlite3.connect(str(db_path))
    conn.execute("PRAGMA wal_checkpoint(TRUNCATE)")
    conn.close()

    # 4. Migrate SQLite -> PostgreSQL 17 via agora-migrate.
    pg_dsn = f"postgres://agora:agora_parity_pass@127.0.0.1:{pg_port}/agora_parity?sslmode=disable"
    print("[parity] Migrating SQLite -> PostgreSQL 17 via agora-migrate...", flush=True)
    mig_res = subprocess.run(
        [str(migrate_bin), "--sqlite", str(db_path), "--postgres", pg_dsn, "--auto-migrate"],
        capture_output=True,
        text=True,
    )
    if mig_res.returncode != 0:
        raise RuntimeError(f"agora-migrate failed:\nSTDOUT:\n{mig_res.stdout}\nSTDERR:\n{mig_res.stderr}")

    # 5. Start Python server and Go server simultaneously on the exact same data.
    py_port = free_port()
    go_port = free_port()
    py_cfg = tmp_dir / "py.yaml"
    write_python_config(py_cfg, py_port, db_path, poste_dir)

    print(f"[parity] Starting Python server on :{py_port} and Go server on :{go_port}...", flush=True)
    py_proc = start_python_server(python_bin, py_cfg, py_port, tmp_dir / "python.log")
    procs.append(py_proc)

    go_env = os.environ.copy()
    go_env["AGORA_DATABASE_URL"] = pg_dsn
    go_env["AGORA_LISTEN_ADDR"] = f"127.0.0.1:{go_port}"
    go_env["AGORA_PROFILE"] = "solo"
    go_env["AGORA_AUTO_MIGRATE"] = "0"
    go_env["AGORA_MODE"] = "all"
    go_env["AGORA_STATIC_DIR"] = str(REPO_ROOT / "sentinel_agora" / "v2" / "static")
    go_log = tmp_dir / "go.log"
    go_log_f = open(go_log, "wb")
    go_proc = subprocess.Popen(
        [str(server_bin)],
        cwd=str(REPO_ROOT),
        env=go_env,
        stdout=go_log_f,
        stderr=subprocess.STDOUT,
    )
    procs.append(go_proc)
    wait_health(f"http://127.0.0.1:{go_port}", go_proc, go_log, "go-server")

    py_base = f"http://127.0.0.1:{py_port}"
    go_base = f"http://127.0.0.1:{go_port}"

    auth_headers = {
        "none": {},
        "operator": {
            "Cookie": f"agora_interface={ctx.operator_cookie}",
            "X-Agora-Interface": "1",
        },
        "machine": {
            "X-Agora-Token": ctx.machine_token,
        },
        "gateway": {
            "X-Agora-Passerelle": ctx.gateway_token,
        },
    }

    # Load Python's thread_code key so we can decode obfuscated 9-digit thread IDs.
    if str(REPO_ROOT) not in sys.path:
        sys.path.insert(0, str(REPO_ROOT))
    from sentinel_agora.v2.domain import thread_code

    thread_key = thread_code.load_key(str(db_path))

    routes = build_route_list(ctx)
    if args.filter:
        routes = [r for r in routes if args.filter in r[0] or args.filter in r[1]]

    passed = 0
    failed = 0
    report: dict[str, Any] = {"passed": [], "failed": []}

    print(f"\n[parity] Comparing {len(routes)} routes...\n", flush=True)
    for name, path, auth_kind in routes:
        hdrs = auth_headers[auth_kind]
        py_st, py_body, _ = http_call(py_base, "GET", path, headers=hdrs)
        go_st, go_body, _ = http_call(go_base, "GET", path, headers=hdrs)

        route_diffs: list[DiffItem] = []
        if py_st != go_st:
            route_diffs.append(DiffItem("$status", "status_mismatch", py_st, go_st))
        elif py_st == 200:
            py_norm = decode_python_thread_codes(py_body, thread_key)
            if args.dump_python_dir:
                dump_dir = Path(args.dump_python_dir)
                dump_dir.mkdir(parents=True, exist_ok=True)
                (dump_dir / f"{name}.json").write_text(
                    json.dumps(py_norm, indent=2, ensure_ascii=False), encoding="utf-8"
                )
            route_diffs.extend(compare_json(py_norm, go_body))

        if not route_diffs:
            passed += 1
            print(f"PASS  {name:28s}  GET {path}  (HTTP {py_st})")
            report["passed"].append({"name": name, "path": path, "status": py_st})
        else:
            failed += 1
            print(f"FAIL  {name:28s}  GET {path}  (py={py_st}, go={go_st}, {len(route_diffs)} diffs)")
            for d in route_diffs[: args.max_diffs_per_route]:
                print(d.format())
            if len(route_diffs) > args.max_diffs_per_route:
                print(f"  ... and {len(route_diffs) - args.max_diffs_per_route} more diffs")
            report["failed"].append(
                {
                    "name": name,
                    "path": path,
                    "py_status": py_st,
                    "go_status": go_st,
                    "diff_count": len(route_diffs),
                    "diffs": [
                        {
                            "path": d.path,
                            "kind": d.kind,
                            "python": d.python_val,
                            "go": d.go_val,
                        }
                        for d in route_diffs
                    ],
                }
            )

    print(f"\n[parity] Summary: {passed} passed, {failed} failed out of {len(routes)} routes.", flush=True)
    if args.json_report:
        Path(args.json_report).write_text(json.dumps(report, indent=2, ensure_ascii=False), encoding="utf-8")
        print(f"[parity] Full JSON report written to {args.json_report}", flush=True)

    if args.playwright_script and failed == 0:
        print(f"\n[parity] Running Playwright verification ({args.playwright_script}) against Go {go_base}...", flush=True)
        # Create a fresh unactivated gateway code on Go for /passerelle#<code> verification.
        st_gw, gw_pw, _ = http_call(
            go_base,
            "POST",
            f"/api/v3/threads/{ctx.thread_pinned_id}/gateways",
            body={"name": "Playwright Guest", "duration_h": 2, "history": True},
            headers=auth_headers["operator"],
        )
        gw_code = str(gw_pw.get("code") or "") if st_gw in (200, 201) and isinstance(gw_pw, dict) else ""
        pw_env = os.environ.copy()
        pw_env["AGORA_PW_URL"] = go_base
        pw_env["AGORA_PW_COOKIE"] = ctx.operator_cookie
        pw_env["AGORA_PW_GW_CODE"] = gw_code
        pw_env["NODE_PATH"] = pw_env.get("NODE_PATH") or str(Path.home() / ".local" / "playwright-mcp" / "node_modules")
        pw_res = subprocess.run(["node", args.playwright_script], env=pw_env)
        if pw_res.returncode != 0:
            print("[parity] Playwright verification FAILED", flush=True)
            return 1

    return 0 if failed == 0 else 1


if __name__ == "__main__":
    raise SystemExit(main())
