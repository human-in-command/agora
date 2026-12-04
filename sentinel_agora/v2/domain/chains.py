"""Handoff chains in the Network view: a session handed off and its
successors show as ONE node, that of the most recent.

The question this answers: is a handoff transparent in the network view, or
does it leave lots of empty nodes and new ones popping up? The chain is read
from `sessions.relaunch_of` (`relaunch_state = 'relance'`: relaunch, resume and
successor of a handoff, which `relais.releve_session` mirrors).

Pure functions: no database, no clock."""

from __future__ import annotations

from dataclasses import dataclass
from typing import Callable, Hashable, Iterable, Mapping, TypeVar

K = TypeVar("K", bound=Hashable)


@dataclass(frozen=True)
class Fold:
    """`tete` (head): session seen -> the most recent of its chain among those
    seen (itself if nothing follows it); `racine` (root): session seen -> the
    first of its lineage (the node's stable key: it does not change at the next
    handoff); `relayee`: head -> number of handoffs in its lineage, including
    those before the period; `replies`: head -> the other sessions seen of the
    chain, by increasing id."""
    tete: dict[int, int]
    racine: dict[int, int]
    relayee: dict[int, int]
    replies: dict[int, list[int]]


def lineage(precedent: Mapping[int, int], sid: int) -> list[int]:
    """`sid` then its predecessors, back to the first. A cycle (abnormal data)
    stops at the first link already seen."""
    out, seen_set = [sid], {sid}
    while (p := precedent.get(out[-1])) is not None and p not in seen_set:
        out.append(p)
        seen_set.add(p)
    return out


def _root(precedent: Mapping[int, int], sid: int) -> int:
    """The first of the lineage; in a cycle, the smallest id of the cycle (the
    same whatever link one starts from)."""
    ligne_row = lineage(precedent, sid)
    return min(ligne_row) if precedent.get(ligne_row[-1]) is not None else ligne_row[-1]


def fold(precedent: Mapping[int, int], seen_set: Iterable[int]) -> Fold:
    """Groups the sessions `vus` by chain (same root); the head of a group is
    the most recent (the largest id). Two successors of one session (abnormal)
    fall into the same node: the most recent carries it.
    `precedent`: session -> the one it succeeded."""
    ids = list(dict.fromkeys(seen_set))
    racine = {sid: _root(precedent, sid) for sid in ids}
    groups: dict[int, list[int]] = {}
    for sid in ids:
        groups.setdefault(racine[sid], []).append(sid)
    tete, relayee, replies = {}, {}, {}
    for membres in groups.values():
        t = max(membres)
        for sid in membres:
            tete[sid] = t
        relayee[t] = len(lineage(precedent, t)) - 1
        replies[t] = sorted(s for s in membres if s != t)
    return Fold(tete=tete, racine=racine, relayee=relayee, replies=replies)


def accumulate(counter: Mapping[K, int], cle: Callable[[K], K]) -> dict[K, int]:
    """The counter with each key passed through `cle`, values that land on the
    same key added up."""
    out: dict[K, int] = {}
    for k, n in counter.items():
        k2 = cle(k)
        out[k2] = out.get(k2, 0) + n
    return out


def accumulate_series(series: Mapping[K, list[int]], cle: Callable[[K], K]) -> dict[K, list[int]]:
    """The series with each key passed through `cle`, those landing on the same
    key added slice by slice (same slices on both sides)."""
    out: dict[K, list[int]] = {}
    for k, s in series.items():
        k2 = cle(k)
        out[k2] = [a + b for a, b in zip(out[k2], s)] if k2 in out else list(s)
    return out
