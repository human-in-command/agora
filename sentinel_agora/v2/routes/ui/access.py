"""Access to the interface: the state of the lock (`GET /v2/ui/session`), sign-in and
sign-out. Per user: identifier and personal code, the identifier only being asked from two
accounts on. See `routes/ui/__init__.py` for the overview, `interface.py` for the code, the
cookie and the attempt limit.

Public HTTPS exposure: the cookie is decided per request (HTTPS behind a reverse proxy:
`__Host-`, Secure; 4 h session from a public IP); the attempt limit is per real IP and in
the database; every attempt goes into the log (`GET /v2/ui/connexions`), and a successful
sign-in from a new IP becomes an alert in "For You".

A code from before the rule (4 to 7 digits) is refused from a public IP (403
`code_trop_court`, neither derived nor counted); the safety net per instance and identifier
only applies outside the LAN and is forgotten after an hour without failure
(`domain/connexion.Limite`).

The LAN cookie (`agora_interface`, set over HTTP, without Secure) is no longer read from a
public IP: it can be captured on the local network and no longer replays over public HTTPS;
from the LAN, both names are still read (`interface.lire_cookie`).

The identifier typed is the account's e-mail address, or its login during the transition
(`domain/connexion.designer`). The per-identifier net counts under the login of the
designated account: the address and the login of the same account share its counter.
"""

import asyncio
import time
from typing import Optional

from fastapi import APIRouter, Depends, Query, Request
from fastapi.responses import JSONResponse
from pydantic import BaseModel, ConfigDict, Field

from ... import clock, context, interface, limits
from ...compat import routes as v3
from ...auth import MachineAuth, require_operator, source_ip
from ...db import identities
from ...db.people import connexion as cdb
from ...db.people import is_platform_admin
from ...db.people.reads import (PlatformAlreadyInstalled, initialize_platform,
                                      user_count)
from ...domain import connexion as cx
from ...domain.connexion import IdentifierRequired, identifier_required
from ...domain.people import valid_email
from ...errors import AgoraError, champ_invalide, field
from ...services import passkeys as passkeys_svc
from ...services import ui as ui_svc

router = APIRouter()


def _served(method: str, path: str, result):
    return v3.contract(method, "/api/v3/ui" + path, result)


DEFINE = ("Sur le serveur : python -m sentinel_agora.v2.admin --config agora.yaml "
           "code-interface --definir [--login <identifiant>] (le code se saisit au "
           "clavier, sans echo ; " + cx.CODE_RULE + ").")


@router.get("/api/v3/ui/session", tags=["interface"])
async def ui_session(request: Request):
    """`authenticated` ; `code_defined` : au moins un utilisateur a un code ;
    `login_required` : plusieurs en ont un, l'ecran demande l'identifiant ;
    `locked_for_s` : le verrou de l'instance et de l'IP de la requete ; `user` : qui est connecte, s'il est admin de plateforme
    (l'entree « Enrôlements » est la sienne) et si son code
    est d'avant la regle des 8 caracteres (`code_court`)."""
    db = request.app.state.db
    u = await interface.session_of(db, interface.read_cookie(request.cookies,
                                                             source_ip(request)))
    n = len(await cdb.accounts(db))
    setup_required = (await user_count(db)) == 0
    cfg = context.current().interface
    limiter = await interface.limit_of(db, cfg, source_ip(request), None)
    return _served("GET", "/session", {
                                   "authenticated": u is not None,
                                   "setup_required": setup_required,
                                   "lang": getattr(cfg, "lang", "fr"),
                                   "code_defined": n > 0,
                                   "login_required": identifier_required(n),
                                   "locked_for_s": limiter.lock(time.time(), source_ip(request), None),
                                   # The « Se connecter avec une passkey » button (HTTPS under the passkey domain only,
                                   # `services/passkeys.disponibles`).
                                   "passkeys": passkeys_svc.available_ones(cfg, request.url.scheme, request.url.hostname),
                                   "user": {"login": u["login"], "display_name": u["display_name"],
                                            "email": u.get("email"),
                                            "platform_admin": await is_platform_admin(db, u["user_id"]),
                                            "code_court": bool(u["code_court"])} if u else None,
                               })


class SetupBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    login: str = Field(..., min_length=2, max_length=63)
    email: str = Field(..., min_length=3, max_length=254)
    display_name: Optional[str] = Field(None, max_length=100)
    organization_name: Optional[str] = Field(None, max_length=100)
    personal_code: str = Field(..., max_length=cx.CODE_MAX + 32)


@router.post("/api/v3/ui/setup", status_code=201, tags=["interface"])
async def ui_setup(body: SetupBody, request: Request):
    """First-Run Setup : crée le premier compte administrateur, son
    organisation et son code d'accès sur une base vierge (`users == 0`), puis
    se désactive définitivement (409 `setup_deja_fait` dès que `users >= 1`)."""
    if request.headers.get(interface.HEADER) != "1":
        raise AgoraError(403, "interface_sans_entete",
                         why=f"This route is only accepted with the `{interface.HEADER}: 1` header.",
                         what_to_do="Use the web UI (site root, /).")
    limits.by_ip(request)
    db = request.app.state.db
    if (await user_count(db)) > 0:
        raise AgoraError(409, "setup_deja_fait",
                         why="This Agora instance is already initialized.",
                         what_to_do="Sign in with your access code or ask for an invitation.")
    login = body.login.strip().lower()
    if not identities.RE_NAME.match(login):
        raise champ_invalide("Identifiant invalide (2 à 63 caractères : minuscules, chiffres, tirets).",
                             "Choisir un identifiant simple, ex. alice.", field("login", "format"))
    adresse = valid_email(body.email)
    if adresse is None:
        raise champ_invalide("Adresse e-mail invalide.",
                             "Saisir une adresse de la forme nom@domaine.com.", field("email", "format"))
    if not cx.code_complies(body.personal_code):
        raise champ_invalide(f"Le code d'accès fait {cx.CODE_RULE}.",
                             "Choisir un code d'au moins 8 caractères.", field("personal_code", "format"))
    facteur = await asyncio.to_thread(interface.facteur, body.personal_code)
    now = clock.now()
    try:
        created = await initialize_platform(
            db, login, body.display_name, body.organization_name, adresse, facteur, now)
    except PlatformAlreadyInstalled:
        raise AgoraError(409, "setup_deja_fait",
                         why="This Agora instance is already initialized.",
                         what_to_do="Sign in with your access code.") from None
    cfg = context.current().interface
    ip = source_ip(request)[:cx.IP_MAX]
    origine = cx.origine(ip)
    nav = cx.navigateur(request.headers.get("user-agent"))
    await cdb.log(db, at=now, ok=True, user_id=created["user_id"], ip=ip,
                          origine=origine, navigateur=nav)
    c = interface.cookie_for(request.url.scheme, origine == "public", cfg)
    raw = await interface.open_new(db, created["user_id"], c.ttl_s, False)
    resp = JSONResponse(
        status_code=201,
        content=_served("POST", "/setup", {"authenticated": True, "expires_in_s": c.ttl_s,
                 "user": {"login": created["login"], "display_name": created["display_name"],
                          "email": created["email"], "platform_admin": True, "code_court": False},
                 "organization": created["organization"]}),
    )
    interface.apply_cookie(resp, c, raw)
    return resp


class LoginBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    code: str = Field(..., max_length=cx.CODE_MAX + 32)
    # Optional as long as only one user has a code. An e-mail address, or the login (the
    # transition).
    login: Optional[str] = Field(None, max_length=cx.IDENTIFIER_MAX)


def locked_error(locked: int, why: str) -> AgoraError:
    return AgoraError(429, "verrouille", why=why,
                      what_to_do="Wait for the lockout to end, then enter the code.",
                      headers={"Retry-After": str(locked)}, retry_after_s=locked)


@router.post("/api/v3/ui/login", tags=["interface"])
async def ui_login(body: LoginBody, request: Request):
    cfg = context.current().interface
    db = request.app.state.db
    gate = interface.gate_of(request.app)
    accounts = await cdb.accounts(db)
    if not accounts:
        raise AgoraError(409, "code_non_defini",
                         why="No UI access code is set on this instance.",
                         what_to_do=DEFINE)
    # The real IP (the one Caddy forwards, only believed from 127.0.0.1), its origin and the
    # browser, for the limit and the log.
    ip = source_ip(request)[:cx.IP_MAX]
    origine = cx.origine(ip)
    nav = cx.navigateur(request.headers.get("user-agent"))
    # A code from before the rule opens nothing from outside; refused before any derivation,
    # without counting an attempt.
    if cx.short_code_refusal(body.code, origine):
        raise cx.short_code_denial()
    # One attempt at a time (`Gate.login_lock`); scrypt (~50 ms) outside the loop, so that agents
    # do not wait for it.
    try:
        aimed = cx.designate(accounts, body.login)
    except IdentifierRequired:
        raise AgoraError(422, "identifiant_requis",
                         why="Multiple users have a code: the code alone does not "
                             "identify anyone.",
                         what_to_do="Enter your email address (or username) along with "
                                    "the code.") from None
    # The key of the per-identifier net: the login of the designated account (its address and its
    # login share one counter), otherwise what is being tried.
    key_value = aimed.login if aimed is not None else cx.canonical(body.login) or None
    async with gate.login_lock:
        limiter = await interface.limit_of(db, cfg, ip, key_value)
        locked = limiter.lock(time.time(), ip, key_value)
        if locked:
            raise locked_error(
                locked, f"Trop d'essais rates : l'interface est verrouillee encore {locked} s.")
        qui = await asyncio.to_thread(interface.authenticate, accounts, body.login, body.code)
        if qui is None:
            remaining, locked = limiter.failure(time.time(), ip, key_value)
        else:
            limiter.succes(ip, key_value)
        await cdb.write_counters(db, limiter.a_ecrire(), clock.now())
    now = clock.now()
    if qui is None:
        await ui_svc.record_login_refusal(db, ip, now)
        await cdb.log(db, at=now, ok=False, user_id=aimed.user_id if aimed else None,
                              ip=ip, origine=origine, navigateur=nav)
        if locked:
            raise locked_error(
                locked, f"Wrong code. Too many failed attempts: UI locked for {locked} s.")
        raise AgoraError(401, "code_faux", why="Wrong code.",
                         what_to_do=f"{remaining} attempt(s) left before lockout.",
                         remaining=remaining)
    new = cx.ip_nouvelle(ip, await cdb.known_ips(db, qui.user_id))
    await cdb.log(db, at=now, ok=True, user_id=qui.user_id, ip=ip, origine=origine,
                          navigateur=nav, ip_nouvelle=new)
    court = cx.short_code(body.code)
    c = interface.cookie_for(request.url.scheme, origine == "public", cfg)
    raw = await interface.open_new(db, qui.user_id, c.ttl_s, court)
    resp = JSONResponse(_served("POST", "/login", {
        "authenticated": True, "expires_in_s": c.ttl_s,
        "user": {"login": qui.login, "display_name": qui.display_name, "code_court": court}}))
    interface.apply_cookie(resp, c, raw)
    return resp


@router.post("/api/v3/ui/logout", tags=["interface"])
async def ui_logout(request: Request):
    # Sign-out reads like the rest (the LAN cookie is worth nothing from a public IP) and always
    # erases both names.
    await interface.close(request.app.state.db,
                           interface.read_cookie(request.cookies, source_ip(request)))
    resp = JSONResponse(_served("POST", "/logout", {"authenticated": False}))
    interface.clear_cookies(resp)
    return resp


# -- sign-in log ------------------------------------------------------------------------------------


def _line(r: dict) -> dict:
    return {"id": r["id"], "at": r["at"], "ok": bool(r["ok"]), "ip": r["ip"],
            "origine": r["origine"], "navigateur": r["navigateur"],
            "ip_nouvelle": bool(r["ip_nouvelle"]), "vu_at": r["vu_at"],
            "methode": r.get("methode") or "code",
            "login": r["login"], "display_name": r["display_name"]}


async def pour_toi(db, op: MachineAuth, request) -> dict:
    """The pieces of "For You" specific to sign-in: the "new IP" alerts of the signed-in user, and
    whether their session was opened with a short code. Nothing outside the interface. The
    whole request (the cookie that is read depends on the IP).
    """
    if op.kind != "interface" or op.user_id is None:
        return {"connexions_nouvelles": [], "code_court": False}
    u = await interface.session_of(db, interface.read_cookie(request.cookies,
                                                             source_ip(request)))
    court = bool(u and u["code_court"])
    command = ("python -m sentinel_agora.v2.admin --config agora.yaml code-interface "
                f"--definir --login {u['login']}") if court else None
    return {"connexions_nouvelles": [_line(r) for r in await cdb.alerts(db, op.user_id)],
            "code_court": court, **({"code_a_definir": command} if court else {})}


def interface_user(op: MachineAuth) -> int:
    if op.kind != "interface" or op.user_id is None:
        raise AgoraError(403, "interface_seulement",
                         why="The sign-in log can only be read from the UI by the "
                             "signed-in user.",
                         what_to_do="Use the UI (site root, /), Sign-ins menu.")
    return op.user_id


@router.get("/api/v3/ui/logins", tags=["interface"])
async def ui_logins(request: Request, limit: int = Query(100, ge=1, le=500),
                        op: MachineAuth = Depends(require_operator)):
    """Le journal des connexions a l'interface, le plus recent d'abord :
    heure, reussie ou non, IP reelle, origine (`lan`/`public`), navigateur,
    compte (`login`, null si l'essai n'en designait aucun), `ip_nouvelle`.
    L'admin de plateforme lit tout ; un autre utilisateur, ses lignes."""
    db = request.app.state.db
    uid = interface_user(op)
    include_all = await is_platform_admin(db, uid)
    rows = await cdb.journal(db, limit, None if include_all else uid)
    return _served("GET", "/logins", {"items": [_line(r) for r in rows], "tout": include_all})


@router.post("/api/v3/ui/logins/{login_id}/seen", tags=["interface"])
async def ui_login_seen(login_id: int, request: Request,
                           op: MachineAuth = Depends(require_operator)):
    """L'alerte « connexion depuis une IP nouvelle » est vue : elle quitte
    « Pour toi » (la ligne reste au journal)."""
    uid = interface_user(op)
    if not await cdb.mark_seen(request.app.state.db, login_id, uid, clock.now()):
        raise AgoraError(404, "inconnu", why=f"No sign-in alert {login_id} belongs to you.",
                         what_to_do="Re-read For you.", resource="connexion", id=login_id)
    return _served("POST", "/logins/{login_id}/seen", {"ok": True})
