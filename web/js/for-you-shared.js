/*
 * Odea v2 — the user's interface, for-you-shared.js:
 * shared mutable view state, localStorage draft and "later" queue helpers, badge updater,
 * space corner badges, SVG line icons, toast helper, age formatters, and author headers
 * shared across the "For You" modules (`for-you.js`, `for-you-questions.js`,
 * `for-you-stack.js`, `for-you-ops.js`, `for-you-governance.js`).
 *
 * Leaf module: never imports `for-you.js` or any sibling `for-you-*.js` module.
 */

import { $, $$, h, navigate, doSessionName, span, now } from './core.js';
import { tp } from './i18n-pure.js';
import {
  ageMinute, cardHead, smallLine, forYouParts, disconnectionsTitle,
  unapprovedRepositoriesTitle, unapprovedRepositoriesHero,
} from './for-you-pure.js';
import { t } from './i18n.js';
import { currentSpaces } from './context-filter.js';
import { spaceBadgeView } from './context-filter-pure.js';

export const PT_STORE = 'odea.pt.'; // prefix of the drafts, followed by request_id
// outside the draft prefix (`ptCollect` does not see them)
export const PT_LATER = 'odea.pt-tard'; // request_ids put "later", from oldest gesture to most recent
export const PHONE = window.matchMedia('(max-width: 640px)');

export const ptState = {
  current: null,        // request_id of the top card
  order: [],            // request_ids to decide, in the order of the displayed pile
  seq: 0,               // a more recent read cancels the rendering of the old one
  data: null,           // last successful read {questions, threads, badge}
  readAt: null,         // when `data` was read
  stale: false,         // the Work / Personal filter changed since that read
  err: null,            // last read error (the displayed data stays)
  seen: new Set(),      // request_ids already seen: the notification rings only once
  first: true,          // the next read does not notify (returning to the interface, filter change)
  done: new Set(),      // request_ids answered or closed here: no longer displayed in this session
  sends: new Set(),     // thread_ids whose send is in progress
  inFlight: new Set(),  // request_ids being sent: their drafts stay
  sigRendered: null,    // displayed parts {haut, fils} (forYouParts)
  annexesThen: [],      // alert pills of the "Next up" row
  annexesInHero: false, // with nothing to decide, alerts fit in the header line
  expanded: new Set(),  // request_ids whose body is unfolded (phones)
  multi: new Set(),     // request_ids in "several choices"
  press: false,         // a finger or a mouse button is pressed on the view
  pressEnd: null,
  timers: new Map(),    // request_id -> pending write of the draft
  threadsEls: new Map(), // thread_id -> { sig, el }
  callbacks: {},        // wired by for-you.js to avoid cyclic imports across sub-modules
};

/** Space badge for scoped "For You" cards (3B): resolved label or dashed "Tous"/"All". */
export function forYouSpaceBadge(item) {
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
export function forYouCorner(item, trailing) {
  const badge = forYouSpaceBadge(item);
  if (!badge) return trailing;
  return h('span', { class: 'pt-corner' }, badge, trailing);
}

export function doPtKey(id) { return PT_STORE + id; }

export function ptReadDraft(id) {
  try { return JSON.parse(localStorage.getItem(doPtKey(id)) || 'null'); } catch (e) { return null; }
}

export function ptWriteDraft(id, d) {
  try { localStorage.setItem(doPtKey(id), JSON.stringify(d)); } catch (e) { /* refused: the draft lives in memory */ }
}

export function ptEraseDraft(id) {
  try { localStorage.removeItem(doPtKey(id)); } catch (e) { /* same */ }
}

export function readLater() {
  try {
    const v = JSON.parse(localStorage.getItem(PT_LATER) || '[]');
    return Array.isArray(v) ? v.filter(Number.isFinite) : [];
  } catch (e) { return []; }
}

export function writeLater(ids) {
  try {
    if (ids.length) localStorage.setItem(PT_LATER, JSON.stringify(ids));
    else localStorage.removeItem(PT_LATER);
  } catch (e) { /* refused: the pile forgets "later" at reload */ }
}

/**
 * The state of a question as written in the DOM -> draft (key removed if everything is
 * empty: an unchecked box and an empty text leave no trace).
 */
export function ptSave(rid, qEl) {
  const o = $$('.pt-opt input', qEl).map((b, i) => (b.checked ? i : -1)).filter((i) => i >= 0);
  const tVal = $('.pt-text', qEl).value;
  if (o.length || tVal) ptWriteDraft(rid, { o, t: tVal });
  else ptEraseDraft(rid);
  delete qEl.dataset.dirty;
  const tm = ptState.timers.get(rid);
  if (tm) { clearTimeout(tm); ptState.timers.delete(rid); }
}

/**
 * Typing marks the question "dirty": the refresh does not rewrite underneath; the draft
 * leaves after a short rest (and on change).
 */
export function ptKey(rid, qEl) {
  qEl.dataset.dirty = '1';
  clearTimeout(ptState.timers.get(rid));
  ptState.timers.set(rid, setTimeout(() => ptSave(rid, qEl), 200));
}

/**
 * The questions still open according to the last read and the sends from here: the local
 * badge, between two server reads.
 */
export function ptRemaining() {
  return ptState.data ? ptState.data.questions.filter((q) => !ptState.done.has(q.request_id)).length : 0;
}

/**
 * What the view displays, in two parts (`haut`, `fils`), without ages, without badge (it
 * lives in the tab) and without error (shown in place); a question answered here no longer
 * counts.
 */
export function ptParts() {
  return forYouParts(ptState.data, ptState.done);
}

/** Badge of the "For You" tab and page title. */
export function updateForYouBadge(n) {
  const count = Math.max(0, Number(n) || 0);
  $$('[data-qt-badge]').forEach((b) => {
    b.textContent = String(count);
    b.hidden = count === 0;
    b.removeAttribute('title');
    if (count) b.setAttribute('aria-label', String(count)); else b.removeAttribute('aria-label');
  });
  document.title = count ? tp('pt.doc_title', { n: count }) : 'Odea';
}

const NS_SVG = 'http://www.w3.org/2000/svg';
const ICONS = {
  tard: [['circle', { cx: 12, cy: 13, r: 8 }], ['path', { d: 'M12 9v4l2.5 2M9 2h6' }]],
  fil: [['path', { d: 'M5 5h14v10H9l-4 4z' }]],
  suiv: [['path', { d: 'M12 19V5M6 11l6-6 6 6' }]],
  coche: [['path', { d: 'm5 12 5 5 9-10' }]],
  // the alert as a line icon (instead of the ⚠ character, read as an emoji)
  // the bell of "Remind me"
  rappel: [['path', { d: 'M18 8a6 6 0 0 0-12 0c0 7-3 9-3 9h18s-3-2-3-9' }], ['path', { d: 'M13.7 21a2 2 0 0 1-3.4 0' }]],
  alerte: [['path', { d: 'M10.29 3.86 1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z' }],
    ['path', { d: 'M12 9v4' }], ['path', { d: 'M12 17h.01' }]],
};

export function doIcon(name) {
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

export function showForYouToast(text) {
  for (const x of document.querySelectorAll('.copy-notice')) x.remove();
  const el = h('div', { class: 'copy-notice', role: 'status', text });
  document.body.appendChild(el);
  setTimeout(() => el.remove(), 2600);
}

export function measuredSessionName(x) {
  return doSessionName(x);   // a single name, everywhere
}

/**
 * The age of a question: in whole minutes, from the timestamp to the server clock (the
 * server `age_min` is no longer sent, it prevented the 304 of the poll); else "—".
 */
export function ageQuestion(q) {
  const m = ageMinute(q.created_at, now());
  return m != null ? t('time.ago', { span: span(m * 60) }) : '—';
}

/** the age on a card, short ("3 min") */
export function shortAge(q) {
  const m = ageMinute(q.created_at, now());
  return m != null ? span(m * 60) : '—';
}

/** The age of a thread excerpt, at the top of a card ("· 12 min ago"). */
export function excerptAge(e) {
  const m = ageMinute(e.created_at, now());
  return m != null ? ` · ${t('time.ago', { span: span(m * 60) })}` : '';
}

/**
 * The access alerts the badge counts (sign-ins from a new address, changed sign-in methods,
 * machines to enroll).
 */
export function accessAlerts() {
  const d = ptState.data || {};
  return (d.new_logins || []).length + (d.factor_changes || []).length
    + (d.enrollments || []).length;
}

/** The set goal of a thread (or null) from the last read. */
export function goalOf(tid) {
  const f = ((ptState.data && ptState.data.threads) || []).find((x) => x.thread_id === tid);
  return (f && f.goal) || null;
}

/** The thread tooltip of a card: open it, and its goal if set. */
export function threadBut(tid) {
  const goal = goalOf(tid);
  return goal ? tp('pt.open_thread_goal', { but: goal }) : tp('pt.open_thread');
}

/**
 * At the top of a card, the session name highlighted then the repository; the full address
 * in a tooltip.
 */
export function authorHeader(name, a, title) {
  const head = cardHead(name, a);
  return h('div', { class: 'pt-qauthor', title: title || '' },
    h('span', { class: 'pt-qauthor-name', text: head.nom }),
    head.depot ? h('span', { class: 'pt-qauthor-repo', text: head.depot }) : null);
}

/** Under the name, the address `agent@machine#code` and the repository in small. */
export function authorSmall(a) {
  const txt = smallLine(a);
  return txt ? h('div', { class: 'pt-qaddr', text: txt }) : null;
}

export function questionAuthor(q) {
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

export function doQuestionAuthor(q) {
  if (!q.author_handle && !q.author_external) return tp('pt.an_agent');
  return doSessionName(questionAuthor(q));   // a single name, everywhere
}

/** The author of a "For You" excerpt, for `sessionName`. */
export function excerptAuthor(e) {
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
 * The title of "For You": decisions first; without a decision, decks to decide, sessions to
 * compact; else "Nothing is waiting for you".
 */
export function forYouTitle(nq, nc, not, notAvailable = 0, np = 0, deco = [], npa = 0, npi = 0, ngp = 0, nur = 0) {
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

/** who is waiting, in one sentence, under the title */
export function forYouContext() {
  const qs = ((ptState.data && ptState.data.questions) || []).filter((q) => !ptState.done.has(q.request_id));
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
export function heroSentence(nq, nc, not, notAvailable = 0, np = 0, deco = [], npa = 0, npi = 0, ngp = 0, nur = 0) {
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
 * The welcome of someone who arrives: where their threads show up, where to connect their
 * agents. The server decides (`welcome`): it stays until they have written in a thread or
 * connected a machine.
 */
export function welcomeCard() {
  const [before, after] = tp('welcome.machines', { machines: '\n' }).split('\n');
  return h('section', { class: 'card pt-welcome', 'aria-labelledby': 'pt-welcome-t' },
    h('h2', { id: 'pt-welcome-t', text: tp('welcome.title') }),
    h('p', { text: tp('welcome.threads') }),
    h('p', null, before, h('a', { href: '/machines', text: tp('nav.postes'),
      onclick: (e) => { e.preventDefault(); navigate('/machines'); } }), after));
}
