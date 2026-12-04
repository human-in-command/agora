"""Install a machine with the Go client (design §7.1, §7.4, §8, §9).

Routes:
- `POST /v2/ui/installations` (the user's interface): creates an installation code (10 min,
  single use, already approved), possibly BOUND to an existing machine ("Reinstall": the
  exchange replaces its token); returns the code and the two lines to paste;
- `POST /v2/enroll/installation` (no token): code + name -> token, a single time; refusals
  `code_mal_forme`, `code_inconnu`, `code_expire`, `code_utilise`, `machine_existe` (except
  with a bound code), `machine_differente` (code bound to another machine), all traced like
  those of `/v2/enroll`;
- `GET /v2/installer?os=unix|windows` (no token): the bootstrap script, as text, with the
  fingerprints of the current version;
- `GET /v2/onboarding/agora/versions` (no token): the manifest of the current version,
  binary URLs included;
- `GET /v2/onboarding/agora/{version}/{cible}` (no token): one binary.

The binaries live OUTSIDE the repository, in the configuration's `poste.publies`
(`~/.local/share/sentinel-agora/poste/` in production), filed by `tools/agora-publier`:
`manifeste.json` (the current version) and `<version>/` (its binaries and ITS manifest,
from which the served file's name is read: no name coming from the request builds a path,
version and target are checked by list and by regular expression).

The server does not verify signatures: it does not have the private key, and the LAN HTTP
channel is not trusted; the binary verifies, with its embedded public key. The server
checks the manifest's shape and the size of the files.

Creating the code and the exchange (validations, decisions, retry on collision) live in
`services/installation.py`: this route only reads the request, checks the right to write
(the interface only) and sets the HTTP response.
"""

from __future__ import annotations

import json
from pathlib import Path
from typing import Literal, Optional

from fastapi import APIRouter, Depends, Query, Request
from fastapi.responses import FileResponse, JSONResponse, PlainTextResponse
from pydantic import BaseModel, ConfigDict, Field

from .. import auth, clock, context, limits
from ..compat import routes as v3
from ..auth import MachineAuth, require_operator
from ..domain import installation as rules
from ..errors import AgoraError
from ..services import installation as isvc, machines

router = APIRouter()


def _base(request: Request) -> str:
    """The address through which the instance was reached (as in onboarding), checked: it goes as
    is into a shell script.
    """
    base = str(request.base_url).rstrip("/")
    if not rules.RE_BASE.match(base):
        raise AgoraError(400, "adresse_illisible",
                         why=f"The instance address ({base!r}) cannot be used in a script.",
                         what_to_do="Reach Agora by its hostname or IP address, e.g. "
                                    "https://agora.example.com or http://localhost:7820.")
    return base


# -- the installation code -------------------------------------------------------------

class InstallationIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    # Reinstall an existing machine: its active token will be replaced.
    machine: Optional[str] = Field(None, min_length=1, max_length=63)


@router.post("/api/v3/ui/installations", status_code=201, tags=["interface"])
async def create_code(request: Request, body: InstallationIn,
                     op: MachineAuth = Depends(require_operator)):
    """L'utilisateur cree un code d'installation : 8 caracteres, valable
    `poste.installation_ttl_s` (10 min), echangeable UNE fois contre le jeton
    d'une machine par `POST /v2/enroll/installation`. `machine` : le lier a
    une machine existante, dont le jeton sera remplace (« Reinstaller »).
    Rend le code et les deux lignes a coller (Linux et macOS, Windows). Le
    code n'est montre qu'ici ; la base n'en garde que l'empreinte. Reserve a
    l'interface de l'utilisateur (403 `interface_seulement`) ; trop de codes vivants :
    429 ; machine liee inconnue : 404."""
    if op.kind != "interface":
        raise AgoraError(403, "interface_seulement",
                         why="An installation code grants access to a machine owned by the "
                             "account that created it: each user creates it in their own UI.",
                         what_to_do="In your own UI: Machines view, install this machine. "
                                    "Never use another account's code: the machine and its "
                                    "agents would belong to them.")
    db = request.app.state.db
    cfg = context.current().poste
    base = _base(request)
    now = clock.now()
    # Signed and owned by the signed-in user.
    data = await isvc.create_code(db, cfg, base, body.machine, op.user_name or op.machine,
                                 now, op.user_id)
    return JSONResponse(status_code=201, headers=machines.NO_STORE,
                        content=v3.contract("POST", "/api/v3/ui/installations", data))


class ExchangeIn(BaseModel):
    model_config = ConfigDict(extra="forbid")
    code: str = Field(..., min_length=1, max_length=40)
    # The name of the machine to enroll; with a bound code, that of its machine (optional).
    machine: Optional[str] = Field(None, min_length=1, max_length=63)


@router.post("/api/v3/enroll/installation", tags=["machines"])
async def exchange(request: Request, body: ExchangeIn):
    """Le binaire `agora installer` echange le code d'installation contre le
    jeton de la machine, une seule fois. Le jeton n'existe en clair que dans
    cette reponse (sans cache). Refus, chacun trace : 400 `code_mal_forme`
    (le caractere ou la longueur en cause), `code_inconnu`,
    `code_expire`, `code_utilise` ; 409 `machine_existe` (la machine a un
    jeton actif et le code ne lui est pas lie — le code reste valable),
    `machine_differente` (code lie a une autre machine) ; 422
    `machine_invalide`, `machine_requise`. Limitee par IP reelle
    comme `verifier` (`enroll.sans_jeton_max_par_ip` appels sur
    `enroll.sans_jeton_fenetre_s` s, `limites.py` ; au-dela 429
    `trop_de_demandes` avec `Retry-After`) — l'echange restait la seule
    route d'enrolement sans budget, chaque essai raty ecrivant sa ligne de
    refus."""
    limits.by_ip(request)
    db = request.app.state.db
    ip = auth.source_ip(request)
    now = clock.now()
    data = await isvc.exchange_code(db, body.code, body.machine, ip, now)
    out = {**data, "token_file": "~/.agora/jeton"}
    bucket_key = current_publication_key()
    if bucket_key:
        out["cle_publication"] = bucket_key
    return JSONResponse(status_code=200, headers=machines.NO_STORE,
                        content=v3.contract("POST", "/api/v3/enroll/installation", out))


@router.post("/api/v3/enroll/installation/verify", tags=["machines"])
async def verify(request: Request, body: ExchangeIn):
    """La page d'installation juge le code et le nom
    AVANT la validation, sans rien consommer ni creer : `{machine, etat,
    liee}` — `libre`, `existe` (une machine de ce nom a un jeton actif :
    l'echange serait refuse `machine_existe` ; le poste propose « Remplacer
    la machine X », que l'administrateur valide dans l'interface), `liee`
    (le code reinstalle cette machine). Refus du code comme a l'echange
    (400 `code_mal_forme`, `code_inconnu`, `code_expire`, `code_utilise`),
    traces de meme ; 422 `machine_invalide`, `machine_requise`.
    Limitee par IP reelle (`enroll.sans_jeton_max_par_ip` appels sur
    `enroll.sans_jeton_fenetre_s` s, `limites.py` ; au-dela 429
    `trop_de_demandes` avec `Retry-After`) — meme budget que le sondage
    d'enrolement."""
    limits.by_ip(request)
    db = request.app.state.db
    data = await isvc.verify_code(db, body.code, body.machine, auth.source_ip(request),
                                  clock.now())
    return JSONResponse(status_code=200, headers=machines.NO_STORE, content=v3.contract(
        "POST", "/api/v3/enroll/installation/verify", data))


# -- binary distribution ----------------------------------------------------------------

def _folder(request: Request) -> Path:
    return Path(context.current().poste.publies)


def read_manifest(path: Path) -> Optional[dict]:
    """A manifest on disk, checked; None if it does not exist. Unreadable: `ManifesteInvalide`
    (the service says so with a 503, it serves nothing false).
    """
    if not path.is_file():
        return None
    try:
        m = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, ValueError) as e:
        raise rules.InvalidManifest(f"{path.name} illisible ({type(e).__name__})") from None
    return rules.validate_manifest(m)


def _current(request: Request) -> Optional[dict]:
    try:
        return read_manifest(_folder(request) / rules.MANIFEST)
    except rules.InvalidManifest as e:
        raise AgoraError(503, "manifeste_invalide", why=f"The published manifest is invalid: {e}.",
                         what_to_do="Republish with tools/agora-publier.") from None


# The current manifest, re-read only when the file changes: the actions long poll (once per
# machine, at least every 25 s) asks for it at each answer; an invalid manifest counts as
# None there (that poll must not fail: the /versions route says it with a 503).
_current_cache: dict[str, tuple[tuple[int, int], Optional[dict]]] = {}


def current_manifest() -> Optional[dict]:
    """The manifest of the current version, cached (mtime + size); None if nothing is published
    (or invalid manifest).
    """
    path = Path(context.current().poste.publies) / rules.MANIFEST
    try:
        st = path.stat()
        digest = (st.st_mtime_ns, st.st_size)
    except OSError:
        digest = (0, 0)
    path_s = str(path)
    garde = _current_cache.get(path_s)
    if garde is not None and garde[0] == digest:
        return garde[1]
    try:
        m = read_manifest(path)
    except rules.InvalidManifest:
        m = None
    _current_cache[path_s] = (digest, m)
    return m


def current_publication_key() -> Optional[str]:
    """Ed25519 public key (base64, 32 bytes) of this instance, read from the current manifest
    (`cle_publique`), otherwise from the config (`poste.cle_publique`). None if none is
    configured.
    """
    m = current_manifest()
    bucket_key = (m.get("cle_publique") if isinstance(m, dict) else None) or getattr(
        context.current().poste, "cle_publique", "")
    bucket_key = (bucket_key or "").strip()
    return bucket_key or None


@router.get("/api/v3/onboarding/agora/versions", tags=["machines"])
async def versions(request: Request):
    """Le manifeste de la version courante du client poste :
    `{format, version, publie_le, machines?, cle, cibles: {<os>-<arch>: {url,
    sha256, taille, signature}}}`. `signature` : ed25519 (base64) des octets
    « agora-poste\\n<version>\\n<cible>\\n<sha256>\\n », par la cle `cle`
    (16 premiers caracteres hexadecimaux du sha256 de la cle publique).
    `machines` : publiee d'abord pour ces machines seules (les autres ne se
    mettent pas a jour). 404 `aucune_version` si rien n'est publie."""
    m = _current(request)
    if m is None:
        raise AgoraError(404, "aucune_version", why="No host client version is published.",
                         what_to_do="Publish with tools/agora-publier.")
    return v3.contract("GET", "/api/v3/onboarding/agora/versions",
                       rules.served_manifest(m, _base(request)))


@router.get("/api/v3/onboarding/agora/{version}/{target}", tags=["machines"])
async def binary(version: str, target: str, request: Request):
    """Le binaire d'une version et d'une cible (`linux-amd64`, `darwin-arm64`,
    `windows-amd64`…), tel que publie. A verifier par le poste : taille,
    sha256 et signature du manifeste. 404 si la version ou la cible n'est pas
    publiee."""
    unknown = AgoraError(404, "binaire_inconnu",
                         why=f"No published binary for {target} in version {version}.",
                         what_to_do="Read GET /v2/onboarding/agora/versions.",
                         cibles=list(rules.TARGETS))
    if target not in rules.TARGETS or not rules.RE_VERSION.match(version):
        raise unknown
    folder = _folder(request) / version
    try:
        m = read_manifest(folder / rules.MANIFEST)
    except rules.InvalidManifest:
        m = None
    c = (m or {}).get("cibles", {}).get(target) if m and m["version"] == version else None
    if c is None:
        raise unknown
    file_name = folder / c["fichier"]
    if not file_name.is_file() or file_name.stat().st_size != c["taille"]:
        raise AgoraError(503, "binaire_abime",
                         why=f"The binary {target} {version} does not match its manifest.",
                         what_to_do="Republish this version with tools/agora-publier.")
    return FileResponse(file_name, media_type="application/octet-stream",
                        filename=c["fichier"],
                        headers={"X-Agora-Sha256": c["sha256"]})


@router.get("/api/v3/installer", response_class=PlainTextResponse, tags=["machines"])
async def install(request: Request,
                    os: Literal["unix", "windows"] = Query(
                        "unix", description="unix : Linux et macOS (sh) ; windows : "
                                            "PowerShell.")):
    """Le script d'amorcage, servi au premier telechargement : il prend le
    binaire de la machine dans la version courante, verifie son sha256, puis
    lance `agora installer`. Sans secret : le code d'installation se donne en
    argument du script, jamais dans l'URL. Linux et macOS :
    `curl -fsS <agora>/v2/installer | sh -s -- <code>`."""
    base = _base(request)
    try:
        m = _current(request)
    except AgoraError:
        m = None
    text_value = rules.script_windows(base, m) if os == "windows" else rules.script_unix(base, m)
    return PlainTextResponse(text_value, media_type="text/plain; charset=utf-8",
                             headers={"Cache-Control": "no-store"})
