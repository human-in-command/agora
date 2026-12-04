"""File previews: the rules, without database, file or subprocess. The service
(`services/previews.py`) reads the bytes, starts the rendering and keeps the
cache; everything decided from bytes already read lives here.

- **What `apercu` returns**: a key depending on the type. A PDF: its number of
  pages and the format of page 1 (`pdfinfo`). An image: its dimensions, read
  from the header, never by decoding. A ZIP archive: the list of its entries,
  read from its INDEX (the central directory); Agora never decompresses
  anything; an Office file is not listed.
- **Thumbnails**: three sizes (`TAILLES`, longest side), a given page for a
  PDF ("Read the PDF" shows pages as images: no PDF reaches the browser).
  Rendered by `preview_rendering.py`, in a restricted subprocess; a render whose
  image is not the expected size is a failure (`pdftoppm` exits 0 with a 1x1
  image when memory runs out).
- **Limits**: an image above `apercus.pixels_max` (PNG, GIF, WebP) or
  `pixels_max_jpeg` (a JPEG can be decoded scaled down) gets no thumbnail; an
  archive index is read up to `zip_index_max` bytes, and at most
  `zip_entrees_listees` entries are returned.
- **Names inside an archive**: text to display, never a path to follow:
  without control or formatting characters (U+202E that disguises an
  extension, zero width), bounded, `chemin_suspect` when the name is absolute
  or climbs up (`..`). Sizes are those the archive announces.
"""

from __future__ import annotations

import json
import struct
import unicodedata
from typing import Callable, Optional

from . import attachments as dpieces
from .refus import RefusDomaine, champ_invalide, field

# Longest side of a thumbnail, in pixels.
SIZES = {"s": 240, "m": 480, "l": 1200}

READY = "pret"
UNAVAILABLE = "indisponible"
# Why a preview or thumbnail is missing. Permanent reasons belong to the file
# and are cached; transient ones may go away (load, Pillow or poppler missing)
# and are retried on the next request.
# `sans_apercu`: a generic file, nothing is read from it.
# `limite_ressource`: a subprocess killed by a limit (RLIMIT_AS, RLIMIT_CPU)
# fails because of the machine, not the file; like a missing tool, it is
# retried.
FINAL_ONES = ("pdf_protege", "trop_grande", "illisible", "index_invalide", "sans_apercu")
TRANSIENT_ONES = ("delai_depasse", "rendu_absent", "limite_ressource")
REASONS = FINAL_ONES + TRANSIENT_ONES
# Exit code of `preview_rendering.py` -> reason (anything else: unreadable).
EXIT_REASON = {3: "rendu_absent", 4: "trop_grande", 5: "illisible"}
# What glibc, ffmpeg and the dynamic linker say when address space (RLIMIT_AS)
# runs out: the render failed because of the machine, not the file (measured: a
# 1080x1920 frame fails in stages, libraries not mapped then allocations
# refused, depending on the limit).
REFUSAL_RESOURCE = ("Out of memory", "Cannot allocate memory",
                   "Resource temporarily unavailable", "failed to map segment")


def resource_failure(code: Optional[int], error_list: str) -> bool:
    """True if the failure of an exec subprocess (ffmpeg, ffprobe, poppler)
    comes from a resource limit: killed by a signal (SIGXCPU from RLIMIT_CPU,
    SIGKILL from the kernel) or an allocation refused under `RLIMIT_AS`.
    Transient: the file is not at fault."""
    return ((code is not None and code < 0)
            or any(refus in error_list for refus in REFUSAL_RESOURCE))

# Version of the content of `meta.json`: a change of shape bumps it, and a
# cache of another version is recomputed. The `video` key (ffprobe dimensions,
# duration) came in a later version: older metas, `sans_apercu` for a video,
# are recomputed.
VERSION_META = 2

HEADER_IMAGE = 256 * 1024
NAME_INPUT_MAX = 255
UNNAMED = "(sans nom)"

_EXPLICATION = {
    "pdf_protege": "Le PDF est protege par un mot de passe : Agora ne peut pas l'ouvrir.",
    "trop_grande": "L'image est trop grande pour en tirer une vignette sans risque.",
    "illisible": "Le fichier n'a pas pu etre lu (abime, ou d'une forme non prise en charge).",
    "sans_apercu": "Agora ne montre pas ce type de fichier ; il se telecharge.",
    "index_invalide": "L'index de l'archive est absent, incoherent ou d'une forme non prise "
                      "en charge (archive en plusieurs volumes).",
    "delai_depasse": "Le rendu a depasse son delai ; il sera retente a la prochaine demande.",
    "rendu_absent": "L'outil de rendu (Pillow, poppler, ffmpeg) n'est pas installe sur le "
                    "serveur.",
    "limite_ressource": "Le rendu a bute sur une limite de ressource (memoire, temps CPU) ; "
                        "il sera retente a la prochaine demande.",
}


# -- images: dimensions read from the header -----------------------------------------------

def dimensions_image(type_: str, byte_count: bytes) -> Optional[tuple[int, int, bool]]:
    """(width, height, animated) from the header, or None if the header is
    unreadable in `octets` (the first `ENTETE_IMAGE` bytes)."""
    try:
        if type_ == "image/png":
            return _png(byte_count)
        if type_ == "image/gif":
            return _gif(byte_count)
        if type_ == "image/webp":
            return _webp(byte_count)
        if type_ == "image/jpeg":
            return _jpeg(byte_count)
    except struct.error:
        return None
    return None


def _png(b: bytes) -> Optional[tuple[int, int, bool]]:
    if b[12:16] != b"IHDR":
        return None
    w, h = struct.unpack(">II", b[16:24])
    idat = b.find(b"IDAT")
    actl = b.find(b"acTL")
    return w, h, actl != -1 and (idat == -1 or actl < idat)


def _gif(b: bytes) -> Optional[tuple[int, int, bool]]:
    w, h = struct.unpack("<HH", b[6:10])
    return w, h, b"NETSCAPE2.0" in b


def _webp(b: bytes) -> Optional[tuple[int, int, bool]]:
    block = b[12:16]
    if block == b"VP8 ":
        if b[23:26] != b"\x9d\x01\x2a":
            return None
        w, h = struct.unpack("<HH", b[26:30])
        return w & 0x3FFF, h & 0x3FFF, False
    if block == b"VP8L":
        if b[20:21] != b"\x2f":
            return None
        v = int.from_bytes(b[21:25], "little")
        return (v & 0x3FFF) + 1, ((v >> 14) & 0x3FFF) + 1, False
    if block == b"VP8X":
        flags = b[20]
        w = int.from_bytes(b[24:27], "little") + 1
        h = int.from_bytes(b[27:30], "little") + 1
        return w, h, bool(flags & 0x02)
    return None


# SOF0..SOF15 except DHT (C4), JPG (C8) and DAC (CC).
_SOF = frozenset(range(0xC0, 0xD0)) - {0xC4, 0xC8, 0xCC}


def _jpeg(b: bytes) -> Optional[tuple[int, int, bool]]:
    i = 2
    while i + 4 <= len(b):
        if b[i] != 0xFF:
            return None
        marker = b[i + 1]
        if marker == 0xFF:
            i += 1
            continue
        if marker in (0xD8, 0x01) or 0xD0 <= marker <= 0xD7:
            i += 2
            continue
        (length,) = struct.unpack(">H", b[i + 2:i + 4])
        if marker in _SOF:
            h, w = struct.unpack(">HH", b[i + 5:i + 9])
            return w, h, False
        if marker == 0xDA or length < 2:
            return None
        i += 2 + length
    return None


def cap_pixels(type_: str, cfg) -> int:
    return cfg.pixels_max_jpeg if type_ == "image/jpeg" else cfg.pixels_max


def too_large(type_: str, largeur: int, height: int, cfg) -> bool:
    return largeur < 1 or height < 1 or largeur * height > cap_pixels(type_, cfg)


def meta_image(type_: str, byte_count: bytes, cfg) -> dict:
    d = dimensions_image(type_, byte_count)
    if d is None:
        return unavailable("illisible")
    w, h, animated = d
    if too_large(type_, w, h, cfg):
        return {**unavailable("trop_grande"),
                "image": {"largeur": w, "hauteur": h, "animee": animated}}
    return {"v": VERSION_META, "etat": READY,
            "image": {"largeur": w, "hauteur": h, "animee": animated}}


# -- PDF: the output of pdfinfo ---------------------------------------------------------

def meta_pdf(code: Optional[int], output: str, error_list: str) -> dict:
    """The meta of a PDF from `pdfinfo` (exit code, stdout, stderr); `code`
    None: the timeout was exceeded."""
    if code is None:
        return unavailable("delai_depasse")
    if resource_failure(code, error_list):
        return unavailable("limite_ressource")
    if code in EXIT_REASON:
        return unavailable(EXIT_REASON[code])
    if "Incorrect password" in error_list:
        return unavailable("pdf_protege")
    pages, fmt = None, None
    for line in output.splitlines():
        item_key, _, value = line.partition(":")
        words = value.split()
        if item_key == "Pages" and words and words[0].isdigit():
            pages = int(words[0])
        elif item_key == "Page size" and len(words) >= 3 and words[1] == "x":
            try:
                fmt = [round(float(words[0])), round(float(words[2]))]
            except ValueError:
                fmt = None
    if code != 0 or not pages:
        return unavailable("illisible")
    return {"v": VERSION_META, "etat": READY, "pdf": {"pages": pages, "format_pt": fmt}}


# -- ZIP: the index, never the content -----------------------------------------------------

_END = b"PK\x05\x06"
_FIN64 = b"PK\x06\x06"
_LOCATOR64 = b"PK\x06\x07"
_INPUT = b"PK\x01\x02"
_INPUT_FMT = struct.Struct("<4sHHHHHHIIIHHHHHII")  # 46 octets
_END_FMT = struct.Struct("<4sHHHHIIH")  # 22 octets
TAIL_MAX = _END_FMT.size + 0xFFFF + 20


class InvalidIndex(Exception):
    pass


def _central_end(read_one: Callable[[int, int], bytes], taille: int) -> tuple[int, int, int, int]:
    """(start of the index, its size, total number of entries, position of the
    end) from the end of central directory record, ZIP64 included."""
    tail_start = max(0, taille - TAIL_MAX)
    tail_part = read_one(tail_start, taille - tail_start)
    i = len(tail_part)
    while True:
        i = tail_part.rfind(_END, 0, i)
        if i < 0 or len(tail_part) - i < _END_FMT.size:
            raise InvalidIndex("fin du repertoire central introuvable")
        _sig, disk, disk_index, _disk_number, total, index_size, start_index, commentaire = \
            _END_FMT.unpack_from(tail_part, i)
        if i + _END_FMT.size + commentaire == len(tail_part):
            break
    position = tail_start + i
    if disk != 0 or disk_index != 0:
        raise InvalidIndex("archive en plusieurs volumes")
    if total == 0xFFFF or index_size == 0xFFFFFFFF or start_index == 0xFFFFFFFF:
        loc = position - 20
        if loc < 0:
            raise InvalidIndex("localisateur ZIP64 absent")
        b = read_one(loc, 20)
        if b[:4] != _LOCATOR64:
            raise InvalidIndex("localisateur ZIP64 absent")
        (fin64,) = struct.unpack_from("<Q", b, 8)
        if fin64 + 56 > loc:
            raise InvalidIndex("fin ZIP64 hors du fichier")
        b = read_one(fin64, 56)
        if b[:4] != _FIN64:
            raise InvalidIndex("fin ZIP64 invalide")
        disk, disk_index = struct.unpack_from("<II", b, 16)
        if disk != 0 or disk_index != 0:
            raise InvalidIndex("archive en plusieurs volumes")
        total, index_size, start_index = struct.unpack_from("<QQQ", b, 32)
        position = fin64
    if start_index + index_size > position:
        raise InvalidIndex("index hors du fichier")
    return start_index, index_size, total, position


def name_input(raw_input: bytes, utf8: bool) -> tuple[str, bool]:
    """(displayable name, suspicious path): UTF-8 if the archive says so,
    otherwise cp437 (the ZIP convention); without control or formatting
    characters or line separators; `\\` counts as `/`; bounded."""
    texte = raw_input.decode("utf-8" if utf8 else "cp437", errors="replace")
    texte = unicodedata.normalize("NFC", texte).replace("\\", "/")
    texte = "".join(c for c in texte if unicodedata.category(c)[0] != "C"
                    and unicodedata.category(c) not in ("Zl", "Zp"))
    segments = texte.split("/")
    suspect = texte.startswith("/") or ".." in segments or \
        (len(texte) >= 2 and texte[1] == ":" and texte[0].isalpha())
    if len(texte) > NAME_INPUT_MAX:
        texte = texte[:NAME_INPUT_MAX - 1] + "…"
    return texte or UNNAMED, suspect


def _sizes64(extra: bytes, usize: int, csize: int) -> int:
    """The real uncompressed size when the entry defers it (0xFFFFFFFF) to the
    ZIP64 field of its extra data."""
    i = 0
    while i + 4 <= len(extra):
        ident, n = struct.unpack_from("<HH", extra, i)
        if ident == 0x0001 and usize == 0xFFFFFFFF and n >= 8:
            (usize,) = struct.unpack_from("<Q", extra, i + 4)
            return usize
        i += 4 + n
    return usize


def read_index_zip(read_one: Callable[[int, int], bytes], taille: int, cfg) -> dict:
    """The meta of a ZIP archive from its index. `lire(debut, n)` returns the
    bytes of the file (the service reads the disk, tests read memory)."""
    try:
        start, length, total, _end = _central_end(read_one, taille)
    except (InvalidIndex, struct.error):
        return unavailable("index_invalide")
    read_flag = min(length, cfg.zip_index_max)
    index = read_one(start, read_flag) if read_flag else b""
    listing, views, checksum, i = [], 0, 0, 0
    try:
        while i + _INPUT_FMT.size <= len(index) and views < total:
            (sig, _v, _vb, flags, _m, _h, _d, _crc, csize, usize, name_count, n_extra,
             n_comm, _disk, _ai, _ae, _off) = _INPUT_FMT.unpack_from(index, i)
            if sig != _INPUT:
                return unavailable("index_invalide")
            end_of = i + _INPUT_FMT.size + name_count + n_extra + n_comm
            if end_of > len(index):
                break
            raw_input = index[i + _INPUT_FMT.size:i + _INPUT_FMT.size + name_count]
            extra = index[i + _INPUT_FMT.size + name_count:i + _INPUT_FMT.size + name_count + n_extra]
            usize = _sizes64(extra, usize, csize)
            checksum += usize
            views += 1
            if len(listing) < cfg.zip_entrees_listees:
                nom, suspect = name_input(raw_input, bool(flags & 0x0800))
                listing.append({"nom": nom, "taille": usize, "dossier": nom.endswith("/"),
                              "chiffre": bool(flags & 0x0001), "chemin_suspect": suspect})
            i = end_of
    except struct.error:
        return unavailable("index_invalide")
    complet = views == total
    return {"v": VERSION_META, "etat": READY,
            "zip": {"entrees": total, "taille_decompressee": checksum if complet else None,
                    "tronquee": not complet or len(listing) < total, "liste": listing}}


def has_preview(type_: str) -> bool:
    """Only a recognized type (image, PDF, ZIP) has a preview; a generic file
    is never read to produce one. Video too: its dimensions and duration
    (ffprobe), to frame the thumbnail and the player at the real ratio."""
    return type_ in dpieces.RECOGNIZED or type_ in dpieces.VIDEOS


def meta_without_preview() -> dict:
    return unavailable("sans_apercu")


def is_office(nom: str) -> bool:
    return nom.lower().endswith(dpieces.EXTENSIONS_OFFICE)


def meta_office() -> dict:
    return {"v": VERSION_META, "etat": READY, "zip": {"office": True}}


def meta_video(code: Optional[int], output: str, error_list: str = "") -> dict:
    """The meta of a video from ffprobe: JSON on stdout, the first video
    stream (dimensions) and the format duration. Its dimensions frame the
    thumbnail and the player at the real ratio; without them (tool missing,
    empty JSON) there is no server thumbnail, and the interface falls back to
    its first frame."""
    if code is None:
        return unavailable("delai_depasse")
    if resource_failure(code, error_list):
        return unavailable("limite_ressource")
    if code in EXIT_REASON:
        return unavailable(EXIT_REASON[code])
    try:
        stream = json.loads(output or "{}").get("streams") or []
        dims = stream[0] if stream else {}
        w, h = int(dims["width"]), int(dims["height"])
        duration = float(json.loads(output).get("format", {}).get("duration") or 0.0)
        if w <= 0 or h <= 0:
            raise ValueError
    except (ValueError, TypeError, KeyError):
        return unavailable("illisible")
    return {"v": VERSION_META, "etat": READY,
            "video": {"largeur": w, "hauteur": h, "duree_s": duration}}


# -- commun -------------------------------------------------------------------------

def unavailable(raison: str) -> dict:
    return {"v": VERSION_META, "etat": UNAVAILABLE, "raison": raison}


def to_keep(meta: dict) -> bool:
    """A meta is cached if it is ready or if its reason belongs to the file; a
    transient reason is retried."""
    return meta.get("etat") == READY or meta.get("raison") in FINAL_ONES


def valid(meta: object) -> bool:
    """A `meta.json` read back is of the current version (otherwise:
    recompute)."""
    return isinstance(meta, dict) and meta.get("v") == VERSION_META and \
        meta.get("etat") in (READY, UNAVAILABLE)


def view_preview(piece: dict, meta: dict) -> dict:
    """The body of `GET …/pieces/{n}/apercu`."""
    vue = {"id": piece["id"], "type": piece["type"], "etat": meta["etat"]}
    if meta["etat"] == UNAVAILABLE:
        vue["raison"] = meta["raison"]
    for item_key in ("pdf", "image", "zip", "video"):
        if item_key in meta:
            vue[item_key] = meta[item_key]
    return vue


# -- vignettes ---------------------------------------------------------------------

def has_thumbnail(type_: str) -> bool:
    """Video has its server thumbnail (a frame around 1 s taken by ffmpeg, in
    the cache of its file)."""
    return type_ in dpieces.IMAGES or type_ == "application/pdf" or type_ in dpieces.VIDEOS


def check_request(type_: str, taille: str, page: Optional[int]) -> None:
    """422 `champ_invalide` for an unknown size, or a page requested from
    something other than a PDF."""
    if taille not in SIZES:
        raise champ_invalide(
            why=f"taille: {taille!r} is not one of {' | '.join(SIZES)}",
            what_to_do="Request s (240 px), m (480 px), or l (1200 px).",
            fields=field("taille", "unknown"))
    if page is not None and type_ != "application/pdf":
        raise champ_invalide(
            why="page: only a PDF has pages.",
            what_to_do="Omit `page` for an image.", fields=field("page", "not applicable"))


def page_requested(page: Optional[int], meta: dict, pages_max: int) -> int:
    """The page to render (1 by default), bounded by the PDF's page count and
    by `apercus.pdf_pages_max`; 422 otherwise."""
    p = 1 if page is None else page
    pages = meta.get("pdf", {}).get("pages") or 1
    bound = min(pages, pages_max)
    if not 1 <= p <= bound:
        raise champ_invalide(
            why=f"page: {p} out of 1..{bound} (the PDF has {pages} pages"
                + (f", at most {pages_max} are rendered" if pages > pages_max else "") + ").",
            what_to_do="Request a page from 1 to the page count returned by `apercu`; "
                       "beyond that, download the PDF.",
            fields=field("page", "out of range"))
    return p


def variant_name(type_: str, taille: str, page: int) -> str:
    """The name (without extension) of a thumbnail in the cache of its
    file."""
    return f"{taille}-p{page}" if type_ == "application/pdf" else taille


def expected_side(type_: str, taille: str, meta: dict) -> int:
    """The longest side the rendered thumbnail must have: that of the requested
    size, or less for a smaller image (or video), which is never
    upscaled."""
    side_value = SIZES[taille]
    image = meta.get("image")
    if type_ in dpieces.IMAGES and image:
        return min(side_value, max(image["largeur"], image["hauteur"]))
    video = meta.get("video")
    if type_ in dpieces.VIDEOS and video:
        return min(side_value, max(video["largeur"], video["hauteur"]))
    return side_value


def full_render(dimensions: Optional[tuple[int, int, bool]], side_value: int) -> bool:
    """The thumbnail rendered at the expected size (within one pixel, scaling
    rounding): otherwise the render failed without saying so."""
    return dimensions is not None and abs(max(dimensions[0], dimensions[1]) - side_value) <= 1


def etag(sha256: str, variant: str) -> str:
    return f'"{sha256[:16]}-{variant}"'


def headers_vignette(output_type: str, label: str) -> dict:
    """The headers of a thumbnail: those of the file (fixed type, `nosniff`,
    CSP `sandbox` with no source), inline, revalidated on each view (a deleted
    file stops being displayed)."""
    return {
        "Content-Type": output_type,
        "Content-Disposition": "inline",
        "X-Content-Type-Options": "nosniff",
        "Content-Security-Policy": "default-src 'none'; sandbox",
        "Cache-Control": "private, no-cache",
        "ETag": label,
        "Referrer-Policy": "no-referrer",
        "Cross-Origin-Resource-Policy": "same-origin",
    }


def refusal_unavailable(raison: str, *, thread_id: int, piece_id: int) -> RefusDomaine:
    """404 `vignette_indisponible`: the file can be read, its thumbnail
    cannot."""
    return RefusDomaine(
        404, "vignette_indisponible",
        why=f"No thumbnail for attachment {piece_id} of thread {thread_id}: "
            + _EXPLICATION.get(raison, "none for this file type."),
        what_to_do="Display the card without a thumbnail; the original can be downloaded "
                   f"(`GET /v2/threads/{thread_id}/pieces/{piece_id}`).",
        resource="piece", id=piece_id, raison=raison)
