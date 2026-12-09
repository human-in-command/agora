/*
 * Agora v2 — the user's interface, usage-pure.js: the pure part of the Consumption
 * screen (a separate menu, no longer a toggle of the Sessions view). ES module without DOM
 * access, tested by tests/front/consommation-149.test.mjs.
 */

// -- consumption
// -----------------------------------------------------------------------------
//
// The route `GET /api/v3/ui/usage?window=24h|7d` returns the table (open ones first,
// tokens decreasing) and the groupings; what follows is the pure part of the view: filters,
// pie slices (the geometry, not the drawing) and formats. Pie charts are the user's choice;

import { tp } from './i18n-pure.js';
import { formatUsage, formatShare, formatUsd } from './formats-pure.js';
import { API_PRICES } from './api-prices.js';

/** The windows served (the banner toggle). */
export const USAGE_WINDOWS = [['24h', '24 h'], ['7d', '7 jours']];

/**
 * The known models and their palette slot (unknown ones take the next free one, never the
 * same one twice).
 */
export const MODEL_SLOTS = { 'claude-opus': 1, 'claude-sonnet': 0, 'glm': 2, 'claude-haiku': 11,
  'claude-opus-4': 9, 'gpt': 4, 'gemini': 5, 'qwen': 10 };

/** The palette slot of a served model (`claude-opus-5-5` → Opus's slot). */
export function modelSlot(model) {
  const id = String(model || '').toLowerCase();
  for (const [key, c] of Object.entries(MODEL_SLOTS)) if (id.startsWith(key)) return c;
  return 8;
}

/**
 * The identifier of a model without its effort level: the connector sometimes returns
 * `claude-sonnet-5-5-medium` for the same session as `claude-sonnet-5-5`. Effort does not
 * make another model ("Sonnet 5.5" and "Sonnet 5.5 Medium" read as two models, and the ring
 * painted them in the same color). The other suffixes ("fast") stay: those are models.
 */
export function baseModel(model) {
  return String(model || '').replace(/-(low|medium|high|xhigh|max)$/i, '');
}

/**
 * The effort told by the suffix of a model identifier (`{level, source}` like the session
 * views), or null: "claude-sonnet-5-5-medium" → medium. The pill keeps it as the suffix "·
 * medium" instead of a fake model.
 */
export function modelEffort(model) {
  const m = /-(low|medium|high|xhigh|max)$/i.exec(String(model || ''));
  return m ? { level: m[1].toLowerCase(), source: 'metric' } : null;
}

/**
 * The server's models grouped by base model: tokens and sessions added up, the biggest
 * first.
 */
export function regroupModels(models) {
  const byName = new Map();
  for (const m of models || []) {
    const name = baseModel(m.name);
    const g = byName.get(name) || { name, tokens: 0, sessions: 0 };
    g.tokens += m.tokens || 0;
    g.sessions += m.sessions || 0;
    byName.set(name, g);
  }
  return [...byName.values()].sort((a, b) => b.tokens - a.tokens);
}

/**
 * The table rows after filters. The server's order is the contract (open ones first, tokens
 * decreasing), it is not sorted again here. `f`: `{depot, modele}` (the exact name, null =
 * all) and `ouvertes` (true: open ones only, as the user looks at those first).
 */
export function filterUsage(sessions, f) {
  const dep = f && f.depot || null, mod = f && f.modele || null;
  const openOnes = !f || f.ouvertes !== false;
  return (sessions || []).filter((s) => (!dep || s.repository === dep)
    && (!mod || baseModel(s.model) === mod)
    && (!openOnes || s.open));
}

/**
 * The slices of a pie: the first `n` groups, the rest as "others". Each slice carries its
 * palette slot (the repository's one returned by the route, or attribution by rank). Returns
 * `[]` without a total.
 */
export function pieShares(groups, n = 6) {
  const g = (groups || []).filter((x) => (x.tokens || 0) > 0);
  const total = g.reduce((a, x) => a + (x.tokens || 0), 0);
  if (!total) return [];
  const shares = [];
  const takenOnes = new Set();
  const free = (wantedOne) => {            // never two slices of the same color in a ring
    for (let k = 0; k < 14; k++) { const c = (wantedOne + k) % 14; if (!takenOnes.has(c)) { takenOnes.add(c); return c; } }
    return wantedOne % 14;
  };
  for (let i = 0; i < g.length && i < n; i++) {
    const x = g[i];
    shares.push({ nom: x.subject || x.name, valeur: x.tokens, n: x.sessions,
      part: (x.tokens || 0) / total, couleur: free(x.color != null ? x.color : (i + 3) % 14) });
  }
  const remainder = g.slice(n).reduce((a, x) => a + (x.tokens || 0), 0);
  if (remainder > 0) shares.push({ nom: tp('usage.others'), valeur: remainder, n: null,
    part: remainder / total, couleur: null });   // null: the neutral grey of "others", never a slice
                                             // color
  return shares;
}

/**
 * The geometry of a donut pie (the drawing lives in the view): each slice becomes a circle
 * arc `path`, `d` follows, the slice opens at noon and turns clockwise. Also returns `total`
 * for the center.
 */
export function pieArcs(shares) {
  const R = 15.9155;                    // circumference 2πR = 100: slices in %
  let opening = 0;                     // noon, top of the circle, in viewBox 0 0 42 42
                                         // coordinates
  return (shares || []).map((p) => {
    const part = Math.min(Math.max(p.part, 0), 1);
    const end = opening + part * 100;
    let d;
    if (part >= 0.999) {
      // The full turn: an arc that comes back to its starting point is not drawn, so two
      // half circles in the same path.
      const de = xy(opening, R), mi = xy(opening + 50, R);
      d = `M ${de.join(' ')} A ${R} ${R} 0 0 1 ${mi.join(' ')} A ${R} ${R} 0 0 1 ${de.join(' ')}`;
    } else {
      const large = part > 0.5 ? 1 : 0;
      d = `M ${xy(opening, R).join(' ')} A ${R} ${R} 0 ${large} 1 ${xy(end, R).join(' ')}`;
    }
    opening = end;
    return { d, part };
  });
}

function xy(pct, r) {
  // `pct`: the position on the turn, in % (0 to 100), not in degrees: the first draft
  // treated % as degrees, and each ring only drew 28% of its turn.
  const a = (pct * 3.6 - 90) * Math.PI / 180; // noon at the top, clockwise
  const circle = (v) => Math.round(v * 1000) / 1000;   // 21.000000000000004 has no business in a path
  return [circle(21 + r * Math.cos(a)), circle(21 + r * Math.sin(a))];
}

/** A slice, spelled out: "47 %", "< 1 %" (FR) / "47%", "< 1%" (EN). */
export function fmtPart(part) {
  return formatShare(part);
}

/**
 * Consumption tokens, short: "2,48 Md" (FR) / "2.48 B" (EN), "244 M", "352 k", "12".
 */
export function fmtUsage(n) {
  return formatUsage(n);
}

/**
 * The method note, said once and for all under the figures: what the tokens count, and what
 * cannot be measured (the truthfulness of the display matters to the user).
 */
export const USAGE_NOTE = 'Jetons consommés pendant la fenêtre, mesure à la minute. Le cache relu est le contexte '
  + 'que chaque appel relit ; hors cache = entrée + sortie + cache écrit. Le prix API est ce que coûteraient '
  + 'ces jetons au tarif public, pas une facture. Les sessions hors connecteurs ne comptent pas.';

// -- cache reads apart, API price equivalent
// -------------------------------------------------
//
// The server serves, per session and in total, the four counters (input, output,
// cache_read, cache_write); the price table is static (api-prices.js). The price is computed here,
// session by session: a model without a rate stays "unpriced" (null), never 0.

/**
 * The rate of a model (`[input, output, cache write, cache read]` in $ per million), or
 * null: an effort suffix does not change the model.
 */
export function priceOf(model, prices = API_PRICES) {
  const id = baseModel(String(model || '').toLowerCase());
  return Object.prototype.hasOwnProperty.call(prices, id) ? prices[id] : null;
}

/**
 * Cache reads and the rest: `{brut, cacheLu, horsCache, ecart}` (gap = cache reads − outside
 * cache). Applies to a session as well as to totals.
 */
export function cachedShares(x) {
  const cacheRead = (x && x.cache_read) || 0;
  const uncached = ((x && x.input) || 0) + ((x && x.output) || 0) + ((x && x.cache_write) || 0);
  return { brut: cacheRead + uncached, cacheLu: cacheRead, horsCache: uncached, ecart: cacheRead - uncached };
}

/**
 * The API price equivalent of a session, in $; null if its model has no rate.
 */
export function apiPrice(s, prices = API_PRICES) {
  const t = priceOf(s && s.model, prices);
  if (!t) return null;
  return (((s.input || 0) * t[0]) + ((s.output || 0) * t[1])
    + ((s.cache_write || 0) * t[2]) + ((s.cache_read || 0) * t[3])) / 1e6;
}

/**
 * The price summary of a set of sessions: `usd` (the sessions with a rate), `jetonsPrices`
 * (their tokens), `moyenParM` ($ per million priced tokens, null when nothing is priced) and
 * `sansPrix`: the tokens and the (base) models without a rate. A session with zero tokens
 * does not count there.
 */
export function priceSummary(sessions, prices = API_PRICES) {
  let usd = 0, pricedTokens = 0, tokensWithout = 0;
  const modelsWithout = new Map();
  for (const s of sessions || []) {
    const tokens = cachedShares(s).brut;
    const p = apiPrice(s, prices);
    if (p != null) { usd += p; pricedTokens += tokens; continue; }
    if (!tokens) continue;
    tokensWithout += tokens;
    const name = baseModel(s.model) || '?';
    modelsWithout.set(name, (modelsWithout.get(name) || 0) + tokens);
  }
  return { usd, jetonsPrices: pricedTokens, moyenParM: pricedTokens ? usd / pricedTokens * 1e6 : null,
    sansPrix: { jetons: tokensWithout,
      modeles: [...modelsWithout.entries()].sort((a, b) => b[1] - a[1]).map(([name]) => name) } };
}

/** The price summary per repository (the name served by the route): `Map repository →
   summary`. */
export function priceByRepo(sessions, prices = API_PRICES) {
  const par = new Map();
  for (const s of sessions || []) {
    const d = s.repository || '?';
    if (!par.has(d)) par.set(d, []);
    par.get(d).push(s);
  }
  return new Map([...par.entries()].map(([d, l]) => [d, priceSummary(l, prices)]));
}

/** Dollars, short: "6 012 $" / "$6,012", null → "sans prix" / "unpriced". */
export function fmtUsd(v) {
  return formatUsd(v);
}

/**
 * Drops repository/model chip selections that no longer appear in the context-scoped usage
 * view (e.g. after switching between Work and Personal filters).
 */
export function pruneUsageFilters(filters, u, models) {
  const f = filters || { depot: null, modele: null, ouvertes: true };
  const hasRepo = !f.depot || ((u && u.repositories) || []).some((r) => r && r.name === f.depot);
  const hasModel = !f.modele || (models || []).some((m) => m && m.name === f.modele);
  if (hasRepo && hasModel) return f;
  return { ...f, depot: hasRepo ? f.depot : null, modele: hasModel ? f.modele : null };
}
