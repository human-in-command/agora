/*
 * Odea v2 — the user's interface, session-actions.js:
 * Shared session action hub: floating `...` menu (`menuButton`, `doOpenMenu`, `closeMenu`),
 * floating effort popover, `sessionItems` wiring, and re-exports of the sessions read cache
 * & termination strips (`session-actions-core.js`) and action strips (`session-actions-strips.js`).
 *
 * Native ES module, no build tool; entry point and loading rules: app.js.
 */

import { $, api, clear, h } from './core.js';
import { tp } from './i18n-pure.js';
import { sessionItems as pureSessionItems } from './session-actions-pure.js';
import { forgetSessions } from './session-actions-core.js';
import { effortStrip } from './session-actions-strips.js';

export { endEffect, openThreads, humanItems, threadSessionItems, endText } from './session-actions-pure.js';
export { forgetSessions, orphelinesStrip, readScreenSessions, readSessions, strip,
  terminateSessions, terminateStrip } from './session-actions-core.js';
export { batchHandoffStrip, effortStrip, handoffNoteStrip, handoffStrip, openThreadWith,
  renameStrip, threadAAddStrip } from './session-actions-strips.js';

// -- the "..." menu -----------------------------------------------------------------------
//
// Only one menu open at a time, placed on the document (fixed position, under the button):
// the participants card is rebuilt at the thread heartbeat, the Network sheet at each
// reread; the menu does not live in those nodes and does not disappear with them.

let openMenu = null; // {el, ancre}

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
 * The "..." button of a session. `fill()` returns (or promises) `{titre, items}` at opening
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
 * Opens the menu under `anchor`. Items: `{label, aide, danger, desactive, action}` or `'-'`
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
  if (!openMenu || openMenu.el !== el) return; // closed in the meantime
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
  // Neither below nor above: slide it up, so that its last items stay reachable.
  y = Math.min(y, window.innerHeight - top - 8);
  el.style.setProperty('left', `${left}px`);
  el.style.setProperty('top', `${Math.max(8, y)}px`);
}

// -- the effort panel ---------------------------------------------------------------------

let effortPane = null; // {el, echap, dehors, redim}: the open panel
let menuAnchor = null; // the anchor of the last opened menu (the "...")

function closeEffort() {
  if (!effortPane) return;
  effortPane.el.remove();
  document.removeEventListener('keydown', effortPane.echap);
  document.removeEventListener('click', effortPane.dehors, true);
  window.removeEventListener('resize', effortPane.redim);
  effortPane = null;
}

function setEffort(s) {
  closeEffort();
  const b = effortStrip(s, { fermer: closeEffort, apres: forgetSessions });
  const el = h('div', { class: 'gs-menu' }, b);
  const escape = (ev) => { if (ev.key === 'Escape') closeEffort(); };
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
 * `sessionItems`, the effort action wired for the three screens (they import it from here).
 */
export function sessionItems(s, ctx) {
  const c = 'effort' in ctx ? ctx : { ...ctx, effort: s ? () => setEffort(s) : null };
  return pureSessionItems(s, 'releveAuto' in c ? c
    : { ...c, releveAuto: s ? () => toggleSuccessorAuto(s, ctx.apres) : null });
}

async function toggleSuccessorAuto(s, after) {
  try {
    await api('PUT', `/api/v3/ui/sessions/${s.id}/auto-handoff`, { excluded: !s.auto_handoff_excluded });
  } catch (e) {
    console.warn('relève automatique : exception non posée', e);
  }
  forgetSessions();
  if (after) after();
}
