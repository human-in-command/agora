"""Routes of the « Personnes » screen: organizations, teams, invitations. Interface only, on
behalf of the signed-in user (a machine token, operator included, has no access: managing
people is a human gesture). Rules: `domain/personnes.py`; gestures:
`services/personnes.py`. Out of reach: 404 (rule 9).

- `GET  /v2/ui/people`: one's organizations (members, teams; invitations if one manages
  them); for the platform admin, the others as name and counts.
- `POST /v2/ui/organizations` `{name}`: the platform admin creates an organization (and
  its « Général » team), without entering it.
- `POST /v2/ui/organizations/{org_id}/invitations` `{role, team_id?, label?, email}`:
  returns the code, that one time (`Cache-Control: no-store`).
- `POST /v2/ui/organizations/{org_id}/invitations/{invitation_id}/revoke`.
- `POST /v2/ui/organizations/{org_id}/teams` `{name}`.
- `POST /v2/ui/teams/{team_id}/members` `{login}`,
  `DELETE /v2/ui/teams/{team_id}/members/{login}`.
- `POST /v2/ui/organizations/{org_id}/leave`: leave (one's machines do not move);
  `DELETE /v2/ui/organizations/{org_id}/members/{login}`: an admin removes a member.
- `PATCH /v2/ui/organizations/{org_id}` `{name}`: an admin renames it.
- `POST /v2/ui/organizations/{org_id}/accounts/{login}/disable|enable`: an admin disables
  or re-enables the account of a member or removed member (rules:
  `domain/personnes.peut_desactiver`).
- `POST /v2/ui/invitations/preview` `{code}`: WITHOUT a session (header
  `X-Agora-Interface: 1`), the organization, role, address and proposed name of the
  invitation.
- `POST /v2/ui/invitations/accept` `{code, as_current_user?, login?, display_name?,
  personal_code?}`: WITHOUT a session; the guest chooses their display name and personal
  code (the login, if missing, is derived from the address), their account is created and
  they are signed in (cookie, like `POST /v2/ui/login`); `as_current_user`: the user already
  signed in joins with their account. The `X-Agora-Interface: 1` header is required (same
  protection as the interface's gestures). The personal code follows the rule of 8 characters
  at least; cookie and lifetime are those of sign-in, and the arrival goes into the sign-in
  log. The invitation is checked (read only) before any derivation of the personal code.

The invitation code lives only in request bodies and in the single response that creates
it: never in a URL (access logs keep the path), never in a refusal.
"""

import asyncio
from typing import Literal, Optional

from fastapi import APIRouter, Depends, Request
from fastapi.responses import JSONResponse
from pydantic import BaseModel, ConfigDict, Field

from .. import clock, context, interface
from ..compat import routes as v3
from ..auth import MachineAuth, require_machine, source_ip
from ..db.people import connexion as cdb
from ..domain import connexion as cx
from ..errors import AgoraError, champ_invalide, field
from ..services import people as svc
from ..services.machines import NO_STORE

router = APIRouter()


async def require_user(m: MachineAuth = Depends(require_machine)) -> MachineAuth:
    """The user signed in to the interface, or 403."""
    if m.kind != "interface" or m.user_id is None:
        raise AgoraError(403, "interface_seulement",
                         why="Managing people is an interface action on behalf of "
                             "the signed-in user.",
                         what_to_do="Use the web interface (site root, /), People screen. On the "
                                    "command line: python -m sentinel_agora.v2.admin organisation.")
    return m


class NameBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    name: str = Field(..., max_length=200)


class InvitationBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    role: Literal["owner", "admin", "member", "guest"] = "member"
    team_id: Optional[int] = None
    label: Optional[str] = Field(None, max_length=200)
    # Optional invitee email; if omitted, the invitee can join with a link and no email.
    email: Optional[str] = Field(None, max_length=300)


class LoginBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    login: str = Field(..., max_length=63)


class CodeBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    code: str = Field(..., max_length=40)


class AcceptBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    code: str = Field(..., max_length=40)
    as_current_user: bool = False
    login: Optional[str] = Field(None, max_length=63)
    display_name: Optional[str] = Field(None, max_length=200)
    email: Optional[str] = Field(None, max_length=300)
    personal_code: Optional[str] = Field(None, max_length=cx.CODE_MAX + 32)


@router.get("/api/v3/ui/people", tags=["interface"])
async def people(request: Request, u: MachineAuth = Depends(require_user)):
    """L'ecran Personnes de l'utilisateur connecte."""
    return v3.contract("GET", "/api/v3/ui/people", await svc.vue(request.app.state.db, u.user_id, clock.now()))


@router.post("/api/v3/ui/organizations", status_code=201, tags=["interface"])
async def create_organization(body: NameBody, request: Request,
                              u: MachineAuth = Depends(require_user)):
    """L'admin de plateforme cree une organisation."""
    return v3.contract("POST", "/api/v3/ui/organizations", await svc.new_organization(request.app.state.db, u.user_id, body.name,
                                        clock.now()))


@router.post("/api/v3/ui/organizations/{org_id}/invitations", status_code=201, tags=["interface"])
async def guest(org_id: int, body: InvitationBody, request: Request,
                 u: MachineAuth = Depends(require_user)):
    """Une invitation ; son code n'est rendu qu'ici, une fois."""
    out = await svc.invite_person(request.app.state.db, u.user_id, org_id, body.role, body.team_id,
                            body.label, clock.now(),
                            context.current().personnes.invitation_ttl_h, body.email)
    return JSONResponse(status_code=201, content=v3.contract("POST", "/api/v3/ui/organizations/{org_id}/invitations", out), headers=NO_STORE)


@router.post("/api/v3/ui/organizations/{org_id}/invitations/{invitation_id}/revoke",
             tags=["interface"])
async def revoke_invitation(org_id: int, invitation_id: int, request: Request,
                            u: MachineAuth = Depends(require_user)):
    """Retirer une invitation pas encore utilisee."""
    return v3.contract("POST", "/api/v3/ui/organizations/{org_id}/invitations/{invitation_id}/revoke", await svc.cancel_invitation(request.app.state.db, u.user_id, org_id,
                                         invitation_id, clock.now()))


@router.post("/api/v3/ui/organizations/{org_id}/teams", status_code=201, tags=["interface"])
async def create_team(org_id: int, body: NameBody, request: Request,
                      u: MachineAuth = Depends(require_user)):
    """Un admin de l'organisation cree une equipe."""
    return v3.contract("POST", "/api/v3/ui/organizations/{org_id}/teams", await svc.new_team(request.app.state.db, u.user_id, org_id, body.name,
                                  clock.now()))


@router.post("/api/v3/ui/teams/{team_id}/members", tags=["interface"])
async def add_team_member(team_id: int, body: LoginBody, request: Request,
                          u: MachineAuth = Depends(require_user)):
    """Ajouter un membre de l'organisation a une equipe."""
    return v3.contract("POST", "/api/v3/ui/teams/{team_id}/members", await svc.add_member_to_team(request.app.state.db, u.user_id, team_id,
                                           body.login, clock.now()))


@router.delete("/api/v3/ui/teams/{team_id}/members/{login}", tags=["interface"])
async def remove_team_member(team_id: int, login: str, request: Request,
                             u: MachineAuth = Depends(require_user)):
    """Retirer un membre d'une equipe."""
    return v3.contract("DELETE", "/api/v3/ui/teams/{team_id}/members/{login}", await svc.drop_team_member(request.app.state.db, u.user_id, team_id, login,
                                           clock.now()))


@router.post("/api/v3/ui/organizations/{org_id}/leave", tags=["interface"])
async def leave_organization(org_id: int, request: Request,
                             u: MachineAuth = Depends(require_user)):
    """Quitter une organisation ; les machines ne bougent pas."""
    return v3.contract("POST", "/api/v3/ui/organizations/{org_id}/leave", await svc.leave(request.app.state.db, u.user_id, org_id, clock.now()))


@router.delete("/api/v3/ui/organizations/{org_id}/members/{login}", tags=["interface"])
async def remove_member(org_id: int, login: str, request: Request,
                        u: MachineAuth = Depends(require_user)):
    """Un admin retire un membre de l'organisation."""
    return v3.contract("DELETE", "/api/v3/ui/organizations/{org_id}/members/{login}", await svc.drop_member(request.app.state.db, u.user_id, org_id, login,
                                    clock.now()))


@router.patch("/api/v3/ui/organizations/{org_id}", tags=["interface"])
async def rename_organization(org_id: int, body: NameBody, request: Request,
                              u: MachineAuth = Depends(require_user)):
    """Un admin de l'organisation la renomme."""
    return v3.contract("PATCH", "/api/v3/ui/organizations/{org_id}", await svc.change_organization_name(request.app.state.db, u.user_id, org_id, body.name,
                                           clock.now()))


@router.post("/api/v3/ui/organizations/{org_id}/accounts/{login}/disable", tags=["interface"])
async def disable_account(org_id: int, login: str, request: Request,
                          u: MachineAuth = Depends(require_user)):
    """Desactiver le compte d'un membre ou d'un membre
    retire ; il ne se connecte plus, ses sessions d'interface tombent."""
    return v3.contract("POST", "/api/v3/ui/organizations/{org_id}/accounts/{login}/disable", await svc.disable_member_account(request.app.state.db, u.user_id, org_id, login,
                                       clock.now()))


@router.post("/api/v3/ui/organizations/{org_id}/accounts/{login}/enable", tags=["interface"])
async def enable_account(org_id: int, login: str, request: Request,
                         u: MachineAuth = Depends(require_user)):
    """Reactiver un compte desactive."""
    return v3.contract("POST", "/api/v3/ui/organizations/{org_id}/accounts/{login}/enable", await svc.reactivate_account(request.app.state.db, u.user_id, org_id, login,
                                      clock.now()))


def _interface_header(request: Request) -> None:
    if request.headers.get(interface.HEADER) != "1":
        raise AgoraError(403, "interface_sans_entete",
                         why=f"This route is only accepted with header "
                             f"`{interface.HEADER}: 1`.",
                         what_to_do="Use the web interface (site root, /).")


@router.post("/api/v3/ui/invitations/preview", tags=["interface"])
async def preview_invitation(body: CodeBody, request: Request):
    """SANS session, ce que l'ecran d'arrivee montre avant
    de creer le compte (organisation, role, adresse, nom propose)."""
    _interface_header(request)
    out = await svc.invitation_preview(request.app.state.db, body.code, clock.now())
    return JSONResponse(v3.contract("POST", "/api/v3/ui/invitations/preview", out), headers=NO_STORE)


@router.post("/api/v3/ui/invitations/accept", tags=["interface"])
async def accept_invitation(body: AcceptBody, request: Request):
    """L'arrivee d'un invite (sans session), ou d'un
    utilisateur connecte qui rejoint avec son compte (`as_current_user`).
    `login` facultatif, tire de l'adresse s'il manque."""
    _interface_header(request)
    db = request.app.state.db
    config = context.current()
    if body.as_current_user:
        u = await interface.session_of(db, interface.read_cookie(request.cookies,
                                                                 source_ip(request)))
        if u is None:
            raise AgoraError(401, "interface_verrouillee",
                             why="No open session: joining with your account requires "
                                 "being signed in.",
                             what_to_do="Sign in, or create an account with the invitation.")
        return v3.contract("POST", "/api/v3/ui/invitations/accept", await svc.accept(db, body.code, clock.now(), user_id=u["user_id"]))
    # The invitation first (a read), the scrypt after.
    await svc.check_invitation(db, body.code, clock.now())
    if not cx.code_complies(body.personal_code):
        raise champ_invalide("The personal code must be at least 8 characters.",
                             "Choose a code of at least 8 characters (letters, digits, "
                             "spaces, punctuation), easy to remember.",
                             field("personal_code", "format"))
    facteur = await asyncio.to_thread(interface.facteur, body.personal_code)
    out = await svc.accept(db, body.code, clock.now(), login=body.login,
                             display_name=body.display_name, email=body.email, facteur=facteur)
    # The new account is signed in right away (same cookie as sign-in), and its arrival goes
    # into the log (its first IP is not an alert).
    ip = source_ip(request)[:cx.IP_MAX]
    origine = cx.origine(ip)
    await cdb.log(db, at=clock.now(), ok=True, user_id=out["user"]["id"], ip=ip,
                          origine=origine,
                          navigateur=cx.navigateur(request.headers.get("user-agent")))
    c = interface.cookie_for(request.url.scheme, origine == "public", config.interface)
    raw = await interface.open_new(db, out["user"]["id"], c.ttl_s)
    resp = JSONResponse(v3.contract("POST", "/api/v3/ui/invitations/accept", {
        **out, "authenticated": True, "expires_in_s": c.ttl_s}))
    interface.apply_cookie(resp, c, raw)
    return resp
