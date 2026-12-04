"""The probes of `GET /v2/health`: the logic moved out of `routes/health.py`,
which already only touched `db.health` and `db.machines`. The SQL stays in
`db/health.py` and `db/machines.py`.

- Without a parameter: the database answers (schema read) AND accepts a real
  write (a row inserted then deleted, committed to disk). The route has no
  token and is exposed; the write is redone at most once per `ECRITURE_TTL_S`
  (60 s), otherwise its last result is returned with its time
  (`write_checked_at`). A failed write is never kept: the next call probes
  again. `deep` always probes again.
- The "deep" path additionally exercises the real foundation path end to end
  with the production code, not a copy: a disposable machine receives a token
  through `machines.create_with_token` (the code of `admin amorcer`), that
  token is authenticated by `auth.authenticate` (the code of every protected
  route), then everything is erased.
"""

import asyncio
import secrets
import time

from ..compat import migrations
from .. import VERSION, auth, clock
from ..db import health as hdb
from ..db import schema
from . import machines

PROBE_SUBJECT = "agora-selftest"

NOT_COVERED = [
    "le transport : uvicorn, port, pare-feu (la sonde repond depuis le processus)",
    "les routes metier (sessions, fils, messages, boite, Ariane) : elles arrivent avec "
    "leurs lots, et leur sonde avec elles",
    "la justesse des refus (un controle qui refuse tout passe la sonde) : elle se "
    "verifie a la main, en recette",
    "l'etat depuis l'appel : chaque reponse est une mesure a l'instant `server_time`",
]


def deep_allowed(m) -> bool:
    """The deep path writes (a machine and a token, created then erased); only an
    operator token triggers it. The interface, which gives `is_operator` to
    every signed-in user, is not a token. The same rule opens the probe detail
    (`etat(detail=...)`). `m`: the caller's `MachineAuth`, None without a
    token.
    """
    return m is not None and bool(m.is_operator) and m.kind != "interface"


# The last write result, per database (key `id(db)`: an instance has a single
# database): `(time, ok, error, timestamp)`.
WRITE_TTL_S = 60
CACHE_WRITE: dict = {}
_WRITE_LOCK = asyncio.Lock()


def probe_to_redo(last: float | None, now: float, ttl_s: float) -> bool:
    """Is the write probe to be redone: never done, older than `ttl_s`, or clock
    gone back.
    """
    return last is None or not (last <= now < last + ttl_s)


async def writing(db, deep: bool, now: float | None = None) -> tuple[bool, str | None, str]:
    """`(can_write, write_error, write_checked_at)`: the write probe, at most once
    per `ECRITURE_TTL_S` (always with `deep`). Under a lock: a burst of calls
    at expiry only does one write.
    """
    async with _WRITE_LOCK:
        now = time.time() if now is None else now
        c = CACHE_WRITE.get(id(db))
        if deep or c is None or probe_to_redo(c[0], now, WRITE_TTL_S):
            ok, err = await _probe_write(db)
            c = (now, ok, err, clock.now())
            if ok:
                CACHE_WRITE[id(db)] = c
            else:
                CACHE_WRITE.pop(id(db), None)
        return c[1], c[2], c[3]


async def _probe_write(db) -> tuple[bool, str | None]:
    try:
        now = clock.now()
        async with db.transaction() as con:
            await hdb.probe_write(con, PROBE_SUBJECT, now)
        return True, None
    except Exception as e:
        return False, f"{type(e).__name__}: {e}"


async def _probe_deep(db) -> dict:
    started = time.perf_counter()
    stage = "creer_machine"
    machine_id = None
    name = f"{PROBE_SUBJECT}-{secrets.token_hex(4)}"
    result = {"ok": False, "stage": None, "error": None}
    try:
        token = auth.generate_token()
        machine_id = await machines.create_with_token(
            db, name, "machine", False, auth.fingerprint(token), "amorce", clock.now())
        stage = "authentifier"
        m = await auth.authenticate(db, token, "sonde")
        if m.machine != name:
            raise RuntimeError(f"le jeton authentifie `{m.machine}` au lieu de `{name}`")
        stage = "relire"
        row = await hdb.token_uses(db, machine_id)
        if not row or row["uses_count"] != 1:
            raise RuntimeError(f"usage du jeton non trace : {row}")
        result["ok"] = True
    except Exception as e:
        result["stage"] = stage
        result["error"] = f"{type(e).__name__}: {e}"
    finally:
        if machine_id is not None:
            try:
                await machines.delete_machine(db, machine_id)
            except Exception as e:  # pragma: no cover
                result["ok"] = False
                result["error"] = f"nettoyage impossible : {type(e).__name__}: {e}"
        result["duration_ms"] = int((time.perf_counter() - started) * 1000)
    return result


async def etat(db, deep: bool, detail: bool = False) -> tuple[dict, int]:
    """The state of the service, without a token: the database really reads and
    writes; `deep` additionally exercises the foundation end to end. `schema`
    (its version) and `machines_count` (the number of machines of the whole
    instance) only with `detail`: the operator token (`deep_permis`); without
    it, the same decision (503 if the schema is not up to date), without the
    detail. Returns `(body, code)`.
    """
    body = {"status": "ok", "version": VERSION, "server_time": clock.now(),
            "fake_clock": clock.is_fake()}
    code = 200
    try:
        version = await hdb.user_version(db)
        tables = await hdb.tables(db)
        expected = set(migrations.current_table_names(schema.TABLES))
        missing_ones = sorted(expected - {t["name"] for t in tables})
        if detail:
            body["schema"] = {
                "user_version": version,
                "expected_version": migrations.target(schema.VERSION),
                "tables": len(tables),
                "all_strict": all(t["strict"] for t in tables),
                "missing": missing_ones,
            }
            body["machines_count"] = await hdb.machines_count(db)
        if version != migrations.target(schema.VERSION) or missing_ones:
            code = 503
    except Exception as e:
        body["read_error"] = f"{type(e).__name__}: {e}"
        code = 503

    body["can_write"], body["write_error"], body["write_checked_at"] = \
        await writing(db, deep)
    if not body["can_write"]:
        code = 503
    if deep:
        body["deep_check"] = await _probe_deep(db)
        if not body["deep_check"]["ok"]:
            code = 503
    body["not_covered"] = NOT_COVERED
    if code != 200:
        body["status"] = "degrade"
    return body, code
