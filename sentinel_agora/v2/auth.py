"""v2 authentication: one token per machine, in `X-Agora-Token`.

- The token: `agora2-` + 32 `token_urlsafe` bytes. The database keeps only its
  sha-256 hash (`machine_tokens.token_hash`); the clear text only exists in the
  machine's file (0600).
- Required everywhere, except `POST /v2/enroll*` and `GET /v2/health` (§2).
- Three 401 refusals, each recorded in `auth_refusals` (aggregated):
  `sans_jeton`, `jeton_inconnu`, `jeton_revoque`. The token of a machine whose
  owner is deactivated (`users.state = suspended`) is refused with 403
  `compte_desactive` (recorded too), without revoking anything: reactivated,
  the same token is valid again. Long waits already open drop at deactivation
  (`couper_compte`, `deconnexion`). An operator token coming from a public IP is
  refused with 403 `operateur_hors_lan` (recorded too); it only serves on the
  server host.
- Lookup is by hash: the database never compares clear text, and the sha-256
  hash of a random 256-bit token cannot be guessed from response time.
- `X-Agora-Session` is the identity session.
- Without a token, the web interface cookie (`interface.py`) counts as operator,
  with the header `X-Agora-Interface: 1`; the token wins if present.
- **On whose behalf**: `MachineAuth.user_id` is the user on whose behalf the
  caller acts: the owner of the token's machine (the `operateur` machine acts on
  behalf of its own), or the user signed in to the interface. For the interface,
  `machine` carries their login: the actions the operator signs with its name
  (`decided_by`, `revoked_by`, author of a preset…) are signed by the user, no
  longer "interface".
- **`SessionAuth`**: the caller's session, derived from `X-Agora-Session`
  (number or short code) by `require_session`/`require_session_or_operator`.
"""

import hashlib
import secrets
from dataclasses import dataclass
from typing import Awaitable, Callable, Optional

from fastapi import Depends, Request

from .compat import wiring
from . import clock, doc_declaration, interface
from .db import identities, machines
from .domain.connexion import origine
from .domain.session import Session
from .errors import AgoraError

PREFIX = "agora2-"
HEADER = "X-Agora-Token"
TOKEN_FILE_HINT = "~/.agora/token"

# The machine belongs to whoever creates the code (or approves the short code):
# everyone enrolls it from their own account. The short code
# (`agora enroler --compte`) is only approved by the platform admin
# (`/v2/admin/enrollments/{code}/approve`); any other account goes through
# "Install this machine".
_ENROLL = ("Enroll the machine from YOUR account: `agora install` with the code of the \"Install this machine\""
           " button of your Machines view. `agora enroll --account <identifier>` (short code) only serves the"
           " platform admin, the only one to approve these codes. Never paste a token in a message.")


@dataclass
class MachineAuth:
    machine_id: int
    machine: str
    kind: str
    is_operator: bool
    token_id: int
    # The user on whose behalf the caller acts (see above); None only outside a
    # request (tests that build the caller).
    user_id: Optional[int] = None
    user_login: Optional[str] = None
    user_name: Optional[str] = None


def generate_token() -> str:
    return PREFIX + secrets.token_urlsafe(32)


def fingerprint(token: str) -> str:
    return hashlib.sha256(token.strip().encode()).hexdigest()


def source_ip(request: Request) -> str:
    return request.client.host if request.client else "-"


def refus_operateur_public(is_operator: bool, ip: str) -> Optional[AgoraError]:
    """An operator token is only accepted from the LAN (loopback, a container
    of the server, the home network: `domain/connexion.origine`); from a public
    or unreadable IP it is refused: stolen, it would administer nothing from
    the Internet. The interface cookie is not concerned
    (`interface_operator`)."""
    if not is_operator or origine(ip) == "lan":
        return None
    return AgoraError(
        403, "operateur_hors_lan",
        why="The operator token is accepted only from the server itself or the local network; this request"
            " comes from a public address.",
        what_to_do="Use the operator token on the server only. From outside, go through the interface (site"
                   " root, /) or through the machine's token.")


def refus_compte_desactive(is_operator: bool, user_state: Optional[str],
                           machine: str) -> Optional[AgoraError]:
    """The machine's owner is deactivated: their machines and agents stop
    until an admin reactivates them. Nothing is revoked: the same token is valid
    again on reactivation. The operator token is never concerned (its owner, the
    platform admin, cannot be deactivated)."""
    if is_operator or user_state != "suspended":
        return None
    return AgoraError(
        403, "compte_desactive",
        why=f"The owner account of `{machine}` was deactivated by an admin of its organization: its machines and"
            " agents are stopped as long as it is. Nothing was revoked nor deleted.",
        what_to_do="Ask an admin of the organization to reactivate the account (People screen); the machine"
                   " then resumes on its own, with the same token, without enrolling again.",
        machine=machine)


# The accounts deactivated by this process since it started. A new request reads
# the state in the database (`authenticate`); this register only serves to drop
# the long waits opened BEFORE deactivation (their token was read at opening),
# without one more request per round.
_comptes_coupes: set[int] = set()


def couper_compte(user_id: int) -> None:
    _comptes_coupes.add(user_id)


def rendre_compte(user_id: int) -> None:
    _comptes_coupes.discard(user_id)


def deconnexion(request: Request, m: "MachineAuth") -> Callable[[], Awaitable[bool]]:
    """The "client gone" callback of a long wait (`est_deconnecte`): true if
    the client closed the connection, or if the machine's owner has just been
    deactivated: the wait then returns as for a client that left, and the next
    call receives `compte_desactive`."""
    async def parti() -> bool:
        if not m.is_operator and m.user_id in _comptes_coupes:
            return True
        return await request.is_disconnected()
    return parti


def _recouvrement_s() -> int:
    from . import context
    return context.current().poste.rotation_recouvrement_s


async def authenticate(db, token: str, source_ip: str) -> MachineAuth:
    """The heart of the check, without FastAPI (the health probe calls it
    too)."""
    now = clock.now()
    token = (token or "").strip()
    if not token:
        await machines.note_refusal(db, "sans_jeton", "-", source_ip, now)
        raise AgoraError(
            401, "sans_jeton",
            why=f"Every Agora v2 request carries the machine's token in the `{HEADER}` header.",
            what_to_do=(f"Send the content of the machine's token file ({TOKEN_FILE_HINT}, or $AGORA_TOKEN_FILE)"
                        f" in `{HEADER}`. No file: {_ENROLL}"))
    row = await machines.find_token(db, fingerprint(token))
    if row is None:
        await machines.note_refusal(db, "jeton_inconnu", "-", source_ip, now)
        raise AgoraError(
            401, "jeton_inconnu",
            why="This token matches no machine enrolled on this instance (truncated file, v1 token, or token of"
                " another instance).",
            what_to_do=(f"Check that the file contains a single line starting with `{PREFIX}`. Otherwise: {_ENROLL}"))
    if row["revoked_at"] is not None and await machines.overlap_valid(
            db, row, clock.now_dt(), _recouvrement_s()):
        # A token that rotation just replaced is still valid for the time of the overlap
        # (`domain/rotation.py`).
        row = {**row, "revoked_at": None}
    if row["revoked_at"] is not None:
        await machines.note_refusal(db, "jeton_revoque", row["machine"], source_ip, now)
        raise AgoraError(
            401, "jeton_revoque",
            why=f"The token of `{row['machine']}` was revoked on {row['revoked_at']} ({row['revoked_reason']}"
                "). It will no longer be accepted.",
            what_to_do=f"Enroll the machine again. {_ENROLL}",
            machine=row["machine"], revoked_at=row["revoked_at"])
    refus = refus_operateur_public(bool(row["is_operator"]), source_ip)
    if refus is not None:
        await machines.note_refusal(db, "operateur_hors_lan", row["machine"], source_ip, now)
        raise refus
    refus = refus_compte_desactive(bool(row["is_operator"]), row["user_state"], row["machine"])
    if refus is not None:
        await machines.note_refusal(db, "compte_desactive", row["machine"], source_ip, now)
        raise refus
    await machines.touch_token(db, row["token_id"], now, source_ip)
    return MachineAuth(machine_id=row["machine_id"], machine=row["machine"], kind=row["kind"],
                       is_operator=bool(row["is_operator"]), token_id=row["token_id"],
                       user_id=row["user_id"], user_login=row["user_login"],
                       user_name=row["user_name"])


async def require_machine(request: Request) -> MachineAuth:
    """FastAPI dependency: the token's machine, or 401. Without a token, the
    interface cookie gives the operator's rights; from a public IP, only the
    `__Host-` name (`interface.lire_cookie`)."""
    token = request.headers.get(HEADER, "")
    if not token.strip() and interface.read_cookie(request.cookies, source_ip(request)):
        operator = await interface_operator(request)
        wiring.note_machine(request, wiring.WEB_INTERFACE)  # never the person's login
        return operator
    machine = await authenticate(request.app.state.db, token, source_ip(request))
    wiring.note_machine(request, machine.machine)
    return machine


async def interface_operator(request: Request) -> MachineAuth:
    """The interface operator: valid cookie AND header `X-Agora-Interface`
    (see `interface.py`), on behalf of the session's user (`machine` carries
    their login). No machine in the database: `machine_id` and `token_id` are 0,
    and the operator never has an agent session."""
    if request.headers.get(interface.HEADER) != "1":
        raise AgoraError(
            403, "interface_sans_entete",
            why=f"The interface cookie is accepted only with the `{interface.HEADER}: 1` header (protection"
                " against forged requests).",
            what_to_do=f"Go through the interface (site root, /). An agent uses the token of its machine in `{HEADER}"
                       "`.")
    u = await interface.session_of(request.app.state.db,
                                   interface.read_cookie(request.cookies, source_ip(request)))
    if u is None:
        raise AgoraError(
            401, "interface_verrouillee",
            why="The interface session is absent, expired, or the code changed.",
            what_to_do="Unlock the interface with the code (site root, /).")
    return MachineAuth(machine_id=0, machine=u["login"], kind="interface",
                       is_operator=True, token_id=0, user_id=u["user_id"],
                       user_login=u["login"], user_name=u["display_name"])


async def require_operator(m: MachineAuth = Depends(require_machine)) -> MachineAuth:
    if not m.is_operator:
        raise AgoraError(
            403, "pas_operateur",
            why=f"`{m.machine}` is not an operator machine; this gesture is reserved to it.",
            what_to_do="Ask Agora's administrator, who holds the machine's operator token.",
            machine=m.machine)
    return m


# -- the caller's session (`SessionAuth` and its `require_session*` dependencies
# belong to the authentication base, like `MachineAuth`) --

SESSION_HEADER = "X-Agora-Session"

_DECLARE = doc_declaration.reminder_declaration()


@dataclass
class SessionAuth:
    """The caller's session. For the operator
    (`require_session_or_operator`), `session_id`, `agent_id` and `row` are
    None: it is not an identity."""
    machine: MachineAuth
    session_id: Optional[int]
    agent_id: Optional[int]
    row: Optional[Session]


def operator_without_session(m: MachineAuth) -> AgoraError:
    return AgoraError(
        403, "operateur_sans_session",
        why=f"`{m.machine}` holds the operator token: the operator has no session, and an agent never holds the"
            " operator right (otherwise it would read every closed thread).",
        what_to_do="An agent declares its session with the token of its own machine (~/.agora/jeton, enrolled"
                   " by `agora install`), never with the operator token. The operator acts without a session,"
                   " with its token alone.",
        machine=m.machine)


async def require_session(request: Request,
                          m: MachineAuth = Depends(require_machine)) -> SessionAuth:
    """The session of `X-Agora-Session`, its number OR short code, which must
    belong to an identity of the token's machine (otherwise 401
    `session_etrangere`) and be open (otherwise 409 `session_terminee`, with
    `successor` if it was relaunched). Never with an operator token (403
    `operateur_sans_session`). Every call marks it as seen (`last_seen_at`)."""
    return await _session_of(request, m, touch=True)


async def _session_of(request: Request, m: MachineAuth, touch: bool) -> SessionAuth:
    if m.is_operator:
        raise operator_without_session(m)
    db = request.app.state.db
    raw = request.headers.get(SESSION_HEADER, "").strip()
    if raw.isdigit():
        sid, row = int(raw), await identities.get_session(db, int(raw))
    elif identities.RE_SESSION_CODE.match(raw):
        row = await identities.get_session_by_code(db, raw)
        sid = row.id if row else -1
    else:
        raise AgoraError(
            401, "sans_session",
            why=f"This route acts on behalf of a session: the `{SESSION_HEADER}` header is missing, or is"
                " neither a session number nor a short code (5 letters).",
            what_to_do=f"Send in `{SESSION_HEADER}` the number or the short code of the session (on the command"
                       f" side: -s <code>; agora whoami gives them). {_DECLARE}")
    now = clock.now()
    if row is None or row.machine_id != m.machine_id:
        await machines.note_refusal(db, "session_etrangere", m.machine, source_ip(request), now)
        raise AgoraError(
            401, "session_etrangere",
            why=f"Session {raw} is not a session of machine `{m.machine}` (unknown, or declared with the token"
                " of another machine).",
            what_to_do=f"Declare the session again with the token of this machine. {_DECLARE}",
            session=raw, machine=m.machine)
    if row.ended_at is not None:
        succ = await identities.successor(db, sid)
        raise AgoraError(
            409, "session_terminee",
            why=f"Session {sid} has been closed since {row.ended_at} ({row.end_reason}).",
            what_to_do=(f"Use session {succ}, which took it over." if succ else
                        f"Declare a session again. {_DECLARE}"),
            session_id=sid, end_reason=row.end_reason, ended_at=row.ended_at,
            successor=succ)
    if touch:
        await identities.touch_session(db, sid, row.agent_id, now)
    return SessionAuth(machine=m, session_id=sid, agent_id=row.agent_id, row=row)


async def require_session_or_operator(
        request: Request, m: MachineAuth = Depends(require_machine)) -> SessionAuth:
    """An operator token alone (without session: `X-Agora-Session` is ignored),
    or an agent session exactly like `require_session`."""
    if m.is_operator:
        return SessionAuth(machine=m, session_id=None, agent_id=None, row=None)
    return await require_session(request, m)


def own_session(path_id: int, s: SessionAuth) -> None:
    """A session only acts on itself (`{id}` = `X-Agora-Session`)."""
    if path_id != s.session_id:
        raise AgoraError(
            403, "autre_session",
            why=f"Session {s.session_id} can only act on itself, not on session {path_id}.",
            what_to_do=f"Act on session {s.session_id} only: on the command side, the tool carries it (agora"
                       f" whoami gives it); through the API, this number in the path and in `{SESSION_HEADER}`.",
            session_id=s.session_id, target=path_id)
