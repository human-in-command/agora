"""The per-IP call limit of the token-less enrollment routes (found by an
audit: nothing bounded `POST /v2/enroll/installation/verifier`, neither proxy
nor server, ~75 requests/s proven, each writing its refusal row;
`POST /v2/enroll/token` has the same hole with unknown codes).

A sliding window per real IP, in memory: beyond `enroll.sans_jeton_max_par_ip`
calls over `enroll.sans_jeton_fenetre_s` seconds, the IP is refused (429
`trop_de_demandes`, `Retry-After`) until its calls leave the window. A refused
call does not count: an insisting IP keeps the right to one call per window, and
the refusal touches no table: the audit's hole was also a factory of
`auth_refusals` rows.

In memory, not in the database: the limit protects the database, it must not
write to it. The instance is a single process (uvicorn without workers), and a
restart gives empty windows: the behaviour of a load limit, with no state to
migrate. Time is monotonic: a load window measures a gap, not a timestamp.

The threshold is generous for a legitimate installation: the page checks the
code and name in a few calls, and enrollment polling hits at most once every
`interval_s` (5 s) per code, two live codes per IP
(`enroll.max_pending_par_ip`): 24 a minute, far below the ceiling.
"""

import time
from collections import defaultdict, deque

from . import context
from .auth import source_ip
from .errors import AgoraError

# Beyond this, keys whose window is empty are dropped: a volley of different IPs
# (a fake X-Forwarded-For per request, for instance) does not inflate memory
# without bound.
KEY_CAP = 10_000


class Window:
    """A sliding window: `plafond` attempts allowed over `fenetre_s`, per
    key."""

    def __init__(self, plafond: int, window_s: float):
        self.plafond = plafond
        self.window_s = float(window_s)
        self._attempts: dict = defaultdict(deque)

    def reject(self, key_value: str, now_value: float) -> int:
        """The seconds to wait if the key has exhausted the window, 0 otherwise,
        and the attempt then counts. A refusal does not count: it does not
        lengthen the penalty."""
        essais = self._attempts[key_value]
        limiter = now_value - self.window_s
        while essais and essais[0] <= limiter:
            essais.popleft()
        if len(essais) >= self.plafond:
            return int(essais[0] + self.window_s - now_value + 0.999)
        essais.append(now_value)
        if len(self._attempts) > KEY_CAP:
            for k in [k for k, v in self._attempts.items() if not v or v[-1] <= limiter]:
                del self._attempts[k]
        return 0


def of_value(app) -> Window:
    """The instance window, set once on `app.state` (the pattern of
    `interface.gate_of`)."""
    f = getattr(app.state, "agora_limites", None)
    if f is None:
        cfg = context.current().enroll
        f = app.state.agora_limites = Window(cfg.sans_jeton_max_par_ip,
                                              cfg.sans_jeton_fenetre_s)
    return f


def by_ip(request) -> None:
    """The limit of the token-less enrollment routes (`verifier`, `token`, and
    the `POST /v2/enroll/installation` exchange): the call passes or raises 429
    `trop_de_demandes` with `Retry-After`. The IP is the one the application
    sees (behind the proxy, the one the local proxy forwards:
    `auth.source_ip`)."""
    cfg = context.current().enroll
    wait = of_value(request.app).reject(source_ip(request), time.monotonic())
    if wait:
        raise AgoraError(
            429, "trop_de_demandes",
            why=f"Too many enrollment calls from this address: at most "
                f"{cfg.sans_jeton_max_par_ip} per {cfg.sans_jeton_fenetre_s} s.",
            what_to_do=f"Wait {wait} s before retrying; a valid installation code remains "
                       "exchangeable, the rate limit does not consume it.",
            headers={"Retry-After": str(wait)}, retry_after_s=wait)
