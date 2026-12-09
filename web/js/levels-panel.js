/*
 * Agora v2 — the user's interface, levels-panel.js:
 * the "Levels" panel opened from the subscription ribbon (plans.js). Read in two seconds,
 * without scrolling: one tile per cognitive level with the model it gives right now, the
 * subscriptions with their pressure over 7 days, the latest handoffs and launches. A tile
 * opens the candidates of its level and the sessions working at it, in place of the rest.
 *
 * Data: GET /api/v3/ui/model-selection/panel, read when the panel opens and at each tick of
 * the ribbon while it stays open. The texts come from levels-panel-pure.js.
 */

import { clear, h, when } from './core.js';
import { workingOnes } from './activity.js';
import { tp } from './i18n-pure.js';
import { levelTiles, accountLines, trendPaths, handoffLines, launchLines,
         levelDetail } from './levels-panel-pure.js';

const SVG_NS = 'http://www.w3.org/2000/svg';
const SPARK_W = 200;
const SPARK_H = 28;

// What the panel shows below the tiles: null (the overview), a rank (the detail of a level)
// or, on phones, 'handoffs' / 'launches'. Kept across the redraws of the ribbon.
let shown = null;

/** Back to the overview, for the next opening. */
export function resetLevelsPanel() { shown = null; }

function svgEl(tag, attrs) {
  const el = document.createElementNS(SVG_NS, tag);
  for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, v);
  return el;
}

function spark(history) {
  const { line, area } = trendPaths(history, SPARK_W, SPARK_H);
  const base = String(SPARK_H - 1);
  const svg = svgEl('svg', { viewBox: `0 0 ${SPARK_W} ${SPARK_H}`, preserveAspectRatio: 'none',
    class: 'lv-spark', 'aria-hidden': 'true' });
  svg.appendChild(svgEl('line', { x1: '0', x2: String(SPARK_W), y1: '1.5', y2: '1.5', class: 'lv-spark-top' }));
  svg.appendChild(svgEl('line', { x1: '0', x2: String(SPARK_W), y1: base, y2: base, class: 'lv-spark-base' }));
  if (line) {
    svg.appendChild(svgEl('path', { d: area, class: 'lv-spark-area' }));
    svg.appendChild(svgEl('path', { d: line, class: 'lv-spark-line' }));
  }
  return svg;
}

function tile(t, show) {
  const on = shown === t.rank;
  return h('button', {
    class: 'lv-tile',
    type: 'button',
    dataset: { key: `t${t.rank}` },
    'aria-pressed': on ? 'true' : 'false',
    onclick: show(on ? null : t.rank),
  },
  h('span', { class: 'lv-level', text: t.label }),
  h('span', { class: 'lv-model', text: t.model }),
  h('span', { class: `lv-note${t.warn ? ' warn' : ''}`, text: t.note }),
  t.working == null ? null : h('span', { class: 'lv-working' },
    h('i', { class: `lv-dot${t.working ? ' on' : ''}`, 'aria-hidden': 'true' }),
    t.working ? tp('levels.working_n', { n: t.working }) : tp('levels.working_none')));
}

function accountsTable(lines) {
  const col = (key, cls) => h('span', { class: cls || null, role: 'columnheader', text: tp(key) });
  const head = h('div', { class: 'lv-acc lv-head', role: 'row' },
    col('levels.col_order'), col('levels.col_account'), col('levels.col_week', 'lv-c-spark'),
    col('levels.col_pressure'), col('levels.col_used'), col('levels.col_reset', 'lv-c-reset'));
  const rows = lines.map((l) => h('div', { class: `lv-acc${l.off ? ' off' : ''}`, role: 'row' },
    h('span', { class: 'lv-order', role: 'cell', text: l.order }),
    h('b', { class: 'lv-acc-name', role: 'cell', title: l.state || null, text: l.name }),
    h('span', { class: 'lv-c-spark', role: 'cell' }, spark(l.history)),
    h('span', { class: 'lv-pressure', role: 'cell' }, h('b', { text: l.pressure }),
      l.trend ? h('i', { title: tp('levels.trend_tip'), text: l.trend }) : null),
    h('span', { class: 'lv-used', role: 'cell', text: l.used }),
    h('span', { class: 'lv-c-reset', role: 'cell', text: l.state || l.reset })));
  return h('div', { class: 'lv-accounts', role: 'table', 'aria-label': tp('levels.accounts_aria') }, head, ...rows);
}

function row(l, close) {
  const inner = [
    h('time', { datetime: l.at, text: when(l.at) }),
    h('span', { class: 'lv-who', text: l.name }),
    h('span', { class: 'lv-what' },
      h('span', { class: l.warn ? 'warn' : null, text: l.how }), ' · ',
      l.from ? `${l.from} → ` : null, h('b', { text: l.model })),
  ];
  return l.href ? h('a', { class: 'lv-row', href: l.href, onclick: close }, ...inner)
    : h('div', { class: 'lv-row' }, ...inner);
}

function list(key, title, lines, close) {
  return h('section', { class: 'lv-list', dataset: { list: key } },
    h('h3', { class: 'lv-title', text: title }),
    ...(lines.length ? lines.map((l) => row(l, close))
      : [h('p', { class: 'lv-empty', text: tp('levels.list_empty') })]));
}

function detail(view, rank, working, names, close) {
  const d = levelDetail(view, rank, working, names);
  return h('div', { class: 'lv-two' },
    h('section', { class: 'lv-list' },
      h('h3', { class: 'lv-title', text: tp('levels.candidates', { niveau: d.label }) }),
      ...(d.candidates.length
        ? d.candidates.map((c) => h('div', { class: `lv-cand${c.won ? ' won' : ''}` },
          h('b', { text: c.model }), h('span', { text: c.account }), h('span', { class: 'lv-why', text: c.why })))
        : [h('p', { class: 'lv-empty', text: tp('levels.none') })])),
    h('section', { class: 'lv-list' },
      h('h3', { class: 'lv-title', text: tp('levels.working_title') }),
      ...(d.working.length
        ? d.working.map((s) => h('a', { class: 'lv-cand lv-at-work', href: s.href, onclick: close },
          h('b', { text: s.name }), h('span', { class: 'lv-why', text: s.model })))
        : [h('p', { class: 'lv-empty', text: tp('levels.working_none') })]),
      d.more ? h('a', { class: 'lv-more', href: '/sessions', onclick: close, text: tp('levels.more', { n: d.more }) }) : null));
}

/**
 * The panel, from the view of GET /api/v3/ui/model-selection/panel (null while it is being
 * read, or when that read `failed`). `names`: provider → name shown by the ribbon.
 * `onClose` closes it.
 */
export function renderLevelsPanel(view, names, onClose, failed) {
  const pop = h('div', { class: 'pl-pop pl-levels-pop', role: 'dialog', 'aria-label': tp('forfaits.levels_aria') });
  const show = (next) => (ev) => {
    // The redraw detaches the target: without this, the ribbon would see a click outside.
    ev.stopPropagation();
    const key = ev.currentTarget.dataset.key;
    shown = next;
    fill();
    const again = (key && pop.querySelector(`[data-key="${key}"]`)) || pop.querySelector('button');
    if (again) again.focus();
  };
  function fill() {
    const working = workingOnes();
    const isLevel = typeof shown === 'number';
    clear(pop);
    pop.dataset.shown = isLevel ? 'level' : shown || 'all';
    pop.appendChild(h('div', { class: 'pl-pop-head' },
      h('div', { class: 'pl-pop-title' },
        shown === null ? null : h('button', { class: 'lv-back', type: 'button',
          'aria-label': tp('levels.back'), text: '‹', onclick: show(null) }),
        h('b', { text: tp('forfaits.levels_title') })),
      h('button', { class: 'pl-pop-close', type: 'button',
        'aria-label': tp('forfaits.close'), text: '✕', onclick: onClose })));
    if (!view) {
      pop.appendChild(h('p', { class: 'lv-empty', text: tp(failed ? 'levels.failed' : 'levels.loading') }));
      return;
    }
    pop.appendChild(h('div', { class: 'lv-tiles' },
      ...levelTiles(view, working, names).map((t) => tile(t, show))));
    if (isLevel) {
      pop.appendChild(detail(view, shown, working, names, onClose));
      return;
    }
    const accounts = accountLines(view, names, Date.now());
    if (accounts.length) pop.appendChild(accountsTable(accounts));
    pop.appendChild(h('div', { class: 'lv-two lv-lists' },
      list('handoffs', tp('levels.handoffs'), handoffLines(view), onClose),
      list('launches', tp('levels.launches'), launchLines(view), onClose)));
    pop.appendChild(h('div', { class: 'lv-tabs' },
      h('button', { type: 'button', text: tp('levels.handoffs_short'), onclick: show('handoffs') }),
      h('button', { type: 'button', text: tp('levels.launches_short'), onclick: show('launches') })));
  }
  fill();
  return pop;
}
