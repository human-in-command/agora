// @ts-check
/*
 * Odea v2 — all-documents-basics-pure.js: what a document of the all-threads view
 * is — the vocabulary of its chips and periods, the row basics (kinds, excerpt,
 * modification) and the state of the view. The view module and its line rendering
 * both read it; it reads nothing of theirs. Pure: no DOM, no network.
 */

import { whatsNewLabel } from './documents-pure.js';
/** The five chips, exclusive, in order (`vue=`). */
export const VIEWS = [
  { cle: 'pour_moi', libelle: 'Pour moi' },
  { cle: 'a_trancher', libelle: 'À trancher' },
  { cle: 'notes', libelle: 'Notes des agents' },
  { cle: 'ranges', libelle: 'Rangés' },
  { cle: 'archives', libelle: 'Archivés' },
];
export const DEFAULT_VIEW = 'pour_moi';
// The chip keys are local to the screen (labels, memory of the last chip); the API has its
// own names for the views and their counts.
export const API_VIEWS = { pour_moi: 'for_me', a_trancher: 'to_decide', notes: 'notes', ranges: 'filed', archives: 'archived' };
/** The periods; empty: any date. */
export const PERIODS = [
  { cle: '', libelle: 'Toute date' },
  { cle: 'jour', libelle: 'Aujourd’hui' },
  { cle: '7j', libelle: '7 jours' },
  { cle: '30j', libelle: '30 jours' },
];
export const GROUPS = [
  { cle: 'fil', libelle: 'Par fil' },
  { cle: 'date', libelle: 'Par date' },
  { cle: 'auteur', libelle: 'Par auteur' },
];

export const VIEW_KEYS = new Set(VIEWS.map((v) => v.cle));
const PERIOD_KEYS = new Set(PERIODS.map((p) => p.cle));
const GROUP_KEYS = new Set(GROUPS.map((g) => g.cle));

/**
 * Extracts normalized preview image attachment IDs from a document list item.
 * Supports `preview_attachment_ids` (array) or `preview_attachment_id` (single ID).
 */
export function docPreviewAttachmentIds(item) {
  if (!item) return [];
  if (Array.isArray(item.preview_attachment_ids) && item.preview_attachment_ids.length) {
    return item.preview_attachment_ids.map((id) => Number(id)).filter((id) => Number.isInteger(id) && id > 0);
  }
  const single = Number(item.preview_attachment_id);
  if (Number.isInteger(single) && single > 0) return [single];
  return [];
}
/**
 * Extracts a clean plain-text excerpt from a document list item if available.
 */
export function docExcerpt(item) {
  const raw = item && typeof item.excerpt === 'string' ? item.excerpt : '';
  return raw.replace(/\s+/g, ' ').trim();
}
export function isDraftDocument(item) {
  if (!item || !(item.deck_state === 'draft' || item.doc_state === 'draft' || item.state === 'draft')) return false;
  // a deck back in draft for a later round was delivered before: it stays listed (#130)
  return !(Number(item.round) > 1);
}
export function isAgentNote(item) {
  return !!(item && item.audience === 'agents');
}
/** The "modified" sign: the label of news is not empty. */
export function modified(n) { return whatsNewLabel(n) !== ''; }
/** `decide` or, failing that, `read`. */
export function isReading(natureKind) { return natureKind !== 'decide'; }
/**
 * The chip, what narrows it (period, search, filters of the bar) and the grouping, never
 * anything else: an unknown key takes back its default value.
 */
export function viewState(e) {
  const x = e || {};
  return {
    vue: VIEW_KEYS.has(x.vue) ? x.vue : DEFAULT_VIEW,
    periode: PERIOD_KEYS.has(x.periode) ? x.periode : '',
    query: typeof x.query === 'string' ? x.query : '',
    filters: x.filters && typeof x.filters === 'object' ? x.filters : {},
    groupe: GROUP_KEYS.has(x.groupe) ? x.groupe : 'fil',
  };
}
