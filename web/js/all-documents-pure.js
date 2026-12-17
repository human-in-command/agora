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

import { hasFilters, pruneFilters } from './filter-bar-pure.js';
import { API_VIEWS, DEFAULT_VIEW, VIEW_KEYS, isAgentNote, isDraftDocument, isReading, viewState } from './all-documents-basics-pure.js';
import { documentDims } from './all-documents-groups-pure.js';


export { whatsNewLabel } from './documents-pure.js';

export const HEADING = 'Documents';
export const LOADING_LABEL = 'Chargement…';
export const ERROR_LABEL = 'La liste n’a pas pu être lue.';
export const FILE_AWAY_LABEL = 'Ranger';
export const HELP_FILE_AWAY = 'Ranger : hors de ta liste, l’auteur saura « rangé sans ouvrir » (« lu » si tu l’as ouvert)';
export const UNDO_MS = 6000;
// Beyond this, the list is read in pages of LIMITE (the server's ceiling).
export const LIMIT = 200;

/** The unified document filter pills shown directly above the list. */
export const DOC_FILTERS = [
  { cle: 'to_decide', key: 'docs.flt_to_decide' },
  { cle: 'to_read', key: 'docs.flt_to_read' },
  { cle: 'files', key: 'docs.flt_files' },
  { cle: 'agent_notes', key: 'docs.flt_agent_notes' },
  { cle: 'drafts', key: 'docs.flt_drafts' },
  { cle: 'archived', key: 'docs.flt_archived' },
];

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


// -- the state of the view
// --------------------------------------------------------------------

/** Is anything narrowing the chip? (grouping does not) */
export function activeFilter(e) {
  const x = viewState(e);
  return !!(x.periode || x.query.trim() || hasFilters(x.filters));
}

/** Nothing narrows any more; chip and grouping kept. */
export function unfiltered(e) {
  return { ...viewState(e), periode: '', query: '', filters: {} };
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


// -- a line
// ------------------------------------------------------------------------------------



/**
 * The sign of an item in the human's list (`state`): archived; filed (read, unopened,
 * decided, automatically); to decide (the count of what remains); a note; otherwise new,
 * opened, modified. An older server, without `state`: the old sign. `{libelle, classe,
 * aide}`.
 */

export {
  NO_AUTHOR, CONTENT_TYPES, matchesContentType, docRound, docProgress, contentKinds, documentDims, documentPath, whenAt, day, dayLabel, inPeriod, lineSign, fileable, authorOf, line, lineMeta, lineHelp, filterBy, titleSeriesKey, regroupCopiedVersions, threadStateLabel, groupUp, fileAllLabel, batchActions, actionTargets, batchPath, actionRequests, doneItemLabel, cancellation, archiveQuestion, checkedLabel, nextAfter, range, moveItem, shortcut, SWIPE_PX, swiped, lineSignature, emptyLabel, nextCursor, viewCount,
} from './all-documents-groups-pure.js';

export {
  VIEWS, DEFAULT_VIEW, API_VIEWS, PERIODS, GROUPS, docPreviewAttachmentIds, docExcerpt, isDraftDocument, isAgentNote, isReading, modified, viewState,
} from './all-documents-basics-pure.js';
