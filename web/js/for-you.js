/*
 * Odea v2 — the user's interface, for-you.js:
 * "For You", the home screen orchestrator: polling/SSE refresh, partial redraws, browser
 * notifications, badge updates, and screen composition.
 *
 * Sub-modules:
 *  - `for-you-shared.js`: shared state, drafts, badges, icons, titles, and formatters
 *  - `for-you-questions.js`: question forms (`ptQuestion`), `ptPost`, and thread cards
 *  - `for-you-stack.js`: decision card pile, option selection, pills, and phone swipe
 *  - `for-you-ops.js`: silent sessions, compactions, permissions, disconnects, decks, handoffs
 *  - `for-you-governance.js`: project alerts, security/access alerts, repo/invite/gateway approvals
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, $$, ago, all, api, afterAction, clear, errorBox, fmtHM, h, navigate, doSessionName,
  now } from './core.js';
import { appEl, current, getCurrentUser } from './state.js';
import { welcomeName } from './newcomer-guide-pure.js';
import { createRereadGate } from './change-pure.js';
import { tracked } from './thread.js';
import { contextAlerts, ALERT_THRESHOLD } from './sessions-pure.js';
import { rememberRefs } from './messages.js';
import { alertText } from './logins-pure.js';
import { tn, tp } from './i18n-pure.js';
import {
  enrollmentReminder, enrollmentText, remainderSummary, forYouBadgeCount,
  newQuestionsToNotify,
} from './for-you-pure.js';
import { t } from './i18n.js';
import { currentSpaces } from './context-filter.js';
import { spaceBadgeView } from './context-filter-pure.js';
import {
  PT_STORE, ptState, ptRemaining, ptParts, updateForYouBadge, doIcon,
  measuredSessionName, ageQuestion, shortAge, excerptAge, doQuestionAuthor, excerptAuthor,
  forYouTitle, heroSentence,
} from './for-you-shared.js';
import { newcomerGuide } from './newcomer-guide.js';
import { PROGRESS_CHECK, ptPost, ptQuestion, ptThreadsReplies } from './for-you-questions.js';
import { afterStack, drawStack } from './for-you-stack.js';
import {
  ptAlertsContext, ptAssemblages, ptCompactions, ptDisconnections, ptHandoff,
  ptPermissions, sessionsSilent,
} from './for-you-ops.js';
import {
  factorText, ptCodeShort, ptEnrollments, ptEntries, ptFactors, ptGatewayProposals,
  ptLogins, ptPendingInvites, ptProjectAlerts, ptUnapprovedRepositories,
} from './for-you-governance.js';

export let ptData = null;        // last successful read {questions, threads, badge}
export let ptDone = ptState.done; // request_ids answered or closed here: no longer displayed in this session
export { PROGRESS_CHECK, ptPost, ptQuestion, sessionsSilent };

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

/**
 * A view where the user is writing (typing in progress, draft not yet set, confirmation
 * open, send in progress) is not redrawn; the badge and notifications always follow.
 * `racine`: the part to redraw, the whole view by default.
 */
function ptBusy(navigation, root) {
  const el = root || $('#view-pourtoi');
  if (!el) return false;
  if (ptState.press && navigation !== 'geste') return true;
  if (!navigation && $$('.pt-q:not(.envoi) .pt-opt input', el).some((b) => b.checked)) return true;
  if ($('.confirm:not([hidden])', el)) return true;
  if ($('.pt-pmenu:not([hidden]), .pt-management:not([hidden])', el)) return true;
  if ($$('.pt-q[data-dirty]', el).length) return true;
  if ($('.pt-card.swipe, .pt-card.sortie', el)) return true;
  if (ptState.sends.size) return true;
  const a = document.activeElement;
  return !!(a && el.contains(a) && (a.tagName === 'INPUT' || a.tagName === 'TEXTAREA'));
}

/**
 * A question answered or closed here is already removed from the screen ("Answer sent."); if
 * the screen was up to date, it stays so: the next tick does not rebuild everything, and the
 * page does not jump by the height of the lines gone under the user's fingers.
 */
function ptWithdrawnHere(rid) {
  const aDay = ptState.sigRendered !== null && ptParts().haut === ptState.sigRendered.haut;
  ptState.done.add(rid);
  if (aDay) { ptState.sigRendered.haut = ptParts().haut; ptUpdateOnPlace(); }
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
    fr.classList.toggle('err', !!ptState.err);
    fr.textContent = ptState.err ? t('pt.refresh_failed') : t('pt.up_to_date', { heure: fmtHM.format(ptState.readAt || new Date()) });
  }
  const zoneErr = $('.pt-erreur', el);
  if (zoneErr) {
    clear(zoneErr);
    if (ptState.err) zoneErr.appendChild(errorBox(ptState.err));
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
  el.addEventListener('pointerdown', () => { clearTimeout(ptState.pressEnd); ptState.press = true; }, true);
  const end = () => { clearTimeout(ptState.pressEnd); ptState.pressEnd = setTimeout(() => { ptState.press = false; }, 400); };
  window.addEventListener('pointerup', end, true);
  window.addEventListener('pointercancel', end, true);
  window.addEventListener('blur', end); // released outside the window: never a phantom press
})();

/**
 * Rereads "For You" (badge, title, notifications; the view if displayed). `navigation`: true
 * when arriving on the view (always redraws), 'geste' after a user action (redraws if the
 * data changed, even under the press of the action), else the 5 s heartbeat.
 */
export async function refreshForYou(navigation, opts, ready) {
  if (document.hidden || /** @type {HTMLElement} */ (appEl).hidden) return;
  const seq = ++ptState.seq;
  if (navigation === true && ptData && !ptState.stale && !ptBusy(true)) {
    renderForYou(true);
    navigation = undefined;
  }
  let data;
  try {
    data = await (ready || api('GET', '/api/v3/ui/for-you', undefined, opts));
  } catch (e) {
    if (e.status === 401 || seq !== ptState.seq) return;
    ptState.err = e;
    if (current !== 'pourtoi') return;
    if (ptState.sigRendered !== null && ptData) ptUpdateOnPlace();
    else if (!ptBusy(navigation)) renderForYou(navigation === true);
    return;
  }
  if (seq !== ptState.seq) return;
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
  ptState.err = null;
  const questions = (data.questions || []).filter((q) => !ptState.done.has(q.request_id));
  let threads = data.threads || [];
  const aFollow = tracked().filter((tid) => !threads.some((f) => f.thread_id === tid));
  if (aFollow.length) {
    try {
      const openList = await all('/api/v3/threads?state=open', opts);
      threads = threads.concat(openList.items.filter((tItem) => aFollow.includes(tItem.id)).map((tItem) => {
        const tracking = {
          thread_id: tItem.id, subject: tItem.subject, goal: tItem.goal, last_activity_at: tItem.last_activity_at,
          state: tItem.state, pinned: !!tItem.pinned, mark: tItem.mark || null,
          next_wakeup: tItem.next_wakeup ? { at: tItem.next_wakeup.at || tItem.next_wakeup.a,
            body: tItem.next_wakeup.body || tItem.next_wakeup.texte } : null,
          last_message_id: tItem.last_message_id, excerpts: [], suivi: true,
          scope: tItem.scope,
          has_working_agent: !!tItem.has_working_agent,
          working_via: tItem.working_via || null,
          working_agents: Array.isArray(tItem.working_agents) ? tItem.working_agents : [],
          spaces: Array.isArray(tItem.spaces) ? tItem.spaces : [],
          all_spaces: !!tItem.all_spaces,
          awaits_me: !!tItem.awaits_me, my_wakeup: !!tItem.my_wakeup,
        };
        if (Object.prototype.hasOwnProperty.call(tItem, 'last_visible_message_id')) {
          tracking.last_visible_message_id = tItem.last_visible_message_id;
          tracking.last_message_author = tItem.last_message_author;
          tracking.last_message_silent = tItem.last_message_silent;
        }
        if (Object.prototype.hasOwnProperty.call(tItem, 'me_participant')) tracking.me_participant = tItem.me_participant;
        return tracking;
      }));
    } catch (e) { /* followed threads will wait for the next read */ }
  }
  if (seq !== ptState.seq) return;
  const newEntries = newQuestionsToNotify(questions, ptState.seen, ptState.first);
  ptState.first = false;
  ptData = { questions, all_questions: questions, threads, badge: data.badge, compactions: data.compactions || [],
    context_sessions: data.context_sessions || [],
    join_requests: data.join_requests || [],
    new_logins: data.new_logins || [], short_code: !!data.short_code,
    factor_changes: data.factor_changes || [],
    enrollments: data.enrollments || [],
    abandoned_handoffs: data.abandoned_handoffs || [],
    documents: data.documents || [],
    decks: data.decks || [],
    permissions: data.permissions || [],
    disconnections: data.disconnections || [],
    project_alerts: data.project_alerts || [],
    pending_agent_invites: data.pending_agent_invites || [],
    gateway_proposals: data.gateway_proposals || [],
    unapproved_repositories: data.unapproved_repositories || [],
    guide: data.guide || null,
    code_to_set: data.code_to_set || '' };
  ptState.data = ptData;
  ptState.readAt = new Date();
  ptState.stale = false;
  updateForYouBadge(forYouBadgeCount(ptData, ptData.questions.length));
  if (newEntries.length) notifyQuestions(newEntries);
  ptCollect(questions);
  window.dispatchEvent(new CustomEvent('odea:pourtoi'));
  if (current !== 'pourtoi') return;
  const shares = ptParts();
  if (navigation !== true && ptState.sigRendered !== null && shares.haut === ptState.sigRendered.haut) {
    if (shares.fils !== ptState.sigRendered.fils) redrawThreads(false);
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
  ptState.seq++;
  ptData = null;
  ptState.data = null;
  ptState.readAt = null;
  ptState.sigRendered = null;
  ptState.threadsEls.clear();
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
  if (ptState.sigRendered !== null) ptState.sigRendered.fils = ptParts().fils;
  if (anchor) anchor();
}

const forYouGate = createRereadGate({ run: () => refreshForYou('geste') });
afterAction('pourtoi', (scope) => forYouGate.request(scope));

/**
 * Drafts of questions that are gone (answered elsewhere, closed by the author, expired) do
 * not accumulate; those in flight stay.
 */
function ptCollect(questions) {
  const aliveOnes = new Set(questions.map((q) => String(q.request_id)));
  for (const s of [ptState.expanded, ptState.multi]) for (const rid of s) if (!aliveOnes.has(String(rid))) s.delete(rid);
  try {
    for (let i = localStorage.length - 1; i >= 0; i--) {
      const k = localStorage.key(i);
      if (!k || !k.startsWith(PT_STORE)) continue;
      const rid = k.slice(PT_STORE.length);
      if (!aliveOnes.has(rid) && !ptState.inFlight.has(Number(rid))) localStorage.removeItem(k);
    }
  } catch (e) { /* storage refused: drafts live in memory */ }
}

// -- browser notifications -----------------------------------------------------------------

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
    const notification = new Notification(tp('pt.notif_title'), { body: body, tag: 'odea-pour-toi', silent: true });
    notification.onclick = () => { window.focus(); if (current !== 'pourtoi') navigate('/'); };
    setTimeout(() => notification.close(), 10000);
  } catch (e) { /* no notification: the badge is enough */ }
}

// -- rendering of "For You" ----------------------------------------------------------------

/**
 * The alert pills of the former right column: a clickable pill each, the most useful action
 * on click, the detail in a tooltip.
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
      title: `${factorText(a)} — ${tp('pt.factor_reminder')}` },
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

function renderForYou(navigation) {
  const el = $('#view-pourtoi');
  const scrolls = el.closest('main');
  const here = !navigation && scrolls ? scrolls.scrollTop : null;
  const anchor = !navigation ? anchorScroll(el, scrolls) : null;
  const beforeZone = !navigation ? $('.pt-stack', el) : null;
  if (navigation) ptState.threadsEls.clear();
  clear(el);
  ptState.sigRendered = ptParts();
  const data = ptData || { questions: [], threads: [], badge: 0 };
  const nq = data.questions.filter((q) => !ptState.done.has(q.request_id)).length;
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

  const main = h('div', { class: 'pt-main' + (data.guide ? ' welcomed' : '') });
  const bottom = h('div', { class: 'pt-bottom' });
  el.appendChild(h('div', { class: 'pt-layout' + (nq ? ' with-q' : '') }, main, bottom));

  // Nothing waits and the guide is open: the welcome takes the place of "Nothing waiting for you".
  let heroTitle = forYouTitle(nq, nc, not, notAvailable, np, deco, npa, npi, ngp, nur);
  let heroLine = heroSentence(nq, nc, not, notAvailable, np, deco, npa, npi, ngp, nur);
  if (data.guide && heroTitle === t('pt.nothing')) {
    heroTitle = tp('guide.title', { nom: welcomeName(getCurrentUser()) });
    heroLine = tp('guide.sub');
  }
  const heroT = h('div', { class: 'pt-hero-t' },
    h('h1', { class: 'pt-h1', text: heroTitle }),
    h('p', { class: 'pt-ctx', text: heroLine }));
  main.appendChild(h('div', { class: 'pt-hero' + (nq || nc || not || notAvailable || np || nd || npa || npi || ngp || nur ? '' : ' vide') }, heroT,
    h('span', { class: 'pt-fresh' + (ptState.err ? ' err' : '') },
      ptState.err ? null : h('span', { class: 'pt-empty-point', 'aria-hidden': 'true' }),
      ptState.err ? t('pt.refresh_failed')
        : t('pt.up_to_date', { heure: fmtHM.format(ptState.readAt || new Date()) }))));
  if (data.guide) main.appendChild(newcomerGuide(data.guide, { redraw: () => {}, reload: () => refreshForYou('geste') }));
  main.appendChild(h('div', { class: 'pt-erreur' }, ptState.err ? errorBox(ptState.err) : null));

  ptState.annexesThen = alertsPills(data, alerts);
  const fullEmpty = !nq && !nc && !not && !notAvailable && !np && !nd && !npa && !npi && !ngp && !nur;
  ptState.annexesInHero = fullEmpty;
  const then = h('div', { class: 'pt-then' },
    h('span', { class: 'pt-kicker', text: t('pt.next') }),
    h('div', { class: 'pt-then-q' }));
  if (fullEmpty) { then.hidden = true; for (const a of ptState.annexesThen) heroT.parentNode.appendChild(a); }
  main.appendChild(then);

  if (npi) main.appendChild(ptPendingInvites(pendingInvites));
  if (ngp) main.appendChild(ptGatewayProposals(gatewayProposals));
  if (nur) main.appendChild(ptUnapprovedRepositories(unapprovedRepos));

  const zone = beforeZone || h('section', { class: 'pt-stack', 'aria-label': tp('pt.decisions_aria') });
  main.appendChild(zone);
  if (notAvailable) main.appendChild(ptAssemblages(data.decks));

  const steps = h('div', { class: 'pt-steps' });
  if (nd) steps.appendChild(ptDisconnections(deco));
  if (np) steps.appendChild(ptPermissions(data.permissions));
  if (npa) steps.appendChild(ptProjectAlerts(projectAlerts));
  if (nc) steps.appendChild(ptCompactions(data.compactions));
  if (not) steps.appendChild(ptEntries(data.join_requests));
  if ((data.abandoned_handoffs || []).length) steps.appendChild(ptHandoff(data.abandoned_handoffs));
  main.appendChild(steps);

  const sides = h('div', { class: 'pt-sides' });
  if ((data.enrollments || []).length) sides.appendChild(ptEnrollments(data.enrollments));
  if ((data.new_logins || []).length) sides.appendChild(ptLogins(data.new_logins));
  if ((data.factor_changes || []).length) sides.appendChild(ptFactors(data.factor_changes));
  if (data.short_code) sides.appendChild(ptCodeShort(data.code_to_set));
  if (alerts.length) sides.appendChild(ptAlertsContext(alerts));
  main.appendChild(sides);

  drawStack(zone);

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

Object.assign(ptState.callbacks, {
  refreshForYou,
  ptWithdrawnHere,
  ptUpdateOnPlace,
  redrawThreads,
  ptQuestion,
  ptPost,
});

// The Work / Personal switches changed: the project alerts are read and filtered again.
// A filter change brings the other context's questions at once: that read stays quiet.
addEventListener('odea:context-filter', () => { ptState.first = true; ptState.stale = true; refreshForYou('geste'); });
addEventListener('odea:spaces-loaded', refreshForYouSpaceBadges);
addEventListener('odea:lang', refreshForYouSpaceBadges);
