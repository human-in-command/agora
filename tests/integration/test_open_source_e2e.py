"""End-to-end integration tests (outside `tests/python/`, as the unit suite stays pure):
- First-Run Setup assistant (`users == 0`) and 409 locking;
- exposure of `lang` on `/v2/ui/session`.
"""

import asyncio
import datetime as dt
import hashlib
import json
import os
import secrets
import sqlite3
import sys
import tempfile
import unittest
from pathlib import Path

ICI = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ICI))

from sentinel_agora.v2.app import create_app  # noqa: E402
from sentinel_agora.v2.config import load_config  # noqa: E402
from sentinel_agora.v2.db import Database  # noqa: E402
from sentinel_agora.v2.db import documents as ddoc  # noqa: E402
from sentinel_agora.v2.db import people as dusers  # noqa: E402
from sentinel_agora.v2.db import handoffs as drel  # noqa: E402
from sentinel_agora.v2.db import decks as dtrav  # noqa: E402
from sentinel_agora.v2.db.messages import messages as dmsg  # noqa: E402


async def _call(app, method: str, path: str, body=None, cookie=None, headers=None):
    raw = json.dumps(body).encode("utf-8") if body is not None else b""
    hdrs = [(b"host", b"127.0.0.1:7820")]
    if body is not None:
        hdrs += [(b"content-type", b"application/json"), (b"content-length", str(len(raw)).encode())]
    if cookie:
        hdrs.append((b"cookie", f"agora_interface={cookie}".encode()))
        hdrs.append((b"x-agora-interface", b"1"))
    for k, v in (headers or {}).items():
        hdrs.append((k.lower().encode(), v.encode()))
    path_only, _, qs = path.partition("?")
    scope = {
        "type": "http", "asgi": {"version": "3.0"}, "http_version": "1.1",
        "method": method.upper(), "scheme": "http", "path": path_only,
        "raw_path": path_only.encode(), "query_string": qs.encode(), "headers": hdrs,
        "client": ("127.0.0.1", 55002), "server": ("127.0.0.1", 7820),
    }
    sent = False
    status = 500
    resp_headers = []
    chunks = []

    async def recv():
        nonlocal sent
        if not sent:
            sent = True
            return {"type": "http.request", "body": raw, "more_body": False}
        return {"type": "http.disconnect"}

    async def send(msg):
        nonlocal status, resp_headers
        if msg["type"] == "http.response.start":
            status = msg["status"]
            resp_headers = [(k.decode().lower(), v.decode()) for k, v in msg.get("headers", [])]
        elif msg["type"] == "http.response.body":
            chunks.append(msg.get("body", b""))

    await app(scope, recv, send)
    txt = b"".join(chunks).decode("utf-8", errors="replace")
    return status, json.loads(txt) if txt else None, resp_headers


def _iso(delta_hours: int = 0) -> str:
    d = dt.datetime.now(dt.timezone.utc) + dt.timedelta(hours=delta_hours)
    return d.strftime("%Y-%m-%dT%H:%M:%S.%fZ")


async def _creer_cookie(db: Database, user_id: int) -> str:
    raw = secrets.token_urlsafe(32)
    async with db.transaction() as con:
        await con.execute(
            "INSERT INTO ui_sessions (token_hash, user_id, created_at, expires_at, code_court) "
            "VALUES (?, ?, ?, ?, 0)",
            (hashlib.sha256(raw.encode()).hexdigest(), user_id, _iso(-1), _iso(24)),
        )
    return raw


async def _creer_humain(db: Database, user_id: int, login: str) -> int:
    async with db.transaction() as con:
        cm = await con.execute(
            "INSERT INTO machines (name, kind, is_operator, created_at, owner_user_id, interface) "
            "VALUES (?, 'application', 0, ?, ?, 1)",
            (f"interface-{login}", _iso(-2), user_id),
        )
        ca = await con.execute(
            "INSERT INTO agents (machine_id, agent_type, name, repo, created_at, last_seen_at, user_id) "
            "VALUES (?, 'humain', ?, 'aucun', ?, ?, ?)",
            (cm.lastrowid, login, _iso(-2), _iso(), user_id),
        )
        return ca.lastrowid


class IntegrationOpenSource(unittest.TestCase):

    def _config_et_db(self, tmp: str):
        cfg_path = Path(tmp) / "agora.yaml"
        txt = (ICI / "agora.example.yaml").read_text(encoding="utf-8")
        txt = txt.replace('"/data/agora.db"', f'"{Path(tmp) / "agora.db"}"')
        txt = txt.replace('"/data/poste"', f'"{Path(tmp) / "poste"}"')
        cfg_path.write_text(txt, encoding="utf-8")
        cfg = load_config(str(cfg_path))
        return cfg, Database(cfg.database.path)

    def test_first_run_setup_et_i18n_session(self):
        async def run():
            with tempfile.TemporaryDirectory() as tmp:
                cfg, db = self._config_et_db(tmp)
                await db.connect()
                app = create_app(db, cfg)
                try:
                    st, s, _ = await _call(app, "GET", "/v2/ui/session")
                    self.assertEqual(st, 200)
                    self.assertTrue(s["setup_required"])
                    self.assertEqual(s["lang"], "en")

                    st, res, _ = await _call(
                        app, "POST", "/v2/ui/setup",
                        headers={"X-Agora-Interface": "1"},
                        body={"login": "clara", "email": "clara@example.com",
                              "display_name": "Clara Moreau",
                              "organization_name": "Helios Studio",
                              "personal_code": "clara-pass-2026"},
                    )
                    self.assertEqual(st, 201, res)
                    self.assertTrue(res["user"]["platform_admin"])

                    st, err2, _ = await _call(
                        app, "POST", "/v2/ui/setup",
                        headers={"X-Agora-Interface": "1"},
                        body={"login": "eve", "email": "eve@example.com",
                              "personal_code": "eve-pass-2026"},
                    )
                    self.assertEqual(st, 409)
                    self.assertEqual(err2["error"], "setup_deja_fait")
                finally:
                    await db.close()
        asyncio.run(run())


if __name__ == "__main__":
    unittest.main()
