"""The adapter and the call counter, against a plain ASGI function."""

import asyncio
import json
import tempfile
import unittest
from datetime import datetime, timedelta
from pathlib import Path

from sentinel_agora.v2.compat import adapter, counters
from sentinel_agora.v2.compat.adapter import (DialectAdapter, ListOf, MapOf, OPAQUE, Registry,
                                              RouteRule, Value, obj)

RULE = RouteRule(
    "POST", "/v2/threads/{thread_id}/fil", "/api/v3/threads/{thread_id}/thread",
    query={"etat": ("state", Value("threads.state"))},
    request=obj(texte="body", but="goal"),
    response=obj(
        etat=("state", Value("threads.state")),
        texte="body",
        reactions=MapOf(obj(nom="name")),
        lignes=("lines", ListOf(obj(texte="body"))),
    ),
    refusal_context=obj(fil="thread"),
)


def call(app, method="POST", path="/v2/threads/7/fil", query=b"", body=b""):
    seen, sent = {}, []
    pending = [{"type": "http.request", "body": body[:3], "more_body": True},
               {"type": "http.request", "body": body[3:], "more_body": False}]

    async def receive():
        return pending.pop(0)

    async def send(message):
        sent.append(message)

    scope = {"type": "http", "method": method, "path": path, "query_string": query,
             "headers": [(b"content-type", b"application/json"),
                         (b"content-length", str(len(body)).encode())]}
    asyncio.run(app(scope, receive, send))
    seen["scope"] = scope
    seen["start"] = sent[0]
    seen["body"] = b"".join(m.get("body", b"") for m in sent[1:])
    return seen


def backend(status, answer, content_type=b"application/json"):
    received = {}

    async def app(scope, receive, send):
        received["scope"] = scope
        chunks = []
        while True:
            message = await receive()
            chunks.append(message["body"])
            if not message.get("more_body"):
                break
        received["body"] = b"".join(chunks)
        out = answer if isinstance(answer, bytes) else json.dumps(answer).encode()
        await send({"type": "http.response.start", "status": status,
                    "headers": [(b"content-type", content_type),
                                (b"content-length", str(len(out)).encode())]})
        await send({"type": "http.response.body", "body": out})

    return app, received


class AdapterTest(unittest.TestCase):
    def test_request_and_response_are_translated(self):
        answer = {"state": "closed", "body": "etat: open", "other": 1,
                  "reactions": {"state": {"name": "x"}}, "lines": [{"body": "b"}]}
        app, received = backend(200, answer)
        noted = []
        result = call(DialectAdapter(app, Registry((RULE,)), lambda r, s: noted.append(r)),
                      query=b"etat=ouvert&x=1", body=b'{"texte": "hello", "but": "g"}')
        self.assertEqual(received["scope"]["path"], "/api/v3/threads/7/thread")
        self.assertEqual(received["scope"]["query_string"], b"state=open&x=1")
        self.assertEqual(json.loads(received["body"]), {"body": "hello", "goal": "g"})
        self.assertEqual(dict(received["scope"]["headers"])[b"content-length"],
                         str(len(received["body"])).encode())
        old = json.loads(result["body"])
        self.assertEqual(old["etat"], "ferme")
        # User text is never touched, keys that are data are never renamed.
        self.assertEqual(old["texte"], "etat: open")
        self.assertEqual(old["reactions"], {"state": {"nom": "x"}})
        self.assertEqual(old["lignes"], [{"texte": "b"}])
        self.assertEqual(old["other"], 1)
        self.assertEqual(dict(result["start"]["headers"])[b"content-length"],
                         str(len(result["body"])).encode())
        self.assertEqual(noted, [RULE])
        self.assertEqual(adapter.cache_key_part(result["scope"]), "v2")
        self.assertEqual(adapter.cache_key_part({"path": "/api/v3/x"}), "v3")

    def test_refusal_goes_back_to_the_old_code(self):
        app, _ = backend(409, {"error": "thread_closed", "why": "w", "what_to_do": "t",
                               "thread": 7})
        result = call(DialectAdapter(app, Registry((RULE,))), body=b"{}")
        self.assertEqual(json.loads(result["body"]),
                         {"error": "fil_ferme", "why": "w", "what_to_do": "t", "fil": 7})

    def test_unmatched_route_and_non_json_pass_through(self):
        app, received = backend(200, b"plain", b"text/plain")
        wrapped = DialectAdapter(app, Registry((RULE,)))
        self.assertEqual(call(wrapped, body=b"{}")["body"], b"plain")
        result = call(wrapped, path="/v2/other", body=b'{"texte": 1}')
        self.assertEqual(received["scope"]["path"], "/v2/other")
        self.assertEqual(received["body"], b'{"texte": 1}')
        self.assertEqual(adapter.cache_key_part(result["scope"]), "v2")

    def test_rules_are_checked(self):
        with self.assertRaises(ValueError):
            RouteRule("GET", "/v2/a/{x}", "/api/v3/a/{y}")
        with self.assertRaises(ValueError):
            RouteRule("GET", "/v2/a", "/v2/a")
        with self.assertRaises(ValueError):
            obj(nom="name", name=OPAQUE)
        with self.assertRaises(ValueError):
            Registry((RULE, RULE))

    def test_literal_segment_wins_over_parameter(self):
        general = RouteRule("GET", "/v2/a/{x}", "/api/v3/a/{x}")
        literal = RouteRule("GET", "/v2/a/moi", "/api/v3/a/me")
        registry = Registry((general, literal))
        self.assertIs(registry.match("GET", "/v2/a/moi")[0], literal)
        self.assertEqual(registry.match("HEAD", "/v2/a/3")[1], {"x": "3"})
        self.assertIsNone(registry.match("POST", "/v2/a/3"))

    def test_suggested_path(self):
        self.assertEqual(adapter.suggest_new_path("/v2/threads/{id}/archiver"),
                         "/api/v3/threads/{id}/archive")
        self.assertEqual(adapter.suggest_new_path("/v2/poste/jeton"), "/api/v3/connector/token")
        with self.assertRaises(KeyError):
            adapter.suggest_new_path("/v2/connexions")  # two meanings


class CounterTest(unittest.TestCase):
    def test_counts_survive_a_restart(self):
        now = datetime(2030, 1, 10, 12, 0, 0)
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "calls.json"
            counter = counters.CallCounter(path)
            counter.record("v2", "GET", "/v2/a/{x}", now, "host", "1.0")
            counter.record("v2", "GET", "/v2/a/{x}", now + timedelta(hours=1), "host", "1.0")
            counter.record("v2", "GET", "/v2/a/{x}", now - timedelta(days=30))
            counter.save()
            reread = counters.CallCounter(path)
            self.assertEqual(reread.snapshot(), counter.snapshot())
            recent = reread.recent("v2", now + timedelta(days=1))
            self.assertEqual([(e["machine"], e["count"]) for e in recent], [("host", 2)])
            self.assertEqual(reread.recent("v2", now + timedelta(days=9)), [])
            self.assertEqual(list(Path(directory).iterdir()), [path])

    def test_unreadable_file_is_set_aside(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "calls.json"
            path.write_text("not json")
            self.assertEqual(counters.CallCounter(path).snapshot(), [])
            self.assertTrue(path.with_name("calls.json.unreadable").exists())


if __name__ == "__main__":
    unittest.main()
