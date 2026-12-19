// @ts-check
/*
 * Odea v2 — events-shared-pure.js: the helpers every event renderer shares (display names,
 * the `event_data` of a message, the notes appended to an arrival line, the parts of a
 * "credit exhausted" line). Pure: no DOM, no network.
 */

import { localizedPublicName } from './agent-name-pure.js';
import { tp } from './i18n-pure.js';
import { chainRefusalList } from './spawn-refusal-pure.js';
import { dateTime } from './wakeups-display-pure.js';

// The parts of a "credit exhausted" line: the subscription, the window and when it resets.
const PROVIDER_NAMES = { anthropic: 'Claude', google: 'Gemini', zai: 'GLM', openai: 'ChatGPT' };

export function creditProvider(d) {
  return d.provider_libelle || PROVIDER_NAMES[d.provider] || d.provider;
}

export function creditWindow(d) {
  if (d.fenetre === 'week' || d.fenetre === 'semaine') return tp('machines.week');
  return d.fenetre || tp('ev.quota');
}

/** What a session out of credit waits for: on a client project, no other subscription. */
export function creditWait(d) {
  return tp(d.client_zdr ? 'ev.client_zdr_waits' : 'ev.waiting_resume');
}

/** The subscription of a "not ZDR" line, and the sessions of the client's project on it. */
export const zdrSubscription = (d) => PROVIDER_NAMES[d.subscription] || d.label;
export const zdrSessions = (d) => (d.sessions || []).join(', ') || tp('ev.a_session');

export function creditResumption(d) {
  const when = d.remise_paris || (d.resets_at ? dateTime(d.resets_at) : '');
  return when ? tp('ev.resumes', { quand: when }) : '';
}

/**
 * The display name of an `event_data` value, which until then carried technical addresses.
 * See the module header.
 */
export function readableName(s) {
  if (s == null) return tp('ev.a_session');
  const raw = String(s).trim();
  if (!raw) return tp('ev.a_session');
  // The session code after # ("…@nomade#Parti socialiste"), before anything: a role can
  // itself carry quotation marks ("Conducteur du cycle « … »").
  const hash = raw.indexOf('#');
  if (hash !== -1 && !raw.slice(hash + 1).includes('@')) {
    const code = raw.slice(hash + 1).trim();
    if (code) return code;
  }
  // The quoted role at the end of the address ("…@workstation « Expert UX »").
  const roleName = raw.match(/«\s*([^»]+)»\s*$/);
  if (roleName) return roleName[1].trim();
  const atSign = raw.indexOf('@');
  if (atSign === -1) return localizedPublicName(raw);
  const local = raw.slice(0, atSign).trim();
  if (!local) return raw;
  // A handle without a hyphen is a human's: their name, capitalized.
  if (!local.includes('-')) return local.charAt(0).toUpperCase() + local.slice(1);
  return local; // an agent: repository-tool, without the machine
}

/**
 * The session a value names: the readable name of an address that may carry the role
 * ("…@workstation « Expert UX »") or the code ("…#Lot 638").
 */
export const sessionName = (s) => readableName(s);

/**
 * `event_data` of a message, always an object (the database carries JSON; an older line,
 * nothing).
 */
export const payload = (m) => (m && typeof m.event_data === 'object' && m.event_data) || {};

/**
 * What an agent said when it imposed the tool, model or effort of a session it launched
 * (`because`, written by the server on the arrival line): ` : « … »`, or nothing. The text is
 * the agent's own, never verified: it goes through `textContent` like the rest of the line.
 */
export function becauseNote(d) {
  const reason = d && typeof d.because === 'string' ? d.because.replace(/\s+/g, ' ').trim() : '';
  return reason ? tp('ev.because_note', { raison: reason }) : '';
}

/**
 * The note of a launch chain's start line (#1007): the subscription the session started
 * with, and what was refused before, each with its cause — ` : « … »`-style, appended to
 * the arrival line. An older line has no `refusals`: nothing is invented.
 */
export function chainNote(d) {
  const provider = d && typeof d.provider === 'string' ? d.provider.trim() : '';
  const refusals = chainRefusalList(d);
  return provider && refusals ? tp('ev.chain_note', { fournisseur: provider, refus: refusals }) : '';
}

/**
 * Why a participant entered (`reason`, written by the server on the arrival line, `raison` once
 * the interface has normalized it): `: …`, or nothing. An older line has no reason: the sentence
 * then stops after the name, and no reason is invented (#943).
 */
export function entryReason(d) {
  const raw = d ? (typeof d.raison === 'string' ? d.raison : d.reason) : '';
  const reason = typeof raw === 'string' ? raw.replace(/\s+/g, ' ').trim() : '';
  return reason ? tp('ev.entry_reason', { raison: reason }) : '';
}

/**
 * Does the ⏳ line carry the session's ✅ (`reactions`: the pills of the message, `{emoji,
 * …}`)?
 */
export function awaitingDelivery(m) {
  return !!(m && m.event === 'waiting_turn'
    && (m.reactions || []).some((p) => p && p.emoji === '✅'));
}
