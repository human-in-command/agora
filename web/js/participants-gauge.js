/*
 * Odea v2 — participants-gauge.js:
 * Context-window gauge rendering (`measureAge`, `measuresText`, `gauge`) and inline SVG
 * agent tool icons (`toolIcon`) for thread participants.
 *
 * Native ES module, no build tool; leaf module re-exported by `participants.js`.
 */

import { ago, h, parse, when } from './core.js';
import { tp } from './i18n-pure.js';
import { decimalMark } from './formats-pure.js';
import { GAUGE_THRESHOLD } from './sessions-pure.js';
import { toolOf } from './network-pure.js';

// -- context gauge -----------------------------------------------------------------------
//
// Only for a MEASURED session (the machine service of its machine reports model, context,
// mid-turn): without a measure, no gauge. A stale measure (live session, mute machine) keeps
// its figure, greyed, with its age: never read as fresh.

// the rule of thresholds (50 / 85) is in sessions-pure.js, a single source.
export { GAUGE_THRESHOLD };
const kTok = (n) => (n >= 1e6 ? `${decimalMark((n / 1e6).toFixed(n % 1e6 ? 2 : 0))} M`
  : n >= 1000 ? `${Math.round(n / 1000)} k` : String(n));
const thousands = (n) => String(n).replace(/\B(?=(\d{3})+(?!\d))/g, '\u202f');

/**
 * The age of the measure, sober: "3 min ago", "2 h ago", and the date beyond a day.
 * `measured_for`: when the value was taken, said by the machine; without it (old connector),
 * reception.
 */
export function measureAge(m) {
  const iso = m && (m.measured_for || m.measured_at);
  const d = iso && parse(iso);
  if (!d) return null;
  const s = (Date.now() - d.getTime()) / 1000;
  return s >= 45 && s >= 86400 ? tp('ppl.the_x', { quand: when(iso) }) : ago(iso);
}

// Keys, translated at use.
const RELIABILITY = { official: 'machines.reliability_official',
  observed: 'machines.reliability_observed', assumed: 'machines.reliability_assumed' };
const WINDOW_SOURCE = { connector: 'ppl.source_host', adapter: 'ppl.source_session',
  catalogue: 'ppl.source_catalog', modele: 'ppl.source_suffix', family: 'ppl.source_family' };

export function measuresText(m) {
  // states are never mute: a failure says its reason, a cumulative total does not compare to
  // a window, an old value is said.
  if (m.state === 'failed') {
    return [tp('ppl.measure_failed', { raison: m.reason || tp('machines.reason_unknown') }),
      measureAge(m) ? tp('ppl.said', { age: measureAge(m) }) : null].filter(Boolean).join(' · ');
  }
  const win = m.nature === 'cumulative' ? null : m.context_max != null
    ? `${thousands(m.context_used ?? 0)} / ${thousands(m.context_max)} (${m.percent} %)`
    : m.context_used != null ? tp('ppl.tokens_unknown_window', { n: thousands(m.context_used) }) : null;
  const total = m.nature === 'cumulative'
    ? tp('ppl.not_measurable') : null;
  const source = WINDOW_SOURCE[m.context_max_source];
  const reliability = RELIABILITY[m.context_max_reliability]
    ? tp(RELIABILITY[m.context_max_reliability]) : m.context_max_reliability;
  return [tp('ppl.context_of', { valeur: win || total || tp('ppl.not_measured') }),
    m.context_max != null && m.context_max_source && m.nature !== 'cumulative'
      ? tp('ppl.window_of', { source: source ? tp(source) : m.context_max_source,
        fiabilite: reliability ? ` (${reliability})` : '' }) : null,
    m.stale ? tp('ppl.stale_measure', { age: measureAge(m) })
      : measureAge(m) ? tp('machines.measured', { ago: measureAge(m) }) : null,
    m.value_stale ? tp('ppl.old_value') : null].filter(Boolean).join(' · ');
}

/**
 * The gauge: a bar, its figure (percentage, else absolute value) and the age of the measure.
 * `short`: in a participant badge. A failure renders its "failed" badge (the reason on
 * hover), a cumulative total its bare value, never a bar.
 */
export function gauge(m, short, opts) {
  const age = measureAge(m);
  const showAge = !!(age && (!(opts && opts.sansAgeFrais) || m.stale || m.state === 'failed'));
  if (m.state === 'failed') {
    return h('span', { class: `gauge echec${short ? ' brief' : ''}`,
      title: measuresText(m), role: 'img', 'aria-label': tp('ppl.measure_failed_short') },
      h('span', { class: 'jg-txt', text: tp('ppl.failed') }),
      showAge ? h('span', { class: 'jg-age', text: age }) : null);
  }
  const pct = m.percent;
  const tier = pct == null ? 'inconnue' : pct >= GAUGE_THRESHOLD.haut ? 'haut'
    : pct >= GAUGE_THRESHOLD.moyen ? 'moyen' : 'bas';
  const bar = h('span', { class: 'jg-bar', 'aria-hidden': 'true' },
    h('span', { class: 'jg-full', style: `width:${Math.max(0, Math.min(100, pct ?? 0))}%` }));
  const figure = pct != null ? `${pct} %`
    : m.nature === 'cumulative' ? tp('ppl.not_measurable_short') : kTok(m.context_used ?? 0);
  return h('span', { class: `gauge ${tier}${short ? ' brief' : ''}${m.in_turn ? ' tour' : ''}${m.stale ? ' perimee' : ''}${m.value_stale ? ' dimmed' : ''}`,
    title: measuresText(m), role: 'img',
    'aria-label': (pct != null ? tp('machines.context', { pct }) : tp('ppl.context_tokens', { n: kTok(m.context_used ?? 0) }))
      + (age ? tp('ppl.measured_comma', { age }) : '') + (m.stale ? tp('ppl.stale_comma') : '') },
    pct != null ? bar : null,
    h('span', { class: 'jg-txt', text: figure }),
    showAge ? h('span', { class: 'jg-age', text: age }) : null);
}

// -- the icon of an agent's tool -----------------------------------------------------------

const TOOL_STROKES = {
  claude: ['M12 3a9 9 0 1 1 0 18 9 9 0 0 1 0-18Z',
    'M6.4 6.4l11.2 11.2M17.6 6.4 6.4 17.6M12 3.8v16.4M3.8 12h16.4'],
  cursor: ['M12 3l7.8 4.5v9L12 21l-7.8-4.5v-9Z', 'M12 12V3M12 12l7.8 4.5M12 12l-7.8 4.5'],
  zcode: ['M12 3l9 9-9 9-9-9Z', 'M8 8h8l-8 8h8'],
  // Codex as a terminal, the ">_" prompt
  codex: ['M6 4h12a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2Z',
    'M8 9l3 3-3 3M13 15h3'],
  // Gemini as a four-pointed star with curved sides
  gemini: ['M12 3Q13.2 10.8 21 12Q13.2 13.2 12 21Q10.8 13.2 3 12Q10.8 10.8 12 3Z'],
  // OpenCode as its two brackets around a center square
  opencode: ['M9 3H4v18h5M15 3h5v18h-5', 'M10 9h4v6h-4z'],
  // Pi as the greek letter: a top bar over two legs
  pi: ['M4 5h16M9 5v14M15 5v14'],
  // DeepSeek Harness as a lowercase d: a ring with a stem on the right
  dsh: ['M12 3a9 9 0 1 1 0 18 9 9 0 0 1 0-18Z', 'M17 5v14'],
  // Mistral Vibe as its blocky M
  vibe: ['M2 3h4v4h4v3h4V7h4V3h4v18h-4v-9h-4v5h-4v-5H6v9H2z'],
  // Grok as its ring crossed by a slash
  grok: ['M12 3a9 9 0 1 1 0 18 9 9 0 0 1 0-18Z', 'M2 22L22 2'],
  autre: ['M12 3a9 9 0 1 1 0 18 9 9 0 0 1 0-18Z', 'M12 12h.01'],
};

export function toolIcon(agentKind) {
  const family = toolOf(agentKind);
  const NS = 'http://www.w3.org/2000/svg';
  const svg = document.createElementNS(NS, 'svg');
  for (const [k, v] of [['viewBox', '0 0 24 24'], ['width', '13'], ['height', '13'],
    ['aria-hidden', 'true'], ['class', `ppl-tool ic-outil-${family}`]]) svg.setAttribute(k, v);
  for (const d of TOOL_STROKES[family] || TOOL_STROKES.autre) {
    const p = document.createElementNS(NS, 'path');
    for (const [k, v] of [['d', d], ['fill', 'none'], ['stroke', 'currentColor'],
      ['stroke-width', d.endsWith('h.01') ? '2.6' : '1.4'], ['stroke-linecap', 'round'],
      ['stroke-linejoin', 'round']]) p.setAttribute(k, v);
    svg.appendChild(p);
  }
  return svg;
}
