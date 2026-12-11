/*
 * Agora v2 — interface, agent-name-pure.js:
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
export function isHumanOrGuestType(t) {
  const s = String(t || '').trim().toLowerCase();
  return s === 'human' || s === 'humain' || s === 'guest' || s === 'invite';
}

/** True iff `x` represents a non-human, non-guest agent belonging to another owner. */
export function isExternalAgent(x) {
  if (!x || typeof x !== 'object') return false;
  if (x.human === true) return false;
  if (isHumanOrGuestType(x.agent_type || x.author_type)) return false;
  return !!(x.external || x.externe || x.author_external || x.is_mine === false);
}

/** Human-readable tool label matching domain.PublicAgentToolLabel, or '' when none applies. */
export function publicToolLabel(agentType) {
  const s = String(agentType || '').trim().toLowerCase();
  if (!s || s === 'app' || s === 'application' || isHumanOrGuestType(s)) return '';
  return TOOL_LABELS[s] || String(agentType).trim();
}

/** Extracts the owner display name from any agent/participant/availability shape. */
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
export function localizedPublicName(name) {
  const m = /^(?:agent of (.+?)|external agent)(?: · (.+))?$/.exec(name);
  return m ? neutralAgentLabel(m[1], m[2]) : name;
}

/** Source tag carried by the server ("sheet" | "fallback" | ""). */
export function publicNameSource(x) {
  if (!x || typeof x !== 'object') return '';
  const raw = x.public_name_source || x.author_public_name_source || '';
  return String(raw).trim().toLowerCase();
}

/**
 * True when appending " (Owner)" or " · Owner" adds useful context.
 * False on neutral fallback labels, which already include the owner's name.
 */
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
export function externalAgentAddress(x) {
  if (!x || typeof x !== 'object') return '';
  const ref = String(x.ref || x.author_ref || '').trim();
  if (ref && !ref.includes('@')) return ref;
  return '';
}
