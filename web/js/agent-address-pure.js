/*
 * Agora v2 — agent-address-pure.js:
 * Single pure source of truth for composing an agent's coherent address:
 * `machine · tool · subscription · model` together with its session identifier.
 *
 * Pure module (no DOM, no network, no browser globals); tested by
 * `tests/front/agent-address.test.mjs`.
 */

import { OUTILS, providerName, toolDisplayName } from './outils.js';
import { briefLabel } from './model-pure.js';
import { externalAgentAddress, externalAgentDisplayName, isExternalAgent } from './agent-name-pure.js';

const HUMAN_OR_GUEST = new Set(['human', 'humain', 'guest', 'invite']);
// Multi-account tools host several independent providers (e.g. OpenCode Zen,
// OpenRouter, local gateways) and must never fall back to a guessed provider.
const MULTI_ACCOUNT_TOOLS = new Set(['opencode']);

function cleanStr(v) {
  return typeof v === 'string' ? v.trim() : '';
}

function machineFromHandle(handle) {
  const s = cleanStr(handle);
  const idx = s.lastIndexOf('@');
  if (idx < 0 || idx >= s.length - 1) return '';
  const host = s.slice(idx + 1).trim();
  if (!host || host === 'agora' || host === 'gateway') return '';
  return host;
}

function bareModelId(modelId) {
  const s = cleanStr(modelId);
  const idx = s.lastIndexOf('/');
  return idx >= 0 ? s.slice(idx + 1) : s;
}

function modelMatchesList(models, requested) {
  const req = cleanStr(requested);
  if (!req || !Array.isArray(models) || !models.length) return false;
  const reqLower = req.toLowerCase();
  const hasSlash = req.includes('/');
  for (const item of models) {
    const id = cleanStr(typeof item === 'string' ? item : item && item.id);
    if (!id) continue;
    if (id.toLowerCase() === reqLower) return true;
    // Never cross providers: bare-suffix matching applies only when the
    // requested model omits a provider prefix.
    if (!hasSlash && bareModelId(id).toLowerCase() === reqLower) return true;
  }
  return false;
}

function resolveSubscriptionLabel(s, toolKey, rawModel) {
  const explicit = cleanStr(s.account_label || s.tool_account_label);
  if (explicit) return explicit;
  const prov = cleanStr(s.provider);
  if (prov) return providerName(prov);
  if (!toolKey || MULTI_ACCOUNT_TOOLS.has(toolKey)) return '';
  if (/^glm/i.test(rawModel)) return providerName('zai');
  const meta = Object.hasOwn(OUTILS, toolKey) ? OUTILS[toolKey] : null;
  if (meta && meta.fournisseur) return providerName(meta.fournisseur);
  return '';
}

/**
 * Extracts the structured components of an agent's address from any session,
 * participant, message author, usage row, pulse entry, or launch target shape.
 */
export function agentAddressParts(s) {
  if (!s || typeof s !== 'object') {
    return {
      external: false,
      human: false,
      machine: '',
      toolKey: '',
      tool: '',
      subscription: '',
      model: '',
      modelShort: '',
      sessionCode: '',
      sessionId: '',
      sessionRef: '',
    };
  }
  const external = isExternalAgent(s);
  const toolKey = cleanStr(s.tool || s.agent_type || s.adapter).toLowerCase();
  const human = HUMAN_OR_GUEST.has(toolKey);
  const machine = external ? '' : (cleanStr(s.machine) || machineFromHandle(s.handle || s.agent_handle));
  const tool = human ? '' : toolDisplayName(s.tool || s.agent_type || s.adapter);
  const rawModel = external || human ? '' : cleanStr(s.model || (s.metrics && s.metrics.model));
  const modelShort = rawModel ? briefLabel(rawModel) : '';
  const subscription = external || human ? '' : resolveSubscriptionLabel(s, toolKey, rawModel);
  const sessionCode = external ? '' : cleanStr(s.session_code || s.code);
  const rawId = s.session_id ?? s.id;
  const sessionId = (!external && rawId != null && rawId !== '') ? String(rawId) : '';
  const sessionRef = sessionCode ? `#${sessionCode}` : (sessionId ? `#${sessionId}` : '');
  return {
    external,
    human,
    machine,
    toolKey,
    tool,
    subscription,
    model: rawModel,
    modelShort,
    sessionCode,
    sessionId,
    sessionRef,
  };
}

/**
 * Composes an agent's coherent address:
 *   `machine · tool · subscription · model · #session`
 *
 * Options allow omitting parts already rendered adjacent in a compact layout
 * (for example `includeModel: false` when a model pill sits in the next column)
 * while preserving the single canonical ordering everywhere in the interface.
 */
export function formatAgentAddress(s, opts = {}) {
  if (!s || typeof s !== 'object') return '';
  if (isExternalAgent(s)) {
    return externalAgentAddress(s) || externalAgentDisplayName(s) || '';
  }
  const p = agentAddressParts(s);
  if (p.human) {
    return cleanStr(s.handle || s.display_name || s.name);
  }
  const {
    includeMachine = true,
    includeTool = true,
    includeSubscription = true,
    includeModel = true,
    includeId = true,
    shortModel = true,
  } = opts;
  const parts = [];
  if (includeMachine && p.machine) parts.push(p.machine);
  if (includeTool && p.tool) parts.push(p.tool);
  if (includeSubscription && p.subscription) {
    const dupTool = includeTool && p.tool && p.subscription.toLowerCase() === p.tool.toLowerCase();
    if (!dupTool) parts.push(p.subscription);
  }
  if (includeModel && p.model) {
    parts.push(shortModel ? (p.modelShort || p.model) : p.model);
  }
  if (includeId && p.sessionRef) parts.push(p.sessionRef);
  return parts.join(' · ');
}

/**
 * Resolves the subscription label that will serve `modelId` on a launch or
 * handoff `offer`. Strictly uses `offer.accounts[].models` when present and
 * never falls back to the tool's default account when an explicit model does
 * not match any linked account.
 */
export function offerModelSubscription(offer, modelId = '') {
  if (!offer || typeof offer !== 'object') return '';
  const req = cleanStr(modelId);
  const accounts = Array.isArray(offer.accounts) ? offer.accounts : [];
  if (accounts.length > 0) {
    if (req && req.toLowerCase() !== 'auto' && req.toLowerCase() !== 'default' && req !== '__outil__') {
      const matched = accounts.find((a) => modelMatchesList(a && a.models, req));
      if (!matched) return '';
      return cleanStr(matched.label) || providerName(cleanStr(matched.provider));
    }
    const def = accounts.find((a) => a && a.is_default) || (accounts.length === 1 ? accounts[0] : null);
    if (def) return cleanStr(def.label) || providerName(cleanStr(def.provider));
    return '';
  }
  const explicit = cleanStr(offer.account_label);
  if (explicit) return explicit;
  const prov = cleanStr(offer.provider);
  if (prov) return providerName(prov);
  return resolveSubscriptionLabel({}, cleanStr(offer.tool).toLowerCase(), req);
}

/**
 * Composes the target quadruplet (`machine · tool · subscription · model`) for
 * a launch or handoff offer using `formatAgentAddress`.
 */
export function formatLaunchAddress(offer, modelId = '', opts = {}) {
  if (!offer || typeof offer !== 'object') return '';
  const normalizedModel = (modelId === '__outil__' || modelId === 'auto' || modelId === 'default') ? '' : cleanStr(modelId);
  const subscription = offerModelSubscription(offer, normalizedModel);
  return formatAgentAddress(
    {
      machine: offer.machine,
      tool: offer.tool,
      account_label: subscription,
      model: normalizedModel,
    },
    { includeId: false, ...opts },
  );
}
