// @ts-check
/*
 * Odea v2 — all-documents-pure.js: the Documents view of all threads. Labels, chips and
 * filters, grouping, signs, selection and keyboard. Neither DOM nor network: testable by
 * node alone (tests/front/documents-tous.test.mjs).
 *
 * Five exclusive chips, each with its count (`counts` of GET /api/v3/ui/documents?view=);
 * within a chip, a search, a period, the filters of the shared bar (content type, project,
 * author, thread: filter-bar-pure.js) and a grouping (by thread, by date, by author), computed
 * here on the whole list of the chip. The server already sorts by activity.
 */

import { tn, tp } from './i18n-pure.js';
import { parisDayKey, formatDayMonth, formatHourMinute, formatWeekday } from './formats-pure.js';
import { applyFilters, hasFilters, holdsWords, pruneFilters } from './filter-bar-pure.js';
import { readKind, whatsNewLabel, documentSign, attachedThreadsBadge, attachedThreadsCount, attachedThreadsList } from './documents-pure.js';

/** An integer written by the user (a count): null when absent or not an integer. */
function integer(n) {
  if (typeof n === 'string' && /^\d+$/.test(n)) n = Number(n);
  return Number.isInteger(n) && n > 0 ? n : null;
}


export { whatsNewLabel };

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

export const HEADING = 'Documents';
export const LOADING_LABEL = 'Chargement…';
export const ERROR_LABEL = 'La liste n’a pas pu être lue.';
export const FILE_AWAY_LABEL = 'Ranger';
export const HELP_FILE_AWAY = 'Ranger : hors de ta liste, l’auteur saura « rangé sans ouvrir » (« lu » si tu l’as ouvert)';
export const NO_AUTHOR = 'Auteur inconnu';
export const UNDO_MS = 6000;
// Beyond this, the list is read in pages of LIMITE (the server's ceiling).
export const LIMIT = 200;

const VIEW_KEYS = new Set(VIEWS.map((v) => v.cle));
const PERIOD_KEYS = new Set(PERIODS.map((p) => p.cle));
const GROUP_KEYS = new Set(GROUPS.map((g) => g.cle));

/** The unified document filter pills shown directly above the list. */
export const DOC_FILTERS = [
  { cle: 'to_decide', key: 'docs.flt_to_decide' },
  { cle: 'to_read', key: 'docs.flt_to_read' },
  { cle: 'files', key: 'docs.flt_files' },
  { cle: 'agent_notes', key: 'docs.flt_agent_notes' },
  { cle: 'drafts', key: 'docs.flt_drafts' },
  { cle: 'archived', key: 'docs.flt_archived' },
];

/** Content-type sub-filter options for the Documents view. */
export const CONTENT_TYPES = [
  { cle: '', key: 'docs.ct_all' },
  { cle: 'images', key: 'docs.ct_images' },
  { cle: 'text', key: 'docs.ct_text' },
  { cle: 'files', key: 'docs.ct_files' },
];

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

/**
 * Returns true if a document list item matches the selected content-type sub-filter.
 */
export function matchesContentType(item, contentType) {
  if (!contentType) return true;
  if (!item) return false;
  const previewIds = docPreviewAttachmentIds(item);
  const hasImages = item.has_images === true || previewIds.length > 0 || Number(item.images_count) > 0;
  const hasFiles = item.has_files === true || item.kind === 'file' || Number(item.files_count) > 0 || hasImages;
  const hasText = item.has_text === true || docExcerpt(item).length > 0 || (isReading(item.nature) && !hasImages);
  if (contentType === 'images') return hasImages;
  if (contentType === 'text') return hasText;
  if (contentType === 'files') return hasFiles;
  return true;
}

export function isDraftDocument(item) {
  if (!item || !(item.deck_state === 'draft' || item.doc_state === 'draft' || item.state === 'draft')) return false;
  // a deck back in draft for a later round was delivered before: it stays listed (#130)
  return !(Number(item.round) > 1);
}

export function isAgentNote(item) {
  return !!(item && item.audience === 'agents');
}

export function docRound(item) {
  return Number.isInteger(item && item.round) && item.round > 1 ? item.round : null;
}

/**
 * Progress of a `to_decide` document: `{ decided, total, pct }` or null when not applicable.
 */
export function docProgress(item) {
  if (!item || isReading(item.nature)) return null;
  const total = Number.isInteger(item.total_blocks) ? item.total_blocks
    : (Number.isInteger(item.blocks) ? item.blocks : 0);
  if (!(total > 0)) return null;
  let decided = null;
  if (Number.isInteger(item.decided_blocks)) decided = item.decided_blocks;
  else if (Number.isInteger(item.decided)) decided = item.decided;
  else if (Number.isInteger(item.to_review)) decided = Math.max(0, total - item.to_review);
  if (decided === null) return null;
  const clamped = Math.min(total, Math.max(0, decided));
  return { decided: clamped, total, pct: Math.round((clamped / total) * 100) };
}

/**
 * Filters a list of document items by the selected Lot 3 filter pill.
 * Excludes `draft` documents and `agents`-audience notes by default unless their filter is selected.
 */
export function filterByDocPill(items, pillKey) {
  const list = items || [];
  if (!pillKey) {
    return list.filter((i) => !isDraftDocument(i) && !isAgentNote(i) && !(i && i.archived_at));
  }
  switch (pillKey) {
    case 'to_decide':
      return list.filter((i) => !isDraftDocument(i) && !isAgentNote(i) && !(i && i.archived_at) && !isReading(i && i.nature));
    case 'to_read':
      return list.filter((i) => !isDraftDocument(i) && !isAgentNote(i) && !(i && i.archived_at) && isReading(i && i.nature));
    case 'files':
      return list.filter((i) => !isDraftDocument(i) && !(i && i.archived_at)
        && !!(i && (i.has_files || i.kind === 'file' || Number(i.files_count) > 0)));
    case 'agent_notes':
      return list.filter((i) => isAgentNote(i) && !(i && i.archived_at));
    case 'drafts':
      return list.filter((i) => isDraftDocument(i) && !(i && i.archived_at));
    case 'archived':
      return list.filter((i) => !!(i && i.archived_at));
    default:
      return list.filter((i) => !isDraftDocument(i) && !isAgentNote(i));
  }
}

/** The "modified" sign: the label of news is not empty. */
export function modified(n) { return whatsNewLabel(n) !== ''; }

/** `decide` or, failing that, `read`. */
export function isReading(natureKind) { return natureKind !== 'decide'; }


// -- the state of the view
// --------------------------------------------------------------------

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

/** Is anything narrowing the chip? (grouping does not) */
export function activeFilter(e) {
  const x = viewState(e);
  return !!(x.periode || x.query.trim() || hasFilters(x.filters));
}

/** Nothing narrows any more; chip and grouping kept. */
export function unfiltered(e) {
  return { ...viewState(e), periode: '', query: '', filters: {} };
}

/** The kinds of content of a document: images, text, files (several at once). */
export function contentKinds(item) {
  return CONTENT_TYPES.map((c) => c.cle).filter((k) => k && matchesContentType(item, k));
}

/** What the filter bar filters on, for a list of documents. */
export function documentDims(items) {
  const subjects = new Map((items || []).map((i) => [integer(i && i.thread_id), (i && i.thread_subject) || '']));
  return [
    { key: 'kind', label: tp('docs.ct_aria'), inline: true, of: contentKinds, name: (k) => tp(`docs.ct_${k}`) },
    { key: 'project', label: tp('usage.repo'), of: (i) => (i && i.context_projects) || [], name: String },
    { key: 'author', label: tp('dt.flt_author'), of: authorOf, name: String },
    { key: 'thread', label: tp('dt.flt_thread'), of: (i) => integer(i && i.thread_id),
      name: (id) => `#${id} ${subjects.get(id) || ''}`.trim() },
  ];
}

/**
 * Drops the choices no document carries any more (another chip, or the Work / Personal
 * filter).
 */
export function pruneDocumentFilters(e, items) {
  const x = viewState(e);
  return { ...x, filters: pruneFilters(items, documentDims(items), x.filters) };
}

/** GET /api/v3/ui/documents of a chip, page by page (`after`). */
export function viewPath(view, page) {
  const q = new URLSearchParams();
  q.set('view', API_VIEWS[VIEW_KEYS.has(view) ? view : DEFAULT_VIEW]);
  const p = page || {};
  q.set('limit', String(p.limit || LIMIT));
  if (p.after) q.set('after', String(p.after));
  return `/api/v3/ui/documents?${q}`;
}

/**
 * The badge of the Documents tab: the new ones for the human (neither notes nor modified:
 * `comptes.nouveaux` of the server).
 */
export const BADGE_PATH = '/api/v3/ui/documents?view=for_me&limit=1';
export function badge(page) {
  const n = page && page.counts && page.counts.new;
  return Number.isInteger(n) && n > 0 ? n : 0;
}


/** The screen already in place: /fils/<thread_id>/doc/t<id>. */
export function documentPath(item) {
  const thread = integer(item && item.thread_id);
  const id = integer(item && item.id);
  if (!thread || !id) return null;
  return `/threads/${thread}/doc/t${id}`;
}

function parseIso(iso) {
  if (!iso) return null;
  const d = new Date(String(iso).replace(/(\.\d{3})\d+/, '$1'));
  return isNaN(d.getTime()) ? null : d;
}

function ref(now) {
  return now instanceof Date && !isNaN(now.getTime()) ? now : new Date();
}

/** "09:04" the same day, otherwise "09/10 18:30", Paris time. */
export function whenAt(iso, now = new Date()) {
  const d = parseIso(iso);
  if (!d) return '—';
  return parisDayKey(d) === parisDayKey(ref(now)) ? formatHourMinute(d) : `${formatDayMonth(d)} ${formatHourMinute(d)}`;
}

/** The Paris day of an instant, "2026-10-30"; '' without a date. */
export function day(iso) {
  const d = parseIso(iso);
  return d ? parisDayKey(d) : '';
}

/** The divider of a day: "Aujourd’hui", "Hier", otherwise "jeudi 28/10". */
export function dayLabel(key, now = new Date()) {
  if (!key) return tp('dt.no_date');
  const r = ref(now);
  if (key === parisDayKey(r)) return tp('docs.periode_jour');
  if (key === parisDayKey(new Date(r.getTime() - 86400e3))) return tp('dt.yesterday');
  const d = new Date(`${key}T12:00:00Z`);
  const t = formatWeekday(d);
  return t.charAt(0).toUpperCase() + t.slice(1);
}

/**
 * Does the activity fall within the period? `jour`: the Paris day; `7j`, `30j`: the last 24
 * h × N. Without a date: only "all".
 */
export function inPeriod(iso, period, now = new Date()) {
  if (!period) return true;
  const d = parseIso(iso);
  if (!d) return false;
  const r = ref(now);
  if (period === 'jour') return parisDayKey(d) === parisDayKey(r);
  const n = period === '7j' ? 7 : period === '30j' ? 30 : null;
  return n === null ? true : r.getTime() - d.getTime() <= n * 86400e3;
}

// -- a line
// ------------------------------------------------------------------------------------



/**
 * The sign of an item in the human's list (`state`): archived; filed (read, unopened,
 * decided, automatically); to decide (the count of what remains); a note; otherwise new,
 * opened, modified. An older server, without `state`: the old sign. `{libelle, classe,
 * aide}`.
 */

import { authorOf } from './all-documents-groups-pure.js';

export {
  lineSign, fileable, authorOf, line, lineMeta, lineHelp, filterBy, titleSeriesKey, regroupCopiedVersions, threadStateLabel, groupUp, fileAllLabel, batchActions, actionTargets, batchPath, actionRequests, doneItemLabel, cancellation, archiveQuestion, checkedLabel, nextAfter, range, moveItem, shortcut, SWIPE_PX, swiped, lineSignature, emptyLabel, nextCursor, viewCount,
} from './all-documents-groups-pure.js';