"""The family of domain refusals: one shape for any refusal raised from
`domain/` (code, reason, what to do, intended HTTP status, context), without
depending on the application's HTTP framework or the services/views/routes
layer: the domain stays pure.

`errors.AgoraError`, the HTTP frontier, IS this class (an alias, not a
subclass): domain and frontier agree on a single exception shape, and the single
handler of `errors.install` translates it to JSON byte for byte, whether it
comes from a route, a service or the domain. `champ_invalide`/`field` are the
only constructor of the 422 `champ_invalide`; `errors.py` re-exports them for
its (many) callers outside the domain.
"""

from __future__ import annotations

from typing import Any, Optional


class RefusDomaine(Exception):
    """A refusal shaped like the error body (§0 and §2.2 of the design):
    `{"error": <error>, "why": ..., "what_to_do": ..., ...context}`, with the
    intended HTTP status and optional headers (only two routes use them,
    `NO_STORE`; the domain never sets any)."""

    def __init__(self, status: int, error: str, why: str, what_to_do: str,
                 headers: Optional[dict] = None, **context: Any):
        super().__init__(f"{status} {error}")
        self.status = status
        self.body = {"error": error, "why": why, "what_to_do": what_to_do, **context}
        self.headers = headers


def champ_invalide(why: str, what_to_do: str, fields: Optional[list] = None,
                    **context: Any) -> RefusDomaine:
    """The only constructor of the 422 `champ_invalide`, in place of local
    constructors. `fields`: the list `[{name, problem}]` of §2.2; absent, it
    does not appear in the body (some refusals had none):
    `field(name, problem)` builds it for a single field."""
    extra = dict(context)
    if fields is not None:
        extra["fields"] = fields
    return RefusDomaine(422, "champ_invalide", why=why, what_to_do=what_to_do, **extra)


def field(name: str, problem: str) -> list[dict]:
    """A one-field `fields`, for `champ_invalide`."""
    return [{"name": name, "problem": problem}]
