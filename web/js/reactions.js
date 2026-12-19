/*
 * Odea v2 — the user's interface, reactions.js:
 * reacting to a message with an emoji. When hovering a message, a button in its header opens
 * the palette of twelve (label under the hovered emoji); on phones, a long press on the
 * message; on the keyboard, "React…" in the message ⋯ menu (messages.js). The set reactions
 * show as pills under the message (emoji + number; one's own in periwinkle); a click sets or
 * removes, hovering says who reacted. Nothing is written in the thread; the author agent is
 * warned by Odea when it is set.
 *
 * Pure logic: reactions-pure.js. Native ES module, no build tool.
 */

import { api, copyNotice, clear, copyText, errorBox, h } from './core.js';
import { toRedraw, bubble, reactionPath, tagLabel, filterEmojis, action, QUICK_SET,
  emojiLabel, canReact, setOnes, fingerprint, computePalettePosition } from './reactions-pure.js';
import { awaitingDelivery } from './events-pure.js';
import { tp } from './i18n-pure.js';

const NS_SVG = 'http://www.w3.org/2000/svg';
const LONG_PRESS_MS = 450;

/** The "react" icon: a face and a "+", line style. */
function reactIcon() {
  const svg = document.createElementNS(NS_SVG, 'svg');
  svg.setAttribute('viewBox', '0 0 24 24');
  svg.setAttribute('aria-hidden', 'true');
  for (const [tag, attrs] of /** @type {Array<[string, Record<string, string>]>} */ ([
    ['circle', { cx: '11', cy: '12.5', r: '7.5' }],
    ['path', { d: 'M8.3 14.6c1.4 1.5 4 1.5 5.4 0' }],
    ['path', { d: 'M8.6 10.4h.01M13.4 10.4h.01', 'stroke-width': '2.4' }],
    ['path', { d: 'M19.5 2.8v5M17 5.3h5' }]])) {
    const el = document.createElementNS(NS_SVG, tag);
    for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, v);
    svg.appendChild(el);
  }
  return svg;
}

const elMessage = (mid) => document.querySelector(`.messages .msg[data-mid="${mid}"]`);

// -- the pills -------------------------------------------------------------------------

function pillEl(m, p) {
  const b = bubble(p);
  const el = h('button', { class: 'rx-p' + (p.mine ? ' own-one' : ''), type: 'button',
    'aria-pressed': p.mine ? 'true' : 'false', 'aria-label': tagLabel(p), dataset: { e: p.emoji } },
  h('span', { class: 'e', 'aria-hidden': 'true', text: p.emoji }),
  h('span', { class: 'n', text: String(p.count) }));
  const show = () => {
    if (el.querySelector('.rx-bubble')) return;
    el.appendChild(h('span', { class: 'rx-bubble', role: 'tooltip' },
      h('span', { class: 'qui' }, h('span', { class: 'e', text: p.emoji }),
        h('span', null, h('span', { class: 'q', text: b.qui }), ` · ${b.libelle}`)),
      h('span', { class: 'help', text: b.aide })));
  };
  const hide = () => { const x = el.querySelector('.rx-bubble'); if (x) x.remove(); };
  el.addEventListener('mouseenter', show);
  el.addEventListener('mouseleave', hide);
  el.addEventListener('focus', show);
  el.addEventListener('blur', hide);
  el.addEventListener('click', (ev) => { ev.stopPropagation(); hide(); react(m, p.emoji); });
  return el;
}

/** The pill row of a message (empty: nothing is shown). */
export function reactionsRow(m) {
  const rx = h('div', { class: 'rx', dataset: { sig: fingerprint(m.reactions) } });
  if (!canReact(m)) return rx;
  const ps = m.reactions || [];
  for (const p of ps) rx.appendChild(pillEl(m, p));
  if (ps.length) {
    const more = h('button', { class: 'rx-more', type: 'button', title: tp('rx.react'),
      'aria-label': tp('rx.react_msg') }, reactIcon());
    more.addEventListener('click', (ev) => { ev.stopPropagation(); openPalette(m, more); });
    rx.appendChild(more);
  }
  return rx;
}

/** The "react" button of the message header, always visible. */
export function reactButton(m) {
  if (!canReact(m)) return null;
  const b = h('button', { class: 'rx-add', type: 'button', title: tp('rx.react'),
    'aria-label': tp('rx.react_msg'), 'aria-haspopup': 'true', 'aria-expanded': 'false' },
  reactIcon());
  b.addEventListener('click', (ev) => { ev.stopPropagation();
    // On touch, the wide phone palette (like the long press).
    const tel = window.matchMedia && window.matchMedia('(pointer: coarse)').matches;
    const el = b.closest('.msg');
    if (tel && el) openPhone(m, el); else openPalette(m, b);
  });
  return h('span', { class: 'rx-palette-wrap' }, b);
}

/** Replaces the row of message `mid` after a change. */
function redraw(m) {
  for (const el of document.querySelectorAll(`.msg[data-mid="${m.id}"]`)) {
    const old = el.querySelector(':scope > .rx');
    if (old) old.replaceWith(reactionsRow(m));
  }
}

// -- the action -----------------------------------------------------------------------

const inProgress = new Set();

async function react(m, emoji) {
  const key = `${m.id}:${emoji}`;
  if (inProgress.has(key)) return;
  inProgress.add(key);
  const methodName = action(m.reactions, emoji) === 'retirer' ? 'DELETE' : 'PUT';
  try {
    const out = await api(methodName, reactionPath(m.thread_id, m.id, emoji));
    m.reactions = out.reactions || [];
    redraw(m);
  } catch (e) {
    const el = elMessage(m.id);
    if (el && e.status !== 401) {
      const old = el.querySelector(':scope > .msg-action-err');
      if (old) old.remove();
      el.appendChild(h('div', { class: 'msg-action-err' }, errorBox(e)));
    }
  } finally {
    inProgress.delete(key);
  }
}

// -- the palette ----------------------------------------------------------------------

let open = null;   // { pal, ancre, voile, msg }

export function closePalette() {
  if (!open) return;
  const { pal: palette, ancre: anchor, voile: veil, msg } = open;
  open = null;
  palette.remove();
  if (veil) veil.remove();
  if (msg) msg.classList.remove('rx-leve', 'hovered');
  if (anchor) {
    anchor.classList.remove('ouvert');
    anchor.setAttribute('aria-expanded', 'false');
  }
}

/**
 * Full emoji panel by categories with quick search, reused in the message reaction palette
 * AND in the `😊` button of the chat composer (`composer.js`).
 * @param {{ surChoix?: (emoji: string, label: string) => void, dejaPoses?: string[] }} [opts]
 */
export function emojisPickerEl({ surChoix: onChoice, dejaPoses: alreadySet = [] } = {}) {
  const setSet = new Set(alreadySet);
  const rech = h('input', {
    class: 'emj-rech',
    type: 'search',
    placeholder: tp('rx.search_ph'),
    'aria-label': tp('rx.search_aria'),
  });
  const body = h('div', { class: 'emj-body' });
  const lib = h('div', { class: 'emj-lib', 'aria-live': 'polite', text: '\u00a0' });

  const draw = () => {
    clear(body);
    const cats = filterEmojis(rech.value);
    if (!cats.length) {
      body.appendChild(h('div', { class: 'faint emj-empty', text: tp('rx.none_found') }));
      return;
    }
    for (const cat of cats) {
      const sec = h('div', { class: 'emj-sec' },
        h('div', { class: 'emj-title', text: cat.titre }));
      const grid = h('div', { class: 'emj-grid' });
      for (const [e, l] of cat.items) {
        const already = setSet.has(e);
        const b = h('button', {
          class: 'emj-btn' + (already ? ' pose' : ''),
          type: 'button',
          title: l,
          'aria-label': already ? tp('rx.set_remove', { l }) : l,
          text: e,
        });
        const say = () => { lib.textContent = l; };
        b.addEventListener('mouseenter', say);
        b.addEventListener('focus', say);
        b.addEventListener('click', (ev) => {
          ev.stopPropagation();
          if (onChoice) onChoice(e, l);
        });
        grid.appendChild(b);
      }
      sec.appendChild(grid);
      body.appendChild(sec);
    }
  };

  rech.addEventListener('input', draw);
  rech.addEventListener('keydown', (ev) => ev.stopPropagation());
  draw();

  const wrap = h('div', { class: 'emj-picker' }, rech, body, lib);
  wrap.addEventListener('click', (ev) => ev.stopPropagation());
  wrap.__champ = rech;
  return wrap;
}

function paletteEl(m, tel, onResize) {
  const already = setOnes(m.reactions);
  const lib = h('div', { class: 'lib', 'aria-live': 'polite' }, '\u00a0');
  const say = (txt) => { lib.textContent = ''; lib.appendChild(h('b', { text: txt })); };
  const line = h('div', { class: 'ligne', role: 'menu', 'aria-label': tp('rx.react') });
  for (const [e, l] of QUICK_SET) {
    const lbl = emojiLabel(e, l);
    const b = h('button', { class: already.includes(e) ? 'pose' : null, type: 'button', role: 'menuitem',
      'aria-label': already.includes(e) ? tp('rx.set_remove', { l: lbl }) : lbl, text: e });
    b.addEventListener('mouseenter', () => say(lbl));
    b.addEventListener('focus', () => say(lbl));
    b.addEventListener('pointerdown', () => say(lbl));
    b.addEventListener('click', (ev) => { ev.stopPropagation(); closePalette(); react(m, e); });
    line.appendChild(b);
  }
  const fullWrap = h('div', { class: 'rx-full', hidden: true });
  const moreBtn = h('button', {
    class: 'rx-all',
    type: 'button',
    role: 'menuitem',
    title: tp('rx.all_emojis_dots'),
    'aria-label': tp('rx.all_emojis'),
    'aria-expanded': 'false',
    text: '＋',
  });
  moreBtn.addEventListener('mouseenter', () => say(tp('rx.all_emojis_dots')));
  moreBtn.addEventListener('focus', () => say(tp('rx.all_emojis_dots')));
  moreBtn.addEventListener('click', (ev) => {
    ev.stopPropagation();
    const open = fullWrap.hidden;
    fullWrap.hidden = !open;
    moreBtn.setAttribute('aria-expanded', String(open));
    if (open && !fullWrap.firstChild) {
      const sel = emojisPickerEl({
        dejaPoses: already,
        surChoix: (e) => { closePalette(); react(m, e); },
      });
      fullWrap.appendChild(sel);
    }
    if (onResize) onResize();
    const ch = fullWrap.firstChild && fullWrap.firstChild.__champ;
    if (open && ch) ch.focus({ preventScroll: true });
  });
  line.appendChild(moreBtn);

  line.addEventListener('keydown', (ev) => {
    const bs = [...line.querySelectorAll('button')];
    const i = bs.indexOf(document.activeElement);
    if (ev.key === 'ArrowRight' || ev.key === 'ArrowLeft') {
      ev.preventDefault();
      const j = (i + (ev.key === 'ArrowRight' ? 1 : bs.length - 1)) % bs.length;
      bs[j].focus();
    }
  });
  const palette = h('div', { class: 'rx-palette' + (tel ? ' tel' : '') }, line, lib, fullWrap);
  palette.addEventListener('click', (ev) => ev.stopPropagation());
  return palette;
}

function positionPalette(palette, target, align) {
  const anchorRect = target.getBoundingClientRect();
  const paletteRect = palette.getBoundingClientRect();
  const pos = computePalettePosition(
    anchorRect,
    {
      width: paletteRect.width || palette.offsetWidth,
      height: paletteRect.height || palette.offsetHeight,
    },
    { width: window.innerWidth, height: window.innerHeight },
    { align },
  );
  palette.style.left = `${Math.round(pos.left)}px`;
  palette.style.top = `${Math.round(pos.top)}px`;
  palette.dataset.placement = pos.placement;
}

/**
 * Opens the palette of message `m`, anchored to `anchor` (the header button, or "+" of the pills).
 * `anchor` absent: falls back to the header button (from the ⋯ menu).
 * Mounted on `document.body` with fixed positioning so it is never clipped by the scrolling
 * message container.
 */
export function openPalette(m, anchor) {
  const el = (anchor && anchor.closest('.msg')) || elMessage(m.id);
  if (!el) return;
  const target = anchor || el.querySelector(':scope > .msg-head .rx-add');
  // Without hover (phones), the header button is hidden: the palette opens as on a long
  // press (fallback of the ⋯ menu).
  if (!target || !target.offsetParent) { openPhone(m, el); return; }
  if (open && open.ancre === target) { closePalette(); return; }
  closePalette();
  const isMine = el.classList.contains('mine');
  const isMore = target.classList.contains('rx-more');
  const align = (isMine !== isMore) ? 'left' : 'right';
  const palette = paletteEl(m, false, () => positionPalette(palette, target, align));
  document.body.appendChild(palette);
  positionPalette(palette, target, align);
  if (target) {
    target.classList.add('ouvert');
    target.setAttribute('aria-expanded', 'true');
  }
  el.classList.add('hovered');
  open = { pal: palette, ancre: target, voile: null, msg: el, portal: true };
  const first = palette.querySelector('button');
  if (first) first.focus({ preventScroll: true });
}

// The text copied by "Copy the text", per displayed message (set by longPress; messages.js
// computes it, without cyclic import).
const aCopy = new WeakMap();

/**
 * On phones: the message raised above an overlay, the palette above.
 * Under the emojis, "Copy the text": the long press, a native selection gesture, opens the
 * palette here, so copying goes through it.
 */
function openPhone(m, el) {
  closePalette();
  const veil = h('div', { class: 'rx-veil' });
  veil.addEventListener('click', (ev) => { ev.stopPropagation(); closePalette(); });
  document.body.appendChild(veil);
  el.classList.add('rx-leve');
  const palette = paletteEl(m, true);
  const text = aCopy.get(el);
  if (text) {
    const b = h('button', { class: 'rx-copy', type: 'button', text: tp('rx.copy_text'),
      'aria-label': tp('rx.copy_msg_text') });
    b.addEventListener('click', async (ev) => {
      ev.stopPropagation();
      const ok = await copyText(text);
      closePalette();
      copyNotice(ok);
    });
    palette.appendChild(b);
    // "Reply quoting": the selection made in this message (the long press sets it), else the
    // whole message; thread.js prepares the reply (event, without cyclic import).
    const s = getSelection();
    const chosen = s && !s.isCollapsed && s.rangeCount
      && el.contains(s.getRangeAt(0).commonAncestorContainer) ? s.toString() : '';
    const c = h('button', { class: 'rx-copy', type: 'button',
      text: chosen.trim() ? tp('rx.quote_selection') : tp('rx.quote_reply') });
    c.addEventListener('click', (ev) => {
      ev.stopPropagation();
      closePalette();
      dispatchEvent(new CustomEvent('odea:citer', { detail: { el, passage: chosen.trim() ? chosen : text } }));
    });
    palette.appendChild(c);
  }
  el.appendChild(palette);
  open = { pal: palette, ancre: null, voile: veil, msg: el, portal: false };
}

/**
 * A long press (finger only) on a message opens the palette; `texte`: what its "Copy the
 * text" copies.
 */
export function longPress(el, m, text) {
  if (!canReact(m)) return;
  if (text) aCopy.set(el, text);
  let timer = null;
  let departure = null;
  let swallow = false;   // the click following the lifted finger does not close the palette
  const cancel = () => { clearTimeout(timer); timer = null; };
  el.addEventListener('pointerdown', (ev) => {
    swallow = false;
    if (ev.pointerType !== 'touch' || ev.target.closest('a, button, input, textarea, .rx-palette')) return;
    departure = [ev.clientX, ev.clientY];
    cancel();
    timer = setTimeout(() => { timer = null; swallow = true; openPhone(m, el); }, LONG_PRESS_MS);
  });
  el.addEventListener('click', (ev) => {
    if (!swallow) return;
    swallow = false;
    ev.stopPropagation();
    ev.preventDefault();
  }, true);
  el.addEventListener('pointermove', (ev) => {
    if (timer && departure && Math.hypot(ev.clientX - departure[0], ev.clientY - departure[1]) > 10) cancel();
  });
  for (const t of ['pointerup', 'pointercancel', 'pointerleave']) el.addEventListener(t, cancel);
  el.addEventListener('contextmenu', (ev) => { if (open && open.msg === el) ev.preventDefault(); });
}

document.addEventListener('click', (ev) => {
  const target = /** @type {Element} */ (ev.target);
  if (open && !(target.closest && target.closest('.rx-palette'))) closePalette();
});
document.addEventListener('keydown', (ev) => {
  if (ev.key !== 'Escape' || !open) return;
  const anchor = open.ancre;
  closePalette();
  if (anchor && anchor.isConnected) anchor.focus({ preventScroll: true });
});
document.addEventListener('scroll', (ev) => {
  if (!open || !open.portal) return;
  if (ev.target && open.pal.contains(ev.target)) return;
  closePalette();
}, true);
window.addEventListener('resize', () => {
  if (open && open.portal) closePalette();
});

// -- at the thread heartbeat ------------------------------------------------------------

/**
 * `carte`: the pills of the whole thread (`reactions` at the top of a page, id -> pills).
 * Redraws only the rows that change; `byId` keeps the messages up to date.
 */
export function followReactions(box, card, byId) {
  const displayed = new Map();
  for (const rx of box.querySelectorAll('.msg[data-mid] > .rx')) {
    displayed.set(Number(rx.parentElement.dataset.mid), rx.dataset.sig || '');
  }
  for (const id of toRedraw(displayed, card)) {
    const m = byId.get(id);
    if (!m) continue;
    m.reactions = card[id] || [];
    if (open && open.msg && Number(open.msg.dataset.mid) === id) continue;
    redraw(m);
  }
  // A system pill has no reaction row; the ⏳ line takes its "delivered ✅" tag when the
  // session reacts to it.
  for (const el of box.querySelectorAll('.msg-sys.evt-waiting_turn[data-mid], .msg-sys.evt-attente_tour[data-mid]')) {
    const id = Number(el.dataset.mid);
    const m = byId.get(id);
    const text = el.querySelector('.msg-sys-x');
    if (!m || !text || el.querySelector('.msg-sys-tag')) continue;
    m.reactions = card[id] || [];
    if (awaitingDelivery(m)) {
      text.after(h('span', { class: 'doc-sign msg-sys-tag', text: tp('ev.remis') }));
    }
  }
}
