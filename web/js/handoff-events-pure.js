/*
 * Odea v2 — handoff-events-pure.js: pure rendering for the three lifecycle
 * system lines emitted on a handoff (note deposited, successor launched, and
 * takeover completed). Shared by classic handoffs and warm hibernation.
 *
 * Pure logic (neither DOM nor network).
 */

// @ts-check

/**
 * The `event_data` of a handoff lifecycle system line.
 * @typedef {object} HandoffEventData
 * @property {string} [stage]
 * @property {string} [ancienne]
 * @property {string} [predecessor]
 * @property {string} [releve]
 * @property {string} [invited]
 * @property {boolean} [hibernated]
 * @property {string} [requested_by]
 * @property {string} [requester]
 * @property {string} [reason]
 * @property {Record.<string, [string, string]>} [changes]
 * @property {boolean} [account_switch]
 * @property {string} [outil]
 * @property {string} [modele]
 * @property {string} [raisonnement]
 * @property {string} [arbitrage]
 * @property {string} [declencheur]
 * @property {number} [contexte]
 * @property {number} [seuil]
 */

/**
 * The rendered system line.
 * @typedef {object} HandoffEventView
 * @property {string} famille
 * @property {string|null} ton
 * @property {string|null} qui
 * @property {string} texte
 */

import { mentionText as autoHandoffMention } from './auto-handoff-pure.js';
import { tp } from './i18n-pure.js';

/** @param {HandoffEventData} d @param {(name: string) => string} readableName @returns {string} */
function handoffReasonSuffix(d, readableName) {
  const asked = d.requested_by === 'agent' && !d.requester ? tp('ev.asked_by_itself')
    : d.requested_by ? tp('ev.asked_by', { qui: readableName(d.requester) }) : '';
  const why = d.reason ? (asked ? tp('ev.colon') : tp('ev.sep')) + d.reason : '';
  return asked + why;
}

/** @param {HandoffEventData} d @returns {string[]} */
function handoffChangeParts(d) {
  return Object.entries(d.changes || {})
    .map(([what, [from, to]]) => tp('ev.changed_' + what, { avant: from, apres: to }));
}

/**
 * @param {HandoffEventData} d
 * @param {boolean} includeChanges
 * @returns {string}
 */
function handoffExtraSuffix(d, includeChanges) {
  const parts = [
    d.account_switch ? tp('ev.account_switch') : autoHandoffMention(d),
    ...(includeChanges ? handoffChangeParts(d) : []),
    'outil' in d && d.outil ? tp('ev.tool_of', { outil: d.outil }) : null,
    'modele' in d ? tp('ev.model_of', { modele: d.modele || tp('ev.tool_default_short') }) : null,
    'raisonnement' in d ? tp('ev.effort_of', { effort: d.raisonnement || tp('ev.tool_default_short') }) : null,
    d.arbitrage ? tp('ev.arbitration', { trace: d.arbitrage }) : null,
  ].filter(Boolean);
  return parts.map((x) => tp('ev.sep') + x).join('');
}

/**
 * Renders an `invited` handoff system line (`par === 'relais'` or `by === 'handoff'`).
 * Returns `{ famille, ton, qui, texte }`. Pure.
 */
/**
 * @param {HandoffEventData} d
 * @param {(name: string) => string} readableName
 * @returns {HandoffEventView}
 */
export function renderHandoffEvent(d, readableName) {
  const prev = String(d.ancienne || d.predecessor || '');

  if (d.stage === 'note_deposited') {
    const who = readableName(prev);
    const hibernating = d.hibernated ? tp('ev.sep') + tp('ev.handoff_hibernating') : '';
    const suffix = handoffReasonSuffix(d, readableName) + handoffExtraSuffix(d, false);
    return {
      famille: 'fil',
      ton: null,
      qui: who,
      texte: tp('ev.handoff_note_deposited', { qui: who }) + hibernating + suffix,
    };
  }

  if (d.stage === 'launch_requested') {
    const who = readableName(prev);
    const changes = handoffChangeParts(d).map((x) => tp('ev.sep') + x).join('');
    return {
      famille: 'arrivee',
      ton: null,
      qui: null,
      texte: tp('ev.handoff_launch_requested', { qui: who }) + changes,
    };
  }

  // Completed takeover (legacy rows and Stage 3): session keeps its name once.
  const next = String(d.releve || d.invited || '');
  const same = readableName(next) === readableName(prev);
  const who = same ? readableName(next) : readableName(prev.includes('«') ? prev : next.split('#')[0]);
  const suffix = handoffReasonSuffix(d, readableName) + handoffExtraSuffix(d, true);
  return {
    famille: 'arrivee',
    ton: 'live',
    qui: who,
    texte: tp('ev.fresh_session', { qui: who }) + suffix,
  };
}
