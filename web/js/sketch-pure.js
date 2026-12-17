// @ts-check
/*
 * Odea v2 — sketch-pure.js:
 * pure rules of the quick sketch tool in a thread's composer:
 * - injection and lossless reading back of a standard PNG `iTXt` chunk (`odea:croquis`)
 *   carrying the JSON scene;
 * - light smoothing of mouse/finger strokes;
 * - hit detection (per-object eraser);
 * - timestamped naming `croquis-AAAA-MM-JJ-HHMMSS.png`.
 *
 * No DOM or network dependency: testable by Node alone.
 */

import { currentAppLanguage, tp } from './i18n-pure.js';
import { parisParts } from './formats-pure.js';
export const PNG_KEY = 'odea:croquis';
export const DEFAULT_CANVAS = [1080, 380];

const loc = (fr, en) => (currentAppLanguage() === 'en' ? en : fr);

// Fixed theme-independent hex colors for sketch swatches and rendered strokes.
export const TONES = [
  { id: 'blanc', get label() { return tp('crq.ton_white'); }, css: '#eceefa' },
  { id: 'violet', get label() { return tp('crq.ton_violet'); }, css: '#9d8cff' },
  { id: 'vert', get label() { return tp('crq.ton_green'); }, css: '#3ee6a8' },
  { id: 'corail', get label() { return tp('crq.ton_coral'); }, css: '#ff7189' },
  { id: 'bleu', get label() { return loc('Bleu', 'Blue'); }, css: '#5cb8ff' },
  { id: 'jaune', get label() { return loc('Jaune', 'Yellow'); }, css: '#ffd166' },
  { id: 'orange', get label() { return loc('Orange', 'Orange'); }, css: '#ff9b54' },
  { id: 'rose', get label() { return loc('Rose', 'Pink'); }, css: '#f472b6' },
  { id: 'gris', get label() { return loc('Gris', 'Gray'); }, css: '#94a3b8' },
  { id: 'noir', get label() { return loc('Encre', 'Ink'); }, css: '#181c28' },
];

export const STROKE_WIDTHS = [
  { id: 'f', get label() { return loc('Fin', 'Thin'); }, px: 1.8 },
  { id: 'm', get label() { return loc('Moyen', 'Medium'); }, px: 2.8 },
  { id: 'e', get label() { return loc('Épais', 'Thick'); }, px: 5.2 },
];

const HEX_COLOR = /^#[0-9a-f]{3,8}$/i;

export function toneColor(id) {
  if (typeof id === 'string' && HEX_COLOR.test(id.trim())) return id.trim().toLowerCase();
  const t = TONES.find((x) => x.id === id);
  return t ? t.css : TONES[0].css;
}

export function strokeWidthPx(id) {
  if (typeof id === 'number' && Number.isFinite(id) && id > 0) return Math.min(24, id);
  const w = STROKE_WIDTHS.find((x) => x.id === id);
  return w ? w.px : STROKE_WIDTHS[1].px;
}

const SIG_PNG = new Uint8Array([137, 80, 78, 71, 13, 10, 26, 10]);

// Standard IEEE 802.3 CRC32 table for PNG chunks.
const CRC_TABLE = (() => {
  const tbl = new Uint32Array(256);
  for (let n = 0; n < 256; n += 1) {
    let c = n;
    for (let k = 0; k < 8; k += 1) {
      c = (c & 1) ? (0xedb88320 ^ (c >>> 1)) : (c >>> 1);
    }
    tbl[n] = c >>> 0;
  }
  return tbl;
})();

export function crc32(bytes) {
  let c = 0xffffffff;
  for (let i = 0; i < bytes.length; i += 1) {
    c = CRC_TABLE[(c ^ bytes[i]) & 0xff] ^ (c >>> 8);
  }
  return (c ^ 0xffffffff) >>> 0;
}

function writeU32BE(target, offset, val) {
  target[offset] = (val >>> 24) & 0xff;
  target[offset + 1] = (val >>> 16) & 0xff;
  target[offset + 2] = (val >>> 8) & 0xff;
  target[offset + 3] = val & 0xff;
}

function readU32BE(src, offset) {
  return (((src[offset] << 24) | (src[offset + 1] << 16) | (src[offset + 2] << 8) | src[offset + 3]) >>> 0);
}

function isPngSignature(u8) {
  if (!u8 || u8.length < 8) return false;
  for (let i = 0; i < 8; i += 1) if (u8[i] !== SIG_PNG[i]) return false;
  return true;
}

function buildItxtChunk(key, jsonText) {
  const enc = new TextEncoder();
  const keyBytes = enc.encode(key);
  const txtBytes = enc.encode(jsonText);
  // iTXt: keyword \0 compFlag(0) compMethod(0) lang("") \0 trans("") \0 text
  const dataLen = keyBytes.length + 5 + txtBytes.length;
  const chunk = new Uint8Array(4 + 4 + dataLen + 4);
  writeU32BE(chunk, 0, dataLen);
  chunk[4] = 0x69; chunk[5] = 0x54; chunk[6] = 0x58; chunk[7] = 0x74; // 'iTXt'
  chunk.set(keyBytes, 8);
  // 8 + keyBytes.length .. +4 are already 0 (\0, flag=0, method=0, \0, \0)
  chunk.set(txtBytes, 8 + keyBytes.length + 5);
  const crc = crc32(chunk.subarray(4, 8 + dataLen));
  writeU32BE(chunk, 8 + dataLen, crc);
  return chunk;
}

/**
 * Returns a new PNG `Uint8Array` containing the `iTXt` chunk `odea:croquis` just before
 * `IEND` (replacing any older chunk with the same key). If `pngBytes` is not a valid PNG,
 * returns the bytes as they are.
 */
export function injectPngChunk(pngBytes, scene) {
  const u8 = pngBytes instanceof Uint8Array ? pngBytes : new Uint8Array(pngBytes);
  if (!isPngSignature(u8)) return u8;
  const json = JSON.stringify(scene);
  const itxt = buildItxtChunk(PNG_KEY, json);
  const chunkList = [u8.subarray(0, 8)];
  let pos = 8;
  let inserted = false;
  const dec = new TextDecoder('latin1');
  while (pos + 8 <= u8.length) {
    const len = readU32BE(u8, pos);
    const end = pos + 12 + len;
    if (end > u8.length) return u8;
    const type = String.fromCharCode(u8[pos + 4], u8[pos + 5], u8[pos + 6], u8[pos + 7]);
    if ((type === 'iTXt' || type === 'tEXt') && len > PNG_KEY.length) {
      const startKey = dec.decode(u8.subarray(pos + 8, pos + 8 + PNG_KEY.length + 1));
      if (startKey === `${PNG_KEY}\0`) {
        pos = end;
        continue;
      }
    }
    if (type === 'IEND' && !inserted) {
      chunkList.push(itxt);
      inserted = true;
    }
    chunkList.push(u8.subarray(pos, end));
    pos = end;
    if (type === 'IEND') break;
  }
  if (!inserted) return u8;
  const total = chunkList.reduce((acc, m) => acc + m.length, 0);
  const out = new Uint8Array(total);
  let offset = 0;
  for (const m of chunkList) {
    out.set(m, offset);
    offset += m.length;
  }
  return out;
}

/**
 * Reads back the `odea:croquis` JSON scene from a PNG `Uint8Array` / `ArrayBuffer`, or
 * `null` if this PNG is not an Odea sketch.
 */
export function extractPngChunk(pngBytes) {
  const u8 = pngBytes instanceof Uint8Array ? pngBytes : new Uint8Array(pngBytes || 0);
  if (!isPngSignature(u8)) return null;
  const decLatin = new TextDecoder('latin1');
  const decUtf8 = new TextDecoder('utf-8');
  let pos = 8;
  while (pos + 8 <= u8.length) {
    const len = readU32BE(u8, pos);
    const end = pos + 12 + len;
    if (end > u8.length) return null;
    const type = String.fromCharCode(u8[pos + 4], u8[pos + 5], u8[pos + 6], u8[pos + 7]);
    if (type === 'iTXt') {
      const data = u8.subarray(pos + 8, pos + 8 + len);
      const nothing = data.indexOf(0);
      if (nothing === PNG_KEY.length && decLatin.decode(data.subarray(0, nothing)) === PNG_KEY) {
        if (data[nothing + 1] === 0) {
          let p = nothing + 3;
          const noLanguage = data.indexOf(0, p);
          if (noLanguage >= 0) {
            const noTranslation = data.indexOf(0, noLanguage + 1);
            if (noTranslation >= 0) {
              try {
                const doc = JSON.parse(decUtf8.decode(data.subarray(noTranslation + 1)));
                if (doc && Array.isArray(doc.objets)) return doc;
              } catch (e) { return null; }
            }
          }
        }
      }
    }
    if (type === 'IEND') break;
    pos = end;
  }
  return null;
}

/**
 * Simplifies mouse micro-jitter (< `thresholdPx`) while always keeping the first and last
 * points, and rounds to 1 decimal to keep a very light PNG chunk.
 */
export function smoothPoints(pts, thresholdPx = 2.4) {
  if (!Array.isArray(pts) || !pts.length) return [];
  const r1 = (n) => Math.round(n * 10) / 10;
  if (pts.length === 1) return [[r1(pts[0][0]), r1(pts[0][1])]];
  const threshold2 = thresholdPx * thresholdPx;
  const out = [[r1(pts[0][0]), r1(pts[0][1])]];
  for (let i = 1; i < pts.length - 1; i += 1) {
    const previous = out[out.length - 1];
    const dx = pts[i][0] - previous[0];
    const dy = pts[i][1] - previous[1];
    if (dx * dx + dy * dy >= threshold2) {
      out.push([r1(pts[i][0]), r1(pts[i][1])]);
    }
  }
  const der = pts[pts.length - 1];
  const derOut = out[out.length - 1];
  if (derOut[0] !== r1(der[0]) || derOut[1] !== r1(der[1]) || out.length === 1) {
    out.push([r1(der[0]), r1(der[1])]);
  }
  return out;
}

function segmentDistance2(px, py, x1, y1, x2, y2) {
  const vx = x2 - x1;
  const vy = y2 - y1;
  const len2 = vx * vx + vy * vy;
  if (len2 <= 1e-6) return (px - x1) ** 2 + (py - y1) ** 2;
  const t = Math.max(0, Math.min(1, ((px - x1) * vx + (py - y1) * vy) / len2));
  const projX = x1 + t * vx;
  const projY = y1 + t * vy;
  return (px - projX) ** 2 + (py - projY) ** 2;
}

/**
 * True if the cursor `(px, py)` touches object `o` within a radius of `rayon` px (used by
 * the per-object eraser and the double-click on a frame).
 */
export function touchObject(o, px, py, radius = 10) {
  if (!o) return false;
  const r2 = radius * radius;
  if (o.t === 'trait' || o.t === 'surligneur') {
    const pts = o.pts || [];
    const hitR2 = o.t === 'surligneur' ? (radius + 6) ** 2 : r2;
    if (pts.length === 1) return (px - pts[0][0]) ** 2 + (py - pts[0][1]) ** 2 <= hitR2;
    for (let i = 0; i < pts.length - 1; i += 1) {
      if (segmentDistance2(px, py, pts[i][0], pts[i][1], pts[i + 1][0], pts[i + 1][1]) <= hitR2) return true;
    }
    return false;
  }
  if (o.t === 'fleche' || o.t === 'ligne') {
    return segmentDistance2(px, py, o.x1, o.y1, o.x2, o.y2) <= r2;
  }
  if (o.t === 'ellipse') {
    const rx = Math.abs(o.w) / 2;
    const ry = Math.abs(o.h) / 2;
    if (rx < 1 || ry < 1) return false;
    const cx = o.x + o.w / 2;
    const cy = o.y + o.h / 2;
    const dx = px - cx;
    const dy = py - cy;
    const norm = Math.hypot(dx / rx, dy / ry);
    const tol = radius / Math.max(1, Math.min(rx, ry));
    if (Math.abs(norm - 1) <= tol) return true;
    if (o.texte) {
      const halfW = Math.min(rx, Math.max(36, o.texte.length * 4.5));
      if (Math.abs(dx) <= halfW && Math.abs(dy) <= 14) return true;
    }
    return false;
  }
  if (o.t === 'boite') {
    const { x, y, w, h } = o;
    const onEdge = (
      segmentDistance2(px, py, x, y, x + w, y) <= r2
      || segmentDistance2(px, py, x + w, y, x + w, y + h) <= r2
      || segmentDistance2(px, py, x + w, y + h, x, y + h) <= r2
      || segmentDistance2(px, py, x, y + h, x, y) <= r2
    );
    if (onEdge) return true;
    if (o.texte) {
      const cx = x + w / 2;
      const cy = y + h / 2;
      const halfW = Math.min(w / 2, Math.max(36, o.texte.length * 4.5));
      if (Math.abs(px - cx) <= halfW && Math.abs(py - cy) <= 14) return true;
    }
    return false;
  }
  if (o.t === 'texte') {
    const larg = Math.max(28, String(o.texte || '').length * 8.5);
    return px >= o.x - 6 && px <= o.x + larg + 6 && py >= o.y - 18 && py <= o.y + 8;
  }
  return false;
}

export function containedInBox(o, px, py) {
  if (!o) return false;
  if (o.t === 'boite') return px >= o.x && px <= o.x + o.w && py >= o.y && py <= o.y + o.h;
  if (o.t === 'ellipse') {
    const rx = Math.abs(o.w) / 2;
    const ry = Math.abs(o.h) / 2;
    if (rx < 1 || ry < 1) return false;
    const cx = o.x + o.w / 2;
    const cy = o.y + o.h / 2;
    return ((px - cx) / rx) ** 2 + ((py - cy) / ry) ** 2 <= 1;
  }
  return false;
}

function styleProps(o) {
  return {
    ...(o.ep && o.ep !== 'm' ? { ep: o.ep } : {}),
    ...(o.pointille ? { pointille: true } : {}),
  };
}

export function normalizeScene(canvas, objectList, withBackgroundImage = false) {
  return {
    v: 1,
    toile: Array.isArray(canvas) && canvas.length === 2 ? canvas : DEFAULT_CANVAS,
    fond: withBackgroundImage ? 'image' : 'grille',
    objets: (objectList || []).map((o) => {
      if (o.t === 'boite' || o.t === 'ellipse') {
        return {
          t: o.t, ton: o.ton || 'blanc',
          x: Math.round(o.x), y: Math.round(o.y),
          w: Math.round(o.w), h: Math.round(o.h),
          ...styleProps(o),
          ...(o.texte ? { texte: String(o.texte).trim() } : {}),
        };
      }
      if (o.t === 'fleche' || o.t === 'ligne') {
        return {
          t: o.t, ton: o.ton || 'blanc',
          x1: Math.round(o.x1), y1: Math.round(o.y1),
          x2: Math.round(o.x2), y2: Math.round(o.y2),
          ...styleProps(o),
          ...(o.texte ? { texte: String(o.texte).trim() } : {}),
        };
      }
      if (o.t === 'texte') {
        return {
          t: 'texte', ton: o.ton || 'blanc',
          x: Math.round(o.x), y: Math.round(o.y),
          ...styleProps(o),
          texte: String(o.texte || '').trim(),
        };
      }
      if (o.t === 'surligneur') {
        return {
          t: 'surligneur', ton: o.ton || 'jaune',
          ...styleProps(o),
          pts: smoothPoints(o.pts || []),
        };
      }
      return {
        t: 'trait', ton: o.ton || 'blanc',
        ...styleProps(o),
        pts: smoothPoints(o.pts || []),
      };
    }),
  };
}

function two(n) { return String(n).padStart(2, '0'); }

export function sketchName(date = new Date()) {
  const shares = parisParts(date);
  return `croquis-${shares.year}-${shares.month}-${shares.day}-${two(shares.hour)}${shares.minute}${shares.second}.png`;
}
