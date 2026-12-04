"""What a user owns, and who reads it (vocabulary: `GLOSSARY.md`).

A machine and a tool account belong to exactly one user (rule 1); an agent
belongs to that of its machine (a human row, to its user); a session to that of
the agent. What a user owns (machines, tools, sessions, quotas, inventory,
Network view) is only read by them: another team member sees neither the user's
machine nor plan (glossary §4). No organization selector: Network stays "my
machines".

A single question, `possede`, and its two uses:

- `les_siens`: keep from a list what the user owns;
- `candidats`: whom to offer for invitation into a thread: only those the
  thread's scope admits (`domain/thread_scope.admis`): in a personal thread, the
  agents of its owner; in a team thread, none (availability handles it).

Without a user (`None`), or without a known owner, nothing is theirs: the guard
closes, it never opens by default.

Pure functions: no database, no network (instant unit tests).
"""

from __future__ import annotations

from typing import Callable, Iterable, Optional, TypeVar

from . import thread_scope as dp

T = TypeVar("T")


def owns(user: Optional[int], proprietaire: Optional[int]) -> bool:
    """Does the user own this object (machine, account, agent, session)?"""
    return user is not None and proprietaire is not None \
        and user == proprietaire


def _key(x) -> Optional[int]:
    """A row's owner: the `proprietaire` key of a dict, or the attribute of an
    object (`Session`)."""
    return x.get("proprietaire") if isinstance(x, dict) else getattr(x, "proprietaire", None)


def their_own(user: Optional[int], items: Iterable[T],
              proprietaire: Callable[[T], Optional[int]] = _key) -> list[T]:
    """What the user owns among `items`, in their order."""
    return [x for x in items if owns(user, proprietaire(x))]


def candidats(p: dp.Scope, sessions: Iterable[T], agents: Iterable[T],
              proprietaire: Callable[[T], Optional[int]] = _key
              ) -> tuple[list[T], list[T]]:
    """The sessions and agents that can be offered for invitation into a thread
    of scope `p`: those the scope admits (an agent, never a human row: the
    human joins, they are not invited)."""
    def admitted(x) -> bool:
        return dp.admitted(p, dp.Member(proprietaire(x)))
    return [s for s in sessions if admitted(s)], [to for to in agents if admitted(to)]
