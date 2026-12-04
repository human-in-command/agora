"""Quick sketch of a thread: pure reading of the PNG chunk `agora:croquis` and
a spatial summary readable by all agents (with or without vision).

The sketch is deposited as an ordinary PNG attachment (`image/png`), without a
schema migration or noise in the interface:
- vision models read the high-contrast pixels directly with
  `agora piece <fil> <n>`;
- all models also receive, in the carrier message (hidden on the interface side
  by `pieces-pur.js`), a compact spatial summary extracted from the `iTXt` /
  `tEXt` block `agora:croquis` embedded in the PNG.

100 % pure module: no database, no network, no file system access (accepts
`bytes` or any in-memory `BinaryIO` stream).
"""

from __future__ import annotations

import io
import json
import struct
import zlib
from typing import BinaryIO, Optional

SIGNATURE_PNG = b"\x89PNG\r\n\x1a\n"
KEY_PNG = "agora:croquis"
PREFIX_LINE = "  [croquis] "
SCENE_SIZE_MAX = 256 * 1024
OBJECTS_MAX = 400
LINES_AGENT_MAX = 14

_FRENCH_TONES = {
    "blanc": "",
    "violet": "violet",
    "vert": "vert",
    "corail": "corail",
}


def _decode_itxt(data: bytes) -> Optional[tuple[str, str]]:
    """Decodes an uncompressed (or zlib-compressed) PNG `iTXt` chunk:
    keyword\\0 flag(1) method(1) lang\\0 translated\\0 text."""
    nul = data.find(b"\x00")
    if nul <= 0 or nul + 3 > len(data):
        return None
    item_key = data[:nul].decode("latin-1", errors="replace")
    comp_flag = data[nul + 1]
    comp_method = data[nul + 2]
    rest = data[nul + 3:]
    nul_lang = rest.find(b"\x00")
    if nul_lang < 0:
        return None
    rest = rest[nul_lang + 1:]
    nul_trad = rest.find(b"\x00")
    if nul_trad < 0:
        return None
    body = rest[nul_trad + 1:]
    if comp_flag == 1:
        if comp_method != 0:
            return None
        try:
            body = zlib.decompress(body)
        except zlib.error:
            return None
        if len(body) > SCENE_SIZE_MAX:
            return None
    elif comp_flag != 0:
        return None
    try:
        return item_key, body.decode("utf-8")
    except UnicodeDecodeError:
        return None


def _decode_text(data: bytes) -> Optional[tuple[str, str]]:
    """Decodes a PNG `tEXt` chunk: keyword\\0 text (latin-1 / utf-8)."""
    nul = data.find(b"\x00")
    if nul <= 0:
        return None
    item_key = data[:nul].decode("latin-1", errors="replace")
    body = data[nul + 1:]
    try:
        return item_key, body.decode("utf-8")
    except UnicodeDecodeError:
        return item_key, body.decode("latin-1", errors="replace")


def extract_png_scene_stream(stream: BinaryIO) -> Optional[dict]:
    """Walks the chunk headers of a PNG stream, skipping `IDAT` with `seek`
    without loading the pixels into memory. Returns the JSON dict of the
    `agora:croquis` chunk, or `None` if absent / invalid."""
    if stream.read(8) != SIGNATURE_PNG:
        return None
    for _ in range(4096):
        header = stream.read(8)
        if len(header) < 8:
            return None
        length, kind = struct.unpack(">I4s", header)
        if length > 64 * 1024 * 1024:
            return None
        if kind in (b"iTXt", b"tEXt") and length <= SCENE_SIZE_MAX:
            data = stream.read(length)
            crc_bytes = stream.read(4)
            if len(data) != length or len(crc_bytes) != 4:
                return None
            (expected_crc,) = struct.unpack(">I", crc_bytes)
            if (zlib.crc32(kind + data) & 0xFFFFFFFF) != expected_crc:
                continue
            pair_value = _decode_itxt(data) if kind == b"iTXt" else _decode_text(data)
            if pair_value is None or pair_value[0] != KEY_PNG:
                continue
            try:
                doc = json.loads(pair_value[1])
            except (ValueError, TypeError):
                return None
            return doc if isinstance(doc, dict) and isinstance(doc.get("objets"), list) else None
        if kind == b"IEND":
            return None
        try:
            stream.seek(length + 4, io.SEEK_CUR)
        except OSError:
            return None
    return None


def spatial_zone(cx: float, cy: float) -> str:
    """Names a normalized position `(cx, cy)` in `[0..1]` as a readable
    landmark."""
    col = "gauche" if cx < 0.34 else ("droite" if cx > 0.66 else "centre")
    lig = "haut" if cy < 0.34 else ("bas" if cy > 0.66 else "milieu")
    if lig == "milieu" and col == "centre":
        return "centre"
    return f"{lig}-{col}"


def _pct(v: float, total: float) -> int:
    if total <= 0:
        return 0
    return max(0, min(100, round(100.0 * v / total)))


def _clean_body(s: object, max_len: int = 80) -> str:
    t = " ".join(str(s or "").replace("`", "'").split())
    return (t[:max_len - 1] + "…") if len(t) > max_len else t


def _nearby_frame(px: float, py: float, boxes: list[dict], margin: float = 28.0) -> Optional[str]:
    """If point `(px, py)` falls in or very near a frame, returns its short
    designation (its text if it has one, otherwise `cadre <zone>`)."""
    for b in boxes:
        x, y, w, h = b["x"], b["y"], b["w"], b["h"]
        if (x - margin) <= px <= (x + w + margin) and (y - margin) <= py <= (y + h + margin):
            return f"« {b['texte']} »" if b["texte"] else f"cadre [{b['zone']}]"
    return None


def sketch_carrier_lines(scene: Optional[dict]) -> list[str]:
    """Builds the lines meant for agents (each prefixed with `PREFIXE_LIGNE`)
    describing the topology of the sketch. Empty list if the scene is empty or
    absent."""
    if not isinstance(scene, dict):
        return []
    canvas = scene.get("toile")
    if not (isinstance(canvas, list) and len(canvas) == 2
            and all(isinstance(v, (int, float)) and v > 0 for v in canvas)):
        largeur, height = 960.0, 540.0
    else:
        largeur, height = float(canvas[0]), float(canvas[1])

    raw_ones = scene.get("objets")
    if not isinstance(raw_ones, list):
        return []

    boxes: list[dict] = []
    arrows: list[dict] = []
    texts: list[dict] = []
    strokes: list[dict] = []

    for o in raw_ones[:OBJECTS_MAX]:
        if not isinstance(o, dict):
            continue
        kind = o.get("t")
        ton = _FRENCH_TONES.get(str(o.get("ton") or "blanc"), "")
        if kind == "boite":
            try:
                x, y = float(o.get("x", 0)), float(o.get("y", 0))
                w, h = float(o.get("w", 0)), float(o.get("h", 0))
            except (TypeError, ValueError):
                continue
            if w < 2 or h < 2:
                continue
            cx, cy = (x + w / 2.0) / largeur, (y + h / 2.0) / height
            boxes.append({
                "x": x, "y": y, "w": w, "h": h, "ton": ton,
                "zone": spatial_zone(cx, cy),
                "texte": _clean_body(o.get("texte")),
                "bornes": f"{_pct(x, largeur)}%..{_pct(x + w, largeur)}% × {_pct(y, height)}%..{_pct(y + h, height)}%",
            })
        elif kind == "fleche":
            try:
                x1, y1 = float(o.get("x1", 0)), float(o.get("y1", 0))
                x2, y2 = float(o.get("x2", 0)), float(o.get("y2", 0))
            except (TypeError, ValueError):
                continue
            arrows.append({
                "x1": x1, "y1": y1, "x2": x2, "y2": y2, "ton": ton,
                "z1": spatial_zone(x1 / largeur, y1 / height),
                "z2": spatial_zone(x2 / largeur, y2 / height),
                "texte": _clean_body(o.get("texte")),
            })
        elif kind == "texte":
            txt = _clean_body(o.get("texte"))
            if not txt:
                continue
            try:
                x, y = float(o.get("x", 0)), float(o.get("y", 0))
            except (TypeError, ValueError):
                continue
            texts.append({
                "ton": ton, "texte": txt,
                "zone": spatial_zone(x / largeur, y / height),
                "pos": f"{_pct(x, largeur)}%, {_pct(y, height)}%",
            })
        elif kind == "trait":
            pts = o.get("pts")
            if not isinstance(pts, list) or not pts:
                continue
            xs, ys = [], []
            for p in pts[:500]:
                if isinstance(p, (list, tuple)) and len(p) >= 2:
                    try:
                        xs.append(float(p[0]))
                        ys.append(float(p[1]))
                    except (TypeError, ValueError):
                        pass
            if not xs:
                continue
            min_x, max_x = min(xs), max(xs)
            min_y, max_y = min(ys), max(ys)
            cx = ((min_x + max_x) / 2.0) / largeur
            cy = ((min_y + max_y) / 2.0) / height
            strokes.append({
                "ton": ton,
                "zone": spatial_zone(cx, cy),
                "bornes": f"{_pct(min_x, largeur)}%..{_pct(max_x, largeur)}% × {_pct(min_y, height)}%..{_pct(max_y, height)}%",
            })

    background = str(scene.get("fond") or "grille")
    with_image_fond = background == "image"
    if not (boxes or arrows or texts or strokes or with_image_fond):
        return []

    parts = []
    if boxes:
        parts.append(f"{len(boxes)} cadre{'s' if len(boxes) > 1 else ''}")
    if arrows:
        parts.append(f"{len(arrows)} flèche{'s' if len(arrows) > 1 else ''}")
    if texts:
        parts.append(f"{len(texts)} texte{'s' if len(texts) > 1 else ''}")
    if strokes:
        parts.append(f"{len(strokes)} trait{'s' if len(strokes) > 1 else ''} libre{'s' if len(strokes) > 1 else ''}")
    background_text = " sur capture annotée" if with_image_fond else ""
    header = (f"{PREFIX_LINE}Toile {round(largeur)}×{round(height)}{background_text} — "
              f"{', '.join(parts) or 'image annotée'} :")

    body: list[str] = []
    for b in boxes:
        adj = f" {b['ton']}" if b["ton"] else ""
        nom = f" « {b['texte']} »" if b["texte"] else ""
        body.append(f"{PREFIX_LINE}• Cadre{adj}{nom} [{b['zone']}, {b['bornes']}]")

    for fl in arrows:
        adj = " violette" if fl["ton"] == "violet" else (" verte" if fl["ton"] == "vert" else (f" {fl['ton']}" if fl["ton"] else ""))
        dep = _nearby_frame(fl["x1"], fl["y1"], boxes) or f"[{fl['z1']}]"
        arr = _nearby_frame(fl["x2"], fl["y2"], boxes) or f"[{fl['z2']}]"
        leg = f" ({fl['texte']})" if fl["texte"] else ""
        body.append(f"{PREFIX_LINE}• Flèche{adj}{leg} : {dep} ──▶ {arr}")

    for tx in texts:
        adj = f" {tx['ton']}" if tx["ton"] else ""
        body.append(f"{PREFIX_LINE}• Texte{adj} « {tx['texte']} » [{tx['zone']}, {tx['pos']}]")

    if len(strokes) <= 3:
        for tr in strokes:
            adj = f" {tr['ton']}" if tr["ton"] else ""
            body.append(f"{PREFIX_LINE}• Trait libre{adj} [{tr['zone']}, {tr['bornes']}]")
    elif strokes:
        zones = sorted({tr["zone"] for tr in strokes})
        tones = sorted({tr["ton"] or "blanc" for tr in strokes})
        body.append(f"{PREFIX_LINE}• {len(strokes)} traits libres ({', '.join(tones)}) dans [{', '.join(zones)}]")

    if len(body) > LINES_AGENT_MAX - 1:
        rest = len(body) - (LINES_AGENT_MAX - 2)
        body = body[:LINES_AGENT_MAX - 2] + [f"{PREFIX_LINE}• … et {rest} autre{'s' if rest > 1 else ''} élément{'s' if rest > 1 else ''} (voir l'image PNG)"]

    return [header, *body]
