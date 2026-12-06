"""The FastAPI v2 application, the only one served. The API lives under
`/api/…` (rewritten to `/v2/…` before routing, `chemins.Aiguillage`), the web
interface at the root: a `GET` outside the reserved prefixes returns the page
(`chemins.est_chemin_ecran`); other methods outside `/v2` still answer 410
`agora_v1_retiree`."""

from fastapi import FastAPI, Request
from fastapi.responses import JSONResponse
from fastapi.middleware.cors import CORSMiddleware
from starlette.convertors import Convertor, register_url_convertor
from starlette.middleware.gzip import GZipMiddleware

from .compat import adapter, routes as compat_routes, wiring
from . import (VERSION, chemins, context, errors, pagination, revalidation,
               sweeper, selfdoc, telemetry)
from .domain import thread_code
from .errors import AgoraError
from .routes import admin, enroll, health
from .routes import sessions
from .routes import messages, threads
from .routes import documents  # documents deposited on a thread
from .routes import attachments  # attachments of a thread
from .routes import requests
from .routes import breadcrumbs
from .routes import welcome  # welcome sheet
from .routes import ui  # the user's web interface
from .routes import onboarding  # installing a machine
from .routes import capabilities  # capability model
from .routes import machines  # spawn and terminate a session
from .routes import stream  # delivery by the machine's connector
from .routes import installation  # Go host client: code, binaries, bootstrap
from .routes import people  # organizations, teams, invitations
from .routes import availability  # availability and liaison
from .routes import wakeups  # scheduled wake-ups of a thread
from .routes import decks  # review decks (block documents)
from .routes import secrets  # secret entrusted from the web interface
from .routes import display  # sender's default display
from .routes import activity  # session activity and tokens
from .routes import permissions  # answer a permission from Agora
from .routes import reconnect  # Reconnect a signed-out tool from the card
from .routes import gateway  # guest gateway
from .routes import repositories  # repository directory
from .services import capabilities as capacites_svc


class _HorsV2(Convertor):
    """Any path that is neither `/v2`, `/static` nor below them (`/` included).
    `/api` never gets here: it is rewritten to `/v2` before routing.

    The exclusion is in the route expression, not in its code: an unknown
    `/v2/...` does not match the catch-all and keeps its 404, and a wrong method
    on a v2 route keeps its 405 (a full match of the catch-all would win over a
    partial match)."""
    regex = r"(?!(?:v2|static|api/v3)(?:/|$)).*"

    def convert(self, value: str) -> str:
        return value

    def to_string(self, value: str) -> str:
        return value


register_url_convertor("hors_v2", _HorsV2())

METHODES = ["GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"]


async def v1_retiree(request: Request):
    """A removed v1 route, any method (screen GETs go through `page_ou_410`):
    410 naming the v2 equivalent if there is one."""
    base = str(request.base_url).rstrip("/")
    corps = chemins.refus_v1(request.method, request.url.path)
    if chemins.equivalent_v2(request.url.path) is None:
        corps["what_to_do"] = f"Read the v2 onboarding guide: curl -fsS {base}/v2/onboarding"
    return JSONResponse(status_code=410, content=corps)


async def page_ou_404(request: Request, chemin: str):
    """Web interface fallback: a screen path (`/`, `/fils/118`, or unknown)
    returns index.html, the front end reads the path; a removed v1 route returns
    a 410 JSON; documentation and the other reserved prefixes keep their
    404."""
    classe = chemins.classer("/" + chemin)
    if classe == "ecran":
        return ui.static_files.page()
    if classe == "v1":
        return await v1_retiree(request)
    raise AgoraError(404, "inconnu", why=f"No route handles GET /{chemin}.",
                     what_to_do="The UI is at the site root; the API is under /api "
                                "(or /v2).", resource="route", id="/" + chemin)


def create_app(db, config) -> FastAPI:
    app = FastAPI(
        title="Sentinel Agora v2", version=VERSION,
        # No default service: the complete spec (docstrings of sensitive routes included)
        # was served without a token. The custom `selfdoc` route returns the filtered
        # spec.
        openapi_url=None, docs_url=None, redoc_url=None,
        lifespan=sweeper.lifespan,  # freshness sweeper
    )
    app.state.db = db
    context.define(config)  # the only door to the configuration, set once here
    # capability catalogue, read once; invalid -> refusal.
    capacites_svc.use()
    errors.install(app)
    app.add_middleware(
        CORSMiddleware,
        allow_origins=["*"], allow_methods=["*"], allow_headers=["*"],
        # Without expose_headers, a browser client does not see the pagination headers.
        expose_headers=[*pagination.HEADERS, "Server-Timing"],
    )
    # Old contract served on top of the new one. Innermost, so that telemetry
    # keeps seeing the old path and the ETag covers the translated body.
    app.state.calls = wiring.counter_for(getattr(db, "path", None))
    app.add_middleware(adapter.DialectAdapter, registry=compat_routes.registry(),
                       observe=wiring.Observer(app))
    # Per-route measurement, SQLite lock wait and Server-Timing header (under
    # Conditions, to also see the 200s before ETag and the 304s).
    app.add_middleware(telemetry.TelemetryMiddleware)
    # Weak-network audit: conditional ETag of the interface's JSON GETs, 304 without
    # body on an up-to-date If-None-Match. Placed here: under `Aiguillage` (it sees
    # the rewritten /v2 path) and under gzip (it fingerprints the uncompressed body,
    # its 304, with an empty body, is not compressed); responses that already carry an
    # ETag (statics, file thumbnails) pass untouched. `db` provides the change counter
    # (304 without replaying the read).
    app.add_middleware(revalidation.Conditions, db=db)
    app.add_middleware(chemins.Aiguillage,
                       cle_fil=thread_code.load_key(getattr(db, "path", ":memory:")))  # API prefix rewrite and thread number obfuscation
    # Weak-network audit: JSON, HTML, JS and CSS over 1 KiB go gzipped when the client
    # accepts it (FileResponses are covered; Starlette excludes already compressed
    # formats such as woff2, PNG, zip, and text/event-stream). Added last: the
    # outermost, it compresses the finished response and leaves CSP, ETag and
    # pagination in place. Long polls only leave at the end of the wait: nothing is
    # buffered while they wait.
    app.add_middleware(GZipMiddleware, minimum_size=1024)
    app.include_router(health.router)
    app.include_router(admin.router)
    app.include_router(sessions.router)
    app.include_router(enroll.router)
    app.include_router(threads.router)
    app.include_router(messages.router)
    app.include_router(documents.router)
    app.include_router(attachments.router)  # attachments
    app.include_router(secrets.router)  # secrets
    app.include_router(requests.router)
    app.include_router(breadcrumbs.router)
    app.include_router(welcome.router)
    app.include_router(ui.router)
    app.include_router(onboarding.router)
    app.include_router(capabilities.router)  # capabilities
    app.include_router(machines.router)  # spawn and terminate
    app.include_router(stream.router)  # delivery by the connector
    app.include_router(installation.router)  # host client
    app.include_router(people.router)  # organizations
    app.include_router(availability.router)  # availability
    app.include_router(wakeups.router)  # wake-ups
    app.include_router(decks.router)  # review decks
    app.include_router(display.router)  # display default
    app.include_router(activity.router)  # activity and tokens
    app.include_router(permissions.router)  # permissions
    app.include_router(reconnect.router)  # reconnection
    app.include_router(gateway.router)  # guest gateway
    app.include_router(repositories.router)  # repository directory
    app.include_router(selfdoc.router)  # filtered spec + capabilities.md
    # Last: the interface fallback (GET, HEAD), then the removed v1 routes for the
    # other methods. See `_HorsV2`.
    app.add_api_route("/{chemin:hors_v2}", page_ou_404, methods=["GET", "HEAD"],
                      include_in_schema=False)
    app.add_api_route("/{chemin:hors_v2}", v1_retiree,
                      methods=[m for m in METHODES if m not in ("GET", "HEAD")],
                      include_in_schema=False)
    return app
