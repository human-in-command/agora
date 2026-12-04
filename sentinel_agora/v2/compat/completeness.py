"""Nothing the server serves may be missing from the tables of names.

Two complementary checks, neither of which needs a running application:

- `scan_tree` reads the source (syntax trees) and collects the path segments,
  query parameters, request fields and refusal codes that registered routes can
  serve; `unlisted` reports those the tables do not know.
- `payload_gaps` walks a real response together with the shape its route rule
  declares and reports every key and enumerated value the shape does not cover.
  The lots feed it the responses their tests already produce.
"""

from __future__ import annotations

import ast
import re
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any

from . import adapter, names, values

_METHODS = {"get", "post", "put", "patch", "delete"}
_REFUSALS = {"AgoraError", "RefusDomaine", "envelope"}
# Parameters of a route function that are not read from the query string.
_NOT_QUERY = re.compile(r"Depends|Request|Response|Header|Cookie|Body|File|Form|BackgroundTasks")


@dataclass
class Surface:
    routes: set = field(default_factory=set)  # (METHOD, path template)
    segments: set = field(default_factory=set)
    query_params: set = field(default_factory=set)
    fields: set = field(default_factory=set)
    refusal_codes: set = field(default_factory=set)


def _name(node) -> str:
    return getattr(node, "id", getattr(node, "attr", ""))


def _text(node) -> str | None:
    if isinstance(node, ast.Constant) and isinstance(node.value, str):
        return node.value
    return None


def _is_model(node: ast.ClassDef, classes: dict, depth: int = 0) -> bool:
    for base in node.bases:
        name = _name(base)
        if name == "BaseModel":
            return True
        if depth < 5 and name in classes and _is_model(classes[name], classes, depth + 1):
            return True
    return False


def _alias(value) -> str | None:
    """The `alias=` of a `Field(...)` default."""
    for keyword in getattr(value, "keywords", ()):
        if keyword.arg == "alias":
            return _text(keyword.value)
    return None


def _route_decorators(function):
    for decorator in function.decorator_list:
        if (isinstance(decorator, ast.Call) and _name(decorator.func) in _METHODS
                and decorator.args):
            path = _text(decorator.args[0])
            if path and path.startswith("/"):
                yield _name(decorator.func).upper(), path


def _arguments(function):
    spec = function.args
    positional = spec.posonlyargs + spec.args
    defaults = [None] * (len(positional) - len(spec.defaults)) + spec.defaults
    yield from zip(positional + spec.kwonlyargs, defaults + spec.kw_defaults)


def scan_sources(sources: dict[str, str]) -> Surface:
    """`sources`: file name to Python source."""
    trees = [ast.parse(text, filename=name) for name, text in sources.items()]
    classes = {n.name: n for t in trees for n in ast.walk(t) if isinstance(n, ast.ClassDef)}
    models = {name for name, node in classes.items() if _is_model(node, classes)}
    surface = Surface()
    for name in models:
        for statement in classes[name].body:
            if isinstance(statement, ast.AnnAssign) and isinstance(statement.target, ast.Name):
                if not statement.target.id.startswith(("model_", "_")):
                    surface.fields.add(_alias(statement.value) or statement.target.id)
    for tree in trees:
        for node in ast.walk(tree):
            if isinstance(node, ast.Call):
                if _name(node.func) in _REFUSALS and len(node.args) > 1:
                    code = _text(node.args[1])
                    if code:
                        surface.refusal_codes.add(code)
            elif isinstance(node, ast.Dict):
                for key, value in zip(node.keys, node.values):
                    if key is not None and _text(key) == "error":
                        code = _text(value)
                        if code and re.fullmatch(r"[a-z0-9_]+", code):
                            surface.refusal_codes.add(code)
            elif isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef)):
                _scan_route(node, models, surface)
    return surface


def _scan_route(function, models: set, surface: Surface) -> None:
    for method, path in _route_decorators(function):
        surface.routes.add((method, path))
        surface.segments.update(s for s in path.split("/") if s and not s.startswith("{"))
        in_path = set(re.findall(r"\{(\w+)", path))
        for argument, default in _arguments(function):
            if argument.arg in in_path:
                continue
            annotation = ast.unparse(argument.annotation) if argument.annotation else ""
            default_text = ast.unparse(default) if default is not None else ""
            if _NOT_QUERY.search(annotation) or _NOT_QUERY.search(default_text):
                continue
            if any(re.search(rf"\b{m}\b", annotation) for m in models):
                continue
            alias = re.search(r"alias=['\"]([\w-]+)", annotation + default_text)
            surface.query_params.add(alias[1] if alias else argument.arg)


def scan_tree(root: Path, exclude: tuple[str, ...] = ("compat", "static", "__pycache__")) -> Surface:
    sources = {}
    for path in sorted(root.rglob("*.py")):
        if not set(path.relative_to(root).parts) & set(exclude):
            sources[str(path)] = path.read_text(encoding="utf-8")
    return scan_sources(sources)


def _known_or_new(category: str, name: str) -> bool:
    """Listed under its old spelling, or already renamed to a listed new one."""
    return names.is_known(category, name) or name in names.renamed(category).values()


def unlisted(surface: Surface, events: tuple[str, ...] = ()) -> list[str]:
    ambiguous = names.load()["ambiguous_segments"]
    out = []
    for category, seen in (("path_segments", surface.segments),
                           ("query_params", surface.query_params),
                           ("fields", surface.fields),
                           ("refusal_codes", surface.refusal_codes),
                           ("system_events", set(events))):
        for name in sorted(seen):
            if category == "path_segments" and name in ambiguous:
                continue
            if not _known_or_new(category, name):
                out.append(f"{category}: {name!r} is not in the tables")
    return out


def schema_values_gaps(sql: str) -> list[str]:
    """The values of the `column IN (...)` constraints of a schema script that no
    value domain of that column lists, for columns that have a domain."""
    by_column: dict[str, set] = {}
    for domain, table in values.domains().items():
        column = domain.split(".", 1)[1]
        by_column.setdefault(column, set()).update(table, table.values())
    clean = re.sub(r"--[^\n]*", "", sql)
    out = set()
    for match in re.finditer(r"(\w+)\s+IN\s*\(\s*('[^)]*')\s*\)", clean):
        column, listed = match[1], re.findall(r"'([^']*)'", match[2])
        for value in listed:
            known = (value in by_column.get(column, ())
                     or names.is_known("enum_values", value)
                     or value in names.renamed("enum_values").values())
            if column in by_column and not known:
                out.add(f"{column}: {value!r} is not in the tables")
    return sorted(out)


def payload_gaps(payload: Any, shape: adapter.Shape, at: str = "$") -> list[str]:
    """What a response of the NEW contract holds that its shape does not
    declare. A key must be listed in an `Obj` (even if its name is unchanged) or
    sit under `OPAQUE` or `MapOf`; a string under `Value` must belong to its
    domain."""
    if isinstance(shape, adapter.Value):
        if isinstance(payload, str) and payload not in values.forward(shape.domain).values():
            return [f"{at}: value {payload!r} is not in {shape.domain}"]
        return []
    if isinstance(shape, adapter.Code):
        if isinstance(payload, str) and not _known_or_new(shape.category, payload):
            return [f"{at}: {payload!r} is not in {shape.category}"]
        return []
    if shape is adapter.OPAQUE or isinstance(shape, adapter.Rewritten):
        # Scalars need no declaration, containers declared opaque neither.
        return []
    if isinstance(shape, adapter.Obj) and isinstance(payload, dict):
        listed = {new: sub for new, sub in shape.fields.values()}
        out = []
        for key, item in payload.items():
            if key not in listed:
                out.append(f"{at}: key {key!r} is not declared")
            else:
                out += payload_gaps(item, listed[key], f"{at}.{key}")
        return out
    if isinstance(shape, adapter.ListOf) and isinstance(payload, list):
        return [gap for i, item in enumerate(payload)
                for gap in payload_gaps(item, shape.item, f"{at}[{i}]")]
    if isinstance(shape, adapter.MapOf) and isinstance(payload, dict):
        return [gap for key, item in payload.items()
                for gap in payload_gaps(item, shape.item, f"{at}[{key!r}]")]
    if payload is None:
        return []
    if isinstance(shape, (adapter.ListOf, adapter.Obj)) and isinstance(payload, int):
        return []  # a view that gives a count or an id in place of the content
    return [f"{at}: {type(payload).__name__} does not match {type(shape).__name__}"]


def refusal_gaps(body: dict, context: adapter.Obj) -> list[str]:
    code = body.get("error")
    out = []
    if not isinstance(code, str) or not _known_or_new("refusal_codes", code):
        out.append(f"$.error: {code!r} is not in refusal_codes")
    rest = {k: v for k, v in body.items() if k not in ("error", "why", "what_to_do")}
    return out + payload_gaps(rest, context)


def routes_without_rule(surface: Surface, registry: adapter.Registry,
                        prefix: str = adapter.OLD_PREFIX + "/") -> list[tuple[str, str]]:
    """The old routes still unadapted once a lot has moved them: the lots list
    here what remains."""
    declared = {(r.method, r.old_path) for r in registry.rules()}
    return sorted(r for r in surface.routes if r[1].startswith(prefix) and r not in declared)
