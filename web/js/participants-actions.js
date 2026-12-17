/*
 * Odea v2 — participants-actions.js:
 * Participant add/spawn dialog wiring, inline confirmation strips (remove, end, handoff,
 * rename, leave, orphan-end proposal), and live pulse listening state updates.
 *
 * Native ES module, no build tool; leaf module re-exported by `participants.js`.
 */

import { $, $$, all, api, SESSION_STATE, sessionState, h, navigate, agoView, HUMAN_TYPE,
  doSessionName } from './core.js';
import { tp } from './i18n-pure.js';
import { blockedText, POLL_DELAY_MS } from './core-pure.js';
import { sessionAnswerLine } from './session-answer-pure.js';
import { unfilteredPath } from './context-filter-pure.js';
import { notePulseClock, getCurrentUser } from './state.js';
import { participantsWindow, openNewThread } from './participant-picker.js';
import { teamCandidates } from './layouts.js';
import { strip, orphelinesStrip, handoffNoteStrip, handoffStrip, renameStrip, terminateStrip,
  threadSessionItems, readSessions, forgetSessions } from './session-actions.js';
import { canRemoveParticipant, orphanSessions } from './session-actions-pure.js';
import { reasonCounter, validCause, CAUSE_MAX } from './departure-pure.js';
import { t as tr } from './i18n.js';

export { openNewThread };

// -- spawn: the thread offer -----------------------------------------------------------

const cacheLaunch = new Map(); // thread id -> {at, data}

export async function readLaunch(tid, force) {
  const c = cacheLaunch.get(tid);
  if (!force && c && Date.now() - c.at < 10000) return c.data;
  try {
    const data = await api('GET', `/api/v3/ui/threads/${tid}/launch`);
    cacheLaunch.set(tid, { at: Date.now(), data });
    return data;
  } catch (e) { return c ? c.data : null; }
}

/**
 * The "add..." window of one of your threads (it inherits the repository and machine of the
 * thread sessions). In a team thread, "People" also offers the people of the team and the
 * agents they lend to it (`dispo:<n>`, never a machine), read by `teamCandidates`.
 */
export function openAdd(t, initialDoor = null) {
  const tid = t.id;
  const team = t.scope === 'team' && t.team ? t.team : null;
  const own = () => api('GET', `/api/v3/ui/threads/${tid}/candidates`);
  const withTeam = async () => {
    const parts = t.participants || [];
    const humans = parts.filter((p) => p.agent_type === HUMAN_TYPE).map((p) => p.name).filter(Boolean);
    const agents = parts.filter((p) => p.agent_type !== HUMAN_TYPE);
    const [mine, equipe] = await Promise.all([own(), teamCandidates(team.id, humans, agents)]);
    return { sessions: mine.sessions, agents: [], equipe };
  };
  participantsWindow({
    mode: 'ajout', tid, sujet: t.subject, dansFil: tp('cp.this_thread'),
    equipe: !!team,
    participantsFil: t.participants || [],
    porteInitiale: initialDoor,
    candidats: team ? withTeam : own,
    lancement: (force) => readLaunch(tid, force),
    lancer: (body) => api('POST', `/api/v3/ui/threads/${tid}/launch`, body),
    surLance: () => readLaunch(tid, true),
    apresLancers: () => readLaunch(tid, true),
  }).ouvrir();
}

/** The single "+ Add" button of the participants card: it opens the window above. */
export function addButton(t) {
  return h('button', { class: 'ppl-add-btn ppl-manage ppl-launch-live', type: 'button',
    text: tr('threads.add'), title: tp('ppl.launch_or_invite'),
    onclick: () => openAdd(t, 'lancer') });
}

// -- confirmation strips ---------------------------------------------------------------

let threadStrip = null; // {tid, el}

export function attachThreadStrip(tid, zone) {
  if (threadStrip && threadStrip.tid === tid) {
    zone.appendChild(threadStrip.el);
    zone.hidden = false;
  } else {
    threadStrip = null;
  }
}

export function closeStrip() {
  if (!threadStrip) return;
  const zone = threadStrip.el.parentNode;
  threadStrip.el.remove();
  if (zone) zone.hidden = true;
  threadStrip = null;
}

export function setStrip(tid, el) {
  closeStrip();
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
 * nothing checked beforehand, nothing leaves without the human's box.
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
 * from GET /api/v3/ui/sessions, not from the thread view.
 */
export async function participantActions(t, p) {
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
 * The "Leave this thread?" strip: a reason field and its counter. Offered, not required.
 */
export function leaveStrip(t) {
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
    apres: () => { navigate('/threads'); } });
  const go = $('.gs-strip-act .btn:last-child', el);
  field.addEventListener('input', () => {
    counter.textContent = reasonCounter(field.value);
  });
  field.addEventListener('keydown', (ev) => { if (ev.key === 'Enter' && !go.disabled) go.click(); });
  return el;
}

// -- participant listening -------------------------------------------------------------

let agentsListening = null; // Map handle -> {state, last_seen_at, sessions: Map(id -> view)}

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

function listeningLine(handle, sessionId) {
  const a = findAgentListening(handle, sessionId);
  if (!a) return null;
  const ses = sessionId != null ? a.sessions.get(sessionId) : null;
  const view = sessionId != null ? (ses || { state: 'ended' }) : { state: a.state };
  const state = sessionState(view);
  const whenAt = state === 'injoignable' && (ses || sessionId == null) ? agoView(ses || a) : null;
  const blocking = sessionId != null ? blockedText(ses)
    : state === 'injoignable' ? [...a.sessions.values()].map(blockedText).find(Boolean) || null : null;
  // one state, its reason: a session that will not answer for now says why (#895).
  const answer = sessionId != null ? sessionAnswerLine(ses && ses.answer) : null;
  return { etat: state, blocage: blocking,
    texte: tp('ppl.state_of', { etat: SESSION_STATE[state] }) + (whenAt ? ` · ${whenAt}` : '') +
      (answer ? `\n${answer}` : '') + (blocking ? `\n${blocking}` : '') };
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
    if (!point) return;
    if (chip.dataset.hibernated === '1') {
      point.className = 'lm hibernated';
      chip.title = chip.dataset.titre;
      return;
    }
    const line = listeningLine(chip.dataset.h, chip.dataset.s ? Number(chip.dataset.s) : null);
    point.className = line ? `lm ${line.etat}` : 'lm';
    chip.title = chip.dataset.titre + (line ? `\n${line.texte}` : '');
    let blocked = $('.ppl-blocked', chip);
    if (!line || !line.blocage) { if (blocked) blocked.remove(); return; }
    if (!blocked) { blocked = h('div', { class: 'ppl-blocked' }); chip.appendChild(blocked); }
    blocked.textContent = line.blocage;
  });
}

export async function readListening() {
  let pulse;
  try { pulse = await all(unfilteredPath('/api/v3/pulse'), { delaiMs: POLL_DELAY_MS }); } catch (e) { return; }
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
