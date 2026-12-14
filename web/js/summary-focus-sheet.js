/*
 * Agora v2 — summary-focus-sheet.js:
 * Focus reading sheet (Hybrid A + C) for long agent messages with a summary, plus shared
 * monochrome Editorial SVG icons used by the inline summary accordion (`messages-card.js`).
 *
 * Opens a centered editorial reading dialog (`z-index: 95`, strictly below `viewer.js`
 * fullscreen Mermaid/image lightbox at `z-index: 100`), renders full Markdown + lazy
 * Mermaid/KaTeX blocks, supports "Quote in thread" on any selected passage inside the
 * sheet, and honours 2-stage Escape (closes fullscreen lightbox first, then Focus sheet).
 *
 * Native ES module, zero bundler, DOM-node construction only, zero emojis.
 */

import { h, sessionStyle } from './core.js';
import { tp } from './i18n-pure.js';
import { excerpt, passageOf } from './quote-pure.js';

const NS_SVG = 'http://www.w3.org/2000/svg';

function makeSvg(size, cls, paths) {
  const svg = document.createElementNS(NS_SVG, 'svg');
  for (const [k, v] of [['viewBox', '0 0 16 16'], ['width', String(size)], ['height', String(size)],
    ['fill', 'none'], ['stroke', 'currentColor'], ['stroke-width', '1.5'],
    ['stroke-linecap', 'round'], ['stroke-linejoin', 'round'], ['aria-hidden', 'true'],
    ['class', cls]]) {
    svg.setAttribute(k, v);
  }
  for (const d of paths) {
    const p = document.createElementNS(NS_SVG, 'path');
    p.setAttribute('d', d);
    svg.appendChild(p);
  }
  return svg;
}

/** Monochrome chevron-down SVG for expanding a collapsed summary card. */
export const chevronDownIcon = () => makeSvg(13, 'ic-acc-chev', ['M4 6l4 4 4-4']);

/** Monochrome chevron-up SVG for collapsing an expanded accordion back to summary. */
export const chevronUpIcon = () => makeSvg(13, 'ic-acc-chev', ['M4 10l4-4 4 4']);

/** Monochrome diagonal expand (`⤢`) SVG for opening the Focus reading sheet. */
export const focusExpandIcon = () => makeSvg(13, 'ic-focus', [
  'M9.5 2.5h4v4',
  'M13.5 2.5L8.8 7.2',
  'M6.5 13.5h-4v-4',
  'M2.5 13.5l4.7-4.7',
]);

const replyArrowIcon = () => makeSvg(14, 'ic-sfs-reply', [
  'M6.5 3.5L2.5 7.5l4 4',
  'M2.5 7.5h7a4 4 0 0 1 4 4v1',
]);

const quoteMarksIcon = () => makeSvg(14, 'ic-sfs-quote', [
  'M3.5 8.5h3v3h-3z',
  'M3.5 8.5c0-2.2 1.1-3.6 3-4.2',
  'M9.5 8.5h3v3h-3z',
  'M9.5 8.5c0-2.2 1.1-3.6 3-4.2',
]);

const closeCrossIcon = () => makeSvg(15, 'ic-sfs-close', ['M4 4l8 8', 'M12 4l-8 8']);

let activeSheet = null;

/** Reports whether the Focus reading sheet is currently open. */
export function isFocusSheetOpen() {
  return !!activeSheet;
}

/** Closes the currently open Focus reading sheet, if any. */
export function closeFocusSheet(opts = {}) {
  if (activeSheet) activeSheet.close(opts);
}

/**
 * Extracts a cleaned non-empty passage from the browser's current Selection when that
 * selection lies inside `container`; returns `''` otherwise.
 */
function selectionInside(container) {
  if (!container || typeof window === 'undefined' || typeof window.getSelection !== 'function') return '';
  const sel = window.getSelection();
  if (!sel || sel.isCollapsed || !sel.rangeCount) return '';
  const range = sel.getRangeAt(0);
  if (!container.contains(range.commonAncestorContainer)) return '';
  return passageOf(sel.toString());
}

/**
 * Opens the editorial Focus reading sheet for a long message with a summary.
 * Only one Focus sheet can be open at a time (reopening replaces any previous sheet).
 */
export function openFocusSheet({
  message,
  bodyText,
  renderText,
  renderLazyBlocks,
  authorLabel,
  roleLabel,
  timeLabel,
  canReply = false,
  onReply = null,
  onQuote = null,
  returnFocusEl = null,
}) {
  if (activeSheet) activeSheet.close({ restoreFocus: false });

  const prevFocus = returnFocusEl || (typeof document !== 'undefined' ? document.activeElement : null);
  const a = message && message.author;
  const col = a && a.session_code ? sessionStyle(a.session_code, a.repo) : null;
  const summaryText = message && typeof message.summary === 'string' ? message.summary.trim() : '';

  const closeBtn = h('button', {
    class: 'sfs-icon-btn sfs-close',
    type: 'button',
    'aria-label': tp('msg.focus_close_aria'),
    title: tp('msg.focus_close_tip'),
  }, closeCrossIcon());

  const replyBtn = canReply && typeof onReply === 'function'
    ? h('button', {
      class: 'sfs-btn sfs-reply',
      type: 'button',
      title: tp('msg.focus_reply_tip'),
    }, replyArrowIcon(), h('span', { text: tp('msg.focus_reply') }))
    : null;

  const head = h('header', { class: 'sfs-head' },
    h('div', { class: 'sfs-who' },
      col ? h('span', { class: 'sess-dot', style: col, 'aria-hidden': 'true' }) : null,
      h('div', { class: 'sfs-ident' },
        h('div', { class: 'sfs-title-row' },
          h('h2', { id: 'sfs-title', class: 'sfs-author', style: col || null, text: authorLabel || '—' }),
          roleLabel ? h('span', { class: 'sfs-role', text: roleLabel }) : null),
        timeLabel ? h('span', { class: 'sfs-time', text: timeLabel }) : null)),
    h('div', { class: 'sfs-head-actions' }, replyBtn, closeBtn));

  const bodyEl = h('div', { class: 'sfs-body msg-body' }, renderText(bodyText));
  const scrollEl = h('div', { class: 'sfs-scroll' },
    summaryText ? h('div', { class: 'sfs-summary' },
      h('span', { class: 'sfs-summary-lbl', text: tp('msg.summary_label') }),
      h('p', { class: 'sfs-summary-txt', text: summaryText })) : null,
    bodyEl);

  const canQuote = canReply && typeof onQuote === 'function';
  let selectedPassage = '';
  let footEl = null;
  let quotePreview = null;
  let quoteHint = null;
  let quoteBtn = null;

  if (canQuote) {
    quoteHint = h('span', { class: 'sfs-quote-hint' },
      quoteMarksIcon(),
      h('span', { text: tp('msg.focus_quote_hint') }));
    quotePreview = h('span', { class: 'sfs-quote-preview', hidden: true });
    quoteBtn = h('button', {
      class: 'btn small primary sfs-quote-btn',
      type: 'button',
      hidden: true,
      title: tp('msg.focus_quote_tip'),
    }, quoteMarksIcon(), h('span', { text: tp('msg.focus_quote_btn') }));
    // Keep browser selection intact until click runs (mouse & touch).
    quoteBtn.addEventListener('mousedown', (ev) => ev.preventDefault());
    footEl = h('footer', { class: 'sfs-foot' }, quoteHint, quotePreview, quoteBtn);
  }

  const sheet = h('section', {
    class: 'sfs-sheet',
    role: 'dialog',
    'aria-modal': 'true',
    'aria-labelledby': 'sfs-title',
    style: col || null,
    dataset: message && message.id != null ? { mid: String(message.id) } : null,
  }, head, scrollEl, footEl);

  const veil = h('div', { class: 'sfs-veil' }, sheet);

  function syncSelection() {
    if (!canQuote || !footEl) return;
    const text = selectionInside(bodyEl);
    selectedPassage = text;
    const has = !!text;
    footEl.classList.toggle('has-selection', has);
    quoteHint.hidden = has;
    quotePreview.hidden = !has;
    quoteBtn.hidden = !has;
    if (has) {
      quotePreview.textContent = `« ${excerpt(text, 92)} »`;
      quotePreview.title = text;
    }
  }

  function isLightboxAbove() {
    return document.documentElement.classList.contains('video-open')
      || document.querySelectorAll('.video-view').length > 0;
  }

  function onKeyDown(ev) {
    if (ev.key === 'Escape') {
      // If viewer.js (Mermaid/image fullscreen lightbox) is open above the Focus sheet,
      // let viewer.js handle the first Escape without closing the Focus sheet.
      if (isLightboxAbove()) return;
      ev.preventDefault();
      ev.stopPropagation();
      close({ restoreFocus: true });
      return;
    }
    if (ev.key === 'Tab') {
      if (isLightboxAbove()) return;
      const targets = [...sheet.querySelectorAll('button:not([hidden]):not(:disabled), a[href], [tabindex="0"]')]
        .filter((el) => el.offsetParent !== null);
      if (!targets.length) return;
      const first = targets[0];
      const last = targets[targets.length - 1];
      if (ev.shiftKey && document.activeElement === first) {
        ev.preventDefault();
        last.focus();
      } else if (!ev.shiftKey && document.activeElement === last) {
        ev.preventDefault();
        first.focus();
      } else if (!sheet.contains(document.activeElement)) {
        ev.preventDefault();
        first.focus();
      }
    }
  }

  function onVeilClick(ev) {
    if (ev.target === veil) close({ restoreFocus: true });
  }

  function close({ restoreFocus = true } = {}) {
    if (!activeSheet || activeSheet.veil !== veil) return;
    activeSheet = null;
    document.removeEventListener('keydown', onKeyDown, true);
    if (canQuote) {
      document.removeEventListener('selectionchange', syncSelection);
      bodyEl.removeEventListener('mouseup', syncSelection);
      bodyEl.removeEventListener('keyup', syncSelection);
    }
    document.documentElement.classList.remove('sfs-open');
    veil.remove();
    if (restoreFocus && prevFocus && prevFocus.isConnected && typeof prevFocus.focus === 'function') {
      prevFocus.focus({ preventScroll: true });
    }
  }

  closeBtn.addEventListener('click', () => close({ restoreFocus: true }));
  veil.addEventListener('click', onVeilClick);
  if (replyBtn) {
    replyBtn.addEventListener('click', () => {
      close({ restoreFocus: false });
      onReply();
    });
  }
  if (quoteBtn) {
    quoteBtn.addEventListener('click', () => {
      const passage = selectedPassage || selectionInside(bodyEl);
      if (!passage) return;
      if (typeof window !== 'undefined' && typeof window.getSelection === 'function') {
        window.getSelection().removeAllRanges();
      }
      close({ restoreFocus: false });
      onQuote(passage);
    });
  }

  document.addEventListener('keydown', onKeyDown, true);
  if (canQuote) {
    document.addEventListener('selectionchange', syncSelection);
    bodyEl.addEventListener('mouseup', syncSelection);
    bodyEl.addEventListener('keyup', syncSelection);
  }

  activeSheet = { veil, sheet, close };
  document.documentElement.classList.add('sfs-open');
  document.body.appendChild(veil);
  if (typeof renderLazyBlocks === 'function') renderLazyBlocks(bodyEl);
  closeBtn.focus({ preventScroll: true });
  return activeSheet;
}
