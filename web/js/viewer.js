/*
 * Agora v2 — the user's interface, viewer.js:
 * seeing an attached image full screen: a click on the image of a thread message or of a
 * line of the "Documents" panel opens it fitted to the screen, with its name, author and
 * date. Pinch or wheel to zoom, double tap to enlarge, drag to move the zoomed image; fitted
 * image: swipe left / right to go to the next / previous one (arrows on keyboard and mouse),
 * swipe down, Escape or tap outside the image to close. "Reply on this image" closes the
 * view and prepares a reply to the carrier message (thread.js).
 *
 * Opened from a review deck, it receives the list of its images (`opts.liste`) and stays
 * within it: neither the other images of the thread nor "Reply on this image", which led
 * nowhere there; the title is the block caption, the file name moves to the line below.
 *
 * Opened from a deck (`opts.assemblage`, set by decks-screen.js), it carries under the
 * image a bar: the choices of this deck (the current one marked, keys 1 to 3), a remark on
 * the shown block, the count of remarks, zoom on the left. The screen provides the card
 * actions (same API, same POST) and the block state, reread after each action; deciding from
 * the bar updates the card behind. Previous / next follows the given list (the order of the
 * deck blocks, sections included) and the counter says so ("block 2 / 7 · next: …"). Zoom
 * goes below the fitted size (100% = fitted) down to 25%; "fit to screen" brings it back.
 *
 * The remark also leaves from a "Send" button at the end of the input (same rendering as the
 * other send buttons: line icon + label, `btn primary`), inactive while the text is empty;
 * Enter still sends.
 *
 * Arrows, living in the stage, take control back on click: a press starting from a button
 * opens no gesture, since pointer capture would have sent the `click` back to the stage and
 * swallowed it before the button; dragging, the wheel and double tap on the image do not
 * change.
 *
 * No library: pointer events (mouse, finger, stylus, one code), the image placed by
 * `transform`; the rules (zoom bounds, panning, gesture decision) are in viewer-pure.js.
 * Colors come from theme variables (agora.css).
 *
 * Native ES module, no build tool; entry point and loading rules: app.js. Depends on neither
 * attachments.js nor messages.js (they call it): the image is read by the `charger` function
 * given to it.
 */

import { tp } from './i18n-pure.js';
import { appendAll, clear, h, doSessionName, when } from './core.js';
import { toggleZoom, counter, deckCounter, blockContext, decision, distance, doubleTap, isInImage,
  mergeImages, indexById, caption, limitTo, margins, middle, pinch, answerPossible, sizeWithMargins,
  imageTitle, neighbor, wheelZoom, zoomAround, viewerChoiceShortcut, viewerKeyStroke } from './viewer-pure.js';

// a remark begun on the image of a block survives closing the view (Escape closes it with
// one press): it comes back at the next opening, for the life of the page.
const remDrafts = new Map();
// the panel of a deck image, folded or not, from one opening to the next (browser
// preference, without guarantee).
const KEY_PANE = 'agora.visio.volet';
function foldedPane() { try { return localStorage.getItem(KEY_PANE) === 'replie'; } catch (e) { return false; } }
function recordPane(folded) {
  try { if (folded) localStorage.setItem(KEY_PANE, 'replie'); else localStorage.removeItem(KEY_PANE); } catch (e) { /* in memory */ }
}
const mouse = () => typeof matchMedia === 'function' && matchMedia('(pointer: fine) and (min-width: 641px)').matches;

// -- known images, per thread ----------------------------------------------------------

// Fed by the drawn messages (attachments.js) and the list of the thread's attachments
// (documents.js): the viewer moves from one image to another without asking for anything
// more.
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
  // the send arrow of the thread composer (thread.js, "envoi"), brought onto the 16 × 16 icon
  // grid of here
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
 * Opens `piece` (an image of thread `tid`) full screen. `charger(tid, id)` returns a promise
 * of the image URL (attachments.js: the cached preview). `opts`: `liste`: the only images to
 * browse (those of a document), `index`: the starting rank in this list; without `liste`,
 * the known images of the thread. `repondre: false` removes "Reply on this image".
 * `telecharger(image)`: a "Download" button for the shown image. `assemblage`: the bar under
 * the image: `choix(bloc)` (the choices of the block: `cle`, `libelle`, `raccourci`,
 * `classe`; none when it asks no decision),
 * `peutEcrire`, `libelleRemarques(n)`, `lire(bloc)` (the set status and the number of
 * remarks of the block), `note(bloc)` (the screen's last refusal), `decider(bloc, cle)` and
 * `remarquer(bloc, texte)` (the card actions), `touche(key, bloc)` (the shortcut → `{ statut }`);
 * block functions take the block of the shown image.
 */
export function openImage(tid, attachment, load, opts = {}) {
  if (open) return;
  const own = Array.isArray(opts.liste) && opts.liste.length ? opts.liste : null;
  if (!own) recordImages(tid, [attachment]);
  const list = own || register.get(tid);
  let i = own ? Math.min(Math.max(0, opts.index || 0), list.length - 1) : Math.max(0, indexById(list, attachment.id));
  const answerValue = opts.repondre !== false && !own;
  const before = document.activeElement;

  let view = { w: 1, h: 1 };
  let size = { w: 1, h: 1 };
  let state = { z: 1, x: 0, y: 0 };
  let currentItem = 0; // the request in progress: a late response for another image is lost

  const img = h('img', { class: 'video-img', alt: '', draggable: 'false' });
  const pendingWait = h('div', { class: 'video-waiting', role: 'status', text: tp('visio.loading') });
  const scene = h('div', { class: 'video-scene' }, img, pendingWait);
  const name = h('span', { class: 'video-name' });
  const meta = h('span', { class: 'video-meta' });
  const account = h('span', { class: 'video-account', 'aria-live': 'polite' });
  // "Close" spelled out (Escape on keyboard, browser or mouse Back too)
  const paneButton = h('button', { class: 'video-b video-vo-open', type: 'button', hidden: true,
    title: tp('visio.show_panel_tip') });
  const navHint = h('span', { class: 'video-nav-hint', 'aria-hidden': 'true', text: tp('visio.nav_hint') });
  const top = h('div', { class: 'video-top' },
    h('div', { class: 'video-info' }, name, meta), account, navHint, paneButton,
    button('video-x', 'fermer', tp('visio.close_esc'), () => close(), tp('visio.close')));
  const previousEntry = button('video-nav video-prev', 'prec', tp('visio.prev_img'), () => go(-1));
  const nextOne = button('video-nav video-next', 'suiv', tp('visio.next_img'), () => go(1));
  // the arrows live in the stage: centered on it; in a deck, the bottom bar shrinks it; full
  // screen, it has the whole height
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

  // -- the panel of a deck -----------------------------------
  // To the right of the image (below it on phones), foldable: the whole caption, the section
  // text, the remarks already written on this block, then the choices of this block (current
  // one marked, keys 1 to 3) and a multi-line remark. The actions are those of the screen
  // (same API): the card updates behind. A section and a panel without choices have none; an
  // attachment of a thread, no panel.
  const A = opts.assemblage || null;
  let workshop = null;
  if (A) {
    const brKey = (bid) => `${tid}|${bid}`;
    const err = h('p', { class: 'video-err', role: 'alert', hidden: true });
    const remAccount = h('span', { class: 'video-rem-c' });
    const remN = h('span', { class: 'video-rem-n', 'aria-hidden': 'true', text: '0' });
    const input = h('textarea', { class: 'video-rem-i', rows: '3', autocomplete: 'off',
      placeholder: tp('visio.remark_enter_ph'), 'aria-label': tp('visio.remark_aria'),
      title: tp('visio.remark_tip') });
    // the area grows with the text up to its CSS cap (a dozen lines, `max-height`), then
    // scrolls. Nothing while it is not displayed (folded panel: `scrollHeight` is 0);
    // unfolding and resizing recompute it.
    const inputHeight = () => {
      if (!input.isConnected || !input.getClientRects().length) return;
      input.style.height = 'auto';
      const edge = input.offsetHeight - input.clientHeight;
      input.style.height = `${input.scrollHeight + edge}px`;
    };
    const currentBlock = () => (list[i] || {}).bloc ?? null;
    // the buttons are those of the shown block: from one image to the next, the choices differ
    const choiceRow = h('div', { class: 'video-choice', role: 'group', 'aria-label': tp('visio.decide_block_aria'), hidden: true });
    let buttons = [];
    const drawChoices = (bid) => {
      buttons = A.choix(bid).map((c, idx, all) => {
        const sc = viewerChoiceShortcut(c, idx, all);
        const b = h('button', { class: `video-ch st-${c.classe || 'neutre'}`, type: 'button', dataset: { cle: c.cle },
          'aria-pressed': 'false', title: `${c.libelle} (${sc})` },
        h('span', { text: c.libelle }),
        h('kbd', { class: 'video-ch-k', 'aria-hidden': 'true', text: sc }));
        b.addEventListener('click', (ev) => { ev.stopPropagation(); decide(c.cle); });
        return b;
      });
      clear(choiceRow).append(...buttons);
      choiceRow.hidden = !buttons.length;
      choiceRow.classList.toggle('many', buttons.length > 3);
    };
    let choicesOfBlock = null;
    let sendValue = false;
    const say = (m) => { err.textContent = m || ''; err.hidden = !m; };
    // the same send button as Agora's other bars: line icon + label, `btn primary`, inactive
    // while the remark is empty (same rule as `envoyer`, which keeps Ctrl + Enter).
    const sendButton = h('button', { class: 'btn primary video-rem-e', type: 'button',
      disabled: true, title: tp('visio.send_remark_tip') },
    ICONS.envoi(), h('span', { text: tp('pt.send') }));
    sendButton.addEventListener('click', (ev) => { ev.stopPropagation(); send(); });
    const updateButtons = () => {
      for (const b of buttons) b.disabled = sendValue || !A.peutEcrire;
      input.disabled = sendValue || !A.peutEcrire;
      sendButton.disabled = sendValue || !A.peutEcrire || !input.value.trim();
    };

    // the content of the panel: caption, section, block history, remarks of the shown block
    const voLeg = h('p', { class: 'video-vo-leg' });
    const voSection = h('div', { class: 'video-vo-sec' });
    const voHist = h('div', { class: 'video-vo-hist', hidden: true });
    const voRemT = h('div', { class: 'video-vo-k' }, h('span', { text: tp('visio.remarks') }), remAccount);
    const voRem = h('ol', { class: 'video-vo-rem' });
    const body = h('div', { class: 'video-vo-body' }, voLeg, voSection, voHist, voRemT, voRem);
    const content = () => {
      const p = list[i] || {};
      const bid = currentBlock();
      const leg = (p.titre || '').trim();
      voLeg.textContent = leg || p.name || '';
      voLeg.classList.toggle('sans', !leg);
      const rawCtx = typeof A.contexte === 'function' ? (A.contexte() || {}) : {};
      const c = bid !== null && Array.isArray(rawCtx.blocs)
        ? blockContext(rawCtx.blocs, rawCtx.remarques, bid)
        : { section: null, remarques: null };
      clear(voSection);
      voSection.hidden = !c.section;
      if (c.section) {
        appendAll(voSection, [h('div', { class: 'video-vo-k', text: tp('visio.section') }),
          c.section.titre ? h('p', { class: 'video-vo-st', text: c.section.titre }) : null,
          c.section.texte ? h('p', { class: 'video-vo-sx', text: c.section.texte }) : null]);
      }
      clear(voHist);
      const blk = bid !== null && Array.isArray(rawCtx.blocs)
        ? rawCtx.blocs.find((x) => x && x.id === bid) : null;
      if (blk) {
        const ver = blk.version || 1;
        const who = blk.author ? doSessionName(blk.author) : (p.auteur ? doSessionName(p.auteur) : '');
        const dt = blk.modified_at || blk.created_at || p.created_at || '';
        const metaLine = [`v${ver}`, who, dt ? when(dt) : ''].filter(Boolean).join(' · ');
        voHist.hidden = false;
        voHist.append(
          h('div', { class: 'video-vo-k', text: tp('te.block_history') }),
          h('p', { class: 'video-vo-hl', text: `${metaLine} — ${tp('visio.added')}` }),
        );
      } else {
        voHist.hidden = true;
      }
      clear(voRem);
      if (Array.isArray(c.remarques)) {
        voRemT.hidden = false;
        // none: the header count says it ("no remark")
        voRem.hidden = !c.remarques.length;
        for (const r of c.remarques) {
          voRem.appendChild(h('li', { class: 'video-vo-r' },
            h('div', { class: 'video-vo-rh' }, h('b', { text: r.author ? doSessionName(r.author) : '' }),
              h('span', { text: r.created_at ? when(r.created_at) : '' })),
            h('p', { class: 'video-vo-rt', text: r.body })));
        }
      } else {
        // without the screen context, the count alone, in the header
        voRem.hidden = true;
      }
    };
    /** The state of the shown block (set status, remarks), reread after each action. */
    const reread = () => {
      const bid = currentBlock();
      if (bid === null) return;
      const e = A.lire(bid);
      if (bid !== choicesOfBlock) { choicesOfBlock = bid; drawChoices(bid); }
      for (const b of buttons) {
        const on = e.statut === b.dataset.cle;
        b.classList.toggle('on', on);
        b.setAttribute('aria-pressed', String(on));
      }
      remAccount.textContent = A.libelleRemarques(e.remarques);
      content();
      updateButtons();
      updateStrip();
    };
    /**
     * Decide from the panel: the same action as on the card, without leaving the image; a
     * possible screen refusal is said here.
     */
    const decide = async (key) => {
      const bid = currentBlock();
      if (bid === null || sendValue || !A.peutEcrire) return;
      sendValue = true;
      say('');
      updateButtons();
      try { await A.decider(bid, key); } finally { sendValue = false; }
      say(A.note(bid));
      reread();
    };
    const send = async () => {
      const bid = currentBlock();
      const t = input.value.trim();
      if (bid === null || !t || sendValue || !A.peutEcrire) return;
      sendValue = true;
      say('');
      updateButtons();
      try {
        await A.remarquer(bid, t);
        remDrafts.delete(brKey(bid));
        input.value = '';
        remN.textContent = '0';
        inputHeight();
      } catch (e) { say((e.body && e.body.why) || e.message || tp('visio.remark_failed')); }
      sendValue = false;
      updateButtons();
      reread();
      voRem.scrollIntoView({ block: 'end' });
      // sending gives the keyboard back to the view (arrows navigate, C comes back to
      // write); on refusal, the input keeps focus to correct
      if (err.hidden && input.isConnected) input.blur();
    };
    input.addEventListener('input', () => {
      const bid = currentBlock();
      if (bid !== null) {
        if (input.value) remDrafts.set(brKey(bid), input.value);
        else remDrafts.delete(brKey(bid));
      }
      remN.textContent = String(input.value.length);
      inputHeight();
      updateButtons();
    });
    input.addEventListener('keydown', (ev) => {
      if (ev.key === 'Enter' && (!ev.shiftKey || ev.ctrlKey || ev.metaKey)) { ev.preventDefault(); send(); }
    });

    // fold / unfold: the image takes back the panel width
    const foldValue = h('button', { class: 'video-b visio-vo-replier', type: 'button',
      title: tp('visio.collapse_panel_tip') });
    foldValue.appendChild(ICONS.suiv());
    foldValue.appendChild(h('span', { class: 'video-b-t', text: tp('visio.collapse') }));
    paneButton.appendChild(ICONS.prec());
    paneButton.appendChild(h('span', { class: 'video-b-t', text: tp('visio.panel') }));
    const fold = (folded, keep = true) => {
      root.classList.toggle('pane-folded', folded);
      paneButton.hidden = !folded;
      foldValue.setAttribute('aria-expanded', String(!folded));
      paneButton.setAttribute('aria-expanded', String(!folded));
      if (keep) recordPane(folded);
      measure();
      if (!folded) inputHeight();
    };
    foldValue.addEventListener('click', (ev) => { ev.stopPropagation(); fold(true); });
    paneButton.addEventListener('click', (ev) => { ev.stopPropagation(); fold(false); });

    const controls = h('div', { class: 'video-vo-controls' },
      choiceRow,
      err,
      input,
      h('div', { class: 'video-rem' },
        h('span', { class: 'video-rem-help' }, h('kbd', { text: tp('visio.key_enter') })),
        remN, sendButton));
    workshop = {
      el: h('aside', { class: 'video-pane', 'aria-label': tp('visio.panel_aria') },
        h('div', { class: 'video-vo-head' }, h('span', { class: 'video-vo-title', text: tp('visio.this_block') }), foldValue),
        controls, body),
      saisie: input,
      plier: fold,
      hauteurSaisie: inputHeight,
      replie: () => root.classList.contains('pane-folded'),
      // new image shown: its begun remark comes back, the previous error is forgotten
      maj() {
        const bid = currentBlock();
        input.value = bid !== null ? (remDrafts.get(brKey(bid)) || '') : '';
        remN.textContent = String(input.value.length);
        inputHeight();
        say('');
        body.scrollTop = 0;
        reread();
      },
      decider: decide,
    };
  }
  // Thumbnail strip with verdict dots when viewing a multi-image document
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
    // the attachment opened from its thread line is saved from here.
    !workshop && typeof opts.telecharger === 'function'
      ? button('video-dl', 'telecharger', tp('de.download'), () => opts.telecharger(list[i]), tp('de.download')) : null,
    workshop ? null : answer);
  // the image, its bars and arrows in a column; the panel of a deck beside
  const column = h('div', { class: 'video-col' }, top, scene, stripEl, bottom);
  const root = h('div', { class: `video-view${workshop ? ' workshop' : ''}`, role: 'dialog', 'aria-modal': 'true',
    'aria-label': workshop ? tp('visio.deck_img_aria') : tp('visio.img_aria') },
  column, workshop && workshop.el);

  // -- rendering of the state
  const putDown = (animated) => {
    img.classList.toggle('animated', !!animated);
    img.style.transform = `translate(${state.x}px, ${state.y}px) scale(${state.z})`;
    // the edge keeps one screen pixel whatever the zoom (agora.css)
    img.style.setProperty('--video-z', String(state.z));
    tier.textContent = `${Math.round(state.z * 100)} %`;
    root.classList.toggle('zoomed', state.z > 1.01);
  };
  const measure = () => {
    view = { w: scene.clientWidth || 1, h: scene.clientHeight || 1 };
    // a margin around the fitted image (and room for the arrows)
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
    // caption as title: the file name moves to the top of the line below
    meta.textContent = [p.titre ? p.name : '', p.auteur ? doSessionName(p.auteur) : '', p.created_at ? when(p.created_at) : '']
      .filter(Boolean).join(' · ');
    root.setAttribute('aria-label', caption({ name: imageTitle(p) }, p.auteur ? doSessionName(p.auteur) : '',
      p.created_at ? when(p.created_at) : ''));
    // in a deck: "block 2 / 7 · next: …", the order of the deck blocks; elsewhere, "2 / 7"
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
    // the neighbor is loaded in advance: the swipe shows no wait
    for (const s of [1, -1]) {
      const j = neighbor(i, list.length, s);
      if (j !== null) load(tid, list[j].id).catch(() => {});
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
  let departure = null; // one finger: where it pressed, the state then
  let pinchValue = null;  // two fingers: the state and midpoint then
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
    // a press starting from a button (the arrows) opens no image gesture: captured, the
    // pointer would have sent the `click` to the stage and the arrow would never have
    // received it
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
      // fitted image (or reduced below fitted): it follows the finger, the overlay lightens
      // going down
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
    else if (what === 'suivant') go(1); // without a neighbor, the image comes back by itself
    else if (what === 'precedent') go(-1);
    else recenter();
  };
  scene.addEventListener('pointerup', lift);
  scene.addEventListener('pointercancel', lift);

  /**
   * Back to center: to fitted from zoom, to the current zoom from a reduced image.
   */
  const recenter = () => { state = { z: state.z > 1.01 ? 1 : state.z, x: 0, y: 0 }; };

  /** A press without sliding: double tap = zoom; outside the image = close. */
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
    // an input (the remark of a deck) keeps the keyboard; Escape closes the view with one
    // press there: the begun remark stays as a draft for the next opening of this image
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
      // C comes to write on the block; G/R/E (for default 3 choices) or 1-4 (for custom choices) decide.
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
    // the panel changes width (384 → 320 px), the remark height
    if (workshop) workshop.hauteurSaisie();
  };

  // the Back button (browser or mouse) closes the image and leaves the screen as is, at the
  // same place: a history entry at the same address, set at opening; its removal is handled
  // here before the router (capture listening, app.js sees nothing).
  let entry = false;
  const onBack = (ev) => {
    ev.stopImmediatePropagation();
    entry = false;
    close();
  };

  /**
   * `apres`: what follows closing, once the history entry is removed, so that a navigation
   * it made is not undone.
   */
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
  // on a phone the panel opens folded: the image takes the screen
  if (workshop && matchMedia('(max-width: 899px)').matches) workshop.plier(true, false);
  else if (workshop && foldedPane()) workshop.plier(true);
  view = { w: scene.clientWidth || 1, h: scene.clientHeight || 1 };
  show();
  const x = root.querySelector('.video-x');
  if (x) x.focus({ preventScroll: true });
}
