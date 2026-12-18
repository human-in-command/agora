// @ts-check
/*
 * Odea v2 — machines-models-pure.js: the model choice of a spawn: the catalogue, Odea's default and the tool's, the labels of the list, the short list and its keyboard, and what the launch body carries. It reads the effort module: layer 1.
 *
 * Pure logic: neither DOM nor network.
 */

import { tn, tp } from './i18n-pure.js';
import { bodyEffort } from './machines-effort-pure.js';

// -- model (search) of a spawn
// ---------------------------------------------------------------
//
// A tool can declare ~256 models (labels up to 60 characters). The selector only shows a
// short list; without a choice, no field is sent: it is the tool's default. No more spawn
// mode (`plan`, `ask` removed): every spawned session works as a full agent, no body carries
// `mode` nor `modes`.

/** Label of a model, bounded like the server (`MODEL_LABEL_MAX`). */
export const MODEL_LABEL_MAX = 60;

/**
 * The catalogue as the offer carries it (`{id, label, default}` objects or plain model ID
 * strings), in order: empty identifier, unknown shape and duplicate discarded; only the
 * first `default` is kept.
 */
export function modelCatalog(raw) {
  const out = [];
  const seenOnes = new Set();
  let defaultTaken = false;
  for (const m of raw || []) {
    if (typeof m === 'string') {
      const id = m.trim().slice(0, 100);
      if (!id || seenOnes.has(id)) continue;
      seenOnes.add(id);
      out.push({ id, label: id.split('/').pop().slice(0, MODEL_LABEL_MAX), default: false });
      continue;
    }
    if (!m || typeof m !== 'object') continue;
    const id = typeof m.id === 'string' ? m.id.trim().slice(0, 100) : '';
    if (!id || seenOnes.has(id)) continue;
    seenOnes.add(id);
    const lib = (typeof m.label === 'string' ? m.label.trim() : '').slice(0, MODEL_LABEL_MAX);
    const fallback = !!m.default && !defaultTaken;
    defaultTaken = defaultTaken || !!m.default;
    out.push({ id, label: lib || id.split('/').pop(), default: fallback });
  }
  return out;
}

/**
 * Odea's default model for the tool of an offer (`agora_model`, set in odea.yaml), if it
 * is in the catalogue of its machine: the id of a model of this catalogue, or null.
 */
export function agoraModel(catalogue, agora) {
  const a = typeof agora === 'string' ? agora.trim() : '';
  if (!a) return null;
  return modelCatalog(catalogue).some((m) => m.id === a) ? a : null;
}

/**
 * The model on which an offer's selector opens: Odea's default if it is in the catalogue,
 * otherwise '' (the tool's default).
 */
export function initialModel(offer) {
  const o = offer || {};
  return agoraModel(o.models, o.agora_model) || '';
}

/**
 * The label of a catalogue line: "· Odea default" for Odea's default, "· default" for that
 * of the tool.
 */
function lineLabel(m, agora) {
  if (agora && m.id === agora) return tp('machines.model_agora_default', { nom: m.label });
  return m.default ? tp('machines.model_default', { nom: m.label }) : m.label;
}

/**
 * The label of the closed button. Without a choice (or a choice gone from the catalogue):
 * the tool's default, named when known. A chosen model that IS the default says "· default";
 * Odea's default (`odea`), "· Odea default".
 */
export function chosenModelLabel(catalogue, chosen, agora) {
  const cat = modelCatalog(catalogue);
  const d = cat.find((m) => m.default) || null;
  const m = chosen ? cat.find((x) => x.id === chosen) : null;
  if (!m) return d ? tp('machines.tool_default_named', { nom: d.label }) : tp('machines.tool_default');
  return lineLabel(m, agoraModel(cat, agora));
}

/** Under the list: nothing if it is complete; otherwise how many to narrow down. */
export function listText(result) {
  const r = result || { lignes: [], reste: 0 };
  if (!r.lignes.length) return tp('machines.no_model');
  if (!r.reste) return '';
  return tn('machines.model_others', r.reste);
}

/**
 * Where to place the highlight at opening: the current choice, else the first line. Empty
 * `id`: the tool's default.
 */
export function currentIndex(lines, id) {
  const i = (lines || []).findIndex((l) => l.id === (id || ''));
  if (i >= 0) return i;
  return lines && lines.length ? 0 : -1;
}

/**
 * The keyboard of the open selector. `etat`: `{index, n, requete}`. `action`: `rien` (the
 * highlight may have moved), `choisir`, `effacer` (Escape with a search: empty it, do not
 * close), `fermer`.
 */
export function pickerKey(state, key) {
  const n = state.n || 0;
  const index = state.index;
  if (key === 'ArrowDown') {
    if (!n) return { index: -1, action: 'rien' };
    return { index: index < 0 ? 0 : Math.min(n - 1, index + 1), action: 'rien' };
  }
  if (key === 'ArrowUp') {
    if (!n) return { index: -1, action: 'rien' };
    return { index: index <= 0 ? 0 : index - 1, action: 'rien' };
  }
  if (key === 'Home') return { index: n ? 0 : -1, action: 'rien' };
  if (key === 'End') return { index: n ? n - 1 : -1, action: 'rien' };
  if (key === 'Enter') {
    if (index >= 0 && index < n) return { index, action: 'choisir' };
    return { index, action: 'rien' };
  }
  if (key === 'Escape') {
    if (state.requete) return { index: n ? 0 : -1, action: 'effacer' };
    return { index, action: 'fermer' };
  }
  return { index, action: 'rien' };
}

/**
 * The model identifier to send, or null (tool default, or outside the catalogue).
 */
export function sentModel(model, catalogue) {
  const m = typeof model === 'string' ? model.trim() : '';
  if (!m) return null;
  return modelCatalog(catalogue).some((x) => x.id === m) ? m : null;
}

/**
 * The model of a spawn as the server must read it: the chosen id; when none is
 * chosen, the catalogue default the form already names ("Tool default · X") —
 * the proposed model is the launched model, never a server-side level pick
 * the form did not show (#1039). '' only when Odea has a default and the
 * catalogue names none; null when there is nothing to distinguish.
 */
export function creationModel(model, catalogue, agora) {
  const mid = sentModel(model, catalogue);
  if (mid) return mid;
  const d = modelCatalog(catalogue).find((m) => m.default);
  if (d) return d.id;
  return agoraModel(catalogue, agora) ? '' : null;
}

/**
 * The `model` field of the body of POST …/launch, according to `creationModel`: absent,
 * the server applies Odea's default if it has one, else the tool serves its own. Never a
 * `mode`.
 */
export function launchFields(model, catalogue, agora = null) {
  const mid = creationModel(model, catalogue, agora);
  return mid !== null ? { model: mid } : {};
}

/**
 * The selection fields (`level` OR `model` + `reasoning`) of POST …/launch.
 * When a cognitive tier (`level`) was chosen from the arbitration cards and not
 * overridden by a manual model or effort pick, only `level` is sent so the server
 * picks the tier's model/effort and persists `requested_level` (never rejected by
 * CheckLevelWithoutExplicitChoice).
 */
export function launchSelectionFields({ level = '', model = '', catalogue = [], agora = null, effort = '' } = {}) {
  const lv = typeof level === 'string' ? level.trim().toLowerCase() : '';
  if (lv) return { level: lv };
  return {
    ...launchFields(model, catalogue, agora),
    ...bodyEffort(effort),
  };
}
