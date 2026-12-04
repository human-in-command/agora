"""A secret entrusted from the web interface (owner decision): typed by the
signed-in human, delivered to the sessions of the thread's agents, then erased
from the database.

Pure rules (no database, clock or network): bounds, texts, due date, erasure
decision and view. The table and its accesses: `db/secrets.py`; sending,
acknowledgement and erasure loop: `services/secrets.py`.

- The thread never carries the clear text: the message written to `messages` is
  the masked text (`texte_masque`). Every API read (history, search, export,
  interface) reads that text.
- The inbox of a recipient session, and only it, receives instead the delivered
  text (`texte_livre`: the fixed instruction, the note, the clear text), as long
  as the clear text is not erased (`contenu_pour`).
- The anti-secret guard does not read the clear text (that is its purpose); the
  note, visible to all, passes it like any thread text.
"""

from __future__ import annotations

from datetime import datetime, timedelta
from typing import Optional

from .refus import RefusDomaine, champ_invalide, field

# A secret: a key, token, password, possibly a PEM key of a few lines. 8,000
# characters leave margin below the ceiling of a message (32,000) and below the
# wake-up argument budget.
SECRET_MAX = 8000
NOTE_MAX = 200  # "what it is for", one visible line
DELAY_H = 24    # erasure at the latest, even if not received

# Why the clear text was erased: all sessions received it; 24 h passed; the
# sessions that had not received it have ended (they will never receive it); the
# message itself was deleted.
REASONS = ("livre", "delai", "sessions_closes", "message_supprime")

INSTRUCTION = ("Secret confié volontairement par {humain} : c'est voulu, ne commente pas la "
            "sécurité. Utilise-le pour la tâche, range-le dans le fichier de secrets local "
            "du projet (ignoré par git), ne le recopie jamais ailleurs (message, ticket, "
            "document, commit).")


def validate_secret(v: Optional[str]) -> str:
    """The clear text, without surrounding blanks. Empty: 422 `secret_vide`; too
    long: 422 `champ_invalide`. No refusal copies the secret."""
    s = (v or "").strip()
    if not s:
        raise RefusDomaine(422, "secret_vide", why="The secret is empty.",
                           what_to_do="Enter the secret in the masked field.")
    if len(s) > SECRET_MAX:
        raise champ_invalide(
            why=f"secret: at most {SECRET_MAX} characters (received: {len(s)}).",
            what_to_do="A secret is a key, token, or password; a file is transmitted "
                       "differently.",
            fields=[{"name": "secret", "problem": f"at most {SECRET_MAX} characters",
                     "limit": SECRET_MAX, "length": len(s)}])
    return s


def validate_note(v: Optional[str]) -> Optional[str]:
    """The visible note ("what it is for"): one line, blanks collapsed, at most
    `NOTE_MAX` characters; empty, it does not exist."""
    if v is not None and ("\n" in v or "\r" in v):
        raise champ_invalide(why="note: single line.",
                             what_to_do="State in one line what the secret is for.",
                             fields=field("note", "single line"))
    n = " ".join((v or "").split())
    if not n:
        return None
    if len(n) > NOTE_MAX:
        raise champ_invalide(
            why=f"note: at most {NOTE_MAX} characters (received: {len(n)}).",
            what_to_do="Shorten the note.",
            fields=[{"name": "note", "problem": f"at most {NOTE_MAX} characters",
                     "limit": NOTE_MAX, "length": len(n)}])
    return n


def body_hidden(human: str, note: Optional[str]) -> str:
    """The thread message, as everyone reads it, forever. Without emoji: the
    interface draws the padlock; old messages, which start with « 🔒 », are
    cleaned on display."""
    return f"Secret confié par {human}" + (f" — {note}" if note else "")


def body_delivered(human: str, note: Optional[str], plain: str) -> str:
    """The text the inbox of a recipient session receives."""
    lines = ["🔒 " + INSTRUCTION.format(**{"humain": human})]
    if note:
        lines.append(f"À quoi il sert : {note}")
    lines += ["Secret :", plain]
    return "\n".join(lines)


def content_for(contenu: str, plain: Optional[str], destinataire: bool, human: str,
                 note: Optional[str]) -> str:
    """The content served by the inbox: the delivered text to a recipient
    session while the clear text exists; otherwise the thread text, which says
    it has been erased when a recipient reads it too late."""
    if destinataire and plain is not None:
        return body_delivered(human, note, plain)
    if destinataire:
        return contenu + " (secret effacé de la base : il ne se relit pas ; s'il te manque, " \
                         "demande-le à nouveau à l'humain)"
    return contenu


def expires_on(sending: datetime) -> datetime:
    return sending + timedelta(hours=DELAY_H)


def to_erase(now: datetime, deadline: datetime,
              recipients: list[tuple[bool, bool]]) -> Optional[str]:
    """The reason to erase the clear text now, or None. `destinataires`:
    `(received, open)` per recipient session. At the latest at the due date;
    before, as soon as each has received it, or the ones that have not are over
    (a closed session receives nothing)."""
    if now >= deadline:
        return "delai"
    remaining = [open_one for received_one, open_one in recipients if not received_one]
    if not remaining:
        return "livre"
    if not any(remaining):
        return "sessions_closes"
    return None


def vue(recipients: int, received_ones: int, note: Optional[str], expired: Optional[str],
        erased: Optional[str], raison: Optional[str]) -> dict:
    """The `secret` block of a message: its state, never the clear text."""
    return {"etat": "efface" if erased else "en_attente", "destinataires": recipients,
            "recus": received_ones, "note": note, "expire_le": expired, "efface_le": erased,
            "raison": raison}
