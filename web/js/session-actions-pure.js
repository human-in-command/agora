/*
 * Odea v2 — the user's interface, session-actions-pure.js: the logic of actions on a session,
 * pure (neither DOM nor network), tested by node --test tests/front/gestes-524.test.mjs.
 *
 * - The "⋯" menu of a session is the SAME everywhere (participants card of a thread,
 *   Sessions screen, Network sheet): same verbs, same order; a verb without an object at
 *   that place is greyed out with its reason, never absent. "Ask to compact" (handoff
 *   replaces it) and "Resume" (not delivered) are removed from the interface.
 * - The effect of "end" comes from the server (`fin`), and so does an already requested end
 *   (`requested_end`): the action is greyed everywhere, reload included.
 * - Closing a thread proposes ending its orphan sessions: those of the thread that no longer
 *   take part in any other open thread. Nothing leaves without being checked by the human.
 * - "Leave this thread" lives in the ⋯ of one's own badge, like "Remove from this thread" in
 *   that of an agent.
 * - "Change effort…": zcode only, live (v1); families that cannot say so (claude sets it at
 *   spawn, cursor holds it with the model), a closed session no longer changes, a pending
 *   change is not requested again.
 */

// @ts-check

import { isHibernatedSession } from './warm-hibernate-pure.js';

/**
 * A session row of GET /api/v3/ui/sessions.
 * @typedef {import('../../tests/front/types/api.js').UISessionRow} UISessionRow
 */

/**
 * One open thread of a session row (`threads.open` entries).
 * @typedef {object} SessionOpenThread
 * @property {number} id
 * @property {string} [subject]
 * @property {boolean} participating
 * @property {boolean} [by_session]
 */

/**
 * A participant row of a thread.
 * @typedef {object} ThreadParticipant
 * @property {string} agent_type
 * @property {number|null} [session_id]
 * @property {string|null} [session_code]
 * @property {string|null} [handle]
 * @property {string|null} [name]
 * @property {string|null} [display_name]
 * @property {number|null} [user_id]
 * @property {boolean|undefined} [is_me]
 * @property {boolean|undefined} [is_mine]
 * @property {boolean} [externe]
 * @property {boolean} [external]
 * @property {string} [role]
 */

/**
 * A thread row of GET /api/v3/ui/threads.
 * @typedef {object} ThreadRow
 * @property {number} id
 * @property {string} subject
 * @property {string} state
 * @property {string|null} [scope]
 * @property {Array.<ThreadParticipant>} [participants]
 * @property {boolean|undefined} [me_participant]
 * @property {boolean|undefined} [created_by_me]
 * @property {{handle?: string, name?: string, display_name?: string, externe?: boolean, external?: boolean}|null} [created_by]
 * @property {string|null} [last_activity_at]
 */

/**
 * The actions available at one place, for the ⋯ menu of a session.
 * @typedef {object} SessionActionContext
 * @property {(() => void)|null} [ouvrirFil]
 * @property {(() => void)|null} [ajouterAFil]
 * @property {(() => void)|null} [renommer]
 * @property {(() => void)|null} [effort]
 * @property {(() => void)|null} [relayer]
 * @property {(() => void)|null} [passation]
 * @property {(() => void)|null} [releveAuto]
 * @property {(() => void)|null} [retirer]
 * @property {string|null} [retirerAide]
 * @property {(() => void)|null} [terminer]
 * @property {unknown} [agent]
 * @property {string|null} [code]
 */

/**
 * One menu item: '-' is a separator.
 * @typedef {object} MenuItem
 * @property {string} label
 * @property {boolean} desactive
 * @property {string} aide
 * @property {(() => void)|null} [action]
 * @property {boolean} [danger]
 */

/**
 * The signed-in user, for ownership checks.
 * @typedef {object} KnownUser
 * @property {number|null} [id]
 * @property {string} [login]
 * @property {string} [display_name]
 */

import { tn, tp } from './i18n-pure.js';
import { handoffNoteItem, handoffItem } from './handoff-pure.js';
import { autoHandoffItem } from './auto-handoff-pure.js';
import { FAMILLES as FAMILIES, OUTILS as TOOLS } from './outils.js';

const HUMAN = 'human';

/**
 * Open threads where the session still takes part (under its name, or through its agent's
 * row: it is woken there).
 */
/**
 * @param {UISessionRow|null|undefined} s
 * @returns {SessionOpenThread[]}
 */
export function openThreads(s) {
  return ((s && s.threads && s.threads.open) || []).filter((f) => f.participating);
}

// Keys, translated at use.
const VIA = { launch: 'gs.via_launch', key: 'gs.via_key', pid: 'gs.via_pid' };

// Why the gesture is refused, by the code the server sends (`end.reason_code`). The
// server sends a code, never a sentence: the words are written here, in the language
// of the reader.
const CAUSE = { session_ended: 'gs.already_ended_long' };

/**
 * What "end" would do to this session, in words: `mode`, `actif` (the action is possible),
 * `court` (a tag), `long` (the sentence of the confirmation). The server decides whether
 * the gesture is possible — `end.mode` is "none" with the code of its reason when it is not,
 * which is how a session that is only asleep stays endable while a finished one does not. A
 * session unknown to the view, or whose end is already requested from its machine, cannot be
 * ended.
 */
/**
 * @param {UISessionRow|null|undefined} s
 * @returns {{mode: string, actif: boolean, court: string, long: string}}
 */
export function endEffect(s) {
  if (!s) return { mode: 'none', actif: false, court: 'impossible',
    long: tp('gs.fin_unknown_long') };
  if (s.requested_end) return { mode: 'requested', actif: false, court: tp('gs.end_requested'),
    long: tp('gs.end_requested_long') };
  const f = /** @type {{mode?: string, via?: string, reason_code?: string}} */ (s.end || { mode: 'none' });
  // It leaves the threads where it is under its name; the row of its agent stays.
  const n = openThreads(s).filter((x) => x.by_session !== false).length;
  const leaves = n ? tp('gs.will_leave', { n, fils: tn('gs.n_open_threads', n) }) : '';
  if (f.mode === 'process') {
    return { mode: 'process', actif: true, court: tp('gs.fin_process_short'),
      long: tp('gs.fin_process', { via: f.via && VIA[f.via] ? tp(VIA[f.via]) : (f.via || tp('gs.via_host')), quitte: leaves }) };
  }
  if (f.mode === 'agora_only') {
    return { mode: 'agora_only', actif: true, court: tp('gs.fin_agora_short'),
      long: tp('gs.fin_agora', { quitte: leaves }) };
  }
  return { mode: 'none', actif: false, court: 'impossible',
    long: tp((f.reason_code && CAUSE[f.reason_code]) || 'gs.fin_impossible') };
}

/**
 * The sentence of the effect as displayed: "impossible: …" when the action is refused, the
 * effect alone otherwise (requested end included).
 */
/**
 * @param {{mode: string, actif: boolean, long: string}} e
 * @returns {string}
 */
export function endText(e) {
  return e.actif || e.mode === 'requested' ? e.long : tp('gs.impossible_colon', { raison: e.long });
}

// -- the "⋯" menu
// -----------------------------------------------------------------------------

/** A function: the language can change after loading. */
const fullAgent = () => tp('gs.agent_entier');

/** A greyed item, or active if `action` is there. */
/**
 * @param {string} label
 * @param {(() => void)|null|undefined} action
 * @param {string|null|undefined} help
 * @param {string|null|undefined} cause
 * @param {{danger?: boolean}|null} [extra]
 * @returns {MenuItem}
 */
function item(label, action, help, cause, extra) {
  return cause || !action
    ? { label, desactive: true, aide: cause || tp('gs.unavailable_here'), ...extra }
    : { label, desactive: false, aide: help, action, ...extra };
}

// The family of a tool (an unknown tool is its own family), to say WHY a tool does not
// change its effort live; families whose effort is set at spawn name their tool
// (`outil_effort`). Read from the tool sheet (`outils.js`).

/**
 * Why `outil` does not change its effort live (the reason of the greyed item): claude and
 * codex set it at spawn (the handoff takes it as is), the others (cursor) hold it with the
 * model chosen at spawn. Pure.
 */
/** @param {string|null|undefined} tool @returns {string} */
export function noHotEffortCause(tool) {
  const family = (TOOLS[tool] && TOOLS[tool].famille) || tool;
  const name = FAMILIES[family] && FAMILIES[family].outil_effort;
  return name
    ? tp('gs.effort_at_launch', { outil: name })
    : tp('gs.effort_at_launch_model');
}

/**
 * The items of a session menu, always the same, in the same order: Open a thread with it ·
 * Add to a thread · Rename the session · Change effort · Hand off (Read the handoff) · Do
 * not hand off automatically · Remove from this thread · — · End. `s`: its row of GET
 * /api/v3/ui/sessions (null if unknown); `ctx`: the actions available at that place
 * (`ouvrirFil`, `ajouterAFil`, `renommer`, `effort`, `relayer`, `passation`, `releveAuto`,
 * `retirer`, `terminer`) and `agent` (the row of a thread that designates the whole agent,
 * without a session). A missing action greys the item with its reason.
 */
/**
 * @param {UISessionRow|null|undefined} s
 * @param {SessionActionContext} ctx
 * @returns {Array.<MenuItem|'-'>}
 */
export function sessionItems(s, ctx) {
  const agent = !!ctx.agent;
  const terminated = !!(s && s.ended_at);
  // A sleeping session is ended too, and it is not finished: it wakes on a message in
  // one of its open threads, so say that instead of "session ended".
  const sleeping = isHibernatedSession(s);
  const closedCause = sleeping ? tp('ra.why_hibernated') : tp('ra.why_ended');
  const unknownOne = !s && !agent ? tp('ra.why_unknown') : null;
  const cause = (extra) => (agent ? fullAgent() : terminated ? closedCause : extra || null);
  /** @type {Array.<MenuItem|'-'>} */
  const items = [];
  items.push(item(tp('gs.open_thread_with'), ctx.ouvrirFil, tp('gs.open_thread_tip'),
    cause()));
  items.push(item(tp('gs.add_to_thread'), ctx.ajouterAFil, tp('gs.add_to_thread_tip'),
    cause(unknownOne)));
  const code = s ? s.code : ctx.code;
  items.push(item(tp('gs.rename'), ctx.renommer, tp('gs.rename_tip'),
    cause(code ? null : tp('gs.no_code'))));
  // Changing the effort of a live session: the view says whether the tool can
  // (`hot_effort`), families that cannot say so, a closed session no longer changes, a
  // pending change is not requested again.
  items.push(item(tp('gs.change_effort'), ctx.effort, tp('gs.change_effort_tip'),
    cause(!s ? unknownOne : !s.hot_effort ? noHotEffortCause(s.tool)
      : s.requested_effort ? tp('gs.change_requested') : null)));
  // Hand off; its label follows the state of the handoff.
  const handoff = s && !terminated && !agent ? handoffItem(s) : null;
  if (handoff && !handoff.desactive) {
    items.push(item(handoff.label, ctx.relayer, handoff.aide,
      s.requested_end ? tp('gs.no_relay_end_requested') : null));
  }
  else if (handoff) items.push(handoff);
  else items.push(item(tp('gs.handoff'), null, null, cause(unknownOne)));
  const handoffNote = s && !agent ? handoffNoteItem(s) : null;
  if (handoffNote) items.push(item(handoffNote.label, ctx.passation, handoffNote.aide, null));
  // The "Do not hand off automatically" exception (and lifting it).
  const auto = autoHandoffItem(s);
  items.push(item(auto.label, ctx.releveAuto, auto.aide,
    agent ? fullAgent() : terminated ? closedCause : auto.raison));
  items.push(agent
    ? item(tp('gs.remove_from_thread'), ctx.retirer, tp('gs.remove_agent_tip'), null)
    : item(tp('gs.remove_from_thread'), ctx.retirer,
      ctx.retirerAide || tp('gs.remove_tip'),
      ctx.retirer ? null : tp('gs.remove_outside')));
  items.push('-');
  // The end follows the server's policy, never `ended_at`: a session that is only
  // asleep is ended, a session that has really finished is not.
  if (agent) {
    items.push(item(tp('gs.end_session'), null, null, fullAgent(), { danger: true }));
  } else {
    const e = endEffect(s);
    items.push(item(tp('gs.end_session'), ctx.terminer, e.long, e.actif ? null : endText(e), { danger: true }));
  }
  return items;
}

/**
 * The trimmed menu of an agent in the right column of a thread: only the 4 actions useful in
 * the thread (Hand off, Rename, Remove from this thread, End the session), without any
 * greyed line or cross-thread actions (which stay on the dedicated Sessions screen). Pure.
 */
/**
 * @param {UISessionRow|null|undefined} s
 * @param {SessionActionContext} [ctx]
 * @returns {Array.<MenuItem|'-'>}
 */
export function threadSessionItems(s, ctx = {}) {
  const agent = !!ctx.agent;
  const terminated = !!(s && s.ended_at);
  /** @type {Array.<MenuItem|'-'>} */
  const items = [];
  if (!agent && !terminated && s && ctx.relayer && !s.requested_end) {
    const handoff = handoffItem(s);
    if (handoff && !handoff.desactive) {
      items.push(item(handoff.label, ctx.relayer, tp('gs.handoff_here_tip'), null));
    }
  }
  const handoffNote = s && !agent && ctx.passation ? handoffNoteItem(s) : null;
  if (handoffNote && !handoffNote.desactive) {
    items.push(item(handoffNote.label, ctx.passation, handoffNote.aide, null));
  }
  const code = s ? s.code : ctx.code;
  if (!agent && !terminated && code && ctx.renommer) {
    items.push(item(tp('gs.rename_short'), ctx.renommer, tp('gs.rename_role_tip'), null));
  }
  if (ctx.retirer) {
    items.push(item(tp('gs.remove_from_thread'), ctx.retirer,
      agent ? tp('gs.remove_agent_short') : tp('gs.remove_continue_tip'), null));
  }
  if (!agent && !terminated && ctx.terminer) {
    const e = endEffect(s);
    if (e.actif) {
      if (items.length) items.push('-');
      items.push(item(tp('gs.end_session'), ctx.terminer, e.court, null, { danger: true }));
    }
  }
  return items;
}

// -- Leave this thread
// ------------------------------------------------------------------------

/**
 * Is the human badge `p` mine? In a personal thread, the only human row is; in a team
 * thread, match the signed-in user (`me`) when known, otherwise fall back to non-external.
 */
/**
 * @param {ThreadRow|null|undefined} t
 * @param {ThreadParticipant|null} p
 * @param {KnownUser|null} [me]
 * @returns {boolean}
 */
export function isMyLine(t, p, me = null) {
  if (!p || p.agent_type !== HUMAN || p.externe || p.external) return false;
  if (typeof p.is_me === 'boolean') return p.is_me;
  if (t && t.scope === 'team') {
    if (!t.me_participant) return false;
    if (me) {
      if (p.user_id != null && me.id != null) return Number(p.user_id) === Number(me.id);
      const login = (me.login || '').trim().toLowerCase();
      if (login) {
        const handleUser = String(p.handle || '').split('@')[0].trim().toLowerCase();
        const nameLow = String(p.name || '').trim().toLowerCase();
        if (handleUser && handleUser === login) return true;
        if (nameLow && nameLow === login) return true;
        return false;
      }
      const dn = (me.display_name || '').trim().toLowerCase();
      if (dn) {
        return String(p.display_name || p.name || '').trim().toLowerCase() === dn;
      }
    }
    return true;
  }
  return true;
}

/**
 * Whether the signed-in user may remove agent participant `p` from thread `t`:
 * allowed when the user owns the agent (`p.is_mine` or `ownSession` from
 * GET /api/v3/ui/sessions) OR when the user created the thread (`t.created_by_me`).
 * Never returns true for a human participant or an archived thread.
 */
/**
 * @param {ThreadRow|null|undefined} t
 * @param {ThreadParticipant|null} p
 * @param {KnownUser|null} [me]
 * @param {boolean|null} [ownSession]
 * @returns {boolean}
 */
export function canRemoveParticipant(t, p, me = null, ownSession = null) {
  if (!t || !p || t.state === 'archived' || p.agent_type === HUMAN) return false;
  if (typeof p.is_mine === 'boolean' && p.is_mine) return true;
  if (ownSession) return true;
  if (typeof t.created_by_me === 'boolean') return t.created_by_me;
  if (t.scope !== 'team') return true;
  const creatorPart = (t.participants || []).find((q) => q && q.role === 'creator');
  if (creatorPart && isMyLine(t, creatorPart, me)) return true;
  const cb = t.created_by;
  if (cb && typeof cb === 'object' && me) {
    if (cb.externe || cb.external) return false;
    const login = (me.login || '').trim().toLowerCase();
    if (login) {
      const cbHandleUser = String(cb.handle || '').split('@')[0].trim().toLowerCase();
      const cbName = String(cb.name || '').trim().toLowerCase();
      if ((cbHandleUser && cbHandleUser === login) || (cbName && cbName === login)) return true;
    }
    const dn = (me.display_name || '').trim().toLowerCase();
    if (dn && String(cb.display_name || cb.name || '').trim().toLowerCase() === dn) return true;
  }
  return false;
}

/**
 * The menu of my badge: "Leave this thread", same mechanism as "Remove from this thread" for
 * an agent. Greyed in the archive.
 */
/**
 * @param {ThreadRow|null|undefined} t
 * @param {(() => void)|null} quit
 * @returns {Array.<MenuItem>}
 */
export function humanItems(t, quit) {
  return [item(tp('gs.leave_thread'), quit,
    tp('gs.leave_tip'),
    t && t.state === 'archived' ? tp('gs.thread_archived') : null, { danger: true })];
}

// -- closing a thread: orphan sessions
// ---------------------------------------------------------

/**
 * The open sessions of thread `t` that take part in no OTHER open thread (under their name
 * or through their agent's row): those that its closing leaves without a thread. A session
 * of the thread = a participant under its name, or a session of the agent of a "whole agent"
 * row. `sessions`: the rows of GET /api/v3/ui/sessions (read before or after closing: the thread
 * itself never counts).
 */
/**
 * @param {ThreadRow|null|undefined} t
 * @param {UISessionRow[]|null} sessions
 * @returns {UISessionRow[]}
 */
export function orphanSessions(t, sessions) {
  if (!t || !sessions) return [];
  const shares = (t.participants || []).filter((p) => p.agent_type !== HUMAN);
  const ids = new Set(shares.filter((p) => p.session_id != null).map((p) => p.session_id));
  const agents = new Set(shares.filter((p) => p.session_id == null && p.handle).map((p) => p.handle));
  return sessions.filter((s) => !s.ended_at && (ids.has(s.id) || agents.has(s.handle))
    && !openThreads(s).some((f) => f.id !== t.id));
}

/**
 * Among `sessions`, those that leave: checked by the human AND endable (nothing automatic,
 * nothing impossible, nothing already requested).
 */
/**
 * @param {UISessionRow[]|null} sessions
 * @param {Set.<number>} checkedOnes
 * @returns {UISessionRow[]}
 */
export function toTerminate(sessions, checkedOnes) {
  return (sessions || []).filter((s) => checkedOnes.has(s.id) && endEffect(s).actif);
}

// -- add to a thread, open a thread with it
// ---------------------------------------------------

/**
 * The address of a session to bring it into a thread (`handle#code`), or null.
 */
/**
 * @param {UISessionRow|null|undefined} s
 * @returns {string|null}
 */
export function refSession(s) {
  return s && s.handle && s.code ? `${s.handle}#${s.code}` : null;
}

/**
 * The open threads where to add it: neither those where it already is, nor closed ones; most
 * recently active first. `threads`: GET /api/v3/ui/threads?state=open.
 */
/**
 * @param {ThreadRow[]|null} threadList
 * @param {UISessionRow|null|undefined} s
 * @returns {Array.<{id: number, subject: string}>}
 */
export function addableThreads(threadList, s) {
  const already = new Set(openThreads(s).map((f) => f.id));
  const here = (t) => (t.participants || []).some((p) => p.agent_type !== HUMAN
    && s && p.handle === s.handle && p.session_code === s.code);
  return (threadList || []).filter((t) => t.state === 'open' && !already.has(t.id) && !here(t))
    .sort((a, b) => String(b.last_activity_at || '').localeCompare(String(a.last_activity_at || '')))
    .map((t) => ({ id: t.id, subject: t.subject }));
}

/**
 * The open 1:1 between the human and this session (`handle`, `code`; without a code: the
 * whole agent), or null.
 */
/**
 * @param {ThreadRow[]|null} threadList
 * @param {string} handle
 * @param {string|null} code
 * @returns {ThreadRow|null}
 */
export function oneToOneThread(threadList, handle, code) {
  return (threadList || []).find((t) => {
    const ps = t.participants || [];
    return ps.length === 2
      && ps.some((p) => p.agent_type === HUMAN)
      && ps.some((p) => p.agent_type !== HUMAN && p.handle === handle
        && (code ? p.session_code === code : !p.session_code));
  }) || null;
}
