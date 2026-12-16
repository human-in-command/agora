// The session level / model pill, pure logic (neither DOM nor network:
// tests/front/modele-pur-159.test.mjs).
//
// ONE writing rule, wherever the human reads the tier/model of a session:
//   - when the Odea cognitive level is known (basic / standard / advanced / expert / max),
//     the pill shows the translated level label ("Avancé" / "Advanced"), and keeps the
//     raw model identifier + reasoning effort on hover;
//   - when no level is resolved, fallback to the short label of the model, then the effort
//     if known ("Sonnet 5.5 · medium"), or the model alone (never "tool default").

/**
 * The short label of a model. `m`: an identifier ("claude-sonnet-5-5", "account:…/GLM-5.3")
 * or a catalogue entry `{id, libelle}`, whose declared `libelle` wins. Claude: "Sonnet 5.5"
 * (a suffix that is not a date is kept: "Opus 5.5 Fast"); the other families read their brand
 * on the last segment ("GPT-6 Luna", "Grok 4.7", "Mistral Large 4.0", "GLM-5.3 Flash", the
 * free models stripped of their "-free" suffix); otherwise the last segment as served.
 * '' if unknown.
 */
// @ts-check

/**
 * A catalogue model entry: its declared label wins over the identifier.
 * @typedef {object} CatalogModel
 * @property {string} id
 * @property {string} [libelle]
 */

/**
 * A resolved Odea cognitive level.
 * @typedef {object} LevelInfo
 * @property {number} rank
 * @property {string} key
 * @property {string} label
 */

/**
 * The model pill as data.
 * @typedef {object} ModelPill
 * @property {string} modele
 * @property {string|null} effort
 * @property {LevelInfo|null} niveau
 * @property {string} texte
 * @property {string} titre
 */

import { tp } from './i18n-pure.js';

const LEVEL_RANK_TO_KEY = {
  10: 'basic',
  20: 'standard',
  30: 'advanced',
  40: 'expert',
  50: 'max',
};

const LEVEL_KEY_TO_RANK = {
  basic: 10, standard: 20, advanced: 30, expert: 40, max: 50,
  'small-hands': 10, small_hands: 10, 'small hands': 10, helper: 10,
  'petite-main': 10, 'petite main': 10, petite_main: 10,
  agent: 20,
  coordinator: 30, coordinateur: 30,
  'no-one-else': 50, no_one_else: 50, 'no one else': 50,
};

/**
 * Resolves an Odea cognitive level reference (slug, numeric rank, or `{rank|key|role}`
 * object) into `{rank, key, label}` localized in the active UI language, or null.
 */
/**
 * @param {number|string|{rank?: number, key?: string, role?: string, level?: unknown, requested_level?: unknown}|null} level
 * @returns {LevelInfo|null}
 */
export function sessionLevelInfo(level) {
  if (level == null) return null;
  if (typeof level === 'object') {
    const requested = sessionLevelInfo(level.requested_level);
    if (requested) return requested;
    if (level.rank == null && level.key == null && Object.hasOwn(level, 'level')) {
      const derived = sessionLevelInfo(level.level);
      if (derived) return derived;
    }
    const ref = level.rank != null ? level.rank : (level.key != null ? level.key : level.role);
    return sessionLevelInfo(ref);
  }
  let rank = null;
  if (typeof level === 'number') {
    if (LEVEL_RANK_TO_KEY[level]) rank = level;
  } else {
    const s = String(level).trim().toLowerCase();
    if (/^\d+$/.test(s)) {
      const n = Number(s);
      if (LEVEL_RANK_TO_KEY[n]) rank = n;
    } else if (LEVEL_KEY_TO_RANK[s]) {
      rank = LEVEL_KEY_TO_RANK[s];
    }
  }
  if (!rank) return null;
  return { rank, key: LEVEL_RANK_TO_KEY[rank], label: tp(`tier.${rank}.label`) };
}

/**
 * @param {string|CatalogModel|null|undefined} m
 * @returns {string}
 */
export function briefLabel(m) {
  const id = typeof m === 'string' ? m : String((m && m.id) || '');
  const lib = m && typeof m === 'object' ? String(m.libelle || '').trim() : '';
  if (lib) return lib;
  const c = /^claude-([a-z]+)-(\d+)(?:-(\d{1,2}))?(?:-([a-z]\w*))?(?:-\d{8})?$/i.exec(id);
  if (c) {
    const fam = c[1][0].toUpperCase() + c[1].slice(1).toLowerCase();
    return `${fam} ${c[2]}${c[3] ? '.' + c[3] : ''}${c[4] ? ' ' + c[4][0].toUpperCase() + c[4].slice(1) : ''}`;
  }
  const g = /^gemini-(\d+(?:\.\d+)?)-([a-z]+)(?:-(lite|pro|low|medium|high|xhigh|max|thinking))?$/i.exec(id);
  if (g) {
    const fam = g[2][0].toUpperCase() + g[2].slice(1).toLowerCase();
    const suf = g[3] && /^(lite|pro)$/i.test(g[3]) ? ` ${g[3][0].toUpperCase()}${g[3].slice(1).toLowerCase()}` : '';
    return `${fam} ${g[1]}${suf}`;
  }
  const seg = id.split('/').pop();
  const word = (w) => (/^deepseek$/i.test(w) ? 'DeepSeek'
    : /^v\d/i.test(w) ? `V${w.slice(1)}`
    : /^[a-z]+\d+$/i.test(w) ? w.toUpperCase()
      : `${w[0].toUpperCase()}${w.slice(1).toLowerCase()}`);
  const joinParts = (rest) => {
    const out = [];
    for (const p of rest.split('-').filter(Boolean)) {
      if (/^\d/.test(p)) {
        if (out.length && /^\d/.test(out[out.length - 1])) out[out.length - 1] += `.${p}`;
        else out.push(p);
      } else out.push(word(p));
    }
    return out.join(' ');
  };
  let b;
  if ((b = /^gpt-(.+)$/i.exec(seg))) return `GPT-${joinParts(b[1])}`;
  if ((b = /^grok-(.+)$/i.exec(seg))) return `Grok ${joinParts(b[1])}`;
  if ((b = /^composer-(.+)$/i.exec(seg))) return `Composer ${joinParts(b[1])}`;
  if ((b = /^mistral-(.+)$/i.exec(seg))) return `Mistral ${joinParts(b[1])}`;
  if ((b = /^glm-(.+)$/i.exec(seg))) return `GLM-${joinParts(b[1])}`;
  if (/^free$/i.test(seg)) return 'Free';
  if (/-free$/i.test(seg)) return joinParts(seg.replace(/-free$/i, ''));
  return seg;
}

/**
 * The effort level of a session, as served by the views (`{level, source}` or plain string);
 * null if unknown.
 */
/**
 * @param {string|{level?: string, niveau?: string, source?: string}|null} e
 * @returns {string|null}
 */
export function effortLevel(e) {
  if (typeof e === 'string') {
    const s = e.trim();
    return s || null;
  }
  const n = e && (e.level != null ? e.level : e.niveau);
  const s = n != null ? String(n).trim() : '';
  return s || null;
}

/**
 * The pill, as data: `{modele, effort, niveau, texte, titre}`, or null when neither a model
 * nor a cognitive level is known (nothing is shown). When `level` resolves to an Odea tier,
 * `texte` is the translated tier label ("Avancé" / "Advanced") and `titre` carries the raw
 * model identifier + reasoning effort on hover; otherwise `texte` falls back to
 * "Sonnet 5.5 · medium" or "Sonnet 5.5".
 */
/**
 * @param {string|CatalogModel|null|undefined} model
 * @param {string|{level?: string, niveau?: string, source?: string}|null} [effort]
 * @param {number|string|null} [level]
 * @returns {ModelPill|null}
 */
export function modelPill(model, effort, level = null) {
  const id = typeof model === 'string' ? model : String((model && model.id) || '');
  const brief = model ? briefLabel(model) : '';
  const lvl = sessionLevelInfo(level);
  if (!brief && !lvl) return null;
  const eff = effortLevel(effort);
  const title = [];
  if (brief) {
    title.push(tp('modele.tip_model', { id: id || brief }));
  }
  if (eff) {
    const src = effort && typeof effort === 'object' ? effort.source : 'metric';
    title.push(tp('modele.tip_effort', { niveau: eff, source: src === 'metric'
      ? tp('modele.src_measured') : tp('modele.src_requested') }));
  }
  if (!title.length && lvl) {
    title.push(tp('modele.tip_level', { niveau: lvl.label }));
  }
  const texte = lvl ? lvl.label : (eff ? `${brief} · ${eff}` : brief);
  return { modele: brief, effort: eff, niveau: lvl, texte, titre: title.join('\n') };
}
