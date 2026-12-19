/*
 * Odea v2 — usage-panels.js:
 * Consumption screen visual panels: compact top provider ribbon (`renderProviderRibbon`),
 * 5-card investigation KPI row (`renderInvestigationKpis`), tier comparison panel with
 * monochrome SVG insight (`renderTierComparison`), monochrome SVG icon builder
 * (`usageIconSvg`), plus legacy secondary breakdown rings (`renderUsageRings`) and
 * figures (`partialBadge`).
 *
 * Native ES module, no build tool; leaf module imported by `usage.js`.
 */

import { tn, tp } from './i18n-pure.js';
import { formatDecimal, formatInteger, formatPercent } from './formats-pure.js';
import { clear, h, modelLabel } from './core.js';
import { expandByReasoning, fmtPart, fmtUsage, fmtUsd, groupRows,
  partialPriceBadge, pieArcs, pieShares, priceSummary, sumRows } from './usage-pure.js';
import { toggleValue } from './filter-bar-pure.js';
import { compactTokens, scopeLabel } from './plan-metering.js';
import { formatMetricValue } from './usage-investigation-pure.js';
import { ringChart } from './charts.js';
import { providerName } from './outils.js';
import { t as tr } from './i18n.js';

const SVG_NS = 'http://www.w3.org/2000/svg';

// Monochrome Editorial SVG paths (zero off-theme emojis).
const ICON_PATHS = {
  bolt: ['M9.5 1.5L3.5 9h4.2l-1.2 5.5L12.5 7H8.3l1.2-5.5z'],
  bars: ['M2.5 13.5v-4', 'M6.2 13.5v-8', 'M9.8 13.5v-6', 'M13.5 13.5v-10.5'],
  alert: ['M8 2.2L14.2 13.2H1.8L8 2.2z', 'M8 6.2v3.6', 'M8 11.4v.4'],
  bulb: ['M8 2a4 4 0 0 0-2.5 7.1c.5.4.8 1 .8 1.6v.5h3.4v-.5c0-.6.3-1.2.8-1.6A4 4 0 0 0 8 2z', 'M6.4 13.5h3.2'],
  calendar: ['M2.5 4.2h11v9.3h-11z', 'M5.2 2v3', 'M10.8 2v3', 'M2.5 7.2h11'],
  filter: ['M2 3.2h12l-4.6 5.2v4.1l-2.8 1.3V8.4L2 3.2z'],
};

/** Builds a crisp monochrome 14x14 SVG icon via DOM APIs (zero innerHTML, zero emoji). */
export function usageIconSvg(name, size = 14) {
  const svg = document.createElementNS(SVG_NS, 'svg');
  svg.setAttribute('viewBox', '0 0 16 16');
  svg.setAttribute('width', String(size));
  svg.setAttribute('height', String(size));
  svg.setAttribute('fill', 'none');
  svg.setAttribute('stroke', 'currentColor');
  svg.setAttribute('stroke-width', '1.5');
  svg.setAttribute('stroke-linecap', 'round');
  svg.setAttribute('stroke-linejoin', 'round');
  svg.setAttribute('aria-hidden', 'true');
  svg.setAttribute('class', 'co-ico');
  for (const d of ICON_PATHS[name] || []) {
    const p = document.createElementNS(SVG_NS, 'path');
    p.setAttribute('d', d);
    svg.appendChild(p);
  }
  return svg;
}

// -- compact top provider ribbon (replaces legacy .co-side) -------------------------------

const toneClassOf = (state) => {
  if (state === 'blocked' || state === 'crit') return 'is-bad';
  if (state === 'warn' || state === 'warm') return 'is-warn';
  if (state === 'stale') return 'is-stale';
  return 'is-open';
};

function providerRibbonCard(item, chosen, onChoose) {
  const active = chosen === item.provider;
  const pctTxt = item.pct != null ? formatPercent(Math.round(item.pct), 0) : null;
  const u24 = item.usage24h;
  const hasLive24h = item.unmeasured && u24 && ((u24.tokens || 0) > 0 || (u24.requests || 0) > 0);
  const retry = item.retry && item.retry.active ? item.retry : null;

  let headRight;
  if (pctTxt != null) {
    headRight = h('em', { class: `co-prov-val ${toneClassOf(item.state)}`, text: pctTxt });
  } else if (hasLive24h) {
    headRight = h('em', { class: 'co-prov-val is-live', text: compactTokens(u24.tokens || 0) });
  } else if (item.tokens > 0) {
    headRight = h('em', { class: 'co-prov-val', text: fmtUsage(item.tokens) });
  } else {
    headRight = h('em', { class: 'co-prov-val is-muted', text: '—' });
  }

  const bar = item.pct != null
    ? h('span', { class: 'co-prov-bar' },
      h('i', { class: toneClassOf(item.state), style: `width:${Math.min(100, Math.max(0, item.pct))}%` }))
    : null;

  let footLeft = '';
  if (hasLive24h) {
    footLeft = tp('forfaits.activity_24h_short', { req: formatInteger(u24.requests || 0) });
  } else if (item.primaryScope || item.windowShort) {
    footLeft = [item.primaryScope, item.windowShort].filter(Boolean).join(' · ');
  } else if (item.tokens > 0) {
    footLeft = tn('ss.n_sessions', item.sessions);
  }

  let footRight = null;
  if (retry) {
    footRight = h('span', { class: 'co-prov-retry', title: retry.reason || retry.label, text: retry.label });
  } else if (item.secondaryNote) {
    footRight = h('span', { class: 'co-prov-sec', text: item.secondaryNote });
  } else if (!hasLive24h && item.tokens > 0) {
    footRight = h('span', { class: 'co-prov-tok', text: fmtUsage(item.tokens) });
  }

  const cls = `co-prov-card${active ? ' on' : ''}${item.unmeasured ? ' is-unmeasured' : ''}${retry ? ' has-retry' : ''}`;
  return h('button', {
    class: cls,
    type: 'button',
    dataset: { usageProvider: item.provider },
    'aria-pressed': active ? 'true' : 'false',
    onclick: () => onChoose(active ? null : item.provider),
  },
  h('span', { class: 'co-prov-head' }, h('b', { text: item.name }), headRight),
  bar,
  h('span', { class: 'co-prov-foot' },
    h('span', { class: 'co-prov-sub', text: footLeft || ' ' }),
    footRight));
}

export function renderProviderRibbon({ el, ribbon, chosen, onChoose }) {
  if (!el) return;
  const groups = (ribbon && ribbon.groups) || [];
  if (!groups.length) {
    el.hidden = true;
    clear(el);
    return;
  }
  el.hidden = false;
  const scroll = el.firstChild ? el.firstChild.scrollLeft : 0;
  const nodes = [
    h('button', {
      class: `co-prov-all${chosen == null ? ' on' : ''}`,
      type: 'button',
      dataset: { usageProvider: 'all' },
      'aria-pressed': chosen == null ? 'true' : 'false',
      onclick: () => onChoose(null),
      text: tr('usage.all'),
    }),
  ];
  for (const g of groups) {
    nodes.push(h('span', { class: 'co-prov-tier', text: g.label }));
    for (const item of g.items) nodes.push(providerRibbonCard(item, chosen, onChoose));
  }
  clear(el).appendChild(h('nav', { class: 'co-ribbon-track', 'aria-label': tr('usage.quotas_aria') }, nodes));
  el.firstChild.scrollLeft = scroll;
}

// -- 5 investigation KPI cards (always visible, strictly filtered) ------------------------

const shortWin = (w) => {
  const k = String(w || '').toLowerCase();
  if (k === '5h') return '5 h';
  if (k === 'day' || k === 'jour') return tp('machines.window_day_cap').toLowerCase();
  if (k === 'week' || k === 'semaine') return tp('machines.week');
  if (k === 'month' || k === 'cycle') return tp('machines.month');
  return w || '';
};

export function renderInvestigationKpis({ kpis, hasAnomalyFilter, onFilterAnomalies }) {
  const q = kpis.quota;
  const act = kpis.active;
  const ca = kpis.cache;
  const rc = kpis.requestsAndCost;
  const an = kpis.anomalies;

  const qVal = q.multiProvider
    ? tn('usage.kpi_quota_accounts', (q.measuredProviders || []).length)
    : (q.hasMeasured ? `~${formatMetricValue(q.sumPct, 'quota')}` : '—');
  const qTitleRight = q.multiProvider
    ? h('span', { class: 'co-kpi-pill', text: tr('usage.kpi_quota_multi_badge') })
    : (q.window && q.uncertaintyPct
      ? h('span', { class: 'co-kpi-pill', text: tp('usage.kpi_quota_delta', { win: shortWin(q.window), unc: q.uncertaintyPct }) })
      : (q.uncertaintyPct ? h('span', { class: 'co-kpi-pill', text: `±${q.uncertaintyPct} %` }) : null));
  const qDetail = q.multiProvider
    ? null
    : (q.hasMeasured
      ? [q.provider ? providerName(q.provider) : null, q.scope ? scopeLabel(q.scope) : null].filter(Boolean).join(' · ')
      : tr('usage.kpi_quota_unmeasured'));
  const qSub = q.multiProvider
    ? (q.measuredProviders || []).slice(0, 3).map((p) => `${providerName(p.provider)} ~${formatMetricValue(p.sumPct, 'quota')}`).join(' · ')
    : (q.hasMeasured ? tr('usage.kpi_quota_sub') : tr('usage.kpi_quota_unmeasured'));

  const avgReq = rc.avgReqPerSession >= 10
    ? formatInteger(Math.round(rc.avgReqPerSession))
    : formatDecimal(rc.avgReqPerSession, 1);

  const anomParts = [
    an.zeroMsgCount ? tp('usage.kpi_anom_zero', { n: formatInteger(an.zeroMsgCount) }) : null,
    an.highCtxCount ? tp('usage.kpi_anom_ctx', { n: formatInteger(an.highCtxCount) }) : null,
    an.rewriteCount ? tp('usage.kpi_anom_rew', { n: formatInteger(an.rewriteCount) }) : null,
  ].filter(Boolean);

  return h('section', { class: 'co-kpis', 'aria-label': tr('usage.title') },
    // 1. Estimated quota share
    h('div', { class: 'co-kpi' },
      h('div', { class: 'co-kpi-top' }, h('span', { class: 'co-kpi-lbl', text: tr('usage.kpi_quota_title') }), qTitleRight),
      h('div', { class: 'co-kpi-main' },
        h('b', { class: q.hasMeasured ? 'co-kpi-num' : 'co-kpi-num is-muted', text: qVal }),
        qDetail ? h('span', { class: 'co-kpi-aside', text: qDetail }) : null),
      h('div', { class: 'co-kpi-sub', text: qSub })),

    // 2. Requests & API equivalent (matches selector order: quota, requests, active, ...)
    h('div', { class: 'co-kpi' },
      h('div', { class: 'co-kpi-top' },
        h('span', { class: 'co-kpi-lbl', text: tr('usage.kpi_req_title') }),
        rc.price.activeShare != null
          ? h('span', { class: 'co-kpi-pill', title: tr('usage.kpi_req_active_tip'),
            text: tp('usage.kpi_req_active_badge', { pct: fmtPart(rc.price.activeShare) }) })
          : null),
      h('div', { class: 'co-kpi-main' },
        h('b', { class: rc.callSessions ? 'co-kpi-num' : 'co-kpi-num is-muted', text: rc.callSessions ? formatInteger(rc.requests) : tr('usage.calls_not_measured') }),
        h('span', { class: 'co-kpi-aside' },
          rc.price.jetonsPrices ? `≈ ${fmtUsd(rc.price.usd)} API ` : tr('usage.unpriced'),
          partialBadge(rc.price))),
      h('div', { class: 'co-kpi-sub', text: rc.callSessions
        ? tp('usage.kpi_req_sub', { sessions: tn('ss.n_sessions', rc.callSessions), avg: avgReq })
        : tr('usage.calls_not_measured_sub') })),

    // 3. Active tokens (input + output)
    h('div', { class: 'co-kpi' },
      h('div', { class: 'co-kpi-top' },
        h('span', { class: 'co-kpi-lbl', text: tr('usage.kpi_active_title') }),
        h('span', { class: 'co-kpi-pill', text: tr('usage.kpi_active_badge') })),
      h('div', { class: 'co-kpi-main' },
        h('b', { class: 'co-kpi-num', text: fmtUsage(act.total) }),
        h('span', { class: 'co-kpi-aside', text: tp('usage.kpi_active_of_raw', { pct: fmtPart(act.shareOfRaw) }) })),
      h('div', { class: 'co-kpi-sub', text: tp('usage.kpi_active_split', { in: fmtUsage(act.input), out: fmtUsage(act.output) }) })),

    // 4. Cache read
    h('div', { class: 'co-kpi' },
      h('div', { class: 'co-kpi-top' },
        h('span', { class: 'co-kpi-lbl', text: tr('usage.kpi_cache_title') }),
        h('span', { class: 'co-kpi-pill', text: tp('usage.kpi_cache_raw', { total: fmtUsage(ca.rawTotal) }) })),
      h('div', { class: 'co-kpi-main' },
        h('b', { class: 'co-kpi-num', text: fmtPart(ca.shareOfRaw) }),
        h('span', { class: 'co-kpi-aside', text: tp('usage.kpi_cache_read_vol', { vol: fmtUsage(ca.cacheRead) }) })),
      h('div', { class: 'co-kpi-sub', text: ca.rewrites.count
        ? `${tn('usage.cache_rewrite_count', ca.rewrites.count)} (${fmtUsage(ca.rewrites.cacheWrite)})`
        : tr('usage.kpi_cache_no_rewrite') })),

    // 5. Detected anomalies (clickable to toggle anomaly filter)
    h('div', { class: `co-kpi co-kpi-anom${an.count ? ' has-anom' : ''}${hasAnomalyFilter ? ' on' : ''}` },
      h('div', { class: 'co-kpi-top' },
        h('span', { class: 'co-kpi-lbl', text: tr('usage.kpi_anom_title') }),
        an.count || hasAnomalyFilter ? h('button', {
          class: `co-kpi-act${hasAnomalyFilter ? ' on' : ''}`,
          type: 'button',
          dataset: { usageAnomToggle: '1' },
          'aria-pressed': hasAnomalyFilter ? 'true' : 'false',
          onclick: onFilterAnomalies,
          text: hasAnomalyFilter ? tr('usage.kpi_anom_clear') : tr('usage.kpi_anom_filter'),
        }) : null),
      h('div', { class: 'co-kpi-main' },
        h('b', { class: an.count ? 'co-kpi-num is-bad' : 'co-kpi-num', text: an.count ? tn('ss.n_sessions', an.count) : tr('usage.kpi_anom_none') }),
        an.count && an.quotaShareSum > 0
          ? h('span', { class: 'co-kpi-aside', text: tp('usage.kpi_anom_quota', { pct: formatMetricValue(an.quotaShareSum, 'quota') }) })
          : null),
      h('div', { class: 'co-kpi-sub', text: anomParts.length ? anomParts.join(' · ') : tr('usage.kpi_anom_none_sub') })));
}

// -- side-by-side tier comparison panel ---------------------------------------------------

export function renderTierComparison({ tiers, insight, metric, totalSessions, quotaSumPct, multiProvider, activeLevels, onToggleLevel }) {
  const summaryPill = !multiProvider && quotaSumPct > 0
    ? `${formatInteger(totalSessions)} sess. · ~${formatMetricValue(quotaSumPct, 'quota')}`
    : tn('ss.n_sessions', totalSessions);

  return h('section', { class: 'panel co-tiers' },
    h('div', { class: 'co-tiers-head' },
      h('div', { class: 'co-tiers-title' },
        h('h2', { text: tr('usage.tiers_title') }),
        h('span', { class: 'co-tiers-sub', text: tr('usage.tiers_sub') })),
      h('span', { class: 'co-kpi-pill', text: summaryPill })),
    tiers.length ? [
      h('div', { class: 'co-tiers-cols', role: 'row' },
        h('span', { text: tr('usage.tiers_col_tier') }),
        h('span', { class: 'ta-r', text: tr('usage.tiers_col_sess') }),
        h('span', { text: tr('usage.tiers_col_avg') }),
        h('span', { text: tr('usage.tiers_col_bar') }),
        h('span', { class: 'ta-r', text: '%' })),
      h('div', { class: 'co-tiers-list' }, tiers.map((t) => {
        const on = (activeLevels || []).includes(t.key);
        const avgPrimary = t.callsUnmeasured ? tr('usage.calls_not_measured') : formatMetricValue(t.avgPerSession, metric);
        const avgExtra = metric === 'quota' && t.activeAvgPerSession > 0
          ? ` · ${fmtUsage(Math.round(t.activeAvgPerSession))} act.`
          : '';
        const clickable = t.key !== 'unknown';
        const rowChildren = [
          h('span', { class: 'co-tier-name' }, h('i', { class: `cs-${t.slot}` }), h('b', { text: t.label })),
          h('span', { class: 'co-tier-sess', text: formatInteger(t.sessions) }),
          h('span', { class: 'co-tier-avg' }, h('b', { text: avgPrimary }), avgExtra ? h('small', { text: avgExtra }) : null),
          h('span', { class: 'co-tier-bar' }, h('i', { class: `cs-${t.slot}`, style: `width:${t.barPct}%` })),
          h('span', { class: 'co-tier-pct', text: t.callsUnmeasured ? '—' : fmtPart(t.share) }),
        ];
        if (!clickable) return h('div', { class: 'co-tier-row' }, rowChildren);
        return h('button', {
          class: `co-tier-row is-btn${on ? ' on' : ''}`,
          type: 'button',
          dataset: { tierRow: t.key },
          'aria-pressed': on ? 'true' : 'false',
          onclick: () => onToggleLevel(t.key),
        }, rowChildren);
      })),
    ] : h('p', { class: 'co-empty', text: tr('usage.nothing') }),
    insight ? h('div', { class: 'co-tiers-insight' },
      usageIconSvg('bulb', 14),
      h('span', { text: insight })) : null);
}

// -- billing tier breakdown band (free / paid / local) -------------------------------------

/** Compact clickable breakdown band: per-tier tiles toggle the billing_tier filter.
 * Each tile leads with its model calls; the token figures stay shown below them.
 * Every figure stack carries a short visible label next to its number (tooltips keep
 * the full metric name) so the figures stay readable on touch screens. */
export function renderBillingTierBreakdown({ breakdown, activeTiers, onToggleTier }) {
  if (!breakdown || !breakdown.rows || !breakdown.rows.length) return null;
  const pctTxt = (share) => formatPercent(Math.round(share * 100), 0);

  const tile = (r) => {
    const on = (activeTiers || []).includes(r.key);
    const content = [
      h('span', { class: 'co-bill-name' }, h('i', { class: `cs-${r.slot}` }), h('b', { text: r.label })),
      h('span', { class: 'co-bill-figs' },
        h('span', { class: 'co-bill-calls', title: tr('usage.metric_requests') },
          h('span', { class: 'co-bill-numrow' },
            h('b', { text: r.callsMeasured ? formatInteger(r.calls) : tr('usage.calls_not_measured') }),
            h('small', { class: 'co-bill-lbl', text: tr('usage.bill_lbl_calls') })),
          r.callsMeasured ? h('small', { text: pctTxt(r.callShare) }) : null),
        h('span', { class: 'co-bill-tok', title: tr('usage.metric_active') },
          h('span', { class: 'co-bill-numrow' },
            h('b', { text: fmtUsage(r.activeTokens) }),
            h('small', { class: 'co-bill-lbl', text: tr('usage.bill_lbl_tok') })),
          h('small', { text: `${pctTxt(r.activeShare)} · ${fmtUsage(r.tokens)}` }))),
      h('span', { class: 'co-bill-sess', title: tr('usage.metric_sessions') },
        h('span', { class: 'co-bill-numrow' },
          h('b', { text: formatInteger(r.sessions) }),
          h('small', { class: 'co-bill-lbl', text: tr('usage.bill_lbl_sess') })),
        h('small', { text: pctTxt(r.sessionShare) })),
    ];
    if (r.key === 'unclassified') return h('div', { class: 'co-bill-tile is-static' }, content);
    return h('button', {
      class: `co-bill-tile${on ? ' on' : ''}`,
      type: 'button',
      dataset: { billingTier: r.key },
      'aria-pressed': on ? 'true' : 'false',
      title: tp('usage.billing_tile_tip', { tier: r.label }),
      onclick: () => onToggleTier(r.key),
    }, content);
  };

  return h('section', { class: 'panel co-billing' },
    h('div', { class: 'co-bill-head' },
      h('div', { class: 'co-bill-title' },
        h('h2', { text: tr('usage.billing_title') }),
        h('span', { class: 'co-bill-sub', text: tr('usage.billing_sub') })),
      h('span', { class: 'co-bill-bar' },
        breakdown.rows.map((r) => {
          const share = breakdown.callsLead ? r.callShare
            : (breakdown.totalActiveTokens > 0 ? r.activeShare : r.sessionShare);
          if (!(share > 0)) return null;
          return h('i', {
            class: `cs-${r.slot}`,
            style: `width:${(share * 100).toFixed(1)}%`,
            title: `${r.label} · ${pctTxt(share)}`,
          });
        }))),
    h('div', { class: 'co-billing-grid' }, breakdown.rows.map(tile)));
}

// -- legacy helpers kept intact for secondary collapsible rings & compatibility -----------

export function partialBadge(price) {
  const text = partialPriceBadge(price);
  if (!text) return null;
  const tip = price.sansPrix.jetons
    ? tp('usage.unpriced_tip', { v: fmtUsage(price.sansPrix.jetons), modeles: price.sansPrix.modeles.map(modelLabel).join(', ') })
    : null;
  return h('span', { class: 'co-partial', title: tip, text });
}

/**
 * @param {string} title
 * @param {any[]} rows
 * @param {{ key: string, of: (row: any) => any, name: (key: any) => string }} dim
 * @param {number} windowTotal
 * @param {{ filters?: Record<string, any[]>, slotsFor?: (dim: any, rows: any[]) => any, onToggleFilter?: (next: any) => void, priceOf?: (group: any) => any, inert?: boolean }} [opts]
 */
function ring(title, rows, dim, windowTotal, { filters, slotsFor, onToggleFilter, priceOf, inert } = {}) {
  const groups = groupRows(rows, dim.of);
  const shares = pieShares(groups, slotsFor(dim, rows), dim.name);
  const total = groups.reduce((a, g) => a + g.tokens, 0);
  const label = `${title} : ${shares.map((p) => `${p.nom} ${fmtPart(p.part)}`).join(', ') || tp('usage.nothing')}`;
  const caption = (p) => {
    const g = groups.find((x) => x.key === p.key);
    const on = p.key != null && (filters[dim.key] || []).includes(p.key);
    const attrs = { class: `co-caption${priceOf ? ' with-price' : ''}${on ? ' on' : ''}`, title: `${p.nom} : ${fmtUsage(p.valeur)} · ${fmtPart(p.part)}` };
    const content = [h('i', { class: `cs-${p.slot}` }), h('em', { text: p.nom }), h('b', { text: fmtUsage(p.valeur) }),
      priceOf ? h('span', { class: 'co-usd' }, g ? priceOf(g) : '') : h('span', { class: 'co-part', text: fmtPart(p.part) })];
    if (p.key == null || inert) return h('div', attrs, content);
    return h('button', { ...attrs, type: 'button', 'aria-pressed': on ? 'true' : 'false',
      onclick: () => onToggleFilter(toggleValue(filters, dim.key, p.key)) }, content);
  };
  return h('section', { class: 'panel co-cam' },
    h('div', { class: 'panel-title' }, title,
      fmtUsage(total) !== fmtUsage(windowTotal) ? h('span', { class: 'sub', text: `${fmtUsage(total)} / ${fmtUsage(windowTotal)}` }) : null),
    h('div', { class: 'panel-body co-cam-body' }, shares.length ? [
      h('span', { class: 'co-cam-ring' }, ringChart(pieArcs(shares), shares.map((p) => p.slot), label),
        h('span', { class: 'co-cam-total' }, h('b', { text: fmtUsage(total) }))),
      h('div', { class: 'co-captions' }, shares.map(caption))]
      : h('span', { class: 'co-empty', text: tr('usage.empty_ring') })));
}

export function renderUsageRings({ rows, dimsList, filters, slotsFor, onToggleFilter }) {
  const total = sumRows(rows).tokens;
  const byKey = new Map(dimsList.map((d) => [d.key, d]));
  const priceOf = (g) => {
    const p = priceSummary(g.rows);
    if (!p.jetonsPrices) return '—';
    const badge = partialBadge(p);
    return badge ? [fmtUsd(p.usd), badge] : fmtUsd(p.usd);
  };
  const shared = { filters, slotsFor, onToggleFilter };
  return h('div', { class: 'co-pies' },
    ring(tr('usage.by_repo'), rows, byKey.get('project'), total, { ...shared, priceOf }),
    ring(tr('usage.by_model'), expandByReasoning(rows), byKey.get('model'), total, shared),
    ring(tr('usage.by_thread'), rows, byKey.get('thread'), total, shared),
    ring(tr('usage.by_launcher'), rows, { key: 'launcher', of: (s) => s.launcher, name: String }, total, { ...shared, inert: true }));
}
