/*
 * Odea v2 — provider-badge-pure.js:
 * the badge that says, on the icon of a session of the Network view, the subscription or
 * the machine behind it. One decision from what the server already sends (the session's
 * `provider` and `model`, the tool): the scene holds no list of its own.
 *
 * The tool that says its provider (Claude, Codex, Gemini, Grok, Cursor) has no badge.
 * OpenCode always has one: several providers run under it. Mistral Vibe has one only when
 * its model is not a Mistral one (a GLM model says GLM: "G"; DeepSeek says "D"; any other
 * model its first letter, neutral). The machine itself says "L" — only when the server
 * says local: a session without an attached account is not the machine, it says "?".
 * An unknown provider keeps a neutral badge with its first letter: never nothing.
 *
 * The color is a scene token of the palette: a repository slot (`depot-<n>`, >= 4.5:1 on
 * every ground in both themes, re-tinted by every palette) or the neutral account color.
 * No two providers share a letter and a color.
 *
 * Pure: zero DOM, unit-tested (tests/front/provider-badge-933.test.mjs).
 */

// @ts-check

import { providerName } from './outils.js';

/** @typedef {{letter: string, tint: string}} Badge */

// the providers that run on the machine itself: the server says local
const LOCAL_PROVIDERS = new Set(['local', 'local-llm', 'ollama', 'lmstudio', 'lm-studio', 'vllm', 'llamacpp']);
// the providers told apart by their own letter and color: [letter, scene token]
const PROVIDER_BADGES = {
  openrouter: ['O', 'depot-4'],
  kilo: ['K', 'depot-9'],
  requesty: ['R', 'depot-3'],
  opencode: ['Z', 'depot-2'],
  zai: ['G', 'depot-0'],
  anthropic: ['C', 'depot-1'],
  google: ['G', 'depot-12'],
  cursor: ['C', 'depot-11'],
  deepseek: ['D', 'depot-5'],
};
const LOCAL_BADGE = ['L', 'depot-6'];
const NEUTRAL = 'compte-autre';
// the model families the server names, with or without a provider prefix (`zai-glm-5-3`,
// `deepseek-v4-1-flash-1017`): a family starts a segment, it never hides inside a word.
const family = (word) => new RegExp(`(?:^|[-_/.])${word}`, 'i');
const MISTRAL_FAMILY = family('mistral|devstral|codestral|ministral|magistral');
const GLM_FAMILY = family('glm');
const DEEPSEEK_FAMILY = family('deepseek');

/**
 * The badge of a session: nothing when the tool says its provider, else `{ letter, tint }`
 * — the letter drawn in the badge, and the key of the scene token that colors it.
 * @param {string|null|undefined} provider
 * @param {string|null|undefined} model
 * @param {string} tool
 * @returns {Badge|null}
 */
export function badgeOf(provider, model, tool) {
  if (tool !== 'opencode' && tool !== 'vibe') return null;
  const m = String(model || '').trim();
  if (tool === 'vibe') {
    // the model tells: a Mistral one is home, GLM says GLM, DeepSeek says D, any other
    // model its first letter (the account, whatever it is, serves it).
    if (MISTRAL_FAMILY.test(m)) return null;
    if (GLM_FAMILY.test(m)) return { letter: 'G', tint: 'depot-0' };
    if (DEEPSEEK_FAMILY.test(m)) return { letter: 'D', tint: 'depot-5' };
    if (m) return { letter: (m.split('/').pop()[0] || '?').toUpperCase(), tint: NEUTRAL };
  }
  const p = String(provider || '').trim().toLowerCase();
  if (tool === 'vibe' && p === 'mistral') return null;   // the account says what the tool says
  if (!p) return { letter: '?', tint: NEUTRAL };   // no account known: not the machine
  const known = LOCAL_PROVIDERS.has(p) ? LOCAL_BADGE : PROVIDER_BADGES[p];
  if (known) return { letter: known[0], tint: known[1] };
  const name = providerName(p) || p;
  return { letter: (name[0] || '?').toUpperCase(), tint: NEUTRAL };
}

/**
 * The color of a badge in the scene palette: its token key (`depot-<n>` picks the slot,
 * anything else the neutral account color).
 * @param {{depots: string[], comptes: {autre: string}}} P
 * @param {string} tint
 * @returns {string}
 */
export function badgeTint(P, tint) {
  return tint.startsWith('depot-') ? P.depots[Number(tint.slice(6))] : P.comptes.autre;
}
