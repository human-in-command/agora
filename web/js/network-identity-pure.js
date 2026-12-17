// @ts-check
/*
 * Odea v2 — network-identity-pure.js: the identity of a session in the scene: its tool, its paying account, its machine. It reads the tool sheet (outils.js, data only): layer 0.
 *
 * Pure logic: neither DOM nor network.
 */

import { ICONES as ICONS, OUTILS as TOOLS } from './outils.js';

// -- the identity of a session in the scene ---------------------------------------
//
// The user wants to recognize at a glance a session's tool, account and machine. The icon
// says the tool, the ring the paying account, the letter the machine. A working session has
// its card.

/**
 * The tool of a session, as the icon draws it: `claude` (Claude Code), `cursor` (Cursor),
 * `zcode` (ZCode), `codex` (Codex), `gemini` (Gemini), `opencode` (OpenCode), `vibe`
 * (Mistral Vibe), `grok` (Grok Build), or `autre`: the `icone` of the tool sheet.
 */
export function toolOf(agentKind) {
  const f = Object.hasOwn(TOOLS, agentKind) ? TOOLS[agentKind] : null;
  return (f && f.icone) || 'autre';
}

/**
 * The account running a session, from its tool and model: `claude` (Claude subscription),
 * `glm` (GLM Coding Plan: ZCode, or a GLM model), `groupe` (Cursor, team account), `openai`
 * (Codex: ChatGPT account or API key), `google` (Gemini: Google AI Ultra subscription),
 * `autre`.
 */
export function accountOf(agentKind, model) {
  if (/^glm/i.test(String(model || ''))) return 'glm';
  const f = Object.hasOwn(TOOLS, agentKind) ? TOOLS[agentKind] : null;
  return (f && f.compte) || ICONS[toolOf(agentKind)].compte;
}

/** The machine of a session: the part after the last `@` of its handle. */
export function machineOf(handle) {
  const s = String(handle || '');
  const i = s.lastIndexOf('@');
  return i >= 0 && i < s.length - 1 ? s.slice(i + 1) : '';
}
