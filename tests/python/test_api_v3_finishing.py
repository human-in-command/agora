"""Pure unit tests of the last `/api/v3` finishing touches: the telemetry admin gate, the
thread mark and guest presence under both dialects, the documentation routes and the files
the container image copies. No database, no application, no server.
"""

import asyncio
import re
import sys
import unittest
from pathlib import Path
from types import SimpleNamespace

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT))

# Import cycle of the package: messages first, as the application assembler does.
from sentinel_agora.v2.routes import messages  # noqa: F401,E402
from sentinel_agora.v2 import grammar, selfdoc  # noqa: E402
from sentinel_agora.v2.auth import MachineAuth  # noqa: E402
from sentinel_agora.v2.compat import routes as v3  # noqa: E402
from sentinel_agora.v2.errors import AgoraError  # noqa: E402
from sentinel_agora.v2.routes.ui import telemetry  # noqa: E402


class _Users:
    def __init__(self, admins):
        self.admins = admins

    async def fetchone(self, sql, params):
        return {"platform_admin": int(params[0] in self.admins)}


class TelemetryAdminGate(unittest.TestCase):
    def gate(self, kind, user_id):
        request = SimpleNamespace(app=SimpleNamespace(state=SimpleNamespace(db=_Users({1}))))
        caller = MachineAuth(machine_id=1, machine="m", kind=kind, is_operator=True,
                             token_id=1, user_id=user_id)
        asyncio.run(telemetry._require_platform_admin(request, caller))

    def test_the_platform_admin_passes(self):
        for kind in ("interface", "poste"):
            self.gate(kind, 1)

    def test_anyone_else_is_refused_not_crashed(self):
        for kind, user_id in (("interface", 2), ("interface", None), ("poste", 2)):
            with self.assertRaises(AgoraError) as caught:
                self.gate(kind, user_id)
            self.assertEqual(caught.exception.status, 403)


class ThreadShapes(unittest.TestCase):
    def test_the_mark_of_a_listed_thread(self):
        stored = {"items": [{"marque": {"kind": "attente", "note": "n", "depuis": "d"}}]}
        served = v3._THREAD_LIST.to_new(stored)
        self.assertEqual(served["items"][0]["mark"],
                         {"kind": "waiting", "note": "n", "since": "d"})
        self.assertEqual(v3._THREAD_LIST.to_old(served), stored)

    def test_the_next_wakeup_of_a_listed_thread(self):
        stored = {"items": [{"prochain_reveil": {"a": "d", "texte": "t"}}]}
        served = v3._THREAD_LIST.to_new(stored)
        self.assertEqual(served["items"][0]["next_wakeup"], {"at": "d", "body": "t"})
        self.assertEqual(v3._THREAD_LIST.to_old(served), stored)

    def test_the_excerpt_of_an_availability_and_a_synced_passkey(self):
        for shape, stored, new in (
                (v3._AVAILABILITY_ACTIVITY, {"items": [{"extrait": "e"}]},
                 {"items": [{"excerpt": "e"}]}),
                (v3._FACTORS, {"items": [{"synchronisee": True}]},
                 {"items": [{"synced": True}]})):
            self.assertEqual(shape.to_new(stored), new)
            self.assertEqual(shape.to_old(new), stored)

    def test_the_presence_of_a_guest(self):
        stored = {"invites": [{"nom": "g", "etat": "actif", "presence": {
            "etat": "ecoute", "depuis_s": 3, "rythme_s": None, "lu_jusqu": 12}}]}
        served = v3._THREAD_VIEW.to_new(stored)
        self.assertEqual(served["guests"][0]["presence"], {
            "state": "listening", "since_s": 3, "pace_s": None, "read_up_to": 12})
        self.assertEqual(v3._THREAD_VIEW.to_old(served), stored)


class DocumentationRoutes(unittest.TestCase):
    def test_served_under_both_prefixes(self):
        paths = {route.path for route in selfdoc.router.routes}
        for name in ("openapi.json", "capabilities.md"):
            self.assertIn(f"/v2/{name}", paths)
            self.assertIn(f"/api/v3/{name}", paths)

    def test_the_rendering_leaves_the_self_references_out(self):
        spec = {"paths": {path: {"get": {"tags": ["agents"]}}
                          for path in selfdoc.AUTO_REFERENCES}}
        text = selfdoc.markdown(spec, "/api/v3/openapi.json")
        self.assertNotIn("**GET", text)
        self.assertIn("`GET /api/v3/openapi.json`", text)


class ContainerImage(unittest.TestCase):
    def test_every_copied_source_exists_and_the_grammar_is_shipped(self):
        dockerfile = (ROOT / "Dockerfile").read_text(encoding="utf-8")
        sources = [source for line in re.findall(r"^COPY (?!--from)(.+)$", dockerfile, re.M)
                   for source in line.split()[:-1]]
        for source in sources:
            self.assertTrue((ROOT / source).exists(), source)
        self.assertIn(grammar.GRAMMAR_PATH.relative_to(ROOT).as_posix(), sources)


if __name__ == "__main__":
    unittest.main()
