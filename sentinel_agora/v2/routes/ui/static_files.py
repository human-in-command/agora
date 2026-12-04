"""The interface's static files: the page, its JS modules, fonts, vendored libraries (KaTeX,
Mermaid, 3D bundle) and the PWA (manifest, service worker, icons).

The page at the root (`/`, and any screen path through the fallback of `app.py`), its files
under `/static/…`, the service worker at `/sw.js` (scope `/`). The old `/v2/ui/…` addresses
redirect (`chemins.aiguiller`), except `/v2/ui/sw.js` which serves the removal of the old
service worker. See `routes/ui/__init__.py` for the module's overview.
"""

import re
from pathlib import Path
from typing import Optional
from urllib.parse import quote

from fastapi import APIRouter, Request
from fastapi.responses import FileResponse, RedirectResponse, Response

from ...compat import routes as v3
from ...errors import AgoraError

router = APIRouter()

STATIC = Path(__file__).resolve().parent.parent.parent / "static"
# Geist and Geist Mono (variable, OFL: fonts/OFL-Geist.txt) carry the Halo styling; Fraunces
# (variable, OFL: fonts/OFL-Fraunces.txt) carries the Editorial palette; IBM Plex remains as
# fallback.
FONTS = ("IBMPlexSans-Regular.woff2", "IBMPlexSans-Bold.woff2",
         "IBMPlexMono-Regular.woff2", "IBMPlexMono-Bold.woff2",
         "Geist-VF.woff2", "GeistMono-VF.woff2",
         "Fraunces.ttf", "Fraunces-Italic.ttf")
# KaTeX: the files vendored in static/vendor/, served by the instance, never a CDN at render
# time. Closed list like FONTS; the provenance (version, sha256 fingerprints) lives in
# PROVENANCE.md.
KATEX_FONTS = ("KaTeX_AMS-Regular.woff2", "KaTeX_Caligraphic-Bold.woff2",
               "KaTeX_Caligraphic-Regular.woff2", "KaTeX_Fraktur-Bold.woff2",
               "KaTeX_Fraktur-Regular.woff2", "KaTeX_Main-Bold.woff2",
               "KaTeX_Main-BoldItalic.woff2", "KaTeX_Main-Italic.woff2",
               "KaTeX_Main-Regular.woff2", "KaTeX_Math-BoldItalic.woff2",
               "KaTeX_Math-Italic.woff2", "KaTeX_SansSerif-Bold.woff2",
               "KaTeX_SansSerif-Italic.woff2", "KaTeX_SansSerif-Regular.woff2",
               "KaTeX_Script-Regular.woff2", "KaTeX_Size1-Regular.woff2",
               "KaTeX_Size2-Regular.woff2", "KaTeX_Size3-Regular.woff2",
               "KaTeX_Size4-Regular.woff2", "KaTeX_Typewriter-Regular.woff2")

# The page loads only its own files, and does not let itself be framed (forced click on
# "Approve").
#
# `style-src` additionally carries the fingerprints of the four `<style>` elements the 3D
# library injects at load: the empty string first (the element is inserted empty, then
# filled, and each step is checked), then the three blocks `.float-tooltip-kap`,
# `.scene-nav-info` and `.graph-info-msg`+cursors, frozen in the vendor bundle. Without them,
# each injection leaves a CSP console error; with them, nothing moves: a different style
# would be refused. Their rules remain copied in `agora.css`, with higher specificity
# (`#app`), for the interface's identity.
_STYLE_HASHES = (
    "'sha256-47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU='",  # empty <style> (at insertion)
    "'sha256-9xjtvxMT1ApHlgn9ohbh2FNfvK5Tqtzy94BjfXBeMSY='",  # .float-tooltip-kap
    "'sha256-yfc2FhpkFR0EAy3T+zDsaAFGXSP9B3ELNvaJKDzNhkk='",  # .scene-nav-info
    "'sha256-0/4q5IwejFb2zgHlQwwtwmGHS8ZbXE1kmz/TkRFlZ7M='",  # .graph-info-msg, cursors
)
# Module constant (the front harness, tests/front/run.mjs, reads it here at the source rather
# than copying it); `_HEADERS` serves it as is.
# `img-src https:`: the `![alt](url)` images of messages and documents (the owner's choice),
# https only, like the Markdown engine.
CSP = ("default-src 'self'; script-src 'self'; connect-src 'self'; img-src 'self' data: https:; "
       "style-src 'self' " + " ".join(_STYLE_HASHES) + "; font-src 'self'; "
       "frame-ancestors 'none'; base-uri 'none'; form-action 'none'")

# `no-cache` and not `no-store`: the response is kept but revalidated every time, and the
# revalidation is a 304 without a body (`FichierRevalidable`): the browser, notably the
# service worker installation that replayed `addAll` on the 2.1 MB the page had just loaded,
# only downloads again what has changed. API responses remain `no-store`
# (`services/machines.NO_STORE`, never here).
_HEADERS = {
    "Cache-Control": "no-cache",
    "X-Frame-Options": "DENY",
    "X-Content-Type-Options": "nosniff",
    "Referrer-Policy": "no-referrer",
    "Content-Security-Policy": CSP,
}

# The headers the 304 keeps: those used to revalidate. No body, so neither length nor type;
# the CSP protects nothing on an empty response.
_REVALIDATION = ("cache-control", "etag", "last-modified", "x-content-type-options")


def _si_none_match(scope: dict, etag: str) -> bool:
    """Does the request's `If-None-Match` carry this ETag? Weak comparison (RFC 9110, §13.1.2):
    comma-separated list, `*` matches, `W/` ignored on both sides.
    """
    expected = etag.removeprefix("W/")
    for key_value, valeur in scope.get("headers", ()):
        if key_value != b"if-none-match":
            continue
        for raw in valeur.decode("latin-1").split(","):
            if raw.strip().removeprefix("W/") in (expected, "*"):
                return True
    return False


class RevalidatableFile(FileResponse):
    """A static file that listens to `If-None-Match`: the client revalidates every time, and an
    up-to-date ETag answers 304 without a body. Starlette does set an ETag (md5 of mtime and
    size, recomputed at each request, hence changed as soon as the file changes) but never
    listens to the request: it served the full body.
    """

    def __init__(self, path: Path, media_type: str, headers: dict):
        # Stat set here: the headers' ETag is really that of the file that will be read, not that of
        # a second read at body time.
        super().__init__(path, media_type=media_type, headers=headers,
                         stat_result=path.stat())

    async def __call__(self, scope, receive, send):
        if self.status_code == 200 and _si_none_match(scope, self.headers["etag"]):
            response = Response(status_code=304, headers={k: v for k, v in self.headers.items()
                                                         if k in _REVALIDATION})
            await response(scope, receive, send)
            return
        await super().__call__(scope, receive, send)


def _file(name: str, media: str, cache: Optional[str] = None) -> RevalidatableFile:
    headers = dict(_HEADERS)
    if cache:
        headers["Cache-Control"] = cache
    return RevalidatableFile(STATIC / name, media, headers)


@router.get("/ui", include_in_schema=False, tags=["interface"])
@router.get("/ui/", include_in_schema=False, tags=["interface"])
async def ui_redirect():
    return RedirectResponse("/", status_code=301)


# Former screen addresses, first segment -> current one ("" is the home): the French
# addresses, and the English one a screen had before it was renamed. The front end keeps
# the same list (js/paths-pure.js). Temporary redirects: a browser must not keep them if
# the server is rolled back.
_FORMER_SCREENS = {
    "pourtoi": "", "pour-toi": "", "for-you": "", "reseau": "network",
    "consommation": "usage", "fils": "threads", "enrolements": "machines",
    "enrollments": "machines", "machine-tokens": "machines",
    "postes": "machines", "depots": "projects", "repositories": "projects",
    "personnes": "people", "connexions": "logins",
}


def _renamed_screen(head: str):
    async def redirect(request: Request, rest: str = ""):
        parts = [p for p in (_FORMER_SCREENS[head], *rest.split("/")) if p]
        if head == "fils" and len(parts) == 3 and parts[2] == "fichiers":
            parts[2] = "files"
        target = "/" + quote("/".join(parts))
        if request.url.query:
            target += "?" + request.url.query
        return RedirectResponse(target, status_code=307)
    return redirect


for _head in _FORMER_SCREENS:
    for _path in (f"/{_head}", f"/{_head}/{{rest:path}}"):
        router.add_api_route(_path, _renamed_screen(_head), methods=["GET"],
                             include_in_schema=False, tags=["interface"])


def fichier(nom: str, media: str) -> RevalidatableFile:
    """A file of static/ (relative path), with the interface's headers (CSP included): the guest
    page of a gateway.
    """
    return _file(nom, media)


def page() -> RevalidatableFile:
    """The interface's page (static, without data), returned for `/` and any screen path
    (fallback of `app.py`).
    """
    return _file("index.html", "text/html; charset=utf-8")


# The interface's ES modules: static/js/, without a build tool. Closed list like the fonts;
# app.js is the entry point (index.html, `<script type="module">`), which imports the others.
# The CSP (script-src 'self') covers them: same origin. The service worker's shell list
# (pwa/sw.js, SHELL) follows it.
MODULES = ("app.js", "core.js", "core-pure.js", "startup-pure.js", "for-you.js", "composer.js",
           "network.js",
           "network-scene.js", "thread-list.js", "thread.js", "participants.js",
           "documents.js", "documents-pure.js", "messages.js", "admin.js", "machines.js",
           "participant-picker.js", "session-actions.js", "session-actions-pure.js", "sessions.js", "usage.js", "usage-pure.js", "api-prices.js",
           "plans.js", "plan-metering.js", "people.js",
           "layouts.js", "layout-pure.js", "one-to-one-thread-pure.js", "share-pure.js",
           "download-pure.js", "thread-sections-pure.js", "change-pure.js",
           "sessions-pure.js", "handoff-pure.js", "auto-handoff.js", "auto-handoff-pure.js", "machines-pure.js", "attachments.js", "attachments-pure.js",
           "reconnect-pure.js", "neighborhood-pure.js", "logins-pure.js", "passkeys-pure.js", "for-you-pure.js",
           "wakeups-pure.js", "secret.js", "secret-pure.js", "paths-pure.js", "tints-pure.js", "model-pure.js",
           "shortcuts-pure.js", "first-day-pure.js", "presets-ui.js", "markdown-pure.js", "network-pure.js", "network-g5-pure.js", "network-icons.js", "network-column.js", "network-style.js", "outils.js", "wakeups-ui.js",
           "wakeups-display-pure.js", "wakeups-display.js",
           "viewer.js", "viewer-pure.js", "documents-screen.js", "documents-screen-pure.js",
           "anchor-pure.js", "mounting-pure.js", "decks-screen.js", "decks-margin.js", "decks-pure.js",
           "theme-pure.js", "theme.js", "theme-boot.js",
           "departure-pure.js", "all-documents.js", "all-documents-pure.js",
           "events-pure.js", "question-bubble-pure.js", "activity.js", "activity-pure.js",
           "reactions.js", "reactions-pure.js", "access-pure.js", "permission-pure.js",
           "thread-permission.js", "quote-pure.js", "gateway-pure.js", "thread-gateway.js",
           "guest-presence-pure.js", "sketch.js", "sketch-pure.js",
           "readers.js", "readers-pure.js", "model-selection-pure.js",
           "telemetry.js", "telemetry-pure.js",
           "repositories.js", "repositories-pure.js", "subscriptions.js",
           "i18n.js", "i18n-pure.js", "formats-pure.js",
           "state.js", "poll.js", "poll-pure.js", "sse.js", "sse-pure.js")


@router.get("/static/js/{nom}", include_in_schema=False, tags=["interface"])
async def ui_module(nom: str):
    if nom not in MODULES:
        raise AgoraError(404, "inconnu", why=f"No module `{nom}`.",
                         what_to_do="Nothing to do: the page loads its modules itself "
                                    "(js/app.js imports the others).",
                         resource="static", id=nom)
    return _file(f"js/{nom}", "text/javascript; charset=utf-8")


@router.get("/static/agora.css", include_in_schema=False, tags=["interface"])
async def ui_css():
    return _file("agora.css", "text/css; charset=utf-8")


# The sheets taken out of agora.css, one per block, in static/css/. No list to maintain:
# dropping the file and linking it in index.html (after agora.css) is enough: served here,
# counted in the version, picked up by the offline cache (the version gives it the list). The
# name is never used to build an arbitrary path: its shape is bounded (neither `/` nor `..`),
# and it must exist in the folder.
CSS = STATIC / "css"
_STYLESHEET_NAME = re.compile(r"[a-z0-9][a-z0-9-]*\.css")


def _sheet(nom: str) -> bool:
    """Is `nom` a served sheet: bounded shape, real file, resolved inside static/css/ (a symbolic
    link does not escape it)?
    """
    if not _STYLESHEET_NAME.fullmatch(nom):
        return False
    chemin = (CSS / nom).resolve()
    return chemin.parent == CSS.resolve() and chemin.is_file()


def stylesheets() -> list:
    """The sheets of static/css/, sorted by name."""
    return sorted(p.name for p in CSS.glob("*.css") if _sheet(p.name))


@router.get("/static/css/{nom}", include_in_schema=False, tags=["interface"])
async def ui_stylesheet(nom: str):
    if not _sheet(nom):
        raise AgoraError(404, "inconnu", why=f"No stylesheet `{nom}`.",
                         what_to_do="Nothing to do: the page loads its stylesheets itself "
                                    "(index.html links them).",
                         resource="static", id=nom)
    return _file(f"css/{nom}", "text/css; charset=utf-8")


@router.get("/static/vendor/agora-3d.js", include_in_schema=False, tags=["interface"])
async def ui_vendor():
    # The 3D bundle of the « Réseau » view: frozen IIFE, never rebuilt by the instance; one week
    # of cache, like the fonts.
    return _file("vendor/agora-3d.vendor.js", "text/javascript; charset=utf-8",
                 cache="public, max-age=604800")


@router.get("/static/fonts/{name}", include_in_schema=False, tags=["interface"])
async def ui_font(name: str):
    # Closed list: the name is never used to build an arbitrary path.
    if name not in FONTS:
        raise AgoraError(404, "inconnu", why=f"No font `{name}`.",
                         what_to_do="Nothing to do: the page loads its fonts itself.",
                         resource="font", id=name)
    media = "font/ttf" if name.endswith(".ttf") else "font/woff2"
    return _file(f"fonts/{name}", media, cache="public, max-age=604800")


@router.get("/static/vendor/katex/{fichier}", include_in_schema=False,
            tags=["interface"])
async def ui_katex(fichier: str):
    """KaTeX vendangé : le CSS, le JS et les polices
    de static/vendor/katex/, servis par l'instance — jamais de CDN au rendu.
    Liste fermee comme les polices ; cache d'une semaine, comme le bundle 3D
    (la provenance et les empreintes vivent dans PROVENANCE.md du dossier)."""
    if fichier == "katex.min.css":
        return _file("vendor/katex/katex.min.css", "text/css; charset=utf-8",
                     cache="public, max-age=604800")
    if fichier == "katex.min.js":
        return _file("vendor/katex/katex.min.js", "text/javascript; charset=utf-8",
                     cache="public, max-age=604800")
    raise AgoraError(404, "inconnu", why=f"No KaTeX file `{fichier}`.",
                     what_to_do="The page loads KaTeX itself (katex.min.css, "
                                "katex.min.js).",
                     resource="static", id=fichier)


@router.get("/static/vendor/katex/fonts/{name}", include_in_schema=False,
            tags=["interface"])
async def ui_katex_font(name: str):
    if name not in KATEX_FONTS:
        raise AgoraError(404, "inconnu", why=f"No KaTeX font `{name}`.",
                         what_to_do="Nothing to do: KaTeX CSS loads its fonts itself.",
                         resource="font", id=name)
    return _file(f"vendor/katex/fonts/{name}", "font/woff2",
                 cache="public, max-age=604800")


# Vendored Mermaid: the official UMD bundle, a single 3.57 MB file served by the instance,
# never a CDN at render time. Closed one-entry list; one week of cache, like KaTeX and the 3D
# bundle (the provenance, version 11.17.2, sha256 fingerprint, and why this build and not the
# ESM one, lives in static/vendor/mermaid/PROVENANCE.md).
MERMAID_FILES = ("mermaid.min.js",)


@router.get("/static/vendor/mermaid/{fichier}", include_in_schema=False,
            tags=["interface"])
async def ui_mermaid(fichier: str):
    if fichier not in MERMAID_FILES:
        raise AgoraError(404, "inconnu", why=f"No Mermaid file `{fichier}`.",
                         what_to_do="The page loads Mermaid itself (mermaid.min.js).",
                         resource="static", id=fichier)
    return _file(f"vendor/mermaid/{fichier}", "text/javascript; charset=utf-8",
                 cache="public, max-age=604800")


# Universal viewer, 100% pure front (PDF.js, Mammoth, SheetJS, JSZip, Highlight.js),
# vendored under static/vendor/lecteurs/ (PROVENANCE.md).
READER_FILES = (
    "pdf.min.mjs", "pdf.worker.min.mjs", "mammoth.browser.min.js",
    "xlsx.full.min.js", "jszip.min.js", "highlight.min.js",
)


@router.get("/static/vendor/lecteurs/{fichier}", include_in_schema=False,
            tags=["interface"])
async def ui_readers(fichier: str):
    if fichier not in READER_FILES:
        raise AgoraError(404, "inconnu", why=f"No reader file `{fichier}`.",
                         what_to_do="The page loads its reader libraries itself.",
                         resource="static", id=fichier)
    return _file(f"vendor/lecteurs/{fichier}", "text/javascript; charset=utf-8",
                 cache="public, max-age=604800")


# PWA: the interface installable on the user's tablet. Manifest, service worker,
# registration script and icons live in `static/pwa/`, served like the other static files.
# The SW is served at /sw.js, at the root: its natural scope (/) covers all screen paths. The
# manifest follows (start_url and scope /), its `id` stays /v2/ui/: an already installed
# application remains the same one (the browser updates its address instead of seeing a
# second one).
# The Constellation icon: `constellation.svg` is the source (favicon, header logotype); the
# PNGs come out of it through pwa/generer-icones.js.
PWA_ICONS = ("icon-64.png", "icon-180.png", "icon-192.png", "icon-192-maskable.png",
             "icon-512.png", "icon-512-maskable.png", "favicon-32.png",
             "favicon.ico", "constellation.svg")


def icon_type(nom: str) -> str:
    if nom.endswith(".svg"):
        return "image/svg+xml"
    if nom.endswith(".ico"):
        return "image/x-icon"
    return "image/png"


@router.get("/static/manifest.webmanifest", include_in_schema=False,
            tags=["interface"])
async def ui_manifest():
    """Le manifeste PWA : « Agora », standalone, thème sombre
    Halo (#0e1120, le panneau de l'en-tête, pour le splash et la barre en
    fenêtre dédiée — un manifeste n'a pas de variante claire ; les meta
    theme-color de la page, elles, suivent le thème), icônes Constellation
    192/512 « any » plus une 512 « maskable » à zone sûre (fond plein, le
    lanceur découpe sa forme). Cache modeste : il
    change rarement, mais pas jamais."""
    return _file("pwa/manifest.webmanifest", "application/manifest+json",
                 cache="public, max-age=3600")


@router.get("/sw.js", include_in_schema=False, tags=["interface"])
async def ui_sw():
    # No long cache: the SW updates itself through its content, the browser re-reads it at each
    # navigation; the service's default no-cache is enough (revalidated with a 304, without
    # downloading again).
    return _file("pwa/sw.js", "text/javascript; charset=utf-8")


@router.get("/api/v3/ui/sw.js", include_in_schema=False, tags=["interface"])
async def ui_sw_removal():
    """L'ancien service worker (portée /v2/ui/) : le
    navigateur relit son script pour se mettre à jour ; il reçoit un SW qui
    vide l'ancien cache et se désinscrit. Un script de SW ne se redirige pas."""
    return _file("pwa/sw-removal.js", "text/javascript; charset=utf-8")


@router.get("/static/pwa/enregistrer.js", include_in_schema=False,
            tags=["interface"])
async def ui_register_pwa():
    # The SW registration, as a separate script: the page's CSP (script-src 'self') allows no
    # inline.
    return _file("pwa/enregistrer.js", "text/javascript; charset=utf-8")


@router.get("/static/icons/{name}", include_in_schema=False, tags=["interface"])
async def ui_icon(name: str):
    # Closed list: the name is never used to build an arbitrary path.
    if name not in PWA_ICONS:
        raise AgoraError(404, "inconnu", why=f"No icon `{name}`.",
                         what_to_do="Nothing to do: the page loads its icons itself.",
                         resource="static", id=name)
    return _file(f"pwa/icons/{name}", icon_type(name), cache="public, max-age=604800")


@router.get("/api/v3/ui/version", include_in_schema=False, tags=["interface"])
async def ui_version():
    """La version du front servi : la date de modification la plus recente de
    index.html, agora.css, des feuilles de css/ et des modules
    js/. L'interface la relit et propose de recharger quand
    elle change — le code, lui, n'est charge qu'une fois par page. Public
    comme les fichiers eux-memes. `feuilles` : les chemins des feuilles de
    css/, que le service worker ajoute a son shell."""
    css = stylesheets()
    mt = max((STATIC / n).stat().st_mtime
             for n in ("index.html", "agora.css", *(f"css/{f}" for f in css),
                       *(f"js/{m}" for m in MODULES)))
    return v3.contract("GET", "/api/v3/ui/version", {
        "version": str(int(mt)), "feuilles": [f"/static/css/{f}" for f in css]})
