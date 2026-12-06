"""Access to the web interface: an identifier and a personal code, a cookie.

The decisions: first local network only ("a code or symbol to lock, something I
can remember easily"); later, Agora exposed over HTTPS behind a reverse proxy
(TLS terminated by the proxy, which reaches Agora locally), without excess: no
session revocation, re-authentication or IP allow list. The interface knows WHO
is signed in (identifier + personal code; passkeys later).

- **The code**: at least 8 characters, free text (letters, digits, spaces,
  punctuation; `domain/connexion.code_conforme`), specific to each user, set by
  the operator on the command line
  (`python -m sentinel_agora.v2.admin code-interface --definir [--login X]`,
  typed without echo). The database keeps only the salt and scrypt hash
  (`auth_factors`, factor "code"); the code is never stored, displayed or
  logged. Older codes (4 to 7 digits) remain valid until replaced: the session
  they open is marked `code_court` and the interface invites setting a new one.
  A code does not resist an offline attack on the database: it protects online
  access, which the attempt limit bounds. The pre-per-user code
  (`interface-code.json`) became, as is, that of the only platform admin at
  migration; the file is no longer read.
- **The screen**: a single user with a code -> the code alone, as before; as
  soon as there are two, the identifier too (`login_required` of
  `GET /v2/ui/session`), remembered by the browser. Rule:
  `domain/connexion.designer`.
- **Attempt limit**: per real IP (`max_failures` consecutive failures lock for
  `lockout_s` seconds; each following lock doubles the duration, up to
  `lockout_max_s`), plus a safety net per instance and per identifier raised to
  `filet_max_failures` (`domain/connexion.Limite`). A correct code resets its
  IP, the instance and its identifier. In the database (`ui_login_limits`): a
  restart lifts nothing. Each attempt goes into the log (`ui_logins`); a
  successful sign-in from an IP never seen for the user appears in "For You".
- **Real IP and scheme**: uvicorn only trusts `X-Forwarded-For` and
  `X-Forwarded-Proto` from the local proxy (127.0.0.1, `__main__`);
  `request.client.host` is the browser's IP, `request.url.scheme` is `https`
  behind the reverse proxy.
- **The session**: the cookie is decided per request (`cookie_pour`): over HTTPS
  (proxy), `__Host-agora_interface`, `Secure`, `Path=/`; over HTTP on the LAN
  (e.g. http://localhost:7820), the older cookie `agora_interface`, `Path=/` too
  (the interface is at the root, the API under `/api`), `Secure` according to
  `cookie_secure`; setting the cookie clears the old `Path=/v2` one (one
  reconnection, once). Always `HttpOnly`, `SameSite=Strict`; both names are read
  from the LAN, from a public IP only `__Host-` (`lire_cookie`). Duration
  `session_ttl_h`, or `session_ttl_public_h` for a session opened from a public
  IP. The browser only carries this random identifier; the database keeps only
  its sha-256 hash (`ui_sessions`), with its user: a restart signs nobody out.
  Redefining a user's code signs out their sessions; a suspended user has none.
- **Rights**: those of the operator (read everything, administer), without agent
  session, on behalf of the signed-in user: their actions are signed by them
  (`auth.interface_operator`, `acteur.depuis_interface`). Interface requests
  also carry the header `X-Agora-Interface: 1`: a form from another service on
  the same host (same "site" for the browser, SameSite does not stop it) cannot
  set it, and a `fetch` from another origin setting it is blocked by CORS (no
  `allow_credentials`).
"""

import asyncio
import hashlib
import hmac
import os
import secrets
from dataclasses import dataclass
from datetime import timedelta
from pathlib import Path
from typing import Optional, Sequence

from . import clock, context
from .db.people import connexion as cdb
from .domain.connexion import (ToolAccount, Limit, code_complies, code_triable, designate,
                               normalize_code, origine)

COOKIE = "agora_interface"
COOKIE_HOST = "__Host-agora_interface"
HEADER = "X-Agora-Interface"

# scrypt (standard library): 16 MiB of memory, ~50 ms per attempt.
_N, _R, _P, _DKLEN = 2 ** 14, 8, 1, 32

# An unknown identifier costs the same scrypt as a real one: the response time
# does not say whether the account exists.
_DECOY = {"n": _N, "r": _R, "p": _P, "salt": "00" * 16, "hash": "00" * _DKLEN}


def code_path(config) -> Path:
    """The code file from before per-user codes: `interface.code_file`,
    otherwise `interface-code.json` next to the database. Only the migration
    33 -> 34 reads it (`Database(..., code_file=...)`)."""
    raw = (config.interface.code_file or "").strip()
    if raw:
        p = Path(os.path.expanduser(raw))
        if not p.is_absolute() and config.source:
            p = Path(config.source).parent / p
        return p
    return Path(config.database.path).parent / "interface-code.json"


def _derive(code: str, salt: bytes) -> bytes:
    return hashlib.scrypt(code.encode(), salt=salt, n=_N, r=_R, p=_P, dklen=_DKLEN)


def fingerprint(code: str) -> dict:
    """The "code" factor (new salt + scrypt hash) of normalized `code`, WITHOUT
    checking the rule: `facteur` for a new code."""
    salt = secrets.token_bytes(16)
    return {"algo": "scrypt", "n": _N, "r": _R, "p": _P, "salt": salt.hex(),
            "hash": _derive(normalize_code(code), salt).hex()}


def facteur(code: str) -> dict:
    """The "code" factor of a NEW code (at least 8 characters, free text);
    raises ValueError otherwise. The code itself is not in it."""
    if not code_complies(code):
        raise ValueError("code must be at least 8 characters")
    return fingerprint(code)


def check_code(stored: dict, code: str) -> bool:
    """A compliant code, or one from before the rule (4 to 7 digits), compared
    to the hash in constant time; any other text is false."""
    if not code_triable(code):
        return False
    code = normalize_code(code)
    got = hashlib.scrypt(code.encode(), salt=bytes.fromhex(stored["salt"]),
                         n=int(stored["n"]), r=int(stored["r"]), p=int(stored["p"]),
                         dklen=len(bytes.fromhex(stored["hash"])))
    return hmac.compare_digest(got, bytes.fromhex(stored["hash"]))


def authenticate(accounts: Sequence[ToolAccount], login: Optional[str],
                 code: str) -> Optional[ToolAccount]:
    """The account that `login` (or the code alone, if there is only one
    account) designates, if `code` is its own; None otherwise. The code is only
    compared with THAT account's factor, never with others'. Raises
    `IdentifiantRequis` (several accounts, no identifier)."""
    c = designate(accounts, login)
    ok = check_code(c.facteur if c else _DECOY, code)
    return c if (c is not None and ok) else None


class Gate:
    """The in-memory state: the lock of one attempt at a time. The attempt
    limit lives in the database, re-read on every attempt (`limite_de`)."""

    def __init__(self, cfg):
        self.cfg = cfg
        # One code attempt at a time: the lock is read, the code checked and the failure
        # counted in one piece. Without it, attempts launched in parallel would all pass
        # the lock check before the 5th failure.
        self.login_lock = asyncio.Lock()


def gate_of(app) -> Gate:
    g = getattr(app.state, "interface_gate", None)
    if g is None:
        g = app.state.interface_gate = Gate(context.current().interface)
    return g


async def limit_of(db, cfg, ip: Optional[str], login: Optional[str]) -> Limit:
    """The attempt limit of this attempt: the counters of its IP, of the
    instance and of its identifier, read from the database."""
    return Limit(cfg, await cdb.compteurs(db, Limit.keys(ip, login)))


# -- the cookie ---------------------------------------------------------------------


@dataclass(frozen=True)
class Cookie:
    nom: str
    secure: bool
    path: str
    ttl_s: int


def cookie_for(scheme: str, public: bool, cfg) -> Cookie:
    """The session cookie according to the request. `scheme`: the one the
    application sees (`https` behind the reverse proxy: uvicorn only trusts
    `X-Forwarded-Proto` from the local proxy); `public`: the real IP is not
    from the LAN (`domain/connexion.origine`). Over HTTPS, the `__Host-` prefix
    (Secure, Path=/, no Domain): another subdomain of the parent domain cannot
    set a competing cookie. Over HTTP (the LAN), the older name: a Secure
    cookie would never be sent back there. `Path=/` everywhere: the page,
    `/api` and `/v2` receive it."""
    ttl = int((cfg.session_ttl_public_h if public else cfg.session_ttl_h) * 3600)
    if scheme == "https":
        return Cookie(COOKIE_HOST, True, "/", ttl)
    return Cookie(COOKIE, bool(cfg.cookie_secure), "/", ttl)


def read_cookie(cookies, ip: Optional[str]) -> str:
    """The session token carried by the request: `__Host-` first, then the older
    name, the latter only from the LAN (set over HTTP on the LAN, without
    `Secure`, it can be captured there and replayed from the Internet; from a
    public or unreadable IP only the `__Host-` name counts:
    `domain/connexion.origine`, the real IP the application sees)."""
    host = cookies.get(COOKIE_HOST) or ""
    if host:
        return host
    return cookies.get(COOKIE) or "" if origine(ip) == "lan" else ""


# The path of the older LAN cookie: cleared on every set and on sign-out, so it
# does not stay next to the new one under `/v2`.
OLD_PATH = "/v2"


def apply_cookie(resp, c: Cookie, raw: str) -> None:
    resp.delete_cookie(COOKIE, path=OLD_PATH, httponly=True, samesite="strict")
    resp.set_cookie(c.nom, raw, max_age=c.ttl_s, path=c.path, httponly=True,
                    samesite="strict", secure=c.secure)


def clear_cookies(resp) -> None:
    """Sign-out clears both names, each with its attributes, and the old
    `Path=/v2` one."""
    resp.delete_cookie(COOKIE, path=OLD_PATH, httponly=True, samesite="strict")
    resp.delete_cookie(COOKIE, path="/", httponly=True, samesite="strict")
    resp.delete_cookie(COOKIE_HOST, path="/", secure=True, httponly=True, samesite="strict")


def _key(raw: str) -> str:
    return hashlib.sha256(raw.encode()).hexdigest()


async def open_new(db, user_id: int, ttl: int, code_court: bool = False) -> str:
    """Opens a session of `ttl` seconds for `user_id`; returns the cookie.
    `code_court`: opened with a code from before the rule."""
    raw = secrets.token_urlsafe(32)
    now = clock.now_dt()
    await cdb.open_session(db, _key(raw), user_id, clock.format_dt(now),
                             clock.format_dt(now + timedelta(seconds=ttl)), code_court)
    return raw


async def session_of(db, raw: str) -> Optional[dict]:
    """The cookie's user (`user_id`, `login`, `display_name`, `code_court`), or
    None."""
    if not raw:
        return None
    return await cdb.session(db, _key(raw), clock.now())


async def close(db, raw: str) -> None:
    if raw:
        await cdb.close_session(db, _key(raw))

