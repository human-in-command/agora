"""Passkeys, in addition to the code: « Mes moyens de connexion » and sign-in by passkey.
Rules: `domain/passkeys.py`; WebAuthn ceremonies: `services/passkeys.py`.

- `GET  /v2/ui/facteurs`: the signed-in user's sign-in methods (their code, their passkeys:
  name, added, last use) and `passkeys_disponibles` (HTTPS under the passkey domain).
- `POST /v2/ui/passkeys/options` `{code, label?}`: adding a passkey asks for the code again
  (the user's decision), once, for this gesture; returns `{ceremonie, options}` for
  `navigator.credentials.create`.
- `POST /v2/ui/passkeys/enregistrer` `{ceremonie, credential}`: the passkey is verified and
  set; an alert enters "For You".
- `PATCH /v2/ui/passkeys/{id}` `{label}`: rename it (without code).
- `POST /v2/ui/passkeys/{id}/retirer` `{code}`: remove it (the code, again); never the last
  sign-in method; an alert in "For You".
- `POST /v2/ui/facteurs/alertes/{id}/vu`: the alert is seen.
- `POST /v2/ui/login/passkey/options` then `POST /v2/ui/login/passkey/verifier`
  `{ceremonie, credential}`: WITHOUT a session, without any identifier to type; same per-IP
  attempt limit as the code, same log (`methode: passkey`), same cookie.

A wrong code asked again here answers 403 `code_faux` (not 401: the interface would lock
the screen again) and counts in the IP's attempt limit.
"""

import asyncio
import time
from typing import Any, Optional

from fastapi import APIRouter, Depends, Request
from fastapi.responses import JSONResponse
from pydantic import BaseModel, ConfigDict, Field

from ... import clock, context, interface
from ...compat import routes as v3
from ...auth import MachineAuth, require_operator, source_ip
from ...db.people import connexion as cdb
from ...db.people import organizations as odb
from ...domain import connexion as cx
from ...domain import passkeys as dp
from ...domain.refus import RefusDomaine
from ...errors import AgoraError
from ...services import passkeys as svc
from ...services import ui as ui_svc
from .access import interface_user, locked_error

router = APIRouter()


def _served(method: str, path: str, result):
    return v3.contract(method, "/api/v3/ui" + path, result)


NO_STORE = {"Cache-Control": "no-store"}


def ceremonies_of(app) -> dp.Ceremonies:
    c = getattr(app.state, "passkey_ceremonies", None)
    if c is None:
        c = app.state.passkey_ceremonies = dp.Ceremonies()
    return c


def _available(request: Request) -> bool:
    return svc.available_ones(context.current().interface, request.url.scheme,
                           request.url.hostname)


def _require_available(request: Request) -> None:
    if not _available(request):
        raise dp.unavailable(context.current().interface.passkey_rp_id)


def _client(request: Request) -> tuple[str, str, str]:
    ip = source_ip(request)[:cx.IP_MAX]
    return ip, cx.origine(ip), cx.navigateur(request.headers.get("user-agent"))


async def _ask_code_again(request: Request, user_id: int, code: Optional[str]) -> None:
    """The signed-in user's code, for this gesture only. Same lock, same per-IP attempt limit (and
    its identifier's net) as sign-in; a code from before the rule remains refused from the
    Internet.
    """
    db = request.app.state.db
    cfg = context.current().interface
    gate = interface.gate_of(request.app)
    ip, origine, _ = _client(request)
    compte = next((c for c in await cdb.accounts(db) if c.user_id == user_id), None)
    if compte is None:
        raise AgoraError(409, "code_non_defini", why="Your account has no access code.",
                         what_to_do="Set a code on the server first.")
    if cx.short_code_refusal(code, origine):
        raise cx.short_code_denial()
    async with gate.login_lock:
        limiter = await interface.limit_of(db, cfg, ip, compte.login)
        locked = limiter.lock(time.time(), ip, compte.login)
        if locked:
            raise locked_error(
                locked, f"Trop d'essais rates : le code est verrouille encore {locked} s.")
        ok = await asyncio.to_thread(interface.check_code, compte.facteur, code or "")
        if ok:
            limiter.succes(ip, compte.login)
        else:
            remaining, locked = limiter.failure(time.time(), ip, compte.login)
        await cdb.write_counters(db, limiter.a_ecrire(), clock.now())
    if not ok:
        await ui_svc.record_login_refusal(db, ip, clock.now())
        if locked:
            raise locked_error(locked, f"Wrong code. Too many failed attempts: locked for {locked} s.")
        raise AgoraError(403, "code_faux", why="Wrong code.",
                         what_to_do=f"{remaining} attempt(s) left before lockout.",
                         remaining=remaining)


# -- my sign-in methods ----------------------------------------------------------------------


@router.get("/api/v3/ui/auth-factors", tags=["interface"])
async def ui_factors(request: Request, op: MachineAuth = Depends(require_operator)):
    uid = interface_user(op)
    items = [dp.factor_view(f) for f in await cdb.factors(request.app.state.db, uid)]
    return JSONResponse(_served("GET", "/auth-factors", {
        "items": items, "passkeys_disponibles": _available(request),
        "domaine": context.current().interface.passkey_rp_id}), headers=NO_STORE)


class OptionsBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    code: str = Field(..., max_length=cx.CODE_MAX + 32)
    label: Optional[str] = Field(None, max_length=200)


@router.post("/api/v3/ui/passkeys/options", tags=["interface"])
async def ui_passkey_options(body: OptionsBody, request: Request,
                             op: MachineAuth = Depends(require_operator)):
    uid = interface_user(op)
    _require_available(request)
    await _ask_code_again(request, uid, body.code)
    db = request.app.state.db
    async with db.transaction() as con:
        u = await odb.user(con, uid)
    _, _, nav = _client(request)
    label = dp.libelle(body.label, _default_label(nav))
    key_value, defi = ceremonies_of(request.app).open_new(dp.INSCRIPTION, time.time(), user_id=uid,
                                                  label_=label)
    options = svc.options_inscription(context.current().interface, uid,
                                      u["email"] or u["login"], u["display_name"], defi,
                                      await cdb.credentials_of(db, uid))
    return JSONResponse(_served("POST", "/passkeys/options",
                                {"ceremonie": key_value, "options": options}), headers=NO_STORE)


def _default_label(navigateur: str) -> str:
    """« Chrome Windows » derived from the browser; « Passkey » failing that."""
    nav = next((n for n in ("Edge", "Firefox", "Chrome", "Safari") if n in navigateur), "")
    sys_ = next((s for s in ("Android", "iPhone", "iPad", "Windows", "Mac OS", "Linux")
                 if s in navigateur), "")
    return " ".join(x for x in (nav, sys_.replace("Mac OS", "macOS")) if x) or "Passkey"


class CeremonyBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    ceremony: str = Field(..., max_length=64)
    credential: dict[str, Any]


@router.post("/api/v3/ui/passkeys/register", status_code=201, tags=["interface"])
async def ui_register_passkey(body: CeremonyBody, request: Request,
                                 op: MachineAuth = Depends(require_operator)):
    uid = interface_user(op)
    _require_available(request)
    c = ceremonies_of(request.app).take(body.ceremony, dp.INSCRIPTION, time.time())
    if c.user_id != uid:
        raise dp.ceremony_unknown()
    cred_id, data = svc.check_registration(context.current().interface, body.credential,
                                             c.defi)
    ip, origine, nav = _client(request)
    try:
        fid = await cdb.set_passkey(request.app.state.db, uid, cred_id, data, c.libelle,
                                      clock.now(), ip=ip, origine=origine, navigateur=nav)
    except cdb.PasskeyAlreadyKnown:
        raise AgoraError(409, "passkey_deja_posee",
                         why="This passkey is already registered.",
                         what_to_do="Nothing to do: it is already active.") from None
    return _served("POST", "/passkeys/register", {"id": fid, "label": c.libelle})


class LabelBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    label: str = Field(..., max_length=200)


def _not_yours(factor_id: int) -> AgoraError:
    return AgoraError(404, "inconnu", why=f"No passkey {factor_id} belongs to you.",
                      what_to_do="Reload My sign-in methods.",
                      resource="passkey", id=factor_id)


@router.patch("/api/v3/ui/passkeys/{factor_id}", tags=["interface"])
async def ui_rename_passkey(factor_id: int, body: LabelBody, request: Request,
                              op: MachineAuth = Depends(require_operator)):
    uid = interface_user(op)
    label = dp.label_or_refusal(body.label)
    if not await cdb.rename_passkey(request.app.state.db, uid, factor_id, label):
        raise _not_yours(factor_id)
    return _served("PATCH", "/passkeys/{factor_id}", {"id": factor_id, "label": label})


class CodeBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    code: str = Field(..., max_length=cx.CODE_MAX + 32)


@router.post("/api/v3/ui/passkeys/{factor_id}/withdraw", tags=["interface"])
async def ui_remove_passkey(factor_id: int, body: CodeBody, request: Request,
                             op: MachineAuth = Depends(require_operator)):
    uid = interface_user(op)
    await _ask_code_again(request, uid, body.code)
    ip, origine, nav = _client(request)
    label = await cdb.remove_passkey(request.app.state.db, uid, factor_id, clock.now(),
                                      dp.can_remove, ip=ip, origine=origine, navigateur=nav)
    if label is None:
        raise _not_yours(factor_id)
    return _served("POST", "/passkeys/{factor_id}/withdraw", {"id": factor_id, "retiree": True})


@router.post("/api/v3/ui/auth-factors/alerts/{alert_id}/seen", tags=["interface"])
async def ui_factor_alert_seen(alert_id: int, request: Request,
                                op: MachineAuth = Depends(require_operator)):
    uid = interface_user(op)
    if not await cdb.mark_factor_alert_seen(request.app.state.db, alert_id, uid,
                                                clock.now()):
        raise AgoraError(404, "inconnu", why=f"No alert {alert_id} belongs to you.",
                         what_to_do="Re-read For you.", resource="alerte", id=alert_id)
    return _served("POST", "/auth-factors/alerts/{alert_id}/seen", {"ok": True})


async def pour_toi(db, op: MachineAuth) -> list[dict]:
    """Additions and removals of sign-in methods not seen yet, for "For You" (nothing outside the
    interface).
    """
    if op.kind != "interface" or op.user_id is None:
        return []
    return [{**r, "texte": dp.alert_text(r["action"], r["label"])}
            for r in await cdb.alerts_factors(db, op.user_id)]


# -- sign-in by passkey ----------------------------------------------------------------------


@router.post("/api/v3/ui/login/passkey/options", tags=["interface"])
async def ui_login_passkey_options(request: Request):
    _require_available(request)
    key_value, defi = ceremonies_of(request.app).open_new(dp.CONNECTION, time.time())
    return JSONResponse(_served("POST", "/login/passkey/options", {
        "ceremonie": key_value,
        "options": svc.connection_options(context.current().interface, defi)}), headers=NO_STORE)


@router.post("/api/v3/ui/login/passkey/verify", tags=["interface"])
async def ui_login_passkey(body: CeremonyBody, request: Request):
    _require_available(request)
    cfg = context.current().interface
    db = request.app.state.db
    gate = interface.gate_of(request.app)
    ip, origine, nav = _client(request)
    c = ceremonies_of(request.app).take(body.ceremony, dp.CONNECTION, time.time())
    cred_id = svc.identifier_of(body.credential)
    f = await cdb.passkey_by_credential(db, cred_id) if cred_id else None
    key_value = f["login"] if f else None
    async with gate.login_lock:
        limiter = await interface.limit_of(db, cfg, ip, key_value)
        locked = limiter.lock(time.time(), ip, key_value)
        if locked:
            raise locked_error(
                locked, f"Trop d'essais rates : l'interface est verrouillee encore {locked} s.")
        data = None
        if f is not None and f["state"] == "active":
            try:
                data = svc.check_connection(cfg, body.credential, c.defi, f)
            except RefusDomaine:
                data = None
        if data is None:
            remaining, locked = limiter.failure(time.time(), ip, key_value)
        else:
            limiter.succes(ip, key_value)
        await cdb.write_counters(db, limiter.a_ecrire(), clock.now())
    now = clock.now()
    if data is None:
        await ui_svc.record_login_refusal(db, ip, now)
        await cdb.log(db, at=now, ok=False, user_id=f["user_id"] if f else None, ip=ip,
                              origine=origine, navigateur=nav, methode=dp.PASSKEY)
        if locked:
            raise locked_error(locked, "Passkey refusée. Trop d'essais ratés : l'interface est "
                                      f"verrouillée {locked} s.")
        raise dp.passkey_rejected()
    await cdb.used_passkey(db, f["id"], data, now)
    new = cx.ip_nouvelle(ip, await cdb.known_ips(db, f["user_id"]))
    await cdb.log(db, at=now, ok=True, user_id=f["user_id"], ip=ip, origine=origine,
                          navigateur=nav, ip_nouvelle=new, methode=dp.PASSKEY)
    ck = interface.cookie_for(request.url.scheme, origine == "public", cfg)
    raw = await interface.open_new(db, f["user_id"], ck.ttl_s, False)
    resp = JSONResponse(_served("POST", "/login/passkey/verify", {
        "authenticated": True, "expires_in_s": ck.ttl_s,
        "user": {"login": f["login"], "display_name": f["display_name"], "code_court": False}}))
    interface.apply_cookie(resp, ck, raw)
    return resp
