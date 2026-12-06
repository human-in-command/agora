"""Review decks (block documents): the rules, without database or request.

The classic document (`documents`) stays immutable: one deposit, one page. The
review deck is another type, attached to a thread, made of BLOCKS that are
added, edited, moved and archived one by one: an agent retouches one block
without depositing the document again.

- **Block**: stable identifier (its id, global), position in the document,
  author and owner (the agent that added it; proposals handle someone else's
  block), type `texte` (Markdown) or `piece` (an attachment of the same thread,
  with a caption), current version. Each write leaves its version in history;
  nothing is erased, a block is archived.
- **Expected version**: every write of an existing block carries it. A mismatch
  (someone wrote between read and write) is refused with 409
  `version_perimee`, with the current state of the block: re-read, carry over,
  resend.
- **Rights**: a thread participant opens a document and adds blocks; editing or
  archiving a block: its owner (same agent, all its sessions); moving it: its
  owner or the document's (tidying the document). A closed or archived thread
  refuses writes, like a deposit.
- **Status**: `a_voir` (to look at: a new block), `retenu` (kept), `ecarte`
  (discarded), `a_refaire` (to redo). Only the human decides it, through the web
  interface; an agent trying to set it gets a clear refusal (403
  `statut_reserve_humain`). The status is written to history (action `statut`),
  under the expected version.
- **Remark**: a text from the human or an agent attached to the block, not to
  the thread (no line in the thread). It does not change the block (no version,
  no history) and reads with it. A global remark has no block; it reads with the
  block remarks, in order.
- **Wake-up**: a remark or status change notifies the block's author alone: a
  breadcrumb entry (one link, one line), never the whole thread. If the
  authoring session handed off, the wake-up goes to the latest live successor.
  Nobody when the author performs the action themselves.
- **File dropped into the document**: a file sent straight to the document
  becomes a file WITHOUT carrier message (`pieces.message_id` null) and a
  `piece` block ("to look at", version 1). The thread receives a single grouped
  system line, « X a ajoute N fichiers a « T » » (event `document`, values
  `fichiers`, `blocs`, `document`), which wakes nobody; additions by the same
  author to the same document within a few minutes
  (`pieces.regroupement_s`) update the same line.
- **Section**: a block of type `section`, a title (first line, `#` optional) and
  a short description. It groups the blocks that follow it, until the next live
  section; blocks before the first one are outside any section. No status (422
  `sans_statut`), but remarks. Archiving a section only archives its title: its
  blocks join the previous one. The document's owner moves it with its blocks
  (`avec_blocs`), after another section or to the top (before the first
  section). A section can also carry an optional file and its caption: the
  context image of a deck to decide, shown next to its text, without decision,
  outside the counter.
- **Restoring**: the owner of an archived block makes it live again (action
  `restauration`).
- **Choices**: a deck to decide carries its choices
  (`documents_travail.choix`), set at opening; NULL: `CHOIX_DEFAUT`. A status
  is `a_voir` or the key of a choice; a `reprise` (rework) choice returns to
  "to look at" when the author edits the block.
- Foreseen by the model, without action yet: proposals
  (`domain/proposals.py`). The whole document is archived through
  `archive_le` / `archive_par` (not `archived_at`, which remains the document's
  foreseen, unwritten column; blocks are always archived through
  `archived_at`).
"""

from __future__ import annotations

import json
import re
import unicodedata
from typing import Iterable, Optional, Union

from .. import clock
from .breadcrumbs import ARIANE_LINE_MAX, ariane_line
from .refus import RefusDomaine, champ_invalide, field

# The title follows a document's. A text block carries the ceiling of a Markdown
# document (100,000). Some documents exceed 32,000; none exceeds 100,000.
TITLE_MAX = 200
CONTENT_MAX = 100_000
# `lire` (read): an old Markdown, or an `agora deposer` deposit: no status to
# decide. `trancher` (decide): a review deck opened to decide.
NATURE_READ = "lire"
NATURE_SETTLE = "trancher"
NATURE_KINDS = (NATURE_READ, NATURE_SETTLE)
CAPTION_MAX = 500
# For whom a document or deck is. `humain`: the user will read it; `agents`: a
# working note between agents (brief, handoff, plan, sub-session report).
RECIPIENT_HUMAN = "humain"
RECIPIENT_AGENTS = "agents"
RECIPIENTS = (RECIPIENT_HUMAN, RECIPIENT_AGENTS)
# What a history version did to the block. The v57 list remains that of the CHECK
# constraints of `SQL_V56` and `SQL_V57` (databases migrated in chain); a later
# version adds `restauration`.
OPERATIONS_V57 = ("ajout", "modification", "deplacement", "archivage", "statut")
OPERATIONS = OPERATIONS_V57 + ("restauration",)
# A title that groups the following blocks, until the next section.
TYPE_SECTION = "section"
TYPES = ("texte", "piece", TYPE_SECTION)
# A block's status, decided by the human alone. No database CHECK
# (`blocs.statut`, `blocs_versions.statut`): the list lives here, and in the
# document's choices.
STATUSES = ("a_voir", "retenu", "ecarte", "a_refaire")
STATUS_NEW = "a_voir"
STATUS_LABELS = {"a_voir": "à voir", "retenu": "retenu", "ecarte": "écarté",
                   "a_refaire": "à refaire"}
# The choices of a deck to decide that set none.
CHOICE_DEFAULT = (
    {"cle": "retenu", "libelle": "Retenu", "reprise": False},
    {"cle": "a_refaire", "libelle": "À refaire", "reprise": True},
    {"cle": "ecarte", "libelle": "Écarté", "reprise": False},
)
CHOICE_MIN, CHOICE_MAX = 2, 6
CHOICE_LABEL_MAX = 40
# A remark says what is right or wrong in a block: a few lines. Details, or another
# version of the text, go into a block.
REMARK_MAX = 4_000


def _invalid(nom: str, problem: str, what: str) -> RefusDomaine:
    return champ_invalide(why=f"{nom} : {problem}", what_to_do=what, fields=field(nom, problem))


def clean_title(raw: Optional[str]) -> str:
    """The title, spaces collapsed, 1 to `TITRE_MAX` characters."""
    title_text = " ".join((raw or "").split())
    if not 1 <= len(title_text) <= TITLE_MAX:
        raise _invalid("title", f"1 to {TITLE_MAX} characters (received: {len(title_text)})",
                        "Give a short, clear title: the thread and the deck list show it.")
    return title_text


def validate_nature(raw: Optional[str]) -> str:
    """The nature of an opened document, `trancher` by default."""
    if raw is None:
        return NATURE_SETTLE
    if raw not in NATURE_KINDS:
        raise _invalid("nature", f"{raw!r} is not among {' | '.join(NATURE_KINDS)}",
                        "`lire`: a deck to read, without statuses to decide; `trancher` "
                        "(default): each block awaits the human's decision.")
    return raw


def validate_recipient(raw: Optional[str]) -> Optional[str]:
    """The recipient stated by the caller, None if they say nothing."""
    if raw is None:
        return None
    if raw not in RECIPIENTS:
        raise _invalid("destinataire", f"{raw!r} is not among {' | '.join(RECIPIENTS)}",
                        "`humain`: the human will read it (`--for-human`); `agents`: a working "
                        "note between agents (`--note`).")
    return raw


# Why this recipient: the caller's output says it.
REASON_REQUEST = "demande"
REASON_HUMAN_IN_THREAD = "humain_dans_le_fil"
REASON_WITHOUT_HUMAN = "sans_humain"
REASON_TO_SETTLE = "a_trancher"


def resolve_recipient(request: Optional[str], nature: str,
                          human_in_thread: bool) -> tuple[str, str]:
    """The recipient of a deposit and why, `(destinataire, raison)`. A deck to
    decide is always `humain`: asking for `agents` is refused (422
    `champ_invalide`). Otherwise the caller said (`demande`), or, failing that,
    `humain` if a human row participates in the thread, `agents` otherwise."""
    request = validate_recipient(request)
    if nature == NATURE_SETTLE:
        if request == RECIPIENT_AGENTS:
            raise _invalid("destinataire",
                            "a deck to decide is always for the human",
                            "Remove `--note`: the human decides. For a note between agents, "
                            "open the deck with `--nature read`.")
        return RECIPIENT_HUMAN, REASON_TO_SETTLE
    if request is not None:
        return request, REASON_REQUEST
    if human_in_thread:
        return RECIPIENT_HUMAN, REASON_HUMAN_IN_THREAD
    return RECIPIENT_AGENTS, REASON_WITHOUT_HUMAN


def check_reclassification(nature: Optional[str], destinataire: Optional[str]) -> str:
    """The recipient set by the human (mandatory); a deck to decide stays for
    them (422 `champ_invalide`)."""
    if validate_recipient(destinataire) is None:
        raise _invalid("destinataire", f"required ({' | '.join(RECIPIENTS)})",
                        "Pass `humain` or `agents`.")
    if nature == NATURE_SETTLE and destinataire == RECIPIENT_AGENTS:
        raise _invalid("destinataire", "a deck to decide stays for the human",
                        "Only a document or a deck to read can be classified as a note.")
    return destinataire


def line_reclasse(who: str, title_text: str, destinataire: str, document_id: int,
                   thread_id: int, subject: str) -> str:
    """The breadcrumb line of a reclassification, for the author: « Clara a
    classé « … » en note, fil … » or « … pour lui, fil … » (at most 200: only
    the subject is shortened)."""
    end_of = "en note" if destinataire == RECIPIENT_AGENTS else "pour lui"
    return ariane_line(f"{who} a classé « {_shortened(title_text, 60)} » {end_of}, fil", thread_id, subject,
                       f" — agora assemblage lire {thread_id} {document_id}")


def _content(raw: Optional[str]) -> str:
    """The Markdown text of a block, kept as is (bytes included), non-empty."""
    if raw is None or not raw.strip():
        raise _invalid("contenu", "empty text", "Provide the block's Markdown text.")
    if len(raw) > CONTENT_MAX:
        raise _invalid("contenu", f"{len(raw)} characters, ceiling {CONTENT_MAX}",
                        f"Split into several blocks ({CONTENT_MAX} characters at most each).")
    return raw


def _caption(raw: Optional[str]) -> Optional[str]:
    """A file caption, spaces collapsed; empty: no caption."""
    legende = " ".join((raw or "").split())
    if len(legende) > CAPTION_MAX:
        raise _invalid("legende", f"{len(legende)} characters, ceiling {CAPTION_MAX}",
                        f"A caption of one or two lines ({CAPTION_MAX} characters at most).")
    return legende or None


def validate_caption(raw: Optional[str]) -> Optional[str]:
    """The caption of a file dropped into the document, read before its body
    (a refusal does not make the file be sent for nothing)."""
    return _caption(raw)


def validate_addition(type_: str, contenu: Optional[str], piece: Optional[int],
                  legende: Optional[str]) -> dict:
    """The block to add, by type: `texte` carries content, `piece` a file (and
    an optional caption), `section` a title and description, plus an optional
    file (the context image shown next to its text; its caption). Returns
    `{type, contenu, piece_id, legende}`."""
    if type_ not in TYPES:
        raise _invalid("type", f"{type_!r} is not among {' | '.join(TYPES)}",
                        "type `texte` (Markdown), `piece` (a thread attachment) or "
                        "`section` (a heading that groups the following blocks).")
    if type_ == TYPE_SECTION:
        texte = validate_section(contenu)
        if piece is None:
            if legende is not None:
                raise _invalid("legende", "a section without a file has no caption",
                                "The caption goes with the section's file (--file, "
                                "--attachment), or with a `piece` block.")
            return {"type": type_, "contenu": texte, "piece_id": None, "legende": None}
        return {"type": type_, "contenu": texte, "piece_id": piece,
                "legende": _caption(legende)}
    if type_ == "texte":
        if piece is not None:
            raise _invalid("piece", "a text block does not carry a file",
                            "Add the file in its own block (type `piece`).")
        if legende is not None:
            raise _invalid("legende", "a text block has no caption",
                            "The caption goes with a `piece` block.")
        return {"type": type_, "contenu": _content(contenu), "piece_id": None, "legende": None}
    if contenu is not None:
        raise _invalid("contenu", "a file block does not carry text",
                        "Put the text in a `texte` block, or in the caption.")
    if piece is None:
        raise _invalid("piece", "missing attachment",
                        "Attach the file to the thread first (agora attach), then pass its "
                        "number.")
    return {"type": "piece", "contenu": None, "piece_id": piece, "legende": _caption(legende)}


def validate_edit(type_: str, contenu: Optional[str], legende: Optional[str],
                         piece_id: Optional[int] = None) -> dict:
    """What changes: the text of a `texte` block or `section`, the caption of
    a `piece` block (an empty caption erases it) or of the file of a section
    that has one. The file itself is not replaced: another block."""
    if type_ == TYPE_SECTION:
        if legende is not None:
            if piece_id is None:
                raise _invalid("legende", "the section does not carry a file",
                                "The caption can be edited on a section carrying a file "
                                "(--attachment, --file), or on a `piece` block.")
            return {"legende": _caption(legende)}
        if contenu is None:
            raise _invalid("contenu", "missing new text",
                            "Send the full block text in `contenu`.")
        return {"contenu": validate_section(contenu)}
    if type_ == "texte":
        if legende is not None:
            raise _invalid("legende", "a text block has no caption",
                            "Send the new text in `contenu`.")
        if contenu is None:
            raise _invalid("contenu", "missing new text",
                            "Send the full block text in `contenu`.")
        return {"contenu": _content(contenu)}
    if contenu is not None:
        raise _invalid("contenu", "a file block does not carry text",
                        "Edit its caption (`legende`), or add a text block.")
    if legende is None:
        raise _invalid("legende", "missing new caption",
                        "Send the caption (empty to clear it).")
    return {"legende": _caption(legende)}


def check_version(block: dict, expected_one: int, vue: dict) -> None:
    """Is the expected version the current one? Otherwise 409
    `version_perimee`, with the current state of the block (`vue`): re-read,
    carry over, resend."""
    current = block["version"]
    if expected_one == current:
        return
    who = block.get("updated_by_name")
    by = f" (last write: {who})" if who else ""
    raise RefusDomaine(
        409, "version_perimee",
        why=f"Block {block['id']} is at version {current}{by}; you were writing against "
            f"version {expected_one}. Someone changed it since you read it.",
        what_to_do=f"Re-read the block (agora block read {block['thread_id']} {block['id']}, or "
                   "`bloc` in this refusal), carry your change over onto the current version, "
                   f"then resend with --version {current}.",
        thread_id=block["thread_id"], resource="bloc", id=block["id"],
        version_attendue=expected_one, version_courante=current, **{"bloc": vue})


def reject_si_archive(block: dict) -> None:
    """An archived block is no longer written (nothing is erased: it remains
    readable)."""
    if block.get("archived_at"):
        raise RefusDomaine(
            409, "bloc_archive",
            why=f"Block {block['id']} has been archived since {block['archived_at']}.",
            what_to_do="Its owner can restore it (agora block restore "
                       f"{block['thread_id']} {block['id']} --version {block['version']}); or "
                       "add a new block in its place (agora block add). Its text can still be "
                       f"read with agora block read {block['thread_id']} {block['id']}.",
            thread_id=block["thread_id"], resource="bloc", id=block["id"])


def can_write(caller_agent: Optional[int], owner: int) -> bool:
    """Edit or archive: the owner of the block (same agent)."""
    return caller_agent is not None and caller_agent == owner


def can_move(caller_agent: Optional[int], *, owner_block: int,
                  owner_doc: int) -> bool:
    """Move: the owner of the block, or of the document (who tidies)."""
    return caller_agent is not None and caller_agent in (owner_block, owner_doc)


def refusal_not_owner(block: dict, operation: str) -> RefusDomaine:
    verb = {"modifier": "edit", "deplacer": "move", "restaurer": "restore",
            "archiver": "archive"}.get(operation, operation)
    return RefusDomaine(
        403, "pas_proprietaire",
        why=f"Block {block['id']} is not yours: only its owner can {verb} it"
            + (" (or the deck's owner)." if operation == "deplacer" else "."),
        what_to_do="Add your own block (agora block add), or ask its owner for the change "
                   "in the thread.",
        thread_id=block["thread_id"], resource="bloc", id=block["id"])


def _after_unknown(apres: int, what: str) -> RefusDomaine:
    return _invalid("apres", f"{what} (received: {apres})",
                     "Pass the number of a block in this deck (agora deck read), or 0 "
                     "to put it at the top.")


def insertion_rank(ordre: list[int], apres: Optional[int]) -> int:
    """Where to insert a block in `ordre` (ids by position): at the end by
    default, at the top with 0, otherwise right after block `apres`."""
    if apres is None:
        return len(ordre)
    if apres == 0:
        return 0
    if apres not in ordre:
        raise _after_unknown(apres, "no block with this number in the deck")
    return ordre.index(apres) + 1


def order_after_move(ordre: list[int], bloc_id: int, apres: int) -> list[int]:
    """The order once `bloc_id` is placed after `apres` (0: top)."""
    if apres == bloc_id:
        raise _after_unknown(apres, "a block cannot be placed after itself")
    rest = [b for b in ordre if b != bloc_id]
    if apres != 0 and apres not in rest:
        raise _after_unknown(apres, "no block with this number in the deck")
    i = 0 if apres == 0 else rest.index(apres) + 1
    return rest[:i] + [bloc_id] + rest[i:]


def positions(ordre: list[int]) -> dict[int, int]:
    """The dense positions (1..n) of an order."""
    return {b: i for i, b in enumerate(ordre, start=1)}


# -- status and remarks ----------------------------------------------------------


def validate_status(raw: Optional[str], choix: Iterable[dict] = CHOICE_DEFAULT) -> str:
    """`a_voir` or the key of one of the document's `choix`, as is."""
    allowed = (STATUS_NEW, *(c["cle"] for c in choix))
    if raw not in allowed:
        raise _invalid("statut", f"{raw!r} is not among {' | '.join(allowed)}",
                        f"Choose from {', '.join(allowed)}: the choices of this deck.")
    return raw


def status_initial(type_: str) -> Optional[str]:
    """The status of a new block: `a_voir`, none for a section."""
    return None if type_ == TYPE_SECTION else STATUS_NEW


def refusal_without_status(thread_id: int, bloc_id: int) -> RefusDomaine:
    """A section is not decided: it tidies."""
    return RefusDomaine(
        422, "sans_statut",
        why=f"Block {bloc_id} is a section: a heading that groups the following blocks, "
            "with no status to decide.",
        what_to_do="Decide the blocks of the section one by one; a remark on the section "
                   "remains possible.",
        thread_id=thread_id, resource="bloc", id=bloc_id)


# -- choices of a deck to decide -----------------------------------------


def key_choice(libelle: str) -> str:
    """A choice's key, derived from its label: lower case without accents, `_`
    for the rest (« Je ne sais pas »: `je_ne_sais_pas`)."""
    without_accents = "".join(c for c in unicodedata.normalize("NFKD", libelle)
                           if not unicodedata.combining(c))
    return re.sub(r"[^a-z0-9]+", "_", without_accents.lower()).strip("_")


def _refusal_choice(problem: str) -> RefusDomaine:
    return _invalid("choix", problem,
                     f"From {CHOICE_MIN} to {CHOICE_MAX} choices, labels of 1 to {CHOICE_LABEL_MAX} "
                     "characters, distinct, for example [\"Yes\", \"No\", \"Unsure\"]; "
                     "without `choix`: Retenu, A refaire, Ecarte.")


def validate_choice(raw: Optional[list[Union[str, dict]]], nature: str) -> Optional[list[dict]]:
    """The choices set at opening: labels, or `{libelle, reprise}`. Returns
    `[{cle, libelle, reprise}]`, or None (no choices: the defaults). A deck to
    read carries none."""
    if raw is None:
        return None
    if nature != NATURE_SETTLE:
        raise _invalid("choix", "a deck to read has no choices",
                        "Open the deck with `nature: trancher`, or omit `choix`.")
    if not CHOICE_MIN <= len(raw) <= CHOICE_MAX:
        raise _refusal_choice(f"{len(raw)} choices")
    out: list[dict] = []
    for x in raw:
        libelle, reprise = (x, False) if isinstance(x, str) else (x.get("libelle"),
                                                                  x.get("reprise", False))
        libelle = " ".join((libelle or "").split())
        if not 1 <= len(libelle) <= CHOICE_LABEL_MAX:
            raise _refusal_choice(f"label of {len(libelle)} characters")
        item_key = key_choice(libelle)
        if not item_key or item_key == STATUS_NEW:
            raise _refusal_choice(f"{libelle!r} produces no key (letters or digits), or "
                               "gives a_voir, which is reserved")
        if any(c["cle"] == item_key for c in out):
            raise _refusal_choice(f"{libelle!r}: two choices share the same key {item_key!r}")
        out.append({"cle": item_key, "libelle": libelle, "reprise": bool(reprise)})
    return out


def choice_of_document(nature: Optional[str], raw_input: Optional[str]) -> list[dict]:
    """A document's choices: its own (JSON), the defaults for a deck to decide
    that set none, none for a deck to read."""
    if raw_input:
        return json.loads(raw_input)
    return [dict(c) for c in CHOICE_DEFAULT] if nature == NATURE_SETTLE else []


def label_status(statut: str, choix: Iterable[dict]) -> str:
    """The label of a status for a breadcrumb line: that of the chosen choice,
    otherwise the older one (« retenu », « a voir »)."""
    if statut in STATUS_LABELS:
        return STATUS_LABELS[statut]
    return next((c["libelle"] for c in choix if c["cle"] == statut), statut)


EXCERPT_MAX = 64


def block_excerpt(block: dict, limit: int = EXCERPT_MAX) -> str:
    """The excerpt that names a block in a line: its caption for a file,
    otherwise its first non-empty line (section title included), truncated to
    `limite` characters. Empty: « bloc »: the line at least says a block is
    targeted. Pure."""
    source = block.get("legende") if block.get("type") == "piece" else None
    if not source:
        lines = [l.strip() for l in _lines(block.get("contenu"))]
        source = next((l for l in lines if l), "")
    texte = " ".join(source.split())
    if len(texte) > limit:
        texte = texte[:limit - 1].rstrip() + "…"
    return texte or "bloc"


def resumptions(choix: Iterable[dict]) -> frozenset[str]:
    """The keys that return to "to look at" when the author edits the block."""
    return frozenset(c["cle"] for c in choix if c.get("reprise"))


# -- sections ---------------------------------------------------------

_TITLE_MARK = re.compile(r"\s{0,3}#{1,6}\s+")
_TITLE_CLOSE = re.compile(r"\s+#+\s*$")
_SECTION_TABLE_ROW = re.compile(r"^\s*\|.*\|\s*$")
_SECTION_TABLE_SEP = re.compile(r"^\s*\|[\s:-]+\|")
SECTION_CONTENT_MAX = 600
_SECTION_TOO_LONG_MSG = (
    "A section is a short chapter heading (optional intro up to 400 characters, "
    "no tables). Create the section heading alone, then add full content or "
    "tables as a separate text block."
)


def _section_has_markdown_table(text: str) -> bool:
    lines = text.replace("\r\n", "\n").replace("\r", "\n").split("\n")
    for i in range(len(lines) - 1):
        if (_SECTION_TABLE_ROW.match(lines[i])
                and _SECTION_TABLE_SEP.match(lines[i + 1])
                and "-" in lines[i + 1]):
            return True
    return False


def split_section(contenu: Optional[str]) -> tuple[str, str]:
    """(title, description) of a section: the first non-empty line, without its
    Markdown heading `#`, spaces collapsed; the rest, trimmed."""
    lines = _lines(contenu)
    if not lines:
        return "", ""
    first = lines[0]
    m = _TITLE_MARK.match(first)
    if m:
        first = _TITLE_CLOSE.sub("", first[m.end():])
    return " ".join(first.split()), "\n".join(lines[1:]).strip()


def validate_section(raw: Optional[str]) -> str:
    """A section's text, kept as is: a title of 1 to `TITLE_MAX` characters on
    the first line, an optional intro of at most `HEADER_MAX` (400) characters,
    at most `SECTION_CONTENT_MAX` (600) characters total, and no Markdown tables."""
    title_text, description = split_section(raw)
    if not title_text:
        raise _invalid("contenu", "missing section title",
                        "Write the title on the first line (`## Title`, or `Title`), with the "
                        "description below.")
    if len(title_text) > TITLE_MAX:
        raise _invalid("contenu", f"title of {len(title_text)} characters, ceiling {TITLE_MAX}",
                        "Use a short title; put details in the description or in a block.")
    normalized = (raw or "").replace("\r\n", "\n").replace("\r", "\n").strip()
    if (_js_length(description) > HEADER_MAX
            or _js_length(normalized) > SECTION_CONTENT_MAX
            or _section_has_markdown_table(normalized)):
        raise RefusDomaine(
            422, "section_too_long",
            why=_SECTION_TOO_LONG_MSG,
            what_to_do=_SECTION_TOO_LONG_MSG,
            fields=field("contenu", "section exceeds length or contains a table"))
    return raw


def convertible_to_section(type_: str, contenu: Optional[str]) -> bool:
    """The migration turns a header of a deck to decide into a section: the
    screen's rule (`est_entete`), and a text a section accepts."""
    if not is_header(type_, contenu):
        return False
    title_text, _ = split_section(contenu)
    return 1 <= len(title_text) <= TITLE_MAX


def sections_of_blocks(ordre: Iterable[tuple[int, str, bool]]) -> dict[int, Optional[int]]:
    """`ordre`: (id, type, archived) by position. Returns, for each block, the
    live section containing it (None: outside any section, or a live section,
    which does not contain itself). An archived section is a block like any
    other: it cuts nothing."""
    current: Optional[int] = None
    out: dict[int, Optional[int]] = {}
    for bid, type_, archive in ordre:
        if type_ == TYPE_SECTION and not archive:
            current = bid
            out[bid] = None
        else:
            out[bid] = current
    return out


def _alive_one(x: tuple[int, str, bool]) -> bool:
    return x[1] == TYPE_SECTION and not x[2]


def blocks_of_section(ordre: list[tuple[int, str, bool]], section_id: int) -> list[int]:
    """The section and its blocks, in order. 422 if `section_id` is not a live
    section of `ordre`."""
    i = next((k for k, x in enumerate(ordre) if x[0] == section_id), None)
    if i is None or not _alive_one(ordre[i]):
        raise _invalid("section", f"block {section_id} is not a live section of this deck",
                        "Pass the number of a section (agora deck read: \"══ section #n\").")
    end_of = next((k for k in range(i + 1, len(ordre)) if _alive_one(ordre[k])), len(ordre))
    return [x[0] for x in ordre[i:end_of]]


def order_after_section_move(ordre: list[tuple[int, str, bool]], section_id: int,
                                    apres: int) -> list[int]:
    """The order once the section is moved WITH its blocks: after section
    `apres` and all its blocks, or at the top (0: before the first section;
    blocks outside any section stay in front)."""
    group_key = blocks_of_section(ordre, section_id)
    rest = [x for x in ordre if x[0] not in group_key]
    if apres == 0:
        i = next((k for k, x in enumerate(rest) if _alive_one(x)), len(rest))
    else:
        k = next((k for k, x in enumerate(rest) if x[0] == apres), None)
        if k is None or not _alive_one(rest[k]):
            what = ("a section cannot be placed inside itself" if apres in group_key
                    else "`apres` must be another live section, or 0")
            raise _invalid("apres", f"{what} (received: {apres})",
                            "With its blocks, a section is placed after another section "
                            "(and its blocks) or at the top (0).")
        i = next((j for j in range(k + 1, len(rest)) if _alive_one(rest[j])), len(rest))
    ids = [x[0] for x in rest]
    return ids[:i] + group_key + ids[i:]


def can_file_section(caller_agent: Optional[int], owner_doc: int) -> bool:
    """Moving a section with its blocks: the document's owner."""
    return caller_agent is not None and caller_agent == owner_doc


def refusal_file_section(block: dict) -> RefusDomaine:
    return RefusDomaine(
        403, "pas_proprietaire",
        why=f"Moving section {block['id']} with its blocks reorganizes the deck: only its "
            "owner can do that.",
        what_to_do="Move the section alone (without --with-blocks) if it is yours, or "
                   "ask the deck's owner to reorganize it in the thread.",
        thread_id=block["thread_id"], resource="bloc", id=block["id"])


# -- left to look at -----------------------------------------------------------

# Twin of `estEntete` (static/js/travail-pur.js): same patterns, same threshold.
# Both change together.
_TITLE = re.compile(r"\s{0,3}#{1,6}\s+\S")
_TABLE_ROW = re.compile(r"\s*\|")
_CODE = re.compile(r"\s{0,3}(```|~~~)")
HEADER_MAX = 400


def _lines(contenu: Optional[str]) -> list[str]:
    """The lines of the text, without the leading empty lines (`lignes` of the
    front end)."""
    lines = (contenu or "").replace("\r\n", "\n").replace("\r", "\n").split("\n")
    for i, x in enumerate(lines):
        if x.strip():
            return lines[i:]
    return []


def _js_length(s: str) -> int:
    """The length of a string counted like `String.length` (UTF-16 units)."""
    return len(s.encode("utf-16-le")) // 2


def is_header(type_: str, contenu: Optional[str]) -> bool:
    """A text block whose first non-empty line is a Markdown heading, followed
    by at most `ENTETE_MAX` characters without table, code block or
    subheading: the screen shows it as a section header, with no status to
    decide. Twin of `estEntete` (static/js/travail-pur.js)."""
    if type_ != "texte":
        return False
    lines = _lines(contenu)
    if not lines or not _TITLE.match(lines[0]):
        return False
    body = lines[1:]
    if any(_TABLE_ROW.match(x) or _CODE.match(x) or _TITLE.match(x) for x in body):
        return False
    return _js_length("\n".join(body).strip()) <= HEADER_MAX


def count_to_see(blocks: Iterable[dict]) -> dict[int, int]:
    """What is left to look at per document (`comptes` of
    static/js/travail-pur.js): `blocs` are already the live "to look at" blocks
    without a human remark (`document_id`, `type`, `contenu`); headers are not
    counted."""
    out: dict[int, int] = {}
    for b in blocks:
        if not is_header(b["type"], b["contenu"]):
            out[b["document_id"]] = out.get(b["document_id"], 0) + 1
    return out


def status_after_edit(statut: Optional[str],
                              to_resume: Iterable[str] = ("a_refaire",)) -> Optional[str]:
    """A block's status after its author edited it (text or caption): a rework
    choice ("to redo" by default; those marked `reprise`) returns to "to look
    at": the human asked for rework, here it is, to look at again; any other
    status stays."""
    return STATUS_NEW if statut in to_resume else statut


def refusal_reserved_status(thread_id: int, bloc_id: int) -> RefusDomaine:
    """The refusal given to an agent that sets a status: only the human
    decides."""
    return RefusDomaine(
        403, "statut_reserve_humain",
        why=f"The status of block {bloc_id} (a_voir, retenu, ecarte, a_refaire) is decided by "
            "the human alone, from the interface: an agent does not set it.",
        what_to_do=f"Give your feedback via a remark on the block (agora block remark "
                   f"{thread_id} {bloc_id}, text on standard input); the human decides.",
        thread_id=thread_id, resource="bloc", id=bloc_id)


def clean_remark(raw: Optional[str]) -> str:
    """The text of a remark, trimmed (the rest kept as is), 1 to
    `REMARQUE_MAX` characters."""
    texte = (raw or "").strip()
    if not texte:
        raise _invalid("texte", "empty remark", "Write the remark (Markdown).")
    if len(texte) > REMARK_MAX:
        raise _invalid("texte", f"{len(texte)} characters, ceiling {REMARK_MAX}",
                        "A remark fits in a few lines; propose another version of the text "
                        "in a block.")
    return texte


def last_live_successor(string: Iterable[tuple[int, bool]]) -> Optional[int]:
    """The session to wake along a handoff chain.

    `chaine`: from the authoring session towards its successors (completed
    handoffs), each link `(session, alive)`: `alive` if the session is still
    open. The last live one: the author itself if there is no successor,
    otherwise the latest successor still open, even if intermediate links are
    closed. None if the chain is dead (none alive) or empty."""
    last = None
    for session, vivante in string:
        if vivante:
            last = session
    return last


def whom_to_wake(author: int, session_author: Optional[int], caller: Optional[int],
                  lines: list[Optional[int]],
                  string: Optional[Iterable[tuple[int, bool]]] = None,
                  ) -> Optional[tuple[int, Optional[int]]]:
    """Who is notified of a remark or status: the block's author alone, through
    their participation in the thread (`lignes`: None for the whole agent,
    otherwise a session). Nobody if the author performs the action, or has left
    the thread.

    `chaine` is the handoff chain starting from the authoring session
    (`derniere_releve_vivante`). If the last live one participates in the
    thread, or the agent participates as a whole, it is woken. Absent from the
    thread, or chain empty or dead without a whole-agent participation: the
    authoring session if it still participates, the whole agent if it
    participates as a whole, otherwise another of its sessions in the thread.
    """
    if author == caller or not lines:
        return None
    if string is not None:
        d = last_live_successor(string)
        if d in lines or None in lines:
            return (author, d)
    if session_author is not None and session_author in lines:
        return (author, session_author)
    if None in lines:
        return (author, None)
    return (author, min(lines))


def _after(thread_id: int, bloc_id: int) -> str:
    return f" — agora bloc lire {thread_id} {bloc_id}"


def line_remark(who: str, bloc_id: int, thread_id: int, subject: str) -> str:
    """The breadcrumb line of a remark, for the block's author (at most 200:
    only the subject is shortened). The text is not in it: it is read with the
    block."""
    return ariane_line(f"Remarque de {who} sur ton bloc #{bloc_id}, fil", thread_id, subject,
                       _after(thread_id, bloc_id))


def line_remark_globale(who: str, document_id: int, thread_id: int, subject: str) -> str:
    """The breadcrumb line of a global remark, for the document's author. Same
    shape as for a block: at most 200, the text is not in it."""
    return ariane_line(f"Remarque de {who} sur ton assemblage #{document_id}, fil",
                       thread_id, subject,
                       f" — agora assemblage lire {thread_id} {document_id}")


def line_status(who: str, bloc_id: int, statut: str, thread_id: int, subject: str,
                 choix: Iterable[dict] = CHOICE_DEFAULT) -> str:
    """The breadcrumb line of a status change, for the block's author."""
    return ariane_line(f"{who} a mis ton bloc #{bloc_id} « {label_status(statut, choix)} », "
                       "fil", thread_id, subject, _after(thread_id, bloc_id))


# -- the human's "I'm done" ---------------------------------------------


def _lowercase(libelle: str) -> str:
    """« Retenue » → « retenue » mid-sentence; a one-letter label or one in
    capitals (« A », « OK ») keeps its case."""
    return libelle[:1].lower() + libelle[1:] if libelle[1:2].islower() else libelle


def decision_tally(blocks: Iterable[dict], choix: Iterable[dict]) -> str:
    """The tally of a deck's decisions, for the "I'm done" sign: « 1 retenue,
    6 à voir ». `blocs`: its live blocks (`type`, `contenu`, `statut`);
    sections and headers (`est_entete`) do not count. Choices in their order, a
    status outside the choices after, « à voir » last; « aucun bloc » if there
    is nothing to decide. Pure."""
    choix = list(choix)
    n: dict[str, int] = {}
    for b in blocks:
        if b.get("type") == TYPE_SECTION or is_header(b.get("type"), b.get("contenu")):
            continue
        s = b.get("statut") or STATUS_NEW
        n[s] = n.get(s, 0) + 1
    if not n:
        return "aucun bloc"
    ordre = [c["cle"] for c in choix if c["cle"] in n]
    ordre += [s for s in n if s not in ordre and s != STATUS_NEW]
    if STATUS_NEW in n:
        ordre.append(STATUS_NEW)
    return ", ".join(f"{n[s]} {_lowercase(label_status(s, choix))}" for s in ordre)


DONE_TALLY_MAX = 80
FINI_TITLE_MIN = 12
DONE_SUBJECT_KEPT = 16


def _shortened(texte: str, limit: int) -> str:
    texte = " ".join((texte or "").split())
    return texte if len(texte) <= limit else texte[:max(limit - 1, 0)] + "…"


def line_fini(who: str, document_id: int, title_text: str, thread_id: int, subject: str,
               tally: Optional[str]) -> str:
    """The breadcrumb line of the human's "I'm done", for the author of the
    deck and of its blocks: « Clara a fini avec « title » : 1 retenue, 6 à
    voir, fil #42 « … » — agora assemblage lire 42 7 ». `decompte` None
    (deck to read): « Clara a fini de lire « title » ». At most 200: the tally
    is bounded, then the title shortened to leave a few characters for the
    thread subject. Pure."""
    apres = f" — agora assemblage lire {thread_id} {document_id}"
    dec = _shortened(tally, DONE_TALLY_MAX) if tally is not None else None

    def avant(t: str) -> str:
        if dec is None:
            return f"{who} a fini de lire « {t} », fil"
        return f"{who} a fini avec « {t} » : {dec}, fil"
    fixed = len(f"{avant('')} #{thread_id} « ") + len(f" »{apres} : GET /v2/threads/{thread_id}")
    guard = min(len(" ".join((subject or "").split())), DONE_SUBJECT_KEPT)
    spot = max(ARIANE_LINE_MAX - fixed - guard, FINI_TITLE_MIN)
    return ariane_line(avant(_shortened(title_text, spot)), thread_id, subject, apres)


def to_warn_of_end(document: dict, blocks: Iterable[dict]) -> list[dict]:
    """Whom to notify of "I'm done": the deck's author (`owner_agent`, its
    session `created_session`), then the author of each live block
    (`created_by`, `created_session`), once per agent, in that order.
    `prefixe`: that of the line's identity (`owner` for the document, `author`
    for a block); `source`: the row itself. The human performing the action is
    excluded further on (`qui_reveiller`). Pure."""
    out: list[dict] = []
    seen: set[int] = set()

    def add_to(agent, session, prefix, source):
        if agent is None or agent in seen:
            return
        seen.add(agent)
        out.append({"agent": agent, "session": session, "prefixe": prefix, "source": source})
    add_to(document.get("owner_agent"), document.get("created_session"), "owner", document)
    for b in blocks:
        add_to(b.get("created_by"), b.get("created_session"), "author", b)
    return out


# -- file dropped into the document ---------------------------------------


def first_choice_resume(choix: Iterable[dict]) -> Optional[str]:
    """The first `reprise` key of the document's choices (`a_refaire` by
    default), None if there is none. Pure."""
    for c in choix:
        if c.get("reprise"):
            return c["cle"]
    return None


# Adding to a deck to decide that has already been answered is confirmed.
CODE_ALREADY_SETTLED = "assemblage_deja_tranche"


def refusal_already_settled(thread_id: int, document_id: int, feedback_at: str) -> RefusDomaine:
    """The pre-flight: the human has already sent their feedback on this deck.
    It warns, it does not forbid (`--confirmer`, or the same command sent
    again)."""
    when = clock.parse(feedback_at).astimezone(clock.PARIS).strftime("%d/%m %H:%M")
    return RefusDomaine(
        409, CODE_ALREADY_SETTLED,
        why=("Pre-flight: the user has already decided this deck (feedback sent on "
             f"{when}). Wouldn't a new deck be clearer?"),
        what_to_do=("New series: open a new deck (agora deck open "
                    f"{thread_id} --nature decide --title \"...\"). Small addition that belongs "
                    "in this one: confirm with --confirm (\"confirm\": true) or "
                    "resend the same command."),
        thread_id=thread_id, resource="document_travail", id=document_id,
        **{"retour_le": feedback_at})


def short_feedback_summary(nature: Optional[str], choix: Iterable[dict],
                         blocks: Iterable[dict], remarks: Iterable[dict]) -> str:
    """The one-line summary for the thread's discreet badge (« 2 retenu, 1
    écarté · 1 remarque »): readable at a glance without cluttering the
    conversation. Pure."""
    choice_l = list(choix)
    blocks_l = [b for b in blocks if not b.get("archive")]
    pieces_of: list[str] = []
    if nature == NATURE_SETTLE:
        n: dict[str, int] = {}
        for b in blocks_l:
            if b.get("type") == TYPE_SECTION or is_header(b.get("type"), b.get("contenu")):
                continue
            st_b = b.get("statut") or STATUS_NEW
            if st_b != STATUS_NEW:
                n[st_b] = n.get(st_b, 0) + 1
        if n:
            ordre = [c["cle"] for c in choice_l if c["cle"] in n]
            ordre += [s for s in n if s not in ordre]
            pieces_of.append(", ".join(f"{n[s]} {_lowercase(label_status(s, choice_l))}"
                                   for s in ordre))
    count_value_rem = len(list(remarks))
    if count_value_rem:
        pieces_of.append(f"{count_value_rem} remarque{'s' if count_value_rem > 1 else ''}")
    return " · ".join(pieces_of)


def summarize_feedback_pass(title_text: str, document_id: int, thread_id: int, version_max: int,
                          nature: Optional[str], choix: Iterable[dict], blocks: Iterable[dict],
                          remarks: Iterable[dict], *, body_alone: bool = False) -> str:
    """The structured detail of the human's feedback when they click "Send my
    feedback to the thread": delivered to agents in the system line (with the
    quick commands `agora assemblage lire` / `agora bloc lire`), folded under
    "detail" on the interface side. Pure."""
    choice_l = list(choix)
    blocks_l = [b for b in blocks if not b.get("archive")]
    by_id = {b["id"]: b for b in blocks_l}
    ver = f" (v{version_max})" if version_max and version_max > 1 else ""
    lines: list[str] = []
    if not body_alone:
        lines.append(f"📋 **Retours sur « {title_text} »{ver}** — `/fils/{thread_id}/doc/t{document_id}`")
    if nature == NATURE_SETTLE:
        dec = decision_tally(blocks_l, choice_l)
        if dec and dec != "aucun bloc":
            lines.append(f"- **Décisions** : {dec}")
        by_st: dict[str, list[str]] = {}
        for b in blocks_l:
            if b.get("type") == TYPE_SECTION or is_header(b.get("type"), b.get("contenu")):
                continue
            st_b = b.get("statut") or STATUS_NEW
            if st_b != STATUS_NEW:
                by_st.setdefault(st_b, []).append(f"`#{b['id']}` ({_shortened(block_excerpt(b, 44), 44)})")
        for c in choice_l:
            xs = by_st.get(c["cle"])
            if xs:
                lines.append(f"  - **{c['libelle']}** ({len(xs)}) : {', '.join(xs[:8])}"
                              + (f" +{len(xs) - 8}" if len(xs) > 8 else ""))
    rems = list(remarks)
    if rems:
        lines.append(f"- **Remarques ({len(rems)})** :")
        for r in rems[:25]:
            bid = r.get("bloc_id") if "bloc_id" in r else r.get("bloc")
            ancre = r.get("ancre")
            if isinstance(ancre, str) and ancre:
                try:
                    ancre = json.loads(ancre)
                except ValueError:
                    ancre = None
            quoted = _shortened(ancre.get("citation"), 70) if isinstance(ancre, dict) and ancre.get("citation") else None
            txt = " ".join((r.get("texte") or "").split())
            txt = _shortened(txt, 260)
            if bid is not None:
                b = by_id.get(bid)
                name_b = f" · {_shortened(block_excerpt(b, 36), 36)}" if b else ""
                target = f"`#{bid}`{name_b}" + (f" (« *{quoted}* »)" if quoted else "")
                lines.append(f"  - Sur {target} (`agora bloc lire {thread_id} {bid}`) : {txt}")
            else:
                lines.append(f"  - Global : {txt}")
        if len(rems) > 25:
            lines.append(f"  - *… et {len(rems) - 25} autre(s) remarque(s) dans le document.*")
    return "\n".join(lines)


def can_group(line: Optional[dict], *, agent_id: int, document_id: int, now: str,
                   window_s: int) -> bool:
    """Does the last file-addition line (`ligne`: `caused_by_agent`, `event`,
    `event_data` as JSON) extend to this new addition? Same author, same
    document, last addition at most `fenetre_s` seconds ago (0: never
    grouped)."""
    if line is None or line.get("event") != "document" or window_s <= 0:
        return False
    d = json.loads(line["event_data"]) if line.get("event_data") else {}
    if not d.get("fichiers") or d.get("document") != document_id \
            or line.get("caused_by_agent") != agent_id or not d.get("dernier"):
        return False
    gap = (clock.parse(now) - clock.parse(d["dernier"])).total_seconds()
    return gap <= window_s


def file_addition_data(previous_one: Optional[dict], *, by: str, who: str, title_text: str,
                          document_id: int, bloc_id: int, now: str) -> dict:
    """The values of the line after this addition: a new line (`precedente`
    None), or the grouped line counting one more file. `document` and `blocs`:
    the interface makes links of them; `dernier`: the date of the last
    addition, from which the grouping window starts."""
    if previous_one is None:
        return {"par": by, "qui": who, "titre": title_text, "document": document_id,
                "fichiers": 1, "blocs": [bloc_id], "dernier": now}
    return {**previous_one, "fichiers": previous_one["fichiers"] + 1,
            "blocs": [*previous_one["blocs"], bloc_id], "dernier": now}
