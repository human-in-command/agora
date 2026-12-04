"""The body of a structured question: its bounds, its normalization and the
reminder when it is too thin for a human. See `services/demandes/__init__.py`
for the overview of the package.
"""

from typing import Optional

from ...db import identities, messages as mdb
from ...domain import events as ev
from ...domain.request_rules import decide_removal, request_kinds
from ...domain.thread_rules import who_signs
from ...errors import AgoraError
from ._common import unknown_one, invalid

# Bounds of a structured question: 6 options at most, 120 characters each, one
# recommended among them.
OPTIONS_MAX = 6
OPTION_MAX = 120

# A question addressed to the human must stand on its own. The user reminded of
# the form eleven times in four days and answered "not enough details" twelve
# times; Agora returns a REMINDER (the user validated it this way: not a
# refusal, the request goes) when either of these is missing:
# - no `options` (the impact of each choice in one line, one recommended);
# - content too short to carry the context (the problem, what it changes). 80
#   characters [a choice, the design being silent]: below that, the problem AND
#   the stake almost never fit.
QUESTION_MIN_CHARS = 80


async def poor_question_reminder(db, named: list[int], options: Optional[list[str]],
                                 content: str, open_one: bool = False) -> Optional[dict]:
    """The `question_trop_pauvre` reminder, or None: a request where a HUMAN is a
    NAMED recipient (`request.recipients`), without `options` or with content
    that is too short. The request goes anyway; the reminder says what is
    missing. A human who is only an implicit recipient (all the other
    participants, without `recipients`) triggers nothing: the question was not
    aimed at them. Requests to agents do not change. `named`: the ids of the
    agents named in `request.recipients`.

    `ouverte` (`request.question`): a question without options is an open
    question, allowed when the agent has no real choice to propose. The lack of
    options is no longer held against it (the reminder pushed to invent some);
    with sufficient content, the neutral line `question_ouverte` restates the
    rule, so that it stays rare.
    """
    open_one = open_one and options is None
    if not named or (options is not None and len(content.strip()) >= QUESTION_MIN_CHARS):
        return None
    human = await identities.first_human(db, named)
    if human is None:
        return None
    qui = identities.handle(human["name"], human["machine"], identities.HUMAN_TYPE)
    if open_one and len(content.strip()) >= QUESTION_MIN_CHARS:
        return {"rule": "question_ouverte",
                "line": f"question ouverte a {qui}, sans options : bien quand tu n'as pas de "
                        "vrai choix a proposer ; sinon, des options courtes avec leur impact."}
    missed_ones = []
    if options is None and not open_one:
        missed_ones.append("pas de `request.options` (une a six reponses possibles, l'impact de "
                       "chacune en une ligne, et `request.recommandee`)")
    if len(content.strip()) < QUESTION_MIN_CHARS:
        missed_ones.append(f"un `content` de {len(content.strip())} caracteres (il en faut "
                       f"{QUESTION_MIN_CHARS} au moins : le probleme et ce qu'il change)")
    return {"rule": "question_trop_pauvre",
            "line": f"question a {qui} trop pauvre : " + " ; ".join(missed_ones)
                    + ". Un message ne le previent pas, la question si : elle doit se suffire — "
                      "la completer par une demande neuve, exemple en tete de la fiche "
                      "d'accueil (GET /v2/sessions/<id>/welcome).",
            "min_chars": QUESTION_MIN_CHARS}


def check_question(spec) -> tuple[Optional[list[str]], Optional[int]]:
    """The body of the structured question, after normalization: options stripped,
    bounds and index of the recommended one checked. Returns (options,
    recommended): (None, None) if the request is not a question. A
    `recommandee` without `options`, or an empty list, is refused: the
    structured question starts with its options.
    """
    if spec.options is None and spec.recommandee is None:
        return None, None
    if spec.options is None:
        raise invalid("request.recommandee", "without options",
                       "request.recommandee: a recommendation must point to one of the options.",
                       "Pass `request.options` (one to six possible answers), or omit "
                       "`recommandee`.")
    opts = [(o or "").strip() for o in spec.options]
    if not opts or any(not o for o in opts):
        raise invalid("request.options", "empty option",
                       "request.options: each option must be a non-empty possible answer.",
                       "Omit `options` (open request), or pass one to six non-empty "
                       "options.")
    if len(opts) > OPTIONS_MAX:
        raise invalid("request.options", f"more than {OPTIONS_MAX} options",
                       f"request.options: {OPTIONS_MAX} options at most (received: {len(opts)}).",
                       f"Shorten to {OPTIONS_MAX} possible answers at most.")
    for i, o in enumerate(opts):
        # The faulty option is designated, with its length.
        if len(o) > OPTION_MAX:
            raise invalid(f"request.options[{i}]", f"{OPTION_MAX} characters at most",
                           f"request.options[{i}]: {OPTION_MAX} characters at most "
                           f"(received: {len(o)}).",
                           f"Shorten this option to {OPTION_MAX} characters; put details "
                           "in the request body.")
    if spec.recommandee is not None and not (0 <= spec.recommandee < len(opts)):
        raise invalid("request.recommandee", "out of range",
                       f"request.recommandee = {spec.recommandee}: options are numbered "
                       f"0 to {len(opts) - 1}.",
                       "Pass the index of one of the options, or omit `recommandee`.")
    return opts, spec.recommandee


REPLACED_MAX = 10


def _question_excerpt(m) -> str:
    raw_input = (m.summary or m.content or "").strip().replace("\n", " ")
    return raw_input[:100] + ("…" if len(raw_input) > 100 else "")


async def check_open_questions(db, t, acteur, recipients: Optional[list[tuple[int, Optional[int]]]],
                                      demande) -> list:
    """Pure pre-flight (zero heuristics) when an agent asks a question to a human
    in a thread that already has at least one open question for that human: it
    is up to the agent to judge whether it replaces or accumulates.

    - If the request targets no human (request between agents), does nothing.
    - If `demande.remplace` is given: validates each id (open request of the
      same thread, withdrawal rights identical to `retirer_demande`: author or
      its session lineage) and returns the list of `Message` to withdraw after
      inserting the new question.
    - If questions are already open and neither `demande.en_plus` nor
      `demande.remplace` is given: raises 409 `question_deja_ouverte`, listing
      the open questions and asking the agent to decide (`--remplace <id>` for
      a V2, `--en-plus` for another subject).
    """
    if demande is None or not recipients:
        return []
    agent_ids = sorted({a for a, _ in recipients})
    human_ids = await mdb.human_ids_among(db, agent_ids)
    if not human_ids:
        if demande.remplace:
            raise invalid("request.remplace", "only for questions to a human",
                           "request.remplace only applies to questions addressed to a human.",
                           "Omit `remplace`, or target a human in the thread.")
        return []

    open_ones = await mdb.open_human_questions(db, t.id, human_ids)
    replaced_ids = list(dict.fromkeys(demande.remplace or []))
    if len(replaced_ids) > REPLACED_MAX:
        raise invalid("request.remplace", f"{REPLACED_MAX} at most",
                       f"request.remplace: {REPLACED_MAX} questions at most (received {len(replaced_ids)}).",
                       f"Replace at most {REPLACED_MAX} questions at once.")

    if replaced_ids:
        lineage_ids = set(await identities.lineage(db, acteur.session_id))
        to_withdraw = []
        for rid in replaced_ids:
            m = await mdb.get(db, rid)
            if m is None or not m.est_demande or m.thread_id != t.id:
                raise unknown_one(rid, f"List the thread's open requests: agora requests --thread {t.id}.")
            if m.retire_a is not None:
                raise AgoraError(
                    409, "deja_retiree",
                    why=f"Question #{rid} is already withdrawn and can no longer be replaced.",
                    what_to_do="Remove this ID from `remplace` and resend the question.",
                    request_id=rid,
                )
            in_lineage = m.author_session is None or m.author_session in lineage_ids
            decide_removal(acteur, request_kinds(acteur, m, None), m, in_lineage, t,
                            "remplacee par une nouvelle question")
            to_withdraw.append(m)
        return to_withdraw

    if open_ones and not demande.en_plus:
        items = []
        lignes = []
        for q in open_ones:
            auteur = (getattr(q, "author_handle", None)
                      or (q.auteur.handle if getattr(q, "auteur", None) else None)
                      or "an agent")
            excerpt = _question_excerpt(q)
            hour = (q.created_at or "")[11:16]
            items.append({
                "id": q.id,
                "author": auteur,
                "summary": q.summary,
                "excerpt": excerpt,
                "created_at": q.created_at,
            })
            lignes.append(f"#{q.id} ({auteur}, {hour}): \"{excerpt}\"")
        first_id = open_ones[0].id
        raise AgoraError(
            409, "question_deja_ouverte",
            why=f"{len(open_ones)} question(s) already open in thread {t.id} for this human: "
                + "; ".join(lignes) + ".",
            what_to_do=(
                f"Judge whether your new question relates to the existing one "
                f"(inspect: agora show-request {first_id}). "
                f"1) If it is a newer version (V2) replacing an obsolete one: "
                f"resend with --replaces {first_id} (or withdraw the old one first: "
                f"agora withdraw-request {first_id} --reason \"replaced\"). "
                f"2) If it is another independent topic (1 question = 1 topic, never bundle "
                f"several topics into one card): resend with --also."
                + (" Also add --confirm after verifying that your question is "
                   "100% self-contained (the user may not be reading the thread)."
                   if getattr(demande, "question", False) and not getattr(demande, "confirmer", False)
                   else "")
            ),
            thread_id=t.id,
            open_questions=items,
        )
    return []


async def check_question_self_contained(
    db, t, recipients: Optional[list[tuple[int, Optional[int]]]], demande
) -> None:
    """Systematic pre-flight (zero heuristics) as soon as an agent asks a question
    to a human (`demande.question` true) without `--confirmer`
    (`demande.confirmer` true).

    The user mostly answers from "For You" without seeing the previous messages
    of the thread: the agent is forced to explicitly ask itself whether the
    question stands on its own before sending.
    """
    if demande is None or not getattr(demande, "question", False) or not recipients:
        return
    agent_ids = sorted({a for a, _ in recipients})
    human_ids = await mdb.human_ids_among(db, agent_ids)
    if not human_ids or getattr(demande, "confirmer", False):
        return
    raise AgoraError(
        409, "confirmation_autoportante_requise",
        why=(
            "Heads-up: the user may not currently be looking at the discussion thread — "
            "your question lands alone in \"For You\" (without your previous messages)."
        ),
        what_to_do=(
            f"Are you sure your question is fully self-contained (problem, context, "
            f"impact of each option, or exact text to validate included — or in "
            f"a deck `agora deck open {t.id} --nature decide` if there are several "
            f"items, without \"see above\")? "
            f"If yes, re-run `agora ask` with `--confirm` (`request.confirm: true`). "
            f"Otherwise, rewrite it so it stands on its own, then pass `--confirm`."
        ),
        thread_id=t.id,
    )


async def withdraw_replaced(db, t, acteur, to_withdraw: list, new_mid: int, now: str) -> list[int]:
    """Withdraws each question validated by `verifier_questions_ouvertes` with the
    explicit reason `remplacee par la question #<new_mid>`.
    """
    removed_ones: list[int] = []
    raison = f"remplacee par la question #{new_mid}"
    qui = who_signs(acteur, t)
    for q in to_withdraw:
        data = {"demande": q.id, "qui": qui, "raison": raison}
        sys_mid = await mdb.withdraw_request(
            db, q.id, acteur.agent_id, raison,
            "demande_retiree", data, ev.texte("demande_retiree", data),
            now, by_session=acteur.session_id,
        )
        if sys_mid is not None:
            removed_ones.append(q.id)
    return removed_ones
