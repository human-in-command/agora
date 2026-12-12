/*
 * Agora v2 — the user's interface, for-you.js:
 * "For You", the home screen: agents' questions to the user, answers, drafts, notifications,
 * silent sessions, threads the user takes part in.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, $$, sessionAddress, ago, all, api, appendAll, afterAction, clear, errorBox, fmtHM, h, navigate, humanAgent, doSessionName,
  statePill, plural, sessionStyle, span, now, copyText } from './core.js';
import { appEl, current } from './state.js';
import { createRereadGate } from './change-pure.js';
import { lengthWarning, MSG_MAX, forPicker, presetsBus, loadPresets } from './composer.js';
import { presetsPanel } from './presets-ui.js';
import { PROGRESS_CHECK, placePresets } from './shortcuts-pure.js';
import { threadDraft, sectionHeader, unreadThread, keepThread, waitingLine, markRead, newPill, pin,
  foldedSection, tracked } from './thread.js';
import { classifyThreads } from './thread-sections-pure.js';
import { gauge, openNewThread } from './participants.js';
import { contextAlerts, displayName, ALERT_THRESHOLD } from './sessions-pure.js';
import { previewDepartureEl, refNodes, refPlainText, rememberRefs, renderText } from './messages.js';
import { departureOf } from './departure-pure.js';
import { alertText } from './logins-pure.js';
import { tn, tp } from './i18n-pure.js';
import { formatInteger } from './formats-pure.js';
import { handoffDate, abandonLine, handoffTitle } from './handoff-pure.js';
import { cardAction, compareKeys, threadSignature, questionSignature, RESTARTS, requestAuthor, questionAuthor as questionCardAuthor, ageMinute, smallLine, enrollmentReminder,
  enterSends, readableExcerpt, cardHead, enrollmentText, afterWithdrawal, classifyGesture, currentItem, splitOption,
  keepAlive, selectionState, initials, bodyMode, stackOrder, forYouParts, later, progressValue, whoWaits, bringBackLate,
  remainderSummary, CLICK_THRESHOLD, following, reconnectState, reconnectPaintKey, disconnectionsTitle, questionTitle,
  forYouBadgeCount, newQuestionsToNotify, pendingInviteView, gatewayProposalView, forYouThreadWorking, forYouThreadBackgroundJob,
  forYouThreadTakesPart,
  unapprovedRepositoryView, unapprovedRepositoriesTitle, unapprovedRepositoriesHero } from './for-you-pure.js';
import { threadHasWorking, threadWorkingState, threadHasBackgroundJob, threadBackgroundJobState } from './activity.js';
import { workingDiamondLabel, backgroundJobLabel } from './activity-pure.js';
import { forYouPill } from './wakeups-display.js';
import { isRequest, minutesLeft, threadInstruction } from './permission-pure.js';
import { requestActions } from './thread-permission.js';
import { t } from './i18n.js';
import { stickAfterThreadResponse, pendingQuestionBelow } from './question-bubble-pure.js';
import { formatDiffValue, formatPreflightField, formatProjectAlertSummary } from './repositories-pure.js';
import { currentSpaces } from './context-filter.js';
import { spaceBadgeView } from './context-filter-pure.js';

/** Space badge for scoped "For You" cards (3B): resolved label or dashed "Tous"/"All". */
function forYouSpaceBadge(item) {
  const badge = spaceBadgeView(item, 'for-you', currentSpaces());
  if (!badge) return null;
  return h('span', {
    class: 'pt-space-badge' + (badge.isAll ? ' is-all' : ''),
    title: badge.tooltip,
    dataset: {
      spaceKeys: Array.isArray(item.spaces) ? item.spaces.join(',') : '',
      allSpaces: item.all_spaces === true ? '1' : '',
    },
    text: badge.label,
  });
}

/** Top-right corner group (3B): space badge right before the card's age/status node. */
function forYouCorner(item, trailing) {
  const badge = forYouSpaceBadge(item);
  if (!badge) return trailing;
  return h('span', { class: 'pt-corner' }, badge, trailing);
}

/** Updates rendered space badges when /api/v3/ui/spaces finishes loading or language changes. */
function refreshForYouSpaceBadges() {
  if (current !== 'pourtoi' || !ptData) return;
  const el = $('#view-pourtoi');
  if (!el) return;
  if (!ptBusy(true, el)) {
    renderForYou(true);
    return;
  }
  for (const node of $$('.pt-space-badge', el)) {
    const keys = node.dataset.spaceKeys ? node.dataset.spaceKeys.split(',').filter(Boolean) : [];
    const allSpaces = node.dataset.allSpaces === '1';
    const badge = spaceBadgeView({ spaces: keys, all_spaces: allSpaces }, 'for-you', currentSpaces());
    if (!badge) continue;
    node.textContent = badge.label;
    node.title = badge.tooltip;
    node.classList.toggle('is-all', badge.isAll);
  }
}

// -- "For You": the questions agents ask the user --
//
// The home of the interface: all questions of all threads, grouped by thread (`GET
// /api/v3/ui/for-you`), each with its author, age, delay. The answer is given EXACTLY as in the
// old Secretary: checkboxes (multiple choice, the recommended one visually distinct) and
// free text (if both, both leave together); no cap on questions. A "Send" button per thread
// sends at once all answered questions of that thread (one request per question), disabled
// while sending (since the cards, each answer leaves alone); the question disappears at the
// next refresh, never a double send. An expired question is closed in place: discreet
// action, inline confirmation, and the author is warned by the server.
// Drafts (boxes and text) in localStorage, keyed by request_id: a long dictated answer is
// never lost at the 5 s refresh.
// Below, the threads where the user takes part: last movement, excerpts of the last three
// messages, the whole card opens the thread; "Write" posts a message there (`POST
// /api/v3/ui/message`, 403 if they are not a participant, the error shown as is).
//
// The user chose: decisions first, as cards: a top card, the following ones summarized (on
// phones: a single card, the others stacked behind). Under the options, free text and Send
// are always there (as on the thread screen); "several choices" and "close the question"
// remain. The question is whole on desktop; on phones, an opened fold stays open. A reread
// only redraws the part that changed (`partiesPourToi`): a moving thread does not touch the
// card. "Later" files the card at the end of the pile, nothing is refused or told to the
// server: the pile lives in this browser, like drafts. With a finger: swipe left = later, up
// = next; a swipe is never a tap.
//
// The user chose: the decision takes the full width (a single column); "Next up" and the
// alerts of the former right column (sign-in from a new address, etc.) become clickable
// pills under the title; title and sentence fit on one line, the time on the right. A
// question table keeps its normal size (`adjustScale` spares the view), wraps between
// words and only scrolls if it does not fit. Options spread over three columns. And "tapping
// an option answers immediately" is replaced by "choose, then send": tapping an option
// selects it (cyan) without sending anything, the text field takes over, the button becomes
// "Send B"; Enter sends, Escape cancels the choice, tapping another option changes it. The
// selection lives in the draft (`agora.pt.<request_id>`), it survives the 5 s refresh.
// Without a decision, "Nothing is waiting for you" fits on one line (alert and time
// included) and the threads stretch below, full-width cards.
// Phones keep the card pile and the swipe. Then access, requests, sessions, documents;
// threads below, under the title "Your threads", now a plain title: the former header folded
// the whole list in one click.

const PT_STORE = 'agora.pt.'; // prefix of the drafts, followed by request_id
// outside the draft prefix (`ptCollect` does not see them)
const PT_LATER = 'agora.pt-tard'; // request_ids put "later", from oldest gesture to most
                                 // recent
const PHONE = window.matchMedia('(max-width: 640px)');
let ptCurrent = null;        // request_id of the top card
let ptOrder = [];             // request_ids to decide, in the order of the displayed pile
let ptSeq = 0;                // a more recent read cancels the rendering of the old one
export let ptData = null;            // last successful read {questions, fils, badge}
let ptReadAt = null;          // when `ptData` was read
let ptStale = false;          // the Work / Personal filter changed since that read
let ptErr = null;             // last read error (the displayed data stays)
let ptSeen = new Set();         // request_ids already seen: the notification rings only once
let ptFirst = true;        // the next read does not notify (returning to the interface, filter change)
export let ptDone = new Set();       // request_ids answered or closed here: no longer
                                     // displayed in this session
let ptSends = new Set();     // thread_ids whose send is in progress
let ptInFlight = new Set();      // request_ids being sent: their drafts stay
let ptSigRendered = null;       // displayed parts {haut, fils} (partiesPourToi)
// the alert pills of the "Next up" row, set by renderForYou and re-appended at each drawing
// of the pile (the same nodes); with nothing to decide, they fit in the header line
// (`hero`).
let ptAnnexesThen = [];
let ptAnnexesInHero = false;
// the display state lives outside the DOM, a redrawn card finds it again
const ptExpanded = new Set();  // request_ids whose body is unfolded (phones)
const ptMulti = new Set();    // request_ids in "several choices"
let ptPress = false;          // a finger or a mouse button is pressed on the view
let ptPressEnd = null;
const ptTimers = new Map();   // request_id -> pending write of the draft

function doPtKey(id) { return PT_STORE + id; }

function ptReadDraft(id) {
  try { return JSON.parse(localStorage.getItem(doPtKey(id)) || 'null'); } catch (e) { return null; }
}

function ptWriteDraft(id, d) {
  try { localStorage.setItem(doPtKey(id), JSON.stringify(d)); } catch (e) { /* refused: the draft lives in memory */ }
}

function ptEraseDraft(id) {
  try { localStorage.removeItem(doPtKey(id)); } catch (e) { /* same */ }
}

/**
 * The state of a question as written in the DOM -> draft (key removed if everything is
 * empty: an unchecked box and an empty text leave no trace).
 */
function ptSave(rid, qEl) {
  const o = $$('.pt-opt input', qEl).map((b, i) => (b.checked ? i : -1)).filter((i) => i >= 0);
  const t = $('.pt-text', qEl).value;
  if (o.length || t) ptWriteDraft(rid, { o, t });
  else ptEraseDraft(rid);
  delete qEl.dataset.dirty;
  const tm = ptTimers.get(rid);
  if (tm) { clearTimeout(tm); ptTimers.delete(rid); }
}

/**
 * Typing marks the question "dirty": the refresh does not rewrite underneath; the draft
 * leaves after a short rest (and on change).
 */
function ptKey(rid, qEl) {
  qEl.dataset.dirty = '1';
  clearTimeout(ptTimers.get(rid));
  ptTimers.set(rid, setTimeout(() => ptSave(rid, qEl), 200));
}

/**
 * A view where the user is writing (typing in progress, draft not yet set, confirmation
 * open, send in progress) is not redrawn; the badge and notifications always follow.
 * `racine`: the part to redraw, the whole view by default.
 */
function ptBusy(navigation, root) {
  const el = root || $('#view-pourtoi');
  if (!el) return false;
  // A press in progress (mouse held down, finger placed) must not see its target replaced
  // between press and release, otherwise the click lands elsewhere and the choice is lost.
  // After an action, the press is that of the action (the release still counts for 400 ms):
  // it does not block the reread it asks for.
  if (ptPress && navigation !== 'geste') return true;
  // An option checked but not yet sent is an answer in progress, like typing. A navigation
  // redraws anyway: the draft restores the checks.
  if (!navigation && $$('.pt-q:not(.envoi) .pt-opt input', el).some((b) => b.checked)) return true;
  if ($('.confirm:not([hidden])', el)) return true;
  // A presets menu open or its management panel unfolded: the user is on it, the card does
  // not redraw under their fingers.
  if ($('.pt-pmenu:not([hidden]), .pt-management:not([hidden])', el)) return true;
  if ($$('.pt-q[data-dirty]', el).length) return true;
  // a card that slides or leaves does not redraw under the finger
  if ($('.pt-card.swipe, .pt-card.sortie', el)) return true;
  if (ptSends.size) return true;
  const a = document.activeElement;
  return !!(a && el.contains(a) && (a.tagName === 'INPUT' || a.tagName === 'TEXTAREA'));
}

/**
 * The questions still open according to the last read and the sends from here: the local
 * badge, between two server reads.
 */
function ptRemaining() {
  return ptData ? ptData.questions.filter((q) => !ptDone.has(q.request_id)).length : 0;
}

/**
 * What the view displays, in two parts (`haut`, `fils`), without ages, without badge (it
 * lives in the tab) and without error (shown in place); a question answered here no longer
 * counts.
 */
function ptParts() {
  return forYouParts(ptData, ptDone);
}

/**
 * A question answered or closed here is already removed from the screen ("Answer sent."); if
 * the screen was up to date, it stays so: the next tick does not rebuild everything, and the
 * page does not jump by the height of the lines gone under the user's fingers.
 */
function ptWithdrawnHere(rid) {
  const aDay = ptSigRendered !== null && ptParts().haut === ptSigRendered.haut;
  ptDone.add(rid);
  if (aDay) { ptSigRendered.haut = ptParts().haut; ptUpdateOnPlace(); }
  afterStack(rid);
}

/**
 * With equal data, the view is not rebuilt; only the freshness time, the read error and the
 * ages follow, in place.
 */
function ptUpdateOnPlace() {
  const el = $('#view-pourtoi');
  if (!ptData) return;
  const fr = $('.pt-fresh', el);
  if (fr) {
    fr.classList.toggle('err', !!ptErr);
    fr.textContent = ptErr ? t('pt.refresh_failed') : t('pt.up_to_date', { heure: fmtHM.format(ptReadAt || new Date()) });
  }
  const zoneErr = $('.pt-erreur', el);
  if (zoneErr) {
    clear(zoneErr);
    if (ptErr) zoneErr.appendChild(errorBox(ptErr));
  }
  const title = $('.pt-h1', el);
  const nq = ptRemaining();
  const nc = (ptData.compactions || []).length;
  const not = (ptData.join_requests || []).length;
  const notAvailable = (ptData.decks || []).length;
  const np = (ptData.permissions || []).length;
  const deco = ptData.disconnections || [];
  const npa = (ptData.project_alerts || []).length;
  const npi = (ptData.pending_agent_invites || []).length;
  const ngp = (ptData.gateway_proposals || []).length;
  const nur = (ptData.unapproved_repositories || []).length;
  if (title) title.textContent = forYouTitle(nq, nc, not, notAvailable, np, deco, npa, npi, ngp, nur);
  const ctx = $('.pt-ctx', el);
  if (ctx) ctx.textContent = heroSentence(nq, nc, not, notAvailable, np, deco, npa, npi, ngp, nur);
  for (const inv of ptData.pending_agent_invites || []) {
    const a = $(`.pt-pinv-card[data-inv-id="${inv.id}"] .pt-pinv-age`, el);
    if (a) a.textContent = ago(inv.created_at);
  }
  for (const r of ptData.unapproved_repositories || []) {
    if (!r.requested_at) continue;
    const rid = `${r.machine || ''}:${r.key || r.path || ''}`;
    const a = $(`.pt-repo-card[data-repo-id="${CSS.escape(rid)}"] .pt-pinv-age`, el);
    if (a) a.textContent = ago(r.requested_at);
  }
  for (const q of ptData.questions) {
    const m = $(`.pt-q[data-rid="${q.request_id}"] .pt-qmeta`, el);
    if (m) m.textContent = ageQuestion(q);
    for (const a of $$(`.pt-cage[data-rid="${q.request_id}"]`, el)) a.textContent = shortAge(q);
  }
  for (const f of ptData.threads) {
    const c = $(`.pt-thread[data-tid="${f.thread_id}"]`, el);
    if (!c) continue;
    const a = $('.pt-fage', c);
    if (a) a.textContent = (f.suivi ? tp('pt.followed_prefix') : '') + ago(f.last_activity_at);
    const latest = (f.excerpts || [])[0];
    const x = $('.pt-xh', c);
    if (x && latest) x.textContent = doSessionName(excerptAuthor(latest)) + excerptAge(latest);
  }
}

// the press is followed on the view, the release everywhere (the finger may leave); the
// click arrives just after the release, hence the margin
(() => {
  const el = $('#view-pourtoi');
  if (!el) return;
  el.addEventListener('pointerdown', () => { clearTimeout(ptPressEnd); ptPress = true; }, true);
  const end = () => { clearTimeout(ptPressEnd); ptPressEnd = setTimeout(() => { ptPress = false; }, 400); };
  window.addEventListener('pointerup', end, true);
  window.addEventListener('pointercancel', end, true);
  window.addEventListener('blur', end); // released outside the window: never a phantom press
})();

/**
 * Rereads "For You" (badge, title, notifications; the view if displayed). `navigation`: true
 * when arriving on the view (always redraws), 'geste' after a user action (redraws if the
 * data changed, even under the press of the action), else the 5 s heartbeat. `opts`: the
 * options of `api` (`{delaiMs}`, the timeout of a poll), carried by the 5 s tick only.
 * `prete`: the read already started with the session at the start; its response, even if it
 * arrived before it, only gets here once the session is confirmed; it comes from `call()`: a
 * 401 does not trigger the code screen, already handled by the session.
 */
export async function refreshForYou(navigation, opts, ready) {
  if (document.hidden || appEl.hidden) return;
  const seq = ++ptSeq;
  // Arriving on the view: the last read is drawn at once. The badge already counts it, read
  // from another screen, while the view still held its former drawing. The read that follows
  // is then an ordinary one: it redraws only what changed, never under the user's fingers.
  if (navigation === true && ptData && !ptStale && !ptBusy(true)) {
    renderForYou(true);
    navigation = undefined;
  }
  let data;
  try {
    data = await (ready || api('GET', '/api/v3/ui/for-you', undefined, opts));
  } catch (e) {
    if (e.status === 401 || seq !== ptSeq) return; // the code screen is already there
    ptErr = e;
    if (current !== 'pourtoi') return;
    // the error is said in place, the card does not redraw
    if (ptSigRendered !== null && ptData) ptUpdateOnPlace();
    else if (!ptBusy(navigation)) renderForYou(navigation === true);
    return;
  }
  if (seq !== ptSeq) return; // a more recent read left in the meantime
  const fyTexts = [];
  for (const q of (data && data.questions) || []) {
    if (q && q.content) fyTexts.push(q.content);
    if (q && q.summary) fyTexts.push(q.summary);
    if (q && Array.isArray(q.options)) {
      for (const o of q.options) {
        const optText = typeof o === 'string' ? o : (o && (o.label || o.text || o.title));
        if (optText) fyTexts.push(String(optText));
      }
    }
  }
  rememberRefs(data && data.refs, fyTexts);
  ptErr = null;
  const questions = (data.questions || []).filter((q) => !ptDone.has(q.request_id));
  let threads = data.threads || [];
  const aFollow = tracked().filter((tid) => !threads.some((f) => f.thread_id === tid));
  if (aFollow.length) {
    try {
      const openList = await all('/api/v3/threads?state=open', opts);
      threads = threads.concat(openList.items.filter((t) => aFollow.includes(t.id)).map((t) => {
        const tracking = {
          thread_id: t.id, subject: t.subject, goal: t.goal, last_activity_at: t.last_activity_at,
          state: t.state, pinned: !!t.pinned, mark: t.mark || null,
          // The next active wake-up, for the card pill; also read in the stored shape
          // (`{a, texte}`).
          next_wakeup: t.next_wakeup ? { at: t.next_wakeup.at || t.next_wakeup.a,
            body: t.next_wakeup.body || t.next_wakeup.texte } : null,
          last_message_id: t.last_message_id, excerpts: [], suivi: true,
          scope: t.scope,
          has_working_agent: !!t.has_working_agent,
          working_via: t.working_via || null,
          working_agents: Array.isArray(t.working_agents) ? t.working_agents : [],
          spaces: Array.isArray(t.spaces) ? t.spaces : [],
          all_spaces: !!t.all_spaces,
          awaits_me: !!t.awaits_me, my_wakeup: !!t.my_wakeup,
        };
        // Missing fields: they are not set ("new" stays on last_message_id; a thread
        // without `me_participant` counts as participated).
        if (Object.prototype.hasOwnProperty.call(t, 'last_visible_message_id')) {
          tracking.last_visible_message_id = t.last_visible_message_id;
          tracking.last_message_author = t.last_message_author;
          tracking.last_message_silent = t.last_message_silent;
        }
        if (Object.prototype.hasOwnProperty.call(t, 'me_participant')) tracking.me_participant = t.me_participant;
        return tracking;
      }));
    } catch (e) { /* followed threads will wait for the next read */ }
  }
  if (seq !== ptSeq) return; // superseded, or locked, while the followed threads were read
  // New questions: request_id never seen, and not a quiet read (returning to the interface or
  // switching the Work / Personal filter does not ring for everything waiting).
  const newEntries = newQuestionsToNotify(questions, ptSeen, ptFirst);
  ptFirst = false;
  // The Work / Personal filter applies on the server (`context` parameter, sent by `api()`).
  // Open compaction requests, session gauges (only for the alert line beyond the threshold).
  ptData = { questions, all_questions: questions, threads, badge: data.badge, compactions: data.compactions || [],
    context_sessions: data.context_sessions || [],
    // The entry requests into threads the user created.
    join_requests: data.join_requests || [],
    // Sign-ins from an address never seen; the session was opened with a code from before
    // the 8-character rule.
    new_logins: data.new_logins || [], short_code: !!data.short_code,
    // A passkey added or removed, not yet seen.
    factor_changes: data.factor_changes || [],
    // Pending enrollment requests (administrator only).
    enrollments: data.enrollments || [],
    // Abandoned handoffs of their sessions, not yet read.
    abandoned_handoffs: data.abandoned_handoffs || [],
    // Documents modified since the visit, outside the badge.
    documents: data.documents || [],
    // Review decks not yet decided, counted in the badge.
    decks: data.decks || [],
    // Sessions blocked on a permission since the threshold.
    permissions: data.permissions || [],
    // A tool disconnected on one of their machines.
    disconnections: data.disconnections || [],
    // Project sheet alerts awaiting the owner's decision.
    project_alerts: data.project_alerts || [],
    // Pending team agent invites awaiting owner approval.
    pending_agent_invites: data.pending_agent_invites || [],
    // Guest gateways proposed by an agent, awaiting the operator's approval.
    gateway_proposals: data.gateway_proposals || [],
    // Unapproved repositories detected on owned machines or refused on spawn.
    unapproved_repositories: data.unapproved_repositories || [],
    // The welcome of someone who has neither connected a machine nor written yet.
    welcome: !!data.welcome,
    code_to_set: data.code_to_set || '' };
  ptReadAt = new Date();
  ptStale = false;
  updateForYouBadge(forYouBadgeCount(ptData, ptData.questions.length));
  if (newEntries.length) notifyQuestions(newEntries);
  ptCollect(questions);
  // The open thread places its questions from this read.
  window.dispatchEvent(new CustomEvent('agora:pourtoi'));
  if (current !== 'pourtoi') return;
  // The 5 s tick no longer rebuilds 34 questions (text, formulas) identically; a navigation
  // always redraws.
  // Threads moving alone only redraw the threads.
  const shares = ptParts();
  if (navigation !== true && ptSigRendered !== null && shares.haut === ptSigRendered.haut) {
    if (shares.fils !== ptSigRendered.fils) redrawThreads(false);
    ptUpdateOnPlace();
    return;
  }
  if (!ptBusy(navigation)) renderForYou(navigation === true);
}

/**
 * The lock screen does not reload the page: nothing read or drawn here outlives the session.
 * A read still in flight is dropped too.
 */
export function forgetForYou() {
  ptSeq++;
  ptData = null;
  ptReadAt = null;
  ptSigRendered = null;
  ptThreadsEls.clear();
  clear($('#view-pourtoi'));
}

/**
 * the threads alone, under the decisions: the card is not touched. `force`: an action on the
 * threads themselves (unfold, section).
 */
function redrawThreads(force) {
  const bottom = $('#view-pourtoi .pt-bottom');
  if (!bottom || !ptData) return;
  if (!force && ptBusy(null, bottom)) return;
  const el = $('#view-pourtoi');
  const anchor = anchorScroll(el, el.closest('main'));
  clear(bottom);
  ptThreadsReplies(bottom, ptData);
  if (ptSigRendered !== null) ptSigRendered.fils = ptParts().fils;
  if (anchor) anchor();
}

// Thread cards already drawn, by thread -> { sig, el }. A reread that does not change a
// thread keeps its node (open "Write" box, menu, keyboard focus); only new or modified
// threads are redone, gone ones forgotten.
const ptThreadsEls = new Map();

/**
 * The cards of the threads in `fils`, in the order given: those that did not move keep their
 * node. Returns a Map thread -> node.
 */
function threadsCards(threads) {
  const wantedOnes = threads.map((f) => ({ cle: f.thread_id,
    sig: threadSignature(f, unreadThread(f.thread_id, f)) }));
  const before = new Map([...ptThreadsEls].map(([tid, c]) => [tid, c.sig]));
  const d = compareKeys(before, wantedOnes);
  for (const tid of d.parties) ptThreadsEls.delete(tid);
  const sigs = new Map(wantedOnes.map((v) => [v.cle, v.sig]));
  const out = new Map();
  for (const f of threads) {
    if (!d.gardees.includes(f.thread_id)) ptThreadsEls.set(f.thread_id, { sig: sigs.get(f.thread_id), el: ptThread(f, false) });
    out.set(f.thread_id, ptThreadsEls.get(f.thread_id).el);
  }
  return out;
}

// An action (here or elsewhere) touching "For You" rereads it right away, badge included,
// from any screen.
// The stream's signals are coalesced (agora#94): at most one read in flight, 5 s between two.
const forYouGate = createRereadGate({ run: () => refreshForYou('geste') });
afterAction('pourtoi', (scope) => forYouGate.request(scope));

/**
 * Drafts of questions that are gone (answered elsewhere, closed by the author, expired) do
 * not accumulate; those in flight stay.
 */
function ptCollect(questions) {
  const aliveOnes = new Set(questions.map((q) => String(q.request_id)));
  for (const s of [ptExpanded, ptMulti]) for (const rid of s) if (!aliveOnes.has(String(rid))) s.delete(rid);
  try {
    for (let i = localStorage.length - 1; i >= 0; i--) {
      const k = localStorage.key(i);
      if (!k || !k.startsWith(PT_STORE)) continue;
      const rid = k.slice(PT_STORE.length);
      if (!aliveOnes.has(rid) && !ptInFlight.has(Number(rid))) localStorage.removeItem(k);
    }
  } catch (e) { /* storage refused: drafts live in memory */ }
}

/** Badge of the "For You" tab and page title. */
function updateForYouBadge(n) {
  const count = Math.max(0, Number(n) || 0);
  $$('[data-qt-badge]').forEach((b) => {
    b.textContent = String(count);
    b.hidden = count === 0;
    b.removeAttribute('title');
    if (count) b.setAttribute('aria-label', String(count)); else b.removeAttribute('aria-label');
  });
  document.title = count ? tp('pt.doc_title', { n: count }) : 'Agora';
}

// -- browser notifications --------------------------------------------------------

/**
 * Permission is requested at the first gesture after unlocking, once, discreetly; nothing if
 * already granted or refused.
 */
export function armNotification() {
  if (!('Notification' in window) || Notification.permission !== 'default') return;
  const request = () => {
    if (Notification.permission !== 'default') return;
    try {
      const p = Notification.requestPermission();
      if (p && p.catch) p.catch(() => {});
    } catch (e) { /* refused: the badge is enough */ }
  };
  document.addEventListener('click', request, { once: true });
  document.addEventListener('keydown', request, { once: true });
}

/**
 * A single silent notification for the batch of new questions (the tag replaces the previous
 * one); nothing without a granted permission.
 */
function notifyQuestions(newEntries) {
  if (!('Notification' in window) || Notification.permission !== 'granted') return;
  const prem = newEntries[0];
  const detail = `${doQuestionAuthor(prem)} · ${prem.thread_subject || tp('pt.thread_num', { id: prem.thread_id })}`;
  const body = newEntries.length === 1 ? detail
    : tp('pt.notif_many', { count: tn('pt.notif_new_q', newEntries.length), detail });
  try {
    const notification = new Notification(tp('pt.notif_title'), { body: body, tag: 'agora-pour-toi', silent: true });
    notification.onclick = () => { window.focus(); if (current !== 'pourtoi') navigate('/'); };
    setTimeout(() => notification.close(), 10000);
  } catch (e) { /* no notification: the badge is enough */ }
}

// -- rendering of "For You" -------------------------------------------------------

/**
 * The age of a question: in whole minutes, from the timestamp to the server clock (the
 * server `age_min` is no longer sent, it prevented the 304 of the poll); else "—".
 */
function ageQuestion(q) {
  const m = ageMinute(q.created_at, now());
  return m != null ? t('time.ago', { span: span(m * 60) }) : '—';
}

/** the age on a card, short ("3 min") */
function shortAge(q) {
  const m = ageMinute(q.created_at, now());
  return m != null ? span(m * 60) : '—';
}

/** The age of a thread excerpt, at the top of a card ("· 12 min ago"). */
function excerptAge(e) {
  const m = ageMinute(e.created_at, now());
  return m != null ? ` · ${t('time.ago', { span: span(m * 60) })}` : '';
}

/**
 * The title of "For You": decisions first; without a decision, decks to decide, sessions to
 * compact; else "Nothing is waiting for you".
 */
function forYouTitle(nq, nc, not, notAvailable = 0, np = 0, deco = [], npa = 0, npi = 0, ngp = 0, nur = 0) {
  if (npi) return npi === 1 ? t('pt.pending_invite_one') : t('pt.pending_invite_many', { n: npi });
  if (ngp) return ngp === 1 ? t('pt.gw_prop_one') : t('pt.gw_prop_many', { n: ngp });
  if (nur) return unapprovedRepositoriesTitle(nur);
  if (nq) return nq === 1 ? t('pt.one_decision') : t('pt.n_decisions', { n: nq });
  if (deco.length) return disconnectionsTitle(deco);
  if (np) return np === 1 ? t('pt.one_perm') : t('pt.n_perms', { n: np });
  if (notAvailable) return t('pt.n_decks', { n: notAvailable });
  if (npa) return t('pt.n_project_alerts', { n: npa });
  if (nc) return t('pt.n_compact', { n: nc });
  if (not) return t('pt.n_join', { n: not });
  const nx = accessAlerts();
  if (nx) return nx === 1 ? t('pt.one_alert') : t('pt.n_alerts', { n: nx });
  return t('pt.nothing');
}

/**
 * The access alerts the badge counts (sign-ins from a new address, changed sign-in methods,
 * machines to enroll).
 */
function accessAlerts() {
  const d = ptData || {};
  return (d.new_logins || []).length + (d.factor_changes || []).length
    + (d.enrollments || []).length;
}

/** who is waiting, in one sentence, under the title */
function forYouContext() {
  const qs = ((ptData && ptData.questions) || []).filter((q) => !ptDone.has(q.request_id));
  const names = [];
  for (const n of qs.map(doQuestionAuthor)) if (n && !names.includes(n)) names.push(n);
  if (!names.length) return '';
  const list = names.length === 1 ? names[0]
    : names.length === 2 ? `${names[0]}${t('pt.and')}${names[1]}`
      : `${names.slice(0, 2).join(', ')}${t('pt.and')}${names.length === 3 ? names[2] : tp('pt.n_others', { n: names.length - 2 })}`;
  return t(names.length > 1 ? 'pt.await_many' : 'pt.await_one', { liste: list });
}

/**
 * The sentence of the header line: who is waiting when a decision is there; with nothing to
 * decide, what the page is for; the things to type yourself already have their title.
 */
function heroSentence(nq, nc, not, notAvailable = 0, np = 0, deco = [], npa = 0, npi = 0, ngp = 0, nur = 0) {
  if (npi) return t('pt.hero_pending_invite');
  if (ngp) return t('pt.hero_gw_prop');
  if (nur) return unapprovedRepositoriesHero();
  if (nq) return forYouContext();
  if (deco.length) return t('pt.hero_deco');
  if (np) return t('pt.hero_perm');
  if (notAvailable) return t('pt.hero_deck');
  if (npa) return t('pt.hero_project_alert');
  if (!nc && !not) return accessAlerts() ? t('pt.hero_alert') : t('pt.hero_empty');
  return '';
}

/**
 * The alert pills of the former right column: a clickable pill each, the most useful action
 * on click, the detail in a tooltip. Requests carrying two actions (compact, enter, handoff)
 * stay cards, under the decision.
 */
function alertsPills(data, alertsCtx) {
  const error = (e) => {
    if (e.status === 401) return;
    const zone = $('#view-pourtoi .pt-erreur');
    if (zone) clear(zone).appendChild(errorBox(e));
  };
  const out = [];
  for (const l of data.new_logins || []) {
    const b = h('button', { class: 'pt-pill warn', type: 'button',
      title: `${alertText(l)} — ${t('pt.new_login_tip')}` },
      doIcon('alerte'), t('pt.new_login'), h('span', { class: 'pt-pill-m', text: t('pt.thats_me') }));
    b.onclick = async () => {
      b.disabled = true;
      try {
        await api('POST', `/api/v3/ui/logins/${l.id}/seen`, {});
        refreshForYou('geste');
      } catch (e) { b.disabled = false; error(e); }
    };
    out.push(b);
  }
  for (const a of data.factor_changes || []) {
    const b = h('button', { class: 'pt-pill warn', type: 'button',
      title: `${factorText(a)} — ${RAPPEL_FACTEUR}` },
      doIcon('alerte'), a.text, h('span', { class: 'pt-pill-m', text: t('pt.thats_me') }));
    b.onclick = async () => {
      b.disabled = true;
      try {
        await api('POST', `/api/v3/ui/auth-factors/alerts/${a.id}/seen`, {});
        refreshForYou('geste');
      } catch (e) { b.disabled = false; error(e); }
    };
    out.push(b);
  }
  if ((data.enrollments || []).length) {
    const e = data.enrollments[0];
    out.push(h('button', { class: 'pt-pill warn', type: 'button',
      title: `${enrollmentText(e, now())} ${enrollmentReminder()}`,
      onclick: () => navigate('/enrollments') },
      doIcon('alerte'),
      data.enrollments.length > 1 ? t('pt.enroll_many') : t('pt.enroll_one'),
      h('span', { class: 'pt-pill-m', text: t('pt.decide') })));
  }
  if (data.short_code) {
    out.push(h('button', { class: 'pt-pill warn', type: 'button',
      title: t('pt.short_code_tip')
        + (data.code_to_set ? ` ${t('pt.server_cmd', { cmd: data.code_to_set })}` : ''),
      onclick: () => navigate('/logins') },
      doIcon('alerte'), t('pt.short_code'), h('span', { class: 'pt-pill-m', text: t('pt.set_code') })));
  }
  for (const x of alertsCtx) {
    out.push(h('button', { class: 'pt-pill', type: 'button',
      title: tp('pt.ctx_over_tip', { nom: measuredSessionName(x), seuil: ALERT_THRESHOLD }),
      onclick: () => navigate('/sessions') },
      h('b', { text: measuredSessionName(x) }),
      h('span', { class: 'pt-pill-m', text: tp('pt.ctx_pill', { pct: x.metrics.percent }) })));
  }
  return out;
}

/**
 * Decisions first, as cards. The decision takes the full width (one column); title and
 * sentence on one line, time on the right; "Next up" and alerts as pills under the title;
 * two-action requests stay cards, under the pile. Phones keep the pile and put the alerts as
 * cards under it (`.pt-cotes`). A reread keeps the page where it was.
 */
function renderForYou(navigation) {
  const el = $('#view-pourtoi');
  const scrolls = el.closest('main');
  const here = !navigation && scrolls ? scrolls.scrollTop : null;
  const anchor = !navigation ? anchorScroll(el, scrolls) : null;
  // The pile keeps its node from one reread to the next (the top card stays there,
  // `drawStack` only redoes what changed); a navigation starts from zero, thread cards
  // included.
  const beforeZone = !navigation ? $('.pt-stack', el) : null;
  if (navigation) ptThreadsEls.clear();
  clear(el);
  ptSigRendered = ptParts();
  const data = ptData || { questions: [], threads: [], badge: 0 };
  const nq = data.questions.filter((q) => !ptDone.has(q.request_id)).length;
  const nc = (data.compactions || []).length;
  const not = (data.join_requests || []).length;
  const notAvailable = (data.decks || []).length;
  const np = (data.permissions || []).length;
  const deco = data.disconnections || [];
  const nd = deco.length;
  const projectAlerts = data.project_alerts || [];
  const npa = projectAlerts.length;
  const pendingInvites = data.pending_agent_invites || [];
  const npi = pendingInvites.length;
  const gatewayProposals = data.gateway_proposals || [];
  const ngp = gatewayProposals.length;
  const unapprovedRepos = data.unapproved_repositories || [];
  const nur = unapprovedRepos.length;
  const alerts = contextAlerts(data.context_sessions);

  const main = h('div', { class: 'pt-main' + (data.welcome ? ' welcomed' : '') });
  const bottom = h('div', { class: 'pt-bottom' });
  el.appendChild(h('div', { class: 'pt-layout' + (nq ? ' with-q' : '') }, main, bottom));

  // Consistent executive header: stacked title + subtitle on the left,
  // right-aligned live status timestamp on the right, same geometry whether empty or active.
  const heroT = h('div', { class: 'pt-hero-t' },
    h('h1', { class: 'pt-h1', text: forYouTitle(nq, nc, not, notAvailable, np, deco, npa, npi, ngp, nur) }),
    h('p', { class: 'pt-ctx', text: heroSentence(nq, nc, not, notAvailable, np, deco, npa, npi, ngp, nur) }));
  main.appendChild(h('div', { class: 'pt-hero' + (nq || nc || not || notAvailable || np || nd || npa || npi || ngp || nur ? '' : ' vide') }, heroT,
    h('span', { class: 'pt-fresh' + (ptErr ? ' err' : '') },
      ptErr ? null : h('span', { class: 'pt-empty-point', 'aria-hidden': 'true' }),
      ptErr ? t('pt.refresh_failed')
        : t('pt.up_to_date', { heure: fmtHM.format(ptReadAt || new Date()) }))));
  if (data.welcome) main.appendChild(welcomeCard());
  main.appendChild(h('div', { class: 'pt-erreur' }, ptErr ? errorBox(ptErr) : null));

  // The pill row: "Next up" and "Later" drawn with the pile (drawStack), alerts after
  // them. Without any decision at all, alerts fit in the header line itself.
  // No more documents here: they are read in their thread and in Documents.
  ptAnnexesThen = alertsPills(data, alerts);
  const fullEmpty = !nq && !nc && !not && !notAvailable && !np && !nd && !npa && !npi && !ngp && !nur;
  ptAnnexesInHero = fullEmpty;
  const then = h('div', { class: 'pt-then' },
    h('span', { class: 'pt-kicker', text: t('pt.next') }),
    h('div', { class: 'pt-then-q' }));
  if (fullEmpty) { then.hidden = true; for (const a of ptAnnexesThen) heroT.parentNode.appendChild(a); }
  main.appendChild(then);

  // Pending team agent invites: 1-click owner approval cards, rendered prominently at the top.
  if (npi) main.appendChild(ptPendingInvites(pendingInvites));
  // Guest gateways proposed by agents: approve (shows the code) or refuse.
  if (ngp) main.appendChild(ptGatewayProposals(gatewayProposals));
  // Unapproved repositories on owned machines: 1-click Approve / Ignore cards.
  if (nur) main.appendChild(ptUnapprovedRepositories(unapprovedRepos));

  const zone = beforeZone || h('section', { class: 'pt-stack', 'aria-label': tp('pt.decisions_aria') });
  main.appendChild(zone);
  // Review decks not yet decided, under the questions: even without a question beside, a
  // waiting decision shows here.
  if (notAvailable) main.appendChild(ptAssemblages(data.decks));

  // What awaits two actions (type /compact, invite, "Seen") stays a card, under the
  // decision, desktop and phone alike.
  const steps = h('div', { class: 'pt-steps' });
  // A blocked session goes first: it does nothing while nobody answers.
  // A tool cut off on a machine goes before everything: nothing reaches its sessions any
  // more.
  if (nd) steps.appendChild(ptDisconnections(deco));
  if (np) steps.appendChild(ptPermissions(data.permissions));
  if (npa) steps.appendChild(ptProjectAlerts(projectAlerts));
  if (nc) steps.appendChild(ptCompactions(data.compactions));
  if (not) steps.appendChild(ptEntries(data.join_requests));
  if ((data.abandoned_handoffs || []).length) steps.appendChild(ptHandoff(data.abandoned_handoffs));
  main.appendChild(steps);

  // On phones, alerts as full cards, under the pile (the former order); on desktop, they are
  // the row pills.
  const sides = h('div', { class: 'pt-sides' });
  if ((data.enrollments || []).length) sides.appendChild(ptEnrollments(data.enrollments));
  if ((data.new_logins || []).length) sides.appendChild(ptLogins(data.new_logins));
  if ((data.factor_changes || []).length) sides.appendChild(ptFactors(data.factor_changes));
  if (data.short_code) sides.appendChild(ptCodeShort(data.code_to_set));
  if (alerts.length) sides.appendChild(ptAlertsContext(alerts));
  main.appendChild(sides);

  drawStack(zone);

  // On phones, the pile holds the screen: a line leads to the rest. Without the threads:
  // "Your threads" counts them just below.
  const remainder = remainderSummary({
    acces: (data.enrollments || []).length + (data.new_logins || []).length + (data.short_code ? 1 : 0)
      + (data.factor_changes || []).length,
    demandes: not,
    sessions: nd + nc + (data.abandoned_handoffs || []).length + alerts.length });
  if (remainder && nq) {
    const target = steps.childNodes.length ? steps : sides;
    main.insertBefore(h('button', { class: 'pt-rest', type: 'button',
      onclick: () => target.scrollIntoView({ behavior: 'smooth', block: 'start' }) },
    h('span', { class: 'pt-rest-t' }, h('b', { text: tp('pt.the_rest') }), h('span', { text: remainder })),
    h('span', { class: 'pt-rest-chevron', 'aria-hidden': 'true', text: '›' })), steps);
  }
  ptThreadsReplies(bottom, data);
  if (here != null) scrolls.scrollTop = here;
  if (anchor) anchor();
}

/**
 * The page keeps in place what the user is looking at when what is above changes height (a
 * card entering or leaving). Before redrawing: measure the first visible card; the returned
 * function, called after, puts that card back at the same place on screen. Nothing to do at
 * the top of the page (the browser does not anchor either: top stays top).
 */
function anchorScroll(el, scrolls) {
  if (!scrolls || scrolls.scrollTop <= 0) return null;
  const top = scrolls.getBoundingClientRect().top;
  const view = $$('.pt-card.above, .pt-thread[data-tid]', el).find((c) => c.getBoundingClientRect().bottom > top);
  if (!view) return null;
  const sel = view.dataset.tid ? `.pt-thread[data-tid="${view.dataset.tid}"]` : '.pt-card.above';
  const offset = view.getBoundingClientRect().top - top;
  return () => {
    const after = $(sel, el);
    if (!after) return;
    const gap = after.getBoundingClientRect().top - top - offset;
    if (gap) scrolls.scrollTop += gap;
  };
}

function readLater() {
  try {
    const v = JSON.parse(localStorage.getItem(PT_LATER) || '[]');
    return Array.isArray(v) ? v.filter(Number.isFinite) : [];
  } catch (e) { return []; }
}

function writeLater(ids) {
  try {
    if (ids.length) localStorage.setItem(PT_LATER, JSON.stringify(ids));
    else localStorage.removeItem(PT_LATER);
  } catch (e) { /* refused: the pile forgets "later" at reload */ }
}

/**
 * The welcome of someone who arrives: where their threads show up, where to connect their
 * agents. The server decides (`welcome`): it stays until they have written in a thread or
 * connected a machine.
 */
function welcomeCard() {
  const [before, after] = tp('welcome.machines', { machines: '\n' }).split('\n');
  return h('section', { class: 'card pt-welcome', 'aria-labelledby': 'pt-welcome-t' },
    h('h2', { id: 'pt-welcome-t', text: tp('welcome.title') }),
    h('p', { text: tp('welcome.threads') }),
    h('p', null, before, h('a', { href: '/machines', text: tp('nav.postes'),
      onclick: (e) => { e.preventDefault(); navigate('/machines'); } }), after));
}

/**
 * Threads under the decisions; "Your threads" is only a section title now, with its count:
 * the former header folded the whole list in one click and left an empty screen. Groups
 * (Pinned, My threads, Waiting, Background, Quiet) keep their own folding; the former
 * overall preference (`agora.pt-fils`) is no longer read: the screen starts unfolded.
 */
function ptThreadsReplies(bottom, data) {
  const newOnes = data.threads.filter((f) => unreadThread(f.thread_id, f)).length;
  bottom.appendChild(h('div', { class: 'pt-threadshead titre' },
    h('span', { class: 'pt-filstete-t', text: t('pt.your_threads') }),
    h('span', { class: 'sub', text: tn('threads.count', data.threads.length) }),
    newOnes ? h('span', { class: 'pt-filsnv', text: tn('pt.threads_new', newOnes) }) : null,
    h('button', {
      class: 'btn primary small nf-button pt-nf-btn', type: 'button',
      text: tp('threads.new_btn'),
      title: tp('threads.new_title'),
      onclick: () => openNewThread(),
    })));
  const cards = threadsCards(data.threads);
  if (!data.threads.length) {
    bottom.appendChild(h('div', { class: 'empty', text: tp('pt.no_thread') }));
    return;
  }
  // the same arrangement as the thread column (drawSections): a thread the user does not
  // take part in, followed or between agents, goes under "Between agents"
  for (const s of classifyThreads(data.threads, { maintenantMs: now(), participe: forYouThreadTakesPart,
    nonLu: (f) => unreadThread(f.thread_id, f) })) {
    bottom.appendChild(sectionHeader(s, 'pourtoi', () => redrawThreads(true)));
    if (foldedSection(s, 'pourtoi')) continue;
    const grid = h('div', { class: 'pt-threads' });
    for (const f of s.items) grid.appendChild(cards.get(f.thread_id));
    bottom.appendChild(grid);
  }
}

// -- the decision pile ---------------------------------------------------------------

const NS_SVG = 'http://www.w3.org/2000/svg';
const ICONS = {
  tard: [['circle', { cx: 12, cy: 13, r: 8 }], ['path', { d: 'M12 9v4l2.5 2M9 2h6' }]],
  fil: [['path', { d: 'M5 5h14v10H9l-4 4z' }]],
  suiv: [['path', { d: 'M12 19V5M6 11l6-6 6 6' }]],
  coche: [['path', { d: 'm5 12 5 5 9-10' }]],
  // the alert as a line icon (instead of the ⚠ character, read as an emoji)
  alerte: [['path', { d: 'M10.29 3.86 1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z' }],
    ['path', { d: 'M12 9v4' }], ['path', { d: 'M12 17h.01' }]],
};

function doIcon(name) {
  const svg = document.createElementNS(NS_SVG, 'svg');
  svg.setAttribute('viewBox', '0 0 24 24');
  svg.setAttribute('class', 'pt-icon');
  svg.setAttribute('aria-hidden', 'true');
  for (const [tag, attrs] of ICONS[name]) {
    const el = document.createElementNS(NS_SVG, tag);
    for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, String(v));
    svg.appendChild(el);
  }
  return svg;
}

/** The badge of an author: their initials, in the color of their session. */
function authorPill(q) {
  return h('span', { class: 'pt-av', 'aria-hidden': 'true', text: initials(doQuestionAuthor(q)),
    style: sessionStyle(q.author_session_code, q.author_repo) });
}

/**
 * Draws the pile: counts, progress, the top card (on phones, two ghost cards behind), its
 * actions, then the following ones summarized and the questions put later. Empty pile: the
 * end tick.
 */
function drawStack(zone) {
  // The top card stays in place while its question has not changed (node, typed text, fold,
  // formulas); only another question enters.
  const beforeAbove = $('.pt-card.above', zone);
  const before = beforeAbove && !beforeAbove.classList.contains('sortie') && !beforeAbove.style.transform
    ? { rid: Number(beforeAbove.dataset.rid), sig: beforeAbove.dataset.sig } : null;
  const beforeActions = $('.pt-actions', zone);
  const data = ptData || { questions: [] };
  const aliveOnes = data.questions.filter((q) => !ptDone.has(q.request_id));
  const allAlive = (data.all_questions || data.questions).filter((q) => !ptDone.has(q.request_id));
  const laterIds = keepAlive(readLater(), allAlive.map((q) => q.request_id));
  if (ptData && !ptErr) writeLater(laterIds);
  const { aTrancher: toDecide, tard: later } = stackOrder(aliveOnes, laterIds);
  ptOrder = toDecide.map((q) => q.request_id);
  ptCurrent = currentItem(ptOrder, ptCurrent);
  const here = toDecide.find((q) => q.request_id === ptCurrent) || null;
  const facts = ptDone.size;
  const sig = here ? questionSignature(here, goalOf(here.thread_id)) : null;
  const action = cardAction(before, here ? { rid: here.request_id, sig } : null);
  if (action === 'garder') { beforeAbove.remove(); if (beforeActions) beforeActions.remove(); }
  clear(zone);

  if (toDecide.length || later.length || facts) {
    const pill = (text, n, on) => h('span', { class: 'pt-pill-line' + (on ? ' on' : '') }, text, h('b', { text: String(n) }));
    // On phones, "Later N" is a button that puts these questions back into the pile (the
    // desktop pill row is hidden there); on desktop, the pill stays a count, the button does
    // not show.
    zone.appendChild(h('div', { class: 'pt-stacks' },
      pill(t('pt.to_decide'), toDecide.length, true),
      later.length ? [h('span', { class: 'pt-pill-line pt-pill-account' }, t('pt.later'), h('b', { text: String(later.length) })),
        h('button', { class: 'pt-pill-line pt-pill-resume', type: 'button', onclick: () => resumeLater(zone),
          'aria-label': tp('pt.resume_later', { quoi: laterSentence(later.length) }) },
        t('pt.later'), h('b', { text: String(later.length) }), h('span', { class: 'pt-pill-rep', 'aria-hidden': 'true', text: t('pt.resume') }))]
        : pill(t('pt.later'), 0),
      pill(t('pt.decided'), facts)));
    const p = progressValue(facts, toDecide.length, later.length, here ? ptOrder.indexOf(here.request_id) : -1);
    zone.appendChild(p.segments
      ? h('div', { class: 'pt-prog', 'aria-hidden': 'true' }, p.segments.map((c) => h('i', { class: c || null })))
      : h('div', { class: 'pt-prog continuous', 'aria-hidden': 'true' },
        h('i', { class: 'fait', style: `flex-grow:${p.part}` }), h('i', { style: `flex-grow:${1 - p.part}` })));
  }

  if (!here && !facts && !later.length) return; // the header line says what the page is waiting for
  const scene = h('div', { class: 'pt-scene' + (here ? '' : ' fin') });
  if (here) {
    const behind = toDecide.length - 1;
    if (behind >= 2) scene.appendChild(h('div', { class: 'pt-card pt-ghost f2', 'aria-hidden': 'true' }));
    if (behind >= 1) scene.appendChild(h('div', { class: 'pt-card pt-ghost f1', 'aria-hidden': 'true' }));
    const card = action === 'garder' ? beforeAbove : decisionCard(here, zone);
    scene.appendChild(card);
    card.dataset.sig = sig;
    if (action === 'entrer') {
      card.classList.add('entree');
      card.addEventListener('animationend', () => card.classList.remove('entree'), { once: true });
    }
  } else {
    scene.appendChild(stackBottom(facts, later.length, zone));
  }
  zone.appendChild(scene);
  if (here && action === 'garder' && beforeActions) {
    $('.pt-g.suiv', beforeActions).disabled = ptOrder.length < 2;
    zone.appendChild(beforeActions);
  } else if (here) zone.appendChild(stackActions(here, zone));

  // The following ones and "later" as pills, in the row under the title, next to the alerts
  // (on phones the row is hidden: the next ones stay behind the card, the "Next" button is
  // enough).
  const then = $('#view-pourtoi .pt-then');
  if (then) {
    const q = $('.pt-then-q', then);
    const next = toDecide.filter((x) => x !== here);
    if (q) {
      clear(q);
      for (const x of next) q.appendChild(questionPill(x, zone, false));
      for (const x of later) q.appendChild(questionPill(x, zone, true));
      q.hidden = !next.length && !later.length;
    }
    const kicker = $('.pt-kicker', then);
    if (kicker) kicker.hidden = q ? q.hidden : true;
    if (!ptAnnexesInHero) for (const a of ptAnnexesThen) then.appendChild(a);
    then.hidden = ptAnnexesInHero || !q || (q.hidden && !ptAnnexesThen.length);
  }
  // Measured once placed, on phones only: a card whose options overflow takes their height;
  // the body folds if it exceeds, unless unfolded.
  requestAnimationFrame(() => {
    const above = $('.pt-card.above', zone);
    if (!above) return;
    const tel = PHONE.matches;
    if (tel && above.scrollHeight > above.clientHeight + 2) above.classList.add('tall');
    const c = $('.pt-cbody', above);
    if (!c) return;
    const expanded = ptExpanded.has(Number(above.dataset.rid));
    const mode = bodyMode(tel, expanded, !expanded && c.scrollHeight > c.clientHeight + 2);
    c.classList.toggle('entier', mode === 'entier');
    const read = $('.pt-read', above);
    if (read) read.hidden = mode === 'entier';
  });
}

/**
 * The end tick: everything is decided; what remains "later" is listed below.
 */
function stackBottom(facts, laterN, zone) {
  let title, text;
  if (laterN) {
    title = tp('pt.pile_done_now');
    text = tn('pt.kept_for_later', laterN)
      + (facts ? `, ${tn('pt.decided_here', facts)}` : '.');
  } else {
    title = tp('pt.pile_all_done');
    text = tn('pt.decided_here', facts);
  }
  return h('div', { class: 'pt-end' },
    h('div', { class: 'pt-end-halo' }, doIcon('coche')),
    h('h2', { class: 'pt-end-t', text: title }),
    h('p', { class: 'pt-end-p', text: text }),
    // On phones only (hidden on desktop, which has its pill row), the action that reopens
    // what is kept for later.
    laterN ? h('button', { class: 'btn pt-end-resume', type: 'button', onclick: () => resumeLater(zone),
      text: tp('pt.resume_later', { quoi: laterSentence(laterN) }) }) : null);
}

/** "the question", "the 6 questions": what the action takes back. */
function laterSentence(n) {
  return tn('pt.later_q_phrase', n);
}

/**
 * Everything "later" comes back into the pile, at its place (the pile order does not
 * change); empty pile, the first set aside goes on top.
 */
function resumeLater(zone) {
  const ids = readLater();
  writeLater([]);
  if (ptCurrent == null || !ptOrder.includes(ptCurrent)) ptCurrent = ids[0] ?? null;
  drawStack(zone);
}

/**
 * A decision as a card: who, since when and in which thread; the title, the body (whole on
 * desktop, foldable on phones); the options as large buttons in three columns. "Choose, then
 * send": tapping an option selects it (cyan) without sending anything, the text field takes
 * over, the button becomes "Send B"; Enter sends, Escape or a second tap cancels the choice,
 * tapping another option changes it. Below, always: free text and Send (`ptQuestion`), "several choices"
 * (tapping checks) and "close the question". The fold, the "several choices" mode and the
 * selection survive a redrawn card, the selection through the draft
 * (`agora.pt.<request_id>`), like the text.
 */
function decisionCard(q, zone) {
  const rid = q.request_id;
  const { titre: title, corps: body } = questionTitle(q.content);
  const stat = h('div', { class: 'pt-qstat', role: 'alert' });
  const expanded = ptExpanded.has(rid);
  const bodyEl = body ? h('div', { class: 'pt-cbody pt-qtext' + (expanded ? ' deplie' : '') }, renderText(body)) : null;
  const read = bodyEl ? h('button', { class: 'pt-read', type: 'button', text: expanded ? tp('pt.fold') : tp('pt.read_all'),
    hidden: !expanded }) : null;
  if (read) {
    read.addEventListener('click', () => {
      const opened = !ptExpanded.has(rid);
      if (opened) ptExpanded.add(rid); else ptExpanded.delete(rid);
      bodyEl.classList.toggle('deplie', opened);
      read.textContent = opened ? tp('pt.fold') : tp('pt.read_all');
    });
  }
  const options = q.options || [];
  const form = ptQuestion(q, options.length ? { rows: '2' } : { placeholder: tp('pt.your_opinion'), rows: '4' });
  const slots = () => $$('.pt-opt input', form);
  const checkedList = () => slots().map((b, i) => (b.checked ? i : -1)).filter((i) => i >= 0);
  const button = $('.pt-reply .btn.primary', form);
  const field = $('.pt-text', form);
  const opts = options.length ? h('div', { class: 'pt-copts' }, options.map((o, i) => {
    const d = splitOption(o);
    const reco = q.recommended === i;
    return h('button', { class: 'pt-copt' + (reco ? ' reco' : ''), type: 'button', dataset: { i: String(i) },
      onclick: () => touchOption(i) },
    h('span', { class: 'pt-k', text: String.fromCharCode(65 + i) }),
    h('span', { class: 'pt-copt-t' }, h('span', { class: 'pt-copt-l' }, refNodes(d.titre, true)),
      d.detail ? h('span', { class: 'pt-copt-d' }, refNodes(d.detail, true)) : null),
    reco ? h('span', { class: 'pt-advice', text: t('pt.recommended_badge') }) : null);
  })) : null;
  /**
   * The visual state from the boxes: the chosen option in cyan and the label "Send B" (the
   * state comes from `etatSelection`, tested apart).
   */
  function updateSelection() {
    const multi = card.classList.contains('multi');
    slots().forEach((b, i) => {
      const bt = opts && $(`.pt-copt[data-i="${i}"]`, opts);
      if (!bt) return;
      const chosenOne = !multi && b.checked;
      bt.classList.toggle('chosen', chosenOne);
      bt.classList.toggle('checked', multi && b.checked);
      // A single choice says yes with its key: the letter becomes a filled check.
      // "Several choices" keeps every letter, its ticks sit on the side.
      const key = $('.pt-k', bt);
      if (key) key.textContent = chosenOne ? '✓' : String.fromCharCode(65 + i);
      bt.setAttribute('aria-pressed', String(b.checked));
      const reco = q.recommended === i;
      bt.title = multi ? tp('pt.opt_tip_multi')
        : reco ? tp('pt.opt_tip_reco')
          : tp('pt.opt_tip_single');
    });
    const state = selectionState({ coches: checkedList(), multi });
    if (button) {
      const chosen = !multi && state.o.length ? String.fromCharCode(65 + state.o[0]) : null;
      clear(button);
      button.appendChild(h('span', { text: chosen ? t('pt.send_letter', { l: chosen }) : t('pt.send') }));
      if (chosen) button.appendChild(h('span', { class: 'pt-env-hint', text: 'Enter · Esc' }));
      button.classList.toggle('with-choice', !!chosen);
    }
  }
  /**
   * Sets the state in the boxes (the draft follows through the change event), redraws, and
   * when one has just chosen, gives the field focus.
   */
  function putDown(state, mainTaken) {
    slots().forEach((b, i) => {
      const on = state.o.includes(i);
      if (b.checked !== on) { b.checked = on; b.dispatchEvent(new Event('change')); }
    });
    updateSelection();
    if (mainTaken && field) field.focus();
  }
  function touchOption(i) {
    const multi = card.classList.contains('multi');
    const state = selectionState({ coches: checkedList(), touchee: i, multi });
    // On phones the field does not take the focus: the on-screen keyboard would cover the
    // options.
    putDown(state, !multi && !PHONE.matches && state.o.length > 0);
  }
  function cancelSelection() {
    if (!checkedList().length) return;
    putDown(selectionState({ coches: checkedList(), annuler: true }));
  }
  /** Leaving "several choices" unchecks everything: a hidden check never leaves. */
  function putMulti(yes) {
    card.classList.toggle('multi', yes);
    if (yes) ptMulti.add(rid);
    else {
      ptMulti.delete(rid);
      for (const b of slots()) if (b.checked) { b.checked = false; b.dispatchEvent(new Event('change')); }
    }
    if (multiB) {
      multiB.textContent = yes ? t('pt.single') : t('pt.multi');
      multiB.setAttribute('aria-pressed', String(yes));
    }
    updateSelection();
  }
  const multiB = options.length > 1 ? h('button', { class: 'pt-multi-b', type: 'button',
    text: t('pt.multi'), 'aria-pressed': 'false',
    title: tp('pt.multi_tip'),
    onclick: () => putMulti(!card.classList.contains('multi')) }) : null;
  if (multiB) $('.pt-qhead .pt-fill', form).before(multiB);

  // Enter (without Shift) sends from the field; Escape cancels the choice, wherever it is
  // typed on the card: the selection is never lost by accident, it shows (cyan) and is
  // undone with one key.
  // On phones, Enter makes a new line; the button sends.
  field.addEventListener('keydown', (ev) => {
    // A held Enter (the one that chose the option) neither sends nor adds lines.
    if (enterSends(ev.key, ev.shiftKey, PHONE.matches)) {
      ev.preventDefault();
      if (enterSends(ev.key, ev.shiftKey, PHONE.matches, ev.repeat)) button.click();
    }
  });

  const card = h('article', { class: 'pt-card above', dataset: { rid: String(rid) },
    'aria-label': title ? refPlainText(title) : tp('pt.decision_aria') },
  h('div', { class: 'pt-stamp tard', 'aria-hidden': 'true', text: tp('pt.later') }),
  h('div', { class: 'pt-stamp suiv', 'aria-hidden': 'true', text: tp('pt.next_card') }),
  h('div', { class: 'pt-stamp ok', 'aria-hidden': 'true', text: tp('pt.stamp_sent') }),
  h('div', { class: 'pt-cwho', title: q.author_handle ? sessionAddress(questionAuthor(q)) : '' },
    authorPill(q),
    h('b', { class: 'pt-cname', text: doQuestionAuthor(q) }),
    h('button', { class: 'pt-cfil', type: 'button', title: threadBut(q.thread_id),
      text: `· ${q.thread_subject || `fil #${q.thread_id}`}`, onclick: () => navigate(`/threads/${q.thread_id}`) }),
    q.late ? h('span', { class: 'tag pt-late', text: tp('pt.late_tag') }) : null,
    forYouCorner(q, h('span', { class: 'pt-cage', dataset: { rid: String(rid) }, text: shortAge(q) }))),
  authorSmall(questionCardAuthor(q)),
  title ? h('h2', { class: 'pt-ctitle' }, refNodes(title)) : null,
  bodyEl, read, opts, h('div', { class: 'pt-free' }, form), stat);
  card.addEventListener('keydown', (ev) => {
    if (ev.key !== 'Escape' || !checkedList().length) return;
    ev.preventDefault();
    ev.stopPropagation();
    cancelSelection();
  });
  // A draft may hold several ticks (from the thread): shown as such, never sent under the
  // label of a single choice.
  if (ptMulti.has(rid) || checkedList().length > 1) putMulti(true);
  else updateSelection();
  armSwipe(card, zone);
  return card;
}

/** The thread tooltip of a card: open it, and its goal if set. */
function threadBut(tid) {
  const goal = goalOf(tid);
  return goal ? tp('pt.open_thread_goal', { but: goal }) : tp('pt.open_thread');
}

/** The set goal of a thread (or null) from the last read. */
function goalOf(tid) {
  const f = ((ptData && ptData.threads) || []).find((x) => x.thread_id === tid);
  return (f && f.goal) || null;
}

/**
 * A waiting decision as a pill (the following one or "later"): the thread and its number of
 * options. A click puts it on top and takes it out of "later".
 */
function questionPill(q, zone, later) {
  const n = (q.options || []).length;
  const put = () => {
    if (later) writeLater(bringBackLate(readLater(), q.request_id));
    ptCurrent = q.request_id;
    drawStack(zone);
    const above = $('.pt-card.above', zone);
    if (above) above.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
  };
  const { titre: title } = questionTitle(q.content);
  const cleanTitle = title ? refPlainText(title) : '';
  return h('button', { class: 'pt-pill' + (later ? ' tard' : ''), type: 'button', onclick: put,
    title: (later ? tp('pt.put_back_pile') : tp('pt.put_on_top'))
      + (cleanTitle ? ` — ${cleanTitle}` : '') },
  h('span', { class: 'pt-pill-t', text: q.thread_subject || `fil #${q.thread_id}` }),
  h('span', { class: 'pt-pill-m', text: n ? tn('pt.n_options', n) : tp('pt.your_opinion_lc') }));
}

/** The three actions under the card: later, open the thread, next. */
function stackActions(q, zone) {
  const action = (cls, label, icon, f, off) => h('button', { class: `pt-g ${cls}`, type: 'button',
    disabled: off || null, onclick: f }, h('span', { class: 'pt-circle' }, doIcon(icon)), h('span', { text: label }));
  return h('div', { class: 'pt-actions' },
    action('tard', t('pt.later'), 'tard', () => push('tard', zone)),
    action('fil', t('pt.open_thread'), 'fil', () => navigate(`/threads/${q.thread_id}`)),
    action('suiv', t('pt.next_card'), 'suiv', () => push('suivante', zone), ptOrder.length < 2));
}

/**
 * "Later" or "Next" on the top card: it leaves (to the left, upward), the next one comes up.
 */
function push(direction, zone) {
  const rid = ptCurrent;
  if (rid == null) return;
  if (direction === 'tard') {
    writeLater(later(readLater(), rid));
    ptCurrent = afterWithdrawal(ptOrder, rid);
  } else {
    ptCurrent = following(ptOrder, rid);
  }
  exitCard($('.pt-card.above', zone), direction === 'tard' ? 'gauche' : 'haut', () => drawStack(zone));
}

/**
 * The card leaves in one direction, then `apres` redraws (right away without motion, or if
 * the card is gone).
 */
function exitCard(card, direction, after) {
  if (!card || !card.isConnected || window.matchMedia('(prefers-reduced-motion: reduce)').matches) {
    after();
    return;
  }
  card.classList.add('sortie');
  card.style.transform = direction === 'gauche' ? 'translate(-130%, 24px) rotate(-14deg)' : 'translateY(-115%)';
  setTimeout(() => { if (card.isConnected) after(); }, 280);
}

/**
 * An answer sent from here (option tapped, form, closing): the pile advances if the card was
 * on top. Also from the thread screen, where the hidden pile follows.
 */
function afterStack(rid) {
  const zone = $('#view-pourtoi .pt-stack');
  if (!zone) return;
  const aboveWas = ptCurrent === rid;
  if (aboveWas) ptCurrent = afterWithdrawal(ptOrder, rid);
  const next = () => { if (zone.isConnected) { drawStack(zone); ptUpdateOnPlace(); } };
  const card = $(`.pt-card.above[data-rid="${rid}"]`, zone);
  if (card && aboveWas) setTimeout(() => exitCard(card, 'haut', next), 450);
  else next();
}

/**
 * With a finger, on phones: swipe left = later, up = next. As soon as the finger has moved
 * beyond the tap threshold, the following click is swallowed: an option never leaves from a
 * swipe.
 */
function armSwipe(card, zone) {
  let id = null, x0 = 0, y0 = 0, dx = 0, dy = 0, traveled = 0, swiped = false, swallow = false;
  card.addEventListener('pointerdown', (ev) => {
    swallow = false;
    if (ev.pointerType === 'mouse' || !PHONE.matches || id !== null) return;
    if (ev.target.closest('textarea, input, select, .pt-free')) return;
    id = ev.pointerId; x0 = ev.clientX; y0 = ev.clientY; dx = 0; dy = 0; traveled = 0; swiped = false;
  });
  card.addEventListener('pointermove', (ev) => {
    if (ev.pointerId !== id) return;
    dx = ev.clientX - x0; dy = ev.clientY - y0;
    traveled = Math.max(traveled, Math.hypot(dx, dy));
    if (!swiped && traveled >= CLICK_THRESHOLD) {
      swiped = true;
      try { card.setPointerCapture(id); } catch (e) { /* the finger is already gone */ }
      card.classList.add('swipe');
    }
    if (!swiped) return;
    card.style.transform = `translate(${dx}px, ${Math.min(0, dy)}px) rotate(${dx / 16}deg)`;
    const toward = classifyGesture(dx, dy, traveled);
    card.dataset.vers = toward === 'tard' || toward === 'suivante' ? toward
      : dx < -CLICK_THRESHOLD * 4 && -dx > -dy ? 'presque-tard' : dy < -CLICK_THRESHOLD * 4 ? 'presque-suivante' : '';
  });
  const end = (ev) => {
    if (ev.pointerId !== id) return;
    id = null;
    if (!swiped) return;
    swallow = true;
    setTimeout(() => { swallow = false; }, 400);
    card.classList.remove('swipe');
    delete card.dataset.vers;
    const g = ev.type === 'pointercancel' ? 'rien' : classifyGesture(dx, dy, traveled);
    if (g === 'tard' || g === 'suivante') push(g, zone);
    else card.style.transform = '';
  };
  card.addEventListener('pointerup', end);
  card.addEventListener('pointercancel', end);
  card.addEventListener('click', (ev) => {
    if (!swallow) return;
    swallow = false;
    ev.preventDefault();
    ev.stopPropagation();
  }, true);
}

// -- follow up on silent sessions
// -----------------------------------------------------------
//
// Decision: a button that sends "Where do things stand?" at once to all sessions silent for
// more than 30 min, in their threads. NO automatic wake-up: the server only says who is
// silent (GET /api/v3/ui/silent-sessions, the rule is written there); the user sees the list of
// threads and the number of sessions, then confirms with one click. One message per thread,
// through the thread button path (POST /api/v3/ui/message); "To:" the silent session when it is
// alone in its thread (with several, the message goes to all, since a message only
// designates one session). The panel carries `confirm`: open, the view does not redraw
// underneath.
// The button is in the Sessions screen (it acts on sessions).

/**
 * The button and its panel live in the Sessions screen (sessions.js); the sending logic
 * stays here, with `ptPost`.
 */
export function sessionsSilent() {
  const button = h('button', { class: 'btn small pt-silent-b', type: 'button',
    text: tp('pt.silent_btn'),
    title: tp('pt.silent_btn_tip') });
  const panel = h('div', { class: 'card pt-silent confirm', hidden: true, role: 'region',
    'aria-label': tp('pt.silent_aria') });
  const close = () => { panel.hidden = true; clear(panel); button.disabled = false; };
  const threadLine = (f) => {
    const state = h('span', { class: 'pt-mu-state' });
    const el = h('li', { class: 'pt-mu-thread', dataset: { tid: String(f.thread_id) } },
      h('div', { class: 'pt-mu-head' },
        h('a', { class: 'pt-mu-subject', href: `/threads/${f.thread_id}`,
          text: f.subject || tp('pt.thread_num', { id: f.thread_id }) }),
        state),
      h('div', { class: 'pt-mu-sess' }, f.sessions.map((x) => h('span', { class: 'pt-mu-s',
        title: x.address },
        tp('pt.silent_since', { nom: doSessionName(x), span: span(x.silent_min * 60) }),
        x.in_turn ? statePill('occupee') : null))));
    el.etat = state;
    return el;
  };
  async function send(threads, go, summary) {
    ptSends.add('muettes');
    go.disabled = true;
    let ok = 0;
    for (const f of threads) {
      const li = $(`.pt-mu-thread[data-tid="${f.thread_id}"]`, panel);
      const st = h('div');
      const forWhom = f.sessions.length === 1 ? f.sessions[0].address : null;
      li.etat.textContent = tp('pt.silent_sending');
      if (await ptPost(f.thread_id, PROGRESS_CHECK, st, null, forWhom)) {
        ok += 1;
        li.etat.textContent = tp('pt.silent_asked');
        li.classList.add('ok');
      } else {
        li.etat.textContent = tp('pt.silent_failed');
        li.classList.add('err');
        li.appendChild(st);
      }
    }
    ptSends.delete('muettes');
    clear(summary).appendChild(h('div', { class: ok === threads.length ? 'ok-line' : 'error-line',
      text: ok === threads.length
        ? tp('pt.silent_sent_all', { fils: tn('pt.rest_threads', ok) })
        : tp('pt.silent_sent_partial', { ok, total: threads.length }) }));
    $$('.pt-mu-act .btn:not(.primary)', panel).forEach((b) => b.remove());
    go.replaceWith(h('button', { class: 'btn', type: 'button', text: tp('common.close'),
      onclick: close }));
  }
  async function open() {
    button.disabled = true;
    panel.hidden = false;
    clear(panel).appendChild(h('div', { class: 'faint', text: tp('pt.silent_searching') }));
    let r;
    try {
      r = await api('GET', '/api/v3/ui/silent-sessions');
    } catch (e) {
      clear(panel);
      if (e.status !== 401) panel.appendChild(errorBox(e));
      panel.appendChild(h('div', { class: 'actions' },
        h('button', { class: 'btn', type: 'button', text: tp('common.close'), onclick: close })));
      return;
    }
    clear(panel);
    const filtered = r || {};
    const threads = filtered.threads || [];
    if (!threads.length) {
      panel.appendChild(h('p', { class: 'pt-mu-title',
        text: tp('pt.silent_none', { min: filtered.threshold_min }) }));
      panel.appendChild(h('div', { class: 'actions' },
        h('button', { class: 'btn', type: 'button', text: tp('common.close'), onclick: close })));
      return;
    }
    const summary = h('div', { role: 'status' });
    const go = h('button', { class: 'btn primary', type: 'button',
      text: tp('pt.silent_go', { send: t('pt.send'), prompt: t('threads.status_prompt'), msgs: tn('pt.n_messages', threads.length) }) });
    go.addEventListener('click', () => send(threads, go, summary));
    panel.appendChild(h('p', { class: 'pt-mu-title',
      text: tp('pt.silent_found', { sessions: tn('pt.n_silent_sessions', filtered.sessions), min: filtered.threshold_min, fils: tn('pt.rest_threads', threads.length) }) }));
    panel.appendChild(h('ul', { class: 'pt-mu-list' }, threads.map(threadLine)));
    panel.appendChild(h('div', { class: 'faint pt-mu-note',
      text: tp('pt.silent_note') }));
    panel.appendChild(h('div', { class: 'actions pt-mu-act' },
      h('button', { class: 'btn', type: 'button', text: tp('common.cancel'), onclick: close }), go));
    panel.appendChild(summary);
    go.focus();
  }
  button.addEventListener('click', open);
  return { bouton: button, panneau: panel };
}

// -- compaction
// -----------------------------------------------------------------------------
//
// None of the user's tools compacts a session from outside: "ask to compact" warns the user
// (they are the one typing /compact) and tells the session. The request closes when the user
// says "done", or by itself when the next measure shows the context has dropped.

function measuredSessionName(x) {
  return doSessionName(x);   // a single name, everywhere
}

function ptCompactions(list) {
  const box = h('div', { class: 'pt-compactions' },
    h('div', { class: 'section-title' }, h('span', { text: tp('pt.compact_title') }),
      h('span', { class: 'sub', text: tn('pt.n_sessions', list.length) })));
  for (const a of list) {
    const stat = h('div', { class: 'pt-qstat' });
    const close = (state) => async (ev) => {
      const b = ev.currentTarget;
      b.disabled = true;
      try {
        await api('POST', `/api/v3/ui/actions/${a.id}/close`, { state });
      } catch (e) {
        b.disabled = false;
        if (e.status !== 401) clear(stat).appendChild(errorBox(e));
      }
    };
    box.appendChild(h('div', { class: 'card pt-compact', dataset: { aid: String(a.id) } },
      h('div', { class: 'pt-compact-head' },
        h('span', { class: 'pt-compact-name', text: measuredSessionName(a), title: sessionAddress(a) }),
        forYouCorner(a, a.metrics && a.metrics.context_used != null ? gauge(a.metrics) : null)),
      h('p', { class: 'pt-compact-line', text: a.human_line || tp('pt.compact_hint') }),
      h('div', { class: 'pt-qmeta', text: tp('pt.requested_by', { qui: humanAgent(a.requester), ago: ago(a.requested_on) })
        + (a.why ? ` · ${a.why}` : '') }),
      h('div', { class: 'pt-compact-actions' },
        h('button', { class: 'btn', type: 'button', text: tp('pt.compact_done'), onclick: close('done') }),
        h('button', { class: 'link', type: 'button', text: tp('pt.compact_cancel'), onclick: close('cancelled') })),
      stat));
  }
  return box;
}

// -- pending permissions
// --------------------------------------------------------------------
//
// A session has been waiting for a permission (a tool, a command) for longer than the server
// threshold (10 min by default). The card does not answer the tool: it says where to answer.
// It closes by itself when the session resumes; "Seen" removes it, and it does not come back
// for that blockage.

// When answering from Agora is in service, a session waiting for a permission through its
// tool's hook arrives here right away (type `permission_demande`): the real command, the
// full input unfoldable, Allow / Deny (permission-pure.js). The terminal stays usable: the
// first answer prevails, the card leaves at the next refresh.
const ptPermExpanded = new Set();   // ids of the requests whose input is unfolded
const ptPermDone = new Map();    // id -> accepted decision (the card says "transmitted"
                                   // until it leaves)

function ptRequestPermission(p) {
  // The actions are those of the thread banner (thread-permission.js).
  const remainder = minutesLeft(p, Date.now());
  const desc = p.description && p.description !== p.command ? p.description : '';
  const instruction = p.instruction || threadInstruction(p);
  const ageText = tp('perm.waiting_since', { ago: ago(p.since) })
    + (remainder === null ? '' : tp('perm.timeout_terminal', { min: remainder }));
  const el = h('div', { class: 'card pt-compact pt-permission', dataset: { aid: String(p.id) } });
  const g = requestActions(p, ptPermExpanded, ptPermDone, {
    shownDesc: desc,
    onToggle: (open) => el.classList.toggle('is-expanded', open),
  });
  if (g.details.open) el.classList.add('is-expanded');
  appendAll(el, [
    h('div', { class: 'pt-permission-head' },
      h('span', { class: 'pt-permission-who' },
        h('span', { class: 'pt-compact-name', text: doSessionName(p), title: sessionAddress(p) }),
        p.tool ? h('span', { class: 'pt-permission-tool', text: p.tool }) : null),
      forYouCorner(p, h('span', { class: 'pt-permission-age', text: ageText }))),
    desc ? h('p', { class: 'pt-permission-desc', text: desc }) : null,
    p.command ? h('pre', { class: 'pt-permission-cmd pt-permission-preview', text: p.command }) : null,
    g.details,
    g.gestes,
    g.avis,
    instruction ? h('p', { class: 'pt-compact-line faint', text: instruction }) : null,
    g.stat]);
  return el;
}

function ptPermissions(list) {
  const box = h('div', { class: 'pt-compactions pt-permissions' },
    h('div', { class: 'section-title' }, h('span', { text: tp('pt.perm_title') }),
      h('span', { class: 'sub', text: tn('pt.n_sessions', list.length) })));
  for (const p of list) {
    if (isRequest(p)) {
      box.appendChild(ptRequestPermission(p));
      continue;
    }
    const stat = h('div', { class: 'pt-qstat' });
    const seen = async (ev) => {
      const b = ev.currentTarget;
      b.disabled = true;
      try {
        await api('POST', `/api/v3/ui/actions/${p.id}/close`, { state: 'cancelled' });
      } catch (e) {
        b.disabled = false;
        if (e.status !== 401) clear(stat).appendChild(errorBox(e));
      }
    };
    const request = p.description || p.tool;
    box.appendChild(h('div', { class: 'card pt-compact pt-permission', dataset: { aid: String(p.id) } },
      h('div', { class: 'pt-compact-head' },
        h('span', { class: 'pt-compact-name', text: doSessionName(p), title: sessionAddress(p) }),
        forYouSpaceBadge(p)),
      h('p', { class: 'pt-compact-line', text: p.tool && p.description
        ? tp('perm.waits_tool', { outil: p.tool }) : tp('perm.waits_plain') }),
      request ? h('pre', { class: 'pt-permission-cmd', text: request }) : null,
      h('p', { class: 'pt-compact-line', text: p.instruction || '' }),
      h('div', { class: 'pt-qmeta', text: tp('perm.waiting_since', { ago: ago(p.since) }) }),
      h('div', { class: 'pt-compact-actions' },
        h('button', { class: 'link', type: 'button', text: tp('pt.seen'), onclick: seen })),
      stat));
  }
  return box;
}

// -- tool disconnected on a machine
// ----------------------------------------------------------
//
// The connector says at each heartbeat the connection state of its tools; a cut-off makes a
// card, a single one, which leaves by itself when it is back.
//
// "Reconnect" when the connector can do it (`reconnectable`): the machine runs the tool's
// login, the card shows the link to open, then the field of the code to paste (Claude);
// otherwise the card says what to type on the machine. The code lives only in this field and
// in the body of the request sending it: never kept elsewhere, erased on sending.

const ptReco = new Map(); // card → { d, flux, code, minuteur, enVol, erreur }

function stateReco(d) {
  let s = ptReco.get(d.id);
  if (!s) {
    s = { d, flux: d.reconnect || null, code: '', minuteur: null, enVol: false, erreur: null };
    ptReco.set(d.id, s);
  }
  s.d = d;
  if (d.reconnect && (!s.flux || s.flux.id === d.reconnect.id)) s.flux = d.reconnect;
  return s;
}

function paintReco(s) {
  const z = document.querySelector(`.pt-deconnexion[data-aid="${s.d.id}"] .pt-reco`);
  if (!z) return;
  const key = reconnectPaintKey(s.flux, s.enVol, s.erreur);
  if (z.dataset.paint === key) return;
  z.dataset.paint = key;
  clear(z).appendChild(contentReco(s));
}

function followReco(s) {
  const e = reconnectState(s.flux, s.d.machine);
  if (!e.suivre) {
    clearInterval(s.minuteur);
    s.minuteur = null;
    return;
  }
  if (s.minuteur) return;
  s.minuteur = setInterval(async () => {
    if (!document.querySelector(`.pt-deconnexion[data-aid="${s.d.id}"]`)) {
      // The card is gone (connection back, other page): stop.
      clearInterval(s.minuteur);
      s.minuteur = null;
      return;
    }
    try {
      s.flux = await api('GET', `/api/v3/ui/reconnects/${encodeURIComponent(s.flux.id)}`);
      s.erreur = null;
    } catch (err) {
      if (err.status === 404) s.flux = null;
      else s.erreur = err;
    }
    followReco(s);
    paintReco(s);
  }, 2000);
}

async function actionReco(s, run) {
  if (s.enVol) return;
  s.enVol = true;
  s.erreur = null;
  paintReco(s);
  try {
    s.flux = await run();
  } catch (err) {
    s.erreur = err;
  }
  s.enVol = false;
  followReco(s);
  paintReco(s);
}

function contentReco(s) {
  const e = reconnectState(s.flux, s.d.machine);
  const z = h('div', { class: 'pt-reco-corps' });
  if (e.vue === 'bouton') {
    if (e.ligne) z.appendChild(h('p', { class: 'pt-compact-line' + (e.erreur ? ' pt-reco-echec' : ''),
      text: e.ligne }));
    z.appendChild(h('div', { class: 'pt-compact-actions' },
      h('button', { class: 'btn primary', type: 'button', text: e.bouton, disabled: s.enVol,
        onclick: () => actionReco(s, () => api('POST', '/api/v3/ui/reconnects', { card: s.d.id })) })));
  } else if (e.vue === 'lien') {
    z.appendChild(h('p', { class: 'pt-compact-line' },
      e.code ? '1. ' : '', tp('pt.reco_open_intro'),
      h('a', { href: s.flux.url, target: '_blank', rel: 'noopener noreferrer', class: 'pt-reco-link',
        text: tp('pt.reco_open_link') })));
    if (s.flux.user_code) {
      z.appendChild(h('p', { class: 'pt-compact-line' }, tp('pt.reco_type_code'),
        h('code', { text: s.flux.user_code })));
    }
    if (e.code) {
      const field = h('input', { type: 'text', class: 'pt-reco-code', autocomplete: 'off',
        spellcheck: 'false', autocapitalize: 'off', 'aria-label': tp('pt.reco_code_aria'),
        placeholder: tp('pt.reco_code_ph'), maxlength: '600' });
      field.value = s.code;
      const send = () => {
        const code = field.value;
        s.code = '';
        field.value = '';
        if (!code.trim()) return;
        actionReco(s, () => api('POST', `/api/v3/ui/reconnects/${encodeURIComponent(s.flux.id)}/code`,
          { code }));
      };
      field.addEventListener('input', () => { s.code = field.value; });
      field.addEventListener('keydown', (ev) => { if (ev.key === 'Enter') send(); });
      z.appendChild(h('div', { class: 'pt-compact-actions pt-reco-saisie' },
        h('span', { text: tp('pt.reco_step2') }), field,
        h('button', { class: 'btn primary', type: 'button', text: s.enVol ? tp('pt.reco_sending') : tp('pt.reco_submit'), disabled: s.enVol,
          onclick: send })));
    } else if (e.ligne) {
      z.appendChild(h('p', { class: 'pt-compact-line', text: e.ligne }));
    }
  } else {
    z.appendChild(h('p', { class: 'pt-compact-line' + (e.vue === 'fait' ? ' pt-reco-ok' : ''),
      text: e.ligne }));
  }
  if (e.annuler) {
    z.appendChild(h('div', { class: 'pt-compact-actions' },
      h('button', { class: 'link', type: 'button', text: tp('common.cancel'), disabled: s.enVol,
        onclick: () => actionReco(s, () => api('POST',
          `/api/v3/ui/reconnects/${encodeURIComponent(s.flux.id)}/cancel`, {})) })));
  }
  if (s.flux && s.flux.expires_on && e.vue === 'lien') {
    z.appendChild(h('div', { class: 'pt-qmeta', text: tp('pt.reco_link_until', { heure: fmtHM.format(new Date(s.flux.expires_on)) }) }));
  }
  if (s.erreur && s.erreur.status !== 401) z.appendChild(errorBox(s.erreur));
  return z;
}

function ptDisconnections(list) {
  const box = h('div', { class: 'pt-compactions pt-deconnexions' },
    h('div', { class: 'section-title' }, h('span', { text: tp('pt.deco_title') }),
      h('span', { class: 'sub', text: tn('pt.n_machines', list.length) })));
  for (const d of list) {
    const s = d.reconnectable ? stateReco(d) : null;
    box.appendChild(h('div', { class: 'card pt-compact pt-deconnexion', dataset: { aid: String(d.id) } },
      h('div', { class: 'pt-compact-head' },
        h('span', { class: 'pt-compact-name', text: tp('pt.tool_on_machine', { outil: d.tool_name, machine: d.machine }) })),
      h('p', { class: 'pt-compact-line', text: tp('pt.deco_one', { outil: d.tool_name, machine: d.machine }) }),
      s ? h('div', { class: 'pt-reco', dataset: { paint: reconnectPaintKey(s.flux, s.enVol, s.erreur) } },
        contentReco(s))
        : h('p', { class: 'pt-compact-line', text: d.instruction || '' }),
      h('div', { class: 'pt-qmeta', text: [d.since ? tp('pt.disconnected_ago', { ago: ago(d.since) }) : '', d.reason || '']
        .filter(Boolean).join(' · ') })));
    if (s) followReco(s);
  }
  return box;
}

// -- abandoned handoffs
// ----------------------------------------------------------------------
//
// Handing off a session did not succeed (no handoff in time, successor that did not start or
// did not declare itself): the old one stays in place. "Seen" removes the card.

/**
 * A review deck with blocks awaiting their decision. The decision is made block by block in
 * the document: the card leads there.
 */
function ptAssemblages(list) {
  const box = h('div', { class: 'pt-compactions pt-assemblages' },
    h('div', { class: 'section-title' }, h('span', { text: t('pt.decks_title') }),
      h('span', { class: 'sub', text: t(list.length > 1 ? 'pt.deck_many' : 'pt.deck_one', { n: list.length }) })));
  for (const d of list) {
    const open = h('button', { class: 'btn primary', type: 'button', text: t('pt.deck_btn'),
      onclick: () => navigate(`/threads/${d.thread_id}/doc/t${d.id}`) });
    const remainder = t(d.to_review === 1 ? 'pt.deck_blocks_one' : 'pt.deck_blocks_many', { n: d.to_review });
    box.appendChild(h('div', { class: 'card pt-compact', dataset: { doc: String(d.id) } },
      h('div', { class: 'pt-compact-head' },
        h('span', { class: 'pt-qmeta', text: [t('pt.deck_label'), d.author ? t('pt.deck_by', { auteur: d.author }) : null]
          .filter(Boolean).join(' · ') }),
        forYouCorner(d, d.activity_at ? h('span', { class: 'pt-qmeta', text: ago(d.activity_at) }) : null)),
      h('p', { class: 'pt-compact-line' }, h('b', { text: d.title || `Deck #${d.id}` })),
      d.excerpt ? h('p', { class: 'pt-compact-line', text: d.excerpt }) : null,
      h('div', { class: 'pt-qmeta', text: [d.blocks ? `${remainder} / ${d.blocks}` : remainder,
        d.thread_subject || `#${d.thread_id}`]
        .filter(Boolean).join(' · ') }),
      h('div', { class: 'pt-compact-actions' }, open)));
  }
  return box;
}

function ptProjectAlerts(list) {
  const box = h('div', { class: 'pt-compactions pt-project-alerts' },
    h('div', { class: 'section-title' },
      h('span', { text: t('pt.project_alerts_title') }),
      h('span', { class: 'sub', text: t(list.length > 1 ? 'pt.project_alert_many' : 'pt.project_alert_one', { n: list.length }) })));
  for (const a of list) {
    const stat = h('div', { class: 'pt-qstat' });
    const buttons = [];
    const resolve = async (action, btn) => {
      for (const b of buttons) b.disabled = true;
      try {
        await api('POST', `/api/v3/ui/projects/alerts/${a.id}/resolve`, { action });
        refreshForYou('geste');
      } catch (e) {
        for (const b of buttons) b.disabled = false;
        if (e.status !== 401) clear(stat).appendChild(errorBox(e));
      }
    };
    const isDispute = a.kind === 'dispute_unanswered';
    const keepBtn = h('button', {
      class: 'btn primary',
      type: 'button',
      text: isDispute ? t('pt.project_alert_keep_sheet') : t('pt.project_alert_keep', { v: a.new_version }),
    });
    keepBtn.onclick = () => resolve('keep', keepBtn);
    buttons.push(keepBtn);

    let restoreBtn = null;
    if (!isDispute && a.base_version != null) {
      restoreBtn = h('button', {
        class: 'btn',
        type: 'button',
        text: t('pt.project_alert_restore', { v: a.base_version }),
      });
      restoreBtn.onclick = () => resolve('restore', restoreBtn);
      buttons.push(restoreBtn);
    }

    const openLink = h('button', {
      class: 'btn',
      type: 'button',
      text: t('pt.project_alert_open'),
      onclick: () => navigate(`/projects/${a.repository_id}`),
    });

    const diffList = Array.isArray(a.diff) && a.diff.length > 0
      ? h('ul', { class: 'pt-alert-diff' }, ...a.diff.map((d) => h('li', {},
        h('code', { text: formatPreflightField(d.field, tp) }), ': ',
        h('span', { class: 'pt-diff-before', text: formatDiffValue(d.before, t('pt.project_alert_empty')) }),
        ' → ',
        h('span', { class: 'pt-diff-after', text: formatDiffValue(d.after, t('pt.project_alert_empty')) }),
      )))
      : null;

    box.appendChild(h('div', { class: 'card pt-compact', dataset: { projectAlert: String(a.id) } },
      h('div', { class: 'pt-compact-head' },
        h('span', { class: 'pt-compact-name', text: a.display_name || `#${a.repository_id}` }),
        forYouCorner(a, h('span', { class: 'pt-qmeta', text: a.created_at ? ago(a.created_at) : '' })),
      ),
      h('p', { class: 'pt-compact-line', text: formatProjectAlertSummary(a, tp) }),
      (!isDispute && a.reason) ? h('p', { class: 'pt-qmeta', text: a.reason }) : null,
      diffList,
      h('div', { class: 'pt-compact-actions' }, keepBtn, restoreBtn, openLink),
      stat));
  }
  return box;
}

function ptHandoff(list) {
  const box = h('div', { class: 'pt-compactions' },
    h('div', { class: 'section-title' }, h('span', { text: handoffTitle(list) }),
      h('span', { class: 'sub', text: tn('pt.n_sessions', list.length) })));
  for (const r of list) {
    const stat = h('div', { class: 'pt-qstat' });
    const seen = h('button', { class: 'btn', type: 'button', text: tp('pt.seen') });
    seen.onclick = async () => {
      seen.disabled = true;
      try {
        await api('POST', `/api/v3/ui/handoffs/${r.id}/seen`, {});
        refreshForYou('geste');
      } catch (e) {
        seen.disabled = false;
        if (e.status !== 401) clear(stat).appendChild(errorBox(e));
      }
    };
    const badge = forYouSpaceBadge(r);
    box.appendChild(h('div', { class: 'card pt-compact', dataset: { relais: String(r.id) } },
      badge ? h('div', { class: 'pt-compact-head' },
        h('span', { class: 'pt-compact-name', text: abandonLine(r) }), badge)
        : h('p', { class: 'pt-compact-line', text: abandonLine(r) }),
      h('div', { class: 'pt-qmeta', text: tp('pt.requested_by', { qui: humanAgent(r.requester || ''), ago: ago(handoffDate(r)) }) }),
      h('div', { class: 'pt-compact-actions' }, seen,
        h('a', { class: 'link', href: '/sessions', text: tp('pt.see_sessions') })),
      stat));
  }
  return box;
}

// -- access
// ----------------------------------------------------------------------------------
//
// A successful sign-in from an address never seen for the user: they recognize it ("It's
// me", it leaves "For You", the log keeps it), otherwise they change their code. A code from
// before the 8-character rule: the steps to set a new one.

/** A passkey added or removed: time, where from, browser. */
function factorText(a) {
  return [a.text, a.at ? ago(a.at) : '', a.origin === 'public' ? tp('pt.enrol_from_ip', { ip: a.ip }) : tp('pt.from_lan')]
    .filter(Boolean).join(' · ');
}

function ptFactors(list) {
  const box = h('div', { class: 'pt-compactions' },
    h('div', { class: 'section-title' },
      h('span', { text: tp('pt.factors_title') }),
      h('span', { class: 'sub', text: tn('pt.n_changes', list.length) })));
  for (const a of list) {
    const stat = h('div', { class: 'pt-qstat' });
    const seen = h('button', { class: 'btn', type: 'button', text: tp('pt.thats_me') });
    seen.onclick = async () => {
      seen.disabled = true;
      try {
        await api('POST', `/api/v3/ui/auth-factors/alerts/${a.id}/seen`, {});
        refreshForYou('geste');
      } catch (e) {
        seen.disabled = false;
        if (e.status !== 401) clear(stat).appendChild(errorBox(e));
      }
    };
    box.appendChild(h('div', { class: 'card pt-compact', dataset: { fid: String(a.id) } },
      h('p', { class: 'pt-compact-line', text: factorText(a) }),
      h('div', { class: 'pt-qmeta', text: tp('pt.factor_reminder') }),
      h('div', { class: 'pt-compact-actions' }, seen,
        h('a', { class: 'link', href: '/logins', text: tp('pt.my_factors') })),
      stat));
  }
  return box;
}

function ptLogins(list) {
  const box = h('div', { class: 'pt-compactions' },
    h('div', { class: 'section-title' },
      h('span', { text: tp('pt.new_login') }),
      h('span', { class: 'sub', text: tn('pt.n_logins', list.length) })));
  for (const l of list) {
    const stat = h('div', { class: 'pt-qstat' });
    const seen = h('button', { class: 'btn', type: 'button', text: tp('pt.thats_me') });
    seen.onclick = async () => {
      seen.disabled = true;
      try {
        await api('POST', `/api/v3/ui/logins/${l.id}/seen`, {});
        refreshForYou('geste');
      } catch (e) {
        seen.disabled = false;
        if (e.status !== 401) clear(stat).appendChild(errorBox(e));
      }
    };
    box.appendChild(h('div', { class: 'card pt-compact', dataset: { cid: String(l.id) } },
      h('p', { class: 'pt-compact-line', text: alertText(l) }),
      h('div', { class: 'pt-qmeta', text: [l.display_name || l.login, l.at ? ago(l.at) : ''].filter(Boolean).join(' · ') }),
      h('div', { class: 'pt-qmeta', text: tp('pt.new_login_server_tip') }),
      h('div', { class: 'pt-compact-actions' }, seen,
        h('a', { class: 'link', href: '/logins', text: tp('pt.see_log') })),
      stat));
  }
  return box;
}

/**
 * A pending enrollment request (announced machine, type, real IP, code, age); the decision
 * is taken on the approval screen, where the reminder is repeated.
 */
function ptEnrollments(list) {
  const box = h('div', { class: 'pt-compactions' },
    h('div', { class: 'section-title' },
      h('span', { text: list.length > 1 ? tp('pt.enroll_many') : tp('pt.enroll_one') }),
      h('span', { class: 'sub', text: tn('pt.rest_requests', list.length) })));
  for (const e of list) {
    box.appendChild(h('div', { class: 'card pt-compact', dataset: { enr: e.user_code } },
      h('p', { class: 'pt-compact-line', text: enrollmentText(e, now()) }),
      h('div', { class: 'pt-qmeta', text: enrollmentReminder() }),
      h('div', { class: 'pt-compact-actions' },
        h('a', { class: 'btn', href: '/enrollments', text: tp('pt.open_approval') }))));
  }
  return box;
}

function ptCodeShort(command) {
  return h('div', { class: 'pt-compactions' },
    h('div', { class: 'card pt-compact' },
      h('div', { class: 'pt-compact-head' },
        h('span', { class: 'pt-compact-name', text: tp('pt.short_code') })),
      h('p', { class: 'pt-compact-line', text: tp('pt.short_code_detail') }),
      command ? h('code', { class: 'pt-qmeta mono pt-command', text: command }) : null));
}

// -- entry requests
// ----------------------------------------------------------------------------
//
// An agent session that sees a thread in its directory (without its content) asks to enter;
// the request goes to its creator. Human creator: it arrives here. "Invite" brings it in,
// with the history; "Ignore" removes it right away; doing nothing lets it expire (the server
// removes it).

function showForYouToast(text) {
  for (const x of document.querySelectorAll('.copy-notice')) x.remove();
  const el = h('div', { class: 'copy-notice', role: 'status', text });
  document.body.appendChild(el);
  setTimeout(() => el.remove(), 2600);
}

/**
 * 1-click Approve / Ignore cards for unapproved repositories on owned machines.
 */
function ptUnapprovedRepositories(list) {
  const firstView = unapprovedRepositoryView(list[0]);
  const wrap = h('section', { class: 'pt-pinv-list pt-repo-list', 'aria-label': firstView.eyebrow });
  for (const repo of list) {
    const v = unapprovedRepositoryView(repo);
    const stat = h('div', { class: 'pt-qstat' });
    const card = h('article', { class: 'card pt-pinv-card pt-repo-card', dataset: { repoId: v.id } });
    const btns = [];

    const decide = (state, toastMsg) => async () => {
      for (const b of btns) b.disabled = true;
      clear(stat);
      try {
        await api('POST', '/api/v3/ui/machines/choices', {
          machine_id: v.machineId,
          kind: 'repository',
          key: v.key,
          state,
        });
        card.remove();
        if (ptData && Array.isArray(ptData.unapproved_repositories)) {
          ptData.unapproved_repositories = ptData.unapproved_repositories.filter(
            (x) => `${x.machine || ''}:${x.key || x.path || ''}` !== v.id,
          );
          if (ptData.badge != null && ptData.badge > 0) ptData.badge -= 1;
          updateForYouBadge(forYouBadgeCount(ptData, ptRemaining()));
        }
        if (!wrap.querySelector('.pt-repo-card')) wrap.remove();
        showForYouToast(toastMsg);
        refreshForYou('geste');
      } catch (e) {
        for (const b of btns) b.disabled = false;
        if (e.status !== 401) clear(stat).appendChild(errorBox(e));
      }
    };

    const approveBtn = h('button', {
      class: 'btn primary pt-pinv-btn',
      type: 'button',
      text: v.approveLabel,
      onclick: decide('confirmed', v.approvedToast),
    });
    const ignoreBtn = h('button', {
      class: 'btn pt-pinv-btn',
      type: 'button',
      text: v.ignoreLabel,
      onclick: decide('excluded', v.ignoredToast),
    });
    btns.push(approveBtn, ignoreBtn);

    const metaStrip = h('div', { class: 'pt-pinv-ctx' },
      h('code', { class: 'pt-pinv-chip mono', text: v.path }),
      ...v.tools.map((tool) => h('span', { class: 'pt-pinv-team-pill', text: tool })));

    card.append(
      h('div', { class: 'pt-pinv-head' },
        h('span', { class: 'pt-pinv-eyebrow', text: v.eyebrow }),
        forYouCorner(repo, h('span', { class: 'pt-pinv-age', text: v.requestedAt ? ago(v.requestedAt) : '' }))),
      h('h2', { class: 'pt-pinv-title', text: v.title }),
      metaStrip,
      h('div', { class: 'pt-compact-actions' }, approveBtn, ignoreBtn),
      stat);
    wrap.appendChild(card);
  }
  return wrap;
}

/**
 * 1-click owner approval cards for private agents requested inside a team thread.
 */
function ptPendingInvites(list) {
  const wrap = h('section', { class: 'pt-pinv-list', 'aria-label': tp('pt.pending_invite_eyebrow') });
  for (const inv of list) {
    const v = pendingInviteView(inv);
    const stat = h('div', { class: 'pt-qstat' });
    const btns = [];
    const card = h('article', { class: 'card pt-pinv-card', dataset: { invId: String(inv.id) } });

    const decide = (action, body, toastKey) => async () => {
      for (const b of btns) b.disabled = true;
      clear(stat);
      try {
        await api('POST', `/api/v3/ui/pending-invites/${inv.id}/decide`, body);
        card.remove();
        if (ptData && Array.isArray(ptData.pending_agent_invites)) {
          ptData.pending_agent_invites = ptData.pending_agent_invites.filter((x) => x.id !== inv.id);
          if (ptData.badge != null && ptData.badge > 0) ptData.badge -= 1;
          updateForYouBadge(forYouBadgeCount(ptData, ptRemaining()));
        }
        if (!wrap.querySelector('.pt-pinv-card')) wrap.remove();
        showForYouToast(tp(toastKey, { agent: v.agentName }));
        refreshForYou('geste');
      } catch (e) {
        for (const b of btns) b.disabled = false;
        if (e.status !== 401) clear(stat).appendChild(errorBox(e));
      }
    };

    const btnThread = h('button', {
      class: 'btn primary pt-pinv-btn',
      type: 'button',
      text: tp('pt.pending_invite_thread_btn'),
      onclick: decide('thread_only', { action: 'thread_only' }, 'pt.pending_invite_toast_thread'),
    });
    const btnLend = h('button', {
      class: 'btn pt-pinv-btn',
      type: 'button',
      text: tp('pt.pending_invite_lend_btn'),
      onclick: decide('lend_team', { action: 'lend_team', direction: 'both' }, 'pt.pending_invite_toast_lend'),
    });
    const btnRefuse = h('button', {
      class: 'btn danger pt-pinv-btn',
      type: 'button',
      text: tp('pt.pending_invite_refuse_btn'),
      onclick: decide('refuse', { action: 'refuse' }, 'pt.pending_invite_toast_refuse'),
    });
    btns.push(btnThread, btnLend, btnRefuse);

    const optThread = h('div', { class: 'pt-pinv-opt recommended' },
      h('div', { class: 'pt-pinv-opt-kicker', text: tp('pt.pending_invite_rec_kicker') }),
      h('div', { class: 'pt-pinv-opt-title', text: tp('pt.pending_invite_thread_title') }),
      h('p', { class: 'pt-pinv-opt-desc', text: tp('pt.pending_invite_thread_desc', { agent: v.agentName }) }),
      btnThread);
    const optLend = h('div', { class: 'pt-pinv-opt' },
      h('div', { class: 'pt-pinv-opt-kicker', text: tp('pt.pending_invite_lend_kicker') }),
      h('div', { class: 'pt-pinv-opt-title', text: tp('pt.pending_invite_lend_title') }),
      h('p', { class: 'pt-pinv-opt-desc', text: tp('pt.pending_invite_lend_desc', { agent: v.agentName }) }),
      btnLend);
    const optRefuse = h('div', { class: 'pt-pinv-opt refuse' },
      h('div', { class: 'pt-pinv-opt-kicker', text: tp('pt.pending_invite_refuse_kicker') }),
      h('div', { class: 'pt-pinv-opt-title', text: tp('pt.pending_invite_refuse_title') }),
      h('p', { class: 'pt-pinv-opt-desc', text: tp('pt.pending_invite_refuse_desc', { requester: v.requester }) }),
      btnRefuse);

    const ctxStrip = h('div', { class: 'pt-pinv-ctx' },
      h('span', { class: 'pt-pinv-chip' },
        h('span', { class: 'pt-pinv-av', 'aria-hidden': 'true', text: initials(v.agentName) }),
        h('strong', { text: v.agentName }),
        v.agentMeta ? h('span', { class: 'pt-pinv-chip-meta', text: ` · ${v.agentMeta}` }) : null),
      h('span', { class: 'pt-pinv-arrow', 'aria-hidden': 'true', text: '→' }),
      h('a', { class: 'pt-pinv-chip pt-pinv-thread-link', href: `/threads/${v.threadId}` },
        h('strong', { text: v.threadSubject || `#${v.threadId}` })),
      v.teamMeta ? h('span', { class: 'pt-pinv-team-pill', text: v.teamMeta }) : null);

    appendAll(card, [
      h('div', { class: 'pt-pinv-head' },
        h('span', { class: 'pt-pinv-eyebrow', text: tp('pt.pending_invite_eyebrow') }),
        forYouCorner(inv, h('span', { class: 'pt-pinv-age', text: inv.created_at ? ago(inv.created_at) : '' }))),
      h('h2', { class: 'pt-pinv-title', text: v.title }),
      v.reason ? h('p', { class: 'pt-pinv-reason', text: tp('pt.pending_invite_reason', { reason: v.reason, requester: v.requester }) }) : null,
      ctxStrip,
      h('div', { class: 'pt-pinv-grid' }, optThread, optLend, optRefuse),
      h('div', { class: 'pt-pinv-hints' },
        h('span', { text: tp('pt.pending_invite_hint_ext') }),
        h('span', { text: tp('pt.pending_invite_hint_bill') }),
        h('span', { text: tp('pt.pending_invite_hint_revoke') })),
      stat]);
    wrap.appendChild(card);
  }
  return wrap;
}

/**
 * Approval cards for guest gateways proposed by an agent. Approving creates the real
 * gateway and shows the link and the code once, with a copy button; refusing tells the thread.
 */
function ptGatewayProposals(list) {
  const wrap = h('section', { class: 'pt-pinv-list pt-gwp-list', 'aria-label': tp('pt.gw_prop_eyebrow') });
  for (const p of list) {
    const v = gatewayProposalView(p);
    const stat = h('div', { class: 'pt-qstat' });
    const card = h('article', { class: 'card pt-pinv-card pt-gwp-card', dataset: { gwpId: String(p.id) } });
    const btns = [];
    const done = () => {
      if (ptData && Array.isArray(ptData.gateway_proposals)) {
        ptData.gateway_proposals = ptData.gateway_proposals.filter((x) => x.id !== p.id);
        if (ptData.badge != null && ptData.badge > 0) ptData.badge -= 1;
        updateForYouBadge(forYouBadgeCount(ptData, ptRemaining()));
      }
    };
    const call = (path, body) => api('POST', `/api/v3/ui/gateway-proposals/${p.id}/${path}`, body);

    const approve = h('button', { class: 'btn primary pt-pinv-btn', type: 'button', text: tp('pt.gw_prop_approve') });
    const refuse = h('button', { class: 'btn danger pt-pinv-btn', type: 'button', text: tp('pt.gw_prop_refuse') });
    btns.push(approve, refuse);
    const lock = (on) => { for (const b of btns) b.disabled = on; };

    approve.onclick = async () => {
      lock(true);
      clear(stat);
      try {
        const res = await call('approve', {});
        done();
        const gw = (res && res.gateway) || {};
        const text = gw.to_send || [gw.link, gw.code ? `Code: ${gw.code}` : ''].filter(Boolean).join('\n');
        let result;
        if ((v.action === 'extend' || v.action === 'revoke') && !text) {
          result = h('div', { class: 'pt-gwp-result' },
            h('div', { class: 'pt-pinv-opt-title', text: v.approvedTitle }),
            h('p', { class: 'pt-pinv-opt-desc', text: tp(v.action === 'revoke' ? 'pt.gw_prop_revoked_hint' : 'pt.gw_prop_extended_hint') }));
        } else {
          const copy = h('button', { class: 'btn pt-pinv-btn', type: 'button', text: tp('pt.gw_prop_copy') });
          copy.onclick = async () => {
            const ok = await copyText(text);
            copy.textContent = ok ? tp('pt.gw_prop_copied') : tp('pt.gw_prop_copy_denied');
          };
          result = h('div', { class: 'pt-gwp-result' },
            h('div', { class: 'pt-pinv-opt-title', text: v.approvedTitle }),
            h('p', { class: 'pt-pinv-opt-desc', text: tp('pt.gw_prop_share_hint') }),
            gw.link ? h('div', { class: 'pt-gwp-field' }, h('span', { class: 'pt-gwp-label', text: tp('pt.gw_prop_link') }), h('code', { text: gw.link })) : null,
            gw.code ? h('div', { class: 'pt-gwp-field' }, h('span', { class: 'pt-gwp-label', text: tp('pt.gw_prop_code') }), h('code', { text: gw.code })) : null,
            copy);
        }
        clear(card).appendChild(result);
        showForYouToast(tp('pt.gw_prop_toast_approved', { name: v.name }));
      } catch (e) {
        lock(false);
        if (e.status !== 401) clear(stat).appendChild(errorBox(e));
      }
    };
    refuse.onclick = async () => {
      lock(true);
      clear(stat);
      try {
        await call('reject', {});
        done();
        card.remove();
        if (!wrap.querySelector('.pt-gwp-card')) wrap.remove();
        showForYouToast(tp('pt.gw_prop_toast_refused', { name: v.name }));
        refreshForYou('geste');
      } catch (e) {
        lock(false);
        if (e.status !== 401) clear(stat).appendChild(errorBox(e));
      }
    };

    card.append(
      h('div', { class: 'pt-pinv-head' },
        h('span', { class: 'pt-pinv-eyebrow', text: v.eyebrow }),
        forYouCorner(p, h('span', { class: 'pt-pinv-age', text: p.created_at ? ago(p.created_at) : '' }))),
      h('h2', { class: 'pt-pinv-title', text: v.title }),
      h('div', { class: 'pt-pinv-ctx' },
        h('span', { class: 'pt-pinv-chip', text: tp('pt.gw_prop_thread', { subject: v.threadSubject }) }),
        v.action !== 'revoke' ? h('span', { class: 'pt-pinv-chip', text: tp('pt.gw_prop_duration', { duration: v.duration }) }) : null,
        v.action !== 'revoke' ? h('span', { class: 'pt-pinv-chip', text: v.permissionsLabel }) : null,
        v.action !== 'revoke' ? h('span', { class: 'pt-pinv-chip', text: v.historyLabel }) : null,
        v.readUpToLabel ? h('span', { class: 'pt-pinv-chip', text: v.readUpToLabel }) : null),
      h('div', { class: 'pt-gwp-actions' }, approve, refuse),
      h('div', { class: 'pt-pinv-hints' }, h('span', { text: v.hint })),
      stat);
    wrap.appendChild(card);
  }
  return wrap;
}

function ptEntries(list) {
  const box = h('div', { class: 'pt-compactions' },
    h('div', { class: 'section-title' },
      h('span', { text: list.length > 1 ? tp('pt.join_many') : tp('pt.join_one') }),
      h('span', { class: 'sub', text: tn('pt.rest_requests', list.length) })));
  // "Invite" (the action of the thread page) or "Ignore" (the request is removed server
  // side, the agent is not warned).
  // The view follows through the action signal.
  const action = (b, stat, call) => async () => {
    b.disabled = true;
    try {
      await call();
    } catch (e) {
      b.disabled = false;
      if (e.status !== 401) clear(stat).appendChild(errorBox(e));
    }
  };
  for (const d of list) {
    const stat = h('div', { class: 'pt-qstat' });
    const name = displayName(d.session_role, d.session_code, d.repository);   // provisional name
    const agent = d.agent || d.who;
    const invite = h('button', { class: 'btn', type: 'button', text: tp('pt.join_invite') });
    invite.onclick = action(invite, stat, () => api('POST',
      `/api/v3/ui/threads/${d.thread_id}/participants`, { participant: d.ref, history: true }));
    const inpReason = h('input', {
      type: 'text',
      maxLength: 80,
      placeholder: tp('pt.join_refuse_ph'),
      style: 'flex:1;min-width:180px',
    });
    const sendRefusal = h('button', { class: 'btn', type: 'button', text: tp('pt.join_send_refuse') });
    sendRefusal.onclick = action(sendRefusal, stat, () => api('POST',
      `/api/v3/ui/join-requests/${d.id}/reject`, { reason: inpReason.value.trim() || null }));
    inpReason.addEventListener('keydown', (ev) => {
      if (ev.key === 'Enter') { ev.preventDefault(); sendRefusal.click(); }
    });
    const refusalZone = h('div', {
      class: 'pt-compact-actions',
      hidden: true,
      style: 'margin-top:8px',
    }, inpReason, sendRefusal);
    const refuse = h('button', { class: 'link', type: 'button', text: tp('pt.join_refuse_btn') });
    refuse.onclick = () => {
      refusalZone.hidden = !refusalZone.hidden;
      if (!refusalZone.hidden) inpReason.focus();
    };
    const dismiss = h('button', { class: 'link', type: 'button', text: tp('pt.join_ignore') });
    dismiss.onclick = action(dismiss, stat, () => api('POST',
      `/api/v3/ui/join-requests/${d.id}/dismiss`, {}));
    box.appendChild(h('div', { class: 'card pt-compact', dataset: { eid: String(d.id) } },
      authorHeader(name || agent, requestAuthor(d), d.ref || ''),
      h('div', { class: 'pt-compact-head' },
        h('span', { class: 'pt-compact-name',
          text: tp('pt.wants_join', { nom: name, agent, id: d.thread_id, sujet: d.thread_subject || '' }) }),
        forYouSpaceBadge(d)),
      authorSmall(requestAuthor(d)),
      h('p', { class: 'pt-compact-line', text: tp('pt.their_reason', { motif: d.reason }) }),
      h('div', { class: 'pt-qmeta', text: tp('time.ago', { span: span(ageMinute(d.requested_on, now()) * 60) }) }),
      h('div', { class: 'pt-qmeta', text: tp('pt.join_help') }),
      h('div', { class: 'pt-compact-actions' }, invite, refuse, dismiss,
        h('a', { class: 'link', href: `/threads/${d.thread_id}`, text: tp('pt.see_thread') })),
      refusalZone,
      stat));
  }
  return box;
}

/**
 * Decision: one line per session beyond the threshold, with the link to Sessions, where the
 * Context column lives. "Ask to compact" has left the interface (handoff replaces it, "Hand
 * off…" in the session's ⋯ menu).
 */
function ptAlertsContext(list) {
  const box = h('div', { class: 'pt-alerts', role: 'status' });
  for (const x of list) {
    box.appendChild(h('div', { class: 'pt-alert-ctx', dataset: { sid: String(x.session_id) } },
      h('span', { class: 'pt-alert-txt' },
        h('b', { text: measuredSessionName(x), title: sessionAddress(x) }),
        tp('pt.ctx_over_inline', { seuil: ALERT_THRESHOLD })),
      gauge(x.metrics),
      h('a', { class: 'link', href: '/sessions', text: tp('pt.sessions_link') })));
  }
  return box;
}

/**
 * Sends the answer of ONE question (one button per question). Returns 'ok', 'vide' (nothing
 * checked or written) or 'echec' (the error is shown in the question).
 */
async function ptSend(qEl, fixed = null) {
  const rid = Number(qEl.dataset.rid);
  if (ptDone.has(rid) || ptInFlight.has(rid)) return 'vide';
  // `fixe` = the text of a follow-up button, without the checked boxes.
  const opts = fixed ? [] : $$('.pt-opt input', qEl).map((b, i) => (b.checked ? i : -1)).filter((i) => i >= 0);
  const text = fixed || $('.pt-text', qEl).value.trim();
  if (!opts.length && !text) return 'vide';
  ptInFlight.add(rid);
  qEl.classList.add('envoi');
  const body = { request_id: rid };
  if (opts.length) body.options = opts;
  if (text) body.body = text;
  try {
    await api('POST', '/api/v3/ui/answer', body);
  } catch (e) {
    ptInFlight.delete(rid);
    qEl.classList.remove('envoi');
    if (e.status !== 401) clear($('.pt-qstat', qEl)).appendChild(errorBox(e));
    return 'echec';
  }
  ptInFlight.delete(rid);
  const card = qEl.closest('.pt-card');
  if (card) card.classList.add('sent');
  // Direct answer in the thread (`.pt-q-fil`): immediately remove `.attend` from this card
  // and freeze scrolling if at least one unanswered question remains lower (or if the user
  // was reading higher up), so that neither `ResizeObserver` nor the answer message in
  // `followThread` scroll all the way down.
  const cardMsg = qEl.closest('.msg');
  const stream = qEl.closest('.thread-stream');
  if (cardMsg) cardMsg.classList.remove('attend');
  if (stream && cardMsg) {
    const repTop = cardMsg.getBoundingClientRect().top;
    const topsOthers = $$('.msg.attend', stream).map((el) => el.getBoundingClientRect().top);
    stream.__colle = stickAfterThreadResponse({
      etaitColle: stream.__colle !== false,
      questionPlusBas: pendingQuestionBelow(repTop, topsOthers),
    });
    if (!stream.__colle) stream.__reponseQuestion = Date.now();
  }
  ptWithdrawnHere(rid);
  ptEraseDraft(rid);
  qEl.replaceWith(h('div', { class: 'pt-gone', text: tp('pt.reply_sent') }));
  updateForYouBadge(ptRemaining());
  return 'ok';
}

/**
 * A question: the question highlighted, who asks it and since when, the options as large
 * buttons (multiple choice, the recommended one put forward), free text, "Send" for it
 * alone. Draft restored, saved while typing, erased on success. `reglages` (the "For You"
 * card): `placeholder` and `rows` of the free text.
 */
export function ptQuestion(q, settings = {}) {
  const rid = q.request_id;
  const draft = ptReadDraft(rid) || { o: [], t: '' };
  const qstat = h('div', { class: 'pt-qstat', role: 'alert' });
  const body = h('div', { class: 'pt-qopts' });

  if (q.options && q.options.length) {
    const valides = (draft.o || []).filter((i) => i >= 0 && i < q.options.length);
    q.options.forEach((label, i) => {
      const input = h('input', { type: 'checkbox' });
      input.checked = valides.includes(i);
      input.addEventListener('change', () => ptSave(rid, block));
      body.appendChild(h('label', { class: 'pt-opt' + (q.recommended === i ? ' reco' : ''),
        title: q.recommended === i ? tp('pt.agent_reco_tip') : null },
        input,
        h('span', { class: 'pt-letter', text: String.fromCharCode(65 + i) }),
        h('span', { class: 'pt-opt-t' }, refNodes(label, true)),
        q.recommended === i ? h('span', { class: 'pt-reco', text: t('pt.recommended') }) : null));
    });
  }

  // No more maxlength (it cut a paste without warning, and bounded at 8,000 a text the
  // server refused at 4,000): the same warning as the composer follows typing, at the same
  // cap as the server (MSG_MAX, 32,000).
  const text = h('textarea', { class: 'pt-text', rows: settings.rows || (q.options && q.options.length ? '1' : '3'),
    placeholder: settings.placeholder || (q.options && q.options.length ? t('pt.opt_placeholder')
      : t('pt.free_placeholder')) });
  text.value = draft.t || '';
  text.addEventListener('input', () => ptKey(rid, block));
  text.addEventListener('change', () => ptSave(rid, block));
  const textWarning = lengthWarning(text);

  const send = h('button', { class: 'btn primary', type: 'button', text: t('pt.send') });
  send.addEventListener('click', async () => {
    send.disabled = true;
    const r = await ptSend(block);
    send.disabled = false;
    // Answered from the Threads screen: the thread follows through the action signal, and
    // the answer appears there.
    if (r === 'vide') clear(qstat).appendChild(h('div', { class: 'faint',
      text: tp('pt.pick_or_write') }));
  });

  // Manual closing: one discreet click, no confirmation — a frequent gesture. The optional
  // note, visible under the card, goes along with the close when filled: its author sees
  // it as the withdrawal reason.
  const closeNote = h('input', { type: 'text', class: 'pt-close-note', autocomplete: 'off',
    placeholder: tp('pt.close_note_ph'), 'aria-label': tp('pt.close_note_ph'),
    maxlength: '200' });

  async function close() {
    const comment = closeNote.value.trim();
    const bouton = block.querySelector('.pt-close');
    if (bouton) bouton.disabled = true;
    try {
      await api('POST', `/api/v3/ui/question/${encodeURIComponent(rid)}/close`,
        comment ? { comment } : null);
    } catch (e) {
      if (bouton) bouton.disabled = false;
      if (e.status !== 401) clear(qstat).appendChild(errorBox(e));
      return;
    }
    ptWithdrawnHere(rid);
    ptEraseDraft(rid);
    updateForYouBadge(ptRemaining());
    block.replaceWith(h('div', { class: 'pt-gone', text: tp('pt.closed_q') }));
    // the next refresh confirms (the author is warned server side)
  }

  // `dansLeFil`: the controls alone, placed under the card of the question in the thread:
  // author and text are already there, only once.
  const thread = !!settings.dansLeFil;
  const block = h('div', { class: 'pt-q' + (q.late ? ' late' : '') + (thread ? ' pt-q-thread' : ''), dataset: { rid: String(rid) } },
    // The author as a header, before the question.
    thread ? null : authorHeader(doQuestionAuthor(q), questionCardAuthor(q),
      q.author_handle ? sessionAddress(questionAuthor(q)) : ''),
    // THE QUESTION ITSELF, highlighted (UX feedback).
    !thread && q.content ? h('div', { class: 'pt-qtext' }, renderText(q.content)) : null,
    h('div', { class: 'pt-qhead' },
      h('span', { class: 'pt-qmeta', text: ageQuestion(q) }),
      q.late ? h('span', { class: 'tag pt-late', text: tp('pt.late_tag') }) : null,
      h('span', { class: 'pt-fill' }),
      // Fixed-text follow-ups, the question closes as after "Send".
      RESTARTS.map((r, ri) => h('button', { class: 'chip ghost pt-relance', type: 'button',
        text: ri === 0 ? t('pt.relance_concise') : ri === 1 ? t('pt.relance_context') : r.libelle,
        title: r.texte, onclick: async (ev) => {
          const b = ev.currentTarget;
          b.disabled = true;
          await ptSend(block, r.texte);
          b.disabled = false;
        } })),
      h('button', { class: 'pt-close', type: 'button', text: t('pt.close_q'),
        title: tp('pt.close_q_tip'),
        onclick: close })),
    thread ? null : authorSmall(questionCardAuthor(q)),
    body,
    // Text and send on one line: several questions read at a glance.
    // The length warning follows, hidden while the text is under the cap.
    h('div', { class: 'pt-reply' }, text, send),
    textWarning,
    // The optional closing note, visible: no extra click when it stays empty.
    thread ? null : closeNote,
    qstat);
  return block;
}

/**
 * "ops-control-zcode@workstation" -> "ops-control · ZCode": repository and tool,
 * readable; the full handle stays in a tooltip.
 */
/**
 * Who asks the question, as a full identity: the whole handle (agent@machine), the session
 * that asked it and its role; the short agent name alone did not say which one, when several
 * sessions of one agent run. The session fields come from the server.
 */
/**
 * At the top of a card, the session name highlighted then the repository; the full address
 * in a tooltip.
 */
function authorHeader(name, a, title) {
  const t = cardHead(name, a);
  return h('div', { class: 'pt-qauthor', title: title || '' },
  h('span', { class: 'pt-qauthor-name', text: t.nom }),
  t.depot ? h('span', { class: 'pt-qauthor-repo', text: t.depot }) : null);
}

/** Under the name, the address `agent@machine#code` and the repository in small. */
function authorSmall(a) {
  const t = smallLine(a);
  return t ? h('div', { class: 'pt-qaddr', text: t }) : null;
}

function doQuestionAuthor(q) {
  if (!q.author_handle && !q.author_external) return tp('pt.an_agent');
  return doSessionName(questionAuthor(q));   // a single name, everywhere
}
function questionAuthor(q) {
  return {
    handle: q.author_external ? null : q.author_handle,
    name: q.author_external ? q.author_handle : undefined,
    agent_type: q.author_agent_type,
    session_code: q.author_session_code,
    session_role: q.author_session_role,
    external: !!q.author_external,
    public_name_source: q.author_public_name_source,
    owner_display_name: q.author_owner_display_name,
    ref: q.author_ref,
  };
}

/** The author of a "For You" excerpt, for `sessionName`. */
function excerptAuthor(e) {
  return {
    handle: e.external ? null : e.author,
    name: e.external ? e.author : undefined,
    agent_type: e.author_type,
    session_code: e.auteur_session_code,
    session_role: e.auteur_session_role,
    external: !!e.external,
    public_name_source: e.public_name_source,
    // The repository of the author session ("repository · code" while it has no role);
    // absent from an older server: the code alone.
    repo: e.external ? null : e.author_repo,
  };
}

/**
 * Post a user message in a thread; returns true on success. The error shows in `statut`.
 * `docWatching`: the document the remark looks at. `pour`: the address of the thread session
 * (`handle#code`) or the handle of the agent that the message designates. Both are in the
 * body only when set.
 */
export async function ptPost(threadId, content, status, docWatching, forWhom, aAnswers) {
  // The real limit of a human message (routes/ui.py, UiMessageBody): refused here, with the
  // reason, rather than cut without warning.
  if (content.length > MSG_MAX) {
    if (status) clear(status).appendChild(h('div', { class: 'error-line', role: 'alert',
      text: tp('pt.msg_too_long', { len: formatInteger(content.length), max: formatInteger(MSG_MAX) }) }));
    return false;
  }
  try {
    const body = { thread_id: threadId, content };
    if (docWatching != null) body.viewing_doc = docWatching;
    if (forWhom) body.for = forWhom;
    if (aAnswers) body.reply_to = aAnswers; // reply on an image
    const r = await api('POST', '/api/v3/ui/message', body);
    if (r) rememberRefs(r.refs, [content]);
    // The message just written is not news. The refresh signal leaves 80 ms later: the seen
    // marker is already set.
    const msg = r && r.message;
    const mid = msg && msg.id;
    if (mid) markRead(threadId, mid);
    // Returns the canonical `message` object (truthy for all existing callers `if (await
    // ptPost(...))`, and directly usable by the local-first composer of `thread.js` without
    // waiting for a poll tick!).
    return msg || true;
  } catch (e) {
    // 403: the user is not a participant of the thread, the error shows as is.
    if (e.status !== 401 && status) clear(status).appendChild(errorBox(e));
    return false;
  }
}

export { PROGRESS_CHECK };

// A single subscriber for all cards (they are often replaced): a created, set or deleted
// preset redraws those on screen. Set at the first card, never at load: this module is in an
// import loop with composer.js.
let trackedPresets = false;
function followPresets() {
  if (trackedPresets) return;
  trackedPresets = true;
  presetsBus.abonner((items) => {
    for (const el of document.querySelectorAll('.pt-presets')) el.dessiner(items);
  });
}

/**
 * A thread of "For You": subject, goal, last message, freshness; "Where do things stand?"
 * in one click (wakes participants), "Write" for a free message ("To" also designates the
 * concerned agent); "+" posts a ready preset, and the menu leads to their management. The
 * action row is for a thread the user takes part in only. The whole card opens the thread,
 * except its action and writing zones.
 */
function ptThread(f, narrow) {
  // No action row where the user does not take part in the thread: they join it from the
  // thread itself, as its page offers.
  const takesPart = forYouThreadTakesPart(f);
  const status = h('div', { role: 'status' });
  const ta = h('textarea', { class: 'pt-text', rows: '3',
    placeholder: tp('pt.message_ph') });
  ta.value = threadDraft(f.thread_id);
  ta.addEventListener('input', () => keepThread(f.thread_id, ta.value));
  const send = h('button', { class: 'btn primary', type: 'button', text: t('pt.send') });
  const warning = lengthWarning(ta);
  // "To:": whom the message is addressed to, a session of the thread, loaded at the first
  // click; remembered per thread.
  // In the composer, after "Write", no longer on the card.
  const forWhom = forPicker(f.thread_id);
  const forSel = forWhom.sel;
  const box = h('div', { class: 'pt-write', hidden: true }, ta, warning,
    h('div', { class: 'actions' }, forWhom, send));
  box.hidden = !ta.value; // a draft in progress stays open
  // Each action below keeps its click: it does not open the thread.
  box.addEventListener('click', (ev) => ev.stopPropagation());
  const write = h('button', { class: 'btn small', type: 'button', text: tp('pt.write') });
  write.addEventListener('click', (ev) => {
    ev.stopPropagation();
    box.hidden = !box.hidden;
    if (!box.hidden) ta.focus();
  });
  send.addEventListener('click', async (ev) => {
    ev.stopPropagation();
    const content = ta.value.trim();
    if (!content) { ta.focus(); return; }
    send.disabled = true;
    if (await ptPost(f.thread_id, content, status, null, forSel.value)) {
      clear(status).appendChild(h('div', { class: 'ok-line', text: tp('pt.sent') }));
      ta.value = '';
      keepThread(f.thread_id, '');
      warning.maj();
      box.hidden = true;
    }
    send.disabled = false;
  });
  const whereAt = h('button', { class: 'btn small', type: 'button', text: t('threads.status_prompt'),
    title: t('threads.status_prompt') });
  whereAt.addEventListener('click', async (ev) => {
    ev.stopPropagation();
    whereAt.disabled = true;
    if (await ptPost(f.thread_id, PROGRESS_CHECK, status)) {
      clear(status).appendChild(h('div', { class: 'ok-line', text: tp('pt.asked_in_thread') }));
    }
    whereAt.disabled = false;
  });
  // Presets set on "For You" have their button next to "Where do things stand?"; sending
  // follows the same path as the "+" menu.
  const buttons = h('span', { class: 'pt-presets' });
  buttons.dessiner = (items) => {
    clear(buttons);
    for (const it of placePresets(items, 'for_you')) {
      const b = h('button', { class: 'btn small pt-preset', type: 'button', text: it.libelle,
        title: it.libelle });
      b.addEventListener('click', async (ev) => {
        ev.stopPropagation();
        b.disabled = true;
        if (await ptPost(f.thread_id, it.contenu, status, null, forSel.value)) {
          clear(status).appendChild(h('div', { class: 'ok-line',
            text: tp('pt.preset_sent') }));
        }
        b.disabled = false;
      });
      buttons.appendChild(b);
    }
  };
  followPresets();
  if (takesPart) loadPresets().then(buttons.dessiner, () => { /* "+" says the error */ });
  // "+": the user's presets, common to all threads. The menu only shows titles; the content
  // leaves on click through the same path as "Write" (the "To" applies); "Manage…" replaces
  // the menu with the management panel, folded under the card.
  const more = h('button', { class: 'btn small pt-more', type: 'button', text: '+',
    'aria-label': tp('pt.presets_aria'), 'aria-haspopup': 'menu',
    title: tp('pt.presets_tip') });
  const pmenu = h('div', { class: 'pt-pmenu', role: 'menu', hidden: true,
    'aria-label': tp('pt.presets_aria') });
  pmenu.addEventListener('click', (ev) => ev.stopPropagation());
  async function sendPreset(p) {
    closePmenu();
    more.disabled = true;
    if (await ptPost(f.thread_id, p.content, status, null, forSel.value)) {
      clear(status).appendChild(h('div', { class: 'ok-line',
        text: tp('pt.preset_sent') }));
    }
    more.disabled = false;
  }
  function drawPmenu(items) {
    clear(pmenu);
    if (!items.length) {
      // empty list: the only item leads to creation
      pmenu.appendChild(h('button', { class: 'pt-pitem vide', type: 'button', role: 'menuitem',
        text: tp('pt.no_preset_manage'), onclick: openManagement }));
      return;
    }
    for (const p of items) {
      pmenu.appendChild(h('button', { class: 'pt-pitem', type: 'button', role: 'menuitem',
        text: p.title, title: tp('pt.send_preset_tip'),
        onclick: () => sendPreset(p) }));
    }
    pmenu.appendChild(h('button', { class: 'pt-pitem pt-manage', type: 'button', role: 'menuitem',
      text: tp('pt.manage_presets'), onclick: openManagement }));
  }
  let docClosing = null; // the document closes the open menu (click elsewhere, Escape)
  function closePmenu() {
    pmenu.hidden = true;
    if (docClosing) {
      document.removeEventListener('click', docClosing);
      document.removeEventListener('keydown', docClosing);
      docClosing = null;
    }
  }
  function openPmenu() {
    panelG.hidden = true; // the panel and the menu do not overlap
    clear(pmenu).appendChild(h('div', { class: 'pt-pcharg faint', text: tp('common.loading') }));
    pmenu.hidden = false;
    loadPresets().then(drawPmenu, (e) => {
      if (e.status !== 401) {
        clear(pmenu).appendChild(errorBox(e));
        pmenu.appendChild(h('button', { class: 'pt-pitem pt-manage', type: 'button',
          role: 'menuitem', text: tp('pt.manage_presets'), onclick: openManagement }));
      }
    });
    // set after this click round: otherwise the opening click would close the menu right
    // away
    setTimeout(() => {
      if (pmenu.hidden || docClosing) return;
      docClosing = (ev) => {
        if (ev.key === 'Escape' || (ev.type === 'click' && !pmenu.contains(ev.target))) closePmenu();
      };
      document.addEventListener('click', docClosing);
      document.addEventListener('keydown', docClosing);
    });
  }
  more.addEventListener('click', (ev) => {
    ev.stopPropagation();
    if (pmenu.hidden) openPmenu(); else closePmenu();
  });
  // The management panel (presets-ui.js, shared with the thread).
  const management = presetsPanel();
  const panelG = management.panel;
  function openManagement() { closePmenu(); management.ouvrir(); }
  const latest = (f.excerpts || [])[0];
  const departure = (f.excerpts || []).map(departureOf).find(Boolean) || null;
  // The whole card opens the thread. A text selection does not navigate, copy-paste stays
  // possible: it is measured at click, and at mousedown before it, since a click completing
  // it collapses it before the click event.
  const open = () => { navigate(`/threads/${f.thread_id}`); };
  const wInfo = forYouThreadWorking(f);
  const liveInfo = threadWorkingState(f.thread_id);
  const isWorking = threadHasWorking(null, f.thread_id, wInfo.active);
  const workLabel = (liveInfo ? workingDiamondLabel(liveInfo) : wInfo.label) || tp('act.thread_working');
  const bgInfo = forYouThreadBackgroundJob(f);
  const liveBg = threadBackgroundJobState(f.thread_id);
  const isBgJob = !isWorking && threadHasBackgroundJob(null, f.thread_id, bgInfo.active);
  const bgLabel = (liveBg ? backgroundJobLabel(liveBg) : bgInfo.label) || tp('act.thread_bg_job');
  let bottomAtSel = '';
  const card = h('div', { class: 'card pt-thread' + (narrow ? ' narrow' : '') + (isWorking ? ' is-working' : '') + (isBgJob ? ' is-bg-job' : ''), role: 'link', tabindex: 0,
    dataset: { tid: String(f.thread_id) } },
    h('button', { class: 'pt-fsub', type: 'button', title: tp('pt.open_thread'),
      onclick: (ev) => { ev.stopPropagation(); open(); } },
      h('span', { class: 'dz actif pt-work-dz', role: 'img', hidden: !isWorking,
        'aria-label': workLabel, title: workLabel }),
      h('span', { class: 'pt-bgjob-dots', role: 'img', hidden: !isBgJob,
        'aria-label': bgLabel, title: bgLabel },
        h('i'), h('i'), h('i')),
      h('span', { class: 'pt-fsubj', text: f.subject || tp('pt.thread_num', { id: f.thread_id }) }),
      newPill(f.thread_id, f, true),
      // The pill of the next active wake-up of the thread.
      forYouPill(f.next_wakeup),
      pin(f.thread_id, f),
      forYouCorner(f, h('span', { class: 'pt-fage', text: (f.suivi ? tp('pt.followed_prefix') : '') + ago(f.last_activity_at) }))),
    // A "Waiting" thread says what for and since when.
    waitingLine(f, 'pt-waiting'),
    f.goal ? h('div', { class: 'pt-goal' }, h('span', { class: 'k', text: tp('pt.goal') }), f.goal)
      : h('div', { class: 'pt-goal none', text: tp('pt.no_goal') }),
    // A voluntary departure among the last messages shows on the card (icon, session color,
    // reason).
    departure ? previewDepartureEl(departure, 'pt-depart') : null,
    latest && !departureOf(latest) ? h('div', { class: 'pt-x' },
      h('span', { class: 'pt-xh', title: sessionAddress(excerptAuthor(latest)) }, doSessionName(excerptAuthor(latest)),
        excerptAge(latest)),
      // The excerpt as plain text (no ** nor `, no agents' line).
      h('div', { class: 'pt-xt', text: readableExcerpt(latest.excerpt) || '—' })) : null,
    // The "Open thread" button is gone: the card opens. A thread the user does not take
    // part in (only followed, or between agents) has no action row. The presets menu lives
    // in the row: anchor of the floating panel, out of the flow.
    takesPart ? h('div', { class: 'pt-fact' }, whereAt, buttons, write, more, pmenu) : null,
    box, panelG, status);
  card.addEventListener('mousedown', () => { bottomAtSel = String(window.getSelection() || ''); });
  card.addEventListener('click', () => {
    const sel = String(window.getSelection() || '');
    if (sel || bottomAtSel) { bottomAtSel = ''; return; }
    open();
  });
  // Enter opens the focused card, only it: typing in the writing area stays typing.
  card.addEventListener('keydown', (ev) => {
    if (ev.target !== card || ev.key !== 'Enter') return;
    open();
  });
  card.__serverWorking = wInfo.active;
  card.__workingLabel = workLabel;
  card.__serverBgJob = bgInfo.active;
  card.__bgJobLabel = bgLabel;
  return card;
}

// The Work / Personal switches changed: the project alerts are read and filtered again.
// A filter change brings the other context's questions at once: that read stays quiet.
addEventListener('agora:context-filter', () => { ptFirst = true; ptStale = true; refreshForYou('geste'); });
addEventListener('agora:spaces-loaded', refreshForYouSpaceBadges);
addEventListener('agora:lang', refreshForYouSpaceBadges);
