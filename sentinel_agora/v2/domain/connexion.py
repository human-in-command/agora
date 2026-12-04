"""Per-user sign-in (`auth_factor` in the glossary): pure decisions.
`db/personnes/connexion.py` reads and writes, `interface.py` derives and
compares hashes; this module knows neither SQLite connection, nor request, nor
clock (the time is given to it).

- **Which account an attempt designates**: a given identifier designates the
  account with that e-mail address (it contains an @) or that login (the
  transition, and accounts without an address), or none; without an identifier,
  the only account that has a code: with a single user holding a code, the
  screen only asks for the code, and the user types nothing more than before.
  As soon as there are two, the identifier is required: never one code tried
  against several accounts.
- **The attempt limit** (public HTTPS exposure): PER REAL IP first
  (`max_failures` failures in a row -> lock of `lockout_s`, doubling up to
  `lockout_max_s`); the instance and each identifier also keep a counter, but
  set very high (`filet_max_failures`): a safety net against a distributed
  volley, which no longer lets a single IP lock the user out. The counters live
  in the database (`ui_login_limits`): a restart no longer clears anything.
  The net never applies to a LAN IP and forgets after `filet_fenetre_s` without
  a failure.
- **The code**: at least 8 characters, free text (letters, digits, spaces,
  punctuation), trimmed and with composed accents (NFC). Older codes (4 to 7
  digits) can still be tried until replaced, from the LAN only (refused from a
  public IP); a session opened with one of them is marked `code_court`, and the
  interface invites setting a new one.
- **The sign-in log**: origin `lan` or `public` according to the real IP,
  bounded browser string, IP new to the user.
- **Taking over the old files** (database migration): the salt and hash of
  `interface-code.json` become the "code" factor as is (the code is never read
  in clear); the sessions of `<code_file>.sessions.json` still valid and of the
  same salt become the user's sessions: the user is not signed out.
"""

from __future__ import annotations

import ipaddress
import re
import unicodedata
from dataclasses import dataclass, field
from datetime import datetime, timezone
from typing import Optional, Sequence

from .refus import RefusDomaine

LOGIN_MAX = 63
# The identifier typed is a login or an e-mail address
# (`domain/personnes.EMAIL_MAX`).
IDENTIFIER_MAX = 254
RE_FINGERPRINT = re.compile(r"^[0-9a-f]{64}$")
RE_HEX = re.compile(r"^(?:[0-9a-f]{2})+$")
# The fields of the "code" factor (scrypt, standard library).
CODE_FIELDS = ("algo", "n", "r", "p", "salt", "hash")
FORMAT = "%Y-%m-%dT%H:%M:%S.%fZ"   # that of `clock`, without importing it


@dataclass(frozen=True)
class ToolAccount:
    """An active user who has a "code" factor."""
    user_id: int
    login: str
    display_name: str
    facteur: dict
    # The address, in lower case; None for an older account that does not have one
    # yet.
    email: Optional[str] = None


class IdentifierRequired(LookupError):
    """Several accounts have a code: the code alone designates nobody."""


def canonical(login: Optional[str]) -> str:
    """The key of the per-identifier safety net (`Limite.cles`): bounded to
    the login."""
    return (login or "").strip().lower()[:LOGIN_MAX]


def normalize_identifier(typed: Optional[str]) -> str:
    """The identifier typed (login or address), trimmed, in lower case."""
    return (typed or "").strip().lower()[:IDENTIFIER_MAX]


def identifier_required(account_count: int) -> bool:
    """The screen asks for the identifier as soon as two accounts have a
    code."""
    return account_count >= 2


def designate(comptes: Sequence[ToolAccount], login: Optional[str]) -> Optional[ToolAccount]:
    """The account an attempt targets. Identifier given: the account with that
    address if it has an @, otherwise with that login; None if none. Without an
    identifier: the only account, None if there is none, `IdentifiantRequis`
    if there are several."""
    bucket_key = normalize_identifier(login)
    if "@" in bucket_key:
        return next((c for c in comptes if c.email and c.email == bucket_key), None)
    if bucket_key:
        return next((c for c in comptes if c.login == bucket_key), None)
    if identifier_required(len(comptes)):
        raise IdentifierRequired("plusieurs utilisateurs ont un code : l'identifiant est requis")
    return comptes[0] if comptes else None


# -- the code ----------------------------------------------------------------------

CODE_MIN = 8
CODE_MAX = 128
# Codes older than the rule (4 to 7 digits; 8 digits already complies).
RE_OLD_CODE = re.compile(r"^[0-9]{4,7}$")
CODE_RULE = f"{CODE_MIN} caracteres au moins (lettres, chiffres, espaces, ponctuation)"


def normalize_code(code: Optional[str]) -> str:
    """Trimmed, composed accents (NFC): the same code typed on two keyboards
    gives the same hash. A numeric code does not change."""
    return unicodedata.normalize("NFC", (code or "").strip())


def code_complies(code: Optional[str]) -> bool:
    """The rule of a NEW code: `CODE_MIN` to `CODE_MAX` printable characters
    (a space is; neither tab nor newline)."""
    if not isinstance(code, str):
        return False
    c = normalize_code(code)
    return CODE_MIN <= len(c) <= CODE_MAX and c.isprintable()


def short_code(code: Optional[str]) -> bool:
    """A code older than the rule: still accepted, to be replaced."""
    return isinstance(code, str) and bool(RE_OLD_CODE.match(normalize_code(code)))


def code_triable(code: Optional[str]) -> bool:
    """What a sign-in attempt compares: a compliant code or an older one; the
    rest is wrong without even deriving."""
    return code_complies(code) or short_code(code)


def short_code_refusal(code: Optional[str], origin_: str) -> bool:
    """A code older than the rule no longer opens anything from outside
    (`origine_ == "public"`); the LAN still accepts it until the user sets a
    new one."""
    return origin_ != "lan" and short_code(code)


def short_code_denial():
    """The refusal for that case: 403, with no derivation and no attempt
    counted (no comparison took place, so it teaches nothing to whoever
    tries)."""
    return RefusDomaine(
        403, "code_trop_court",
        why="Code too short for an external sign-in: reset it on the server "
            "(at least 8 characters).",
        what_to_do="Sign in from the local network, or reset the code on the server: "
                   "python -m sentinel_agora.v2.admin --config agora.yaml "
                   "code-interface --definir.")


# -- origin, new IP, browser ------------------------------------------------

BROWSER_MAX = 200
IP_MAX = 64


# The LAN, as an explicit list: `ipaddress.is_private` also counts documentation
# ranges (203.0.113.0/24...), which are not the home network.
LAN_NETWORKS = tuple(ipaddress.ip_network(n) for n in (
    "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16",   # RFC 1918 (LAN, conteneurs)
    "127.0.0.0/8", "169.254.0.0/16",                    # bouclage, lien local
    "::1/128", "fe80::/10", "fc00::/7"))                # idem en IPv6, ULA


def origine(ip: Optional[str]) -> str:
    """`lan` for an IP of `RESEAUX_LAN` (the LAN, a container, loopback);
    `public` otherwise, and for an unreadable IP (the most careful: the short
    duration). The IP is the one the local proxy forwarded
    (`X-Forwarded-For`, trusted only from 127.0.0.1)."""
    try:
        a = ipaddress.ip_address((ip or "").strip())
    except ValueError:
        return "public"
    if a.version == 6 and a.ipv4_mapped:
        a = a.ipv4_mapped
    return "lan" if any(a in n for n in LAN_NETWORKS) else "public"


def ip_nouvelle(ip: str, known_ones) -> bool:
    """A successful sign-in from an IP never seen for this user."""
    return ip not in known_ones


def navigateur(user_agent: Optional[str]) -> str:
    """The `User-Agent`, without control characters, bounded: free text coming
    from the Internet, logged as is."""
    s = "".join(ch for ch in (user_agent or "") if ch.isprintable())
    return s[:BROWSER_MAX]


# -- limite d'essais ------------------------------------------------------------------------------


@dataclass
class Counter:
    failures: int = 0
    locks: int = 0
    until: float = 0.0
    # The time of the last failure (`updated_at` in the database), for the safety-net
    # window.
    last_one: float = 0.0

    def lock(self, now: float) -> int:
        return max(0, int(self.until - now + 0.999))

    def forget(self, now: float, window_s: float) -> None:
        """The safety net forgets after `fenetre_s` without a failure (and with no
        lock in progress): failures and lock level restart from zero."""
        if window_s and self.until <= now and now - self.last_one >= window_s:
            self.failures = self.locks = 0
            self.until = 0.0

    def failure(self, now: float, max_failures: int, cfg) -> tuple[int, int]:
        """Returns (attempts left before lock, seconds of the lock set)."""
        self.last_one = now
        self.failures += 1
        if self.failures >= max_failures:
            self.failures = 0
            self.locks += 1
            span = min(cfg.lockout_s * 2 ** (self.locks - 1), cfg.lockout_max_s)
            self.until = now + span
            return 0, int(span)
        return max_failures - self.failures, 0


INSTANCE_KEY = "instance"


@dataclass
class Limit:
    """The per-IP limit and the safety net (instance, identifier), over
    counters read from the database (`compteurs`, by key); `a_ecrire()` returns
    those that changed (None: the row is deleted). `cfg`: `max_failures`
    (per IP), `filet_max_failures` (instance and identifier), `lockout_s`,
    `lockout_max_s`, `filet_fenetre_s` (section `interface`).

    The safety net never applies to a LAN IP (the attempt is neither checked
    nor counted: the user is never locked out from home), and it forgets after
    `filet_fenetre_s` without a failure. The per-IP counter is unchanged, LAN
    included."""
    cfg: object
    compteurs: dict = field(default_factory=dict)
    _touches: set = field(default_factory=set)

    @staticmethod
    def keys(ip: Optional[str], login: Optional[str]) -> list[str]:
        out = ["ip:" + (ip or "-")[:IP_MAX]]
        if origine(ip) == "lan":
            return out
        out.append(INSTANCE_KEY)
        bucket_key = canonical(login)
        if bucket_key:
            out.append("login:" + bucket_key)
        return out

    @staticmethod
    def _safety_net(bucket_key: str) -> bool:
        return not bucket_key.startswith("ip:")

    def _threshold(self, bucket_key: str) -> int:
        return self.cfg.filet_max_failures if self._safety_net(bucket_key) else self.cfg.max_failures

    def _counter(self, bucket_key: str, now: float) -> Optional[Counter]:
        c = self.compteurs.get(bucket_key)
        if c is not None and self._safety_net(bucket_key):
            c.forget(now, getattr(self.cfg, "filet_fenetre_s", 0))
        return c

    def lock(self, now: float, ip: Optional[str], login: Optional[str]) -> int:
        return max([c.lock(now) for k in self.keys(ip, login)
                    if (c := self._counter(k, now)) is not None] or [0])

    def failure(self, now: float, ip: Optional[str], login: Optional[str]) -> tuple[int, int]:
        """The failure counts for the IP and, outside the LAN, for the instance
        and the identifier tried; returns the strictest (attempts left, seconds
        of lock)."""
        res = []
        for k in self.keys(ip, login):
            c = self._counter(k, now) or self.compteurs.setdefault(k, Counter())
            res.append(c.failure(now, self._threshold(k), self.cfg))
            self._touches.add(k)
        return min(r for r, _ in res), max(v for _, v in res)

    def succes(self, ip: Optional[str], login: Optional[str]) -> None:
        """A correct code resets its IP (and outside the LAN the instance and
        its identifier) to zero; not the other IPs or identifiers."""
        for k in self.keys(ip, login):
            self.compteurs.pop(k, None)
            self._touches.add(k)

    def a_ecrire(self) -> dict:
        return {k: self.compteurs.get(k) for k in sorted(self._touches)}


# -- taking over the old files (database migration) -------------------------------------------------


def factor_of_file(data) -> Optional[dict]:
    """The "code" factor drawn from the content of `interface-code.json` (salt
    and scrypt hash), or None if it does not have that shape."""
    if not isinstance(data, dict) or data.get("algo") != "scrypt":
        return None
    f = {k: data.get(k) for k in CODE_FIELDS}
    if not all(isinstance(f[k], int) and f[k] > 0 for k in ("n", "r", "p")):
        return None
    if not all(isinstance(f[k], str) and RE_HEX.match(f[k]) for k in ("salt", "hash")):
        return None
    return f


def resumed_sessions(data, salt: str, now_ts: float) -> list[tuple[str, str]]:
    """The sessions of the `.sessions.json` file to take over: (hash of the
    cookie, expiry in the `clock` format). Only those with the current salt
    (the code has not changed since) and not expired; a malformed line is
    ignored, as the previous reading did."""
    if not isinstance(data, dict):
        return []
    out = []
    for k, v in sorted(data.items()):
        if not (isinstance(k, str) and RE_FINGERPRINT.match(k) and isinstance(v, dict)):
            continue
        exp = v.get("expires")
        if v.get("salt") != salt or not isinstance(exp, (int, float)) or exp <= now_ts:
            continue
        out.append((k, datetime.fromtimestamp(exp, timezone.utc).strftime(FORMAT)))
    return out
