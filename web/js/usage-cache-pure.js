/*
 * Odea v2 — usage-cache-pure.js:
 * the pure logic of the cache efficiency panel of the Consumption screen (#823):
 * the cold-reload signal of a session, the status-tag enrichment for the filter bar,
 * and the client-side aggregation of the server-computed `cache_efficiency` blocks
 * (domain.UsageCacheEfficiency) per (tool, provider), with recomputed percentages.
 *
 * Pure logic (neither DOM nor network): unit tests in
 * tests/front/usage-cache-efficiency.test.mjs.
 */

// @ts-check

/**
 * The server-computed cache efficiency of one session over the window.
 * @typedef {import('../../tests/front/types/api.js').SessionCacheEfficiency} SessionCacheEfficiency
 */

/**
 * One per-(tool, provider) cache efficiency aggregation, as the server sends it.
 * @typedef {import('../../tests/front/types/api.js').ToolCacheEfficiency} ToolCacheEfficiency
 */

/**
 * One session row of GET /api/v3/ui/usage.
 * @typedef {import('../../tests/front/types/api.js').UIUsageSessionRow} UIUsageSessionRow
 */

/**
 * The aggregated cache efficiency of a set of sessions.
 * @typedef {object} CacheEfficiencySummary
 * @property {ToolCacheEfficiency & {hasData: boolean}} total
 * @property {Array.<ToolCacheEfficiency & {tone: string}>} byTool
 */

const pct = (part, whole) => (whole > 0 ? Math.round((part / whole) * 1000) / 10 : null);

const sumBucket = (dst, src) => {
  if (!src) return;
  dst.events += src.events;
  dst.uncached_tokens += src.uncached_tokens;
  dst.cache_read_tokens += src.cache_read_tokens;
};

const finishBucket = (b) => {
  b.hit_rate_pct = pct(b.cache_read_tokens, b.uncached_tokens + b.cache_read_tokens);
};

/** The cold-reload waste of a session, or null when its cache never went cold. */
/** @param {UIUsageSessionRow|null|undefined} row @returns {{tokens: number, events: number, sharePct: number|null, hitRatePct: number|null}|null} */
export function sessionColdReloadSignal(row) {
  const e = row && row.cache_efficiency;
  if (!e || !(e.cold_reload_events > 0) || !(e.cold_reload_tokens > 0)) return null;
  return {
    tokens: e.cold_reload_tokens,
    events: e.cold_reload_events,
    sharePct: e.cold_reload_share_pct,
    hitRatePct: e.hit_rate_pct,
  };
}

/**
 * The status tags of a session, enriched with `cold_reload` (and `anomaly` when not
 * already present) as soon as its cache went cold after a pause.
 * @param {UIUsageSessionRow|null|undefined} row
 * @param {string[]} baseTags
 * @returns {string[]}
 */
export function sessionStatusTagsWithCache(row, baseTags) {
  const tags = [...(baseTags || [])];
  if (!sessionColdReloadSignal(row)) return tags;
  if (!tags.includes('cold_reload')) tags.push('cold_reload');
  if (!tags.includes('anomaly')) tags.push('anomaly');
  return tags;
}

/**
 * Aggregates the `cache_efficiency` blocks of the given session rows per (tool, provider),
 * recomputing every percentage on the summed counters. Falls back to the server-sent
 * per-tool rows only when no filtered session list is available.
 * @param {UIUsageSessionRow[]|null} sessions
 * @param {ToolCacheEfficiency[]} [fallbackServerRows]
 * @returns {CacheEfficiencySummary}
 */
export function summarizeCacheEfficiency(sessions, fallbackServerRows = []) {
  const inputs = sessions != null
    ? sessions.filter((s) => s && s.cache_efficiency)
      .map((s) => ({ tool: s.tool || s.agent_type || '', provider: s.provider || '', eff: s.cache_efficiency,
        sessions: 1, coldSessions: s.cache_efficiency.cold_reload_events > 0 ? 1 : 0 }))
    : (fallbackServerRows || []).map((t) => ({ tool: t.tool, provider: t.provider, eff: t,
        sessions: t.sessions ?? 1,
        coldSessions: t.cold_reload_sessions ?? (t.cold_reload_events > 0 ? 1 : 0) }));
  const total = blankTool('', '');
  const byKey = new Map();
  for (const { tool, provider, eff, sessions, coldSessions } of inputs) {
    if (!eff) continue;
    const t = byKey.get(`${tool}\0${provider}`) || blankTool(tool, provider);
    byKey.set(`${tool}\0${provider}`, t);
    t.sessions += sessions;
    total.sessions += sessions;
    t.cold_reload_sessions += coldSessions;
    total.cold_reload_sessions += coldSessions;
    addEfficiency(t, eff);
    addEfficiency(total, eff);
  }
  for (const t of byKey.values()) finishTool(t);
  finishTool(total);
  total.hasData = inputs.some(({ eff }) => !!eff);
  const byTool = [...byKey.values()]
    .sort((a, b) => b.cold_reload_tokens - a.cold_reload_tokens
      || b.uncached_tokens - a.uncached_tokens
      || a.tool.localeCompare(b.tool) || a.provider.localeCompare(b.provider))
    .map((t) => ({ ...t, tone: toneOf(t.cold_reload_share_pct) }));
  return { total, byTool };
}

/** @param {string} tool @param {string} provider @returns {ToolCacheEfficiency & {hasData: boolean}} */
function blankTool(tool, provider) {
  return {
    tool, provider, sessions: 0, cold_reload_sessions: 0,
    prompt_tokens: 0, uncached_tokens: 0, cache_read_tokens: 0, hit_rate_pct: null,
    active_uncached_tokens: 0, startup_uncached_tokens: 0,
    cold_reload_tokens: 0, cold_reload_events: 0, cold_reload_share_pct: null,
    gap_active: { events: 0, uncached_tokens: 0, cache_read_tokens: 0, hit_rate_pct: null },
    gap_5_30m: { events: 0, uncached_tokens: 0, cache_read_tokens: 0, hit_rate_pct: null },
    gap_30_60m: { events: 0, uncached_tokens: 0, cache_read_tokens: 0, hit_rate_pct: null },
    gap_over_60m: { events: 0, uncached_tokens: 0, cache_read_tokens: 0, hit_rate_pct: null },
    hasData: false,
  };
}

/** @param {ToolCacheEfficiency} t @param {SessionCacheEfficiency} eff */
function addEfficiency(t, eff) {
  t.prompt_tokens += eff.prompt_tokens;
  t.uncached_tokens += eff.uncached_tokens;
  t.cache_read_tokens += eff.cache_read_tokens;
  t.active_uncached_tokens += eff.active_uncached_tokens;
  t.startup_uncached_tokens += eff.startup_uncached_tokens;
  t.cold_reload_tokens += eff.cold_reload_tokens;
  t.cold_reload_events += eff.cold_reload_events;
  sumBucket(t.gap_active, eff.gap_active);
  sumBucket(t.gap_5_30m, eff.gap_5_30m);
  sumBucket(t.gap_30_60m, eff.gap_30_60m);
  sumBucket(t.gap_over_60m, eff.gap_over_60m);
}

/** @param {ToolCacheEfficiency} t */
function finishTool(t) {
  t.hit_rate_pct = pct(t.cache_read_tokens, t.prompt_tokens);
  finishBucket(t.gap_active);
  finishBucket(t.gap_5_30m);
  finishBucket(t.gap_30_60m);
  finishBucket(t.gap_over_60m);
  t.cold_reload_share_pct = pct(t.cold_reload_tokens, t.uncached_tokens);
}

/** @param {number|null} sharePct @returns {string} */
function toneOf(sharePct) {
  if (sharePct != null && sharePct >= 30) return 'bad';
  if (sharePct != null && sharePct >= 10) return 'warn';
  return 'ok';
}
