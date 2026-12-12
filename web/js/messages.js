/*
 * Agora v2 — the user's interface, messages.js:
 * the rendering of messages: header, replies, Markdown, KaTeX, Mermaid, tables. Voluntary
 * departure, list previews (`previewDepartureEl`; logic in departure-pure.js). Agora events as
 * centered pills: readable sentence, line icon, merged sequences (logic in
 * events-pure.js).
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $$, sessionAddress, api, copyNotice, copyButton, clear, copyText, errorBox, h, HUMAN_TYPE, identText, doSessionName,
  sessionStyle, tag, when, timeDateWhen } from './core.js';
import { anchorStep } from './anchor-pure.js';
import { createRefsStore, mergeRefs, renderRefText, splitRefs } from './refs-pure.js';
import { slice, EVERYTHING, SLICE } from './mounting-pure.js';
import { parseBlocks, closingContent, textToCopy } from './markdown-pure.js';
import { lineEl, attachmentEl, wireMarkdown, enlargeImage, thumbnail, icon as attachmentIcon } from './attachments.js';
import { secretEl } from './secret.js';
import { delivery, receivedBy } from './wakeups-pure.js';
import { startColor, departureText } from './departure-pure.js';
import { tn, tp } from './i18n-pure.js';
import { classifyEvent, mergeEvents, withdrawnQuestion, answeredQuestion, eventRendering, isBlockLine, isDocumentRemarkLine, pageWithdrawals, isDraftFilePill, isPendingInviteForCurrentUser } from './events-pure.js';
import { getCurrentUser } from './state.js';
import { MERMAID_TOKENS, mermaidVariables } from './theme-pure.js';
import { isDeckLine } from './decks-pure.js';
import { erasePath, hidePath, isArchiveLine, isDepositLine, isPinLine, indexThreadDocuments, hiddenLabel, hiderName, carriesHide,
  erasureCause, CAUSE_MAX, eraseRefusal, eraseBody, threadLineSign, threadLineDocumentStatus, eraseText } from './documents-pure.js';
import { displayOf, continuationOf, noCarrierText, isDeckCarrierBubble, groupHumanCarriers, isStandaloneCarrier,
  messageFiles, rendered as attachmentRendered, readableSize, lineKind, canMergeCarrierIntoText,
  tokenPath, attachmentPath } from './attachments-pure.js';
import { readableExcerpt } from './for-you-pure.js';
import { chronological, topAfterAppend, initials } from './one-to-one-thread-pure.js';
import { working } from './activity.js';
import { longPress, reactButton, openPalette, reactionsRow } from './reactions.js';
import { canReact } from './reactions-pure.js';
import { canQuickReply } from './quote-pure.js';
import { isExternalAgent, shouldAppendOwner } from './agent-name-pure.js';
import { openImage, recordImages } from './viewer.js';
import { participantOwnerLabel } from './layout-pure.js';
import { isSummaryFlipEligible, createSummaryFlipStore, shouldFlipOnKey, SUMMARY_FLIP_INTERACTIVE_SELECTOR } from './summary-flip-pure.js';


// -- messages ------------------------------------------------------------------------------

/**
 * The loaded messages of the open thread: id -> message. Used to enrich a reply (`reply_to`)
 * with the name of the targeted session when its message is there.
 */
export let msgsById = new Map();
const resolvedRefs = createRefsStore();
/** Merges server-resolved reference titles from an API response into the in-memory cache. */
export function rememberRefs(refs, checkedTexts = []) {
  mergeRefs(resolvedRefs, refs, checkedTexts);
}
/** Merges `refs` and marks all message texts of a page as server-checked. */
export function rememberMessagePageRefs(page) {
  if (!page) return;
  const texts = [];
  for (const m of page.items || []) {
    if (m && m.content) texts.push(m.content);
    if (m && m.summary) texts.push(m.summary);
    const opts = (m && m.request && Array.isArray(m.request.options) && m.request.options)
      || (m && Array.isArray(m.options) && m.options) || null;
    if (opts) {
      for (const o of opts) {
        const optText = typeof o === 'string' ? o : (o && (o.label || o.text || o.title));
        if (optText) texts.push(String(optText));
      }
    }
  }
  rememberRefs(page.refs, texts);
}
/** Emptied when a thread loads (`loadThread`). */
export function clearMsgsById() {
  msgsById = new Map();
  threadDocs = { tid: null, index: null, sig: '' };
}

// Current index of the documents/decks of the open thread, updated by `documents.js`
// (`setDocuments`). Lets an action pill (Level 1) drop back to a discreet pill (Level 3)
// as soon as the document is decided, filed, read or archived.
let threadDocs = { tid: null, index: null, sig: '' };

function threadDocsSignature(lines) {
  return (lines || []).map((l) => {
    const e = l && (l.state || (l.human_state && l.human_state.state) || '');
    const c = l && (l.comment || (l.human_state && l.human_state.comment) || '');
    return `${l.cle}:${l.archived_at ? 1 : 0}:${e}:${c}:${l.to_review ?? ''}:${l.blocks ?? ''}:${l.audience || ''}`;
  }).join('|');
}

function aLineFilesFor(m) {
  const d = m && m.event_data;
  if (!d || !d.travail || d.fichiers) return false;
  for (const x of msgsById.values()) {
    if (!x || x.id === m.id || x.thread_id !== m.thread_id || x.event !== 'document') continue;
    const xd = x.event_data;
    if (!xd || !xd.fichiers) continue;
    if (d.document != null && xd.document != null && Number(d.document) === Number(xd.document)) return true;
    if (d.titre && xd.titre && d.titre === xd.titre) return true;
  }
  return false;
}

function pillDocumentState(m) {
  if (!m || m.event !== 'document') return null;
  const base = (threadDocs.tid === m.thread_id && threadDocs.index)
    ? threadLineDocumentStatus(m, threadDocs.index) : null;
  const tracking = aLineFilesFor(m);
  if (!tracking) return base;
  return base ? { ...base, suiviFichiers: true } : { regle: false, suiviFichiers: true };
}

function pillStatusKey(docState) {
  if (!docState) return 'actif';
  if (docState.regle) return `regle:${docState.libelle}`;
  if (docState.suiviFichiers) return 'discret:fichiers';
  return `actif:${docState.nature || ''}`;
}

export function refreshPillsDocuments(tid, lines) {
  const sig = threadDocsSignature(lines);
  if (threadDocs.tid === tid && threadDocs.sig === sig) return;
  threadDocs = { tid, index: indexThreadDocuments(lines), sig };
  for (const el of $$('.messages .msg-sys.evt-document')) {
    const mid = Number(el.dataset.mid);
    const m = msgsById.get(mid);
    if (!m || m.thread_id !== tid) continue;
    const status = pillStatusKey(pillDocumentState(m));
    if ((el.dataset.docStatut || '') === status) continue;
    const fusIds = el.dataset.fus ? el.dataset.fus.split(',').map(Number) : [mid];
    const members = fusIds.map((id) => msgsById.get(id)).filter(Boolean);
    const group = members.length > 1 ? mergeEvents(members)[0] : { m, membres: [m], rendu: eventRendering(m) };
    el.replaceWith(pillEl(group));
  }
}

// The threads where the content of hidden messages is shown (`?masques=true`), the messages
// hidden just now here (their line carries "Cancel"), and the threads where the human takes
// part ("Erase" is only offered to them: the server refuses otherwise).
const seenHidden = new Set();
const hereHidden = new Set();
const participationList = new Map();
const openThreads = new Map();

export function viewHidden(tid) { return seenHidden.has(tid); }
/** The read parameter of a thread's messages: `&hidden=true` in the hidden view. */
export function hiddenParam(tid) { return seenHidden.has(tid) ? '&hidden=true' : ''; }
/** Shows or hides the content of the hidden ones of the thread; thread.js and documents.js
   reread. */
function toggleHidden(tid) {
  if (seenHidden.has(tid)) seenHidden.delete(tid); else seenHidden.add(tid);
  window.dispatchEvent(new CustomEvent('agora:masques', { detail: { tid } }));
}
/** thread.js sets it when a thread opens. */
export function recordParticipation(tid, yes, open = false) {
  participationList.set(tid, !!yes);
  openThreads.set(tid, !!open);
}

function replyable(m) {
  return canQuickReply(m, {
    participating: participationList.get(m && m.thread_id) === true,
    open: openThreads.get(m && m.thread_id) === true,
  });
}

function triggerQuickReply(m) {
  window.dispatchEvent(new CustomEvent('agora:repondre-message', { detail: { tid: m.thread_id, message: m } }));
}

function quickReplyButton(m) {
  const who = authorName(m.author);
  const tip = tp('msg.reply_tip', { nom: who });
  const b = h('button', {
    class: 'msg-reply-b',
    type: 'button',
    text: '↩',
    title: tip,
    'aria-label': tip,
  });
  b.addEventListener('click', (ev) => {
    ev.stopPropagation();
    triggerQuickReply(m);
  });
  return b;
}

/**
 * The messages of the thread, at the top of the box, oldest to newest. `ancre` (a message id
 * targeted by `/threads/<N>#m<id>`, first load only) makes pages be read up to it; not found,
 * the thread opens as without an anchor: only the first page shows, a discreet line will say
 * so (thread.js).
 *
 *  The page is mounted in slices, the end first; `entier` (or an anchor) mounts it at once.
 */
export async function loadMessages(t, box, before, anchor, isStale, integer) {
  const abandoned = () => (isStale ? isStale() : false) || (!!before && !box.isConnected);
  if (!t.last_message_id) {
    if (!abandoned()) box.appendChild(h('div', { class: 'empty', text: tp('msg.no_message') }));
    return;
  }
  const cursor = before || t.last_message_id + 1;
  let page;
  try {
    page = await api('GET', `/api/v3/threads/${t.id}/messages?limit=50&before=${cursor}${hiddenParam(t.id)}`);
  } catch (e) {
    if (abandoned()) return;
    if (e.status !== 401) box.appendChild(errorBox(e));
    return;
  }
  if (abandoned()) return;
  // The search for the anchor: the previous page until it is covered. A read failure lets
  // the thread open on what has already come.
  const pages = [page];
  rememberMessagePageRefs(page);
  let found = null;
  if (anchor) {
    for (let readOnes = 1; ; readOnes++) {
      const step = anchorStep(page, anchor, readOnes);
      if (step.verdict === 'trouve') { found = step.message; break; }
      if (step.verdict === 'fin') break;
      let following;
      try {
        following = await api('GET', `/api/v3/threads/${t.id}/messages?limit=50&before=${step.cursor}${hiddenParam(t.id)}`);
      } catch (e) { break; }
      if (abandoned()) return false;
      if (!following.items || !following.items.length) break;
      rememberMessagePageRefs(following);
      pages.push(following);
      page = following;
    }
    if (!found) {
      if (before) return false;
      pages.length = 1;
    }
  }
  if (abandoned()) return false;
  // Oldest to newest, composer at the bottom; "Earlier messages" at the top loads the
  // previous page above.
  const items = chronological(pages);
  items.forEach((m) => msgsById.set(m.id, m));
  const frag = document.createDocumentFragment();
  const oldMore = items[0];
  if (pages[pages.length - 1].has_more && oldMore) {
    const btn = h('button', { class: 'load-more', type: 'button', text: tp('msg.earlier_messages'),
      onclick: () => { btn.remove(); loadMessages(t, box, oldMore.id, null, isStale); } });
    frag.appendChild(btn);
  }
  // The end of the page right away, the rest above, one slice per frame: `marque` holds its
  // place.
  const renders = rendersOf(items, msgsById);
  let remainder = renders.length;
  const take = (setting) => {
    const r = slice(remainder, (i) => renders[i](), () => performance.now(), setting);
    remainder = r.debut;
    return r.elements;
  };
  const firstOnes = take(integer || anchor ? EVERYTHING : SLICE);
  const mark = remainder ? document.createComment('montage') : null;
  if (mark) frag.appendChild(mark);
  frag.append(...firstOnes);
  // Earlier pages arrive above what is being read: the thread window keeps the reading in
  // sight. When loading earlier pages for an in-thread anchor jump, replace any existing
  // "Earlier messages" button at the top first.
  const window = before ? box.closest('.thread-stream') : null;
  const beforeValue = window ? window.scrollHeight : 0;
  if (before && anchor) {
    const existingBtn = box.querySelector(':scope > .load-more');
    if (existingBtn) existingBtn.remove();
  }
  box.insertBefore(frag, box.firstChild);
  if (window) window.scrollTop = topAfterAppend(window.scrollTop, beforeValue, window.scrollHeight);
  // The ```mermaid blocks of the loaded page ("Earlier messages" in particular; on the first
  // load the box is still outside the DOM and the opening pass of the thread will take them
  // once connected).
  renderMermaid();
  if (mark) mountLeRest(box, mark, () => remainder, take);
  return !!found;
}

/**
 * The following slices of a page, above the first: whoever reads the end stays there,
 * whoever scrolled up does not move. Thread left (box disconnected), we stop. A hidden tab
 * resumes when it comes back.
 */
function mountLeRest(box, mark, remainder, take) {
  const schedule = () => requestAnimationFrame(() => setTimeout(next, 0));
  function next() {
    if (!box.isConnected || !mark.isConnected) return;
    const window = box.closest('.thread-stream');
    const top = window ? window.scrollTop : 0;
    const beforeValue = window ? window.scrollHeight : 0;
    mark.after(...take(SLICE));
    if (window) {
      window.scrollTop = window.__colle ? window.scrollHeight
        : topAfterAppend(top, beforeValue, window.scrollHeight);
    }
    renderMermaid();
    if (remainder()) schedule(); else mark.remove();
  }
  schedule();
}

/**
 * The messages (oldest to newest) as thread elements; lone attachments of the same author
 * that follow one another make a single line (attachments-pure.js `regrouper`); event sequences
 * that make a single thing, a single pill (events-pure.js `fusionnerEvenements`); a
 * withdrawn request renders ONE reduced card in its place, which reads the withdrawal of its
 * line wherever it is, and the line that has its card in the page is no longer rendered
 * (events-pure.js `retraitsDePage`).
 */
export function elementsOf(items, byId) {
  return rendersOf(items, byId).map((render) => render());
}

/**
 * The grouping of `elementsOf` without the rendering: one function per element, called when
 * its slice mounts; it then rereads the message in `byId`, which the heartbeat may have
 * refreshed in between.
 */
function rendersOf(items, byId) {
  // Hide legacy duplicate carrier bubbles whose attachments are already in a deck and
  // file-addition pills for draft documents before merging events, so interleaved
  // file-addition pills become consecutive and collapse cleanly.
  const filtered = (items || []).filter((m) => !isDeckCarrierBubble(m) && !isDraftFilePill(m, pillDocumentState(m)));
  // Render-time grouping: merge a human carrier message into a following text message from
  // the same author within 90 seconds so it renders as one single bubble.
  const visible = groupHumanCarriers(filtered);
  // Lone attachments that follow one another group here as at live arrival
  // (`addMessage`): event fusion leaves them each on its own (a normal message closes
  // any group), `suiteDe` gathers them; a pill or another message in between cuts the
  // sequence, as the last child of the thread does live.
  const groups = [];
  for (const g of mergeEvents(visible)) {
    const last = groups[groups.length - 1];
    if (last && !last.rendu && !g.rendu && !isStandaloneCarrier(last.m) && !isStandaloneCarrier(g.m)
      && continuationOf(last.membres[last.membres.length - 1], g.m)) {
      last.membres.push(...g.membres);
      continue;
    }
    groups.push(g);
  }
  const { valeurs: values, absorbees: absorbed } = pageWithdrawals(groups);
  return groups.filter((g) => !absorbed.has(g.m.id)).map((g) => () => {
    if (g.rendu && g.rendu.demande) {
      return messageEl(g.rendu.demande, byId, null,
        { qui: g.rendu.quiRetire, raison: g.rendu.raison });
    }
    if (!g.rendu && g.m.kind === 'request' && g.m.removed_at && values.has(g.m.id)) {
      return messageEl(g.m, byId, null, values.get(g.m.id));
    }
    if (g.rendu) return pillEl(g);
    const fresh = byId.get(g.m.id);
    const target = fresh && g.m._mergedFiles
      ? { ...fresh, _mergedFiles: g.m._mergedFiles, _mergedCarrierIds: g.m._mergedCarrierIds }
      : (fresh || g.m);
    return messageEl(target, byId, g.membres.length > 1 ? g.membres : null);
  });
}

/**
 * Adds the new message `m` at the bottom of `box` (the thread heartbeat), but always BEFORE
 * any local-first bubbles still in flight (`data-local-id`) and before any already
 * reconciled server message of a higher id: chronological order stays exact and nothing is
 * duplicated.
 */
export function addMessage(box, m) {
  if (isDeckCarrierBubble(m) || isDraftFilePill(m, pillDocumentState(m))) return null;
  const existing = m && typeof m.id === 'number' ? box.querySelector(`.msg[data-mid="${m.id}"], .msg-sys[data-mid="${m.id}"]`) : null;
  if (existing) {
    const fresh = messageEl(m, msgsById);
    existing.replaceWith(fresh);
    return fresh;
  }
  const localFirst = box.querySelector(':scope > [data-local-id]');
  let largeMoreNext = null;
  if (m && typeof m.id === 'number') {
    for (const candidate of box.querySelectorAll(':scope > .msg[data-mid], :scope > .msg-sys[data-mid]')) {
      if (Number(candidate.dataset.mid) > m.id) { largeMoreNext = candidate; break; }
    }
  }
  const pointInsertion = largeMoreNext || localFirst || null;

  if (m.kind === 'system') {
    if (!pointInsertion) return addEvent(box, m);
    const elSys = messageEl(m, msgsById);
    box.insertBefore(elSys, pointInsertion);
    return elSys;
  }
  // Live 90-second carrier merge: if the previous element is a standalone human file capsule
  // from the same author within 90 s, attach its file(s) onto this text message.
  if (!pointInsertion) {
    const last = box.lastElementChild;
    if (last && last.classList && last.classList.contains('msg-file-capsule') && last.dataset.mid) {
      const prevMsg = msgsById.get(Number(last.dataset.mid));
      if (prevMsg && canMergeCarrierIntoText(prevMsg, m)) {
        const merged = {
          ...m,
          _mergedFiles: [...messageFiles(prevMsg), ...messageFiles(m)],
          _mergedCarrierIds: [prevMsg.id],
        };
        const el = messageEl(merged, msgsById);
        last.replaceWith(el);
        return el;
      }
    }
  }
  // The user's answer arrives: the question it targets is redrawn, answered (as a withdrawal
  // reduces its own), so it loses its answer controls.
  if (m.reply_to != null && m.author && m.author.agent_type === HUMAN_TYPE) {
    if (m.id != null) msgsById.set(m.id, m);
    const question = msgsById.get(m.reply_to);
    if (question && question.kind === 'request' && !question.removed_at) {
      const q = answeredQuestion(question, m);
      msgsById.set(q.id, q);
      const card = box.querySelector(`[data-mid="${q.id}"]`);
      if (card && card.matches('.msg.request')) card.replaceWith(messageEl(q, msgsById));
    }
  }
  if (!pointInsertion) {
    const last = box.lastElementChild;
    const ids = last && last.matches('.msg') && last.dataset.mid
      ? (last.dataset.groupe || last.dataset.mid).split(',').map(Number) : null;
    const next = ids ? ids.map((id) => msgsById.get(id)) : null;
    if (next && next.every(Boolean) && continuationOf(next[next.length - 1], m)) {
      const el = messageEl(next[0], msgsById, [...next, m]);
      last.replaceWith(el);
      return el;
    }
  }
  const el = messageEl(m, msgsById);
  if (pointInsertion) box.insertBefore(el, pointInsertion);
  else box.appendChild(el);
  return el;
}

/**
 * The name of an author, readable: a human by their name (their displayed name); a session
 * by its role if set, else its tool; the repository in small next to it. Session code and
 * handle stay in a tooltip: they say nothing to the user.
 */
export function authorName(a) {
  return doSessionName(a);   // a single name, everywhere
}

/**
 * The name of the target of a "for": the session by its name (role, else code), else the
 * agent.
 */
function forName(p) {
  return doSessionName(p);
}
function forTitle(p) {
  return sessionAddress(p);
}

/** The tooltip of the "external" badge: who, and from which team. */
function titleExternal(e) {
  const who = [e.name || '?', e.team].filter(Boolean).join(', ');
  return tp('msg.external_tip', { qui: who });
}

function msgHead(m, deleteBtn) {
  const a = m.author;
  const human = a && a.agent_type === HUMAN_TYPE;
  const col = a && a.session_code ? sessionStyle(a.session_code, a.repo) : null;
  const showLentOwner = !human && a && (a.session_role || shouldAppendOwner(a));
  const lentOwner = showLentOwner ? participantOwnerLabel(a, null) : null;
  // The name of the session alone (role, else code) in the color of the session; full
  // address and path "machine › repository › tool" on hover.
  const titleText = a ? (human ? (a.handle || authorName(a)) : [sessionAddress(a), identText(a)].filter(Boolean).join('\n')) : null;
  return h('div', { class: 'msg-head' },
    h('div', { class: 'msg-who', title: titleText },
      col ? h('span', { class: 'sess-dot', style: col, 'aria-hidden': 'true' }) : null,
      human || !a || !a.session_code ? h('span', { class: 'msg-name', text: authorName(a) })
        : h('span', { class: 'msg-name', style: col, text: doSessionName(a) }),
      lentOwner ? h('span', { class: 'msg-lent', text: tp('disp.lent_by', { qui: lentOwner }) }) : null,
      // "for nexus": the agent of the thread that the message designates, discreet, next to
      // the author, the handle in a tooltip.
      // A session, by its name (role, else code).
      m.for ? h('span', { class: 'msg-for', title: forTitle(m.for),
        text: tp('msg.for_x', { nom: forName(m.for) }) }) : null,
      // A message from another owner (a user, or their agent): information, not a filter.
      // The style of `.tag.op`.
      // Not for a human: a colleague of the organization is not "external" on screen (the
      // reading agent keeps the mention).
      m.external && !human ? tag(tp('msg.external'), 'op externe', titleExternal(m.external)) : null,
      // A gateway guest: no account, this thread only.
      a && (a.agent_type === 'invite' || a.agent_type === 'guest') ? h('span', { class: 'msg-guest', text: tp('msg.guest'), title: tp('msg.guest_tip') }) : null,
      m.kind === 'request' ? (announcementOf(m)
        ? tag(tp(withdrawnOf(m) ? 'msg.announcement_withdrawn' : 'msg.announcement'), 'qtag annonce')
        : tag(tp(withdrawnOf(m) ? 'msg.question_withdrawn' : 'msg.question'), 'qtag')) : null),
    h('span', { class: 'msg-time', title: `#${m.id}`, text: when(m.created_at) }),
    deleteBtn || null);
}

// -- announcement
// ----------------------------------------------------------------------------

/** The `announcement` block of a request targeting the whole team, else null. */
export function announcementOf(m) {
  return (m && m.request && m.request.announcement) || null;
}

/**
 * Is the request withdrawn by its author? The server's `removed_at` field (m.*), the time of
 * the withdrawal.
 */
export function withdrawnOf(m) {
  return !!(m && m.removed_at);
}

/**
 * The text of the state of an announcement: "to take", or "taken by <name>" (a user's
 * displayed name, else the session's).
 */
export function stateAnnouncement(a) {
  if (!a || a.state !== 'taken') return tp('msg.to_take');
  const who = a.taken_by || {};
  const name = who.display_name || (who.session_id != null ? doSessionName(who) : who.name);
  return tp('msg.taken_by', { nom: name || '?' });
}

/**
 * The line of an announcement under the message: the targeted team, the state, and the
 * action: "I'll take it" when open, "I give it back" if the take is mine. The server decides
 * (single take, team member); a refusal shows under the line, the state received replaces
 * the message in place.
 */
function questionOptionTexts(m) {
  if (!m || m.kind !== 'request') return null;
  const opts = (m.request && Array.isArray(m.request.options) && m.request.options.length)
    ? m.request.options
    : (Array.isArray(m.options) && m.options.length ? m.options : null);
  if (!opts) return null;
  return opts.map((o) => (typeof o === 'string' ? o : (o && (o.label || o.text || o.title)) || String(o)).trim());
}

function matchReplyOptions(content, optTexts) {
  const matched = new Set();
  if (!content || !optTexts || !optTexts.length) return { matched, pure: false };
  const raw = String(content).trim();
  if (!raw) return { matched, pure: false };
  const parts = raw.split(/\s+—\s+|\n+/).map((s) => s.trim()).filter(Boolean);
  let allPartsMatched = parts.length > 0;
  for (const part of parts) {
    const idx = optTexts.findIndex((t) => t === part);
    if (idx >= 0) {
      matched.add(idx);
    } else {
      allPartsMatched = false;
    }
  }
  if (matched.size === 0) {
    for (let i = 0; i < optTexts.length; i++) {
      if (optTexts[i] && raw.includes(optTexts[i])) matched.add(i);
    }
  }
  return { matched, pure: allPartsMatched && matched.size > 0 };
}

function selectedOptionsForQuestion(m, byId) {
  const optTexts = questionOptionTexts(m);
  const chosen = new Set();
  if (!optTexts || !byId) return chosen;
  for (const cand of byId.values()) {
    if (!cand || cand.reply_to !== m.id || cand.deleted_at || cand.hidden_at) continue;
    const { matched } = matchReplyOptions(cand.content, optTexts);
    for (const idx of matched) chosen.add(idx);
  }
  return chosen;
}

function isPureChoiceReply(m, byId) {
  if (!m || m.kind !== 'message' || !m.reply_to || !byId) return false;
  const parent = byId.get(m.reply_to);
  const optTexts = questionOptionTexts(parent);
  if (!optTexts) return false;
  return matchReplyOptions(m.content, optTexts).pure;
}

/**
 * Read-only options list for a question message: shown to non-targeted humans
 * and to everyone once answered, highlighting chosen option(s) strongly.
 * Automatically hidden via CSS when the interactive `.pt-q-thread` form is
 * mounted on `.msg.attend`.
 */
function requestOptionsEl(m, byId) {
  const optTexts = questionOptionTexts(m);
  if (!optTexts) return null;
  const reco = (m.request && typeof m.request.recommended === 'number')
    ? m.request.recommended
    : (typeof m.recommended === 'number' ? m.recommended : -1);
  const chosen = selectedOptionsForQuestion(m, byId);
  const answered = chosen.size > 0;
  return h('div', { class: 'msg-options-ro' + (answered ? ' answered' : ''), role: 'list' },
    optTexts.map((label, i) => {
      const isReco = reco === i;
      const isChosen = chosen.has(i);
      return h('div', { class: 'msg-opt-ro' + (isChosen ? ' chosen' : '') + (isReco ? ' reco' : ''), role: 'listitem' },
        h('span', { class: 'msg-opt-k', text: isChosen ? '✓' : String.fromCharCode(65 + i) }),
        h('span', { class: 'msg-opt-t' }, refNodes(label)),
        isReco ? h('span', { class: 'msg-opt-reco', text: tp('pt.recommended_badge') }) : null);
    }));
}

function announcementEl(m) {
  const a = announcementOf(m);
  if (!a) return null;
  const team = (a.team && a.team.name) || tp('msg.the_team');
  const status = h('div', { class: 'msg-announcement-stat' });
  const action = (filePath, label) => {
    const b = h('button', { class: 'btn small', type: 'button', text: label });
    b.addEventListener('click', async () => {
      b.disabled = true;
      clear(status);
      try {
        const out = await api('POST', `/api/v3/ui/requests/${m.id}/${filePath}`);
        const fresh = { ...m, request: { ...m.request, announcement: out.announcement } };
        msgsById.set(m.id, fresh);
        const old = document.querySelector(`.msg[data-mid="${m.id}"]`);
        if (old) old.replaceWith(messageEl(fresh, msgsById));
      } catch (e) {
        b.disabled = false;
        if (e.status !== 401) status.appendChild(errorBox(e));
      }
    });
    return b;
  };
  const taken = a.state === 'taken';
  return h('div', { class: 'msg-announcement' + (taken ? ' taken' : '') },
    h('span', { class: 'msg-annonce-x' },
      tp('msg.announcement_to_team', { equipe: team }),
      h('strong', { text: stateAnnouncement(a) })),
    !taken ? action('take', tp('msg.i_take')) : a.mine ? action('release', tp('msg.i_release')) : null,
    status);
}

/**
 * "↩ in reply to « excerpt »": the excerpt is only known if the targeted message is loaded
 * in the page, otherwise its number.
 */
function replyLine(m, byId) {
  const t = byId.get(m.reply_to);
  if (!t) return h('div', { class: 'msg-reply' }, tp('msg.reply_to_n', { n: m.reply_to }));
  // As plain text, and an attachment's agents line said as "Image: name".
  const ex = readableExcerpt(t.content);
  return h('div', { class: 'msg-reply', title: `#${m.reply_to}` }, tp('msg.reply_to'),
    h('strong', { text: authorName(t.author) }), tp('msg.colon'),
    h('span', { class: 'msg-reply-x', text: ex.length > 140 ? ex.slice(0, 139) + '…' : ex }));
}

/**
 * "On the document « … »": the pill of a linked remark, above the message body, towards the
 * document layer in its thread: same link as the Documents card. The old "While looking at…"
 * prefixes remain text: the pill only lives on `regarde_doc`.
 */
function pillDoc(m) {
  const title = m.viewed_doc_title || `#${m.viewed_doc}`;
  return h('a', { class: 'doc-ref', href: `/threads/${m.thread_id}/doc/d${m.viewed_doc}`,
    title: tp('msg.see_doc_n', { n: m.viewed_doc }) },
    h('span', { class: 'doc-ref-t' }, tp('msg.on_the_document'), h('strong', { text: tp('ev.quoted', { texte: title }) })),
    h('span', { class: 'doc-sign lire', text: tp('msg.to_read') }));
}

/**
 * The discreet acknowledgement of a user message: "pending", "delivered" (at least one
 * recipient has taken it: it waits in its box), "delivered · agent busy" (that recipient is
 * at work and reads it later), "delivered · read" (it entered a recipient's
 * context). Nothing without data: an older message, a mute API.
 */
export function deliveryEl(d) {
  if (!d) return null;
  const key = d.lu ? 'read' : !d.remis ? 'wait' : d.busy ? 'busy' : 'done';
  const state = tp(`msg.dlv_${key}`);
  const title = tp(`msg.dlv_${key}_tip`);
  return h('div', { class: 'msg-dlv' + (d.lu ? ' lu' : d.remis ? ' delivered' : ''),
    title: title, text: state });
}

// -- Agora events as pills -----------------------------------------------------------------
//
// Each event (opening, spawn, session end…) carries its data (`event`, `event_data`): the
// readable sentence is built on the interface side (events-pure.js), a pill centered on a
// thin line, a line icon per family, the time at the end. Sequences that make a single thing
// (spawn → spawned → entry; end requested → done → leaving the thread) merge into a single
// pill; a failure stays a line of its own, amber. Technical addresses and action numbers
// stay in the server's text: the "detail" button unfolds them.

const NS_SVG = 'http://www.w3.org/2000/svg';

/**
 * The strokes of the event icons (24 × 24, line style), one per family: that of those of the
 * thread panel (thread.js): wake-up, scales and info are reused as they are.
 */
const EVENT_STROKES = {
  arrivee: ['M4 12h15', 'M13.5 6.5 19.5 12l-6 5.5'],
  sortie: ['M14.5 4.5V4A1.5 1.5 0 0 0 13 2.5H6.5A1.5 1.5 0 0 0 5 4v16a1.5 1.5 0 0 0 1.5 1.5H13a1.5 1.5 0 0 0 1.5-1.5V21',
    'M9.5 12h11', 'M17 8.5 20.5 12 17 15.5'],
  echec: ['M12 4 2.8 19.5h18.4z', 'M12 10v4.6', 'M12 17.4v.4'],
  document: ['M7 3.5h7l4 4v13H7z', 'M14 3.5V8h4', 'M10 12.5h5M10 16h5'],
  reveil: ['M12 6a7 7 0 1 1 0 14 7 7 0 0 1 0-14Z', 'M12 9.5V13l2.5 2M5 4 2.5 6.5M19 4l2.5 2.5'],
  fermeture: ['M12 3a9 9 0 1 1 0 18 9 9 0 0 1 0-18Z', 'M9.5 9.5l5 5M14.5 9.5l-5 5'],
  question: ['M12 3a9 9 0 1 1 0 18 9 9 0 0 1 0-18Z', 'M9.6 9.3a2.5 2.5 0 1 1 3.4 2.3c-.7.3-1 .8-1 1.6',
    'M12 16.6v.4'],
  mandat: ['M12 4v16M7 20h10M5 8h14M5 8l-2.5 6a3 3 0 0 0 5 0zM19 8l-2.5 6a3 3 0 0 0 5 0z'],
  secret: ['M5.5 11h13a1.5 1.5 0 0 1 1.5 1.5v7a1.5 1.5 0 0 1-1.5 1.5h-13A1.5 1.5 0 0 1 4 19.5v-7A1.5 1.5 0 0 1 5.5 11z',
    'M8 11V8a4 4 0 0 1 8 0v3'],
  fil: ['M6 21V3.5', 'M6 4.5h11.5l-3 4 3 4H6'],
  neutre: ['M12 3a9 9 0 1 1 0 18 9 9 0 0 1 0-18Z', 'M12 11v6M12 7.5v.5'],
};

/**
 * The line icon of an event family, text color; the tone tints it (green on arrival, purple
 * for a document, amber on failure).
 */
function eventIcon(family) {
  const svg = document.createElementNS(NS_SVG, 'svg');
  for (const [k, v] of [['viewBox', '0 0 24 24'], ['width', '15'], ['height', '15'],
    ['aria-hidden', 'true'], ['class', 'msg-sys-svg']]) svg.setAttribute(k, v);
  for (const d of EVENT_STROKES[family] || EVENT_STROKES.neutre) {
    const p = document.createElementNS(NS_SVG, 'path');
    for (const [k, v] of [['d', d], ['fill', 'none'], ['stroke', 'currentColor'], ['stroke-width', '1.7'],
      ['stroke-linejoin', 'round'], ['stroke-linecap', 'round']]) p.setAttribute(k, v);
    svg.appendChild(p);
  }
  return svg;
}

/**
 * The pill of an event group (`{m, membres, rendu}` of events-pure.js): icon, sentence
 * (the name that opens it in bold), links, time, on a line running to the edges. "detail"
 * unfolds the server text; a document or deck opens; the human's action on a block carries
 * its tag and "view" opens the deck.
 */
function pillEl(group) {
  const m = group.m;
  const r = group.rendu || eventRendering(m);
  const cls = `msg-sys fam-${r.famille}` + (r.ton ? ` ton-${r.ton}` : '')
    + (m.event ? ` evt-${m.event}` : '');
  const marks = { mid: String(m.id), fus: group.membres.map((x) => x.id).join(',') };
  const icon = h('span', { class: 'msg-sys-ic', 'aria-hidden': 'true' }, eventIcon(r.famille));
  // `qui` is the name that opens the sentence: in bold.
  const textValue = h('span', { class: 'msg-sys-x' },
    r.qui ? [h('b', { class: 'msg-sys-who', text: r.qui }),
      r.texte.startsWith(r.qui) ? r.texte.slice(r.qui.length) : null]
      : r.texte);
  const time = h('span', { class: 'msg-sys-t', text: when(m.created_at) });
  const detail = h('div', { class: 'msg-sys-detail', hidden: true },
    group.membres.map((x) => h('div', { class: 'msg-sys-detail-x', text: x.content })));
  const handoffMember = group.membres.find((x) => x.event_data && (x.event_data.handoff_id || x.event_data.relais_id));
  const handoffId = handoffMember ? Number(handoffMember.event_data.handoff_id || handoffMember.event_data.relais_id) : 0;
  let handoffNoteLoaded = false;
  const detailButton = h('button', { class: 'msg-sys-link', type: 'button',
    'aria-expanded': 'false', text: tp('msg.detail'),
    onclick: () => {
      detail.hidden = !detail.hidden;
      detailButton.setAttribute('aria-expanded', String(!detail.hidden));
      if (!detail.hidden && handoffId > 0 && !handoffNoteLoaded) {
        handoffNoteLoaded = true;
        const noteBox = h('div', { class: 'msg-sys-detail-note msg-body doc-body', text: tp('gs.loading_lower') });
        detail.appendChild(noteBox);
        api('GET', `/api/v3/ui/handoffs/${handoffId}/handoff-note`).then((res) => {
          clear(noteBox);
          const noteText = (res && (res.body || res.handoff_note)) || '';
          noteBox.append(...(noteText
            ? renderText(noteText)
            : [h('span', { class: 'faint', text: tp('gs.note_not_yet') })]));
        }).catch((e) => {
          if (e.status !== 401) clear(noteBox).appendChild(errorBox(e));
        });
      }
    } });
  // The opening of a document or deck leads to the document, in the Documents view
  // (documents.js listens); the sign ("to decide") stays beside the sentence. The human's
  // action on a block opens the deck too ("view"). Their remark on a whole document, "view"
  // towards the document.
  const opensDoc = isArchiveLine(m) || isPinLine(m) || isDeckLine(m) || isDepositLine(m);
  const opensBlock = isBlockLine(m);
  const opensRemark = isDocumentRemarkLine(m);
  const opensPendingInvite = m.event === 'invite_pending'
    && isPendingInviteForCurrentUser(m.event_data, getCurrentUser());
  const link = opensPendingInvite
    ? h('a', { class: 'msg-sys-link', href: '/for-you', text: tp('ev.open_pending_invite') })
    : opensDoc || opensBlock || opensRemark
      ? h('button', { class: 'msg-sys-link', type: 'button',
        text: (opensBlock || opensRemark) ? tp('msg.see') : tp('msg.open'),
        title: (isDeckLine(m) || opensBlock) ? tp('msg.open_deck') : tp('msg.open_doc'),
        onclick: () => window.dispatchEvent(new CustomEvent(
          // The human's remark targets a review deck (the number carried by its line): the
          // travail layer, like a deck. The human's feedback on a block too (its "view" opens
          // the deck: the carried number is that of documents_travail).
          (isDeckLine(m) || opensRemark || opensBlock
            || ((isArchiveLine(m) || isPinLine(m)) && m.event_data.travail))
            ? 'agora:travail' : 'agora:document',
          { detail: { tid: m.thread_id, message: m } })) })
      : detailButton;
  // The expected actions (new doc, deck or files to decide) and incidents (credit exhausted,
  // spawn/end failure, cold closing) stand out of the system noise as a centered
  // double-decker pill with a light dot, full title on the 2nd line and a pill button. If
  // the document/deck is already decided, filed, read or archived, it drops back to a
  // discreet pill (Level 3).
  const docState = pillDocumentState(m);
  if (m.event === 'document') {
    marks.docStatut = pillStatusKey(docState);
  }
  const effectiveMsg = r.mergedData ? { ...m, event_data: r.mergedData } : m;
  const level = classifyEvent(effectiveMsg, docState);
  // The badge states "to read" or "to decide": decided from the source data, never by
  // comparing the translated text (which would only match in French).
  const eventNature = (level && level.nature) || (m.event_data && m.event_data.nature) || (docState && docState.nature) || null;
  const signDecide = eventNature
    ? eventNature !== 'read'
    : threadLineSign(m) === tp('msg.to_decide');
  const textSign = eventNature
    ? (eventNature === 'read' ? tp('msg.to_read') : tp('msg.to_decide'))
    : threadLineSign(m);
  const eventRound = (level && level.round) || (m.event_data && Number(m.event_data.round) > 1 ? Number(m.event_data.round) : null);
  const roundBadge = eventRound
    ? h('span', { class: 'doc-sign round', text: tp('docs.round_n', { n: eventRound }) })
    : null;
  if (level) {
    link.className = 'msg-sys-cta';
    const clsC = `${cls} msg-sys-c niv-${level.niveau}`;
    // On a deposited document/deck not yet decided (`action`), always show the date AND time
    // (`DD/MM HH:MM`).
    const actionTime = level.niveau === 'action' && opensDoc
      ? h('span', { class: 'msg-sys-t', text: timeDateWhen(m.created_at) })
      : time;
    const line1 = h('span', { class: 'msg-sys-l1' },
      level.qui ? h('b', { class: 'msg-sys-who', text: level.qui }) : null,
      level.qui ? ' ' : null,
      level.action,
      opensDoc && !(m.event_data && m.event_data.retours) ? h('span', {
        class: `doc-sign ${signDecide ? 'trancher' : 'lire'}`,
        text: textSign }) : null,
      roundBadge,
      actionTime);
    const line2 = level.sousTitre ? h('span', { class: 'msg-sys-l2', text: level.sousTitre }) : null;
    const attIds = Array.isArray(level.attachmentIds) ? level.attachmentIds : [];
    let thumbStrip = null;
    if (attIds.length) {
      const shown = attIds.slice(0, 4);
      const extra = attIds.length - shown.length;
      const thumbs = shown.map((attId) => {
        const img = h('img', { class: 'msg-sys-thumb-img', alt: '', loading: 'lazy' });
        thumbnail(m.thread_id, attId, 's').then((url) => { img.src = url; }).catch(() => { img.remove(); });
        return h('span', { class: 'msg-sys-thumb' }, img);
      });
      thumbStrip = h('span', { class: 'msg-sys-thumbs' },
        ...thumbs,
        extra > 0 ? h('span', { class: 'msg-sys-thumbs-more', text: `+${extra}` }) : null);
    }
    return h('div', { class: clsC, dataset: marks, role: 'note' },
      h('span', { class: 'msg-sys-rang' },
        h('span', { class: 'msg-sys-pill pill-c' },
          h('span', { class: 'msg-sys-dot', 'aria-hidden': 'true' }),
          h('span', { class: 'msg-sys-stack' }, line1, line2, thumbStrip),
          link)),
      detail);
  }
  const discreetSign = docState && docState.regle
    ? { cls: docState.classe, texte: docState.libelle }
    : { cls: threadLineSign(m) === tp('msg.to_decide') ? 'trancher' : 'lire',
      texte: threadLineSign(m) };
  return h('div', { class: cls, dataset: marks, role: 'note' },
    h('span', { class: 'msg-sys-rang' },
      h('span', { class: 'msg-sys-pill' },
        icon, textValue,
        // The label of the decision ("Retenue", the label of the chosen choice), beside the
        // sentence.
        r.libelle ? h('span', { class: 'doc-sign msg-sys-tag', text: r.libelle }) : null,
        opensDoc && !(m.event_data && m.event_data.retours) ? h('span', {
          class: `doc-sign ${discreetSign.cls}`,
          text: discreetSign.texte }) : null,
        roundBadge,
        receivedBy(m) ? h('span', { class: 'msg-sys-received', text: receivedBy(m), title: delivery(m) }) : null,
        link,
        m.event_data && m.event_data.retours && m.event_data.detail ? detailButton : null,
        time)),
    detail);
}

/**
 * The pill of an event that just arrived (the thread heartbeat): it joins the pill above
 * when together they make a single thing (the arrival of a spawned session, the end of a
 * session); a withdrawn request reduces the card it targets, which keeps its place. Returns
 * the placed element.
 */
function addEvent(box, m) {
  if (m.event === 'request_withdrawn') {
    const aimed = m.event_data ? m.event_data.demande : null;
    let question = aimed != null ? msgsById.get(Number(aimed)) : null;
    // The question in memory dates from before the withdrawal: set the line's withdrawal on
    // it (what the server writes in the question), otherwise the rendered card stays full,
    // only reduced on reload.
    if (question) {
      question = withdrawnQuestion(question, m);
      msgsById.set(question.id, question);
    }
    const card = question ? box.querySelector(`[data-mid="${aimed}"]`) : null;
    if (question && card && (card.matches('.msg.retiree') || card.matches('.msg.request'))) {
      // The card keeps its place, reduced: it reads the withdrawal of the line that just
      // arrived (who, reason); the separate pill does not exist.
      const g = mergeEvents([question, m])[0];
      const el = messageEl(question, msgsById, null,
        { qui: g.rendu.quiRetire, raison: g.rendu.raison });
      card.replaceWith(el);
      return el;
    }
  }
  const last = box.lastElementChild;
  const ids = last && last.matches('.msg-sys') && last.dataset.fus
    ? last.dataset.fus.split(',').map(Number) : null;
  const members = ids && ids.every((id) => msgsById.get(id))
    ? ids.map((id) => msgsById.get(id)) : null;
  if (members) {
    const groups = mergeEvents([...members, m]);
    if (groups.length === 1 && groups[0].rendu) {
      const el = pillEl(groups[0]);
      last.replaceWith(el);
      return el;
    }
  }
  const el = pillEl({ m, membres: [m], rendu: eventRendering(m) });
  box.appendChild(el);
  return el;
}
/** The exit icon (a door, an arrow leaving it), line style. */
function outputIcon() {
  const svg = document.createElementNS(NS_SVG, 'svg');
  for (const [k, v] of [['viewBox', '0 0 16 16'], ['width', '16'], ['height', '16'],
    ['aria-hidden', 'true'], ['class', 'ic-depart']]) svg.setAttribute(k, v);
  for (const d of ['M9.5 3V2.5a1 1 0 0 0-1-1h-5a1 1 0 0 0-1 1v11a1 1 0 0 0 1 1h5a1 1 0 0 0 1-1V13',
    'M6.5 8h8', 'M12 5.5 14.5 8 12 10.5']) {
    const p = document.createElementNS(NS_SVG, 'path');
    for (const [k, v] of [['d', d], ['fill', 'none'], ['stroke', 'currentColor'], ['stroke-width', '1.4'],
      ['stroke-linejoin', 'round'], ['stroke-linecap', 'round']]) p.setAttribute(k, v);
    svg.appendChild(p);
  }
  return svg;
}

/**
 * The colors of whoever leaves: those of the thread if it carries their code (the same
 * register as their messages), else the color of their repository.
 */
function departureStyle(start) {
  const q = start.qui || {};
  if (q.code) return sessionStyle(q.code, q.repo);
  const c = startColor(start.slot, start.hex);
  return c ? `--sess:${c.sombre};--sess-light:${c.clair}` : null;
}

/**
 * The line of a departure in a preview ("For You"; the thread list no longer shows it):
 * icon, "X left the thread — reason: …", in the session's color.
 */
export function previewDepartureEl(start, cls) {
  return h('div', { class: 'departure-preview' + (cls ? ' ' + cls : ''), style: departureStyle(start),
    title: departureText(start) },
  h('span', { class: 'msg-departure-ic' }, outputIcon()),
  h('span', { class: 'departure-preview-x' }, h('b', { class: 'msg-departure-who', text: start.nom }),
    tp('msg.left_thread', { raison: start.raison ? ` — ${start.raison}` : '' })));
}

/**
 * The rendering of message `m`. `groupe`: the lone attachments that follow one another from
 * `m` (included): one line for all; the other messages keep their anchor in it
 * (`/threads/<N>#m<id>`). `retrait`: the values of the merged `demande_retiree` line (`{qui,
 * raison}`); a withdrawn request renders reduced (header, summary and withdrawal line);
 * "Unfold the question" reopens the whole card, "Hide" removes it for the human alone (in
 * THIS browser).
 */
export function messageEl(m, byId, group, withdrawal) {
  byId = byId || msgsById;
  // An event line is a pill, not a message, and so is a voluntary departure (no more
  // separate framed block).
  if (m.kind === 'system') return pillEl({ m, membres: [m], rendu: eventRendering(m) });
  const human = m.author && m.author.agent_type === HUMAN_TYPE;
  // Only MY human message sits on the right, without a badge, with "hide"; a colleague's
  // (author masked, `externe`) reads like the others, on the left.
  const mine = human && !(m.author.externe || m.author.external);
  const col = m.author && m.author.session_code
    ? sessionStyle(m.author.session_code, m.author.repo) : null;
  const lentOwner = !human && m.author ? participantOwnerLabel(m.author, null) : null;
  const cls = 'msg ' + m.kind + (mine ? ' mine' : '') + (lentOwner ? ' msg-lent-agent' : '');
  // The author's badge, in the color of their session, shown in the open thread only
  // (agora.css). A green ring when their session is working (activity.js follows it in
  // place).
  const sid = m.author && m.author.session_id != null ? m.author.session_id : null;
  const av = mine ? null : h('span', { class: 'msg-av' + (working(sid) ? ' act-on' : ''), 'aria-hidden': 'true',
    dataset: sid != null ? { s: String(sid) } : null, text: initials(authorName(m.author)) });
  if (m.deleted) {
    return h('div', { class: cls, style: col, dataset: { mid: m.id } }, av, msgHead(m),
      h('div', { class: 'msg-body msg-deleted',
        text: tp('msg.deleted_by', { qui: m.deleted_by || '—', quand: when(m.deleted_at), raison: m.deleted_reason || '' }) }));
  }
  // A hidden message keeps its place, on one line; in the hidden view, its content dimmed.
  const seen = !!m.hidden && viewHidden(m.thread_id);
  if (m.hidden && !seen) return hiddenLine(m);
  // A withdrawn question renders reduced, unless unfolded; it can also be hidden for the
  // human alone, in THIS browser.
  const withdrawn = withdrawnOf(m) && !(withdrawal && withdrawal.depliee);
  if (withdrawn) {
    if (locallyHiddenQuestion(m)) return hiddenQuestionLine(m);
    return retreatCardEl(m, byId, withdrawal, { cls, style: col, av, humain: mine });
  }
  // One only hides what one has written (the human lines); "Erase permanently…" applies to
  // any message. An older server: the former "delete", on human lines only.
  const del = m._local ? { bouton: null, panneau: null }
    : carriesHide(m) ? { bouton: menuMessage(m, mine), panneau: null }
      : mine ? deleteControl(m) : { bouton: null, panneau: null };
  const head = msgHead(m, del.bouton);
  const menuAnchor = del.bouton && del.bouton.parentNode === head ? del.bouton : null;
  // The "react" and quick-reply buttons in the header, before the ⋯ menu, shown when hovering the message.
  if (canReact(m)) head.insertBefore(reactButton(m), menuAnchor);
  if (replyable(m)) head.insertBefore(quickReplyButton(m), menuAnchor);
  const dataAttrs = m._local ? { localId: String(m.id) } : { mid: m.id };
  if (!human && m.author) {
    const bare = isExternalAgent(m.author)
      ? String(m.author.ref || m.author.name || '').toLowerCase()
      : String(m.author.name || (m.author.handle || '').split('@')[0] || '').toLowerCase();
    if (bare) dataAttrs.lentAgent = bare;
  }
  const localStateEl = m._local && m._etatLocal === 'envoi'
    ? h('div', { class: 'msg-dlv msg-dlv-local', text: tp('gs.sending_lower') })
    : null;
  if (isPureChoiceReply(m, byId)) {
    const parent = byId.get(m.reply_to);
    const optTexts = questionOptionTexts(parent) || [];
    const { matched } = matchReplyOptions(m.content, optTexts);
    const letters = [...matched].sort((a, b) => a - b).map((i) => String.fromCharCode(65 + i)).join(', ');
    const who = authorName(m.author);
    const fullText = String(m.content || '').trim();
    const shortText = fullText.length > 55 ? fullText.slice(0, 54) + '…' : fullText;
    const summary = letters ? `${who} — ✓ ${letters} · ${shortText}` : `${who} — ✓ ${shortText}`;
    const detail = h('div', { class: 'msg-sys-detail', hidden: true },
      h('div', { class: 'msg-sys-detail-x', text: fullText }));
    const detailBtn = fullText.length > 55 ? h('button', {
      class: 'msg-sys-link', type: 'button', 'aria-expanded': 'false', text: tp('msg.detail'),
      onclick: () => {
        detail.hidden = !detail.hidden;
        detailBtn.setAttribute('aria-expanded', String(!detail.hidden));
      },
    }) : null;
    return h('div', { class: 'msg-sys', dataset: { mid: m.id }, role: 'note' },
      h('span', { class: 'msg-sys-rang' },
        h('span', { class: 'msg-sys-pill' },
          h('span', { class: 'msg-sys-x', text: summary }),
          h('span', { class: 'msg-sys-t', text: when(m.created_at) }),
          detailBtn)),
      detail);
  }
  // Standalone carrier message (not merged into a following human text message within 90 s):
  // never render as a full chat bubble; show as a compact 1-line centered system capsule.
  if (isStandaloneCarrier(m)) {
    return carrierCapsuleEl(m);
  }
  const carriedFiles = messageFiles(m);
  const useLargeLegacy = !!(m.attachment && displayOf(m) === 'large' && !m._mergedFiles
    && !(Array.isArray(m.files) && m.files.length > 1));
  const useFilesBelow = !useLargeLegacy && carriedFiles.length > 0;
  const bodyText = (m.attachment || carriedFiles.length) ? noCarrierText(m.content) : m.content;
  // The fold threshold follows the width of the window, read each time a message is
  // rendered: 2,500 characters on desktop, 1,500 below (GH #406).
  const flipEligible = isSummaryFlipEligible(m, { viewer: getCurrentUser(), bodyText, width: window.innerWidth });
  const el = h('div', { class: cls + (seen ? ' msg-masque-seen' : '') + (m._local ? ' msg-local' : ''), style: col, dataset: dataAttrs }, av, head,
    seen ? hiddenHead(m) : null,
    m.reply_to ? replyLine(m, byId) : null,
    !flipEligible && m.summary ? h('div', { class: 'msg-summary' }, h('strong', { text: tp('msg.summary_colon') }), refNodes(m.summary)) : null,
    m.viewed_doc ? pillDoc(m) : null,
    useLargeLegacy ? attachmentEl(m) : null,
    // An entrusted secret: the masked text and the state, never the clear text.
    // The agents line of a carrier (`agora piece …`) is not shown to the human: name, size
    // and "Download" are on the attachment.
    m.secret ? secretEl(m)
      : flipEligible ? summaryFlipEl(m, bodyText)
        : (m.attachment || carriedFiles.length) ? (bodyText
          ? h('div', { class: 'msg-body' }, renderText(bodyText)) : null)
          : h('div', { class: 'msg-body' }, renderText(m.content)),
    useFilesBelow ? messageFilesEl(m, carriedFiles) : null,
    announcementEl(m),
    requestOptionsEl(m, byId),
    // Emoji reactions, as pills under the message.
    reactionsRow(m),
    m._local ? localStateEl : (mine ? deliveryEl(m.delivery) : null),
    (m.evidence || []).map(evidenceEl),
    m.secret_like && m.secret_like.length ? h('div', { class: 'msg-secret',
      text: tp('msg.published_despite_guard', { secrets: m.secret_like.join(', ') }) }) : null,
    del.panneau);
  // Long press on a phone.
  // "Copy the text" in the palette it opens.
  if (canReact(m)) {
    el.classList.add('rx-ok');
    longPress(el, m, messageText(m));
  }
  if (group && group.length > 1) {
    el.dataset.groupe = group.map((x) => x.id).join(',');
    el.append(...group.slice(1).map((x) => h('span', { class: 'msg-ancre', dataset: { mid: x.id }, 'aria-hidden': 'true' })));
  }
  return el;
}

// Session-scoped flip state for long agent messages with a summary (GH #42).
const summaryFlipStore = createSummaryFlipStore(
  typeof sessionStorage !== 'undefined' ? sessionStorage : null,
);

/** Crisp 14×14 card-flip icon (two opposing curved arrows). */
function flipIcon() {
  const svg = document.createElementNS(NS_SVG, 'svg');
  for (const [k, v] of [['viewBox', '0 0 16 16'], ['width', '14'], ['height', '14'],
    ['aria-hidden', 'true'], ['class', 'ic-flip']]) svg.setAttribute(k, v);
  for (const d of [
    'M3 6.5A5 5 0 0 1 12.2 4.5',
    'M12.5 2.5v2.5H10',
    'M13 9.5A5 5 0 0 1 3.8 11.5',
    'M3.5 13.5V11H6',
  ]) {
    const p = document.createElementNS(NS_SVG, 'path');
    for (const [k, v] of [['d', d], ['fill', 'none'], ['stroke', 'currentColor'],
      ['stroke-width', '1.4'], ['stroke-linecap', 'round'], ['stroke-linejoin', 'round']]) {
      p.setAttribute(k, v);
    }
    svg.appendChild(p);
  }
  return svg;
}

/**
 * The lazy renderings of a message subtree mounted after the render passes of its
 * callers: the full face of a summary card (built at unfolding), a withdrawn question
 * reopened. A pass is asked for only if the subtree carries the block waiting for it:
 * the maths pass loads its bundle before looking for carriers, so a message without a
 * formula must never call it.
 */
function renderLazyBlocks(root) {
  if (root.querySelector('.mermaid-block[data-mcode]')) renderMermaid();
  if (root.querySelector('[data-kmath]')) renderMaths();
}

/**
 * Renders a long agent message with a summary (over 1,500 characters, 2,500 on desktop) as
 * a flippable card:
 * summary face by default, replaced by the full rendered message on click or Enter/Space,
 * and flipped back on another click (state kept for the session in `summaryFlipStore`).
 */
function summaryFlipEl(m, bodyText) {
  let expanded = summaryFlipStore.isExpanded(m.id);
  let fullFace = null;
  let animating = false;

  const summaryFace = h('div', { class: 'msg-flip-face msg-flip-summary' },
    h('div', { class: 'msg-flip-summary-head' },
      h('span', { class: 'msg-flip-badge', text: tp('msg.summary_label') }),
      h('span', { class: 'msg-flip-cue', 'aria-hidden': 'true' },
        flipIcon(),
        h('span', { text: tp('msg.summary_flip_open') }))),
    h('div', { class: 'msg-flip-summary-text', text: m.summary.trim() }));

  function buildFullFace() {
    if (fullFace) return fullFace;
    fullFace = h('div', { class: 'msg-flip-face msg-flip-full msg-body' },
      renderText(bodyText),
      h('div', { class: 'msg-flip-bar' },
        h('button', {
          class: 'msg-flip-cue',
          type: 'button',
          tabindex: '-1',
        }, flipIcon(), h('span', { text: tp('msg.summary_flip_close') }))));
    return fullFace;
  }

  const flipEl = h('div', {
    class: 'msg-flip ' + (expanded ? 'is-full' : 'is-summary'),
    role: 'button',
    tabindex: '0',
    'aria-expanded': String(expanded),
    'aria-label': tp(expanded ? 'msg.summary_flip_close_aria' : 'msg.summary_flip_open_aria'),
  }, expanded ? buildFullFace() : summaryFace);

  function applyFace(isFull) {
    flipEl.classList.toggle('is-full', isFull);
    flipEl.classList.toggle('is-summary', !isFull);
    flipEl.setAttribute('aria-expanded', String(isFull));
    flipEl.setAttribute('aria-label', tp(isFull ? 'msg.summary_flip_close_aria' : 'msg.summary_flip_open_aria'));
    flipEl.replaceChildren(isFull ? buildFullFace() : summaryFace);
    // The full face is built here, long after the pass that followed the mounting of the
    // thread: its diagrams and waiting formulas render from now on, not at the next message.
    if (isFull) renderLazyBlocks(flipEl);
  }

  function flip() {
    if (animating) return;
    const next = summaryFlipStore.toggle(m.id);
    expanded = next;
    const reduced = typeof window !== 'undefined'
      && typeof window.matchMedia === 'function'
      && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
    if (reduced) {
      applyFace(next);
      return;
    }
    animating = true;
    const dir = next ? 'to-full' : 'to-summary';
    flipEl.classList.add('flipping-out', dir);
    let outDone = false;
    const finishOut = () => {
      if (outDone) return;
      outDone = true;
      flipEl.removeEventListener('animationend', finishOut);
      flipEl.classList.remove('flipping-out');
      applyFace(next);
      flipEl.classList.add('flipping-in');
      let inDone = false;
      const finishIn = () => {
        if (inDone) return;
        inDone = true;
        flipEl.removeEventListener('animationend', finishIn);
        flipEl.classList.remove('flipping-in', dir);
        animating = false;
      };
      flipEl.addEventListener('animationend', finishIn, { once: true });
      setTimeout(finishIn, 180);
    };
    flipEl.addEventListener('animationend', finishOut, { once: true });
    setTimeout(finishOut, 140);
  }

  flipEl.addEventListener('click', (ev) => {
    if (typeof window !== 'undefined' && window.getSelection && window.getSelection().toString().trim()) {
      return;
    }
    const cue = ev.target && ev.target.closest ? ev.target.closest('.msg-flip-cue') : null;
    if (cue) {
      ev.stopPropagation();
      flip();
      return;
    }
    if (expanded && ev.target && ev.target.closest && ev.target.closest(SUMMARY_FLIP_INTERACTIVE_SELECTOR)) {
      return;
    }
    flip();
  });

  flipEl.addEventListener('keydown', (ev) => {
    if (ev.target !== flipEl) return;
    if (!shouldFlipOnKey(ev.key)) return;
    ev.preventDefault();
    flip();
  });

  return h('div', { class: 'msg-flip-stage' }, flipEl);
}

/**
 * Renders files carried by a message (`m.files` / `_mergedFiles`) cleanly below the message
 * text: 120×80 image thumbnails in a compact grid (clicking opens the viewer) and a compact
 * `lineEl` row for non-image or archived files.
 */
function messageFilesEl(m, files) {
  const tid = m.thread_id;
  const images = files.filter((f) => !f.archived && attachmentRendered(f) === 'image');
  const others = files.filter((f) => f.archived || attachmentRendered(f) !== 'image');
  if (images.length) {
    recordImages(tid, images.map((f) => ({ ...f, message_id: m.id, auteur: m.author, created_at: m.created_at })));
  }
  const grid = images.length
    ? h('div', { class: 'msg-files-grid', role: 'group', 'aria-label': tn('ev.n_files', images.length) },
      images.map((f) => {
        const img = h('img', { class: 'msg-file-thumb-img', alt: f.name, loading: 'lazy' });
        thumbnail(tid, f.id, 's').then((url) => { img.src = url; }).catch(() => {});
        const btn = h('button', {
          class: 'msg-file-thumb',
          type: 'button',
          title: `${f.name} · ${readableSize(f.size)}`,
          'aria-label': f.name,
        }, img);
        btn.addEventListener('click', (ev) => {
          ev.stopPropagation();
          enlargeImage(tid, { ...f, message_id: m.id, auteur: m.author, created_at: m.created_at });
        });
        return btn;
      }))
    : null;
  const rows = others.map((f) => lineEl([{ ...m, attachment: f }]));
  return h('div', { class: 'msg-files' }, grid, ...rows);
}

/**
 * Renders a standalone carrier message (not merged into a following human text message) as
 * a compact 1-line centered system capsule with author name, filename, size, time, and a
 * 34×24 thumbnail (clicking opens the viewer).
 */
function carrierCapsuleEl(m) {
  const files = messageFiles(m);
  const f = files[0];
  const who = authorName(m.author);
  const tid = m.thread_id;
  const isImage = !!(f && !f.archived && attachmentRendered(f) === 'image');
  if (isImage) {
    recordImages(tid, [{ ...f, message_id: m.id, auteur: m.author, created_at: m.created_at }]);
  }
  let preview = null;
  if (isImage) {
    const img = h('img', { class: 'msg-capsule-thumb-img', alt: f.name, loading: 'lazy' });
    thumbnail(tid, f.id, 's').then((url) => { img.src = url; }).catch(() => {});
    preview = h('span', { class: 'msg-capsule-thumb' }, img);
  } else if (f) {
    preview = h('span', { class: 'msg-capsule-ic', 'aria-hidden': 'true' }, attachmentIcon(lineKind(f) === 'fichier' ? 'fichier' : lineKind(f), '14'));
  }
  const extraCount = files.length > 1 ? ` (+${files.length - 1})` : '';
  const openCapsule = async (ev) => {
    ev.stopPropagation();
    if (!f || f.archived) return;
    if (isImage) {
      enlargeImage(tid, { ...f, message_id: m.id, auteur: m.author, created_at: m.created_at });
    } else {
      try {
        const r = await api('GET', tokenPath(tid, f.id));
        if (r && r.token) {
          window.open(`${attachmentPath(tid, f.id)}?token=${encodeURIComponent(r.token)}`, '_blank', 'noopener');
        }
      } catch (e) {
        if (e && e.status === 401) return;
      }
    }
  };
  const pill = h('button', {
    class: 'msg-sys-pill msg-capsule-btn',
    type: 'button',
    title: f ? `${f.name} · ${readableSize(f.size)}` : '',
    onclick: openCapsule,
  },
  preview,
  h('span', { class: 'msg-sys-x' },
    h('b', { class: 'msg-sys-who', text: who }),
    ' · ',
    h('span', { class: 'msg-capsule-name', text: (f ? f.name : '') + extraCount }),
    f && f.size ? h('span', { class: 'msg-capsule-size', text: ` · ${readableSize(f.size)}` }) : null),
  h('span', { class: 'msg-sys-t', text: when(m.created_at) }));
  return h('div', { class: 'msg-sys msg-file-capsule', dataset: { mid: m.id }, role: 'note' },
    h('span', { class: 'msg-sys-rang' }, pill));
}

// -- withdrawn question
// ----------------------------------------------------------------------
//
// The card keeps its place, reduced to the header and summary, marked "question withdrawn":
// who withdrew it (role), when, the reason; "Unfold the question" reopens the whole card;
// "Hide" removes it for the human alone, in THIS browser (the server does not know: its
// author is the agent, server hiding only takes what one has written). The separate pill
// that followed no longer exists: the card and its `demande_retiree` line make a single
// reduced card.

// The withdrawn questions hidden here, kept from one tab to another.
const HIDDEN_Q = 'agora.questionsRetireesMasquees';
const hiddenQuestions = () => {
  try { return JSON.parse(localStorage.getItem(HIDDEN_Q) || '[]') || []; }
  catch (e) { return []; }
};
const setQuestionHidden = (id, yes) => {
  const l = hiddenQuestions().filter((x) => x !== id);
  try {
    if (yes) l.push(id);
    localStorage.setItem(HIDDEN_Q, JSON.stringify(l));
  } catch (e) { /* in memory */ }
};
function locallyHiddenQuestion(m) { return hiddenQuestions().includes(m.id); }

/**
 * The reduced card of a withdrawn question: header (author, "question withdrawn" tag, time),
 * "in reply to", the summary (the body waits for unfolding), then the withdrawal line and
 * its two actions.
 */
function retreatCardEl(m, byId, withdrawal, { cls, style, av, humain: human }) {
  const el = h('div', { class: `${cls} retiree`, style, dataset: { mid: m.id } }, av, msgHead(m),
    m.reply_to ? replyLine(m, byId) : null,
    m.summary ? h('div', { class: 'msg-summary' }, h('strong', { text: tp('msg.summary_colon') }), refNodes(m.summary)) : null,
    withdrawalZoneEl(m, withdrawal));
  return el;
}

/**
 * The withdrawal line: who (role), when, the reason; "Unfold the question" and "Hide".
 * Without the values of the merged line, the "who" stays with the server (`removed_by` is
 * only a number: it is not displayed). Both actions replace the WHOLE card (`.msg`, not the
 * zone: it is a child of the card).
 */
function withdrawalZoneEl(m, withdrawal) {
  const who = withdrawal && withdrawal.qui ? withdrawal.qui : null;
  const cause = (withdrawal && withdrawal.raison) || m.removal_reason || null;
  const el = h('div', { class: 'msg-withdrawal', role: 'note' },
    h('span', { class: 'msg-withdrawal-x' },
      who ? [tp('msg.withdrawn_by'), h('strong', { text: who })] : tp('msg.question_withdrawn'),
      tp('msg.at_x', { quand: when(m.removed_at) }),
      cause ? h('span', { class: 'msg-withdrawal-cause', text: ` — ${cause}` }) : null),
    h('span', { class: 'msg-withdrawal-l' },
      h('button', { class: 'msg-sys-link', type: 'button', text: tp('msg.unfold_question'),
        title: tp('msg.unfold_question_tip') }),
      ' · ',
      h('button', { class: 'msg-sys-link msg-retrait-masquer', type: 'button', text: tp('msg.hide'),
        title: tp('msg.hide_tip') })));
  const [expand, hide] = $$('.msg-sys-link', el);
  expand.addEventListener('click', () => {
    const card = el.closest('.msg');
    if (!card) return;
    const whole = messageEl(m, msgsById, null, { depliee: true });
    card.replaceWith(whole);
    // Mounted after the passes of the thread: same rendering of its diagrams as a card
    // unfolded (summaryFlipEl).
    renderLazyBlocks(whole);
  });
  hide.addEventListener('click', () => {
    setQuestionHidden(m.id, true);
    const card = el.closest('.msg');
    if (card) card.replaceWith(hiddenQuestionLine(m));
  });
  return el;
}

/**
 * The thin line of a withdrawn question hidden here: it keeps its place and "Show" brings it
 * back.
 */
function hiddenQuestionLine(m) {
  const el = h('div', { class: 'q-hidden', role: 'note', dataset: { mid: m.id } },
    h('span', { class: 'q-hidden-x', text: tp('msg.withdrawn_hidden') }),
    h('button', { class: 'msg-sys-link', type: 'button', text: tp('msg.show'),
      title: tp('msg.show_tip') }));
  const [show] = $$('.msg-sys-link', el);
  show.addEventListener('click', () => {
    setQuestionHidden(m.id, false);
    el.replaceWith(messageEl(m, msgsById));
  });
  return el;
}

/**
 * The "delete" button of a human line: discreet (visible on hover on a computer, permanently
 * at low opacity on a touch device, `agora.css`), with a confirmation that shows the start
 * of the message, then an optional reason, before calling `DELETE
 * /api/v3/threads/{fil}/messages/{m}`. The server returns the view of the deleted message
 * (content, summary, measures erased; who, when, why), and the message in place is replaced
 * by its rendering, without reloading the thread.
 */
function deleteControl(m) {
  const start = String(m.content || '').replace(/\s+/g, ' ').trim();
  const excerpt = start.length > 80 ? start.slice(0, 79) + '…' : start;
  const status = h('div', { class: 'faint msg-del-stat' });
  const cause = h('input', { class: 'msg-del-cause', type: 'text', maxlength: '500',
    placeholder: tp('msg.reason_ph') });
  const btnOk = h('button', { class: 'btn danger small', type: 'button', text: tp('msg.delete') });
  const cancelBtn = h('button', { class: 'btn small', type: 'button', text: tp('common.cancel'),
    onclick: () => { panel.hidden = true; clear(status); cause.value = ''; } });
  const panel = h('div', { class: 'confirm msg-del-confirm', hidden: true },
    h('div', { class: 'faint', text: tp(excerpt ? 'msg.delete_with_excerpt' : 'msg.delete_question', { extrait: tp('ev.quoted', { texte: excerpt }) }) }),
    cause,
    h('div', { class: 'actions' }, btnOk, cancelBtn),
    status);
  btnOk.addEventListener('click', async () => {
    btnOk.disabled = true;
    try {
      const q = cause.value.trim() ? `?reason=${encodeURIComponent(cause.value.trim())}` : '';
      const out = await api('DELETE', `/api/v3/threads/${m.thread_id}/messages/${m.id}${q}`);
      msgsById.set(out.id, out);
      const old = document.querySelector(`.msg[data-mid="${out.id}"]`);
      if (old) old.replaceWith(messageEl(out, msgsById));
    } catch (e) {
      btnOk.disabled = false;
      if (e.status !== 401) clear(status).appendChild(errorBox(e));
    }
  });
  const button = h('button', { class: 'msg-del-btn', type: 'button', text: tp('msg.delete_lower'),
    title: tp('msg.delete_this_tip'), onclick: () => { panel.hidden = false; } });
  return { bouton: button, panneau: panel };
}

// -- hide, erase
// -------------------------------------------------------------------------------

/** Replaces the rendering of message `m` in place (thread, remarks of a document). */
function replaceMessage(m) {
  msgsById.set(m.id, m);
  for (const old of document.querySelectorAll(`[data-mid="${m.id}"]`)) {
    if (!old.isConnected || !old.closest('.messages')) continue;
    // A message of a grouped line redoes the whole line (hidden, it leaves it).
    const line = old.closest('[data-groupe]');
    if (line) {
      const next = line.dataset.groupe.split(',').map((id) => msgsById.get(Number(id))).filter(Boolean);
      line.replaceWith(...elementsOf(next, msgsById));
    } else old.replaceWith(messageEl(m, msgsById));
  }
}

/** An action refusal, under the message header. */
function sayRefusal(m, e) {
  const el = document.querySelector(`.messages [data-mid="${m.id}"]`);
  if (!el || e.status === 401) return;
  const old = el.querySelector(':scope > .msg-action-err');
  if (old) old.remove();
  el.appendChild(h('div', { class: 'msg-action-err' }, errorBox(e)));
}

async function hide(m, yes) {
  try {
    const out = await api('POST', hidePath(m.thread_id, m.id, yes));
    if (yes) hereHidden.add(m.id); else hereHidden.delete(m.id);
    replaceMessage({ ...m, ...out, thread_id: m.thread_id });
  } catch (e) {
    sayRefusal(m, e);
  }
}

/** Who hid it, readable. */
function hider(m) {
  const authorHandle = m.author && typeof m.author === 'object'
    ? m.author.handle
    : (typeof m.author === 'string' ? m.author : '');
  return hiderName(m.hidden_by, authorHandle, m.author ? authorName(m.author) : '');
}

/**
 * The line of a hidden message: who, when; "Cancel" right after the action; "Show the hidden
 * ones" reloads the thread with their content.
 */
function hiddenLine(m) {
  const cancel = hereHidden.has(m.id)
    ? h('button', { class: 'msg-masque-b', type: 'button', text: tp('common.cancel'), title: tp('msg.restore_tip'),
      onclick: () => hide(m, false) }) : null;
  return h('div', { class: 'msg-masque', role: 'note', dataset: { mid: m.id } },
    h('span', { class: 'msg-masque-x', text: hiddenLabel(hider(m), m.hidden_at ? when(m.hidden_at) : '') }),
    cancel,
    h('button', { class: 'msg-masque-b msg-masque-view', type: 'button', text: tp('msg.show_hidden'),
      title: tp('msg.show_hidden_tip'), onclick: () => toggleHidden(m.thread_id) }));
}

/** In the hidden view, the line above the dimmed content. */
function hiddenHead(m) {
  return h('div', { class: 'msg-masque-head' },
    h('span', { text: hiddenLabel(hider(m), m.hidden_at ? when(m.hidden_at) : '') }),
    h('button', { class: 'msg-masque-b msg-masque-view', type: 'button', text: tp('msg.hide_hidden'),
      onclick: () => toggleHidden(m.thread_id) }));
}

/**
 * The ⋯ menu of a message (server v65): "React…" on top (the keyboard fallback of the
 * palette); Hide or Unhide its lines; at the bottom, separate, in red, "Erase permanently…"
 * for the participating human, on any message. null if there is nothing to offer.
 */
function menuMessage(m, human) {
  const items = [];
  // Keyboard and mobile fallback for the quick Reply action.
  if (replyable(m)) {
    const who = authorName(m.author);
    items.push({ libelle: tp('msg.reply_menu', { nom: who }), titre: tp('msg.reply_tip', { nom: who }),
      agir: () => triggerQuickReply(m) });
  }
  // The keyboard fallback of the reactions palette.
  if (canReact(m)) {
    items.push({ libelle: tp('msg.react_dots'), titre: tp('msg.react_tip'),
      agir: () => openPalette(m) });
  }
  // Copy the message source (the long press fallback).
  const textValue = messageText(m);
  if (textValue) {
    items.push({ libelle: tp('msg.copy_text'), titre: tp('msg.copy_text_tip'),
      agir: async () => copyNotice(await copyText(textValue)) });
  }
  if (human && !m.hidden) {
    items.push({ libelle: tp('msg.hide_thread'), titre: tp('msg.hide_thread_tip', { geste: tp('msg.show_hidden') }), agir: () => hide(m, true) });
  }
  if (human && m.hidden) items.push({ libelle: tp('msg.unhide'), titre: tp('msg.unhide_tip'), agir: () => hide(m, false) });
  if (m.author && participationList.get(m.thread_id) !== false) {
    items.push({ libelle: tp('msg.erase_dots'), danger: true, titre: tp('msg.erase_tip'),
      agir: () => eraseWindow({ genre: 'message', nom: '', chemin: erasePath(m.thread_id, 'message', m.id), rangeable: human && !m.hidden,
        apres: (out) => replaceMessage({ ...m, ...out, thread_id: m.thread_id }) }) });
  }
  return items.length ? menuPoints(items, tp('msg.actions_on_message')) : null;
}

/**
 * The text copied by "Copy the text": the Markdown source, without the agents line of an
 * attachment; '' for a secret.
 */
function messageText(m) {
  return textToCopy(m, m.attachment ? noCarrierText(m.content) : m.content);
}

/**
 * A discreet ⋯ menu: `items` { libelle, titre, agir, danger }; the `danger` actions go at
 * the bottom, after a line. Shared with the file grid (documents-screen.js).
 */
export function menuPoints(items, tagLabel) {
  const pop = h('div', { class: 'menu-pop msg-menu-pop', role: 'menu', hidden: true });
  const b = h('button', { class: 'msg-menu-b', type: 'button', text: '⋯', title: tagLabel,
    'aria-label': tagLabel, 'aria-haspopup': 'menu', 'aria-expanded': 'false' });
  const close = () => { pop.hidden = true; b.setAttribute('aria-expanded', 'false'); };
  const clean = items.filter((x) => !x.danger);
  const reds = items.filter((x) => x.danger);
  const item = (x) => h('button', { class: `menu-item${x.danger ? ' danger' : ''}`, type: 'button', role: 'menuitem',
    text: x.libelle, title: x.titre || null, onclick: (ev) => { ev.stopPropagation(); close(); x.agir(); } });
  pop.append(...[...clean.map(item), clean.length && reds.length ? h('div', { class: 'menu-sep', role: 'separator' }) : null,
    ...reds.map(item)].filter(Boolean));
  b.addEventListener('click', (ev) => {
    ev.stopPropagation();
    const open = pop.hidden;
    closeMenus();
    pop.hidden = !open;
    b.setAttribute('aria-expanded', String(open));
  });
  return h('span', { class: 'msg-menu' }, b, pop);
}

function closeMenus() {
  for (const p of document.querySelectorAll('.msg-menu-pop:not([hidden])')) {
    p.hidden = true;
    const b = p.parentElement && p.parentElement.querySelector('.msg-menu-b');
    if (b) b.setAttribute('aria-expanded', 'false');
  }
}
document.addEventListener('click', (ev) => { if (!ev.target.closest || !ev.target.closest('.msg-menu')) closeMenus(); });
document.addEventListener('keydown', (ev) => { if (ev.key === 'Escape') closeMenus(); });

/**
 * The "Erase permanently…" window (message, attachment, document): says it is irreversible
 * and reserved for secrets; the reason is mandatory, the button stays inactive without it.
 * `apres(response)` once erased.
 */
export function eraseWindow({ genre: kind, nom: name, chemin: filePath, apres: after, rangeable: fileable }) {
  const beforeValue = document.activeElement;
  const tx = eraseText(kind, name, fileable);
  const cause = h('textarea', { rows: '3', maxlength: String(CAUSE_MAX), required: true,
    placeholder: tp('msg.erase_ph') });
  const err = h('p', { class: 'eff-err', role: 'alert', hidden: true });
  const no = h('button', { class: 'btn', type: 'button', text: tp('common.cancel') });
  const yes = h('button', { class: 'btn danger', type: 'submit', text: tp('msg.erase'), disabled: true });
  const title = h('h2', { id: 'eff-titre', text: tx.titre });
  const win = h('form', { class: 'eff-fen', role: 'dialog', 'aria-modal': 'true', 'aria-labelledby': 'eff-titre' },
    title, h('p', { class: 'eff-notice', text: tx.avis }),
    h('label', { class: 'eff-l' }, h('span', { text: tp('msg.reason_required') }), cause),
    err, h('div', { class: 'eff-a' }, no, yes));
  const veil = h('div', { class: 'eff-veil' }, win);
  const say = (t) => { err.textContent = t || ''; err.hidden = !t; };
  const close = () => {
    veil.remove();
    document.removeEventListener('keydown', keyStroke, true);
    if (beforeValue && beforeValue.isConnected && beforeValue.focus) beforeValue.focus({ preventScroll: true });
  };
  function keyStroke(ev) {
    if (ev.key !== 'Escape') return;
    ev.preventDefault();
    ev.stopPropagation();
    close();
  }
  cause.addEventListener('input', () => { yes.disabled = !erasureCause(cause.value); say(''); });
  no.addEventListener('click', close);
  veil.addEventListener('click', (ev) => { if (ev.target === veil) close(); });
  win.addEventListener('submit', async (ev) => {
    ev.preventDefault();
    const r = erasureCause(cause.value);
    if (!r) { say(eraseRefusal({ status: 422, body: { error: 'reason_required' } })); cause.focus(); return; }
    yes.disabled = true;
    say('');
    try {
      const out = await api('POST', filePath, eraseBody(kind, r));
      close();
      after(out);
    } catch (e) {
      yes.disabled = false;
      if (e.status === 401) return;
      say(eraseRefusal(e) || (e.body && e.body.why) || e.message || 'Erreur.');
    }
  });
  document.addEventListener('keydown', keyStroke, true);
  document.body.appendChild(veil);
  cause.focus();
}

function evidenceEl(e) {
  return h('div', { class: 'ev' },
    h('div', { class: 'ev-head',
      text: [tp('msg.measure'), e.host, e.ran_at ? when(e.ran_at) : null,
        e.exit_code !== null && e.exit_code !== undefined ? tp('msg.exit_code', { n: e.exit_code }) : null,
        e.truncated ? tp('msg.truncated') : null].filter(Boolean).join(' · ') }),
    h('pre', { text: '$ ' + e.command }),
    e.output ? h('pre', { class: 'out', text: e.output }) : null);
}

/**
 * Agent text -> nodes: paragraphs, `#` headings, bulleted and numbered lists, ```code```
 * blocks (including ```math```, rendered as an equation by KaTeX, and ```mermaid```,
 * rendered as an SVG diagram), tables, $$…$$ blocks, `code`, **bold**, [text](url) links,
 * ![alt](url) images over http(s) and inline $maths$. Everything stays text: no tag coming
 * from the message is interpreted.
 *
 *  ``` fences only open at the start of a line (CommonMark): three backticks in the middle
 *  of a sentence are ordinary text, so quoting a marker in prose must not swallow the rest
 *  of the message. The rest of the opening line is the language of the block (math,
 *  mermaid…), never its content; the closing is a line carrying only the marker; a
 *  never-closed fence runs to the end of the text.
 */
export function renderText(text) {
  const out = [];
  const lines = String(text || '').split('\n');
  let textValue = [];            // lines outside a fence, for renderBlocks
  let language = null, body = null;  // fence open when corps !== null
  const clearText = () => {
    if (textValue.length) { renderBlocks(textValue, out); textValue = []; }
  };
  const closeClosing = () => {
    const content = closingContent(body);
    const tag = language;
    language = null; body = null;
    if (tag === 'math') {
      // Math block: the formula goes whole into KaTeX, outside the Markdown engine.
      // Rendering refused, or KaTeX not there yet (loaded at the first message with maths):
      // the formula stays raw, carried by data-kmath, and the pass will render it when the
      // bundle arrives.
      const el = content.trim()
        ? (mathEl(content, true) || waitingInMaths(content, true)) : null;
      out.push(el || h('pre', null, h('code', { text: content })));
      return;
    }
    if (tag === 'mermaid') {
      // Mermaid block: the source goes whole into a container, outside the Markdown engine.
      // renderText stays synchronous, the SVG arrives through the asynchronous pass
      // renderMermaid() after mounting. While not rendered (library missing or failing,
      // invalid syntax), the source stays displayed as code, marker removed.
      out.push(content.trim()
        ? h('div', { class: 'mermaid-block', dataset: { mcode: content } },
          h('pre', null, h('code', { text: content })))
        : h('pre', null, h('code', { text: content })));
      return;
    }
    // A "Copy" button on the block (visible on a phone, discreet on desktop); it copies the
    // exact content, without the fence.
    out.push(h('div', { class: 'code-block' }, h('pre', null, h('code', { text: content })),
      copyButton(() => content, tp('msg.copy_block'))));
  };
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    const dollars = body === null ? dollarsBlock(lines, i) : null;
    if (dollars) {
      // $$…$$ block: same rendering as ```math.
      clearText();
      out.push(mathEl(dollars.contenu, true) || waitingInMaths(dollars.contenu, true)
        || h('pre', null, h('code', { text: dollars.contenu })));
      i = dollars.fin;
      continue;
    }
    const m = /^(\s*)```/.exec(line);
    if (!m) {
      if (body === null) textValue.push(line); else body.push(line);
      continue;
    }
    const after = line.slice(m[0].length);
    if (body === null) { clearText(); language = after.trim(); body = []; }
    else if (after.trim()) body.push(line);  // false closing: content
    else closeClosing();                       // closing: marker alone
  }
  if (body !== null) closeClosing();  // never closed: to the end
  else clearText();
  return out;
}

/**
 * Inline Markdown only (bold, italic, code, links, images, $maths$): the caption of a block,
 * a one-line text without block structure. Same engine and same guards as `renderText`;
 * without KaTeX yet, a formula stays raw (the carrier waits for the pass, like the body of
 * a message).
 */
export function renderInline(text) {
  return inline(String(text || ''));
}

/**
 * A `$$…$$` math block starting at `lignes[i]`: on one line (`$$x$$`, alone on its line) or
 * several (a line starting with `$$`, up to the first ending with `$$`). Returns { contenu,
 * fin } (fin: index of the closing line), or null. A never-closed `$$` swallows nothing:
 * without a closing before an empty line, a ``` fence or the end of the text, the line stays
 * text. LaTeX itself refuses an empty line in a centered formula.
 */
function dollarsBlock(lines, i) {
  const t = lines[i].trim();
  if (!t.startsWith('$$')) return null;
  if (t.length > 2 && t.endsWith('$$')) {
    const content = t.slice(2, -2);
    return content.trim() && !content.includes('$$') ? { contenu: content, fin: i } : null;
  }
  const chunkList = [t.slice(2)];
  for (let j = i + 1; j < lines.length; j++) {
    const tj = lines[j].trim();
    if (!tj || /^\s*```/.test(lines[j])) return null;
    if (tj.endsWith('$$')) {
      chunkList.push(tj.slice(0, -2));
      const content = chunkList.join('\n').replace(/^\n+|\n+$/g, '');
      return content.trim() ? { contenu: content, fin: j } : null;
    }
    chunkList.push(lines[j]);
  }
  return null;
}

// Message math (LaTeX; mermaid comes separately). Three triggers: ```math blocks and $$…$$
// (above) and the inline $…$ pair (in `inline`, below); $$ in the middle of a sentence stays
// text. The user lifted the "homemade rendering, without library nor innerHTML" constraint
// for this, at the price of two guards:
//  - KaTeX is called with trust: false (no \href nor URL), strict: true, throwOnError:
//    false: invalid LaTeX renders in red (class katex-error, title carrying the ParseError),
//    never an exception;
//  - the output is checked before entering the DOM (no <script>, on… attribute nor
//    javascript:): on surprise it is thrown away and the math code is shown as is.
// The HTML goes through a <template> (inert: nothing is loaded or executed there). Its style
// attributes (vertical positioning of formulas is all in inline styles) are neutralized in
// the string before parsing: the server CSP (style-src 'self', no unsafe-inline) would
// ignore them and report it in the console at each formula. KaTeX escapes quotes in text
// (&quot;), so the pattern can only appear in a tag; the value is replayed by the CSSOM
// after parsing, which the CSP accepts (same pattern as h()).
//
// KaTeX on demand: nothing at page load. The vendored stylesheet and bundle (~300 KiB) only
// arrive at the first message with maths. Same approach as mermaid (next section): a
// same-origin injection by createElement, accepted by the CSP script-src 'self'; one promise
// for formulas arriving in a burst, never two injections. A failure resets the promise to
// null: formulas stay raw, without a visible error, and a later message retries, never a
// loop. So the first formula of a session shows raw while loading, then renders without user
// action: the renderMaths() pass takes up each carrier again (data-kmath); the following
// ones, with the bundle in hand, render right away.

const KATEX_JS = '/static/vendor/katex/katex.min.js';
const KATEX_CSS = '/static/vendor/katex/katex.min.css';
let katexBundle = null;            // Promise<>: a single injection of the bundle

/**
 * The stylesheet and the bundle, injected on demand. Both must arrive (one failing is the
 * load failing): rendering only waits for them, never a formula without style.
 */
function katexWhen() {
  if (katexBundle) return katexBundle;
  katexBundle = new Promise((res, replay) => {
    let expected = 2;
    const received = () => { if (--expected === 0) res(); };
    // The stylesheet first: the rendering that follows has no unstyled flash.
    const link = document.createElement('link');
    link.rel = 'stylesheet';
    link.href = KATEX_CSS;
    link.onload = received;
    link.onerror = () => replay(new Error(tp('msg.err_katex_css')));
    document.head.appendChild(link);
    const s = document.createElement('script');
    s.src = KATEX_JS;
    s.onload = () => {
      const k = window.katex;
      if (k && typeof k.renderToString === 'function') { received(); return; }
      replay(new Error(tp('msg.err_katex_no_api')));
    };
    s.onerror = () => replay(new Error(tp('msg.err_katex_missing')));
    document.head.appendChild(s);
  });
  katexBundle.catch(() => { katexBundle = null; });  // a later message will retry
  return katexBundle;
}

/**
 * The carrier of a formula while loading: the source waits in data-kmath, displayed raw, the
 * former fallback. The rendering class is only set when the bundle arrives: raw, the carrier
 * behaves exactly like that fallback (the code scrolls, dollars wrap).
 */
function waitingInMaths(content, display) {
  renderMaths();  // loading and the pass, one promise for the whole burst
  return h(display ? 'div' : 'span', { dataset: { kmath: content } },
    display ? h('pre', null, h('code', { text: content })) : '$' + content + '$');
}

/**
 * The asynchronous pass, serialized like renderMermaid: renders all carriers (data-kmath)
 * not yet handled in the document. Never throws: missing or failing KaTeX leaves formulas
 * raw; the pass starts again at the next message with some.
 */
let katexPass = Promise.resolve();
export function renderMaths() {
  katexPass = katexPass.then(passMaths).catch(() => {});
  return katexPass;
}

async function passMaths() {
  // The bundle first, the carriers next: a carrier may only mount after the trigger (a
  // thread box is only connected at opening, after the messages are rendered), and it is
  // there on return.
  try { await katexWhen(); }
  catch (e) { return; }  // failed load: raw, no error, no loop
  for (const carrier of $$('[data-kmath]')) {
    if (!carrier.isConnected || !carrier.dataset.kmath) continue;
    const display = carrier.tagName === 'DIV';
    const rendered = contentMath(carrier.dataset.kmath, display);
    if (!rendered) continue;  // rendering refused (invalid formula…): the source stays
    delete carrier.dataset.kmath;
    carrier.classList.add(display ? 'math-block' : 'math-inline');
    clear(carrier).appendChild(rendered);
    // The rendering may be wider than the raw source: the scale of the document page and the
    // fades set on the carrier replay here, as after rendering a mermaid diagram.
    if (display && carrier.closest('.doc-body')) adjustScale(carrier);
    if (carrier.__defMaj) carrier.__defMaj();
  }
}

/**
 * The KaTeX rendering of `contenu` (display: block, otherwise inline), or null if KaTeX is
 * missing, refuses (exception) or produces something unexpected: the caller then shows the
 * source as is, and the waitingInMaths carrier keeps it while loading.
 */
function mathEl(content, display) {
  const k = window.katex;
  if (!k || typeof k.renderToString !== 'function') return null;
  const rendered = contentMath(content, display);
  return rendered && h(display ? 'div' : 'span',
    { class: display ? 'math-block' : 'math-inline' }, rendered);
}

/**
 * The rendering as a fragment, with KaTeX (presumably) present: same guards as above.
 */
function contentMath(content, display) {
  const k = window.katex;
  let html;
  try {
    html = k.renderToString(content,
      { displayMode: !!display, throwOnError: false, trust: false, strict: true });
  } catch (e) {
    return null;
  }
  if (/<\s*\/?\s*script|javascript:|\son[a-z]+\s*=/i.test(html)) return null;
  html = html.replace(/\sstyle="([^"]*)"/g, ' data-kstyle="$1"');
  const tpl = document.createElement('template');
  tpl.innerHTML = html;
  for (const n of tpl.content.querySelectorAll('[data-kstyle]')) {
    const decls = n.getAttribute('data-kstyle');
    n.removeAttribute('data-kstyle');
    for (const decl of decls.split(';')) {
      const i = decl.indexOf(':');
      if (i > 0) n.style.setProperty(decl.slice(0, i).trim(), decl.slice(i + 1).trim());
    }
  }
  return tpl.content;
}

// Mermaid diagrams of messages. The ```mermaid block (recognized in renderText, above)
// places a synchronous container; the SVG arrives through renderMermaid(), an asynchronous
// pass called each time messages or a document are mounted (the thread opens, the poll
// brings a new message, a document page is shown). Same guards as KaTeX:
//  - the library is lazy: nothing at page load, the vendored bundle (~3.5 MB, one week of
//    server cache) is only injected at the first block met. An injection failure (catch)
//    leaves blocks as source code, nothing breaks; a block arriving later retries the load.
//    The official single-file build is a UMD (no standalone ESM bundle exists, see
//    static/vendor/mermaid/PROVENANCE.md): injection of a same-origin <script>, the pattern
//    of the 3D bundle, accepted by the CSP script-src 'self'.
//  - securityLevel 'strict' (click callbacks disabled, internal sanitizer) and the output is
//    checked before entering the DOM (no <script>, on… attribute nor javascript:): on
//    surprise it is thrown away, the source stays displayed;
//  - invalid syntax: mermaid.render throws, the block stays pre>code with its source and an
//    error line, never a crash.
// CSP (style-src 'self', without unsafe-inline, ui.py): the produced SVG carries style="…
// attributes AND an embedded <style>. Attributes are neutralized in the string
// (data-mstyle=) then replayed by the CSSOM after parsing in an inert <template>, same
// pattern as KaTeX's data-kstyle. The <style> element cannot live as a tag in the DOM: its
// text goes into a CSSStyleSheet adopted by the document (replaceSync + adoptedStyleSheets).
// Its rules are prefixed with the render id: they are rewritten on a stable class derived
// from the source (same diagram = same sheet, whatever the repetitions and remounts); the
// render id, identical for the same source, is removed from the mounted SVG, because mermaid
// removes from the DOM any element already carrying the requested id. There remains the
// drawing itself, which plays out on a temporary SVG living in the body: see
// setGuardMermaid, which makes it a CSP citizen.

/**
 * The theme of the diagrams, read from the agora.css tokens: theme base + variables
 * (theme-pure.js, variablesMermaid): panel backgrounds for nodes and actors, discreet lines,
 * full text, interface accent for what stands out. The diagram must not be a light spot on
 * the dark page, nor dark on the light page.
 */
const themeMermaid = () => (document.documentElement.dataset.theme === 'clair' ? 'clair' : 'sombre');
let mermaidTheme = null;           // theme of the last initialization

function configMermaid() {
  const cs = getComputedStyle(document.documentElement);
  const j = {};
  for (const k of MERMAID_TOKENS) j[k] = cs.getPropertyValue('--' + k).trim();
  mermaidTheme = themeMermaid();
  return mermaidVariables(j, mermaidTheme === 'clair');
}

let mermaidScript = null;          // Promise<api>: a single injection of the bundle
const sheetsMermaid = new Map(); // rewritten css -> CSSStyleSheet (deduplicated per
                                   // source)
const classCssMermaid = new Map(); // class of the diagram -> Set(rewritten css)

/**
 * The mermaid bundle, injected on demand; the promise only keeps successful loads, and a
 * failure is retried at the next block.
 */
function mermaidWhen() {
  if (mermaidScript) return mermaidScript;
  mermaidScript = new Promise((res, replay) => {
    const s = document.createElement('script');
    s.src = '/static/vendor/mermaid/mermaid.min.js';
    s.onload = () => {
      const m = window.mermaid;
      if (m && typeof m.initialize === 'function' && typeof m.render === 'function') {
        try { m.initialize(configMermaid()); res(m); return; } catch (e) { replay(e); }
      }
      replay(new Error(tp('msg.err_mermaid_no_api')));
    };
    s.onerror = () => replay(new Error(tp('msg.err_mermaid_missing')));
    document.head.appendChild(s);
  });
  mermaidScript.catch(() => { mermaidScript = null; });
  return mermaidScript;
}

/**
 * Stable fingerprint of the source (two desynchronized djb2): the render id, the CSS class
 * of the diagram and the deduplication of sheets derive from it. The render id is removed
 * from the mounted SVG (mermaid removes from the DOM any element already carrying the
 * requested id): the class stays.
 */
function fingerprintMermaid(code) {
  let h1 = 5381, h2 = 52711;
  for (let i = 0; i < code.length; i++) {
    const c = code.charCodeAt(i);
    h1 = (Math.imul(h1, 33) ^ c) >>> 0;
    h2 = (h2 * 31 + c) >>> 0;
  }
  return h1.toString(36) + '-' + h2.toString(36);
}

/**
 * The second round of the CSP battle (the first: KaTeX). Mermaid draws INSIDE the document,
 * on a live temporary SVG, then its internal sanitizer re-parses the serialized output:
 * style attributes set along the way, the <style> element inserted in the temporary SVG and
 * those of the re-parse are all refused by style-src 'self', one console violation per
 * attribute. The guard, placed for the duration of a rendering (renderMermaid), sends these
 * styles through paths the CSP accepts:
 *  - setAttribute('style', …) redirected to the CSSOM (el.style.cssText): semantically
 *    identical, serialization falls back onto the attribute;
 *  - the <style> inserted in the temporary SVG of the rendering (recognized by its id)
 *    arrives EMPTY (the hash of the empty <style> is in the CSP) and its text is set aside:
 *    the pass adopts it through the CSSOM once the output is back. The <style> of any code
 *    other than this rendering (the 3D library and its hashes) pass intact;
 *  - DOMParser.parseFromString, used by the sanitizer, receives the neutralized string
 *    (data-mstyle=) then the declarations are replayed by the CSSOM in the inert document:
 *    native parsing never sees a style attribute.
 *  Restored after each rendering, the guard touches nothing else.
 */
function setGuardMermaid(id) {
  const css = [];
  const inSvgOfRendered = (el) => {
    const rac = el && el.closest ? el.closest('svg') : null;
    return !!(rac && rac.id === id);
  };
  const clearStyle = (st) => {
    if (st.textContent) css.push(st.textContent);
    st.textContent = '';
  };
  const nativeSet = Element.prototype.setAttribute;
  const nsSetNative = Element.prototype.setAttributeNS;
  const insNative = Node.prototype.insertBefore;
  const appNative = Node.prototype.appendChild;
  const parseNative = DOMParser.prototype.parseFromString;
  Element.prototype.setAttribute = function (name, val) {
    if (name === 'style') { this.style.cssText = val == null ? '' : String(val); return; }
    return nativeSet.call(this, name, val);
  };
  Element.prototype.setAttributeNS = function (ns, name, val) {
    if (name === 'style') { this.style.cssText = val == null ? '' : String(val); return; }
    return nsSetNative.call(this, ns, name, val);
  };
  Node.prototype.insertBefore = function (n, ref) {
    if (n && n.nodeType === 1 && n.tagName === 'STYLE' && inSvgOfRendered(this)) clearStyle(n);
    return insNative.call(this, n, ref);
  };
  Node.prototype.appendChild = function (n) {
    if (n && n.nodeType === 1 && n.tagName === 'STYLE' && inSvgOfRendered(this)) clearStyle(n);
    return appNative.call(this, n);
  };
  DOMParser.prototype.parseFromString = function (txt, type) {
    const s = String(txt);
    if (!s.includes('style="')) return parseNative.call(this, s, type);
    const doc = parseNative.call(this, s.replace(/\sstyle="([^"]*)"/g, ' data-mstyle="$1"'), type);
    for (const n of doc.querySelectorAll('[data-mstyle]')) {
      n.style.cssText = n.getAttribute('data-mstyle');
      n.removeAttribute('data-mstyle');
    }
    return doc;
  };
  return {
    css,
    restaurer () {
      Element.prototype.setAttribute = nativeSet;
      Element.prototype.setAttributeNS = nsSetNative;
      Node.prototype.insertBefore = insNative;
      Node.prototype.appendChild = appNative;
      DOMParser.prototype.parseFromString = parseNative;
    },
  };
}

/**
 * The embedded CSS of the diagram, rewritten from the render id to the stable class. The
 * negative lookahead spares the SVG's internal ids (url(#…-arrowEnd) markers…), which keep
 * their prefix. Deduplicated adoption: same diagram, same sheet, whatever the number of
 * renderings.
 */
function adoptSheetMermaid(css, renderedId, cssClass) {
  if (!css.trim()) return;
  const reason = new RegExp('#' + renderedId + '(?![\\w-])', 'g');
  const rewritten = css.replace(reason, '.' + cssClass);
  // Kept by class, for the image of the enlarged diagram
  if (!classCssMermaid.has(cssClass)) classCssMermaid.set(cssClass, new Set());
  classCssMermaid.get(cssClass).add(rewritten);
  if (!sheetsMermaid.has(rewritten)) {
    const sheet = new CSSStyleSheet();
    sheet.replaceSync(rewritten);
    sheetsMermaid.set(rewritten, sheet);
    document.adoptedStyleSheets = [...document.adoptedStyleSheets, sheet];
  }
}

/**
 * The mermaid SVG output as a node ready to mount: guard (no script, on… attribute nor
 * javascript:), style attributes neutralized then replayed by the CSSOM, embedded <style>
 * (empty: its text arrived through the guard) removed and its CSS adopted, stable class set
 * on the root, render id removed. Throws if the output is not clean.
 */
function mermaidSvgEl(svg, guardCss, renderedId, cssClass) {
  if (!svg || typeof svg !== 'string' || !svg.trim()) throw new Error(tp('msg.err_mermaid_empty'));
  if (/<\s*\/?\s*script|javascript:|\son[a-z]+\s*=/i.test(svg))
    throw new Error(tp('msg.err_mermaid_guard'));
  const tpl = document.createElement('template');
  // Same reasoning as KaTeX: SVG texts are escaped as entities, so the style=" pattern can
  // only appear in a tag.
  tpl.innerHTML = svg.replace(/\sstyle="([^"]*)"/g, ' data-mstyle="$1"');
  adoptSheetMermaid(guardCss.join('\n'), renderedId, cssClass);
  const style = tpl.content.querySelector('style');
  if (style) {
    adoptSheetMermaid(style.textContent || '', renderedId, cssClass);
    style.remove();
  }
  const root = tpl.content.firstElementChild;
  if (!root || root.tagName.toLowerCase() !== 'svg') throw new Error(tp('msg.err_mermaid_unexpected'));
  root.classList.add(cssClass);
  root.removeAttribute('id');
  // Natural size (width of the viewBox) rather than width=100%: otherwise a wide diagram
  // would shrink to the column and its text become unreadable. It scrolls within the block,
  // like tables and .math-block. The document page shrinks it down to a floor (documents.js
  // adjustScale).
  const vb = root.getAttribute('viewBox');
  const m = vb && /^(\S+)\s+(\S+)\s+(\S+)\s+(\S+)$/.exec(vb);
  if (m) root.style.setProperty('width', Number(m[3]) + 'px');
  for (const n of tpl.content.querySelectorAll('[data-mstyle]')) {
    const decls = n.getAttribute('data-mstyle');
    n.removeAttribute('data-mstyle');
    for (const decl of decls.split(';')) {
      const i = decl.indexOf(':');
      if (i > 0) n.style.setProperty(decl.slice(0, i).trim(), decl.slice(i + 1).trim());
    }
  }
  return root;
}

/**
 * The asynchronous pass, serialized: renders all .mermaid-block not yet handled in the
 * document (anti-double-rendering guard by data-metat: absent = to render, "rendu" = done,
 * "echec" = source left as is). Never throws: a missing or failing library leaves blocks as
 * code, invalid syntax shows the source and an error line. Passes chain one after the other:
 * a poll mounting a message while a diagram draws must not nest its guard inside that of the
 * current rendering, since restoring the first would leave the second in place for good,
 * with lost sheets.
 */
let mermaidPass = Promise.resolve();
export function renderMermaid() {
  mermaidPass = mermaidPass.then(passMermaid).catch(() => {});
  return mermaidPass;
}
// Theme change (theme.js): diagrams already rendered are redone.
addEventListener('agora:theme', () => { renderMermaid(); });

// A diagram rendered in the other theme must be redone (its colors are in its SVG); the
// stable class carries the theme, so that adopted sheets of the two themes do not overlap.
const aRender = (b) => !b.dataset.metat || (b.dataset.metat === 'rendu' && b.dataset.mtheme !== themeMermaid());

async function passMermaid() {
  const blocks = $$('.mermaid-block').filter(aRender);
  if (!blocks.length) return;
  let mermaid;
  try { mermaid = await mermaidWhen(); }
  catch (e) { return; }
  if (mermaidTheme !== themeMermaid()) {
    try { mermaid.initialize(configMermaid()); } catch (e) { return; }
  }
  for (const block of blocks) {
    if (!aRender(block) || !block.isConnected) continue;
    block.dataset.metat = 'encours';
    const theme = mermaidTheme;
    const code = block.dataset.mcode || '';
    const name = fingerprintMermaid(code);
    const cssClass = 'mmd-' + name + '-' + theme, renderedId = 'mmd-' + name;
    const guard = setGuardMermaid(renderedId);
    try {
      const rendered = await mermaid.render(renderedId, code);
      guard.restaurer();
      const svg = mermaidSvgEl(rendered && rendered.svg, guard.css, renderedId, cssClass);
      const pre = block.querySelector('pre');
      if (pre) pre.remove();
      // Redone on theme change: same drawing, same reduction (adjustScale of the document
      // page).
      for (const previousOne of block.querySelectorAll(':scope > svg')) {
        if (previousOne.style.zoom) svg.style.zoom = previousOne.style.zoom;
        previousOne.remove();
      }
      block.appendChild(svg);
      block.dataset.metat = 'rendu';
      block.dataset.mtheme = theme;
      wireLargeDiagram(block);
      if (!block.closest('.doc-body') && !block.closest('#view-pourtoi')) {
        if (wideBlocksObs) wideBlocksObs.observe(block);
        if (!PHONE.matches && block.clientWidth > 0) adjustScale(block);
      }
    } catch (e) {
      guard.restaurer();
      block.dataset.metat = 'echec';
      // Invalid syntax is the common case; mermaid may also leave its temporary element
      // (#d<id>) in the body, which is removed here.
      const remainder = document.getElementById('d' + renderedId);
      if (remainder) remainder.remove();
      block.appendChild(h('div', { class: 'mermaid-err',
        text: tp('msg.diagram_not_rendered') + (e && e.message ? String(e.message).slice(0, 200) : tp('msg.mermaid_error')) }));
    }
  }
}

// On a phone, a message diagram is fitted to the width (agora.css); a tap opens it large in
// the image viewer (pinch to zoom), as a standalone SVG image: its adopted CSS is put back
// as <style> (an SVG image does not see the page's sheets), its dimensions as attributes,
// the block background behind. On desktop, nothing changes.
function wireLargeDiagram(block) {
  if (block.dataset.mgrand || !block.closest('.msg-body')) return;
  block.dataset.mgrand = '1';
  block.addEventListener('click', () => {
    if (!PHONE.matches) return;
    const svg = block.querySelector(':scope > svg');
    if (!svg) return;
    const vb = svg.viewBox && svg.viewBox.baseVal;
    const copy = svg.cloneNode(true);
    copy.setAttribute('xmlns', 'http://www.w3.org/2000/svg');
    copy.style.removeProperty('width');
    copy.style.removeProperty('max-width');
    if (vb && vb.width) { copy.setAttribute('width', String(vb.width)); copy.setAttribute('height', String(vb.height)); }
    copy.style.setProperty('background', getComputedStyle(block).backgroundColor);
    const cssClass = [...svg.classList].find((c) => classCssMermaid.has(c));
    const style = document.createElementNS('http://www.w3.org/2000/svg', 'style');
    // outside the page, the Agora font is missing: a wider fallback text must not be clipped
    // by its label frame
    style.textContent = (cssClass ? [...classCssMermaid.get(cssClass)].join('\n') : '')
      + '\nforeignObject { overflow: visible; } foreignObject div, foreignObject span { white-space: nowrap; }';
    copy.insertBefore(style, copy.firstChild);
    const url = 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent(new XMLSerializer().serializeToString(copy));
    const attachment = { id: 'diagramme', name: tp('msg.diagram') };
    openImage('diagramme', attachment, () => Promise.resolve(url), { liste: [attachment], repondre: false });
  });
}

// Message headings and lists, recognized line by line outside code blocks: a heading or a
// list interrupts the current paragraph, item and heading content goes through `inline`
// (bold, italic, inline code) and the DOM is still built by createElement/textContent.

/**
 * A chunk outside a code block: block parsing is pure (markdown-pure.js); here it becomes
 * nodes. Paragraphs, `>` quotes (which in turn contain blocks), headings, lists nested by
 * indentation, separators, tables.
 */
function renderBlocks(lines, out) {
  for (const b of parseBlocks(lines)) out.push(blockEl(b));
}

function blockEl(b) {
  switch (b.type) {
    case 'heading': return h('h' + b.level, null, inline(b.text));
    case 'hr': return h('hr');
    case 'table': return tableEl(b);
    case 'quote': return h('blockquote', null, b.children.map(blockEl));
    case 'list': return listEl(b);
    default: return h('p', null, inline(b.text));
  }
}

function listEl(l) {
  // A numbered list not starting at 1 keeps its start (GFM).
  return h(l.ordered ? 'ol' : 'ul', l.ordered && l.start > 1 ? { start: l.start } : null,
    l.items.map((it) => h('li', null, inline(it.text), it.children.map(listEl))));
}


// Message tables, without an external library: recognized as in GFM: a header line with
// pipes, a separator line, then non-empty lines containing a pipe. Cells go through `inline`
// and the DOM is still built by createElement/textContent.


// -- scale reduction of wide blocks
// ----------------------------------------------------------
//
// The user does not like scrolling, even in tables: ideally a zoom out so that the table
// fits entirely. On the document page, a table first wraps its cells (agora.css); if it
// still overflows, it, a Mermaid diagram or a formula is shrunk (`zoom`, which also shrinks
// the occupied space, unlike a transform) until it fits the width. Floor (SCALE_MIN):
// below it, text would become unreadable, so the block keeps this floor and scrolls, last
// resort (phone, very large table), with the affordance below. A diagram or a formula bears
// a stronger reduction than a table (larger text to start with, read at a glance): lower
// floor. The tables of thread messages go through it too (observer of tableEl).
const SCALE_MIN = { tableau: 0.55, figure: 0.45 };

/**
 * Shrinks the content of the wide block `el` (table, Mermaid SVG, formula) so it fits its
 * width, without going below its floor. Restarts from scale 1 at each call (resize). A few
 * passes: shrinking a table changes the wrapping of its cells, hence its width.
 */
export function adjustScale(el) {
  const table = el.classList.contains('table-wrap');
  const target = table ? el.querySelector('table')
    : el.classList.contains('mermaid-block') ? el.querySelector('svg')
      : el.classList.contains('math-block') ? el.firstElementChild : null;
  if (!target) return; // Mermaid not rendered yet: replayed after renderMermaid
  const min = table ? SCALE_MIN.tableau : SCALE_MIN.figure;
  target.style.zoom = '';
  let z = 1;
  for (let i = 0; i < 6 && el.scrollWidth > el.clientWidth + 1 && z > min; i++) {
    z = Math.max(min, z * (el.clientWidth / el.scrollWidth) - 0.005);
    target.style.zoom = String(z);
  }
}

// A single observer for wide message blocks (tables and Mermaid diagrams): it triggers at
// insertion in the page (width known) then at each width change (window, column, fonts). The
// document page handles its own blocks (documents.js). "For You" is spared: the decision
// takes the full width, the table stays at its normal size, wraps between words and only
// scrolls if it really does not fit. Same on a phone: shrunk, text fell to 8 px; tables keep
// their size and scroll in their frame, while Mermaid diagrams fit to 100% via CSS.
const PHONE = window.matchMedia('(max-width: 640px)');
const wideBlocksObs = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver((entryList) => {
  for (const e of entryList) {
    const el = e.target;
    if (!el.isConnected) { wideBlocksObs.unobserve(el); continue; }
    if (el.clientWidth <= 0 || el.closest('.doc-body') || el.closest('#view-pourtoi')) continue;
    if (PHONE.matches) {
      const target = el.classList.contains('table-wrap') ? el.querySelector('table')
        : el.classList.contains('mermaid-block') ? el.querySelector('svg') : null;
      if (target) target.style.zoom = '';
    } else {
      adjustScale(el);
    }
  }
});

/**
 * The table: header, body, column alignment; each cell goes through `inline` (inline code,
 * bold). `.table-wrap` makes the table alone scroll on mobile, never the page.
 */
function tableEl(t) {
  // A long text column (a cell of more than 40 characters) carries `col-long`: the document
  // page keeps a floor width for it when cells wrap, short columns stay tight.
  const long = t.head.map((_, k) => t.rows.some((r) => (r[k] || '').length > 40));
  const cell = (tag, txt, a, k) => {
    const cls = [a && a !== 'l' ? `ta-${a}` : '', tag === 'td' && long[k] ? 'col-long' : '']
      .filter(Boolean).join(' ');
    return h(tag, { class: cls || null }, inline(txt));
  };
  const wrap = h('div', { class: 'table-wrap' },
    h('table', null,
      h('thead', null, h('tr', null, t.head.map((c, k) => cell('th', c, t.aligns[k], k)))),
      h('tbody', null, t.rows.map((r) => h('tr', null,
        t.head.map((_, k) => cell('td', k < r.length ? r[k] : '', t.aligns[k], k)))))));
  if (wideBlocksObs) wideBlocksObs.observe(wrap);
  return wrap;
}

// Inline math: a `$…$` pair on the same line (no line break in the formula), non-empty
// content glued to the dollars (no space just after the opening one nor just before the
// closing one). Dollars do not stick together (`$$` is not inline) and a closing one
// followed by a digit does not trigger, Pandoc's guard against prices: "10$ and 20$" stays
// text (the space after the first already breaks the pair), "a lone $" too. The validated
// pair goes into KaTeX before bold and inline code look at the segment: math content escapes
// the Markdown engine, the `_` of $x_1$ becomes nothing else.

/**
 * Does the `$…$` pair found in `s` (content, index of the opening one, index just after the
 * closing one) trigger a math rendering?
 */
function validMathPair(s, content, open, afterClose) {
  if (!content) return false;
  if (/\s/.test(content[0]) || /\s/.test(content[content.length - 1])) return false;
  if (s[open - 1] === '$' || s[afterClose] === '$') return false;
  if (afterClose < s.length && /[0-9]/.test(s[afterClose])) return false;
  return true;
}

// Message links: `[text](url)`, only to http:, https: and mailto:. Any other scheme
// (javascript:, data:, a relative path…) leaves the whole form as text, never an active
// href. The URL contains no space or parenthesis, except one balanced pair (`…/Foo_(bar)`,
// Wikipedia); its text, no bracket. The link text goes through `inline` again, without
// nested links; it is still built by textContent.
const LINK_SCHEMA = /^(https?:\/\/|mailto:)/i;

/**
 * The URL of a Markdown link, normalized by the browser parser (quotes and special
 * characters encoded), if its scheme is allowed; else null.
 */
function linkUrl(raw) {
  if (!LINK_SCHEMA.test(raw)) return null;
  let u;
  try { u = new URL(raw); } catch (e) { return null; }
  return ['http:', 'https:', 'mailto:'].includes(u.protocol) ? u.href : null;
}

// Message images: `![alt](url)`, only to http: or https:, same guard as links, restricted to
// these two schemes (no mailto: for an image). Any other scheme (javascript:, data:…) leaves
// the whole form as text, no external resource is loaded, no <img> nor <a> tag is produced.
// `loading="lazy"`, `alt` set by `setAttribute` (escaped, never interpreted HTML), width
// bounded to the column by agora.css (.msg-body img).
const SCHEMA_IMAGE = /^https?:\/\//i;

/**
 * The URL of a Markdown image, same normalization as `linkUrl`, bounded to http(s); else
 * null.
 */
function urlImage(raw) {
  if (!SCHEMA_IMAGE.test(raw)) return null;
  let u;
  try { u = new URL(raw); } catch (e) { return null; }
  return ['http:', 'https:'].includes(u.protocol) ? u.href : null;
}

function inline(s, withoutLink) {
  const nodes = [];
  // Bold before italic: `**x**` must not be eaten as two `*x*`. Italic only recognizes the
  // asterisk, never the underscore, which ate the snake_case identifiers of messages. Bold
  // and italic can contain inline code, even with an asterisk inside (**`parcourir`**);
  // their content goes through `inline` again: code, maths, links. A backtick there is
  // inline code if another follows on the line, otherwise a lone character: a single
  // possible reading, no exponential backtracking.
  const re = /(`[^`\n]+`|\*\*(?:[^*`\n]|`[^`\n]*`|`(?![^`\n]*`))+\*\*|\*(?:[^*`\n]|`[^`\n]*`|`(?![^`\n]*`))+\*|\$[^$\n]+\$|!?\[[^[\]\n]+\]\((?:[^()\s]|\([^()\s]*\))+\))/g;
  let last = 0, m;
  while ((m = re.exec(s))) {
    const tok = m[0];
    let node;
    if (tok[0] === '`') node = h('code', { text: tok.slice(1, -1) });
    else if (tok.slice(0, 2) === '**') node = h('strong', null, inline(tok.slice(2, -2), withoutLink));
    else if (tok[0] === '*') node = h('em', null, inline(tok.slice(1, -1), withoutLink));
    else if (tok[0] === '!') {
      // `![alt](url)` image: http(s) only, never a nested link (an image has no clickable
      // text).
      const body = tok.slice(1);
      const end = body.indexOf('](');
      const url = urlImage(body.slice(end + 2, -1));
      if (!url) {
        // Scheme refused: the whole form stays text, the search resumes just after the `!`.
        re.lastIndex = m.index + 1;
        continue;
      }
      node = h('img', { class: 'msg-img', src: url, alt: body.slice(1, end), loading: 'lazy' });
    }
    else if (tok[0] === '[') {
      const end = tok.indexOf('](');
      const url = !withoutLink ? linkUrl(tok.slice(end + 2, -1)) : null;
      if (!url) {
        // Link refused (scheme, link within a link): the bracket stays text, the search
        // resumes just after it.
        re.lastIndex = m.index + 1;
        continue;
      }
      node = h('a', { href: url, target: '_blank', rel: 'noopener noreferrer' },
        inline(tok.slice(1, end), true));
    }
    else {
      const content = tok.slice(1, -1);
      node = validMathPair(s, content, m.index, m.index + tok.length)
        ? (mathEl(content, false) || waitingInMaths(content, false)) : null;
      if (!node) {
        // Pair refused: these dollars stay text; the search resumes just after the opening
        // one, a real pair may follow.
        re.lastIndex = m.index + 1;
        continue;
      }
    }
    if (m.index > last) nodes.push(lines(s.slice(last, m.index), withoutLink));
    nodes.push(node);
    last = m.index + tok.length;
  }
  if (last < s.length) nodes.push(lines(s.slice(last), withoutLink));
  return nodes;
}

/**
 * Plain text -> nodes where resolved Agora references (`[[thread:635]]`, `[[msg:635/5913]]`,
 * `msg 5913`…) are links displaying their thread/document title (and author/time for messages).
 * Unresolved, inaccessible or thread-mismatched references stay plain text (refs-pure.js).
 * `withoutLink`: inside a link, text stays text.
 */
export function refNodes(text, withoutLink) {
  const out = [];
  for (const seg of splitRefs(text, resolvedRefs)) {
    if (seg.ref && !withoutLink) {
      const attrs = { class: 'ref-link', href: seg.ref.path, text: seg.text };
      if (seg.ref.title && seg.ref.title !== seg.text) attrs.title = seg.ref.title;
      out.push(h('a', attrs));
    } else {
      out.push(document.createTextNode(seg.text));
    }
  }
  return out;
}

/** Plain readable text with resolved Agora references expanded to their labels (for aria-label, title). */
export function refPlainText(text) {
  return renderRefText(text, resolvedRefs);
}

function lines(s, withoutLink) {
  const out = [];
  s.split('\n').forEach((l, i) => { if (i) out.push(h('br')); out.push(...refNodes(l, withoutLink)); });
  return out;
}

// `.md` text attachments are rendered by this engine (attachments.js textReader): wired here,
// the import stays one-way (messages -> pieces), and without wiring the reader falls back to
// the escaped `pre`.
wireMarkdown(renderText);
