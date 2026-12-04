"""Reversible obfuscation of thread numbers on `/api/…`.

- 9-digit bijection `[100_000_000 .. 999_999_999]`, zero collision;
- Backward compatibility of old bookmarks (`< 100_000_000`);
- Zero impact on `/v2/…` (CLI `agora` and agents);
- Targeted JSON encoding/decoding (without ever touching message, document, session or agent
  ids).
"""

import asyncio
import json
import sys
import tempfile
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2 import chemins  # noqa: E402
from sentinel_agora.v2.domain import thread_code  # noqa: E402


class TestCodeFilPur(unittest.TestCase):
    def setUp(self):
        self.key_value = b"cle-de-test-agora-325-32-octets!"

    def test_bijection_et_unicite(self):
        vus = set()
        for tid in range(1, 5000):
            c = thread_code.encode_id(tid, self.key_value)
            self.assertTrue(thread_code.est_code(c), f"{tid} -> {c}")
            self.assertNotIn(c, vus)
            vus.add(c)
            self.assertEqual(thread_code.decode(c, self.key_value), tid)
        # Idempotence: recoding an already coded code changes nothing.
        c2613 = thread_code.encode_id(2613, self.key_value)
        self.assertEqual(thread_code.encode_id(c2613, self.key_value), c2613)
        # Backward compatibility: decoding an old raw id returns it as is.
        self.assertEqual(thread_code.decode(2613, self.key_value), 2613)

    def test_cle_persistee_sur_disque(self):
        with tempfile.TemporaryDirectory() as d:
            db_path = str(Path(d) / "agora.db")
            c1 = thread_code.load_key(db_path)
            c2 = thread_code.load_key(db_path)
            self.assertEqual(c1, c2)
            self.assertEqual(len(c1), 32)
            cle_file = Path(d) / "code_fil.cle"
            self.assertTrue(cle_file.exists())
            self.assertEqual(cle_file.stat().st_mode & 0o777, 0o600)

    def test_decoder_chemin_et_query(self):
        c = thread_code.encode_id(2613, self.key_value)
        self.assertEqual(
            thread_code.decode_path(f"/v2/threads/{c}/messages", self.key_value),
            "/v2/threads/2613/messages",
        )
        self.assertEqual(
            thread_code.decode_path(f"/v2/ui/threads/{c}/epingle", self.key_value),
            "/v2/ui/threads/2613/epingle",
        )
        self.assertEqual(
            thread_code.decode_path(f"/v2/admin/threads/{c}/close", self.key_value),
            "/v2/admin/threads/2613/close",
        )
        # Old raw id unchanged
        self.assertEqual(
            thread_code.decode_path("/v2/threads/2613/messages", self.key_value),
            "/v2/threads/2613/messages",
        )
        # Query string
        self.assertEqual(
            thread_code.decode_query(f"limit=200&thread_id={c}&vue=tous".encode(), self.key_value),
            b"limit=200&thread_id=2613&vue=tous",
        )

    def test_coder_json_sortie_sans_faux_positifs(self):
        c2613 = thread_code.encode_id(2613, self.key_value)
        c42 = thread_code.encode_id(42, self.key_value)
        payload = {
            "id": 2613,
            "subject": "Amélioration générale",
            "refers_to": 42,
            "messages": [{"id": 108595, "thread_id": 2613, "content": "ok"}],
            "documents": [{"id": 1149, "thread_id": 2613, "title": "Audit"}],
            "sessions": [{"id": 3800, "fils": {"ouverts": [{"id": 2613, "sujet": "Agora"}], "fermes": []}}],
        }
        out = json.loads(thread_code.encode_json_output(json.dumps(payload).encode(), self.key_value))
        self.assertEqual(out["id"], c2613)
        self.assertEqual(out["refers_to"], c42)
        # Message, document and session ids stay STRICTLY intact.
        self.assertEqual(out["messages"][0]["id"], 108595)
        self.assertEqual(out["messages"][0]["thread_id"], c2613)
        self.assertEqual(out["documents"][0]["id"], 1149)
        self.assertEqual(out["documents"][0]["thread_id"], c2613)
        self.assertEqual(out["sessions"][0]["id"], 3800)
        self.assertEqual(out["sessions"][0]["fils"]["ouverts"][0]["id"], c2613)

    def test_decoder_json_entree(self):
        c2613 = thread_code.encode_id(2613, self.key_value)
        brut = json.dumps({"thread_id": c2613, "content": "salut"}).encode()
        dec = json.loads(thread_code.decode_json_input(brut, self.key_value))
        self.assertEqual(dec["thread_id"], 2613)
        self.assertEqual(dec["content"], "salut")


class TestMiddlewareAiguillage(unittest.TestCase):
    def test_api_code_et_v2_intact(self):
        key_value = b"cle-middleware-agora-325-32octs!"
        c2613 = thread_code.encode_id(2613, key_value)
        vus = []

        async def app_interne(scope, receive, send):
            vus.append((scope["path"], scope.get("query_string", b"")))
            body = json.dumps({"id": 2613, "subject": "Test", "messages": [{"id": 99, "thread_id": 2613}]}).encode()
            await send({
                "type": "http.response.start",
                "status": 200,
                "headers": [(b"content-type", b"application/json"), (b"content-length", str(len(body)).encode())],
            })
            await send({"type": "http.response.body", "body": body, "more_body": False})

        mw = chemins.Aiguillage(app_interne, cle_fil=key_value)

        async def appeler(path, qs=b""):
            envoyes = []
            scope = {"type": "http", "method": "GET", "path": path, "raw_path": path.encode(),
                     "query_string": qs, "headers": []}

            async def receive():
                return {"type": "http.request", "body": b"", "more_body": False}

            async def send(msg):
                envoyes.append(msg)

            await mw(scope, receive, send)
            return envoyes

        # 1. Call /api/threads/<code9>: decoded on the way in -> 2613, coded on the way out -> code9
        env_api = asyncio.run(appeler(f"/api/threads/{c2613}", f"thread_id={c2613}".encode()))
        self.assertEqual(vus[-1], ("/v2/threads/2613", b"thread_id=2613"))
        body_api = json.loads(env_api[1]["body"])
        self.assertEqual(body_api["id"], c2613)
        self.assertEqual(body_api["messages"][0]["id"], 99)
        self.assertEqual(body_api["messages"][0]["thread_id"], c2613)
        # Content-Length updated
        cl = dict(env_api[0]["headers"])[b"content-length"]
        self.assertEqual(int(cl), len(env_api[1]["body"]))

        # 2. Call /v2/threads/2613 (agent / CLI): STRICTLY INTACT
        env_v2 = asyncio.run(appeler("/v2/threads/2613"))
        self.assertEqual(vus[-1], ("/v2/threads/2613", b""))
        body_v2 = json.loads(env_v2[1]["body"])
        self.assertEqual(body_v2["id"], 2613)
        self.assertEqual(body_v2["messages"][0]["thread_id"], 2613)


if __name__ == "__main__":
    unittest.main()
