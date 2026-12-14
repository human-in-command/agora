/*
 * Agora v2 — the user's interface, plans-tiles.js:
 * individual tile and collapsed-chip renderers for the header AI plan ribbon: measured cards
 * and chips (dual-track long + optional 5 h rail), suspended entries, local readiness tiles,
 * and sober unmeasured account links.
 *
 * Imports `plans-shared.js`; never imports `plans.js` or `plans-popover.js`.
 */

import { h, span, when } from './core.js';
import { compactTokens, normalizeScope, scopeLabel, quotaDisplay } from './plan-metering.js';
import { tn, tp } from './i18n-pure.js';
import { formatInteger, formatPercent } from './formats-pure.js';
import { chevronHorizSvg, dueDate, entryKey, fmtPctTight, windowName } from './plans-shared.js';

/** Native hover summary so a quick mouseover shows exact reset times without even clicking. */
export function cardTitle(item) {
  const lines = [
    item.cs.map((c) => `${c.provider_label || c.provider} · ${c.label}`).join(' + '),
    ...item.qs.map((q) => {
      const d = quotaDisplay(q, { style: 'full' });
      const val = d.detail ? `${d.main} (${d.detail})` : d.main;
      const sc = normalizeScope(q.scope);
      const label = sc ? `${scopeLabel(sc)} · ${windowName(q.window)}` : windowName(q.window);
      return `${label} : ${val}`
        + (q.resets_at ? ` — ${tp('forfaits.resets_at', { quand: when(q.resets_at) })} (${dueDate(q.resets_at)})` : '');
    }),
  ];
  if (item.suspended) lines.push(tp('forfaits.suspended_tip'));
  else if (item.manualOnly) lines.push(tp('forfaits.manual_tip'));
  if (item.causeDetail || item.cause) lines.push(tp('forfaits.measure_failing', { cause: item.causeDetail || item.cause }));
  return lines.join('\n');
}

export function renderCard(item, expanded, onToggle) {
  const shortAlertCls = item.shortTension ? ` has-short-${item.shortState}` : '';
  const card = h('button', {
    class: `pl-card is-${item.longState}${shortAlertCls}${item.manualOnly ? ' is-manual' : item.backup ? ' is-backup' : ''}`,
    type: 'button',
    dataset: { provider: entryKey(item) },
    title: cardTitle(item),
    'aria-haspopup': 'dialog',
    'aria-expanded': expanded ? 'true' : 'false',
    onclick: onToggle,
  });
  const topVal = quotaDisplay(item.longWindow, { style: 'tight' }).main;
  const secondaryBadge = item.secondaryCount > 0
    ? h('span', {
      class: 'pl-sec-pill',
      title: tn('forfaits.secondary_badge_tip', item.secondaryCount, { n: item.secondaryCount }),
      text: `+${item.secondaryCount}`,
    })
    : null;
  const top = h('div', { class: 'pl-top' },
    h('span', { class: 'pl-name-wrap' },
      h('span', { class: 'pl-name', text: item.name }),
      secondaryBadge),
    h('span', { class: 'pl-pct', text: topVal }));

  const bars = h('div', { class: `pl-bars${item.shortWindow ? ' is-dual' : ''}`, 'aria-hidden': 'true' },
    h('span', { class: 'pl-gauge-bar pl-gauge-long' },
      h('span', { class: `pl-gauge-fill is-${item.longState}`, style: `width:${Math.max(0, Math.min(100, item.longPct ?? 0))}%` })),
    item.shortWindow
      ? h('span', { class: 'pl-gauge-bar pl-gauge-short' },
        h('span', { class: `pl-gauge-fill is-${item.shortState}`, style: `width:${Math.max(0, Math.min(100, item.shortPct ?? 0))}%` }))
      : null);

  let meta;
  if (item.retry && item.retry.active) {
    const subTxt = item.longWindowTag || '';
    meta = h('div', { class: 'pl-meta' },
      subTxt ? h('span', { class: 'pl-sub', text: subTxt }) : null,
      h('span', { class: 'pl-retry', text: item.retry.label }));
  } else if (item.degrade) {
    if (item.quotaUnreadable && item.longWindow) {
      meta = h('div', { class: 'pl-meta' },
        h('span', { class: 'pl-sub', text: item.longWindowTag }),
        item.longResetShort ? h('span', { class: 'pl-reset', text: `↻${item.longResetShort}` }) : null);
    } else {
      const head = item.cause || tp('forfaits.stale_short');
      const txt = item.ageS != null ? `${head} · ${span(item.ageS)}` : head;
      meta = h('div', { class: 'pl-meta' }, h('span', { class: 'pl-sub', text: txt }));
    }
  } else if (item.shortWindow && item.shortTension) {
    const shortTxt = `5 h ${fmtPctTight(item.shortPct)}${item.shortResetShort ? ` ↻${item.shortResetShort}` : ''}`;
    const longTxt = `${item.longWindowTag}${item.longResetShort ? ` ↻${item.longResetShort}` : ''}`;
    meta = h('div', { class: 'pl-meta' },
      h('span', { class: `pl-sub pl-short-alert is-${item.shortState}`, text: shortTxt }),
      h('span', { class: 'pl-reset pl-long-meta', text: longTxt }));
  } else if (item.shortWindow) {
    const subTxt = `5 h ${fmtPctTight(item.shortPct)} · ${item.longWindowTag}`;
    meta = h('div', { class: 'pl-meta' },
      h('span', { class: 'pl-sub', text: subTxt }),
      item.longResetShort ? h('span', { class: 'pl-reset', text: `↻${item.longResetShort}` }) : null);
  } else {
    const count = quotaDisplay(item.longWindow).count;
    const subTxt = count ? `${item.longWindowTag} · ${count}` : item.longWindowTag;
    meta = h('div', { class: 'pl-meta' },
      h('span', { class: 'pl-sub', text: subTxt }),
      item.longResetShort ? h('span', { class: 'pl-reset', text: `↻${item.longResetShort}` }) : null);
  }

  card.append(top, bars, meta);
  return card;
}

export function renderChip(item, expanded, onToggle) {
  const chipState = item.longState;
  const showUrgentReset = (chipState === 'blocked' || chipState === 'warn')
    && item.longResetShort;
  const extra = item.quotaUnreadable && item.longWindow
    ? (item.longResetShort ? `↻${item.longResetShort}` : null)
    : item.degrade ? (item.cause || (item.ageS != null ? span(item.ageS) : null))
    : showUrgentReset ? `↻${item.longResetShort}` : null;
  const chipVal = quotaDisplay(item.longWindow, { style: 'tight' }).main;
  const shortBadge = item.shortTension
    ? h('span', { class: `pl-chip-short is-${item.shortState}`, text: `5h ${fmtPctTight(item.shortPct)}` })
    : null;
  return h('button', {
    class: `pl-chip is-${chipState}${item.manualOnly ? ' is-manual' : item.backup ? ' is-backup' : ''}`,
    type: 'button',
    dataset: { provider: entryKey(item) },
    title: cardTitle(item),
    'aria-haspopup': 'dialog',
    'aria-expanded': expanded ? 'true' : 'false',
    onclick: onToggle,
  },
  h('span', { class: `pl-dot is-${chipState}`, 'aria-hidden': 'true' }),
  h('span', { class: 'pl-chip-name', text: item.name }),
  h('span', { class: 'pl-chip-pct', text: chipVal }),
  extra ? h('span', { class: 'pl-chip-extra', text: extra }) : null,
  shortBadge);
}

/**
 * A suspended provider, folded (chip) or unfolded (card): greyed out, its name alone under a
 * single neutral line, with no status dot, percentage nor reset — the tooltip and the detail
 * popover keep them. A hidden word puts "suspended" in the accessible name. With no quota
 * window there is no detail to open: a plain label instead of a button.
 */
export function renderSuspended(item, expanded, onToggle, folded) {
  const label = [
    h('span', { class: folded ? 'pl-chip-name' : 'pl-name', text: item.name }),
    h('span', { class: 'pl-sr', text: ` — ${tp('forfaits.suspended_tag')}` }),
  ];
  const cls = `${folded ? 'pl-chip' : 'pl-card'} is-suspended`;
  if (item.bare) {
    return h('span', { class: `${cls} pl-bare`, title: tp('forfaits.suspended_tip'),
      dataset: { provider: entryKey(item) } }, ...label);
  }
  return h('button', {
    class: cls,
    type: 'button',
    dataset: { provider: entryKey(item) },
    title: cardTitle(item),
    'aria-haspopup': 'dialog',
    'aria-expanded': expanded ? 'true' : 'false',
    onclick: onToggle,
  }, ...label);
}

/**
 * A local inference provider (no quota windows): live readiness dot (`is-open` / `is-warm` /
 * `is-warn` / `is-stale`) and compact summary (`Ready · X/Y`, `Cold`, `Busy`, `Offline`),
 * placed in the `Local` billing tier and linking to the Subscriptions screen.
 */
export function renderLocal(item, folded, onNavigate) {
  const cls = `${folded ? 'pl-chip' : 'pl-card'} is-${item.state}${item.manualOnly ? ' is-manual' : item.backup ? ' is-backup' : ''}`;
  if (folded) {
    return h('a', {
      class: cls,
      href: '/subscriptions',
      style: 'text-decoration:none',
      title: item.tip,
      dataset: { provider: entryKey(item) },
      onclick: onNavigate,
    },
    h('span', { class: `pl-dot is-${item.state}`, 'aria-hidden': 'true' }),
    h('span', { class: 'pl-chip-name', text: item.name }),
    h('span', { class: 'pl-chip-extra', text: item.summary }));
  }
  return h('a', {
    class: cls,
    href: '/subscriptions',
    style: 'text-decoration:none',
    title: item.tip,
    dataset: { provider: entryKey(item) },
    onclick: onNavigate,
  },
  h('div', { class: 'pl-top' },
    h('span', { class: 'pl-name', text: item.name }),
    h('span', { class: `pl-dot is-${item.state}`, 'aria-hidden': 'true' })),
  h('div', { class: 'pl-meta' },
    h('span', { class: 'pl-sub', text: item.summary })));
}

/**
 * Collapsible horizontal billing-tier header (`GRATUIT` / `PAYANT` / `LOCAL`) with a mini
 * aggregated utilization bar and a `‹`/`›` chevron button to fold the whole tier in width.
 */
export function renderGroupHead({ tier, label, summary, collapsed, folded, onToggle }) {
  const actionLabel = tp(collapsed ? 'forfaits.group_unfold' : 'forfaits.group_fold', { nom: label });
  const pct = summary && summary.avgPct != null ? summary.avgPct : null;
  const mixedFullActive = !!(
    summary
    && summary.measuredCount > 0
    && summary.saturatedCount === summary.measuredCount
    && summary.unmeasuredActiveCount > 0
  );
  const barWidth = mixedFullActive
    ? Math.round((summary.saturatedCount / Math.max(1, summary.measuredCount + summary.unmeasuredActiveCount)) * 100)
    : (pct != null ? Math.max(0, Math.min(100, pct))
      : (summary && (summary.tokens24h > 0 || summary.requests24h > 0) ? 28 : 0));
  const tone = (summary && summary.tier) || 'stale';
  const mixedLabel = mixedFullActive
    ? `${tn('forfaits.group_full', summary.saturatedCount)} · ${tn('forfaits.group_active_plus', summary.unmeasuredActiveCount)}`
    : null;
  const subLeft = pct != null
    ? tp('forfaits.group_avg', { pct: formatPercent(pct, 0) })
    : (summary && summary.tokens24h > 0 ? compactTokens(summary.tokens24h) : String(summary ? summary.count : 0));
  const subRight = collapsed && summary && summary.saturatedCount > 0
    ? h('span', { class: 'pl-group-sat', text: tn('forfaits.group_saturated', summary.saturatedCount) })
    : h('span', { text: String(summary ? summary.count : 0) });

  if (folded) {
    return h('button', {
      class: `pl-group-head is-folded${collapsed ? ' is-collapsed' : ''}`,
      type: 'button',
      dataset: { tierToggle: tier },
      'aria-expanded': collapsed ? 'false' : 'true',
      'aria-label': actionLabel,
      title: actionLabel,
      onclick: onToggle,
    },
    h('span', { class: 'pl-group-lbl', text: label }),
    mixedLabel
      ? h('span', { class: `pl-group-mini-pct is-${tone}`, text: mixedLabel })
      : (pct != null ? h('span', { class: `pl-group-mini-pct is-${tone}`, text: formatPercent(pct, 0) }) : null),
    h('span', { class: 'pl-group-chev', 'aria-hidden': 'true' }, chevronHorizSvg(collapsed)));
  }

  const subRow = mixedFullActive
    ? h('span', { class: 'pl-group-sub' },
      h('span', { class: 'pl-group-mixed' },
        h('span', { class: 'pl-group-sat', text: tn('forfaits.group_full', summary.saturatedCount) }),
        ' · ',
        h('span', { class: 'pl-group-act', text: tn('forfaits.group_active_plus', summary.unmeasuredActiveCount) })))
    : h('span', { class: 'pl-group-sub' },
      h('span', { text: subLeft }),
      subRight);

  return h('button', {
    class: `pl-group-head${collapsed ? ' is-collapsed' : ''}`,
    type: 'button',
    dataset: { tierToggle: tier },
    'aria-expanded': collapsed ? 'false' : 'true',
    'aria-label': actionLabel,
    title: actionLabel,
    onclick: onToggle,
  },
  h('span', { class: 'pl-group-top' },
    h('span', { class: 'pl-group-lbl', text: label }),
    h('span', { class: 'pl-group-chev', 'aria-hidden': 'true' }, chevronHorizSvg(collapsed))),
  h('span', { class: 'pl-group-bar', 'aria-hidden': 'true' },
    h('span', { class: `pl-group-fill is-${tone}`, style: `width:${barWidth}%` })),
  subRow);
}

function renderUnconnected(item, folded, onNavigate, dot) {
  const label = h('span', { class: folded ? 'pl-chip-name' : 'pl-name', text: item.name });
  const subTxt = tp('forfaits.unconnected_tag');
  return h('a', {
    class: `${folded ? 'pl-chip' : 'pl-card'} is-unmeasured is-unconnected`,
    href: '/subscriptions',
    title: tp('forfaits.unconnected_tip'),
    dataset: { provider: entryKey(item) },
    onclick: onNavigate,
  },
  folded ? dot : h('div', { class: 'pl-top' }, h('span', { class: 'pl-name-wrap' }, dot, label)),
  folded ? label : h('div', { class: 'pl-meta' }, h('span', { class: 'pl-sub', text: subTxt })),
  folded ? h('span', { class: 'pl-sr', text: ` — ${subTxt}` }) : null);
}

/**
 * A connected account no window measures (e.g. unmetered free tier such as OpenCode Zen).
 * Always carries a live `pl-dot` status indicator (`is-open` active, `is-warn` during
 * `retry_at` cooldown, `is-stale` when manual-only or unconnected) for ON/OFF consistency.
 * When live 24h usage telemetry (`usage24h`) or a post-failure cooldown (`retry`) is present,
 * shows real tokens / requests and optional `↻ in X min`.
 */
export function renderUnmeasured(item, folded, onNavigate) {
  const u = item.usage24h;
  const hasUsage = !!(u && ((u.tokens || 0) > 0 || (u.requests || 0) > 0));
  const retry = item.retry && item.retry.active ? item.retry : null;
  const unconnected = item.unconnected === true;
  const dotState = unconnected || item.manualOnly ? 'stale' : (retry ? 'warn' : 'open');
  const dot = h('span', { class: `pl-dot is-${dotState}`, 'aria-hidden': 'true' });

  if (!hasUsage && !retry) {
    if (unconnected) return renderUnconnected(item, folded, onNavigate, dot);
    const label = h('span', { class: folded ? 'pl-chip-name' : 'pl-name', text: item.name });
    return h('a', {
      class: `${folded ? 'pl-chip' : 'pl-card'} is-unmeasured`,
      href: '/subscriptions',
      title: tp('forfaits.unmeasured_tip'),
      dataset: { provider: entryKey(item) },
      onclick: onNavigate,
    },
    folded ? dot : h('div', { class: 'pl-top' }, h('span', { class: 'pl-name-wrap' }, dot, label)),
    folded ? label : null,
    h('span', { class: 'pl-sr', text: ` — ${tp('forfaits.unmeasured_tag')}` }));
  }

  const tokTxt = hasUsage ? compactTokens(u.tokens || 0) : '';
  const reqTxt = hasUsage ? tp('forfaits.activity_24h_short', { req: formatInteger(u.requests || 0) }) : '';
  const tipParts = [
    hasUsage ? tp('forfaits.unmeasured_active_tip', { tokens: tokTxt, req: formatInteger(u.requests || 0) }) : tp('forfaits.unmeasured_tip'),
    retry ? retry.label : null,
  ].filter(Boolean);
  const cls = `${folded ? 'pl-chip' : 'pl-card'} is-unmeasured is-unmeasured-active${retry ? ' has-retry' : ''}`;

  if (folded) {
    return h('a', {
      class: cls,
      href: '/subscriptions',
      style: 'text-decoration:none',
      title: tipParts.join(' · '),
      dataset: { provider: entryKey(item) },
      onclick: onNavigate,
    },
    dot,
    h('span', { class: 'pl-chip-name', text: item.name }),
    tokTxt ? h('span', { class: 'pl-unm-val', text: tokTxt }) : null,
    retry ? h('span', { class: 'pl-retry', text: retry.label }) : null,
    h('span', { class: 'pl-sr', text: ` — ${tp('forfaits.unmeasured_tag')}` }));
  }

  return h('a', {
    class: cls,
    href: '/subscriptions',
    style: 'text-decoration:none',
    title: tipParts.join(' · '),
    dataset: { provider: entryKey(item) },
    onclick: onNavigate,
  },
  h('div', { class: 'pl-top' },
    h('span', { class: 'pl-name-wrap' },
      dot,
      h('span', { class: 'pl-name', text: item.name })),
    tokTxt ? h('span', { class: 'pl-unm-val', text: tokTxt }) : null),
  h('div', { class: 'pl-meta' },
    reqTxt ? h('span', { class: 'pl-sub', text: reqTxt }) : h('span', { class: 'pl-sub', text: tp('forfaits.unmeasured_tag') }),
    retry ? h('span', { class: 'pl-retry', text: retry.label }) : null),
  h('span', { class: 'pl-sr', text: ` — ${tp('forfaits.unmeasured_tag')}` }));
}
