// @ts-check
/*
 * Odea v2 — decks-anchors-pure.js: the anchor of a remark — the passage as displayed, kept and found again by
 * its two ends — and what a new version changed, sentence by sentence.
 *
 * Pure logic: neither DOM nor network.
 */

import { tn, tp } from './i18n-pure.js';
import { keyStroke } from './decks-choices-pure.js';

// -- commenting a document along the text. The anchor of a remark is the passage as
// displayed (rendered text, not Markdown): {citation 1 to 1,000, avant and apres 0 to 120}
// (contract v66).

export const CITATION_MAX = 1000;


/** The context characters kept on each side (120 at most). */
export const CONTEXT = 60;


/** The context of a modified passage is only searched from this length (without spaces). */
const MARKER_MIN = 6;


/**
 * The rendered text of a block: its text nodes end to end (`t`), a space where two block
 * elements touch (`saut`). `debuts[i]`: where segment i starts in `texte`.
 */
export function segmentsText(segmentList) {
  let text = '';
  const starts = [];
  // where each block element starts (a sentence stops there)
  const jumps = [];
  for (const s of segmentList || []) {
    const t = s.t || '';
    if (s.saut && text && !/\s$/.test(text) && t && !/^\s/.test(t)) text += ' ';
    if (s.saut && jumps[jumps.length - 1] !== text.length) jumps.push(text.length);
    starts.push(text.length);
    text += t;
  }
  return { texte: text, debuts: starts, sauts: jumps };
}


/**
 * The text without any space (`t`) and, for each of its characters, its place in the
 * original text (`carte`): compared like the server, spaces ignored.
 */
export function squeeze(text) {
  const s = String(text || '');
  const t = [];
  const card = [];
  for (let i = 0; i < s.length; i++) {
    if (/\s/.test(s[i])) continue;
    t.push(s[i]);
    card.push(i);
  }
  return { t: t.join(''), carte: card };
}


export const tighten = (s) => s.replace(/\s+/g, ' ');


// A selection longer than CITATION_MAX (a whole section) is no longer refused afterwards:
// the quote keeps its beginning and end, joined by COUPE; `situer` and the server
// (`domain/anchors.etat`) find the passage again by its two ends.
export const CUT = ' […] ';


const BOUT = 450;


export function shorten(c) {
  if (c.length <= CITATION_MAX) return c;
  return c.slice(0, BOUT).trimEnd() + CUT + c.slice(-BOUT).trimStart();
}


/**
 * The anchor of passage [debut, fin) of the rendered text: the quote with spaces tightened,
 * and `n` characters on each side. null if the selection has only spaces.
 */
export function anchorOf(text, start, end, n = CONTEXT) {
  const quote = shorten(tighten(text.slice(start, end)).trim());
  if (!quote) return null;
  const k = Math.min(n, 120);
  const before = tighten(text.slice(Math.max(0, start - k * 4), start)).slice(-k);
  const after = tighten(text.slice(end, end + k * 4)).slice(0, k);
  return { quote, before, after };
}


function commonSuffix(t, end, s) {
  let n = 0;
  while (n < s.length && end - n - 1 >= 0 && t[end - n - 1] === s[s.length - n - 1]) n++;
  return n;
}


function commonPrefix(t, start, s) {
  let n = 0;
  while (n < s.length && start + n < t.length && t[start + n] === s[n]) n++;
  return n;
}


/**
 * The passage of the anchor in the rendered text, {debut, fin}; null if not there. Several
 * times the same quote: the one whose before and after context fits best, the first on a
 * tie. `serre`: serrer(texte), already computed.
 */
export function situate(text, anchor, tight = null) {
  if (!anchor || !anchor.quote) return null;
  if (anchor.quote.includes(CUT)) {
    // A shortened quote: its beginning (context `before`), then its end (context `after`)
    // further on; the passage goes from one to the other.
    const [a, b] = anchor.quote.split(CUT);
    const s = tight || squeeze(text);
    const p = situate(text, { quote: a, before: anchor.before, after: '' }, s);
    if (!p) return null;
    const cb = squeeze(b).t;
    const since = s.carte.findIndex((x) => x >= p.fin);
    const j = since < 0 ? -1 : s.t.indexOf(cb, since);
    if (!cb || j < 0) return null;
    return { debut: p.debut, fin: s.carte[j + cb.length - 1] + 1 };
  }
  const c = squeeze(anchor.quote).t;
  if (!c) return null;
  const s = tight || squeeze(text);
  const av = squeeze(anchor.before).t;
  const ap = squeeze(anchor.after).t;
  let best = -1;
  let score = -1;
  for (let i = s.t.indexOf(c); i >= 0; i = s.t.indexOf(c, i + 1)) {
    const x = commonSuffix(s.t, i, av) + commonPrefix(s.t, i + c.length, ap);
    if (x > score) { score = x; best = i; }
    if (x === av.length + ap.length) break;
  }
  if (best < 0) return null;
  return { debut: s.carte[best], fin: s.carte[best + c.length - 1] + 1 };
}


/**
 * The passages to highlight in a block card of the single view (#127): the open remarks
 * anchored on a passage still found in the rendered `text`, `[{debut, fin, ids}]` sorted and
 * without overlap (overlapping passages merge, their remarks together). Resolved remarks and
 * passages no longer found are left out.
 */
export function passageMarks(text, remarks) {
  const t = String(text || '');
  const tight = squeeze(t);
  const found = [];
  for (const r of remarks || []) {
    if (!r || r.resolved_at || !r.anchor || !r.anchor.quote) continue;
    const p = situate(t, r.anchor, tight);
    if (p && p.fin > p.debut) found.push({ debut: p.debut, fin: p.fin, ids: [r.id] });
  }
  found.sort((a, b) => (a.debut - b.debut) || (a.fin - b.fin));
  const out = [];
  for (const p of found) {
    const last = out[out.length - 1];
    if (last && p.debut < last.fin) {
      last.fin = Math.max(last.fin, p.fin);
      last.ids.push(...p.ids);
    } else out.push({ debut: p.debut, fin: p.fin, ids: [...p.ids] });
  }
  return out;
}


/**
 * The part of the node `[start, start + length)` of the rendered text a passage
 * `[debut, fin)` covers, in the node's own offsets; null when it does not touch it.
 */
export function nodeSlice(start, length, debut, fin) {
  const a = Math.max(debut, start);
  const b = Math.min(fin, start + length);
  return b > a ? { de: a - start, a: b - start } : null;
}


/**
 * The offsets in the rendered text of a selection, from the text nodes it crosses:
 * `nodes` lists, in order, `{debut, longueur, touche, depart, fin}` (`depart`/`fin`: the
 * selection's offset in that node when it starts or ends there, else null). `{debut, fin}`, or
 * null when the selection holds no text.
 */
export function selectionOffsets(nodes) {
  let start = null;
  let end = null;
  for (const n of nodes || []) {
    if (!n || !n.touche) continue;
    if (start === null) start = n.debut + (n.depart != null ? n.depart : 0);
    end = n.debut + (n.fin != null ? n.fin : n.longueur);
  }
  return start === null || !(end > start) ? null : { debut: start, fin: end };
}


/**
 * Where a modified passage stood: just after its `before` context if still readable, else at
 * the start of its `after` context; null otherwise (the card goes to the top of the block).
 */
export function locate(text, anchor, tight = null) {
  if (!anchor) return null;
  const s = tight || squeeze(text);
  const av = squeeze(anchor.before).t;
  if (av.length >= MARKER_MIN) {
    const i = s.t.indexOf(av);
    if (i >= 0) return i + av.length < s.carte.length ? s.carte[i + av.length] : text.length;
  }
  const ap = squeeze(anchor.after).t;
  if (ap.length >= MARKER_MIN) {
    const i = s.t.indexOf(ap);
    if (i >= 0) return s.carte[i];
  }
  return null;
}


/**
 * The version of a block to compare the current one with, or null (nothing to show): the
 * oldest among the anchors of the block's unresolved remarks; without them, the last version
 * whose text differs from the current (`versions`: the block history; null if not read yet,
 * and the answer is then 'precedente': it must be read to find it).
 */
// -- what a new version changed, sentence by sentence. The rendered text of two versions of
// a block is compared (what the person reads, not the Markdown): added or changed sentences
// are highlighted yellow, removed sentences counted in a pill.

export function referenceVersion(b, remarks, versions = null) {
  if (!b || b.type === 'attachment' || !(b.version > 1)) return null;
  const versus = (remarks || []).filter((r) => r && r.block === b.id && r.anchor && !r.resolved_at && Number.isInteger(r.anchor_version))
    .map((r) => r.anchor_version);
  if (versus.length) {
    const v = Math.min(...versus);
    return v < b.version ? v : null;
  }
  if (!versions) return 'precedente';
  const before = (versions || []).filter((v) => v.version < b.version && typeof v.content === 'string' && v.content !== b.content)
    .sort((x, y) => y.version - x.version)[0];
  return before ? before.version : null;
}


// the punctuation, closing quotation mark (« … ! ») and parenthesis that follow it
const SENTENCE_END = /[.!?…]+(?:[ \u00a0\u202f]?[»”])?[)"'’\]]*(?=\s)/g;


/**
 * The sentences of a rendered text, [{debut, fin, t}]: cut after final punctuation followed
 * by a space, and at the start of each block element (`sauts`: segmentsText); `t`, the
 * sentence without spaces (compared like `situer`). Bits without a letter or digit do not
 * count.
 */
export function sentences(text, jumps = []) {
  const s = String(text || '');
  const cuts = new Set([0, s.length, ...(jumps || []).filter((x) => x > 0 && x < s.length)]);
  for (const m of s.matchAll(SENTENCE_END)) cuts.add(m.index + m[0].length);
  const bounds = [...cuts].sort((a, b) => a - b);
  const out = [];
  for (let k = 0; k + 1 < bounds.length; k++) {
    let d = bounds[k];
    let f = bounds[k + 1];
    while (d < f && /\s/.test(s[d])) d++;
    while (f > d && /\s/.test(s[f - 1])) f--;
    if (f > d && /[\p{L}\p{N}]/u.test(s.slice(d, f))) out.push({ debut: d, fin: f, t: s.slice(d, f).replace(/\s+/g, '') });
  }
  return out;
}


/**
 * The gaps between two sentence lists (longest common subsequence): [{a0, a1, b0, b1}],
 * sentences a0..a1 of the old replaced by b0..b1 of the new (one of the two may be empty).
 */
function gaps(A, B) {
  const n = A.length;
  const m = B.length;
  const L = Array.from({ length: n + 1 }, () => new Uint32Array(m + 1));
  for (let i = n - 1; i >= 0; i--) for (let j = m - 1; j >= 0; j--) L[i][j] = A[i].t === B[j].t ? L[i + 1][j + 1] + 1 : Math.max(L[i + 1][j], L[i][j + 1]);
  const out = [];
  let i = 0;
  let j = 0;
  let cur = null;
  const close = () => { if (cur) { cur.a1 = i; cur.b1 = j; out.push(cur); cur = null; } };
  while (i < n || j < m) {
    if (i < n && j < m && A[i].t === B[j].t) { close(); i++; j++; continue; }
    if (!cur) cur = { a0: i, b0: j };
    if (j < m && (i >= n || L[i][j + 1] >= L[i + 1][j])) j++; else i++;
  }
  close();
  return out;
}


/**
 * What changed from `ancien` to `nouveau` (two rendered texts, each with its `sauts`):
 * `marques`, the added or changed sentences of the new text [{debut, fin, genre: 'ajout' |
 * 'change'}]; `retraits`, sentences gone without replacement [{pos, n, textes}] (`pos`: in
 * the new text, where to place the pill); `ecarts`, each gap with its sentences on both
 * sides (for `porter` and "See before").
 */
export function compare(previousOne, newItem) {
  const A = sentences(previousOne.texte, previousOne.sauts);
  const B = sentences(newItem.texte, newItem.sauts);
  const marks = [];
  const withdrawals = [];
  const es = gaps(A, B);
  for (const e of es) {
    const d = e.a1 - e.a0;
    const n = e.b1 - e.b0;
    for (let j = e.b0; j < e.b1; j++) marks.push({ debut: B[j].debut, fin: B[j].fin, genre: d ? 'change' : 'ajout' });
    if (d > n) {
      const pos = n ? B[e.b1 - 1].fin : (e.b0 > 0 ? B[e.b0 - 1].fin : (B[0] ? B[0].debut : 0));
      withdrawals.push({ pos, n: d - n, textes: A.slice(e.a0 + n, e.a1).map((p) => previousOne.texte.slice(p.debut, p.fin)) });
    }
  }
  return { marques: marks, retraits: withdrawals, ecarts: es, A, B };
}


/**
 * Passage [debut, fin) of the old text, carried into the new one: from the first to the last
 * sentence matching it (the same, or those that replaced it); null if the whole passage
 * disappeared. `avant`: the sentences of the old text touched by a gap within the passage.
 */
export function carry(cmp, start, end) {
  const { A, B, ecarts: es } = cmp;
  const inside = [];
  for (let i = 0; i < A.length; i++) if (A[i].fin > start && A[i].debut < end) inside.push(i);
  if (!inside.length) return null;
  const first = inside[0];
  const latest = inside[inside.length - 1];
  // the index in B of each common sentence of A, following the gaps
  const versB = new Map();
  const keyStroke = new Set();
  let i = 0;
  let j = 0;
  for (const e of [...es, { a0: A.length, a1: A.length, b0: B.length, b1: B.length }]) {
    for (; i < e.a0; i++, j++) versB.set(i, [j, j]);
    for (let k = e.a0; k < e.a1; k++) { versB.set(k, e.b1 > e.b0 ? [e.b0, e.b1 - 1] : null); keyStroke.add(k); }
    i = e.a1;
    j = e.b1;
  }
  let d = null;
  let f = null;
  for (let k = first; k <= latest; k++) {
    const x = versB.get(k);
    if (!x) continue;
    if (d === null || x[0] < d) d = x[0];
    if (f === null || x[1] > f) f = x[1];
  }
  const before = inside.filter((k) => keyStroke.has(k));
  return { debut: d === null ? null : B[d].debut, fin: f === null ? null : B[f].fin, avant: before, phrases: inside };
}


/**
 * The yellow in the text and the passage highlights, without overlap. `passages`: [{debut,
 * fin, cle}], the new input among them (cle 'neuve'); `marques`: added or changed sentences.
 * A yellow sentence takes the key of the passage covering it; the new input wins and cuts
 * the yellow at its edges: the selection stays highlighted, and its card facing, even when
 * it starts with a yellow sentence. `morceaux[i]`: what the yellow leaves of `passages[i]`.
 */
export function splitYellow(passes, marks) {
  const freshOne = passes.find((o) => o.cle === 'neuve');
  const yellows = [];
  for (const x of marks) {
    const ends = freshOne && freshOne.debut < x.fin && freshOne.fin > x.debut
      ? [[x.debut, freshOne.debut], [Math.max(x.debut, freshOne.debut), Math.min(x.fin, freshOne.fin)], [freshOne.fin, x.fin]].filter(([a, z]) => z > a)
      : [[x.debut, x.fin]];
    for (const [d, f] of ends) {
      const above = freshOne && d >= freshOne.debut && f <= freshOne.fin ? freshOne
        : passes.find((o) => o !== freshOne && o.debut < f && o.fin > d);
      yellows.push({ debut: d, fin: f, cle: above ? above.cle : null });
    }
  }
  const chunkList = passes.map((o) => {
    let m = [[o.debut, o.fin]];
    for (const x of marks) m = m.flatMap(([d, f]) => (x.fin <= d || x.debut >= f ? [[d, f]] : [[d, x.debut], [x.fin, f]].filter(([a, z]) => z > a)));
    return m;
  });
  return { jaunes: yellows, morceaux: chunkList };
}


/** The band of a modified passage: "Passage changed in v3". */
export const modifiedInLabel = (v) => (Number.isInteger(v) ? tp('trv.passage_mod_v', { v }) : tp('trv.passage_mod'));


/** The pill of removed sentences: "− 1 sentence removed". */
export const withdrawalLabel = (n) => tn('trv.sentences_removed', n);
