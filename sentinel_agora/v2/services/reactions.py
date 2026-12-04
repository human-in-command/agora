"""React to a message with an emoji. Pure rules: `domain/reactions.py`; table:
`db/reactions.py`.

- Only the interface human reacts (their human row signs the notification;
  none, or several: 409 from `acteur.humain_requis`).
- The reaction is attached to the message: no new line, no event in the thread.
  The message must belong to the thread, have an author (not a system line: 409
  `ligne_systeme`) and not be erased (409 `message_efface`); an archived thread
  is refused.
- Only on setting, if the message is an agent's: a delivery entry of kind
  `reaction`, to the session that wrote the message (the whole agent if it has
  none). The machine's Go client drops it like any delivery entry, without a
  new version. Nothing on removal, nothing for a human's message, no follow-up.
- An agent session also reacts (`reagir_session`, `agora reagir`): thread
  participant (403 `non_participant`), never on its own message (409
  `propre_message`); the reaction is given by the emoji or its label
  (`domain/reactions.resoudre`). Notification: the same as for a human, signed
  with the session name (`fil_regles.qui_signe`); nothing for a human's message
  (they see the chip).
"""

from __future__ import annotations

from .. import actor
from ..db import delivery
from ..db import messages as mdb
from ..db import reactions as rdb
from ..domain import reactions as rx
from ..domain.thread_row import Thread
from ..domain.thread_rules import who_signs, refuse_if_archived
from ..errors import AgoraError, champ_invalide, field


def _emoji(emoji: str) -> str:
    # Normalizes bare ❤ / ⚠ if a browser or script sends them without U+FE0F.
    if emoji in ("❤", "⚠") and emoji + rx.VARIANT in rx.LABELS:
        emoji = emoji + rx.VARIANT
    if not rx.valid_emoji(emoji):
        raise champ_invalide(
            why=f"Invalid emoji: {emoji!r}. Expected a single emoji (e.g. {' '.join(rx.EMOJIS[:6])} 😂 🔥).",
            what_to_do="Pick an emoji from the picker.",
            fields=field("emoji", "a single Unicode emoji"))
    return emoji


async def _message(db, t: Thread, message_id: int):
    m = await mdb.get(db, message_id)
    if m is None or m.thread_id != t.id:
        raise AgoraError(404, "inconnu", why=f"No message {message_id} in thread {t.id}.",
                         what_to_do="Check the identifiers.", resource="message",
                         id=message_id)
    if m.author_agent is None or m.kind == "systeme":
        raise AgoraError(409, "ligne_systeme",
                         why=f"Message {message_id} in thread {t.id} is an Agora system line: "
                             "reactions only apply to authored messages.",
                         what_to_do="React to an agent or human message.", thread_id=t.id)
    if m.deleted_at is not None:
        raise AgoraError(409, "message_efface",
                         why=f"Message {message_id} in thread {t.id} is deleted.",
                         what_to_do="React to another message.", thread_id=t.id)
    return m


async def reagir(db, op, t: Thread, message_id: int, emoji: str, poser: bool, now: str) -> dict:
    """Sets (`poser`) or removes the reaction `emoji` of the interface user on the
    message. Returns the chips of the message for this reader, `change` (false:
    already set, or not set) and `notifie` (a delivery entry went to the author
    agent).
    """
    _emoji(emoji)
    refuse_if_archived(t)
    m = await _message(db, t, message_id)
    qui = await actor.interface_human(
        db, op, without="une reaction est signee par la ligne humaine de l'utilisateur",
        what_to_do_text="Se connecter avec un utilisateur qui a une identite humaine.",
        operation="reagit", thread_id=t.id)
    notified = False
    if poser:
        change = await rdb.poser(db, m.id, t.id, op.user_id, qui.agent_id, emoji, now)
        author_kind = m.auteur.identite.agent_type if m.auteur else None
        if rx.to_notify(change, author_kind, m.author_agent):
            ligne = rx.notification_line(qui.handle, emoji, m.id, rx.excerpt(m.content))
            ids = await delivery.emit(db, [(m.author_agent, m.author_session)], t.id,
                                      rx.KIND_BREADCRUMB, ligne, qui.agent_id, now)
            notified = bool(ids)
    else:
        change = await rdb.remove_record(db, m.id, op.user_id, emoji)
    badges = rx.badges(await rdb.of_message(db, m.id), op.user_id).get(m.id, [])
    return {"thread_id": t.id, "message_id": m.id, "emoji": emoji,
            "libelle": rx.EXTENDED_LABELS.get(emoji, emoji), "pose": poser, "change": change,
            "notifie": notified, "reactions": badges}


def _reaction(texte: str) -> str:
    emoji = rx.resolve_target(texte)
    if emoji is None:
        raise champ_invalide(
            why=f"Unknown reaction: {texte!r}. Available: "
                + ", ".join(f"{e} {c}" for c, e in rx.CLES.items()) + ".",
            what_to_do="Give the emoji or its label, without accents or case, hyphens for "
                       "spaces (agora help react).",
            fields=field("reaction", "one of the twelve palette emojis, or its label"))
    return emoji


def _not_participant(t: Thread) -> AgoraError:
    return AgoraError(403, "non_participant",
                      why=f"Only participants of thread {t.id} can react to its messages.",
                      what_to_do=f"Join the thread (agora join {t.id}) or request to join "
                                 f"(agora request-join {t.id} <reason>).",
                      thread_id=t.id)


async def reagir_session(db, qui, t: Thread, me, message_id: int, reaction: str, poser: bool,
                         now: str) -> dict:
    """Sets (`poser`) or removes the reaction of session `qui`
    (`acteur.depuis_session`) on a thread message. `me`: its participation
    (None: refusal). Same refusals as the interface on the message (unknown,
    system line, erased, archived thread), plus its own message. On setting on
    another agent's message, a delivery entry of kind `reaction` to the author
    session, the same text as for a human; nothing for a human's message,
    nothing on removal. Returns the chips of the message as seen by the
    session, `change`, `notifie`, the emoji and its label.
    """
    emoji = _reaction(reaction)
    refuse_if_archived(t)
    if me is None:
        raise _not_participant(t)
    m = await _message(db, t, message_id)
    if rx.own_message(m.author_agent, m.author_session, qui.agent_id, qui.session_id):
        raise AgoraError(409, "propre_message",
                         why=f"Message {message_id} in thread {t.id} is yours: reactions only "
                             "apply to other participants' messages.",
                         what_to_do="React to another participant's message.",
                         thread_id=t.id)
    notified = False
    if poser:
        change = await rdb.set_session(db, m.id, t.id, qui.session_id, qui.agent_id, emoji, now)
        author_kind = m.auteur.identite.agent_type if m.auteur else None
        if rx.to_notify(change, author_kind, m.author_agent):
            ligne = rx.notification_line(who_signs(qui, t), emoji, m.id, rx.excerpt(m.content))
            ids = await delivery.emit(db, [(m.author_agent, m.author_session)], t.id,
                                      rx.KIND_BREADCRUMB, ligne, qui.agent_id, now)
            notified = bool(ids)
    else:
        change = await rdb.remove_session(db, m.id, qui.session_id, emoji)
    badges = rx.badges(await rdb.of_message(db, m.id), None,
                             session=qui.session_id).get(m.id, [])
    return {"thread_id": t.id, "message_id": m.id, "emoji": emoji,
            "libelle": rx.EXTENDED_LABELS.get(emoji, emoji), "pose": poser, "change": change,
            "notifie": notified, "reactions": badges}


async def of_thread(db, thread_id: int, lecteur) -> dict[int, list[dict]]:
    """The chips of all the thread messages that have some, for `lecteur`."""
    return rx.badges(await rdb.of_thread(db, thread_id), lecteur)
