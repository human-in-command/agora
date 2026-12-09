/*
 * Agora v2 — the user's interface, participants.js:
 * the participants of a thread: context gauge, badges, cascade add and spawn through the
 * common component of participant-picker.js, the actions of a session through the common "⋯"
 * menu of session-actions.js (the same full menu as the Sessions screen and the Network view,
 * "Leave this thread" in the ⋯ of one's own badge, the proposal to end orphan sessions when
 * the thread closes), listening.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, $$, sessionAddress, ago, all, api, modelBadge, clear, SESSION_STATE, sessionState, h, navigate,
  agoView, HUMAN_TYPE, identText, doSessionName, parse, textPresence, when } from './core.js';
import { localizeServerText, tp } from './i18n-pure.js';
import { decimalMark } from './formats-pure.js';
import { blockedText, POLL_DELAY_MS } from './core-pure.js';
import { unfilteredPath } from './context-filter-pure.js';
import { presenceLine, guestsSig, isGatewayParticipant } from './guest-presence-pure.js';
import { humanPresenceLine, humanLastMessageText } from './human-presence-pure.js';
import { GAUGE_THRESHOLD } from './sessions-pure.js';
import { notePulseClock, getCurrentUser } from './state.js';
import { authorName } from './messages.js';
import { cognitiveTierForSession } from './model-selection-pure.js';
import { effortLevel } from './model-pure.js';
import { participantsWindow, updateOffersOpen, openNewThread } from './participant-picker.js';
import { teamCandidates } from './layouts.js';
import { teamParticipantTitle, participantOwnerLabel, groupTeamParticipants } from './layout-pure.js';
import { strip, orphelinesStrip, handoffNoteStrip, handoffStrip, renameStrip, terminateStrip,
  menuButton, closeMenu, humanItems, threadSessionItems, readSessions, forgetSessions, doOpenMenu } from './session-actions.js';
import { canRemoveParticipant, isMyLine, orphanSessions } from './session-actions-pure.js';
import { reasonCounter, validCause, CAUSE_MAX } from './departure-pure.js';
import { participantMarkEl } from './activity.js';
import { toolOf } from './network-pure.js';
import { t as tr } from './i18n.js';

/**
 * The participants, condensed: one badge per head (repository (or tool), session "code" when
 * the participant designates one, "creator" tag), on wrapping lines, folded beyond six ("+2"
 * unfolds). What the room takes away lives on hover: handle, full identity, entry, visible
 * history, listening. Always visible, these heads are read without scrolling to the messages
 * (rail on the right on large screens).
 */
const FOLD_PEOPLE = 6;

// -- context gauge -----------------------------------------------------------------------
//
// Only for a MEASURED session (the machine service of its machine reports model, context,
// mid-turn): without a measure, no gauge. A stale measure (live session, mute machine) keeps
// its figure, greyed, with its age: never read as fresh. The window comes from the machine
// (declared with the catalogue of its tool), otherwise from the adapter, otherwise from the
// catalogue per model (with its reliability), otherwise unknown: the gauge then says the
// absolute value, without a percentage.
//
// The measure carries ITS AGE, everywhere it is displayed: the figure measures the last
// assistant message; after a compaction it is the footprint of the compaction, and it can be
// old.

// the rule of thresholds (50 / 85) is in sessions-pure.js, a single source.
export { GAUGE_THRESHOLD };
const kTok = (n) => (n >= 1e6 ? `${decimalMark((n / 1e6).toFixed(n % 1e6 ? 2 : 0))} M`
  : n >= 1000 ? `${Math.round(n / 1000)} k` : String(n));
const thousands = (n) => String(n).replace(/\B(?=(\d{3})+(?!\d))/g, '\u202f');

/** An account without any thread does not stay in front of an empty screen. */
export function startupCard() {
  return h('div', { class: 'card pt-startup' },
    h('div', { class: 'pp-title', text: tp('start.title') }),
    h('div', { class: 'pt-startup-l' }, h('span', { text: tp('start.thread') }),
      h('button', { class: 'btn small primary', type: 'button', text: tp('threads.new_btn'),
        onclick: () => openNewThread() })),
    h('div', { class: 'pt-startup-l' }, h('span', { text: tp('start.machine') }),
      h('button', { class: 'btn small', type: 'button', text: tp('start.machine_btn'),
        onclick: () => navigate('/machines') })));
}

/**
 * The age of the measure, sober: "3 min ago", "2 h ago", and the date beyond a day.
 * `measured_for`: when the value was taken, said by the machine; without it (old connector),
 * reception.
 */
export function measureAge(m) {
  const iso = m && (m.measured_for || m.measured_at);
  const d = iso && parse(iso);
  if (!d) return null;
  const s = (Date.now() - d.getTime()) / 1000;
  return s >= 45 && s >= 86400 ? tp('ppl.the_x', { quand: when(iso) }) : ago(iso);
}

// Keys, translated at use.
const RELIABILITY = { official: 'machines.reliability_official',
  observed: 'machines.reliability_observed', assumed: 'machines.reliability_assumed' };
const WINDOW_SOURCE = { connector: 'ppl.source_host', adapter: 'ppl.source_session',
  catalogue: 'ppl.source_catalog', modele: 'ppl.source_suffix', family: 'ppl.source_family' };

export function measuresText(m) {
  // states are never mute: a failure says its reason, a cumulative total does not compare to
  // a window, an old value is said.
  if (m.state === 'failed') {
    return [tp('ppl.measure_failed', { raison: m.reason || tp('machines.reason_unknown') }),
      measureAge(m) ? tp('ppl.said', { age: measureAge(m) }) : null].filter(Boolean).join(' · ');
  }
  const win = m.nature === 'cumulative' ? null : m.context_max != null
    ? `${thousands(m.context_used ?? 0)} / ${thousands(m.context_max)} (${m.percent} %)`
    : m.context_used != null ? tp('ppl.tokens_unknown_window', { n: thousands(m.context_used) }) : null;
  const total = m.nature === 'cumulative'
    ? tp('ppl.not_measurable') : null;
  const source = WINDOW_SOURCE[m.context_max_source];
  const reliability = RELIABILITY[m.context_max_reliability]
    ? tp(RELIABILITY[m.context_max_reliability]) : m.context_max_reliability;
  return [tp('ppl.context_of', { valeur: win || total || tp('ppl.not_measured') }),
    m.context_max != null && m.context_max_source && m.nature !== 'cumulative'
      ? tp('ppl.window_of', { source: source ? tp(source) : m.context_max_source,
        fiabilite: reliability ? ` (${reliability})` : '' }) : null,
    // "mid-turn" is the "busy" state, said apart.
    // "connector" (internal vocabulary) replaced by an ordinary word: the machine that no
    // longer measures, not its connector.
    m.stale ? tp('ppl.stale_measure', { age: measureAge(m) })
      : measureAge(m) ? tp('machines.measured', { ago: measureAge(m) }) : null,
    m.value_stale ? tp('ppl.old_value') : null].filter(Boolean).join(' · ');
}

/**
 * The gauge: a bar, its figure (percentage, else absolute value) and the age of the measure.
 * `courte`: in a participant badge. A failure renders its "failed" badge (the reason on
 * hover), a cumulative total its bare value, never a bar.
 */
export function gauge(m, short, opts) {
  const age = measureAge(m);   // its age, next to the figure (on hover only in the rail)
  const showAge = !!(age && (!(opts && opts.sansAgeFrais) || m.stale || m.state === 'failed'));
  if (m.state === 'failed') {
    return h('span', { class: `gauge echec${short ? ' brief' : ''}`,
      title: measuresText(m), role: 'img', 'aria-label': tp('ppl.measure_failed_short') },
      h('span', { class: 'jg-txt', text: tp('ppl.failed') }),
      showAge ? h('span', { class: 'jg-age', text: age }) : null);
  }
  const pct = m.percent;
  const tier = pct == null ? 'inconnue' : pct >= GAUGE_THRESHOLD.haut ? 'haut'
    : pct >= GAUGE_THRESHOLD.moyen ? 'moyen' : 'bas';
  const bar = h('span', { class: 'jg-bar', 'aria-hidden': 'true' },
    h('span', { class: 'jg-full', style: `width:${Math.max(0, Math.min(100, pct ?? 0))}%` }));
  const figure = pct != null ? `${pct} %`
    : m.nature === 'cumulative' ? tp('ppl.not_measurable_short') : kTok(m.context_used ?? 0);
  return h('span', { class: `gauge ${tier}${short ? ' brief' : ''}${m.in_turn ? ' tour' : ''}${m.stale ? ' perimee' : ''}${m.value_stale ? ' dimmed' : ''}`,
    title: measuresText(m), role: 'img',
    'aria-label': (pct != null ? tp('machines.context', { pct }) : tp('ppl.context_tokens', { n: kTok(m.context_used ?? 0) }))
      + (age ? tp('ppl.measured_comma', { age }) : '') + (m.stale ? tp('ppl.stale_comma') : '') },
    pct != null ? bar : null,
    h('span', { class: 'jg-txt', text: figure }),
    showAge ? h('span', { class: 'jg-age', text: age }) : null);
}

// -- the cognitive tier of a session -------------------------------------------------------
//
// A session shows its tier of the cognitive 5-tier scale (Fast / Standard / Advanced /
// Expert / Max) instead of its raw model slug: the tier reads at a glance, the exact
// model + reasoning effort stays on hover. The tier comes from the arbitration view
// (GET /api/v3/ui/model-selection), reread at most every 60 s; a card already built is
// patched in place when the view arrives, like the "lent by" marks. Without a resolvable
// tier, the model pill of model-pure.js stays (and nothing at all without a model).

let arbitration = { at: 0, view: null, pending: false };

function readArbitration() {
  if (arbitration.view && Date.now() - arbitration.at < 60000) return arbitration.view;
  if (arbitration.pending) return arbitration.view;
  arbitration.pending = true;
  api('GET', '/api/v3/ui/model-selection')
    .then((view) => {
      arbitration = { at: Date.now(), view, pending: false };
      applyCognitiveTiers();
    })
    .catch(() => { arbitration.pending = false; });
  return arbitration.view;
}

/** The tier badge of a session participant, or null when nothing says its tier. */
function cognitiveBadge(p) {
  const t = cognitiveTierForSession(p, arbitration.view);
  if (!t) return null;
  return h('span', { class: 'tag modele ppl-niveau', text: t.label,
    title: t.tooltip || t.label, 'aria-label': t.tooltip || t.label });
}

/**
 * Puts the tier of each session of the participants card in place, once the arbitration
 * view is known: the raw model pill gives way to the cognitive tier (the exact model +
 * effort stays on hover); an unresolved model keeps its pill.
 */
function applyCognitiveTiers() {
  const card = $('.thread-people');
  if (!card || !arbitration.view) return;
  $$('.ppl[data-tier-model]', card).forEach((chip) => {
    const badge = $('.ppl-l2 .tag.modele', chip);
    if (!badge || badge.classList.contains('ppl-niveau')) return;
    const t = cognitiveTierForSession(
      { model: chip.dataset.tierModel, effort: chip.dataset.tierEffort || null }, arbitration.view);
    if (!t) return;
    badge.classList.add('ppl-niveau');
    badge.textContent = t.label;
    badge.title = t.tooltip || t.label;
    badge.setAttribute('aria-label', t.tooltip || t.label);
  });
}

// -- the icon of an agent's tool -----------------------------------------------------------
//
// The badge says the tool at a glance, with the same drawing as the Network view ("the icon
// says the tool"): Claude Code as an eight-ray sun, Cursor as a triple-striped hexagon,
// ZCode as a zebra diamond, others as a dotted circle, in line style like the thread icons
// (thread.js). The family comes from `outilDe` (network-pure.js); the tool name stays on the
// badge hover (`identText`).
const TOOL_STROKES = {
  claude: ['M12 3a9 9 0 1 1 0 18 9 9 0 0 1 0-18Z',
    'M6.4 6.4l11.2 11.2M17.6 6.4 6.4 17.6M12 3.8v16.4M3.8 12h16.4'],
  cursor: ['M12 3l7.8 4.5v9L12 21l-7.8-4.5v-9Z', 'M12 12V3M12 12l7.8 4.5M12 12l-7.8 4.5'],
  zcode: ['M12 3l9 9-9 9-9-9Z', 'M8 8h8l-8 8h8'],
  // Codex as a terminal, the ">_" prompt
  codex: ['M6 4h12a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2Z',
    'M8 9l3 3-3 3M13 15h3'],
  // Gemini as a four-pointed star with curved sides
  gemini: ['M12 3Q13.2 10.8 21 12Q13.2 13.2 12 21Q10.8 13.2 3 12Q10.8 10.8 12 3Z'],
  autre: ['M12 3a9 9 0 1 1 0 18 9 9 0 0 1 0-18Z', 'M12 12h.01'],
};
function toolIcon(agentKind) {
  const family = toolOf(agentKind);
  const NS = 'http://www.w3.org/2000/svg';
  const svg = document.createElementNS(NS, 'svg');
  for (const [k, v] of [['viewBox', '0 0 24 24'], ['width', '13'], ['height', '13'],
    ['aria-hidden', 'true'], ['class', `ppl-tool ic-outil-${family}`]]) svg.setAttribute(k, v);
  // a sheet icon without a drawing here (Gemini once froze the thread it entered) takes that
  // of `autre`, never an error.
  for (const d of TOOL_STROKES[family] || TOOL_STROKES.autre) {
    const p = document.createElementNS(NS, 'path');
    for (const [k, v] of [['d', d], ['fill', 'none'], ['stroke', 'currentColor'],
      ['stroke-width', d.endsWith('h.01') ? '2.6' : '1.4'], ['stroke-linecap', 'round'],
      ['stroke-linejoin', 'round']]) p.setAttribute(k, v);
    svg.appendChild(p);
  }
  return svg;
}

// Cached team agents owner map (teamId -> { at, owners: Map<lowercaseName, displayName> })
// so team threads can show "lent by <owner>" on participants and messages without spamming.
const teamOwnersCache = new Map();

function readTeamAgentsOwners(teamId) {
  if (!teamId) return Promise.resolve(null);
  const c = teamOwnersCache.get(teamId);
  if (c && Date.now() - c.at < 30000) return Promise.resolve(c.owners);
  return api('GET', `/api/v3/ui/teams/${teamId}/agents`)
    .then((r) => {
      const owners = new Map();
      for (const a of (r && r.items) || []) {
        const who = a.owner && (a.owner.display_name || a.owner.login);
        if (a.name && who) owners.set(String(a.name).toLowerCase(), String(who));
      }
      teamOwnersCache.set(teamId, { at: Date.now(), owners });
      return owners;
    })
    .catch(() => (c ? c.owners : null));
}

function applyTeamOwnersToDom(owners) {
  if (!owners || !owners.size) return;
  $$('.thread-people .ppl.lent[data-lent-agent]').forEach((chip) => {
    const owner = owners.get(chip.dataset.lentAgent);
    if (!owner) return;
    let badge = $('.ppl-lent', chip);
    if (!badge) {
      badge = h('span', { class: 'ppl-lent' });
      const l2 = $('.ppl-l2', chip);
      if (l2) l2.prepend(badge);
      else chip.appendChild(h('div', { class: 'ppl-l2' }, badge));
    }
    badge.textContent = tp('disp.lent_by', { qui: owner });
    badge.hidden = false;
  });
  $$('.messages .msg[data-lent-agent]').forEach((msgEl) => {
    const owner = owners.get(msgEl.dataset.lentAgent);
    if (!owner) return;
    msgEl.classList.add('msg-lent-agent');
    const who = $('.msg-who', msgEl);
    if (!who) return;
    let badge = $('.msg-lent', who);
    if (!badge) {
      badge = h('span', { class: 'msg-lent' });
      const nameEl = $('.msg-name', who);
      if (nameEl) nameEl.after(badge);
      else who.appendChild(badge);
    }
    badge.textContent = tp('disp.lent_by', { qui: owner });
    badge.hidden = false;
  });
}

function pplChip(p, codes, actionsList, team, me, ownersMap) {
  const human = p.agent_type === HUMAN_TYPE;
  // The full address at the top of the hover, then the path; the declared presence, apart
  // from the state (added as the last line).
  const title = [human ? (p.handle || authorName(p)) : sessionAddress(p),
    // A human by their name, never "no repository › human": they read through the interface,
    // not through a session that would have a state.
    human ? tp('ppl.human_reads', { nom: authorName(p) }) : identText(p),
    human ? null
      : p.session_code ? textPresence(p)
      : p.session_id != null ? tp('ppl.session_n', { n: p.session_id })
      : tp('ppl.all_sessions_count'),
    p.role === 'creator' ? tp('ppl.thread_creator') : tp('ppl.member'),
    tp('ppl.joined', { quand: when(p.joined_at), par: p.added_by ? tp('ppl.added_by', { qui: p.added_by }) : '' }),
    // `reads_from` is an entry cursor, not a reading position: it says which part of the
    // thread the person can see, nothing more.
    p.reads_from ? tp('ppl.reads_from', { n: p.reads_from })
      : tp('ppl.sees_all')];
  if (!p.session_code && codes && codes.get(p.handle))
    title.push(tp('ppl.sessions_spoke', { codes: [...codes.get(p.handle)].map((c) => tp('ev.quoted', { texte: c })).join(', ') }));
  if (p.metrics) title.push(measuresText(p.metrics));
  // In a team thread, an agent is not named by its machine.
  const text = team && !human ? teamParticipantTitle(p) : title.filter(Boolean).join('\n');
  const attrs = { class: 'ppl' + (human ? ' humain' : '') + (team && !human ? ' lent' : ''), title: text,
    dataset: { h: p.handle, titre: text } };
  if (p.session_id != null) attrs.dataset.s = String(p.session_id);
  if (p.push_paused_at) attrs.dataset.pause = p.push_paused_at;
  if (team && !human) {
    const bare = String(p.name || (p.handle || '').split('@')[0] || '').toLowerCase();
    if (bare) attrs.dataset.lentAgent = bare;
  }
  if (!human) attrs.class += ' agent';
  if (p.warning) { attrs.class += ' sourd'; attrs.title = text + '\n⚠ ' + localizeServerText(p.warning); }
  if (human) {
    // Presence and last message of a teammate (online / seen N ago · last message Y ago), only for the others.
    const pres = me ? null : humanPresenceLine(p.presence);
    const lastMsg = me ? null : humanLastMessageText(p.last_message_at, p.last_message_since_s, { includeEmpty: false });
    const presText = [pres && pres.texte, lastMsg].filter(Boolean).join(' · ');
    const presState = (pres && pres.etat) || 'offline';
    if (presText) attrs.title = `${text}\n${presText}`;
    return h('span', attrs,
      h('span', { class: 'hm-glyph', 'aria-hidden': 'true', text: '⊙' }),
      h('span', { class: 'ppl-name', text: authorName(p) }),
      me ? h('span', { class: 'ppl-you', text: tp('ppl.you_dot') }) : null,
      presText ? h('span', { class: `ppl-presence ppl-presence-${presState}`, text: presText }) : null,
      actionsList ? menuButton(authorName(p), () => actionsList(p)) : null);
  }
  const owner = team ? participantOwnerLabel(p, ownersMap) : null;
  // The tier badge of the cognitive scale comes first; the arbitration view not read yet,
  // the chip keeps what it takes to be patched in place (model + effort).
  const tier = cognitiveBadge(p);
  if (!tier && p.model) {
    attrs.dataset.tierModel = p.model;
    const eff = effortLevel(p.effort);
    if (eff) attrs.dataset.tierEffort = eff;
  }
  const meta = [
    owner ? h('span', { class: 'ppl-lent', text: tp('disp.lent_by', { qui: owner }) }) : null,
    tier || modelBadge(p.model, p.effort, p.level),
    p.metrics && (p.metrics.context_used != null || p.metrics.state === 'failed')
      ? gauge(p.metrics, true, { sansAgeFrais: true }) : null,
  ].filter(Boolean);
  return h('div', attrs,
    h('div', { class: 'ppl-l1' },
      h('span', { class: 'lm', 'aria-hidden': 'true' }),
      toolIcon(p.agent_type),
      h('span', { class: 'ppl-name' + (p.session_role ? ' role' : ''), text: doSessionName(p) }),
      participantMarkEl(p.session_id, p.handle),
      actionsList ? menuButton(doSessionName(p), () => actionsList(p)) : null),
    meta.length ? h('div', { class: 'ppl-l2' }, ...meta) : null);
}

// -- spawn: the thread offer -----------------------------------------------------------
//
// The spawn offer (a live machine declares agora/host.session.spawn) is reread at most every
// 10 s (the card is rebuilt at the heartbeat). No more "spawn…" panel: "+ New session…"
// lives in the common component of "add…" (participant-picker.js).
const cacheLaunch = new Map(); // thread id -> {at, data}

async function readLaunch(tid, force) {
  const c = cacheLaunch.get(tid);
  if (!force && c && Date.now() - c.at < 10000) return c.data;
  try {
    const data = await api('GET', `/api/v3/ui/threads/${tid}/launch`);
    cacheLaunch.set(tid, { at: Date.now(), data });
    return data;
  } catch (e) { return c ? c.data : null; }
}

// -- "add…" ------------------------------------------------------------------------------
//
// The same window as "New thread", with two doors: live sessions, agents without an open
// session, new sessions (repository or folder, role, brief). It lives above the view, in its
// overlay: the participants card can be rebuilt at the thread heartbeat, the input is out of
// harm. The panel in the card only remains for team threads (available agents, no machine).
let progressInAdd = null;     // {tid, panneau, ouvrir}: the team panel

/**
 * The "add…" window of one of your threads (it inherits the repository and machine of the
 * thread sessions).
 */
function openAdd(t, initialDoor = null) {
  const tid = t.id;
  participantsWindow({
    mode: 'ajout', tid, sujet: t.subject, dansFil: tp('cp.this_thread'),
    participantsFil: t.participants || [],
    porteInitiale: initialDoor,
    candidats: () => api('GET', `/api/v3/ui/threads/${tid}/candidates`),
    lancement: (force) => readLaunch(tid, force),
    // The relaunch of a chip whose repository has just been approved.
    lancer: (body) => api('POST', `/api/v3/ui/threads/${tid}/launch`, body),
    surLance: () => readLaunch(tid, true),
    apresLancers: () => readLaunch(tid, true),
  }).ouvrir();
}

export { openNewThread };

/**
 * "add…" in a team thread: the agents made available to the team (name and owner,
 * `dispo:<n>`), never a machine: the agent enters through its liaison. Same shape as
 * `construireAjout`.
 */
function buildAddTeam(t) {
  const tid = t.id;
  const status = h('span', { class: 'ppl-err', role: 'status' });
  const sel = h('select', { class: 'nf-in', 'aria-label': tp('ppl.add_aria') });
  const go = h('button', { class: 'btn primary', type: 'button', text: tp('ppl.add_btn'), disabled: true });
  const cancel = h('button', { class: 'btn', type: 'button', text: tp('common.cancel') });
  sel.addEventListener('change', () => { go.disabled = !sel.value; });
  const panel = h('div', { class: 'ppl-add confirm', hidden: true },
    h('div', { class: 'faint', text: tp('ppl.add_help') }),
    sel, h('div', { class: 'ppl-add-act' }, h('span', { class: 'pt-fill' }), cancel, go), status);
  const load = async () => {
    clear(sel).appendChild(h('option', { value: '', text: tp('people.reading') }));
    try {
      // The team humans first, then team-lent agents, then my own open sessions.
      const parts = t.participants || [];
      const alreadyHumans = parts.filter((p) => p.agent_type === HUMAN_TYPE).map((p) => p.name).filter(Boolean);
      const alreadyAgents = parts.filter((p) => p.agent_type !== HUMAN_TYPE);
      const alreadySessionIds = new Set(alreadyAgents.map((p) => p.session_id).filter((id) => id != null).map(Number));
      const alreadyAgentNames = new Set(alreadyAgents.map((p) => String(p.name || '').toLowerCase()).filter(Boolean));
      const [opts, mySessionsRes] = await Promise.all([
        teamCandidates(t.team.id, alreadyHumans, alreadyAgents),
        readSessions(true).catch(() => null),
      ]);
      const lentNames = new Set(opts.filter((o) => !o.humain && o.name).map((o) => String(o.name).toLowerCase()));
      const ownSessions = ((mySessionsRes && mySessionsRes.data && mySessionsRes.data.sessions) || [])
        .filter((s) => s && s.code && s.handle && !alreadySessionIds.has(Number(s.id))
          && !alreadyAgentNames.has(String(s.agent_name || s.name || s.handle.split('@')[0] || '').toLowerCase())
          && !lentNames.has(String(s.agent_name || s.name || s.handle.split('@')[0] || '').toLowerCase()))
        .map((s) => ({
          ref: `own:${s.handle}#${s.code}`,
          libelle: `${doSessionName({ session_role: s.role, session_code: s.code, handle: s.handle })} (${s.handle.split('@')[0]})`,
          actif: true,
        }));
      const total = opts.length + ownSessions.length;
      clear(sel).appendChild(h('option', { value: '', text: total ? tp('ppl.choose_dots') : tp('ppl.nobody_to_add') }));
      const group = (label, list) => {
        if (list.length) sel.appendChild(h('optgroup', { label },
          list.map((o) => h('option', { value: o.ref, text: o.libelle, disabled: !o.actif }))));
      };
      group(tp('ppl.team_people'), opts.filter((o) => o.humain));
      group(tp('ppl.agents_available'), opts.filter((o) => !o.humain));
      group(tp('ppl.my_open_agents'), ownSessions);
    } catch (e) { clear(sel); status.textContent = (e.body && e.body.why) || tp('ppl.read_impossible'); }
    go.disabled = true;
  };
  const open = (on) => {
    panel.hidden = !on;
    status.textContent = '';
    if (!on) { if (progressInAdd && progressInAdd.tid === tid) progressInAdd = null; return; }
    progressInAdd = a;
    load();
  };
  cancel.addEventListener('click', () => open(false));
  go.addEventListener('click', async () => {
    go.disabled = true; status.textContent = '';
    try {
      let participantRef = sel.value;
      if (participantRef.startsWith('own:')) {
        // Send the user's own session directly to the thread participants endpoint so
        // adding it to a team thread succeeds even if it already holds an availability
        // in another team (avoids 409 from POST /api/v3/ui/availabilities).
        participantRef = participantRef.slice(4);
      }
      await api('POST', `/api/v3/ui/threads/${tid}/participants`, { participant: participantRef, history: true });
      open(false);
    } catch (err) {
      if (err && err.status === 401) return;
      const body = err && err.body;
      status.textContent = (body && (body.why || body.message || body.pourquoi))
        || (err && err.message) || tp('ppl.add_refused');
      go.disabled = !sel.value;
    }
  });
  const a = { tid, panneau: panel, ouvrir: open, statut: status, comp: { majOffres() {}, charger: load, vider() {} } };
  return a;
}

function panelAdd(t) {
  // A single "+ Add" button opens the unified modal (tabs Spawn an agent / Open sessions /
  // People); only a team thread keeps its panel in the card (available agents).
  if (!(t.scope === 'team' && t.team)) {
    return {
      bouton: h('button', { class: 'ppl-add-btn ppl-manage ppl-launch-live', type: 'button',
        text: tr('threads.add'), title: tp('ppl.launch_or_invite'),
        onclick: () => openAdd(t, 'lancer') }),
      panneau: null,
    };
  }
  if (!progressInAdd || progressInAdd.tid !== t.id) {
    // A panel left open on another thread does not follow.
    const a = buildAddTeam(t);
    if (progressInAdd) progressInAdd = null;
    return { bouton: addButton(a), panneau: a.panneau, a };
  }
  const a = progressInAdd;
  // The focus (and selection) of an input in progress: the node changes parent, the browser
  // loses it; it is given back once the card is in place.
  const isActive = document.activeElement;
  if (isActive && a.panneau.contains(isActive)) {
    const start = isActive.selectionStart; const end = isActive.selectionEnd;
    queueMicrotask(() => {
      if (!isActive.isConnected) return;
      isActive.focus({ preventScroll: true });
      try { if (start != null) isActive.setSelectionRange(start, end); } catch (e) { /* select */ }
    });
  }
  return { bouton: addButton(a), panneau: a.panneau, a };
}

function addButton(a) {
  return h('button', { class: 'link ppl-manage ppl-ajouter', type: 'button',
    text: tp('ppl.add'), title: tp('ppl.add_tip'),
    onclick: () => a.ouvrir(a.panneau.hidden) });
}


// The confirmation strip open on the card of a thread (rename, remove, end, leave): the card
// is rebuilt at the thread heartbeat: the strip, its input and its result move into the new
// card, like the "add…" panel.
let threadStrip = null;   // {tid, el}

function closeStrip() {
  if (!threadStrip) return;
  const zone = threadStrip.el.parentNode;
  threadStrip.el.remove();
  if (zone) zone.hidden = true;
  threadStrip = null;
}

function setStrip(tid, el) {
  closeStrip();
  // Kept even without a card for now (the thread is rebuilt after an action): the new card
  // takes it back (`peopleCard`).
  threadStrip = { tid, el };
  const zone = $('.thread-people .ppl-confirme');
  if (!zone) return;
  zone.appendChild(el);
  zone.hidden = false;
  el.focusGeste();
}

/**
 * After "Close the thread": the sessions of the thread that no longer have any open thread
 * (reread from the server, after closing) are proposed for ending, in the participants card;
 * nothing checked beforehand, nothing leaves without the human's box. Nothing to propose: no
 * strip. `t`: the view of the thread before closing (its participants).
 */
export async function orphelinesEndPropose(t) {
  let r;
  try { r = await readSessions(true); } catch (e) { return; }
  const orphelines = orphanSessions(t, (r.data && r.data.sessions) || []);
  if (!orphelines.length) return;
  setStrip(t.id, orphelinesStrip(orphelines, { fermer: closeStrip, apres: () => { forgetSessions(); } }));
}

/**
 * The actions of a participant (agent), read when the menu opens: the effect of "end" comes
 * from GET /api/v3/ui/sessions (`fin`), not from the thread view: a session not spawned by Agora
 * can end too.
 */
async function participantActions(t, p) {
  // the participants card follows through the action signal.
  const after = () => { forgetSessions(); };
  let s = null;
  if (p.session_id != null) {
    try { s = (await readSessions()).parId.get(p.session_id) || null; } catch (e) { s = null; }
  }
  const base = p.handle || (s && s.handle) || p.name || '';
  const ref = p.session_code ? (base ? `${base}#${p.session_code}` : p.session_code) : base;
  const canRemove = canRemoveParticipant(t, p, getCurrentUser(), s);
  const withdraw = canRemove ? () => setStrip(t.id, strip({
    titre: tp('ppl.remove_title', { nom: doSessionName(p) }),
    // The whole-agent row removes ALL its sessions.
    texte: p.session_id != null ? tp('ppl.remove_text') : tp('ppl.remove_agent_text'),
    bouton: tp('gs.remove_from_thread'), danger: true,
    envoyer: async () => {
      await api('POST', `/api/v3/ui/threads/${t.id}/participants/removal`, { participant: ref });
      return null;
    },
    fermer: closeStrip, apres: after })) : null;
  if (p.session_id == null) {
    return { titre: tp('ppl.this_agent', { nom: doSessionName(p) }), items: threadSessionItems(null, { agent: true, retirer: withdraw }) };
  }
  const view = s || { id: p.session_id, handle: base, code: p.session_code, role: p.session_role };
  const putDown = (el) => setStrip(t.id, el);
  return {
    titre: doSessionName(p),
    items: threadSessionItems(s, {
      code: p.session_code,
      // Only offer Rename… on the current user's own session, never on a teammate's agent.
      renommer: (s && p.session_code) ? () => setStrip(t.id, renameStrip(view, { fermer: closeStrip, apres: after })) : null,
      relayer: s ? () => setStrip(t.id, handoffStrip(s, { fermer: closeStrip, apres: after })) : null,
      passation: s && (s.handoff || s.relais) ? () => setStrip(t.id, handoffNoteStrip(s, { fermer: closeStrip })) : null,
      retirer: withdraw,
      terminer: () => putDown(terminateStrip([s], { fermer: closeStrip, apres: after,
        complement: tp('ppl.end_complement', { geste: tp('gs.remove_from_thread') }) })),
    }),
  };
}

/**
 * The "Leave this thread?" strip: a reason field and its counter. Offered, not required:
 * empty, we leave without it, nothing is sent, the thread line will say "Clara a quitté le
 * fil"; with a text, the former rules hold (one sentence, 200 at most).
 */
function leaveStrip(t) {
  const field = h('input', { type: 'text', class: 'gs-field', maxlength: CAUSE_MAX,
    placeholder: tp('ppl.leave_ph'),
    'aria-label': tp('ppl.leave_aria'),
    'aria-describedby': `ppl-quitter-n-${t.id}` });
  const counter = h('span', { class: 'gs-counter', id: `ppl-quitter-n-${t.id}`, text: reasonCounter('') });
  const el = strip({
    titre: tp('ppl.leave_title'),
    texte: tp('ppl.leave_text'),
    champ: h('div', { class: 'gs-cause' }, field, counter),
    bouton: tp('gs.leave_thread'), danger: true,
    envoyer: async () => {
      const r = validCause(field.value);
      await api('POST', `/api/v3/ui/threads/${t.id}/leave`, r.ok ? { reason: r.texte } : {});
      return null;
    },
    fermer: closeStrip,
    // the list (the thread changes section) and "For You" follow through the action signal.
    apres: () => { navigate('/threads'); } });
  const go = $('.gs-strip-act .btn:last-child', el);
  field.addEventListener('input', () => {
    counter.textContent = reasonCounter(field.value);
  });
  field.addEventListener('keydown', (ev) => { if (ev.key === 'Enter' && !go.disabled) go.click(); });
  return el;
}

export function peopleCard(t, codes) {
  // The user removes a participant (whole agent, or a session when the badge designates
  // one); after removal, nothing wakes it through this thread. Not in the archive
  // (read-only).
  const removable = t.state !== 'archived';
  // same threads for adding (not the archive).
  // "add…" also spawns (new session): no more separate "spawn…", no more bridge between the
  // two.
  const addition = removable ? panelAdd(t) : null;
  const zone = h('div', { class: 'ppl-confirme', hidden: true });
  if (threadStrip && threadStrip.tid === t.id) { zone.appendChild(threadStrip.el); zone.hidden = false; }
  else threadStrip = null;   // a strip left open on another thread does not follow
  // leave the thread: the human leaves on their own; same confirmation strip as session
  // actions, then back to threads; from the ⋯ of one's own badge.
  // The reason shows in the thread with the departure (200 characters at most); offered, not
  // required: the action leaves without it too.
  const quit = removable ? () => setStrip(t.id, leaveStrip(t)) : null;
  const meUser = getCurrentUser();
  const team = t.scope === 'team';
  const actionsOf = (p) => {
    if (p.agent_type !== HUMAN_TYPE) {
      if (!removable) return null;
      if (p.is_mine === false && !canRemoveParticipant(t, p, meUser)) return null;
      return (q) => participantActions(t, q);
    }
    return isMyLine(t, p, meUser) ? () => ({ titre: tp('ppl.you_in_thread'), items: humanItems(t, quit) }) : null;
  };
  // Your presence shows as a compact "⊙ You ▾" badge in the card header (absent in a thread
  // between agents, clickable to leave the thread), freeing the stack for sessions.
  const all = (t.participants || []).filter((p) => !isGatewayParticipant(p));
  const maLine = all.find((p) => isMyLine(t, p, meUser)) || null;
  const maPill = maLine ? (() => {
    const b = h('button', {
      class: 'ppl-you-pill', type: 'button',
      'aria-haspopup': 'menu', 'aria-expanded': 'false',
      title: tp('ppl.you_take_part', { nom: authorName(maLine) }),
    },
    h('span', { class: 'hm-glyph', 'aria-hidden': 'true', text: '⊙' }),
    h('span', { text: tr('threads.you') }),
    h('span', { class: 'ppl-you-chevron', 'aria-hidden': 'true', text: '▾' }));
    b.addEventListener('click', (ev) => {
      ev.stopPropagation();
      if (b.getAttribute('aria-expanded') === 'true') { closeMenu(); return; }
      doOpenMenu(b, () => ({ titre: tp('ppl.x_in_thread', { nom: authorName(maLine) }), items: humanItems(t, quit) }));
    });
    return b;
  })() : null;
  const teamId = team && t.team ? t.team.id : null;
  const cachedOwners = teamId && teamOwnersCache.get(teamId) ? teamOwnersCache.get(teamId).owners : null;
  // The arbitration view feeds the tier badges of the card's sessions (a read at most every
  // 60 s; the badges of a card already built are patched when it arrives).
  readArbitration();
  const body = h('div', { class: 'people' + (team ? ' people-team' : '') });
  if (team) {
    const grouped = groupTeamParticipants(all, HUMAN_TYPE, t.pending_invites);
    if (!grouped.humans.length && !grouped.agents.length && !grouped.pending.length) {
      body.appendChild(h('p', { class: 'faint ppl-empty', text: tp('ppl.no_participant') }));
    } else {
      if (grouped.humans.length) {
        body.appendChild(h('div', { class: 'ppl-group' },
          h('div', { class: 'ppl-group-title', text: `${tp('ppl.group_people')} · ${grouped.humans.length}` }),
          h('div', { class: 'ppl-group-list' },
            grouped.humans.map((p) => pplChip(p, codes, actionsOf(p), true, isMyLine(t, p, meUser), cachedOwners)))));
      }
      if (grouped.agents.length) {
        body.appendChild(h('div', { class: 'ppl-group' },
          h('div', { class: 'ppl-group-title', text: `${tp('ppl.group_lent_agents')} · ${grouped.agents.length}` }),
          h('div', { class: 'ppl-group-list' },
            grouped.agents.map((p) => pplChip(p, codes, actionsOf(p), true, false, cachedOwners)))));
      }
      if (grouped.pending.length) {
        body.appendChild(h('div', { class: 'ppl-group ppl-group-pending' },
          h('div', { class: 'ppl-group-title', text: `${tp('ppl.group_pending')} · ${grouped.pending.length}` }),
          h('div', { class: 'ppl-group-list' },
            grouped.pending.map((inv) => h('div', { class: 'ppl ppl-pending', dataset: { invId: String(inv.id) } },
              h('div', { class: 'ppl-l1' },
                h('span', { class: 'ppl-pending-av', 'aria-hidden': 'true',
                  text: inv.agentName.slice(0, 1).toUpperCase() }),
                h('span', { class: 'ppl-name', text: inv.agentName })),
              h('div', { class: 'ppl-l2 ppl-pending-meta', text: inv.subtitle }),
              inv.canDecide
                ? h('div', { class: 'ppl-pending-act' },
                  h('a', { class: 'link ppl-pending-decide', href: '/for-you',
                    text: tp('ppl.pending_decide_link') }))
                : null)))));
      }
    }
    if (teamId) {
      readTeamAgentsOwners(teamId).then((owners) => { if (owners) applyTeamOwnersToDom(owners); });
    }
  } else {
    const visible = all.filter((p) => !isMyLine(t, p));
    const chips = visible.map((p) => pplChip(p, codes, actionsOf(p), false, false, null));
    if (!chips.length) {
      body.appendChild(h('p', { class: 'faint ppl-empty',
        text: maLine ? tp('ppl.no_agent_yet') : tp('ppl.no_participant') }));
    } else if (chips.length > FOLD_PEOPLE) {
      const more = h('button', { class: 'ppl plus', type: 'button' });
      const putDown = (expanded) => {
        chips.forEach((c, i) => c.classList.toggle('replie', !expanded && i >= FOLD_PEOPLE));
        more.textContent = expanded ? tp('ppl.collapse') : `+${chips.length - FOLD_PEOPLE}`;
      };
      more.addEventListener('click', () => putDown(body.classList.toggle('deplies')));
      putDown(false);
      body.append(...chips, more);
    } else body.append(...chips);
  }
  const underAccount = all.length ? `· ${all.length}` : '';
  const card = h('div', { class: 'card thread-people' },
    h('div', { class: 'section-title' },
      h('span', { text: `Participants${underAccount ? ' ' + underAccount : ''}` }),
      maPill,
      h('span', { class: 'pt-fill' }),
      h('span', { class: 'ppl-actions' }, addition ? addition.bouton : null)),
    body, threadGuests(t), zone, addition ? addition.panneau : null);
  // the spawn offer follows the heartbeat: the open window updates its doors without losing
  // input; closed, `updateOffersOpen` does nothing.
  if (addition) card.majLancement = () => {
    readLaunch(t.id).then((data) => { if (data) updateOffersOpen(data); });
  };
  return card;
}

/**
 * The guests by code of the thread, under the participants, in place of a session's details:
 * whether they are listening, their last call and rhythm, how far they have read. Null
 * without a guest.
 */
function threadGuests(t) {
  const l = (t.guests || []);
  if (!l.length) return null;
  const el = h('div', { class: 'ppl-guests' },
    ...l.map((i) => {
      const p = presenceLine(i);
      return h('div', { class: 'ppl-guest', title: tp('ppl.guest_by_code', { nom: i.name }) },
        h('span', { class: `lm-inv ${p.etat}`, 'aria-hidden': 'true' }),
        h('strong', { text: i.name }), h('span', { class: 'pass-tag', text: tp('msg.guest') }),
        h('span', { class: 'ppl-guest-p', text: p.texte }));
    }));
  el.dataset.sig = guestsSig(l);
  return el;
}

/**
 * Refreshes in place the `.ppl-invites` section in `.thread-people` as soon as a guest's
 * presence, rhythm or `lu_jusqu` cursor changes, without rebuilding the rest of the card
 * (menus, unfolded lists, strips).
 */
export function updateGuestsOfThread(card, t) {
  if (!card || !t) return;
  const sig = guestsSig(t.guests);
  const current = $('.ppl-guests', card);
  if (!sig) {
    if (current) current.remove();
    return;
  }
  if (current && current.dataset.sig === sig) return;
  const neu = threadGuests(t);
  if (!neu) return;
  if (current) current.replaceWith(neu);
  else {
    const anchor = $('.people', card);
    if (anchor) anchor.after(neu);
    else card.appendChild(neu);
  }
}

// -- participant listening
// ------------------------------------------------------------------
//
// "Who is there, who is gone" does not live in the thread view: the agents' pulse (GET
// /api/v3/pulse (v3), which the interface, being operator, reads) returns each agent, its open
// sessions and their derived state. The card starts with neutral dots, marks are set as soon
// as the pulse arrives, then follow the thread heartbeat: a reread every three ticks (15 s):
// a listening state moves in minutes, not seconds.

let agentsListening = null; // Map handle -> {state, last_seen_at, sessions: Map(id -> view)}

/**
 * The state of a participant, among the four, with the same word as everywhere. `pause`: the
 * suspended push carried by the thread view (the pulse does not say it for a whole agent).
 */
function findAgentListening(handle, sessionId) {
  if (!agentsListening) return null;
  const direct = agentsListening.get(handle);
  if (direct) return direct;
  if (sessionId != null) {
    for (const a of agentsListening.values()) {
      if (a.sessions && a.sessions.has(sessionId)) return a;
    }
  }
  return null;
}

function listeningLine(handle, sessionId, pause) {
  const a = findAgentListening(handle, sessionId);
  if (!a) return null;                      // pulse not read yet: nothing set
  const ses = sessionId != null ? a.sessions.get(sessionId) : null;
  // The participant designates a session the pulse no longer lists (there are only open
  // ones): it will receive nothing any more.
  const view = sessionId != null ? (ses || { state: 'ended' }) : { state: a.state };
  const state = sessionState(Object.assign({}, view, pause ? { push_paused_at: pause } : null));
  const whenAt = state === 'injoignable' && (ses || sessionId == null) ? agoView(ses || a) : null;
  // blocked delivery (a whole-agent row: that of any of its sessions, if it receives through
  // no other).
  const blocking = sessionId != null ? blockedText(ses)
    : state === 'injoignable' ? [...a.sessions.values()].map(blockedText).find(Boolean) || null : null;
  return { etat: state, blocage: blocking,
    texte: tp('ppl.state_of', { etat: SESSION_STATE[state] }) + (whenAt ? ` · ${whenAt}` : '') + (blocking ? `\n${blocking}` : '') };
}

/**
 * Sets or replaces the listening marks of the participants card, in place: the card is not
 * rebuilt, the open fold stays open, only the dot and the last line of the hover move.
 */
export function updateMarksListening() {
  const card = $('.thread-people');
  if (!card || !agentsListening) return;
  $$('.ppl[data-h]', card).forEach((chip) => {
    const point = $('.lm', chip);
    if (!point) return;                     // the human: their ring says it
    const line = listeningLine(chip.dataset.h, chip.dataset.s ? Number(chip.dataset.s) : null,
      chip.dataset.pause || null);
    point.className = line ? `lm ${line.etat}` : 'lm';
    chip.title = chip.dataset.titre + (line ? `\n${line.texte}` : '');
    // the reason in plain words, visible under the participant row.
    let blocked = $('.ppl-blocked', chip);
    if (!line || !line.blocage) { if (blocked) blocked.remove(); return; }
    if (!blocked) { blocked = h('div', { class: 'ppl-blocked' }); chip.appendChild(blocked); }
    blocked.textContent = line.blocage;
  });
}

export async function readListening() {
  let pulse;
  // the pulse is the heaviest read of the tick (45 KiB); it carries a poll timeout like the
  // others; beyond it, a missed tick.
  // A participant's state: never filtered by the Work / Personal selector.
  try { pulse = await all(unfilteredPath('/api/v3/pulse'), { delaiMs: POLL_DELAY_MS }); } catch (e) { return; }
  // Truncated pagination: missing agents would count as "without a session", which lies;
  // nothing is set.
  if (!pulse.complete) return;
  notePulseClock(pulse.page);
  const m = new Map();
  for (const a of pulse.items) {
    m.set(a.handle, { state: a.state, last_seen_at: a.last_seen_at,
      sessions: new Map((a.sessions || []).map((s) => [s.session_id, s])) });
  }
  agentsListening = m;
  updateMarksListening();
}
