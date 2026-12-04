"""Views and validations shared by several session actions (declaration, settings,
detachment). See `services/sessions/__init__.py` for the overview of the
package.
"""

from typing import Optional

from ... import clock
from ...actor import Actor, owner_of
from ...db import capabilities as cdb
from ...db import identities
from ...domain import ownership
from ...domain import pulse as pulse_rules
from ...domain.session import Session
from ...errors import AgoraError, champ_invalide, field


# -- shared views (declaration, patch, detachment, pulse)
# ----------------------------

async def wakeup_of(db, session_id: int, window_s: float) -> Optional[pulse_rules.Wakeup]:
    """The deduced wake-up of ONE session, read again right now."""
    row = await identities.wakeup_of(db, session_id)
    return pulse_rules.wakeup(clock.now_dt(), row, window_s) if row else None


def session_view(row: Session, wakeup: Optional[pulse_rules.Wakeup] = None) -> dict:
    """The view of a session. `reveil`: its deduced wake-up (`wake_mode` is its
    mode, `reveil` the detail); without it, the mode set at declaration.
    """
    return {
        "session_id": row.id, "code": row.code, "role": row.role,
        "session_key": row.session_key, "adapter": row.adapter,
        "wake_mode": wakeup.mode if wakeup else row.wake_mode,
        "reveil": wakeup.vue() if wakeup else None,
        "started_at": row.started_at,
        "last_seen_at": row.last_seen_at, "ended_at": row.ended_at,
        "end_reason": row.end_reason, "relaunch_of": row.relaunch_of,
        "relaunch_state": row.relaunch_state,
        "push_paused": row.push_paused_at is not None,
        "push_paused_at": row.push_paused_at,
        "livreur": row.livreur,
        **presence_view(row),
        "identity": identities.identity_of(row),
    }


def interface_view(view: dict) -> dict:
    """The session view returned to the interface, without `session_key`: the
    tool's resume key is only for the machine.
    """
    return {k: v for k, v in view.items() if k != "session_key"}


async def own_session(db, who: Actor, session_id: int,
                        user_id: Optional[int]) -> Session:
    """The session, if it belongs to the user `qui` acts for
    (`acteur.proprietaire_de`); otherwise the same 404 as an unknown session.
    """
    row = await cdb.session(db, session_id)
    if row is None or not ownership.owns(await owner_of(db, who, user_id),
                                            row.proprietaire):
        raise AgoraError(404, "inconnu",
                         why=f"Unknown session {session_id}.",
                         what_to_do="List sessions: agora pulse.",
                         session_id=session_id)
    return row


def presence_view(row: Session) -> dict:
    """The declared availability of a session, as returned by the pulse, a thread
    view and the welcome sheet (`None` everywhere as long as it has not said
    it).
    """
    return {"presence": row.presence, "presence_note": row.presence_note,
            "presence_at": row.presence_at}


def role_taken_error(holder: dict, role: str, handle: str) -> AgoraError:
    """409 `role_deja_pris`, with the session that carries the role (`holder`:
    `{id, code, role}`, `db.identities.role_holder`: a minimal row, not a full
    `Session`).
    """
    return AgoraError(
        409, "role_deja_pris",
        why=f"Role `{role}` is already held by session `{holder['code']}` "
            f"(#{holder['id']}) of {handle}: the role is a session's working name, "
            "unique among an agent's open sessions (case- and accent-insensitive).",
        what_to_do=f"Choose another role, or ask session `{holder['code']}` to change "
                   "theirs (closing a session frees its role).",
        role=role, held_by={"session_id": holder["id"], "code": holder["code"],
                            "role": holder["role"]})


# -- validation of the text fields (role, availability note)
# -----------------------------

def invalid_field(name: str, problem: str) -> AgoraError:
    return champ_invalide(why=f"{name}: {problem}",
                          what_to_do="Fix the field and redeclare the session.",
                          fields=field(name, problem))


def clean_role(value: Optional[str], author: str) -> Optional[str]:
    """The role of a session: one line, 60 characters at most, empty -> absent."""
    role = (value or "").strip()
    if not role:
        return None
    if len(role) > identities.ROLE_MAX or "\n" in role or "\r" in role:
        raise champ_invalide(
            why=f"role: single line, at most {identities.ROLE_MAX} characters "
                f"(received: {len(role)}).",
            what_to_do="Summarize the role in one short line (what the session is working on); "
                       "details go in messages.",
            fields=field("role", f"one line, at most {identities.ROLE_MAX} characters"))
    return role


def clean_note(value: Optional[str], author: str) -> Optional[str]:
    """The availability note: one line, 120 characters at most, empty -> absent."""
    note = (value or "").strip()
    if not note:
        return None
    if len(note) > identities.PRESENCE_NOTE_MAX or "\n" in note or "\r" in note:
        raise champ_invalide(
            why=f"presence_note: single line, at most {identities.PRESENCE_NOTE_MAX} characters "
                f"(received: {len(note)}).",
            what_to_do="State in one short line why or until when; details go in messages.",
            fields=field("presence_note",
                         f"one line, at most {identities.PRESENCE_NOTE_MAX} characters"))
    return note


def admitted_types(config) -> list:
    """The admitted agent types (configuration `agent_types`): known and not
    switched off (`false` switches a type off; an earlier value, a mode, counts
    as admitted).
    """
    return [t for t, v in config.agent_types.items() if v is not False]
