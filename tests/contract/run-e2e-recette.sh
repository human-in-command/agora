#!/usr/bin/env bash
# Autonomous end-to-end functional acceptance runner for agora-server.
# Spins up ephemeral PostgreSQL 17 + MinIO containers, builds agora-server and
# the real Go connector binary, runs TestE2EFullRecette (API + Playwright
# /passerelle + live connector daemon + real worker wakeups), audits logs for
# unexpected 4xx/5xx errors, and cleans up all temporary resources.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/../.." && pwd)"
SERVER_DIR="${REPO_ROOT}/server"
CONNECTOR_DIR="${REPO_ROOT}/connector"
STATIC_DIR="${REPO_ROOT}/sentinel_agora/v2/static"

for cmd in go docker python3 node; do
    if ! command -v "${cmd}" >/dev/null 2>&1; then
        echo "error: ${cmd} not found in PATH" >&2
        exit 1
    fi
done

TMP_DIR="$(mktemp -d -t agora-e2e-recette-XXXXXX)"
PG_CONTAINER="agora-recette-pg-$$-${RANDOM}"
MINIO_CONTAINER="agora-recette-minio-$$-${RANDOM}"
SERVER_PID=""

cleanup() {
    local rc=$?
    if [[ -n "${SERVER_PID}" ]] && kill -0 "${SERVER_PID}" 2>/dev/null; then
        kill -TERM "${SERVER_PID}" 2>/dev/null || true
        for _ in $(seq 1 30); do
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
    -e POSTGRES_PASSWORD=agora_recette_pass \
    -e POSTGRES_DB=agora_recette \
    -p "127.0.0.1:${PG_PORT}:5432" \
    postgres:17-alpine \
    -c fsync=off -c synchronous_commit=off -c full_page_writes=off >/dev/null

PG_READY=0
for _ in $(seq 1 60); do
    if docker exec "${PG_CONTAINER}" pg_isready -U agora -d agora_recette >/dev/null 2>&1; then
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
    -e MINIO_ROOT_PASSWORD=agorarecettesecret \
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
CONNECTOR_BIN="${TMP_DIR}/agora"

(
    cd "${SERVER_DIR}"
    go build -o "${SERVER_BIN}" ./cmd/agora-server
)
(
    cd "${CONNECTOR_DIR}"
    go build -o "${CONNECTOR_BIN}" ./cmd/agora
)

BASE_URL="http://127.0.0.1:${HTTP_PORT}"
DATABASE_URL="postgres://agora:agora_recette_pass@127.0.0.1:${PG_PORT}/agora_recette?sslmode=disable"
SERVER_LOG="${TMP_DIR}/server.log"
CONNECTOR_LOG="${TMP_DIR}/connector.log"

(
    export AGORA_DATABASE_URL="${DATABASE_URL}"
    export AGORA_LISTEN_ADDR="127.0.0.1:${HTTP_PORT}"
    export AGORA_PROFILE="solo"
    export AGORA_AUTO_MIGRATE="1"
    export AGORA_MODE="all"
    export AGORA_STATIC_DIR="${STATIC_DIR}"
    export AGORA_WORKER_FAST_INTERVAL="1s"
    export AGORA_S3_ENDPOINT="127.0.0.1:${MINIO_PORT}"
    export AGORA_S3_ACCESS_KEY="agoraadmin"
    export AGORA_S3_SECRET_KEY="agorarecettesecret"
    export AGORA_S3_BUCKET="agora-recette"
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

ADMIN_PASS="recette-admin-pass-2026"

BOOTSTRAP_OUT="$(python3 - "${BASE_URL}" "${ADMIN_PASS}" <<'PY'
import json
import sys
import urllib.request
from http.cookies import SimpleCookie

base = sys.argv[1]
admin_pass = sys.argv[2]

def call(method, path, body=None, headers=None):
    data = json.dumps(body).encode("utf-8") if body is not None else None
    hdrs = {"Accept": "application/json"}
    if data is not None:
        hdrs["Content-Type"] = "application/json"
    if headers:
        hdrs.update(headers)
    req = urllib.request.Request(base + path, data=data, headers=hdrs, method=method)
    with urllib.request.urlopen(req, timeout=10) as resp:
        raw = resp.read().decode("utf-8")
        return resp.status, json.loads(raw) if raw else {}, resp.headers

st, setup_res, setup_hdrs = call(
    "POST",
    "/api/v3/ui/setup",
    body={
        "login": "admin",
        "email": "admin@example.com",
        "display_name": "Recette Admin",
        "organization_name": "Recette Org",
        "personal_code": admin_pass,
    },
    headers={"X-Agora-Interface": "1"},
)
if st != 201:
    raise SystemExit(f"setup failed: {st} {setup_res}")

def extract_cookie(hdrs):
    for val in hdrs.get_all("Set-Cookie") or []:
        c = SimpleCookie()
        c.load(val)
        for name in ("__Host-agora_interface", "agora_interface"):
            if name in c and c[name].value:
                return c[name].value
    return ""

op_cookie = extract_cookie(setup_hdrs)
if not op_cookie:
    raise SystemExit("setup did not return agora_interface cookie")

st, enroll_res, _ = call(
    "POST",
    "/api/v3/enroll",
    body={"machine": "recette-host", "account": "admin"},
)
if st not in (200, 201):
    raise SystemExit(f"enroll failed: {st} {enroll_res}")

st, approve_res, _ = call(
    "POST",
    f"/api/v3/admin/enrollments/{enroll_res['user_code']}/approve",
    body={},
    headers={
        "Cookie": f"agora_interface={op_cookie}",
        "X-Agora-Interface": "1",
    },
)
if st != 200:
    raise SystemExit(f"approve failed: {st} {approve_res}")

st, token_res, _ = call(
    "POST",
    "/api/v3/enroll/token",
    body={"device_code": enroll_res["device_code"]},
)
if st != 200 or not token_res.get("token"):
    raise SystemExit(f"enroll token failed: {st} {token_res}")

print(json.dumps({
    "token": token_res["token"],
    "operator_cookie": op_cookie,
    "machine": "recette-host",
    "admin_login": "admin",
}))
PY
)"

export AGORA_CONTRACT_URL="${BASE_URL}"
export AGORA_CONTRACT_TOKEN="$(python3 -c 'import json,sys; print(json.loads(sys.argv[1])["token"])' "${BOOTSTRAP_OUT}")"
export AGORA_CONTRACT_OPERATOR_COOKIE="$(python3 -c 'import json,sys; print(json.loads(sys.argv[1])["operator_cookie"])' "${BOOTSTRAP_OUT}")"
export AGORA_CONTRACT_MACHINE="$(python3 -c 'import json,sys; print(json.loads(sys.argv[1])["machine"])' "${BOOTSTRAP_OUT}")"
export AGORA_CONTRACT_ADMIN_LOGIN="$(python3 -c 'import json,sys; print(json.loads(sys.argv[1])["admin_login"])' "${BOOTSTRAP_OUT}")"
export AGORA_E2E_RECETTE="1"
export AGORA_E2E_ADMIN_PASS="${ADMIN_PASS}"
export AGORA_E2E_CONNECTOR_BIN="${CONNECTOR_BIN}"
export AGORA_E2E_CONNECTOR_LOG="${CONNECTOR_LOG}"

cd "${SCRIPT_DIR}"
GOWORK=off go test -v -race -count=1 -run TestE2EFullRecette ./...

# Audit server.log and connector.log for any unexpected 4xx/5xx responses.
python3 - "${SERVER_LOG}" "${CONNECTOR_LOG}" <<'PY'
import collections
import json
import re
import sys

server_log, connector_log = sys.argv[1], sys.argv[2]

# Exact counts of intentional negative security assertions in TestE2EFullRecette:
#   401 (1): revoked cookie after logout
#   403 (5): agent verdict, collector_only summary, agent publish, agent mandate, no-one-else
EXPECTED_STATUS_COUNTS = {
    401: 1,
    403: 5,
}

status_counts = collections.Counter()
unexpected_server = []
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
        if isinstance(status, int) and status >= 400:
            status_counts[status] += 1
            if status not in EXPECTED_STATUS_COUNTS:
                unexpected_server.append(rec)

for st, expected in EXPECTED_STATUS_COUNTS.items():
    if status_counts[st] != expected:
        unexpected_server.append({
            "error": f"status {st} count mismatch: got {status_counts[st]}, want {expected}"
        })

unexpected_connector = []
try:
    with open(connector_log, "r", encoding="utf-8", errors="replace") as f:
        for line in f:
            if re.search(r"\b(4\d\d|5\d\d)\b", line) and ("HTTP" in line or "status" in line.lower() or "erreur" in line.lower() or "error" in line.lower()):
                unexpected_connector.append(line.strip())
except FileNotFoundError:
    pass

if unexpected_server:
    print("FAIL: unexpected 4xx/5xx entries in server.log:", file=sys.stderr)
    for rec in unexpected_server:
        print(" ", json.dumps(rec), file=sys.stderr)
    sys.exit(1)

if unexpected_connector:
    print("FAIL: unexpected 4xx/5xx entries in connector.log:", file=sys.stderr)
    for line in unexpected_connector:
        print(" ", line, file=sys.stderr)
    sys.exit(1)

print("OK: 0 unexpected 4xx/5xx in server.log and connector.log (exact intentional 401/403 counts verified)")
PY
