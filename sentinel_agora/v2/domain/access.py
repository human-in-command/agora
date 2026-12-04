"""A thread's access mode: `libre` (open) or `invitation`.

- **libre** (the default at creation): any agent of the thread owner's
  account joins it on its own (`POST /v2/threads/{id}/join`,
  `agora rejoindre`).
- **invitation**: the earlier system, where a participant invites, or the
  creator accepts a join request (`agora demander-entree`).

The thread's scope still bounds who gets in: only a PERSONAL thread is open
in practice (`effectif`); a team thread never is, and an agent of another
owner stays refused even on an open thread (the `admis` guard of
`services/thread_actions.joindre`). Threads that predate access modes are all
invitation-only.

Pure functions: no database, no network.
"""

from __future__ import annotations

from typing import Optional

from .thread_row import Thread
from .refus import RefusDomaine, champ_invalide, field

FREE, INVITATION = "libre", "invitation"
VALUES = (FREE, INVITATION)
DEFAULT = FREE   # at creation; the column itself says `invitation` (older threads)

PERSONAL = "personal"   # `domain/thread_scope.PERSONNELLE`, without importing the scope module


def validate(raw_input: Optional[str]) -> Optional[str]:
    """The `acces` received on a route: None (not specified) or one of the two
    values; case and blanks tolerated. Otherwise 422 `champ_invalide`."""
    if raw_input is None:
        return None
    valeur = raw_input.strip().lower()
    if valeur not in VALUES:
        raise champ_invalide(
            why=f"acces: {raw_input[:30]!r} does not exist; a thread is `libre` or `invitation`.",
            what_to_do="Omit `acces` (free by default), or send `libre` or `invitation`.",
            fields=field("acces", "libre | invitation"))
    return valeur


REASON_TEAM = ("Un fil d'équipe n'est jamais libre : on n'y entre que par une mise à "
                "disposition ou sur invitation.")
REASON_ARCHIVE = "Le fil est archivé : son accès ne change plus."
REASON_NON_PARTICIPANT = "Seul un participant du fil en change l'accès, et tu n'en fais pas partie."


def immutable_reason(t: Thread, human_member: bool) -> Optional[str]:
    """Why the human of the web interface can NOT change the access of `t`
    (one sentence), or None if they can: personal thread, not archived, and
    their human row is in the thread. Pure; same rule as `decider_acces`
    (team, archive, participant) without raising."""
    if t.scope != PERSONAL:
        return REASON_TEAM
    if t.is_archived:
        return REASON_ARCHIVE
    if not human_member:
        return REASON_NON_PARTICIPANT
    return None


def team_refusal() -> RefusDomaine:
    return RefusDomaine(
        409, "acces_equipe",
        why="A team thread is never open-access: entry is only via an availability or "
            "an invitation.",
        what_to_do="Leave the thread on `invitation`.")


def initial(acces: Optional[str], scope: str) -> str:
    """A thread's access at creation. Not specified: `libre` for a personal
    thread, `invitation` for a team thread. `libre` requested for a team
    thread: refused (409 `acces_equipe`)."""
    acces = validate(acces)
    if scope != PERSONAL:
        if acces == FREE:
            raise team_refusal()
        return INVITATION
    return acces or DEFAULT


def effective_value(t: Thread) -> str:
    """The access that counts: `libre` only for a personal thread."""
    return FREE if t.acces == FREE and t.scope == PERSONAL else INVITATION


def is_free(t: Thread) -> bool:
    return effective_value(t) == FREE
