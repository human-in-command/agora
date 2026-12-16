/*
 * Odea v2 — the user's interface, handoff-pure.js: handing off a session: the session writes
 * its handoff, Odea spawns a successor in the same place that takes over its threads, then
 * ends the old one (or marks it "handed off" if it is held outside Odea). The logic of the
 * screen, pure (neither DOM nor network), tested by node tests/front/relais.test.mjs: the ⋯
 * menu action, the tag of the row of the Sessions view, the effect said before sending, the
 * "Abandoned handoffs" card of "For You".
 * The same action in the "Participants" panel of a thread; the successor says it has come
 * back (`retour`: awaited, back, silent): the participant's tag, and "For You" for a silent
 * successor.
 *
 * Data: `handoff` and `takeover_of` of GET /api/v3/ui/sessions (`domain/relais.vue`),
 * `abandoned_handoffs` of GET /api/v3/ui/for-you, `releve_de` of a thread's participants (GET
 * /api/v3/ui/threads/{id}).
 */

// @ts-check

/**
 * A session row of the Sessions view.
 * @typedef {import('../../tests/front/types/api.js').UISessionRow} UISessionRow
 */

/**
 * The `handoff` (or `takeover_of`) block of a session row.
 * @typedef {object} HandoffRef
 * @property {number} id
 * @property {string} state
 * @property {boolean} [has_note]
 * @property {{name?: string}|null} [successor]
 * @property {{name?: string}|null} [previous]
 * @property {{state?: string}|null} [feedback]
 * @property {string} [end_mode]
 * @property {string} [reason]
 * @property {string|null} [seen_at]
 * @property {string} [trigger_kind]
 * @property {string} [trigger]
 * @property {number|null} [triggered_context]
 * @property {number|null} [triggered_threshold]
 * @property {string|null} [done_at]
 * @property {string|null} [abandoned_at]
 */

/**
 * An abandoned-handoff card row of GET /api/v3/ui/for-you.
 * @typedef {object} AbandonedHandoff
 * @property {string} state
 * @property {string|null} [reason]
 * @property {{name?: string}|null} [successor]
 * @property {{name?: string}|null} [previous]
 * @property {string|null} [done_at]
 * @property {string|null} [abandoned_at]
 * @property {string} [trigger_kind]
 */

/**
 * One spawn offer of a machine, as the launch views serve them.
 * @typedef {object} SpawnOffer
 * @property {string} machine
 * @property {string} tool
 * @property {boolean} [browse]
 * @property {{browse?: boolean}|null} [capabilities]
 * @property {Array.<string|{name?: string, path?: string}>} [repositories]
 */

/**
 * One batch result of POST /api/v3/ui/sessions/handoffs.
 * @typedef {object} HandoffBatchResult
 * @property {number} session_id
 * @property {boolean} ok
 * @property {string|null} [line]
 * @property {string|null} [reason]
 * @property {string|null} [code]
 */

import { tn, tp } from './i18n-pure.js';

const ACTIVE_ONES = ['handoff_note', 'launch'];

/** Trim whitespace and any trailing periods so "{raison}." never renders as "..". */
/** @param {string|null|undefined} reason @returns {string} */
function normalizeAbandonReason(reason) {
  const cleaned = String(reason || '').trim().replace(/\.+$/, '').trim();
  return cleaned || '?';
}

/** The handoff in progress (handoff requested, successor spawned), or null. */
/** @param {HandoffRef|null|undefined} r @returns {HandoffRef|null} */
function isActive(r) { return r && ACTIVE_ONES.includes(r.state) ? r : null; }

/** Handed off and marked: held outside Odea, it is still open. */
/** @param {HandoffRef|null|undefined} r @returns {boolean} */
function marked(r) { return !!(r && r.state === 'done'); }

/**
 * The "Hand off…" action of the ⋯ menu: null on a terminated session; greyed during a
 * handoff or once handed off.
 */
/**
 * @param {UISessionRow|null|undefined} s
 * @returns {{label: string, desactive: boolean, aide: string}|null}
 */
export function handoffItem(s) {
  if (!s || s.ended_at) return null;
  const r = s.handoff;
  if (isActive(r)) {
    return { label: tp('rl.in_progress'), desactive: true,
      aide: tp(r.state === 'handoff_note' ? 'rl.in_progress_tip' : 'rl.declared_tip') };
  }
  if (marked(r)) {
    return { label: tp('rl.done'), desactive: true,
      aide: tp('rl.done_by', { nom: (r.successor && r.successor.name) || tp('rl.its_relay') }) };
  }
  return { label: tp('gs.handoff'), desactive: false, aide: tp('gs.handoff_tip') };
}

/** "Read the handoff": only once deposited. */
/**
 * @param {UISessionRow|null|undefined} s
 * @returns {{label: string, desactive: boolean, aide: string}|null}
 */
export function handoffNoteItem(s) {
  const r = s && s.handoff;
  if (!r || !r.has_note) return null;
  return { label: tp('rl.read_handoff'), desactive: false,
    aide: r.successor ? tp('rl.taken_over_by', { nom: r.successor.name }) : tp('rl.what_relay_gets') };
}

/** The line of the taken-over threads shown at the top of "Read the handoff". */
/**
 * @param {Array.<{id: number, subject?: string|null}>|null|undefined} threads
 * @returns {string|null}
 */
export function handoffNoteThreadsText(threads) {
  const list = Array.isArray(threads) ? threads : [];
  if (!list.length) return null;
  const quoted = list.slice(0, 12).map((f) => `#${f.id}${f.subject ? ` ${tp('ev.quoted', { texte: f.subject })}` : ''}`);
  const remainder = list.length > 12 ? tp('rl.and_more', { n: list.length - 12 }) : '';
  return tp('rl.threads_taken_over', { n: list.length, fils: quoted.join(', '), reste: remainder });
}

/**
 * The row tag (Sessions view): `{texte, titre}` or null. An abandonment already read in "For
 * You" no longer shows.
 */
/**
 * @param {HandoffRef|null|undefined} r
 * @returns {{texte: string, titre: string}|null}
 */
export function handoffTag(r) {
  if (!r) return null;
  if (r.state === 'handoff_note') {
    return { texte: tp('rl.handoff_requested'), titre: tp('rl.handoff_writing', { n: r.id }) };
  }
  if (r.state === 'launch') {
    return { texte: tp('rl.relay_launched'), titre: tp('rl.handoff_declaring', { n: r.id }) };
  }
  if (r.state === 'hibernated') {
    return { texte: tp('wh.badge'), titre: tp('wh.wake_tip') };
  }
  if (r.state === 'done') {
    const name = (r.successor && r.successor.name) || tp('rl.its_relay');
    const silent = r.feedback && r.feedback.state === 'silent';
    return { texte: tp('rl.done_by_short', { nom: name }) + (silent ? tp('rl.silent_relay_suffix') : ''), titre: silent
      ? tp('rl.silent_relay_tip', { nom: name })
      : r.end_mode === 'marked' ? tp('rl.outside_tip') : tp('rl.passed_to_relay_tip') };
  }
  if (r.state === 'abandoned' && !r.seen_at) {
    return { texte: tp('rl.abandoned'), titre: tp('rl.abandoned_tip', { raison: normalizeAbandonReason(r.reason) }) };
  }
  return null;
}

/** The session is the successor of another: "successor of X". */
/**
 * @param {UISessionRow|null|undefined} s
 * @returns {string|null}
 */
export function successorOf(s) {
  return s && s.takeover_of ? tp('rl.relay_of', { nom: s.takeover_of.name || `n° ${s.takeover_of.id}` }) : null;
}

/**
 * What the action will do, said before sending (confirmation strip). The fate of the old one
 * comes from `end` (the same computation as "end"): ended only if Odea spawned it. Optional
 * `choix` (`{outilNom, modele, effort}`) updates the sentence live.
 */
/**
 * @param {UISessionRow} s
 * @param {{outilNom?: string, modele?: string, effort?: string}|null} [choice]
 * @returns {string}
 */
export function handoffEffect(s, choice = null) {
  const f = /** @type {{mode?: string, via?: string, reason?: string}} */ ((s && s.end) || {});
  let after;
  if (f.mode === 'process' && f.via === 'launch') after = tp('rl.then_ended');
  else if (f.mode === 'agora_only') after = tp('rl.then_closed');
  else after = tp('rl.then_marked');
  const toolName = (choice && choice.outilNom) || s.tool || '?';
  const details = [toolName];
  if (choice && choice.modele) details.push(tp('ev.model_of', { modele: choice.modele === '__outil__' ? tp('ev.tool_default_short') : choice.modele }));
  if (choice && choice.effort) details.push(tp('ev.effort_of', { effort: choice.effort }));
  return tp('rl.effect', { machine: s.machine || '?', details: details.join(', '), apres: after });
}

/** @param {string|null|undefined} p @returns {string} */
function normalizePath(p) {
  let c = String(p || '').trim().replace(/\\/g, '/').toLowerCase();
  while (c.length > 1 && c.endsWith('/') && !/^[a-z]:\/$/.test(c)) c = c.slice(0, -1);
  return c;
}

/** @param {string} pathNorm @param {string} repoNorm @returns {boolean} */
function pathMatchesRepo(pathNorm, repoNorm) {
  if (!pathNorm || !repoNorm) return false;
  return pathNorm === repoNorm || pathNorm.endsWith(`/${repoNorm}`);
}

/** @param {string} pathNorm @param {string} cwdNorm @returns {boolean} */
function pathContainsCwd(pathNorm, cwdNorm) {
  if (!pathNorm || !cwdNorm) return false;
  if (cwdNorm === pathNorm) return true;
  const prefix = pathNorm.endsWith('/') ? pathNorm : `${pathNorm}/`;
  return cwdNorm.startsWith(prefix);
}

/**
 * @param {string|{name?: unknown, path?: unknown}|null|undefined} entry
 * @param {string} repoNorm
 * @param {string} cwdNorm
 * @returns {boolean}
 */
function offerRepoMatches(entry, repoNorm, cwdNorm) {
  if (typeof entry === 'string') {
    const rawNorm = normalizePath(entry);
    if (!rawNorm) return false;
    return pathMatchesRepo(rawNorm, repoNorm) || pathContainsCwd(rawNorm, cwdNorm);
  }
  if (!entry || typeof entry !== 'object') return false;
  const nameNorm = typeof entry.name === 'string' ? normalizePath(entry.name) : '';
  const pathNorm = typeof entry.path === 'string' ? normalizePath(entry.path) : '';
  if (repoNorm && (nameNorm === repoNorm || pathMatchesRepo(pathNorm, repoNorm))) return true;
  if (pathContainsCwd(pathNorm, cwdNorm)) return true;
  return false;
}

/**
 * The spawn offers of the session's machine that can take over from it (its repository or
 * `cwd` matches an offer repository entry — string or `{name, path}`, including nested
 * repository slugs by path-segment suffix and worktree/subfolder `cwd` — or the offer allows
 * folder-spawn when the session has a folder). Pure.
 */
/**
 * @param {SpawnOffer[]|null|undefined} offers
 * @param {UISessionRow|null|undefined} s
 * @returns {SpawnOffer[]}
 */
export function sessionHandoffOffers(offers, s) {
  if (!s || !s.machine) return [];
  const repoRaw = typeof s.repo === 'string' ? s.repo.trim() : '';
  const repoNorm = repoRaw && repoRaw !== 'aucun' ? normalizePath(repoRaw) : '';
  const cwd = typeof s.cwd === 'string' ? s.cwd.trim() : '';
  const cwdNorm = normalizePath(cwd);
  const hasFolder = !!(s.has_folder || cwd);
  return (offers || []).filter((o) => {
    if (!o || o.machine !== s.machine || !o.tool) return false;
    if (hasFolder && (o.browse || o.capabilities?.browse)) return true;
    if (!Array.isArray(o.repositories)) return false;
    return o.repositories.some((entry) => offerRepoMatches(entry, repoNorm, cwdNorm));
  });
}

/**
 * The body sent to `POST /api/v3/ui/sessions/{id}/handoffs` according to the selectors of the
 * strip (`outilInitial`, `outil`, `modele`, `effort`). Without change: `{}` (the inheritance
 * from the old one applies). Pure.
 */
/**
 * @param {{outilInitial?: string, outil?: string, modele?: string, effort?: string}} [choice]
 * @returns {{tool?: string, model?: string, reasoning?: string}}
 */
export function handoffBodyUI({ outilInitial: initialTool, outil: tool, modele: model, effort } = {}) {
  const body = {};
  const o = typeof tool === 'string' ? tool.trim() : '';
  const init = typeof initialTool === 'string' ? initialTool.trim() : '';
  if (o && o !== init) body.tool = o;
  if (model === '__outil__') body.model = '';
  else if (typeof model === 'string' && model.trim()) body.model = model.trim();
  if (typeof effort === 'string' && effort.trim()) body.reasoning = effort.trim();
  return body;
}

/** "For You": the title of the abandoned handoffs card. */
/** @param {number} n @returns {string} */
export function abandonsTitle(n) { return n > 1 ? tp('rl.abandoned_many') : tp('rl.abandoned_one'); }

/**
 * "For You": the card title: abandonments, silent successors, or both.
 */
/**
 * @param {AbandonedHandoff[]} list
 * @returns {string}
 */
export function handoffTitle(list) {
  const silentOnes = list.filter((r) => r.state === 'done').length;
  if (!silentOnes) return abandonsTitle(list.length);
  if (silentOnes === list.length) return silentOnes > 1 ? tp('rl.silent_many') : tp('rl.silent_one');
  return tp('rl.to_check');
}

/** "For You": the line of an abandoned handoff, or of a silent successor. */
/**
 * @param {AbandonedHandoff} r
 * @returns {string}
 */
export function abandonLine(r) {
  const name = (r.previous && r.previous.name) || tp('rl.the_session');
  if (r.state === 'done') {
    return tp('rl.silent_line', { releve: (r.successor && r.successor.name) || '?', nom: name });
  }
  return tp('rl.abandoned_line', { nom: name, raison: normalizeAbandonReason(r.reason) });
}

/** "For You": the line date (the abandonment, or the handoff done). */
/**
 * @param {AbandonedHandoff} r
 * @returns {string|null}
 */
export function handoffDate(r) { return r.state === 'done' ? r.done_at : r.abandoned_at; }

// -- hand off several sessions at once
// ------------------------------------------------------
//
// POST /v3/ui/sessions/handoffs `{sessions: [id…]}` → `{results: [{session_id, ok: true,
// handoff, line} | {session_id, ok: false, code, reason}], done, refused}`; the server
// launches them one after the other, 10 at most.

/**
 * The number of sessions a handoff batch takes at most (the server refuses beyond).
 */
export const HANDOFF_BATCH_MAX = 10;

/**
 * Why a session of the selection cannot be handed off, or null if it can (the same
 * computation as the ⋯ menu action).
 */
/**
 * @param {UISessionRow|null|undefined} s
 * @returns {string|null}
 */
export function noHandoffCause(s) {
  if (!s || s.ended_at) return tp('rl.ended');
  const it = handoffItem(s);
  if (!it.desactive) return null;
  return isActive(s.handoff) ? tp('rl.in_progress_short') : tp('rl.done_lower');
}

/**
 * The selection, for the batch button: `{parties, exclues: [{s, raison}], trop, desactive,
 * libelle, titre}`. Beyond `max` handoff-able ones, the button says so and disables itself.
 */
/**
 * @param {UISessionRow[]|null} chosenOnes
 * @param {number} [max]
 * @returns {{parties: UISessionRow[], exclues: Array.<{s: UISessionRow, raison: string}>, trop: boolean, desactive: boolean, libelle: string, titre: string}}
 */
export function handoffBatch(chosenOnes, max = HANDOFF_BATCH_MAX) {
  const parts = []; const excludedOnes = [];
  for (const s of chosenOnes || []) {
    const cause = noHandoffCause(s);
    if (cause) excludedOnes.push({ s, raison: cause }); else parts.push(s);
  }
  const tooMany = parts.length > max;
  return {
    parties: parts, exclues: excludedOnes, trop: tooMany, desactive: !parts.length || tooMany,
    libelle: tooMany ? tp('rl.lot_too_many', { max, n: parts.length }) : tp('rl.lot_label'),
    titre: tooMany ? tp('rl.lot_too_many_tip', { max, n: parts.length - max })
      : !parts.length ? tp('rl.lot_none_tip')
        : tp('rl.lot_tip', { sessions: tn('rev.n_sessions', parts.length) }),
  };
}

/** The effect of the batch, said before sending. */
/** @param {number} n @returns {string} */
export function batchHandoffEffect(n) {
  return n > 1 ? tp('rl.lot_effect_many', { n }) : tp('rl.lot_effect_one', { n });
}

/**
 * The effect for one session of the batch, short (a line of the strip): the fate of the old
 * one comes from `end`, like `handoffEffect`.
 */
/**
 * @param {UISessionRow|null|undefined} s
 * @returns {string}
 */
export function shortHandoffEffect(s) {
  const f = /** @type {{mode?: string, via?: string, reason?: string}} */ ((s && s.end) || {});
  if (f.mode === 'process' && f.via === 'launch') return tp('rl.court_ended');
  if (f.mode === 'agora_only') return tp('rl.court_closed');
  return tp('rl.court_marked');
}

/**
 * The report of one session of the batch: the server's line, or the refusal and its reason.
 */
/**
 * @param {HandoffBatchResult|null|undefined} r
 * @returns {string}
 */
export function handoffResult(r) {
  if (r && r.ok) return r.line || tp('rl.requested_lower');
  const why = String((r && (r.reason || r.code)) || tp('rl.refused_short')).replace(/\.$/, '');
  return tp('rl.refused', { why });
}

/**
 * "For You": the meta line of a handoff item — an automatic hibernation or
 * handoff is never labelled as requested by a human.
 */
/**
 * @param {HandoffRef|AbandonedHandoff|null|undefined} r
 * @param {string} who
 * @param {string} agoText
 * @returns {string}
 */
export function handoffMetaLine(r, who, agoText) {
  if (r && r.trigger_kind === 'hibernate') return tp('pt.auto_hibernate_meta', { ago: agoText });
  if (r && r.trigger_kind === 'auto') return tp('pt.auto_handoff_meta', { ago: agoText });
  return tp('pt.requested_by', { qui: who, ago: agoText });
}
