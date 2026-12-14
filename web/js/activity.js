/*
 * Agora v2 — the user's interface, activity.js:
 * session activity on screen:
 * - the top bar: "3 au travail · 1 attend"; clicking opens the list (who, what it is doing,
 *   since when, tokens of the hour);
 * - the thread: a green ring on the icon of the messages of a working session, nothing at
 *   rest; "working", "waiting", "idle" next to the name in Participants; the reminder
 *   in the header;
 * - Sessions reads the same response (`readActivity`, `activityOf`);
 * - Network: a halo around the label of a session in the graph, green if it is working,
 *   amber if it is waiting (`markGraph`).
 * An unknown or stale activity shows nothing. The logic (labels, grouping, tokens) is in
 * activity-pure.js.
 *
 * Data: GET /v2 activity (v3), read again every 20 s while the tab is visible; a failed reread
 * keeps the display.
 *
 * Native ES module, no build tool; started by app.js on unlock (`showApp`), nothing at
 * module load.
 */

import { currentContextFilter } from './context-filter.js';
import { isFiltering, unfilteredPath } from './context-filter-pure.js';
import { $, $$, api, appendAll, afterAction, clear, h, HUMAN_TYPE, navigate } from './core.js';
import { registerPoll } from './poll.js';
import { createRereadGate } from './change-pure.js';
import { t as tr } from './i18n.js';
import { tp } from './i18n-pure.js';
import { duration, agentState, knownState, sessionActivityState, sessionWorking, sessionBackgroundJob,
  transitiveWorkingThreads, parseServerWorkingThreads, parseServerBackgroundJobThreads,
  workingDiamondLabel, backgroundJobLabel, workingIds, indexItems, kTokens, STATE_LABEL, stateLine,
  activityName, topSummary, carrierSession, stateText, threadText, topText, tokensTitle, tokensPerHour } from './activity-pure.js';

const POLL_MS = 4000;

let timer = null;
let armedAction = false;
let revLast = null;       // Last activite_rev fingerprint received through
                              // /api/v3/ui/recent
let last = null;          // the last response read
let index = { parId: new Map(), parHandle: new Map() };
let lastTop = null;          // the top bar's read (filtered under a filter)
let inProgress = null;           // the read in flight (Sessions and the bar share it)
let offset = 0;             // server clock minus browser clock (ms)

/**
 * The server time, seen from here: the "depuis" values do not depend on the browser clock.
 */
function doNow() { return Date.now() + offset; }

/**
 * Reads GET /api/v3/activity (a single read at a time), sets the index and redraws the bar and
 * the thread; returns the response, or the last one read.
 */
/**
 * `opts`: the options of `api` (`{delaiMs}`, the timeout of a poll), carried by the reread
 * of Sessions at each tick.
 */
export function readActivity(opts) {
  if (inProgress) return inProgress;
  // The states of sessions and threads are never filtered; the top bar is, by its own read
  // under a filter.
  const filtering = isFiltering(currentContextFilter());
  inProgress = Promise.all([
    api('GET', unfilteredPath('/api/v3/activity'), undefined, opts),
    filtering ? api('GET', '/api/v3/activity', undefined, opts).catch(() => null) : null,
  ]).then(([data, top]) => {
    last = data;
    lastTop = filtering ? (top || lastTop) : data;
    index = indexItems(data);
    const parsedServerWorking = parseServerWorkingThreads(data);
    if (parsedServerWorking !== null) {
      serverWorkingMap = parsedServerWorking;
      serverBgJobMap = parseServerBackgroundJobThreads(data) || new Map();
      hasAuthoritativeServerWorking = true;
    }
    const t = data && data.now ? Date.parse(data.now) : NaN;
    if (Number.isFinite(t)) offset = t - Date.now();
    renderTop();
    markThread();
    markGraph();
    return data;
  }, () => last).finally(() => { inProgress = null; });
  return inProgress;
}

/**
 * The known activity of a session: `{etat, libelle, detail, depuisS}` or null.
 */
export function activityOf(id) {
  const s = index.parId.get(id);
  return s ? stateLine(s, doNow()) : null;
}

/** The session as the activity serves it (tokens included), or null. */
export function activitySession(id) { return index.parId.get(id) || null; }

/**
 * Triggers an immediate reread as soon as the activity fingerprint served by
 * `/api/v3/ui/recent` (every 2 s on Network) changes.
 */
export function followRevisionActivity(rev) {
  if (typeof rev !== 'string') return;
  if (revLast === null) { revLast = rev; return; }
  if (rev !== revLast) {
    revLast = rev;
    readActivity({ delaiMs: 5000 });
  }
}

/** session id → known state, to sort the columns of Sessions. */
export function knownStates() {
  const m = new Map();
  for (const [id, s] of index.parId) {
    const e = sessionActivityState(s);
    if (e) m.set(id, e);
  }
  return m;
}

/**
 * The ids of the working sessions (the single rule, `travaille` of activity-pure.js), from
 * the last read; null before any successful read.
 */
export function workingOnes() { return last ? workingIds(last, doNow()) : null; }

// -- the top bar
// ------------------------------------------------------------------------------

function point(state) { return h('i', { class: `act-p ${state}`, 'aria-hidden': 'true' }); }

function listLine(s, now, state) {
  // A session that is working because of a recent message may have no activity known from
  // the connector.
  const l = stateLine(s, now) || {};
  const what = [s.repo && s.repo !== 'aucun' ? s.repo : null, l.detail,
    l.depuisS != null ? duration(l.depuisS) : null].filter(Boolean).join(' · ');
  const k = kTokens(tokensPerHour(s));
  return h('li', { class: 'act-l' },
    point(state),
    h('span', { class: 'act-l-t' }, h('b', { text: activityName(s) }),
      what ? h('span', { class: 'act-l-q', text: ` · ${what}` }) : null),
    h('span', { class: 'act-l-k', title: tokensTitle(s), text: k == null ? '—' : k }));
}

function section(title, sessions, now, state) {
  if (!sessions.length) return null;
  return h('div', { class: 'act-sec' },
    h('div', { class: 'act-sec-t', text: `${title} · ${sessions.length}` }),
    h('ul', { class: 'act-ls' }, sessions.map((s) => listLine(s, now, state))));
}

function closePop() {
  const pop = $('#activite-pop'); const btn = $('#activite-btn');
  if (!pop || pop.hidden) return;
  pop.hidden = true;
  if (btn) btn.setAttribute('aria-expanded', 'false');
}

function fillPop(pop, r, now) {
  appendAll(clear(pop), [
    h('div', { class: 'act-pop-h' }, h('b', { text: tr('act.now_title') }),
      h('span', { class: 'act-pop-s', text: tr('act.now_sub') })),
    section(tr('act.working_many'), r.travail, now, 'working') || h('div', { class: 'act-empty', text: tr('act.none') }),
    section(tr('act.waiting'), r.attend, now, 'waiting'),
    h('button', { class: 'act-all', type: 'button', text: tr('act.see_all'),
      onclick: () => { closePop(); navigate('/sessions'); } })]);
}

function renderTop() {
  const wrap = $('#activite');
  if (!wrap) return;
  const now = doNow();
  const r = topSummary(lastTop, now);
  // Without a known activity, the pill stays on phones with "0 au travail" (access to
  // "Activité maintenant" no longer disappears); on desktop, the class `inconnue` hides it
  // as before (agora.css).
  wrap.hidden = false;
  wrap.classList.toggle('inconnue', !r.connue);
  const btn = $('#activite-btn'); const pop = $('#activite-pop');
  appendAll(clear(btn), [
    h('span', { class: 'act-n' + (r.travail.length ? ' on' : '') }, point(r.travail.length ? 'working' : 'idle'),
      h('b', { text: String(r.travail.length) }), h('span', { class: 'act-n-t', text: ' ' + tr(r.travail.length > 1 ? 'act.working_many' : 'act.working_one') })),
    r.attend.length ? h('span', { class: 'act-sep', 'aria-hidden': 'true', text: '·' }) : null,
    r.attend.length ? h('span', { class: 'act-n attend' }, point('waiting'),
      h('b', { text: String(r.attend.length) }), h('span', { class: 'act-n-t', text: ' ' + tr('act.waiting') })) : null]);
  btn.setAttribute('aria-label', `${topText(r)} — ${tr('act.see_who')}`);
  if (!pop.hidden) fillPop(pop, r, now);
}

function armTop() {
  const btn = $('#activite-btn'); const pop = $('#activite-pop');
  if (!btn || !pop || btn.__arme) return;
  btn.__arme = true;
  btn.addEventListener('click', (ev) => {
    ev.stopPropagation();
    if (!pop.hidden) { closePop(); return; }
    fillPop(pop, topSummary(lastTop, doNow()), doNow());
    pop.hidden = false;
    btn.setAttribute('aria-expanded', 'true');
  });
  document.addEventListener('click', (ev) => {
    if (!pop.hidden && !ev.target.closest('#activite')) closePop();
  });
  document.addEventListener('keydown', (ev) => {
    if (ev.key === 'Escape' && !pop.hidden) { closePop(); btn.focus(); }
  });
}

// -- the thread
// -------------------------------------------------------------------------------

/**
 * The known state of an agent participant: that of its session if it names one, else that of
 * the whole agent; `{etat, s}` or null.
 */
function participantState(sessionId, handle) {
  if (sessionId != null) {
    const s = index.parId.get(sessionId);
    const state = s ? sessionActivityState(s) : null;
    return state ? { etat: state, s } : null;
  }
  const l = handle ? index.parHandle.get(handle) : null;
  const state = l ? agentState(l) : null;
  return state ? { etat: state, s: carrierSession(l) } : null;
}

/**
 * What follows the name of a participant: "travaille", "attend · une autorisation", "en
 * veille"; null without a known activity.
 */
function i18nStateLabel(state) {
  if (state === 'working') return tr('act.working_one');
  if (state === 'waiting') return tr('act.waiting');
  if (state === 'idle') return tr('act.idle');
  return STATE_LABEL[state] || '';
}

export function participantMark(sessionId, handle) {
  const e = participantState(sessionId, handle);
  if (!e) return null;
  const l = e.s ? stateLine(e.s, doNow()) : null;
  const text = e.etat === 'waiting' && l && l.detail ? `${tr('act.waiting')} · ${l.detail}` : i18nStateLabel(e.etat);
  const title = l && l.etat === e.etat ? stateText(l) : i18nStateLabel(e.etat);
  return { etat: e.etat, texte: text, titre: title };
}

/** The element of a participant's mark (empty without a known activity). */
export function participantMarkEl(sessionId, handle) {
  const el = h('span', { class: 'ppl-act' });
  setMark(el, participantMark(sessionId, handle));
  return el;
}

function setMark(el, m) {
  el.className = 'ppl-act' + (m ? ` ${m.etat}` : '');
  el.hidden = !m;
  el.textContent = m ? m.texte : '';
  if (m) el.title = m.titre; else el.removeAttribute('title');
}

/** The speaking session is working: the icon of its message carries the ring. */
export function working(sessionId) {
  const s = sessionId != null ? index.parId.get(sessionId) : null;
  return !!s && sessionActivityState(s) === 'working';
}

/** The header reminder for `participants` (those of the thread). */
const TRAILING_PUNCT = /[\s.,;:·…]+$/;

/**
 * Whether the header text is only the "<name> idle" presence pill: on desktop the right-hand
 * Participants panel already shows it, so the pill is hidden there (CSS) and kept on narrow
 * viewports where that panel is collapsed.
 */
export function isIdleOnly(text) {
  return !!text && text.replace(TRAILING_PUNCT, '').endsWith(tr('act.idle'));
}

export function headInText(participants, nameOf) {
  const items = (participants || []).filter((p) => p.agent_type !== HUMAN_TYPE).map((p) => {
    const e = participantState(p.session_id, p.handle);
    return e ? { nom: nameOf(p), etat: e.etat } : null;
  }).filter(Boolean);
  const fr = threadText(items);
  if (!fr) return fr;
  const trv = items.filter((x) => x.etat === 'working');
  const waiting = items.filter((x) => x.etat === 'waiting');
  const fmt = (arr, k1, kN) => !arr.length ? null
    : arr.length > 2 ? `${arr.length} ${tr(kN)}` : `${arr.map((x) => x.nom).join(', ')} ${tr(arr.length > 1 ? kN : k1)}`;
  const shares = [fmt(trv, 'act.working_one', 'act.working_many'), fmt(waiting, 'act.waiting', 'act.waiting')].filter(Boolean);
  if (shares.length) return shares.join(' · ');
  if (items.length === 1 && items[0].etat === 'idle') return `${items[0].nom} ${tr('act.idle')}`.replace(TRAILING_PUNCT, '');
  return fr;
}

let knownThreads = [];
let transitiveMap = new Map();
let transitiveBgJobMap = new Map();
let serverWorkingMap = new Map();
let serverBgJobMap = new Map();
let hasAuthoritativeServerWorking = false;

/** Called by thread-list.js whenever the open thread list updates, so deep transitive working and background-job status stays current. */
export function setKnownThreads(threads) {
  knownThreads = Array.isArray(threads) ? threads : [];
  if (!hasAuthoritativeServerWorking) {
    const nextWorking = new Map();
    const nextBgJob = new Map();
    for (const t of knownThreads) {
      if (!t || t.id == null) continue;
      if (t.has_working_agent) {
        const via = typeof t.working_via === 'string' && t.working_via.trim() ? t.working_via.trim() : null;
        const agents = Array.isArray(t.working_agents) ? t.working_agents : [];
        nextWorking.set(t.id, { direct: !via, via, working_agents: agents });
      }
      if (t.has_background_job) {
        const bgAgents = Array.isArray(t.background_job_agents) ? t.background_job_agents : [];
        nextBgJob.set(t.id, { background_job_agents: bgAgents });
      }
    }
    serverWorkingMap = nextWorking;
    serverBgJobMap = nextBgJob;
  }
  recomputeTransitive();
}

function recomputeTransitive() {
  const workingSids = new Set();
  const bgJobSids = new Set();
  const names = new Map();
  for (const [id, s] of index.parId) {
    if (sessionWorking(s)) {
      workingSids.add(id);
      names.set(id, activityName(s));
    } else if (sessionBackgroundJob(s)) {
      bgJobSids.add(id);
      names.set(id, activityName(s));
    }
  }
  // Match strictly by exact session_id (never by shared tool handle like claude-code@host)
  // so unrelated sessions running the same tool never light up other threads.
  transitiveMap = transitiveWorkingThreads(knownThreads, workingSids, new Set(), names);
  const rawBg = transitiveWorkingThreads(knownThreads, bgJobSids, new Set(), names);
  const nextBg = new Map();
  for (const [tid, entry] of rawBg) {
    nextBg.set(tid, { background_job_agents: entry.agents || (entry.via ? [entry.via] : []) });
  }
  transitiveBgJobMap = nextBg;
}

/** Returns the active working info object for a thread ID, or null if not actively working. */
export function threadWorkingState(threadId) {
  if (threadId == null) return null;
  if (hasAuthoritativeServerWorking) {
    return serverWorkingMap.get(threadId) || null;
  }
  return serverWorkingMap.get(threadId) || transitiveMap.get(threadId) || null;
}

/** Returns the background-job info object for a thread ID, or null if none. */
export function threadBackgroundJobState(threadId) {
  if (threadId == null) return null;
  if (hasAuthoritativeServerWorking) {
    return serverBgJobMap.get(threadId) || null;
  }
  return serverBgJobMap.get(threadId) || transitiveBgJobMap.get(threadId) || null;
}

/** True if at least one non-human participant is directly performing active LLM work, or transitively via its agent network or spawned sessions. */
export function threadHasWorking(participants, threadId = null, serverHint = false) {
  if (threadId != null) {
    if (hasAuthoritativeServerWorking) {
      if (serverWorkingMap.has(threadId)) return true;
      // When the server provides authoritative working_threads, trust it so idle
      // transitions clear cleanly even before the thread list or For You refetches.
      return false;
    }
    if (serverWorkingMap.has(threadId) || transitiveMap.has(threadId)) return true;
  }
  if (serverHint) return true;
  return (participants || []).some((p) => {
    if (!p || p.agent_type === HUMAN_TYPE || p.departed_at || p.ended_at || p.session_ended_at) return false;
    if (p.session_id == null) return false;
    const s = index.parId.get(p.session_id);
    return !!(s && sessionWorking(s));
  });
}

/** True if at least one non-human participant (directly or transitively) is running a background job. */
export function threadHasBackgroundJob(participants, threadId = null, serverHint = false) {
  if (threadId != null) {
    if (hasAuthoritativeServerWorking) {
      return serverBgJobMap.has(threadId);
    }
    if (serverBgJobMap.has(threadId) || transitiveBgJobMap.has(threadId)) return true;
  }
  if (serverHint) return true;
  return (participants || []).some((p) => {
    if (!p || p.agent_type === HUMAN_TYPE || p.departed_at || p.ended_at || p.session_ended_at) return false;
    if (p.session_id == null) return false;
    const s = index.parId.get(p.session_id);
    return !!(s && sessionBackgroundJob(s));
  });
}

/**
 * Sets the marks of the open thread, thread list, and For You thread cards again, in place:
 * icon rings, participant marks, spinning diamonds, and background-job dots.
 */
export function markThread() {
  recomputeTransitive();
  $$('#thread-main .msg-av[data-s]').forEach((av) => {
    av.classList.toggle('act-on', working(Number(av.dataset.s)));
  });
  $$('.thread-people .ppl.agent').forEach((chip) => {
    const m = participantMark(chip.dataset.s ? Number(chip.dataset.s) : null, chip.dataset.h);
    const el = $('.ppl-act', chip);
    if (el) setMark(el, m);
    chip.classList.toggle('is-working', !!m && m.etat === 'working');
  });
  $$('.thread-item').forEach((row) => {
    const tid = row.dataset && row.dataset.id ? Number(row.dataset.id) : null;
    if (row.__participants || tid != null) {
      const isWorking = threadHasWorking(row.__participants, tid, !!row.__serverWorking);
      const isBgJob = !isWorking && threadHasBackgroundJob(row.__participants, tid, !!row.__serverBgJob);
      row.classList.toggle('is-working', isWorking);
      row.classList.toggle('is-bg-job', isBgJob);
      const bgEl = $('.th-bgjob', row);
      if (bgEl) {
        bgEl.hidden = !isBgJob;
        if (isBgJob) {
          const bgInfo = threadBackgroundJobState(tid);
          const bgLabel = bgInfo ? backgroundJobLabel(bgInfo) : (row.__bgJobLabel || tp('act.thread_bg_job'));
          bgEl.setAttribute('aria-label', bgLabel);
          bgEl.title = bgLabel;
        }
      }
    }
  });
  $$('.pt-thread[data-tid]').forEach((card) => {
    const tid = Number(card.dataset.tid);
    if (!Number.isInteger(tid) || tid <= 0) return;
    const isWorking = threadHasWorking(null, tid, !!card.__serverWorking);
    const isBgJob = !isWorking && threadHasBackgroundJob(null, tid, !!card.__serverBgJob);
    card.classList.toggle('is-working', isWorking);
    card.classList.toggle('is-bg-job', isBgJob);
    const dz = $('.pt-work-dz', card);
    if (dz) {
      dz.hidden = !isWorking;
      if (isWorking) {
        const info = threadWorkingState(tid);
        const label = info ? workingDiamondLabel(info) : (card.__workingLabel || tp('act.thread_working'));
        dz.setAttribute('aria-label', label);
        dz.title = label;
      }
    }
    const bgEl = $('.pt-bgjob-dots', card);
    if (bgEl) {
      bgEl.hidden = !isBgJob;
      if (isBgJob) {
        const bgInfo = threadBackgroundJobState(tid);
        const bgLabel = bgInfo ? backgroundJobLabel(bgInfo) : (card.__bgJobLabel || tp('act.thread_bg_job'));
        bgEl.setAttribute('aria-label', bgLabel);
        bgEl.title = bgLabel;
      }
    }
  });
}

/**
 * The halo of the session labels of the Network graph, in place: green if working, amber if
 * waiting, nothing otherwise.
 */
export function markGraph() {
  $$('.glabels .glabel[data-s]').forEach((el) => {
    const s = index.parId.get(Number(el.dataset.s));
    const e = s ? sessionActivityState(s) : null;
    el.classList.toggle('act-working', e === 'working');
    el.classList.toggle('act-attend', e === 'waiting');
  });
  // The cards of the working sessions (network-scene.js) follow.
  dispatchEvent(new Event('agora:activite'));
}

/**
 * Started by app.js on unlock (`showApp`): first read, then a reread every 4 s while the tab
 * is visible; hidden, nothing is sent; back in the foreground or after an action in a
 * thread, direct reread.
 */
const activityGate = createRereadGate({ run: () => readActivity() });

export function startActivity() {
  armTop();
  if (!armedAction) {
    armedAction = true;
    window.addEventListener('agora:change', (ev) => {
      const d = ev && ev.detail;
      if (!d || (!d.sessions && !d.fil)) return;
      // The stream's signals are coalesced (agora#94); a user's action still rereads twice
      // (at once, then after the server settled).
      activityGate.request(d);
      if (!d.stream) setTimeout(() => { if (!document.hidden) readActivity(); }, 1500);
    });
    window.addEventListener('agora:context-filter', () => { lastTop = null; readActivity(); });
    window.addEventListener('agora:lang', () => { lastTop = null; renderTop();
      const pop = $('#activite-pop');
      if (pop && !pop.hidden) fillPop(pop, topSummary(lastTop, doNow()), doNow());
    });
  }
  if (timer) return;
  readActivity();
  timer = registerPoll('activity', () => { readActivity(); }, {
    intervalMs: POLL_MS,
    sse: 'slow',
    respectHidden: true,
  });
  document.addEventListener('visibilitychange', () => { if (!document.hidden) readActivity(); });
}
