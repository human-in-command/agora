// The "model · effort" pill of a session, pure logic (no imports, neither DOM nor network:
// tests/front/modele-pur-159.test.mjs).
//
// ONE writing rule, wherever the human reads the model of a session:
//   - the short label of the model, then the effort if known: "Sonnet 5.5 · medium";
//   - unknown effort: the model alone (never "tool default");
//   - the raw identifier and the source of the effort on hover.

/**
 * The short label of a model. `m`: an identifier ("claude-sonnet-5-5", "account:…/GLM-5.3")
 * or a catalogue entry `{id, libelle}`, whose declared `libelle` wins. Claude: "Sonnet 5.5"
 * (a suffix that is not a date is kept: "Opus 5.5 Fast"); otherwise the last segment of the
 * identifier. '' if unknown.
 */
import { tp } from './i18n-pure.js';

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
  return id.split('/').pop();
}

/**
 * The effort level of a session, as served by the views (`{level, source}` or plain string);
 * null if unknown.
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
 * The pill, as data: `{modele, effort, texte, titre}`, or null without a model (nothing is
 * shown). `texte` = "Sonnet 5.5 · medium" or "Sonnet 5.5"; `titre` = the raw identifier,
 * then the source of the effort (`metric`: served, read by the connector; otherwise
 * requested at spawn).
 */
export function modelPill(model, effort) {
  const id = typeof model === 'string' ? model : String((model && model.id) || '');
  const brief = model ? briefLabel(model) : '';
  if (!brief) return null;
  const tier = effortLevel(effort);
  const title = [tp('modele.tip_model', { id: id || brief })];
  if (tier) {
    const src = effort && typeof effort === 'object' ? effort.source : 'metric';
    title.push(tp('modele.tip_effort', { niveau: tier, source: src === 'metric'
      ? tp('modele.src_measured') : tp('modele.src_requested') }));
  }
  return { modele: brief, effort: tier, texte: tier ? `${brief} · ${tier}` : brief,
    titre: title.join('\n') };
}
