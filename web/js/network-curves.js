/*
 * Odea v2 — the user's interface, network-curves.js:
 * the curves of the Network view cards: tokens produced over the last hour and over the day,
 * the signature of a card detail. Owner of the curve reads (`graph.courbesLecture`,
 * `graph.courbesJourLecture`).
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, agoView, api, h, sessionAddress, textPresence } from './core.js';
import { DAY_CURVE, TOKENS_CURVE, curvePath, tokenSeries } from './network-pure.js';
import { formatAgentAddress } from './agent-address-pure.js';
import { graph } from './network-graph.js';
import { periodLabel } from './network.js';
import { recentMin, relayedText, sessionDrawnThreads } from './network-facts.js';
import { tp } from './i18n-pure.js';
import { unfilteredPath } from './context-filter-pure.js';


/** What `detailsSession` reads, for the card signature. */
export function detailSig(s) {
  return [formatAgentAddress(s, { shortModel: false }) || sessionAddress(s), textPresence(s), agoView(s), s.waiting, s.warning_code,
    (s.liaisons || []).join(','), s.handed_off ? relayedText(s) : '', s.messages, s.recent,
    sessionDrawnThreads(s), s.state, periodLabel(), recentMin()].join('~');
}

/**
 * The curve of tokens produced over the last hour, in 5 min slices: real data, where an
 * animation used to beat. Nothing while the session produced nothing.
 */
export function tokensCurve(seriesEntry, title = tp('net.curve_1h')) {
  const L = 64, H = 16;
  const t = curvePath(seriesEntry, L, H);
  if (!t) return null;
  const el = h('span', { class: 'gl-curve', title: title });
  const SVG = 'http://www.w3.org/2000/svg';
  const node = (tag, attrs) => {
    const n = document.createElementNS(SVG, tag);
    for (const [k, v] of Object.entries(attrs)) n.setAttribute(k, String(v));
    return n;
  };
  const svg = node('svg', { width: L, height: H, viewBox: `0 0 ${L} ${H}`, 'aria-hidden': 'true' });
  svg.append(node('path', { d: t.aire, class: 'aire' }), node('path', { d: t.ligne, class: 'ligne' }),
    node('circle', { cx: t.fin[0], cy: t.fin[1], r: 2, class: 'fin' }));
  el.append(svg);
  return el;
}

/**
 * The card curves: GET /api/v3/activity/history over the last hour, reread at most once a
 * minute (the measure is per minute), only when a card is on screen; cards redraw on
 * arrival. Never filtered: a displayed card shows its own session's consumption.
 */
export function readCurves() {
  const c = graph.courbesLecture || (graph.courbesLecture = { lu: 0, enVol: false });
  if (c.enVol || Date.now() - c.lu < 60000) return;
  c.enVol = true;
  api('GET', unfilteredPath(`/api/v3/activity/history?since=${TOKENS_CURVE.minutes}&step=${TOKENS_CURVE.pas}`))
    .then((hist) => {
      graph.courbes = tokenSeries(hist);
      c.lu = Date.now();
      dispatchEvent(new Event('odea:activite'));
    }, () => { c.lu = Date.now(); })
    .finally(() => { c.enVol = false; });
}

/**
 * the 24 h by 30 min, for the card of a session that produced nothing over the last hour;
 * reread at most every 5 min.
 */
export function readCurvesDay() {
  const c = graph.courbesJourLecture || (graph.courbesJourLecture = { lu: 0, enVol: false });
  if (c.enVol || Date.now() - c.lu < 300000) return;
  c.enVol = true;
  api('GET', unfilteredPath(`/api/v3/activity/history?since=${DAY_CURVE.minutes}&step=${DAY_CURVE.pas}`))
    .then((hist) => {
      graph.courbesJour = { series: tokenSeries(hist, DAY_CURVE.minutes / DAY_CURVE.pas),
        debutMs: Date.parse(hist.start) };
      c.lu = Date.now();
      dispatchEvent(new Event('odea:activite'));
    }, () => { c.lu = Date.now(); })
    .finally(() => { c.enVol = false; });
}
