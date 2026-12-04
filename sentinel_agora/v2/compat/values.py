"""Conversion of values between the old (stored, French) and new (contract,
English) spelling.

A value only has a meaning inside its domain, named `table.column` after the old
schema: the same old word may become two different new ones depending on where it
is stored, and two old words may become the same new one in different columns.
Inside one domain the mapping is a bijection, so it can always be reversed.

An unlisted value raises: silently passing it through would hide a gap until a
client, or a CHECK constraint, rejects it.
"""

from __future__ import annotations

from typing import Optional

from . import names


class UnknownValue(KeyError):
    def __init__(self, domain: str, value: str):
        super().__init__(f"{domain}: unknown value {value!r}")
        self.domain = domain
        self.value = value


def domains() -> dict[str, dict[str, str]]:
    return names.load()["value_domains"]


def forward(domain: str) -> dict[str, str]:
    return domains()[domain]


def backward(domain: str) -> dict[str, str]:
    return {new: old for old, new in forward(domain).items()}


def to_new(domain: str, value: Optional[str]) -> Optional[str]:
    return _convert(domain, value, forward(domain))


def to_old(domain: str, value: Optional[str]) -> Optional[str]:
    return _convert(domain, value, backward(domain))


def _convert(domain: str, value: Optional[str], table: dict[str, str]) -> Optional[str]:
    if value is None:
        return None
    try:
        return table[value]
    except KeyError:
        raise UnknownValue(domain, value) from None
