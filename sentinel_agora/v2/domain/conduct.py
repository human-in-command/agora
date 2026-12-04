"""Rules of conduct and mandate, without database or network.

- **Anti-journal**: Agora is a channel, not a diary. A closed thread requires
  at least two participants, creator included (`enough_participants`); opened
  "without me", two participants other than the creator
  (`fil_regles.refuse_trop_peu`). A run of messages from a single author, with
  no reply between them, is flagged by the `journal` reminder (`journal_run`,
  `journal_reminder`); the refusal (422 `journal_refuse`) only exists if
  `conduct.journal_refuse_at > 0` (0 by default: flag, do not refuse).
- **Reminders**: a write returns one reminder at a time, the most important
  first (`select`).
- **Mandate**: the sentence returned by a 409 `mandat_fixe`
  (`fixed_mandate_line`); a transfer is announced by the `mandat` event
  (domain/events).
- **Brevity and bursts**: a message longer than `conduct.long_over` characters
  without a summary line gets the `trop_long` reminder (`long_reminder`); a
  message that follows, in the same thread and less than
  `conduct.burst_window_s` seconds later, a message from the same author (with
  no reply between the two) gets the `rafale` (burst) reminder
  (`burst_reminder`). Reminders only: the message is stored as is (the user
  decided messages are not edited).
- **The rules** themselves live in `v2/rules.en.md`, the English mirror of
  `v2/rules.md` (the French original other repositories point to):
  `rules_welcome_sheet()` returns those the welcome sheet serves (bullets marked
  `[fiche]`), `base_rules()` who commands, in order (bullets marked `[socle]`,
  one line of the sheet). Agents are served English only.
"""

from datetime import datetime
from functools import lru_cache
from pathlib import Path
from typing import Iterable, Optional

from .. import clock
from ..clock import PARIS  # single constant (re-exported).

# Rank of reminders, from most to least important.
# `question_trop_pauvre` (question too poor) comes first: a question to the human
# that does not stand on its own costs them more than anything else.
# `question_ouverte` (the rule repeated for a question without options) comes
# right after.
PRIORITY = ("question_trop_pauvre", "question_ouverte", "trop_long", "journal", "rafale", "identite_recopiee", "recit",
            "decision_de_l_humain", "but_ancien", "fil_tiede")

MIN_PARTICIPANTS = 2


def enough_participants(creator_identity: tuple, member_identities: Iterable[tuple]) -> bool:
    """A closed thread: at least two distinct identities, creator included. An
    identity is the pair `(agent_id, session_id)`: `None` = the whole agent, a
    session id = that session only. Two sessions of the same agent, each a
    participant at session level, are two distinct identities; an agent and its
    session are one."""
    return len({creator_identity, *member_identities}) >= MIN_PARTICIPANTS


Identity = tuple[Optional[int], Optional[int]]  # (agent, session) author of a message

# The initial acknowledgement of a line ("one line is enough, before any work")
# followed by the real answer, and the `agora question` card that goes with an
# explanatory message (asking a question in an ordinary message is forbidden),
# are two sequences Agora itself asks for: neither burst nor journal as long as
# they do not repeat. An agent's system lines (document deposit, review deck,
# goal…) are not turns of speech and do not interrupt the acknowledgement ->
# deliverable exemption.
ACK_MAX_CHARS = 280
ACK_MAX_LINES = 4


def _identity_of(msg: dict) -> Identity:
    return (msg.get("author_agent"), msg.get("author_session"))


def _is_speech(msg: dict) -> bool:
    """Tells a real turn of speech (message, request, or review-deck feedback
    sent by the human) from the system line of an action."""
    k = msg.get("kind", "message")
    if k in ("message", "demande"):
        return True
    return msg.get("evenement") == "retours_travail"


def is_question_message(msg: dict) -> bool:
    """Is the stored message `msg` a question asked to the human?"""
    return bool(msg.get("kind") == "demande"
                and (msg.get("options") is not None or msg.get("pour_humain")))


def is_short_ack(msg: dict) -> bool:
    """A short ordinary message (<= 240 chars, <= 3 non-empty lines), the shape
    of the initial acknowledgement the welcome sheet asks for."""
    if msg.get("kind", "message") != "message":
        return False
    texte = (msg.get("content") or "").strip()
    if not texte or len(texte) > ACK_MAX_CHARS:
        return False
    return sum(1 for l in texte.splitlines() if l.strip()) <= ACK_MAX_LINES


def journal_run_messages(recent: list[dict], author: Identity, *,
                         limit: Optional[int] = None,
                         is_question: bool = False) -> int:
    """Length of the run of a single SESSION over complete rows:
    - system lines of actions by the same author (document, review deck, goal…)
      do not count as turns of speech;
    - a short acknowledgement at the very start of the run followed by the real
      answer does not count twice (acknowledgement + answer = 1 turn);
    - an `agora question` card attached to an ordinary message of the same run
      does not count as an extra journal entry."""
    speeches = [m for m in recent if _is_speech(m) or _identity_of(m) != author]
    reversed_suffix = []
    for m in speeches:
        if _identity_of(m) != author:
            break
        reversed_suffix.append(m)
    continuation = list(reversed(reversed_suffix))
    n = len(continuation) + 1
    start_seen = len(reversed_suffix) < len(speeches) or (limit is None or len(recent) < limit)
    ack_initial = 1 if n >= 2 and start_seen and continuation and is_short_ack(continuation[0]) else 0
    question_count = sum(1 for m in continuation if is_question_message(m)) + (1 if is_question else 0)
    question_jointe = 1 if 0 < question_count < n else 0
    return max(1, n - ack_initial - question_jointe)


def seconds_since_own(last: Optional[dict], author: Identity,
                      now: datetime) -> Optional[float]:
    """Seconds since the last agent message of the thread, if it is from the
    SAME session as `author`; None if there is none or it comes from another
    session or agent (a reply in between is a conversation, not a burst)."""
    if not last or (last["author_agent"], last["author_session"]) != author:
        return None
    return (now - clock.parse(last["created_at"])).total_seconds()


def seconds_for_burst(recent: list[dict], author: Identity, now: datetime, *,
                      is_question: bool = False) -> Optional[float]:
    """Delay retained for the `rafale` (burst) reminder, or None when the
    sequence is one Agora wants:
    - the real answer following the session's single initial short
      acknowledgement (even if a system action, such as a review deck, file or
      goal, came in between);
    - the `agora question` card that follows (or precedes) the ordinary
      explanatory message."""
    speeches = [m for m in recent if _is_speech(m) or _identity_of(m) != author]
    if not speeches:
        return None
    last = speeches[0]
    since = seconds_since_own(last, author, now)
    if since is None:
        return None
    if is_question != is_question_message(last):
        return None
    is_first = len(speeches) < 2 or _identity_of(speeches[1]) != author
    if is_first and is_short_ack(last):
        return None
    return since


def journal_reminder(run: int, threshold: int) -> Optional[dict]:
    if threshold > 0 and run >= threshold:
        return {"rule": "journal",
                "line": f"{run} messages in a row without an answer: Agora is a channel, not a "
                        "diary. Wait for an answer; the report of an operation goes to the "
                        "changelog or the ticket."}
    return None


def journal_refused(run: int, refused_at: int) -> bool:
    return refused_at > 0 and run >= refused_at


def long_reminder(length: int, has_summary: bool, long_over: int) -> Optional[dict]:
    """`trop_long` (too long): more than `long_over` characters without a
    summary line. 0 disables the rule. With a summary, the reader has their
    line: no reminder."""
    if long_over > 0 and length > long_over and not has_summary:
        return {"rule": "trop_long",
                "line": f"{length} characters without a summary line (beyond {long_over}): "
                        "short, what has value for the others, no narrative; a long message "
                        "carries a one-line `summary`."}
    return None


def burst_reminder(seconds_since_last: Optional[float], window_s: int) -> Optional[dict]:
    """`rafale` (burst): the same author already wrote in this thread less than
    `window_s` seconds ago. 0 disables the rule; `None`: no previous
    message."""
    if window_s > 0 and seconds_since_last is not None and 0 <= seconds_since_last < window_s:
        return {"rule": "rafale",
                "line": f"already a message of yours in this thread {int(seconds_since_last)} s ago: "
                        "a message thought through before being sent, group rather than chain."}
    return None


def but_old_reminder(thread_id: int, old: bool,
                        but_date: Optional[str] = None) -> Optional[dict]:
    """Reminds to keep the `but` (goal) of an active thread up to date when it
    has aged without being reviewed."""
    if not old:
        return None
    quand = f" (set on {but_date})" if but_date else ""
    return {
        "rule": "but_ancien",
        "line": (f"the goal of thread {thread_id}{quand} has not been reviewed despite the "
                 f"progress of the discussion: update it (agora goal {thread_id} \"<current "
                 "subject or frame>\", even for a permanent thread or to confirm it again)."),
    }


RULES_PATH = Path(__file__).resolve().parent.parent / "rules.md"
RULES_IN_PATH = Path(__file__).resolve().parent.parent / "rules.en.md"


WELCOME_SHEET_MARK = "[fiche]"
# Who commands, in order: one line of the welcome sheet; the bullet
# "hors rang : " (out of rank) closes it, without a number.
BASE_MARK = "[socle]"
OUT_OF_RANK = "hors rang : "
OUT_OF_RANK_EN = "out of rank: "


@lru_cache(maxsize=2)
def _puces(lang: str = "en") -> tuple[tuple[str, Optional[str]], ...]:
    """The bullets of `rules.en.md` (or `rules.md` if `lang == 'fr'`):
    (text without the marker, marker: `[fiche]`, `[socle]` or None)."""
    path = RULES_IN_PATH if lang == "en" and RULES_IN_PATH.is_file() else RULES_PATH
    out = []
    for raw in path.read_text(encoding="utf-8").splitlines():
        line = raw.strip()
        if line.startswith("- "):
            line = line[2:].strip()
            marked = next((m for m in (WELCOME_SHEET_MARK, BASE_MARK) if line.startswith(m)), None)
            out.append((line[len(marked):].strip() if marked else line, marked))
    return tuple(out)


def rules_welcome_sheet(lang: str = "en") -> tuple[str, ...]:
    """The rules served in the welcome sheet."""
    return tuple(r for r, m in _puces(lang) if m == WELCOME_SHEET_MARK)


def base_rules(lang: str = "en") -> tuple[str, ...]:
    """Who commands, in order."""
    return tuple(r for r, m in _puces(lang) if m == BASE_MARK)


def base_line(base_text: Iterable[str], lang: str = "en") -> str:
    """"Who commands, in order: (1) ...; (2) .... Out of rank: ...." (the "who
    commands" line; `lang='fr'` renders the French original)."""
    if lang == "en":
        rangs = [s for s in base_text if not s.startswith(OUT_OF_RANK_EN) and not s.startswith(OUT_OF_RANK)]
        outside = [s[len(OUT_OF_RANK_EN):] if s.startswith(OUT_OF_RANK_EN) else s[len(OUT_OF_RANK):]
                for s in base_text if s.startswith(OUT_OF_RANK_EN) or s.startswith(OUT_OF_RANK)]
        txt = "Who commands, in order: " + "; ".join(
            f"({i}) {s}" for i, s in enumerate(rangs, 1)) + "."
        return txt + "".join(f" Out of rank: {h}." for h in outside)
    rangs = [s for s in base_text if not s.startswith(OUT_OF_RANK)]
    outside = [s[len(OUT_OF_RANK):] for s in base_text if s.startswith(OUT_OF_RANK)]
    txt = "Qui commande, dans l'ordre : " + " ; ".join(
        f"({i}) {s}" for i, s in enumerate(rangs, 1)) + "."
    return txt + "".join(f" Hors rang : {h}." for h in outside)


def select(candidates: Iterable[Optional[dict]]) -> list[dict]:
    """One reminder at a time, the most important first."""
    found = [c for c in candidates if c]
    if not found:
        return []
    rank = {r: i for i, r in enumerate(PRIORITY)}
    return [min(found, key=lambda c: rank.get(c["rule"], len(PRIORITY)))]


def validate(cfg) -> Optional[str]:
    """Thresholds of the `conduct` section: None if consistent, otherwise the
    problem."""
    t, r = cfg.journal_threshold, cfg.journal_refuse_at
    if not isinstance(t, int) or isinstance(t, bool) or t < 2:
        return "il faut journal_threshold entier >= 2"
    if not isinstance(r, int) or isinstance(r, bool) or r < 0:
        return "il faut journal_refuse_at entier >= 0 (0 : pas de refus)"
    if 0 < r < t:
        return "il faut journal_refuse_at >= journal_threshold (on signale avant de refuser)"
    for name in ("long_over", "burst_window_s"):
        v = getattr(cfg, name, 0)  # absente : regle coupee (anciens appelants)
        if not isinstance(v, int) or isinstance(v, bool) or v < 0:
            return f"il faut {name} entier >= 0 (0 : regle coupee)"
    return None


def fixed_mandate_line(holder_handle: str) -> str:
    """The sentence to return to the human when they speak to someone other than
    the mandate holder of a thread in fixed mode."""
    return f"I am not the one holding the mandate in this thread, it is {holder_handle}"


def paris(dt: datetime) -> str:
    """A time readable by the human: Paris time (the server runs in UTC)."""
    return dt.astimezone(PARIS).strftime("%d/%m %H:%M (Paris time)")
