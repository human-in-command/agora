"""Attachments of a thread: the rules, without database or file. A "pull"
model (owner decision): Agora stores the file and writes in the thread a carrier
message announcing it with the exact command to fetch it; the agent downloads it
when it wants (`agora piece <thread> <n>`), the connector pushes nothing.

- **Type**: recognized from the first bytes, never from the name or the type
  announced by the browser. First: PNG, JPEG, GIF, WebP, PDF; then the ZIP
  archive (an Office file is one). Agora never decompresses an archive; it reads
  its index to show the list (`domain/previews.py`). MP4 video (QuickTime
  included) and WebM are recognized the same way, served inline with partial
  requests, played by the interface in the thread. Audio too (MP3, WAV, M4A,
  OGG, FLAC: the AAC brand of the `ftyp` box is an `audio/mp4`), with a player
  in the thread, without preview; and text (UTF-8, no control byte other than
  tab and newlines) becomes `text/plain`, shown escaped by the interface: an
  HTML or SVG never executes anything there: it is text, served `text/plain`
  with `nosniff`. Everything else (executable, other archive, binary…) is
  accepted as a **generic file** (`application/octet-stream`): kept under its
  name, always downloaded, never opened in the page, no preview.
- **Content guard**: removed; Agora accepts any file, without reading its
  content.
- **Size**: from 1 byte to the configuration ceiling (`pieces.taille_max`,
  100 MB).
- **Name**: the original one, cleaned (never a path, quote or control
  character), with the extension of the recognized type (for a ZIP, a known
  Office extension is kept as is; a generic file keeps its name as is, without
  an added extension). It only serves for display and download: the file on disk
  carries the id.
- **Reading**: the thread's scope (the route applies `readable()`, like for
  documents); here, the file must belong to the thread and its carrier message
  must not be erased.
"""

from __future__ import annotations

import unicodedata
from typing import Optional
from urllib.parse import quote

from .refus import RefusDomaine

# An Office file (OOXML, OpenDocument) is a ZIP archive: it keeps its extension
# rather than adding ".zip".
EXTENSIONS_OFFICE = (".docx", ".docm", ".dotx", ".dotm", ".xlsx", ".xlsm", ".xlsb", ".xltx", ".xltm",
                     ".pptx", ".pptm", ".potx", ".potm", ".ppsx", ".ppsm",
                     ".odt", ".ods", ".odp", ".odg")

# any file whose content is not recognized.
GENERIC = "application/octet-stream"

# Recognized type -> accepted extensions (the first is the one added). The generic
# type has none: its original name is kept as is.
EXTENSIONS = {
    "image/png": (".png",),
    "image/jpeg": (".jpg", ".jpeg"),
    "image/gif": (".gif",),
    "image/webp": (".webp",),
    "application/pdf": (".pdf",),
    "application/zip": (".zip", ".epub") + EXTENSIONS_OFFICE,
    # Video, served inline and played in the thread. A QuickTime .mov falls under MP4;
    # .m4v is a brand of it.
    "video/mp4": (".mp4", ".m4v", ".mov"),
    "video/webm": (".webm",),
    # Audio, served inline and played in the thread. OGG carries Opus (and Vorbis);
    # M4A is an MP4 with an AAC brand (an .m4b, an audiobook, is one).
    "audio/mpeg": (".mp3",),
    "audio/wav": (".wav",),
    "audio/mp4": (".m4a", ".m4b"),
    "audio/ogg": (".ogg", ".oga", ".opus"),
    "audio/flac": (".flac",),
    # Text recognized from its bytes: it keeps its name as is (nothing to add: .md,
    # .py, .patch… already speak).
    "text/plain": (),
    GENERIC: (),
}
# The types of the table (`pieces.type`, CHECK constraint); `RECONNUS`: those with
# the ordinary preview (image, PDF, ZIP). Video lives apart (`VIDEOS`): the
# server derives its thumbnail (ffmpeg) and dimensions, served by the preview, not
# the preview of the others. Audio and text are recognized but the server derives
# nothing from them: they are played or read in the thread, without thumbnail.
TYPES = tuple(EXTENSIONS)
RECOGNIZED = tuple(t for t in TYPES if t != GENERIC
                 and not t.startswith("video/") and not t.startswith("audio/")
                 and t != "text/plain")
IMAGES = frozenset(t for t in TYPES if t.startswith("image/"))
VIDEOS = frozenset(t for t in TYPES if t.startswith("video/"))
AUDIOS = frozenset(t for t in TYPES if t.startswith("audio/"))

# Bytes to read to recognize the type (WebP: 12; WebM: its DocType may be around
# byte 25).
HEADER = 48
NAME_MAX = 120
NAME_DEFAULT = "piece"
_FORBIDDEN = frozenset('"\'`;:<>|*?/\\')


# The usual brands of an MP4's `ftyp` box (QuickTime's, `qt  `, is attached to
# MP4). Nothing else makes it a video: an unknown brand stays a generic file.
MP4_MARKS = frozenset((b"isom", b"iso2", b"iso4", b"iso5", b"iso6", b"mp41", b"mp42",
                         b"avc1", b"avc3", b"M4V ", b"dash", b"MSNV", b"qt  "))

# The brands of the `ftyp` box of an M4A audio (AAC in an MP4): `M4B `, the iTunes
# audiobook, is one.
M4A_MARKS = frozenset((b"M4A ", b"M4B "))


def _webm_doctype(b: bytes) -> bool:
    """WebM: the EBML signature, then the DocType (element 0x4282) `webm`. A
    Matroska (.mkv) has the same signature and a different DocType: it stays a
    generic file."""
    if not b.startswith(b"\x1a\x45\xdf\xa3"):
        return False
    for i in range(4, max(4, len(b) - 5)):
        if b[i:i + 2] != b"\x42\x82":
            continue
        taille = b[i + 2]
        if 0x80 <= taille <= 0xFF:  # one-byte VINT: the length on 7 bits
            return b[i + 3:i + 3 + (taille & 0x7F)] == b"webm"
        return False
    return False


def detect_type(start: bytes) -> Optional[str]:
    """The type from the first bytes, or None."""
    b = bytes(start[:HEADER])
    if b.startswith(b"\x89PNG\r\n\x1a\n"):
        return "image/png"
    if b.startswith(b"\xff\xd8\xff"):
        return "image/jpeg"
    if b.startswith((b"GIF87a", b"GIF89a")):
        return "image/gif"
    if len(b) >= 12 and b[:4] == b"RIFF" and b[8:12] == b"WEBP":
        return "image/webp"
    if b.startswith(b"%PDF-"):
        return "application/pdf"
    # A local entry, or the end of central directory of an empty archive.
    if b.startswith((b"PK\x03\x04", b"PK\x05\x06")):
        return "application/zip"
    # The `ftyp` box at offset 4 (its size before it), the file brand at offset 8.
    if len(b) >= 12 and b[4:8] == b"ftyp" and b[8:12] in MP4_MARKS:
        return "video/mp4"
    if _webm_doctype(b):
        return "video/webm"
    # Audio. An MP4 with brand `M4A ` (or `M4B `) is audio: these brands are not the
    # video ones, order decides nothing.
    if len(b) >= 12 and b[4:8] == b"ftyp" and b[8:12] in M4A_MARKS:
        return "audio/mp4"
    if b.startswith(b"OggS"):
        return "audio/ogg"
    if b.startswith(b"fLaC"):
        return "audio/flac"
    # A WAV: RIFF, its format at offset 8 (like WebP, another RIFF).
    if len(b) >= 12 and b[:4] == b"RIFF" and b[8:12] == b"WAVE":
        return "audio/wav"
    # An MP3: the ID3v2 header, or the sync of an MPEG audio frame (0xFF, three high
    # bits) of layers II or III; the "reserved" layer (an ADTS AAC) and layer I (gone
    # from today's files, and resembled by the UTF-16 byte-order mark FF FE) do not
    # make one: they stay generic.
    if b.startswith(b"ID3"):
        return "audio/mpeg"
    if (len(b) >= 2 and b[0] == 0xFF and (b[1] & 0xE0) == 0xE0
            and b[1] & 0x06 in (0x02, 0x04) and (b[1] & 0x18) != 0x08):
        return "audio/mpeg"
    # Text, last: what nothing else recognizes and reads as UTF-8 without control
    # bytes (tab and newlines aside). HTML or SVG is text: served `text/plain` with
    # `nosniff`, shown escaped, it never executes anything. Text in another encoding
    # (UTF-16, accented latin-1) stays generic: Agora does not guess.
    if b and _looks_like_text(b):
        return "text/plain"
    return None


def _looks_like_text(b: bytes) -> bool:
    """True if these bytes decode as UTF-8 without control characters (Cc)
    other than tab and newlines."""
    try:
        t = b.decode("utf-8")
    except UnicodeDecodeError:
        return False
    return not any(unicodedata.category(c) == "Cc" and c not in "\t\n\r" for c in t)


def check_type(start: bytes, declared: Optional[str] = None) -> str:
    """The type recognized from content; otherwise generic (no more type
    refusal). `declare` (the type announced by the client) decides nothing: an
    HTML announced as `image/png` stays generic, never shown inline."""
    del declared
    return detect_type(start) or GENERIC


def taille_readable(n: int) -> str:
    """240 KB, 1.5 MB, 512 bytes (base 1024, like the ceiling)."""
    if n < 1024:
        return f"{n} o"
    if n < 1024 * 1024:
        return f"{round(n / 1024)} Ko"
    mo = round(n / (1024 * 1024), 1)
    texte = f"{mo:.1f}".rstrip("0").rstrip(".")
    return f"{texte.replace('.', ',')} Mo"


def check_taille(n: int, maximum: int) -> None:
    """At least 1 byte, at most `maximum`; otherwise 422 `piece_vide` or 413
    `piece_trop_grosse`."""
    if n < 1:
        raise RefusDomaine(422, "piece_vide", why="The received file is empty.",
                           what_to_do="Attach the file again; if it is empty at the source, "
                                      "there is nothing to attach.")
    if n > maximum:
        raise RefusDomaine(
            413, "piece_trop_grosse",
            why=f"The attachment exceeds {taille_readable(maximum)} (attachment size limit).",
            what_to_do="Shrink the file (cropped screenshot, recompressed image, split PDF, "
                       "split archive) and attach it again.",
            taille_max=maximum)


def clean_name(raw_input: Optional[str], type_: str) -> str:
    """The display name: last segment of a path (/ or \\), without control
    characters or path or header punctuation, no leading dot, bounded to
    `NOM_MAX`, with an extension of the recognized type (added if the name has
    none)."""
    exts = EXTENSIONS[type_]
    nom = unicodedata.normalize("NFC", raw_input or "")
    nom = nom.replace("\\", "/").rsplit("/", 1)[-1]
    nom = "".join(c for c in nom
                  if c not in _FORBIDDEN and not unicodedata.category(c).startswith("C"))
    nom = " ".join(nom.split()).lstrip(". ")
    if not nom:
        nom = NAME_DEFAULT
    if exts and not nom.lower().endswith(exts):
        nom += exts[0]
    if len(nom) > NAME_MAX:
        stem, point, ext = nom.rpartition(".")
        if not point or len(ext) > 16:
            # Without an extension (or an "extension" that is not one).
            return nom[:NAME_MAX].rstrip(". ") or NAME_DEFAULT
        nom = stem[:NAME_MAX - len(ext) - 1].rstrip(". ") + point + ext
    return nom


def carrier_text(nom: str, taille: int, type_: str, *, thread: int, piece_id: int,
                  sketch_lines: Optional[list[str]] = None) -> str:
    """The carrier message: all the agent receives: the file and the exact
    command to fetch it. An archive says it is one: its name (a .docx) does not
    always show it. A PNG sketch adds its structured spatial lines for all
    agents (hidden in the UI)."""
    nom = nom.replace("`", "'")
    kind = "archive ZIP, " if type_ == "application/zip" else ""
    header = (f"1 pièce jointe : {nom} ({kind}{taille_readable(taille)}, {type_}) — "
              f"`agora piece {thread} {piece_id}`")
    if sketch_lines:
        return "\n".join([header, *sketch_lines])
    return header


def summary(piece: dict) -> dict:
    """The file as the thread list returns it: neither the hash, nor the
    erasure of the carrier (the list only returns readable files), nor the
    session. `message_id` leads to the carrier message. `archive_le` and
    `archive_par`, null if it is live."""
    return {**{k: piece[k] for k in ("id", "thread_id", "message_id", "nom", "type", "taille",
                                     "created_at")},
            "archive_le": piece.get("archive_le"), "archive_par": piece.get("archive_par")}


def decide_reading(piece: Optional[dict], *, thread_id: int,
                    since: Optional[str] = None) -> str:
    """`ok`, `inconnue` (absent, or from another thread: same answer), or
    `retiree` (its carrier message is erased). The thread's scope is checked
    before, by the route. `depuis` (`domain/participant.lit_depuis`): a file
    deposited before is `inconnue` for this reader, like a message from before
    their arrival."""
    if piece is None or piece["thread_id"] != thread_id:
        return "inconnue"
    if since is not None and piece["created_at"] < since:
        return "inconnue"
    if piece.get("message_deleted_at"):
        return "retiree"
    return "ok"


def refusal_reading(decision: str, *, thread_id: int, piece_id: int) -> Optional[RefusDomaine]:
    if decision == "inconnue":
        return RefusDomaine(
            404, "inconnu", why=f"No attachment {piece_id} in thread {thread_id}.",
            what_to_do=f"Re-read the carrying message in thread {thread_id}: it gives the "
                       "exact command (`agora attachment <thread> <n>`).",
            resource="piece", id=piece_id)
    if decision == "retiree":
        return RefusDomaine(
            410, "piece_retiree",
            why=f"Attachment {piece_id} was deleted (or its carrying message was "
                "deleted): it can no longer be read.",
            what_to_do="Ask its author to attach it again if it is still needed.",
            resource="piece", id=piece_id)
    return None


def reject_document_deletion(piece: dict, *, thread_id: int) -> None:
    """A file dropped directly into a review deck (without carrier message)
    lives in its block; it is not deleted like a thread file: in a document
    nothing is erased, the block is archived. 409 `piece_de_document`."""
    if piece.get("message_id") is not None:
        return
    raise RefusDomaine(
        409, "piece_de_document",
        why=f"Attachment {piece['id']} was deposited in a deck of thread "
            f"{thread_id}: it lives in its block, not in the thread.",
        what_to_do="Archive the block that holds it (agora block archive <thread> <block> "
                   "--version <v>): nothing is deleted in a deck.",
        resource="piece", id=piece["id"])


def refusal_missing(*, thread_id: int, piece_id: int) -> RefusDomaine:
    """The row exists, the file does not (folder moved, partial restore): 404
    `piece_manquante`, which the user can fix."""
    return RefusDomaine(
        404, "piece_manquante",
        why=f"Attachment {piece_id} of thread {thread_id} is registered, but its file "
            "is missing on the server.",
        what_to_do="Tell the machine owner (`pieces.dossier` in Agora config); meanwhile, "
                   "ask the author to attach it again.",
        resource="piece", id=piece_id)


def headers_reading(nom: str, type_: str) -> dict:
    """The headers of the response serving the file: type set by the server
    (never guessed by the browser), image, video, audio and text inline, PDF,
    archive and generic file (`application/octet-stream`) as download, nothing
    executable (CSP `sandbox`, no source: text served `text/plain` with
    `nosniff` never becomes HTML). Partial requests (`Range`, 206) are
    Starlette's: without them one cannot seek in a video and Safari refuses to
    play it."""
    if type_ not in EXTENSIONS:
        raise ValueError(f"type non servi : {type_!r}")
    fallback = "".join(c if 32 <= ord(c) < 127 and c not in '"\\' else "_" for c in nom)
    mode = ("inline" if type_ in IMAGES or type_ in VIDEOS or type_ in AUDIOS
            or type_ == "text/plain" else "attachment")
    # Text declares UTF-8: the type recognized from bytes is (a control byte would
    # have refuted it), and a set charset keeps the browser from guessing a code page.
    served = f"{type_}; charset=utf-8" if type_ == "text/plain" else type_
    return {
        "Content-Type": served,
        "Content-Disposition": f"{mode}; filename=\"{fallback}\"; "
                               f"filename*=UTF-8''{quote(nom, safe='')}",
        "X-Content-Type-Options": "nosniff",
        "Content-Security-Policy": "default-src 'none'; sandbox",
        "Cache-Control": "private, no-store",
        "Referrer-Policy": "no-referrer",
        "Cross-Origin-Resource-Policy": "same-origin",
    }
