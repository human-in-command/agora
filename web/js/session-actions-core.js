/*
 * Agora v2 — session-actions-core.js:
 * Shared `/api/v3/ui/sessions` read cache, generic inline confirmation strip (`strip`),
 * optional closing comment field, and session termination / orphan-ending strips.
 *
 * Native ES module, no build tool; leaf module re-exported by `session-actions.js`.
 */

import { $, api, clear, h, doSessionName } from './core.js';
import { formatApiError } from './core-pure.js';
import { unfilteredPath } from './context-filter-pure.js';
import { tn, tp } from './i18n-pure.js';
import { toTerminate, endEffect, endText } from './session-actions-pure.js';

// -- the server's "Sessions" view, shared and briefly cached ------------------------------

let cache = null; // {at, data, parId: Map}
let inFlight = null; // the read in progress, shared by callers
const CACHE_MS = 10000;

/**
 * GET /api/v3/ui/sessions, kept 10 s (the card of a thread, the Network sheet and the Sessions
 * screen all read it); `force` rereads. Returns `{data, parId}`; on failure, the last read
 * if it exists. `opts`: the options of `api` (`{delaiMs}`, the timeout of a poll).
 */
export async function readSessions(force, opts) {
  if (!force && cache && Date.now() - cache.at < CACHE_MS) return cache;
  if (inFlight) return inFlight;
  inFlight = (async () => {
    try {
      // Never filtered: it gives the state and the actions of a session wherever it shows.
      const data = await api('GET', unfilteredPath('/api/v3/ui/sessions'), undefined, opts);
      cache = { at: Date.now(), data, parId: new Map((data.sessions || []).map((s) => [s.id, s])) };
      return cache;
    } catch (e) {
      if (cache) return cache;
      throw e;
    } finally { inFlight = null; }
  })();
  return inFlight;
}

/** After an action: the next read goes back to the server. */
export function forgetSessions() { cache = null; }

/**
 * GET /api/v3/ui/sessions under the Work / Personal filter, never cached: the list of the
 * Sessions screen. Returns `{data, parId}` like `readSessions`.
 */
export async function readScreenSessions(opts) {
  const data = await api('GET', '/api/v3/ui/sessions', undefined, opts);
  return { at: Date.now(), data, parId: new Map((data.sessions || []).map((s) => [s.id, s])) };
}

// A filter change: the next read goes back to the server.
globalThis.addEventListener('agora:context-filter', () => { cache = null; });

// -- the confirmation strip ---------------------------------------------------------------

/**
 * `o`: `{titre, texte?, lignes?: [{nom, effet, mode}], champ?: input, bouton, danger,
 * envoyer: async () => [{nom, ok, texte}] | string | null, fermer: () => void, apres?: () =>
 * void}`.
 */
export function strip(o) {
  const status = h('div', { class: 'gs-status', role: 'status' });
  const list = o.lignes && o.lignes.length
    ? h('ul', { class: 'gs-lines' }, o.lignes.map(stripLine)) : null;
  const go = h('button', { class: 'btn ' + (o.danger ? 'danger' : 'primary') + (o.sobre ? ' sobre' : ''), type: 'button',
    text: o.bouton, disabled: !!o.desactive });
  const cancel = h('button', { class: 'btn', type: 'button', text: tp('common.cancel') });
  const el = h('div', { class: 'gs-strip confirm' + (o.danger ? ' danger' : ''), role: 'group',
    'aria-label': o.titre },
    h('div', { class: 'gs-strip-title' }, h('b', { text: o.titre }),
      o.texte ? h('span', { text: ' ' + o.texte }) : null),
    o.champ || null, list,
    h('div', { class: 'gs-strip-act' }, status, h('span', { class: 'pt-fill' }), cancel, go));
  cancel.addEventListener('click', () => o.fermer());
  let done = false;
  go.addEventListener('click', async () => {
    if (done) { o.fermer(); return; }
    go.disabled = true; cancel.disabled = true; status.textContent = tp('gs.sending_lower');
    status.className = 'gs-status';
    let r;
    try { r = await o.envoyer(); } catch (e) {
      go.disabled = false; cancel.disabled = false;
      if (e && e.status === 401) { status.textContent = ''; return; }
      status.textContent = formatApiError(e, tp('gs.refused_dot')).why;
      status.className = 'gs-status err';
      return;
    }
    if (r === null || r === undefined) { o.fermer(); if (o.apres) o.apres(); return; }
    done = true;
    if (typeof r === 'string') { status.textContent = r; }
    else {
      const refusal = r.filter((x) => !x.ok).length;
      if (list) clear(list).append(...r.map(resultLine));
      else if (o.champ) o.champ.replaceWith(h('ul', { class: 'gs-lines' }, r.map(resultLine)));
      status.textContent = [r.length - refusal ? tn('gs.n_done', r.length - refusal) : null,
        refusal ? tn('gs.n_refused', refusal) : null].filter(Boolean).join(' · ');
      status.className = 'gs-status' + (refusal ? ' err' : ' ok');
    }
    cancel.hidden = true;
    go.disabled = false;
    go.className = 'btn';
    go.textContent = tp('common.close');
    if (o.apres) o.apres(r);
  });
  el.focusGeste = () => {
    el.scrollIntoView({ block: 'nearest' });
    const field = o.champ && (o.champ.matches('input') ? o.champ : $('input:not([disabled])', o.champ));
    (field || go).focus({ preventScroll: true });
  };
  return el;
}

function stripLine(l) {
  return h('li', { class: `gs-line ${l.mode || ''}` },
    h('span', { class: 'gs-name', text: l.nom }),
    h('span', { class: `gs-effet ${l.mode || ''}`, text: l.effet }));
}

function resultLine(r) {
  return h('li', { class: `gs-line ${r.ok ? 'ok' : 'refus'}` },
    h('span', { class: 'gs-name', text: r.nom }),
    h('span', { class: `gs-effet ${r.ok ? 'ok' : 'refus'}`, text: r.texte }));
}

// -- end: one or several sessions ---------------------------------------------------------

function resultText(r) {
  if (!r.ok) {
    const why = String(r.reason || r.code || tp('rl.refused_short')).replace(/^Fin refusée\s*:\s*/, '').replace(/\.$/, '');
    return tp('gs.refused_session', { why });
  }
  if (r.mode === 'agora_only') return tp('gs.closed_in_agora');
  return tp('gs.stop_requested');
}

/**
 * Ends `sessions` (rows of the view). Returns `[{session_id, nom, ok, mode, texte}]`.
 */
export async function terminateSessions(sessions, comment) {
  const body = comment ? { comment } : {};
  if (sessions.length === 1) {
    const s = sessions[0];
    let r;
    try {
      const a = await api('POST', `/api/v3/ui/sessions/${s.id}/terminate`, body);
      r = { session_id: s.id, ok: true, mode: a.mode, via: a.via };
    } catch (e) {
      if (e.status === 401 || e.status === 0) throw e;
      r = { session_id: s.id, ok: false, statut: e.status, code: e.body && e.body.error,
        reason: (e.body && e.body.why) || tp('gs.refused_lower') };
    }
    return [{ ...r, nom: doSessionName(s), texte: resultText(r) }];
  }
  const byId = new Map(sessions.map((s) => [s.id, s]));
  const batch = await api('POST', '/api/v3/ui/sessions/terminate',
    { ...body, sessions: sessions.map((s) => s.id) });
  return (batch.results || []).map((r) => ({ ...r, nom: doSessionName(byId.get(r.session_id) || {}),
    texte: resultText(r) }));
}

const COMMENT_MAX = 500;

function commentField() {
  const field = h('input', { type: 'text', class: 'gs-field', maxlength: COMMENT_MAX,
    placeholder: tp('gs.comment_ph'), 'aria-label': tp('gs.comment_aria'),
    'aria-describedby': 'gs-terminer-n' });
  const counter = h('span', { class: 'gs-counter', id: 'gs-terminer-n',
    text: `0 / ${COMMENT_MAX}` });
  field.addEventListener('input', () => {
    counter.textContent = `${field.value.length} / ${COMMENT_MAX}`;
  });
  return { champ: field, compteur: counter };
}

/**
 * The "end" strip for one or several sessions: the real effect per session; only the
 * actionable ones leave. `o`: `{fermer, apres, complement?}`.
 */
export function terminateStrip(sessions, o) {
  const lines = sessions.map((s) => {
    const e = endEffect(s);
    return { nom: doSessionName(s), effet: endText(e), mode: e.mode };
  });
  const parts = sessions.filter((s) => endEffect(s).actif);
  const one = sessions.length === 1;
  const comment = commentField();
  const b = strip({
    titre: one ? tp('gs.end_one_title', { nom: doSessionName(sessions[0]) })
      : tp('gs.end_n_title', { n: sessions.length, sessions: tn('rev.n_sessions', sessions.length) }),
    texte: o.complement || null,
    champ: h('div', { class: 'gs-cause' }, comment.champ, comment.compteur),
    lignes: lines, danger: true, desactive: !parts.length,
    bouton: one ? tp('gs.end_session_btn') : tp('gs.end_n', { n: parts.length, sessions: tn('rev.n_sessions', parts.length) }),
    envoyer: async () => {
      const r = await terminateSessions(parts, comment.champ.value.trim() || null);
      forgetSessions();
      return r;
    },
    fermer: o.fermer, apres: o.apres,
  });
  const go = $('.gs-strip-act .btn:last-child', b);
  comment.champ.addEventListener('keydown',
    (ev) => { if (ev.key === 'Enter' && !go.disabled) go.click(); });
  return b;
}

/**
 * The strip shown after "Close the thread": proposes ending orphan sessions.
 * `o`: `{fermer, apres}`.
 */
export function orphelinesStrip(orphelines, o) {
  const single = orphelines.length === 1;
  const checkedOnes = new Set();
  let go = null;
  const update = () => {
    const n = toTerminate(orphelines, checkedOnes).length;
    if (go) {
      go.disabled = !n;
      go.textContent = n ? tp('gs.end_n', { n, sessions: tn('rev.n_sessions', n) }) : tp('gs.end_selection');
    }
  };
  const comment = commentField();
  const slots = h('ul', { class: 'gs-lines gs-cases' }, orphelines.map((s) => {
    const e = endEffect(s);
    const prechecked = single && e.actif;
    if (prechecked) checkedOnes.add(s.id);
    const box = h('input', { type: 'checkbox', class: 'ss-slot', disabled: !e.actif, checked: prechecked,
      'aria-label': tp('gs.end_x', { nom: doSessionName(s) }) });
    box.addEventListener('change', () => {
      if (box.checked) checkedOnes.add(s.id); else checkedOnes.delete(s.id);
      update();
    });
    return h('li', { class: `gs-line ${e.mode}` },
      h('label', { class: 'gs-slot-l' }, box, h('span', { class: 'gs-name', text: doSessionName(s) })),
      h('span', { class: `gs-effet ${e.mode}`, text: endText(e) }));
  }));
  const initialN = toTerminate(orphelines, checkedOnes).length;
  const el = strip({
    titre: !single
      ? tp('gs.n_no_thread', { n: orphelines.length, sessions: tn('rev.n_sessions', orphelines.length) })
      : tp('gs.no_thread', { nom: doSessionName(orphelines[0]) }),
    texte: single
      ? 'Plus personne ne la réveille. La terminer ou la laisser ouverte (écran Sessions) ?'
      : tp('gs.no_thread_text'),
    champ: single
      ? h('div', { class: 'gs-cause' }, slots)
      : h('div', { class: 'gs-cause' }, comment.champ, comment.compteur, slots),
    danger: true,
    desactive: !initialN,
    bouton: initialN ? tp('gs.end_n', { n: initialN, sessions: tn('rev.n_sessions', initialN) }) : tp('gs.end_selection'),
    envoyer: async () => {
      const r = await terminateSessions(toTerminate(orphelines, checkedOnes),
        comment.champ.value.trim() || null);
      forgetSessions();
      return r;
    },
    fermer: o.fermer, apres: o.apres,
  });
  go = $('.gs-strip-act .btn:last-child', el);
  const cancel = $('.gs-strip-act .btn:nth-last-child(2)', el);
  if (cancel) cancel.textContent = single ? 'Garder ouverte' : tp('gs.end_nothing');
  return el;
}
