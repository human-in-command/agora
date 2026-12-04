"""The session as a typed object.

A session used to circulate as a `dict` in several shapes
(`db/identities.py` with its columns `s.id`, `db/capabilities.py` with its own,
aliased `s.id AS session_id`: its duplicate); the handle (`name@machine`) and a
session's name (role, otherwise code) were rebuilt by hand on every read.

`Session` carries the union of the columns either read returns, all optional: a
light query (`open_sessions`, `session_mark`) only fills a few, a full query
(`get_session`, `db.capabilities.session`) most of them. `handle` and `nom` are
properties: ONE computation, shared by all reads. `identite` and `cible` give
access to the objects of `domain/identity.py` without rebuilding the identity by
hand either.

All consumers read a session through attributes, including the
capabilities/measures chain and the functions that enriched a session with
computed fields (they now do so with `dataclasses.replace` or a dedicated view
object, never by mutating a dict)."""

from __future__ import annotations

from dataclasses import dataclass
from typing import Any, Mapping, Optional

from .identity import Target, Identity
from .identity import nom_session as _session_name


@dataclass(frozen=True)
class Session:
    """All the columns either session read returns, optional: a light query
    (`open_sessions`, `session_mark`) only fills a few, a full query
    (`get_session`, `db.capabilities.session`) most of them."""
    id: int
    code: Optional[str] = None
    role: Optional[str] = None
    agent_id: Optional[int] = None
    # Agent identity (joined): absent from a read that does not join it (e.g.
    # `session_mark`, `open_sessions`).
    name: Optional[str] = None
    machine: Optional[str] = None
    agent_type: Optional[str] = None
    repo: Optional[str] = None
    machine_id: Optional[int] = None
    # The user it belongs to: that of its agent's machine (glossary rule 1); absent
    # from a read that does not join it.
    proprietaire: Optional[int] = None
    # Life cycle and pulse (§1.5).
    session_key: Optional[str] = None
    adapter: Optional[str] = None
    wake_mode: Optional[str] = None
    started_at: Optional[str] = None
    last_seen_at: Optional[str] = None
    last_pulse_at: Optional[str] = None
    pulse_state: Optional[str] = None
    waiting_until: Optional[str] = None
    last_read_at: Optional[str] = None
    ended_at: Optional[str] = None
    end_reason: Optional[str] = None
    relaunch_of: Optional[int] = None
    relaunch_of_code: Optional[str] = None
    relaunch_state: Optional[str] = None
    inbox_msg_cursor: Optional[str] = None
    inbox_bc_cursor: Optional[str] = None
    push_paused_at: Optional[str] = None
    pid: Optional[int] = None
    cwd: Optional[str] = None
    repo_remote: Optional[str] = None
    repo_root: Optional[str] = None
    repository_id: Optional[int] = None
    end_prompt_at: Optional[str] = None
    shell: Optional[str] = None
    livreur: Optional[str] = None
    # Delivery blocked by a connector safeguard.
    livraison_bloquee: Optional[str] = None
    livraison_bloquee_a: Optional[str] = None
    # Declared presence.
    presence: Optional[str] = None
    presence_note: Optional[str] = None
    presence_at: Optional[str] = None
    # Context measures and capability declarations (`capacites`/`systeme` already
    # decoded into dicts, as `db.capabilities._session_row` returned them).
    modele: Optional[str] = None
    contexte_utilise: Optional[int] = None
    contexte_max: Optional[int] = None
    en_tour: Optional[bool] = None
    mesure_le: Optional[str] = None
    # When the VALUE was taken, as stated by the host.
    mesure_du: Optional[str] = None
    # The served reasoning level (ZCode), measured too.
    raisonnement: Optional[str] = None
    # The measurement contract: the nature of the value and the stated failure of its
    # read. Without these fields here, vue() never sees them on the real path (pulse,
    # participants, thread): a failed measure returned "ok" there (found on a test
    # instance).
    nature: Optional[str] = None
    mesure_etat: Optional[str] = None
    mesure_raison: Optional[str] = None
    capacites: Optional[dict] = None
    installation_id: Optional[int] = None
    compte_id: Optional[int] = None
    systeme: Optional[dict] = None
    # The deduced wake-up (`_reveil_cols`): columns computed in SQL from `capacites`,
    # not a column of `sessions`.
    reveil_contrat: Optional[str] = None
    reveil_oui: Optional[str] = None
    reveil_non: Optional[str] = None
    # Aggregate of `db.identities.pulse_page` (like `Fil.participants_count`): not a
    # column of `sessions`, relative to the pulse page that read it; carried here
    # anyway, set by `dataclasses.replace` (never by mutating a dict).
    threads_listened: Optional[int] = None

    @property
    def handle(self) -> str:
        """`name@machine`: requires that the agent identity was joined (not all
        reads join it: `session_mark` only has `id, code, role`)."""
        return self.identite.handle

    @property
    def nom(self) -> Optional[str]:
        """A session's name: its role, otherwise its code, otherwise None (a
        session without a known code at this point of reading)."""
        return _session_name(self.role, self.code)

    @property
    def identite(self) -> Identity:
        return Identity(self.name, self.machine, self.agent_type, self.repo)

    @property
    def cible(self) -> Target:
        return Target(self.identite, self.id, self.code, self.role)

    @classmethod
    def depuis_row(cls, row: Mapping[str, Any]) -> "Session":
        """`row`: the result of any of the session reads (`db/identities.py` or
        `db/capabilities.py`, whose `s.id AS session_id` alias is unified on
        `s.id`: one shape of id column)."""
        return cls(
            id=row["id"], code=row.get("code"), role=row.get("role"),
            agent_id=row.get("agent_id"),
            name=row.get("name"), machine=row.get("machine"), agent_type=row.get("agent_type"),
            repo=row.get("repo"), machine_id=row.get("machine_id"),
            proprietaire=row.get("proprietaire"),
            session_key=row.get("session_key"), adapter=row.get("adapter"),
            wake_mode=row.get("wake_mode"), started_at=row.get("started_at"),
            last_seen_at=row.get("last_seen_at"), last_pulse_at=row.get("last_pulse_at"),
            pulse_state=row.get("pulse_state"), waiting_until=row.get("waiting_until"),
            last_read_at=row.get("last_read_at"), ended_at=row.get("ended_at"),
            end_reason=row.get("end_reason"), relaunch_of=row.get("relaunch_of"),
            relaunch_of_code=row.get("relaunch_of_code"),
            relaunch_state=row.get("relaunch_state"),
            inbox_msg_cursor=row.get("inbox_msg_cursor"),
            inbox_bc_cursor=row.get("inbox_bc_cursor"),
            push_paused_at=row.get("push_paused_at"), pid=row.get("pid"), cwd=row.get("cwd"),
            repo_remote=row.get("repo_remote"), repo_root=row.get("repo_root"),
            repository_id=row.get("repository_id"), end_prompt_at=row.get("end_prompt_at"),
            shell=row.get("shell"), livreur=row.get("livreur"),
            livraison_bloquee=row.get("livraison_bloquee"),
            livraison_bloquee_a=row.get("livraison_bloquee_a"),
            presence=row.get("presence"), presence_note=row.get("presence_note"),
            presence_at=row.get("presence_at"), modele=row.get("modele"),
            contexte_utilise=row.get("contexte_utilise"), contexte_max=row.get("contexte_max"),
            en_tour=row.get("en_tour"), mesure_le=row.get("mesure_le"),
            mesure_du=row.get("mesure_du"), raisonnement=row.get("raisonnement"),
            nature=row.get("nature"), mesure_etat=row.get("mesure_etat"),
            mesure_raison=row.get("mesure_raison"),
            capacites=row.get("capacites"), installation_id=row.get("installation_id"),
            compte_id=row.get("compte_id"), systeme=row.get("systeme"),
            reveil_contrat=row.get("reveil_contrat"), reveil_oui=row.get("reveil_oui"),
            reveil_non=row.get("reveil_non"))
