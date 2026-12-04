"""Agora's paths: the web interface at the root, the API under `/api/…`,
`/v2/…` kept for connectors.

- **`/api/X` is `/v2/X`**, for the whole API (enrollment, installation and the
  interface JSON routes `/api/ui/…` included). A single route map, declared
  under `/v2`: `/api` only exists through the path rewrite before routing
  (`Aiguillage`). The installed Go connector calls `/v2/…` and sees nothing
  change.
- **Screens** are real paths (`/`, `/fils/118`, `/sessions`…): any `GET` outside
  the reserved prefixes returns `index.html` (`est_chemin_ecran`), the front end
  reads the path. Never for `/api`, `/v2`, statics or documentation: an unknown
  `/api/xyz` stays a JSON 404.
- **v1 routes**: `/health`, `/conversations…`, `/ack`, `/onboarding…`… do NOT
  return the page (a 200 of HTML where the agent expects JSON hides its error)
  but a 410 JSON naming the v2 equivalent (`classer`, `refus_v1`). A single
  prefix: `/api/v2/X` (or `/v2/api/X`) is a 404 saying `/api/X or /v2/X`
  (`prefixe_double`).
- **Statics** live under `/static/…`; the service worker is at `/sw.js` (its
  scope is its folder: `/`).
- **`/v2/ui/`** (the old page address) redirects with 301 to `/`: the browser
  keeps the fragment, `#fils/118` is converted by the front end. The JSON routes
  `/v2/ui/<x>` (`pour-toi`, `sessions`, `postes`…) do NOT redirect: screens
  never lived under `/v2/ui/<x>` (they were in the fragment), so the collision
  only exists if one creates it. Old statics (`/v2/ui/js/…`,
  `/v2/ui/agora.css`…) redirect to `/static/…`, for a tab opened before the
  switch that still loads a module.
"""

import asyncio
from typing import Optional, Tuple

from .domain import thread_code

# Above this size, the thread numbers of a response are rewritten in a worker thread.
_ENCODE_OFF_LOOP = 256 * 1024

API = "/api"
# The new contract has routes of its own: never rewritten to `/v2`.
API_V3 = "/api/v3"
V2 = "/v2"
STATIQUES = "/static"

# The prefixes that are never a screen: the API under both names, statics, and
# documentation (closed: FastAPI does not serve it, the reverse proxy blocks it
# outside). A path under one of them never gets index.html.
RESERVES = (API, V2, STATIQUES, "/docs", "/redoc", "/openapi.json", "/sw.js", "/favicon.ico",
            "/passerelle")  # the guest page, outside the interface

# The old statics of the interface, once under /v2/ui/: first segment ->
# redirect to /static/<same rest>.
ANCIENS_STATIQUES = ("js", "agora.css", "vendor", "fonts", "icons", "pwa",
                     "manifest.webmanifest")


def _sous(chemin: str, prefixe: str) -> bool:
    return chemin == prefixe or chemin.startswith(prefixe + "/")


def aiguiller(chemin: str) -> Optional[Tuple[str, str]]:
    """What a path becomes before routing: `("reecrire", new)` (`/api/X` ->
    `/v2/X`), `("rediriger", target)` (301), or None (unchanged)."""
    if _sous(chemin, API_V3):
        return None
    if _sous(chemin, API):
        chemin = V2 + chemin[len(API):]
        cible = _redirection(chemin)
        return ("rediriger", cible) if cible else ("reecrire", chemin)
    cible = _redirection(chemin)
    return ("rediriger", cible) if cible else None


def _redirection(chemin: str) -> Optional[str]:
    if chemin in ("/v2/ui", "/v2/ui/"):
        return "/"
    if chemin.startswith("/v2/ui/"):
        reste = chemin[len("/v2/ui/"):]
        if reste.split("/", 1)[0] in ANCIENS_STATIQUES:
            return f"{STATIQUES}/{reste}"
    return None


# The routes of the removed v1 API: first segment -> what to call instead. The
# first screen segments of the interface (`static/js/app.js`, `VIEWS`) never
# appear in it: a test guards that.
_V1_DOC = "/api/capabilities.md"
V1_RETIREES = {
    "health": "GET /api/health (ou /v2/health).",
    "conversations": "Les conversations sont des fils : GET /api/threads (ou /v2/threads), "
                     "un fil sous /api/threads/<id>, ses messages sous /api/threads/<id>/messages. "
                     "Plus d'acquittement. Mode d'emploi : GET " + _V1_DOC + ".",
    "ack": "Il n'y a plus d'acquittement en v2 : les messages arrivent par le connecteur de la "
           "machine ; lire un fil : GET /api/threads/<id>. Mode d'emploi : GET " + _V1_DOC + ".",
    "onboarding": "Mode d'emploi : GET " + _V1_DOC + " ; installer une machine : GET /api/onboarding.",
    "me": "GET /api/me/requests (ou /v2/me/requests).",
    "requests": "GET /api/requests/<id> (ou /v2/requests/<id>).",
    "ariane": "GET /api/ariane (ou /v2/ariane).",
    "rules.md": "Mode d'emploi et regles : GET " + _V1_DOC + ".",
    "pulse": "Plus de veille a poser : le connecteur de la machine livre les messages. "
             "Mode d'emploi : GET " + _V1_DOC + ".",
    "inbox": "Plus de veille a poser : le connecteur de la machine livre les messages. "
             "Mode d'emploi : GET " + _V1_DOC + ".",
    "receipts": "Il n'y a plus d'acquittement en v2. Mode d'emploi : GET " + _V1_DOC + ".",
}


def _tete(chemin: str) -> str:
    return chemin.lstrip("/").split("/", 1)[0]


def equivalent_v2(chemin: str) -> Optional[str]:
    """What to call instead of a removed v1 route, or None."""
    return V1_RETIREES.get(_tete(chemin))


def classer(chemin: str) -> str:
    """`api` (reserved prefixes: JSON 404), `v1` (removed v1 route: JSON 410)
    or `ecran` (index.html). Pure; the interface fallback only has this to
    read."""
    if any(_sous(chemin, p) for p in RESERVES):
        return "api"
    if equivalent_v2(chemin) is not None:
        return "v1"
    return "ecran"


def refus_v1(methode: str, chemin: str) -> dict:
    """The body of the 410 of a removed v1 route (pure)."""
    return {"error": "agora_v1_retiree",
            "why": f"{methode} {chemin} est une route v1, retiree : Agora est passe en v2 le 25/09.",
            "what_to_do": equivalent_v2(chemin) or
                          "Toutes les routes sont sous /api (ou /v2) : GET " + _V1_DOC + "."}


def prefixe_double(chemin: str) -> Optional[str]:
    """`/api/v2/X` is rewritten to `/v2/v2/X` before routing (and `/api/api/X`
    to `/v2/api/X`): the rest `X` if the path stacks both prefixes, otherwise
    None. Refused rather than accepted: one spelling per route (logs, proxy
    rules, caches), and the refusal says the right one."""
    reste, cumule = chemin, False
    while _sous(reste, V2) and (_sous(reste[len(V2):], V2) or _sous(reste[len(V2):], API)):
        suite = reste[len(V2):]
        reste = V2 + suite[len(V2) if _sous(suite, V2) else len(API):]
        cumule = True
    return reste[len(V2):] if cumule else None


def _entete(headers, nom: bytes) -> bytes:
    for k, v in headers:
        if k.lower() == nom:
            return v
    return b""


def _maj_content_length(headers, taille: int):
    out = [(k, v) for k, v in headers if k.lower() != b"content-length"]
    out.append((b"content-length", str(taille).encode("ascii")))
    return out


class Aiguillage:
    """ASGI middleware: applies `aiguiller` before routing. The rewrite touches
    `path` and `raw_path`: route `/v2/X` sees exactly what a `/v2/X` call saw
    (token, cookie, IP, body).

    When `cle_fil` is provided, `/api/…` requests (web interface only, never
    `/v2/…`) decode obfuscated thread numbers on the way in (path, `thread_id`
    query, JSON body) and encode those of JSON responses on the way out."""

    def __init__(self, app, *, cle_fil: Optional[bytes] = None):
        self.app = app
        self.cle_fil = cle_fil

    async def __call__(self, scope, receive, send):
        if scope["type"] not in ("http", "websocket"):
            return await self.app(scope, receive, send)
        decision = aiguiller(scope["path"])
        if decision is None:
            # Connectors and CLI authenticate with X-Agora-Token and keep plain
            # thread numbers; only browser/interface calls get obfuscated IDs.
            if (self.cle_fil is not None and scope["type"] == "http"
                    and _sous(scope["path"], API_V3)
                    and not _entete(scope.get("headers") or [], b"x-agora-token").strip()):
                return await self._coded_v3(scope, receive, send)
            return await self.app(scope, receive, send)
        geste, chemin = decision
        if geste == "reecrire":
            # raw_path keeps its original encoding: only the prefix changes.
            brut = scope.get("raw_path") or scope["path"].encode()
            if brut.startswith(API.encode()):
                brut = V2.encode() + brut[len(API):]
            cle = self.cle_fil if scope["type"] == "http" else None
            if cle is not None:
                chemin_dec = thread_code.decode_path(chemin, cle)
                if chemin_dec != chemin:
                    chemin = chemin_dec
                    brut = chemin_dec.encode("utf-8")
                qs = scope.get("query_string") or b""
                qs_dec = thread_code.decode_query(qs, cle)
                scope = dict(scope, path=chemin, raw_path=brut, query_string=qs_dec)
                return await self._appeler_api_codee(scope, receive, send, cle)
            scope = dict(scope, path=chemin, raw_path=brut)
            return await self.app(scope, receive, send)
        if scope["type"] != "http":
            return await self.app(scope, receive, send)
        qs = scope.get("query_string") or b""
        cible = chemin + ("?" + qs.decode("latin-1") if qs else "")
        await send({"type": "http.response.start", "status": 301,
                    "headers": [(b"location", cible.encode("latin-1")),
                                (b"content-length", b"0"),
                                (b"cache-control", b"no-store")]})
        await send({"type": "http.response.body", "body": b""})

    async def _coded_v3(self, scope, receive, send):
        """`/api/v3` keeps its path; thread numbers are obfuscated as under `/api`."""
        path = scope["path"]
        decoded = thread_code.decode_path(V2 + path[len(API_V3):], self.cle_fil)
        decoded = API_V3 + decoded[len(V2):]
        if decoded != path:
            scope = dict(scope, path=decoded, raw_path=decoded.encode("utf-8"))
        query = thread_code.decode_query(scope.get("query_string") or b"", self.cle_fil)
        scope = dict(scope, query_string=query)
        return await self._appeler_api_codee(scope, receive, send, self.cle_fil)

    async def _appeler_api_codee(self, scope, receive, send, cle: bytes):
        methode = scope.get("method", "GET").upper()
        headers_req = scope.get("headers") or []
        ct_req = _entete(headers_req, b"content-type").lower()
        receive_app = receive
        if methode in ("POST", "PUT", "PATCH") and b"application/json" in ct_req:
            morceaux = []
            while True:
                msg = await receive()
                if msg["type"] != "http.request":
                    morceaux.append(msg)
                    break
                morceaux.append(msg.get("body", b""))
                if not msg.get("more_body", False):
                    break
            corps_brut = b"".join(x for x in morceaux if isinstance(x, bytes))
            corps_dec = thread_code.decode_json_input(corps_brut, cle)
            if corps_dec != corps_brut:
                scope = dict(scope, headers=_maj_content_length(headers_req, len(corps_dec)))
            deja_lu = False

            async def receive_decode():
                nonlocal deja_lu
                if not deja_lu:
                    deja_lu = True
                    return {"type": "http.request", "body": corps_dec, "more_body": False}
                return {"type": "http.request", "body": b"", "more_body": False}

            receive_app = receive_decode

        debut = None
        est_json = False
        tampon = []

        async def send_encode(message):
            nonlocal debut, est_json
            if message["type"] == "http.response.start":
                status = message.get("status", 200)
                ct = _entete(message.get("headers") or [], b"content-type").lower()
                est_json = status not in (204, 304) and b"application/json" in ct
                if est_json:
                    debut = message
                    return
                await send(message)
                return
            if message["type"] == "http.response.body" and est_json:
                tampon.append(message.get("body", b""))
                if message.get("more_body", False):
                    return
                corps = b"".join(tampon)
                tampon.clear()
                # A large response takes long to parse and re-serialize: not on
                # the event loop, where every other request would wait.
                if len(corps) > _ENCODE_OFF_LOOP:
                    corps_code = await asyncio.to_thread(thread_code.encode_json_output, corps, cle)
                else:
                    corps_code = thread_code.encode_json_output(corps, cle)
                entetes = debut.get("headers") or []
                if corps_code != corps:
                    entetes = _maj_content_length(entetes, len(corps_code))
                await send({**debut, "headers": entetes})
                await send({"type": "http.response.body", "body": corps_code, "more_body": False})
                return
            await send(message)

        return await self.app(scope, receive_app, send_encode)
