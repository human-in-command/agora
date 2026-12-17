// @ts-check
/*
 * Odea v2 — decks-attachments-pure.js: the attachments of a deck: the viewer opened from a document, a file
 * deposited in it (route, refusals, progress), the reading cursor and its markers.
 *
 * Pure logic: neither DOM nor network.
 */

import { tn, tp } from './i18n-pure.js';
import { GENERIC, SIZE_MAX, readableSize, refusalBeforeSend } from './attachments-pure.js';
import { HEADING, headerTitle, isSection, lines } from './decks-blocks-pure.js';
import { isDeckLine } from './decks-merge-pure.js';

/** Display duration of the send acknowledgement (remark or deposit). */
export const ACK_MS = 4000;


/**
 * The file of a block as the shared renderers (frames, cards, viewer) read it.
 */
// -- the viewer opened from a document ----------------------------

export function fileOf(a) {
  return { id: a.id, name: a.name, type: a.type, size: a.size };
}


/**
 * Classifies a review-deck attachment block into its inline renderer kind:
 * 'deleted' | 'image' | 'video' | 'audio' | 'html' | 'markdown' | 'text' | 'file'.
 */
export function classifyDeckAttachment(a) {
  if (!a || a.deleted) return 'deleted';
  const type = String(a.type || '').toLowerCase().split(';')[0].trim();
  const name = String(a.name || '').toLowerCase().trim();
  if (type.startsWith('image/')) return 'image';
  if (type.startsWith('video/')) return 'video';
  if (type.startsWith('audio/')) return 'audio';
  if (type === 'text/html' || /\.(?:html|htm)$/.test(name)) return 'html';
  if (type === 'text/markdown' || /\.(?:md|markdown)$/.test(name)) return 'markdown';
  if (type.startsWith('text/') || type === 'application/json'
    || /\.(?:txt|json|ya?ml|csv|toml|xml|log|ini|conf|sh|py|js|ts|go|css)$/.test(name)) return 'text';
  return 'file';
}


/**
 * The images of a document, in the order of the given blocks, the deck order (passed whole,
 * the document blocks, not those of the active filter): one per live image block whose file
 * is not deleted (the same image filed in two blocks is there twice), and one per live
 * section carrying an image, at its place. Each carries its caption (`titre`, the viewer
 * title) and its block.
 */
export function documentImages(blocks) {
  const out = [];
  for (const b of blocks || []) {
    const p = b && (b.type === 'attachment' || isSection(b)) && !b.archived ? b.attachment : null;
    if (!p || p.deleted || !/^image\//.test(p.type || '')) continue;
    // the title shown is the caption, else the heading of a section, never the file name
    out.push({ ...fileOf(p), titre: b.caption || (isSection(b) ? headerTitle(b) || null : null),
      auteur: b.author, created_at: b.modified_at || b.created_at, bloc: b.id });
  }
  return out;
}


/**
 * The preview kind of a live attachment block: 'image', 'fichier' (PDF, archive, generic
 * file), null otherwise (text, section, archived, deleted).
 */
export function attachmentKind(b) {
  const p = b && b.type === 'attachment' && !b.archived ? b.attachment : null;
  if (!p || p.deleted) return null;
  if (/^image\//.test(p.type || '')) return 'image';
  return p.type === 'application/pdf' || p.type === 'application/zip' || p.type === GENERIC
    ? 'fichier' : null;
}


/** The largest mosaic: one large image and two small ones. */
export const MOSAIC_MAX = 3;


/**
 * The page of a document to read as groups: neighboring images as a mosaic (3 at most),
 * neighboring PDFs or archives in pairs; `{ genre, blocs }`, null genre for a lone block.
 */
export function readingGroups(blocks) {
  const out = [];
  for (const b of blocks || []) {
    const g = attachmentKind(b);
    const der = out[out.length - 1];
    if (g && der && der.genre === g && der.blocs.length < (g === 'image' ? MOSAIC_MAX : 2)) der.blocs.push(b);
    else out.push({ genre: g, blocs: [b] });
  }
  return out.map((x) => (x.blocs.length > 1 ? x : { genre: null, blocs: x.blocs }));
}


/** The rank of the image of block `blockId` in `documentImages`; 0 if not there. */
export function imageRank(images, blockId) {
  const i = (images || []).findIndex((x) => x.bloc === blockId);
  return i < 0 ? 0 : i;
}


/** The caption of a block, at most (domain/decks, after folding spaces). */
// -- a file deposited in the document ------------------------------------

export const CAPTION_MAX = 500;


/**
 * The interface route that deposits a file in document `docId`: the file as a raw body, its
 * name and caption (optional; empty, it is not sent: the file name stands in). The block is
 * filed at the end of the document.
 */
export function fileDepositPath(tid, docId, name, caption) {
  const leg = String(caption || '').replace(/\s+/g, ' ').trim();
  return `/api/v3/ui/threads/${tid}/decks/${docId}/files?name=${encodeURIComponent(name || '')}`
    + (leg ? `&caption=${encodeURIComponent(leg)}` : '');
}


/**
 * The text of a deposit refusal, by code (the server's, or the one the interface sees before
 * sending); `taille`: that of the file, when known.
 */
function refusalText(code, name, size) {
  switch (code) {
    case 'type_refuse':
      // A server that admitted only a list of types.
      return tp('trv.ref_type', { nom: name });
    case 'attachment_too_large':
      return size
        ? tp('trv.ref_too_big_sz', { nom: name, taille: readableSize(size), max: readableSize(SIZE_MAX) })
        : tp('trv.ref_too_big', { nom: name, max: readableSize(SIZE_MAX) });
    case 'empty_attachment':
      return tp('trv.ref_empty', { nom: name });
    default:
      return null;
  }
}


/**
 * null if the file can leave, else the refusal in plain words (same rules as an attachment:
 * empty, size; any type leaves; the server remains the judge).
 */
export function refusalBeforeDeposit(f) {
  const r = refusalBeforeSend(f);
  if (!r) return null;
  const name = (f && f.name) || tp('trv.this_file');
  if (!f || !f.size) return refusalText('empty_attachment', name);
  if (f.size > SIZE_MAX) return refusalText('attachment_too_large', name, f.size);
  return r;
}


/**
 * The server refusal for file `nom`, in plain words (`e`: the API error, `{status, body:
 * {error, why, fields}}`). `taille` is only said if it exceeds the known cap (otherwise "194
 * Ko: limited to 100 Mo" would contradict itself).
 */
export function depositRefusal(e, name, size) {
  const b = (e && e.body) || {};
  const code = b.error;
  const known = refusalText(code, name, size > SIZE_MAX ? size : null);
  if (known) return known;
  const fields = JSON.stringify(b.fields || '');
  if (code === 'invalid_field') {
    return /caption/.test(fields)
      ? tp('trv.ref_caption_long', { nom: name, max: CAPTION_MAX })
      : tp('trv.ref_bad_name', { nom: name });
  }
  if (code === 'secret_refuse') {
    return tp('trv.ref_secret', { nom: name });
  }
  if (code === 'thread_closed') return tp('trv.ref_thread_closed', { nom: name });
  if (code === 'document_archived') {
    return tp('trv.ref_archived', { nom: name });
  }
  if (e && e.status === 404) return tp('trv.ref_not_found', { nom: name });
  if (e && e.status === 0) return tp('trv.ref_offline', { nom: name });
  return tp('trv.ref_other', { nom: name, why: b.why || (e && e.message) || tp('trv.unexpected_err') });
}


export function files(n) { return tn('trv.files_n', n); }


/**
 * Where the send stands: `liste`, the deposited files, each in a state ('attente', 'envoi',
 * 'ok', 'refus'; `nom`; `avant`: refused by the interface before sending, outside the "n / N
 * sent" count). Returns the text of the state line ("2 / 3 sent — sending c.png…", "3 files
 * added to the document", "2 files added to the document, 1 refused") and the counts;
 * `fini`: a send took place and nothing is waiting.
 */
export function progression(list) {
  const n = { attente: 0, envoi: 0, ok: 0, refus: 0 };
  let before = 0;
  for (const x of list || []) {
    if (x.avant) before++;
    else n[x.etat] = (n[x.etat] || 0) + 1;
  }
  const total = n.attente + n.envoi + n.ok + n.refus;
  const refusal = n.refus + before;
  const sentOnes = tn('trv.sent_of', n.ok, { total });
  const refused = (k) => tn('trv.refused_n', k);
  const inProgress = (list || []).find((x) => x.etat === 'envoi');
  const done = n.ok + n.refus;
  let text;
  if (inProgress) text = tp('trv.sending_file', { envoyes: sentOnes, nom: inProgress.nom });
  else if (!done) {
    text = [n.attente ? tp('trv.files_to_add', { f: files(n.attente) }) : null, before ? (n.attente ? refused(before)
      : tn('trv.files_refused', before)) : null].filter(Boolean).join(' · ') || tp('trv.no_file_dot');
  } else if (n.attente) text = `${sentOnes} · ${tp('trv.files_to_add', { f: files(n.attente) })}`;
  else {
    // the summary: what is in the document, then what is not
    const added = n.ok ? tn('trv.files_added', n.ok) : tp('trv.no_file_added');
    text = refusal ? `${added}, ${refused(refusal)}` : added;
  }
  return { texte: text, ...n, refus: refusal, total, fini: !n.attente && !n.envoi && done > 0 };
}


/** The label of the send button: "Add 3 files to the document". */
export function addLabel(n) { return tn('trv.add_to_deck', n); }


/** The grouped thread line ("X added N files to « T »"). */
export function isFilesLine(m) {
  return isDeckLine(m) && !!m.event_data.fichiers;
}


/**
 * The grouped lines an addition can still rewrite in place (the server extends them for
 * `windowSeconds` seconds after their last addition, `pieces.regroupement_s`): the open thread
 * rereads them. A one-minute margin covers clock drift. Returns their ids.
 */
export function linesToReread(messageList, now, windowSeconds = 300) {
  const out = [];
  for (const m of messageList || []) {
    if (!isFilesLine(m)) continue;
    const t = Date.parse(m.event_data.dernier || m.created_at || '');
    if (Number.isFinite(t) && now - t <= (windowSeconds + 60) * 1000) out.push(m.id);
  }
  return out;
}


/**
 * The rendered bodies of a document, kept from one rendering to the next: a recreated image
 * or diagram starts again at zero height while loading, and the scroll put back on the
 * shortened column jumps. `prendre(cle, faire)` returns the element kept under `cle`, else
 * makes it; `rendre(dessin)`: a full rendering, which forgets what it did not show.
 */
export function keptRenders() {
  const m = new Map();
  let seenOnes = null;
  return {
    prendre(key, run) {
      let x = m.get(key);
      if (x === undefined) { x = run(); m.set(key, x); }
      if (seenOnes) seenOnes.add(key);
      return x;
    },
    rendre(drawing) {
      seenOnes = new Set();
      try { drawing(); } finally {
        for (const c of [...m.keys()]) if (!seenOnes.has(c)) m.delete(c);
        seenOnes = null;
      }
    },
    get taille() { return m.size; },
  };
}


/**
 * The key of a rendered text: the block, how it is rendered and the text itself (a changed
 * text renders anew).
 */
export const textKey = (id, cssClass, text) => `t${id}|${cssClass}|${text == null ? '' : text}`;


/**
 * The key of an attachment frame: the block, the attachment, whether it shows as an image,
 * whether it is deleted.
 */
export function attachmentKey(b) {
  const p = (b && b.attachment) || {};
  const image = !!(p.type && String(p.type).startsWith('image/') && !p.deleted);
  // the card of a PDF or archive carries the caption
  const leg = attachmentKind(b) === 'fichier' ? `|${b.caption || ''}` : '';
  return `p${b && b.id}|${p.id}|${image ? 1 : 0}|${p.deleted ? 1 : 0}${leg}`;
}


/**
 * The block being read: the last whose top passed the reading line; before the first, the
 * first; at the end of scrolling, the last (a short block at the end of the page never
 * reaches the line). `boites`: [{ id, haut }] in page order, `haut` measured from the top of
 * the visible zone.
 */
export function readBlock(boxes, line, atEnd) {
  if (!boxes || !boxes.length) return null;
  if (atEnd) return boxes[boxes.length - 1].id;
  let wasRead = boxes[0].id;
  for (const b of boxes) {
    if (b.haut > line) break;
    wasRead = b.id;
  }
  return wasRead;
}


/**
 * The markers of what is being read before a rendering. `items`: [{ cle, haut }] in page
 * order, `haut` measured from the top of the visible zone of `hauteur` px; `prefere`: the
 * key of the passage being commented. Returns, in the order to try them: the commented
 * passage if on screen, then the elements starting on screen, from top to bottom (12 at
 * most); none starts on screen (a long paragraph): the last started above, the innermost.
 * Each keeps its rank.
 */
export function readingMarkers(items, height, preferred = null) {
  const all = (items || []).map((x, rank) => ({ cle: x.cle, haut: x.haut, rang: rank }));
  const seenOnes = all.filter((x) => x.haut >= 0 && x.haut < height);
  const p = preferred ? seenOnes.find((x) => x.cle === preferred) : null;
  const out = [...(p ? [p] : []), ...seenOnes.filter((x) => x !== p).slice(0, 12)];
  if (out.length) return out;
  const above = all.filter((x) => x.haut < 0);
  return above.length ? [above[above.length - 1]] : [];
}


/**
 * How much what was being read moved on screen after the rendering: the first marker found
 * again (same key, nearest rank) tells the gap; none found again (the read text changed):
 * null, the scroll stays.
 */
export function readOffset(markers, items) {
  const after = (items || []).map((x, rank) => ({ ...x, rang: rank }));
  for (const r of markers || []) {
    let better = null;
    for (const x of after) {
      if (x.cle !== r.cle) continue;
      if (!better || Math.abs(x.rang - r.rang) < Math.abs(better.rang - r.rang)) better = x;
    }
    if (better) return better.haut - r.haut;
  }
  return null;
}


/**
 * The name of a block to read in the summary: its Markdown title if it starts with one,
 * short or long; null otherwise.
 */
export function readingTitle(b) {
  if (isSection(b)) return headerTitle(b) || null;
  if (!b || b.type !== 'text' || !HEADING.test(lines(b)[0] || '')) return null;
  return headerTitle(b) || null;
}


/**
 * The reading line of a zone of `hauteur` px: a third, 160 px at most. On the last screen of
 * scrolling (`defil` over `max`), it moves down to the bottom of the zone: the blocks at the
 * end of the page, which never go up to it, each light in turn.
 */
export function readingLine(height, scroll = 0, max = 0) {
  const h = Math.max(0, height);
  const base = Math.min(160, Math.round(h * 0.3));
  if (!(max > 0) || !(h > 0)) return base;
  const end = Math.min(h, max);
  const p = Math.min(1, Math.max(0, (scroll - (max - end)) / end));
  return Math.round(base + (h - base) * p * p);
}


/** The header of a document to read, said once: "author · date · N blocks". */
export function readingMeta(name, whenAt, n) {
  return [name, whenAt, n > 0 ? tn('docs.blocks', n) : null].filter(Boolean).join(' · ');
}
