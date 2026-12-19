/*
 * Odea v2 — the user's interface, documents.js:
 * The documents rail card of an open thread, visit/filing/pin state tracking, full-screen
 * thread docs loader (`loadViewDocsThread`), system-line document/deck openers, and preserved
 * re-exports from `documents-remarks.js`.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, api, h, timeDateWhen, when } from './core.js';
import { tp } from './i18n-pure.js';
import { threadId } from './state.js';
import {
  attachmentsLabel, cardSignature, classifyCard, countersPath, dateRange as filedDate,
  depositDocument, documentsCard, fileAwayHelp, filedWord, filingFeedback, isNew, isNote,
  jumpLabel, lineAccount, lineHelp, lineNature, lineState, linkOldOnes, listFromDeck,
  listPath, merge, newOnesLabel, openingRef, othersLabel, pinPath, remarkSummaries, sign,
  signClass, stateWord, whatsNewLabel, wordsOf,
} from './documents-pure.js';
import { icon, pinIcon } from './attachments.js';
import { recordImages } from './viewer.js';
import { lineDocument } from './decks-pure.js';
import { authorName, refreshPillsDocuments } from './messages.js';

export {
  composeRemark,
  downloadMarkdown,
  loadRemarks,
  refreshRemarks,
  setAffordanceScroll,
  suppression,
} from './documents-remarks.js';

const openDocumentsScreen = (tid, ref) => import('./documents-screen.js').then((m) => m.openDocumentsScreen(tid, ref));

// -- review decks & thread rail loading ---------------------------------------------------

/** The decks of the thread; null if the read fails (the last known list stays). */
export function readWorksRail(tid, opts) {
  return api('GET', `/api/v3/threads/${tid}/decks?limit=200`, undefined, opts).then((r) => (r && r.items) || [], () => null);
}

/** Loads the documents and attachments of the thread and places the rail card. */
export async function loadDocuments(rail, t) {
  let docList;
  try {
    docList = await api('GET', `/api/v3/threads/${t.id}/documents?limit=200&order=recent`);
  } catch (e) {
    return;
  }
  const [attachments, decks] = await Promise.all([
    api('GET', `/api/v3/threads/${t.id}/attachments?limit=200&order=recent`).catch(() => null),
    readWorksRail(t.id),
  ]);
  if (threadId !== t.id || !docList.items) return;
  setDocuments(rail, t.id, docList, attachments, decks);
}

function documentLine(tid, l, summary, group = 'pour', file = null, togglePin = null) {
  const decide = lineNature(l) === 'decide';
  const pinValue = group === 'epingle' || !!l.pinned_at;
  const isFiled = !!(lineState(l) && lineState(l).state === 'filed');
  const fresh = isNew(l) ? '' : whatsNewLabel(l.news);
  const newItem = (group === 'pour' || (group === 'epingle' && !isNote(l) && !isFiled)) && isNew(l);
  const count = summary ? summary.total : 0;
  const name = wordsOf(l).nom;
  const doc = name === 'document';
  const whenAt = filedDate(l);
  const rawHead = group === 'note' ? tp('docs.state_note')
    : group === 'range' ? `${filedWord(l)}${whenAt ? ` · ${when(whenAt)}` : ''}`
      : group === 'epingle' ? (isFiled ? filedWord(l) : isNote(l) ? tp('docs.state_note') : stateWord(l))
        : stateWord(l);
  const head = (fresh && rawHead === tp('docs.state_modifie')) ? '' : rawHead;
  const account = [head, group !== 'range' && (decide || count) ? lineAccount(l, count) : null,
    authorName(l.auteur)].filter(Boolean).join(' · ');
  const timestamp = group === 'range' ? null
    : ((group === 'pour' || group === 'epingle') ? timeDateWhen(l.created_at) : when(l.created_at));
  const base = lineHelp(l);
  const modifiedPillInTitle = group !== 'range' && group !== 'epingle' && !!fresh;
  const modifiedTagInMeta = group === 'epingle' && !!fresh;
  const line = h('button', { class: `doc-l doc-${l.genre}${doc ? ' lire' : ''}${newItem ? ' neuf' : ''}${group === 'range' ? ' row-line' : ''}${pinValue ? ' epinglee' : ''}`,
    type: 'button', title: fresh ? `${base} — ${fresh}` : base,
    onclick: () => openDocumentsScreen(tid, l.cle) },
  (group === 'pour' || (group === 'epingle' && newItem)) ? h('span', { class: 'doc-l-pt', 'aria-label': newItem ? tp('docs.state_nouveau') : null }) : null,
  h('span', { class: 'doc-l-ic', 'aria-hidden': 'true' },
    icon(doc ? 'texte' : 'blocs', '15')),
  h('span', { class: 'doc-l-n' },
    h('span', { class: 'doc-l-t' }, h('b', { text: l.titre }),
      (group === 'pour' || group === 'epingle') && decide ? h('span', { class: `doc-sign ${signClass(l)}`, text: sign(l) }) : null,
      modifiedPillInTitle ? h('span', { class: 'doc-sign modifie', text: tp('docs.state_modifie'), title: fresh }) : null),
    h('span', { class: 'doc-l-m' },
      modifiedTagInMeta ? h('span', { class: 'doc-l-mod', text: tp('docs.state_modifie'), title: fresh }) : null,
      h('span', { class: 'doc-l-m-txt', text: account }),
      timestamp ? h('span', { class: 'doc-l-m-dt', text: timestamp }) : null)));
  const actions = [];
  if (togglePin && !l.archived_at) {
    const pin = h('button', { class: `doc-l-pin${pinValue ? ' on' : ''}`, type: 'button',
      'aria-pressed': String(pinValue),
      title: pinValue ? tp('docs.pin_on_tip') : tp('docs.pin_off_tip'),
      'aria-label': tp(pinValue ? 'docs.unpin_aria' : 'docs.pin_aria', { titre: l.titre }) },
    pinIcon(pinValue, 13));
    pin.addEventListener('click', (ev) => { ev.stopPropagation(); togglePin(l); });
    actions.push(pin);
  }
  if (group === 'pour' && file && l.genre === 'travail') {
    const checked = h('button', { class: 'doc-l-ok', type: 'button', title: fileAwayHelp(l),
      'aria-label': tp(decide ? 'docs.file_no_reply_aria' : 'docs.file_aria', { titre: l.titre }), text: '✓' });
    checked.addEventListener('click', (ev) => { ev.stopPropagation(); file([l]); });
    actions.push(checked);
  }
  if (!actions.length) return line;
  return h('div', { class: `doc-l-r${group === 'epingle' ? ' pin-r' : ''}` }, line, ...actions);
}

// -- news since the visit & human actions -------------------------------------------------

const FRESH_NEW_MS = 4000;
const READ_WAITING_MS = 1500;
let newOne = { tid: null, map: new Map(), le: 0, seq: 0, fait: false };
const actionsList = new Map();

function visitKey(tid, id) { return `${tid}:${id}`; }

const aView = (t, before) => ({ ...before, news: null, seen_at: new Date(t).toISOString(),
  state: before && before.state === 'filed' ? 'filed' : 'open' });

function entryOf(it) {
  return { news: whatsNewLabel(it.news) ? it.news : null, seen_at: it.seen_at || null,
    state: it.state || null, comment: it.comment || null, filed_at: it.filed_at || null, audience: it.audience || null,
    pinned_at: it.pinned_at || null, pinned_by: it.pinned_by || null };
}

async function readCounters(tid, gone) {
  const map = new Map();
  let after = '';
  for (let page = 0; page < 4; page++) {
    const r = await api('GET', countersPath(tid, after));
    for (const it of (r && r.items) || []) {
      if (!it || it.thread_id !== tid) continue;
      const g = actionsList.get(visitKey(tid, it.id));
      if (g && g.t >= gone) { map.set(it.id, g.poser(entryOf(it))); continue; }
      if (g) actionsList.delete(visitKey(tid, it.id));
      map.set(it.id, entryOf(it));
    }
    if (!r || !r.has_more || !r.next_cursor) break;
    after = r.next_cursor;
  }
  return map;
}

function requestWhatsNew(rail, tid) {
  if (newOne.tid === tid && Date.now() - newOne.le < FRESH_NEW_MS) return;
  const seq = ++newOne.seq;
  const gone = Date.now();
  if (newOne.tid !== tid) {
    newOne.map = new Map();
    newOne.fait = false;
    setTimeout(() => {
      if (newOne.tid !== tid || newOne.fait || !rail.isConnected) return;
      newOne.fait = true;
      setDocuments(rail, tid, rail.__docs, rail.__pieces, rail.__travaux);
    }, READ_WAITING_MS);
  }
  newOne.le = gone;
  newOne.tid = tid;
  readCounters(tid, gone).then((map) => {
    if (seq !== newOne.seq || !rail.isConnected) return;
    newOne = { tid, map, le: Date.now(), seq, fait: true };
    setDocuments(rail, tid, rail.__docs, rail.__pieces, rail.__travaux);
  }, () => {
    if (seq !== newOne.seq) return;
    newOne.le = 0;
    if (newOne.fait) return;
    newOne.fait = true;
    if (rail.isConnected) setDocuments(rail, tid, rail.__docs, rail.__pieces, rail.__travaux);
  });
}

function knownReadings(tid, lines) {
  return (newOne.tid === tid && newOne.fait) || !lines.some((l) => lineNature(l) === 'read' && !l.seen_at);
}

function repose(tid) {
  const rail = $('.thread-rail');
  if (rail && rail.isConnected && rail.__tid === tid) {
    setDocuments(rail, tid, rail.__docs, rail.__pieces, rail.__travaux);
  }
}

function recordAction(tid, docId, putDown, t = Date.now()) {
  actionsList.set(visitKey(tid, docId), { t, poser: putDown });
  if (newOne.tid === tid) {
    newOne.map.set(docId, putDown(newOne.map.get(docId) || {}));
    newOne.le = 0;
  }
  repose(tid);
}

export function recordVisitDocument(tid, docId) {
  const t = Date.now();
  recordAction(tid, docId, (before) => aView(t, before), t);
}

export function recordStateDocument(tid, docId, change) {
  const le = change.state === 'filed' ? new Date().toISOString() : null;
  recordAction(tid, docId, (before) => ({ ...before, ...('state' in change ? { comment: null, filed_at: le } : {}), ...change }));
}

export function recordPinDocument(tid, docId, pin, byPin = null) {
  const rail = $('.thread-rail');
  if (rail && rail.__tid === tid && Array.isArray(rail.__travaux)) {
    rail.__travaux = rail.__travaux.map((d) => (
      d && d.id === docId ? { ...d, pinned_at: pin || null, pinned_by: byPin || null } : d));
  }
  recordAction(tid, docId, (before) => ({ ...before, pinned_at: pin || null, pinned_by: byPin || null }));
}

async function togglePinLine(tid, l, after = null) {
  if (!l || l.archived_at) return;
  const action = l.pinned_at ? 'unpin' : 'pin';
  let update;
  try {
    update = await api('POST', pinPath(tid, l.genre, l.id, action));
  } catch (e) {
    setBack(tid, { texte: tp('docs.pin_failed'), erreur: true });
    return;
  }
  const pin = update && 'pinned_at' in update ? update.pinned_at : (action === 'pin' ? new Date().toISOString() : null);
  const byPin = update && 'pinned_by' in update ? update.pinned_by : null;
  if (l.genre === 'travail') {
    recordPinDocument(tid, l.id, pin, byPin);
  } else {
    const rail = $('.thread-rail');
    if (rail && rail.__tid === tid && rail.__docs && Array.isArray(rail.__docs.items)) {
      rail.__docs = { ...rail.__docs, items: rail.__docs.items.map((d) => (
        d && d.id === l.id ? { ...d, pinned_at: pin, pinned_by: byPin } : d)) };
    }
    if (update && update.deck_id) recordPinDocument(tid, update.deck_id, pin, byPin);
    else repose(tid);
  }
  if (after) after();
}

function withWhatsNew(lines, tid) {
  if (newOne.tid !== tid || !newOne.map.size) return lines;
  return lines.map((l) => {
    if (!l || l.genre !== 'travail') return l;
    const n = newOne.map.get(l.id);
    if (!n) return l;
    const out = { ...l, seen_at: n.seen_at, state: n.state, comment: n.comment || null, filed_at: n.filed_at || null };
    if (n.audience) out.audience = n.audience;
    if (n.news) out.news = n.news;
    if ('pinned_at' in n) {
      out.pinned_at = n.pinned_at || null;
      out.pinned_by = n.pinned_by || null;
    }
    return out;
  });
}

// -- filing from the card -----------------------------------------------------------------

const BACK_MS = 8000;
const feedback = new Map();

function setBack(tid, r) {
  const key = `${Date.now()}`;
  feedback.set(tid, { ...r, cle: key });
  repose(tid);
  setTimeout(() => {
    const x = feedback.get(tid);
    if (x && x.cle === key) { feedback.delete(tid); repose(tid); }
  }, BACK_MS);
}

async function fileLines(tid, lines) {
  const ls = lines.filter((l) => l && l.genre === 'travail');
  if (!ls.length) return;
  const ids = ls.map((l) => l.id);
  try {
    await api('POST', listPath('file'), { ids });
  } catch (e) {
    setBack(tid, { texte: tp('docs.file_failed'), erreur: true });
    return;
  }
  const before = new Map(ls.map((l) => [l.id, lineState(l)]));
  for (const l of ls) recordStateDocument(tid, l.id, { state: 'filed', comment: isNew(l) ? 'unopened' : 'read' });
  setBack(tid, { texte: filingFeedback(ls.map((l) => l.titre)), annuler: async () => {
    feedback.delete(tid);
    try {
      await api('POST', listPath('unfile'), { ids });
    } catch (e) {
      setBack(tid, { texte: tp('docs.undo_failed'), erreur: true });
      return;
    }
    for (const l of ls) {
      const e = before.get(l.id);
      recordStateDocument(tid, l.id, { state: e && e.state !== 'filed' ? e.state : (l.seen_at ? 'open' : 'new') });
    }
  } });
}

const expanding = new Set();
const filedExpanding = new Set();

/** Places, replaces or removes the documents card of the thread rail. */
export function setDocuments(rail, tid, docList, attachments, decks) {
  if (docList) rail.__docs = docList;
  else docList = rail.__docs || { items: [] };
  if (attachments) rail.__pieces = attachments;
  else attachments = rail.__pieces || null;
  if (decks) rail.__travaux = decks;
  else decks = rail.__travaux || [];
  const unified = listFromDeck(decks);
  const lines = withWhatsNew(linkOldOnes(merge(docList.items, null, decks), unified ? docList.items : null), tid);
  rail.__tid = tid;
  refreshPillsDocuments(tid, lines);
  requestWhatsNew(rail, tid);
  const cl = classifyCard(lines);
  const nbFiles = (attachments && attachments.total) || 0;
  recordImages(tid, ((attachments && attachments.items) || []).map((p) => ({ ...p, auteur: p.author })));
  const totalDocs = unified ? decks.length : (docList.total || 0) + decks.length;
  const summaries = remarkSummaries(lines);
  const jump = rail.__sautDocs;
  if (jump) {
    const lib = jumpLabel(lines.length, nbFiles, knownReadings(tid, lines) ? cl.pourToi.length : 0);
    jump.hidden = !lib;
    if (lib && jump.textContent !== lib) jump.textContent = lib;
  }
  const back = feedback.get(tid) || null;
  const expanded = expanding.has(tid);
  const filedOpen = filedExpanding.has(tid);
  const sig = [cardSignature(lines), lines.map((l) => (summaries.get(l.cle) || {}).total || 0).join(','),
    lines.map((l) => whatsNewLabel(l.news)).join(','),
    expanded ? '1' : '0', filedOpen ? 'f1' : 'f0', cl.ranges.length, totalDocs, nbFiles, back ? back.cle : ''].join('|');
  const attachmentOld = $('.thread-attachment', rail);
  if (attachmentOld) attachmentOld.remove();
  const old = $('.thread-docs', rail);
  if (old && old.dataset.sig === sig) return;
  if (!lines.length && !nbFiles) { if (old) old.remove(); return; }
  if (!old && lines.length && !knownReadings(tid, lines)) return;
  const file = (ls) => fileLines(tid, ls);
  const togglePin = (l) => togglePinLine(tid, l);
  const line = (l, group) => documentLine(tid, l, summaries && summaries.get(l.cle), group, file, togglePin);
  const card = documentsCard(cl.pourToi);
  const shown = expanded ? cl.pourToi : card.montrees;
  const allOnes = cl.pourToi.filter((l) => l && l.genre === 'travail');
  const newOnes = newOnesLabel(cl.nouveaux);
  const fileAll = allOnes.length > 1 ? h('button', { class: 'doc-all', type: 'button', text: tp('docs.card_file_all'),
    title: tp('docs.file_all_tip', { n: allOnes.length }),
    onclick: () => fileLines(tid, allOnes) }) : null;
  const backLine = back ? h('div', { class: `doc-back${back.erreur ? ' err' : ''}`, role: back.erreur ? 'alert' : 'status' },
    h('span', { text: back.texte }),
    back.annuler ? h('button', { class: 'doc-back-b', type: 'button', text: tp('common.cancel'), onclick: back.annuler }) : null) : null;
  const pinsBlock = cl.epingles.length ? h('div', { class: `doc-sec-pins${(shown.length || back) ? ' with-suite' : ''}`, role: 'region', 'aria-label': tp('docs.pinned_region') },
    h('div', { class: 'section-title doc-head doc-head-pins',
      title: tp('docs.card_pinned_tip') },
      pinIcon(true, 12),
      h('span', { text: tp('docs.card_pinned', { n: cl.epingles.length }) })),
    cl.epingles.map((l) => line(l, 'epingle'))) : null;
  const filedFold = cl.ranges.length ? h('div', { class: 'doc-sec-filed', role: 'region', 'aria-label': tp('docs.card_filed', { n: cl.ranges.length }) },
    h('button', { class: 'doc-others doc-filed-toggle', type: 'button', 'aria-expanded': String(filedOpen),
      title: filedOpen ? tp('docs.collapse_list') : tp('docs.card_filed_tip'),
      text: `${filedOpen ? '▾' : '▸'} ${tp('docs.card_filed', { n: cl.ranges.length })}`,
      onclick: () => {
        if (filedExpanding.has(tid)) filedExpanding.delete(tid); else filedExpanding.add(tid);
        setDocuments(rail, tid, docList, attachments, decks);
      } }),
    filedOpen ? cl.ranges.map((l) => line(l, 'range')) : null) : null;
  const btnDocs = lines.length ? h('button', { class: 'doc-footer-btn', type: 'button',
    title: tp('docs.open_all_tip'),
    onclick: () => openDocumentsScreen(tid, 'docs') },
  icon('blocs', '14'),
  h('span', { text: tp('docs.card_all', { n: lines.length }) }),
  h('span', { class: 'doc-fich-v', 'aria-hidden': 'true', text: '›' })) : null;
  const attachmentBtn = nbFiles ? h('button', { class: 'doc-footer-btn', type: 'button',
    title: tp('docs.open_files_tip'),
    'aria-label': attachmentsLabel(nbFiles),
    onclick: () => openDocumentsScreen(tid, 'files') },
  icon('fichier', '14'),
  h('span', { text: tp('docs.card_files', { n: nbFiles }) }),
  h('span', { class: 'doc-fich-v', 'aria-hidden': 'true', text: '›' })) : null;
  const block = h('div', { class: 'thread-docs card', dataset: { sig }, 'aria-label': tp('docs.card_region') },
    pinsBlock,
    (shown.length || back) ? h('div', { class: 'section-title doc-head' },
      h('span', { text: tp('docs.card_mine') }),
      newOnes ? h('span', { class: 'doc-new-ones', text: newOnes }) : null,
      h('span', { class: 'pt-fill' }), fileAll) : null,
    backLine,
    shown.map((l) => line(l, 'pour')),
    card.autres > 0 ? h('button', { class: 'doc-others', type: 'button',
      text: expanded ? tp('docs.card_less') : othersLabel(card.autres),
      title: expanded ? tp('docs.collapse_list') : tp('docs.show_all_pending'),
      onclick: () => {
        if (expanding.has(tid)) expanding.delete(tid); else expanding.add(tid);
        setDocuments(rail, tid, docList, attachments, decks);
      } }) : null,
    filedFold,
    (btnDocs || attachmentBtn) ? h('div', { class: `doc-footer-duo${!cl.epingles.length && !shown.length && !back ? ' alone' : ''}` }, btnDocs, attachmentBtn) : null);
  if (old) old.replaceWith(block);
  else rail.insertBefore(block, $('.thread-people', rail));
}

/** Loads and renders the full list of documents of a thread for `/threads/<tid>/docs`. */
export async function loadViewDocsThread(tid, refresh = null) {
  const [docList, decks, counters] = await Promise.all([
    api('GET', `/api/v3/threads/${tid}/documents?limit=200&order=recent`),
    readWorksRail(tid),
    readCounters(tid, Date.now()).catch(() => new Map()),
  ]);
  if (counters && counters.size) newOne = { tid, map: counters, le: Date.now(), seq: newOne.seq, fait: true };
  const unified = listFromDeck(decks || []);
  const lines = withWhatsNew(
    linkOldOnes(merge((docList && docList.items) || [], null, decks || []), unified ? (docList && docList.items) : null),
    tid,
  );
  const cl = classifyCard(lines);
  const summaries = remarkSummaries(lines);
  const file = async (ls) => { await fileLines(tid, ls); if (refresh) refresh(); };
  const togglePin = (l) => togglePinLine(tid, l, refresh);
  const render = (l, group) => documentLine(tid, l, summaries && summaries.get(l.cle), group, file, togglePin);
  return { cl, total: lines.length, rendre: render, summaries, file, togglePin };
}

// -- system-line openers leading to the document layer ------------------------------------

addEventListener('odea:document', async (ev) => {
  const { tid, message } = /** @type {CustomEvent} */ (ev).detail || {};
  if (!tid || !message) return;
  const ed = message.event_data || {};
  if (ed.travail_id) {
    const ref = openingRef(ed.document, ed.travail_id);
    if (ref) openDocumentsScreen(tid, ref);
    return;
  }
  let id = ed.document;
  let deckId = null;
  if (!id) {
    const r = await api('GET', `/api/v3/threads/${tid}/documents?limit=200&order=recent`).catch(() => null);
    const items = (r && r.items) || [];
    id = depositDocument(message, items);
    const found = items.find((d) => d.id === id);
    deckId = found && found.deck_id;
  }
  const ref = openingRef(id, deckId);
  if (ref) openDocumentsScreen(tid, ref);
});

addEventListener('odea:travail', async (ev) => {
  const { tid, message } = /** @type {CustomEvent} */ (ev).detail || {};
  if (!tid || !message) return;
  const ed = message.event_data || {};
  let id = ed.travail_id || ed.document;
  if (!id) {
    const r = await api('GET', `/api/v3/threads/${tid}/decks?limit=200`).catch(() => null);
    id = lineDocument(message, (r && r.items) || []);
  }
  if (id) openDocumentsScreen(tid, `t${id}`);
});
