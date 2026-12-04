#!/usr/bin/env bash
# Autonomous runner for the black-box /api/v3/ contract harness against the
# Go agora-server in cluster profile backed by ephemeral PostgreSQL 17,
# Valkey 8, and MinIO Docker containers.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/../.." && pwd)"
SERVER_DIR="${REPO_ROOT}/server"

if ! command -v go >/dev/null 2>&1; then
    echo "error: go toolchain not found in PATH" >&2
    exit 1
fi
if ! command -v docker >/dev/null 2>&1; then
    echo "error: docker not found in PATH" >&2
    exit 1
fi
if ! command -v python3 >/dev/null 2>&1; then
    echo "error: python3 not found in PATH" >&2
    exit 1
fi

TMP_DIR="$(mktemp -d -t agora-go-cluster-contract-XXXXXX)"
PG_CONTAINER="agora-contract-cluster-pg-$$-${RANDOM}"
VALKEY_CONTAINER="agora-contract-cluster-valkey-$$-${RANDOM}"
MINIO_CONTAINER="agora-contract-cluster-minio-$$-${RANDOM}"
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
    docker rm -f "${VALKEY_CONTAINER}" >/dev/null 2>&1 || true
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
VALKEY_PORT="$(free_port)"
MINIO_PORT="$(free_port)"
HTTP_PORT="$(free_port)"

docker run -d --rm \
    --name "${PG_CONTAINER}" \
    -e POSTGRES_USER=agora \
    -e POSTGRES_PASSWORD=agora_contract_pass \
    -e POSTGRES_DB=agora_contract \
    -p "127.0.0.1:${PG_PORT}:5432" \
    postgres:17-alpine \
    -c fsync=off -c synchronous_commit=off -c full_page_writes=off >/dev/null

# Wait for PostgreSQL to accept connections.
PG_READY=0
for _ in $(seq 1 60); do
    if docker exec "${PG_CONTAINER}" pg_isready -U agora -d agora_contract >/dev/null 2>&1; then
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
    --name "${VALKEY_CONTAINER}" \
    -p "127.0.0.1:${VALKEY_PORT}:6379" \
    valkey/valkey:8-alpine >/dev/null

# Wait for Valkey to answer PING.
VALKEY_READY=0
for _ in $(seq 1 60); do
    if [[ "$(docker exec "${VALKEY_CONTAINER}" valkey-cli ping 2>/dev/null || true)" == "PONG" ]]; then
        VALKEY_READY=1
        break
    fi
    sleep 0.25
done
if [[ "${VALKEY_READY}" -ne 1 ]]; then
    echo "error: ephemeral Valkey 8 container did not become ready" >&2
    docker logs "${VALKEY_CONTAINER}" >&2 || true
    exit 1
fi

docker run -d --rm \
    --name "${MINIO_CONTAINER}" \
    -e MINIO_ROOT_USER=agoraadmin \
    -e MINIO_ROOT_PASSWORD=agoracontractsecret \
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

# Build agora-server binary.
SERVER_BIN="${TMP_DIR}/agora-server"
(
    cd "${SERVER_DIR}"
    go build -o "${SERVER_BIN}" ./cmd/agora-server
)

BASE_URL="http://127.0.0.1:${HTTP_PORT}"
DATABASE_URL="postgres://agora:agora_contract_pass@127.0.0.1:${PG_PORT}/agora_contract?sslmode=disable"

(
    export AGORA_DATABASE_URL="${DATABASE_URL}"
    export AGORA_LISTEN_ADDR="127.0.0.1:${HTTP_PORT}"
    export AGORA_MODE="all"
    export AGORA_S3_ENDPOINT="127.0.0.1:${MINIO_PORT}"
    export AGORA_S3_ACCESS_KEY="agoraadmin"
    export AGORA_S3_SECRET_KEY="agoracontractsecret"
    export AGORA_S3_BUCKET="agora-contract"
    export AGORA_S3_USE_SSL="0"
    exec "${SERVER_BIN}" \
        --profile=cluster \
        --valkey-addr="127.0.0.1:${VALKEY_PORT}" \
        --auto-migrate
) >"${TMP_DIR}/server.log" 2>&1 &
SERVER_PID=$!

# Wait for /api/v3/health to answer 200.
READY=0
for _ in $(seq 1 100); do
    if ! kill -0 "${SERVER_PID}" 2>/dev/null; then
        echo "error: agora-server exited prematurely" >&2
        cat "${TMP_DIR}/server.log" >&2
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
    echo "error: agora-server did not become healthy at ${BASE_URL}/api/v3/health" >&2
    cat "${TMP_DIR}/server.log" >&2
    exit 1
fi

# Bootstrap platform admin and enroll a test machine via the public /api/v3/ API.
BOOTSTRAP_OUT="$(python3 - "${BASE_URL}" <<'PY'
import json
import sys
import urllib.request
from http.cookies import SimpleCookie

base = sys.argv[1]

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
        "display_name": "Contract Admin",
        "organization_name": "Contract Org",
        "personal_code": "contract-admin-pass-2026",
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
    st, login_res, login_hdrs = call(
        "POST",
        "/api/v3/ui/login",
        body={"login": "admin", "code": "contract-admin-pass-2026"},
        headers={"X-Agora-Interface": "1"},
    )
    if st != 200:
        raise SystemExit(f"login after setup failed: {st} {login_res}")
    op_cookie = extract_cookie(login_hdrs)
if not op_cookie:
    raise SystemExit("setup/login did not return agora_interface cookie")

st, enroll_res, _ = call(
    "POST",
    "/api/v3/enroll",
    body={"machine": "contract-host", "account": "admin"},
)
if st not in (200, 201):
    raise SystemExit(f"enroll failed: {st} {enroll_res}")

user_code = enroll_res["user_code"]
device_code = enroll_res["device_code"]

st, approve_res, _ = call(
    "POST",
    f"/api/v3/admin/enrollments/{user_code}/approve",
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
    body={"device_code": device_code},
)
if st != 200 or not token_res.get("token"):
    raise SystemExit(f"enroll token failed: {st} {token_res}")

print(json.dumps({
    "token": token_res["token"],
    "operator_cookie": op_cookie,
    "machine": "contract-host",
    "admin_login": "admin",
}))
PY
)"

export AGORA_CONTRACT_URL="${BASE_URL}"
export AGORA_CONTRACT_TOKEN="$(python3 -c 'import json,sys; print(json.loads(sys.argv[1])["token"])' "${BOOTSTRAP_OUT}")"
export AGORA_CONTRACT_OPERATOR_COOKIE="$(python3 -c 'import json,sys; print(json.loads(sys.argv[1])["operator_cookie"])' "${BOOTSTRAP_OUT}")"
export AGORA_CONTRACT_MACHINE="$(python3 -c 'import json,sys; print(json.loads(sys.argv[1])["machine"])' "${BOOTSTRAP_OUT}")"
export AGORA_CONTRACT_ADMIN_LOGIN="$(python3 -c 'import json,sys; print(json.loads(sys.argv[1])["admin_login"])' "${BOOTSTRAP_OUT}")"

cd "${SCRIPT_DIR}"
GOWORK=off go test -v -race ./... "$@"
