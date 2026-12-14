/*
 * Agora v2 — the user's interface, documents.js:
 * the documents of a thread: the card of the rail, the remarks of a document, the deletion
 * of a deposit.
 *
 * The rail has only ONE "Documents" card: all the documents of the thread (Markdown and
 * decks, "to read" or "to decide"), the 5 most recent and "+ N others" unfolding the list in
 * the card; exchanged files fit on one line at the bottom, which opens the grid of the
 * layer. No more Images or Other files cards, no more full-screen view with filters: every
 * document, image and file opens in the single layer of the thread (documents-screen.js), in
 * place of the center and the rail, with "← thread" to go back.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, $$, api, afterAction, clear, errorBox, h, when, timeDateWhen } from './core.js';
import { tn, tp } from './i18n-pure.js';
import { missedTick } from './core-pure.js';
import { threadId } from './state.js';
import { ptPost } from './for-you.js';
import { lengthWarning, forPicker } from './composer.js';
import { markdownFileName } from './download-pure.js';
import { lineHelp, fileAwayHelp, remarkSummaries, documentsCard, countersPath, pinPath, listPath, deletionPath, classifyCard, signClass,
  lineAccount, dateRange as filedDate, depositDocument, isNote, isNew, lineState, merge, othersLabel, newOnesLabel, whatsNewLabel,
  attachmentsLabel, jumpLabel, deleteLabel, linkOldOnes, listFromDeck, stateWord, filedWord, wordsOf, lineNature,
  deletionQuestion, openingRef, deletionRefusal, filingFeedback, cardSignature, sign,
  deletable } from './documents-pure.js';
import { icon, pinIcon } from './attachments.js';
import { recordImages } from './viewer.js';
const openDocumentsScreen = (tid, ref) => import('./documents-screen.js').then((m) => m.openDocumentsScreen(tid, ref));
import { lineDocument } from './decks-pure.js';
import { refreshPillsDocuments, adjustScale, authorName, messageEl, hiddenParam, renderMermaid } from './messages.js';

// -- horizontal scroll affordance ----------------------------------
//
// A table or Mermaid diagram that is too wide scrolls in its block (overflow-x: auto, set in
// agora.css) but nothing shows it, especially on mobile where the system scrollbar is
// invisible. The real scroll of each block is measured and two `.defil-fondu` nodes
// (left/right), which `agora.css` draws as an edge shadow, are toggled: on the left once
// scrolled, on the right while content remains, never both at an end stop.
//
// The fades live in a frame OUTSIDE the scrolling block (observed in use: placed as children
// of the block itself, whether a pseudo-element or a real node, they scroll with its
// content; a `position: absolute` child of an `overflow-x: auto` container is positioned
// relative to the scrolled content, not the visible frame). So the block is wrapped once in
// a `.defil-cadre` (position: relative, which does not scroll) carrying both fades anchored
// to its edges.

/**
 * Sets (or replays) the affordance on the wide blocks of `container`: tables
 * (`.table-wrap`), Mermaid diagrams (`.mermaid-block`), formulas (`.math-block`) and the
 * direct code blocks of the document. Replayed at mounting, after the asynchronous Mermaid
 * rendering (its real width is only known once the SVG is in place) and on window resize.
 */
export function setAffordanceScroll(container) {
  if (!container) return;
  // The fallback pre>code of a mermaid block lives INSIDE .mermaid-block, which already
  // handles its own scrolling: not counted twice.
  const targets = $$('.table-wrap, .mermaid-block, .math-block, pre', container)
    .filter((el) => el.tagName !== 'PRE' || !el.closest('.mermaid-block'));
  for (const el of targets) {
    if (!el.__defMaj) {
      let frame = el.parentElement;
      if (!frame || !frame.classList.contains('scroll-frame')) {
        frame = h('div', { class: 'scroll-frame' });
        el.replaceWith(frame);
        frame.appendChild(el);
      }
      const g = h('span', { class: 'scroll-fade g', 'aria-hidden': 'true' });
      const d = h('span', { class: 'scroll-fade d', 'aria-hidden': 'true' });
      frame.append(g, d);
      el.__defMaj = () => {
        const can = el.scrollWidth > el.clientWidth + 1;
        const startAt = el.scrollLeft <= 1;
        const aLaEnd = el.scrollLeft + el.clientWidth >= el.scrollWidth - 1;
        g.classList.toggle('show', can && !startAt);
        d.classList.toggle('show', can && !aLaEnd);
      };
      el.addEventListener('scroll', el.__defMaj, { passive: true });
    }
    if (el.closest('.doc-body')) adjustScale(el);
    el.__defMaj();
  }
}

// -- the review decks of the thread ---------------------------------------

/**
 * The decks of the thread; null if the read fails (the last known list stays). `opts`: the
 * options of `api` (`{delaiMs}`, the timeout of a poll), carried by the thread heartbeat
 * only.
 */
export function readWorksRail(tid, opts) {
  return api('GET', `/api/v3/threads/${tid}/decks?limit=200`, undefined, opts).then((r) => (r && r.items) || [], () => null);
}

/**
 * Loads the documents and attachments of the thread and places the rail card; nothing if the
 * response does not come: a failing section does not break the thread sheet. The remark
 * count of each line ("N blocks · N remarks") is carried by the list itself (`remarks`,
 * computed in SQL by the server: no more rereading the thread by pages at opening); a new
 * remark shows at the next beat, since the card is reread at each poll turn.
 */
export async function loadDocuments(rail, t) {
  let docList;
  try {
    docList = await api('GET', `/api/v3/threads/${t.id}/documents?limit=200&order=recent`);
  } catch (e) {
    return;
  }
  const [attachments, decks] = await Promise.all([
    api('GET', `/api/v3/threads/${t.id}/attachments?limit=200&order=recent`).catch(() => null), readWorksRail(t.id)]);
  if (threadId !== t.id || !docList.items) return;
  setDocuments(rail, t.id, docList, attachments, decks);
}

/**
 * Delete a deposit (document or attachment): a "✕" button and, on click, a confirmation
 * under the line (the action is irreversible: content and file erased from the server).
 * `apres()` is called once the deposit is deleted; a refusal (not a participant, archived
 * thread…) shows in the confirmation. Returns `{ bouton, panneau }`. A file filed in a deck
 * (without a carrier message) cannot be deleted, the button stays hidden; a 409
 * `piece_de_document` is said plainly.
 */
export function suppression(tid, l, after, { texte: text = false } = {}) {
  const error = h('div', { class: 'doc-del-err', role: 'alert' });
  const yes = h('button', { class: 'btn small danger', type: 'button', text: tp('docs.del_perm') });
  const no = h('button', { class: 'btn small', type: 'button', text: tp('common.cancel') });
  const panel = h('div', { class: 'doc-del card confirm', hidden: true },
    h('p', { class: 'doc-del-q', text: deletionQuestion(l) }),
    h('div', { class: 'doc-del-act' }, yes, no), error);
  const button = text
    ? h('button', { class: 'btn small danger doc-del-b', type: 'button', text: deleteLabel(l) })
    : h('button', { class: 'doc-del-b', type: 'button', text: '✕',
      title: deleteLabel(l), 'aria-label': `${deleteLabel(l)} « ${l.titre} »` });
  if (!deletable(l)) button.hidden = true;
  button.addEventListener('click', (ev) => {
    ev.stopPropagation();
    clear(error);
    panel.hidden = !panel.hidden;
  });
  no.addEventListener('click', () => { panel.hidden = true; clear(error); });
  yes.addEventListener('click', async () => {
    yes.disabled = true;
    clear(error);
    try {
      await api('DELETE', deletionPath(tid, l.genre, l.id));
    } catch (e) {
      yes.disabled = false;
      const light = deletionRefusal(e);
      error.appendChild(light ? h('div', { class: 'error-line', role: 'alert', text: light }) : errorBox(e));
      return;
    }
    after();
  });
  return { bouton: button, panneau: panel };
}

/**
 * A document line of the card. `groupe`: `pour` (For you: dot and bold title if new; "to
 * decide · N" for a deck to decide, "modified" if there is news since the visit; the count
 * line starts with "new", "opened" or "modified"; a ✓ at the end that files it), `note`
 * ("note" at the start of the count), `range` (how it left: "read · 14:12", "filed
 * unopened", "archived for everyone"…). The remark count comes from the list (`remarques`,
 * computed in SQL). The click opens the document layer (documents-screen.js).
 */
function documentLine(tid, l, summary, group = 'pour', file = null, togglePin = null) {
  const decide = lineNature(l) === 'decide';
  const pinValue = group === 'epingle' || !!l.pinned_at;
  const isFiled = !!(lineState(l) && lineState(l).state === 'filed');
  // never opened, everything counts as new there: "modified" is only said after a visit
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
  // Never repeat "modified" twice (pill / dot + text).
  const head = (fresh && rawHead === tp('docs.state_modifie')) ? '' : rawHead;
  const account = [head, group !== 'range' && (decide || count) ? lineAccount(l, count) : null,
    authorName(l.auteur)].filter(Boolean).join(' · ');
  const timestamp = group === 'range' ? null
    : ((group === 'pour' || group === 'epingle') ? timeDateWhen(l.created_at) : when(l.created_at));
  const base = lineHelp(l);
  // On a pinned line, "modified" is folded soberly at the start of the meta line rather than
  // as an orphan pill on an intermediate 3rd line.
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
      title: pinValue
        ? tp('docs.pin_on_tip')
        : tp('docs.pin_off_tip'),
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

// -- news since the visit ---------------------------------------------
//
// GET /api/v3/ui/documents (`thread_id`) carries the thread counters and the visit date of each
// document ("read"). The `thread_id` filter on the client side stays, for safety. The 5 s
// heartbeat calls `setDocuments` again: a read older than 4 s is then redone. A visit
// (POST, the document screen) removes the sign right away; a read started before it does not
// put it back.

const FRESH_NEW_MS = 4000;
// the first card of a thread waits for the visit date ("read"), at most READ_WAITING_MS,
// otherwise a read document would show for a moment among those waiting. `fait`: the read
// answered, or the wait expired.
const READ_WAITING_MS = 1500;
let newOne = { tid: null, map: new Map(), le: 0, seq: 0, fait: false };
// `${tid}:${id}` → { t, poser(avant) }: an action of the human on this document (visit,
// filing, Cancel…) at instant `t`, and the entry it leaves. A read started before it does
// not undo it.
const actionsList = new Map();

function visitKey(tid, id) { return `${tid}:${id}`; }

/** What a visit at instant `t` leaves on the line: seen, nothing new. */
// the visit marks "opened", it does not file; a filed one stays so.
const aView = (t, before) => ({ ...before, news: null, seen_at: new Date(t).toISOString(),
  state: before && before.state === 'filed' ? 'filed' : 'open' });

/** The entry of a document read from GET /api/v3/ui/documents. */
function entryOf(it) {
  return { news: whatsNewLabel(it.news) ? it.news : null, seen_at: it.seen_at || null,
    state: it.state || null, comment: it.comment || null, filed_at: it.filed_at || null, audience: it.audience || null,
    pinned_at: it.pinned_at || null, pinned_by: it.pinned_by || null };
}

/**
 * The documents of the thread, id → { news, seen_at, state, comment, filed_at,
 * audience }. At most four pages.
 */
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
    // The read failed: the card is placed without "read", retried at the beat.
    newOne.fait = true;
    if (rail.isConnected) setDocuments(rail, tid, rail.__docs, rail.__pieces, rail.__travaux);
  });
}

/**
 * Can the card be placed: the visit date is there (or will not come), or no document to read
 * depends on it.
 */
function knownReadings(tid, lines) {
  return (newOne.tid === tid && newOne.fait) || !lines.some((l) => lineNature(l) === 'read' && !l.seen_at);
}

/**
 * The visit was recorded: the "modified" sign of this document leaves, without waiting for
 * the next beat. A read already started does not put it back.
 */
export function recordVisitDocument(tid, docId) {
  const t = Date.now();
  recordAction(tid, docId, (before) => aView(t, before), t);
}

/**
 * An action of the human on a document (page or card): `poser(avant)` returns its entry
 * after the action; the card is replaced right away, and the next read of states is redone
 * without waiting.
 */
function recordAction(tid, docId, putDown, t = Date.now()) {
  actionsList.set(visitKey(tid, docId), { t, poser: putDown });
  if (newOne.tid === tid) {
    newOne.map.set(docId, putDown(newOne.map.get(docId) || {}));
    newOne.le = 0;
  }
  repose(tid);
}

/**
 * The page of a document changed its state in the human's list (`state`: `filed` and its
 * `comment`, `open`, `new`) or its `audience`: the thread card shows it without
 * waiting.
 */
export function recordStateDocument(tid, docId, change) {
  const le = change.state === 'filed' ? new Date().toISOString() : null;
  recordAction(tid, docId, (before) => ({ ...before, ...('state' in change ? { comment: null, filed_at: le } : {}), ...change }));
}

/**
 * A document or deck was pinned or unpinned: the rail card reflects it right away, without
 * waiting for the next poll.
 */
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

function repose(tid) {
  const rail = $('.thread-rail');
  if (rail && rail.isConnected && rail.__tid === tid) {
    setDocuments(rail, tid, rail.__docs, rail.__pieces, rail.__travaux);
  }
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

// -- filing from the card ------------------------------------------------------
//
// The ✓ of a line and "File all" file on the human's side only (POST
// /api/v3/ui/documents/file): the author will learn "read" or "filed unopened" through a
// grouped sign two minutes later. "Cancel", in the following seconds, puts them back in
// their list before the sign leaves.

const BACK_MS = 8000;
const feedback = new Map(); // tid → { cle, texte, annuler?, erreur? }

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

// The unfolded cards ("+ N others"): a display state per thread, which survives the poll
// (the card only redraws if its fingerprint changes, and is taken back as is when it does).
const expanding = new Set();
// the threads whose "Filed (N)" fold is open (folded by default)
const filedExpanding = new Set();

/**
 * Places, replaces or removes the documents card of the rail: on top "For you" (the
 * documents for the human that they have not filed: new, opened, modified, to decide), the 5
 * most recent, "+ N others" unfolding, "Nothing is waiting for you" if none; the "N new"
 * pill; a ✓ per line and "File all". At the bottom, folded: "Filed (N)" (filed by them or
 * automatically, and archived for everyone), then "Documents (N)". Files are no longer
 * there: "Attachments (N)" is a separate line under the card (`poserPiecesJointes`), which
 * opens the grid of the layer, even in a thread without a document. Nothing if the thread
 * has neither document nor file. `sig`, the card fingerprint, only makes the DOM change when
 * it changes: the 5 s poll rereads the section at each turn without flicker. An attachments
 * response that does not come keeps the last known list.
 */
export function setDocuments(rail, tid, docList, attachments, decks) {
  if (docList) rail.__docs = docList;
  else docList = rail.__docs || { items: [] };
  if (attachments) rail.__pieces = attachments;
  else attachments = rail.__pieces || null;
  // review decks, same rule (the last known list).
  if (decks) rail.__travaux = decks;
  else decks = rail.__travaux || [];
  const unified = listFromDeck(decks);
  const lines = withWhatsNew(linkOldOnes(merge(docList.items, null, decks), unified ? docList.items : null), tid);
  rail.__tid = tid;
  refreshPillsDocuments(tid, lines);
  requestWhatsNew(rail, tid);
  const cl = classifyCard(lines);
  const nbFiles = (attachments && attachments.total) || 0;
  // the thread images, to move from one to the next full screen.
  recordImages(tid, ((attachments && attachments.items) || []).map((p) => ({ ...p, auteur: p.author })));
  const totalDocs = unified ? decks.length : (docList.total || 0) + decks.length;
  const summaries = remarkSummaries(lines);
  // Mobile/tablet jump (< 1200 px) to the card in the sheet.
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
  // "File all" files in 1 click all documents/decks still open in For you (never the pinned
  // ones).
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
  // Filing takes a document out of "For you", never out of the thread's card (#132): the
  // filed ones (and those archived for everyone) stay at the bottom, folded.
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

/**
 * Loads and renders the full list of documents of a thread for the full-screen layer
 * `/threads/<tid>/docs` (`documents-screen.js`).
 */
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

// -- reading a document (the thread layer, documents-screen.js) -----------------------

/**
 * Saves the Markdown content of the document as served (`content`, alone: neither remarks
 * nor metadata) as UTF-8, by Blob and temporary link.
 */
export function downloadMarkdown(d) {
  const blob = new Blob([d.content || ''], { type: 'text/markdown;charset=utf-8' });
  const url = URL.createObjectURL(blob);
  const a = h('a', { href: url, download: markdownFileName(d.title, d.id) });
  a.style.display = 'none';
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

/**
 * The remark field of a document: discreet, under the reading, foldable. Sending goes
 * through the human messages route: the remark goes into the thread, the viewed document
 * leaves as the technical link `regarde_doc`: the text stays the remark, the pill carries
 * the document. Discreet confirmation with a way back to the thread; an error (403 human not
 * a participant, 409 thread closed, anti-secret guard) shows. Placed by the thread layer.
 */
export function composeRemark(d) {
  const error = h('div', { class: 'cmp-stat', role: 'alert' });   // the failure of the moment
  const ack = h('div', { class: 'cmp-stat', role: 'status' });  // the successful send
  const ta = h('textarea', { class: 'cmp-text doc-rem-text', rows: '4',
    placeholder: tp('docs.remark_ph') });
  // Draft kept in THIS browser, per document (threadDraft pattern): a reload during a
  // meeting loses nothing.
  ta.value = remarkDraft(d.id);
  ta.addEventListener('input', () => keepRemark(d.id, ta.value));
  const warning = lengthWarning(ta);
  const send = h('button', { class: 'btn primary', type: 'button', text: tp('docs.send') });
  // "To:": the remark goes into the thread, same rules and same per-thread memory as the
  // thread composer.
  const forWhom = forPicker(d.thread_id);
  async function post() {
    const text = ta.value.trim();
    if (!text) { ta.focus(); return; }
    send.disabled = true;
    clear(ack); // the confirmation spoke of the previous send
    clear(error);
    const ok = await ptPost(d.thread_id, text, error, d.id, forWhom.sel.value);
    send.disabled = false;
    if (!ok) return; // the error is already shown, the text stays
    ta.value = '';
    keepRemark(d.id, '');
    warning.maj();
    clear(ack).appendChild(h('span', { class: 'doc-rem-ok' }, tp('docs.sent_dash'),
      h('a', { href: `/threads/${d.thread_id}`, text: tp('docs.see_in_thread') })));
    // the remark appears in the list above through the action signal.
  }
  send.addEventListener('click', post);
  ta.addEventListener('keydown', (ev) => {
    if (ev.key === 'Enter' && (ev.ctrlKey || ev.metaKey)) { ev.preventDefault(); send.click(); }
  });
  // folded, the field keeps only its title line so as not to hide any text. Choice kept in
  // this browser, for all documents.
  const fold = h('button', { class: 'doc-rem-fold', type: 'button' });
  const body = h('div', { class: 'doc-rem-corps' },
    ta, warning,
    h('div', { class: 'cmp-act' },
      h('span', { class: 'cmp-hint', text: tp('docs.remark_hint', { tid: d.thread_id }) }),
      h('span', { class: 'pt-fill' }),
      forWhom, send),
    error);
  const card = h('div', { class: 'card doc-remark' },
    h('div', { class: 'section-title' }, h('span', { text: tp('docs.remark_title') }), fold),
    body,
    ack);
  const setFold = (folded) => {
    card.classList.toggle('replie', folded);
    body.hidden = folded;
    fold.textContent = folded ? tp('docs.open_up') : tp('docs.fold_down');
    fold.setAttribute('aria-expanded', String(!folded));
    fold.title = folded ? tp('docs.open_remark_tip') : tp('docs.fold_remark_tip');
  };
  setFold(foldedRemark());
  fold.addEventListener('click', () => {
    const folded = !card.classList.contains('replie');
    setFold(folded);
    keepFold(folded);
    if (!folded) ta.focus();
  });
  return card;
}

// Remark field folded or not, one choice for all documents.
const FOLD_REM = 'agora.rem-replie';
function foldedRemark() { try { return localStorage.getItem(FOLD_REM) === '1'; } catch (e) { return false; } }
function keepFold(v) {
  try { if (v) localStorage.setItem(FOLD_REM, '1'); else localStorage.removeItem(FOLD_REM); } catch (e) { /* in memory */ }
}

// Draft of a remark, per document (threadDraft/garderFil pattern).
const REM_STORE = 'agora.rem.';
function remarkDraft(did) { try { return localStorage.getItem(REM_STORE + did) || ''; } catch (e) { return ''; } }
function keepRemark(did, v) {
  try { if (v) localStorage.setItem(REM_STORE + did, v); else localStorage.removeItem(REM_STORE + did); } catch (e) { /* in memory */ }
}

/**
 * The thread messages that talk about this document: the remarks (`regarde_doc` == document
 * id) and, after them, the messages replying to them (`reply_to` to a remark or to one of
 * its replies): agents do not set `regarde_doc`, they reply. Read backwards from the last
 * message, stopped before the document deposit (nothing can view it before); 10 pages of 200
 * at most.
 */
async function documentRemarks(d, opts) {
  const read = [];
  // Without a cursor, the operator reads from the beginning: to read the end first (and see
  // a brand new message at the poll), the first page starts with a `before` beyond any id.
  let before = Number.MAX_SAFE_INTEGER;
  for (let i = 0; i < 10; i++) {
    const page = await api('GET', `/api/v3/threads/${d.thread_id}/messages?limit=200&before=${before}${hiddenParam(d.thread_id)}`, undefined, opts);
    const items = page.items || [];
    read.push(...items);
    if (!items.length || !page.has_more) break;
    const oldMore = items.reduce((a, b) => (a.id < b.id ? a : b));
    if (oldMore.created_at < d.created_at) break;
    before = oldMore.id;
  }
  read.sort((a, b) => a.id - b.id);
  const guard = new Set();
  const out = [];
  for (const m of read) {
    if (m.kind === 'system') continue;
    if (m.viewed_doc === d.id || (m.reply_to && guard.has(m.reply_to))) {
      guard.add(m.id);
      out.push(m);
    }
  }
  return { items: out, byId: new Map(read.map((m) => [m.id, m])) };
}

/**
 * Places (or replaces) the list of remarks in its card. Fingerprint on ids and message
 * state: the poll only touches the DOM if it changes.
 */
/**
 * `opts`: the options of `api` (`{delaiMs}`, the timeout of a poll), carried by the discreet
 * poll of the document layer only.
 */
export async function loadRemarks(card, opts) {
  const d = card.__doc;
  let r;
  try {
    r = await documentRemarks(d, opts);
  } catch (e) {
    if (missedTick(e)) return; // a missed tick: the remarks stay
    if (e.status !== 401 && !card.dataset.sig) clear(card).append(
      h('div', { class: 'section-title' }, h('span', { text: tp('docs.remarks_title') })), errorBox(e));
    return;
  }
  if (!card.isConnected) return; // navigated away in the meantime
  const sig = r.items.map((m) => `${m.id}:${m.deleted ? 1 : 0}:${m.hidden ? 1 : 0}:${m.content ? 1 : 0}`).join(',');
  if (card.dataset.sig === sig) return;
  card.dataset.sig = sig;
  const count = r.items.filter((m) => m.viewed_doc === d.id).length;
  clear(card).append(
    h('div', { class: 'section-title' }, h('span', { text: tp('docs.remarks_title') }),
      h('span', { class: 'sub', text: count ? tn('docs.remarks', count)
        + (r.items.length > count ? ` · ${tn('docs.new_replies', r.items.length - count)}` : '') : '' })),
    r.items.length
      ? h('div', { class: 'messages doc-rem-liste' }, r.items.map((m) => messageEl(m, r.byId)))
      : h('div', { class: 'faint doc-rem-empty', text: tp('docs.no_remarks_yet') }));
  setAffordanceScroll(card);
  renderMermaid().then(() => setAffordanceScroll(card));
}

/**
 * The poll of the document layer: only the list of remarks.
 * A message posted in the document's thread (a remark) rereads its remarks.
 */
afterAction('document', () => refreshRemarks());
// "Show the hidden ones" rereads the remarks too.
addEventListener('agora:masques', () => refreshRemarks());

export function refreshRemarks() {
  const card = $('.layer-doc .doc-remarks');
  if (card && card.__doc) return loadRemarks(card);
  return null;
}

// -- the thread's system lines lead to the layer -----------------

// the thread line "Document « … » deposited by …" (messages.js) opens that document in its
// layer; the line does not carry its number, it is found by its title and time. A document
// deleted since: nothing opens (the thread is already in view).
addEventListener('agora:document', async (ev) => {
  const { tid, message } = ev.detail || {};
  if (!tid || !message) return;
  // the archive line already carries the document number.
  const ed = message.event_data || {};
  // the deposit responds with `travail_id`: that document is opened.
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

// the thread line "Review deck « … » opened by …" (messages.js) opens that document in its
// layer. A line from before the document number finds it by title and time.
addEventListener('agora:travail', async (ev) => {
  const { tid, message } = ev.detail || {};
  if (!tid || !message) return;
  const ed = message.event_data || {};
  // `travail_id` opens the document; the old `document` field stands in while the server
  // does not send it.
  let id = ed.travail_id || ed.document;
  if (!id) {
    const r = await api('GET', `/api/v3/threads/${tid}/decks?limit=200`).catch(() => null);
    id = lineDocument(message, (r && r.items) || []);
  }
  if (id) openDocumentsScreen(tid, `t${id}`);
});
