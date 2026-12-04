"""Short-code enrollment: the rules, without database or network (§4,
RFC 8628).

Two codes per request:
- the `device_code`: 32 `token_urlsafe` bytes, known only to the polling
  client. The database keeps only its sha-256 hash;
- the `user_code`: 6 letters taken from `ALPHABET` (unambiguous consonants,
  RFC 8628 §6.1), read aloud to the user. Stored without a dash, shown as
  `KXQ-TPM`; on input, dash, spaces and case do not matter.

`poll_outcome` decides the answer to a poll; the routes only apply it. Order of
checks: terminal state first (delivered, refused, expired), then expiry, then
approval, then pace.
"""

import hashlib
import secrets
from datetime import datetime, timedelta
from typing import Optional

ALPHABET = "BCDFGHJKLMNPQRSTVWXZ"
USER_CODE_LEN = 6

# RFC 8628 §3.5: on each slow_down, the interval grows by 5 s.
SLOW_DOWN_STEP_S = 5
# Tolerance on the pace: a client that sleeps exactly `interval` s sometimes
# arrives a few milliseconds too early (latency of the previous request). It is
# only slowed down if it polls more than a second too early.
SLOW_DOWN_GRACE_S = 1.0

# Outcomes of a poll.
PENDING = "authorization_pending"
SLOW_DOWN = "slow_down"
EXPIRED = "expired_token"
DENIED = "access_denied"
REUSED = "invalid_grant"
DELIVER = "deliver"

# States in which a code is still alive (partial unique index of the schema).
LIVE_STATES = ("en_attente", "approuve")


def new_device_code() -> str:
    return secrets.token_urlsafe(32)


def hash_device_code(device_code: str) -> str:
    return hashlib.sha256(device_code.strip().encode()).hexdigest()


def new_user_code() -> str:
    return "".join(secrets.choice(ALPHABET) for _ in range(USER_CODE_LEN))


def display_user_code(code: str) -> str:
    return f"{code[:3]}-{code[3:]}"


def normalize_user_code(raw: str) -> Optional[str]:
    """`kxq-tpm`, `KXQ TPM`, `KXQTPM` -> `KXQTPM`; None if it is not a code."""
    code = "".join(ch for ch in (raw or "") if ch not in "- ").upper()
    if len(code) != USER_CODE_LEN or any(ch not in ALPHABET for ch in code):
        return None
    return code


def expiry(now: datetime, ttl_s: int) -> datetime:
    return now + timedelta(seconds=ttl_s)


def is_expired(now: datetime, expires_at: datetime) -> bool:
    return now >= expires_at


def poll_outcome(state: str, now: datetime, expires_at: datetime,
                 last_poll_at: Optional[datetime], interval_s: int) -> str:
    """The answer to a `POST /v2/enroll/token` poll.

    - `remis` (delivered) -> `invalid_grant`: a code only serves once;
    - `refuse` -> `access_denied`;
    - `expire`, or alive but past due -> `expired_token`;
    - `approuve` -> `deliver` (the pace is no longer checked: the token goes);
    - `en_attente` polled too early -> `slow_down`, otherwise
      `authorization_pending`.
    """
    if state == "remis":
        return REUSED
    if state == "refuse":
        return DENIED
    if state == "expire" or is_expired(now, expires_at):
        return EXPIRED
    if state == "approuve":
        return DELIVER
    if last_poll_at is not None and \
            (now - last_poll_at).total_seconds() < interval_s - SLOW_DOWN_GRACE_S:
        return SLOW_DOWN
    return PENDING


def decision_refusal(state: str, now: datetime, expires_at: datetime) -> Optional[str]:
    """What prevents the operator from approving or refusing a code, or None.

    `code_expire` (past due, whether already marked or not); `deja_decide`
    (approved, refused or delivered)."""
    if state == "expire" or (state == "en_attente" and is_expired(now, expires_at)):
        return "code_expire"
    if state != "en_attente":
        return "deja_decide"
    return None


def rejected_account(requested_account: Optional[str], approver_row: Optional[str]) -> Optional[str]:
    """A machine enrolled by short code belongs to whoever approves it; the
    request therefore names the account it will belong to (`compte`), and only
    that account approves it. Returns the refusal: `sans_compte` (an older
    request that names nobody), `compte_different` (an account other than the
    approver), or None. Pure."""
    if not requested_account:
        return "sans_compte"
    if approver_row is None or requested_account != approver_row:
        return "compte_different"
    return None


def pending_refusal(total: int, from_ip: int, max_pending: int,
                     max_per_ip: int) -> Optional[str]:
    """The ceiling a new request would cross, or None. `instance`:
    `max_pending` requests are already waiting on the instance (checked first:
    it does not depend on the caller); `ip`: `max_par_ip` are already waiting
    from this IP."""
    if total >= max_pending:
        return "instance"
    if from_ip >= max_per_ip:
        return "ip"
    return None
