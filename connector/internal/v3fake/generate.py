#!/usr/bin/env python3
"""Exports the server's translation rules to contract.json, read by the tests.

Run from the repository root, with the project's virtual environment:
    python -B connector/internal/v3fake/generate.py
"""
import json
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[3]
sys.path.insert(0, str(ROOT))
from sentinel_agora.v2.compat import adapter, names, routes, values  # noqa: E402

domains = {}


def shape(s):
    if isinstance(s, adapter.Obj):
        return {"o": {old: [new, shape(sub)] for old, (new, sub) in s.fields.items()}}
    if isinstance(s, adapter.ListOf):
        return {"l": shape(s.item)}
    if isinstance(s, adapter.MapOf):
        return {"m": shape(s.item)}
    if isinstance(s, adapter.Code):
        return {"d": "refusal_codes"}
    if isinstance(s, routes.PathPrefix):
        return {"p": [s.old, s.new]}
    if hasattr(s, "domain"):
        domains[s.domain] = values.forward(s.domain)
        return {"d": s.domain}
    return None


rules = [{
    "method": r.method, "old": r.old_path, "new": r.new_path,
    "query": {old: [new, shape(sub)] for old, (new, sub) in r.query.items()},
    "request": shape(r.request), "response": shape(r.response),
    "refusal": shape(r.refusal_context),
} for r in routes.RULES if not r.old_path.startswith(("/v2/ui/", "/v2/admin/"))]
domains["refusal_codes"] = names.renamed("refusal_codes")

out = Path(__file__).with_name("contract.json")
out.write_text(json.dumps({"rules": rules, "domains": domains}, ensure_ascii=False,
                          separators=(",", ":"), sort_keys=True) + "\n", encoding="utf-8")
print(f"{out}: {len(rules)} rules, {len(domains)} domains")
