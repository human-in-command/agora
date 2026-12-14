/*
 * Agora v2 — usage-panels.js:
 * Consumption screen visual panels: left subscription quota sidebar (`computeSubscriptions`,
 * `renderUsageSide`), summary KPI figures (`partialBadge`, `renderUsageFigures`), and
 * breakdown ring charts (`renderUsageRings`).
 *
 * Native ES module, no build tool; leaf module imported by `usage.js`.
 */

import { tp } from './i18n-pure.js';
import { formatPercent } from './formats-pure.js';
import { ago, clear, h, modelLabel } from './core.js';
import { cachedShares, expandByReasoning, fmtPart, fmtUsage, fmtUsd, groupRows,
  partialPriceBadge, pieArcs, pieShares, priceSummary, sumRows } from './usage-pure.js';
import { toggleValue } from './filter-bar-pure.js';
import { forecastSentence, quotaCards, quotaCurve, recentPace, resetMoment } from './quota-forecast-pure.js';
import { levelTier, scopeLabel, shownWindows, STALE_S } from './plan-metering.js';
import { quotaChart, ringChart } from './charts.js';
import { providerName } from './outils.js';
import { DATE_PRICES } from './api-prices.js';
import { t as tr } from './i18n.js';

// -- the subscriptions: will it last? -----------------------------------------------------

const isStale = (at) => !at || Date.now() - Date.parse(at) > STALE_S * 1000;

/** The subscriptions, then what consumed without one: `[{ key (its provider), cards, tokens }]`. */
export function computeSubscriptions(quotas, consumingRows) {
  const cards = quotas
    ? quotaCards(quotas.accounts.map((a) => ({ ...a, quotas: shownWindows([a]).qs })), quotas.forecasts, isStale)
    : [];
  const used = new Map(groupRows(consumingRows, (s) => s.provider).map((g) => [g.key, g.tokens]));
  return [...new Set([...cards.map((c) => c.account.provider), ...used.keys()])].map((key) => ({
    key,
    cards: cards.filter((c) => c.account.provider === key),
    tokens: used.get(key) || 0,
  }));
}

const percent = (pct) => formatPercent(pct > 0 && pct < 10 ? pct : Math.round(pct), pct > 0 && pct < 10 ? 1 : 0);
const verdictOf = (card) => (card && !card.stale
  ? forecastSentence(card.forecast, card.resetsAt, Date.now(), card.startsAt, { reset: false }) : null);

const WINDOW_KEY = { '5h': 'machines.window_5h', week: 'machines.week', semaine: 'machines.week',
  cycle: 'machines.month', month: 'machines.month', day: 'machines.window_day', jour: 'machines.window_day' };
const windowName = (w) => (WINDOW_KEY[w] ? tp(WINDOW_KEY[w]) : w);

/** One color per limit: that of its verdict, or else that of its level. */
function toneOf(card) {
  const verdict = verdictOf(card);
  if (verdict) return `tone-${verdict.tone}`;
  return { crit: 'tone-bad', blocked: 'tone-bad', warn: 'tone-warn', warm: 'tone-warn' }[levelTier({ utilization: card.pct }, card.stale)] || '';
}

/** A limit: its level, what follows, its curve and its reset; `open`, its margin, its pace and what is left too. */
function sheet(card, name, open, quotas) {
  const nowMs = Date.now();
  const verdict = verdictOf(card);
  const curve = card.stale ? null : quotaCurve(card, nowMs);
  const reset = resetMoment(card.resetsAt, nowMs);
  const pace = card.stale ? null : recentPace(card.forecast);
  const scope = card.scope ? scopeLabel(card.scope) : null;
  const what = [scope === name ? null : scope, windowName(card.window)].filter(Boolean).join(' · ');
  const pair = (...texts) => h('span', { class: 'co-plan-pair' }, texts.map((text) => h('span', { text })));
  return [
    h('span', { class: 'co-plan-head' }, h('b', { text: name }), h('small', { text: what }), h('em', { text: percent(card.pct) })),
    h('span', { class: 'co-plan-say', text: verdict ? verdict.text : card.stale ? tr('usage.quota_stale') : '' }),
    open && verdict && verdict.sub ? h('span', { class: 'co-plan-sub', text: verdict.sub }) : null,
    curve ? quotaChart(curve)
      : !card.stale && quotas && quotas.forecasts === undefined ? h('span', { class: 'ch-quota' })
        : h('span', { class: 'co-plan-bar' }, h('i', { style: `width:${Math.min(100, card.pct)}%` })),
    reset ? h('span', { class: 'co-plan-sub', text: `${tp('quota.next_reset', { quand: reset.when })} · ${reset.left}` }) : null,
    open && pace ? pair(tr('quota.recent_pace'), pace) : null,
    open ? pair(`${tr('quota.left')} ${percent(Math.max(0, 100 - card.pct))}`,
      card.measuredAt ? tp('quota.read_ago', { ago: ago(card.measuredAt) }) : '') : null,
  ];
}

function subscription({ key, cards, tokens }, alone, chosen, quotas, onChoose) {
  const on = chosen === key, open = on || alone;
  const [card, ...others] = cards;
  const content = card ? [...sheet(card, providerName(key), open, quotas),
    ...(open ? others : []).map((c) => h('span', { class: `co-plan-part ${toneOf(c)}` }, ...sheet(c, scopeLabel(c.scope), true, quotas)))]
    : [h('span', { class: 'co-plan-head' }, h('b', { text: providerName(key) })),
      h('span', { class: 'co-plan-say', text: fmtUsage(tokens) })];
  const cls = `co-plan${card ? ` ${toneOf(card)}` : ''}${card && card.stale ? ' stale' : ''}`;
  if (alone) return h('div', { class: cls }, content);
  return h('button', { class: `${cls}${on ? ' on' : ''}`, type: 'button', 'aria-pressed': on ? 'true' : 'false',
    onclick: () => onChoose(on ? null : key) }, content);
}

export function renderUsageSide({ sideEl, subs, chosen, quotas, onChoose }) {
  sideEl.hidden = !subs.length;
  const alone = subs.length === 1;
  const scroll = sideEl.firstChild ? sideEl.firstChild.scrollLeft : 0;
  clear(sideEl).appendChild(h('nav', { class: 'co-plans', 'aria-label': tr('usage.quotas_aria') },
    alone ? null : h('button', { class: `co-plan co-plan-all${chosen == null ? ' on' : ''}`, type: 'button',
      'aria-pressed': chosen == null ? 'true' : 'false', onclick: () => onChoose(null) },
    h('span', { class: 'co-plan-head' }, h('b', { text: tr('usage.all') }))),
    subs.map((s) => subscription(s, alone, chosen, quotas, onChoose))));
  sideEl.firstChild.scrollLeft = scroll;
}

// -- the figures --------------------------------------------------------------------------

export function partialBadge(price) {
  const text = partialPriceBadge(price);
  if (!text) return null;
  const tip = price.sansPrix.jetons
    ? tp('usage.unpriced_tip', { v: fmtUsage(price.sansPrix.jetons), modeles: price.sansPrix.modeles.map(modelLabel).join(', ') })
    : null;
  return h('span', { class: 'co-partial', title: tip, text });
}

function figure(v, txt, title, badge) {
  return h('div', { class: 'co-ch', title: title || null },
    badge ? h('span', { class: 'co-ch-v' }, h('b', { text: String(v) }), badge) : h('b', { text: String(v) }),
    h('span', { text: txt }));
}

export function renderUsageFigures(rows) {
  const pc = cachedShares(sumRows(rows));
  const price = priceSummary(rows);
  const without = price.sansPrix.jetons
    ? tp('usage.unpriced_tip', { v: fmtUsage(price.sansPrix.jetons), modeles: price.sansPrix.modeles.map(modelLabel).join(', ') }) : null;
  return h('div', { class: 'co-figures' },
    figure(fmtUsage(pc.brut), tr('usage.total_tokens')),
    figure(fmtPart(pc.brut ? pc.cacheLu / pc.brut : 0), tr('usage.cache_read'), fmtUsage(pc.cacheLu)),
    figure(fmtUsage(pc.horsCache), tr('usage.non_cache')),
    figure(price.jetonsPrices ? `≈ ${fmtUsd(price.usd)}` : '—', tr('usage.api_equiv'),
      [tp('usage.api_rate_tip', { date: DATE_PRICES }), without].filter(Boolean).join(' · '),
      partialBadge(price)),
    figure(price.jetonsPrices ? `≈ ${fmtUsd(price.activeUsd)}` : '—', tr('usage.cost_active'),
      tr('usage.cost_active_tip'),
      price.activeShare != null ? h('span', { class: 'co-share', text: fmtPart(price.activeShare) }) : null),
    figure(price.jetonsPrices ? `≈ ${fmtUsd(price.cacheReadUsd)}` : '—', tr('usage.cost_cache_read'),
      tr('usage.cost_cache_read_tip'),
      price.cacheReadShare != null ? h('span', { class: 'co-share', text: fmtPart(price.cacheReadShare) }) : null),
    figure(rows.length, rows.length > 1 ? tr('usage.sessions_many') : tr('usage.sessions_one')));
}

// -- the rings ----------------------------------------------------------------------------

function ring(title, rows, dim, windowTotal, { filters, slotsFor, onToggleFilter, priceOf, hrefOf, inert } = {}) {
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
    if (hrefOf) return h('a', { ...attrs, href: hrefOf(p.key) }, content);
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
