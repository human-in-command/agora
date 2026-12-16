/*
 * Odea v2 — usage-cache-panel.js:
 * the cache efficiency panel of the Consumption screen (#823): a progressive-disclosure
 * <details> whose one-line summary always shows the global cache hit rate, the active-work
 * vs cold-reload waste split and the cold-reload filter pill; unfolded, a compact
 * per-(tool, provider) table with the pause-gap hit rates. Plus the cold-reload badge of
 * the Signals column.
 *
 * Native ES module, no build tool; leaf module imported by usage.js.
 */

import { tp } from './i18n-pure.js';
import { h } from './core.js';
import { formatDecimal } from './formats-pure.js';
import { fmtUsage } from './usage-pure.js';
import { sessionColdReloadSignal } from './usage-cache-pure.js';

/**
 * One session row of GET /api/v3/ui/usage.
 * @typedef {import('../../tests/front/types/api.js').UIUsageSessionRow} UIUsageSessionRow
 */

/**
 * The aggregated cache efficiency the panel renders.
 * @typedef {import('./usage-cache-pure.js').CacheEfficiencySummary} CacheEfficiencySummary
 */

const pctText = (v) => (v != null ? `${formatDecimal(v, 1)} %` : '—');
const gapPct = (b) => pctText(b && b.hit_rate_pct);

/**
 * The cache efficiency panel: null when nothing was measured. The <summary> stays on one
 * line (title, global hit rate, active work vs cold waste, filter pill); the unfolded
 * body details every (tool, provider) pair and its pause-gap hit rates.
 * @param {{summary: CacheEfficiencySummary|null, hasColdReloadFilter: boolean, onToggleColdReloadFilter: () => void}} opts
 */
export function renderCacheEfficiencyPanel({ summary, hasColdReloadFilter, onToggleColdReloadFilter }) {
  const total = summary && summary.total;
  if (!total || !total.hasData) return null;
  const cold = total.cold_reload_sessions > 0;
  return h('details', { class: 'panel co-cache-eff' },
    h('summary', { class: 'co-cache-eff-head' },
      h('b', { text: tp('usage.cache_eff_title') }),
      h('span', { class: 'co-cache-eff-rate', text: pctText(total.hit_rate_pct) }),
      h('span', { class: 'co-cache-eff-split' },
        `${tp('usage.cache_eff_active', { v: fmtUsage(total.active_uncached_tokens + total.startup_uncached_tokens) })}`
          + ` · ${tp('usage.cache_eff_cold', { v: fmtUsage(total.cold_reload_tokens), p: pctText(total.cold_reload_share_pct) })}`),
      cold ? h('button', {
        class: `btn small co-cache-eff-filter${hasColdReloadFilter ? ' is-on' : ''}`,
        type: 'button',
        text: tp('usage.cache_eff_filter', { n: total.cold_reload_sessions }),
        title: tp('usage.cache_eff_filter_tip'),
        onclick: (e) => { e.stopPropagation(); e.preventDefault(); onToggleColdReloadFilter(); },
      }) : null),
    h('div', { class: 'co-cache-eff-body' },
      h('div', { class: 'co-cache-eff-rows', role: 'table', 'aria-label': tp('usage.cache_eff_title') },
        h('div', { class: 'co-cache-eff-row co-cache-eff-h', role: 'row' }, [
          tp('usage.cache_eff_tool'), tp('usage.cache_eff_sessions'), tp('usage.cache_eff_hit'),
          tp('usage.cache_eff_active_col'), tp('usage.cache_eff_cold_col'), '≤ 5 m', '5–30 m', '30–60 m', '> 60 m',
        ].map((c) => h('span', { role: 'columnheader', text: c }))),
        summary.byTool.map((t) => h('div', { class: 'co-cache-eff-row', role: 'row' }, [
          h('span', { class: 'co-cache-eff-tool', text: `${t.tool}${t.provider ? ` · ${t.provider}` : ''}` }),
          h('span', { text: cold ? `${t.sessions} (${t.cold_reload_sessions})` : String(t.sessions) }),
          h('span', { text: pctText(t.hit_rate_pct) }),
          h('span', { text: fmtUsage(t.active_uncached_tokens + t.startup_uncached_tokens) }),
          h('span', { class: `is-${t.tone}`, text: `${fmtUsage(t.cold_reload_tokens)}${t.cold_reload_share_pct != null ? ` (${formatDecimal(t.cold_reload_share_pct, 1)} %)` : ''}` }),
          h('span', { text: gapPct(t.gap_active) }),
          h('span', { text: gapPct(t.gap_5_30m) }),
          h('span', { text: gapPct(t.gap_30_60m) }),
          h('span', { text: gapPct(t.gap_over_60m) }),
        ])))));
}

/**
 * The cold-reload badge of the Signals column: the wasted volume and its event count,
 * with the session hit rate in the tooltip; null when the cache never went cold.
 * @param {UIUsageSessionRow} row
 */
export function renderColdReloadBadge(row) {
  const sig = sessionColdReloadSignal(row);
  if (!sig) return null;
  return h('span', {
    class: `co-sig ${sig.sharePct != null && sig.sharePct >= 30 ? 'is-bad' : 'is-warn'}`,
    title: tp('usage.cache_eff_badge_tip', {
      hit: pctText(sig.hitRatePct),
      share: pctText(sig.sharePct),
    }),
    text: tp('usage.cache_eff_badge', { v: fmtUsage(sig.tokens), n: sig.events }),
  });
}
