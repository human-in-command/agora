"""The "Reconnect" flow of a machine's tool, between the "For You" card and the
machine's connector. The rule is pure (`domain/reconnect.py`); here, the
state of the flows.

**In memory only**, never in the database: the authorization code pasted by the
human only exists in this module, from its send until the connector takes it
(it is erased at that instant), and never goes out to the interface, a message,
a thread or the log. Agora runs in a single process (`__main__`, uvicorn): a
restart loses the flows in progress, the connector then abandons the login
(nothing to resume: a code is only used once).

One flow at a time per machine (key: `machine_id`). The human: `demarrer`,
`vue`, `coller`, `annuler` (machine owner only: another user does not see that
a flow exists: 404). The connector: `attendre_poste` (long wait) and
`rendre_poste`.
"""

from __future__ import annotations

import secrets
import time
from dataclasses import dataclass, field
from datetime import timedelta
from typing import Awaitable, Callable, Optional

from .. import shutdown, clock
from ..db import tool_connection as cdb
from ..domain import tool_connection as dco
from ..domain import reconnect as dr
from ..errors import AgoraError

WAIT_MAX_S = 30.0
STEP_S = 0.5


@dataclass
class Stream:
    id: str
    machine_id: int
    machine: str
    outil: str
    user_id: int
    carte: int
    etape: str = dr.REQUEST
    step_start: float = field(default_factory=time.monotonic)
    url: Optional[str] = None
    code_utilisateur: Optional[str] = None
    attend_code: bool = False
    message: Optional[str] = None
    # The pasted code: only between `coller` and the machine taking it.
    code: Optional[str] = field(default=None, repr=False)
    finished_at: Optional[float] = None


_stream: dict[int, Stream] = {}


def _pass_on(f: Stream, etape: str, message: Optional[str] = None) -> None:
    f.etape, f.step_start = etape, time.monotonic()
    if message is not None:
        f.message = message
    if etape in dr.FINISHED:
        f.code, f.finished_at = None, f.step_start


def _purge() -> None:
    """A due step expires its flow; a flow finished for GARDE_FINI_S is forgotten."""
    t = time.monotonic()
    for mid, f in list(_stream.items()):
        if f.etape in dr.IN_PROGRESS and t >= dr.deadline(f.etape, f.step_start, f.outil):
            _pass_on(f, dr.EXPIRE, dr.expiry_cause(f.etape))
        elif f.finished_at is not None and t - f.finished_at >= dr.KEEP_FINISHED_S:
            del _stream[mid]


def _deadline_iso(f: Stream) -> Optional[str]:
    if f.etape not in dr.IN_PROGRESS:
        return None
    remaining = max(0.0, dr.deadline(f.etape, f.step_start, f.outil) - time.monotonic())
    return clock.format_dt(clock.now_dt() + timedelta(seconds=remaining))


def seen(f: Stream) -> dict:
    """What the human sees: never the code."""
    return {"id": f.id, "outil": f.outil, "outil_nom": dco.tool_name(f.outil),
            "machine": f.machine, "carte": f.carte, "etape": f.etape,
            "fini": f.etape in dr.FINISHED, "url": f.url, "code_utilisateur": f.code_utilisateur,
            "attend_code": f.attend_code, "message": f.message, "expire_le": _deadline_iso(f)}


def _not_found(flux_id: str) -> AgoraError:
    return AgoraError(404, "inconnu", why=f"Unknown reconnection {flux_id} (finished long ago, "
                      "Agora restarted, or not yours).",
                      what_to_do="Restart reconnection from the For you card.",
                      resource="reconnexion", id=flux_id)


def _is_own(user_id: Optional[int], flux_id: str) -> Stream:
    _purge()
    for f in _stream.values():
        if f.id == flux_id and user_id is not None and f.user_id == user_id:
            return f
    raise _not_found(flux_id)


def du_poste(machine_id: int, outil: str, user_id: Optional[int]) -> Optional[dict]:
    """The flow of this card, for "For You" (to the owner only)."""
    _purge()
    f = _stream.get(machine_id)
    if f is None or f.outil != outil or f.user_id != user_id:
        return None
    return seen(f)


# -- the human
# -----------------------------------------------------------------------------

async def start(db, *, user_id: Optional[int], carte: int) -> dict:
    """Start the reconnection of the cut-off tool shown by card `carte` (an open
    `outil_deconnecte` action). Refusals: unknown card, closed or someone
    else's machine (404), a tool the connector cannot reconnect (409
    `reconnexion_impossible`), another flow in progress on this machine (409
    `reconnexion_en_cours`). The same click on the same card during a flow in
    progress returns that flow.
    """
    r = await cdb.open_card(db, carte)
    if r is None or user_id is None or r["proprietaire"] != user_id:
        raise AgoraError(404, "inconnu", why=f"No open outage card #{carte} on your hosts.",
                         what_to_do="Reload For you: the connection may already be back.",
                         resource="carte", id=carte)
    if not r["parametres"].get("reconnexion") or not dr.reconnectable_tool(r["outil"]):
        raise AgoraError(409, "reconnexion_impossible",
                         why=f"The connector on {r['machine']} cannot reconnect "
                             f"{dco.tool_name(r['outil'])} (client too old, or tool not yet "
                             "supported).",
                         what_to_do=dco.instruction(r["outil"], r["machine"]))
    _purge()
    f = _stream.get(r["machine_id"])
    if f is not None and f.etape in dr.IN_PROGRESS:
        if f.carte == carte and f.user_id == user_id:
            return seen(f)
        raise AgoraError(409, "reconnexion_en_cours",
                         why=f"A reconnection is already in progress on {r['machine']}.",
                         what_to_do="Finish or cancel it before starting another one.")
    f = Stream(id=secrets.token_urlsafe(12), machine_id=r["machine_id"], machine=r["machine"],
             outil=r["outil"], user_id=user_id, carte=carte)
    _stream[r["machine_id"]] = f
    return seen(f)


def read_one(*, user_id: Optional[int], flux_id: str) -> dict:
    return seen(_is_own(user_id, flux_id))


def paste(*, user_id: Optional[int], flux_id: str, code: Optional[str]) -> dict:
    """The code shown by the sign-in page, for the login in progress on the
    machine. Kept in memory until the connector takes it.
    """
    f = _is_own(user_id, flux_id)
    if f.etape != dr.LINK or not f.attend_code:
        raise AgoraError(409, "pas_de_code_attendu",
                         why="This login is not expecting a code right now "
                             f"(step: {f.etape}).",
                         what_to_do="Restart reconnection from the card if it failed.")
    c = dr.readable_code(code)
    if c is None:
        # Never the code in the response: only what is wrong.
        raise AgoraError(422, "code_illisible",
                         why=f"The pasted code is not valid (empty, over {dr.CODE_MAX} "
                             "characters, or contains a space).",
                         what_to_do="Copy the full code using the button on the page and paste "
                                    "it as-is.")
    f.code = c
    _pass_on(f, dr.CODE)
    return seen(f)


def cancel(*, user_id: Optional[int], flux_id: str) -> dict:
    f = _is_own(user_id, flux_id)
    if f.etape in dr.IN_PROGRESS:
        _pass_on(f, dr.CANCELLED, "reconnexion annulée")
    return seen(f)


# -- the connector
# ------------------------------------------------------------------------

def _for_connector(f: Stream) -> dict:
    """What the connector receives; at the `code` step, the code, which this
    module forgets at once (`verification`).
    """
    out = {"id": f.id, "outil": f.outil, "etape": f.etape}
    if f.etape == dr.CODE and f.code is not None:
        out["code"] = f.code
        f.code = None
        _pass_on(f, dr.VERIFICATION)
    return out


async def wait_connector(machine_id: int, *, connu: Optional[str], wait_s: float,
                         is_disconnected: Optional[Callable[[], Awaitable[bool]]] = None) -> dict:
    """Long wait of the connector: `{flux: {id, outil, etape[, code]}}` as soon as
    the flow of its machine differs from `connu` (`<id>:<etape>`, what it knows
    of it), otherwise `{flux: …}` unchanged after `attendre_s`; `{flux: null}`
    without a flow. The code is only returned once.
    """
    end_time = time.monotonic() + max(0.0, min(wait_s, WAIT_MAX_S))
    while True:
        _purge()
        f = _stream.get(machine_id)
        sig = f"{f.id}:{f.etape}" if f is not None else ""
        if f is not None and (sig != connu or f.etape == dr.CODE):
            if is_disconnected is not None and await is_disconnected():
                return {"flux": None}
            return {"flux": _for_connector(f)}
        if f is None and connu:
            return {"flux": None}
        if time.monotonic() >= end_time or await shutdown.attendre(STEP_S):
            return {"flux": {"id": f.id, "outil": f.outil, "etape": f.etape} if f else None}
        if is_disconnected is not None and await is_disconnected():
            return {"flux": None}


def hand_back_connector(machine_id: int, flux_id: str, *, etape: str, url: Optional[str] = None,
                 code_utilisateur: Optional[str] = None, attend_code: bool = False,
                 message: Optional[str] = None) -> dict:
    """The connector reports a step: `lien` (the address, checked), `fait` or
    `echoue` (`message`: what the card says about it). An off-topic report
    (flow finished, cancelled meanwhile): 409 `deja_fermee`, and the connector
    abandons the login.
    """
    _purge()
    f = _stream.get(machine_id)
    if f is None or f.id != flux_id:
        raise _not_found(flux_id)
    following = dr.following_connector(f.etape, etape, f.attend_code)
    if following is None:
        raise AgoraError(409, "deja_fermee", why=f"Reconnection at step {f.etape}: "
                         f"`{etape}` does not belong here.",
                         what_to_do="Abort the login in progress on the host.",
                         etape=f.etape)
    if following == dr.LINK:
        if not dr.allowed_link(f.outil, url):
            _pass_on(f, dr.FAILED, "le poste a rendu une adresse de connexion inattendue")
            raise AgoraError(422, "lien_refuse",
                             why="The login URL is not an https URL for the tool.",
                             what_to_do="Abort the login in progress on the host.")
        f.url, f.attend_code = url, bool(attend_code)
        f.code_utilisateur = (code_utilisateur or "")[:32] or None
        _pass_on(f, dr.LINK)
    else:
        _pass_on(f, following, (message or "")[:300] or None)
    return {"id": f.id, "etape": f.etape}
