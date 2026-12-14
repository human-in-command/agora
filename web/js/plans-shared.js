/*
 * Agora v2 — the user's interface, plans-shared.js:
 * shared key registry, compact labels, deadline formatters and small icons used across the
 * header quota ribbon modules (`plans.js`, `plans-tiles.js`, `plans-popover.js`).
 *
 * Leaf module: never imports `plans.js`, `plans-tiles.js` or `plans-popover.js`.
 */

import { ago, parse, span } from './core.js';
import { shortDueDate } from './model-selection-pure.js';
import { tp } from './i18n-pure.js';
import { formatDecimal } from './formats-pure.js';
import { QUOTA_RELIABILITY_KEYS, QUOTA_WINDOW_KEYS } from './account-quota-pure.js';

const WINDOW_KEY = QUOTA_WINDOW_KEYS;
const RELIABILITY_KEY = QUOTA_RELIABILITY_KEYS;
const TAG = { '5h': '5 h' };

// The windows longer than a week, until the server tells the start of their period.
export const MONTH_WINDOWS = new Set(['cycle', 'month']);
export const SVG_NS = 'http://www.w3.org/2000/svg';

export const UI_ENTRY_KEYS = new WeakMap();

export function entryKey(item) {
  const registered = item && UI_ENTRY_KEYS.get(item);
  if (registered) return registered;
  const id = item && item.cs && item.cs[0] && item.cs[0].id;
  return id == null ? item.provider : `${item.provider}:${id}`;
}

export const windowName = (f) => (WINDOW_KEY[f] ? tp(WINDOW_KEY[f]) : f);
export const reliabilityLabel = (f) => (RELIABILITY_KEY[f] ? tp(RELIABILITY_KEY[f]) : f);

export const tagLabel = (f) => (
  f === 'week' ? tp('machines.week_short')
    : (f === 'jour' || f === 'day') ? tp('machines.day_short')
      : (f === 'cycle' || f === 'month') ? tp('machines.month')
        : TAG[f] || f
);

/** "in 2 h" / "past (10 min ago)": human-readable reset deadline for tooltips. */
export function dueDate(iso) {
  const d = parse(iso);
  if (!d) return null;
  const s = (d.getTime() - Date.now()) / 1000;
  return s > 0 ? tp('machines.due_in', { duree: span(s) }) : tp('machines.past_reset', { ago: ago(iso) });
}

/** Ultra-compact reset countdown for cards and collapsed chips ("42m", "2h13", "4j"). */
export function compactDue(iso, nowMs) {
  const s = shortDueDate(iso, nowMs);
  if (!s) return null;
  return s.replace(/\u00a0min$/, 'm').replace(/\u00a0h$/, 'h').replace(/\u00a0j$/, 'j').replace(/\u00a0/g, '');
}

export function fmtPctTight(v) {
  if (v == null) return '—';
  const rounded = v >= 10 || Math.abs(v - Math.round(v)) < 0.05 ? Math.round(v) : Math.round(v * 10) / 10;
  return `${formatDecimal(rounded, 1)}%`;
}

export function chevronSvg(up) {
  const svg = document.createElementNS(SVG_NS, 'svg');
  svg.setAttribute('viewBox', '0 0 16 16');
  svg.setAttribute('aria-hidden', 'true');
  const p = document.createElementNS(SVG_NS, 'path');
  p.setAttribute('d', up ? 'M3.5 10 8 5.5 12.5 10' : 'M3.5 6 8 10.5 12.5 6');
  svg.appendChild(p);
  return svg;
}

export function chevronHorizSvg(right) {
  const svg = document.createElementNS(SVG_NS, 'svg');
  svg.setAttribute('viewBox', '0 0 16 16');
  svg.setAttribute('aria-hidden', 'true');
  const p = document.createElementNS(SVG_NS, 'path');
  p.setAttribute('d', right ? 'M6 3.5 10.5 8 6 12.5' : 'M10 3.5 5.5 8 10 12.5');
  svg.appendChild(p);
  return svg;
}
