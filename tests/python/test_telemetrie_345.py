"""Pure unit tests: back-end telemetry, SQL fingerprint, exclusion of connector long polls,
`0600` rotating log and CLI reading by `tools/agora-telemetrie`.
"""

import asyncio
import importlib.machinery
import importlib.util
import json
from pathlib import Path
import stat
import tempfile
import unittest

from sentinel_agora.v2 import telemetry


def _charger_outil_cli():
    chemin = Path(__file__).resolve().parents[2] / "tools" / "agora-telemetrie"
    loader = importlib.machinery.SourceFileLoader("agora_telemetrie_cli", str(chemin))
    spec = importlib.util.spec_from_loader(loader.name, loader)
    mod = importlib.util.module_from_spec(spec)
    loader.exec_module(mod)
    return mod


class TestTelemetriePure345Et352(unittest.TestCase):
    def test_normaliser_chemin_et_empreinte_sql_sans_litteraux(self):
        self.assertEqual(
            telemetry.normalize_path("/api/threads/2613/messages?limit=50"),
            "/v2/threads/{id}/messages",
        )
        self.assertEqual(
            telemetry.sql_fingerprint(
                "SELECT id, content FROM messages WHERE thread_id = 259 AND kind = 'secret' AND id IN (?, ?, ?)"
            ),
            "SELECT id, content FROM messages WHERE thread_id = ? AND kind = ? AND id IN (?…)",
        )

    def test_est_attente_longue_exclut_tous_les_longpolls_connecteur_et_agents(self):
        self.assertTrue(telemetry.is_long_wait("GET", "/v2/flux", ""))
        self.assertTrue(telemetry.is_long_wait("GET", "/v2/poste/actions", ""))
        self.assertTrue(telemetry.is_long_wait("POST", "/v2/poste/attendre", ""))
        self.assertTrue(telemetry.is_long_wait("GET", "/v2/inbox", "wait=1"))
        self.assertFalse(telemetry.is_long_wait("POST", "/v2/flux", ""))
        self.assertFalse(telemetry.is_long_wait("GET", "/v2/ui/pour-toi", ""))

    def test_journal_rotatif_0600_sql_lent_pouls_et_outil_cli(self):
        cli = _charger_outil_cli()
        with tempfile.TemporaryDirectory(prefix="agora-tel-352-") as tmp:
            jpath = Path(tmp) / "telemetrie.jsonl"
            reg = telemetry.TelemetryRegistry()
            try:
                reg.configure_journal(None, explicit_journal_path=jpath)
                self.assertTrue(jpath.is_file())
                self.assertEqual(stat.S_IMODE(jpath.stat().st_mode), 0o600)

                # Connector long polls excluded from slowness
                reg.record_request("GET", "/v2/poste/actions", "", 200, 25400.0, telemetry.RequestTrace())
                reg.record_request("POST", "/v2/poste/attendre", "", 200, 25100.0, telemetry.RequestTrace())

                # Slow SQL query + slow route + asyncio stall + front freeze + minute pulse
                reg.record_sql("SELECT * FROM messages WHERE thread_id = 259", 125.0, 64.2, False, "GET /v2/ui/pour-toi")
                tr = telemetry.RequestTrace(methode="GET", chemin="/v2/ui/pour-toi", db_wait_ms=125.0, db_exec_ms=310.0, db_ops=12)
                reg.record_request("GET", "/api/ui/pour-toi", "", 200, 480.0, tr, "2026-11-27T02:10:00Z")
                reg.record_asyncio_lag(112.4)
                reg.record_front([
                    {"genre": "freeze_boucle", "duree_ms": 482.5, "vue": "fils/259", "detail": "clic Assistant"}
                ], "2026-11-27T02:10:02Z")
                reg.emit_server_pulse()
            finally:
                reg.close_journal()

            lignes = [json.loads(x) for x in jpath.read_text(encoding="utf-8").splitlines() if x.strip()]
            evs = [x["ev"] for x in lignes]
            self.assertIn("demarrage_telemetrie", evs)
            self.assertIn("sql_lent", evs)
            self.assertIn("back_lent", evs)
            self.assertIn("asyncio_stall", evs)
            self.assertIn("front", evs)
            self.assertIn("pouls_serveur", evs)

            entrees_cli = cli.read_entries(jpath, 0.0)
            summary_report = cli.summarize(entrees_cli)
            self.assertEqual(summary_report["front"]["freezes_count"], 1)
            self.assertAlmostEqual(summary_report["front"]["freeze_max_ms"], 482.5, places=1)
            self.assertEqual(len(summary_report["top_sql_lent"]), 1)
            self.assertEqual(len(summary_report["top_back_lent"]), 1)
            self.assertEqual(summary_report["asyncio_stalls"]["count"], 1)

    def test_middleware_asgi_injecte_server_timing_et_isole_contextvar(self):
        reg = telemetry.TelemetryRegistry()

        async def fausse_app(scope, receive, send):
            telemetry.record_db_wait(3.2, writing=False)
            telemetry.record_db_exec(7.4, writing=False, sql="SELECT 1")
            await send({"type": "http.response.start", "status": 200, "headers": []})
            await send({"type": "http.response.body", "body": b"{}"})

        mw = telemetry.TelemetryMiddleware(fausse_app, registry=reg)
        messages_envoyes = []

        async def run():
            scope = {"type": "http", "method": "GET", "path": "/api/ui/recents", "query_string": b""}
            await mw(scope, lambda: None, lambda m: messages_envoyes.append(m) or asyncio.sleep(0))

        asyncio.run(run())
        self.assertIsNone(telemetry.trace_current())
        entetes = dict(messages_envoyes[0]["headers"])
        self.assertIn(b"server-timing", entetes)
        self.assertEqual(reg.total_requests, 1)


if __name__ == "__main__":
    unittest.main()
