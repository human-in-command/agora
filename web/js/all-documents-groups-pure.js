// @ts-check
/*
 * Odea v2 — all-documents-groups-pure.js: the lines, grouping and labels of the
 * Documents-of-all-threads view: the sign and author of a card, grouping by thread / date /
 * author with copied-version merging, and the batch action labels. Pure: no DOM, no network.
 */

import { tn, tp } from './i18n-pure.js';
import { formatDayMonth, formatHourMinute } from './formats-pure.js';
import { applyFilters, holdsWords } from './filter-bar-pure.js';
import { readKind, documentSign, whatsNewLabel, attachedThreadsBadge, attachedThreadsCount, attachedThreadsList } from './documents-pure.js';

import { API_VIEWS } from './all-documents-pure.js';

import {
  NO_AUTHOR, day, dayLabel, docExcerpt, docPreviewAttachmentIds, docProgress, docRound,
  documentDims, documentPath, inPeriod, isAgentNote, isDraftDocument, isReading, modified,
  viewState, whenAt,
} from './all-documents-pure.js';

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

/**
 * The items that pass what is set (period, search, filters of the bar), drafts left out, and
 * the notes of agents too outside their chip.
 */
export function filterBy(items, e, now = new Date()) {
  const x = viewState(e);
  const shown = (items || []).filter((i) => !isDraftDocument(i)
    && (x.vue === 'notes' || !isAgentNote(i))
    && inPeriod(i && i.activity_at, x.periode, now)
    && holdsWords([i.title, i.thread_subject, i.author, docExcerpt(i)].join(' '), x.query));
  return applyFilters(shown, documentDims(shown), x.filters);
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

/** "Tout ranger (3)": the fileable lines of a group; nothing for one alone, which has its own button. */
export function fileAllLabel(n) { return n > 1 ? tp('docs.file_all', { n }) : ''; }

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

const HOW = {
  read: ['docs.state_lu', 'lu'],
  unopened: ['docs.filed_unread', 'range'],
  decided: ['docs.sign_tranche', 'tranche'],
  automatic: ['docs.filed_auto', 'range'],
};

/** "12" under the chip; nothing if the server does not count. */
export function viewCount(accounts, view) {
  const n = accounts && accounts[API_VIEWS[view]];
  return Number.isInteger(n) ? String(n) : '';
}

function integer(n) {
  if (typeof n === 'string' && /^\d+$/.test(n)) n = Number(n);
  return Number.isInteger(n) && n > 0 ? n : null;
}
