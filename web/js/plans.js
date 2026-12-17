/*
 * Odea v2 — the user's interface, plans.js:
 * the collapsible AI plan ribbon below the header navigation: one compact card per provider,
 * ordered by billing hierarchy (`Local -> Free -> Paid`, carrying the most 7-day token work
 * first within each tier, explicit backup and manual-only accounts after). Urgency is conveyed
 * by color, border emphasis and reset countdown rather than position, keeping every
 * subscription in a stable place.
 *
 * Tile and chip rendering live in `plans-tiles.js`; detail popovers and 7-day / daily SVG
 * curves live in `plans-popover.js`; shared formatters and keys live in `plans-shared.js`.
 *
 * Data: GET /api/v3/ui/quotas, GET /api/v3/activity/history and GET /api/v3/ui/model-selection
 * (for the manual-only flags), fetched in parallel every minute while the tab is visible;
 * GET /api/v3/ui/quotas/history and /forecast are read on demand, only while a detail
 * sheet is open. One button at the right of the ribbon opens the
 * "Levels" panel (levels-panel.js), whose own view is read only while it is open.
 *
 * Native ES module, no build tool; started by app.js on unlock (`showApp`), nothing at
 * module load.
 */

import { $, api, clear, h } from './core.js';
import { registerPoll } from './poll.js';
import { unfilteredPath } from './context-filter-pure.js';
import { REQUEST_HIST_MIN, SINCE_HIST_MIN, WEEK_MIN, SLICES_WEEK,
         weekCreditBurn, scopeCreditCurves, windowBurn, blockState, shownWindows, shortWindow,
         tokensByProvider, windowSerie, prevails, mainScope, normalizeScope,
         readPlansFolded, writePlansFolded, readFoldedGroups, writeFoldedGroups,
         accountLiveUsage, ribbonGroupSummary, weeklyTokenTotal, isBackupProvider,
         providerBillingTier, providerHasMeter, ribbonDisplayName, ribbonTierLabel,
         isManualOnlyProvider, isSuspendedProvider, ribbonAccounts, ribbonKeepsAccount,
         bareLocalEntry, bareSuspendedEntry, bareUnmeasuredEntry,
         isRequestQuota, quotaPercent, dailyRequestSeries, longestQuota,
         levelTier, isShortWindowTension, partitionProviderQuotas,
         orderProvidersByImportance } from './plan-metering.js';
import { mergeAccountDetails } from './subscription-models-pure.js';
import { byPressure, forecastOf, forecastSentence, periodBurn } from './quota-forecast-pure.js';
import { renderLevelsPanel } from './levels-panel.js';
import { currentAppLanguage, tp } from './i18n-pure.js';
import { ribbonOverflowState, stableSnapshot } from './account-quota-pure.js';
import { MONTH_WINDOWS, UI_ENTRY_KEYS, chevronSvg, compactDue, entryKey,
         tagLabel } from './plans-shared.js';
import { renderCard, renderChip, renderGroupHead, renderLocal, renderSuspended,
         renderUnmeasured } from './plans-tiles.js';
import { positionPopover, renderDetailPopover } from './plans-popover.js';

const POLL_MS = 60000;

let timer = null;
let histLast = null;
let actLast = null;
let selLast = null;
let forecastLast = null;
let accountsLast = null;
let detailAccountsLast = [];
let panelLast = null;     // the last view of the levels panel
let panelFailed = false;  // its last read failed, and nothing was read before
let openProvider = null;
let levelsOpen = false;
let folded = false;
let foldedGroups = new Set();
let wired = false;
let lastDraw = null; let lastRibbonSnap = null;

/**
 * Display name for the header ribbon (delegates to the pure `ribbonDisplayName` helper).
 */
function displayName(c) {
  return ribbonDisplayName(c, accountsLast || []);
}

/** Picks the account in `cs` carrying the freshest measure for `(scope, win)`. */
function windowAccount(cs, win, scope = null) {
  const want = scope == null ? null : normalizeScope(scope);
  let best = null;
  for (const c of cs) for (const q of c.quotas || []) {
    if (q.window !== win) continue;
    if (want !== null && normalizeScope(q.scope) !== want) continue;
    if (prevails(q, best && best.quota)) best = { compte: c, quota: q };
  }
  return best;
}

/** Builds the display model of one provider from its accounts, quota history and 7-day usage. */
function buildProviderModel(cs, hist, usage, manualOnlyIds, nowMs) {
  const { qs, montrees: shown, groupes: groups, fraiche: fresh } = shownWindows(cs, nowMs);
  if (!qs.length) return null;
  const prov = cs[0].provider;
  const name = displayName(cs[0]);
  const { ageS, perimee: stale, cause, causeDetail, quotaUnreadable, degrade, lastObserved } = blockState(cs, nowMs);
  // Partition into primary long window, optional primary 5 h short rail, and secondary
  // pools. The primary long window always drives the headline percentage, 6 px bar, tile
  // tint, and detail popover global status; the 5 h rail alerts independently at >= 85%
  // without tinting the long window; secondary pools never tint the tile.
  const explicitPrimaryScope = cs.map((c) => c && c.primary_scope)
    .find((s) => s != null && String(s).trim() !== '') ?? null;
  const partition = partitionProviderQuotas(groups, explicitPrimaryScope);
  const orderedGroups = partition.primaryGroup
    ? [partition.primaryGroup, ...partition.secondaryPools]
    : groups;
  const longWindow = partition.longWindow || longestQuota(shown) || shown[0];
  const longPct = quotaPercent(longWindow);
  const longState = levelTier(longWindow, degrade, nowMs);
  const longResetShort = longWindow ? compactDue(longWindow.resets_at, nowMs) : null;
  const longWindowTag = longWindow ? tagLabel(longWindow.window) : '';

  const shortWin = partition.shortWindow;
  const shortPct = shortWin ? quotaPercent(shortWin) : null;
  const shortState = shortWin ? levelTier(shortWin, degrade, nowMs) : null;
  const shortResetShort = shortWin ? compactDue(shortWin.resets_at, nowMs) : null;
  const shortTension = isShortWindowTension(shortWin, degrade);

  const state = longState;
  const longest = longWindow;
  const longestPct = longPct;
  const longestState = longState;
  const longestResetShort = longResetShort;

  const trendScope = partition.primaryScope || mainScope(cs, nowMs);
  const win = shortWindow(cs, nowMs, trendScope);
  const ctend = win && windowAccount(cs, win, trendScope);
  const seriesEntry = windowSerie(ctend && ctend.compte, hist, win, nowMs, REQUEST_HIST_MIN, trendScope);
  const deltas = degrade ? [] : [
    [windowBurn(seriesEntry, nowMs, 30), '30 min'],
    [windowBurn(seriesEntry, nowMs, 60), '1 h'],
    [windowBurn(seriesEntry, nowMs, SINCE_HIST_MIN), '24 h'],
  ].filter(([d]) => d != null);

  const tokens = usage && usage.get(prov);
  const tokens7d = weeklyTokenTotal(tokens);
  // The 7-day curve reads the credit burned on the longest window; a daily request-counted
  // quota draws today's progression against its daily limit instead.
  const accountIds = cs.map((c) => c.id);
  // That of a limit longer than a week goes from the start of its period, once the forecasts
  // are read.
  const longestAccount = longest && cs.find((c) => (c.quotas || []).includes(longest));
  const longestEntry = longestAccount && forecastOf(forecastLast, longestAccount.id, longest.scope, longest.window);
  const monthly = longestEntry ? longestEntry.starts_at != null : !!longest && MONTH_WINDOWS.has(longest.window);
  const isDailyRequests = !!(longest && isRequestQuota(longest) && (longest.window === 'day' || longest.window === 'jour'));
  const curved = !isDailyRequests && longest && longest.unit !== 'amount';
  const period = curved && monthly ? periodBurn(longestEntry, longest, nowMs) : null;
  const credit = !curved ? null
    : monthly ? period && period.points : weekCreditBurn(accountIds, hist, longest.window, nowMs);
  // The detail sheet of a multi-scope subscription draws one curve per scope, each on its
  // own scale; the banner keeps the single merged curve (the most loaded bucket).
  const creditScopes = credit && !monthly && orderedGroups.length > 1
    ? scopeCreditCurves(orderedGroups.map((g) => g.scope ?? ''), accountIds, hist, longest.window, nowMs)
    : null;
  const dayRequests = isDailyRequests && !degrade
    ? dailyRequestSeries(accountIds, hist, nowMs, longest.limit || undefined)
    : null;
  // Where each scope is heading before its reset (the server's forecast).
  const forecasts = degrade ? [] : scopeForecasts(orderedGroups, cs, nowMs);
  const billingTier = providerBillingTier(cs);
  const backup = isBackupProvider(cs);
  const manualOnly = isManualOnlyProvider(cs, manualOnlyIds);
  const suspended = isSuspendedProvider(cs);
  const plan = cs.map((c) => c.plan).find(Boolean) || null;
  const fullLabel = cs.map((c) => c.label || c.provider_label || c.provider).join(' + ');

  return {
    provider: prov,
    name,
    plan,
    fullLabel,
    billingTier,
    backup,
    manualOnly,
    suspended,
    tokens7d,
    cs,
    qs,
    shown,
    groups: orderedGroups,
    primaryGroup: partition.primaryGroup,
    secondaryPools: partition.secondaryPools,
    secondaryCount: partition.secondaryPools.length,
    fresh,
    binding: longWindow,
    bindingPct: longPct,
    longWindow,
    longPct,
    longState,
    longResetShort,
    longWindowTag,
    shortWindow: shortWin,
    shortPct,
    shortState,
    shortResetShort,
    shortTension,
    longest,
    longestPct,
    longestState,
    longestResetShort,
    state,
    ageS,
    stale,
    cause,
    causeDetail,
    quotaUnreadable,
    degrade,
    lastObserved,
    credit,
    creditScopes,
    dayRequests,
    period,
    forecasts,
    deltas,
  };
}

/** The forecast of each scope, on its most pressing window: `[{ scope, text, sub }]`. */
function scopeForecasts(groups, cs, nowMs) {
  const out = [];
  for (const g of groups) {
    let worst = null;
    for (const q of g.quotas) {
      const account = cs.find((c) => (c.quotas || []).includes(q));
      const entry = account && forecastOf(forecastLast, account.id, q.scope, q.window);
      const seen = { q, forecast: entry && entry.forecast, startsAt: entry && entry.starts_at, pct: Number(q.utilization) };
      if (!worst || byPressure(seen, worst) < 0) worst = seen;
    }
    const said = worst && forecastSentence(worst.forecast, worst.q.resets_at, nowMs, worst.startsAt);
    if (said) out.push({ scope: g.scope, ...said });
  }
  return out;
}

/**
 * Whether an entry of the ribbon has a detail sheet to open: a measured one, suspended or
 * not. Not what nothing measures, nor a suspended provider without a window.
 */
const hasSheet = (item) => !item.unmeasured && !item.bare;

/** Keeps the strip wrap's overflow marks (fade edges, scroll buttons) in step with its real scroll position. */
function syncRibbonOverflow(wrap, track, btnL, btnR) {
  const s = ribbonOverflowState(track);
  wrap.dataset.overflowLeft = String(s.canScrollLeft);
  wrap.dataset.overflowRight = String(s.canScrollRight);
  btnL.disabled = !s.canScrollLeft; btnR.disabled = !s.canScrollRight;
}

function renderRibbon(el, ordered, nowMs) {
  el.classList.add('pl-host');
  el.classList.toggle('is-folded', folded);
  const prevScroll = el.querySelector('.pl-track')?.scrollLeft; clear(el);
  if (!ordered.length) {
    el.hidden = true;
    return;
  }

  const track = h('div', { class: 'pl-track', role: 'region', 'aria-label': tp('forfaits.ribbon_aria') });
  let activeAnchor = null;
  let activeItem = null;
  let separatedBackup = false;
  let separatedManual = false;
  // Tier and group marks cover every active (non-suspended) account, measured or not; suspended stay outside, last.
  const inGroup = (i) => !i.suspended;
  const hasPrimary = ordered.some((i) => inGroup(i) && !i.backup && !i.manualOnly);
  const hasNonManual = ordered.some((i) => inGroup(i) && !i.manualOnly);
  const primaryTiers = new Set(
    ordered.filter((i) => inGroup(i) && !i.backup && !i.manualOnly).map((i) => i.billingTier || 'paid'),
  );
  const tierItemsMap = new Map();
  for (const item of ordered) {
    if (inGroup(item) && !item.backup && !item.manualOnly) {
      const t = item.billingTier || 'paid';
      const arr = tierItemsMap.get(t) || [];
      arr.push(item);
      tierItemsMap.set(t, arr);
    }
  }
  const showTierTags = primaryTiers.size > 1;
  let currentTier = null;
  const closeAll = () => {
    openProvider = null;
    levelsOpen = false;
    if (lastDraw) lastDraw();
  };
  const toggleGroup = (tier) => (ev) => {
    ev.stopPropagation();
    if (foldedGroups.has(tier)) foldedGroups.delete(tier);
    else foldedGroups.add(tier);
    writeFoldedGroups(globalThis.localStorage, foldedGroups);
    if (openProvider && foldedGroups.has(tier)) {
      const hidden = tierItemsMap.get(tier) || [];
      if (hidden.some((i) => entryKey(i) === openProvider)) openProvider = null;
    }
    lastRibbonSnap = null;
    drawRibbon();
  };

  for (const item of ordered) {
    const isPrimaryTierItem = inGroup(item) && !item.backup && !item.manualOnly;
    if (showTierTags && isPrimaryTierItem) {
      const tier = item.billingTier || 'paid';
      if (tier !== currentTier) {
        if (currentTier !== null) track.appendChild(h('div', { class: 'pl-sep', 'aria-hidden': 'true' }));
        currentTier = tier;
        const tItems = tierItemsMap.get(tier) || [];
        track.appendChild(renderGroupHead({
          tier,
          label: ribbonTierLabel(tier),
          summary: ribbonGroupSummary(tItems, nowMs),
          collapsed: foldedGroups.has(tier),
          folded,
          onToggle: toggleGroup(tier),
        }));
      }
      if (foldedGroups.has(tier)) continue;
    }
    if (inGroup(item) && !item.manualOnly && item.backup && hasPrimary && !separatedBackup) {
      separatedBackup = true;
      track.appendChild(h('div', { class: 'pl-sep', 'aria-hidden': 'true' }));
      track.appendChild(h('span', { class: 'pl-group-tag', text: tp('forfaits.backup_tag') }));
    }
    if (inGroup(item) && item.manualOnly && hasNonManual && !separatedManual) {
      separatedManual = true;
      track.appendChild(h('div', { class: 'pl-sep', 'aria-hidden': 'true' }));
      track.appendChild(h('span', { class: 'pl-group-tag', text: tp('forfaits.manual_tag') }));
    }
    const key = entryKey(item);
    const expanded = openProvider === key;
    const onToggle = (ev) => {
      ev.stopPropagation();
      openProvider = openProvider === key ? null : key;
      levelsOpen = false;
      if (openProvider) readPopoverDetails(); if (lastDraw) lastDraw();
    };
    const node = item.suspended ? renderSuspended(item, expanded, onToggle, folded)
      : item.local ? renderLocal(item, folded, closeAll)
        : item.unmeasured ? renderUnmeasured(item, folded, closeAll)
          : folded ? renderChip(item, expanded, onToggle) : renderCard(item, expanded, onToggle);
    if (expanded && hasSheet(item)) {
      activeAnchor = node;
      activeItem = item;
    }
    track.appendChild(node);
  }

  // Discreet scroll buttons around the strip: at 1440px the cards overflow, these (and the fade marks) keep the tail reachable.
  const scrollBtn = (dir) => h('button', {
    class: `pl-scroll-btn ${dir}`, type: 'button', 'data-dir': dir,
    'aria-label': tp(dir === 'left' ? 'forfaits.scroll_left_aria' : 'forfaits.scroll_right_aria'),
    onclick: (ev) => { ev.stopPropagation(); track.scrollBy({ left: track.clientWidth * .8 * (dir === 'left' ? -1 : 1), behavior: 'smooth' }); },
  }, chevronSvg(false));
  const btnL = scrollBtn('left'); const btnR = scrollBtn('right');
  const wrap = h('div', { class: 'pl-track-wrap' }, btnL, track, btnR);
  track.addEventListener('scroll', () => syncRibbonOverflow(wrap, track, btnL, btnR), { passive: true }); requestAnimationFrame(() => syncRibbonOverflow(wrap, track, btnL, btnR));

  const foldLabel = folded ? tp('forfaits.unfold') : tp('forfaits.fold');
  const foldBtn = h('button', {
    class: 'pl-fold-btn', type: 'button', 'aria-expanded': folded ? 'false' : 'true',
    'aria-label': foldLabel, title: foldLabel,
    onclick: (ev) => { ev.stopPropagation(); folded = !folded; writePlansFolded(globalThis.localStorage, folded); if (lastDraw) lastDraw(); },
  }, chevronSvg(!folded));

  // The "Intelligence levels" summary button (hidden without the arbitration view — nothing invented).
  const levelsKnown = Object.keys((selLast && selLast.levels) || {}).length > 0;
  const levelsBtn = levelsKnown ? h('button', {
    class: 'pl-levels-btn', type: 'button', 'aria-haspopup': 'dialog',
    'aria-expanded': levelsOpen ? 'true' : 'false',
    'aria-label': tp('forfaits.levels_btn_aria'), title: tp('forfaits.levels_btn_aria'),
    onclick: (ev) => { ev.stopPropagation(); openProvider = null; levelsOpen = !levelsOpen; if (levelsOpen) readLevelsPanel(); if (lastDraw) lastDraw(); },
  }, tp('forfaits.levels_btn')) : null;

  el.appendChild(h('div', { class: 'pl-bar' }, wrap, levelsBtn, foldBtn));

  if (activeItem) {
    const pop = renderDetailPopover(activeItem, nowMs, () => {
      openProvider = null;
      if (lastDraw) lastDraw();
    });
    el.appendChild(pop);
    requestAnimationFrame(() => positionPopover(pop, el, activeAnchor));
  }
  if (levelsOpen && levelsBtn) {
    // Keyed by provider, and by account id when known, so several accounts of one provider
    // keep their own ribbon names; a later same-provider entry never overwrites the first.
    const names = new Map();
    for (const i of ordered) {
      if (!names.has(i.provider)) names.set(i.provider, i.name);
      const id = i.cs && i.cs[0] && i.cs[0].id;
      if (id != null && !names.has(id)) names.set(id, i.name);
    }
    const pop = renderLevelsPanel(panelLast, names, () => {
      levelsOpen = false;
      if (lastDraw) lastDraw();
    }, panelFailed, accountsLast || []);
    el.appendChild(pop);
    requestAnimationFrame(() => positionPopover(pop, el, levelsBtn));
  }
  if (prevScroll != null) track.scrollLeft = prevScroll; el.hidden = false;
}

function wireInteractions() {
  if (wired) return;
  wired = true;
  document.addEventListener('click', (ev) => {
    if ((openProvider || levelsOpen) && !ev.target.closest('#forfaits')) {
      openProvider = null;
      levelsOpen = false;
      if (lastDraw) lastDraw();
    }
  });
  document.addEventListener('keydown', (ev) => {
    if (ev.key !== 'Escape' || (!openProvider && !levelsOpen)) return;
    const target = openProvider ? $(`#forfaits [data-provider="${openProvider}"]`) : $('.pl-levels-btn', $('#forfaits') || document);
    openProvider = null;
    levelsOpen = false;
    if (lastDraw) lastDraw();
    if (target) target.focus();
  });
  window.addEventListener('odea:lang', () => { if (lastDraw) drawRibbon(); });
  globalThis.addEventListener('resize', () => {
    const host = $('#forfaits');
    const wrap = host && $('.pl-track-wrap', host);
    const track = host && $('.pl-track', host);
    const btnL = wrap && wrap.querySelector('[data-dir="left"]'); const btnR = wrap && wrap.querySelector('[data-dir="right"]');
    if (wrap && track && btnL && btnR) syncRibbonOverflow(wrap, track, btnL, btnR);
    if (!openProvider && !levelsOpen) return;
    const pop = host && $('.pl-pop', host);
    const anchor = host && (openProvider
      ? $(`[data-provider="${openProvider}"]`, host) : $('.pl-levels-btn', host));
    if (pop && anchor) positionPopover(pop, host, anchor);
  });
}

/** Reads the view of the levels panel; a failed read keeps the last one shown. */
async function readLevelsPanel() {
  try {
    panelLast = await api('GET', '/api/v3/ui/model-selection/panel');
    panelFailed = false;
  } catch (e) { panelFailed = !panelLast; }
  if (levelsOpen && lastDraw) lastDraw();
}

async function refresh() {
  if (levelsOpen) readLevelsPanel();
  if (openProvider) readPopoverDetails();
  const [qRes, aRes, sRes, dRes] = await Promise.allSettled([
    api('GET', '/api/v3/ui/quotas'),
    // Plan metering covers the whole account: never filtered.
    api('GET', unfilteredPath(`/api/v3/activity/history?since=${WEEK_MIN}&step=60`)),
    api('GET', '/api/v3/ui/model-selection'),
    api('GET', '/api/v3/ui/tool-accounts'),
  ]);
  if (qRes.status !== 'fulfilled') return;
  accountsLast = qRes.value.tool_accounts || [];
  if (aRes.status === 'fulfilled') actLast = aRes.value;
  if (sRes.status === 'fulfilled') selLast = sRes.value;
  if (dRes.status === 'fulfilled') detailAccountsLast = (dRes.value && (dRes.value.tool_accounts || dRes.value.items)) || [];
  drawRibbon();
}

/** Reads the history and forecasts the open sheet shows, on demand only. */
async function readPopoverDetails() {
  const [hRes, fRes] = await Promise.allSettled([api('GET', `/api/v3/ui/quotas/history?since=${WEEK_MIN}`), api('GET', '/api/v3/ui/quotas/forecast')]);
  if (hRes.status === 'fulfilled') histLast = hRes.value; if (fRes.status === 'fulfilled') forecastLast = fRes.value;
  drawRibbon();
}

/** Draws the ribbon from the last reads. */
function drawRibbon() {
  const usage = tokensByProvider(actLast, SLICES_WEEK);
  const manualOnlyIds = new Set(
    ((selLast && selLast.tool_accounts) || [])
      .filter((a) => a && a.manual_only === true)
      .filter((a) => a.id != null)
      .map((a) => a.id),
  );
  const el = $('#forfaits');
  if (!el) return;
  const snap = stableSnapshot([accountsLast, histLast, actLast, selLast, forecastLast, detailAccountsLast, folded, [...foldedGroups].sort(), openProvider, levelsOpen, currentAppLanguage()]);
  if (snap === lastRibbonSnap) return; lastRibbonSnap = snap;

  // Unbound orphan rows of a provider with a real machine-bound account are dropped first
  // (#526, same rule as the Subscriptions screen), so their stale windows never feed a tile.
  const mergedAccounts = ribbonAccounts(mergeAccountDetails(accountsLast, detailAccountsLast));
  const providers = new Map();
  for (const c of mergedAccounts) {
    if (!ribbonKeepsAccount(c)) continue;
    const groupKey = `${c.provider}:${c.id}`;
    const list = providers.get(groupKey) || [];
    list.push(c);
    providers.set(groupKey, list);
  }
  const nowMs = Date.now();
  // No quota window: live local readiness when local, struck-through when suspended, else
  // the sober entry of a connected account nothing measures. A provider whose rows all come
  // from refusals (`out_of_credit`, #910) has no meter: it never gets a gauge nor a window,
  // only the sober entry, with its next try while a backoff runs.
  const models = [...providers.values()].map((cs) => {
    const item = (providerHasMeter(cs)
        ? buildProviderModel(cs, histLast, usage, manualOnlyIds, nowMs)
        : null)
      || bareLocalEntry(cs, displayName(cs[0]), manualOnlyIds)
      || bareSuspendedEntry(cs, displayName(cs[0]))
      || bareUnmeasuredEntry(cs, displayName(cs[0]), manualOnlyIds);
    if (item) {
      const live = accountLiveUsage(cs, nowMs);
      if (live.usage24h) item.usage24h = live.usage24h;
      if (live.usage7d) item.usage7d = live.usage7d;
      if (live.retry) item.retry = live.retry;
      UI_ENTRY_KEYS.set(item, cs[0].id == null ? cs[0].provider : `${cs[0].provider}:${cs[0].id}`);
    }
    return item;
  }).filter(Boolean);
  const ordered = orderProvidersByImportance(models);
  // A provider left without a sheet (nothing measures it anymore, or it is struck through
  // without a window) closes the open one: there would be nothing to show.
  if (openProvider && !ordered.some((m) => entryKey(m) === openProvider && hasSheet(m))) openProvider = null;

  lastDraw = () => renderRibbon(el, ordered, Date.now());
  lastDraw();

  const copy = $('#forfaits-conso');
  if (copy) {
    clear(copy);
    copy.hidden = true;
  }
}

/** Triggers an immediate refresh of the header quota ribbon (e.g. after toggling manual-only). */
export function refreshPlans() {
  return refresh();
}

/**
 * Started by app.js on unlock (`showApp`): reads the device's persisted fold preference,
 * wires dismiss handlers, performs the first read, then refreshes every minute while visible.
 */
export function startPlans() {
  folded = readPlansFolded(globalThis.localStorage);
  foldedGroups = readFoldedGroups(globalThis.localStorage);
  wireInteractions();
  if (timer) return;
  refresh();
  timer = registerPoll('plans', () => { refresh(); }, {
    intervalMs: POLL_MS,
    sse: 'keep',
    respectHidden: true,
  });
}
