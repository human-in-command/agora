"""What is new in a review deck since a human's last visit, and the Documents
view. Pure: no database, no clock.

The **marker** of a visit (a row of `lectures_travail`, per user and per
document) freezes the largest identifiers seen at the time of the visit: block
(`blocs.id`), remark (`blocs_remarques.id`) and version
(`blocs_versions.rowid`). These three sequences only grow and nothing is
erased: what lies beyond came afterwards, without timestamp ambiguity.

The counters, separately:

- `ajoutes` (added): blocks created after the marker, by others;
- `modifies` (modified): blocks with a version by others after the marker (any
  action except adding), one block once, excluding those already counted as
  added;
- `remarques`: remarks by another human after the marker;
- `reponses` (answers): remarks by an agent after the marker.

`soi` (self): the user's human rows. What they did never counts. Without a
marker (document never visited), everything counts as new, except what the
human did themselves.

The human's list, theirs alone (`etat`): `nouveau` (never opened), `ouvert`,
`modifie` (something new since their visit; a filed document that changes comes
back this way), `range` (filed, out of their list; agents still see it as
live), with how (`lu` read, `sans_ouvrir` unopened, `tranche` decided,
`office` automatically). Automatic filing is computed on read, without a
background task: a document for the human in a thread closed more than
`OFFICE_J` days ago (and not taken back out since). The list views (`VUES`),
the line of the grouped sign to the author (`ligne_rangement`) and the state
agents read (`etat_humain`).
"""

from __future__ import annotations

from dataclasses import dataclass
from datetime import datetime, timedelta
import mimetypes
import os
import re
from typing import Iterable, Mapping, Optional

from ..clock import PARIS, parse
from .breadcrumbs import ARIANE_LINE_MAX, ariane_line

OPERATION_ADDITION = "ajout"
COUNTERS = ("ajoutes", "modifies", "remarques", "reponses")
FILTERS = ("a_trancher", "modifies", "hier")

NEW, OPEN, EDITED, FILED = "nouveau", "ouvert", "modifie", "range"
READ, NO_OPENING, SETTLED, OFFICE = "lu", "sans_ouvrir", "tranche", "office"
OFFICE_J = 3
# The views of `GET /v2/ui/documents`, exclusive except `tous` (all): what the
# thread card reads, filed included. Without a view: everything live except the
# filed ones (the Documents view as it was before).
VIEWS = ("pour_moi", "a_trancher", "notes", "ranges", "archives", "tous")
COUNTED_VIEWS = VIEWS[:5]


@dataclass(frozen=True)
class Landmark:
    seen_at: str
    block_id_max: int
    remark_id_max: int
    version_rowid_max: int

    @classmethod
    def since(cls, row: Optional[Mapping]) -> Optional["Landmark"]:
        if not row or row.get("vu_le") is None:
            return None
        return cls(row["vu_le"], row["bloc_id_max"], row["remarque_id_max"],
                   row["version_rowid_max"])


def _bounds(landmark: Optional[Landmark]) -> tuple[int, int, int]:
    if landmark is None:
        return 0, 0, 0
    return landmark.block_id_max, landmark.remark_id_max, landmark.version_rowid_max


def count(landmark: Optional[Landmark], blocks: Iterable[Mapping],
            versions: Iterable[Mapping], remarks: Iterable[Mapping],
            self: set[int]) -> dict:
    """A document's news. `blocs`: `id`, `created_by`; `versions`: `rowid`,
    `bloc_id`, `geste`, `par_agent`; `remarques`: `id`, `par_agent`, `humain`
    (the author is a human row). Rows older than the marker may be given: they
    are discarded here."""
    block_max, remark_max, version_max = _bounds(landmark)
    added = {b["id"] for b in blocks if b["id"] > block_max and b["created_by"] not in self}
    touch_ups = {v["bloc_id"] for v in versions
                 if v["rowid"] > version_max and v["geste"] != OPERATION_ADDITION
                 and v["par_agent"] not in self}
    remarks_ = responses = 0
    for r in remarks:
        if r["id"] <= remark_max or r["par_agent"] in self:
            continue
        if r["humain"]:
            remarks_ += 1
        else:
            responses += 1
    return {"ajoutes": len(added), "modifies": len(touch_ups - added),
            "remarques": remarks_, "reponses": responses}


def edited(news_items: Mapping) -> bool:
    """The "modified" sign: at least one counter."""
    return any(news_items.get(k) for k in COUNTERS)


def activity_at(created_at: str, block_edited_at: Optional[str],
                remark_at: Optional[str]) -> str:
    """The document's last activity: its creation, the last write of a block,
    the last remark (ISO timestamps, lexicographic order)."""
    return max(x for x in (created_at, block_edited_at, remark_at) if x)


def from_yesterday(instant: str, now: datetime) -> bool:
    """Does `instant` fall yesterday, in Paris days?"""
    hier = now.astimezone(PARIS).date() - timedelta(days=1)
    return parse(instant).astimezone(PARIS).date() == hier


def keep(item: Mapping, now: datetime, *, a_trancher: bool = False,
           modifies: bool = False, hier: bool = False) -> bool:
    """The filters of the Documents view, combined (AND); absent: everything
    passes. `a_trancher` (to decide): what remains to be done, a `trancher`
    deck that still has a block to look at; once fully decided it drops out."""
    if a_trancher and (item["nature"] != "trancher" or not item.get("a_voir")):
        return False
    if modifies and not edited(item["nouveautes"]):
        return False
    if hier and not from_yesterday(item["activite_le"], now):
        return False
    return True


def filed_automatically(d: Mapping, now: datetime) -> bool:
    """Filed automatically: a document for the human whose thread has been
    closed for more than `OFFICE_J` days, unless it was taken out after the
    closing (`sorti_le`). Pure."""
    if d.get("destinataire") != "humain" or d.get("thread_state") != "ferme":
        return False
    closed = d.get("thread_closed_at")
    if not closed or parse(closed) > now - timedelta(days=OFFICE_J):
        return False
    return not (d.get("sorti_le") and d["sorti_le"] >= closed)


def etat(d: Mapping, news_items: Mapping, now: datetime) -> tuple[str, Optional[str]]:
    """The document's state in the human's list and, if filed, how. `d`:
    `ouvert_le`, `range_le`, `range_comment`, `sorti_le`, `destinataire`,
    `thread_state`, `thread_closed_at`. A document filed by them that has
    changed since comes back as `modifie`; filed automatically, it stays so
    (the thread is closed; a never-opened document counts everything as new).
    Pure."""
    new = edited(news_items)
    if d.get("range_le"):
        return (EDITED, None) if new else (FILED, d.get("range_comment"))
    if filed_automatically(d, now):
        return FILED, OFFICE
    if not d.get("ouvert_le"):
        return NEW, None
    return (EDITED, None) if new else (OPEN, None)


def came_back(d: Mapping, news_items: Mapping) -> bool:
    """Filed by the human, with something new since: opening it puts it back in
    their list. Pure."""
    return bool(d and d.get("range_le")) and edited(news_items)


def keep_view(item: Mapping, vue: Optional[str]) -> bool:
    """The exclusive views of the list (`VUES`). `pour_moi`: for the human, to
    read, not filed; `a_trancher`: to decide, not filed; `notes`: between
    agents, not filed; `ranges`: filed (by them or automatically);
    `archives`: archived for everyone. `tous`: everything live; without a view:
    everything live except filed. Pure."""
    if vue == "archives":
        return bool(item.get("archive_le"))
    if item.get("archive_le"):
        return False
    filed_ = item.get("etat") == FILED
    if vue == "tous":
        return True
    if vue is None:
        return not filed_
    if vue == "ranges":
        return filed_
    if filed_:
        return False
    if vue == "notes":
        return item.get("destinataire") == "agents"
    if vue == "a_trancher":
        return item["nature"] == "trancher"
    return item.get("destinataire") != "agents" and item["nature"] != "trancher"


def count_views(items: Iterable[Mapping]) -> dict:
    """The count of each exclusive view, and `nouveaux`: documents for the
    human never opened and not filed (the menu badge). Pure."""
    items = list(items)
    out = {v: sum(1 for i in items if keep_view(i, v)) for v in COUNTED_VIEWS}
    out["nouveaux"] = sum(1 for i in items if not i.get("archive_le")
                          and i.get("destinataire") != "agents" and i.get("etat") == NEW)
    return out


def human_state(d: Mapping, news_items: Mapping, now: datetime,
                human: Optional[str]) -> dict:
    """What agents read of the human's list about a document: `humain` (their
    name), `etat`, `comment` (filed), `ouvert_le`, `range_le`. "lu" (read)
    means opened then filed, not read to the end. Pure."""
    e, comment = etat(d, news_items, now)
    return {"humain": human, "etat": e, "comment": comment,
            "ouvert_le": d.get("ouvert_le"),
            "range_le": d.get("range_le") if comment != OFFICE else None}


# -- the grouped sign to the author --

SIGNAL_DELAY_S = 120   # grouped by author and by thread over two minutes
SIGNAL_TITLE_MAX = 40


def filing_category(nature: str, comment: str) -> str:
    """The bucket of the sign: `lus`, `sans_ouvrir`, and for a to-decide review
    deck filed without "I've decided", `sans_reponse_ouverts`,
    `sans_reponse`. Pure."""
    if nature == "trancher":
        return "sans_reponse_ouverts" if comment == READ else "sans_reponse"
    return "lus" if comment == READ else "sans_ouvrir"


_SLOTS = (("lus", "lus", "après l'avoir ouvert"),
          ("sans_ouvrir", "sans les ouvrir", "sans l'ouvrir"),
          ("sans_reponse_ouverts", "sans réponse, ouverts", "sans réponse, après l'avoir ouvert"),
          ("sans_reponse", "sans réponse ni ouverture", "sans réponse, sans l'ouvrir"))


def to_sign(rows: Iterable[Mapping], now: datetime) -> list[dict]:
    """The groups of pending filings whose sign is due: by user, author
    (`owner_agent`) and thread, the oldest filed at least `SIGNE_DELAI_S` ago.
    Each group: `user_id`, `auteur`, `thread_id`, `thread_subject`, `rows` (in
    order), `signer` (the filings that tell the author something: for the
    human, `lu` or `sans_ouvrir`; a note, or "I've decided", already
    signalled, do not). A group with nothing to signal is returned too: it gets
    marked. Pure."""
    groups: dict[tuple, dict] = {}
    for r in rows:
        k = (r["user_id"], r["owner_agent"], r["thread_id"])
        g = groups.setdefault(k, {"user_id": k[0], "auteur": k[1], "thread_id": k[2],
                                   "thread_subject": r["thread_subject"], "rows": [],
                                   "signer": []})
        g["rows"].append(r)
        if r["destinataire"] == "humain" and r["range_comment"] in (READ, NO_OPENING):
            g["signer"].append(r)
    bound = now - timedelta(seconds=SIGNAL_DELAY_S)
    return [g for g in groups.values()
            if min(parse(r["range_le"]) for r in g["rows"]) <= bound]


def line_rangement(who: str, thread_id: int, subject: str, rows: list[Mapping]) -> str:
    """The breadcrumb line of the grouped sign: « Clara a rangé 6 de tes
    documents du fil #98 « … » — lus (2) : « A », « B » · sans les ouvrir (4)
    : « C », … — agora documents 98 ». A single one: « Clara a rangé « A »
    sans l'ouvrir, fil #98 … ». At most 200: titles are cut, then omitted
    (« … »); the subject keeps a few characters. Pure."""
    end_of = f" — agora documents {thread_id}"
    slots = {c: [] for c, _, _ in _SLOTS}
    for r in rows:
        slots[filing_category(r["nature"], r["range_comment"])].append(r["title"])
    if len(rows) == 1:
        (_, _, sentence), = [c for c in _SLOTS if slots[c[0]]]
        return ariane_line(f"{who} a rangé « {_shortened(rows[0]['title'], 60)} » {sentence}, fil",
                           thread_id, subject, end_of)
    avant = f"{who} a rangé {len(rows)} de tes documents du fil"
    fixed = len(f"{avant} #{thread_id} « ") + len(f" »{end_of} : GET /v2/threads/{thread_id}")
    spot = ARIANE_LINE_MAX - fixed - min(len(" ".join((subject or "").split())), 16)
    chunks, rest = [], spot
    for item_key, libelle, _ in _SLOTS:
        titles = slots[item_key]
        if not titles:
            continue
        tete = f"{libelle} ({len(titles)}) : "
        mis = []
        for t in titles:
            m = f"« {_shortened(t, SIGNAL_TITLE_MAX)} »"
            cost = len(tete) + len(" · ") + sum(len(x) + 2 for x in mis) + len(m) + 3
            if cost > rest:
                break
            mis.append(m)
        if len(mis) < len(titles):
            mis.append("…")
        chunk = tete + ", ".join(mis)
        if len(chunk) + 3 > rest:
            chunk = f"{libelle} ({len(titles)})"
        rest -= len(chunk) + 3
        chunks.append(chunk)
    return ariane_line(avant, thread_id, subject, " — " + " · ".join(chunks) + end_of)


def _shortened(texte: Optional[str], limit: int) -> str:
    texte = " ".join((texte or "").split())
    return texte if len(texte) <= limit else texte[:max(limit - 1, 0)] + "…"


def sort(items: list[dict]) -> list[dict]:
    """From most recently active to oldest, then the largest id."""
    return sorted(items, key=lambda x: (x["activite_le"], x["id"]), reverse=True)


EXCERPT_MAX = 160
DECK_PREVIEW_MAX_IMAGES = 6
DECK_PREVIEW_MAX_RUNES = 160

_FALLBACK_MIME_BY_EXT = {
    ".webp": "image/webp",
    ".png": "image/png",
    ".jpg": "image/jpeg",
    ".jpeg": "image/jpeg",
    ".gif": "image/gif",
    ".svg": "image/svg+xml",
    ".pdf": "application/pdf",
    ".zip": "application/zip",
}


def empty_deck_preview() -> dict:
    """Default preview payload for a deck without live content blocks."""
    return {
        "preview_attachment_ids": [],
        "excerpt": "",
        "has_images": False,
        "has_text": False,
        "has_files": False,
    }


_MD_LINK_RE = re.compile(r"!?\[([^\]]*)\]\([^)]*\)")
_MD_TABLE_SEP_RE = re.compile(
    r"^(?:\|?\s*:?-{3,}:?\s*(?:\|\s*:?-{3,}:?\s*)+\|?|\|\s*:?-{3,}:?\s*\|)$"
)
_MD_HRULE_RE = re.compile(r"^(?:[-*_]\s*){3,}$")
_MD_ITALIC_UNDERSCORE_RE = re.compile(
    r"(^|[\s(\[{\"'\.,;:!?])_([^_\n]+?)_([\s)\]}\"'\.,;:!?]|$)"
)


def _strip_leading_markdown_header(line: str) -> str:
    s = line.strip()
    if not s.startswith("#"):
        return s
    trimmed = s.lstrip("#")
    if not trimmed or trimmed[0] in (" ", "\t"):
        return trimmed.strip()
    return s


def _strip_inline_markdown(text: str) -> str:
    s = _MD_LINK_RE.sub(r"\1", text)
    s = s.replace("`", "").replace("~~", "").replace("*", "").replace("__", "")
    # Run twice so adjacent italic spans sharing a space (e.g. "_a_ _b_") both strip.
    s = _MD_ITALIC_UNDERSCORE_RE.sub(r"\1\2\3", s)
    s = _MD_ITALIC_UNDERSCORE_RE.sub(r"\1\2\3", s)
    return " ".join(s.split())


def build_deck_excerpt(content: str) -> str:
    """Build a compact plain-text excerpt from a text block, stripping Markdown
    syntax (headings, tables, emphasis, links, inline code, blockquotes),
    collapsing whitespace, and capping cleanly at 160 characters with an ellipsis.
    """
    normalized = (content or "").replace("\r\n", "\n").replace("\r", "\n")
    parts: list[str] = []
    for line in normalized.split("\n"):
        s = line.strip()
        if not s:
            continue
        if s.startswith("```") or s.startswith("~~~"):
            continue
        if _MD_HRULE_RE.match(s) or _MD_TABLE_SEP_RE.match(s):
            continue
        while s.startswith(">"):
            s = s[1:].lstrip()
        s = _strip_leading_markdown_header(s)
        if not s:
            continue
        if s.startswith("|") or " | " in s or ("|" in s and s.endswith("|")):
            cells = [_strip_inline_markdown(c) for c in s.split("|")]
            cells = [c for c in cells if c]
            if cells:
                parts.append(" · ".join(cells))
            continue
        cleaned = _strip_inline_markdown(s)
        if cleaned:
            parts.append(cleaned)
    if not parts:
        return ""
    joined = " ".join(" ".join(parts).split())
    if len(joined) > DECK_PREVIEW_MAX_RUNES:
        return joined[: DECK_PREVIEW_MAX_RUNES - 1].rstrip() + "…"
    return joined


def _resolve_attachment_content_type(name: str, raw_ct: str) -> str:
    mt = (raw_ct or "").split(";", 1)[0].strip().lower()
    if mt and mt != "application/octet-stream":
        return mt
    ext = os.path.splitext((name or "").strip())[1].lower()
    if ext:
        guessed, _ = mimetypes.guess_type("file" + ext)
        if guessed:
            return guessed.lower()
        if ext in _FALLBACK_MIME_BY_EXT:
            return _FALLBACK_MIME_BY_EXT[ext]
    return "application/octet-stream"


def build_deck_previews(rows: Iterable[Mapping]) -> dict[int, dict]:
    """Aggregate live block rows (ordered by document_id, position, id) into
    per-deck preview metadata: up to 6 unique image attachment IDs, first text
    block excerpt, and has_images/has_text/has_files booleans. Pure.
    """
    out: dict[int, dict] = {}
    for row in rows:
        doc_id = row["document_id"]
        preview = out.get(doc_id)
        if preview is None:
            preview = empty_deck_preview()
            out[doc_id] = preview
        att_id = row.get("piece_id")
        if att_id is not None and int(att_id) > 0:
            att_int = int(att_id)
            preview["has_files"] = True
            ct = _resolve_attachment_content_type(
                row.get("attachment_name") or "",
                row.get("attachment_type") or "",
            )
            if ct.startswith("image/") and len(preview["preview_attachment_ids"]) < DECK_PREVIEW_MAX_IMAGES:
                if att_int not in preview["preview_attachment_ids"]:
                    preview["preview_attachment_ids"].append(att_int)
                preview["has_images"] = len(preview["preview_attachment_ids"]) > 0
        block_type = row.get("type")
        content = row.get("content") or ""
        if block_type in ("texte", "text") and content.strip():
            preview["has_text"] = True
            if not preview["excerpt"]:
                preview["excerpt"] = build_deck_excerpt(content)
    return out


def deck_author(c: Optional[Mapping]) -> Optional[str]:
    """Who deposited the review deck: their session's role, otherwise their
    agent's name; None without context. Pure."""
    if not c:
        return None
    return (c.get("auteur_role") or "").strip() or c.get("auteur") or None


def deck_excerpt(c: Optional[Mapping]) -> Optional[str]:
    """The start of the first content block, on one line, without the leading
    Markdown punctuation, cut at `EXTRAIT_MAX`. Pure."""
    t = re.sub(r"[*_`]+", "", (c or {}).get("extrait") or "")
    t = re.sub(r"(^|\n)\s*(#+|>|[-+]|\d+\.)\s+", r"\1", t)
    t = " ".join(t.split())
    if not t:
        return None
    return t if len(t) <= EXCERPT_MAX else t[:EXCERPT_MAX - 1].rstrip() + "…"


def item_view(d: Mapping, news_items: dict, now: Optional[datetime] = None) -> dict:
    """A document of the Documents view and of "For You". Its `etat` in the
    human's list and, if filed, `comment`; `ouvert_le`, `range_le`,
    `archive_le`; `auteur`, `auteur_role`, `thread_state`, `created_at`."""
    e, comment = etat(d, news_items, now) if now is not None else (None, None)
    return {
        "id": d["id"], "thread_id": d["thread_id"], "thread_subject": d["thread_subject"],
        "title": d["title"], "nature": d["nature"],
        # For whom: `humain` or `agents` (a note between agents).
        "destinataire": d.get("destinataire"),
        # Live blocks still to look at.
        "a_voir": d.get("a_voir"),
        # Like a thread's `nb_blocs`; the front end derives "review deck" (more than one
        # block) or "document" from it.
        "blocs": d.get("blocs_vivants"),
        "activite_le": activity_at(d["created_at"], d.get("bloc_modifie_le"),
                                   d.get("remarque_le")),
        "vu_le": d.get("vu_le"),
        "nouveautes": news_items,
        "etat": e, "comment": comment,
        "ouvert_le": d.get("ouvert_le"), "range_le": d.get("range_le"),
        "archive_le": d.get("archive_le"),
        "epingle": d.get("epingle_le") is not None,
        "epingle_le": d.get("epingle_le"), "epingle_par": d.get("epingle_par"),
        # What is needed to filter, sort and group the Documents view.
        "auteur": d.get("auteur"), "auteur_role": d.get("auteur_role"),
        "thread_state": d.get("thread_state"), "created_at": d.get("created_at"),
    }
