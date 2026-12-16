/*
 * Odea v2 — interface, agent-name-pure.js:
 * Pure logic for rendering another owner's agent without ever exposing a raw
 * local folder name (`agents.name` / `agents.repo` / `handle`).
 *
 * The server resolves an agent's public display name (current project sheet
 * title · tool, or neutral fallback) and marks `public_name_source` ("sheet" or
 * "fallback") along with `owner_display_name` (or `owner`). When the source is
 * "fallback", the interface translates the neutral label in the active UI
 * language ("agent de <personne> · <outil>" / "agent of <person> · <tool>").
 *
 * Pure logic (no DOM, no network): tested in tests/front/agent-public-name.test.mjs.
 */

// @ts-check

/**
 * Any agent / participant / availability shape the public name is read from: the
 * server resolves `public_name_source` ("sheet" | "fallback") and the owner names.
 * @typedef {object} AgentNameSource
 * @property {boolean} [human]
 * @property {boolean} [external]
 * @property {boolean} [externe]
 * @property {boolean} [author_external]
 * @property {boolean} [is_mine]
 * @property {string} [agent_type]
 * @property {string} [author_type]
 * @property {string} [owner_display_name]
 * @property {string} [author_owner_display_name]
 * @property {string|{display_name?: string, login?: string}} [owner]
 * @property {string} [public_name_source]
 * @property {string} [author_public_name_source]
 * @property {string} [display_name]
 * @property {string} [name]
 * @property {string} [agent_name]
 * @property {string} [author_name]
 * @property {string} [agent]
 * @property {string} [who]
 * @property {string} [author_handle]
 * @property {string} [ref]
 * @property {string} [author_ref]
 */

import { tp } from './i18n-pure.js';

const TOOL_LABELS = Object.freeze({
  'claude-code': 'Claude Code',
  claude: 'Claude Code',
  codex: 'Codex',
  'cursor-agent': 'Cursor',
  'cursor-ide': 'Cursor IDE',
  gemini: 'Gemini',
  grok: 'Grok',
  zcode: 'ZCode',
});

/** True iff `t` denotes a human or gateway guest agent rather than a coding agent. */
/** @param {string|null|undefined} t @returns {boolean} */
export function isHumanOrGuestType(t) {
  const s = String(t || '').trim().toLowerCase();
  return s === 'human' || s === 'humain' || s === 'guest' || s === 'invite';
}

/** True iff `x` represents a non-human, non-guest agent belonging to another owner. */
/** @param {AgentNameSource|null|undefined} x @returns {boolean} */
export function isExternalAgent(x) {
  if (!x || typeof x !== 'object') return false;
  if (x.human === true) return false;
  if (isHumanOrGuestType(x.agent_type || x.author_type)) return false;
  return !!(x.external || x.externe || x.author_external || x.is_mine === false);
}

/** Human-readable tool label matching domain.PublicAgentToolLabel, or '' when none applies. */
/** @param {string|null|undefined} agentType @returns {string} */
export function publicToolLabel(agentType) {
  const s = String(agentType || '').trim().toLowerCase();
  if (!s || s === 'app' || s === 'application' || isHumanOrGuestType(s)) return '';
  return TOOL_LABELS[s] || String(agentType).trim();
}

/** Extracts the owner display name from any agent/participant/availability shape. */
/** @param {AgentNameSource|null|undefined} x @returns {string} */
export function extractOwnerName(x) {
  if (!x || typeof x !== 'object') return '';
  if (x.owner_display_name) return String(x.owner_display_name).trim();
  if (x.author_owner_display_name) return String(x.author_owner_display_name).trim();
  if (typeof x.owner === 'string') return x.owner.trim();
  if (x.owner && typeof x.owner === 'object') {
    return String(x.owner.display_name || x.owner.login || '').trim();
  }
  return '';
}

/**
 * Localized neutral label for an external agent without a project sheet title:
 * FR: "agent de Alice · Claude Code" / "agent de Alice" / "agent externe · Claude Code" / "agent externe"
 * EN: "agent of Alice · Claude Code" / "agent of Alice" / "external agent · Claude Code" / "external agent"
 */
/** @param {string|null|undefined} owner @param {string|null|undefined} agentType @returns {string} */
export function neutralAgentLabel(owner, agentType) {
  const who = String(owner || '').trim();
  const tool = publicToolLabel(agentType);
  if (who && tool) return tp('agent.neutral_owner_tool', { qui: who, outil: tool });
  if (who) return tp('agent.neutral_owner', { qui: who });
  if (tool) return tp('agent.neutral_tool', { outil: tool });
  return tp('agent.neutral');
}

/**
 * The neutral label of the server (domain.ResolvePublicAgentName, in English) found in the
 * text of a system line, in the language of the interface; any other name, unchanged.
 */
/** @param {string} name @returns {string} */
export function localizedPublicName(name) {
  const m = /^(?:agent of (.+?)|external agent)(?: · (.+))?$/.exec(name);
  return m ? neutralAgentLabel(m[1], m[2]) : name;
}

/** Source tag carried by the server ("sheet" | "fallback" | ""). */
/** @param {AgentNameSource|null|undefined} x @returns {string} */
export function publicNameSource(x) {
  if (!x || typeof x !== 'object') return '';
  const raw = x.public_name_source || x.author_public_name_source || '';
  return String(raw).trim().toLowerCase();
}

/**
 * True when appending " (Owner)" or " · Owner" adds useful context.
 * False on neutral fallback labels, which already include the owner's name.
 */
/** @param {AgentNameSource|null|undefined} x @returns {boolean} */
export function shouldAppendOwner(x) {
  if (!x || typeof x !== 'object') return true;
  if (publicNameSource(x) === 'fallback') return false;
  return true;
}

/**
 * Safe public display name for another owner's agent across threads, cards,
 * team lists, and the Network view. Never derives a label from `handle`, `repo`,
 * or `machine`.
 */
/** @param {AgentNameSource|null|undefined} x @returns {string} */
export function externalAgentDisplayName(x) {
  if (!x || typeof x !== 'object') return neutralAgentLabel('', '');
  const owner = extractOwnerName(x);
  const agentType = x.agent_type || x.author_type || '';
  const src = publicNameSource(x);

  if (src === 'fallback') {
    return neutralAgentLabel(owner, agentType);
  }

  const candidate = String(
    x.display_name || x.name || x.agent_name || x.author_name || x.agent || x.who || x.author_handle || '',
  ).trim();

  // Never render a raw "folder-tool@machine" handle for an external agent.
  if (candidate && !candidate.includes('@')) {
    return candidate;
  }
  return neutralAgentLabel(owner, agentType);
}

/**
 * Safe tooltip address for an agent: for another owner's agent, only the opaque
 * server-issued reference (`dispo:<n>` or `agent:<id>`) or empty — never raw
 * `handle`, `machine`, or `session_code`.
 */
/** @param {AgentNameSource|null|undefined} x @returns {string} */
export function externalAgentAddress(x) {
  if (!x || typeof x !== 'object') return '';
  const ref = String(x.ref || x.author_ref || '').trim();
  if (ref && !ref.includes('@')) return ref;
  return '';
}
