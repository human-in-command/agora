// @ts-check
/*
 * Odea v2 — the user's interface, subscription-models-pure.js:
 * pure logic of "the model of each level" on a card of the Subscriptions screen: the line of
 * each level, the models it can take, and what a choice changes in the owner's level settings
 * (PUT /api/v3/ui/model-selection/levels).
 *
 * The models come from GET /api/v3/ui/model-selection/panel (`models`). No DOM, no network:
 * tested under node --test (tests/front/subscription-models.test.mjs).
 */

import { tp } from './i18n-pure.js';
import { modelName } from './levels-panel-pure.js';
import { COGNITIVE_TIERS } from './model-selection-pure.js';
import { OUTILS, subscriptionToolPair, toolDisplayName } from './outils.js';
import { canonicalAccountName, isLocalAccount } from './account-quota-pure.js';

export { subscriptionToolPair, toolDisplayName };

const keyOf = (m) => `${m.tool}|${m.model}`;
const EM_DASH = '—';

/** Whether a model serves a level: from serves_ranks (#838), else its rank/up_to range. */
const servesLevel = (m, rank) => Array.isArray(m.serves_ranks)
  ? m.serves_ranks.includes(rank)
  : (m.rank === rank || (m.rank > 0 && rank > m.rank && m.up_to_rank >= rank && m.up_to_rank < 50));

/** Whether a model serves anything at all. */
const servesAny = (m) => Array.isArray(m.serves_ranks) ? m.serves_ranks.length > 0 : !!(m.default_rank || m.rank);

/**
 * The stored per-level choice for one (provider, tool, level): an exact provider
 * wins over the wildcard (provider ""). Null when the level has no choice.
 */
export function choiceAt(choices, provider, tool, rank) {
  let wild = null;
  for (const c of choices || []) {
    if (!c || c.rank !== rank) continue;
    if (tool && c.tool !== tool) continue;
    if (c.provider === provider) return c;
    if (!c.provider && !wild) wild = c;
  }
  return wild;
}

/** DOM id of an account card on the Subscriptions screen. */
export const subscriptionCardId = (id) => `sp-account-${id}`;

/** Short display name of a subscription, disambiguated with its label when its provider has several. */
export function subscriptionShortName(account, all) {
  return canonicalAccountName(account, all);
}

/**
 * Merges live details from GET /api/v3/ui/tool-accounts (`detailAccounts`) onto the accounts
 * returned by GET /api/v3/machines (`accounts`). On multi-account installations (such as
 * OpenCode carrying a primary account and a secondary local account), the server attaches the
 * installation only under its primary account while `inst.accounts[]` names every bound
 * `tool_account_id`: each installation is indexed under both its owning account AND every
 * `ia.tool_account_id` in `inst.accounts`, deduplicated by `inst.id`.
 */
export function mergeAccountDetails(accounts, detailAccounts) {
  const base = Array.isArray(accounts) ? accounts : [];
  const details = Array.isArray(detailAccounts) ? detailAccounts : [];
  if (!details.length) return base;

  const byId = new Map();
  const instsByAccId = new Map();
  const addInst = (accId, inst) => {
    if (accId == null || !inst) return;
    let bucket = instsByAccId.get(accId);
    if (!bucket) {
      bucket = { seen: new Set(), list: [] };
      instsByAccId.set(accId, bucket);
    }
    const dedupKey = inst.id != null ? `id:${inst.id}` : inst;
    if (bucket.seen.has(dedupKey)) return;
    bucket.seen.add(dedupKey);
    bucket.list.push(inst);
  };

  for (const d of details) {
    if (!d) continue;
    if (d.id != null) byId.set(d.id, d);
    for (const inst of d.installations || []) {
      if (!inst) continue;
      if (d.id != null) addInst(d.id, inst);
      if (inst.tool_account_id != null) addInst(inst.tool_account_id, inst);
      for (const ia of inst.accounts || []) {
        if (ia && ia.tool_account_id != null) addInst(ia.tool_account_id, inst);
      }
    }
  }

  return base.map((c) => {
    if (!c) return c;
    const extra = byId.get(c.id);
    const indexed = instsByAccId.get(c.id);
    const installations = indexed && indexed.list.length
      ? indexed.list
      : (extra && extra.installations) || c.installations;
    if (!extra && !installations) return c;
    return {
      ...c,
      installations,
      active_sessions: extra && extra.active_sessions !== undefined ? extra.active_sessions : c.active_sessions,
      idle_sessions: extra && extra.idle_sessions !== undefined ? extra.idle_sessions : c.idle_sessions,
      billing_tier: (extra && extra.billing_tier) || c.billing_tier,
      preferred_tool: extra && extra.preferred_tool !== undefined ? extra.preferred_tool : c.preferred_tool,
      auto_pick: extra && extra.auto_pick !== undefined ? extra.auto_pick : c.auto_pick,
    };
  });
}

/**
 * Options for the "Tool used" selector on a subscription card: Automatic first, then tools
 * observed on the account's machines/installations, then all remaining connectable CLI tools.
 */
export function accountToolOptions(account) {
  const seen = new Set();
  const ordered = [];
  const push = (t) => {
    const key = String(t || '').trim();
    if (!key || seen.has(key)) return;
    seen.add(key);
    ordered.push(key);
  };
  if (account) {
    if (account.preferred_tool) push(account.preferred_tool);
    for (const m of account.machines || []) {
      for (const t of m.tools || []) push(t);
    }
    for (const inst of account.installations || []) {
      if (inst && inst.tool) push(inst.tool);
    }
  }
  for (const [key, meta] of Object.entries(OUTILS)) {
    if (meta && meta.fournisseur && key !== 'cursor-ide') push(key);
  }
  return [
    { value: '', label: tp('abonnements.tool_default') },
    ...ordered.map((value) => ({ value, label: toolDisplayName(value) })),
  ];
}

/**
 * Live readiness state (`ready` | `cold` | `busy` | `offline`) and slot occupancy
 * (`X/Y slots`) for a local inference provider account. Returns null for non-local accounts.
 */
export function localAccountStatus(account) {
  if (!isLocalAccount(account)) return null;
  const bindings = [];
  if (Array.isArray(account.local_bindings)) {
    for (const b of account.local_bindings) if (b) bindings.push(b);
  } else {
    for (const inst of account.installations || []) {
      for (const ia of (inst && inst.accounts) || []) {
        if (!ia) continue;
        if (account.id == null || ia.tool_account_id === account.id) bindings.push(ia);
      }
    }
  }
  let slotsMax = 0;
  let slotsUsed = 0;
  let anyReportedAvail = false;
  for (const ia of bindings) {
    const max = ia.max_slots != null ? Number(ia.max_slots) : 0;
    if (!Number.isFinite(max) || max <= 0) continue;
    // The places belong to the local server, not to each tool that reaches it: every
    // binding reports the same ones, so they are read once, never added up.
    slotsMax = Math.max(slotsMax, max);
    if (ia.available_slots != null && Number.isFinite(Number(ia.available_slots))) {
      anyReportedAvail = true;
      const avail = Math.max(0, Math.min(max, Number(ia.available_slots)));
      slotsUsed = Math.max(slotsUsed, max - avail);
    }
  }
  const activeSessions = account.active_sessions != null && Number.isFinite(Number(account.active_sessions))
    ? Math.max(0, Number(account.active_sessions))
    : 0;
  if (slotsMax > 0) {
    slotsUsed = Math.min(slotsMax, anyReportedAvail ? Math.max(slotsUsed, activeSessions) : activeSessions);
  }

  // A saturated local endpoint reports available: false alongside status: 'busy' (or status: 'ready'
  // with 0 available slots); keep it online so it renders as Busy instead of Offline.
  const online = bindings.filter((ia) => {
    const st = String(ia.status || '').toLowerCase();
    if (st === 'offline') return false;
    if (st === 'busy' || ia.available === true) return true;
    return st === 'ready' && ia.available_slots != null
      && Number.isFinite(Number(ia.available_slots)) && Number(ia.available_slots) <= 0;
  });
  let state = 'offline';
  if (online.length > 0) {
    const free = online.filter((ia) => {
      const st = String(ia.status || '').toLowerCase();
      if (st === 'busy') return false;
      if (ia.available_slots != null && Number(ia.available_slots) <= 0) return false;
      if (slotsMax > 0 && slotsUsed >= slotsMax) return false;
      return true;
    });
    if (free.length === 0) state = 'busy';
    else if (free.some((ia) => ia.warm !== false)) state = 'ready';
    else state = 'cold';
  }
  return {
    state,
    label: tp(`abonnements.local_${state}`),
    slotsUsed,
    slotsMax,
    slotsText: slotsMax > 0 ? tp('abonnements.local_slots', { used: slotsUsed, max: slotsMax }) : '',
    slotsAria: slotsMax > 0 ? tp('abonnements.local_slots_aria', { used: slotsUsed, max: slotsMax }) : '',
  };
}

/** Filters models to a `(provider, tool)` pair, falling back to all tools of `provider`. */
function scopedModels(models, provider, tool = '') {
  const allProv = (models || []).filter((m) => m.provider === provider);
  if (!tool) return allProv;
  const byTool = allProv.filter((m) => m.tool === tool);
  return byTool.length ? byTool : allProv;
}

/** The models of a provider (optionally scoped to one tool), each with its key and name. */
function modelsOf(models, provider, tool = '') {
  const mine = scopedModels(models, provider, tool);
  const tools = new Set(mine.map((m) => m.tool));
  const names = mine.map((m) => `${modelName(m.model, m.effort)}${tools.size > 1 ? ` (${m.tool})` : ''}`);
  return mine.map((m, i) => ({ ...m, key: keyOf(m),
    name: names.indexOf(names[i]) === names.lastIndexOf(names[i]) ? names[i] : m.model }));
}

/**
 * The model a level shows: the one the owner's stored choice names for it, else
 * the one arbitration gives now (`current`), else the first serving it.
 */
function shownAt(at, choices, provider, tool, rank) {
  const ch = choiceAt(choices, provider, tool, rank);
  if (ch && ch.model_id) {
    const chosen = at.find((m) => m.model === ch.model_id);
    if (chosen) return chosen;
  }
  return at.find((m) => m.current) || at[0];
}

/**
 * The levels of a subscription: `rows`, one `{rank, label, current, name, own}` per level it
 * serves (`own`: a stored choice addresses this level — the single criterion); `missing`,
 * the levels it does not serve (`{rank, label, own}`); `options`, the models to choose from
 * (`{key, name}`), those serving a level first; `others`, how many run only when named.
 */
export function levelRows(models, provider, tool = '', choices = []) {
  const mine = modelsOf(models, provider, tool);
  const rows = [];
  const missing = [];
  for (const { rank, label } of COGNITIVE_TIERS) {
    const at = mine.filter((m) => servesLevel(m, rank));
    const shown = shownAt(at, choices, provider, tool, rank);
    const own = !!choiceAt(choices, provider, tool, rank);
    if (shown) rows.push({ rank, label, current: shown.key, name: shown.name, own });
    else missing.push({ rank, label, own });
  }
  const option = ({ key, name }) => ({ key, name });
  return {
    rows,
    missing,
    options: mine.filter(servesAny).map(option),
    more: mine.filter((m) => !servesAny(m)).map(option),
    others: mine.filter((m) => !servesAny(m)).length,
  };
}

/**
 * The PUT items so that the model `key` alone serves the level `rank` of a subscription;
 * '' for no model. One item per (tool, provider, level): the chosen model stays available
 * at its other levels — only this level is set.
 */
export function chooseModel(models, provider, rank, key, tool = '') {
  const mine = scopedModels(models, provider, tool);
  const chosen = key ? mine.find((m) => keyOf(m) === key) : null;
  const modelID = chosen ? chosen.model : '';
  const tools = [...new Set(mine.map((m) => m.tool).filter(Boolean))];
  if (!tools.length) tools.push(tool || '');
  return tools.map((t) => ({ tool: t, provider: provider || '', rank, model_id: modelID }));
}

/** The PUT items restoring Odea's default for one level of a subscription (model_id null). */
export function restoreLevel(models, provider, rank, tool = '') {
  const mine = scopedModels(models, provider, tool);
  const tools = [...new Set(mine.map((m) => m.tool).filter(Boolean))];
  if (!tools.length) tools.push(tool || '');
  return tools.map((t) => ({ tool: t, provider: provider || '', rank, model_id: null }));
}

/**
 * Level × subscription summary matrix shown at the top of the Subscriptions screen.
 * Rows follow `COGNITIVE_TIERS` (basic, standard, advanced, expert, max); columns are all
 * configured accounts in display order, including suspended and manual-only ones (flagged
 * on each column so the view can render a status badge and muted styling without changing
 * automatic arbitration). Each cell holds the model + effective effort provided at that
 * level, or an em dash (`—`) when none is assigned.
 */
export function levelMatrix(accounts, models, choices = []) {
  const all = Array.isArray(accounts) ? accounts.filter(Boolean) : [];
  if (!all.length) return { columns: [], rows: [] };
  const columns = all.map((c) => {
    const label = subscriptionShortName(c, all);
    const tool = c.preferred_tool || '';
    const suspended = c.suspended === true;
    const manualOnly = c.manual_only === true;
    return {
      id: c.id,
      provider: c.provider,
      tool,
      label,
      displayLabel: subscriptionToolPair(label, tool),
      cardId: subscriptionCardId(c.id),
      suspended,
      manualOnly,
      inactive: suspended || manualOnly,
    };
  });
  const byScope = new Map();
  for (const col of columns) {
    const k = `${col.provider}|${col.tool}`;
    if (!byScope.has(k)) byScope.set(k, modelsOf(models, col.provider, col.tool));
  }
  const rows = COGNITIVE_TIERS.map(({ rank, key, label }) => ({
    rank,
    key,
    label,
    cells: columns.map((col) => {
      const mine = byScope.get(`${col.provider}|${col.tool}`) || [];
      const at = mine.filter((m) => servesLevel(m, rank));
      const ch = choiceAt(choices, col.provider, col.tool, rank);
      const chosen = ch && ch.model_id ? at.find((m) => m.model === ch.model_id) : null;
      const shown = chosen || at.find((m) => m.rank === rank && m.current) || at.find((m) => m.rank === rank) || at[0];
      const own = !!ch;
      if (!shown) {
        return {
          accountId: col.id,
          cardId: col.cardId,
          provider: col.provider,
          empty: true,
          text: EM_DASH,
          model: '',
          effort: '',
          own,
          viaUpTo: false,
        };
      }
      return {
        accountId: col.id,
        cardId: col.cardId,
        provider: col.provider,
        empty: false,
        text: shown.name,
        model: shown.model,
        effort: shown.effort || '',
        own,
        viaUpTo: !!shown.default_rank && shown.default_rank !== rank && rank > shown.default_rank,
      };
    }),
  }));
  return { columns, rows };
}
