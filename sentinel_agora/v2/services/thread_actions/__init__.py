"""The actions on a thread. First the closing, the pattern; then reopen, rename,
set the goal, on the same pattern.

`services/thread_actions.py` (1280 lines, pure decisions and writing service mixed)
became this package. The pure rules (the `decider_*`, the `genres_*`, and the
other functions without database or clock) moved out into
`domain/thread_rules.py`, testable without a server, like the rest of `domain/`.
What remains (the writing, by families):
- `cycle.py`: close, reopen, rename, set the goal;
- `composition.py`: open (and its variants), invite, request entry, the
  invitation candidates, join, remove, end of session;
- `registre.py`: the mandate, the decisions: the steps used to live there,
  since removed;
- `_commun.py`: the two shared helpers that read the database or the clock
  (`genres_de`, `human_spoke_at`) and therefore do not belong in `domain/`.

This module re-exports everything: `services.thread_actions.xxx`, `from .services import
fils` then `fils.xxx`, and `from . import fils as fils_svc` work identically,
without touching the (many) callers or the tests that patch by attribute
(`mock.patch.object(fils.tdb, "create", ...)`, `fils.qui_invite(...)`): the
submodule aliases (`ariane`, `capacites`, `garde`, `invitations`, `lancement`,
`participants`, `tdb`) are therefore picked up here too.

Before: `POST /v2/threads/{id}/close` (an agent session) and `POST
/v2/admin/threads/{id}/close` (the operator, hence also the user's interface)
each carried their own copy of closing. Both call `fermer`. Then: open, invite,
join, remove; then mandate, decisions. Depositing a document:
services/documents.py.
"""

from __future__ import annotations

from ...db import threads as tdb
from ...domain.thread_rules import (
    DECISION_MAX,
    GOAL_MAX,
    LINE_MAX,
    MANDATE_LINE_MAX,
    motifs,
    who_invites,
    signalled,
    choose_candidates,
    choose_successor,
    goal_short_date,
    goal_is_old,
    decide_goal,
    decide_decision,
    decide_closing,
    decide_session_end,
    decide_invitation,
    decide_join,
    decide_initial_mandate,
    decide_opening,
    decide_rename,
    decide_reopening,
    decide_removal,
    decide_rights_removal,
    opening_data,
    kinds_outside_thread,
    not_found,
    mandate_fixed,
    member_name,
    not_operable,
    not_participant,
    refuse_if_archived,
    refuse_too_few,
    validate_goal,
)
from ...domain import guard
from .. import breadcrumbs, capabilities, invitations, launch, participants
from ._common import kinds_of, human_spoke_at
from .composition import (
    candidats,
    request_to_join,
    end_of_sessions,
    invite,
    join_thread,
    ouvrir,
    open_one_to_one,
    open_to_the_team,
    open_between_liaisons,
    open_by_human,
    leave,
    reject_join,
    remove_record,
)
from .cycle import close_record, set_goal_text, configure_access, rename_record, reopen_record
from .registry import (
    decide_mandate,
    record_decision,
    take_mandate_for,
)

__all__ = [
    "DECISION_MAX", "GOAL_MAX", "LINE_MAX", "MANDATE_LINE_MAX",
    "breadcrumbs", "but_date_courte", "but_est_ancien", "capabilities", "garde", "invitations", "launch", "participants", "tdb",
    "candidats", "choisir_candidats",
    "choisir_successeur", "decider_but", "decider_decision",
    "decider_fermeture", "decider_fin_session", "decider_invitation",
    "decider_jointure", "decider_mandat", "decider_mandat_initial",
    "decider_ouverture", "decider_renommage", "decider_reouverture",
    "decider_retrait", "decider_retrait_droits",
    "demander_entree", "donnees_ouverture", "fermer",
    "fin_de_sessions", "genres_de", "genres_hors_fil", "inscrire_decision",
    "introuvable", "inviter", "joindre", "mandat_fixe", "nom_membre",
    "non_operable", "non_participant", "ouvrir", "ouvrir_1a1", "ouvrir_a_l_equipe", "ouvrir_entre_liaisons",
    "ouvrir_par_humain", "poser_but",
    "prendre_mandat", "quitter", "refuse_si_archive", "refuse_trop_peu", "refuser_entree", "regler_acces", "renommer",
    "retirer", "rouvrir", "valider_but",
]
