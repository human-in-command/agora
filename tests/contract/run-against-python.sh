#!/usr/bin/env bash
# Autonomous runner for the black-box /api/v3/ contract harness against an
# ephemeral Python Agora server backed by a fresh temporary SQLite database.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/../.." && pwd)"

if [[ -n "${AGORA_PYTHON:-}" ]]; then
    PYTHON="${AGORA_PYTHON}"
elif [[ -x "${REPO_ROOT}/.venv/bin/python" ]]; then
    PYTHON="${REPO_ROOT}/.venv/bin/python"
else
    COMMON_GIT_DIR="$(git -C "${REPO_ROOT}" rev-parse --git-common-dir 2>/dev/null || true)"
    COMMON_ROOT=""
    if [[ -n "${COMMON_GIT_DIR}" ]]; then
        COMMON_ROOT="$(cd "${REPO_ROOT}" && cd "${COMMON_GIT_DIR}/.." && pwd)"
    fi
    if [[ -n "${COMMON_ROOT}" && -x "${COMMON_ROOT}/.venv/bin/python" ]]; then
        PYTHON="${COMMON_ROOT}/.venv/bin/python"
    else
        PYTHON="$(command -v python3)"
    fi
fi

if ! command -v go >/dev/null 2>&1; then
    echo "error: go toolchain not found in PATH" >&2
    exit 1
fi

TMP_DIR="$(mktemp -d -t agora-contract-XXXXXX)"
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
    rm -rf "${TMP_DIR}"
    exit "${rc}"
}
trap cleanup EXIT INT TERM

PORT="$("${PYTHON}" -c '
import socket
s = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
s.bind(("127.0.0.1", 0))
print(s.getsockname()[1])
s.close()
')"

CFG_PATH="${TMP_DIR}/agora.yaml"
DB_PATH="${TMP_DIR}/agora.db"
POSTE_DIR="${TMP_DIR}/poste"
mkdir -p "${POSTE_DIR}"

"${PYTHON}" - "${REPO_ROOT}/agora.example.yaml" "${CFG_PATH}" "${PORT}" "${DB_PATH}" "${POSTE_DIR}" <<'PY'
import re
import sys
from pathlib import Path

src, dst, port, db_path, poste_dir = sys.argv[1:6]
text = Path(src).read_text(encoding="utf-8")
text = re.sub(r'^  host:.*$', '  host: "127.0.0.1"', text, count=1, flags=re.MULTILINE)
text = re.sub(r'^  port:.*$', f'  port: {port}', text, count=1, flags=re.MULTILINE)
text = text.replace('"/data/agora.db"', f'"{db_path}"')
text = text.replace('"/data/poste"', f'"{poste_dir}"')
Path(dst).write_text(text, encoding="utf-8")
PY

BASE_URL="http://127.0.0.1:${PORT}"

(
    cd "${REPO_ROOT}"
    export AGORA_CONFIG="${CFG_PATH}"
    export PYTHONPATH="${REPO_ROOT}"
    exec "${PYTHON}" -m sentinel_agora.v2
) >"${TMP_DIR}/server.log" 2>&1 &
SERVER_PID=$!

# Wait for /api/v3/health to answer 200.
READY=0
for _ in $(seq 1 100); do
    if ! kill -0 "${SERVER_PID}" 2>/dev/null; then
        echo "error: ephemeral Python server exited prematurely" >&2
        cat "${TMP_DIR}/server.log" >&2
        exit 1
    fi
    if "${PYTHON}" -c "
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
    sleep 0.2
done

if [[ "${READY}" -ne 1 ]]; then
    echo "error: server did not become healthy at ${BASE_URL}/api/v3/health" >&2
    cat "${TMP_DIR}/server.log" >&2
    exit 1
fi

# Bootstrap platform admin and a test machine token via the public /api/v3/ API.
BOOTSTRAP_OUT="$("${PYTHON}" - "${BASE_URL}" <<'PY'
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
    raise SystemExit("login did not return agora_interface cookie")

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
export AGORA_CONTRACT_TOKEN="$("${PYTHON}" -c 'import json,sys; print(json.loads(sys.argv[1])["token"])' "${BOOTSTRAP_OUT}")"
export AGORA_CONTRACT_OPERATOR_COOKIE="$("${PYTHON}" -c 'import json,sys; print(json.loads(sys.argv[1])["operator_cookie"])' "${BOOTSTRAP_OUT}")"
export AGORA_CONTRACT_MACHINE="$("${PYTHON}" -c 'import json,sys; print(json.loads(sys.argv[1])["machine"])' "${BOOTSTRAP_OUT}")"
export AGORA_CONTRACT_ADMIN_LOGIN="$("${PYTHON}" -c 'import json,sys; print(json.loads(sys.argv[1])["admin_login"])' "${BOOTSTRAP_OUT}")"

cd "${SCRIPT_DIR}"
go test -v -race ./... "$@"
