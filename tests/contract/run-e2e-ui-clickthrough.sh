#!/usr/bin/env bash
# Autonomous Playwright click-through runner for the full Agora web UI.
# Spins up ephemeral PostgreSQL 17 + MinIO containers on free local ports,
# builds and starts agora-server with AGORA_STATIC_DIR, seeds realistic data
# (admin, enrolled machine, 2 sessions, 2 projects, question thread, document,
# deck, uploaded PNG image), runs e2e_ui_clickthrough.mjs in headless Chrome,
# audits server.log for any 5xx or unexpected 4xx responses, and cleans up.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/../.." && pwd)"
SERVER_DIR="${REPO_ROOT}/server"
STATIC_DIR="${REPO_ROOT}/sentinel_agora/v2/static"

for cmd in go docker python3 node; do
    if ! command -v "${cmd}" >/dev/null 2>&1; then
        echo "error: ${cmd} not found in PATH" >&2
        exit 1
    fi
done

TMP_DIR="$(mktemp -d -t agora-e2e-ui-XXXXXX)"
PG_CONTAINER="agora-ui-pg-$$-${RANDOM}"
MINIO_CONTAINER="agora-ui-minio-$$-${RANDOM}"
SERVER_PID=""

cleanup() {
    local rc=$?
    if [[ -n "${SERVER_PID}" ]] && kill -0 "${SERVER_PID}" 2>/dev/null; then
        kill -TERM "${SERVER_PID}" 2>/dev/null || true
        for _ in $(seq 1 50); do
            if ! kill -0 "${SERVER_PID}" 2>/dev/null; then
                break
            fi
            sleep 0.1
        done
        if kill -0 "${SERVER_PID}" 2>/dev/null; then
            kill -KILL "${SERVER_PID}" 2>/dev/null || true
        fi
        wait "${SERVER_PID}" 2>/dev/null || true
    fi
    docker rm -f "${PG_CONTAINER}" >/dev/null 2>&1 || true
    docker rm -f "${MINIO_CONTAINER}" >/dev/null 2>&1 || true
    rm -rf "${TMP_DIR}"
    exit "${rc}"
}
trap cleanup EXIT INT TERM

free_port() {
    python3 -c '
import socket
s = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
s.bind(("127.0.0.1", 0))
print(s.getsockname()[1])
s.close()
'
}

PG_PORT="$(free_port)"
MINIO_PORT="$(free_port)"
HTTP_PORT="$(free_port)"

docker run -d --rm \
    --name "${PG_CONTAINER}" \
    -e POSTGRES_USER=agora \
    -e POSTGRES_PASSWORD=agora_ui_pass \
    -e POSTGRES_DB=agora_ui \
    -p "127.0.0.1:${PG_PORT}:5432" \
    postgres:17-alpine \
    -c fsync=off -c synchronous_commit=off -c full_page_writes=off >/dev/null

PG_READY=0
for _ in $(seq 1 60); do
    if docker exec "${PG_CONTAINER}" pg_isready -U agora -d agora_ui >/dev/null 2>&1; then
        PG_READY=1
        break
    fi
    sleep 0.25
done
if [[ "${PG_READY}" -ne 1 ]]; then
    echo "error: ephemeral PostgreSQL 17 container did not become ready" >&2
    docker logs "${PG_CONTAINER}" >&2 || true
    exit 1
fi

docker run -d --rm \
    --name "${MINIO_CONTAINER}" \
    -e MINIO_ROOT_USER=agoraadmin \
    -e MINIO_ROOT_PASSWORD=agorauisecret \
    -p "127.0.0.1:${MINIO_PORT}:9000" \
    quay.io/minio/minio:latest \
    server /data >/dev/null

MINIO_READY=0
for _ in $(seq 1 60); do
    if python3 -c "
import sys, urllib.request
try:
    with urllib.request.urlopen('http://127.0.0.1:${MINIO_PORT}/minio/health/live', timeout=1) as r:
        sys.exit(0 if r.status == 200 else 1)
except Exception:
    sys.exit(1)
"; then
        MINIO_READY=1
        break
    fi
    sleep 0.25
done
if [[ "${MINIO_READY}" -ne 1 ]]; then
    echo "error: ephemeral MinIO container did not become ready" >&2
    docker logs "${MINIO_CONTAINER}" >&2 || true
    exit 1
fi

SERVER_BIN="${TMP_DIR}/agora-server"
(
    cd "${SERVER_DIR}"
    go build -o "${SERVER_BIN}" ./cmd/agora-server
)

BASE_URL="http://127.0.0.1:${HTTP_PORT}"
DATABASE_URL="postgres://agora:agora_ui_pass@127.0.0.1:${PG_PORT}/agora_ui?sslmode=disable"
SERVER_LOG="${TMP_DIR}/server.log"

(
    export AGORA_DATABASE_URL="${DATABASE_URL}"
    export AGORA_LISTEN_ADDR="127.0.0.1:${HTTP_PORT}"
    export AGORA_PROFILE="solo"
    export AGORA_AUTO_MIGRATE="1"
    export AGORA_MODE="all"
    export AGORA_STATIC_DIR="${STATIC_DIR}"
    export AGORA_WORKER_FAST_INTERVAL="2s"
    export AGORA_S3_ENDPOINT="127.0.0.1:${MINIO_PORT}"
    export AGORA_S3_ACCESS_KEY="agoraadmin"
    export AGORA_S3_SECRET_KEY="agorauisecret"
    export AGORA_S3_BUCKET="agora-ui"
    export AGORA_S3_USE_SSL="0"
    exec "${SERVER_BIN}" --profile=solo --mode=all --auto-migrate
) >"${SERVER_LOG}" 2>&1 &
SERVER_PID=$!

READY=0
for _ in $(seq 1 100); do
    if ! kill -0 "${SERVER_PID}" 2>/dev/null; then
        echo "error: agora-server exited prematurely" >&2
        cat "${SERVER_LOG}" >&2
        exit 1
    fi
    if python3 -c "
import sys, urllib.request
try:
    with urllib.request.urlopen('${BASE_URL}/api/v3/health', timeout=1) as r:
        sys.exit(0 if r.status == 200 else 1)
except Exception:
    sys.exit(1)
"; then
        READY=1
        break
    fi
    sleep 0.15
done
if [[ "${READY}" -ne 1 ]]; then
    echo "error: agora-server did not become healthy" >&2
    cat "${SERVER_LOG}" >&2
    exit 1
fi

ADMIN_PASS="ui-clickthrough-pass-2026"

SEED_JSON="$(python3 - "${BASE_URL}" "${ADMIN_PASS}" <<'PY'
import base64
import json
import struct
import sys
import urllib.request
import zlib
from http.cookies import SimpleCookie

base = sys.argv[1]
admin_pass = sys.argv[2]

def call(method, path, body=None, headers=None, raw_bytes=None, content_type=None):
    hdrs = {"Accept": "application/json"}
    if raw_bytes is not None:
        data = raw_bytes
        hdrs["Content-Type"] = content_type or "application/octet-stream"
    elif body is not None:
        data = json.dumps(body).encode("utf-8")
        hdrs["Content-Type"] = "application/json"
    else:
        data = None
    if headers:
        hdrs.update(headers)
    req = urllib.request.Request(base + path, data=data, headers=hdrs, method=method)
    with urllib.request.urlopen(req, timeout=15) as resp:
        raw = resp.read().decode("utf-8")
        return resp.status, json.loads(raw) if raw else {}, resp.headers

def extract_cookie(hdrs):
    for val in hdrs.get_all("Set-Cookie") or []:
        c = SimpleCookie()
        c.load(val)
        for name in ("__Host-agora_interface", "agora_interface"):
            if name in c and c[name].value:
                return c[name].value
    return ""

def make_png_4x4():
    # Minimal valid 4x4 RGBA PNG image.
    width, height = 4, 4
    def chunk(tag, data):
        return struct.pack(">I", len(data)) + tag + data + struct.pack(">I", zlib.crc32(tag + data) & 0xFFFFFFFF)
    raw = b"".join(b"\x00" + b"\x20\x80\xff\xff" * width for _ in range(height))
    ihdr = struct.pack(">IIBBBBB", width, height, 8, 6, 0, 0, 0)
    return b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", ihdr) + chunk(b"IDAT", zlib.compress(raw)) + chunk(b"IEND", b"")

# 1. Setup admin account.
st, res, hdrs = call(
    "POST",
    "/api/v3/ui/setup",
    body={
        "login": "admin",
        "email": "admin@example.com",
        "display_name": "UI Admin",
        "organization_name": "Test Org",
        "personal_code": admin_pass,
    },
    headers={"X-Agora-Interface": "1"},
)
assert st == 201, f"setup failed: {st} {res}"
op_cookie = extract_cookie(hdrs)
assert op_cookie, "missing operator cookie"
op_hdrs = {"Cookie": f"agora_interface={op_cookie}", "X-Agora-Interface": "1"}

# 2. Enroll 1 machine.
st, enroll_res, _ = call("POST", "/api/v3/enroll", body={"machine": "workstation-1", "account": "admin"})
assert st in (200, 201), f"enroll failed: {st} {enroll_res}"
st, _, _ = call("POST", f"/api/v3/admin/enrollments/{enroll_res['user_code']}/approve", body={}, headers=op_hdrs)
assert st == 200, f"approve failed: {st}"
st, tok_res, _ = call("POST", "/api/v3/enroll/token", body={"device_code": enroll_res["device_code"]})
assert st == 200 and tok_res.get("token"), f"token failed: {st} {tok_res}"
machine_token = tok_res["token"]

def declare_session(agent_type, name, repo, role, session_key):
    st, r, _ = call(
        "POST",
        "/api/v3/sessions",
        body={
            "agent_type": agent_type,
            "adapter": agent_type,
            "name": name,
            "repo": repo,
            "role": role,
            "session_key": session_key,
        },
        headers={"X-Agora-Token": machine_token},
    )
    assert st in (200, 201), f"declare session failed: {st} {r}"
    sid = str(r["session_id"])
    handle = r["identity"]["handle"]
    return sid, handle

# 3. Declare 2 sessions.
s1_id, s1_handle = declare_session("gemini", "alpha-gemini", "alpha-core", "Lead Builder", "ui-seed-sess-1")
s2_id, s2_handle = declare_session("codex", "beta-codex", "beta-api", "Reviewer", "ui-seed-sess-2")

def sess_hdrs(sid):
    return {"X-Agora-Token": machine_token, "X-Agora-Session": sid}

# 4. Create 2 projects.
for pname, mission in [
    ("alpha-core", "Core orchestration engine"),
    ("beta-api", "Public HTTP API gateway"),
]:
    st, pr, _ = call(
        "POST",
        "/api/v3/projects",
        body={
            "display_name": pname,
            "remote": f"git@forge.local:org/{pname}.git",
            "path": f"/srv/repos/{pname}",
            "machine": "workstation-1",
        },
        headers=sess_hdrs(s1_id),
    )
    assert st in (200, 201), f"create project {pname} failed: {st} {pr}"
    pid = pr["id"]
    st, sr, _ = call(
        "PUT",
        f"/api/v3/projects/{pid}/sheet",
        body={
            "base_version": 0,
            "title": pname,
            "mission": mission,
            "purpose": mission,
            "what_to_ask": [pname],
            "responsibilities": mission,
        },
        headers=op_hdrs,
    )
    assert st == 200, f"update project sheet {pname} failed: {st} {sr}"

# 5. Open a thread with human + 2 sessions, post a question, deposit a document, create a deck, and upload a PNG image.
st, th, _ = call(
    "POST",
    "/api/v3/threads",
    body={
        "subject": "Release Readiness and Assets",
        "goal": "Validate UI rendering of questions, docs, decks, and PNG attachments",
        "participants": ["admin@agora", s2_handle],
    },
    headers=sess_hdrs(s1_id),
)
assert st in (200, 201), f"open thread failed: {st} {th}"
tid = th["id"]

question_text = "Should we enable canary rollout today?"
st, qres, _ = call(
    "POST",
    f"/api/v3/threads/{tid}/requests",
    body={
        "content": question_text,
        "to": ["admin@agora"],
        "options": [
            {"label": "Enable canary now"},
            {"label": "Wait until tomorrow"},
        ],
        "recommended": 1,
    },
    headers=sess_hdrs(s1_id),
)
assert st in (200, 201), f"ask question failed: {st} {qres}"

st, doc_res, _ = call(
    "POST",
    f"/api/v3/threads/{tid}/documents",
    body={
        "title": "Deployment Runbook",
        "content": "# Deployment Runbook\nAll pre-flight checks passed.",
        "kind": "document",
    },
    headers=sess_hdrs(s1_id),
)
assert st in (200, 201), f"deposit doc failed: {st} {doc_res}"

st, deck_res, _ = call(
    "POST",
    f"/api/v3/threads/{tid}/decks",
    body={"title": "Release Checklist Deck"},
    headers=sess_hdrs(s1_id),
)
assert st in (200, 201), f"create deck failed: {st} {deck_res}"
deck_obj = deck_res.get("deck", deck_res)
st, blk_res, _ = call(
    "POST",
    f"/api/v3/threads/{tid}/decks/{deck_obj['id']}/blocks",
    body={"kind": "text", "title": "Smoke Checks", "content": "All smoke tests green."},
    headers=sess_hdrs(s1_id),
)
assert st in (200, 201), f"create deck block failed: {st} {blk_res}"

png_bytes = make_png_4x4()
st, att_res, _ = call(
    "POST",
    f"/api/v3/threads/{tid}/attachments?name=preview.png",
    raw_bytes=png_bytes,
    content_type="image/png",
    headers=sess_hdrs(s1_id),
)
assert st in (200, 201), f"upload png failed: {st} {att_res}"

# Revoke operator bootstrap cookie so Playwright starts cleanly on the lock screen.
call("POST", "/api/v3/ui/logout", body={}, headers=op_hdrs)

print(json.dumps({
    "image_thread_id": tid,
    "image_attachment_id": att_res["attachment"]["id"],
    "question_text": question_text,
    "machine": "workstation-1",
}))
PY
)"

node "${SCRIPT_DIR}/e2e_ui_clickthrough.mjs" "${BASE_URL}" "${ADMIN_PASS}" "${SEED_JSON}"

# Audit server.log for any 5xx or unexpected 4xx responses.
python3 - "${SERVER_LOG}" <<'PY'
import json
import sys

server_log = sys.argv[1]
bad = []
boot_401 = 0
with open(server_log, "r", encoding="utf-8", errors="replace") as f:
    for line in f:
        line = line.strip()
        if not line.startswith("{"):
            continue
        try:
            rec = json.loads(line)
        except Exception:
            continue
        if rec.get("msg") != "http request":
            continue
        status = rec.get("status")
        method = rec.get("method", "")
        if not isinstance(status, int) or status < 400:
            continue
        if status >= 500:
            bad.append(rec)
            continue
        # The UI startup fires optimistic parallel GETs (/api/v3/ui/for-you and
        # /api/v3/ui/me/display) alongside /api/v3/ui/session before login,
        # producing exactly 2 expected 401 GET entries before authentication.
        if status == 401 and method == "GET" and boot_401 < 2:
            boot_401 += 1
            continue
        bad.append(rec)

if bad:
    print("FAIL: unexpected HTTP >= 400 entries in server.log:", file=sys.stderr)
    for rec in bad:
        print(" ", json.dumps(rec), file=sys.stderr)
    sys.exit(1)

print(f"OK: 0 5xx and 0 unexpected 4xx responses in server.log ({boot_401} expected pre-login boot 401s)")
PY
