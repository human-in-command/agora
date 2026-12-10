/*
 * Agora v2 — the user's interface, subscription-models-pure.js:
 * pure logic of "the model of each level" on a card of the Subscriptions screen: the line of
 * each level, the models it can take, and what a choice changes in the owner's level settings
 * (PUT /api/v3/ui/model-selection/levels).
 *
 * The models come from GET /api/v3/ui/model-selection/panel (`models`). No DOM, no network:
 * tested under node --test (tests/front/subscription-models.test.mjs).
 */

import { modelName } from './levels-panel-pure.js';
import { COGNITIVE_TIERS } from './model-selection-pure.js';

const keyOf = (m) => `${m.tool}|${m.model}`;
const override = (m, rank) => ({ tool: m.tool, model_id: m.model, rank });

/** The models of a provider, each with its key and its name, told apart from the others. */
function modelsOf(models, provider) {
  const mine = (models || []).filter((m) => m.provider === provider);
  const tools = new Set(mine.map((m) => m.tool));
  const names = mine.map((m) => `${modelName(m.model, m.effort)}${tools.size > 1 ? ` (${m.tool})` : ''}`);
  return mine.map((m, i) => ({ ...m, key: keyOf(m),
    name: names.indexOf(names[i]) === names.lastIndexOf(names[i]) ? names[i] : m.model }));
}

/**
 * The levels of a subscription: `rows`, one `{rank, label, current, name, own}` per level it
 * serves (`own`: the owner changed this level); `missing`, the levels it does not serve
 * (`{rank, label, own}`); `options`, the models to choose from (`{key, name}`), those a level
 * takes first; `others`, how many run only when named.
 */
export function levelRows(models, provider) {
  const mine = modelsOf(models, provider);
  const rows = [];
  const missing = [];
  for (const { rank, label } of COGNITIVE_TIERS) {
    const at = mine.filter((m) => m.rank === rank);
    const shown = at.find((m) => m.current) || at[0];
    const own = mine.some((m) => m.rank !== m.default_rank && (m.rank === rank || m.default_rank === rank));
    if (shown) rows.push({ rank, label, current: shown.key, name: shown.name, own });
    else missing.push({ rank, label, own });
  }
  const option = ({ key, name }) => ({ key, name });
  return {
    rows,
    missing,
    options: mine.filter((m) => m.default_rank || m.rank).map(option),
    more: mine.filter((m) => !m.default_rank && !m.rank).map(option),
    others: mine.filter((m) => !m.rank).length,
  };
}

/**
 * What to send so that the model `key` alone serves the level `rank` of a subscription; ''
 * for no model. A model serves one level: it leaves the one it served.
 */
export function chooseModel(models, provider, rank, key) {
  const out = [];
  for (const m of (models || []).filter((x) => x.provider === provider)) {
    if (keyOf(m) === key) out.push(override(m, m.default_rank === rank ? null : rank));
    else if (m.rank === rank) out.push(override(m, m.default_rank === rank || !m.default_rank ? 0 : null));
  }
  return out;
}

/** What to send to give a level of a subscription back the models Agora ships for it. */
export function restoreLevel(models, provider, rank) {
  return (models || [])
    .filter((m) => m.provider === provider && m.rank !== m.default_rank && (m.rank === rank || m.default_rank === rank))
    .map((m) => override(m, null));
}
