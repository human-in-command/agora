"""Serves the old contract on top of the new one.

An old request (`/v2/...`) is translated, handed to the new route (`/api/v3/...`)
and the answer is translated back. Everything is declared, route by route, with
shapes: a shape says which keys of an object are contract names, which values
are enumerated, and leaves everything else alone. There is deliberately no
recursive renaming of keys: some responses are keyed by data (emoji, repository,
model name) and those keys must never change.

A shape is written once, in the old-to-new direction, and used both ways:
`to_new` for requests, `to_old` for responses.

Placement: below the conditional-revalidation middleware, so that the ETag is
computed on the translated body. The revalidation cache key must include
`cache_key_part(scope)`.

The rules themselves are declared in `routes`.
"""

from __future__ import annotations

import json
import logging
import re
from dataclasses import dataclass, field
from typing import Any, Callable, Mapping, Optional
from urllib.parse import parse_qsl, quote, urlencode

from . import names, values

logger = logging.getLogger("agora.v2.compat")

OLD_PREFIX = "/v2"
NEW_PREFIX = "/api/v3"
DIALECT_KEY = "agora.dialect"
DIALECT_V2 = "v2"
DIALECT_V3 = "v3"


# --- shapes -----------------------------------------------------------------

class Shape:
    def to_new(self, value: Any) -> Any:
        return value

    def to_old(self, value: Any) -> Any:
        return value


OPAQUE = Shape()
"""Left untouched, whatever it contains (user data, free text, numbers)."""


class Rewritten(Shape):
    """A scalar whose text follows the dialect (a URL the server builds): it
    declares no key, so nothing in it is a gap."""


@dataclass(frozen=True)
class Value(Shape):
    """An enumerated value of a domain of `names.json`. A value the domain does
    not list passes through: refusing a live response would be worse than
    serving one old word, and the completeness check is what catches gaps."""

    domain: str

    def to_new(self, value):
        return values.forward(self.domain).get(value, value) if isinstance(value, str) else value

    def to_old(self, value):
        return values.backward(self.domain).get(value, value) if isinstance(value, str) else value


@dataclass(frozen=True)
class Code(Shape):
    """A refusal code or system event name, translated by its flat table."""

    category: str

    def to_new(self, value):
        return names.renamed(self.category).get(value, value) if isinstance(value, str) else value

    def to_old(self, value):
        if not isinstance(value, str):
            return value
        back = {new: old for old, new in names.renamed(self.category).items()}
        return back.get(value, value)


@dataclass(frozen=True)
class Obj(Shape):
    """An object whose listed keys belong to the contract.

    `fields` maps an old key to `(new key, shape of its value)`. Keys that are
    not listed are copied as they are.
    """

    fields: Mapping[str, tuple[str, Shape]]

    def __post_init__(self):
        targets = [new for new, _ in self.fields.values()]
        if len(targets) != len(set(targets)):
            raise ValueError(f"two keys of one object share a new name: {sorted(targets)}")

    def to_new(self, value):
        return self._walk(value, self.fields, "to_new")

    def to_old(self, value):
        back = {new: (old, shape) for old, (new, shape) in self.fields.items()}
        return self._walk(value, back, "to_old")

    @staticmethod
    def _walk(value, table, direction):
        if not isinstance(value, dict):
            return value
        out = {}
        for key, item in value.items():
            if key in table:
                new_key, shape = table[key]
                out[new_key] = getattr(shape, direction)(item)
            else:
                out.setdefault(key, item)
        return out


@dataclass(frozen=True)
class ListOf(Shape):
    item: Shape

    def to_new(self, value):
        return [self.item.to_new(v) for v in value] if isinstance(value, list) else value

    def to_old(self, value):
        return [self.item.to_old(v) for v in value] if isinstance(value, list) else value


@dataclass(frozen=True)
class MapOf(Shape):
    """An object keyed by data: keys are kept, values follow `item`."""

    item: Shape

    def to_new(self, value):
        if not isinstance(value, dict):
            return value
        return {k: self.item.to_new(v) for k, v in value.items()}

    def to_old(self, value):
        if not isinstance(value, dict):
            return value
        return {k: self.item.to_old(v) for k, v in value.items()}


def obj(**fields: Shape | str | tuple[str, Shape]) -> Obj:
    """Shorthand: `obj(fil="thread", etat=("state", Value("threads.state")),
    messages=ListOf(...))`. A string renames, a shape keeps the key."""
    table = {}
    for old, spec in fields.items():
        if isinstance(spec, str):
            table[old] = (spec, OPAQUE)
        elif isinstance(spec, Shape):
            table[old] = (old, spec)
        else:
            table[old] = spec
    return Obj(table)


# --- refusals ---------------------------------------------------------------

def field_to_old(rule: "RouteRule", name: str) -> str:
    """A field path of a format refusal (`items[0].body`) in the old spelling,
    followed through the request shape of the route, or its query parameters."""
    parts = re.findall(r"\[\d+\]|[^.\[\]]+", name)
    for old, (new, _) in rule.query.items():
        if parts == [new]:
            return old
    shape, out = rule.request, ""
    for part in parts:
        if part.startswith("["):
            shape = shape.item if isinstance(shape, ListOf) else OPAQUE
            out += part
            continue
        old_part, below = part, OPAQUE
        if isinstance(shape, Obj):
            for old, (new, sub_shape) in shape.fields.items():
                if new == part:
                    old_part, below = old, sub_shape
                    break
        elif isinstance(shape, MapOf):
            below = shape.item
        shape = below
        out += ("." if out else "") + old_part
    return out or name


def refusal_to_old(body: Any, rule: "RouteRule") -> Any:
    """A refusal of the new contract in the old shape: the code goes back
    through its table, the context keys through the route's `refusal_context`
    shape, the names in `fields` through its request shape. The sentences (`why`, `what_to_do`) are served as the new route wrote them."""
    if not isinstance(body, dict) or "error" not in body:
        return body
    out = rule.refusal_context.to_old(body)
    out["error"] = Code("refusal_codes").to_old(body["error"])
    if isinstance(body.get("fields"), list):
        out["fields"] = [
            {**item, "name": field_to_old(rule, item["name"])}
            if isinstance(item, dict) and isinstance(item.get("name"), str) else item
            for item in body["fields"]]
    return out


def field_to_new(rule: "RouteRule", name: str) -> str:
    """The reverse of `field_to_old`, for a field a service names in the stored
    vocabulary."""
    parts = re.findall(r"\[\d+\]|[^.\[\]]+", name)
    for old, (new, _) in rule.query.items():
        if parts == [old]:
            return new
    shape, out = rule.request, ""
    for part in parts:
        if part.startswith("["):
            shape = shape.item if isinstance(shape, ListOf) else OPAQUE
            out += part
            continue
        new_part, below = part, OPAQUE
        if isinstance(shape, Obj) and part in shape.fields:
            new_part, below = shape.fields[part]
        elif isinstance(shape, MapOf):
            below = shape.item
        shape = below
        out += ("." if out else "") + new_part
    return out or name


def refusal_to_new(body: Any, rule: Optional["RouteRule"]) -> Any:
    """A refusal raised in the stored vocabulary, as the new contract serves it.
    Without a rule (no such route), only the code is translated."""
    if not isinstance(body, dict) or "error" not in body:
        return body
    out = rule.refusal_context.to_new(body) if rule else dict(body)
    out["error"] = Code("refusal_codes").to_new(body["error"])
    if rule and isinstance(body.get("fields"), list):
        out["fields"] = [
            {**item, "name": field_to_new(rule, item["name"])}
            if isinstance(item, dict) and isinstance(item.get("name"), str) else item
            for item in body["fields"]]
    return out


# --- routes -----------------------------------------------------------------

@dataclass(frozen=True)
class RouteRule:
    """One old route and the new route that answers it.

    `old_path` and `new_path` are full templates with the same `{parameters}`.
    `query` maps an old query parameter to `(new name, shape of its value)`.
    """

    method: str
    old_path: str
    new_path: str
    query: Mapping[str, tuple[str, Shape]] = field(default_factory=dict)
    request: Shape = OPAQUE
    response: Shape = OPAQUE
    refusal_context: Obj = field(default_factory=lambda: Obj({}))

    def __post_init__(self):
        if not self.old_path.startswith(OLD_PREFIX + "/"):
            raise ValueError(f"old path outside {OLD_PREFIX}: {self.old_path}")
        if not self.new_path.startswith(NEW_PREFIX + "/"):
            raise ValueError(f"new path outside {NEW_PREFIX}: {self.new_path}")
        if sorted(_params(self.old_path)) != sorted(_params(self.new_path)):
            raise ValueError(f"path parameters differ: {self.old_path} / {self.new_path}")


def _params(template: str) -> list[str]:
    return re.findall(r"\{(\w+)(?::path)?\}", template)


def compile_template(template: str) -> re.Pattern:
    parts = re.split(r"(\{\w+(?::path)?\})", template)
    out = ""
    for part in parts:
        match = re.fullmatch(r"\{(\w+)(:path)?\}", part)
        if match:
            out += f"(?P<{match[1]}>{'.+' if match[2] else '[^/]+'})"
        else:
            out += re.escape(part)
    return re.compile(out)


class Registry:
    def __init__(self, rules: tuple[RouteRule, ...] = ()):
        self._rules: list[tuple[re.Pattern, RouteRule]] = []
        for rule in rules:
            self.add(rule)

    def add(self, rule: RouteRule) -> None:
        for _, known in self._rules:
            if (known.method, known.old_path) == (rule.method, rule.old_path):
                raise ValueError(f"route declared twice: {rule.method} {rule.old_path}")
        self._rules.append((compile_template(rule.old_path), rule))
        # Literal segments win over parameters, whatever the declaration order.
        self._rules.sort(key=lambda pair: len(_params(pair[1].old_path)))

    def rules(self) -> list[RouteRule]:
        return [rule for _, rule in self._rules]

    def match(self, method: str, path: str) -> Optional[tuple[RouteRule, dict[str, str]]]:
        method = "GET" if method == "HEAD" else method
        for pattern, rule in self._rules:
            if rule.method == method:
                found = pattern.fullmatch(path)
                if found:
                    return rule, found.groupdict()
        return None


def suggest_new_path(old_path: str) -> str:
    """A draft of the new template from the segment table, to be reviewed when a
    rule is written. Raises KeyError on an unlisted or two-meaning segment."""
    for old_prefix, new_prefix in sorted(names.load()["prefixes"].items(),
                                         key=lambda p: -len(p[0])):
        if old_path == old_prefix or old_path.startswith(old_prefix + "/"):
            rest = old_path[len(old_prefix):]
            break
    else:
        raise KeyError(f"not an old path: {old_path}")
    segments = [s if s.startswith("{") else names.new_name("path_segments", s)
                for s in rest.split("/") if s]
    return "/".join([new_prefix, *segments])


def translate_query(rule: RouteRule, query_string: bytes) -> bytes:
    if not query_string or not rule.query:
        return query_string
    out = []
    for key, value in parse_qsl(query_string.decode("latin-1"), keep_blank_values=True):
        if key in rule.query:
            new_key, shape = rule.query[key]
            out.append((new_key, shape.to_new(value)))
        else:
            out.append((key, value))
    return urlencode(out).encode("ascii")


def cache_key_part(scope: Mapping) -> str:
    """What the dialect adds to a response cache key."""
    known = scope.get(DIALECT_KEY)
    if known:
        return known
    # Outer middlewares run before the adapter has set the key: the path tells.
    path = scope.get("path", "")
    return DIALECT_V3 if (path + "/").startswith(NEW_PREFIX + "/") else DIALECT_V2


# --- ASGI -------------------------------------------------------------------

def _is_json(headers) -> bool:
    for key, value in headers:
        if key.lower() == b"content-type":
            return value.split(b";")[0].strip().lower() == b"application/json"
    return False


def _with_length(headers, size: int) -> list:
    return [(k, v) for k, v in headers if k.lower() != b"content-length"] + [
        (b"content-length", str(size).encode("ascii"))]


def _encode(body: Any) -> bytes:
    return json.dumps(body, ensure_ascii=False, allow_nan=False,
                      separators=(",", ":")).encode("utf-8")


class DialectAdapter:
    """ASGI middleware. Requests no rule matches go through unchanged.

    `observe(rule, scope)`, if given, is called once per translated request,
    after the route has answered (so that it sees who called): the call
    counter. Its failures are logged and never reach the caller.
    """

    def __init__(self, app, registry: Registry,
                 observe: Optional[Callable[[RouteRule, dict], None]] = None):
        self.app = app
        self.registry = registry
        self.observe = observe

    async def __call__(self, scope, receive, send):
        if scope["type"] != "http":
            return await self.app(scope, receive, send)
        found = self.registry.match(scope.get("method", "GET"), scope["path"])
        if found is None:
            return await self.app(scope, receive, send)
        rule, params = found
        # Set on the incoming scope too, so that outer middlewares can read it.
        scope[DIALECT_KEY] = DIALECT_V2
        path = re.sub(r"\{(\w+)(?::path)?\}", lambda m: params[m[1]], rule.new_path)
        new_scope = dict(scope, path=path, raw_path=quote(path).encode("ascii"),
                         query_string=translate_query(rule, scope.get("query_string", b"")))
        if rule.request is not OPAQUE and _is_json(scope.get("headers", ())):
            receive = await self._translated_body(new_scope, receive, rule.request)
        try:
            await self.app(new_scope, receive, self._translating_send(rule, send))
        finally:
            if self.observe:
                try:
                    self.observe(rule, new_scope)
                except Exception:
                    logger.exception("call counter failed")

    @staticmethod
    async def _translated_body(scope, receive, shape: Shape):
        chunks, last = [], None
        while True:
            message = await receive()
            if message["type"] != "http.request":
                last = message  # the client went away
                break
            chunks.append(message.get("body", b""))
            if not message.get("more_body", False):
                break
        body = b"".join(chunks)
        try:
            body = _encode(shape.to_new(json.loads(body)))
            scope["headers"] = _with_length(scope["headers"], len(body))
        except ValueError:
            pass  # not JSON after all: the route answers its usual format refusal
        pending = [{"type": "http.request", "body": body, "more_body": False}]
        if last is not None:
            pending = [last]

        async def replay():
            return pending.pop(0) if pending else await receive()

        return replay

    @staticmethod
    def _translating_send(rule: RouteRule, send):
        start = None
        chunks = []

        async def translating(message):
            nonlocal start
            if message["type"] == "http.response.start":
                # A successful response with no declared shape passes untouched: it
                # may be a file a user uploaded, whose bytes must not change.
                if (_is_json(message.get("headers", ())) and message["status"] not in (204, 304)
                        and (message["status"] >= 400 or rule.response is not OPAQUE)):
                    start = message
                    return
                return await send(message)
            if message["type"] != "http.response.body" or start is None:
                return await send(message)
            chunks.append(message.get("body", b""))
            if message.get("more_body", False):
                return
            body = b"".join(chunks)
            if body:
                data = json.loads(body)
                if start["status"] >= 400:
                    data = refusal_to_old(data, rule)
                else:
                    data = rule.response.to_old(data)
                body = _encode(data)
            await send({**start, "headers": _with_length(start.get("headers", []), len(body))})
            await send({"type": "http.response.body", "body": body, "more_body": False})

        return translating
