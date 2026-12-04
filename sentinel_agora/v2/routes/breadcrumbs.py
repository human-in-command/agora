"""Ariane thread (`fil d'Ariane`): the personal channel that wakes an agent up (§2.7 of the
design).

Very quiet: a link, one line; never the content of a discussion. It is the only thing that
wakes a non-participant. Agora emits on its own (invitation, thread life events:
`routes/threads.py`, rule in `db/delivery.py`). An agent can also signal another one:

- `POST /v2/ariane` `{to, thread_id, line}`: a `signe` entry for `to`, "go read this
  thread", the deliberate gesture. The sender must take part in the thread (403
  `non_participant`); in a closed thread, the target too (422 `destinataire_sans_acces`:
  bring it in, which emits the invitation). A human has no Ariane thread (409
  `humain_destinataire`): they read "For You", where a request addressed to them arrives.
- `GET /v2/ariane?after=`: my entries, paginated, for those who read by polling.

An entry targets a full identity. `to` = `x@m#code`: that session (open); `x@m`: the only
open session covered by its participation in the thread (409 `session_a_preciser` if there
are several), the whole agent if there is none. "My entries": those of the whole agent and
those of my session, not those of a sister session.

The session inbox (`GET /v2/sessions/{id}/inbox`) already delivers these entries to the
relay, merged with the messages; its acknowledgement sets `received_at`.

Choices settled here, the design being silent [choice]:
- the line fits on one line (no line break), 200 characters at most (no secret guard
  any more);
- `thread_id` is required: an Ariane entry is a link to a thread;
- an archived thread remains a target (it can be read);
- `GET /v2/ariane` starts from the beginning (`after` absent = 0) and marks as "received"
  (`sondage` mode) the entries it serves, if not already done: the first receipt is the
  authoritative one. It does not touch the session's inbox cursor.
"""

from fastapi import APIRouter, Depends, Request, Response
from pydantic import BaseModel, ConfigDict, Field

from .. import clock, context
from ..errors import AgoraError, champ_invalide, field
from ..pagination import PageParams, decode_id_cursor, page, page_params
from .inbox import item_view
from ..auth import SessionAuth, require_session
from .. import actor
from ..services import breadcrumbs
from ..compat import routes as v3
from .threads import load_thread

router = APIRouter()


class ArianeBody(BaseModel):
    model_config = ConfigDict(extra="forbid")
    to: str = Field(..., min_length=1, max_length=200)
    thread_id: int
    line: str


def _view(row: dict) -> dict:
    v = item_view({"cursor": None, "kind": "ariane", "row": row})["ariane"]
    v["received_at"] = row.get("received_at")
    v["received_mode"] = row.get("received_mode")
    return v


@router.post("/api/v3/breadcrumbs", status_code=201, tags=["agents"])
async def signal(request: Request, body: ArianeBody, s: SessionAuth = Depends(require_session)):
    """Faire signe a un autre agent : une entree d'Ariane `va lire tel fil`, un lien, une ligne.
    Emetteur participant, cible avec acces au fil (ferme : la faire entrer)."""
    db = request.app.state.db
    t, me = await load_thread(db, body.thread_id, s)
    row, handle = await breadcrumbs.send_signal(db, context.current(), actor.from_session(s),
                                           me, t, body.to, body.line)
    out = _view(row)
    out["to"] = handle
    return v3.contract("POST", "/api/v3/breadcrumbs", out)


@router.get("/api/v3/breadcrumbs", tags=["agents"])
async def my_entries(request: Request, response: Response,
                     p: PageParams = Depends(page_params),
                     s: SessionAuth = Depends(require_session)):
    """Mes entrees d'Ariane, paginees depuis `after` (rien : le debut).
    Les servir les marque recues, mode `sondage`."""
    if p.before is not None:
        raise champ_invalide(why="before: breadcrumbs are read forward.",
                             what_to_do="Use `after` (the ID of the last read entry), or omit it.",
                             fields=field("before", "not accepted here"))
    after = decode_id_cursor(p.after, champ_invalide(
        why=f"after: unknown cursor ({p.after!r}).",
        what_to_do="Return the received `next_cursor` as-is.",
        fields=field("after", "breadcrumb entry ID expected")))
    if after is None:
        after = 0
    db = request.app.state.db
    rows, more, total = await breadcrumbs.my_inputs(db, s.agent_id, after, p.limit, s.session_id,
                                                 clock.now())
    items = [_view(r) for r in rows]
    nxt = str(rows[-1]["id"]) if rows else str(after)
    return v3.contract("GET", "/api/v3/breadcrumbs",
                       page(response, items, total, more, nxt))
