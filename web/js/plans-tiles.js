/*
 * Odea v2 — the user's interface, plans-tiles.js:
 * The one card and the one collapsed chip of the header AI plan ribbon (#911): every
 * account kind — metered, unmetered, local, suspended — in the same structure, reading the
 * same pure content model (`ribbon-card-pure.js`): name and state, the 24 h volume, and
 * the gauge only with a real meter. One button opens the same popover for every kind.
 * The collapsible billing-tier group header (#910) stays.
 *
 * Imports `plans-shared.js`; never imports `plans.js` or `plans-popover.js`.
 */

import { h, when } from './core.js';
import { normalizeScope, scopeLabel, quotaDisplay } from './plan-metering.js';
import { tn, tp } from './i18n-pure.js';
import { chevronHorizSvg, compactDue, dueDate, entryKey, windowName } from './plans-shared.js';
import { ribbonCardModel } from './ribbon-card-pure.js';

/** The native hover summary of a card (#911): accounts, windows, state and volume. */
function cardTitle(item, model) {
  const lines = [(item.cs || []).map((c) => `${c.provider_label || c.provider} · ${c.label}`).join(' + ')];
  for (const q of item.qs || []) {
    const d = quotaDisplay(q, { style: 'full' });
    const val = d.detail ? `${d.main} (${d.detail})` : d.main;
    const sc = normalizeScope(q.scope);
    const label = sc ? `${scopeLabel(sc)} · ${windowName(q.window)}` : windowName(q.window);
    lines.push(`${label} : ${val}`
      + (q.resets_at ? ` — ${tp('forfaits.resets_at', { quand: when(q.resets_at) })} (${dueDate(q.resets_at)})` : ''));
  }
  lines.push(model.stateText);
  if (item.manualOnly) lines.push(tp('forfaits.manual_tip'));
  // An entry without a meter says why it has no gauge, in its own words (same as the popover).
  if (item.unmeasured) {
    lines.push(tp(item.unconnected === true ? 'forfaits.unconnected_tip' : 'forfaits.unmeasured_tip'));
  }
  if (model.volume) lines.push(model.volume);
  return lines.join('\n');
}

/**
 * The one card of the ribbon (#911), folded (chip) or unfolded: name and state, the 24 h
 * volume, and the gauge only with a real meter. Every kind — metered, unmetered, local,
 * suspended — is a button opening the same popover; the tone classes keep the color tokens.
 */
export function renderCard(item, expanded, onToggle, folded) {
  const model = ribbonCardModel(item);
  const attrs = {
    class: `pl-${folded ? 'chip' : 'card'} is-${model.tone}${item.manualOnly ? ' is-manual' : item.backup ? ' is-backup' : ''}`,
    type: 'button',
    dataset: { provider: entryKey(item) },
    title: cardTitle(item, model),
    'aria-haspopup': 'dialog',
    'aria-expanded': expanded ? 'true' : 'false',
    onclick: onToggle,
  };
  const pct = model.metered && item.longWindow ? quotaDisplay(item.longWindow, { style: 'tight' }).main : null;
  const whenTxt = model.whenText
    || (model.whenIso ? `↻ ${compactDue(model.whenIso, Date.now())}` : null);

  if (folded) {
    return h('button', attrs,
      h('span', { class: `pl-dot is-${model.tone}`, 'aria-hidden': 'true' }),
      h('span', { class: 'pl-chip-name', text: item.name }),
      pct ? h('span', { class: 'pl-chip-pct', text: pct }) : null,
      model.state !== 'available'
        ? h('span', { class: `pl-chip-state is-${model.tone}`, text: model.stateText })
        : null);
  }

  return h('button', attrs,
    h('div', { class: 'pl-top' },
      h('span', { class: 'pl-name-wrap' },
        h('span', { class: `pl-dot is-${model.tone}`, 'aria-hidden': 'true' }),
        h('span', { class: 'pl-name', text: item.name }),
        item.secondaryCount > 0
          ? h('span', {
            class: 'pl-sec-pill',
            title: tn('forfaits.secondary_badge_tip', item.secondaryCount, { n: item.secondaryCount }),
            text: `+${item.secondaryCount}`,
          })
          : null),
      pct ? h('span', { class: 'pl-pct', text: pct }) : null),
    h('div', { class: 'pl-state' },
      h('span', { class: `pl-state-word is-${model.tone}`, text: model.stateText }),
      whenTxt ? h('span', { class: 'pl-when', text: whenTxt }) : null),
    model.volume ? h('div', { class: 'pl-volume', text: model.volume }) : null,
    model.metered
      ? h('div', { class: 'pl-bars', 'aria-hidden': 'true' },
        h('span', { class: 'pl-gauge-bar pl-gauge-long' },
          h('span', { class: `pl-gauge-fill is-${item.longState}`,
            style: `width:${Math.max(0, Math.min(100, item.longPct ?? 0))}%` })))
      : null);
}

/** The reason key naming an excluded account in the group-head tooltip (#910). */
const EXCLUSION_TIP_KEY = {
  suspended: 'forfaits.suspended_tag',
  unconnected: 'forfaits.unconnected_tag',
  offline: 'abonnements.local_offline',
};

/** The group-head tooltip naming the accounts out of both numbers, with their reason. */
function excludedTipText(summary) {
  const list = summary && Array.isArray(summary.excluded) ? summary.excluded : [];
  const named = list.filter((e) => e && EXCLUSION_TIP_KEY[e.reason]);
  if (!named.length) return null;
  return named.map((e) => `${e.name} — ${tp(EXCLUSION_TIP_KEY[e.reason])}`).join('\n');
}

/**
 * Collapsible horizontal billing-tier header (`GRATUIT` / `PAYANT` / `LOCAL`): the same
 * "N of M available" sentence folded or unfolded (#910), a mini bar showing the available
 * share, and a `‹`/`›` chevron button to fold the whole tier in width. The sentence tooltip
 * names the accounts out of both numbers (suspended, unconnected, offline) with their reason.
 */
export function renderGroupHead({ tier, label, summary, collapsed, folded, onToggle }) {
  const actionLabel = tp(collapsed ? 'forfaits.group_unfold' : 'forfaits.group_fold', { nom: label });
  const total = summary && summary.total > 0 ? summary.total : 0;
  const avail = summary && summary.availableCount > 0 ? summary.availableCount : 0;
  const tone = (summary && summary.tier) || 'stale';
  const barWidth = total > 0 ? Math.round((avail / total) * 100) : 0;
  const sentenceAttrs = { text: tn('forfaits.group_avail', avail, { total }) };
  const excludedTip = excludedTipText(summary);
  if (excludedTip) sentenceAttrs.title = excludedTip;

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
    h('span', { class: `pl-group-mini-pct is-${tone}`, ...sentenceAttrs }),
    h('span', { class: 'pl-group-chev', 'aria-hidden': 'true' }, chevronHorizSvg(collapsed)));
  }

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
  h('span', { class: 'pl-group-sub' }, h('span', sentenceAttrs)));
}
