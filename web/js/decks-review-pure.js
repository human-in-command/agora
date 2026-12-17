// @ts-check
/*
 * Odea v2 — decks-review-pure.js: the walk of a review: the summary and rows of a deck, the drafts, the focus
 * after a decision, the grid, the board columns. It reads the other deck modules;
 * nothing reads it back.
 *
 * Pure logic: neither DOM nor network.
 */

import { tn, tp } from './i18n-pure.js';
import { DEFAULT_CHOICE, filterId, filtersOf, keyStroke, statusClass, statusLabel } from './decks-choices-pure.js';
import { HEADING, accounts, asksDecision, commentedByHuman, guard, headerTitle, isContent, isHeader, isSection, isToReview, lines } from './decks-blocks-pure.js';

/**
 * Opening records the visit of any document: it marks it "opened" without taking it out of
 * the list; only "File" (or "I'm done") files it. Unknown document (failed read): no visit.
 */
export function visitOnOpen(doc) {
  return !!doc;
}


/**
 * "n / total decided", over the panels that ask a decision, and the parts of the bar (one
 * per choice, in order: kept, to redo, discarded by default), in rounded percentages. `classe`: the color of the part; an agent's
 * choice, neutral, is told apart from its neighbor by its rank (`ch-1` to `ch-6`).
 */
export function summary(blocks, choice = DEFAULT_CHOICE) {
  const c = accounts(blocks, choice);
  const asking = (blocks || []).filter(asksDecision);
  const commented = asking.filter((b) => b.status === 'to_review' && commentedByHuman(b)).length;
  const pct = (n) => (asking.length ? Math.round((100 * n) / asking.length) : 0);
  // a block commented without a decision has its counter, "N commented", and no longer
  // counts as decided; only the label changes: it remains handled for "I'm done" (doneForm)
  return {
    total: asking.length, tranches: asking.length - c.to_review - commented, par: { ...c, commente: commented },
    parts: [
      ...choice.map((x, i) => {
        const k = statusClass(x.cle);
        return { statut: x.cle, pct: pct(c[filterId(x.cle)]), classe: k === 'neutre' ? `st-neutre ch-${i + 1}` : `st-${k}` };
      }),
      { statut: 'commente', pct: pct(commented), classe: 'st-commente' },
    ],
  };
}


/**
 * The rows of a section: by default one block per row (1 column, contract `rangees(blocs)`
 * unchanged); in Board mode side by side (`colonnes` = 2 or 3), consecutive cards outside a
 * section group by `colonnes` to compare variants head on.
 */
export function rows(blocks, columns = 1) {
  const n = Number.isInteger(columns) && columns > 1 ? Math.min(columns, 3) : 1;
  if (n <= 1) return (blocks || []).map((b) => [b]);
  const out = [];
  let cur = [];
  const push = () => { if (cur.length) { out.push(cur); cur = []; } };
  for (const b of blocks || []) {
    if (isSection(b)) { push(); out.push([b]); }
    else {
      cur.push(b);
      if (cur.length >= n) push();
    }
  }
  push();
  return out;
}


/**
 * The rows of a deck its agent laid out: a panel goes below the one before it, or beside
 * it (`beside`). `blocks`, the shown ones of a section; `all`, every block of the deck: a
 * panel a filter hides still separates its neighbors.
 */
export function laidOutRows(blocks, all) {
  const row = new Map();
  let n = 0;
  let open = false; // a panel above, in this chapter, to stand beside
  for (const b of all || []) {
    if (b.archived || isContent(b)) continue;
    if (!b.beside || !open || isHeader(b)) n += 1;
    open = !isHeader(b);
    row.set(b.id, n);
  }
  const out = [];
  let last = null;
  for (const b of blocks || []) {
    const r = row.get(b.id);
    if (out.length && r !== undefined && r === last) out[out.length - 1].push(b);
    else out.push([b]);
    last = r;
  }
  return out;
}


/**
 * The greatest current version among the live blocks of the document (at least 1).
 */
export function maxDocumentVersion(blocks) {
  let max = 1;
  for (const b of blocks || []) {
    if (b && !b.archived && Number.isInteger(b.version) && b.version > max) max = b.version;
  }
  return max;
}


/**
 * The effective display mode of a unified Document (`page`, `planche` or `grille`). Any
 * document (old Markdown `lire` as well as `trancher` deck) can switch between Page mode and
 * Board mode! Without an explicit override (`forcedMode`), `lire` opens as `page`, and
 * `trancher` follows `vue` (`grille` or `planche`).
 */
export function documentDisplayMode(reading, view, forcedMode = null) {
  if (forcedMode === 'page' || forcedMode === 'planche') return forcedMode;
  if (forcedMode === 'grille' && !reading) return 'grille';
  if (reading) return 'page';
  return view === 'grille' ? 'grille' : 'planche';
}


export const BOARD_COLUMNS_KEY = 'odea.trv.cols';


export function keptBoardColumns(storage, blocks = null) {
  try {
    const v = storage && Number(storage.getItem(BOARD_COLUMNS_KEY));
    if (v === 1 || v === 2 || v === 3) return v;
  } catch (e) { /* storage refused */ }
  const nImages = (blocks || []).filter((b) => b && !b.archived && b.type === 'attachment').length;
  return nImages >= 3 ? 3 : nImages === 2 ? 2 : 1;
}


export function keepBoardColumns(storage, cols) {
  try {
    if (storage && (cols === 1 || cols === 2 || cols === 3)) storage.setItem(BOARD_COLUMNS_KEY, String(cols));
  } catch (e) { /* storage refused */ }
}


/** unified exit path (`send` to the thread / `validate` & file). */
export function documentFeedbackPath(tid, docId) {
  return `/api/v3/ui/threads/${tid}/decks/${docId}/feedback`;
}


/**
 * The end of the pile (phones, same grammar as "For You as cards"): the title, the summary
 * in one sentence, and the blocks put "later" that are still to see, in document order.
 */
export function stackBottom(blocks, later, choice = DEFAULT_CHOICE) {
  const b = summary(blocks, choice);
  const remainder = b.par.to_review;
  if (!b.total) return { titre: tp('trv.deck_end'), sousTitre: '', plusTard: [] };
  const slice = tn('trv.blocks_decided_of', b.tranches, { total: b.total });
  return {
    titre: remainder ? tp('trv.deck_end') : tp('trv.all_decided'),
    sousTitre: remainder ? tp('trv.deck_end_sub_rest', { tranche: slice, reste: remainder }) : `${slice}.`,
    plusTard: (blocks || []).filter((x) => isToReview(x) && later.has(x.id)),
  };
}


/**
 * The key of a block draft in storage (the former one: a draft typed before this version is
 * read back).
 */

/*
 * -- Remark drafts and filters: a remark typed and not yet sent is never lost, neither by a
 * status, a block change, a filter leaving no block, the 8 s reread, a send refusal, nor a
 * browser refusing storage.
 */

export const blockDraftKey = (id) => `odea.remb.${id}`;


/**
 * The key of the draft of the document's global remark: one draft per target, the document
 * apart from blocks.
 */
export const documentDraftKey = (id) => `odea.remd.${id}`;


/**
 * Remark drafts, one per block: in memory first, copied into `stockage` (localStorage) to
 * survive reload. A missing or raising storage (private browsing, blocked data) leaves
 * memory alone, without error. An empty draft erases it (after sending).
 */
export function drafts(storage) {
  const memory = new Map();
  const docMemory = new Map();
  let persisted = null;
  const attempt = (f, fallback) => {
    if (!storage) return fallback;
    try { return f(storage); } catch (e) { return fallback; }
  };
  const read = (id) => {
    if (!memory.has(id)) memory.set(id, attempt((s) => s.getItem(blockDraftKey(id)), null) || '');
    return memory.get(id);
  };
  const readDocument = (id) => {
    if (!docMemory.has(id)) docMemory.set(id, attempt((s) => s.getItem(documentDraftKey(id)), null) || '');
    return docMemory.get(id);
  };
  return {
    lire: read,
    garder(id, v) {
      const t = v === null || v === undefined ? '' : String(v);
      memory.set(id, t);
      attempt((s) => (t ? s.setItem(blockDraftKey(id), t) : s.removeItem(blockDraftKey(id))));
    },
    /** True if the block carries a draft that says something (the indicator). */
    a: (id) => read(id).trim() !== '',
    /** The draft of the document's global remark, same rules. */
    lireDocument: readDocument,
    garderDocument(id, v) {
      const t = v === null || v === undefined ? '' : String(v);
      docMemory.set(id, t);
      attempt((s) => (t ? s.setItem(documentDraftKey(id), t) : s.removeItem(documentDraftKey(id))));
    },
    aDocument: (id) => readDocument(id).trim() !== '',
    /** The blocks with a draft known by this page. */
    blocs: () => [...memory].filter(([, t]) => t.trim()).map(([id]) => id),
    /**
     * True if storage really keeps the drafts (writing then erasing a test key passes);
     * false if it is missing or refuses: the draft then only lives for the life of the page.
     */
    persistant() {
      if (persisted === null) {
        persisted = attempt((s) => { s.setItem(blockDraftKey('essai'), '1'); s.removeItem(blockDraftKey('essai')); return true; },
          false);
      }
      return persisted;
    },
  };
}


/**
 * The block to find again when the filter changes: the one the person chose (`garde`) wins
 * over the one the screen took by default; failing that, the current one. A filter leaving
 * no block (null current) does not forget it.
 */
export function keptBeforeFilter(current, guard) {
  return guard ?? current ?? null;
}


/**
 * The current block in the shown list: the current one if still there, else the kept block
 * if there, else the first; null if the list is empty.
 */
export function currentBlock(list, current, guard) {
  if (current !== null && current !== undefined && list.includes(current)) return current;
  if (guard !== null && guard !== undefined && list.includes(guard)) return guard;
  return list.length ? list[0] : null;
}


const NONE = { to_review: 'trv.none_to_see', kept: 'trv.none_kept', to_redo: 'trv.none_redo',
  discarded: 'trv.none_discarded', captures: 'trv.none_files' };


/**
 * The banner of a set filter: what it shows, or, if it leaves no block, why the view is
 * empty; with what removes it. null for "All". `montres`: the shown blocks; `total`: the
 * live blocks; `filtres`: those of the screen (`filtersOf`).
 */
export function filterBanner(filter, shown, total, filters = filtersOf()) {
  const f = filters.find(([c]) => c === filter);
  if (!f || filter === 'tout') return null;
  const name = tp('trv.the_filter', { f: f[1] });
  if (!shown) {
    const hidden = total > 1 ? tp('trv.hides_many', { n: total }) : total === 1 ? tp('trv.hides_one')
      : tp('trv.finds_nothing');
    const noneOf = NONE[filter] ? tp(NONE[filter]) : tp('trv.none_custom', { f: f[1] });
    return { vide: true, texte: `${noneOf} : ${name} ${hidden}.`, action: tp('trv.show_all') };
  }
  return { vide: false, texte: tp('trv.filter_shown', { f: f[1], blocs: tn('docs.blocks', shown), total: Math.max(total, shown) }),
    action: tp('trv.show_all') };
}


/**
 * "3 kept", "1 discarded", "2 to redo": a counter of the summary, which reads as a number
 * and not as a button. A choice set by the agent keeps its label: "2 Yes".
 */
export function accountLabel(status, n, choice = DEFAULT_CHOICE) {
  const keys = { kept: 'trv.cnt_kept', discarded: 'trv.cnt_discarded', to_redo: 'trv.cnt_redo',
    to_review: 'trv.cnt_to_see', commente: 'trv.cnt_commented' };
  return keys[status] ? tn(keys[status], n) : `${n} ${statusLabel(status, choice)}`;
}


/**
 * After a successful send of `envoye`, does the draft get erased? Yes if it still says the
 * same thing; no if the person typed again during the send (the rest stays a draft).
 */
export function sendClears(sent, draft) {
  return String(draft || '').trim() === String(sent || '').trim();
}


/**
 * Keeps as a draft what is typed in `ta`: `keep(text)`, only when the text differs from the
 * last one kept. A rendering that removes the focused input makes the browser fire `change`
 * with a text already kept: keeping it again would bring back the draft of a remark just
 * sent.
 */
export function followDraft(ta, keep) {
  ta._lastVal = ta.value;
  const sync = () => {
    if (ta.value === ta._lastVal) return;
    ta._lastVal = ta.value;
    keep(ta.value);
  };
  ta.addEventListener('input', sync);
  ta.addEventListener('change', sync);
}


/**
 * The question to ask before leaving the document, or null: only if storage refuses drafts
 * (`persistant` false) and a block of the document (`docIds`) carries a non-empty draft
 * (`hasDraft`). With storage, the draft comes back: nothing to ask.
 */
/* -- Continuation (defects found by the end-to-end test). */

export function leaveQuestion(persistent, hasDraft, docIds, documentDraft) {
  if (persistent) return null;
  const doc = new Set(docIds || []);
  let n = (hasDraft || []).filter((id) => doc.has(id)).length;
  if (documentDraft) n += 1;
  if (!n) return null;
  return n > 1 ? tp('trv.leave_unsent_many', { n })
    : tp('trv.leave_unsent_one');
}


/**
 * The banner of a draft waiting on a block the filter hides: `montres` (shown ids), `docIds`
 * (document blocks, in order), `hasDraft` (ids with a non-empty draft). null if the filter
 * is "All" or no draft is hidden. "Go back to it" leads to the first, in document order.
 */
export function hiddenDrafts(filter, shown, docIds, hasDraft) {
  if (!filter || filter === 'tout') return null;
  const seenOnes = new Set(shown || []);
  const br = new Set(hasDraft || []);
  const ids = (docIds || []).filter((id) => br.has(id) && !seenOnes.has(id));
  if (!ids.length) return null;
  const text = ids.length === 1 ? tp('trv.draft_hidden_one', { id: ids[0] })
    : tp('trv.draft_hidden_many', { ids: ids.map((x) => `#${x}`).join(', ') });
  return { id: ids[0], ids, texte: text, action: tp('trv.go_back_to_it') };
}


/**
 * Where focus goes after a decision on `id` (button `clique`): `avant` and `apres`, the ids
 * shown before and after. The next card still shown; without a next, the button itself if
 * the card is still there; else the previous card; null if nothing is shown any more.
 */
export function focusAfterDecision(before, id, after, clicked) {
  const remainder = new Set(after || []);
  const i = (before || []).indexOf(id);
  if (i >= 0) for (let j = i + 1; j < before.length; j++) if (remainder.has(before[j])) return { bloc: before[j], quoi: 'carte' };
  if (remainder.has(id)) return { bloc: id, quoi: `st-${clicked}` };
  if (i >= 0) for (let j = i - 1; j >= 0; j--) if (remainder.has(before[j])) return { bloc: before[j], quoi: 'carte' };
  return null;
}


/**
 * A tap, not a swipe: the finger did not move beyond the threshold (in pixels). On the image
 * of a card, a tap opens the viewer; beyond, it is a gesture (and the following click is
 * swallowed).
 */
export function isTouch(dx, dy, threshold = 10) {
  return Math.hypot(dx || 0, dy || 0) < threshold;
}


// -- the grid of a document to decide -------------

export const VIEW_KEY = 'odea.trv.vue';


/** The view chosen last time (List or Grid); list by default. */
export function keptView(storage) {
  try { return storage && storage.getItem(VIEW_KEY) === 'grille' ? 'grille' : 'liste'; } catch (e) { return 'liste'; }
}


export function keepView(storage, view) {
  try { if (storage) storage.setItem(VIEW_KEY, view === 'grille' ? 'grille' : 'liste'); } catch (e) { /* storage refused: the view lives for the life of the page */ }
}


export function gridColumns(mode) { return mode === 'mobile' ? 2 : 3; }


/**
 * The neighboring thumbnail of `id` by an arrow: left and right in order, up and down from
 * one row to another, same column (the last of a shorter row). `groupes`: the thumbnail ids
 * of each section, which starts a row. null at the edge.
 */
export function gridNeighbor(groups, id, keyStroke, columns) {
  const ranks = [];
  for (const g of groups || []) for (let i = 0; i < g.length; i += columns) ranks.push(g.slice(i, i + columns));
  const flat = ranks.flat();
  if (!flat.length || !['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown'].includes(keyStroke)) return null;
  const r = ranks.findIndex((x) => x.includes(id));
  if (r < 0) return flat[0];
  if (keyStroke === 'ArrowLeft' || keyStroke === 'ArrowRight') {
    const j = flat.indexOf(id) + (keyStroke === 'ArrowRight' ? 1 : -1);
    return j >= 0 && j < flat.length ? flat[j] : null;
  }
  const target = ranks[r + (keyStroke === 'ArrowDown' ? 1 : -1)];
  if (!target) return null;
  return target[Math.min(ranks[r].indexOf(id), target.length - 1)];
}


export const PREVIEW_MAX = 220;


const CODE = /^\s{0,3}(```|~~~)/;


/**
 * The preview of a text block on its thumbnail: its Markdown title (null without) and the
 * start of its text, without markup.
 */
export function textPreview(b) {
  const l = lines(b || {});
  const title = HEADING.test(l[0] || '') ? headerTitle(b) || null : null;
  const body = (title ? l.slice(1) : l).filter((x) => !CODE.test(x) && !/^\s*\|?\s*:?-{2,}/.test(x));
  let t = body.join(' ')
    .replace(/!?\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/[*`]/g, '')
    .replace(/\|/g, ' ')
    .replace(/(^|\s)(#{1,6}|>|[-+]|\d+\.)\s/g, '$1')
    .replace(/\s+/g, ' ')
    .trim();
  if (t.length > PREVIEW_MAX) t = `${t.slice(0, PREVIEW_MAX).trimEnd()}…`;
  return { titre: title, extrait: t };
}


/** The action of the grid footer on phones: switch to cards, on what remains to see. */
export function decideRestLabel(n) {
  if (!n) return tp('trv.grid_review_cards');
  return n === 1 ? tp('trv.grid_decide_one') : tp('trv.grid_decide_many', { n });
}
