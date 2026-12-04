"""Requests (they sit below the services): recipients, body of a structured
question, reminder of a question that is too thin, and the actions on a
request: set its status, withdraw it (the author), answer it and close it (the
human through the interface).

The guards used to live in `routes/requests.py`, which keeps their names; the
routes only read the request and return the view.

This module was a single file of 596 lines, split here into a package by
responsibility:
- `lecture.py`: the views (`routes/requests.py`): lists, status, request read
  back, answer already given;
- `question.py`: the body of a structured question, its bounds and the
  `question_trop_pauvre` reminder;
- `recipients.py`: the recipients of a request;
- `gestes.py`: set the status, withdraw, answer, close;
- `_commun.py`: the two shared errors (`invalide`, `inconnue`);
- `annonces.py`: the announcement to the whole team, its take and its
  give-back.

This module re-exports everything: `services.requests.xxx`, `from . import
demandes` then `demandes.xxx` work identically, without touching the callers
(services, routes, tests), including `decider_statut`, `decider_retrait` and
`decider_reponse`, imported from `domain.request_rules` since the first day
of this file and read as attributes of this module by the tests.
"""

from ...domain.request_rules import (
    IN_PROGRESS,
    decide_reply,
    decide_removal,
    decide_status,
    request_kinds,
    open_one,
)
from .operations import (
    QUOTED_QUESTION_MAX,
    close_question,
    reply_sentence,
    set_status_value,
    answer_question,
    withdraw_demand,
)
from .reading import (
    load,
    identity_of,
    late_of,
    my_listing,
    thread_listing,
    questions_items,
    request_block,
    state_of,
    status_line,
    status_view,
    view_after_answer,
    full_view,
    status_view_of,
    with_requests,
)
from .question import (
    OPTION_MAX,
    OPTIONS_MAX,
    QUESTION_MIN_CHARS,
    check_question,
    poor_question_reminder,
    withdraw_replaced,
    check_question_self_contained,
    check_open_questions,
)
from .recipients import recipients_for
from . import announcements

__all__ = [
    "EN_COURS", "OPTION_MAX", "OPTIONS_MAX", "QUESTION_CITEE_MAX", "QUESTION_MIN_CHARS",
    "charger", "check_question", "cloturer_question", "decider_reponse", "decider_retrait",
    "decider_statut", "genres_demande", "identity_of", "late_of", "liste_a_moi",
    "liste_du_fil", "ouverte", "phrase_reponse", "poor_question_reminder", "poser_statut",
    "questions_items", "recipients_for", "repondre_question", "request_block",
    "retirer_demande", "retirer_remplacees", "state_of", "status_line", "status_view",
    "verifier_autoportance_question", "verifier_questions_ouvertes",
    "vue_apres_reponse", "vue_complete", "vue_statut", "with_requests", "annonces",
]
