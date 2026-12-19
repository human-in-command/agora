/*
 * Odea v2 — the user's interface, thread.js:
 * Open-thread screen orchestrator: loading (`loadThread`), anchor jumping (`jumpToMessage`),
 * pinned message stream, thread fingerprints, and all 20 preserved public exports.
 * Preferences/marks, right-rail cards, action panels, composer, and live heartbeat/bubbles
 * live in sibling `thread-*.js` modules.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, $$, afterAction, api, clear, clearTints, errorBox, h, ifText,
  navigate, signal } from './core.js';
import { createRaceTokens } from './core-pure.js';
import { accessLabel } from './access-pure.js';
import { anchorFromHash, oldestThreadMessageId, sameThreadAnchorAction } from './anchor-pure.js';
import { loadDocuments } from './documents.js';
import { goalCardSig } from './goal-pure.js';
import { tp } from './i18n-pure.js';
import { clearMsgsById, loadMessages, msgsById, recordParticipation, renderMermaid } from './messages.js';
import { atBottom, isHidden, newOnesLabel, visibilityLine, whoLabel } from './one-to-one-thread-pure.js';
import { peopleCard, readListening } from './participants.js';
import { readHumanSecretsThread, setHumanSecretsThread, threadSecretsZone } from './secret.js';
import { threadId } from './state.js';
import { panelGateway } from './thread-gateway.js';
import { readPermissionsThread, setPermissionsThread, threadPermissionsZone } from './thread-permission.js';
import { compose, prepareAnswerImage } from './thread-composer.js';
import { createThreadLive } from './thread-live.js';
import { actionsMenu, backButton, closePanel, closingBanner, goalPanel, joinChip,
  openToTeamPanel, panelAccess, renamePanel, reopenPanel } from './thread-panels.js';
import {
  accessPill,
  foldedSection,
  ic,
  isTracking,
  iTakePart,
  keepThread,
  markRead,
  markSeen,
  newPill,
  pin,
  scopePill,
  sectionHeader,
  setHuman,
  threadDraft,
  threadEssence,
  threadTagsHead,
  threadTagsSig,
  threadWithoutAgent,
  toggleTracking,
  tracked,
  unreadThread,
  waitingLine,
} from './thread-prefs.js';
import {
  cardWakeups,
  closeRail,
  decisionsBlock,
  goalCard,
  guestsBadge,
  onPhone,
  openRail,
  railIdent,
  showAtRail,
  threadFacts,
  wakeupBannerOf,
  wakeupPillOf,
} from './thread-rail.js';

export {
  accessPill,
  foldedSection,
  isTracking,
  iTakePart,
  keepThread,
  markRead,
  newPill,
  pin,
  prepareAnswerImage,
  scopePill,
  sectionHeader,
  setHuman,
  threadDraft,
  threadWithoutAgent,
  tracked,
  unreadThread,
  waitingLine,
};

let trackingThread = null;

function syncOpenThreadTags() {
  const f = trackingThread;
  if (!f || !f.thread) return;
  const t = f.thread;
  const sigTags = threadTagsSig(t);
  const tags = $('.head-tags', f.col);
  if (tags && tags.dataset.sig !== sigTags) {
    tags.replaceWith(threadTagsHead(t, { skipScope: true }));
  }
  const tagsRail = $('.rail-ident .head-tags', f.rail);
  if (tagsRail && tagsRail.dataset.sig !== sigTags) {
    tagsRail.replaceWith(threadTagsHead(t));
  }
}

addEventListener('odea:spaces-loaded', syncOpenThreadTags);
addEventListener('odea:lang', syncOpenThreadTags);

// -- message stream pinning & anchor jumping ----------------------------------------------

let streamObs = null;

function goAtBottom(stream, soft) {
  stream.__colle = true;
  stream.scrollTo({ top: stream.scrollHeight, behavior: soft ? 'smooth' : 'auto' });
}

function signalFresh(fresh, k) {
  fresh.__n = (fresh.__n || 0) + k;
  ifText($('.flux-neuf-t', fresh), newOnesLabel(fresh.__n));
  fresh.hidden = false;
}

function hideFresh(fresh) { fresh.__n = 0; fresh.hidden = true; }

function followStream(stream, msgs, fresh) {
  if (streamObs) streamObs.disconnect();
  stream.addEventListener('scroll', () => {
    stream.__colle = atBottom(stream.scrollTop, stream.clientHeight, stream.scrollHeight);
    if (stream.__colle) hideFresh(fresh);
  }, { passive: true });
  if (typeof ResizeObserver === 'undefined') { streamObs = null; return; }
  streamObs = new ResizeObserver(() => { if (stream.__colle && stream.isConnected) stream.scrollTop = stream.scrollHeight; });
  streamObs.observe(msgs);
  streamObs.observe(stream);
}

function skipA(el, soft) {
  if (!el) return;
  const action = soft === false ? 'auto' : 'smooth';
  let p = el.parentElement;
  while (p && !(/(auto|scroll)/.test(getComputedStyle(p).overflowY) && p.scrollHeight > p.clientHeight)) p = p.parentElement;
  if (!p) { el.style.scrollMarginTop = '8px'; el.scrollIntoView({ block: 'start', behavior: action }); return; }
  if (p.classList.contains('thread-stream')) p.__colle = false;
  p.scrollTo({ top: p.scrollTop + el.getBoundingClientRect().top - p.getBoundingClientRect().top - 8, behavior: action });
}

/**
 * A link to the open thread itself (`[[thread:N]]` written in it, clicked again or not): the
 * stream goes to its latest message, which is flashed briefly, on each click.
 */
addEventListener('odea:thread-reveal', () => {
  const f = trackingThread;
  if (!f) return;
  goAtBottom(f.flux, true);
  const last = [...f.box.querySelectorAll('[data-mid]')].pop();
  if (!last) return;
  last.classList.remove('ancre');
  void last.offsetWidth;
  last.classList.add('ancre');
  setTimeout(() => last.classList.remove('ancre'), 2600);
});

function highlightAnchor(el, soft) {
  skipA(el, soft);
  el.classList.remove('ancre');
  void el.offsetWidth;
  el.classList.add('ancre');
  setTimeout(() => el.classList.remove('ancre'), 2600);
}

/** Jumps to message `anchor` inside an already-open thread `id`. */
export async function jumpToMessage(id, anchor) {
  const f = trackingThread;
  if (!f || f.id !== id) { loadThread(id); return; }
  let el = f.box.querySelector(`[data-mid="${anchor}"]`);
  const loadMoreBtn = f.box.querySelector(':scope > .load-more');
  const oldestLoadedId = oldestThreadMessageId(/** @type {any} */ (msgsById.values()), id);
  const action = sameThreadAnchorAction({ inDom: !!el, anchor, oldestLoadedId, hasMore: !!loadMoreBtn });
  if (action === 'scroll') {
    highlightAnchor(el, true);
    return;
  }
  if (action === 'load_earlier') {
    const found = await loadMessages({ id, last_message_id: oldestLoadedId }, f.box, oldestLoadedId, anchor, () => trackingThread !== f);
    if (trackingThread !== f) return;
    el = found ? f.box.querySelector(`[data-mid="${anchor}"]`) : null;
    if (el) {
      highlightAnchor(el, true);
      return;
    }
  }
  const note = h('div', { class: 'copy-notice refus', role: 'status', text: tp('fil.message_not_found') });
  document.body.appendChild(note);
  setTimeout(() => note.remove(), 3500);
}

// -- thread fingerprints & open-thread rendering ------------------------------------------

function threadStruct(t) {
  return `${t.state}|${iTakePart(t) ? 1 : 0}|${t.team_visibility || ''}`;
}

function threadParticipantsSig(t, codes) {
  return JSON.stringify([
    (t.participants || []).map((p) => [p.handle, p.name, p.machine, p.agent_type,
      p.repo, p.session_id, p.session_code, p.session_role, p.role, p.warning_code,
      p.launch, p.model, p.effort, p.level, p.requested_level, p.takeover_of,
      p.metrics ? [p.metrics.state, p.metrics.percent, p.metrics.context_used,
        p.metrics.in_turn, p.metrics.stale, p.metrics.value_stale] : null]),
    (t.pending_invites || []).map((i) => [i.id, i.target_agent_id, i.target_agent_name,
      i.owner_user_id, i.owner_name, i.requester_handle, !!i.can_decide]),
    [...codes].map(([handle, set]) => [handle, [...set].sort()]),
  ]);
}

function codesSessions() {
  const codes = new Map();
  for (const m of msgsById.values()) {
    const a = m.author;
    if (a && a.session_code) {
      if (!codes.has(a.handle)) codes.set(a.handle, new Set());
      codes.get(a.handle).add(a.session_code);
    }
  }
  return codes;
}

const threadLoadingRace = createRaceTokens();

const { followQuestions, followThread } = createThreadLive({
  getTrackingThread: () => trackingThread,
  loadThread: (id, keep) => loadThread(id, keep),
  syncOpenThreadTags,
  threadStruct,
  threadParticipantsSig,
  codesSessions,
  goAtBottom,
  signalFresh,
  skipA,
});

export { followThread };

export async function loadThread(id, keep) {
  const isStale = threadLoadingRace.nouveau(id);
  const stale = () => isStale(threadId);
  const main = $('#thread-main');
  $$('.thread-item').forEach((b) => b.classList.toggle('sel', b.dataset.id === String(id)));
  const same = !!keep && main.dataset.tid === String(id);
  const appScrolls = $('#app > main');
  const streamOld = same ? $('.thread-stream', main) : null;
  const railOld = same ? $('.thread-rail', main) : null;
  const tops = same ? { app: appScrolls ? appScrolls.scrollTop : 0, main: main.scrollTop,
    flux: streamOld ? streamOld.scrollTop : 0, bas: !streamOld || streamOld.__colle !== false,
    rail: railOld ? railOld.scrollTop : 0 } : null;
  if (!main.firstChild) main.appendChild(h('div', { class: 'empty', text: tp('common.loading') }));
  if (!same) main.classList.add('chargement');
  let t;
  try {
    t = await api('GET', `/api/v3/threads/${id}`);
  } catch (e) {
    if (stale()) return;
    main.classList.remove('chargement');
    if (e.status !== 401) { delete main.dataset.tid; clear(main).append(backButton(), errorBox(e)); }
    return;
  }
  if (stale()) return;
  if (t && t.id && Number(t.id) !== Number(id)) {
    const prefix = `/threads/${id}`;
    const p = location.pathname;
    if (p === prefix || p.startsWith(prefix + '/')) {
      navigate(`/threads/${t.id}${p.slice(prefix.length)}${location.search}${location.hash}`, true);
      return;
    }
  }
  clearMsgsById();
  clearTints(t.tints);
  trackingThread = null;
  const target = main;
  const main2 = document.createDocumentFragment();
  const col = h('div', { class: 'thread-col' });
  const rail = h('aside', { class: 'thread-rail', 'aria-label': tp('fil.rail_aria') });
  const veil = h('div', { class: 'rail-veil', hidden: true, onclick: () => closeRail(rail, true) });
  rail.__voile = veil;
  main2.append(col, rail, veil);
  const closing = t.state === 'open' ? closePanel(t) : null;
  const reopening = t.state === 'closed' ? reopenPanel(t) : null;
  const renaming = t.state !== 'archived' ? renamePanel(t) : null;
  const access = accessLabel(t) ? panelAccess(t) : null;
  const gateway = t.state === 'open' && iTakePart(t) ? panelGateway(t) : null;
  const butSet = t.state !== 'archived' ? goalPanel(t) : null;
  const join = joinChip(t, col);
  const openTeam = isHidden(t) && t.state !== 'archived' ? openToTeamPanel(t) : null;
  const follow = !iTakePart(t)
    ? (() => {
      const b = h('button', { class: 'chip' + (isTracking(id) ? ' on' : ''), type: 'button',
        text: isTracking(id) ? tp('fil.following') : tp('fil.follow'),
        title: tp('fil.follow_tip') });
      b.addEventListener('click', () => {
        toggleTracking(id);
        b.classList.toggle('on', isTracking(id));
        b.textContent = isTracking(id) ? tp('fil.following') : tp('fil.follow');
        signal({ pourtoi: true });
      });
      return b;
    })() : null;
  rail.__sautQui = h('button', { class: 'rail-jump th-who', type: 'button',
    title: tp('fil.participants_tip'),
    onclick: () => showAtRail(rail, '.thread-people') },
  ic('qui'), h('span', { class: 'th-qui-n', text: whoLabel((t.participants || []).length) }));
  rail.__sautDocs = h('button', { class: 'rail-jump th-docs', type: 'button', hidden: true,
    title: tp('fil.docs_tip'),
    onclick: () => showAtRail(rail, '.thread-docs') });
  const menu = actionsMenu(id, rail, [renaming, access, gateway, closing, reopening]);
  col.appendChild(h('div', { class: 'thread-head' },
    h('div', { class: 'th-line' },
      backButton(),
      h('h1', { class: 'thread-title', text: t.subject,
        onclick: () => { if (onPhone()) { openRail(rail); rail.scrollTop = 0; } } }),
      scopePill(t),
      wakeupPillOf(t, rail),
      join || follow ? h('span', { class: 'th-actions' }, join, follow) : null,
      menu.el),
    h('div', { class: 'th-under' },
      rail.__sautQui,
      guestsBadge(t, gateway),
      threadTagsHead(t, { skipScope: true }),
      h('span', { class: 'thread-essence', text: threadEssence(t) }),
      rail.__sautDocs),
    isHidden(t) ? h('p', { class: 'thread-vis' },
      h('span', { text: visibilityLine(t) }),
      openTeam ? ' · ' : null, openTeam ? openTeam.bouton : null) : null));
  const wakeupBanner = wakeupBannerOf(t, rail);
  if (wakeupBanner) col.appendChild(wakeupBanner);
  if (openTeam) col.appendChild(openTeam.panneau);
  if (renaming) col.appendChild(renaming.panneau);
  if (access) col.appendChild(access.panneau);
  if (gateway) col.appendChild(gateway.panneau);
  if (butSet) col.appendChild(butSet.panneau);
  if (closing) col.appendChild(closing.panneau);
  if (reopening) col.appendChild(reopening.panneau);
  const banner = closingBanner(t);
  if (banner) col.appendChild(banner);
  rail.appendChild(h('div', { class: 'rail-head' },
    h('span', { class: 'rail-handle', 'aria-hidden': 'true' }),
    h('span', { class: 'rail-title', text: tp('fil.the_thread') }),
    h('button', { class: 'rail-close', type: 'button', 'aria-label': tp('fil.close_panel'), title: tp('fil.close_panel'),
      onclick: () => closeRail(rail, true) }, ic('croix'))));
  rail.appendChild(railIdent(t, rail, openTeam));
  const goal = goalCard(t, butSet ? butSet.bouton : null);
  if (goal) { goal.dataset.sig = goalCardSig(t); rail.appendChild(goal); }
  rail.appendChild(peopleCard(t));
  const decReg = decisionsBlock(t);
  rail.appendChild(h('div', { class: 'card thread-tracking' },
    cardWakeups(t), decReg, threadFacts(t)));
  rail.appendChild(menu.gestes);
  loadDocuments(rail, t);
  const human = iTakePart(t);
  const stream = h('div', { class: 'thread-stream' });
  const msgs = h('div', { class: 'messages' });
  stream.appendChild(msgs);
  const bubbles = h('div', { class: 'q-bubbles', 'aria-label': tp('fil.questions_aria') });
  const fresh = h('button', { class: 'stream-fresh', type: 'button', hidden: true,
    onclick: () => { hideFresh(fresh); goAtBottom(stream, true); } }, ic('bas'), h('span', { class: 'flux-neuf-t' }));
  stream.appendChild(fresh);
  col.appendChild(stream);
  col.appendChild(bubbles);
  const perms = threadPermissionsZone();
  col.appendChild(perms);
  readPermissionsThread(id).then((items) => { if (!stale()) setPermissionsThread(perms, items); });
  const secretsZone = threadSecretsZone();
  col.appendChild(secretsZone);
  readHumanSecretsThread(id).then((items) => { if (!stale()) setHumanSecretsThread(secretsZone, id, items); });
  const input = human && t.state === 'open'
    ? compose(t, { getTrackingThread: () => trackingThread, goAtBottom })
    : null;
  if (input) { col.appendChild(input); col.classList.add('written'); }
  col.classList.toggle('without-agent', threadWithoutAgent(t));
  const anchor = keep ? null : anchorFromHash(location.hash);
  recordParticipation(t.id, human, t.state === 'open');
  await loadMessages(t, msgs, null, anchor, stale, !!(tops && !tops.bas));
  if (stale()) return;
  trackingThread = { id, thread: t, col, box: msgs, flux: stream, neuf: fresh, rail, acces: access, gateway, perms, secrets: secretsZone, bulles: bubbles, apres: t.last_message_id || 0, struct: threadStruct(t) };
  markSeen(id, t.last_message_id);
  const card = $(`.thread-item[data-id="${id}"] .nouveau`);
  if (card) card.remove();
  clear(target).appendChild(main2);
  target.dataset.tid = String(id);
  target.classList.remove('chargement');
  renderMermaid();
  if (appScrolls) appScrolls.scrollTop = tops ? tops.app : 0;
  target.scrollTop = tops ? tops.main : 0;
  if (tops) rail.scrollTop = tops.rail;
  if (input) input.__ajuster();
  followStream(stream, msgs, fresh);
  followQuestions(trackingThread);
  if (tops && !tops.bas) { stream.__colle = false; stream.scrollTop = tops.flux; }
  else if (!anchor) goAtBottom(stream);
  if (anchor) {
    const el = msgs.querySelector(`[data-mid="${anchor}"]`);
    if (el) {
      skipA(el, false);
      el.classList.add('ancre');
      setTimeout(() => el.classList.remove('ancre'), 2600);
    } else {
      msgs.insertBefore(h('div', { class: 'faint msg-anchor-rat', role: 'status',
        text: tp('fil.message_not_found') }), msgs.firstChild);
      goAtBottom(stream);
    }
  }
  const previousOne = $('.thread-people', rail);
  if (previousOne) {
    const codesInit = codesSessions();
    const neuPeople = peopleCard(t, codesInit);
    neuPeople.dataset.sig = threadParticipantsSig(t, codesInit);
    previousOne.replaceWith(neuPeople);
  }
  readListening();
}

afterAction('fil', () => followThread(true));

addEventListener('odea:masques', (ev) => {
  const { tid } = /** @type {CustomEvent} */ (ev).detail || {};
  if (tid && tid === threadId) loadThread(tid, true);
});
