"""The pure decisions about a request: who can set its status or withdraw
it, and the choices retained from the human's answer to a structured
question.

Taken out of `services/requests.py` (the `decider_*` functions, pure: no
database, no clock, like the rest of `domain/`). `services/requests.py`
re-exports this module for its (many) callers.
"""

from __future__ import annotations

from typing import Optional

from .. import policy
from .thread_row import Thread
from .thread_rules import refuse_if_archived
from .message import Message
from .refus import RefusDomaine, champ_invalide, field

# The state of a request from the point of view of ONE recipient
# (`services/requests.state_of` computes it from the date columns:
# `en_attente` -> `recu` -> `en_cours` -> `fini`). The first two are not set by
# hand (automatic); `en_cours`/`fini` are also the only two values
# `poser_statut` accepts (see `routes/requests.py`,
# `Literal["en_cours", "fini"]`).
PENDING, RECEIVED, IN_PROGRESS, DONE = "en_attente", "recu", "en_cours", "fini"


def open_one(state: str) -> bool:
    """The recipient has not closed the request yet (anything but `fini`):
    the `open` count of `request_block`, the "in progress" badge of the
    welcome sheet."""
    return state != DONE


def request_kinds(acteur, m: Message, ligne: Optional[dict]) -> set[str]:
    """What the actor is with regard to a request: `destinataire` (recipient,
    has a status row, `ligne`), `auteur` (author: their agent wrote it; the
    session is checked separately, through the lineage), `humain` for the web
    interface."""
    kinds_list = {"operateur"} if acteur.is_operator else {acteur.kind}
    if ligne is not None:
        kinds_list.add("destinataire")
    if acteur.agent_id is not None and m.author_agent == acteur.agent_id:
        kinds_list.add("auteur")
    return kinds_list


def unanswered(requests: list[Message], lignes: dict[int, list[dict]]) -> list[dict]:
    """The requests of a thread still waiting for an answer: at least one NAMED
    recipient (a `request_statuses` row) without `fini`. A request without a
    named recipient (announcement up for grabs) does not block; neither does a
    withdrawn or deleted request. `lignes`: message -> its status rows
    (`db.messages.statuses`). Returns `[{demande, destinataires}]` in request
    order; a recipient is named as in the thread's status line (`name#code` of
    its session)."""
    out = []
    for m in requests:
        if m.deleted_at is not None or m.retire_a is not None:
            continue
        names = [r["name"] + (f"#{r['session_code']}" if r.get("session_code") else "")
                for r in lignes.get(m.id, []) if r["done_at"] is None]
        if names:
            out.append({"demande": m.id, "destinataires": names})
    return out


WHAT_TO_DO_UNKNOWN = "List your requests: GET /v2/me/requests."


def decide_request_scope(message_id: int, in_scope: bool,
                           what_to_do: str = WHAT_TO_DO_UNKNOWN) -> None:
    """A request whose thread is outside the caller's scope is unknown: the
    `inconnu` 404 of a non-existent request
    (`services/demandes/_common.inconnue`, same body), without its thread
    number. Checked BEFORE any detailed refusal (`pas_destinataire`…)."""
    if not in_scope:
        raise RefusDomaine(404, "inconnu", why=f"No request {message_id}.",
                           what_to_do=what_to_do, resource="request", id=message_id)


def decide_status(acteur, kinds_list: set[str], m: Message, t: Thread, asked_state: str,
                   eta: Optional[int], resultat: Optional[str]) -> Optional[str]:
    """The decision, without database: the cleaned result (for `fini`), or the
    route's error, in order (recipient, deleted, withdrawn, then the fields of
    the requested state). `t`, the request's thread: once closed or archived,
    the status can no longer be set (409 `fil_ferme`, like writing), checked
    right after the recipient."""
    mid = m.id
    if not policy.can("poser_statut", kinds_list):
        raise RefusDomaine(
            403, "pas_destinataire",
            why=f"Request {mid} is not addressed to {acteur.handle} (this "
                "session): only a recipient can set its status.",
            what_to_do="List your requests: agora requests.",
            request_id=mid)
    refuse_if_archived(t)
    if t.is_ferme:
        raise RefusDomaine(
            409, "fil_ferme",
            why=f"Thread {t.id} is closed ({t.closed_reason}): the status of request "
                f"{mid} can no longer change.",
            what_to_do="If the answer still matters, ask a participant to reopen "
                       "the thread, then reply there.", thread_id=t.id, request_id=mid)
    if m.deleted_at is not None:
        raise RefusDomaine(
            409, "demande_supprimee",
            why=f"Request {mid} was deleted ({m.deleted_reason}): its "
                "status can no longer change.", what_to_do="Nothing to do.", request_id=mid)
    if m.retire_a is not None:
        raise RefusDomaine(
            409, "demande_retiree",
            why=f"Request {mid} was withdrawn on {m.retire_a} "
                f"({m.retire_raison}): it no longer expects a status.",
            what_to_do="Post a new request in the thread if the question comes back.",
            request_id=mid)
    if asked_state == IN_PROGRESS:
        if resultat is not None:
            raise champ_invalide(
                why="result: the result line goes with `done`.",
                what_to_do="Omit `result`, or set `done`.",
                fields=field("result", "only with fini"))
        return None
    if eta is not None:
        raise champ_invalide(
            why="eta_minutes: the estimate goes with `in_progress`.",
            what_to_do="Omit `eta_minutes`.",
            fields=field("eta_minutes", "only with en_cours"))
    result = (resultat or "").strip()
    if not result:
        raise RefusDomaine(
            422, "resultat_requis",
            why="\"Done\" requires a result line.",
            what_to_do="Retry with `result`: one line (300 characters at most), for "
                       "example \"tests green, commit abc123\".", request_id=mid)
    return result


def decide_removal(acteur, kinds_list: set[str], m: Message, of_its_lineage: bool,
                    t: Thread, reason_raw_value: str) -> str:
    """The decision, without database: the reason (one line), or the route's
    error, in order (author, being its session or the one that succeeded it;
    archive, deleted, withdrawn, reason)."""
    mid = m.id
    if not policy.can("retirer_demande", kinds_list) or not of_its_lineage:
        raise RefusDomaine(
            403, "pas_auteur",
            why=f"Request {mid} is not from {acteur.handle}: only its author can "
                "withdraw it.",
            what_to_do="Simply leave it unanswered; the author can withdraw it if needed.",
            request_id=mid)
    refuse_if_archived(t)
    if m.deleted_at is not None:
        raise RefusDomaine(
            409, "demande_supprimee",
            why=f"Request {mid} was deleted ({m.deleted_reason}): there is "
                "nothing left to withdraw.",
            what_to_do="Nothing to do.", request_id=mid)
    if m.retire_a is not None:
        raise RefusDomaine(
            409, "demande_retiree",
            why=f"Request {mid} was already withdrawn on {m.retire_a} "
                f"({m.retire_raison}): withdrawal cannot be undone.",
            what_to_do="Post a new request if the question comes back.",
            request_id=mid)
    raison = reason_raw_value.strip()
    if not raison:
        raise RefusDomaine(
            422, "motif_requis",
            why="Withdrawing a request notifies its recipients: a reason is required.",
            what_to_do="Retry with `raison`: one line (300 characters at most) explaining "
                       "why the request is no longer relevant.",
            request_id=mid)
    if len(raison) > 300 or "\n" in raison or "\r" in raison:
        raise champ_invalide(
            why=f"raison: a single line, 300 characters at most (received: {len(raison)}).",
            what_to_do="Summarize in one line; put details in a thread message.",
            fields=field("raison", "one line, 300 characters at most"), request_id=mid)
    return raison


def decide_reply(request_id: int, stored: Optional[list], options: Optional[list[int]],
                    texte: Optional[str]) -> list[int]:
    """The retained choices (indices, without duplicates, in order), or the
    route's error: options given for a question without options, index outside
    the options, empty answer."""
    chosen: list[int] = []
    if options is not None:
        if stored is None:
            raise champ_invalide(
                why=f"options: request {request_id} has no clickable options.",
                what_to_do="Reply with `texte` alone.",
                fields=field("options", "request has no options"), request_id=request_id)
        for i in options:
            if not (0 <= i < len(stored)):
                raise champ_invalide(
                    why=f"options: {i} is not a valid option index for the request "
                        f"(0 to {len(stored) - 1}).",
                    what_to_do="Pick options from the question, not others.",
                    fields=field("options", "index out of range"), request_id=request_id)
            if i not in chosen:
                chosen.append(i)
    if not chosen and texte is None:
        raise RefusDomaine(
            422, "reponse_vide",
            why=f"The answer to request {request_id} must say something: selected options, "
                "a text, or both.",
            what_to_do="Resend with `options` (question indices) and/or `texte`.",
            request_id=request_id)
    return chosen
