"""`POST /v2/enroll` and `POST /v2/enroll/token`: no token (§2.3, §4).

"Device code" flow of RFC 8628, without Authlib (design decision):
1. the machine asks (`/enroll`) and receives a `device_code` (which it keeps) and a short
   `user_code` (which it tells the user);
2. it polls (`/enroll/token`) every `interval` s;
3. the operator approves (`/v2/admin/enrollments/{code}/approve`);
4. at the next poll, the token is **generated**, only its fingerprint is stored, and it is
   returned a single time.

The errors of `/enroll/token` carry the RFC names (§3.5), with status 400; the body follows
the common envelope (`why`, `what_to_do`). The token goes through no log: no access log,
and nothing is logged here.

The decision (validations, request limit, retry on code collision, RFC 8628 polling) lives
in `services/machines.py`: this route only reads the request and sets the HTTP response.

Both routes need no token and are limited per real IP (`limites.py`): polling and the
installation code check share one call budget per window.
"""

from typing import Literal

from fastapi import APIRouter, Request
from fastapi.responses import JSONResponse
from pydantic import BaseModel, Field

from .. import auth, clock, context, limits
from ..compat import routes as v3
from ..services import machines
from .installation import current_publication_key

router = APIRouter()

# The machine will belong to the named account, which alone approves the code.
VERIFICATION = ("to be approved by the named account in its Enrollments view: the machine "
                "will belong to that account")


class EnrollBody(BaseModel):
    machine: str
    kind: Literal["machine", "application"] = "machine"
    # The account the machine will belong to; only that account approves (409 `compte_different`
    # otherwise).
    account: str = Field(..., min_length=1, max_length=63)


class TokenBody(BaseModel):
    device_code: str


@router.post("/api/v3/enroll", status_code=201, tags=["machines"])
async def enroll(body: EnrollBody, request: Request):
    db = request.app.state.db
    cfg = context.current().enroll
    ip = auth.source_ip(request)
    now = clock.now()
    data = await machines.ask(db, cfg, body.machine, body.kind, body.account, ip, now)
    return JSONResponse(status_code=201, headers=machines.NO_STORE,
                        content=v3.contract("POST", "/api/v3/enroll",
                                            {**data, "verification": VERIFICATION}))


@router.post("/api/v3/enroll/token", tags=["machines"])
async def token(body: TokenBody, request: Request):
    """Le sondage (etape 2) : decision, remise du jeton si approuve. Les
    erreurs portent les noms de la RFC 8628 §3.5 (400) ; `interval` est le
    delai a attendre avant le prochain sondage (`slow_down` l'augmente).
    Limitee par IP reelle comme `verifier`
    (`enroll.sans_jeton_max_par_ip` appels sur `enroll.sans_jeton_fenetre_s`
    s, `limites.py`) — un sondage legitime (un appel toutes les 5 s par code)
    passe loin sous le plafond."""
    limits.by_ip(request)
    db = request.app.state.db
    ip = auth.source_ip(request)
    now = clock.now()
    data = await machines.conclude_poll(db, body.device_code, ip, now)
    out = {**data, "token_file": auth.TOKEN_FILE_HINT}
    bucket_key = current_publication_key()
    if bucket_key:
        out["cle_publication"] = bucket_key
    return JSONResponse(status_code=200, headers=machines.NO_STORE,
                        content=v3.contract("POST", "/api/v3/enroll/token", out))
