"""The recipients of a request. See `services/demandes/__init__.py` for the
overview of the package.
"""

from typing import Optional

from ...db import identities, threads as tdb
from ...domain.thread_row import Thread
from ...errors import AgoraError
from .. import participants
from ._common import invalid


def targeted_human(humans: list[str], named_one: Optional[list[str]]) -> list[str]:
    """The recipient of a QUESTION to a human: pure decision. `humains`: the
    handles of the humans of the thread; `nomme`: `request.recipients`. Named:
    as is (resolution and participation are checked afterwards). Otherwise the
    only human of the thread; several: 422 `destinataire_requis` with the list;
    none: 422 `sans_humain`.
    """
    if named_one is not None:
        return named_one
    uniques = list(dict.fromkeys(humans))
    if len(uniques) == 1:
        return uniques
    if not uniques:
        raise AgoraError(
            422, "sans_humain",
            why="This thread has no human: the question would have nobody to address.",
            what_to_do="Bring the human into the thread (they join it through the interface), or write a"
                       " message without `request.question`.")
    listing = ", ".join(uniques)
    raise AgoraError(
        422, "destinataire_requis",
        why=f"This thread has several humans ({listing}): the question must name one.",
        what_to_do=f"Name the recipient in `request.recipients` (one of: {listing}); on the command line, `agora"
                   " ask <thread> --to <name>@agora`.",
        **{"humains": uniques})


async def recipients_for(db, t: Thread, s, spec) -> list[tuple[int, Optional[int]]]:
    """The recipient identities `(agent_id, session_id)` (`session_id` None: the
    whole agent). Each one must be a participant of the thread (422
    `destinataire_non_participant`); without a list, all the other
    participation rows, each at its level. Targeting a sister session is
    allowed; targeting one's own session, or one's whole agent (which includes
    it), is refused. `s`: the caller (`agent_id`, `session_id`: a session, or
    an `Acteur`).
    """
    parts = await tdb.participants(db, t.id)
    wanted = spec.recipients
    if spec.question:
        wanted = targeted_human([identities.handle(p.name, p.machine, p.agent_type) for p in parts
                              if p.agent_type == identities.HUMAN_TYPE], wanted)

    def is_me(aid: int, sid: Optional[int]) -> bool:
        return aid == s.agent_id and (sid is None or sid == s.session_id)

    if wanted is None:
        others = list(dict.fromkeys((p.agent_id, p.session_id) for p in parts
                                    if not is_me(p.agent_id, p.session_id)))
        if not others:
            raise AgoraError(
                422, "sans_destinataire",
                why=f"Thread {t.id} has no other participant: the request would have no recipient.",
                what_to_do="Bring the recipient into the thread, or write a message without `request`.", thread_id=t.id)
        return others
    if not wanted:
        raise invalid("request.recipients", "liste vide",
                       "request.recipients : liste vide.",
                       "Omettre `recipients` (tous les autres participants) ou en nommer.")
    # Only within the thread's scope; an error only details the caller's
    # agents.
    found = await participants.resolve(db, wanted, thread_row=t.id, acteur=s)
    _, caller = await participants.resolution_scope(db, thread_row=t.id, acteur=s)
    ids: list[tuple[int, Optional[int]]] = []
    outside: list[str] = []
    for a in found:
        handle = a.reference
        covered = await tdb.participant(db, t.id, a.agent_id, a.session_id)
        if a.session_id is None and covered is None:
            covered = (await tdb.participant_rows(db, t.id, a.agent_id) or [None])[0]
        if covered is None:
            outside.append(handle)
            continue
        if spec.question and a.agent_type != identities.HUMAN_TYPE:
            raise invalid("request.recipients", "not a human",
                           f"`{handle}` n'est pas un humain : `request.question` s'adresse a "
                           "un humain du fil.",
                           "Nommer un humain, ou omettre `question` pour une demande a un agent.")
        dest = await participants.in_thread(db, t, a, "la demande", caller)
        if is_me(*dest):
            raise invalid("request.recipients", "l'auteur ne se designe pas",
                           "Une demande ne s'adresse pas a son auteur (votre propre session, "
                           "ou votre agent entier qui la comprend).",
                           "Retirer votre propre handle de `recipients` ; pour une session "
                           "soeur, la viser par son code (`nom@machine#code`).")
        if dest not in ids:
            ids.append(dest)
    if outside:
        raise AgoraError(
            422, "destinataire_non_participant",
            why=" A request is addressed to participants of the thread; are not:"
                + ", ".join(outside) + ".",
            what_to_do=(f"Bring these agents in (agora invite {t.id} <addresses>, any participant can), then"
                        " send the request again."),
            thread_id=t.id, not_participants=outside)
    return ids
