"""How the compatibility package is plugged into the server: paths, cache key,
telemetry, call counter, format refusals and the migration registry. All pure."""

import asyncio
import types
import unittest

from sentinel_agora.v2 import chemins, revalidation, telemetry
from sentinel_agora.v2.compat import adapter, counters, migrations, wiring
from sentinel_agora.v2.compat.adapter import ListOf, RouteRule, obj
from sentinel_agora.v2.compat.migration import Migration, MigrationError
from sentinel_agora.v2.db import schema
from sentinel_agora.v2.domain import thread_code

RULE = RouteRule("GET", "/v2/a/{x}", "/api/v3/a/{x}",
                 query={"depuis": ("since", adapter.OPAQUE)},
                 request=obj(lignes=("lines", ListOf(obj(texte="body")))))


class PathsTest(unittest.TestCase):
    def test_new_contract_is_not_rewritten_and_old_ones_still_are(self):
        self.assertIsNone(chemins.aiguiller("/api/v3/threads"))
        self.assertIsNone(chemins.aiguiller("/api/v3"))
        self.assertEqual(chemins.aiguiller("/api/threads"), ("reecrire", "/v2/threads"))
        self.assertEqual(chemins.aiguiller("/api/v30"), ("reecrire", "/v2/v30"))

    def test_thread_numbers_stay_obfuscated_under_the_new_prefix(self):
        key = thread_code.load_key(":memory:")
        code = thread_code.encode_id(42, key)
        seen = {}

        async def app(scope, receive, send):
            seen.update(scope)
            await send({"type": "http.response.start", "status": 200,
                        "headers": [(b"content-type", b"application/json")]})
            await send({"type": "http.response.body", "body": b'{"thread_id": 42}'})

        sent = []

        async def send(message):
            sent.append(message)

        scope = {"type": "http", "method": "GET", "path": f"/api/v3/threads/{code}/documents",
                 "query_string": f"thread_id={code}".encode(), "headers": []}
        asyncio.run(chemins.Aiguillage(app, cle_fil=key)(scope, None, send))
        self.assertEqual(seen["path"], "/api/v3/threads/42/documents")
        self.assertEqual(seen["query_string"], b"thread_id=42")
        self.assertIn(str(code).encode(), sent[-1]["body"])

    def test_token_authenticated_v3_keeps_plain_thread_numbers(self):
        key = thread_code.load_key(":memory:")
        seen = {}

        async def app(scope, receive, send):
            seen.update(scope)
            await send({"type": "http.response.start", "status": 200,
                        "headers": [(b"content-type", b"application/json")]})
            await send({"type": "http.response.body", "body": b'{"thread_id": 42}'})

        sent = []

        async def send(message):
            sent.append(message)

        scope = {"type": "http", "method": "GET", "path": "/api/v3/threads/42/documents",
                 "query_string": b"thread_id=42",
                 "headers": [(b"x-agora-token", b"agora_secret")]}
        asyncio.run(chemins.Aiguillage(app, cle_fil=key)(scope, None, send))
        self.assertEqual(seen["path"], "/api/v3/threads/42/documents")
        self.assertEqual(seen["query_string"], b"thread_id=42")
        self.assertEqual(sent[-1]["body"], b'{"thread_id": 42}')


class CacheAndTelemetryTest(unittest.TestCase):
    def test_cache_key_holds_the_dialect(self):
        old = revalidation._cle({"path": "/v2/threads", "headers": []})
        new = revalidation._cle({"path": "/api/v3/threads", "headers": []})
        self.assertEqual((old[0], new[0]), ("v2", "v3"))

    def test_new_polled_reads(self):
        self.assertTrue(revalidation.montre_le_vivant("/api/v3/threads/3"))
        self.assertIs(revalidation.montre_le_vivant("/api/v3/threads/3/decks"), False)
        self.assertIsNone(revalidation.montre_le_vivant("/api/v3/threads/3/other"))

    def test_telemetry_keeps_the_new_prefix_and_its_long_polls(self):
        self.assertEqual(telemetry.normalize_path("/api/v3/threads/12"),
                         "/api/v3/threads/{id}")
        self.assertEqual(telemetry.normalize_path("/api/threads/12"), "/v2/threads/{id}")
        self.assertTrue(telemetry.is_long_wait("POST", "/api/v3/connector/wait"))
        self.assertFalse(telemetry.is_long_wait("GET", "/api/v3/threads"))


class FieldNamesTest(unittest.TestCase):
    def test_refused_fields_go_back_to_the_old_names(self):
        self.assertEqual(adapter.field_to_old(RULE, "lines[0].body"), "lignes[0].texte")
        self.assertEqual(adapter.field_to_old(RULE, "since"), "depuis")
        self.assertEqual(adapter.field_to_old(RULE, "(corps)"), "(corps)")
        body = adapter.refusal_to_old(
            {"error": "invalid_field", "why": "", "what_to_do": "",
             "fields": [{"name": "lines", "problem": "p"}]}, RULE)
        self.assertEqual(body["error"], "champ_invalide")
        self.assertEqual(body["fields"], [{"name": "lignes", "problem": "p"}])


class CounterWiringTest(unittest.TestCase):
    def test_machine_and_declared_version_are_counted(self):
        app = types.SimpleNamespace(state=types.SimpleNamespace(calls=counters.CallCounter()))
        request = types.SimpleNamespace(app=app, scope={"headers": []})
        observer = wiring.Observer(app)
        observer(RULE, request.scope)
        wiring.note_machine(request, "host")
        wiring.note_version(request, "host", "1.2")
        observer(RULE, request.scope)
        observer(RULE, {**request.scope,
                        "headers": [(wiring.VERSION_HEADER, b"9.9")]})
        self.assertEqual(
            sorted((e["machine"], e["version"]) for e in app.state.calls.snapshot()),
            [("host", "1.2"), ("host", "9.9"), ("unknown", "unknown")])

    def test_nothing_to_save_in_memory(self):
        calls = wiring.counter_for(":memory:")
        self.assertIsNone(calls.path)
        self.assertIsNone(calls.take())


class MigrationRegistryTest(unittest.TestCase):
    CHAIN = (Migration(100, 101, ()), Migration(101, 102, ()))

    def test_declared_migrations_follow_the_chain_and_have_an_inverse(self):
        self.assertEqual(migrations.MIGRATIONS[0].from_version, schema.VERSION)
        for migration in migrations.MIGRATIONS:
            for step in migration.steps:
                step.inverse()

    def test_latest_is_the_target(self):
        self.assertEqual(migrations.LATEST, migrations.target(schema.VERSION))

    def test_paths_up_and_down(self):
        self.assertEqual(migrations.target(100, self.CHAIN), 102)
        self.assertEqual(migrations.upward(101, self.CHAIN), [self.CHAIN[1]])
        self.assertEqual(migrations.downward(102, 100, self.CHAIN), list(self.CHAIN[::-1]))
        self.assertEqual(migrations.downward(101, 101, self.CHAIN), [])
        with self.assertRaises(MigrationError):
            migrations.downward(102, 99, self.CHAIN)
        with self.assertRaises(MigrationError):
            migrations.downward(103, 101, self.CHAIN)
        with self.assertRaises(MigrationError):
            migrations.target(99, self.CHAIN)


if __name__ == "__main__":
    unittest.main()
