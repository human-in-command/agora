#!/usr/bin/env bash
# Autonomous 90-second mixed-load soak test for agora-server.
# Spins up ephemeral PostgreSQL 17 + MinIO containers on free local ports,
# builds agora-server and agora-loadtest, runs 90 seconds of mixed load:
#   - agora-loadtest waves (10 machines x 3 sessions = 30 sessions, continuous
#     messages + connector/actions long-polls)
#   - 3 continuous connector/wait long-pollers
#   - 3 continuous SSE /api/v3/ui/events clients
#   - worker fast loop ticking every 2s
# Samples /metrics before, during, and after the run, asserts 0.00% HTTP error
# rate and clean graceful shutdown (SIGTERM -> exit 0 in < 5s with no shutdown
# timeout errors), and cleans up all temporary resources.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/../.." && pwd)"
SERVER_DIR="${REPO_ROOT}/server"
SOAK_SECONDS="${AGORA_SOAK_SECONDS:-90}"

for cmd in go docker python3; do
    if ! command -v "${cmd}" >/dev/null 2>&1; then
        echo "error: ${cmd} not found in PATH" >&2
        exit 1
    fi
done

TMP_DIR="$(mktemp -d -t agora-soak-XXXXXX)"
PG_CONTAINER="agora-soak-pg-$$-${RANDOM}"
MINIO_CONTAINER="agora-soak-minio-$$-${RANDOM}"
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
    -e POSTGRES_PASSWORD=agora_soak_pass \
    -e POSTGRES_DB=agora_soak \
    -p "127.0.0.1:${PG_PORT}:5432" \
    postgres:17-alpine \
    -c fsync=off -c synchronous_commit=off -c full_page_writes=off >/dev/null

PG_READY=0
for _ in $(seq 1 60); do
    if docker exec "${PG_CONTAINER}" pg_isready -U agora -d agora_soak >/dev/null 2>&1; then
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
    -e MINIO_ROOT_PASSWORD=agorasoaksecret \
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
LOADTEST_BIN="${TMP_DIR}/agora-loadtest"
(
    cd "${SERVER_DIR}"
    go build -o "${SERVER_BIN}" ./cmd/agora-server
    go build -o "${LOADTEST_BIN}" ./cmd/agora-loadtest
)

BASE_URL="http://127.0.0.1:${HTTP_PORT}"
DATABASE_URL="postgres://agora:agora_soak_pass@127.0.0.1:${PG_PORT}/agora_soak?sslmode=disable"
SERVER_LOG="${TMP_DIR}/server.log"

(
    export AGORA_DATABASE_URL="${DATABASE_URL}"
    export AGORA_LISTEN_ADDR="127.0.0.1:${HTTP_PORT}"
    export AGORA_PROFILE="solo"
    export AGORA_AUTO_MIGRATE="1"
    export AGORA_MODE="all"
    export AGORA_WORKER_FAST_INTERVAL="2s"
    export AGORA_S3_ENDPOINT="127.0.0.1:${MINIO_PORT}"
    export AGORA_S3_ACCESS_KEY="agoraadmin"
    export AGORA_S3_SECRET_KEY="agorasoaksecret"
    export AGORA_S3_BUCKET="agora-soak"
    export AGORA_S3_USE_SSL="0"
    exec "${SERVER_BIN}" --profile=solo --mode=all --auto-migrate --worker-fast-interval=2s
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

ADMIN_PASS="soak-admin-pass-2026"

python3 - "${BASE_URL}" "${ADMIN_PASS}" "${LOADTEST_BIN}" "${SOAK_SECONDS}" "${SERVER_PID}" "${SERVER_LOG}" <<'PY'
import json
import os
import re
import signal
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.request
from http.cookies import SimpleCookie

base_url = sys.argv[1]
admin_pass = sys.argv[2]
loadtest_bin = sys.argv[3]
soak_seconds = int(sys.argv[4])
server_pid = int(sys.argv[5])
server_log = sys.argv[6]

def http_json(method, path, body=None, headers=None, timeout=15):
    hdrs = {"Accept": "application/json"}
    data = None
    if body is not None:
        data = json.dumps(body).encode("utf-8")
        hdrs["Content-Type"] = "application/json"
    if headers:
        hdrs.update(headers)
    req = urllib.request.Request(base_url + path, data=data, headers=hdrs, method=method)
    with urllib.request.urlopen(req, timeout=timeout) as resp:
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

def scrape_metrics():
    with urllib.request.urlopen(base_url + "/metrics", timeout=5) as resp:
        text = resp.read().decode("utf-8", errors="replace")
    acquired = 0
    idle = 0
    total = 0
    req_by_class = {}
    for line in text.splitlines():
        if line.startswith("agora_db_pool_acquired_conns "):
            acquired = int(float(line.split()[1]))
        elif line.startswith("agora_db_pool_idle_conns "):
            idle = int(float(line.split()[1]))
        elif line.startswith("agora_db_pool_total_conns "):
            total = int(float(line.split()[1]))
        elif line.startswith("agora_http_requests_total{"):
            m = re.search(r'status_class="([^"]+)"\}\s+(\d+)', line)
            if m:
                cls = m.group(1)
                req_by_class[cls] = req_by_class.get(cls, 0) + int(m.group(2))
    return {
        "acquired_conns": acquired,
        "idle_conns": idle,
        "total_conns": total,
        "requests_by_class": req_by_class,
    }

metrics_before = scrape_metrics()
print(f"[soak] metrics BEFORE: {json.dumps(metrics_before)}", flush=True)

# 1. Bootstrap operator + enroll 1 dedicated machine for connector/wait long-polls.
st, _, setup_hdrs = http_json(
    "POST",
    "/api/v3/ui/setup",
    body={
        "login": "admin",
        "email": "admin@example.com",
        "display_name": "Soak Admin",
        "organization_name": "Soak Org",
        "personal_code": admin_pass,
    },
    headers={"X-Agora-Interface": "1"},
)
assert st == 201, f"setup failed: {st}"
op_cookie = extract_cookie(setup_hdrs)
assert op_cookie, "missing operator cookie"
op_hdrs = {"Cookie": f"agora_interface={op_cookie}", "X-Agora-Interface": "1"}

st, enroll_res, _ = http_json("POST", "/api/v3/enroll", body={"machine": "soak-wait-host", "account": "admin"})
assert st in (200, 201)
st, _, _ = http_json("POST", f"/api/v3/admin/enrollments/{enroll_res['user_code']}/approve", body={}, headers=op_hdrs)
assert st == 200
st, tok_res, _ = http_json("POST", "/api/v3/enroll/token", body={"device_code": enroll_res["device_code"]})
assert st == 200 and tok_res.get("token")
wait_machine_token = tok_res["token"]

# Declare a session on the wait machine so connector/wait has active session context.
st, s_res, _ = http_json(
    "POST",
    "/api/v3/sessions",
    body={
        "agent_type": "gemini",
        "adapter": "gemini",
        "name": "soak-wait-agent",
        "repo": "agora",
        "role": "Soak Listener",
        "session_key": "soak-wait-key-1",
    },
    headers={"X-Agora-Token": wait_machine_token},
)
assert st in (200, 201)
wait_session_id = int(s_res["session_id"])

# Claim delivery on the wait session so POST /api/v3/connector/wait long-polls cleanly.
st, _, _ = http_json(
    "POST",
    f"/api/v3/connector/sessions/{wait_session_id}/delivery",
    body={"deliverer": "connector"},
    headers={"X-Agora-Token": wait_machine_token},
)
assert st == 200

# 2. Launch 3 continuous SSE clients + 3 continuous connector/wait long-pollers.
stop_bg = threading.Event()
shutting_down = threading.Event()
bg_errors = []
sse_events_received = [0, 0, 0]
wait_polls_completed = [0, 0, 0]

def sse_worker(idx):
    while not stop_bg.is_set():
        req = urllib.request.Request(
            base_url + "/api/v3/ui/events",
            headers={
                "Cookie": f"agora_interface={op_cookie}",
                "Accept": "text/event-stream",
            },
            method="GET",
        )
        try:
            with urllib.request.urlopen(req, timeout=soak_seconds + 20) as resp:
                if resp.status != 200:
                    if not shutting_down.is_set():
                        bg_errors.append(f"sse-{idx}: status {resp.status}")
                    return
                for raw_line in resp:
                    if raw_line.startswith(b"event:") or raw_line.startswith(b"data:"):
                        sse_events_received[idx] += 1
                    if stop_bg.is_set():
                        return
        except Exception as e:
            if not shutting_down.is_set() and not stop_bg.is_set():
                bg_errors.append(f"sse-{idx}: {e}")
                time.sleep(0.5)
            else:
                return

def wait_worker(idx):
    payload = json.dumps({
        "wait": 8,
        "sessions": [{"session_id": wait_session_id, "listening": True, "state": "alive_idle"}],
    }).encode("utf-8")
    while not stop_bg.is_set():
        req = urllib.request.Request(
            base_url + "/api/v3/connector/wait",
            data=payload,
            headers={
                "X-Agora-Token": wait_machine_token,
                "Content-Type": "application/json",
                "Accept": "application/json",
            },
            method="POST",
        )
        try:
            with urllib.request.urlopen(req, timeout=20) as resp:
                _ = resp.read()
                if resp.status == 200:
                    wait_polls_completed[idx] += 1
                elif not shutting_down.is_set():
                    bg_errors.append(f"wait-{idx}: status {resp.status}")
        except Exception as e:
            if not shutting_down.is_set() and not stop_bg.is_set():
                bg_errors.append(f"wait-{idx}: {e}")
                time.sleep(0.5)
            else:
                return

bg_threads = []
for i in range(3):
    t = threading.Thread(target=sse_worker, args=(i,), daemon=True)
    t.start()
    bg_threads.append(t)
for i in range(3):
    t = threading.Thread(target=wait_worker, args=(i,), daemon=True)
    t.start()
    bg_threads.append(t)

# 3. Periodically sample /metrics during the soak window.
metrics_samples = []
def metrics_sampler():
    while not stop_bg.is_set():
        time.sleep(15)
        if stop_bg.is_set() or shutting_down.is_set():
            break
        try:
            snap = scrape_metrics()
            metrics_samples.append(snap)
            print(f"[soak] metrics DURING: {json.dumps(snap)}", flush=True)
        except Exception as e:
            if not shutting_down.is_set():
                bg_errors.append(f"metrics-sampler: {e}")

sampler_thread = threading.Thread(target=metrics_sampler, daemon=True)
sampler_thread.start()

# 4. Run agora-loadtest waves continuously for soak_seconds.
start_ts = time.monotonic()
deadline = start_ts + soak_seconds
wave = 0
wave_reports = []
total_messages = 0
total_requests = 0
total_errors = 0
total_long_polls = 0
p50s, p95s, p99s = [], [], []

while time.monotonic() < deadline:
    wave += 1
    cmd = [
        loadtest_bin,
        f"--base-url={base_url}",
        "--machines=10",
        "--sessions-per-machine=3",
        "--messages=250",
        "--concurrency=12",
        "--poll-wait=5",
        "--admin-login=admin",
        f"--admin-code={admin_pass}",
        "--format=json",
    ]
    proc = subprocess.run(cmd, capture_output=True, text=True, timeout=60)
    if proc.returncode != 0:
        raise SystemExit(f"wave {wave} agora-loadtest failed (rc={proc.returncode}): {proc.stderr} {proc.stdout}")
    rep = json.loads(proc.stdout)
    wave_reports.append(rep)
    total_messages += rep.get("messages_sent", 0)
    total_requests += rep.get("total_requests", 0)
    total_errors += rep.get("errors", 0)
    total_long_polls += rep.get("long_polls_completed", 0)
    lat = rep.get("message_latency_ms", {})
    p50s.append(lat.get("p50_ms", 0.0))
    p95s.append(lat.get("p95_ms", 0.0))
    p99s.append(lat.get("p99_ms", 0.0))
    elapsed = time.monotonic() - start_ts
    print(
        f"[soak] wave {wave} ({elapsed:.1f}s/{soak_seconds}s): "
        f"msgs={rep.get('messages_sent')} reqs={rep.get('total_requests')} "
        f"errs={rep.get('errors')} p50={lat.get('p50_ms', 0):.1f}ms "
        f"p95={lat.get('p95_ms', 0):.1f}ms p99={lat.get('p99_ms', 0):.1f}ms",
        flush=True,
    )

metrics_after = scrape_metrics()
print(f"[soak] metrics AFTER: {json.dumps(metrics_after)}", flush=True)

# 5. Send SIGTERM while the 3 SSE clients and 3 connector/wait long-polls are STILL OPEN!
shutting_down.set()
sig_start = time.monotonic()
os.kill(server_pid, signal.SIGTERM)

exit_code = None
while time.monotonic() - sig_start < 12.0:
    try:
        pid, status = os.waitpid(server_pid, os.WNOHANG)
    except ChildProcessError:
        # Not a direct child of python3; poll kill(pid, 0) instead.
        try:
            os.kill(server_pid, 0)
            time.sleep(0.05)
            continue
        except ProcessLookupError:
            exit_code = 0
            break
    if pid == server_pid:
        exit_code = os.waitstatus_to_exitcode(status)
        break
    time.sleep(0.05)

shutdown_sec = time.monotonic() - sig_start
stop_bg.set()
print(f"[soak] SIGTERM shutdown completed in {shutdown_sec:.3f}s (exited={exit_code is not None})", flush=True)

# 6. Audit server.log for shutdown errors or 5xx responses.
shutdown_errors = []
http_5xx = []
with open(server_log, "r", encoding="utf-8", errors="replace") as f:
    for line in f:
        if "context deadline exceeded" in line and "shutdown" in line.lower():
            shutdown_errors.append(line.strip())
        line_s = line.strip()
        if line_s.startswith("{"):
            try:
                rec = json.loads(line_s)
            except Exception:
                continue
            if rec.get("msg") == "http request" and isinstance(rec.get("status"), int) and rec["status"] >= 500:
                http_5xx.append(rec)

err_rate = (total_errors / total_requests * 100.0) if total_requests else 0.0
summary = {
    "soak_duration_s": round(time.monotonic() - start_ts, 2),
    "waves": wave,
    "total_messages": total_messages,
    "total_requests": total_requests,
    "total_errors": total_errors,
    "error_rate_pct": round(err_rate, 4),
    "loadtest_long_polls": total_long_polls,
    "wait_long_polls": sum(wait_polls_completed),
    "sse_frames_received": sum(sse_events_received),
    "p50_ms_median": round(sorted(p50s)[len(p50s)//2], 2) if p50s else 0.0,
    "p95_ms_max": round(max(p95s), 2) if p95s else 0.0,
    "p99_ms_max": round(max(p99s), 2) if p99s else 0.0,
    "metrics_before": metrics_before,
    "metrics_after": metrics_after,
    "max_acquired_conns": max([metrics_before["acquired_conns"], metrics_after["acquired_conns"]] + [s["acquired_conns"] for s in metrics_samples]),
    "max_total_conns": max([metrics_before["total_conns"], metrics_after["total_conns"]] + [s["total_conns"] for s in metrics_samples]),
    "shutdown_seconds": round(shutdown_sec, 3),
    "shutdown_errors": shutdown_errors,
    "http_5xx_count": len(http_5xx),
    "bg_errors": bg_errors,
}
print(json.dumps(summary, indent=2), flush=True)

failures = []
if total_errors != 0:
    failures.append(f"loadtest had {total_errors} errors (rate={err_rate:.4f}%)")
if len(http_5xx) != 0:
    failures.append(f"server.log had {len(http_5xx)} 5xx responses")
if len(bg_errors) != 0:
    failures.append(f"background SSE/wait workers had {len(bg_errors)} errors: {bg_errors[:5]}")
if exit_code is None:
    failures.append("agora-server did not exit after SIGTERM")
if shutdown_sec >= 5.0:
    failures.append(f"graceful shutdown took {shutdown_sec:.3f}s (>= 5.0s)")
if shutdown_errors:
    failures.append(f"graceful shutdown logged timeout errors: {shutdown_errors}")

if failures:
    for msg in failures:
        print(f"FAIL: {msg}", file=sys.stderr)
    sys.exit(1)

print("OK: soak test passed with 0.00% error rate and clean graceful shutdown < 5s")
PY

wait "${SERVER_PID}" || {
    rc=$?
    echo "FAIL: agora-server exited with non-zero code ${rc} after SIGTERM" >&2
    tail -n 30 "${SERVER_LOG}" >&2
    exit 1
}
SERVER_PID=""
echo "OK: agora-server exit code 0 confirmed"
