"""The actions on a request: set its status, withdraw it (the author), answer it
and close it (the human through the interface). See
`services/demandes/__init__.py` for the overview of the package.

The system lines of a request withdrawal and of a question closing are typed
(`demande_retiree`, `question_close`, migration v22 -> v23 that rebuilds the
CHECK of `messages.event`).
"""

from typing import Optional

from ... import clock
from ...actor import Actor
from ...db import identities
from ...db import messages as mdb
from ...db import threads as tdb
from ...db.threads import thread_scope as pdb
from ...domain import events as ev
from ...domain import guard
from ...domain.request_rules import (
    IN_PROGRESS,
    decide_request_scope,
    decide_reply,
    decide_removal,
    decide_status,
    request_kinds,
)
from ...domain.thread_rules import who_signs
from ...domain.message import Message
from ...errors import AgoraError
from .. import thread_access, thread_actions
from ._common import unknown_one
from .question import OPTION_MAX


async def set_status_value(db, config, acteur: Actor, message_id: int, etat: str,
                       eta: Optional[int], resultat: Optional[str]) -> tuple[Message, dict]:
    """The recipient says where they are (`en_cours`, `fini`); returns (the
    request, its status row). No system line. Refused on a closed or archived
    thread.
    """
    m = await mdb.get(db, message_id)
    if m is None or not m.est_demande:
        raise unknown_one(message_id)
    mine = await mdb.status_of(db, message_id, acteur.agent_id, acteur.session_id)
    # The request's thread: closed or archived, the status no longer moves
    # (like writing).
    t = await tdb.get(db, m.thread_id)
    result = decide_status(acteur, request_kinds(acteur, m, mine), m, t, etat, eta,
                            resultat)
    now = clock.now()
    if etat == IN_PROGRESS:
        if not await mdb.set_started(db, mine["id"], eta, now):
            raise AgoraError(
                409, "retour_arriere",
                why=f"Request {message_id} is already done for {acteur.handle}: cannot "
                    "go back to \"in progress\".",
                what_to_do="If more work remains, say so in the thread or open a new "
                           "request.", request_id=message_id)
    else:
        if not await mdb.set_done(db, mine["id"], result, now):
            raise AgoraError(
                409, "deja_fini",
                why=f"Request {message_id} is already done for {acteur.handle}: the "
                    "first result wins.",
                what_to_do="Post any follow-up in the thread.", request_id=message_id)
    return m, mine


def _refuse_withdrawn(m: Message) -> None:
    """The request must be neither deleted nor withdrawn (interface door)."""
    if m.deleted_at is not None:
        raise AgoraError(
            409, "demande_supprimee",
            why=f"Request {m.id} was deleted ({m.deleted_reason}).",
            what_to_do="Nothing to do.", request_id=m.id)
    if m.retire_a is not None:
        raise AgoraError(
            409, "demande_retiree",
            why=f"Request {m.id} was withdrawn on {m.retire_a} "
                f"({m.retire_raison}).",
            what_to_do="Nothing to do.", request_id=m.id)


def _already_withdrawn(message_id: int, what: str) -> AgoraError:
    return AgoraError(
        409, "deja_retiree",
        why=f"Request {message_id} is already withdrawn: withdrawal cannot be undone.",
        what_to_do=what, request_id=message_id)


async def withdraw_demand(db, config, acteur: Actor, message_id: int,
                          raison: str) -> tuple[Message, str, str, int]:
    """The author withdraws THEIR request; returns (the request, the reason, the
    time, the id of the system line, `demande_retiree`). The thread must still
    be in their scope: a liaison whose availability is withdrawn no longer
    writes in the team thread (rule 3); out of scope, the request is unknown
    (404, like `poser_statut`).
    """
    m = await mdb.get(db, message_id)
    if m is None or not m.est_demande:
        raise unknown_one(message_id)
    decide_request_scope(message_id, await thread_access.in_scope(
        db, m.thread_id, acteur.agent_id, acteur.user_id, acteur.session_id))
    in_lineage = (m.author_session is None
              or m.author_session in await identities.lineage(db, acteur.session_id))
    t = await tdb.get(db, m.thread_id)
    raison = decide_removal(acteur, request_kinds(acteur, m, None), m, in_lineage, t, raison)
    # In a team thread, the author signs without their machine.
    data = {"demande": message_id, "qui": who_signs(acteur, t), "raison": raison}
    now = clock.now()
    mid = await mdb.withdraw_request(db, message_id, acteur.agent_id, raison,
                                     "demande_retiree", data, ev.texte("demande_retiree", data),
                                     now, by_session=acteur.session_id)
    if mid is None:
        raise _already_withdrawn(message_id, "Post a new request if the question comes back.")
    return m, raison, now, mid or None


async def _human_question(db, request_id: int, not_recipient: dict,
                                among: Optional[list[int]] = None, *,
                                user_id: Optional[int]) -> tuple[Message, dict]:
    """A request addressed to a human, still open: (the request, the human's row).
    404, 409 (deleted, withdrawn), 403 `pas_destinataire` (`pas_destinataire`:
    the why and the advice of the door). `parmi`: the human rows of the
    signed-in user. `user_id`: a request of a thread they do not see is unknown
    (404), like a nonexistent request.
    """
    m = await mdb.get(db, request_id)
    if (m is None or not m.est_demande
            or not await pdb.sees(db, m.thread_id, user_id)):
        raise unknown_one(request_id, "Reload \"For You\": GET /v2/ui/pour-toi.")
    _refuse_withdrawn(m)
    humain = await mdb.human_recipient(db, request_id, among)
    if humain is None:
        raise AgoraError(403, "pas_destinataire", **not_recipient, request_id=request_id)
    return m, humain


def human_signature(humain: dict) -> str:
    """The human's signature in a system line: the displayed name of their user,
    otherwise their handle.
    """
    return humain.get("display_name") or identities.handle(humain["name"], humain["machine"],
                                                           identities.HUMAN_TYPE)


def close_reason(comment: Optional[str]) -> str:
    """The withdrawal reason of a closed question: the optional closing comment, folded to
    one line, or the stock phrase — the author reads it on the withdrawn card."""
    note = " ".join(str(comment or "").split())
    return note or "question perimee, cloturee par l'humain"


async def close_question(db, request_id: int, among: Optional[list[int]] = None, *,
                            user_id: Optional[int], comment: Optional[str] = None) -> tuple[Message, str, str, str, int]:
    """The human closes an outdated question: the withdrawal marking, signed by
    the human; returns (the request, the reason, the time, who, the id of the
    system line, `question_close`). `parmi`: the human rows of the signed-in
    user. `comment`, when given, replaces the stock reason: the author sees it
    on the withdrawn card.
    """
    m, humain = await _human_question(db, request_id, {
        "why": f"Request {request_id} is not addressed to the signed-in user: nothing "
               "to close for them.",
        "what_to_do": "An agent request is withdrawn by its author: "
                      f"POST /v2/requests/{request_id}/retrait."}, among, user_id=user_id)
    thread_actions.refuse_if_archived(await tdb.get(db, m.thread_id))
    who = identities.handle(humain["name"], humain["machine"], identities.HUMAN_TYPE)
    raison = close_reason(comment)
    now = clock.now()
    data = {"demande": request_id, "qui": human_signature(humain)}
    mid = await mdb.withdraw_request(db, request_id, humain["agent_id"], raison,
                                     "question_close", data, ev.texte("question_close", data),
                                     now)
    if mid is None:
        raise _already_withdrawn(request_id, "Nothing to do.")
    return m, raison, now, who, mid or None


QUOTED_QUESTION_MAX = 140


def _quoted_option(texte: str, plafond: int) -> str:
    """The text of an option, whitespace collapsed, in quotes, truncated to
    `plafond` characters ("…" included).
    """
    t = " ".join(str(texte).split())
    if len(t) > plafond:
        t = t[:plafond - 1] + "…"
    return f"« {t} »"


def reply_sentence(stored: Optional[list], chosen: list[int], texte: str,
                   question: str = "") -> str:
    """The readable sentence that enters the thread (compact: the text of the
    options, no more letter or counter). The options have no letter and "[1/3]"
    read as "option no. 1": the segment quotes the TEXT of each chosen option
    (whole, `OPTION_MAX` already bounds it), without the unselected ones (the
    user's decision: simpler for agents); "Aucun choix" if nothing is ticked; a
    request without options (`stored` None) has no choice segment. Then the
    quoted question (without it, the answer says nothing to whoever re-reads or
    wakes up), then the free text. E.g. "Choisi : « oui » — Sur « Tu valides ?
    » — d'accord".
    """
    parts = []
    if stored:
        if chosen:
            seg = "Choisi : " + ", ".join(
                _quoted_option(stored[i], OPTION_MAX) for i in sorted(set(chosen)))
        else:
            seg = "Aucun choix"
        parts.append(seg)
    q = " ".join((question or "").split())
    if q:
        if len(q) > QUOTED_QUESTION_MAX:
            q = q[:QUOTED_QUESTION_MAX - 1] + "…"
        parts.append(f"Sur « {q} »")
    if texte:
        parts.append(texte)
    return " — ".join(parts)


async def answer_question(db, config, request_id: int, options: Optional[list[int]],
                            text_raw: Optional[str], allow_secret_like: bool,
                            among: Optional[list[int]] = None, *,
                            user_id: Optional[int]) -> tuple[dict, int]:
    """The human's answer to a question: the request closes for them (the first
    result wins) and the sentence enters the thread as their message; returns
    (the request, the id of the message). `parmi`: the human rows of the
    signed-in user.
    """
    texte = (text_raw or "").strip() or None
    m, humain = await _human_question(db, request_id, {
        "why": f"Request {request_id} is not addressed to the signed-in user.",
        "what_to_do": "Agent requests are handled by the targeted agent."}, among,
        user_id=user_id)
    stored = m.options
    chosen = decide_reply(request_id, stored, options, texte)
    t = await tdb.get(db, m.thread_id)
    thread_actions.refuse_if_archived(t)
    if t.is_ferme:
        raise AgoraError(
            409, "fil_ferme",
            why=f"Thread {t.id} is closed ({t.closed_reason}): no more replies allowed.",
            what_to_do=f"Reopen it if needed: POST /v2/admin/threads/{t.id}/reopen "
                       "{\"reason\": ...} (operator door).", thread_id=t.id)
    who = identities.handle(humain["name"], humain["machine"], identities.HUMAN_TYPE)
    sentence = reply_sentence(stored, chosen, texte or "", m.content or "")
    secret_like = guard.secret_with_escape(
        {"texte": texte} if texte else {}, who, str(m.thread_id), config, allow_secret_like)
    mid = await mdb.answer_request(db, request_id, humain["agent_id"], chosen,
                                   texte or "", sentence, clock.now(),
                                   secret_like=secret_like)
    if mid is None:
        raise AgoraError(
            409, "deja_fini",
            why=f"Request {request_id} is already done for {who}: the first "
                "result wins.",
            what_to_do="Post any follow-up in the thread (POST /v2/ui/message).",
            request_id=request_id)
    return m, mid
