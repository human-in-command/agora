"""`GET /v2/health` (no token), same doctrine as in v1 (§2.8).

- Without a parameter: the database answers (schema read) AND accepts a real write (a row
  inserted then erased, committed to disk). 503 if the write fails: a naive client only reads
  the status. The write is redone at most once a minute (`write_checked_at` says when); a
  failure is not cached, `deep` always probes again.
- `?deep=true` (with the operator token only, 401 without a token, 403 for another one):
  in addition, the real path of the foundation is exercised end to end with the production
  code, not a copy: a throwaway machine receives a token through
  `machines.create_with_token` (the code of `admin amorcer`), that token is authenticated by
  `auth.authenticate` (the code of every protected route), then everything is erased.

No ROLLBACK around a real write: what must be proven is that a COMMIT goes through. The
write lock of `Database` prevents another call's write from falling into the probe's
transaction.

The probes themselves live in `services/sante.py`: the route validates the input, calls ONE
service and returns the view.
"""

from fastapi import APIRouter, Query, Request
from fastapi.responses import JSONResponse

from .. import auth
from ..compat import routes as v3
from ..errors import AgoraError
from ..services import health as health_checks

router = APIRouter()

PATH = "/api/v3/health"


@router.get(PATH, tags=["operateur"])
async def health(request: Request, deep: bool = Query(False)):
    """L'etat du service, sans jeton : la base lit et ecrit vraiment.
    `?deep=true` exerce en plus le socle de bout en bout, avec le jeton
    operateur seulement : il ecrit. `schema` et `machines_count`
    seulement avec le jeton operateur."""
    db = request.app.state.db
    # The token, if given, opens the detail (`schema`, `machines_count`); without a token, the
    # route answers without it.
    m = await auth.require_machine(request) if deep or request.headers.get(auth.HEADER) \
        else None
    if deep and not health_checks.deep_allowed(m):
        raise AgoraError(
            403, "pas_operateur",
            why="`deep=true` creates and deletes a test machine and token: it is restricted "
                "to the operator token.",
            what_to_do="Without parameters, the probe responds without a token; the deep "
                       f"check requires the operator token in `{auth.HEADER}`.")
    body, code = await health_checks.etat(db, deep, health_checks.deep_allowed(m))
    return JSONResponse(status_code=code, content=v3.contract("GET", PATH, body))
