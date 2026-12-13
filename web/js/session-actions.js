/*
 * Agora v2 — the user's interface, session-actions.js:
 * the actions on ONE session, the same everywhere: the participants card of a thread, the
 * "Sessions" screen, the sheet of a ball in the Network view. One "⋯" menu per session, the
 * SAME at each place (Open a thread with it, Add to a thread, Rename the session, Change
 * effort, Hand off, Remove from this thread, End the session): a verb without an object here
 * is greyed with its reason, never absent (`sessionItems`, session-actions-pure.js). A single
 * confirmation strip that says the REAL EFFECT before sending, then the result per session.
 *
 * The effect of "end" comes from the server, never guessed here: the fields `fin` and
 * `fin_demandee` of GET /api/v3/ui/sessions (`processus` via spawn / key / pid, `agora_seul`,
 * `non` with its reason; end already requested from its machine), the same computation as
 * the action (`domain/lancement.mode_fin`).
 *
 * Closing a thread proposes ending its orphan sessions (`orphelinesStrip`): nothing checked
 * beforehand, nothing leaves except what the human checked.
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, all, api, clear, errorBox, h, navigate, doSessionName, toolName } from './core.js';
import { formatApiError } from './core-pure.js';
import { unfilteredPath } from './context-filter-pure.js';
import { openNewThread } from './participant-picker.js';
import { EFFORT_MAX, sortThreadsByRepo } from './machines-pure.js';
import { tn, tp } from './i18n-pure.js';
import { renderText } from './messages.js';
import { handoffBodyUI, handoffEffect, shortHandoffEffect, batchHandoffEffect, sessionHandoffOffers,
  handoffBatch, handoffResult, handoffNoteThreadsText } from './handoff-pure.js';
import { modelCatalog, effortField } from './machines-pure.js';
import { toTerminate, endEffect, addableThreads, oneToOneThread, sessionItems as pureSessionItems,
  threadSessionItems, refSession, endText } from './session-actions-pure.js';

export { endEffect, openThreads, humanItems, threadSessionItems, endText } from './session-actions-pure.js';

// -- the server's "Sessions" view, shared and briefly cached
// ---------------------------------

let cache = null;          // {at, data, parId: Map}
let inFlight = null;          // the read in progress, shared by callers
const CACHE_MS = 10000;

/**
 * GET /api/v3/ui/sessions, kept 10 s (the card of a thread, the Network sheet and the Sessions
 * screen all read it); `force` rereads. Returns `{data, parId}`; on failure, the last read
 * if it exists.
 */
/** `opts`: the options of `api` (`{delaiMs}`, the timeout of a poll). */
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

// -- the "⋯" menu
// -------------------------------------------------------------------------------
//
// Only one menu open at a time, placed on the document (fixed position, under the button):
// the participants card is rebuilt at the thread heartbeat, the Network sheet at each
// reread; the menu does not live in those nodes and does not disappear with them. Escape, a
// click outside or a scroll close it.

let openMenu = null;     // {el, ancre}

export function menuIsOpen() { return !!openMenu; }

export function closeMenu() {
  if (!openMenu) return;
  const { el, ancre: anchor } = openMenu;
  openMenu = null;
  el.remove();
  if (anchor && anchor.isConnected) anchor.setAttribute('aria-expanded', 'false');
}

document.addEventListener('click', (ev) => {
  if (openMenu && !openMenu.el.contains(ev.target) && ev.target !== openMenu.ancre
      && !(openMenu.ancre && openMenu.ancre.contains(ev.target))) closeMenu();
});
document.addEventListener('keydown', (ev) => {
  if (ev.key === 'Escape' && openMenu) {
    const a = openMenu.ancre;
    closeMenu();
    if (a && a.isConnected) a.focus();
  }
});
window.addEventListener('resize', () => closeMenu());
document.addEventListener('scroll', (ev) => {
  if (openMenu && !openMenu.el.contains(ev.target)) closeMenu();
}, true);

/**
 * The "⋯" button of a session. `remplir()` returns (or promises) `{titre, items}` at opening
 * time: the effect of "end" is read again then, not at the rendering of the card.
 */
export function menuButton(label, fill) {
  const b = h('button', { class: 'gs-more', type: 'button', 'aria-haspopup': 'menu',
    'aria-expanded': 'false', title: tp('gs.actions_on', { nom: label }), 'aria-label': tp('gs.actions_on', { nom: label }) },
    h('span', { 'aria-hidden': 'true', text: '⋯' }));
  b.addEventListener('click', (ev) => {
    ev.stopPropagation();
    if (openMenu && openMenu.ancre === b) { closeMenu(); return; }
    doOpenMenu(b, fill);
  });
  return b;
}

/**
 * Opens the menu under `ancre`. Items: `{label, aide, danger, desactive, action}` or `'-'`
 * (separator).
 */
export async function doOpenMenu(anchor, fill) {
  closeMenu();
  closeEffort();
  menuAnchor = anchor;
  const el = h('div', { class: 'gs-menu', role: 'menu' },
    h('div', { class: 'gs-menu-title', text: tp('gs.loading_lower') }));
  document.body.appendChild(el);
  openMenu = { el, ancre: anchor };
  anchor.setAttribute('aria-expanded', 'true');
  place(el, anchor);
  let content;
  try { content = await fill(); } catch (e) {
    content = { titre: tp('gs.unavailable'), items: [],
      erreur: (e && e.body && e.body.why) || tp('gs.no_answer') };
  }
  if (!openMenu || openMenu.el !== el) return;   // closed in the meantime
  clear(el).appendChild(h('div', { class: 'gs-menu-title', text: content.titre }));
  for (const it of content.items) {
    if (it === '-') { el.appendChild(h('div', { class: 'gs-sep', role: 'separator' })); continue; }
    const b = h('button', { class: 'gs-item' + (it.danger ? ' danger' : ''), type: 'button',
      role: 'menuitem', disabled: !!it.desactive, 'aria-disabled': it.desactive ? 'true' : null },
      h('span', { class: 'gs-label', text: it.label }),
      it.aide ? h('span', { class: 'gs-help', text: it.aide }) : null);
    if (!it.desactive) b.addEventListener('click', () => { closeMenu(); it.action(); });
    el.appendChild(b);
  }
  if (content.erreur) el.appendChild(h('div', { class: 'gs-help err', text: content.erreur }));
  place(el, anchor);
  const first = $('.gs-item:not([disabled])', el);
  if (first) first.focus({ preventScroll: true });
}

function place(el, anchor) {
  const r = anchor.getBoundingClientRect();
  const width = Math.min(300, window.innerWidth - 16);
  el.style.setProperty('width', `${width}px`);
  let left = r.right - width;
  left = Math.max(8, Math.min(left, window.innerWidth - width - 8));
  const top = el.offsetHeight || 120;
  let y = r.bottom + 4;
  if (y + top > window.innerHeight - 8 && r.top - top - 4 > 8) y = r.top - top - 4;
  el.style.setProperty('left', `${left}px`);
  el.style.setProperty('top', `${Math.max(8, y)}px`);
}

// -- the effort panel
// ---------------------------------------------------------------------------
//
// "Change effort…" is wired ONCE, here: the three screens import `sessionItems` from this
// module, none has to know about the strip. It does not live in any screen's slot: placed on
// the document under the ⋯ button that asked for it (the menu pattern), the view can redraw
// behind. A screen that already provides `ctx.effort` keeps control (its strip, its slot).

let effortPane = null;   // {el, echap, dehors, redim}: the open panel
let menuAnchor = null;     // the anchor of the last opened menu (the ⋯)

/** Closes the effort panel: the element and its listeners. */
function closeEffort() {
  if (!effortPane) return;
  effortPane.el.remove();
  document.removeEventListener('keydown', effortPane.echap);
  document.removeEventListener('click', effortPane.dehors, true);
  window.removeEventListener('resize', effortPane.redim);
  effortPane = null;
}

/**
 * Places the effort strip under the ⋯ button that asked for it. Closed by Escape, a click
 * outside or a size change (the menu rules); like any strip, it says the real effect before
 * sending, and the server's refusal stays in it.
 */
function setEffort(s) {
  closeEffort();
  const b = effortStrip(s, { fermer: closeEffort, apres: forgetSessions });
  const el = h('div', { class: 'gs-menu' }, b);
  const escape = (ev) => { if (ev.key === 'Escape') closeEffort(); };
  // The click that opens the panel comes from a menu item, already detached by `closeMenu`:
  // a target outside the document does not count.
  const outside = (ev) => {
    if (effortPane && effortPane.el === el && ev.target.isConnected && !el.contains(ev.target)) closeEffort();
  };
  const resize = () => closeEffort();
  document.body.appendChild(el);
  document.addEventListener('keydown', escape);
  document.addEventListener('click', outside, true);
  window.addEventListener('resize', resize);
  effortPane = { el, echap: escape, dehors: outside, redim: resize };
  if (menuAnchor && menuAnchor.isConnected) place(el, menuAnchor);
  else {
    el.style.setProperty('width', '300px');
    el.style.setProperty('right', '16px');
    el.style.setProperty('bottom', '16px');
  }
  b.focusGeste();
}

/**
 * `sessionItems`, the effort action wired for the three screens (they import it from here):
 * the panel above. A provided `ctx.effort` (the screen places its own strip) passes as is.
 */
export function sessionItems(s, ctx) {
  const c = 'effort' in ctx ? ctx : { ...ctx, effort: s ? () => setEffort(s) : null };
  // "Do not hand off automatically" (and lifting it), wired here for all screens;
  // `ctx.apres` (if given) rereads the screen.
  return pureSessionItems(s, 'releveAuto' in c ? c
    : { ...c, releveAuto: s ? () => toggleSuccessorAuto(s, ctx.apres) : null });
}

/**
 * Sets or lifts the session's exception: a reversible action, without a strip (the menu says
 * it again at the next opening).
 */
async function toggleSuccessorAuto(s, after) {
  try {
    await api('PUT', `/api/v3/ui/sessions/${s.id}/auto-handoff`, { excluded: !s.auto_handoff_excluded });
  } catch (e) {
    console.warn('relève automatique : exception non posée', e);
  }
  forgetSessions();
  if (after) after();
}

// -- the confirmation strip
// ------------------------------------------------------------------
//
// A single shape, everywhere: a title, one line per concerned session with the real effect,
// Cancel and the action. Once sent, each line says its result (done / refused and why) and
// the action becomes "Close". The strip carries the `confirm` class: while it is open, the
// view does not redraw at the heartbeat (`busy`, app.js).

/**
 * `o`: `{titre, texte?, lignes?: [{nom, effet, mode}], champ?: input, bouton, danger,
 * envoyer: async () => [{nom, ok, texte}] | string | null, fermer: () => void, apres?: () =>
 * void}`. `envoyer` returns the results per line, or a text (the action has a single
 * result), or null (done, the strip closes by itself). A raised error stays in the strip,
 * the action stays possible.
 */
export function strip(o) {
  const status = h('div', { class: 'gs-status', role: 'status' });
  const list = o.lignes && o.lignes.length
    ? h('ul', { class: 'gs-lines' }, o.lignes.map(stripLine)) : null;
  // `sobre`: the action as an accent outline, not a gradient (only one gradient per screen,
  // that of "Send").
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
      // Without lines (checkboxes in the field): the result replaces the field.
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
    // A field, or the first box of a list to check; otherwise the action.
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

// -- end: one or several sessions
// ------------------------------------------------------------

/** The result of an end, in words, for the strip. */
function resultText(r) {
  if (!r.ok) {
    const why = String(r.reason || r.code || tp('rl.refused_short')).replace(/^Fin refusée\s*:\s*/, '').replace(/\.$/, '');
    return tp('gs.refused_session', { why });
  }
  if (r.mode === 'agora_only') return tp('gs.closed_in_agora');
  return tp('gs.stop_requested');
}

/**
 * Ends `sessions` (rows of the view). A single one: the session route (a refusal comes back
 * as 409 with its reason); several: the batch route, one result per session. `comment`
 * (optional) goes with the action; empty, nothing is sent. Returns `[{session_id, nom, ok,
 * mode, texte}]`.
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

/**
 * The cap of the optional closing comment, the same as that of the reason of a proposal on
 * the server side (`MOTIF_MAX`).
 */
const COMMENT_MAX = 500;

/**
 * The optional comment field of the closing action, dressed like the reason of a departure
 * (`gs-raison`, counter). Optional: empty, the action leaves without it.
 */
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
 * actionable ones leave. The comment field is optional: empty, the action leaves without it.
 * `o`: `{fermer, apres, complement?}`.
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
 * The "hand off" strip (optional choice of tool, model and effort on the same machine): the
 * real effect, said before sending; the result is the server's sentence.
 */
export function handoffStrip(s, o) {
  const initialTool = s.tool || s.agent_type || '';
  let offers = [];
  const toolSel = h('select', { class: 'gs-field gs-relais-sel', 'aria-label': tp('gs.relay_tool') },
    h('option', { value: initialTool, text: tp('gs.tool_current', { outil: toolName(initialTool) }) }));
  const modelSel = h('select', { class: 'gs-field gs-relais-sel', 'aria-label': tp('gs.relay_model') },
    h('option', { value: '', text: tp('gs.model_keep') }));
  const selEffort = h('select', { class: 'gs-field gs-relais-sel', 'aria-label': tp('gs.relay_effort'), hidden: true });
  const inEffort = h('input', { type: 'text', class: 'gs-field gs-relais-effort', maxlength: 40,
    placeholder: tp('gs.effort_ph'), 'aria-label': tp('gs.relay_effort'), hidden: true });
  const choiceZone = h('div', { class: 'gs-cause gs-handoff-choice' },
    toolSel, modelSel, selEffort, inEffort);

  const readEffort = () => (!selEffort.hidden ? selEffort.value : (!inEffort.hidden ? inEffort.value.trim() : ''));
  const currentOffer = () => offers.find((x) => x.tool === toolSel.value) || null;
  const updateText = () => {
    const sp = $('.gs-strip-title span', b);
    if (!sp) return;
    const targetTool = toolSel.value || initialTool;
    sp.textContent = ' ' + handoffEffect(
      { ...s, tool: toolName(initialTool) },
      { outilNom: toolName(targetTool), modele: modelSel.value, effort: readEffort() },
    );
  };
  const populateModelAndEffort = () => {
    const sameTool = (toolSel.value || initialTool) === initialTool;
    const of = currentOffer();
    clear(modelSel).appendChild(h('option', {
      value: '',
      text: sameTool ? tp('gs.model_keep') : tp('gs.model_default_tool'),
    }));
    const cat = modelCatalog((of && of.models) || []);
    for (const m of cat) {
      modelSel.appendChild(h('option', { value: m.id, text: m.label || m.id }));
    }
    if (cat.length) {
      modelSel.appendChild(h('option', { value: '__outil__', text: tp('gs.model_tool_default') }));
    }
    const thisValue = of ? effortField(of) : null;
    if (thisValue && thisValue.genre === 'liste') {
      clear(selEffort).appendChild(h('option', {
        value: '',
        text: sameTool ? tp('gs.effort_keep') : tp('gs.effort_default'),
      }));
      for (const level of thisValue.options) selEffort.appendChild(h('option', { value: level, text: tp('gs.effort_x', { niv: level }) }));
      selEffort.hidden = false;
      inEffort.hidden = true;
      inEffort.value = '';
    } else if (thisValue && thisValue.genre === 'libre') {
      selEffort.hidden = true;
      selEffort.value = '';
      inEffort.hidden = false;
      inEffort.value = '';
    } else {
      selEffort.hidden = true;
      selEffort.value = '';
      inEffort.hidden = true;
      inEffort.value = '';
    }
    updateText();
  };
  toolSel.addEventListener('change', populateModelAndEffort);
  modelSel.addEventListener('change', updateText);
  selEffort.addEventListener('change', updateText);
  inEffort.addEventListener('input', updateText);

  const b = strip({
    titre: tp('gs.handoff_title', { nom: doSessionName(s) }),
    texte: handoffEffect({ ...s, tool: toolName(initialTool) }),
    champ: choiceZone,
    bouton: tp('gs.handoff_btn'),
    envoyer: async () => {
      const body = handoffBodyUI({
        outilInitial: initialTool,
        outil: toolSel.value,
        modele: modelSel.value,
        effort: readEffort(),
      });
      const r = await api('POST', `/api/v3/ui/sessions/${s.id}/handoffs`, body);
      forgetSessions();
      return r.line || tp('gs.handoff_requested_dot');
    },
    fermer: o.fermer, apres: o.apres,
  });

  // A handoff is an action on this session: its offers are never filtered.
  api('GET', unfilteredPath('/api/v3/ui/launch')).then((d) => {
    offers = sessionHandoffOffers(d && d.offers, s);
    if (offers.length) {
      clear(toolSel);
      const seenOnes = new Set();
      if (initialTool) {
        seenOnes.add(initialTool);
        toolSel.appendChild(h('option', { value: initialTool, text: tp('gs.tool_current', { outil: toolName(initialTool) }) }));
      }
      for (const of of offers) {
        if (seenOnes.has(of.tool)) continue;
        seenOnes.add(of.tool);
        toolSel.appendChild(h('option', { value: of.tool, text: toolName(of.tool) }));
      }
      toolSel.value = initialTool;
    }
    populateModelAndEffort();
  }).catch(() => {});

  return b;
}

/**
 * The "hand off" strip of a selection: the effect said before sending (N handoffs one after
 * the other; one line per session, the excluded one with its reason), then the report per
 * session (`POST /v3/ui/sessions/handoffs`). Only the handoff-able ones leave, 10 at most (the
 * bar button already said so). `o`: `{fermer, apres}`.
 */
export function batchHandoffStrip(sessions, o) {
  const batch = handoffBatch(sessions);
  const lines = [
    ...batch.parties.map((s) => ({ nom: doSessionName(s), effet: shortHandoffEffect(s), mode: 'process' })),
    ...batch.exclues.map((x) => ({ nom: doSessionName(x.s), effet: tp('gs.excluded', { raison: x.raison }), mode: 'none' })),
  ];
  return strip({
    titre: tp('gs.handoff_n_title', { n: batch.parties.length, sessions: tn('rev.n_sessions', batch.parties.length) }),
    texte: batchHandoffEffect(batch.parties.length) + tp('gs.no_change_for_it'),
    lignes: lines, sobre: true, desactive: batch.desactive,
    bouton: tp('gs.handoff_n_btn', { n: batch.parties.length }),
    envoyer: async () => {
      const byId = new Map(batch.parties.map((s) => [s.id, s]));
      const r = await api('POST', '/api/v3/ui/sessions/handoffs', { sessions: batch.parties.map((s) => s.id) });
      forgetSessions();
      return (r.results || []).map((x) => ({ ...x, nom: doSessionName(byId.get(x.session_id) || {}),
        texte: handoffResult(x) }));
    },
    fermer: o.fermer, apres: o.apres,
  });
}

/**
 * The handoff of a relay, rendered as a message (Markdown), read on demand; "Close" removes
 * it. Shared by the Sessions screen and the participants panel of a thread. `o`: `{fermer}`.
 */
export function handoffNoteStrip(s, o) {
  const body = h('div', { class: 'msg-body doc-body ss-handoff-note', text: tp('gs.loading_lower') });
  const close = h('button', { class: 'btn', type: 'button', text: tp('common.close'), onclick: o.fermer });
  const el = h('div', { class: 'gs-strip confirm', role: 'group', 'aria-label': tp('gs.handoff_note') },
    h('div', { class: 'gs-strip-title' }, h('b', { text: tp('gs.handoff_note_of', { nom: doSessionName(s) }) }),
      s.handoff && s.handoff.successor ? h('span', { text: ` ${tp('rl.taken_over_by', { nom: s.handoff.successor.name })}` }) : null),
    body, h('div', { class: 'gs-strip-act' }, h('span', { class: 'pt-fill' }), close));
  el.focusGeste = () => { el.scrollIntoView({ block: 'nearest' }); close.focus({ preventScroll: true }); };
  api('GET', `/api/v3/ui/handoffs/${s.handoff.id}/handoff-note`).then((r) => {
    clear(body);
    const threadsSummary = handoffNoteThreadsText(r && r.threads);
    if (threadsSummary) body.appendChild(h('div', { class: 'faint ss-handoff-note-threads', text: threadsSummary }));
    body.append(...(r.body ? renderText(r.body) : [h('span', { class: 'faint', text: tp('gs.note_not_yet') })]));
  }).catch((e) => { if (e.status !== 401) clear(body).appendChild(errorBox(e)); });
  return el;
}

/**
 * The "rename the session" strip: a field, one line, 60 characters ("name" everywhere, like
 * the help; a thread is renamed by "Rename the thread").
 */
export function renameStrip(s, o) {
  const ref = s.handle && s.code ? `${s.handle}#${s.code}` : doSessionName(s);
  const field = h('input', { type: 'text', class: 'gs-field', maxlength: 60,
    value: s.role || s.session_role || '', placeholder: tp('gs.name_ph'),
    'aria-label': tp('gs.new_name_of', { ref }) });
  const b = strip({
    titre: tp('gs.rename_title', { nom: doSessionName(s) }), texte: tp('gs.rename_text'),
    champ: field, bouton: tp('gs.rename_btn'),
    envoyer: async () => {
      const roleName = field.value.trim();
      if (!roleName) throw new Error(tp('gs.err_name'));
      await api('POST', `/api/v3/ui/sessions/${s.id}/role`, { role: roleName });
      forgetSessions();
      return null;
    },
    fermer: o.fermer, apres: o.apres,
  });
  field.addEventListener('keydown', (ev) => { if (ev.key === 'Enter') $('.gs-strip-act .btn:last-child', b).click(); });
  return b;
}

/**
 * The "change effort" strip: a free field prefilled with the current level (the connector's
 * measure, else the level requested at spawn), the new level taken at the NEXT TURN; server
 * refusals (family, level not allowed, turn in flight, change already requested) stay in the
 * strip. `o`: `{fermer, apres}`.
 */
export function effortStrip(s, o) {
  const ref = s.handle && s.code ? `${s.handle}#${s.code}` : doSessionName(s);
  const field = h('input', { type: 'text', class: 'gs-field', maxlength: EFFORT_MAX,
    value: (s.effort && s.effort.level) || '', placeholder: tp('gs.effort_level_ph'),
    'aria-label': tp('gs.new_effort_of', { ref }) });
  const b = strip({
    titre: tp('gs.change_effort_title', { nom: doSessionName(s) }),
    texte: tp('gs.change_effort_text'),
    champ: field, bouton: tp('gs.change_effort_btn'),
    envoyer: async () => {
      const tier = field.value.trim();
      if (!tier) throw new Error(tp('gs.err_effort'));
      await api('POST', `/api/v3/ui/sessions/${s.id}/effort`, { reasoning: tier });
      forgetSessions();
      return tp('gs.effort_requested', { niveau: tp('ev.quoted', { texte: tier }) });
    },
    fermer: o.fermer, apres: o.apres,
  });
  field.addEventListener('keydown', (ev) => { if (ev.key === 'Enter') $('.gs-strip-act .btn:last-child', b).click(); });
  return b;
}

// -- add to a thread, open a thread with it
// ---------------------------------------------------

/** The open threads, reread at each action (the list moves). */
async function serverOpenThreads() {
  return (await all('/api/v3/threads?state=open')).items || [];
}

/**
 * The "Add to a thread…" strip: the open threads where the session is not yet, to choose in
 * one action (a radio button per thread, the most recent on top); it enters with the
 * history, in your name (the same route as "add…" of the card of a thread). `o`: `{fermer,
 * apres}`.
 */
export function threadAAddStrip(s, o) {
  const ref = refSession(s);
  const list = h('div', { class: 'gs-choice', role: 'radiogroup', 'aria-label': tp('gs.thread_to_add_aria') },
    h('span', { class: 'faint', text: tp('gs.reading_threads') }));
  let chosen = null;
  const b = strip({
    titre: tp('gs.add_title', { nom: doSessionName(s) }),
    texte: tp('gs.add_text'),
    champ: list, bouton: tp('gs.add_to_thread_btn'), desactive: true,
    envoyer: async () => {
      if (!chosen) throw new Error(tp('gs.err_thread'));
      await api('POST', `/api/v3/ui/threads/${chosen.id}/participants`, { participant: ref, history: true });
      forgetSessions();
      return tp('gs.added_to', { sujet: tp('ev.quoted', { texte: chosen.subject }) });
    },
    fermer: o.fermer, apres: o.apres,
  });
  const go = $('.gs-strip-act .btn:last-child', b);
  serverOpenThreads().then((threadList) => {
    // The open threads come filtered by the server (Work / Personal).
    const threads = addableThreads(threadList, s);
    if (!threads.length) {
      clear(list).appendChild(h('span', { class: 'faint', text: tp('gs.no_other_thread') }));
      return;
    }
    const sortedOnes = sortThreadsByRepo(threads, s.repo);
    clear(list).append(...sortedOnes.map(({ fil: f, memeDepot: sameRepo }, i) => {
      const preselected = i === 0;
      const radio = h('input', { type: 'radio', name: `gs-fil-${s.id}`, value: String(f.id), checked: preselected });
      if (preselected) { chosen = f; go.disabled = false; }
      radio.addEventListener('change', () => { chosen = f; go.disabled = false; });
      return h('label', { class: 'gs-choice-l' }, radio,
        h('span', { class: 'gs-choice-t', text: f.subject || tp('ev.thread_n', { n: f.id }) }),
        sameRepo ? h('span', { class: 'gs-choice-badge', text: s.repo }) : null,
        h('span', { class: 'faint', text: `#${f.id}` }));
    }));
  }).catch((e) => { if (e.status !== 401) clear(list).appendChild(errorBox(e)); });
  return b;
}

/**
 * "Open a thread with it…" outside the Network view (card of a thread, Sessions screen,
 * Consumption): the open 1:1 if it exists (go there), otherwise the unified "New thread"
 * modal prefilled with the proposed subject "Me ↔ <name>", the session already selected and
 * its repository/machine as context.
 */
export async function openThreadWith(s) {
  let existing = null;
  try { existing = oneToOneThread(await serverOpenThreads(), s.handle, s.code); }
  catch (e) { if (e.status === 401) return; }
  if (existing) { navigate(`/threads/${existing.id}`); return; }
  const ref = refSession(s) || s.handle;
  openNewThread({
    sujetInitial: tp('gs.me_and', { nom: doSessionName(s) }),
    depotInitial: s.repo && s.repo !== 'aucun' ? s.repo : '',
    machineInitiale: s.machine || '',
    porteInitiale: 'sessions',
    lignes: ref ? [{ etat: 'existante', ref, c: s }] : null,
  });
}

// -- closing a thread: end its orphan sessions
// -----------------------------------------------

/**
 * The strip shown after "Close the thread": the sessions of the thread that no longer have
 * any open thread, one box each with the real effect of the end, and the optional comment
 * field of the action (empty, nothing is sent). NOTHING is checked beforehand: only the
 * sessions checked by the human leave, and only if they can be ended (`aTerminer`). "Do not
 * end anything" closes. `o`: `{fermer, apres}`.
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
