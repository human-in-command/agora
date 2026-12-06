"""Emoji reactions on a message (variant A of the mock-ups). Pure rules: no
access to `db`.

- The set: twelve emojis, in palette order, with their label. It lives here and
  not in a database CHECK: the owner can revisit it after use without a
  migration.
- A reaction is attached to the targeted message: no new line or event in the
  thread. Only the web interface's human posts them.
- Notification: on posting only, to the agent that authored the message (never
  for a human's message or a system line), through a breadcrumb entry of kind
  `reaction` (the existing channel: the Go client drops it as is). Nothing on
  removal, no reminder.
- An agent session reacts too (`agora reagir`), by the emoji or its label typed
  without accents or case, dashes for spaces (`resoudre`, `CLES`); never on its
  own message (`propre_message`). In "who reacted", the session name
  (`nom_reacteur`).
"""

from __future__ import annotations

import re
import unicodedata
from typing import Iterable, Optional

from .breadcrumbs import ARIANE_LINE_MAX

# Twelve historical shortcuts, kept in the same order as `JEU` of
# `static/js/reactions-pur.js` and the CLI help (`test_reactions_680/683`). Beyond
# these named shortcuts, any single true Unicode emoji (`est_emoji_unique`,
# <= 16 code points) is now accepted as a reaction.
PLAY = (("👍", "Agreed"), ("❤️", "Love it"), ("🎉", "Well done"), ("👏", "Bravo"),
       ("🙏", "Thanks"), ("✅", "Approved"),
       ("👀", "Looking"), ("🤔", "To think about"), ("🚀", "Go ahead"), ("⚠️", "Warning"),
       ("😕", "Not convinced"), ("👎", "Disagree"))
EMOJIS = tuple(e for e, _ in PLAY)
LABELS = dict(PLAY)
# Extra labels for common emojis outside the initial set.
EXTENDED_LABELS = {
    **LABELS,
    "😂": "Laughing",
    "🤣": "ROFL",
    "😘": "Kiss",
    "🥰": "Adorable",
    "💋": "Big kiss",
    "😚": "Little kiss",
    "🫂": "Hug",
    "🤌": "Chef’s kiss",
    "😆": "Haha",
    "😅": "Oops",
    "😭": "In tears",
    "🔥": "Fire",
    "🤯": "Mind-blowing",
    "💡": "Good idea",
    "💯": "100%",
    "🥳": "Party",
    "😍": "Heart eyes",
    "🤩": "Star-struck",
    "😎": "Cool",
    "🫡": "Copy that",
    "🙌": "Hooray",
    "💪": "Strong",
    "🎯": "Bullseye",
    "⚡": "Lightning",
    "💀": "Dead",
    "🤦": "Facepalm",
    "🤷": "Shrug",
}
# Extra text aliases accepted by `resoudre` (in addition to `CLES`).
EXTRA_ALIASES = {
    "d-accord": "👍",
    "j-adore": "❤️",
    "bien-joue": "🎉",
    "merci": "🙏",
    "valide": "✅",
    "je-regarde": "👀",
    "a-reflechir": "🤔",
    "vas-y": "🚀",
    "attention": "⚠️",
    "pas-convaincu": "😕",
    "pas-d-accord": "👎",
    "mort-de-rire": "😂",
    "mdr": "😂",
    "plie-de-rire": "🤣",
    "bisou": "😘",
    "bisous": "😘",
    "canon": "🔥",
    "feu": "🔥",
    "bluffant": "🤯",
    "bonne-idee": "💡",
    "100": "💯",
}
EMOJI_LEN_MAX = 16
# The kind of the breadcrumb entry carrying the notification (CHECK of
# `breadcrumbs.kind`).
KIND_BREADCRUMB = "reaction"
EXCERPT_MAX = 80
ELLIPSIS = "…"
FOOTER = 'No reply expected — end your turn with "Done.".'
TYPE_HUMAIN = "humain"


def _is_base_emoji(cp: int) -> bool:
    """Whether the Unicode code point belongs to the standard emoji /
    pictograph blocks (excluding ASCII digits and letters)."""
    return (
        0x1F000 <= cp <= 0x1FAFF     # Mahjong, Dominos, Emoticons, Symbols & Pictographs, Supplemental…
        or 0x2600 <= cp <= 0x27BF    # Misc Symbols & Dingbats (☀️, ✅, ❤️, ⚠️, ✨…)
        or 0x2300 <= cp <= 0x23FF    # Misc Technical (⏰, ⏳, ⌚…)
        or 0x2B00 <= cp <= 0x2BFF    # Misc Symbols and Arrows (⭐, ⬆️…)
        or cp in (0x00A9, 0x00AE, 0x203C, 0x2049, 0x2122, 0x2139, 0x2194, 0x2195,
                  0x2196, 0x2197, 0x2198, 0x2199, 0x21A9, 0x21AA, 0x25AA, 0x25AB,
                  0x25B6, 0x25C0, 0x25FB, 0x25FC, 0x25FD, 0x25FE, 0x2934, 0x2935,
                  0x3030, 0x303D, 0x3297, 0x3299)
    )


def _is_emoji_modifier(cp: int) -> bool:
    """Variation selector, Fitzpatrick skin tone, subdivision flag tag."""
    return (
        cp in (0xFE0E, 0xFE0F, 0x20E3)
        or 0x1F3FB <= cp <= 0x1F3FF
        or 0xE0020 <= cp <= 0xE007F
    )


def is_single_emoji(s: Optional[str]) -> bool:
    """Checks that `s` is a single valid Unicode emoji grapheme (1 to 16 code
    points, to respect SQLite's `CHECK (length(emoji) <= 16)`): simple emoji,
    with `U+FE0F` selector, skin tone, 2-regional-letter flag or ZWJ sequence
    (`U+200D`, e.g. `🤦‍♂️`). Refuses any ordinary text, space or sequence of
    several distinct emojis (`👍👎`)."""
    if not isinstance(s, str) or not (1 <= len(s) <= EMOJI_LEN_MAX):
        return False
    cps = [ord(c) for c in s]
    # Drapeau regional : exactement 2 Regional Indicator Symbols consecutifs.
    if len(cps) == 2 and all(0x1F1E6 <= cp <= 0x1F1FF for cp in cps):
        return True
    # Keycap (#️⃣, *️⃣, 0️⃣..9️⃣)
    if len(cps) in (2, 3) and cps[-1] == 0x20E3 and cps[0] in (
        0x0023, 0x002A, *range(0x0030, 0x003A)
    ) and all(cp in (0xFE0F, 0x20E3) for cp in cps[1:]):
        return True
    wait_base = True
    seen_base = False
    for cp in cps:
        if cp == 0x200D:  # Zero-Width Joiner: joins two bases into one emoji
            if wait_base or not seen_base:
                return False
            wait_base = True
        elif _is_base_emoji(cp):
            if not wait_base:
                return False  # two bases without ZWJ = two emojis stuck together (e.g. "😂😂")
            seen_base = True
            wait_base = False
        elif _is_emoji_modifier(cp):
            if wait_base or not seen_base:
                return False
        else:
            return False
    return seen_base and not wait_base


def valid_emoji(emoji: Optional[str]) -> bool:
    if not isinstance(emoji, str):
        return False
    # Bare ❤ and ⚠ (without U+FE0F) stay normalized to ❤️ / ⚠️.
    if emoji in ("❤", "⚠"):
        return False
    return emoji in LABELS or is_single_emoji(emoji)


# -- the reaction typed on the command line --------------------

VARIANT = "\ufe0f"  # emoji variation selector (❤️, ⚠️)


def cle(texte: Optional[str]) -> str:
    """The key of a label: without accents or case, every run of characters
    other than letters and digits (space, apostrophe) becomes a dash:
    « Pas d’accord » -> `pas-d-accord`, « À réfléchir » -> `a-reflechir`,
    « Vas-y » -> `vas-y`."""
    without_value = "".join(c for c in unicodedata.normalize("NFKD", texte or "")
                   if not unicodedata.combining(c))
    return re.sub(r"[^a-z0-9]+", "-", without_value.lower()).strip("-")


# The key of each label of the set, in palette order: what `agora reagir` accepts
# instead of the emoji (the command help lists them: test_reactions_683 checks
# alignment with connector/grammaire.json).
CLES = {cle(lib): e for e, lib in PLAY}


def resolve_target(texte: Optional[str]) -> Optional[str]:
    """The emoji designated by `texte`: the emoji itself (with or without its
    variation selector, surrounding spaces ignored), any single valid Unicode
    emoji, or the key of its label (`cle`). None otherwise."""
    if not isinstance(texte, str):
        return None
    t = texte.strip()
    if t in LABELS:
        return t
    if t and t + VARIANT in LABELS:
        return t + VARIANT
    if valid_emoji(t):
        return t
    k = cle(t) if t else ""
    return CLES.get(k) or EXTRA_ALIASES.get(k)


def own_message(auteur_agent: Optional[int], author_session_row: Optional[int],
                   agent_id: int, session_id: int) -> bool:
    """Is the message the reacting session's own? Written by it, or by its
    whole agent (a row without session). Another session of the same agent may
    react (two sessions of a repository talk to each other)."""
    if author_session_row is not None:
        return author_session_row == session_id
    return auteur_agent is not None and auteur_agent == agent_id


NO_REPOSITORY = "aucun"


def reactor_name(ligne: dict) -> str:
    """The name displayed in "who reacted": a human by name; a session by its
    role, otherwise "repository · code" (the code alone without a known
    repository), otherwise the agent name: the rule of `nomAffiche`
    (static/js/sessions-pur.js)."""
    if ligne.get("session_id") is None:
        return ligne.get("nom") or ""
    role, code, repo = ligne.get("session_role"), ligne.get("session_code"), ligne.get("repo")
    if role:
        return role
    if code:
        return f"{repo} · {code}" if repo and repo != NO_REPOSITORY else code
    return ligne.get("agent_name") or ligne.get("nom") or ""


_BARRIERE = re.compile(r"```[^\n]*")
_TITLE = re.compile(r"^\s*#{1,6}\s+")
_QUOTE = re.compile(r"^\s*>\s?")
_BULLET = re.compile(r"^\s*(?:[-*+]|\d+[.)])\s+")
_LINK = re.compile(r"!?\[([^\]]*)\]\([^)]*\)")
_CODE = re.compile(r"`([^`]*)`")
_BOLD = re.compile(r"(\*\*|__)(\S(?:.*?\S)?)\1")
_ITALIC = re.compile(r"(^|[^\w*])[*_](\S(?:.*?\S)?)[*_](?!\w)")


def readable_text(contenu: Optional[str]) -> str:
    """A message's text without its Markdown (headings, quotes, bullets, code
    fences, links, inline code, bold, italic), spaces collapsed. Following
    bullets are joined with " · " (same rule as `extraitLisible` of the
    interface, pourtoi-pur.js)."""
    raw_input = (contenu or "").replace("\r\n", "\n").replace("\r", "\n")
    raw_input = _BARRIERE.sub("", raw_input)
    lignes = []
    for ligne in raw_input.split("\n"):
        bullet = bool(_BULLET.match(ligne))
        x = _BULLET.sub("", _QUOTE.sub("", _TITLE.sub("", ligne))).strip()
        if x:
            lignes.append((x, bullet))
    s = " ".join(f"· {x}" if i and bullet else x for i, (x, bullet) in enumerate(lignes))
    s = _LINK.sub(r"\1", s)
    s = _CODE.sub(r"\1", s)
    s = _BOLD.sub(r"\2", s)
    s = _ITALIC.sub(r"\1\2", s)
    s = s.replace("**", "").replace("`", "")
    return " ".join(s.split())


def excerpt(contenu: Optional[str], limite: int = EXCERPT_MAX) -> str:
    """The excerpt of the targeted message: its readable text, at most `limite`
    characters ellipsis included, cut at a word (a single over-long word is cut
    sharp), without dangling punctuation before the ellipsis."""
    texte = readable_text(contenu)
    if len(texte) <= limite:
        return texte
    tete = texte[:limite - 1]
    if " " in tete and texte[limite - 1] != " ":
        tete = tete.rsplit(" ", 1)[0]
    tete = tete.rstrip(" ,;:—–-")
    return tete + ELLIPSIS


def notification_line(qui: str, emoji: str, message_id: int, excerpt_: str) -> str:
    """The text of the breadcrumb entry, under the header the client puts
    there (« [Agora · fil d'Ariane] reaction — <who> — fil N « subject » »):
    « <who> a réagi <emoji> à ton message <N> « <excerpt> » », then « Pas de
    réponse attendue. ». Fits in one breadcrumb line (200): only the excerpt
    is shortened if needed."""
    def compose(e: str) -> str:
        quoted = f' "{e}"' if e else ""
        return f"{qui} reacted {emoji} to your message {message_id}{quoted}\n{FOOTER}"

    ligne = compose(excerpt_)
    if len(ligne) > ARIANE_LINE_MAX and excerpt_:
        place = len(excerpt_) - (len(ligne) - ARIANE_LINE_MAX)
        ligne = compose(excerpt(excerpt_, place) if place > 1 else "")
    if len(ligne) > ARIANE_LINE_MAX:
        ligne = ligne[:ARIANE_LINE_MAX - len(FOOTER) - 2] + ELLIPSIS + "\n" + FOOTER
    return ligne


def to_notify(new_set: bool, author_kind: Optional[str], auteur_agent: Optional[int]) -> bool:
    """Is the message's author notified? On posting only (not on removal, not
    for an already posted reaction), and if they are an agent: neither a human
    nor a system line (without author)."""
    return bool(new_set) and auteur_agent is not None and author_kind not in (None, TYPE_HUMAIN)


def _rang(emoji: str, seen_set: list) -> tuple:
    if emoji in LABELS:
        return (0, EMOJIS.index(emoji))
    return (1, seen_set.index(emoji))


def _de(l: dict, lecteur: Optional[int], session: Optional[int]) -> bool:
    if l.get("session_id") is not None:
        return session is not None and l["session_id"] == session
    return lecteur is not None and l.get("user_id") == lecteur


def badges(lignes: Iterable[dict], lecteur: Optional[int],
              session: Optional[int] = None) -> dict[int, list[dict]]:
    """The badges of each message: `lignes` (message_id, emoji, user_id, nom,
    created_at; for a session: session_id, session_role, session_code, repo,
    agent_name), `lecteur` the user looking, `session` the session looking (an
    agent session). Per message, one badge per emoji, in palette order (an
    emoji outside the set, after, in order of first posting): `count`, `mine`
    (the reader posted it), `who` (who, in posting order, `moi` for the
    reader), `libelle`."""
    by_message: dict[int, dict[str, list[dict]]] = {}
    out_of_play: list[str] = []
    for l in sorted(lignes, key=lambda x: (x["message_id"], x["created_at"])):
        e = l["emoji"]
        if e not in LABELS and e not in out_of_play:
            out_of_play.append(e)
        by_message.setdefault(l["message_id"], {}).setdefault(e, []).append(l)
    out: dict[int, list[dict]] = {}
    for mid in sorted(by_message):
        groups = by_message[mid]
        out[mid] = [{
            "emoji": e, "libelle": EXTENDED_LABELS.get(e, e), "count": len(groups[e]),
            "mine": any(_de(l, lecteur, session) for l in groups[e]),
            "who": [{"nom": reactor_name(l), "moi": _de(l, lecteur, session)}
                    for l in groups[e]],
        } for e in sorted(groups, key=lambda x: _rang(x, out_of_play))]
    return out
