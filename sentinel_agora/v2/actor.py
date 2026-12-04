"""Who performs the action.

An action on a thread (close, reopen, rename, invite…) existed through two or
three routes: an agent session (`SessionAuth`), the operator (an operator
`MachineAuth`: the user's web interface or a machine's operator token), and
sometimes the human through the web interface. Each route carried its own copy
of the action, and system texts diverged. `Acteur` is the caller of a SERVICE
(services/), whatever the route: the service decides, the route only reads the
request and returns the view.

- `kind`: `agent` (an agent session: full identity), `operateur` (never a
  participant nor a creator), `humain` (the human through the web interface, on
  whose behalf the interface writes).
- `handle`: what system lines and the breadcrumb trail display.
- `nom`: the display name of a human's user, which signs their lines
  (`signataire`); no first name hardcoded.
- `user_id`: the user on whose behalf the operator acts
  (`MachineAuth.user_id`); it is not an identity, it is how an action on a
  machine (spawn) is attached to an owner.
"""

from __future__ import annotations

from dataclasses import dataclass
from typing import Literal, Optional

from .errors import AgoraError

Kind = Literal["agent", "humain", "operateur"]


@dataclass(frozen=True)
class Actor:
    kind: Kind
    agent_id: Optional[int]      # None pour l'operateur
    session_id: Optional[int]    # None for the human and the operator
    handle: str                  # "name@machine", or the operator's machine
    nom: Optional[str] = None    # human, operator: the display name of their user
    user_id: Optional[int] = None  # operator: the user on whose behalf it acts
    # The speaking session, to sign with its session name: its role
    # (« … « Expert UX » »), otherwise its code (« …#x7 »). The interface
    # (nomLisible) reads them; the database does not see them alone.
    session_role: Optional[str] = None
    session_code: Optional[str] = None

    @property
    def is_agent(self) -> bool:
        return self.kind == "agent"

    @property
    def is_operator(self) -> bool:
        return self.kind == "operateur"

    @property
    def is_human(self) -> bool:
        """Is the actor the human (instead of writing `acteur.kind == "humain"` by
        hand in the services)."""
        return self.kind == "humain"

    @property
    def signataire(self) -> str:
        """Who signs a line attributed to them: the user's display name for the
        human through the web interface, otherwise its handle."""
        return (self.nom or self.handle) if self.kind == "humain" else self.handle


def from_session(s) -> Actor:
    """An agent session (`auth.SessionAuth` with its row)."""
    return Actor("agent", s.agent_id, s.session_id, s.row.handle,
                  session_role=getattr(s.row, "role", None),
                  session_code=getattr(s.row, "code", None))


def from_operator(op) -> Actor:
    """The operator (an operator `auth.MachineAuth`): the machine signs the
    action, on behalf of the user of `op`. `nom`, that user's display name
    (failing that, their login), signs system lines instead of the machine
    (`domain/thread_rules.qui_signe`)."""
    nom = getattr(op, "user_name", None) or getattr(op, "user_login", None)
    return Actor("operateur", None, None, op.machine, nom,
                  user_id=getattr(op, "user_id", None))


# -- the web interface (a single rule: on behalf of the signed-in user) --
#
# The interface writes on behalf of the signed-in user's human row
# (`agents.user_id`), if they have only one. Two uses:
# - actions the operator can also do (remove, invite, compact, spawn,
#   terminate…): the human row signs, otherwise the operator, which carries the
#   user's login (`auth.interface_operator`);
# - actions that only exist on behalf of a human (open a thread, join it, leave
#   it): none or several rows -> 409 (`humain_requis`).

def human_of(humains: list[dict]) -> Optional[Actor]:
    """The human row if there is only one (`agents` rows: id, name, machine,
    display_name), otherwise None."""
    if len(humains) != 1:
        return None
    h = humains[0]
    return Actor("humain", h["id"], None, _handle(h), h.get("display_name"))


def _handle(h: dict) -> str:
    from .db import identities
    return identities.handle(h["name"], h["machine"], identities.HUMAN_TYPE)


def interface(humains: list[dict], op) -> Actor:
    """The user's human row if there is only one, otherwise the operator
    (`MachineAuth`)."""
    return human_of(humains) or from_operator(op)


def required_human(humains: list[dict], *, without: str, what_to_do_text: str, operation: str,
                  **context) -> Actor:
    """The user's single human row, or 409: `pas_d_humain` (none: `sans` says
    why the action needs one, `que_faire` what next; `contexte` is added to the
    body) or `humain_ambigu` (several: which one `geste` means is not
    guessed)."""
    if not humains:
        raise AgoraError(
            409, "pas_d_humain",
            why=f"The signed-in user has no human identity: {without}.",
            what_to_do=what_to_do_text, **context)
    alone = human_of(humains)
    if alone is None:
        raise AgoraError(
            409, "humain_ambigu",
            why=f"The signed-in user has multiple human identities: which one {operation} "
                "cannot be guessed.",
            what_to_do="Resolve it with the orchestrator, then keep a single human identity "
                       "per user.",
            humains=[_handle(h) for h in humains])
    return alone


async def humans_of(db, op) -> list[dict]:
    """The human rows of the user on whose behalf `op` acts (none without a
    user)."""
    from .db import identities
    uid = getattr(op, "user_id", None)
    return await identities.human_agents(db, user_id=uid) if uid is not None else []


async def user_human(db, user_id: Optional[int]) -> Optional[Actor]:
    """The single human row of `user_id` (`None` without a user, or if they
    have zero or several)."""
    if user_id is None:
        return None
    from .db import identities
    return human_of(await identities.human_agents(db, user_id=user_id))


async def from_interface(db, op) -> Actor:
    """`interface`, with the user's human rows read from the database."""
    return interface(await humans_of(db, op), op)


async def interface_human(db, op, **rule) -> Actor:
    """`humain_requis`, with the user's human rows read from the database."""
    return required_human(await humans_of(db, op), **rule)


async def owner_of(db, who: Actor, user_id: Optional[int]) -> Optional[int]:
    """On whose behalf `qui` acts on a machine: the owner of its agent (that
    of its machine for a session, the user of a human row), read from the
    database; the operator, which is not an identity, acts on behalf of
    `user_id` (`MachineAuth.user_id`). None: nobody, nothing is theirs."""
    if who.agent_id is None:
        return user_id
    from .db.threads import thread_scope as pdb
    m = await pdb.member(db, who.agent_id)
    return m.proprietaire if m is not None else None
