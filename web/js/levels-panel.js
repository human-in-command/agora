/*
 * Agora v2 — levels-panel.js:
 * The redesigned "Intelligence levels" floating popover opened from the header quota ribbon
 * (`plans.js`): scannable 5-level resting view (1st try + honest status + immediate fallback
 * + excluded count pill) and in-place progressive disclosure revealing the full server-ordered
 * arbitration cascade (`1..N` eligible chain + structured excluded reasons).
 *
 * Pure view-model logic lives in `levels-cascade-pure.js`; styles live in `css/levels-panel.css`.
 * Native ES module, zero bundler, DOM-node construction only, zero emojis.
 */

import { clear, h } from './core.js';
import { tn, tp } from './i18n-pure.js';
import { toolIcon } from './tool-icons.js';
import { buildLevelsCascade } from './levels-cascade-pure.js';

const SVG_NS = 'http://www.w3.org/2000/svg';

let expandedRank = null;
let escapeWired = false;
let activePop = null;
let redrawActive = null;

function wireEscapeOnce() {
  if (escapeWired) return;
  escapeWired = true;
  document.addEventListener('keydown', (ev) => {
    if (ev.key !== 'Escape' || expandedRank == null) return;
    if (!activePop || !document.body.contains(activePop)) {
      expandedRank = null;
      return;
    }
    ev.stopImmediatePropagation();
    const prevRank = expandedRank;
    expandedRank = null;
    if (redrawActive) redrawActive();
    activePop.querySelector(`[data-level-rank="${prevRank}"]`)?.focus({ preventScroll: true });
  }, true);
}

function makeSvg(size, paths) {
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
  svg.setAttribute('class', 'lv-svg');
  for (const [tag, attrs] of paths) {
    const node = document.createElementNS(SVG_NS, tag);
    for (const [k, v] of Object.entries(attrs)) node.setAttribute(k, v);
    svg.appendChild(node);
  }
  return svg;
}

const lockSvg = () => makeSvg(11, [
  ['rect', { x: '3', y: '7', width: '10', height: '7', rx: '1.5' }],
  ['path', { d: 'M5.5 7V5a2.5 2.5 0 0 1 5 0v2' }],
]);

const infoSvg = () => makeSvg(14, [
  ['circle', { cx: '8', cy: '8', r: '6.2' }],
  ['path', { d: 'M8 7.2v3.6M8 4.8v.4' }],
]);

function renderFallbackLine(item) {
  if (item.isMax) {
    const firstExcl = item.excluded[0];
    const msg = firstExcl
      ? `${firstExcl.accountTitle} ${firstExcl.model} (${firstExcl.why.badge.toLowerCase()}) · ${tp('levels.max_no_auto')}`
      : tp('levels.max_no_auto');
    return h('span', { class: 'lv-fallback' }, h('small', { text: msg }));
  }
  if (!item.runners.length) {
    return h('span', { class: 'lv-fallback' }, h('small', { text: tp('levels.no_fallback') }));
  }
  const r = item.runners[0];
  const meta = [r.accountTitle, r.pctText || (r.unmeasuredFree ? r.tierLabel : null)].filter(Boolean).join(' · ');
  return h('span', { class: 'lv-fallback' },
    h('span', { class: 'lv-arrow', text: tp('levels.then_prefix') }),
    ' ',
    h('b', { text: r.model }),
    meta ? ' ' : null,
    meta ? h('small', { text: `(${meta})` }) : null);
}

function renderRestingCard(item, onExpand) {
  const p = item.primary;
  const meta = item.primaryMeta;
  const tagNodes = item.isMax ? [lockSvg(), h('span', { text: meta.tierTag })] : [meta.tierTag];

  return h('button', {
    class: `lv-card${item.isMax ? ' is-max' : ''}${item.warn ? ' is-warn' : ''}`,
    type: 'button',
    dataset: { levelRank: String(item.rank) },
    'aria-expanded': 'false',
    onclick: (ev) => { ev.stopPropagation(); onExpand(item.rank); },
  },
  h('span', { class: 'lv-row-main' },
    h('span', { class: 'lv-tier' },
      h('span', { class: 'lv-tier-name' },
        h('i', { class: `lv-dot cs-${item.dotSlot}` }),
        h('span', { text: item.label })),
      h('span', { class: 'lv-tier-sub', text: item.subtitle })),
    h('span', { class: 'lv-primary' },
      h('span', { class: `lv-ic-box${item.isMax ? ' is-max' : ''}` }, toolIcon(p ? p.iconKey : '')),
      h('span', { class: 'lv-prim-txt' },
        h('span', { class: 'lv-prim-top' },
          h('b', { class: 'lv-model', text: p ? p.model : '—' }),
          p ? h('span', { class: 'lv-prov', text: p.pairLabel }) : null),
        h('span', { class: `lv-status is-${meta.statusTone}`, text: meta.statusText }))),
    h('span', { class: 'lv-right' },
      h('span', { class: `lv-tier-tag is-${meta.tierTone}` }, tagNodes))),
  h('span', { class: 'lv-row-sub' },
    renderFallbackLine(item),
    item.summaryPill
      ? h('span', { class: `lv-more-pill${item.hasWarnExcluded ? ' has-warn' : ''}`, text: `${item.summaryPill} ▾` })
      : h('span', { class: 'lv-more-pill', text: '▾' })));
}

function renderMiniRow(item, onExpand) {
  const p = item.primary;
  const next = item.runners[0];
  const sub = item.isMax
    ? tp('levels.status_max_approval')
    : [
      p ? p.accountTitle : null,
      p && p.pctText ? p.pctText : null,
      next ? `${tp('levels.then_prefix')} ${next.model}${next.pctText ? ` (${next.pctText})` : ''}` : null,
    ].filter(Boolean).join(' · ');
  const count = Math.max(0, item.totalCount - 1);

  return h('button', {
    class: `lv-mini${item.isMax ? ' is-max' : ''}`,
    type: 'button',
    dataset: { levelRank: String(item.rank) },
    'aria-expanded': 'false',
    onclick: (ev) => { ev.stopPropagation(); onExpand(item.rank); },
  },
  h('span', { class: 'lv-tier-name' },
    h('i', { class: `lv-dot cs-${item.dotSlot}` }),
    h('span', { text: item.label })),
  h('span', { class: 'lv-mini-mid' },
    h('b', { text: p ? p.model : '—' }),
    sub ? h('small', { class: item.isMax ? 'is-gold' : null, text: sub }) : null),
  h('span', { class: 'lv-mini-r', text: count > 0 ? `+${count} ▾` : '▾' }));
}

function renderCandidateMeter(c) {
  if (c.filling != null) {
    const barCls = c.saturated || c.filling >= 95 ? 'is-bad' : (c.filling >= 80 ? 'is-warn' : '');
    return h('div', { class: 'lv-cand-meter' },
      h('div', { class: 'lv-cand-mtop' },
        h('span', { class: barCls || null, text: c.pctText }),
        c.paceText ? h('small', { text: `pace ${c.paceText}` }) : null),
      h('span', { class: 'lv-cand-bar' },
        h('i', { class: barCls || null, style: `width:${Math.min(100, Math.max(2, c.filling))}%` })));
  }
  if (c.unmeasuredFree && c.usage24hTokens) {
    return h('div', { class: 'lv-cand-meter' },
      h('div', { class: 'lv-cand-mtop' },
        h('span', { class: 'is-live', text: c.usage24hTokens }),
        h('small', { text: '24 h' })),
      h('span', { class: 'lv-cand-bar' }, h('i', { class: 'is-live', style: 'width:38%' })));
  }
  if (c.retryAttempt > 0) {
    return h('div', { class: 'lv-cand-meter' },
      h('div', { class: 'lv-cand-mtop' }, h('small', { text: `#${c.retryAttempt}` })));
  }
  return h('div', { class: 'lv-cand-meter' },
    h('div', { class: 'lv-cand-mtop' }, h('small', { text: '—' })));
}

function renderCandidateRow(c, excluded) {
  const isFirst = !excluded && c.step === 1;
  const extraCount = (c.extraModels || []).length;
  const tierCls = c.billingTier === 'free' ? 'is-free' : (c.billingTier === 'local' ? 'is-local' : '');

  return h('div', { class: `lv-cand${isFirst ? ' is-first' : ''}${excluded ? ' is-excluded' : ''}` },
    h('span', { class: 'lv-cand-step', text: excluded ? '–' : String(c.step) }),
    h('span', { class: 'lv-cand-ic' }, toolIcon(c.iconKey)),
    h('div', { class: 'lv-cand-id' },
      h('div', { class: 'lv-cand-model-row' },
        h('b', { text: c.model }),
        extraCount > 0 ? h('span', {
          class: 'lv-extra-chip',
          title: c.extraModels.join(', '),
          text: tn('levels.extra_models', extraCount),
        }) : null),
      h('small', null,
        h('span', { text: c.pairLabel }),
        h('span', { class: `lv-tchip ${tierCls}`.trim(), text: c.tierLabel }))),
    renderCandidateMeter(c),
    h('div', { class: 'lv-cand-why' },
      c.why.badge ? h('span', { class: `lv-cbadge is-${c.why.badgeTone}`, text: c.why.badge }) : null,
      h('span', { class: 'lv-cwhy-txt', text: c.why.detail })));
}

function renderExpandedCard(item, onCollapse) {
  return h('article', {
    class: `lv-open${item.isMax ? ' is-max' : ''}`,
    dataset: { levelExpanded: String(item.rank) },
  },
  h('div', { class: 'lv-open-head' },
    h('div', { class: 'lv-open-hl' },
      h('div', { class: 'lv-open-title' },
        h('i', { class: `lv-dot cs-${item.dotSlot}` }),
        h('b', { text: item.label }),
        h('span', {
          class: 'lv-count-pill',
          text: tp('levels.expanded_badge', { elig: item.active.length, excl: item.excluded.length }),
        })),
      h('span', { class: 'lv-open-help', text: item.help })),
    h('button', {
      class: 'lv-fold-pill',
      type: 'button',
      dataset: { levelCollapse: String(item.rank) },
      'aria-expanded': 'true',
      onclick: (ev) => { ev.stopPropagation(); onCollapse(); },
      text: `${tp('levels.fold_btn')} ▴`,
    })),
  h('div', { class: 'lv-cascade' },
    h('div', { class: 'lv-sec-lbl' },
      h('span', { text: tp('levels.sec_active') }),
      h('span', { text: tp('levels.sec_active_r') })),
    item.active.length
      ? h('div', { class: 'lv-cand-list' }, item.active.map((c) => renderCandidateRow(c, false)))
      : h('p', { class: 'lv-empty', text: tp('levels.none') }),
    item.excluded.length ? [
      h('div', { class: 'lv-sec-lbl' },
        h('span', { text: tp('levels.sec_excluded', { niveau: item.label, n: item.excluded.length }) }),
        h('span', { text: tp('levels.sec_excluded_r') })),
      h('div', { class: 'lv-cand-list' }, item.excluded.map((c) => renderCandidateRow(c, true))),
    ] : null));
}

/**
 * Renders the "Intelligence levels" popover anchored from the header ribbon (`plans.js`).
 * `quotaAccounts` is optional (used as graceful fallback for `usage_24h` / `retry_at` when
 * backend additive fields are absent).
 */
export function renderLevelsPanel(view, names, onClose, failed, quotaAccounts = []) {
  wireEscapeOnce();
  const handleClose = () => {
    expandedRank = null;
    if (onClose) onClose();
  };

  const pop = h('div', {
    class: 'pl-pop pl-levels-pop',
    role: 'dialog',
    'aria-label': tp('forfaits.levels_aria'),
  });

  const drawBody = () => {
    const items = view ? buildLevelsCascade(view, names, quotaAccounts) : null;
    const expanded = items && expandedRank != null ? items.find((i) => i.rank === expandedRank) : null;
    if (!expanded) expandedRank = null;

    const onExpand = (rank) => { expandedRank = rank; drawBody(); };
    const onCollapse = () => { expandedRank = null; drawBody(); };

    clear(pop).append(
      h('div', { class: 'lv-pop-head' },
        h('div', { class: 'lv-pop-hl' },
          h('div', { class: 'lv-pop-htop' },
            h('b', { text: tp('forfaits.levels_title') }),
            h('span', {
              class: 'lv-count-pill',
              text: expanded ? expanded.label : tp('levels.count_badge', { n: 5 }),
            })),
          h('span', {
            class: 'lv-pop-sub',
            text: tp(expanded ? 'levels.order_sub_open' : 'levels.order_sub'),
          })),
        h('button', {
          class: 'pl-pop-close',
          type: 'button',
          'aria-label': tp('forfaits.close'),
          text: '✕',
          onclick: handleClose,
        })),
      !items
        ? h('p', { class: 'lv-empty', text: tp(failed ? 'levels.failed' : 'levels.loading') })
        : h('div', { class: 'lv-list' }, items.map((item) => {
          if (expanded && item.rank === expanded.rank) return renderExpandedCard(item, onCollapse);
          if (expanded) return renderMiniRow(item, onExpand);
          return renderRestingCard(item, onExpand);
        })),
      h('div', { class: 'lv-pop-foot' },
        h('div', { class: 'lv-honest' }, infoSvg(), h('span', { text: tp('levels.honest_note') })),
        h('a', { class: 'lv-set-btn', href: '/subscriptions', onclick: handleClose, text: tp('levels.set_link') })));
  };

  activePop = pop;
  redrawActive = drawBody;
  drawBody();
  return pop;
}
