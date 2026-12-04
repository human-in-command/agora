"""The identity of an agent, and the named target (agent or session) it
designates.

An author's shape (§2 of the design) used to circulate as a `dict` rebuilt by
hand on every read: the `handle` (`name@machine`) glued back together in eight
places, and a session's name (role otherwise code) rewritten in seven.

`Identite` and `Cible` are the typed form of those two objects; `handle` and
`nom_session` are properties of them: a single computation shared by all
reads. Immutable (`frozen`): a read builds them from a database row and never
modifies them.

`nom_session` (role otherwise code) is a single pure function (below), shared.
`Cible` also has `reference` (the handle followed by `#code` when it names a
session) and, to carry the resolved target of a participant
(`services/participants.py`, `services/fils/composition.py`) without a dict,
`agent_id` and `session_ended`."""

from __future__ import annotations

from dataclasses import dataclass
from typing import Any, Mapping, Optional

# A human speaks through Agora's web interface, not from a machine: their address
# is `<name>@agora`, whatever the machine of their `agents` row (which does not
# change: neither ownership nor rights). The old form `<name>@<machine>` is still
# accepted as input (alias). No machine can be called `agora`
# (`services/machines.nom_valide`, `ReMachine` on the host side): `x@agora`
# stays unambiguous.
INTERFACE = "agora"
HUMAN_TYPE = "humain"  # duplicate of `domain/declaration.TYPE_HUMAIN`


def address(name: str, machine: str, agent_type: Optional[str] = None) -> str:
    """The displayed address: `<name>@agora` for a human, `<name>@<machine>` for
    any other agent (unknown type included). Pure."""
    if agent_type == HUMAN_TYPE:
        return f"{name}@{INTERFACE}"
    return f"{name}@{machine}"


def read_address(ref: str) -> tuple[str, Optional[str], bool]:
    """An address read as input (without `#code`): `(name, machine, human)`.
    `name@agora`: `(name, None, True)`, the human of that name, whatever their
    machine; `name@machine`: `(name, machine, False)` (agent, or the old alias
    of a human); `name`: `(name, None, False)`. Pure."""
    ref = (ref or "").strip()
    if "@" not in ref:
        return ref, None, False
    name, _, machine = ref.partition("@")
    if machine == INTERFACE:
        return name, None, True
    return name, machine, False


def nom_session(role: Optional[str], code: Optional[str]) -> Optional[str]:
    """A session's name: its role, otherwise its code, otherwise None. THE
    computation, shared by `Cible.nom_session`, `Session.nom` and
    `vues.nom_de_session`."""
    return role or code or None


@dataclass(frozen=True)
class Identity:
    """An agent: its name, machine, type and repository (the last two are
    sometimes missing: partial joins, humans)."""

    name: str
    machine: str
    agent_type: Optional[str] = None
    repo: Optional[str] = None

    @property
    def handle(self) -> str:
        """`name@machine`: THE single computation; `name@agora` for a human
        (`adresse`)."""
        return address(self.name, self.machine, self.agent_type)

    @classmethod
    def depuis_row(cls, row: Mapping[str, Any]) -> "Identite":
        """`row` carries `name`/`machine`/`agent_type`/`repo` (the shape of the
        `agents JOIN machines` joins of the repository)."""
        return cls(name=row["name"], machine=row["machine"],
                   agent_type=row["agent_type"], repo=row["repo"])

    def vue(self) -> dict:
        """The shape of an author without session (§2): unchanged to the byte."""
        return {"handle": self.handle, "name": self.name, "machine": self.machine,
                "agent_type": self.agent_type, "repo": self.repo}


@dataclass(frozen=True)
class Target:
    """An identity, refined where relevant by the session that speaks or is
    designated (§2). `session_id` None: the whole agent (all its sessions, or a
    row from before sessions existed)."""

    identite: Identity
    session_id: Optional[int] = None
    session_code: Optional[str] = None
    session_role: Optional[str] = None
    # The resolved target of a participant (`services/participants.py` `resolve*`,
    # `services/fils/composition.py`) also carries its `agent_id` (the
    # `thread_participants`/`agents` row is no longer looked up through a side dict)
    # and `session_ended` (is the targeted session closed?). Absent (None) from an
    # author or "pour" (for) `Cible` (§2); they do not go into `vue()`.
    agent_id: Optional[int] = None
    session_ended: Optional[str] = None

    @property
    def handle(self) -> str:
        return self.identite.handle

    @property
    def name(self) -> str:
        return self.identite.name

    @property
    def machine(self) -> str:
        return self.identite.machine

    @property
    def agent_type(self) -> Optional[str]:
        return self.identite.agent_type

    @property
    def repo(self) -> Optional[str]:
        return self.identite.repo

    @property
    def nom_session(self) -> Optional[str]:
        """A session's name: its role, otherwise its code, otherwise None (no
        session, or a session without known code/role at this point of
        reading)."""
        return nom_session(self.session_role, self.session_code)

    @property
    def reference(self) -> str:
        """`name@machine`, followed by `#code` when the target names a session:
        THE single computation."""
        return f"{self.handle}#{self.session_code}" if self.session_id is not None else self.handle

    def vue(self) -> dict:
        """The full shape of an author (§2): unchanged to the byte."""
        return {**self.identite.vue(), "session_id": self.session_id,
                "session_code": self.session_code, "session_role": self.session_role}

    @classmethod
    def from_resolution(cls, row: Mapping[str, Any]) -> "Cible":
        """From a row of `db/threads/participants.resolve_agent` or of
        `services/participants.resolve_participant_ref`
        (`name`/`machine`/`agent_type`/`repo`/`agent_id`, and where relevant
        `session_id`/`session_code`/`session_role`/`session_ended`)."""
        return cls(Identity.depuis_row(row), row.get("session_id"),
                  row.get("session_code"), row.get("session_role"),
                  row.get("agent_id"), row.get("session_ended"))
