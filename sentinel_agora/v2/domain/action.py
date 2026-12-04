"""The action as a typed object, returned by db/actions.py instead of a
dict to all of its readers.

`db/actions.py` is the single API for actions (host spawns and compactions),
with the full set of columns; `Action` types the columns common to both uses.
`services/metrics.action_vue` and `services/lancement.action_vue` remain two
separate builders (their JSON really differs: compaction versus host spawn);
they read `Action` instead of indexing the row by hand.

Every reader of `db/actions.py` (`action`, `actions_ouvertes`,
`actions_du_fil`, `lancement_de_session`, `lancements_de_sessions`,
`lancement_attendu`, `actions_pour_poste`, `ouvertes_avec_poste`) returns
`Action` (or `list[Action]`/`dict[int, Action]`), read by attribute
everywhere.

The base columns (`_ACTION_COLS` in `db/actions.py`) cover every read; the
join columns below are only set by the query that fetches them
(`actions_ouvertes`: `session_*` and the measure columns;
`ouvertes_avec_poste`: `poste_vu_le`, `machine`), and are `None` otherwise,
just as `Participant` carries the union of the reads of
`db/threads/participants.py`."""

from __future__ import annotations

from dataclasses import dataclass, fields
from typing import Any, Mapping, Optional

# The state of an action (host spawn OR compaction: a single register for
# both, which share the same column and the same values).
REQUESTED, IN_PROGRESS, DONE, FAILED, CANCELLED, REJECTED = (
    "demandee", "en_cours", "faite", "echouee", "annulee", "refusee")
OPEN_STATES = (REQUESTED, IN_PROGRESS)      # still to be taken, or running
CLOSED_STATES = (DONE, FAILED, CANCELLED, REJECTED)  # no longer change: `fini_le` is set


def never_taken(etat: str) -> bool:
    """Nobody (no host service) has taken the action: it is still waiting
    for its first take. This is the rule behind the expiry text
    (`domain.lancement.expiration`) and the cancellation of a directory
    browse left unanswered (`services.lancement.parcourir`)."""
    return etat == REQUESTED


def reussie(etat: str) -> bool:
    """The action ended successfully (`faite`), as opposed to
    `echouee`/`annulee`/`refusee`. Shared by spawns (session take, session
    end) and directory browsing."""
    return etat == DONE


@dataclass(frozen=True)
class Action:
    id: int
    type: str
    etat: str
    demandeur_kind: str
    demandeur_handle: str
    profondeur: int
    demande_le: str
    fini_le: Optional[str]
    cible_session: Optional[int] = None
    cible_installation: Optional[int] = None
    demandeur_agent: Optional[int] = None
    demandeur_session: Optional[int] = None
    fil_origine: Optional[int] = None
    parent_action: Optional[int] = None
    parametres: Optional[dict] = None
    resultat: Optional[dict] = None
    # Session join (`actions_ouvertes`: the "For You" screen, and `compacter`,
    # which returns a request that is already open). None outside that read.
    session_code: Optional[str] = None
    session_role: Optional[str] = None
    session_ended_at: Optional[str] = None
    # Measure join, same read: passed as is (`vars(act)`) to
    # `domain.metrics.vue`, which reads a generic `Mapping`.
    modele: Optional[str] = None
    contexte_utilise: Optional[int] = None
    contexte_max: Optional[int] = None
    en_tour: Optional[bool] = None
    mesure_le: Optional[str] = None
    # When the value was taken, as stated by the host.
    mesure_du: Optional[str] = None
    # The measurement contract (nature of the value, failure stated), passed
    # like the rest to `domain.metrics.vue` through `vars(act)`.
    nature: Optional[str] = None
    mesure_etat: Optional[str] = None
    mesure_raison: Optional[str] = None
    # Joined identity (`actions_ouvertes`: `a.name`, `a.agent_type`,
    # `a.machine`; the tool is used to find the installation whose declared
    # catalogue carries the context window).
    name: Optional[str] = None
    agent_type: Optional[str] = None
    machine: Optional[str] = None
    # Who the target session belongs to (the owner of its machine), same read:
    # "For You" shows each person only their own.
    proprietaire: Optional[int] = None
    # Host join (`ouvertes_avec_poste`, sweeper of orphaned actions).
    poste_vu_le: Optional[str] = None

    @property
    def signataire(self) -> str:
        """Who signs: the requester's handle, humans included (their display
        name is not hardcoded); on Action rows as dicts, like
        `Acteur.signataire`."""
        return self.demandeur_handle

    @classmethod
    def depuis_row(cls, a: Mapping[str, Any]) -> "Action":
        """`a`: a row already decoded by `db.actions._action_row`
        (`parametres`/`resultat` as dicts, not JSON text), either raw (base
        columns only) or joined (`actions_ouvertes`,
        `ouvertes_avec_poste`): every join column absent from `a` stays
        `None`."""
        return cls(**{f.name: a.get(f.name) for f in fields(cls)})
