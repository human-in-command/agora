"""Validation tests for the canonical OpenAPI 3.1 specification (`server/api/openapi.v3.yaml`)."""

from __future__ import annotations

import re
import unittest
from pathlib import Path

import yaml

# Import messages first to satisfy the package import order.
from sentinel_agora.v2 import selfdoc
from sentinel_agora.v2.routes import (
    activity, admin, attachments, availability, breadcrumbs, capabilities,
    decks, display, documents, enroll, gateway, health, installation,
    machines, messages, onboarding, people, permissions, reconnect,
    repositories, requests, secrets, sessions, stream, threads, ui, wakeups,
    welcome,
)

ROOT = Path(__file__).resolve().parents[2]
SPEC_PATH = ROOT / "server" / "api" / "openapi.v3.yaml"
HTTP_METHODS = ("get", "post", "put", "patch", "delete")
FRENCH_PATH_PARAMS = {
    "numero", "demande_id", "compte_id", "fil_id", "piece_id", "relais_id", "alerte_id",
}

ROUTERS = (
    health.router, admin.router, sessions.router, enroll.router, threads.router,
    messages.router, documents.router, attachments.router, secrets.router,
    requests.router, breadcrumbs.router, welcome.router, ui.router,
    onboarding.router, capabilities.router, machines.router, stream.router,
    installation.router, people.router, availability.router, wakeups.router,
    decks.router, display.router, activity.router, permissions.router,
    reconnect.router, gateway.router, repositories.router, selfdoc.router,
)


def _iter_routes(route_list, prefix=""):
    for route in route_list:
        if hasattr(route, "original_router"):
            sub_prefix = prefix + getattr(getattr(route, "include_context", None), "prefix", "")
            yield from _iter_routes(route.original_router.routes, sub_prefix)
        elif hasattr(route, "path") and hasattr(route, "methods"):
            yield prefix + route.path, route


class OpenApiV3SpecTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.raw_text = SPEC_PATH.read_text(encoding="utf-8")
        cls.spec = yaml.safe_load(cls.raw_text)

    def test_top_level_structure(self):
        self.assertEqual(self.spec.get("openapi"), "3.1.0")
        info = self.spec.get("info", {})
        self.assertTrue(info.get("title"))
        self.assertTrue(info.get("version"))
        self.assertIsInstance(self.spec.get("paths"), dict)
        self.assertGreater(len(self.spec["paths"]), 200)
        components = self.spec.get("components", {})
        self.assertIn("securitySchemes", components)
        self.assertIn("schemas", components)
        self.assertIn("ErrorResponse", components["schemas"])

    def test_covers_live_v3_routers(self):
        live_canonical = set()
        live_aliases = set()
        for router in ROUTERS:
            for path, route in _iter_routes(router.routes, getattr(router, "prefix", "")):
                if not path.startswith("/api/v3/"):
                    continue
                if path == "/api/v3/ui/sw.js":
                    continue
                for method in (route.methods or set()) - {"HEAD", "OPTIONS"}:
                    key = (method.upper(), path)
                    if not getattr(route, "include_in_schema", True) and "/repositories" in path:
                        live_aliases.add(key)
                    else:
                        live_canonical.add(key)

        spec_ops = {
            (method.upper(), path)
            for path, item in self.spec["paths"].items()
            for method in HTTP_METHODS
            if method in item
        }
        spec_aliases = {
            (entry["method"].upper(), entry["alias"])
            for entry in self.spec.get("x-agora-transitional-aliases", [])
        }

        self.assertEqual(live_canonical - spec_ops, set(), "Live canonical routes missing from OpenAPI spec")
        self.assertEqual(spec_ops - live_canonical, set(), "OpenAPI spec routes missing from routers")
        self.assertEqual(live_aliases, spec_aliases, "Transitional alias list out of sync with routers")

    def test_operations_parameters_and_refs(self):
        schemas = self.spec["components"]["schemas"]
        seen_ids = set()

        def check_refs(node):
            if isinstance(node, dict):
                ref = node.get("$ref")
                if isinstance(ref, str):
                    self.assertTrue(ref.startswith("#/components/schemas/"), f"Unexpected $ref: {ref}")
                    target = ref.split("/")[-1]
                    self.assertIn(target, schemas, f"Unresolved $ref: {ref}")
                for value in node.values():
                    check_refs(value)
            elif isinstance(node, list):
                for item in node:
                    check_refs(item)

        for path, item in self.spec["paths"].items():
            path_params = set(re.findall(r"\{([^}:]+)", path))
            self.assertEqual(path_params & FRENCH_PATH_PARAMS, set(), f"French path param in {path}")
            for method in HTTP_METHODS:
                if method not in item:
                    continue
                op = item[method]
                op_id = op.get("operationId")
                self.assertTrue(op_id, f"Missing operationId on {method.upper()} {path}")
                self.assertNotIn(op_id, seen_ids, f"Duplicate operationId: {op_id}")
                seen_ids.add(op_id)
                self.assertTrue(op.get("summary"), f"Missing summary on {method.upper()} {path}")
                self.assertTrue(op.get("tags"), f"Missing tags on {method.upper()} {path}")
                self.assertTrue(op.get("responses"), f"Missing responses on {method.upper()} {path}")

                declared_path_params = {
                    p["name"] for p in op.get("parameters", []) if p.get("in") == "path"
                }
                self.assertEqual(
                    declared_path_params,
                    path_params,
                    f"Path parameter mismatch on {method.upper()} {path}",
                )
                check_refs(op)

        check_refs(schemas)


if __name__ == "__main__":
    unittest.main()
