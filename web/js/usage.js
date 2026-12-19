/*
 * Odea v2 — usage.js: the Consumption (`/usage`) investigation screen.
 * Top compact provider ribbon, extended periods + custom date range, explicit metric
 * selector, anomaly toggle and combinable multi-facet filters (applied to every
 * panel below), 5 always-visible KPIs, metric-reactive streamchart, side-by-side tier
 * comparison, and full-width investigation table. Pure math lives in `usage-pure.js`
 * and `usage-investigation-pure.js`; visual panels live in `usage-panels.js`.
 * Native ES module, no build tool; lazy-loaded by `app.js`.
 */

/** @template {keyof import('../../tests/front/types/api.generated.js').Routes} R @typedef {import('../../tests/front/types/api.generated.js').Reply<R>} Reply */
/** @typedef {import('../../tests/front/types/api.js').QuotaAccount} QuotaAccount */
import { tn, tp } from './i18n-pure.js';
import { formatInteger, formatShortDayTime } from './formats-pure.js';
import { $, ago, api, afterAction, appendAll, modelBadge, clear, errorBox, h, modelLabel, doSessionName } from './core.js';
import { formatAgentAddress } from './agent-address-pure.js';
import { threadAAddStrip, handoffNoteStrip, handoffStrip, renameStrip, terminateStrip, menuButton,
  sessionItems, readSessions, forgetSessions, openThreadWith } from './session-actions.js';
import { apiPriceSplit, assignSlots, baseModel, cacheRewriteBadge, cacheRewriteSignal, countCacheRewrites,
  drilldownDims, effectiveReasoning, expandByReasoning, filterUsageRows, fmtUsage, fmtUsd,
  launchLevelLabel, modelReasoningKey, modelReasoningLabel, providerSlots, reasoningAboveValues,
  reasoningFilterLabel, rowsInBar, sessionLaunchLevel, sessionModelReasoningKeys,
  sessionReasoningLevels, sessionReasoningSummary } from './usage-pure.js';
import { keysByMetric, measuredMetric } from './usage-metric-pure.js';
import { callsReported, summarizeCalls } from './usage-calls-pure.js';
import { TIER_SLOTS, USAGE_METRICS, USAGE_PRESETS, buildUsageApiQuery, isHighContextSession,
  buildUsageProviderRibbon, computeInvestigationKpis, computeTierComparison, formatMetricValue, isAnomalySession,
  rowMetricValue, sessionAnomalies, sessionStatusTags, tierInsight, tokenSplitBars, usageMetricBars } from './usage-investigation-pure.js';
import { applyFilters, hasFilters, pruneFilters, toggleValue } from './filter-bar-pure.js';
import { USAGE_BILLING_SLOTS, billingTierLabel, computeBillingTierBreakdown, sessionBillingTier, sessionUsageAccountKey,
  usageAccountLabel } from './usage-billing-pure.js';
import { choiceChips, createFilterBar } from './filter-bar.js';
import { providerName } from './outils.js';
import { DATE_PRICES } from './api-prices.js';
import { t as tr } from './i18n.js';
import { renderAnomalyToggle, renderBreadcrumb, renderPeriodAndMetricBar, renderRhythmPanel } from './usage-controls.js';
import { renderBillingTierBreakdown, renderInvestigationKpis, renderProviderRibbon, renderTierComparison, renderUsageRings,
  usageIconSvg } from './usage-panels.js';
import { sessionStatusTagsWithCache, summarizeCacheEfficiency } from './usage-cache-pure.js';
import { renderCacheEfficiencyPanel, renderColdReloadBadge } from './usage-cache-panel.js';

const WINDOW_STORE = 'odea.conso.fenetre';
const METRIC_STORE = 'odea.conso.metrique';
const SPLIT_STORE = 'odea.conso.decoupe';
const QUOTAS_EVERY_MS = 60e3;
const LIMIT = 80;
// Requests at/above which a session's call count is flagged red in the table (an unusually long session).
const HIGH_REQUEST_THRESHOLD = 250;

function readStore(key) { try { return localStorage.getItem(key); } catch (e) { return null; } }
function writeStore(key, v) { try { localStorage.setItem(key, v); } catch (e) { /* ignore */ } }

/** @type {Reply<'GET /api/v3/ui/usage'> | null} */
/** @type {Reply<'GET /api/v3/ui/usage'> | null} */
let usage = null;
/** @type {{ accounts: QuotaAccount[], at: number } | null} */
let quotas = null;
let quotasRead = null;
const storedPreset = readStore(WINDOW_STORE);
let preset = USAGE_PRESETS.includes(storedPreset) ? storedPreset : '24h';
let customFrom = null;
let customTo = null;
let rangeOpen = false;
let rangeErr = '';
const storedMetric = readStore(METRIC_STORE);
let wantedMetric = USAGE_METRICS.includes(storedMetric) ? storedMetric : 'quota', metric = wantedMetric; // chosen, shown
/** @type {Record<string, string[]>} */
let filters = {};
let split = readStore(SPLIT_STORE) || 'level';
let picked = null;
let ringsOpen = false;
let held = {};
let stripEl = null;
let frame = null;
let reqSeq = 0;

function view() { return $('#view-consommation'); }

function chosenProvider() { const ps = filters.provider; return Array.isArray(ps) && ps.length === 1 ? ps[0] : null; }

// -- data loading -------------------------------------------------------------------------

export async function loadUsage(full, opts) {
  const el = view();
  if (!el) return;
  if (!full && (stripEl || rangeOpen || pointing())) return;
  const seq = ++reqSeq;
  try {
    if (!quotasRead) quotasRead = readQuotas(opts).finally(() => { quotasRead = null; });
    if (preset === 'quota' && !quotas) await quotasRead;
    const url = buildUsageApiQuery({
      preset, customFrom, customTo,
      accounts: quotas ? quotas.accounts : [],
      chosenProvider: chosenProvider(),
    });
    /** @type {Reply<'GET /api/v3/ui/usage'>} */
    const u = /** @type {Reply<'GET /api/v3/ui/usage'>} */ (await api('GET', url, undefined, opts));
    if (seq !== reqSeq) return;
    usage = u;
  } catch (e) {
    if (e && e.status === 401) return;
    if (!usage) { frame = null; clear(el).appendChild(errorBox(e)); return; }
  }
  render();
}

function pointing() { return !!(frame && matchMedia('(hover: hover)').matches && frame.body.querySelector('.ch-plot:hover')); }


async function readQuotas(opts) {
  if (quotas && Date.now() - quotas.at < QUOTAS_EVERY_MS) return;
  try {
    const q = /** @type {Extract<Reply<'GET /api/v3/ui/quotas'>, { tool_accounts?: unknown }>} */ (await api('GET', '/api/v3/ui/quotas', undefined, opts));
    quotas = { accounts: /** @type {QuotaAccount[]} */ (/** @type {unknown} */ (q.tool_accounts || [])), at: Date.now() };
  } catch (e) { return; }
  if (usage && frame && view() && view().contains(frame.body)) renderRibbon();
}

afterAction('consommation', () => { forgetSessions(); loadUsage(true); });
globalThis.addEventListener('odea:context-filter', async () => {
  if (!usage || !view()) return;
  await loadUsage(true);
  filters = pruneFilters(consuming(), filterDims(), filters);
  render();
});
globalThis.addEventListener('odea:lang', () => { if (usage && frame) { frame = null; render(); } });

// -- filter & split dimensions ------------------------------------------------------------

const sessionTitle = (s) => {
  if (s.role) return s.role;
  const repoTool = [s.repository, s.agent_type || s.tool].filter(Boolean).join(' · ');
  if (repoTool) return repoTool;
  return s.agent || tp('ss.session_n', { id: s.id });
};
const rowOf = (id) => (usage && usage.sessions || []).find((s) => s.id === id);
const threadTitle = (id) => {
  const s = (usage && usage.sessions || []).find((r) => r.thread_id === id && r.thread_subject);
  return s ? s.thread_subject : `#${id}`;
};

const STATUS_LABELS = {
  open: 'usage.status_open', ended: 'usage.status_ended', anomaly: 'usage.status_anomaly',
  zero_msg: 'usage.status_zero_msg', high_ctx: 'usage.status_high_ctx', cache_rewrite: 'usage.status_cache_rewrite',
  cold_reload: 'usage.status_cold_reload',
};

function dims() {
  return [
    { key: 'billing_tier', label: tr('usage.billing_tier'), of: sessionBillingTier, name: billingTierLabel },
    { key: 'provider', label: tr('usage.provider'), of: (s) => s.provider, name: providerName },
    { key: 'account', label: tr('usage.account'), of: sessionUsageAccountKey, name: (k) => usageAccountLabel(k, providerName) },
    { key: 'project', label: tr('usage.repo'), of: (s) => s.repository, name: String },
    { key: 'level', label: tr('usage.level'), of: sessionLaunchLevel, name: (k) => launchLevelLabel(k) || String(k) },
    { key: 'model', label: tr('usage.model'),
      of: (s) => modelReasoningKey(s.model, effectiveReasoning(s)),
      filterOf: sessionModelReasoningKeys,
      name: (k) => modelReasoningLabel(k, modelLabel),
      expanded: true },
    { key: 'role', label: tr('usage.role'), of: (s) => s.role || '', name: String },
    { key: 'status', label: tr('usage.status'),
      of: (s) => sessionStatusTagsWithCache(s, sessionStatusTags(s)), filterOf: (s) => sessionStatusTagsWithCache(s, sessionStatusTags(s)),
      name: (k) => (STATUS_LABELS[k] ? tr(STATUS_LABELS[k]) : String(k)), filterOnly: true },
    { key: 'thread', label: tr('usage.thread'), of: (s) => s.thread_id, name: threadTitle },
    { key: 'reasoning', label: tr('usage.reasoning'),
      of: (s) => effectiveReasoning(s), filterOf: sessionReasoningLevels, name: String, expanded: true },
    { key: 'reasoning_above', label: tr('usage.reasoning_above'),
      of: reasoningAboveValues, filterOf: reasoningAboveValues,
      name: (v) => reasoningFilterLabel(v), filterOnly: true },
    { key: 'machine', label: tr('usage.machine'), of: (s) => s.machine, name: String },
    { key: 'agent', label: tr('usage.agent'), of: (s) => s.agent, name: String },
    { key: 'session', label: tr('usage.session'), of: (s) => s.id,
      name: (id) => { const s = rowOf(id); return s ? sessionTitle(s) : tp('ss.session_n', { id }); } },
  ];
}

function filterDims() {
  return dims().map((d) => (d.filterOf ? { ...d, of: d.filterOf } : d));
}

function splitDims() {
  return dims().filter((d) => !d.filterOnly);
}

function consuming() { return (usage && usage.sessions || []).filter((s) => s.tokens > 0 || s.requests > 0); }

function setFilters(next) {
  filters = next || {};
  picked = null;
  if (preset === 'quota') { loadUsage(true); return; }
  render();
}

function clearAllFilters() {
  filters = {};
  picked = null;
  if (preset === 'quota') { loadUsage(true); return; }
  render();
}

function chooseProvider(prov) {
  const next = { ...filters };
  if (!prov) delete next.provider;
  else next.provider = [prov];
  filters = pruneFilters(consuming(), filterDims(), next);
  picked = null;
  if (preset === 'quota') { loadUsage(true); return; }
  render();
}

function choosePreset(nextPreset) {
  if (nextPreset === preset && nextPreset !== 'custom') return;
  preset = nextPreset;
  if (preset !== 'custom') { customFrom = null; customTo = null; rangeOpen = false; rangeErr = ''; }
  picked = null;
  if (USAGE_PRESETS.includes(preset)) writeStore(WINDOW_STORE, preset);
  render();
  loadUsage(true);
}

function chooseMetric(nextMetric) {
  if (nextMetric === metric) return;
  wantedMetric = nextMetric;
  writeStore(METRIC_STORE, wantedMetric);
  render();
}

function chooseSplit(key) {
  split = key;
  writeStore(SPLIT_STORE, key);
  render();
}

// -- layout & rendering -------------------------------------------------------------------

function layOut(el) {
  const bar = createFilterBar({ onChange: setFilters, onClear: clearAllFilters, gathered: true });
  frame = {
    headSub: h('span', { class: 'co-subtitle' }),
    ribbon: h('div', { class: 'co-ribbon' }),
    periodRow: h('div', { class: 'co-period-row' }),
    viewsZone: h('div', { class: 'co-views-zone' }),
    crumbRow: h('div', { class: 'co-crumb-row' }),
    bar,
    body: h('div', { class: 'co-scope' }),
    dock: h('div'),
  };
  clear(el).appendChild(h('div', { class: 'co-page' },
    h('div', { class: 'co-title' }, h('h1', { text: tr('usage.title') }), frame.headSub),
    frame.ribbon,
    frame.periodRow,
    h('div', { class: 'co-controls' },
      frame.viewsZone,
      h('div', { class: 'co-facets-zone' },
        h('span', { class: 'co-zone-lbl' }, usageIconSvg('filter', 13), h('span', { text: tr('usage.facets_label') })),
        bar.el),
      frame.crumbRow),
    frame.body,
    frame.dock));
}

function renderRibbon() {
  const ribbon = buildUsageProviderRibbon(quotas, consuming(), Date.now(), providerName);
  renderProviderRibbon({ el: frame.ribbon, ribbon, chosen: chosenProvider(), onChoose: chooseProvider });
}

function periodLabel() {
  if (preset === 'custom' && usage && usage.since && usage.until) {
    return tp('usage.range_btn', { de: formatShortDayTime(new Date(usage.since)), a: formatShortDayTime(new Date(usage.until)) });
  }
  return tr(`usage.win_${preset}`);
}

function drawPeriodBar() {
  renderPeriodAndMetricBar({
    el: frame.periodRow, usage, preset, customFrom, customTo, rangeOpen, rangeErr, metric,
    onPreset: choosePreset,
    onToggleRange: () => { rangeOpen = !rangeOpen; rangeErr = ''; drawPeriodBar(); },
    onResetRange: () => { rangeOpen = false; rangeErr = ''; choosePreset('24h'); },
    onApplyRange: (fromStr, toStr) => {
      const fMs = Date.parse(fromStr), tMs = Date.parse(toStr);
      if (!Number.isFinite(fMs) || !Number.isFinite(tMs) || fMs >= tMs) {
        rangeErr = tr('usage.range_invalid'); drawPeriodBar(); return;
      }
      rangeErr = ''; customFrom = new Date(fMs).toISOString(); customTo = new Date(tMs).toISOString();
      preset = 'custom'; rangeOpen = false; picked = null; render(); loadUsage(true);
    },
    onMetric: chooseMetric,
  });
}

function render() {
  const el = view();
  if (!el) return;
  if (!usage) { clear(el).appendChild(h('div', { class: 'empty' }, tr('usage.loading'))); return; }
  if (!frame || !el.contains(frame.body)) layOut(el);

  const all = consuming();
  metric = measuredMetric(all, wantedMetric);
  const fDims = filterDims();
  const sDims = splitDims();
  const scopeTxt = chosenProvider() ? providerName(chosenProvider()) : tr('usage.scope_all');
  frame.headSub.textContent = tp('usage.subtitle', { scope: scopeTxt, period: periodLabel() });

  renderRibbon();
  drawPeriodBar();

  // Compute filtered rows ONCE — every block below consumes strictly `activeRows`.
  const preStatusFilters = { ...filters };
  delete preStatusFilters.status;
  const rowsNoStatus = filterUsageRows(applyFilters(all, fDims, preStatusFilters), preStatusFilters);
  const anomCountPool = rowsNoStatus.filter(isAnomalySession).length;
  renderAnomalyToggle({ el: frame.viewsZone, filters, anomCount: anomCountPool,
    onToggle: () => setFilters(toggleValue(filters, 'status', 'anomaly')) });

  frame.bar.update({
    dims: fDims, rows: all, state: filters,
    narrowed: picked != null,
    weight: (s) => rowMetricValue(s, metric) || s.tokens || 1,
    figure: (o) => formatMetricValue(o.weight, metric),
  });

  const baseRows = filterUsageRows(applyFilters(all, fDims, filters), filters);
  const offered = drilldownDims(baseRows, sDims, { provider: chosenProvider(), level: filters.level });
  const dim = offered.find((d) => d.key === split)
    || offered.find((d) => d.key === 'level')
    || offered.find((d) => d.key === 'project')
    || offered[0] || sDims[0];

  const countedForChart = dim.expanded ? expandByReasoning(baseRows) : baseRows;
  const slots = slotsFor(dim, countedForChart, metric);
  const bars = usageMetricBars(usage, countedForChart, dim.of, slots, metric);
  const barIdx = picked == null ? -1 : bars.findIndex((b) => b.from === picked);
  const pickedBar = barIdx >= 0 ? bars[barIdx] : null;
  const activeRows = pickedBar ? rowsInBar(baseRows, barIdx) : baseRows;
  const sortedRows = [...activeRows].sort((a, b) => (rowMetricValue(b, metric) - rowMetricValue(a, metric)) || (b.tokens - a.tokens));

  renderBreadcrumb({
    el: frame.crumbRow, fDims, filters, pickedBar, preset,
    onClearAll: clearAllFilters,
    onRemoveDim: (key) => { const n = { ...filters }; delete n[key]; setFilters(n); },
    onClearBar: () => { picked = null; render(); },
  });

  const kpis = computeInvestigationKpis(sortedRows, usage.quota_deltas || {}, chosenProvider());
  const tiers = computeTierComparison(sortedRows, metric);
  const insight = tierInsight(tiers, metric);
  const billing = computeBillingTierBreakdown(sortedRows);
  const hasAnomFilter = (filters.status || []).includes('anomaly');
  const unreported = metric === 'requests' ? summarizeCalls(sortedRows).unreportedRows : 0;
  const cacheEff = summarizeCacheEfficiency(sortedRows);
  const hasColdFilter = (filters.status || []).includes('cold_reload');

  frame.body.classList.toggle('is-waiting', preset !== 'custom' && preset !== 'quota' && usage.window !== preset);
  appendAll(clear(frame.body), sortedRows.length ? [
    renderInvestigationKpis({
      kpis,
      hasAnomalyFilter: hasAnomFilter,
      onFilterAnomalies: () => setFilters(toggleValue(filters, 'status', 'anomaly')),
    }),
    renderBillingTierBreakdown({
      breakdown: billing,
      activeTiers: filters.billing_tier || [],
      onToggleTier: (tier) => setFilters(toggleValue(filters, 'billing_tier', tier)),
    }),
    renderCacheEfficiencyPanel({ summary: cacheEff, hasColdReloadFilter: hasColdFilter,
      onToggleColdReloadFilter: () => setFilters(toggleValue(filters, 'status', 'cold_reload')) }),
    h('div', { class: 'co-two' },
      renderRhythmPanel({
        usage, bars, dim, offered, slots, index: barIdx, metric, preset,
        onSplit: chooseSplit,
        onPick: (from) => { picked = picked === from ? null : from; render(); },
      }),
      renderTierComparison({
        tiers, insight, metric,
        totalSessions: sortedRows.length,
        quotaSumPct: kpis.quota.sumPct,
        multiProvider: kpis.quota.multiProvider,
        activeLevels: filters.level || [],
        onToggleLevel: (lvl) => setFilters(toggleValue(filters, 'level', lvl)),
      })),
    unreported ? h('p', { class: 'faint', text: tp('usage.calls_unreported_note', { n: tn('ss.n_sessions', unreported) }) }) : null,
    investigationTable(sortedRows, anomCountPool),
    secondaryRings(sortedRows),
  ] : [
    renderInvestigationKpis({
      kpis,
      hasAnomalyFilter: hasAnomFilter,
      onFilterAnomalies: () => setFilters(toggleValue(filters, 'status', 'anomaly')),
    }),
    h('div', { class: 'co-nothing' }, h('p', { text: hasFilters(filters) ? tr('usage.empty_filtered') : tr('usage.empty_ring') })),
  ]);
  appendAll(clear(frame.dock), [stripEl ? h('div', { class: 'co-dock' }, stripEl) : null]);
}

// -- chronological chart ------------------------------------------------------------------

/** Rings count raw tokens, the chart the metric on the screen. */
function slotsFor(dim, rows, shown = 'raw') {
  if (dim.key === 'provider') return providerSlots(keysByMetric(rows, dim.of, shown));
  if (dim.key === 'billing_tier') return new Map(Object.entries(USAGE_BILLING_SLOTS));
  if (dim.key === 'level') return new Map(Object.entries(TIER_SLOTS));
  const slots = assignSlots(held[dim.key], keysByMetric(rows, dim.of, shown));
  held[dim.key] = new Map([...(held[dim.key] || []), ...slots]);
  return slots;
}

// -- full-width investigation table (always visible) --------------------------------------

function currentTableStatus() {
  const st = filters.status || [];
  if (st.length === 1 && st[0] === 'open') return 'open';
  if (st.length === 1 && st[0] === 'anomaly') return 'anomaly';
  return 'all';
}

function setTableStatus(mode) {
  const next = { ...filters };
  if (mode === 'all') delete next.status;
  else next.status = [mode];
  setFilters(next);
}

function investigationTable(rows, anomCountPool) {
  const rewrites = countCacheRewrites(rows);
  const maxQuota = Math.max(0.1, ...rows.map((s) => Number(s.quota_share_pct) || 0));
  const mode = currentTableStatus();

  return h('section', { class: 'panel co-inv-table' },
    h('div', { class: 'co-inv-head' },
      h('div', { class: 'co-inv-title' },
        h('h2', { text: tr('usage.table_title') }),
        h('span', { class: 'co-inv-count', text: tn('ss.n_sessions', rows.length) }),
        h('span', { class: 'co-inv-sort', text: tp('usage.table_sort_by', { metric: tr(`usage.metric_${metric}`) }) }),
        rewrites.count ? h('span', {
          class: 'co-rewrite-count',
          title: tp('usage.cache_rewrite_count_tip', { write: fmtUsage(rewrites.cacheWrite) }),
          text: tn('usage.cache_rewrite_count', rewrites.count),
        }) : null),
      h('div', { class: 'co-inv-right' },
        h('span', { class: 'co-split-legend' },
          h('span', null, h('i', { class: 'co-seg-in' }), tr('usage.legend_in')),
          h('span', null, h('i', { class: 'co-seg-out' }), tr('usage.legend_out')),
          h('span', null, h('i', { class: 'co-seg-cache' }), tr('usage.legend_cache'))),
        choiceChips([
          ['all', tr('usage.show_all')],
          ['open', tr('usage.show_open')],
          ['anomaly', tr('usage.show_anomalies'), anomCountPool || null],
        ], mode, setTableStatus, tr('usage.show')))),
    h('div', { class: 'co-inv-body' },
      h('div', { class: 'co-inv-cols', role: 'row' },
        h('span', { text: tr('usage.col_who') }),
        h('span', { text: tr('usage.col_model_tier') }),
        h('span', { text: tr('usage.col_quota') }),
        h('span', { text: tr('usage.col_split') }),
        h('span', { class: 'ta-r', text: tr('usage.col_req_ctx') }),
        h('span', { text: tr('usage.col_signals') }),
        h('span', { class: 'ta-r', text: tr('usage.col_state') }),
        h('span')),
      rows.slice(0, LIMIT).map((s) => investigationRow(s, maxQuota)),
      rows.length > LIMIT ? h('div', { class: 'co-more', text: tp('usage.more_rows', { n: rows.length - LIMIT }) }) : null));
}

function investigationRow(s, maxQuota) {
  const name = sessionTitle(s);
  const splitPrice = apiPriceSplit(s);
  const rewrite = cacheRewriteBadge(cacheRewriteSignal(s));
  const anoms = sessionAnomalies(s);
  const hasAnom = anoms.length > 0;
  const bars = tokenSplitBars(s);

  const modelTag = modelBadge(baseModel(s.model),
    sessionReasoningSummary(s) ? { level: sessionReasoningSummary(s), source: 'metric' } : null, null);
  const levelLabel = launchLevelLabel(sessionLaunchLevel(s));
  const levelTag = levelLabel
    ? h('span', { class: 'tag co-level', title: tp('usage.launch_level_tip', { level: levelLabel }), text: levelLabel })
    : null;

  const hasQ = s.quota_share_pct != null && Number.isFinite(Number(s.quota_share_pct));
  const qVal = hasQ ? Number(s.quota_share_pct) : 0;
  const qPctBar = hasQ ? Math.max(4, Math.min(100, Math.round((qVal / maxQuota) * 100))) : 0;
  const qTone = hasQ && qVal >= 5 ? 'is-bad' : (hasQ && qVal >= 2 ? 'is-warn' : 'is-open');

  const ctx = s.context_nature === 'cumulative' ? 0 : Number(s.context_used) || 0;
  const ctxHigh = isHighContextSession(s);
  const priceTip = splitPrice ? `≈ ${fmtUsd(splitPrice.totalUsd)} (${tp('usage.api_rate_tip', { date: DATE_PRICES })})` : null;

  const signalNodes = [];
  for (const a of anoms) {
    if (a.kind === 'zero_msg') {
      const z = /** @type {{ requests?: number, tokens?: number }} */ (a);
      signalNodes.push(h('span', {
        class: 'co-sig is-bad',
        title: tp('usage.sig_zero_msg_tip', { req: formatInteger(z.requests), tok: fmtUsage(z.tokens) }),
        text: tr('usage.sig_zero_msg'),
      }));
    } else if (a.kind === 'high_ctx') {
      const hc = /** @type {{ contextUsed?: number }} */ (a);
      signalNodes.push(h('span', {
        class: 'co-sig is-warn',
        title: tp('usage.sig_high_ctx_tip', { ctx: fmtUsage(hc.contextUsed) }),
        text: tr('usage.sig_high_ctx'),
      }));
    }
  }
  if (rewrite) signalNodes.push(h('span', { class: 'co-rewrite-badge', title: rewrite.tip, text: rewrite.label }));
  const coldBadge = renderColdReloadBadge(s);
  if (coldBadge) signalNodes.push(coldBadge);

  const addrFull = formatAgentAddress(s, { shortModel: false });
  const addrCompact = formatAgentAddress(s, { includeModel: false, includeId: false });

  return h('div', { class: `co-inv-row${s.open ? '' : ' fermee'}${hasAnom ? ' has-anom' : ''}`, role: 'row' },
    // 1. Session · Repo · Thread
    h('div', { class: 'co-who' },
      h('a', { class: 'co-name', href: `/sessions#s${s.id}`, title: addrFull || name, text: name }),
      h('span', { class: 'co-who-meta' },
        h('span', { class: 'co-sub', text: addrCompact ? `${s.repository || '—'} · ${addrCompact}` : (s.repository || '—') }),
        s.thread_subject ? h('a', {
          class: 'co-thread-inline', href: `/threads/${s.thread_id}`,
          title: tp('usage.open_thread', { sujet: s.thread_subject }),
          text: `#${s.thread_id} ${s.thread_subject}`,
        }) : null,
        h('span', { class: 'co-sub', text: tp('usage.num', { id: s.id }) }))),
    // 2. Model & Tier
    h('span', { class: 'co-model' }, modelTag || levelTag ? [modelTag, levelTag] : h('span', { class: 'co-nc', text: '—' })),
    // 3. Estimated quota share
    h('div', { class: 'co-qcell', title: priceTip },
      hasQ ? [
        h('div', { class: 'co-qcell-top' },
          h('b', { class: `co-qval ${qTone}`, text: `~${formatMetricValue(qVal, 'quota')}` }),
          h('small', { text: tr('usage.est_short') })),
        h('span', { class: 'co-qbar' }, h('i', { class: qTone, style: `width:${qPctBar}%` })),
      ] : h('span', { class: 'co-nc', text: '—' })),
    // 4. In / Out / Cache split mini-bar
    h('div', { class: 'co-split-cell', title: priceTip },
      h('span', { class: 'co-split-bar' },
        bars.inPct ? h('i', { class: 'co-seg-in', style: `width:${bars.inPct}%` }) : null,
        bars.outPct ? h('i', { class: 'co-seg-out', style: `width:${bars.outPct}%` }) : null,
        bars.cachePct ? h('i', { class: 'co-seg-cache', style: `width:${bars.cachePct}%` }) : null),
      h('span', { class: 'co-split-txt' },
        h('b', { text: `${fmtUsage(bars.activeIn)} in` }),
        ' · ',
        h('b', { text: `${fmtUsage(bars.out)} out` }),
        bars.cacheRead ? ` · ${fmtUsage(bars.cacheRead)} cache` : '')),
    // 5. Req · Peak ctx
    h('div', { class: 'co-req-cell' },
      h('b', { class: (s.requests || 0) >= HIGH_REQUEST_THRESHOLD ? 'is-bad' : null, text: callsReported(s) ? (s.requests ? `${formatInteger(s.requests)} req` : '—') : tr('usage.calls_not_measured') }),
      ctx > 0 ? h('small', { class: ctxHigh ? 'is-warn' : null, text: tp('usage.ctx_peak', { ctx: fmtUsage(ctx) }) }) : null),
    // 6. Signals
    h('div', { class: 'co-sigs' }, signalNodes.length ? signalNodes : h('span', { class: 'co-nc', text: '—' })),
    // 7. State
    h('span', { class: 'co-state' }, s.open
      ? h('span', { class: 'co-open', text: tr('usage.state_open') })
      : h('span', { class: 'co-end', title: s.ended_at || null, text: tr('usage.state_ended', { ago: ago(s.ended_at) }) })),
    // 8. Session actions menu
    h('span', { class: 'co-c-menu' },
      menuButton(doSessionName({ role: s.role, code: s.code, repo: s.repository, agent_type: s.agent_type || s.tool }),
        () => actionsList({ id: s.id, ended_at: s.open ? null : (s.ended_at || ''), role: s.role }))));
}

function secondaryRings(rows) {
  return h('details', {
    class: 'co-more-rings',
    open: ringsOpen,
    ontoggle: (ev) => { ringsOpen = ev.currentTarget.open; render(); },
  },
  h('summary', { class: 'co-more-rings-sum' },
    h('span', { text: tr('usage.more_rings_toggle') }),
    h('i', { class: 'fb-caret', 'aria-hidden': 'true' })),
  ringsOpen ? [
    renderUsageRings({ rows, dimsList: dims(), filters, slotsFor, onToggleFilter: setFilters }),
    h('p', { class: 'co-note', text: tr('usage.note') }),
  ] : null);
}

// -- session actions strip ----------------------------------------------------------------

function openStrip(el) { stripEl = el; render(); el.focusGeste(); }
function closeStrip() { stripEl = null; render(); }
function reread() { forgetSessions(); loadUsage(true); }

async function actionsList(s0) {
  let s = s0;
  try { s = (await readSessions()).parId.get(s0.id) || s0; } catch (e) { s = s0; }
  return {
    titre: s.ended_at ? tp('ss.menu_ended', { nom: doSessionName(s) }) : tp('ss.menu_open', { nom: doSessionName(s) }),
    items: sessionItems(s, {
      ouvrirFil: () => openThreadWith(s),
      ajouterAFil: () => openStrip(threadAAddStrip(s, { fermer: closeStrip, apres: reread })),
      relayer: () => openStrip(handoffStrip(s, { fermer: closeStrip, apres: reread })),
      passation: s.handoff ? () => openStrip(handoffNoteStrip(s, { fermer: closeStrip })) : null,
      renommer: s.code ? () => openStrip(renameStrip(s, { fermer: closeStrip, apres: reread })) : null,
      terminer: () => openStrip(terminateStrip([s], { fermer: closeStrip, apres: () => reread() })),
    }),
  };
}
