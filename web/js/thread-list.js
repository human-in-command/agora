// typecheck-ceiling: 1
/*
 * Odea v2 — the user's interface, thread-list.js:
 * the list of threads: filters, "New thread", cards.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, $$, sessionAddress, ago, all, api, afterAction, clear, errorBox, h, navigate, HUMAN_TYPE, doSessionName, parse, now } from './core.js';
import { createRereadGate } from './change-pure.js';
import { tn, tp } from './i18n-pure.js';
import { threadId } from './state.js';
import { sectionHeader, unreadThread, iTakePart, waitingLine, loadThread, jumpToMessage, scopePill, pin,
  foldedSection } from './thread.js';
import { anchorFromHash } from './anchor-pure.js';
import { openNewThread } from './participants.js';
import { accessLabel, accessTooltip } from './access-pure.js';
import { isHidden, fileUnderAnnouncement } from './one-to-one-thread-pure.js';
import { classifyThreads, brandOf } from './thread-sections-pure.js';
import { missedTick } from './core-pure.js';
import { t as tr } from './i18n.js';
import { listClock } from './wakeups-display.js';
import { threadHasWorking, threadHasBackgroundJob, threadBackgroundJobState, setKnownThreads } from './activity.js';
import { backgroundJobLabel, threadBackgroundJobInfo } from './activity-pure.js';
import { currentSpaces } from './context-filter.js';
import { spaceBadgeView } from './context-filter-pure.js';
// -- threads
// --------------------------------------------------------------------------------
//
// A column of cards that can be classified at a glance: volume (periwinkle bar + total in
// mono), who speaks (repositories of the participants, by volume), freshness (diamond with 3
// notches; the state, only one: active / closed / archived), mandate as a badge only if it
// has a holder. Three filters: Open (default) · Closed (archives included) · All. Without a
// chosen thread, the most recently active thread of the filter opens by itself.
//
// The user reported that the list did not show the main threads they had to manage: it is
// arranged into sections: Pinned (the user's pins, server side), My threads, Between agents
// and Quiet (> 24 h without activity, folded by default), Closed, by `classerFils`
// (thread-sections-pure.js), the same one as "For You".
// Waiting and Background (user marks, folded by default) are filed under My threads; the
// pushpin opens the menu. They replace the team groups: the "Team" pill and the scope filter
// stay.

let threadFilter = 'ouverts';               // ouverts | clos | tous
let scopeFilter = 'tous';                   // tous | perso | partages
let threadThresholds = null;                // diamond notches (body.thresholds)
let itemsLast = [];                      // the drawn list (folding redraws)

$('#thread-filters').addEventListener('click', (ev) => {
  const c = ev.target.closest('.chip');
  if (!c || c.dataset.filter === threadFilter) return;
  threadFilter = c.dataset.filter;
  $$('.chip', $('#thread-filters')).forEach((x) => x.classList.toggle('on', x === c));
  loadThreadList().then(() => openThread());
});

// The scope, as a separate filter: All · Personal · Shared. Without a shared thread, this
// filter is hidden: the list of someone who has no team stays as before.
const scopeBar = h('div', { class: 'filters scope', id: 'thread-scope', hidden: true },
  ...[['tous', 'threads.scope_all'], ['perso', 'threads.scope_personal'], ['partages', 'threads.scope_shared']].map(([k, l]) =>
    h('button', { class: 'chip' + (k === scopeFilter ? ' on' : ''), type: 'button',
      dataset: { scope: k }, text: tp(l) })));
$('#thread-filters').after(scopeBar);
scopeBar.addEventListener('click', (ev) => {
  const c = ev.target.closest('.chip');
  if (!c || c.dataset.scope === scopeFilter) return;
  scopeFilter = c.dataset.scope;
  $$('.chip', scopeBar).forEach((x) => x.classList.toggle('on', x === c));
  loadThreadList().then(() => openThread());
});

/** The threads of a scope filter. */
export function byScope(items, filter) {
  if (filter === 'perso') return items.filter((t) => t.scope !== 'team');
  if (filter === 'partages') return items.filter((t) => t.scope === 'team');
  return items;
}

// -- "New thread" (added after the user asked where the button to create a new thread was)
// -----------
//
// The button opens the two-door "Participants" window (participant-picker.js): Subject and
// Goal at the top, the doors below, the chosen ones as chips. The thread is created (POST
// /api/v3/ui/threads, participants and roles), THEN each new session is spawned into it (POST
// …/lancer); a refused spawn leaves the thread created: we go there, "add…" opens with the
// refused chip and its reason. The window lives above the view, outside #thread-list, which
// the poll rebuilds.
(() => {
  const side = $('.thread-side', $('#view-threads'));
  const filters = $('#thread-filters');
  if (!side || !filters) return;
  const button = h('button', { class: 'btn primary small nf-button', type: 'button',
    text: tp('threads.new_btn'), title: tp('threads.new_title') });
  button.addEventListener('click', () => {
    openNewThread({
      apres: () => {
        if (threadFilter !== 'ouverts' && threadFilter !== 'tous') {
          threadFilter = 'ouverts';
          $$('.chip', filters).forEach((x) => x.classList.toggle('on', x.dataset.filter === 'ouverts'));
        }
      },
    });
  });
  const title = $('.section-title', side);
  if (title) title.after(h('div', { class: 'nf-row' }, button));
  else filters.before(button);
})();

export function loadThreads() {
  loadThreadList().then(() => openThread());
}

/**
 * The thread panel according to the address (/fils or /threads/<id>); the list does not move.
 * `inLaView`: we have not left the threads screen, the document layer opened or closed
 * through the address; an already displayed thread does not reload then, it keeps its scroll
 * position (the 5 s poll kept it up to date under the layer).
 */
export function openThread(inLaView = false) {
  $('#threads-layout').classList.toggle('detail', threadId !== null);
  $$('.thread-item').forEach((b) => b.classList.toggle('sel', b.dataset.id === String(threadId)));
  if (threadId !== null) {
    if ($('#thread-main').dataset.tid !== String(threadId) || !inLaView) {
      loadThread(threadId);
    } else {
      const anchor = anchorFromHash(location.hash);
      if (anchor) jumpToMessage(threadId, anchor);
    }
    return;
  }
  // Never a blank screen: the most recently active thread of the current filter opens by
  // itself. On mobile, only if a thread is already targeted: the list column is the entry
  // there (the detail hides it).
  const first = $('#thread-list .thread-item');
  if (first && window.matchMedia('(min-width: 900px)').matches) {
    // No history entry: Back leaves the threads instead of coming back to /fils, which would
    // immediately reopen this thread.
    navigate(`/threads/${first.dataset.id}`, true);
    return;
  }
  const main = $('#thread-main');
  delete main.dataset.tid;
  main.classList.remove('chargement');
  clear(main).appendChild(h('div', { class: 'empty threads-guest',
    text: tp(!first && threadFilter === 'ouverts' && scopeFilter === 'tous' ? 'pt.no_thread' : 'threads.choose') }));
}

/**
 * Periodic refresh: the list; never the open thread (it would move under the eyes), which
 * has its "Refresh" button. `opts`: the options of `api` (`{delaiMs}`, the timeout of a
 * poll), carried by the 20 s tick only.
 */
export function refreshThreads(opts) {
  loadThreadList(opts);
}

// After an action that arranges threads differently (mark, participation, state, subject,
// goal, new message), the list rereads itself.
// The stream's signals are coalesced (agora#94): at most one read in flight, 5 s between two.
const threadListGate = createRereadGate({ run: () => loadThreadList() });
afterAction('liste', (scope) => threadListGate.request(scope));
addEventListener('odea:context-filter', () => { loadThreadList(); });

function redrawThreadListSpaces() {
  if (!itemsLast.length) return;
  const list = $('#thread-list');
  const box = list && $('.fsecs', list);
  if (!box) return;
  const scrolls = list.closest('.thread-side');
  const top = scrolls ? scrolls.scrollTop : 0;
  try { drawSections(clear(box), itemsLast); } finally { if (scrolls) scrolls.scrollTop = top; }
}
addEventListener('odea:spaces-loaded', redrawThreadListSpaces);
addEventListener('odea:lang', redrawThreadListSpaces);

/**
 * The sources of the current filter: Open -> state=open; Closed -> closed + archived
 * (archives live under "Closed"); All -> everything. Each source is read in full (pages of
 * 200, `all()`), then merged: one request per list, never one per thread.
 */
function threadFilterPaths() {
  if (threadFilter === 'ouverts') return ['/api/v3/threads?state=open'];
  if (threadFilter === 'clos') return ['/api/v3/threads?state=closed', '/api/v3/threads?state=archived'];
  return ['/api/v3/threads'];
}

let seqList = 0;   // A more recent read cancels the rendering of the old one

export async function loadThreadList(opts) {
  const list = $('#thread-list');
  const seq = ++seqList;
  let items = [];
  let total = 0;
  let complete = true;
  try {
    for (const path of threadFilterPaths()) {
      const r = await all(path, opts);
      items.push(...r.items);
      total += r.total != null ? r.total : r.items.length;
      complete = complete && r.complete;
      if (r.page && r.page.thresholds) threadThresholds = r.page.thresholds;
    }
  } catch (e) {
    if (missedTick(e)) return; // a missed tick: the list stays, the next one starts again
    if (e.status !== 401 && seq === seqList) clear(list).appendChild(errorBox(e));
    return;
  }
  // Started before an action, this read would render the previous state.
  if (seq !== seqList) return;
  items.sort((a, b) => String(b.last_activity_at || '').localeCompare(String(a.last_activity_at || ''))
    || b.id - a.id);
  // Reread after an action, the column keeps its scroll height (it redraws in one block,
  // without going through emptiness).
  const scrolls = list.closest('.thread-side');
  const top = scrolls ? scrolls.scrollTop : 0;
  try { drawList(list, items, total, complete); } finally { if (scrolls) scrolls.scrollTop = top; }
}

function drawList(list, items, total, complete) {
  clear(list);
  // The Work / Personal filter applies on the server (`context` parameter, sent by `api()`).
  $('#threads-count').textContent = tn('threads.count', total);
  // The scope filter only exists if there is a shared thread.
  const shares = items.some((t) => t.scope === 'team');
  scopeBar.hidden = !shares;
  if (!shares && scopeFilter !== 'tous') {
    scopeFilter = 'tous';
    $$('.chip', scopeBar).forEach((x) => x.classList.toggle('on', x.dataset.scope === 'tous'));
  }
  items = byScope(items, scopeFilter);
  if (!items.length) {
    const msg = { ouverts: tp('threads.none_open'), clos: tp('threads.none_closed'), tous: tp('threads.none') };
    list.appendChild(h('div', { class: 'empty', text: msg[threadFilter] || tp('threads.none') }));
    return;
  }
  if (!complete) {
    list.appendChild(h('div', { class: 'faint',
      text: tp('fl.truncated') }));
  }
  itemsLast = items;
  setKnownThreads(items);
  drawSections(list.appendChild(h('div', { class: 'fsecs' })), items);
}

/**
 * The sections of the list; a folded section only shows its header. Folding or unfolding
 * redraws without rereading the server.
 */
function drawSections(box, items) {
  for (const s of classifyThreads(items, { maintenantMs: Date.now(), participe: iTakePart,
    nonLu: (t) => unreadThread(t.id, t) })) {
    box.appendChild(sectionHeader(s, 'fils', () => drawSections(clear(box), itemsLast)));
    if (foldedSection(s, 'fils')) continue;
    // Each 1-1 thread under the thread of its announcement.
    fileUnderAnnouncement(s.items).forEach((t) => box.appendChild(threadItem(t)));
  }
}

/**
 * The participants of a card by their name (role else code, a human by their name), by order
 * of volume, cut at four then "+ N". The tooltip gives the address and volume of each.
 */
function threadWhoLine(t) {
  const shares = (t.participants || [])
    .map((p) => ({ repo: doSessionName(p), adr: p.agent_type === HUMAN_TYPE ? p.handle : sessionAddress(p),
      n: p.messages || 0 }))
    .sort((a, b) => b.n - a.n || a.repo.localeCompare(b.repo));
  const shown = shares.slice(0, 4).map((p) => p.repo);
  const more = shares.length - shown.length;
  return h('span', {
    class: 'twho',
    title: shares.map((p) => `${p.repo} (${p.adr}) · ${tn('fl.msgs', p.n)}`).join('\n') || undefined,
    text: shown.join(' · ') + (more > 0 ? ` · + ${more}` : ''),
  });
}

/**
 * The mandate badge of a card, only if it has a holder: "mandat · depot", the full identity
 * and mode in the tooltip. Never a "nobody" badge.
 */
function mandateBadge(m) {
  const x = m && m.holder;
  if (!x) return null;
  return h('span', {
    class: 'mbadge',
    title: tp('fl.mandate_tip', { mode: m.mode, adr: sessionAddress(x) }),
    text: tp('fl.mandate_short', { nom: doSessionName(x) }),
  });
}

/**
 * The "join" chip of a list card: for an open closed-type thread where the human does not
 * take part. As discreet as the rest of the meta line, one click joins without opening the
 * thread (the page action, shorter); the list refreshes and the thread counts the user in
 * it. On refusal (the thread closed in the meantime, for example), the card opens: the
 * reread sheet states the real state and carries the "Reopen" chip if applicable. No chip
 * for a thread where a human takes part (they are there).
 */
function chipJoin(t) {
  if (t.state !== 'open') return null;
  if (iTakePart(t)) return null;
  const s = h('span', { class: 'tjoin', text: tp('fl.join'),
    title: tp('fl.join_tip') });
  s.addEventListener('click', async (ev) => {
    ev.stopPropagation(); // the click does not open the card: it joins
    if (s.classList.contains('err')) return;
    try {
      // The list, "For You" and the open thread follow through the action signal.
      await api('POST', `/api/v3/ui/threads/${t.id}/join`);
    } catch (e) {
      if (e.status !== 401) {
        s.classList.add('err');
        s.title = (e.body && e.body.why) || tp('fl.join_refused');
        navigate(`/threads/${t.id}`); // the reread sheet states the real state
      }
    }
  });
  return s;
}

/**
 * The state diamond of a thread: active, paused, off; dotted if closed. The same rule as
 * `threadDiamond` in network.js without a liveliness volume — the age of the last message
 * on the server thresholds (1800 s / 21600 s by default) — computed here so the thread
 * list does not pull the whole Network screen into the boot graph (lazy routes, Lot 1).
 */
function threadDiamond(t, thr) {
  const act = (thr && thr.thread_active_min != null) ? thr.thread_active_min * 60 : 1800;
  const idle = (thr && thr.thread_idle_min != null) ? thr.thread_idle_min * 60 : 21600;
  const d = parse(t.last_activity_at);
  const age = d ? Math.max(0, (now() - d.getTime()) / 1000) : null;
  const state = age === null ? 'eteint' : age <= act ? 'actif' : age <= idle ? 'pause' : 'eteint';
  const LABEL = { actif: tp('net.th_active'), pause: tp('ss.paused'), eteint: tp('net.th_idle') };
  const closed = t.state !== 'open';
  return h('span', {
    class: 'dz ' + (state === 'eteint' ? '' : state) + (closed ? ' clos' : ''),
    'aria-hidden': 'true', title: `${LABEL[state]}${closed ? tp('net.th_closed_part') : ''}`
      + ` · ${tp('net.last_msg_ago', { ago: ago(t.last_activity_at) })}` });
}

/**
 * A thread row (compact): diamond, subject on one line, "unread" dot if any, pushpin, age;
 * when waiting, the note and since when; the goal on one truncated line; who speaks and the
 * volume in small, on the chosen thread, otherwise in a tooltip.
 */
function threadItem(t) {
  const n = tn('fl.msgs', t.messages_count || 0);
  const who = (t.participants || []).map((p) => doSessionName(p)).join(', ');
  const spaceBadge = spaceBadgeView(t, 'thread-list', currentSpaces());
  const hasParticipants = (t.participants || []).length > 0;
  const isWorking = threadHasWorking(t.participants, t.id, !!t.has_working_agent);
  const bgInfo = threadBackgroundJobInfo(t);
  const liveBg = threadBackgroundJobState(t.id);
  const isBgJob = !isWorking && threadHasBackgroundJob(t.participants, t.id, bgInfo.active);
  const bgLabel = (liveBg ? backgroundJobLabel(liveBg) : bgInfo.label) || tp('act.thread_bg_job');
  const el = h('button', {
    class: 'card thread-item' + (t.state !== 'open' ? ' clos' : '')
      + (t.dimmed ? ' attenue' : '')
      + (t.sous ? ' under' : '')
      + (brandOf(t) ? ` mark mq-${brandOf(t)}` : '')
      + (t.id === threadId ? ' sel' : '')
      + (isWorking ? ' is-working' : '')
      + (isBgJob ? ' is-bg-job' : ''),
    type: 'button', dataset: { id: String(t.id) },
    title: [`#${t.id} · ${n}`, who].filter(Boolean).join('\n'),
    onclick: () => { navigate(`/threads/${t.id}`); },
  },
    h('div', { class: 'tl1' },
      threadDiamond(t, threadThresholds),
      h('span', { class: 'th-bgjob', role: 'img', hidden: !isBgJob,
        'aria-label': bgLabel, title: bgLabel },
        h('i'), h('i'), h('i')),
      h('span', { class: 'tsubj', text: t.subject }),
      // The clock and the next wake-up of a thread that has an active one ("09/11", the time
      // the same day), nothing otherwise.
      listClock(t.next_wakeup),
      // The scope pill; and the 1-1 thread.
      // In the list, the organization (the team is in the tooltip).
      scopePill(t) && h('span', { class: 'tscope', title: scopePill(t).title,
        text: (t.team && t.team.organization) || tr('threads.tag_team') }),
      isHidden(t) ? h('span', { class: 'tscope cache', text: '1-1',
        title: tp('fl.one_on_one_tip') }) : null,
      // "Free" only: the exception (the default, on invitation, is only read at the top of
      // the thread); it does not eat the title, and nothing if the server does not tell the
      // access.
      t.access === 'free' && accessLabel(t)
        ? h('span', { class: 'tscope cache acces', text: tr('threads.tag_open_access'), title: accessTooltip(t) }) : null,
      unreadThread(t.id, t)
        ? h('span', { class: 'nouveau', title: tp('fl.unread_tip') }) : null,
      pin(t.id, t),
      // The short age ("10 min"): the room goes to the subject.
      h('span', { class: 'tage', text: t.state === 'open' ? ago(t.last_activity_at).replace(/^il y a | ago$/, '')
        : tp(t.state === 'archived' ? 'core.thread_archived' : 'core.thread_closed') })),
    // A "Waiting" thread says what for and since when.
    waitingLine(t, 'tattente'),
    t.goal ? h('div', { class: 'tgoal', text: t.goal }) : null,
    // 2B: calm space sub-line below the goal on unselected rows (hidden when .sel via CSS).
    spaceBadge ? h('div', { class: 'tspace-row', title: spaceBadge.tooltip },
      h('span', { class: 'tspace-dot', 'aria-hidden': 'true' }),
      h('span', { class: 'tspace-label', text: spaceBadge.label })) : null,
    // No more departure preview here: the preview of a thread is its last real message; a
    // departure (or another event) no longer shows there, it stays in the thread, as a pill.
    h('div', { class: 'tmeta' },
      spaceBadge ? h('span', { class: 'tspace-meta-wrap', title: spaceBadge.tooltip },
        h('span', { class: 'tspace-meta', text: spaceBadge.label }),
        hasParticipants ? h('span', { class: 'tspace-sep', 'aria-hidden': 'true', text: '·' }) : null) : null,
      threadWhoLine(t),
      h('span', { class: 'tcount', text: n }),
      mandateBadge(t.mandate),
      chipJoin(t)));
  el.__participants = t.participants;
  el.__serverWorking = !!t.has_working_agent;
  el.__serverBgJob = bgInfo.active;
  el.__bgJobLabel = bgLabel;
  return el;
}
