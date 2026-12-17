/*
 * Odea v2 — the user's interface, auto-handoff-pure.js:
 * automatic handoff above a context threshold: the logic without DOM or network: the header
 * button (state and threshold), the threshold menu, the day's counter, the "Do not hand off
 * automatically" item of a session's ⋯ menu, the "auto handoff" tag of Sessions and the
 * mention of the "X handed off by Y" line in a thread.
 *
 * Data: GET /api/v3/ui/settings/auto-handoff → `{active, threshold, default, min, max, proposed,
 * tools, today}`; the Sessions view serves the same object (`auto_handoff`) and, per
 * session, `auto_handoff_excluded`, `handoff.trigger` and `takeover_of.trigger`.
 */

// @ts-check

/**
 * The auto-handoff setting of GET /api/v3/ui/settings/auto-handoff.
 * @typedef {object} AutoHandoffSettings
 * @property {boolean} active
 * @property {number|null} threshold
 * @property {number|null} default
 * @property {number|null} min
 * @property {number|null} max
 * @property {number[]} proposed
 * @property {number} [today]
 * @property {boolean} [wakeups_paused]
 */

/**
 * A session row of the Sessions view, for its ⋯ menu and tags.
 * @typedef {import('../../tests/front/types/api.js').UISessionRow} UISessionRow
 */

import { OUTILS as SHEETS } from './outils.js';
import { tn, tp } from './i18n-pure.js';

/**
 * The tools that can be handed off: their measure is a fill level; Cursor never (its measure
 * is a cumulative total). `releve_auto` of the tool sheet.
 */
export const TOOLS = Object.keys(SHEETS).filter((t) => SHEETS[t].releve_auto);

/** "300 k": a number of tokens in thousands. */
/** @param {number|null|undefined} n @returns {string} */
export function k(n) {
  if (n == null || !Number.isFinite(Number(n))) return '?';
  return `${Math.round(Number(n) / 1000)} k`;
}

/**
 * The header button: `{texte, etat, titre}`: state (on/off) and threshold, readable at a
 * glance. Null without a setting read.
 */
/**
 * @param {AutoHandoffSettings|null|undefined} r
 * @returns {{texte: string, etat: string, titre: string}|null}
 */
export function button(r) {
  if (!r) return null;
  const state = r.active ? 'marche' : 'arret';
  const text = r.active ? `${tp('ra.label')} · ${k(r.threshold)}` : tp('ra.label_off');
  const day = r.today ? ` · ${counter(r.today)}` : '';
  const title = r.active
    ? tp('ra.on_tip', { seuil: k(r.threshold), jour: day })
    : tp('ra.off_tip', { jour: day });
  return { texte: text, etat: state, titre: title };
}

/** "2 automatic handoffs today" (nothing at 0). */
/** @param {number|null|undefined} n @returns {string} */
export function counter(n) {
  if (!n) return '';
  return tn('ra.today', n);
}

/**
 * The menu thresholds: those proposed by the server, plus the set threshold if missing;
 * sorted. `[{valeur, texte, choisi, defaut}]`.
 */
/**
 * @param {AutoHandoffSettings|null|undefined} r
 * @returns {Array.<{valeur: number, texte: string, choisi: boolean, defaut: boolean}>}
 */
export function thresholds(r) {
  if (!r) return [];
  const l = new Set((r.proposed || []).filter((v) => v >= (r.min || 0) && v <= (r.max || Infinity)));
  if (r.threshold != null) l.add(r.threshold);
  return [...l].sort((a, b) => a - b).map((v) => ({ valeur: v, texte: k(v),
    choisi: v === r.threshold, defaut: v === r.default }));
}

/** What the menu says under the switch. */
/** @param {AutoHandoffSettings|null|undefined} r @returns {string} */
export function explanation(r) {
  if (!r) return '';
  return tp('ra.explain', { seuil: k(r.threshold), optout: tp('ra.optout') });
}

/**
 * The item of a session's ⋯ menu: `{label, raison, exclue}`: a non-null `raison` greys the
 * item. `s`: the row of the Sessions view (null: unknown).
 */
/**
 * @param {UISessionRow|null|undefined} s
 * @returns {{label: string, raison: string|null, aide: string, exclue: boolean}}
 */
export function autoHandoffItem(s) {
  const excluded = !!(s && s.auto_handoff_excluded);
  const label = excluded ? tp('ra.optout_cancel') : tp('ra.optout');
  let cause = null;
  if (!s) cause = tp('ra.why_unknown');
  else if (s.ended_at) cause = tp('ra.why_ended');
  else if (s.tool && !TOOLS.includes(s.tool)) {
    cause = /^cursor/.test(s.tool) ? tp('ra.why_cursor') : tp('ra.why_tool');
  }
  else if (!(s.origin && s.origin.agora)) cause = tp('ra.why_outside');
  const help = excluded ? tp('ra.help_optout_cancel') : tp('ra.help_optout');
  return { label, raison: cause, aide: help, exclue: excluded };
}

/** The row tags (Sessions view): `[{texte, titre}]`. */
/**
 * @param {UISessionRow|null|undefined} s
 * @returns {Array.<{texte: string, titre: string}>}
 */
export function tags(s) {
  const l = [];
  if (!s) return l;
  const r = s.handoff;
  if (r && r.trigger === 'auto' && (r.state === 'handoff_note' || r.state === 'launch')) {
    l.push({ texte: tp('ra.tag'), titre: tp('ra.requested_tip', { contexte: k(r.triggered_context), seuil: k(r.triggered_threshold) }) });
  } else if (s.takeover_of && s.takeover_of.trigger === 'auto') {
    l.push({ texte: tp('ra.tag'), titre: tp('ra.from_tip', { nom: s.takeover_of.name || `n° ${s.takeover_of.id}` }) });
  }
  if (s.auto_handoff_excluded && !s.ended_at) {
    l.push({ texte: tp('ra.no_tag'), titre: tp('ra.exception_tip') });
  }
  return l;
}

/**
 * The mention of an "X handed off by Y" line (event `invitation`, `par: relais`): "automatic
 * handoff, 312 k > 300 k", or null.
 */
/**
 * @param {{declencheur?: string, contexte?: number, seuil?: number}|null} d
 * @returns {string|null}
 */
export function mentionText(d) {
  if (!d || d.declencheur !== 'auto') return null;
  if (d.contexte && d.seuil) return tp('ra.mention_measured', { contexte: k(d.contexte), seuil: k(d.seuil) });
  return tp('ra.mention');
}

/**
 * The discreet header indicator shown while the owner's wake-ups are paused:
 * `{texte, titre}` when `r.wakeups_paused` is truthy, otherwise null.
 */
/**
 * @param {AutoHandoffSettings|null|undefined} r
 * @returns {{texte: string, titre: string}|null}
 */
export function wakeupsPauseIndicator(r) {
  if (!r || !r.wakeups_paused) return null;
  return {
    texte: tp('ra.wakeups_paused_badge'),
    titre: tp('ra.wakeups_paused_tip'),
  };
}

/**
 * The "Pause wake-ups" switch state in the quick settings menu:
 * `{actif, label, aide, prochain}`.
 */
/**
 * @param {AutoHandoffSettings|null|undefined} r
 * @returns {{actif: boolean, label: string, aide: string, prochain: {wakeups_paused: boolean}}}
 */
export function wakeupsPauseSwitch(r) {
  const on = !!(r && r.wakeups_paused);
  return {
    actif: on,
    label: tp('ra.wakeups_pause_title'),
    aide: tp('ra.wakeups_pause_explain'),
    prochain: { wakeups_paused: !on },
  };
}
