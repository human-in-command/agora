/*
 * Odea v2 — the user's interface, composer.js:
 * writing a message: maximum length, "To" selector, ready-made messages (presets).
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { tp } from './i18n-pure.js';
import { formatInteger } from './formats-pure.js';
import { MESSAGE_MAX, messageLength } from './message-length-pure.js';
import { all, api, clear, h, HUMAN_TYPE, humanAgent, doSessionName } from './core.js';
import { presetBus } from './shortcuts-pure.js';
import { insertAtCursor } from './reactions-pure.js';
import { emojisPickerEl } from './reactions.js';
import { t as tr } from './i18n.js';

// A human message: the cap comes from the server (`apiv3.MessageMaxLen` in
// shared/apiv3/bounds.go, enforced by `domain.ValidateMessageContent`; the front-end
// definition lives once in message-length-pure.js, which also counts code points as the
// server counts runes). No more `maxlength` on input areas: it cut a paste without warning.
// A warning follows typing, and a send beyond it is refused with the text kept. The
// concerned fields import the cap and the rule from message-length-pure.js.
export function lengthWarning(ta) {
  const w = h('div', { class: 'cmp-too-many', role: 'status' });
  const update = () => {
    const n = messageLength(ta.value);
    w.textContent = n > MESSAGE_MAX
      ? tp('saisie.too_long', { n: formatInteger(n), max: formatInteger(MESSAGE_MAX) })
      : '';
  };
  ta.addEventListener('input', update);
  w.maj = update; // to be called when the value changes by code (draft, send)
  update();
  return w;
}

// "To": the agent of the thread that the user's message designates; a session of the thread
// (address `handle#code`), the whole agent as a fallback for a historical participant. The
// choice is remembered per thread; the For You card does not carry participants, which load
// at the first click of the selector, once.
const FOR_STORE = 'odea.pour.';
export const forAgents = new Map(); // thread_id -> promise of the agent participants

function forRead(tid) {
  try { return localStorage.getItem(FOR_STORE + tid) || ''; } catch (e) { return ''; }
}
function forSet(tid, handle) {
  try {
    if (handle) localStorage.setItem(FOR_STORE + tid, handle);
    else localStorage.removeItem(FOR_STORE + tid);
  } catch (e) { /* refused: the choice holds until reload */ }
}

/**
 * The participants a "To" can target: agents (the human is never designated), per session: a
 * closed session will receive nothing any more, it is not offered; a "whole agent" row
 * (historical participant) stays, as a fallback.
 */
export function forTargets(shares) {
  return (shares || []).filter((x) => x && x.agent_type !== HUMAN_TYPE && !x.session_ended_at);
}

/**
 * The targets of a thread, read then cached per thread; a failure is not cached: it will be
 * retried.
 */
function forOptions(tid) {
  let p = forAgents.get(tid);
  if (!p) {
    p = api('GET', '/api/v3/threads/' + tid)
      .then((t) => forTargets(t.participants))
      .catch(() => { forAgents.delete(tid); return []; });
    forAgents.set(tid, p);
  }
  return p;
}

/**
 * The address sent: `handle#code` for a session (the code, stable, rather than the role,
 * which can change), the handle alone for a "whole agent" row.
 */
export function forValue(p) {
  return p.session_id != null && p.session_code ? `${p.handle}#${p.session_code}` : p.handle;
}
/**
 * The label of an option: the session name (role, else code), then
 * `repository-tool@machine`, which removes the ambiguity between two agents; a whole agent
 * row says so.
 */
function forLabel(p) {
  // The name alone; the address is the `title` of the option.
  return p.session_id != null ? doSessionName(p) : tp('saisie.whole_agent', { nom: humanAgent(p.handle) });
}

/**
 * The "To:" selector, shared by the For You card, the thread composer and the remark of a
 * document: a native select (the user dictates, no at sign to type), "all" by default,
 * targets loaded at the first click (or right away if the thread is already known), the
 * choice remembered per thread. Returns the `label`; the select is `label.sel`.
 */
export function forPicker(tid) {
  const forSel = h('select', { class: 'pt-for-sel',
    'aria-label': tp('saisie.for_aria'),
    title: tp('saisie.for_tip') });
  const allOpt = h('option', { value: '', text: tr('threads.for_all') });
  forSel.appendChild(allOpt);
  const remembered = forRead(tid);
  if (remembered) {
    // a short name serves as the label until the first load
    const [base, code] = remembered.split('#');
    forSel.appendChild(h('option', { value: remembered, title: remembered,
      text: code || base.split('@')[0] }));
    forSel.value = remembered;
  }
  const fillFor = (shares) => {
    const chosen = forSel.value;
    clear(forSel).appendChild(allOpt);
    for (const p of shares) {
      const v = forValue(p);
      forSel.appendChild(h('option', { value: v, title: v, text: forLabel(p) }));
    }
    // the remembered one is no longer a participant of the thread: the choice falls back to
    // all
    if ([...forSel.options].some((o) => o.value === chosen)) forSel.value = chosen;
    else { forSel.value = ''; forSet(tid, ''); }
  };
  let forLoad = false;
  const loadFor = () => {
    if (forLoad) return;
    forLoad = true;
    forOptions(tid).then(fillFor);
  };
  forSel.addEventListener('mousedown', loadFor); // before the menu opens
  forSel.addEventListener('focus', loadFor);
  forSel.addEventListener('change', () => forSet(tid, forSel.value));
  const label = h('label', { class: 'pt-for' }, h('span', { text: tr('threads.for_label') }), forSel);
  label.addEventListener('click', (ev) => ev.stopPropagation());
  label.sel = forSel;
  label.maj = fillFor;
  label.choose = (value) => {
    const next = value && [...forSel.options].some((o) => o.value === value) ? value : '';
    forSel.value = next;
    forSet(tid, next);
    return next;
  };
  // an already known thread (re-render of the poll, thread view) finds its names again
  // without a click
  if (forAgents.has(tid)) { forLoad = true; forOptions(tid).then(fillFor); }
  return label;
}

// Presets: the user's ready-made messages, common to all threads. A single load per page
// session, shared by all cards; "Manage…" reloads it to show the real state, each write
// refreshes it. A failure is not cached: it will be retried.
// Each successful read warns the bus: the shortcut row of the thread updates after a
// creation, an edit, a deletion.
export const presetsBus = presetBus();
let promisePresets = null;
export function loadPresets(force) {
  if (!force && promisePresets) return promisePresets;
  const p = all('/api/v3/admin/presets').then((r) => r.items || []);
  p.then((items) => presetsBus.emettre(items), () => {});
  promisePresets = p;
  p.catch(() => { if (promisePresets === p) promisePresets = null; });
  return p;
}

// -- emoji picker in the chat composer ------------------------------------------------

function smileIcon() {
  const NS = 'http://www.w3.org/2000/svg';
  const svg = document.createElementNS(NS, 'svg');
  svg.setAttribute('viewBox', '0 0 24 24');
  svg.setAttribute('width', '16');
  svg.setAttribute('height', '16');
  svg.setAttribute('aria-hidden', 'true');
  for (const [tag, attrs] of /** @type {Array<[string, Record<string, string>]>} */ ([
    ['circle', { cx: '12', cy: '12', r: '9', fill: 'none', stroke: 'currentColor', 'stroke-width': '1.7' }],
    ['path', { d: 'M8.5 14.5c1 1.5 2.2 2.2 3.5 2.2s2.5-.7 3.5-2.2', fill: 'none', stroke: 'currentColor', 'stroke-width': '1.7', 'stroke-linecap': 'round' }],
    ['circle', { cx: '9', cy: '10', r: '1.1', fill: 'currentColor' }],
    ['circle', { cx: '15', cy: '10', r: '1.1', fill: 'currentColor' }],
  ])) {
    const el = document.createElementNS(NS, tag);
    for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, v);
    svg.appendChild(el);
  }
  return svg;
}

let openEmojiPop = null;

function closePopEmoji() {
  if (!openEmojiPop) return;
  const { pop, bouton: button } = openEmojiPop;
  openEmojiPop = null;
  pop.hidden = true;
  button.setAttribute('aria-expanded', 'false');
}

document.addEventListener('click', (ev) => {
  const target = /** @type {Element} */ (ev.target);
  if (openEmojiPop && !(target.closest && target.closest('.cmp-emoji-wrap'))) {
    closePopEmoji();
  }
});

document.addEventListener('keydown', (ev) => {
  if (ev.key === 'Escape' && openEmojiPop) {
    const b = openEmojiPop.bouton;
    closePopEmoji();
    if (b && b.isConnected) b.focus({ preventScroll: true });
  }
});

/**
 * `😊 Émojis` button + categorized/filterable popover that inserts the emoji at the current
 * cursor position in `ta`.
 */
export function zoneEmojis(ta, afterInsertion) {
  const button = h('button', {
    class: 'cmp-tool cmp-emoji-btn',
    type: 'button',
    title: tp('saisie.emoji_tip'),
    'aria-label': tp('saisie.emoji_aria'),
    'aria-haspopup': 'dialog',
    'aria-expanded': 'false',
  }, smileIcon(), h('span', { class: 'cmp-emoji-lbl', text: tr('threads.emojis') }));

  const pop = h('div', { class: 'cmp-emoji-pop', role: 'dialog', 'aria-label': tp('saisie.emoji_pick_aria'), hidden: true });
  let sel = null;

  button.addEventListener('click', (ev) => {
    ev.stopPropagation();
    if (openEmojiPop && openEmojiPop.pop === pop) {
      closePopEmoji();
      return;
    }
    closePopEmoji();
    if (!sel) {
      sel = emojisPickerEl({
        surChoix: (emoji) => {
          const { valeur: value, curseur: cursor } = insertAtCursor(
            ta.value, ta.selectionStart, ta.selectionEnd, emoji
          );
          ta.value = value;
          closePopEmoji();
          ta.focus({ preventScroll: true });
          try { ta.setSelectionRange(cursor, cursor); } catch (e) { /* ignore */ }
          if (afterInsertion) afterInsertion();
        },
      });
      pop.appendChild(sel);
    }
    pop.hidden = false;
    button.setAttribute('aria-expanded', 'true');
    openEmojiPop = { pop, bouton: button };
    if (sel.__champ) sel.__champ.focus({ preventScroll: true });
  });

  const wrap = h('span', { class: 'cmp-emoji-wrap' }, button, pop);
  return { wrap, bouton: button, fermer: closePopEmoji };
}
