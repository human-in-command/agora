/*
 * Agora v2 — the user's interface, thread.js:
 * an open thread: header, following and refresh, composer, close, reopen, rename, join, goal
 * and steps, detail and decisions.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, $$, ago, all, api, afterAction, clear, DECISION_KIND, errorBox, fmtHM, h, navigate, HUMAN_TYPE, humanAgent,
  doSessionName, sessionNameEl, TIER, signal, tag, ifText, THREAD_STATE, clearTints, when } from './core.js';
import { createGuard, createRaceTokens, POLL_DELAY_MS } from './core-pure.js';
import { readActivity } from './activity.js';
import { busy, current, threadId } from './state.js';
import { accessAction, accessBody, accessTooltip, accessLabel } from './access-pure.js';
import { anchorFromHash, oldestThreadMessageId, sameThreadAnchorAction } from './anchor-pure.js';
import { questionBubbles, stickAfterNewMessages, bubbleLabel } from './question-bubble-pure.js';
import { ptData, ptDone, ptPost, ptQuestion } from './for-you.js';
import { presetsPanel } from './presets-ui.js';
import { classifyPollMessages, createLocalMessage, shortcutFor, shortcutRow, rowSignature, clearDraftAfter } from './shortcuts-pure.js';
import { t as tr } from './i18n.js';
import { localizeServerText, tn, tp } from './i18n-pure.js';
import { lengthWarning, forAgents, forTargets, forPicker, forValue, presetsBus,
  loadPresets, zoneEmojis } from './composer.js';
import { readListening, updateGuestsOfThread, updateMarksListening, peopleCard, orphelinesEndPropose } from './participants.js';
import { loadDocuments, readWorksRail, setDocuments } from './documents.js';
import { onAnswer } from './viewer.js';
import { addMessage, authorName, deliveryEl, loadMessages, messageEl, msgsById, recordParticipation, hiddenParam, renderMermaid, clearMsgsById, rememberMessagePageRefs } from './messages.js';
import { followReactions } from './reactions.js';
import { wireRepo, attachmentsZone } from './attachments.js';
import { pendingAttachments, readableSize, SIZE_MAX } from './attachments-pure.js';
import { readHumanSecretsThread, setHumanSecretsThread, stateSecretEl, threadSecretsZone, zoneSecret } from './secret.js';
import { atBottom, isHidden, guestsLabel, newOnesLabel, openLabel, whoLabel, visibilityLine, splitThreadDecisions } from './one-to-one-thread-pure.js';
import { sinceDays, isNew, isFolded, clickGesture, brandItems, brandOf, MARKS, NOTE_MAX, seenAfterReading } from './thread-sections-pure.js';
import { goalStaleLine, canConfirmGoal, goalCardSig } from './goal-pure.js';
import { wakeupLine, terminatedLine, setBy, cardSummary, wakeupsSig } from './wakeups-pure.js';
import { dateTime, sortActiveWakeups } from './wakeups-display-pure.js';
import { wakeupsBanner, clockIcon, threadPill } from './wakeups-display.js';
import { formWakeup } from './wakeups-ui.js';
import { linesToReread } from './decks-pure.js';
import { withQuote, excerpt, passageOf, resolveReplyTarget, quickReplyState } from './quote-pure.js';
import { readPermissionsThread, setPermissionsThread, threadPermissionsZone } from './thread-permission.js';
import { panelGateway } from './thread-gateway.js';
import { sketchZone } from './sketch.js';
import { currentSpaces } from './context-filter.js';
import { spaceBadgeView, spacesCatalogSig } from './context-filter-pure.js';

/** Quiet space badge in the open thread meta bar (1A): resolved labels or dashed "Tous"/"All". */
function spaceHeadPill(t) {
  const badge = spaceBadgeView(t, 'thread-head', currentSpaces());
  if (!badge) return null;
  return h('span', {
    class: 'tag space-tag' + (badge.isAll ? ' is-all' : ''),
    title: badge.tooltip,
    text: badge.label,
  });
}

function threadTagsSig(t) {
  const sp = Array.isArray(t.spaces) ? t.spaces.join(',') : '';
  return `${t.state}|${t.tier}|${t.type}|${t.scope}|${t.team_id}|${t.access}|${t.access_editable}|${t.access_reason}|${sp}|${!!t.all_spaces}|${spacesCatalogSig(currentSpaces())}|${tr('threads.tag_open_access')}`;
}

/**
 * The tags under the thread title, factored out: the poll rebuilds this line when its
 * fingerprint changes, without touching the rest of the header (the panels live there).
 */
function threadTagsHead(t, opts) {
  const el = h('div', { class: 'head-tags' },
    // No type tag and no freshness tier badge: the relative activity text already says it.
    t.state !== 'open' ? tag(tr('threads.state_' + t.state) || THREAD_STATE[t.state] || t.state) : null,
    opts && opts.skipScope ? null : scopePill(t),
    accessPill(t),
    h('span', { class: 'mono', text: `#${t.id}` }),
    spaceHeadPill(t));
  el.dataset.sig = threadTagsSig(t);
  return el;
}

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

addEventListener('agora:spaces-loaded', syncOpenThreadTags);
addEventListener('agora:lang', syncOpenThreadTags);

/** Whether a thread belongs to a team (by scope or team_id). */
function isTeamThread(t) {
  return !!(t && (t.scope === 'team' || t.team_id != null));
}

/** Human-readable team scope label ("Team · <name>" or "Team"). */
function teamScopeLabel(t) {
  const eq = (t && t.team) || {};
  const name = eq.name || (t && t.team_name) || '';
  return name ? tr('threads.team_badge', { nom: name }) : tr('threads.tag_team');
}

/**
 * The access pill, "Libre" or "Sur invitation", with a tooltip of what it means (and why
 * access does not change); nothing if the server does not tell the access or if the thread
 * belongs to a team (which shows its team scope badge instead).
 */
export function accessPill(t) {
  if (isTeamThread(t)) return null;
  const lib = accessLabel(t);
  if (!lib) return null;
  const txt = t.access === 'free' ? tr('threads.tag_open_access') : tr('threads.tag_invite_access');
  return tag(txt, 'acces', accessTooltip(t));
}

/**
 * The scope pill of a shared thread; nothing for a personal thread. It says its organization
 * and team ("Équipe" alone when their names are not readable).
 */
export function scopePill(t) {
  if (!isTeamThread(t)) return null;
  const eq = t.team || {};
  const name = eq.name || t.team_name || '';
  const org = eq.organization || t.organization_name || '';
  const place = [org, name].filter(Boolean).join(' › ');
  const label = teamScopeLabel(t);
  return tag(label, 'equipe th-team-pill',
    place ? tr('threads.team_tip', { lieu: place }) : tr('threads.team_tip_bare'));
}

/**
 * A thread without agents (humans among themselves): neither agent shortcuts above the
 * composer, nor "waiting" under its messages; they come back as soon as an agent enters the
 * thread.
 */
export function threadWithoutAgent(t) {
  return !(t.participants || []).some((p) => p.agent_type !== HUMAN_TYPE);
}

/**
 * Is my row in the thread? A personal thread: a human takes part in it (mine, by
 * construction). A team thread: the server says whether it is MY row, since other members
 * take part without me being in it.
 */
export function iTakePart(t) {
  if (t.scope === 'team') return !!t.me_participant;
  return (t.participants || []).some((p) => p.agent_type === HUMAN_TYPE);
}

/**
 * "active …" in the line under the title (the creation is in Thread details, participants
 * have their link on the same line).
 */
function threadEssence(t) {
  return tr('time.active_ago', { ago: ago(t.last_activity_at) });
}

// -- open thread icons, line style (24 × 24)
// --------------------------------------------------
const STROKES = {
  retour: ['m15 6-6 6 6 6'],
  points: ['M5 12h.01M12 12h.01M19 12h.01'],
  plus: ['M12 5v14M5 12h14'],
  envoi: ['M12 19V5M6 11l6-6 6 6'],
  qui: ['M9 5.8a3.2 3.2 0 1 1 0 6.4 3.2 3.2 0 0 1 0-6.4Z',
    'M3 19c.9-3 3.2-4.5 6-4.5s5.1 1.5 6 4.5M16 6.5a3 3 0 0 1 0 5.6M18 14.8c1.4.6 2.4 2 3 4.2'],
  reveil: ['M12 6a7 7 0 1 1 0 14 7 7 0 0 1 0-14Z', 'M12 9.5V13l2.5 2M5 4 2.5 6.5M19 4l2.5 2.5'],
  balance: ['M12 4v16M7 20h10M5 8h14M5 8l-2.5 6a3 3 0 0 0 5 0zM19 8l-2.5 6a3 3 0 0 0 5 0z'],
  info: ['M12 3a9 9 0 1 1 0 18 9 9 0 0 1 0-18Z', 'M12 11v6M12 7.5v.5'],
  eclair: ['M13 3 5 14h6l-1 7 8-11h-6z'],
  bas: ['m6 9 6 6 6-6'],
  croix: ['M6 6l12 12M18 6 6 18'],
  // The overlay of the enlarged drop zone: an arrow going up, a receptacle (the same drawing
  // as the block screen, decks-screen.js).
  ajout: ['M12 21V4', 'M6.5 9.5 12 4l5.5 5.5', 'M4.5 16v4h15v-4'],
};
function ic(name) {
  const NS = 'http://www.w3.org/2000/svg';
  const svg = document.createElementNS(NS, 'svg');
  for (const [k, v] of [['viewBox', '0 0 24 24'], ['width', '16'], ['height', '16'],
    ['aria-hidden', 'true'], ['class', `ic ic-${name}`]]) svg.setAttribute(k, v);
  for (const d of STROKES[name]) {
    const p = document.createElementNS(NS, 'path');
    for (const [k, v] of [['d', d], ['fill', 'none'], ['stroke', 'currentColor'],
      ['stroke-width', name === 'points' ? '2.6' : '1.7'], ['stroke-linecap', 'round'],
      ['stroke-linejoin', 'round']]) p.setAttribute(k, v);
    svg.appendChild(p);
  }
  return svg;
}

// -- the right column as a sheet, below 1200 px
// -----------------------------------------------
//
// Above, it is to the right of the messages. Below (and on a phone), ⋯ and the header links
// open it over the thread; an overlay, Escape or "Fermer" close it.
const SHEET_IN_RAIL = '(max-width: 1199px)';
function sheetInRail() { return matchMedia(SHEET_IN_RAIL).matches; }
// The phone width (agora.css, `max-width: 640px`).
function onPhone() { return matchMedia('(max-width: 640px)').matches; }

/**
 * At the top of the "Le fil" drawer, what the phone header no longer shows: the whole title,
 * tags and number, activity, visibility of a hidden thread (and "Ouvrir à …", relayed). CSS
 * only shows it on phones: above, the header already carries all of it.
 */
function railIdent(t, rail, openTeam) {
  const tags = threadTagsHead(t);
  return h('div', { class: 'rail-ident' },
    h('h2', { class: 'rail-ident-title', text: t.subject }),
    h('div', { class: 'rail-ident-under' }, tags, h('span', { class: 'rail-ident-act', text: threadEssence(t) })),
    isHidden(t) ? h('p', { class: 'rail-ident-vis' }, h('span', { text: visibilityLine(t) }),
      openTeam ? h('button', { class: 'link', type: 'button', text: openTeam.bouton.textContent,
        onclick: () => { closeRail(rail); openTeam.bouton.click(); } }) : null) : null);
}
function openRail(rail) {
  if (rail.classList.contains('ouvert')) return;
  rail.classList.add('ouvert');
  if (rail.__voile) rail.__voile.hidden = false;
  const close = $('.rail-close', rail);
  if (close) close.focus({ preventScroll: true });
}
function closeRail(rail, renderFocus) {
  if (!rail || !rail.classList.contains('ouvert')) return;
  rail.classList.remove('ouvert');
  if (rail.__voile) rail.__voile.hidden = true;
  if (renderFocus && rail.__menuBtn && rail.__menuBtn.isConnected) rail.__menuBtn.focus();
}
/**
 * Shows a card of the right column (`sel`): the sheet opens if needed, the column scrolls to
 * the card, which lights up for a moment.
 */
function showAtRail(rail, sel) {
  if (sheetInRail()) openRail(rail);
  const card = $(sel, rail);
  if (!card) return;
  requestAnimationFrame(() => {
    rail.scrollTo({ top: rail.scrollTop + card.getBoundingClientRect().top - rail.getBoundingClientRect().top - 8,
      behavior: 'smooth' });
    card.classList.add('targeted');
    setTimeout(() => card.classList.remove('targeted'), 1400);
  });
}

// -- the message window, pinned to the bottom
// --------------------------------------------------
//
// The thread opens at the end. While one reads the end, what makes it grow (an arriving
// message, a loading image, a rendered diagram) keeps it in sight; whoever scrolls up to
// read is not moved, and "Nouveaux messages" brings them back down.
let streamObs = null;
function goAtBottom(stream, soft) {
  stream.__colle = true;
  stream.scrollTo({ top: stream.scrollHeight, behavior: soft ? 'smooth' : 'auto' });
}
/**
 * "N nouveaux messages ↓": the count of what arrived in front of someone reading higher up.
 */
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

/** The unusual closing banner, if there is one. */
function closingBanner(t) {
  if (t.closed_by_creator === false) return closedByOther(t);
  if (t.closed_reason === 'operator') return closedByOperator(t);
  return null;
}

/**
 * Brings an element to the top of the scrolling window: scrollIntoView also slid the parent
 * containers, header and list included. `doux` false: no animation, so a message anchor is
 * there from opening, it does not slide in front of the eyes. The composer is at the bottom,
 * outside the message window.
 */
function skipA(el, soft) {
  if (!el) return;
  const action = soft === false ? 'auto' : 'smooth';
  let p = el.parentElement;
  while (p && !(/(auto|scroll)/.test(getComputedStyle(p).overflowY) && p.scrollHeight > p.clientHeight)) p = p.parentElement;
  if (!p) { el.style.scrollMarginTop = '8px'; el.scrollIntoView({ block: 'start', behavior: action }); return; }
  if (p.classList.contains('thread-stream')) p.__colle = false;
  p.scrollTo({ top: p.scrollTop + el.getBoundingClientRect().top - p.getBoundingClientRect().top - 8, behavior: action });
}

function highlightAnchor(el, soft) {
  skipA(el, soft);
  el.classList.remove('ancre');
  void el.offsetWidth;
  el.classList.add('ancre');
  setTimeout(() => el.classList.remove('ancre'), 2600);
}

/**
 * Jumps to message `anchor` inside an already-open thread `id`: scrolls and highlights
 * immediately if mounted, loads earlier pages up to it if needed, or shows a discreet
 * notice if unreachable.
 */
export async function jumpToMessage(id, anchor) {
  const f = trackingThread;
  if (!f || f.id !== id) { loadThread(id); return; }
  let el = f.box.querySelector(`[data-mid="${anchor}"]`);
  const loadMoreBtn = f.box.querySelector(':scope > .load-more');
  const oldestLoadedId = oldestThreadMessageId(msgsById.values(), id);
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

/**
 * The structure fingerprint of the sheet: what decides the presence of the composer, the
 * Close button and the panels (thread state, presence of the human). Changed at a tick: the
 * whole sheet redraws.
 */
function threadStruct(t) {
  // Opened to the team by someone else, the sheet redraws.
  return `${t.state}|${iTakePart(t) ? 1 : 0}|${t.team_visibility || ''}`;
}

function threadParticipantsSig(t, codes) {
  return JSON.stringify([
    (t.participants || []).map((p) => [p.handle, p.name, p.machine, p.agent_type,
      p.repo, p.session_id, p.session_code, p.session_role, p.role, p.warning,
      p.launch, p.model, p.effort, p.level, p.requested_level, p.takeover_of,
      p.metrics ? [p.metrics.state, p.metrics.percent, p.metrics.context_used,
        p.metrics.in_turn, p.metrics.stale, p.metrics.value_stale] : null]),
    (t.pending_invites || []).map((i) => [i.id, i.target_agent_id, i.target_agent_name,
      i.owner_user_id, i.owner_name, i.requester_handle, !!i.can_decide]),
    [...codes].map(([handle, set]) => [handle, [...set].sort()]),
  ]);
}

/**
 * The codes of the sessions that have spoken in the thread, by handle: the participants card
 * shows them (telling apart two sessions of the same agent in the same repository). Factored
 * out: the poll recomputes as messages arrive.
 */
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

export async function loadThread(id, keep) {
  const isStale = threadLoadingRace.nouveau(id);
  const stale = () => isStale(threadId);
  const main = $('#thread-main');
  $$('.thread-item').forEach((b) => b.classList.toggle('sel', b.dataset.id === String(id)));
  // `garder`: the SAME thread reread because its structure changed (closed, reopened,
  // joined, left) does not fade and keeps its scroll height; a thread being opened opens at
  // the top.
  const same = !!keep && main.dataset.tid === String(id);
  const appScrolls = $('#app > main');
  const streamOld = same ? $('.thread-stream', main) : null;
  const railOld = same ? $('.thread-rail', main) : null;
  const tops = same ? { app: appScrolls ? appScrolls.scrollTop : 0, main: main.scrollTop,
    flux: streamOld ? streamOld.scrollTop : 0, bas: !streamOld || streamOld.__colle !== false,
    rail: railOld ? railOld.scrollTop : 0 } : null;
  // No blank screen between two threads (flicker): the displayed thread stays, faded, until
  // the next one is ready.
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
  if (stale()) return; // we changed thread (or relaunched this thread) in the meantime
  // An old numeric link (/fils/2613) receives the opaque 9-digit code in t.id: the URL is
  // rewritten without polluting history.
  if (t && t.id && Number(t.id) !== Number(id)) {
    const prefix = `/threads/${id}`;
    const p = location.pathname;
    if (p === prefix || p.startsWith(prefix + '/')) {
      navigate(`/threads/${t.id}${p.slice(prefix.length)}${location.search}${location.hash}`, true);
      return;
    }
  }
  clearMsgsById();
  clearTints(t.tints); // colors start over: repositories of the sheet, then order of
                           // appearance
  trackingThread = null;
  const target = main;
  const main2 = document.createDocumentFragment();
  // The thread (header, messages, composer at the bottom) and, to its right from 1200 px on,
  // what the thread knows in four cards, as a sheet over the thread below that.
  const col = h('div', { class: 'thread-col' });
  const rail = h('aside', { class: 'thread-rail', 'aria-label': tp('fil.rail_aria') });
  const veil = h('div', { class: 'rail-veil', hidden: true, onclick: () => closeRail(rail, true) });
  rail.__voile = veil;
  main2.append(col, rail, veil);
  // Closing from the interface, for any open thread, even without a participating human (the
  // founding case: a creator that no longer exists).
  const closing = t.state === 'open' ? closePanel(t) : null;
  // Reopening, for any closed thread (closed or gone cold): only the archive is read-only
  // and does not want it.
  const reopening = t.state === 'closed' ? reopenPanel(t) : null;
  // Renaming from the interface, for any non-archived thread, closed included (the human is
  // never the creator of agents' threads).
  const renaming = t.state !== 'archived' ? renamePanel(t) : null;
  // The thread access (Libre / Sur invitation), toggled from ⋯; the button exists as soon as
  // the server tells the access, hidden while it cannot be changed.
  const access = accessLabel(t) ? panelAccess(t) : null;
  // Invite someone without an account into this thread only, by a code: a participant of the
  // thread, open thread.
  const gateway = t.state === 'open' && iTakePart(t) ? panelGateway(t) : null;
  // Setting the goal, same placement: any non-archived thread, closed included; the trigger
  // lives in the goal card, the panel here with the others, out of the zones that the tick
  // refreshes.
  const butSet = t.state !== 'archived' ? goalPanel(t) : null;
  // "Join the thread" when the human does not take part: first action of the bar, since it
  // unlocks all the rest (writing, presence, "For You").
  const join = joinChip(t, col);
  // A hidden thread (the 1-1 between liaisons) says who sees it, and offers "Ouvrir à
  // <équipe>" (irreversible: confirmation panel).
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
        signal({ pourtoi: true }); // the thread enters "For You" or leaves it
      });
      return b;
    })() : null;
  // The header fits in two lines: title and ⋯ (Rename, Access, Close, Reopen);
  // then who, state and documents. The Participants and Documents links lead to
  // their card in the right column.
  rail.__sautQui = h('button', { class: 'rail-jump th-who', type: 'button',
    title: tp('fil.participants_tip'),
    onclick: () => showAtRail(rail, '.thread-people') },
  ic('qui'), h('span', { class: 'th-qui-n', text: whoLabel((t.participants || []).length) }));
  // Hidden while the thread has neither document nor file (documents.js sets it); masked on
  // desktop (>= 1200 px) where the card is already on the right.
  rail.__sautDocs = h('button', { class: 'rail-jump th-docs', type: 'button', hidden: true,
    title: tp('fil.docs_tip'),
    onclick: () => showAtRail(rail, '.thread-docs') });
  const menu = actionsMenu(id, rail, [renaming, access, gateway, closing, reopening]);
  col.appendChild(h('div', { class: 'thread-head' },
    h('div', { class: 'th-line' },
      backButton(),
      // On a phone, the title fits on one line; touching it opens the "Le fil" drawer, which
      // shows it in full.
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
  // The banner of active wake-ups, under the header: "detail" opens the Wake-ups card of the
  // right column.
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
  // The right column keeps Thread goal at the top, Documents & files unified, Participants
  // (with the user · you), and the compact Wake-ups / Decisions / Details card at the
  // bottom, without thread following.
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
  // The message window, oldest to newest ("Earlier messages" at the top), then the composer
  // at the bottom, for the thumb.
  const stream = h('div', { class: 'thread-stream' });
  const msgs = h('div', { class: 'messages' });
  stream.appendChild(msgs);
  // The questions awaiting the user in this thread, answerable here. No separate zone
  // (neither the bottom of the thread nor the right column): the question lives only once,
  // whole, at its place in the thread, with its controls under its card; off screen, a
  // bubble on the right edge, at its height in the scroll, leads back to it.
  const bubbles = h('div', { class: 'q-bubbles', 'aria-label': tp('fil.questions_aria') });
  const fresh = h('button', { class: 'stream-fresh', type: 'button', hidden: true,
    onclick: () => { hideFresh(fresh); goAtBottom(stream, true); } }, ic('bas'), h('span', { class: 'flux-neuf-t' }));
  stream.appendChild(fresh);
  col.appendChild(stream);
  col.appendChild(bubbles);
  // A session of the thread (of the user) waiting for a permission, just above the composer,
  // while the blockage lasts.
  const perms = threadPermissionsZone();
  col.appendChild(perms);
  readPermissionsThread(id).then((items) => { if (!stale()) setPermissionsThread(perms, items); });
  // Encrypted ephemeral secrets entrusted by an agent to the human, just above the composer.
  const secretsZone = threadSecretsZone();
  col.appendChild(secretsZone);
  readHumanSecretsThread(id).then((items) => { if (!stale()) setHumanSecretsThread(secretsZone, id, items); });
  const input = human && t.state === 'open' ? compose(t) : null;
  if (input) { col.appendChild(input); col.classList.add('written'); }
  col.classList.toggle('without-agent', threadWithoutAgent(t));
  // The #m<id> fragment (the link set on the items of the Documents panel, later "in reply
  // to", For You) targets a message: pages are loaded up to it. A kept reload (the poll
  // redraws the structure) ignores it: the thread does not jump by itself in front of the
  // eyes.
  const anchor = keep ? null : anchorFromHash(location.hash);
  recordParticipation(t.id, human, t.state === 'open');
  // The thread is mounted in slices, except when reread mid-reading (its scroll height is
  // restored on the whole thread).
  await loadMessages(t, msgs, null, anchor, stale, !!(tops && !tops.bas));
  if (stale()) return;
  // The open thread keeps itself up to date (one had to reload to see answers): new messages
  // arrive at the bottom.
  // `col` and `struct`: the poll refreshes the zones of the sheet and knows when its whole
  // structure has changed.
  trackingThread = { id, thread: t, col, box: msgs, flux: stream, neuf: fresh, rail, acces: access, gateway, perms, secrets: secretsZone, bulles: bubbles, apres: t.last_message_id || 0, struct: threadStruct(t) };
  markSeen(id, t.last_message_id);
  const card = $(`.thread-item[data-id="${id}"] .nouveau`);
  if (card) card.remove();
  clear(target).appendChild(main2);
  target.dataset.tid = String(id);
  target.classList.remove('chargement');
  // The ```mermaid blocks mounted by loadMessages (the box could be outside the DOM at the
  // time of adding): the SVG arrives here, connected.
  renderMermaid();
  // The thread scrolls in its own window. A thread being opened opens at the end; reread
  // (structure changed), it keeps the current reading.
  if (appScrolls) appScrolls.scrollTop = tops ? tops.app : 0;
  target.scrollTop = tops ? tops.main : 0;
  if (tops) rail.scrollTop = tops.rail;
  if (input) input.__ajuster();
  followStream(stream, msgs, fresh);
  followQuestions(trackingThread);
  if (tops && !tops.bas) { stream.__colle = false; stream.scrollTop = tops.flux; }
  else if (!anchor) goAtBottom(stream);
  // The targeted anchor scrolls on screen (no animation: it is there from opening) and is
  // highlighted for a moment; if not found (non-existent id, thread exhausted, page guard)
  // the thread opens normally and a discreet line says so.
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
  // Agent-level participants receive the codes of the sessions that spoke in the thread
  // (telling apart two sessions of the same agent in the same repository).
  const previousOne = $('.thread-people', rail);
  if (previousOne) {
    const codesInit = codesSessions();
    const neuPeople = peopleCard(t, codesInit);
    neuPeople.dataset.sig = threadParticipantsSig(t, codesInit);
    previousOne.replaceWith(neuPeople);
  }
  // Listening marks are set as soon as the pulse answers: the card is already there, with
  // neutral dots.
  readListening();
}

/**
 * The user's input area, at the bottom of the thread: a free message, or "Where do things
 * stand?" in one click; the thread rereads after sending.
 */
// Draft of a user message in a thread, kept from one tab to another (switching tabs erased
// what they were typing).
const CMP_STORE = 'agora.cmp.';
export function threadDraft(tid) { try { return localStorage.getItem(CMP_STORE + tid) || ''; } catch (e) { return ''; } }
export function keepThread(tid, v) {
  try { if (v) localStorage.setItem(CMP_STORE + tid, v); else localStorage.removeItem(CMP_STORE + tid); } catch (e) { /* in memory */ }
}

// The attachments waiting in the composer, per thread, like the draft above: going to another
// thread then coming back finds them again. For the life of the page only (attachments-pure.js):
// a File does not go into storage, and a capture is bulky.
const composerWaiting = pendingAttachments();

// Read / unread and followed threads (the user wants to know what they have seen, and follow
// a thread they are not part of). Stored in THIS browser: the last message seen per thread,
// the list of followed threads.
function readJson(key, fallback) {
  try { return JSON.parse(localStorage.getItem(key) || 'null') || fallback; } catch (e) { return fallback; }
}
function writeJson(key, v) { try { localStorage.setItem(key, JSON.stringify(v)); } catch (e) { /* memory */ } }
function seenUpTo(tid) { return readJson('agora.vu', {})[tid] || 0; }
function markSeen(tid, mid) {
  if (!mid) return;
  const seen = readJson('agora.vu', {});
  const after = seenAfterReading(seen[tid], mid);
  if (after !== (seen[tid] || 0)) { seen[tid] = after; writeJson('agora.vu', seen); }
}
/**
 * Writing in the thread counts as reading up to that message, for the thread list and for
 * "For You" (both read `agora.vu`).
 */
export function markRead(tid, mid) { markSeen(tid, mid); }
export function tracked() { return readJson('agora.suivis', []); }
export function isTracking(tid) { return tracked().includes(tid); }
function toggleTracking(tid) {
  const l = tracked();
  writeJson('agora.suivis', l.includes(tid) ? l.filter((x) => x !== tid) : [...l, tid]);
}
/**
 * The handle of the signed-in human (`login@agora`). Without a login, we do not guess: one
 * of their messages may still count as "new".
 */
let handleHuman = null;
export function setHuman(login) {
  handleHuman = login ? `${String(login)}@agora` : null;
}

/**
 * The "new" dot: strong for the user's threads and the ones they follow, discreet for the
 * others; nothing if everything is read. `threadOrId`: the thread (fields of the last message)
 * or, failing that, the id of the last message.
 */
export function newPill(tid, threadOrId, strong) {
  if (!unreadThread(tid, threadOrId)) return null;
  return h('span', { class: 'nouveau' + (strong ? ' fort' : ''), title: tp('fil.new_since_tip'),
    text: strong ? tr('threads.new_badge') : '' });
}
/** Does the thread have unread messages (in THIS browser)? */
export function unreadThread(tid, threadOrId) {
  const thread = threadOrId && typeof threadOrId === 'object' ? threadOrId : { last_message_id: threadOrId };
  return isNew(thread, seenUpTo(tid), handleHuman);
}

// Thread sections: the thread column and "For You" arrange with `classerFils`
// (thread-sections-pure.js). Folding or unfolding a section is a display preference, kept in
// THIS browser, per screen (`agora.sections.<screen>`).
function prefsSections(screen) { return readJson('agora.sections.' + screen, {}); }
export function foldedSection(s, screen) { return isFolded(s, prefsSections(screen)); }

/**
 * The header of a section: chevron, title, number of threads; folded, a "new" dot if one of
 * its threads has unread messages. A click folds or unfolds, then `apres()` redraws.
 */
export function sectionHeader(s, screen, after) {
  const folded = foldedSection(s, screen);
  const point = folded && s.nonLus > 0;
  const b = h('button', { class: 'fsec' + (folded ? ' replie' : ''), type: 'button',
    'aria-expanded': folded ? 'false' : 'true', dataset: { sec: s.cle },
    title: point ? tp('fil.n_unread', { n: s.nonLus, fils: tn('ev.n_threads', s.nonLus) }) : undefined },
  h('span', { class: 'fsec-chevron', 'aria-hidden': 'true', text: folded ? '▸' : '▾' }),
  // The icon of the mark that files the section.
  icMarkSection(s.cle),
  h('span', { class: 'fsec-titre', text: tr('threads.sec_' + s.cle) || s.titre }),
  h('span', { class: 'fsec-n', text: `· ${s.items.length}` }),
  point ? h('span', { class: 'nouveau', 'aria-label': tp('fil.unread') }) : null,
  s.cle === 'calmes' ? h('span', { class: 'fsec-hint', text: '> 24 h' }) : null);
  b.addEventListener('click', () => {
    const p = prefsSections(screen);
    p[s.cle] = !folded;
    writeJson('agora.sections.' + screen, p);
    after();
  });
  return b;
}

/**
 * The icons of the marks, as 16 × 16 line SVG: the pushpin (filled: pinned; outline: nothing
 * set), the hourglass (waiting), the stacked planes (background).
 */
const TRACES = {
  epingle: ['M10.2 1.6 14.4 5.8 12.9 6.4 10.6 8.7 10.9 11.6 9.9 12.6 7 9.7 3.1 13.6 2.4 12.9 6.3 9 3.4 6.1 4.4 5.1 7.3 5.4 9.6 3.1Z'],
  attente: ['M4 2h8M4 14h8', 'M5 2.2v1.6c0 1.6 3 3 3 4.2 0-1.2 3-2.6 3-4.2V2.2M5 13.8v-1.6c0-1.6 3-3 3-4.2 0 1.2 3 2.6 3 4.2v1.6'],
  fond: ['M8 2.5 14 5.5 8 8.5 2 5.5Z', 'M2 8.5 8 11.5 14 8.5', 'M2 11 8 14 14 11'],
};
function icMark(kind, full) {
  const NS = 'http://www.w3.org/2000/svg';
  const svg = document.createElementNS(NS, 'svg');
  svg.setAttribute('viewBox', '0 0 16 16');
  svg.setAttribute('width', '13');
  svg.setAttribute('height', '13');
  svg.setAttribute('aria-hidden', 'true');
  svg.setAttribute('class', 'ic-mark ic-' + kind);
  for (const d of TRACES[kind]) {
    const p = document.createElementNS(NS, 'path');
    p.setAttribute('d', d);
    // Only the pushpin fills; the other two stay as outlines.
    p.setAttribute('fill', kind === 'epingle' && full ? 'currentColor' : 'none');
    p.setAttribute('stroke', 'currentColor');
    p.setAttribute('stroke-width', '1.3');
    p.setAttribute('stroke-linejoin', 'round');
    p.setAttribute('stroke-linecap', 'round');
    svg.appendChild(p);
  }
  return svg;
}
function icMarkSection(key) {
  const m = MARKS.find((x) => x.section === key);
  return m ? icMark(m.kind, true) : null;
}

/**
 * The waiting line of a "Waiting" thread: the note and since when, or null for any other
 * mark. `cls`: the CSS class.
 */
export function waitingLine(t, cls) {
  if (brandOf(t) !== 'attente') return null;
  const m = (t && t.mark) || {};
  const at = m.since || m.depuis;
  const since = sinceDays(at, Date.now());
  return h('div', { class: cls, title: at ? tp('fil.waiting_since', { quand: when(at) }) : undefined },
    h('span', { class: 'note', text: m.note ? tp('fil.waiting_for_note', { note: m.note }) : tp('fil.waiting_lower') }),
    since ? h('span', { class: 'depuis', text: since }) : null);
}

// -- the pushpin menu ---------------------------------------------------------------------
//
// A click (or Enter, Space, down arrow) on the pushpin opens a small menu: Pin, Waiting…
// (with the note field) and Background; the set mark is checked and clicking it removes it.
// The toggle is the only way out, no separate "Unpin" entry. A single menu at a time, placed
// on the document (the list redraws under it); Escape, a click outside, a scroll or a resize
// close it. Up and down arrows move from one entry to the other.

let markMenu = null;   // {el, ancre}

function closeMenuMark(renderFocus) {
  if (!markMenu) return;
  const { el, ancre: anchor } = markMenu;
  markMenu = null;
  el.remove();
  if (anchor.isConnected) {
    anchor.setAttribute('aria-expanded', 'false');
    if (renderFocus) anchor.focus();
  }
}
document.addEventListener('click', (ev) => {
  if (markMenu && !markMenu.el.contains(ev.target) && !markMenu.ancre.contains(ev.target)) {
    closeMenuMark(false);
  }
});
window.addEventListener('resize', () => closeMenuMark(false));
document.addEventListener('scroll', (ev) => {
  if (markMenu && !markMenu.el.contains(ev.target)) closeMenuMark(false);
}, true);

function placeMenuMark(el, anchor) {
  const r = anchor.getBoundingClientRect();
  const width = Math.min(280, window.innerWidth - 16);
  el.style.setProperty('width', `${width}px`);
  const left = Math.max(8, Math.min(r.right - width, window.innerWidth - width - 8));
  const top = el.offsetHeight || 160;
  let y = r.bottom + 4;
  if (y + top > window.innerHeight - 8 && r.top - top - 4 > 8) y = r.top - top - 4;
  el.style.setProperty('left', `${left}px`);
  el.style.setProperty('top', `${Math.max(8, y)}px`);
}

/**
 * Opens the marks menu under the pushpin `ancre`, for thread `tid` (current mark: `t`).
 * `poser(kind, note)` performs the action (kind null: remove) and returns a promise; a
 * refusal is shown in the menu. The checked entry toggles: clicking it removes the mark.
 */
function openMenuMark(anchor, t, putDown) {
  closeMenuMark(false);
  const currentOne = brandOf(t);
  const el = h('div', { class: 'gs-menu mq-menu', role: 'menu', 'aria-label': tp('fil.thread_mark') },
    h('div', { class: 'gs-menu-title', text: tp('fil.thread_mark') }));
  const status = h('div', { class: 'gs-help err', role: 'status' });
  const act = async (kind, note) => {
    status.textContent = '';
    el.classList.add('busy');
    try {
      await putDown(kind, note);
      closeMenuMark(false);
    } catch (e) {
      el.classList.remove('busy');
      if (e.status !== 401) status.textContent = (e.body && e.body.why) || tp('fil.gesture_refused');
    }
  };
  // The note field, under "Waiting…": opened when the entry is chosen.
  const field = h('input', { class: 'mq-note', type: 'text', maxlength: String(NOTE_MAX),
    placeholder: tp('fil.waiting_ph'), 'aria-label': tp('fil.waiting_aria'),
    value: (t.mark && t.mark.note) || '' });
  const validate = h('button', { class: 'chip on', type: 'button', text: tp('fil.set') });
  const formNote = h('div', { class: 'mq-form', hidden: true }, field,
    h('div', { class: 'mq-form-act' }, validate,
      h('span', { class: 'mq-compte', text: tp('fil.chars_at_most', { max: NOTE_MAX }) })));
  validate.addEventListener('click', () => act('attente', field.value));
  field.addEventListener('keydown', (ev) => {
    if (ev.key === 'Enter') { ev.preventDefault(); act('attente', field.value); }
  });
  for (const it of brandItems(currentOne)) {
    const b = h('button', { class: 'gs-item mq-item' + (it.coche ? ' coche' : ''), type: 'button',
      role: 'menuitemradio', 'aria-checked': it.coche ? 'true' : 'false' },
    h('span', { class: 'gs-label' }, it.kind ? icMark(it.kind, true) : null, it.geste,
      it.coche ? h('span', { class: 'mq-coche', text: '✓', 'aria-hidden': 'true' }) : null),
    h('span', { class: 'gs-help', text: it.aide }));
    b.addEventListener('click', () => {
      // The checked item removes the mark: toggling a checked radio is intended, only the
      // gesture decides (see gesteDeClic).
      const k = clickGesture(it);
      if (k === 'attente') {
        formNote.hidden = false;
        placeMenuMark(el, anchor);
        field.focus();
        return;
      }
      act(k, null);
    });
    el.appendChild(b);
    if (it.kind === 'attente') el.appendChild(formNote);
  }
  el.appendChild(status);
  el.addEventListener('click', (ev) => ev.stopPropagation());
  el.addEventListener('keydown', (ev) => {
    if (ev.key === 'Escape') { ev.preventDefault(); ev.stopPropagation(); closeMenuMark(true); return; }
    if (ev.key !== 'ArrowDown' && ev.key !== 'ArrowUp') return;
    const items = $$('.mq-item', el);
    const i = items.indexOf(document.activeElement);
    if (i < 0 && document.activeElement === field) return;
    ev.preventDefault();
    const j = ev.key === 'ArrowDown' ? (i + 1) % items.length : (i - 1 + items.length) % items.length;
    items[j].focus();
  });
  document.body.appendChild(el);
  markMenu = { el, ancre: anchor };
  anchor.setAttribute('aria-expanded', 'true');
  placeMenuMark(el, anchor);
  const first = $('.mq-item.coche', el) || $('.mq-item', el);
  if (first) first.focus({ preventScroll: true });
}

/**
 * The pushpin of a thread row (marks menu): the icon of the set mark (`t.marque`, or the old
 * `t.epingle`), the outline pushpin otherwise. The click does not open the thread: it opens
 * the menu; after the action, the thread column and "For You" reread through the action
 * signal.
 */
export function pin(tid, t) {
  const kind = brandOf(t);
  // Keys, translated at use.
  const name = { epingle: 'fil.mark_pinned', attente: 'fil.mark_waiting', fond: 'fil.mark_background' }[kind];
  const label = kind ? tp('fil.mark_of', { nom: tp(name) }) : tp('fil.mark_thread');
  const s = h('span', { class: 'tpin' + (kind ? ` on mq-${kind}` : ''), role: 'button', tabindex: '0',
    'aria-haspopup': 'menu', 'aria-expanded': 'false', 'aria-label': label, title: label },
  icMark(kind || 'epingle', !!kind));
  const putDown = async (k, note) => {
    if (k === null) await api('DELETE', `/api/v3/ui/threads/${tid}/pin`);
    else await api('PUT', `/api/v3/ui/threads/${tid}/pin`, { kind: k, note: k === 'attente' ? note : null });
  };
  const toggle = (ev) => {
    ev.stopPropagation();
    ev.preventDefault();
    if (markMenu && markMenu.ancre === s) { closeMenuMark(true); return; }
    openMenuMark(s, t, putDown);
  };
  s.addEventListener('click', toggle);
  s.addEventListener('keydown', (ev) => {
    if (ev.key === 'Enter' || ev.key === ' ' || ev.key === 'ArrowDown') toggle(ev);
  });
  return s;
}
let listeningTics = 0;

let trackingThread = null;      // {id, col, box, flux, neuf, rail, acces, apres, struct}: the open
                          // thread, followed every 5 s

// The heartbeat skips its tick if the previous one has not returned: when the network
// stalls, requests do not pile up. Each of its reads carries the DELAI_POLL_MS timeout:
// beyond it, the tick counts as missed, without ever lighting the resume banner. A following
// action (sending a message) can land on a tick in flight: it skips its turn and the next
// beat rereads.
const threadGuard = createGuard();
const POLL_DELAY = { delaiMs: POLL_DELAY_MS };

/**
 * A single heartbeat for the whole thread: at each tick, the thread itself, the continuation
 * of its messages and its documents are read TOGETHER (same database, same moment) and the
 * display follows without reloading. Each of the three reads can fail alone: the tick
 * renders what came, the rest waits for the next turn. Still no websocket: 5 s polling.
 */
/**
 * The "For You" questions waiting for the user in the thread. Their controls (`ptQuestion`,
 * without the author or text, already on the card) are placed under the card of the
 * question, at its place in the thread; an answered or closed question loses them. Never
 * while typing or during a send. Returns true if something changed.
 */
function setQuestionsThread(f) {
  const qs = ((ptData && (ptData.all_questions || ptData.questions)) || []).filter((q) => q.thread_id === f.id
    && !ptDone.has(q.request_id));
  const ids = new Set(qs.map((q) => q.request_id));
  for (const zone of $$('.pt-q-thread', f.box)) {
    if (ids.has(Number(zone.dataset.rid))) continue;
    if (zone.contains(document.activeElement) || zone.classList.contains('envoi')) continue;
    const card = zone.closest('.msg');
    zone.remove();
    if (card) card.classList.remove('attend');
  }
  for (const q of qs) {
    const card = $(`.msg.request[data-mid="${q.request_id}"]`, f.box);
    if (!card || $('.pt-q-thread', card)) continue;
    card.classList.add('attend');
    card.appendChild(ptQuestion(q, { dansLeFil: true, rows: '2',
      placeholder: q.options && q.options.length ? tr('pt.opt_placeholder') : tr('pt.free_placeholder') }));
  }
}

/**
 * The bubbles on the right edge: one per question off screen (two close ones make one, with
 * the count), at the height of the question in the scroll; a sufficiently visible question
 * has none.
 */
function setBubbles(f) {
  const { flux: stream, bulles: bubbles, col } = f;
  if (!bubbles || !stream.isConnected) return;
  const rf = stream.getBoundingClientRect();
  const rc = col.getBoundingClientRect();
  const cards = $$('.msg.attend', f.box).map((el) => {
    const r = el.getBoundingClientRect();
    return { rid: Number(el.dataset.mid), haut: stream.scrollTop + r.top - rf.top, hauteur: r.height };
  });
  const list = questionBubbles(cards, { scrollTop: stream.scrollTop, clientHeight: stream.clientHeight,
    scrollHeight: stream.scrollHeight });
  bubbles.style.top = `${Math.round(rf.top - rc.top)}px`;
  bubbles.style.height = `${Math.round(rf.height)}px`;
  bubbles.style.right = `${Math.round(rc.right - rf.right + (stream.offsetWidth - stream.clientWidth) + 6)}px`;
  const sig = list.map((b) => `${b.rids.join('+')}@${b.y}${b.sens}`).join(',');
  if (bubbles.dataset.sig === sig) return;
  bubbles.dataset.sig = sig;
  clear(bubbles);
  for (const b of list) {
    const n = b.rids.length;
    const title = bubbleLabel(n, b.sens);
    const bt = h('button', { class: 'q-bubble ' + b.sens, type: 'button', title: title, 'aria-label': title,
      onclick: () => goQuestion(f, b.sens === 'haut' ? b.rids[n - 1] : b.rids[0]) },
    h('span', { class: 'q-bulle-g', text: '?', 'aria-hidden': 'true' }),
    n > 1 ? h('span', { class: 'q-bubble-n', text: String(n) }) : null);
    bt.style.top = `${b.y}px`;
    bubbles.appendChild(bt);
  }
}

/** The bubble tapped: the question at the top of the viewport, highlighted for a moment. */
function goQuestion(f, rid) {
  const el = $(`.msg[data-mid="${rid}"]`, f.box);
  if (!el) return;
  skipA(el);
  el.classList.add('ancre');
  setTimeout(() => el.classList.remove('ancre'), 2600);
}

let obsQuestions = null;
/**
 * Controls and bubbles follow the thread: a page of messages, a new message, a redrawn card
 * (the answer arrived), scrolling and resizing. A single pass per frame.
 */
function followQuestions(f) {
  if (obsQuestions) obsQuestions.forEach((o) => o.disconnect());
  obsQuestions = [];
  let planned = 0;
  const update = (putDown) => {
    if (putDown) f.__poser = true;
    if (planned) return;
    planned = requestAnimationFrame(() => {
      planned = 0;
      if (trackingThread !== f) return;
      if (f.__poser) { f.__poser = false; setQuestionsThread(f); }
      setBubbles(f);
    });
  };
  f.majQuestions = update;
  f.flux.addEventListener('scroll', () => update(false), { passive: true });
  if (typeof MutationObserver !== 'undefined') {
    const mo = new MutationObserver(() => update(true));
    mo.observe(f.box, { childList: true, subtree: true });
    obsQuestions.push(mo);
  }
  if (typeof ResizeObserver !== 'undefined') {
    const ro = new ResizeObserver(() => update(false));
    ro.observe(f.flux);
    ro.observe(f.box);
    obsQuestions.push(ro);
  }
  update(true);
}

window.addEventListener('agora:pourtoi', () => {
  const f = trackingThread;
  if (f && f.majQuestions && current === 'threads' && threadId === f.id) f.majQuestions(true);
});

export function followThread(afterOneAction) {
  const f = trackingThread;
  if (!f || current !== 'threads' || threadId !== f.id || document.hidden) return null;
  return threadGuard.passer(async () => {
    const [page, docList, attachments, t, decks, perms, secrets] = await Promise.all([
      api('GET', `/api/v3/threads/${f.id}/messages?after=${f.apres}&limit=50${hiddenParam(f.id)}`,
        undefined, POLL_DELAY).catch(() => null),
      api('GET', `/api/v3/threads/${f.id}/documents?limit=200&order=recent`,
        undefined, POLL_DELAY).catch(() => null),
      api('GET', `/api/v3/threads/${f.id}/attachments?limit=200&order=recent`,
        undefined, POLL_DELAY).catch(() => null),
      api('GET', `/api/v3/threads/${f.id}`, undefined, POLL_DELAY).catch(() => null),
      readWorksRail(f.id, POLL_DELAY), // The review decks of the rail
      readPermissionsThread(f.id, POLL_DELAY), // The permissions their sessions are waiting for
      readHumanSecretsThread(f.id, POLL_DELAY), // Agent-to-human encrypted ephemeral secrets
    ]);
    if (trackingThread !== f) return;
    setPermissionsThread(f.perms, perms);
    setHumanSecretsThread(f.secrets, f.id, secrets);
    if (page) {
      rememberMessagePageRefs(page);
      // Outside the message block: `readActivity` rereads it further down, also when the
      // heartbeat brings nothing back.
      let fresh = 0;
      if (page.items && page.items.length) {
        // At the bottom of the thread. The window follows if one was reading the end or if
        // the message is one's own; otherwise "New messages" says so.
        // Strict deduplication against messages already reconciled local-first
        // (`idsDejaAffiches`): no card can be placed twice when the poll runs after the
        // POST.
        const empty = $(':scope > .empty', f.box);
        const alreadyShownIds = new Set(
          $$('.msg[data-mid]', f.box).map((el) => Number(el.dataset.mid)).filter(Number.isFinite)
        );
        const { aAjouter: toAdd, aMettreAJour: toUpdate, apres: afterNew } = classifyPollMessages({
          pageItems: page.items,
          apres: f.apres,
          idsDejaAffiches: alreadyShownIds,
        });
        f.apres = afterNew;
        for (const m of toUpdate) {
          msgsById.set(m.id, m);
          const already = f.box.querySelector(`.msg[data-mid="${m.id}"]`);
          if (already) already.replaceWith(messageEl(m, msgsById));
        }
        const added = [];
        for (const m of toAdd) {
          msgsById.set(m.id, m);
          const el = addMessage(f.box, m);
          if (el) el.classList.add('neuf');
          added.push(m);
        }
        fresh = added.length;
        if ((fresh || toUpdate.length) && empty) empty.remove();
        if (fresh) {
          // An inline answer to a thread question that froze the height
          // (`__reponseQuestion`) must not scroll all the way down.
          const threadResponseInFlight = Boolean(
            f.flux.__reponseQuestion && (Date.now() - f.flux.__reponseQuestion) < 10000
          );
          if (threadResponseInFlight) f.flux.__reponseQuestion = 0;
          f.flux.__colle = stickAfterNewMessages({
            etaitColle: Boolean(f.flux.__colle),
            messages: added,
            humanType: HUMAN_TYPE,
            reponseFilEnCours: threadResponseInFlight,
          });
        }
        if (fresh && f.flux.__colle) goAtBottom(f.flux);
        else if (fresh) signalFresh(f.neuf, fresh);
        markSeen(f.id, f.apres);
        // A new message may carry a diagram: the pass renders it.
        renderMermaid();
      }
      // The "delivered / read" digest refreshes the user's bubbles already on screen: the
      // poll only rereads the continuation of the thread, and "read" can fall without any
      // message arriving.
      if (page.delivery) {
        for (const [id, d] of Object.entries(page.delivery)) {
          const m = msgsById.get(Number(id));
          if (m) m.delivery = d;
          const current = f.box.querySelector(`.msg[data-mid="${id}"] .msg-dlv`);
          const neu = deliveryEl(d);
          if (current && neu) current.replaceWith(neu);
        }
      }
      if (fresh || (page.delivery && Object.keys(page.delivery).length)) readActivity();
      // The reactions of the whole thread: the pills already displayed follow (those of
      // other humans included).
      if (page.reactions) followReactions(f.box, page.reactions, msgsById);
      // The state of the thread's secrets ("pending" -> "erased") on the messages already
      // displayed.
      if (page.secrets) {
        for (const [id, s] of Object.entries(page.secrets)) {
          const m = msgsById.get(Number(id));
          if (m) m.secret = s;
          const current = f.box.querySelector(`.msg[data-mid="${id}"] .secret-state`);
          const neu = stateSecretEl(s);
          if (current && neu && current.textContent !== neu.textContent) current.replaceWith(neu);
        }
      }
    }
    // The Documents card lives with the thread, by fingerprint of the ids (it was reported
    // that a deposit only appeared on reload). The deposit also writes a system line: the
    // message arrives first, the card in the same second.
    if (docList) setDocuments(f.rail, f.id, docList, attachments, decks);
    // The rest of the sheet follows the reread thread: title, state, goal, participants,
    // steps, decisions (the triggering case: a goal changed on the server side stayed
    // displayed as the old one until reload).
    if (t) refreshThread(f, t, afterOneAction);
    // The listening marks follow the heartbeat, one notch slower than the thread: every
    // three ticks (15 s).
    if (++listeningTics % 3 === 0) readListening();
    // A line "X added N files to « T »" is rewritten in place while its author keeps adding
    // to the same document; the continuation of the thread does not return it twice: it is
    // reread, one tick out of two (10 s).
    if (listeningTics % 2 === 0) rereadLinesFiles(f);
  });
}

/**
 * Rereads the grouped lines of the followed thread that can still grow (`linesToReread`) and
 * replaces those whose text changed.
 */
async function rereadLinesFiles(f) {
  const ids = linesToReread([...msgsById.values()].filter((m) => m.thread_id === f.id), Date.now());
  for (const id of ids) {
    const p = await api('GET', `/api/v3/threads/${f.id}/messages?after=${id - 1}&limit=1`,
      undefined, POLL_DELAY).catch(() => null);
    rememberMessagePageRefs(p);
    const m = p && p.items && p.items[0];
    if (trackingThread !== f || !m || m.id !== id) continue;
    const before = msgsById.get(id);
    if (before && before.content === m.content) continue;
    msgsById.set(id, m);
    const current = f.box.querySelector(`[data-mid="${id}"]`);
    if (current) current.replaceWith(messageEl(m, msgsById));
  }
}

/**
 * The stable zones of the sheet follow the thread reread at the tick, each by fingerprint:
 * the DOM of a zone only moves if its data changed. No flicker, an open fold stays open.
 * Local actions are never overwritten: open panels and input in progress (renaming, goal,
 * closing, remark) live outside the refreshed zones, and a structure change (thread state,
 * the human arriving, which move the composer and the buttons) only redraws the whole sheet
 * if the user is not acting on it (`busy`).
 */
function refreshThread(f, t, afterOneAction) {
  // Title: the sheet and the list card. The rename action does the same locally, the poll
  // catches up with renames made on the server side.
  ifText($('.thread-title', f.col), t.subject);
  ifText($('.rail-ident-title', f.rail), t.subject);
  ifText($(`.thread-item[data-id="${f.id}"] .tsubj`), t.subject);
  // The rename field follows too, as long as the user has neither opened nor touched it:
  // opening the panel after a server-side rename starts from the current title, not the one
  // of the page load.
  const field = $(`.close-panel input[aria-label="${tp('fil.new_title_aria')}"]`, f.col);
  if (field && field.closest('.close-panel').hidden
      && field.value === field.defaultValue) {
    field.value = t.subject;
    field.defaultValue = t.subject;
  }
  // The goal field follows likewise: opening the panel after a server-side set starts from
  // the current goal, not the one of the load.
  const butField = $(`.close-panel input[aria-label="${tp('fil.new_goal_aria')}"]`, f.col);
  if (butField && butField.closest('.close-panel').hidden
      && butField.value === butField.defaultValue) {
    butField.value = t.goal || '';
    butField.defaultValue = t.goal || '';
  }
  f.thread = t;
  // State tags (tier, type, state, spaces) and essence line: text, replaced only when it changes.
  if (f.acces) f.acces.maj(t);
  syncOpenThreadTags();
  ifText($('.thread-essence', f.col), threadEssence(t));
  ifText($('.rail-ident-act', f.rail), threadEssence(t));
  if (f.rail.__sautQui) ifText($('.th-qui-n', f.rail.__sautQui), whoLabel((t.participants || []).length));
  const beforeInv = $('.th-guests', f.col);
  const afterInv = guestsBadge(t, f.gateway);
  if (beforeInv && afterInv) beforeInv.replaceWith(afterInv);
  else if (beforeInv) beforeInv.remove();
  else if (afterInv && f.rail.__sautQui && f.rail.__sautQui.parentNode) f.rail.__sautQui.after(afterInv);
  f.col.classList.toggle('without-agent', threadWithoutAgent(t));
  // Thread goal at the top of the right column.
  const sigBut = goalCardSig(t);
  const butOld = $('.thread-goal', f.rail);
  if (butOld && butOld.dataset.sig !== sigBut) {
    const neuBut = goalCard(t, $('.chip.poser', butOld));
    if (neuBut) { neuBut.dataset.sig = sigBut; butOld.replaceWith(neuBut); }
    else butOld.remove();
  } else if (!butOld) {
    const neuBut = goalCard(t, null);
    if (neuBut) { neuBut.dataset.sig = sigBut; f.rail.insertBefore(neuBut, f.rail.firstChild); }
  }
  // Active wake-ups in the right column and banner under the header.
  const wakeupsOld = $('.thread-wakeups', f.rail);
  if (wakeupsOld) updateWakeups(wakeupsOld, t);
  const bannerSig = wakeupsSig(t.wakeups);
  const oldBanner = $('.wakeup-banner', f.col);
  if (!oldBanner || oldBanner.dataset.sig !== bannerSig) {
    const neu = wakeupBannerOf(t, f.rail);
    if (neu) {
      neu.dataset.sig = bannerSig;
      if (oldBanner) oldBanner.replaceWith(neu);
      else $('.thread-head', f.col).after(neu);
    } else if (oldBanner) oldBanner.remove();
  }
  const pillOld = $('.th-wakeup', f.col);
  if (!pillOld || pillOld.dataset.sig !== bannerSig) {
    const neu = wakeupPillOf(t, f.rail);
    if (neu) {
      neu.dataset.sig = bannerSig;
      if (pillOld) pillOld.replaceWith(neu);
      else $('.th-line .thread-title', f.col).after(neu);
    } else if (pillOld) pillOld.remove();
  }
  // Participants: what the card renders (internal participants + gateway guests).
  const codes = codesSessions();
  const whoSig = threadParticipantsSig(t, codes);
  const cardOld = $('.thread-people', f.rail);
  if (cardOld && cardOld.dataset.sig !== whoSig && (afterOneAction || !busy(cardOld))) {
    const neu = peopleCard(t, codes);
    neu.dataset.sig = whoSig;
    cardOld.replaceWith(neu);
    updateMarksListening();
  }
  const whoCard = $('.thread-people', f.rail);
  if (whoCard) {
    updateGuestsOfThread(whoCard, t);
    if (whoCard.majLancement) whoCard.majLancement();
  }
  const composerEl = $('.composer', f.col);
  if (composerEl && composerEl.__majParticipants) {
    composerEl.__majParticipants(t.participants);
  }
  // Thread details & history (dates, mandate, closing and log of renames/openings).
  const sigDec = JSON.stringify([t.decisions_total,
    (t.decisions || []).map((d) => [d.id, d.kind, d.text, d.said_by_human,
      d.said_by && d.said_by.name, d.author, d.session_id, d.message_id, d.created_at])]);
  const factsSig = JSON.stringify([t.created_at, t.created_by, t.last_activity_at, t.access,
    t.mandate, t.human_quote, t.human_name, t.state, t.closed_at, t.closed_reason, t.conclusion,
    t.closed_by, t.archived_at, t.refers_to, sigDec]);
  const factsOld = $('.thread-facts', f.rail);
  if (factsOld && factsOld.dataset.sig !== factsSig) {
    const neu = threadFacts(t);
    neu.dataset.sig = factsSig;
    neu.open = factsOld.open;
    factsOld.replaceWith(neu);
  }
  // Real business decisions (`kind === 'decision'`), separate from the life log.
  const regOld = $('.thread-decisions', f.rail);
  if (regOld && regOld.dataset.sig !== sigDec) {
    const neu = decisionsBlock(t);
    if (neu) {
      neu.dataset.sig = sigDec;
      neu.open = regOld.open;
      regOld.replaceWith(neu);
    } else regOld.remove();
  } else if (!regOld) {
    const neu = decisionsBlock(t);
    if (neu) {
      neu.dataset.sig = sigDec;
      const factsEl = $('.thread-facts', f.rail);
      if (factsEl) factsEl.before(neu);
    }
  }
  // Structure: state or presence of the human changed, so the whole sheet redraws, unless
  // the user is acting on it (open panel, input in progress): their action comes first, the
  // next tick will resume. `f.struct` is not marked: if the reread fails, the next tick
  // retries it.
  // After a user action on this thread, the action is done: the sheet redraws (the message
  // draft is kept).
  if (f.struct !== threadStruct(t)) {
    if (!afterOneAction && busy($('#view-threads'))) return;
    loadThread(f.id, true);
  }
}

// An action touches the open thread (message, participants, state, subject, goal, session):
// it rereads as at the heartbeat, by fingerprints, so nothing moves except what changed.
afterAction('fil', () => followThread(true));

// "Reply on this image" of the viewer: the message carrying the image, per thread, kept
// until the text is sent (or it is removed).
const imageAnswers = new Map();
/**
 * Prepares the reply to the message carrying `piece` in the writing area of thread `tid`:
 * the quote above the composer, focus inside it. The viewer calls the responder set by
 * `onAnswer` (here, or the detour of a view that hosts it); the files layer of the thread
 * goes back to the thread then triggers it through "agora:reponse-image".
 */
export function prepareAnswerImage(tid, attachment) {
  imageAnswers.set(tid, { message_id: attachment.message_id, nom: attachment.name });
  const zone = [...$$('.composer')].find((z) => z.dataset.fil === String(tid));
  if (!zone) return;
  zone.__majReponse();
  const ta = zone.querySelector('.cmp-text');
  zone.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
  if (ta) ta.focus({ preventScroll: true });
}
onAnswer(prepareAnswerImage);

// Reply by quoting a passage. Selecting text in a thread message makes "Reply" appear near
// the selection (on a phone, under the long selection, outside the native menu); the click
// prepares the reply like for an image: the passage above the composer, focus inside it;
// sending goes with `reply_to` and the `> …` quote at the top.
function prepareQuote(tid, mid, crossing) {
  if (!passageOf(crossing)) return;
  imageAnswers.set(tid, { message_id: mid, citation: crossing });
  const zone = [...$$('.composer')].find((z) => z.dataset.fil === String(tid));
  if (!zone) return;
  zone.__majReponse();
  const ta = zone.querySelector('.cmp-text');
  zone.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
  if (ta) ta.focus({ preventScroll: true });
}

// One-click reply to an agent's message: attaches `reply_to` without requiring a quote,
// pre-selects the agent's session (or whole agent fallback) in "To:", and focuses the composer.
function prepareReplyMessage(tid, m) {
  const state = quickReplyState(m, authorName(m && m.author));
  if (!state) return;
  imageAnswers.set(tid, state);
  const zone = [...$$('.composer')].find((z) => z.dataset.fil === String(tid));
  if (!zone) return;
  zone.__majReponse();
  if (zone.__ciblerAuteur && m.author) zone.__ciblerAuteur(m.author);
  const ta = zone.querySelector('.cmp-text');
  zone.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
  if (ta) ta.focus({ preventScroll: true });
}
/** The composer of the thread displaying this message: the closest one going up. */
function messageZone(msg) {
  for (let p = msg.parentElement; p; p = p.parentElement) {
    const z = p.querySelector('.composer[data-fil]');
    if (z) return z;
  }
  return null;
}
// On a phone, "Reply quoting" from the long-press palette.
addEventListener('agora:citer', (ev) => {
  const { el, passage: crossing } = ev.detail || {};
  const msg = el && el.closest('.msg[data-mid]');
  const zone = msg && messageZone(msg);
  if (zone) prepareQuote(Number(zone.dataset.fil), Number(msg.dataset.mid), crossing);
});
let quoteButton = null;
let quoteTarget = null;
/**
 * The current selection, if it fits in the body of a message of a thread that carries its
 * composer: { tid, mid, passage, rect }.
 */
function quotableSelection() {
  const s = getSelection();
  if (!s || s.isCollapsed || !s.rangeCount) return null;
  const r = s.getRangeAt(0);
  const node = (n) => (n && n.nodeType === 1 ? n : n && n.parentElement);
  const body = node(r.commonAncestorContainer)?.closest('.msg-body');
  const msg = body && body.closest('.msg[data-mid]');
  if (!msg || msg.classList.contains('msg-deleted')) return null;
  const zone = messageZone(msg);
  if (!zone) return null;
  const crossing = s.toString();
  if (!passageOf(crossing)) return null;
  const rectList = r.getClientRects();
  const rect = rectList.length ? rectList[rectList.length - 1] : r.getBoundingClientRect();
  return { tid: Number(zone.dataset.fil), mid: Number(msg.dataset.mid), passage: crossing, rect,
    haut: (rectList.length ? rectList[0] : rect).top };
}
function placeButtonQuote() {
  const c = quotableSelection();
  quoteTarget = c;
  if (!c) { if (quoteButton) quoteButton.hidden = true; return; }
  if (!quoteButton) {
    quoteButton = h('button', { class: 'btn small primary quoted-answer', type: 'button',
      title: tp('fil.quote_reply_tip') }, tp('fil.quote_reply'));
    // Keep the selection on click (desktop); the action is read at click.
    quoteButton.addEventListener('mousedown', (ev) => ev.preventDefault());
    quoteButton.addEventListener('click', () => {
      const cc = quoteTarget;
      quoteButton.hidden = true;
      if (!cc) return;
      getSelection().removeAllRanges();
      prepareQuote(cc.tid, cc.mid, cc.passage);
    });
    document.body.appendChild(quoteButton);
  }
  quoteButton.hidden = false;
  const finger = matchMedia('(pointer: coarse)').matches;
  const bw = quoteButton.offsetWidth || 100;
  const bh = quoteButton.offsetHeight || 30;
  // Desktop: above the end of the selection. Finger: under the selection, the phone's native
  // menu occupying the top.
  let top = finger ? c.rect.bottom + 28 : c.haut - bh - 6;
  if (top < 4) top = c.rect.bottom + 6;
  if (top + bh > innerHeight - 4) top = Math.max(4, c.haut - bh - 6);
  const left = Math.min(Math.max(4, c.rect.right - bw / 2), innerWidth - bw - 4);
  quoteButton.style.top = `${Math.round(top)}px`;
  quoteButton.style.left = `${Math.round(left)}px`;
}
let quoteWaiting = 0;
const followSelection = () => {
  clearTimeout(quoteWaiting);
  quoteWaiting = setTimeout(placeButtonQuote, 120);
};
document.addEventListener('selectionchange', followSelection);
addEventListener('scroll', () => { if (quoteButton && !quoteButton.hidden) placeButtonQuote(); },
  { capture: true, passive: true });
addEventListener('resize', followSelection);
addEventListener('agora:reponse-image', (ev) => {
  const { tid, piece: attachment } = ev.detail || {};
  if (tid && attachment) prepareAnswerImage(tid, attachment);
});
addEventListener('agora:repondre-message', (ev) => {
  const { tid, message } = ev.detail || {};
  if (tid && message) prepareReplyMessage(tid, message);
});
// "Show the hidden ones" rereads the open thread, at its place.
addEventListener('agora:masques', (ev) => {
  const { tid } = ev.detail || {};
  if (tid && tid === threadId) loadThread(tid, true);
});

// The composer at the bottom, for the thumb. On a phone, one line ("+", the field, send) and
// the "+" tray carries what came out of the composer (To, file, Secret, shortcuts). On
// desktop, shortcuts above the field and tools in its bar. The same elements move from one
// to the other when the width crosses the threshold (a single listener, here).
const THUMB_INPUT = '(max-width: 899px)';
const thumbMq = matchMedia(THUMB_INPUT);
thumbMq.addEventListener('change', () => {
  $$('.composer').forEach((z) => { if (z.__disposer) z.__disposer(); });
});

function compose(t) {
  const status = h('div', { class: 'cmp-stat', role: 'status' });
  const ta = h('textarea', { class: 'cmp-text', rows: '1', 'aria-label': tp('fil.message_aria') });
  let prefill = '';
  try {
    prefill = sessionStorage.getItem(`agora.prefill.${t.id}`) || '';
    if (prefill) sessionStorage.removeItem(`agora.prefill.${t.id}`);
  } catch (e) {}
  ta.value = prefill || threadDraft(t.id);
  if (prefill) {
    keepThread(t.id, prefill);
    requestAnimationFrame(() => { ta.focus(); ta.setSelectionRange(ta.value.length, ta.value.length); });
  }
  const warning = lengthWarning(ta);
  // The field grows with the text, up to 40% of the screen.
  const adjust = () => {
    if (!ta.isConnected) return;
    ta.style.height = 'auto';
    ta.style.height = `${Math.min(ta.scrollHeight + 2, Math.round(innerHeight * 0.4))}px`;
  };
  ta.addEventListener('input', () => { keepThread(t.id, ta.value); adjust(); });
  const send = h('button', { class: 'btn primary cmp-send', type: 'button', 'aria-label': tr('pt.send'),
    title: `${tr('pt.send')} (Ctrl + Enter)` }, ic('envoi'), h('span', { class: 'cmp-send-t', text: tr('pt.send') }));
  // "To:": same rules as the For You card; the thread view already carries its participants,
  // which fill the cache.
  let currentParticipants = t.participants || [];
  const activeTargets = () => forTargets(currentParticipants)
    .filter((p) => !p.session_ended_at && !p.ended_at && !p.departed_at);
  forAgents.set(t.id, Promise.resolve(activeTargets()));
  const forWhom = forPicker(t.id);
  // Before sending, say who will not be woken (a session that cannot be woken,
  // by its capabilities); only the target of "To:" when it designates one, otherwise all
  // active participants.
  const warningBox = h('div', { class: 'cmp-warning', role: 'note' });
  const updateWarning = () => {
    const v = forWhom.sel.value;
    const lines = activeTargets()
      .filter((p) => p.warning && (!v || forValue(p) === v))
      .map((p) => h('div', { text: `⚠ ${localizeServerText(p.warning)}` }));
    clear(warningBox).append(...lines);
  };
  forWhom.sel.addEventListener('change', updateWarning);
  updateWarning();
  // Pending attachments (paste, drag, "Attach…");
  // quick sketch board ("✏ Sketch" and capture annotation).
  let sketch = null;
  const attachments = attachmentsZone(status, null, {
    surEditerImage: (entry) => { if (sketch) sketch.editerPieceEnAttente(entry); },
    enAttente: composerWaiting.of(t.id),
  });
  sketch = sketchZone({ pieces: attachments, focusTexte: () => ta.focus() });
  // "Secret", a masked field entrusted to the thread's agents.
  const secret = zoneSecret(t.id);
  // The reply on an image, above the writing area.
  const answerEl = h('div', { class: 'cmp-answer', hidden: true });
  const updateAnswer = () => {
    const r = imageAnswers.get(t.id);
    clear(answerEl);
    answerEl.hidden = !r;
    if (!r) return;
    const withdraw = h('button', { class: 'cmp-attachment-x', type: 'button', text: '×',
      'aria-label': r.citation != null ? tp('fil.stop_quoting')
        : r.nom != null ? tp('fil.stop_replying_image')
          : tp('fil.stop_replying_message'),
      title: tp('fil.remove_btn') });
    withdraw.addEventListener('click', () => { imageAnswers.delete(t.id); updateAnswer(); ta.focus(); });
    // A quoted passage, an image, or a direct reply to an agent's message.
    answerEl.append(r.citation != null
      ? h('span', { class: 'cmp-answer-t cmp-quote', title: passageOf(r.citation) },
        tp('fil.reply_to_n', { n: r.message_id }), h('q', { text: excerpt(r.citation) }))
      : r.nom != null
        ? h('span', { class: 'cmp-answer-t' }, tp('fil.reply_to_image'), h('strong', { text: r.nom }))
        : h('span', { class: 'cmp-answer-t cmp-quote', title: r.preview || `#${r.message_id}` },
          tp('fil.reply_to_agent', { nom: r.author || `#${r.message_id}`, n: r.message_id }),
          r.preview ? h('span', { class: 'cmp-reply-preview', text: ` — ${r.preview}` }) : null),
    withdraw);
  };
  let seqLocal = 0;
  function localHumanAuthor() {
    const p = (t.participants || []).find((x) => x && x.agent_type === HUMAN_TYPE && !x.externe);
    if (p) return p;
    const hdl = handleHuman || 'moi@agora';
    return { agent_type: HUMAN_TYPE, handle: hdl, name: hdl.split('@')[0] };
  }

  async function post(content, btn, keepDraft, aAnswers) {
    // Local-first display in 0 ms in the open thread, immediate emptying of the text area,
    // then atomic reconciliation without duplicate as soon as `POST /api/v3/ui/message` returns
    // (or clean recovery on failure).
    const f = trackingThread && trackingThread.id === t.id ? trackingThread : null;
    if (!f || !f.box || !f.box.isConnected) {
      if (btn) btn.disabled = true;
      const ok = await ptPost(t.id, content, status, null, shortcutFor(forWhom.sel.value), aAnswers);
      if (btn) btn.disabled = false;
      if (ok && !keepDraft) { ta.value = ''; keepThread(t.id, ''); warning.maj(); adjust(); }
      return !!ok;
    }

    const forTarget = shortcutFor(forWhom.sel.value);
    if (!keepDraft) {
      ta.value = '';
      keepThread(t.id, '');
      warning.maj();
      adjust();
    }
    toggleTray(false);
    clear(status);

    const localKeyName = `local-${Date.now()}-${++seqLocal}`;
    const mLocal = createLocalMessage({
      localKey: localKeyName,
      threadId: t.id,
      content,
      author: localHumanAuthor(),
      replyTo: aAnswers,
    });
    const empty = $(':scope > .empty', f.box);
    if (empty) empty.remove();
    let localEl = messageEl(mLocal, msgsById);
    f.box.appendChild(localEl);
    renderMermaid();
    goAtBottom(f.flux, true);

    const runSend = async () => {
      const res = await ptPost(t.id, content, null, null, forTarget, aAnswers);
      if (res) {
        if (typeof res === 'object' && typeof res.id === 'number') {
          msgsById.set(res.id, res);
          const alreadyByPoll = f.box.querySelector(`.msg[data-mid="${res.id}"]`);
          if (alreadyByPoll) {
            if (localEl.isConnected) localEl.remove();
            alreadyByPoll.replaceWith(messageEl(res, msgsById));
          } else if (localEl.isConnected) {
            const realEl = messageEl(res, msgsById);
            localEl.replaceWith(realEl);
          }
          renderMermaid();
          if (f.flux.__colle) goAtBottom(f.flux);
        } else if (localEl.isConnected) {
          localEl.remove();
        }
        return true;
      }
      // Network or server failure: the local bubble does not disappear silently. "Retry" in
      // place or "Take back" into the composer are offered.
      if (localEl.isConnected) {
        localEl.classList.add('msg-local-echec');
        const dlv = $('.msg-dlv-local', localEl);
        if (dlv) dlv.remove();
        let errBar = $('.msg-local-err', localEl);
        if (errBar) errBar.remove();
        const btnRetry = h('button', { class: 'btn small', type: 'button', text: tp('fil.retry') });
        const resumeBtn = h('button', { class: 'link', type: 'button', text: tp('fil.resume_in_composer') });
        errBar = h('div', { class: 'msg-local-err', role: 'alert' },
          h('span', { text: tp('fil.send_failed') }),
          btnRetry,
          resumeBtn);
        btnRetry.addEventListener('click', () => {
          errBar.remove();
          localEl.classList.remove('msg-local-echec');
          localEl.appendChild(h('div', { class: 'msg-dlv msg-dlv-local', text: tp('fil.retrying') }));
          runSend();
        });
        resumeBtn.addEventListener('click', () => {
          const remainder = ta.value.trim();
          ta.value = remainder ? `${content}\n\n${remainder}` : content;
          keepThread(t.id, ta.value);
          warning.maj();
          adjust();
          localEl.remove();
          ta.focus();
        });
        localEl.appendChild(errBar);
        if (f.flux.__colle) goAtBottom(f.flux);
      }
      return false;
    };

    return runSend();
  }
  // The row of shortcuts above the writing area: the user's presets (common to all
  // threads) and "+" (create / manage without leaving the thread). A click sends right
  // away, with the "To" of the composer; the draft stays.
  const management = presetsPanel();
  const row = h('div', { class: 'cmp-shortcuts', role: 'group', 'aria-label': tp('fil.shortcuts') });
  let fingerprint = '';
  function drawRow(presets) {
    const items = shortcutRow(presets);
    const sig = rowSignature(items);
    if (sig === fingerprint) return;
    fingerprint = sig;
    clear(row);
    for (const it of items) {
      if (it.type === 'plus') {
        const more = h('button', { class: 'btn small pt-more', type: 'button', text: '+',
          'aria-label': tp('fil.presets_aria'), 'aria-expanded': String(!management.panel.hidden),
          title: tp('fil.presets_tip') });
        more.addEventListener('click', () => {
          if (management.panel.hidden) management.ouvrir(); else management.fermer();
          more.setAttribute('aria-expanded', String(!management.panel.hidden));
        });
        row.appendChild(more);
        continue;
      }
      const b = h('button', { class: 'btn small cmp-rac', type: 'button',
        text: it.libelle,
        title: tp('fil.send_preset_tip') });
      b.addEventListener('click', () => post(it.contenu, b, !clearDraftAfter(it)));
      row.appendChild(b);
    }
  }
  drawRow([]);
  // Presets: read once per page (cache), then followed: a creation, an edit or a deletion
  // redraws the row without reloading. The subscriber leaves with the replaced composer.
  let seen = false;
  const quit = presetsBus.abonner((items) => {
    if (row.isConnected) seen = true; else if (seen) { quit(); return; }
    drawRow(items);
  });
  loadPresets().then(drawRow, () => { /* "+" remains */ });
  send.addEventListener('click', async () => {
    if (sketch && sketch.aContenuEnCours()) {
      send.disabled = true;
      try { await sketch.joindreAuMessage(); } finally { send.disabled = false; }
    }
    const c = ta.value.trim();
    if (!c && !attachments.nombre()) { ta.focus(); return; }
    // Attachments first (each writes its carrier message), then the text; a refusal stops
    // everything: nothing is lost, the text and remaining attachments wait.
    if (attachments.nombre()) {
      send.disabled = true;
      const ok = await attachments.envoyer(t.id);
      send.disabled = false;
      if (!ok) return;
    }
    if (c) {
      const r = imageAnswers.get(t.id);
      const content = r && r.citation != null ? withQuote(r.citation, c) : c;
      post(content, send, false, r && r.message_id).then((ok) => {
        if (ok && r) { imageAnswers.delete(t.id); updateAnswer(); }
      });
    }
  });
  ta.addEventListener('keydown', (ev) => {
    if (ev.key === 'Enter' && (ev.ctrlKey || ev.metaKey)) { ev.preventDefault(); send.click(); }
  });
  const more = h('button', { class: 'cmp-more', type: 'button', 'aria-expanded': 'false',
    'aria-label': tp('fil.more_aria'),
    title: tp('fil.more_tip') }, ic('plus'));
  const tray = h('div', { class: 'cmp-tray', hidden: true });
  function toggleTray(open) {
    tray.hidden = !open;
    zone.classList.toggle('more-open', open);
    more.setAttribute('aria-expanded', String(open));
  }
  more.addEventListener('click', () => toggleTray(tray.hidden));
  // Emoji picker directly in the chat composer bar.
  const emojis = zoneEmojis(ta, () => { keepThread(t.id, ta.value); warning.maj(); adjust(); });
  // Desktop: "Shortcuts" opens preset management, like "+" of the row.
  const manageRac = h('button', { class: 'cmp-tool cmp-rac-manage', type: 'button',
    title: tp('fil.presets_tip') }, ic('eclair'), h('span', { text: tr('threads.shortcuts') }));
  manageRac.addEventListener('click', () => { if (management.panel.hidden) management.ouvrir(); else management.fermer(); });
  const kbd = h('span', { class: 'cmp-kbd', text: 'Ctrl ⏎', title: 'Ctrl + Enter' });
  const topRac = h('div', { class: 'cmp-rac-top' });
  const bar = h('div', { class: 'cmp-bar' });
  const box = h('div', { class: 'cmp-box' });
  const zone = h('div', { class: 'composer', dataset: { fil: String(t.id) } }, tray, management.panel,
    answerEl, topRac, sketch.enveloppe, box, secret.panneau, warning, warningBox, status, attachments.input);
  zone.__disposer = () => {
    emojis.fermer();
    if (thumbMq.matches) {
      clear(topRac);
      clear(tray).append(h('div', { class: 'cmp-pl-l' }, forWhom),
        h('div', { class: 'cmp-pl-g' }, attachments.bouton, sketch.bouton, secret.bouton),
        h('div', { class: 'cmp-pl-r' }, h('span', { class: 'cmp-kicker', text: tr('threads.shortcuts') }), row));
      clear(bar);
      clear(box).append(more, emojis.wrap, ta, send, attachments.liste);
      ta.placeholder = tr('threads.compose_ph_short');
    } else {
      toggleTray(false);
      clear(tray);
      clear(topRac).append(row);
      clear(bar).append(forWhom, emojis.wrap, attachments.bouton, sketch.bouton, secret.bouton, manageRac, h('span', { class: 'pt-fill' }), kbd, send);
      clear(box).append(ta, attachments.liste, bar);
      ta.placeholder = tr('threads.compose_ph');
    }
    adjust();
  };
  zone.__disposer();
  attachments.brancher(ta, zone);
  // The enlarged drop zone of the whole thread page lands here: the same path as a drop on
  // the composer (checks, preview before sending).
  zone.__deposer = (files) => attachments.ajouter(files, false);
  zone.__majReponse = updateAnswer;
  zone.__ciblerAuteur = (author) => {
    const targets = activeTargets();
    if (forWhom.maj) forWhom.maj(targets);
    const chosen = resolveReplyTarget(author, targets.map(forValue));
    if (forWhom.choose) forWhom.choose(chosen);
    updateWarning();
  };
  zone.__ajuster = adjust;
  zone.__majParticipants = (participants) => {
    currentParticipants = participants || [];
    const targets = activeTargets();
    forAgents.set(t.id, Promise.resolve(targets));
    if (forWhom.maj) forWhom.maj(targets);
    updateWarning();
  };
  updateAnswer();
  return zone;
}

// -- the page of a thread, entirely a drop zone --------------------------------------------
//
// Hovering with a file puts an overlay on the page ("Drop to attach to thread #N");
// released, the file joins the composer of the open thread. A SINGLE wiring at module load:
// the targeted composer is looked up at the time of the action (the pattern of the rare
// actions menu, above), so there is nothing to clean up when the page redraws. A document
// layer makes the thread sheet inert: its own drop zone (the block column) takes precedence.
function openThreadInput() {
  const z = $('#view-threads.on #thread-main .composer');
  return z && !z.closest('[inert]') ? z : null;
}
const threadVeil = h('div', { class: 'start-veil', hidden: true, 'aria-hidden': 'true' },
  h('div', { class: 'start-veil-c' }, ic('ajout'), h('b', { class: 'dep-voile-t' }),
    h('span', { text: tp('fil.any_file', { taille: readableSize(SIZE_MAX) }) })));
wireRepo({
  voile: threadVeil,
  accepte: () => openThreadInput(),
  dire: (z) => {
    $('.dep-voile-t', threadVeil).textContent = tp('fil.drop_to_attach', { n: z.dataset.fil });
  },
  deposer: (z, files) => z.__deposer(files),
});

function backButton() {
  return h('button', { class: 'thread-back', type: 'button', 'aria-label': tp('fil.back_to_threads'),
    title: tp('fil.back_to_threads'), onclick: () => { navigate('/threads'); } }, ic('retour'));
}

/**
 * Closing the rare actions menu: A SINGLE listener per type, set once at module load (same
 * pattern as the header menu, app.js), not one per open thread. `loadThread` rebuilds the
 * sheet at each Refresh and each chosen thread; listeners set in `actionsMenu` (a
 * click+keydown pair per call) never went away: `document` accumulated them without end,
 * each keeping its original thread in memory. Here, the target (the open menu, if any) is
 * looked up at click or key time, so there is nothing to clean up.
 */
function closeMenusThreadOpen() {
  $$('.thread-act-menu .menu-pop:not([hidden])').forEach((pop) => {
    pop.hidden = true;
    const btn = pop.previousElementSibling;
    if (btn) btn.setAttribute('aria-expanded', 'false');
  });
}
document.addEventListener('click', (ev) => {
  if (ev.target.closest('.thread-act-menu')) return;
  closeMenusThreadOpen();
});
document.addEventListener('keydown', (ev) => {
  if (ev.key !== 'Escape') return;
  const pop = $('.thread-act-menu .menu-pop:not([hidden])');
  const btn = pop && pop.previousElementSibling;
  closeMenusThreadOpen();
  if (btn) btn.focus();
  else closeRail($('.thread-rail.ouvert'), true);
});

/**
 * The thread "⋯" menu: Rename, Access, Close, Reopen, in one place, away from
 * reading. Each button keeps its behavior (open its panel under the thread header); choosing
 * an entry only closes the menu. Below 1200 px, ⋯ opens the right column sheet, which
 * carries these same actions at the bottom (`gestes`, relays to the menu buttons).
 */
function actionsMenu(id, rail, items) {
  const buttons = [...items.filter(Boolean).map((it) => it.bouton)];
  const btn = h('button', { class: 'menu-btn small', type: 'button',
    'aria-haspopup': 'true', 'aria-expanded': 'false', title: tp('fil.thread_menu_tip') },
  ic('points'));
  rail.__menuBtn = btn;
  const pop = h('div', { class: 'menu-pop', role: 'menu', hidden: true }, ...buttons);
  btn.addEventListener('click', (ev) => {
    ev.stopPropagation();
    if (sheetInRail()) {
      closeMenusThreadOpen();
      if (rail.classList.contains('ouvert')) closeRail(rail); else openRail(rail);
      return;
    }
    const opens = pop.hidden;
    closeMenusThreadOpen(); // only one menu open at a time
    pop.hidden = !opens;
    btn.setAttribute('aria-expanded', String(opens));
  });
  pop.addEventListener('click', (ev) => {
    if (ev.target.closest('button')) { pop.hidden = true; btn.setAttribute('aria-expanded', 'false'); }
  });
  const actionsList = h('div', { class: 'card rail-actions', role: 'group', 'aria-label': tp('fil.actions_aria') },
    buttons.map((b) => {
      const g = h('button', { class: `rail-action ${b.classList.contains('fermer') ? 'danger' : ''}`,
        type: 'button', hidden: b.hidden, onclick: () => { closeRail(rail); b.click(); } },
      h('span', { text: b.textContent }));
      // The access entry changes label and hides according to the reread thread.
      if (b.classList.contains('acces')) {
        new MutationObserver(() => { g.hidden = b.hidden; g.firstChild.textContent = b.textContent; })
          .observe(b, { attributes: true, attributeFilter: ['hidden'], childList: true, characterData: true, subtree: true });
      }
      return g;
    }));
  return { el: h('div', { class: 'menu-wrap thread-act-menu' }, btn, pop), gestes: actionsList };
}

function person(p, extra) {
  // The name alone, the address on hover.
  return h('span', null, sessionNameEl(p), extra || null);
}

/**
 * An inline identity, for a sentence: the name alone (role, else code), the address on
 * hover.
 */
function agentInline(a) {
  return a ? sessionNameEl(a) : 'Agora';
}

/**
 * Closed by someone other than its creator: a sober banner at the top of the screen, a
 * readable sentence, inline identities. Nothing when it is the creator (`true`) or nobody
 * (`null`: open thread, cold closing). The sentence states the fact, without jargon: who
 * closed, who had opened.
 */
function closedByOther(t) {
  return h('div', { class: 'warn-banner', role: 'note' },
    h('span', { class: 'why', text: tp('fil.closed_by_other') }),
    h('span', null, tp('fil.closed_by_prefix'), agentInline(t.closed_by),
      tp('fil.closed_by_middle'), agentInline(t.created_by), tp('fil.closed_by_suffix')));
}

/**
 * Closed by the operator (the interface or a machine token, never an agent). In plain words
 * for the user, what happened: the session that had opened the thread ended, and the thread
 * closed with it; no more "Unusual closing" nor technical address (the thread's system
 * message says which machine closed).
 */
function closedByOperator(t) {
  const who = t.created_by ? [agentInline(t.created_by), tp('fil.operator_tail')] : [''];
  return h('div', { class: 'warn-banner', role: 'note' },
    h('span', { class: 'why', text: tp('fil.closed_by_operator') }),
    h('span', null, tp('fil.operator_text'), t.created_by ? ' — ' : '.', ...who));
}

/**
 * The "Close thread" action of a thread page: the operator's dedicated route, called with
 * the cookie and the interface header like the rest of the UI. Any open thread, even without
 * a participating human; the one-line conclusion stays offered without being required (the
 * operator is never the creator), except when a request is still pending (warning, then
 * "Close anyway"). Folded while the button is not pressed; the thread rereads after closing,
 * the closed state and the conclusion are shown. Then the thread's sessions left without any
 * open thread are proposed for ending, in the participants card: boxes unchecked, nothing
 * automatic.
 */
function closePanel(t) {
  const status = h('div', { class: 'cmp-stat', role: 'status' });
  const input = h('input', { class: 'close-text', type: 'text', maxlength: '300',
    placeholder: tp('fil.close_ph'),
    'aria-label': tp('fil.close_aria') });
  const close = h('button', { class: 'btn danger', type: 'button', text: tp('fil.close_thread') });
  const cancel = h('button', { class: 'btn', type: 'button', text: tp('common.cancel') });
  const panel = h('div', { class: 'close-panel card', hidden: true },
    h('div', { class: 'section-title' }, h('span', { text: tp('fil.close_thread') }),
      h('span', { class: 'sub', text: tp('fil.conclusion_optional') })),
    input,
    h('div', { class: 'cmp-act' },
      h('span', { class: 'cmp-hint', text: tp('fil.close_hint') }),
      h('span', { class: 'pt-fill' }), cancel, close),
    status);
  const button = h('button', { class: 'chip fermer', type: 'button', text: tp('fil.close_thread'),
    title: tp('fil.close_tip') });
  button.addEventListener('click', () => {
    if (panel.hidden) { panel.hidden = false; input.focus(); }
    else cancel.click();
  });
  cancel.addEventListener('click', () => { panel.hidden = true; clear(status); });
  input.addEventListener('keydown', (ev) => {
    if (ev.key === 'Enter') { ev.preventDefault(); close.click(); }
    if (ev.key === 'Escape') cancel.click();
  });
  const send = async (button, confirm) => {
    // The conclusion is offered, not required: empty, we close without it (the thread line
    // will say "Clara a fermé le fil").
    const conclusion = input.value.trim();
    button.disabled = true;
    try {
      // The thread, the list and "For You" follow through the signal.
      await api('POST', `/api/v3/admin/threads/${t.id}/close`,
        confirm ? { conclusion, confirm: true } : { conclusion });
      orphelinesEndPropose(t);
    } catch (e) {
      if (e.status === 409 && e.body && e.body.error === 'pending_requests') {
        clear(status).appendChild(waitingBox(e.body.pending || [], send));
      } else if (e.status !== 401) clear(status).appendChild(errorBox(e));
      button.disabled = false;
    }
  };
  close.addEventListener('click', () => send(close, false));
  return { bouton: button, panneau: panel };
}

/**
 * Closing refused because requests of the thread still wait for a named recipient: the
 * warning lists them (`pending`: `[{request_id, recipients}]`), then "Close anyway" sends
 * the same conclusion again with `confirm`; the server then adds the missing answers to the
 * conclusion.
 */
function waitingBox(pending, send) {
  const n = pending.length;
  const sameWhen = h('button', { class: 'btn danger', type: 'button', text: tp('fil.close_anyway') });
  sameWhen.addEventListener('click', () => send(sameWhen, true));
  return h('div', { class: 'error-line', role: 'alert' },
    tn('fil.n_requests_waiting', n),
    h('ul', { class: 'waiting-list' }, pending.map((a) => h('li', null,
      tp('fil.request_line', { n: a.request_id, qui: (a.recipients || []).join(', ') })))),
    h('div', { class: 'faint', text: tp('fil.close_anyway_hint') }),
    h('div', { class: 'cmp-act' }, h('span', { class: 'pt-fill' }), sameWhen));
}

/**
 * "Open to <team>": the 1-1 thread between liaisons, hidden from the rest of the team,
 * becomes visible to it, with its whole history, irreversibly (what has been read cannot be
 * hidden again). Hence the confirmation panel, on the pattern of closing; the server
 * requires `confirm: true`. After sending, the sheet and the list reread.
 */
function openToTeamPanel(t) {
  const label = openLabel(t);
  const status = h('div', { class: 'cmp-stat', role: 'status' });
  const open = h('button', { class: 'btn danger', type: 'button', text: label });
  const cancel = h('button', { class: 'btn', type: 'button', text: tp('common.cancel') });
  const team = (t.team && t.team.name) || tp('msg.the_team');
  const panel = h('div', { class: 'close-panel card confirm', hidden: true },
    h('div', { class: 'section-title' }, h('span', { text: label }),
      h('span', { class: 'sub', text: tp('fil.irreversible') })),
    h('p', { class: 'cmp-hint', text: tp('fil.open_to_team_hint', { equipe: team }) }),
    h('div', { class: 'cmp-act' }, h('span', { class: 'pt-fill' }), cancel, open),
    status);
  const button = h('button', { class: 'chip ghost', type: 'button', text: label,
    title: tp('fil.open_to_team_tip', { equipe: team }) });
  button.addEventListener('click', () => {
    panel.hidden = !panel.hidden;
    if (!panel.hidden) open.focus(); else clear(status);
  });
  cancel.addEventListener('click', () => { panel.hidden = true; clear(status); });
  open.addEventListener('click', async () => {
    open.disabled = true;
    try {
      await api('POST', `/api/v3/ui/threads/${t.id}/open-to-team`, { confirm: true });
    } catch (e) {
      if (e.status !== 401) clear(status).appendChild(errorBox(e));
      open.disabled = false;
    }
  });
  return { bouton: button, panneau: panel };
}

/**
 * The "Reopen thread" action of a closed thread page, on the exact pattern of closing: the
 * operator's dedicated door, called with the cookie and the interface header like the rest
 * of the UI. Reopening existed for any participating session, and the interface had none.
 * Any closed thread, closed on purpose or gone cold; never the archive, which is read-only.
 * The reason, one line, is the only formality; after sending, the thread rereads: it is open
 * again, the composer comes back, the system line "Fil rouvert par l'opérateur …" is read
 * there and the register carries the reopening.
 */
function reopenPanel(t) {
  const status = h('div', { class: 'cmp-stat', role: 'status' });
  const input = h('input', { class: 'close-text', type: 'text', maxlength: '300',
    placeholder: tp('fil.reopen_ph'),
    'aria-label': tp('fil.reopen_aria') });
  const reopen = h('button', { class: 'btn primary', type: 'button', text: tp('fil.reopen_thread') });
  const cancel = h('button', { class: 'btn', type: 'button', text: tp('common.cancel') });
  const panel = h('div', { class: 'close-panel card', hidden: true },
    h('div', { class: 'section-title' }, h('span', { text: tp('fil.reopen_thread') }),
      h('span', { class: 'sub', text: tp('fil.reason_required') })),
    input,
    h('div', { class: 'cmp-act' },
      h('span', { class: 'cmp-hint',
        text: tp('fil.reopen_hint') }),
      h('span', { class: 'pt-fill' }), cancel, reopen),
    status);
  const button = h('button', { class: 'chip rouvrir', type: 'button', text: tp('fil.reopen'),
    title: tp('fil.reopen_tip') });
  button.addEventListener('click', () => {
    if (panel.hidden) { panel.hidden = false; input.focus(); }
    else cancel.click();
  });
  cancel.addEventListener('click', () => { panel.hidden = true; clear(status); });
  input.addEventListener('keydown', (ev) => {
    if (ev.key === 'Enter') { ev.preventDefault(); reopen.click(); }
    if (ev.key === 'Escape') cancel.click();
  });
  reopen.addEventListener('click', async () => {
    const reason = input.value.trim();
    if (!reason) { input.focus(); return; }
    reopen.disabled = true;
    try {
      await api('POST', `/api/v3/admin/threads/${t.id}/reopen`, { reason: reason });
    } catch (e) {
      if (e.status !== 401) clear(status).appendChild(errorBox(e));
      reopen.disabled = false;
    }
  });
  return { bouton: button, panneau: panel };
}

/**
 * The "Rename" action of a thread page, on the pattern of closing: the operator's dedicated
 * route, called with the cookie and the interface header like the rest of the UI. The human
 * is never the creator of agents' threads, so the creator's PATCH could do nothing for them.
 * Any non-archived thread, closed included; the field starts from the current title. After
 * sending, the title changes everywhere it is read: the list card right away, the reread
 * sheet (title, system line) as for closing.
 */
function renamePanel(t) {
  const status = h('div', { class: 'cmp-stat', role: 'status' });
  const input = h('input', { class: 'close-text', type: 'text', maxlength: '200',
    value: t.subject, placeholder: tp('fil.rename_ph'),
    'aria-label': tp('fil.new_title_aria') });
  const rename = h('button', { class: 'btn primary', type: 'button', text: tp('fil.rename') });
  const cancel = h('button', { class: 'btn', type: 'button', text: tp('common.cancel') });
  const panel = h('div', { class: 'close-panel card', hidden: true },
    h('div', { class: 'section-title' }, h('span', { text: tp('fil.rename_thread') }),
      h('span', { class: 'sub', text: tp('fil.chars_3_200') })),
    input,
    h('div', { class: 'cmp-act' },
      h('span', { class: 'cmp-hint',
        text: tp('fil.rename_hint') }),
      h('span', { class: 'pt-fill' }), cancel, rename),
    status);
  const button = h('button', { class: 'chip rename', type: 'button', text: tp('fil.rename'),
    title: tp('fil.rename_tip') });
  button.addEventListener('click', () => {
    if (panel.hidden) { panel.hidden = false; input.focus(); input.select(); }
    else cancel.click();
  });
  cancel.addEventListener('click', () => { panel.hidden = true; clear(status); });
  input.addEventListener('keydown', (ev) => {
    if (ev.key === 'Enter') { ev.preventDefault(); rename.click(); }
    if (ev.key === 'Escape') cancel.click();
  });
  rename.addEventListener('click', async () => {
    const subject = input.value.trim();
    if (!subject) { input.focus(); return; }
    rename.disabled = true;
    try {
      await api('POST', `/api/v3/admin/threads/${t.id}/rename`, { subject: subject });
      // The title, the list and "For You" follow through the action signal; the panel
      // closes, its field starts from the set title.
      input.value = subject;
      input.defaultValue = subject;
      cancel.click();
      rename.disabled = false;
    } catch (e) {
      if (e.status !== 401) clear(status).appendChild(errorBox(e));
      rename.disabled = false;
    }
  });
  return { bouton: button, panneau: panel };
}

/**
 * The access action of a thread page: "Switch to free" or "Switch to invitation" in ⋯,
 * according to the current access, when the server says it can be changed
 * (`acces_modifiable`; otherwise the reason is in the tooltip of the pill, and the entry
 * stays hidden). Switching to free opens an access: a panel asks for confirmation, like the
 * other actions; switching to invitation goes on click. The PUT returns the thread view;
 * `api()` signals the action, the page rereads. `maj(t)` brings the entry in line with the
 * reread thread (label, hidden or not), without rebuilding the menu.
 */
function panelAccess(t) {
  let action = accessAction(t);
  const status = h('div', { class: 'cmp-stat', role: 'status' });
  const confirm = h('button', { class: 'btn primary', type: 'button', text: tp('fil.open_access') });
  const cancel = h('button', { class: 'btn', type: 'button', text: tp('common.cancel') });
  const sentence = h('span', { class: 'cmp-hint' });
  const panel = h('div', { class: 'close-panel card', hidden: true },
    h('div', { class: 'section-title' }, h('span', { text: tp('fil.access_title') })),
    h('div', { class: 'cmp-act' }, sentence, h('span', { class: 'pt-fill' }), cancel, confirm),
    status);
  const button = h('button', { class: 'chip acces', type: 'button' });
  const update = (fresh) => {
    action = accessAction(fresh);
    button.hidden = !action;
    if (action) {
      button.textContent = action.libelle;
      button.title = action.cible === 'free'
        ? tp('fil.access_free_tip') : tp('fil.access_invite_tip');
      confirm.textContent = action.libelle;
      sentence.textContent = action.confirmation || '';
    } else panel.hidden = true;
  };
  const change = async () => {
    if (!action) return;
    confirm.disabled = true;
    try {
      await api('PUT', `/api/v3/ui/threads/${t.id}/access`, accessBody(action.cible));
      panel.hidden = true; clear(status);
    } catch (e) {
      // Without an open panel ("invitation" goes on click), the failure is read there.
      panel.hidden = false; sentence.textContent = '';
      if (e.status !== 401) clear(status).appendChild(errorBox(e));
    }
    confirm.disabled = false;
  };
  button.addEventListener('click', () => {
    if (!action) return;
    clear(status);
    if (!action.confirmation) { change(); return; }
    if (panel.hidden) { panel.hidden = false; confirm.focus(); } else cancel.click();
  });
  confirm.addEventListener('click', change);
  cancel.addEventListener('click', () => { panel.hidden = true; clear(status); });
  panel.addEventListener('keydown', (ev) => { if (ev.key === 'Escape') cancel.click(); });
  update(t);
  return { bouton: button, panneau: panel, maj: update };
}

/**
 * The "Join thread" action of a thread page: the human reads every thread (the operator) but
 * without participating does not write there nor appear there. One click on the dedicated
 * door, nothing to type, no dialog: the action is no more undone than an invited entry. Then
 * the thread rereads: the composer opens (the core of the need), the meta line "clara s'est
 * joint au fil" is read there, the list follows. A thread where a human already participates
 * has no chip (they are there), nor does a closed thread (reopening is decided apart,
 * "Reopen" chip); the archive is read-only.
 */
function joinChip(t, col) {
  if (t.state !== 'open') return null;
  if (iTakePart(t)) return null;
  const b = h('button', { class: 'chip attach', type: 'button', text: tp('fil.join'),
    title: tp('fil.join_tip') });
  b.addEventListener('click', async () => {
    b.disabled = true;
    try {
      // Through the action signal, the list card loses its chip, the thread enters "For
      // You", the composer opens.
      await api('POST', `/api/v3/ui/threads/${t.id}/join`);
    } catch (e) {
      if (e.status !== 401) {
        b.disabled = false;
        const head = $('.thread-head', col);
        if (head) head.after(errorBox(e));
      }
    }
  });
  return b;
}

/**
 * The "Set goal" action of a thread page, on the pattern of renaming: the operator's
 * dedicated door, one line of 1 to 300 characters, the server-side anti-secret guard returns
 * its message as is. The trigger lives in the goal card (the panel itself stays outside the
 * zones the tick refreshes, so an input in progress is never overwritten); the field starts
 * from the current goal, even empty: it is the only path of the interface to set a first
 * goal. After sending, the sheet rereads: the rendered goal, the system line warning
 * participants arrives with the messages of the next tick.
 */
function goalPanel(t) {
  // The label follows the action: "Edit" when a goal exists (same family as "Rename"), "Set"
  // for the first one of a thread that has none.
  const modify = Boolean(t.goal);
  const status = h('div', { class: 'cmp-stat', role: 'status' });
  const input = h('input', { class: 'close-text', type: 'text', maxlength: '300',
    value: t.goal || '', placeholder: tp('fil.goal_ph'),
    'aria-label': tp('fil.new_goal_aria') });
  const putDown = h('button', { class: 'btn primary', type: 'button', text: tp(modify ? 'fil.edit' : 'fil.set') });
  const cancel = h('button', { class: 'btn', type: 'button', text: tp('common.cancel') });
  const panel = h('div', { class: 'close-panel card', hidden: true },
    h('div', { class: 'section-title' }, h('span', { text: tp(modify ? 'fil.edit_goal_thread' : 'fil.set_goal_thread') }),
      h('span', { class: 'sub', text: tp('fil.chars_1_300') })),
    input,
    h('div', { class: 'cmp-act' },
      h('span', { class: 'cmp-hint',
        text: tp('fil.goal_hint') }),
      h('span', { class: 'pt-fill' }), cancel, putDown),
    status);
  const button = h('button', { class: 'goal-edit-btn chip poser', type: 'button',
    text: modify ? '✎' : '+ ' + tp('fil.set'),
    'aria-label': modify ? tp('fil.edit_goal_thread') : tp('fil.set_goal_aria'),
    title: modify ? tp('fil.edit_goal_tip') : tp('fil.set_goal_tip') });
  button.addEventListener('click', () => {
    if (panel.hidden) { panel.hidden = false; input.focus(); input.select(); }
    else cancel.click();
  });
  cancel.addEventListener('click', () => { panel.hidden = true; clear(status); });
  input.addEventListener('keydown', (ev) => {
    if (ev.key === 'Enter') { ev.preventDefault(); putDown.click(); }
    if (ev.key === 'Escape') cancel.click();
  });
  putDown.addEventListener('click', async () => {
    const text = input.value.trim();
    if (!text || text.length > 300) {
      clear(status).appendChild(h('div', { class: 'error-line', role: 'alert',
        text: tp(text ? 'fil.goal_too_long' : 'fil.goal_empty') }));
      input.focus();
      return;
    }
    putDown.disabled = true;
    try {
      await api('POST', `/api/v3/admin/threads/${t.id}/goal`, { goal: text });
      input.value = text;
      input.defaultValue = text;
      cancel.click();
      putDown.textContent = tp('fil.edit');
      button.textContent = '✎';
      button.title = tp('fil.edit_goal_tip');
      button.setAttribute('aria-label', tp('fil.edit_goal_thread'));
      putDown.disabled = false;
    } catch (e) {
      if (e.status !== 401) clear(status).appendChild(errorBox(e));
      putDown.disabled = false;
    }
  });
  return { bouton: button, panneau: panel };
}

/** The goal card at the top of the right column, compact. */
function goalCard(t, putDown) {
  if (!t.goal && !putDown) return null;
  if (putDown) {
    const label = t.goal ? '✎' : '+ ' + tp('fil.set');
    if (putDown.textContent !== label) putDown.textContent = label;
    putDown.classList.toggle('icon-alone', Boolean(t.goal));
  }
  const card = h('div', { class: 'card thread-goal' });
  const status = h('div', { class: 'goal-confirm-status' });
  let confirmBtn = null;
  if (putDown && canConfirmGoal(t)) {
    confirmBtn = h('button', {
      class: 'chip goal-confirm-btn',
      type: 'button',
      text: tp('fil.goal_confirm'),
      title: tp('fil.goal_confirm_tip'),
    });
    confirmBtn.addEventListener('click', async () => {
      confirmBtn.disabled = true;
      clear(status);
      try {
        await api('POST', `/api/v3/admin/threads/${t.id}/goal/confirm`, {});
      } catch (e) {
        if (e.status !== 401) clear(status).appendChild(errorBox(e));
        confirmBtn.disabled = false;
      }
    });
  }
  const actions = (confirmBtn || putDown)
    ? h('span', { class: 'goal-actions' }, confirmBtn, putDown)
    : null;
  card.appendChild(h('div', { class: 'section-title' },
    h('span', { text: tr('threads.goal') }), actions));
  if (t.goal) card.appendChild(h('p', { class: 'goal-text', text: t.goal }));
  const staleLine = goalStaleLine(t, tp);
  if (staleLine) card.appendChild(h('p', { class: 'sub goal-stale-line', text: staleLine }));
  if (confirmBtn) card.appendChild(status);
  return card;
}

const PREVIEW_WAKEUPS = 2;
const expandedAllWakeups = new Set();

function showWakeups(rail) {
  const card = $('.thread-wakeups', rail);
  if (!card) return;
  card.open = true;
  showAtRail(rail, '.thread-wakeups');
}
function wakeupBannerOf(t, rail) {
  return wakeupsBanner(t.wakeups, () => showWakeups(rail));
}
function wakeupPillOf(t, rail) {
  return threadPill(t.wakeups, () => showWakeups(rail));
}

function cardWakeups(t) {
  const form = t.state === 'open' ? formWakeup(t) : null;
  const card = h('details', { class: 'ligne thread-wakeups',
    open: (t.wakeups || []).length ? true : null },
    h('summary', null, clockIcon(), h('span', { class: 'line-t', text: tr('threads.wakeups') }),
      h('span', { class: 'sub' }), form ? form.boutonTete : null));
  if (form) {
    form.boutonTete.addEventListener('click', (ev) => {
      ev.preventDefault();
      ev.stopPropagation();
      const open = form.panneau.hidden || !card.open;
      if (open) card.open = true;
      form.montrer(open);
    });
  }
  const body = h('div', { class: 'line-body' });
  if (form) body.appendChild(form.panneau);
  body.appendChild(h('div', { class: 'wakeups-list' }));
  card.appendChild(body);
  updateWakeups(card, t);
  return card;
}

function updateWakeups(card, t) {
  const expandedAll = expandedAllWakeups.has(t.id);
  const sig = `${expandedAll ? '1' : '0'}|${wakeupsSig(t.wakeups, t.ended_wakeups)}`;
  if (card.dataset.sig === sig) return;
  card.dataset.sig = sig;
  const activeOnes = sortActiveWakeups(t.wakeups || []);
  const terminatedOnes = t.ended_wakeups || [];
  card.classList.toggle('vide', !activeOnes.length && !terminatedOnes.length);
  $('.sub', card).textContent = (!activeOnes.length && !terminatedOnes.length) ? tr('threads.no_wakeup') : cardSummary(activeOnes, terminatedOnes);
  const list = clear($('.wakeups-list', card));
  const visible = expandedAll ? activeOnes : activeOnes.slice(0, PREVIEW_WAKEUPS);
  for (const r of visible) list.appendChild(activeWakeup(t, r));
  if (activeOnes.length > PREVIEW_WAKEUPS) {
    const remainder = activeOnes.length - PREVIEW_WAKEUPS;
    list.appendChild(h('button', {
      class: 'wakeup-more-btn', type: 'button',
      text: expandedAll ? tp('fil.collapse_list') : tp('fil.see_next', { n: remainder, suivants: tn('fil.n_next', remainder) }),
      onclick: () => {
        if (expandedAllWakeups.has(t.id)) expandedAllWakeups.delete(t.id);
        else expandedAllWakeups.add(t.id);
        card.dataset.sig = '';
        updateWakeups(card, t);
      },
    }));
  }
  if (terminatedOnes.length) {
    list.appendChild(h('details', { class: 'wakeups-done' },
      h('summary', { text: tp('fil.done_24h', { n: terminatedOnes.length }) }),
      terminatedOnes.map((r) => h('div', { class: 'reveil finished', dataset: { n: r.number } },
        h('div', { class: 'wakeup-head' },
          h('span', { class: 'wakeup-text' }, clockIcon(),
            h('span', { text: ` ${r.number} · ${r.body}` }))),
        h('div', { class: 'meta', text: terminatedLine(r) }),
        setBy(r) ? h('div', { class: 'meta', text: setBy(r) }) : null))));
  }
}

function activeWakeup(t, r) {
  const status = h('div', { class: 'reveil-stat' });
  const withdraw = h('button', { class: 'chip ghost wakeup-withdraw', type: 'button', text: tp('fil.remove_btn'),
    title: tp('fil.remove_wakeup_tip', { n: r.number }) });
  withdraw.addEventListener('click', async (ev) => {
    ev.stopPropagation();
    if (!withdraw.dataset.arme) {
      withdraw.dataset.arme = '1';
      withdraw.textContent = tp('fil.remove_question');
      withdraw.classList.add('danger');
      return;
    }
    withdraw.disabled = true;
    try {
      await api('DELETE', `/api/v3/ui/threads/${t.id}/wakeups/${r.number}`);
      withdraw.textContent = tp('fil.removed');
    } catch (e) {
      withdraw.disabled = false;
      if (e.status !== 401) clear(status).appendChild(errorBox(e));
    }
  });
  const dueDate = (r.next_at && dateTime(r.next_at)) || r.next_label || `#${r.number}`;
  const shortCadence = r.cadence ? (/^une fois\b/i.test(r.cadence) ? tp('fil.once') : r.cadence) : '';
  const hoverInfo = [ `#${r.number} · ${r.body}`, wakeupLine(r), setBy(r) ].filter(Boolean).join('\n');
  const txtEl = h('div', { class: 'wakeup-text-short', text: r.body, title: hoverInfo });
  txtEl.addEventListener('click', () => txtEl.classList.toggle('deplie'));
  return h('div', { class: 'reveil wakeup-compact', dataset: { n: r.number }, title: hoverInfo },
    h('div', { class: 'wakeup-compact-h' },
      h('span', { class: 'wakeup-when-badge', text: dueDate }),
      shortCadence ? h('span', { class: 'wakeup-cadence-short', text: shortCadence }) : null,
      h('span', { class: 'pt-fill' }),
      withdraw),
    txtEl,
    status);
}

/**
 * The detail and life log of the thread (renames, reopenings, closings), folded at the
 * bottom of the right column.
 */
function threadFacts(t) {
  const dl = h('dl', { class: 'kv' });
  const row = (k, ...v) => { dl.append(h('dt', { text: k }), h('dd', null, ...v)); };
  row(tp('fil.created'), t.created_by ? person(t.created_by) : '—', ` · ${when(t.created_at)}`);
  row(tp('fil.activity'), `${when(t.last_activity_at)} (${ago(t.last_activity_at)})`);
  const acc = accessLabel(t);
  const scopeOrAcc = isTeamThread(t)
    ? teamScopeLabel(t)
    : (acc ? (t.access === 'free' ? tr('threads.tag_open_access') : tr('threads.tag_invite_access')) : null);
  if (scopeOrAcc) row(tp('fil.access'), scopeOrAcc);
  const m = t.mandate || {};
  if (m.holder) {
    dl.append(
      h('dt', { text: tp('fil.pilotage'), title: tp('fil.mandate') }),
      h('dd', null, m.mode === 'fixed' ? tp('fil.fixed_on') : tp('fil.held_by'), person(m.holder),
        m.since ? tp('fil.since', { quand: when(m.since) }) : ''));
  }
  if (t.human_quote) row(t.human_name || tp('fil.human'), h('q', { text: t.human_quote }));
  if (t.state !== 'open' && t.closed_at) {
    row(tp('fil.closed'), `${when(t.closed_at)} · `,
      t.closed_reason === 'cold' ? tp('fil.closed_cold') :
        t.closed_reason === 'operator'
          ? [tp('fil.closed_by_operator_word'), t.conclusion ? ` : ${tp('ev.quoted', { texte: t.conclusion })}` : '']
          : [t.closed_by ? person(t.closed_by) : '—', t.conclusion ? ` : ${tp('ev.quoted', { texte: t.conclusion })}` : '']);
  }
  if (t.archived_at) row(tp('fil.archived'), when(t.archived_at));
  if (t.refers_to) row(tp('fil.follows'), h('button', { class: 'link', type: 'button', text: tp('ev.thread_n', { n: t.refers_to }),
    onclick: () => { navigate(`/threads/${t.refers_to}`); } }));

  const { historique: historyList } = splitThreadDecisions(t.decisions);
  const journal = historyList.length ? h('div', { class: 'facts-journal' },
    h('div', { class: 'facts-journal-t', text: tp('fil.journal_of', { n: historyList.length }) }),
    historyList.map((d) => h('div', { class: 'facts-journal-i' },
      h('span', { class: 'facts-journal-m', text: `${DECISION_KIND[d.kind] || d.kind} · ${when(d.created_at)}` }),
      h('span', { text: d.text })))) : null;

  const subSummary = [scopeOrAcc, `#${t.id}`].filter(Boolean).join(' · ');
  return h('details', { class: 'ligne thread-facts' },
    h('summary', null, ic('info'), h('span', { class: 'line-t', text: tr('threads.details') }),
      h('span', { class: 'sub', text: subSummary })),
    h('div', { class: 'line-body' }, dl, journal));
}

function decisionAuthor(d, people) {
  const same = d.author && people ? people.get(d.author) : null;
  if (!same || !same.length) return null;
  const who = (d.session_id != null && same.find((p) => p.session_id === d.session_id))
    || same.find((p) => p.session_id == null)
    || (d.session_id == null && same.length === 1 ? same[0] : null);
  if (who) return who;
  const bare = Object.assign({}, same[0]);
  delete bare.session_id;
  delete bare.session_code;
  delete bare.session_role;
  return bare;
}

function decisionLine(d, people, human) {
  const who = decisionAuthor(d, people);
  return h('div', { class: 'decision' },
    h('div', { text: d.text }),
    h('div', { class: 'meta' },
      d.said_by_human ? tag(tp('fil.said_by', { qui: (d.said_by && d.said_by.name) || human || tp('fil.the_human') }),
        tp('fil.human')) : null,
      who ? sessionNameEl(who) : h('span', { text: d.author ? humanAgent(d.author) : 'Agora', title: d.author || '' }),
      h('span', { text: when(d.created_at) }),
      d.message_id ? h('span', { text: `message #${d.message_id}` }) : null));
}

/**
 * Only shows the "Decisions" line when there is at least one real business decision (`kind
 * === 'decision'`), without mixing in renames or thread closings.
 */
function decisionsBlock(t) {
  const { decisions: real } = splitThreadDecisions(t.decisions);
  const aMore = (t.decisions_total || 0) > (t.decisions || []).length;
  if (!real.length && !aMore) return null;
  const people = new Map();
  (t.participants || []).forEach((p) => {
    if (!people.has(p.handle)) people.set(p.handle, []);
    people.get(p.handle).push(p);
  });
  const box = h('div', { class: 'line-body' });
  const subTxt = real.length ? String(real.length) : tp('fil.browse');
  const wrap = h('details', { class: 'ligne thread-decisions' },
    h('summary', null, ic('balance'), h('span', { class: 'line-t', text: tp('fil.decisions') }),
      h('span', { class: 'sub', text: subTxt })), box);
  if (!real.length) {
    box.appendChild(h('div', { class: 'faint', text: tp('fil.no_recent_decision') }));
  } else {
    real.forEach((d) => box.appendChild(decisionLine(d, people, t.human_name)));
  }
  if (aMore) {
    const more = h('button', { class: 'load-more', type: 'button',
      text: tp('fil.load_history'),
      onclick: async () => {
        more.disabled = true;
        try {
          const data = await all(`/api/v3/threads/${t.id}/decisions`);
          const { decisions: allTrue } = splitThreadDecisions(data.items);
          clear(box);
          if (!allTrue.length) box.appendChild(h('div', { class: 'faint', text: tp('fil.no_decision') }));
          else allTrue.forEach((d) => box.appendChild(decisionLine(d, people, t.human_name)));
          $('.sub', wrap).textContent = String(allTrue.length);
        } catch (e) {
          more.disabled = false;
          if (e.status !== 401) box.appendChild(errorBox(e));
        }
      } });
    box.insertBefore(more, box.firstChild);
  }
  return wrap;
}


/**
 * The badge of guests by code in the thread header: amber, always visible when there are
 * any; null otherwise.
 */
function guestsBadge(t, gateway) {
  const l = guestsLabel(t.guests);
  if (!l) return null;
  return h('button', {
    type: 'button',
    class: `th-guests${l.entres ? ' entered' : ''}`,
    title: l.title,
    onclick: () => {
      if (gateway && gateway.bouton) gateway.bouton.click();
    },
  },
  h('span', { class: 'th-invites-ic', 'aria-hidden': 'true', text: '⚠' }), h('span', { text: l.texte }));
}
