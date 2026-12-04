"""The anchor of a block remark: the passage it targets, without database or
request.

The user comments on a Markdown document as they read: they select a passage,
and the remark keeps that passage (`citation`) and a few characters around it
(`avant`, `apres`), as rendered on screen, not the Markdown source. A quote is
never refused for not being found in the source: screen and source differ
(markup, links, spaces).

The anchor keeps the block's version at creation (`ancre_version`) and is
never rewritten. On read, its state is:

- `intact`: the block is still at that version;
- `retrouve` (found again): the block changed, but the quote still reads in
  it, spaces and Markdown markup ignored (`normaliser`);
- `modifie`: otherwise, the targeted passage is gone.

A global remark (no block) has no anchor (422 `champ_invalide`).
"""

from __future__ import annotations

import html
import re
import unicodedata
from typing import Optional

from .refus import RefusDomaine, champ_invalide, field

QUOTE_MAX = 1_000
# The interface shortens a long selection to "start […] end"; the state check
# finds it back by its two ends, in order.
CUT = " […] "
CONTEXT_MAX = 120

INTACT_ONE = "intact"
FOUND_AGAIN = "retrouve"
EDITED = "modifie"
STATES = (INTACT_ONE, FOUND_AGAIN, EDITED)

# What rendering removes or replaces: links and images (the link text stays),
# HTML tags (not an autolink `<https://…>`, whose address is displayed), list
# markers at line start, rules and table separators, then every space and
# formatting mark (angle brackets included: those of an autolink are not
# displayed).
_LINK = re.compile(r"!?\[([^\]]*)\]\([^)]*\)")
_LINK_REFERENCE = re.compile(r"!?\[([^\]]*)\]\[[^\]]*\]")
_BALISE = re.compile(r"</?[A-Za-z][^>:\n]*>")
_BULLET = re.compile(r"^[ \t]*(?:[-+*]|\d+[.)])[ \t]+", re.MULTILINE)
_RULE_LINE = re.compile(r"^[ \t|]*[-=:|]{3,}[ \t|:=-]*$", re.MULTILINE)
_MARKS = re.compile(r"[\s*_`~#<>|\\]+")


def _invalid(nom: str, problem: str, what: str) -> RefusDomaine:
    return champ_invalide(why=f"{nom} : {problem}", what_to_do=what, fields=field(nom, problem))


def validate(citation: Optional[str], avant: Optional[str] = None,
            apres: Optional[str] = None) -> dict:
    """The anchor to keep, as received (the text rendered on screen, nothing
    stripped): a quote of 1 to `CITATION_MAX` characters, not only spaces;
    `avant` and `apres` of 0 to `CONTEXTE_MAX`."""
    citation = citation or ""
    if not citation.strip():
        raise _invalid("ancre.citation", "citation vide",
                        "Citer le passage vise, tel qu'il s'affiche.")
    if len(citation) > QUOTE_MAX:
        raise _invalid("ancre.citation", f"{QUOTE_MAX} characters at most (received: {len(citation)})",
                        "Citer un passage plus court ; la remarque dit le reste.")
    out = {"citation": citation}
    for nom, value in (("avant", avant), ("apres", apres)):
        value = value or ""
        if len(value) > CONTEXT_MAX:
            raise _invalid(f"ancre.{nom}", f"{CONTEXT_MAX} characters at most (received: {len(value)})",
                            "Quelques mots autour du passage suffisent a le situer.")
        out[nom] = value
    return out


def refusal_globale() -> RefusDomaine:
    """A global remark targets the whole document: no passage."""
    return _invalid("ancre", "une remarque globale n'a pas d'ancre",
                     "Poser la remarque sur le bloc qui contient le passage "
                     "(POST .../blocs/<n>/remarques), ou sans ancre sur l'assemblage.")


def canonicalize(texte: Optional[str]) -> str:
    """The text as it is compared: NFC form, links and images reduced to their
    text, HTML tags, bullets, rules, entities, spaces and Markdown marks
    removed. Applied to the block source and to the quote alike."""
    t = unicodedata.normalize("NFC", texte or "")
    t = _LINK.sub(r"\1", t)
    t = _LINK_REFERENCE.sub(r"\1", t)
    t = _BALISE.sub("", t)
    t = _BULLET.sub("", t)
    t = _RULE_LINE.sub("", t)
    t = html.unescape(t)
    return _MARKS.sub("", t)


def etat(anchor_version: Optional[int], version_block: Optional[int],
         citation: Optional[str], body_block: Optional[str]) -> Optional[str]:
    """The state of the anchor: `intact`, `retrouve` or `modifie`; None
    without an anchor. `texte_bloc`: the block's current content (the caption
    for a file), read only if the version changed."""
    if anchor_version is None or citation is None:
        return None
    if version_block == anchor_version:
        return INTACT_ONE
    texte = canonicalize(body_block)
    if CUT in citation:
        start, _, end_of = citation.partition(CUT)
        to_whom, b = canonicalize(start), canonicalize(end_of)
        i = texte.find(to_whom) if to_whom else -1
        if i >= 0 and b and texte.find(b, i + len(to_whom)) >= 0:
            return FOUND_AGAIN
        return EDITED
    search_for = canonicalize(citation)
    if search_for and search_for in texte:
        return FOUND_AGAIN
    return EDITED
