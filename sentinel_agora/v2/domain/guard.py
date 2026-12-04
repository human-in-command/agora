"""The guards of written fields: the common bounds (one line, a subject);
the anti-secret guard has been removed.

Pure (no database, no clock). They belong to the domain: a dependency from
`domain` to `services` would recreate the forbidden chain
db -> domain -> services.
"""

from __future__ import annotations

from typing import Optional

from .refus import RefusDomaine

SUBJECT_MIN, SUBJECT_MAX = 3, 200
LINE_MAX = 300  # conclusion of a closing, reason of a reopening


def guard_text(fields: dict, author: str, tid: str = "",
               motifs: Optional[list] = None) -> None:
    """No effect any more: the anti-secret guard has been removed and Agora
    accepts any text. Kept so as not to touch the twenty or so callers;
    `motifs` is ignored."""
    return None


def one_line(value: Optional[str], name: str, code: str, why: str, what: str,
              limit: int = LINE_MAX) -> str:
    """A one-line field: empty -> 422 `code` (why, what); too long or multiline
    -> 422 `champ_invalide`."""
    v = (value or "").strip()
    if not v:
        raise RefusDomaine(422, code, why=why, what_to_do=what)
    if len(v) > limit or "\n" in v or "\r" in v:
        raise RefusDomaine(
            422, "champ_invalide",
            why=f"{name}: single line, at most {limit} characters (received: {len(v)}).",
            what_to_do="Summarize in one line; details go in a thread message.",
            fields=[{"name": name, "problem": f"one line, at most {limit} characters"}])
    return v


def sujet(subject: str) -> str:
    """A thread's subject: 3 to 200 characters after trimming."""
    subject = (subject or "").strip()
    if not (SUBJECT_MIN <= len(subject) <= SUBJECT_MAX):
        raise RefusDomaine(
            422, "champ_invalide",
            why=f"subject: {SUBJECT_MIN} to {SUBJECT_MAX} characters (received: {len(subject)}).",
            what_to_do="Give a short, clear subject.",
            fields=[{"name": "subject", "problem": f"{SUBJECT_MIN} to {SUBJECT_MAX} characters"}])
    return subject


def secret_with_escape(fields: dict, author: str, tid: str, config,
                             allow: bool) -> list[str]:
    """No effect any more: refuses nothing; always returns no reason. `allow`
    (`allow_secret_like`) is accepted and ignored, for clients already
    deployed."""
    return []
