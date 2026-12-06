"""A single error envelope (§0 and §2.2 of the design).

Every refusal has the same shape, at the top level of the body, never under
`detail`:

    {"error": "<code>", "why": "...", "what_to_do": "...", ...context}

Three sources are brought to this shape:
- `AgoraError`, raised by the v2 code;
- FastAPI validation 422s, rewritten as `champ_invalide` with
  `fields: [{name, problem}]`;
- Starlette HTTP errors (unknown route, method not allowed) and any unforeseen
  exception (500 `erreur_interne`, without a trace in the body).

`AgoraError` IS `domain.refus.RefusDomaine` (an alias, not a subclass): the
domain (`fil_regles.py`, `invitations.py`, the `decider_*` of `demandes.py`)
raises the same shape without importing fastapi; `champ_invalide`/`field` come
from there too, re-exported here for the (many) callers outside the domain that
do `from .errors import champ_invalide, field`."""

import logging

from fastapi import FastAPI, Request
from fastapi.exceptions import RequestValidationError
from fastapi.responses import JSONResponse
from starlette.exceptions import HTTPException as StarletteHTTPException

from .compat import routes as compat_routes
from .domain.refus import RefusDomaine, champ_invalide, field  # noqa: F401 (reexport)

logger = logging.getLogger("agora.v2.errors")

AgoraError = RefusDomaine


def envelope(status: int, error: str, why: str, what_to_do: str,
             headers: dict | None = None, **context) -> JSONResponse:
    return JSONResponse(
        status_code=status,
        content={"error": error, "why": why, "what_to_do": what_to_do, **context},
        headers=headers,
    )


def _field_name(loc) -> str:
    # ("body", "subject") -> "subject" ; ("query", "limit") -> "limit" ;
    # ("body", "evidence", 0, "command") -> "evidence[0].command".
    # Only the leading element says where the value comes from; a field may bear the same
    # name (`body`).
    parts = list(loc)
    if parts and parts[0] in ("body", "query", "path", "header", "cookie"):
        parts = parts[1:]
    name = ""
    for p in parts:
        name += f"[{p}]" if isinstance(p, int) else (f".{p}" if name else str(p))
    return name or "(body)"


def _probleme(e: dict) -> dict:
    """The problem of a Pydantic error. A text or list that is too long is said
    in words, with the limit and the received length (`limit`, `length` in
    addition); the rest keeps Pydantic's message."""
    limite = (e.get("ctx") or {}).get("max_length")
    if e.get("type") == "string_too_long" and isinstance(e.get("input"), str):
        n = len(e["input"])
        return {"problem": f"{limite} characters at most (received: {n})", "limit": limite, "length": n}
    if e.get("type") == "too_long" and "actual_length" in (e.get("ctx") or {}):
        n = e["ctx"]["actual_length"]
        return {"problem": f"{limite} items at most (received: {n})", "limit": limite, "length": n}
    return {"problem": e.get("msg", "invalid")}


def validation_fields(exc: RequestValidationError) -> list[dict]:
    return [{"name": _field_name(e.get("loc", ())), **_probleme(e)} for e in exc.errors()]


def refus_de_format(exc: RequestValidationError) -> dict:
    """The body of the 422 `champ_invalide` of a format refusal (pure)."""
    fields = validation_fields(exc)
    return {"error": "champ_invalide",
            "why": "The request does not follow the expected format: "
                   + "; ".join(f"{f['name']}: {f['problem']}" for f in fields),
            "what_to_do": "Correct the fields listed in `fields` and send the request again. On the command"
                          " side, the format of each gesture: agora help <command>.",
            "fields": fields}


def corps_404(methode: str, chemin: str) -> dict:
    """The body of the 404 of an unknown route (pure). A stacked prefix
    (`/api/v2/X`) states the right spelling instead of inviting the mistake."""
    from . import chemins
    reste = chemins.prefixe_double(chemin)
    if reste is not None:
        todo = f"A single prefix: /api{reste} or /v2{reste}."
    else:
        todo = ("Check the path (prefix /api, or /v2); on the command side, the list of gestures: agora help.")
    return {"error": "inconnu", "why": f"No route answers {methode} {chemin}.",
            "what_to_do": todo, "resource": "route", "id": chemin}


def corps_405(methode: str, chemin: str, allow: str | None, avec_jeton: bool) -> dict:
    """The body of the 405 (pure). The method is judged BEFORE the token (that
    is the router, before dependencies): without a token, a 405 is silent about
    what is missing, while the same route with the right method answers 401
    `sans_jeton`. We say so."""
    todo = (f"Methods accepted on this route: {allow}." if allow
            else "See the methods of this route in GET /v2/openapi.json.")
    if not avec_jeton:
        todo += (" This request carries no token: except health, enrollment and onboarding, every route"
                 " requires `X-Agora-Token` (~/.agora/jeton) and answers 401 `sans_jeton` without it, whatever"
                 " the method.")
    return {"error": "methode_non_permise",
            "why": f"{methode} is not accepted on {chemin}.", "what_to_do": todo}


def install(app: FastAPI) -> None:
    @app.exception_handler(AgoraError)
    async def _agora(request: Request, exc: AgoraError):
        return JSONResponse(status_code=exc.status, headers=exc.headers,
                            content=compat_routes.refusal_as_served(request.scope, exc.body))

    @app.exception_handler(RequestValidationError)
    async def _validation(request: Request, exc: RequestValidationError):
        return JSONResponse(status_code=422, content=compat_routes.refusal_as_served(
            request.scope, refus_de_format(exc)))

    @app.exception_handler(StarletteHTTPException)
    async def _http(request: Request, exc: StarletteHTTPException):
        if exc.status_code == 404:
            return JSONResponse(status_code=404,
                                content=compat_routes.refusal_as_served(
                                    request.scope,
                                    corps_404(request.method, request.url.path)))
        if exc.status_code == 405:
            headers = getattr(exc, "headers", None)
            avec_jeton = bool(request.headers.get("x-agora-token", "").strip()
                              or request.cookies)
            return JSONResponse(
                status_code=405, headers=headers,
                content=compat_routes.refusal_as_served(
                    request.scope,
                    corps_405(request.method, request.url.path,
                              (headers or {}).get("Allow"), avec_jeton)))
        return JSONResponse(
            status_code=exc.status_code,
            headers=getattr(exc, "headers", None),
            content=compat_routes.refusal_as_served(
                request.scope,
                {"error": "erreur_http", "why": str(exc.detail),
                 "what_to_do": "See GET /v2/openapi.json."}),
        )

    @app.exception_handler(Exception)
    async def _unexpected(request: Request, exc: Exception):
        logger.exception("Unexpected error on %s %s", request.method, request.url.path)
        return JSONResponse(
            status_code=500,
            content=compat_routes.refusal_as_served(
                request.scope,
                {"error": "erreur_interne",
                 "why": f"Unexpected error on the Agora side ({type(exc).__name__}).",
                 "what_to_do": "Nothing to correct on your side: retry later, and report the time of the error to the"
                               " builder of Agora (repository `agora`) if it repeats."}),
        )
