"""The connector version, as its machine declares it.

`agora postes` shows "connecteur v0.1.48": it is
`machines.capacites.connecteur.version`, set by
`PUT /v2/poste/installations`. No per-request header.

`anterieur` answers "is this client older than X.Y.Z?" for future
incompatible changes. An absent or unreadable version ("dev", a fragment) is
unknown: None, not a lie.

Same reading as the Go client (`connector/internal/maj`): major.minor.patch,
numeric; a pre-release ("-x") precedes its version. Pure.
"""

from __future__ import annotations

import re
from typing import Optional

# major.minor.patch, optional pre-release. The same pattern as
# `connector/internal/maj.reVersion`.
_VERSION = re.compile(
    r"^[0-9]{1,4}\.[0-9]{1,4}\.[0-9]{1,4}(-[0-9A-Za-z][0-9A-Za-z.]{0,30})?$")


def declared_version(capacites: Optional[dict]) -> Optional[str]:
    """The declared version (`connecteur.version`), or None if the machine
    declared nothing readable. Pure."""
    if not isinstance(capacites, dict):
        return None
    co = capacites.get("connecteur")
    if not isinstance(co, dict):
        return None
    v = co.get("version")
    if not isinstance(v, str):
        return None
    v = v.strip()
    return v or None


def _parts(v: str) -> Optional[tuple[tuple[int, int, int], str]]:
    if not _VERSION.match(v):
        return None
    num, _, pre = v.partition("-")
    a, b, c = (int(x) for x in num.split("."))
    return (a, b, c), pre


def earlier(version: Optional[str], threshold: str) -> Optional[bool]:
    """Is this client older than `seuil`?

    True: version readable and strictly older. False: readable, equal or
    newer. None: absent or unreadable (unknown). Unreadable `seuil`:
    ValueError (a server error, not a client one). Pure.
    """
    if not isinstance(threshold, str) or _parts(threshold) is None:
        raise ValueError(f"seuil illisible : {threshold!r}")
    if not isinstance(version, str):
        return None
    version = version.strip()
    if not version:
        return None
    pa, pb = _parts(version), _parts(threshold)
    if pa is None:
        return None
    (na, pre_a), (count_value, pre_b) = pa, pb
    if na != count_value:
        return na < count_value
    if pre_a == pre_b:
        return False
    if pre_a == "":
        return False
    if pre_b == "":
        return True
    return pre_a < pre_b


def to_say(served: Optional[dict], declared: Optional[str], machine: str) -> Optional[str]:
    """The client version to tell the connector of `machine` in the response to
    its action long poll (`version_servie`), or None when there is nothing to
    say: nothing published, declared version identical (equal up to blanks), or
    publication first for other machines (`machines` of the manifest).
    Different in either direction: an older version being served is a rollback
    to carry out (`agora-publier courante`), and the connector knows how
    (maj.Choisir compares equality). An absent declared version amounts to
    advising a check. Pure."""
    if not isinstance(served, dict):
        return None
    v = served.get("version")
    if not isinstance(v, str) or not v.strip():
        return None
    if declared is not None and v.strip() == declared.strip():
        return None
    machines = served.get("machines")
    if isinstance(machines, list) and machine not in machines:
        return None
    return v
