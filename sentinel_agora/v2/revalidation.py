"""Conditional revalidation of the interface GETs (from a weak-network
audit): a `/v2/…` JSON GET carries an `ETag` (the sha-256 fingerprint of its body)
when the request comes from the web interface (`X-Agora-Interface`); an
up-to-date `If-None-Match` answers 304 without a body. The 5 s polls no longer
send 26 KiB for nothing: the client replays its read from memory
(`noyau-pur.js`).

The middleware lives under `Aiguillage` (it sees the rewritten `/v2/…` path) and
under `GZipMiddleware` (it fingerprints the UNcompressed body, and its 304, with
an empty body, is not compressed by the surrounding gzip; Starlette lets a body
under `minimum_size` through). It does not touch responses that already carry an
ETag (revalidatable statics, attachment thumbnails): each handles its own
revalidation, the 304 here is only for JSON without ETag.

`Cache-Control: no-store` is set if missing: revalidation only goes through the
client's memory, nothing is stored by the browser: the device keeps nothing more
than before.

A 304 without replaying the read: a 304 used to cost an entire read (54 SQL
statements for a thread sheet): the body was composed only to be hashed then
discarded. For polled reads (`_SONDEES`), the middleware remembers the served
ETag with the state of the database change counter (`db/revision.py`) read BEFORE
composing; as long as the counter has not moved, the memory is younger than
`FRAICHEUR_S` and `If-None-Match` carries it, the 304 leaves without calling the
route. The key carries everything that changes the response for the caller
(cookie, tokens, address, language): a revoked session writes to the database,
the counter advances, the route answers 401. What the counter does not see
(passing time: "late", cold thread, age of a measure, "listening", expired
session; in-memory state; a write from another process) waits at most
`FRAICHEUR_S`.
"""

import hashlib
import re
import time

from starlette.datastructures import Headers, MutableHeaders
from starlette.types import Message, Receive, Scope, Send

from .compat import adapter
from . import clock, telemetry
from .db.revision import FRAICHEUR_S
MEMOIRE_MAX = 1000
# The polled reads answered from memory, and whether they show what sessions are
# doing now (LIVE domain of the counter). None has an effect to replay on each call:
# a route to add here is checked on that point.
_SONDEES = (
    (re.compile(r"/v2/threads/\d+/(?:messages|documents|pieces|travail)"), False),
    (re.compile(r"/v2/ui/documents"), False),
    (re.compile(r"/v2/admin/enrollments"), False),
    (re.compile(r"/v2/threads(?:/\d+)?"), True),
    (re.compile(r"/v2/ui/pour-toi"), True),
    (re.compile(r"/v2/ui/threads/\d+/permissions"), True),
    # The same reads under the new contract.
    (re.compile(r"/api/v3/threads/\d+/(?:messages|documents|attachments|decks)"), False),
    (re.compile(r"/api/v3/ui/documents"), False),
    (re.compile(r"/api/v3/admin/enrollments"), False),
    (re.compile(r"/api/v3/threads(?:/\d+)?"), True),
    (re.compile(r"/api/v3/ui/for-you"), True),
    (re.compile(r"/api/v3/ui/threads/\d+/permissions"), True),
)
# What in the request can change the response of one path.
_APPELANT = (b"cookie", b"host", b"authorization", b"x-agora-token", b"x-agora-session",
             b"x-agora-interface", b"x-forwarded-for", b"x-real-ip", b"accept-language",
             b"user-agent")

# The headers a 304 keeps: those used for revalidation. No body, so neither length
# nor type: the example of `routes/ui/statique.py`.
_REVALIDATION = ("cache-control", "etag", "server-timing")


def empreinte(corps: bytes) -> str:
    """The ETag of the body: sha-256 truncated to 64 bits: an opaque validator,
    not a signature: it only says "the same body as last round"."""
    return '"' + hashlib.sha256(corps).hexdigest()[:16] + '"'


def si_none_match(scope: Scope, etag: str) -> bool:
    """Does the request's `If-None-Match` carry this ETag? Weak comparison
    (RFC 9110, §13.1.2): comma list, `*` matches, `W/` ignored on both
    sides."""
    attendu = etag.removeprefix("W/")
    for cle, valeur in scope.get("headers", ()):
        if cle != b"if-none-match":
            continue
        for brut in valeur.decode("latin-1").split(","):
            if brut.strip().removeprefix("W/") in (attendu, "*"):
                return True
    return False


def montre_le_vivant(chemin: str):
    """True or False for a read answered from memory (does it show what
    sessions are doing?), None for any other. Pure."""
    for motif, vivant in _SONDEES:
        if motif.fullmatch(chemin):
            return vivant
    return None


def _cle(scope: Scope) -> tuple:
    entetes = tuple(sorted((c, v) for c, v in scope.get("headers", ()) if c in _APPELANT))
    client = scope.get("client")
    return (adapter.cache_key_part(scope), scope.get("path"), scope.get("query_string", b""), entetes,
            client[0] if client else None)


async def _repondre_304(send: Send, etag: str, gardes: list) -> None:
    if not any(nom.decode("latin-1").lower() == "cache-control" for nom, _ in gardes):
        gardes.append((b"cache-control", b"no-store"))
    # The ETag goes with the 304: it is the validator of the representation a 200 would
    # have served (RFC 9110, §15.4.5).
    gardes.append((b"etag", etag.encode("latin-1")))
    await send({"type": "http.response.start", "status": 304, "headers": gardes})
    await send({"type": "http.response.body", "body": b""})


def _de_interface(scope: Scope) -> bool:
    """The request comes from the web interface: it carries
    `X-Agora-Interface` (agent sessions and the connector do not set it: their
    reads are not conditional)."""
    return any(cle == b"x-agora-interface" for cle, _ in scope.get("headers", ()))


class Conditions:
    """ASGI middleware: the conditional ETag of the interface's JSON GETs. Set
    between `Aiguillage` and `GZipMiddleware` in `app.py` (see the module
    docstring)."""

    def __init__(self, app, db=None):
        self.app = app
        self.db = db
        self.memoire: dict = {}  # key -> (etag, counter state, time)

    def _retenir_etag(self, cle: tuple, entree) -> None:
        self.memoire.pop(cle, None)
        if entree is None:
            return
        self.memoire[cle] = entree
        while len(self.memoire) > MEMOIRE_MAX:
            del self.memoire[next(iter(self.memoire))]

    async def __call__(self, scope: Scope, receive: Receive, send: Send) -> None:
        if (scope["type"] != "http" or scope.get("method") != "GET"
                or not scope.get("path", "").startswith(("/v2/", "/api/v3/"))
                or not _de_interface(scope)):
            return await self.app(scope, receive, send)

        cle = etat = heure = None
        vivant = montre_le_vivant(scope["path"])
        revision = getattr(self.db, "revision", None)
        if vivant is not None and revision is not None:
            t0 = time.perf_counter()
            cle, heure = _cle(scope), clock.now_dt()
            # Read BEFORE composing: a write happening during it leaves the memory stale from
            # the outset.
            etat = revision.lire(vivant)
            connu = self.memoire.get(cle)
            if (connu and etat is not None and connu[1] == etat
                    and 0 <= (heure - connu[2]).total_seconds() < FRAICHEUR_S
                    and si_none_match(scope, connu[0])):
                telemetry.record_memory_304()
                duree = (time.perf_counter() - t0) * 1000.0
                return await _repondre_304(send, connu[0], [
                    (b"server-timing",
                     telemetry.server_timing_header(duree, None).encode("latin-1"))])

        debut = None
        morceaux = []

        async def retenir(message: Message) -> None:
            nonlocal debut
            if message["type"] == "http.response.start":
                debut = message  # held back: the decision waits for the body
                return
            if message["type"] != "http.response.body":
                await send(message)  # early hints, trailers : tels quels
                return
            morceaux.append(message)
            if message.get("more_body", False):
                return
            await trancher()

        async def trancher() -> None:
            corps = b"".join(m.get("body", b"") for m in morceaux)
            entetes = Headers(raw=debut["headers"])
            json = (entetes.get("content-type", "").partition(";")[0].strip()
                    == "application/json")
            if debut["status"] != 200 or "etag" in entetes or not json:
                if cle is not None:
                    self._retenir_etag(cle, None)
                await send(debut)
                for m in morceaux:
                    await send(m)
                return
            etag = empreinte(corps)
            if cle is not None:
                self._retenir_etag(cle, None if etat is None else (etag, etat, heure))
            if si_none_match(scope, etag):
                await _repondre_304(send, etag, [
                    (nom, valeur) for nom, valeur in debut["headers"]
                    if nom.decode("latin-1").lower() in _REVALIDATION
                    and nom.decode("latin-1").lower() != "etag"])
                return
            # 200: the ETag goes with the body; not storable, revalidation only goes through
            # the client's memory.
            poser = MutableHeaders(raw=debut["headers"])
            poser["ETag"] = etag
            if "cache-control" not in poser:
                poser["cache-control"] = "no-store"
            await send(debut)
            for m in morceaux:
                await send(m)

        await self.app(scope, receive, retenir)
