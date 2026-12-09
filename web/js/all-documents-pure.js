/*
 * Agora v2 — all-documents-pure.js: the Documents view of all threads. Labels, chips and
 * filters, grouping, signs, selection and keyboard. Neither DOM nor network: testable by
 * node alone (tests/front/documents-tous.test.mjs).
 *
 * The user asked for much more order, more filters, review decks included, dates, sorting by
 * author: five exclusive chips, each with its count (`comptes` of GET
 * /api/v3/ui/documents?vue=); within a chip, filters (content type, author, thread, period) and a
 * grouping (by thread, by date, by author), computed here on the whole list of the chip. The
 * server already sorts by activity. The label of news is that of documents-pure.js, shared
 * with the thread card and "For You".
 */

import { tn, tp } from './i18n-pure.js';
import { parisDayKey, formatDayMonth, formatHourMinute, formatWeekday } from './formats-pure.js';
import { readKind, whatsNewLabel, documentSign, attachedThreadsBadge, attachedThreadsCount, attachedThreadsList } from './documents-pure.js';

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

/**
 * The filters of a chip: period; author and thread are chosen from the list received.
 * Empty value: all.
 */
export const PERIODS = [
  { cle: '', libelle: 'Toute date' },
  { cle: 'jour', libelle: 'Aujourd’hui' },
  { cle: '7j', libelle: '7 derniers jours' },
  { cle: '30j', libelle: '30 derniers jours' },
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
export const ALL_AUTHORS = 'Tous les auteurs';
export const ALL_THREADS = 'Tous les fils';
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

/**
 * To decide, or more than one block (`blocks`): a review deck; otherwise a document. A server
 * without `blocks`: the nature alone.
 */
function itemKind(item) {
  const natureKind = isReading(item && item.nature) ? 'read' : 'decide';
  return readKind({ nature: natureKind, block_count: item && item.blocks });
}

/**
 * The sign from before: without `toReview`, the old one; `seen` (the item) carries `seen_at`
 * and `news`, hence "lu".
 */
function itemSign(natureKind, toReview, seen, kind) {
  const n = isReading(natureKind) ? 'read' : 'decide';
  return documentSign(n, toReview, seen, kind || readKind({ nature: n }));
}

// -- the state of the view
// --------------------------------------------------------------------

/**
 * The chip, filters and grouping, never anything else: an unknown key takes back its default
 * value. `fil`: a thread number or ''.
 */
export function viewState(e) {
  const x = e || {};
  const thread = integer(x.fil);
  return {
    vue: VIEW_KEYS.has(x.vue) ? x.vue : DEFAULT_VIEW,
    periode: PERIOD_KEYS.has(x.periode) ? x.periode : '',
    auteur: typeof x.auteur === 'string' ? x.auteur : '',
    fil: thread ? String(thread) : '',
    groupe: GROUP_KEYS.has(x.groupe) ? x.groupe : 'fil',
  };
}

/**
 * Switching chips: filters stay, except author and thread (those of another chip may not be
 * there).
 */
export function chooseView(e, view) {
  const x = viewState(e);
  if (!VIEW_KEYS.has(view) || view === x.vue) return x;
  return { ...x, vue: view, auteur: '', fil: '' };
}

/** Is a filter set? (grouping is not one) */
export function activeFilter(e) {
  const x = viewState(e);
  return !!(x.periode || x.auteur || x.fil);
}

/** Filters reset, chip and grouping kept. */
export function unfiltered(e) {
  const x = viewState(e);
  return { ...x, periode: '', auteur: '', fil: '' };
}

/**
 * Drops author/thread filters whose selected value is absent from `items` (e.g. after the
 * Work / Personal context filter hides every document of that author or thread).
 */
export function pruneDocumentFilters(e, items) {
  const x = viewState(e);
  const keepAuthor = !x.auteur || authorOptions(items).some((o) => o.cle === x.auteur);
  const keepThread = !x.fil || threadOptions(items).some((o) => o.cle === x.fil);
  if (keepAuthor && keepThread) return x;
  return { ...x, auteur: keepAuthor ? x.auteur : '', fil: keepThread ? x.fil : '' };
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

/** "12" under the chip; nothing if the server does not count. */
export function viewCount(accounts, view) {
  const n = accounts && accounts[API_VIEWS[view]];
  return Number.isInteger(n) ? String(n) : '';
}

function integer(n) {
  if (typeof n === 'string' && /^\d+$/.test(n)) n = Number(n);
  return Number.isInteger(n) && n > 0 ? n : null;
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
  return isNaN(d) ? null : d;
}

function ref(now) {
  return now instanceof Date && !isNaN(now) ? now : new Date();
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

const HOW = {
  read: ['docs.state_lu', 'lu'],
  unopened: ['docs.filed_unread', 'range'],
  decided: ['docs.sign_tranche', 'tranche'],
  automatic: ['docs.filed_auto', 'range'],
};

/**
 * The sign of an item in the human's list (`state`): archived; filed (read, unopened,
 * decided, automatically); to decide (the count of what remains); a note; otherwise new,
 * opened, modified. An older server, without `state`: the old sign. `{libelle, classe,
 * aide}`.
 */
export function lineSign(item, kind) {
  const g = kind || itemKind(item);
  const name = tp(g === 'assemblage' ? 'docs.kind_assemblage' : 'docs.kind_document');
  const before = itemSign(item && item.nature, item && item.to_review, item, g);
  const state = item && item.state;
  if (item && item.archived_at) return { libelle: tp('core.palier_archive'), classe: 'archive', aide: tp('dt.tip_archived', { nom: name }) };
  if (!state) return before;
  if (state === 'filed') {
    if (item.resuming) return { libelle: tp('dt.with_agents_low'), classe: 'reprise', aide: tp('dt.tip_rework', { nom: name }) };
    const [k, cssClass] = HOW[item.comment] || ['docs.state_range', 'range'];
    const label = tp(k);
    return { libelle: label, classe: cssClass, aide: tp('dt.tip_filed', { nom: name, libelle: label }) };
  }
  if (!isReading(item.nature)) return before;
  if (item.audience === 'agents') return { libelle: tp('docs.state_note'), classe: 'note', aide: tp('dt.tip_note', { nom: name }) };
  if (state === 'new') return { libelle: tp('docs.state_nouveau'), classe: 'neuf', aide: tp('dt.tip_new', { nom: name }) };
  if (state === 'modified') return { libelle: tp('docs.state_modifie'), classe: 'modifie', aide: tp('dt.tip_mod', { nom: name }) };
  return { libelle: tp('docs.state_ouvert'), classe: 'ouvert', aide: tp('dt.tip_open', { nom: name }) };
}

/** What the human can file: not already filed, not archived. */
export function fileable(item) {
  return !!item && !item.archived_at && item.state !== 'filed';
}

/** The author as read: the agent; the role of its session goes in the tooltip. */
export function authorOf(item) {
  return (item && typeof item.author === 'string' && item.author.trim()) || '';
}

/** An item of GET /api/v3/ui/documents, grouped into what the line shows. */
export function line(item, now) {
  const n = (item && item.news) || {};
  // The gap since the visit: for a modified document. Never opened, everything in it counts
  // as new ("1 bloc ajouté"): the "new" sign is enough.
  const state = item && item.state;
  const whatsNew = !state || state === 'modified' ? whatsNewLabel(n) : '';
  const kind = itemKind(item);
  const sg = lineSign(item, kind);
  const roleName = (item && typeof item.author_role === 'string' && item.author_role.trim()) || '';
  return {
    id: integer(item && item.id),
    filId: integer(item && item.thread_id),
    titre: (item && item.title) || '',
    genre: kind,
    fil: (item && item.thread_subject) || '',
    auteur: authorOf(item),
    role: roleName,
    signe: sg.libelle,
    classe: sg.classe,
    aide: sg.aide,
    lecture: isReading(item && item.nature),
    // The dot and bold: never opened, for the human (not a note).
    nouveau: !!item && item.state === 'new' && item.audience !== 'agents' && !item.archived_at,
    modifie: modified(n),
    nouveautes: whatsNew,
    quand: whenAt(item && item.activity_at, now),
    cree: item && item.created_at ? whenAt(item.created_at, now) : '',
    chemin: documentPath(item),
    rangeable: fileable(item),
    versionMax: Number.isInteger(item && item.version_max) && item.version_max > 1 ? item.version_max : null,
    enReprise: !!(item && item.resuming),
    round: docRound(item),
    draft: isDraftDocument(item),
    progress: docProgress(item),
    previewIds: docPreviewAttachmentIds(item),
    excerpt: docExcerpt(item),
    attachedBadge: attachedThreadsBadge(item),
    attachedCount: attachedThreadsCount(item),
    attachedThreads: attachedThreadsList(item),
  };
}

/**
 * The meta of a line of the view: author, thread (except when grouped by thread: it is on
 * the group line), activity date.
 */
export function lineMeta(l, group) {
  return [
    group === 'auteur' ? '' : l && l.auteur,
    group === 'fil' ? '' : l && l.fil,
    l && l.quand,
  ].filter(Boolean);
}

/** The tooltip: title, sign, author and role, dates. */
export function lineHelp(l) {
  const who = l.auteur ? tp('dt.by_author', { a: l.auteur }) + (l.role ? ` (${l.role})` : '') : '';
  const dates = [l.cree ? tp('dt.posted_at', { d: l.cree }) : '', l.quand && l.quand !== '—' ? tp('dt.active_at', { d: l.quand }) : ''].filter(Boolean).join(', ');
  return [`${l.titre} — ${l.aide}`, who, dates].filter(Boolean).join(' · ');
}

// -- filtering and grouping
// --------------------------------------------------------------------

/** The items that pass the filters (content type, author, thread, period, and default draft/note exclusion). */
export function filterBy(items, e, now = new Date()) {
  const x = viewState(e);
  const pill = e && typeof e.docFilter === 'string' ? e.docFilter : '';
  const contentType = e && typeof e.contentType === 'string' ? e.contentType : '';
  return (items || []).filter((i) => {
    if (pill) {
      if (pill === 'to_decide' && (isDraftDocument(i) || isAgentNote(i) || isReading(i && i.nature))) return false;
      if (pill === 'to_read' && (isDraftDocument(i) || isAgentNote(i) || !isReading(i && i.nature))) return false;
      if (pill === 'files' && (isDraftDocument(i) || !matchesContentType(i, 'files'))) return false;
      if (pill === 'agent_notes' && !isAgentNote(i)) return false;
      if (pill === 'drafts' && !isDraftDocument(i)) return false;
      if (pill === 'archived' && !(i && i.archived_at)) return false;
    } else {
      if (isDraftDocument(i)) return false;
      if (x.vue !== 'notes' && isAgentNote(i)) return false;
    }
    if (contentType && !matchesContentType(i, contentType)) return false;
    if (x.auteur && (authorOf(i) || NO_AUTHOR) !== x.auteur) return false;
    if (x.fil && String(integer(i && i.thread_id)) !== x.fil) return false;
    return inPeriod(i && i.activity_at, x.periode, now);
  });
}

// Grouping without losing historical copies ("Mail X, v1" .. "Mail X, v15") under the most
// recent one, with its previous versions unfoldable in one click.
const RE_VERSION_COPY = /^(.*?)(?:\s*[,—–·(-]+\s*|\s+)v(\d+)\)?\s*$/i;

export function titleSeriesKey(title) {
  const m = String(title || '').trim().match(RE_VERSION_COPY);
  if (!m) return null;
  const base = m[1].trim().toLowerCase().replace(/\s+/g, ' ');
  return base.length >= 4 ? base : null;
}

/**
 * Groups, within a list of items (of one group or thread), the numbered copies of the same
 * thread (`thread_id` + same `titleSeriesKey`): returns `[{ principal, precedents }]` in
 * order of first encounter, without losing any older document (they remain accessible under
 * `precedents`).
 */
export function regroupCopiedVersions(items) {
  const out = [];
  const byKey = new Map();
  for (const it of items || []) {
    const base = it ? titleSeriesKey(it.title) : null;
    const key = base && it.thread_id ? `${it.thread_id}|${base}` : null;
    if (!key) {
      out.push({ principal: it, precedents: [] });
      continue;
    }
    let entry = byKey.get(key);
    if (!entry) {
      entry = { principal: it, precedents: [] };
      byKey.set(key, entry);
      out.push(entry);
    } else {
      entry.precedents.push(it);
    }
  }
  return out;
}

/**
 * The choices of the Author filter: the authors of the chip, in alphabetical order, each
 * with its count.
 */
export function authorOptions(items) {
  const n = new Map();
  for (const i of items || []) {
    const a = authorOf(i) || NO_AUTHOR;
    n.set(a, (n.get(a) || 0) + 1);
  }
  return [...n].sort((a, b) => a[0].localeCompare(b[0], 'fr')).map(([key, account]) => ({ cle: key, libelle: key, compte: account }));
}

/** The choices of the Thread filter: the threads of the chip, the most active first. */
export function threadOptions(items) {
  const n = new Map();
  for (const i of items || []) {
    const id = integer(i && i.thread_id);
    if (!id) continue;
    const o = n.get(id) || { cle: String(id), libelle: `#${id} ${(i.thread_subject || '').trim()}`.trim(), compte: 0 };
    o.compte += 1;
    n.set(id, o);
  }
  return [...n.values()];
}

/** The state of a thread on the group line. */
export function threadStateLabel(state) {
  if (state === 'closed') return tp('docs.state_ferme');
  if (state === 'open') return tp('docs.state_ouvert');
  return state ? String(state) : '';
}

/**
 * The groups of the list, in order: by thread (the most recently active first: the server's
 * order), by date (the day of the last activity, most recent first), by author
 * (alphabetical). Each group: `{cle, titre, sous, filId, items}`; items keep the order
 * received (activity).
 */
export function groupUp(items, group = 'fil', now = new Date()) {
  const g = new Map();
  const append = (key, newItem, i) => {
    if (!g.has(key)) g.set(key, { ...newItem(), items: [] });
    g.get(key).items.push(i);
  };
  for (const i of items || []) {
    if (group === 'date') {
      const j = day(i && i.activity_at);
      append(`j${j}`, () => ({ cle: `j${j}`, titre: dayLabel(j, now), sous: '', filId: null, jour: j }), i);
    } else if (group === 'auteur') {
      const a = authorOf(i) || NO_AUTHOR;
      append(`a${a}`, () => ({ cle: `a${a}`, titre: a, sous: '', filId: null }), i);
    } else {
      const id = integer(i && i.thread_id) || 0;
      append(`f${id}`, () => ({
        cle: `f${id}`, titre: (i && i.thread_subject) || tp('dt.untitled_thread'), filId: id || null,
        sous: [id ? `#${id}` : '', threadStateLabel(i && i.thread_state)].filter(Boolean).join(' · '),
      }), i);
    }
  }
  const out = [...g.values()];
  if (group === 'date') out.sort((a, b) => (b.jour || '').localeCompare(a.jour || ''));
  if (group === 'auteur') out.sort((a, b) => a.titre.localeCompare(b.titre, 'fr'));
  return out;
}

/** "Tout ranger (3)": the fileable lines of a group; nothing at 0. */
export function fileAllLabel(n) { return n > 0 ? tp('docs.file_all', { n }) : ''; }

// -- batch actions
// -----------------------------------------------------------------------------

/**
 * The actions of the batch bar, according to the chip and what is checked: `{cle, libelle,
 * danger?}`. File (what is not), Unfile (Filed), Mark new, It is a note / It is for me (not
 * a deck to decide: that one is always for the human), Archive for everyone… (confirmed;
 * Restore in Archived).
 */
export function batchActions(view, chosenList) {
  const xs = (chosenList || []).filter(Boolean);
  if (!xs.length) return [];
  if (view === 'archives') return [{ cle: 'restaurer', libelle: tp('dt.restore_all') }];
  const out = [];
  if (xs.some(fileable)) out.push({ cle: 'ranger', libelle: tp('docs.dismiss') });
  if (xs.some((i) => i.state === 'filed')) out.push({ cle: 'deranger', libelle: tp('dt.put_back') });
  out.push({ cle: 'nouveau', libelle: tp('dt.mark_new') });
  const reclassifiable = xs.filter((i) => isReading(i.nature));
  if (reclassifiable.some((i) => i.audience !== 'agents')) out.push({ cle: 'note', libelle: tp('dt.is_note') });
  if (reclassifiable.some((i) => i.audience === 'agents')) out.push({ cle: 'pour_moi', libelle: tp('dt.is_for_me') });
  out.push({ cle: 'archiver', libelle: tp('dt.archive_all_dots'), danger: true });
  return out;
}

/** The items concerned by an action (the others are left). */
export function actionTargets(key, chosenList) {
  const xs = (chosenList || []).filter(Boolean);
  if (key === 'ranger') return xs.filter(fileable);
  if (key === 'deranger') return xs.filter((i) => i.state === 'filed');
  if (key === 'note') return xs.filter((i) => isReading(i.nature) && i.audience !== 'agents');
  if (key === 'pour_moi') return xs.filter((i) => isReading(i.nature) && i.audience === 'agents');
  if (key === 'archiver') return xs.filter((i) => !i.archived_at);
  if (key === 'restaurer') return xs.filter((i) => i.archived_at);
  return xs;
}

/** The batch route of an action of the human's list; null for any other action. */
export function batchPath(key) {
  const action = { ranger: 'file', deranger: 'unfile', nouveau: 'new' }[key];
  return action ? `/api/v3/ui/documents/${action}` : null;
}

/**
 * The request of an action: a single one for filing, unfiling and "new" (in batch); one per
 * document for the rest (`{methode, chemin, corps}`).
 */
export function actionRequests(key, targets) {
  const ids = (targets || []).map((i) => integer(i && i.id)).filter(Boolean);
  if (!ids.length) return [];
  const batch = batchPath(key);
  if (batch) return [{ chemin: batch, corps: { ids } }];
  return (targets || []).filter((i) => integer(i && i.id) && integer(i && i.thread_id)).map((i) => {
    const base = `/api/v3/ui/threads/${integer(i.thread_id)}/decks/${integer(i.id)}`;
    if (key === 'note' || key === 'pour_moi') {
      return { chemin: `${base}/audience`, corps: { audience: key === 'note' ? 'agents' : 'human' } };
    }
    if (key === 'archiver') return { chemin: `${base}/archive`, corps: undefined };
    if (key === 'restaurer') return { chemin: `${base}/restore`, corps: undefined };
    return null;
  }).filter(Boolean);
}

const n_ = (n, one, several) => `${n} ${n > 1 ? several : one}`;

/** The banner after an action: "6 rangés", "2 remis nouveaux"… */
export function doneItemLabel(key, n) {
  const m = { ranger: 'dt.done_filed', deranger: 'dt.done_unfiled', nouveau: 'dt.done_new',
    note: 'dt.done_note', pour_moi: 'dt.done_for_me', archiver: 'dt.done_archived', restaurer: 'dt.done_restored' };
  return m[key] ? tn(m[key], n) : '';
}

/** The action that cancels, if it exists: filing is undone by deranger. */
export function cancellation(key) { return key === 'ranger' ? 'deranger' : null; }

/** The question before archiving for everyone. */
export function archiveQuestion(n) {
  return tn('dt.archive_confirm', n);
}

export function checkedLabel(n) { return tn('dt.checked', n); }

// -- selection and keyboard
// --------------------------------------------------------------------

/**
 * After filing by keyboard: the line that follows `courant` and remains, else the one that
 * precedes it; null if nothing is left.
 */
export function nextAfter(ids, current, departed) {
  const remainder = (id) => !departed.includes(id);
  const i = ids.indexOf(current);
  if (i >= 0 && remainder(current)) return current;
  if (i < 0) return ids.find(remainder) ?? null;
  return ids.slice(i + 1).find(remainder) ?? ids.slice(0, i).reverse().find(remainder) ?? null;
}

/** Shift+click: the ids between `de` and `a` (inclusive) in the displayed order. */
export function range(ids, de, a) {
  const i = ids.indexOf(de);
  const j = ids.indexOf(a);
  if (i < 0 || j < 0) return j < 0 ? [] : [a];
  const [lo, hi] = i <= j ? [i, j] : [j, i];
  return ids.slice(lo, hi + 1);
}

/** j / k: next or previous line; without a cursor, the first. */
export function moveItem(ids, current, delta) {
  if (!ids.length) return null;
  const i = ids.indexOf(current);
  if (i < 0) return delta < 0 ? ids[ids.length - 1] : ids[0];
  return ids[Math.max(0, Math.min(ids.length - 1, i + delta))];
}

/**
 * The key of a shortcut, or null: nothing when typing in a field, nor with Ctrl, Alt or
 * Meta.
 */
export function shortcut(ev) {
  if (!ev || ev.ctrlKey || ev.metaKey || ev.altKey) return null;
  const t = ev.target && ev.target.tagName;
  if (t === 'INPUT' && ev.target.type !== 'checkbox') return null;
  if (t === 'TEXTAREA' || t === 'SELECT' || (ev.target && ev.target.isContentEditable)) return null;
  return { j: 'bas', k: 'haut', x: 'cocher', e: 'ranger', Enter: 'ouvrir', Escape: 'vider' }[ev.key] || null;
}

/** Swiping on a phone: to the left, decided and flat, files. */
export const SWIPE_PX = 80;
export function swiped(dx, dy) {
  return dx <= -SWIPE_PX && Math.abs(dy) < Math.abs(dx) / 2;
}

/**
 * What a line shows and what makes it redraw (an in-place update only redoes what changed).
 */
export function lineSignature(l, group, checked, cursor) {
  return [l.titre, l.signe, l.classe, l.nouveau, l.nouveautes, l.quand, l.auteur, l.fil, l.rangeable,
    l.attachedCount || 0, group, checked ? 1 : 0, cursor ? 1 : 0].join('\u0001');
}

/** The sentence of an empty list: according to the chip, and whether filters are set. */
export function emptyLabel(view, filter) {
  if (filter) return tp('dt.empty_filters');
  switch (view) {
    case 'pour_moi': return tp('dt.empty_for_me');
    case 'a_trancher': return tp('dt.empty_decide');
    case 'notes': return tp('dt.empty_notes');
    case 'ranges': return tp('dt.empty_filed');
    case 'archives': return tp('dt.empty_archived');
    default: return tp('dt.empty_default');
  }
}

/** The cursor of the next page, or null if the list is over. */
export function nextCursor(page) {
  if (!page || !page.has_more || !page.next_cursor) return null;
  return String(page.next_cursor);
}
