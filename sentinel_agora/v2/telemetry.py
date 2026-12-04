"""Agora v2 server telemetry and silent front-end sensor.

Designed for operator agents, without a heavy stack (no Prometheus, Grafana or
Loki) and without a screen in the user interface:
- a bounded in-memory register for the admin snapshot (`GET /v2/ui/telemetrie`,
  reserved to `platform_admin`);
- a **rotating structured journal on disk** (`telemetrie.jsonl`, `10 MB × 5`
  files in `0600` next to `agora.db`), fed continuously by:
  1. `back_lent`: HTTP requests >= 250 ms (excluding connector/inbox long polls),
  2. `sql_lent`: SQLite queries >= 40 ms of execution or >= 100 ms of lock wait
     (`lecteur_pool` vs `write_lock`), with a sanitized SQL fingerprint,
  3. `asyncio_stall`: Python event-loop blocks >= 80 ms,
  4. `tache_fond`: slow passes of the sweeper / periodic tasks (>= 50 ms),
  5. `front`: UI freezes (`longtask`, loop drift), slow renders and slow calls
     reported silently by the browser,
  6. `pouls_serveur`: a summary every minute (req/min, SQLite contentions, max
     `asyncio` lag, RSS memory in MB, `agora.db-wal` size in MB, top routes).

Instant reading by agents: `tools/agora-telemetrie`."""

from __future__ import annotations

import asyncio
from collections import deque
from contextvars import ContextVar
from dataclasses import dataclass
import json
import logging
from logging.handlers import RotatingFileHandler
import math
import os
from pathlib import Path
import re
import time
from typing import Iterable, Optional

logger = logging.getLogger("agora.v2.telemetrie")

MAX_ROUTES = 120
MAX_SQL_FINGERPRINTS = 120
ROUTE_WINDOW = 200
MAX_SLOW_BACK = 80
MAX_SLOW_SQL = 80
MAX_CONTENTIONS_DB = 60
MAX_FRONT_EVENTS = 150
MAX_FRONT_BATCH = 40

SLOW_BACK_THRESHOLD_MS = 250.0
JOURNAL_THRESHOLD_MS = 500.0
DB_CONTENTION_THRESHOLD_MS = 50.0
SQL_EXEC_THRESHOLD_MS = 40.0
SQL_WAIT_THRESHOLD_MS = 100.0
ASYNCIO_STALL_THRESHOLD_MS = 80.0
BACKGROUND_TASK_THRESHOLD_MS = 50.0

ROTATION_SIZE_BYTES = 10 * 1024 * 1024  # 10 MiB per file
ROTATION_FILE_COUNT = 5                   # ~50 MiB max on disk

FRONT_KINDS = frozenset({
    "freeze_longtask",
    "freeze_boucle",
    "appel_lent",
    "rendu_lent",
    "delai_poll",
})

_RE_SEGMENT_ID = re.compile(r"^(?:\d+|[td]\d+)$")
_RE_CODE_ENROLL = re.compile(r"^[A-Z0-9]{4}(?:-[A-Z0-9]{4})?$", re.IGNORECASE)
_RE_SQL_SPACES = re.compile(r"\s+")
_RE_SQL_STRING = re.compile(r"'(?:''|[^'])*'")
_RE_SQL_NUMBER = re.compile(r"\b\d+(?:\.\d+)?\b")
_RE_SQL_IN_LIST = re.compile(r"\(\s*\?(?:\s*,\s*\?)+\s*\)")


@dataclass
class RequestTrace:
    """SQLite context and route of the current HTTP request."""
    methode: str = ""
    chemin: str = ""
    db_wait_ms: float = 0.0
    db_exec_ms: float = 0.0
    db_ops: int = 0
    db_write_wait_ms: float = 0.0
    db_write_ms: float = 0.0
    _derniere_attente_ms: float = 0.0


_CURRENT_TRACE: ContextVar[Optional[RequestTrace]] = ContextVar(
    "agora_trace_requete", default=None
)


def trace_current() -> Optional[RequestTrace]:
    return _CURRENT_TRACE.get()


def iso_utc() -> str:
    return time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())


def sql_fingerprint(sql: str) -> str:
    """Normalizes an SQL query without ever keeping a literal (pure)."""
    s = _RE_SQL_SPACES.sub(" ", (sql or "").strip())
    s = _RE_SQL_STRING.sub("?", s)
    s = _RE_SQL_NUMBER.sub("?", s)
    s = _RE_SQL_IN_LIST.sub("(?…)", s)
    return s[:160]


def normalize_path(chemin: str) -> str:
    """Reduces a raw path to a low-cardinality template (pure)."""
    raw = (chemin or "/").split("?", 1)[0].strip() or "/"
    if raw == "/api":
        raw = "/v2"
    elif raw.startswith("/api/") and not (raw + "/").startswith("/api/v3/"):
        raw = "/v2/" + raw[5:]
    if raw.startswith("/static/js/"):
        return "/static/js/{module}"
    if raw.startswith("/static/css/"):
        return "/static/css/{feuille}"
    if raw.startswith("/static/fonts/"):
        return "/static/fonts/{police}"
    if raw.startswith("/static/icons/"):
        return "/static/icons/{icone}"
    if raw.startswith("/static/vendor/"):
        return "/static/vendor/{fichier}"

    chunks = raw.split("/")
    out: list[str] = []
    prev = ""
    for seg in chunks:
        if not seg:
            out.append("")
            continue
        if _RE_SEGMENT_ID.match(seg):
            out.append("{id}")
        elif prev in ("enrollments", "machines") and seg not in ("approve", "deny", "revoke"):
            out.append("{cible}" if not _RE_CODE_ENROLL.match(seg) else "{code}")
        elif prev in ("passerelle", "gateway") and len(seg) >= 6:
            out.append("{code}")
        elif prev == "agora" and seg.startswith("0."):
            out.append("{version}")
        else:
            out.append(seg)
        prev = seg
    norm = "/".join(out)
    return norm if norm.startswith("/") else "/" + norm


_NEW_LONG_POLLS = {
    "/api/v3/connector/wait": "/v2/poste/attendre",
    "/api/v3/connector/actions": "/v2/poste/actions",
    "/api/v3/flux": "/v2/flux",
    "/api/v3/inbox": "/v2/inbox",
    "/api/v3/breadcrumbs": "/v2/ariane",
}


def is_long_wait(methode: str, normalized_path: str, query_string: str = "") -> bool:
    """Excludes all voluntary long polls (connectors and agents) from slowness
    statistics (pure)."""
    m = (methode or "GET").upper()
    # The new spellings follow the same rules as the old ones.
    normalized_path = _NEW_LONG_POLLS.get(normalized_path, normalized_path)
    if normalized_path == "/v2/poste/attendre" and m == "POST":
        return True
    if normalized_path == "/v2/poste/actions" and m == "GET":
        return True
    if m == "GET" and normalized_path in ("/v2/flux", "/v2/inbox", "/v2/ariane"):
        if normalized_path == "/v2/flux":
            return True
        if "wait" in (query_string or ""):
            return True
    if "wait_s=" in (query_string or "") or "timeout=" in (query_string or ""):
        return True
    return False


def server_timing_header(total_ms: float, trace: Optional[RequestTrace]) -> str:
    """Value of the `Server-Timing` HTTP header (pure)."""
    w = trace.db_wait_ms if trace is not None else 0.0
    x = trace.db_exec_ms if trace is not None else 0.0
    return f"total;dur={total_ms:.1f}, db_wait;dur={w:.1f}, db_exec;dur={x:.1f}"


def percentiles(value_list: Iterable[float]) -> dict:
    """Computes `p50_ms`, `p95_ms` and `max_ms` over a sample (pure)."""
    ordered = sorted(float(v) for v in value_list)
    if not ordered:
        return {"p50_ms": 0.0, "p95_ms": 0.0, "max_ms": 0.0}

    def _rank(p: float) -> float:
        idx = max(0, min(len(ordered) - 1, math.ceil(p * len(ordered)) - 1))
        return round(ordered[idx], 1)

    return {
        "p50_ms": _rank(0.50),
        "p95_ms": _rank(0.95),
        "max_ms": round(ordered[-1], 1),
    }


def validate_front_batch(raw: object) -> list[dict]:
    """Filters and bounds a batch of events sent by the front-end sensor
    (pure)."""
    if not isinstance(raw, list):
        return []
    out: list[dict] = []
    for item in raw[:MAX_FRONT_BATCH]:
        if not isinstance(item, dict):
            continue
        genre = str(item.get("genre") or "").strip()
        if genre not in FRONT_KINDS:
            continue
        try:
            duration = float(item.get("duree_ms") or 0.0)
        except (TypeError, ValueError):
            continue
        if not math.isfinite(duration) or duration < 0.0 or duration > 600_000.0:
            continue
        own = {
            "genre": genre,
            "duree_ms": round(duration, 1),
            "vue": str(item.get("vue") or "")[:64],
            "cible": str(item.get("cible") or "")[:120],
            "detail": str(item.get("detail") or "")[:160],
            "ts": str(item.get("ts") or "")[:40],
        }
        for key_opt in ("serveur_ms", "db_wait_ms", "reseau_ms"):
            val = item.get(key_opt)
            if isinstance(val, (int, float)) and math.isfinite(val) and 0.0 <= val <= 600_000.0:
                own[key_opt] = round(float(val), 1)
        if isinstance(item.get("status"), int):
            own["status"] = int(item["status"])
        out.append(own)
    return out


def process_rss_mb() -> float:
    """Resident memory (RSS) of the current Python process in MiB."""
    try:
        fields = Path("/proc/self/statm").read_text(encoding="ascii").split()
        pages_rss = int(fields[1])
        return round((pages_rss * os.sysconf("SC_PAGE_SIZE")) / (1024 * 1024), 1)
    except Exception:
        return 0.0


def wal_size_mb(path_db: Optional[Path]) -> float:
    """Current size of `<agora.db>-wal` in MiB (0 if absent)."""
    if path_db is None:
        return 0.0
    wal = Path(str(path_db) + "-wal")
    try:
        return round(wal.stat().st_size / (1024 * 1024), 2) if wal.is_file() else 0.0
    except OSError:
        return 0.0


class _RotatingHandler0600(RotatingFileHandler):
    """`RotatingFileHandler` guaranteeing mode `0600` on opening and after each
    rotation."""

    def _open(self):
        stream = super()._open()
        try:
            os.chmod(self.baseFilename, 0o600)
        except OSError:
            pass
        return stream

    def doRollover(self) -> None:
        super().doRollover()
        for i in range(1, self.backupCount + 1):
            p = f"{self.baseFilename}.{i}"
            if os.path.exists(p):
                try:
                    os.chmod(p, 0o600)
                except OSError:
                    pass


class _StatsRoute:
    __slots__ = (
        "methode", "chemin", "calls", "error_list", "durations",
        "db_waits", "db_execs", "max_ms", "db_wait_max_ms", "last_at",
    )

    def __init__(self, methode: str, chemin: str) -> None:
        self.methode = methode
        self.chemin = chemin
        self.calls = 0
        self.error_list = 0
        self.durations: deque[float] = deque(maxlen=ROUTE_WINDOW)
        self.db_waits: deque[float] = deque(maxlen=ROUTE_WINDOW)
        self.db_execs: deque[float] = deque(maxlen=ROUTE_WINDOW)
        self.max_ms = 0.0
        self.db_wait_max_ms = 0.0
        self.last_at = 0.0


class _StatsSql:
    __slots__ = ("sql", "writing", "calls", "durations", "max_ms", "wait_max_ms", "last_at")

    def __init__(self, sql: str, writing: bool) -> None:
        self.sql = sql
        self.writing = writing
        self.calls = 0
        self.durations: deque[float] = deque(maxlen=ROUTE_WINDOW)
        self.max_ms = 0.0
        self.wait_max_ms = 0.0
        self.last_at = 0.0


class TelemetryRegistry:
    """Bounded in-memory register + writing into the rotating journal
    `telemetrie.jsonl`."""

    def __init__(self) -> None:
        self._journal: Optional[logging.Logger] = None
        self._handler: Optional[RotatingFileHandler] = None
        self.journal_path: Optional[Path] = None
        self.path_db: Optional[Path] = None
        self.reset_all()

    def configure_journal(self, db_path_str: Optional[str],
                           explicit_journal_path: Optional[Path] = None) -> Optional[Path]:
        """Enables the rotating journal next to `agora.db` (ignored on
    `:memory:`)."""
        self.close_journal()
        if explicit_journal_path is not None:
            cible = Path(explicit_journal_path)
            self.path_db = None
        else:
            if not db_path_str or db_path_str == ":memory:" or db_path_str.startswith("file::memory:"):
                return None
            db_path = Path(db_path_str).expanduser()
            self.path_db = db_path
            cible = db_path.parent / "telemetrie.jsonl"

        try:
            cible.parent.mkdir(parents=True, exist_ok=True)
            lg = logging.getLogger(f"agora.v2.telemetrie.fichier.{id(self)}")
            lg.setLevel(logging.INFO)
            lg.propagate = False
            lg.handlers.clear()
            h = _RotatingHandler0600(
                str(cible),
                maxBytes=ROTATION_SIZE_BYTES,
                backupCount=ROTATION_FILE_COUNT,
                encoding="utf-8",
            )
            h.setFormatter(logging.Formatter("%(message)s"))
            lg.addHandler(h)
            self._journal = lg
            self._handler = h
            self.journal_path = cible
            self.write_event({
                "ts": iso_utc(),
                "ev": "demarrage_telemetrie",
                "pid": os.getpid(),
                "rss_mo": process_rss_mb(),
                "wal_mo": wal_size_mb(self.path_db),
            })
            return cible
        except OSError as e:
            logger.warning("impossible d'ouvrir le journal de telemetrie %s : %s", cible, e)
            return None

    def close_journal(self) -> None:
        if self._handler is not None and self._journal is not None:
            self._journal.removeHandler(self._handler)
            try:
                self._handler.close()
            except Exception:
                pass
        self._handler = None
        self._journal = None
        self.journal_path = None

    def write_event(self, payload: dict) -> None:
        if self._journal is None:
            return
        try:
            self._journal.info(json.dumps(payload, ensure_ascii=False, separators=(",", ":")))
        except Exception:
            pass

    def reset_all(self) -> None:
        self.started_mono = time.monotonic()
        self.total_requests = 0
        self.total_5xx_errors = 0
        self.total_long_waits = 0
        self.memory_304_total = 0
        self._memory_304_minute = 0
        self.total_slow_back = 0
        self.db_ops_total = 0
        self.db_contentions_total = 0
        self.db_wait_max_ms = 0.0
        self.asyncio_lag_max_ms = 0.0
        self.asyncio_stalls_total = 0
        self._routes: dict[tuple[str, str], _StatsRoute] = {}
        self._sqls: dict[str, _StatsSql] = {}
        self.slow_back: deque[dict] = deque(maxlen=MAX_SLOW_BACK)
        self.slow_sql: deque[dict] = deque(maxlen=MAX_SLOW_SQL)
        self.contentions_db: deque[dict] = deque(maxlen=MAX_CONTENTIONS_DB)
        self.front_events: deque[dict] = deque(maxlen=MAX_FRONT_EVENTS)
        self._front_counters: dict[tuple[str, str], dict] = {}
        # Sliding counters for the minute pulse
        self._minute_req = 0
        self._slow_minute = 0
        self._minute_contentions = 0
        self._minute_front_freezes = 0
        self._minute_lag_max_ms = 0.0
        self._minute_db_wait_max_ms = 0.0

    def record_db_contention(self, ms: float, writing: bool) -> None:
        if ms > self.db_wait_max_ms:
            self.db_wait_max_ms = round(ms, 1)
        if ms > self._minute_db_wait_max_ms:
            self._minute_db_wait_max_ms = round(ms, 1)
        if ms >= DB_CONTENTION_THRESHOLD_MS:
            self.db_contentions_total += 1
            self._minute_contentions += 1
            self.contentions_db.appendleft({
                "ts": iso_utc(),
                "genre": "write_lock" if writing else "lecteur_pool",
                "attente_ms": round(ms, 1),
            })

    def record_sql(self, raw_sql: str, wait_ms: float, exec_ms: float,
                  writing: bool, route_enabled: str = "") -> None:
        emp = sql_fingerprint(raw_sql)
        if not emp:
            return
        st = self._sqls.get(emp)
        if st is None:
            if len(self._sqls) >= MAX_SQL_FINGERPRINTS:
                old = min(self._sqls.items(), key=lambda kv: kv[1].last_at)[0]
                del self._sqls[old]
            st = _StatsSql(emp, writing)
            self._sqls[emp] = st
        st.calls += 1
        st.durations.append(exec_ms)
        if exec_ms > st.max_ms:
            st.max_ms = round(exec_ms, 1)
        if wait_ms > st.wait_max_ms:
            st.wait_max_ms = round(wait_ms, 1)
        st.last_at = time.monotonic()

        if exec_ms >= SQL_EXEC_THRESHOLD_MS or wait_ms >= SQL_WAIT_THRESHOLD_MS:
            entree = {
                "ts": iso_utc(),
                "ev": "sql_lent",
                "mode": "write" if writing else "read",
                "exec_ms": round(exec_ms, 1),
                "wait_ms": round(wait_ms, 1),
                "route": route_enabled,
                "sql": emp,
            }
            self.slow_sql.appendleft(entree)
            self.write_event(entree)

    def record_asyncio_lag(self, lag_ms: float) -> None:
        if lag_ms > self.asyncio_lag_max_ms:
            self.asyncio_lag_max_ms = round(lag_ms, 1)
        if lag_ms > self._minute_lag_max_ms:
            self._minute_lag_max_ms = round(lag_ms, 1)
        if lag_ms >= ASYNCIO_STALL_THRESHOLD_MS:
            self.asyncio_stalls_total += 1
            self.write_event({
                "ts": iso_utc(),
                "ev": "asyncio_stall",
                "lag_ms": round(lag_ms, 1),
                "rss_mo": process_rss_mb(),
            })

    def record_background_task(self, task: str, duration_ms: float, detail: str = "") -> None:
        if duration_ms >= BACKGROUND_TASK_THRESHOLD_MS:
            self.write_event({
                "ts": iso_utc(),
                "ev": "tache_fond",
                "tache": task[:64],
                "duree_ms": round(duration_ms, 1),
                "detail": detail[:120],
            })

    def emit_server_pulse(self) -> dict:
        """Writes the periodic one-minute summary into `telemetrie.jsonl`."""
        top_routes = []
        for st in self._routes.values():
            if st.chemin.startswith("/static/"):
                continue
            p = percentiles(st.durations)
            top_routes.append({
                "route": f"{st.methode} {st.chemin}",
                "n": st.calls,
                "p95_ms": p["p95_ms"],
                "max_ms": st.max_ms,
                "db_wait_max_ms": st.db_wait_max_ms,
            })
        top_routes.sort(key=lambda r: (r["p95_ms"], r["max_ms"]), reverse=True)

        summary_report = {
            "ts": iso_utc(),
            "ev": "pouls_serveur",
            "req_min": self._minute_req,
            # The 304s served without replaying the read (not counted in req_min).
            "memo_304_min": self._memory_304_minute,
            "lentes_min": self._slow_minute,
            "contentions_db_min": self._minute_contentions,
            "db_wait_max_ms": self._minute_db_wait_max_ms,
            "asyncio_lag_max_ms": self._minute_lag_max_ms,
            "front_freezes_min": self._minute_front_freezes,
            "rss_mo": process_rss_mb(),
            "wal_mo": wal_size_mb(self.path_db),
            "top_routes": top_routes[:5],
        }
        self._minute_req = 0
        self._memory_304_minute = 0
        self._slow_minute = 0
        self._minute_contentions = 0
        self._minute_front_freezes = 0
        self._minute_lag_max_ms = 0.0
        self._minute_db_wait_max_ms = 0.0
        self.write_event(summary_report)
        return summary_report

    def record_request(
        self,
        methode: str,
        path_raw: str,
        query_string: str,
        status: int,
        total_ms: float,
        trace: Optional[RequestTrace],
        ts_iso: Optional[str] = None,
    ) -> None:
        chemin = normalize_path(path_raw)
        if chemin in ("/v2/ui/telemetrie", "/v2/ui/telemetrie/reinitialiser",
                      "/api/v3/ui/telemetry", "/api/v3/ui/telemetry/reset"):
            return
        if is_long_wait(methode, chemin, query_string):
            self.total_long_waits += 1
            return

        self.total_requests += 1
        self._minute_req += 1
        if status >= 500:
            self.total_5xx_errors += 1

        db_w = trace.db_wait_ms if trace is not None else 0.0
        db_x = trace.db_exec_ms if trace is not None else 0.0
        db_ops = trace.db_ops if trace is not None else 0
        self.db_ops_total += db_ops
        if db_w > self.db_wait_max_ms:
            self.db_wait_max_ms = round(db_w, 1)
        if db_w > self._minute_db_wait_max_ms:
            self._minute_db_wait_max_ms = round(db_w, 1)

        key_value = (methode.upper(), chemin)
        st = self._routes.get(key_value)
        if st is None:
            if len(self._routes) >= MAX_ROUTES:
                oldest = min(self._routes.items(), key=lambda kv: kv[1].last_at)[0]
                del self._routes[oldest]
            st = _StatsRoute(key_value[0], key_value[1])
            self._routes[key_value] = st

        st.calls += 1
        if status >= 500:
            st.error_list += 1
        st.durations.append(total_ms)
        st.db_waits.append(db_w)
        st.db_execs.append(db_x)
        if total_ms > st.max_ms:
            st.max_ms = round(total_ms, 1)
        if db_w > st.db_wait_max_ms:
            st.db_wait_max_ms = round(db_w, 1)
        st.last_at = time.monotonic()

        timestamp = ts_iso or iso_utc()
        if total_ms >= SLOW_BACK_THRESHOLD_MS and not chemin.startswith("/static/"):
            self.total_slow_back += 1
            self._slow_minute += 1
            entree = {
                "ts": timestamp,
                "ev": "back_lent",
                "methode": key_value[0],
                "chemin": chemin,
                "status": status,
                "total_ms": round(total_ms, 1),
                "db_wait_ms": round(db_w, 1),
                "db_exec_ms": round(db_x, 1),
                "app_ms": round(max(0.0, total_ms - db_w - db_x), 1),
                "db_ops": db_ops,
            }
            self.slow_back.appendleft(entree)
            self.write_event(entree)
        if total_ms >= JOURNAL_THRESHOLD_MS and not chemin.startswith("/static/"):
            logger.warning(
                "requete lente : %s %s -> %d en %.0f ms (db_wait=%.0f ms, db_exec=%.0f ms, ops=%d)",
                key_value[0], chemin, status, total_ms, db_w, db_x, db_ops,
            )

    def record_front(self, raw_events: object, received_at: Optional[str] = None) -> int:
        valid_ones = validate_front_batch(raw_events)
        timestamp = received_at or iso_utc()
        for ev in valid_ones:
            entree = dict(ev)
            if not entree.get("ts"):
                entree["ts"] = timestamp
            if entree["genre"] in ("freeze_longtask", "freeze_boucle"):
                self._minute_front_freezes += 1
            self.front_events.appendleft(entree)
            self.write_event({"ev": "front", **entree})
            key_value = (entree["genre"], entree["vue"] or "—")
            c = self._front_counters.get(key_value)
            if c is None and len(self._front_counters) < 80:
                c = {"genre": key_value[0], "vue": key_value[1], "count": 0, "max_ms": 0.0, "dernier_le": timestamp}
                self._front_counters[key_value] = c
            if c is not None:
                c["count"] += 1
                if entree["duree_ms"] > c["max_ms"]:
                    c["max_ms"] = entree["duree_ms"]
                c["dernier_le"] = entree["ts"]
        return len(valid_ones)

    def etat(self, now_iso: Optional[str] = None) -> dict:
        routes_out = []
        for st in self._routes.values():
            if st.chemin.startswith("/static/"):
                continue
            p_tot = percentiles(st.durations)
            p_exec = percentiles(st.db_execs)
            routes_out.append({
                "methode": st.methode,
                "chemin": st.chemin,
                "appels": st.calls,
                "erreurs": st.error_list,
                "p50_ms": p_tot["p50_ms"],
                "p95_ms": p_tot["p95_ms"],
                "max_ms": st.max_ms,
                "db_wait_max_ms": st.db_wait_max_ms,
                "db_exec_p95_ms": p_exec["p95_ms"],
            })
        routes_out.sort(key=lambda r: (r["p95_ms"], r["max_ms"], r["appels"]), reverse=True)

        sql_out = []
        for sq in self._sqls.values():
            p_sq = percentiles(sq.durations)
            sql_out.append({
                "mode": "write" if sq.writing else "read",
                "sql": sq.sql,
                "appels": sq.calls,
                "p50_ms": p_sq["p50_ms"],
                "p95_ms": p_sq["p95_ms"],
                "max_ms": sq.max_ms,
                "wait_max_ms": sq.wait_max_ms,
            })
        sql_out.sort(key=lambda s: (s["p95_ms"], s["max_ms"], s["appels"]), reverse=True)

        front_summary = sorted(
            self._front_counters.values(),
            key=lambda x: (x["max_ms"], x["count"]),
            reverse=True,
        )

        return {
            "server_time": now_iso or iso_utc(),
            "uptime_s": round(max(0.0, time.monotonic() - self.started_mono), 1),
            "journal": str(self.journal_path) if self.journal_path else None,
            "systeme": {
                "rss_mo": process_rss_mb(),
                "wal_mo": wal_size_mb(self.path_db),
                "asyncio_lag_max_ms": self.asyncio_lag_max_ms,
                "asyncio_stalls_total": self.asyncio_stalls_total,
            },
            "seuils": {
                "lent_back_ms": SLOW_BACK_THRESHOLD_MS,
                "journal_back_ms": JOURNAL_THRESHOLD_MS,
                "contention_db_ms": DB_CONTENTION_THRESHOLD_MS,
                "sql_exec_ms": SQL_EXEC_THRESHOLD_MS,
                "asyncio_stall_ms": ASYNCIO_STALL_THRESHOLD_MS,
            },
            "back": {
                "total_requetes": self.total_requests,
                "total_erreurs_5xx": self.total_5xx_errors,
                "total_attentes_longues": self.total_long_waits,
                "total_304_de_memoire": self.memory_304_total,
                "total_lentes": self.total_slow_back,
                "db_ops_total": self.db_ops_total,
                "db_contentions_total": self.db_contentions_total,
                "db_wait_max_ms": self.db_wait_max_ms,
                "routes": routes_out[:40],
                "sql_top": sql_out[:30],
                "lentes": list(self.slow_back)[:40],
                "lentes_sql": list(self.slow_sql)[:40],
                "contentions_db": list(self.contentions_db)[:30],
            },
            "front_serveur": {
                "total_evenements": sum(x["count"] for x in front_summary),
                "par_genre_vue": front_summary[:30],
                "recents": list(self.front_events)[:50],
            },
        }


CURRENT = TelemetryRegistry()


def record_memory_304() -> None:
    CURRENT.memory_304_total += 1
    CURRENT._memory_304_minute += 1


def record_db_wait(ms: float, writing: bool = False) -> None:
    tr = _CURRENT_TRACE.get()
    if tr is not None:
        tr.db_wait_ms += ms
        tr._derniere_attente_ms = ms
        if writing:
            tr.db_write_wait_ms += ms
    CURRENT.record_db_contention(ms, writing)


def record_db_exec(ms: float, writing: bool = False, sql: str = "") -> None:
    tr = _CURRENT_TRACE.get()
    wait_ms = 0.0
    route = ""
    if tr is not None:
        tr.db_exec_ms += ms
        tr.db_ops += 1
        wait_ms = tr._derniere_attente_ms
        tr._derniere_attente_ms = 0.0
        route = f"{tr.methode} {tr.chemin}" if tr.chemin else ""
        if writing:
            tr.db_write_ms += ms
    if sql:
        CURRENT.record_sql(sql, wait_ms, ms, writing, route)


async def server_probe_loop(registry: Optional[TelemetryRegistry] = None) -> None:
    """Light probe of the `asyncio` loop (0.5 s step) + emission of the
    `pouls_serveur` summary every minute into the rotating journal."""
    reg = registry if registry is not None else CURRENT
    step_size = 0.5
    expected = time.perf_counter() + step_size
    last_pulse = time.monotonic()
    while True:
        await asyncio.sleep(step_size)
        now_value = time.perf_counter()
        lag_ms = max(0.0, (now_value - expected) * 1000.0)
        expected = now_value + step_size
        reg.record_asyncio_lag(lag_ms)
        if time.monotonic() - last_pulse >= 60.0:
            last_pulse = time.monotonic()
            reg.emit_server_pulse()


class TelemetryMiddleware:
    """Pure ASGI middleware: sets `TraceRequete`, injects `Server-Timing` and
    feeds the memory register + rotating journal without buffering the body."""

    def __init__(self, app, registry: Optional[TelemetryRegistry] = None) -> None:
        self.app = app
        self.registry = registry if registry is not None else CURRENT

    async def __call__(self, scope, receive, send) -> None:
        if scope.get("type") != "http":
            await self.app(scope, receive, send)
            return

        methode = scope.get("method", "GET")
        path_raw = scope.get("path", "/")
        trace = RequestTrace(methode=methode.upper(), chemin=normalize_path(path_raw))
        token = _CURRENT_TRACE.set(trace)
        t0 = time.perf_counter()
        status_holder = [200]

        async def send_metric(message):
            if message.get("type") == "http.response.start":
                status_holder[0] = int(message.get("status", 200))
                duration_ms = (time.perf_counter() - t0) * 1000.0
                headers = list(message.get("headers") or [])
                headers.append((
                    b"server-timing",
                    server_timing_header(duration_ms, trace).encode("latin-1"),
                ))
                message = {**message, "headers": headers}
            await send(message)

        try:
            await self.app(scope, receive, send_metric)
        finally:
            total_ms = (time.perf_counter() - t0) * 1000.0
            _CURRENT_TRACE.reset(token)
            qs = (scope.get("query_string") or b"").decode("latin-1", errors="ignore")
            self.registry.record_request(
                methode,
                path_raw,
                qs,
                status_holder[0],
                total_ms,
                trace,
            )
