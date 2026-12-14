/*
 * Agora v2 — sessions-gauges-pure.js: context thresholds, measurement state,
 * context/work gauge view models, and high-context alert predicate extracted
 * from sessions-pure.js (zero DOM, zero network).
 */

import { tp } from './i18n-pure.js';
import { decimalMark } from './formats-pure.js';

/**
 * THE rule of context thresholds, a single source: neutral under `moyen` (50%), orange from
 * `moyen`, red from `haut` (85%). Read by the Sessions view (`ringLevel`, gauges), the
 * gauge of Network and thread (participants.js, which re-exports it) and the plans.
 */
export const GAUGE_THRESHOLD = Object.freeze({ haut: 85, moyen: 50 });

/**
 * Beyond this context percentage, "For You" flags it (85 exactly does not ring: "beyond")
 * and the Sessions view puts a red mark.
 */
export const ALERT_THRESHOLD = GAUGE_THRESHOLD.haut;

/**
 * The level of the context ring: `bas`, `moyen` (from GAUGE_THRESHOLD.moyen), `haut` (beyond
 * `ALERT_THRESHOLD`), `inconnu` without a measure.
 */
export function ringLevel(p) {
  if (p == null || !Number.isFinite(Number(p))) return 'inconnu';
  return p > ALERT_THRESHOLD ? 'haut' : p >= GAUGE_THRESHOLD.moyen ? 'moyen' : 'bas';
}

/** The size of the context window, short: "1 M", "200 k". */
export function maxText(n) {
  const v = Number(n);
  if (!Number.isFinite(v) || v <= 0) return null;
  if (v >= 1e6) return decimalMark(`${Math.round(v / 1e5) / 10} M`);
  return `${Math.round(v / 1e3)} k`;
}

/**
 * The state of a session's context measure: states are never mute: `echec` (reading failed
 * in the tool, the reason is there), `cumul` (a sum that never goes down: never a
 * percentage), `sans_fenetre` (the value is there, not the window), `perimee` (the value is
 * over an hour old), `mesuree`, `non_mesuree`; null without any measures object at all.
 */
export function measureState(m) {
  if (!m) return null;
  if (m.state === 'failed') return 'echec';
  if (m.context_used == null) return 'non_mesuree';
  if (m.nature === 'cumulative') return 'cumul';
  if (m.value_stale) return 'perimee';
  if (m.percent == null) return m.context_max == null ? 'sans_fenetre' : 'depasse';
  return 'mesuree';
}

/**
 * What the context column displays, honest in each state: the percentage; "not measurable"
 * when the tool does not say the current fill (Cursor: a counter does not answer "is it
 * full?", the user's decision); the value alone without a window; a short "failed" (the
 * reason is on hover); the dash of absence.
 */
export function contextText(m) {
  const e = measureState(m);
  if (e == null || e === 'non_mesuree') return '—';
  if (e === 'echec') return tp('ss.ctx_fail');
  if (e === 'cumul') return tp('ss.ctx_unmeasurable');
  if (e === 'sans_fenetre' || e === 'depasse') return maxText(m.context_used) ?? String(m.context_used);
  return `${m.percent} %`;
}

/**
 * The hover of the column: the reason of the failure, the nature of the value, the age and
 * source of the window; `''` with nothing to say.
 */
export function contextTitle(m) {
  if (!m) return '';
  const l = [];
  if (m.state === 'failed') l.push(tp('ss.ctx_fail_reason', { raison: m.reason || tp('ss.ctx_unknown_reason') }));
  if (m.nature === 'cumulative') {
    l.push(tp('ss.ctx_cumul_tip'));
  }
  if (m.context_used != null && m.context_max != null && m.nature !== 'cumulative') {
    l.push(tp('ss.ctx_pct_of', { p: m.percent, max: maxText(m.context_max) }));
  }
  if (m.context_used != null && m.context_max == null) l.push(tp('ss.ctx_unknown_win'));
  if (m.context_used != null && m.context_max != null && m.percent == null
    && m.nature !== 'cumulative') l.push(tp('ss.ctx_over_win'));
  if (m.value_stale) l.push(tp('ss.ctx_stale'));
  return l.join(' · ');
}

/**
 * The "Work" gauge of a card or row: `part` is the share of the last hour worked (0 to 1,
 * `timePart`), null without a measure: the dash says so, never a false 0. `niveau`:
 * `travail` (blue), `zero` (greyed: nothing worked), `inconnu`.
 */
export function workGauge(part) {
  if (part == null || !Number.isFinite(part)) {
    return { nom: tp('ss.gauge_work'), texte: '—', niveau: 'inconnu', part: 0,
      titre: tp('ss.gauge_work_unknown') };
  }
  const min = Math.round(part * 60);
  return { nom: tp('ss.gauge_work'), texte: `${min} min/h`, niveau: min > 0 ? 'travail' : 'zero',
    part: Math.max(0, Math.min(1, part)),
    titre: tp('ss.gauge_work_tip', { min }) };
}

/**
 * The "Context" gauge: figure written, level (low / medium / high), or the state spelled
 * out: "not measured", "failed", "not measurable" (Cursor cumulative), "N k · no window".
 * `part`: the fill from 0 to 1 (0 if no percentage). `unreachable`: the measure of a lost
 * session is not shown.
 */
export function contextGauge(m, unreachable = false) {
  const name = tp('ss.gauge_ctx');
  const e = measureState(m);
  if (e === 'echec') return { nom: name, texte: tp('ss.ctx_fail'), niveau: 'echec', part: 0, titre: contextTitle(m) };
  if (unreachable || e == null || e === 'non_mesuree') {
    return { nom: name, texte: tp('ss.ctx_unmeasured'), niveau: 'inconnu', part: 0, titre: tp('ss.ctx_unmeasured_tip') };
  }
  if (e === 'cumul') return { nom: name, texte: tp('ss.ctx_unmeasurable'), niveau: 'cumul', part: 0, titre: contextTitle(m) };
  if (e === 'sans_fenetre' || e === 'depasse') {
    return { nom: name, texte: tp('ss.ctx_no_win', { val: contextText(m) }), niveau: 'inconnu', part: 0, titre: contextTitle(m) };
  }
  const p = m.percent;
  return { nom: name, texte: `${p} %`, niveau: e === 'perimee' ? 'perimee' : ringLevel(p),
    part: Math.max(0, Math.min(1, p / 100)), titre: contextTitle(m) || tp('ss.ctx_pct', { p }) };
}

/** The red mark next to the name: context beyond `ALERT_THRESHOLD`. */
export function contextTooLarge(s) {
  const p = s && s.metrics && s.metrics.percent != null ? s.metrics.percent : null;
  return !s.ended_at && p != null && p > ALERT_THRESHOLD;
}
