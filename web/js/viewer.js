/*
 * Odea v2 — the user's interface, viewer.js:
 * Full-screen image viewer: zoom, pan, pinch, swipe, thumbnail strip, keyboard navigation,
 * history back interception, and optional review-deck workshop panel (`viewer-deck-pane.js`).
 *
 * Native ES module, no build tool; entry point and loading rules: app.js. Depends on neither
 * attachments.js nor messages.js (they call it): the image is read by the `load` function
 * given to it.
 */

import { tp } from './i18n-pure.js';
import { h, doSessionName, when } from './core.js';
import { toggleZoom, counter, deckCounter, decision, distance, doubleTap, isInImage,
  mergeImages, indexById, caption, limitTo, margins, middle, pinch, answerPossible, sizeWithMargins,
  imageTitle, neighbor, wheelZoom, zoomAround, viewerKeyStroke } from './viewer-pure.js';
import { createDeckPane, foldedPane } from './viewer-deck-pane.js';

const mouse = () => typeof matchMedia === 'function' && matchMedia('(pointer: fine) and (min-width: 641px)').matches;

// -- known images, per thread ----------------------------------------------------------

const register = new Map();

/**
 * Notes the images of a thread: `{ id, nom, type, taille, created_at, message_id, auteur }`;
 * other types are discarded.
 */
export function recordImages(tid, attachments) {
  register.set(tid, mergeImages(register.get(tid), attachments));
}

let responder = null;
/**
 * thread.js sets here what "Reply on this image" does: `(tid, piece) => void`. Without it, the
 * button is not shown.
 */
export function onAnswer(f) { responder = f; }

/**
 * A view hosting the viewer (the full-screen documents) redirects "Reply on this image" to
 * its own writing area; `null` gives control back to thread.js.
 */
let detour = null;
export function divertAnswer(f) { detour = f; }

let open = null;

// -- the icon ----------------------------------------------------------------------------

const NS = 'http://www.w3.org/2000/svg';
function trace(...paths) {
  const svg = document.createElementNS(NS, 'svg');
  for (const [k, v] of [['viewBox', '0 0 16 16'], ['width', '20'], ['height', '20'],
    ['aria-hidden', 'true']]) svg.setAttribute(k, v);
  for (const d of paths) {
    const p = document.createElementNS(NS, 'path');
    for (const [k, v] of [['d', d], ['fill', 'none'], ['stroke', 'currentColor'],
      ['stroke-width', '1.4'], ['stroke-linecap', 'round'], ['stroke-linejoin', 'round']]) {
      p.setAttribute(k, v);
    }
    svg.appendChild(p);
  }
  return svg;
}
const ICONS = {
  fermer: () => trace('M3.5 3.5l9 9', 'M12.5 3.5l-9 9'),
  prec: () => trace('M10 3l-5 5 5 5'),
  suiv: () => trace('M6 3l5 5-5 5'),
  plus: () => trace('M8 3v10', 'M3 8h10'),
  moins: () => trace('M3 8h10'),
  ajuster: () => trace('M2.5 6V2.5H6', 'M10 2.5h3.5V6', 'M13.5 10v3.5H10', 'M6 13.5H2.5V10'),
  repondre: () => trace('M6.5 3L2.5 7l4 4', 'M2.5 7h7a4 4 0 014 4v1.5'),
  telecharger: () => trace('M8 2.5v8', 'M4.8 7.3l3.2 3.2 3.2-3.2', 'M2.5 13.5h11'),
  envoi: () => trace('M8 12.7V3.3', 'M4 7.3l4-4 4 4'),
};

function button(cssClass, icon, label, onclick, text) {
  const b = h('button', { class: `video-b ${cssClass}`, type: 'button', 'aria-label': label,
    title: label });
  b.appendChild(ICONS[icon]());
  if (text) b.appendChild(h('span', { class: 'video-b-t', text: text }));
  b.addEventListener('click', (ev) => { ev.stopPropagation(); onclick(); });
  return b;
}

// -- open -------------------------------------------------------------------------------

/**
 * Opens `attachment` (an image of thread `tid`) full screen.
 */
export function openImage(tid, attachment, load, opts = {}) {
  if (open) return;
  const own = Array.isArray(opts.liste) && opts.liste.length ? opts.liste : null;
  if (!own) recordImages(tid, [attachment]);
  const list = own || register.get(tid);
  let i = own ? Math.min(Math.max(0, opts.index || 0), list.length - 1) : Math.max(0, indexById(list, attachment.id));
  const answerValue = opts.repondre !== false && !own;
  const before = /** @type {HTMLElement|null} */ (document.activeElement);

  let view = { w: 1, h: 1 };
  let size = { w: 1, h: 1 };
  let state = { z: 1, x: 0, y: 0 };
  let currentItem = 0;

  const img = h('img', { class: 'video-img', alt: '', draggable: 'false' });
  const pendingWait = h('div', { class: 'video-waiting', role: 'status', text: tp('visio.loading') });
  const scene = h('div', { class: 'video-scene' }, img, pendingWait);
  const name = h('span', { class: 'video-name' });
  const meta = h('span', { class: 'video-meta' });
  const account = h('span', { class: 'video-account', 'aria-live': 'polite' });
  const paneButton = h('button', { class: 'video-b video-vo-open', type: 'button', hidden: true,
    title: tp('visio.show_panel_tip') });
  const navHint = h('span', { class: 'video-nav-hint', 'aria-hidden': 'true', text: tp('visio.nav_hint') });
  const top = h('div', { class: 'video-top' },
    h('div', { class: 'video-info' }, name, meta), account, navHint, paneButton,
    button('video-x', 'fermer', tp('visio.close_esc'), () => close(), tp('visio.close')));
  const previousEntry = button('video-nav video-prev', 'prec', tp('visio.prev_img'), () => go(-1));
  const nextOne = button('video-nav video-next', 'suiv', tp('visio.next_img'), () => go(1));
  scene.append(previousEntry, nextOne);
  const tier = h('span', { class: 'video-niveau', 'aria-hidden': 'true' });
  const zoom = h('div', { class: 'video-zoom' },
    button('visio-zm', 'moins', tp('lect.zoom_out'), () => zoomer(-0.5)),
    tier,
    button('visio-zp', 'plus', tp('lect.zoom_in'), () => zoomer(0.5)),
    button('visio-za', 'ajuster', tp('visio.fit_screen_key'), () => adjust(), tp('visio.fit_screen')));
  const answer = h('button', { class: 'btn primary video-answer', type: 'button' });
  answer.appendChild(ICONS.repondre());
  answer.appendChild(h('span', { text: tp('visio.reply_image') }));
  answer.addEventListener('click', (ev) => {
    ev.stopPropagation();
    const p = list[i];
    const next = detour || responder;
    close(() => { if (next) next(tid, p); });
  });

  // Thumbnail strip with verdict dots when viewing a multi-image document
  const A = opts.assemblage || null;
  let root = null;
  let stripEl = null;
  let stripItems = [];
  const updateStrip = () => {
    if (!stripItems.length) return;
    stripItems.forEach(({ btn, dot, item }, idx) => {
      btn.classList.toggle('on', idx === i);
      btn.setAttribute('aria-current', idx === i ? 'true' : 'false');
      if (dot && A && typeof A.lire === 'function' && item.bloc != null) {
        const st = (A.lire(item.bloc) || {}).statut || 'to_review';
        const stCls = typeof A.classeDe === 'function' ? A.classeDe(st) : st;
        dot.className = `video-strip-dot st-${stCls || 'to_review'}`;
        dot.hidden = !st || st === 'to_review';
      }
    });
  };

  const workshop = A ? createDeckPane({
    tid,
    A,
    getItem: () => list[i] || {},
    paneButton,
    getRoot: () => root,
    measure: () => measure(),
    updateStrip,
    icons: ICONS,
  }) : null;

  if (workshop && list.length > 1) {
    stripItems = list.map((item, idx) => {
      const thumbImg = h('img', { class: 'video-strip-img', alt: imageTitle(item), loading: 'lazy' });
      const loadThumb = typeof A.miniature === 'function' ? A.miniature(item.id) : load(tid, item.id);
      Promise.resolve(loadThumb).then((url) => { if (url) thumbImg.src = url; }).catch(() => {});
      const dot = h('span', { class: 'video-strip-dot', 'aria-hidden': 'true', hidden: true });
      const btn = h('button', {
        class: `video-strip-item${idx === i ? ' on' : ''}`,
        type: 'button',
        title: imageTitle(item),
        'aria-label': imageTitle(item),
      }, thumbImg, dot);
      btn.addEventListener('click', (ev) => {
        ev.stopPropagation();
        if (idx === i) return;
        i = idx;
        show();
      });
      return { btn, dot, item };
    });
    stripEl = h('div', { class: 'video-strip', role: 'list', 'aria-label': tp('visio.thumb_strip_aria') },
      ...stripItems.map((x) => x.btn));
  }
  const bottom = h('div', { class: 'video-bottom' }, zoom,
    !workshop && typeof opts.telecharger === 'function'
      ? button('video-dl', 'telecharger', tp('de.download'), () => opts.telecharger(list[i]), tp('de.download')) : null,
    workshop ? null : answer);
  const column = h('div', { class: 'video-col' }, top, scene, stripEl, bottom);
  root = h('div', { class: `video-view${workshop ? ' workshop' : ''}`, role: 'dialog', 'aria-modal': 'true',
    'aria-label': workshop ? tp('visio.deck_img_aria') : tp('visio.img_aria') },
  column, workshop && workshop.el);

  // -- rendering of the state
  const putDown = (animated) => {
    img.classList.toggle('animated', !!animated);
    img.style.transform = `translate(${state.x}px, ${state.y}px) scale(${state.z})`;
    img.style.setProperty('--video-z', String(state.z));
    tier.textContent = `${Math.round(state.z * 100)} %`;
    root.classList.toggle('zoomed', state.z > 1.01);
  };
  const measure = () => {
    view = { w: scene.clientWidth || 1, h: scene.clientHeight || 1 };
    size = sizeWithMargins(img.naturalWidth, img.naturalHeight, view.w, view.h, margins(mouse()));
    img.style.width = `${size.w}px`;
    img.style.height = `${size.h}px`;
    state = limitTo(state, size, view);
    putDown(false);
  };
  const background = (opacity) => { root.style.setProperty('--video-veil', String(opacity)); };

  const show = () => {
    const p = list[i];
    const token = ++currentItem;
    name.textContent = imageTitle(p);
    name.title = imageTitle(p);
    meta.textContent = [p.titre ? p.name : '', p.auteur ? doSessionName(p.auteur) : '', p.created_at ? when(p.created_at) : '']
      .filter(Boolean).join(' · ');
    root.setAttribute('aria-label', caption({ name: imageTitle(p) }, p.auteur ? doSessionName(p.auteur) : '',
      p.created_at ? when(p.created_at) : ''));
    const j = neighbor(i, list.length, 1);
    account.textContent = A ? deckCounter(i, list.length, j === null ? null : list[j])
      : counter(i, list.length);
    if (workshop) workshop.maj();
    previousEntry.hidden = neighbor(i, list.length, -1) === null;
    nextOne.hidden = neighbor(i, list.length, 1) === null;
    answer.hidden = !(answerValue && (detour || responder) && answerPossible(p));
    state = { z: 1, x: 0, y: 0 };
    img.classList.remove('pret');
    pendingWait.hidden = false;
    pendingWait.textContent = tp('visio.loading');
    pendingWait.classList.remove('erreur');
    putDown(false);
    load(tid, p.id).then((url) => {
      if (token !== currentItem) return;
      img.alt = p.name;
      img.onload = () => {
        if (token !== currentItem) return;
        pendingWait.hidden = true;
        measure();
        img.classList.add('pret');
      };
      img.src = url;
    }, () => {
      if (token !== currentItem) return;
      pendingWait.textContent = tp('visio.load_error');
      pendingWait.classList.add('erreur');
    });
    for (const s of [1, -1]) {
      const k = neighbor(i, list.length, s);
      if (k !== null) load(tid, list[k].id).catch(() => {});
    }
  };

  const go = (direction) => {
    const j = neighbor(i, list.length, direction);
    if (j === null) { recenter(); putDown(true); return; }
    i = j;
    show();
  };
  const adjust = () => { state = { z: 1, x: 0, y: 0 }; putDown(true); };
  const zoomer = (delta) => {
    state = zoomAround(state, state.z + delta * state.z, { x: 0, y: 0 }, size, view);
    putDown(true);
  };

  // -- gestures: one finger moves / swipes, two fingers pinch, the wheel zooms
  const fingers = new Map();
  let departure = null;
  let pinchValue = null;
  let pressLast = null;
  const center = (ev) => {
    const r = scene.getBoundingClientRect();
    return { x: ev.clientX - r.left - r.width / 2, y: ev.clientY - r.top - r.height / 2 };
  };
  const inView = (ev) => {
    const r = scene.getBoundingClientRect();
    return { x: ev.clientX - r.left, y: ev.clientY - r.top };
  };
  const fingersTwo = () => {
    const [a, b] = [...fingers.values()];
    return { d: distance(a, b), m: middle(a, b) };
  };

  scene.addEventListener('pointerdown', (ev) => {
    if (ev.pointerType === 'mouse' && ev.button !== 0) return;
    const target = ev.target;
    if (target && target.closest && target.closest('button')) return;
    scene.setPointerCapture(ev.pointerId);
    fingers.set(ev.pointerId, center(ev));
    img.classList.remove('animated');
    if (fingers.size === 1) {
      departure = { ...center(ev), e: { ...state }, t: Date.now(), bouge: false, vue: inView(ev) };
    } else if (fingers.size === 2) {
      departure = null;
      pinchValue = { ...state, ...fingersTwo() };
    }
  });

  scene.addEventListener('pointermove', (ev) => {
    if (!fingers.has(ev.pointerId)) return;
    fingers.set(ev.pointerId, center(ev));
    if (fingers.size >= 2 && pinchValue) {
      const { d, m } = fingersTwo();
      state = pinch(pinchValue, d, m, size, view);
      putDown(false);
      return;
    }
    if (!departure) return;
    const c = center(ev);
    const dx = c.x - departure.x;
    const dy = c.y - departure.y;
    if (Math.hypot(dx, dy) > 8) departure.bouge = true;
    if (!departure.bouge) return;
    if (departure.e.z > 1.01) {
      state = limitTo({ z: departure.e.z, x: departure.e.x + dx, y: departure.e.y + dy }, size, view);
    } else {
      state = { z: departure.e.z, x: dx, y: dy };
      background(Math.max(0.35, 1 - Math.max(0, dy) / view.h));
    }
    putDown(false);
  });

  const lift = (ev) => {
    if (!fingers.has(ev.pointerId)) return;
    fingers.delete(ev.pointerId);
    if (pinchValue) {
      if (fingers.size < 2) {
        pinchValue = null;
        const remainder = [...fingers.values()][0];
        departure = remainder ? { ...remainder, e: { ...state }, t: Date.now(), bouge: true, vue: null } : null;
        state = limitTo(state, size, view);
        putDown(true);
      }
      return;
    }
    if (fingers.size > 0 || !departure) return;
    const d = departure;
    departure = null;
    background(1);
    if (ev.type === 'pointercancel') { state = limitTo({ ...d.e }, size, view); putDown(true); return; }
    const c = center(ev);
    const dx = c.x - d.x;
    const dy = c.y - d.y;
    if (!d.bouge) { press(ev, d); return; }
    if (d.e.z > 1.01) { state = limitTo(state, size, view); putDown(true); return; }
    const what = decision(dx, dy, view);
    if (what === 'fermer') close();
    else if (what === 'suivant') go(1);
    else if (what === 'precedent') go(-1);
    else recenter();
  };
  scene.addEventListener('pointerup', lift);
  scene.addEventListener('pointercancel', lift);

  const recenter = () => { state = { z: state.z > 1.01 ? 1 : state.z, x: 0, y: 0 }; };

  const press = (ev, d) => {
    const now = { t: Date.now(), x: ev.clientX, y: ev.clientY };
    const double = doubleTap(pressLast, now);
    pressLast = double ? null : now;
    const p = inView(ev);
    if (double) {
      state = zoomAround(state, toggleZoom(state.z, size.max), { x: d.x, y: d.y }, size, view);
      putDown(true);
      return;
    }
    if (img.classList.contains('pret') && !isInImage(p, state, size, view)) close();
  };

  scene.addEventListener('wheel', (ev) => {
    ev.preventDefault();
    const c = center(ev);
    state = zoomAround(state, wheelZoom(state.z, ev.deltaY, ev.deltaMode, size.max), c, size, view);
    putDown(false);
  }, { passive: false });

  // -- keyboard
  const keyStroke = (ev) => {
    const field = ev.target && ev.target.closest ? ev.target.closest('input, textarea, select') : null;
    if (field) {
      if (ev.key === 'Escape') { ev.preventDefault(); close(); }
      return;
    }
    if (ev.key === 'Escape') { ev.preventDefault(); close(); return; }
    if (ev.key === 'ArrowLeft') { ev.preventDefault(); go(-1); return; }
    if (ev.key === 'ArrowRight') { ev.preventDefault(); go(1); return; }
    if (ev.key === '+' || ev.key === '=') { ev.preventDefault(); zoomer(0.5); return; }
    if (ev.key === '-') { ev.preventDefault(); zoomer(-0.5); return; }
    if (ev.key === '0') { ev.preventDefault(); adjust(); return; }
    if (workshop) {
      if (ev.key === 'c' || ev.key === 'C') {
        ev.preventDefault();
        if (workshop.replie()) workshop.plier(false);
        workshop.saisie.focus();
        return;
      }
      const bid = (list[i] || {}).bloc ?? null;
      const g = bid === null ? null : viewerKeyStroke(ev.key, A.choix(bid)) || (A.touche ? A.touche(ev.key, bid) : null);
      if (g && g.statut) { ev.preventDefault(); workshop.decider(g.statut); return; }
    }
    if (ev.key === 'Tab') {
      const targets = [...root.querySelectorAll('button:not([hidden]):not(:disabled), textarea:not(:disabled)')]
        .filter((x) => x.offsetParent !== null);
      if (!targets.length) return;
      const first = targets[0];
      const latest = targets[targets.length - 1];
      if (ev.shiftKey && document.activeElement === first) { ev.preventDefault(); latest.focus(); }
      else if (!ev.shiftKey && document.activeElement === latest) { ev.preventDefault(); first.focus(); }
      else if (!root.contains(document.activeElement)) { ev.preventDefault(); first.focus(); }
    }
  };
  const resize = () => {
    measure();
    if (workshop) workshop.hauteurSaisie();
  };

  let entry = false;
  const onBack = (ev) => {
    ev.stopImmediatePropagation();
    entry = false;
    close();
  };

  function close(after) {
    if (open !== root) return;
    open = null;
    currentItem += 1;
    window.removeEventListener('popstate', onBack, true);
    if (entry) {
      entry = false;
      const swallow = (ev) => {
        ev.stopImmediatePropagation();
        window.removeEventListener('popstate', swallow, true);
        if (after) after();
      };
      window.addEventListener('popstate', swallow, true);
      history.back();
    } else if (after) after();
    document.removeEventListener('keydown', keyStroke, true);
    window.removeEventListener('resize', resize);
    window.removeEventListener('orientationchange', resize);
    document.documentElement.classList.remove('video-open');
    root.remove();
    if (before && before.isConnected && typeof before.focus === 'function') before.focus();
  }

  open = root;
  try {
    history.pushState({ ...(history.state || {}), visio: true }, '', location.href);
    entry = true;
    window.addEventListener('popstate', onBack, true);
  } catch (e) { /* without history: Escape and "Close" are enough */ }
  document.documentElement.classList.add('video-open');
  document.body.appendChild(root);
  document.addEventListener('keydown', keyStroke, true);
  window.addEventListener('resize', resize);
  window.addEventListener('orientationchange', resize);
  if (workshop && matchMedia('(max-width: 899px)').matches) workshop.plier(true, false);
  else if (workshop && foldedPane()) workshop.plier(true);
  view = { w: scene.clientWidth || 1, h: scene.clientHeight || 1 };
  show();
  const x = root.querySelector('.video-x');
  if (x) x.focus({ preventScroll: true });
}
