/*
 * Odea v2 — the user's interface, decks-screen-page.js:
 * a document read as a page in the deck screen: the reading blocks and their markers, the titles with their highlighting, following the scroll, and the text selection with its comment flow.
 *
 * Native ES module, no build tool; entry point and loading rules: decks-screen.js.
 */

import { clear, h, sessionStyle, when } from './core.js';
import { authorName, renderInline, renderMermaid } from './messages.js';
import { initials } from './one-to-one-thread-pure.js';
import { readBlock, isSection, readingGroups, remarksLabel, readingLine, readingMeta, headerTitle } from './decks-pure.js';
import { tp } from './i18n-pure.js';
import { maxDocumentVersion } from './decks-pure.js';
import { anchorOf, readOffset, remarkThreads, readingMarkers, remarksByTitle } from './decks-pure.js';
import { ic } from './decks-screen-shared.js';

/** a document read as a page in the deck screen: the reading blocks and their markers, the titles with their highlighting, following the scroll, and the text selection with its comment flow. */
export function createDeckPage({
  state, mToggle, brs, choose, openSheet, focusInput, visible, previousVerdictAndDiff, blockBody, versionsButton, blockActions, note, words, center, textCol, wasRead, paintPassages, drawMargin, place, setReading, stack, reading, local, left, mSom, hostName, textModel, docId, canWrite, block, flow,
}) {
  // -- a document to read, a page
  /** The page header: the document's author, said once. */
  function inHeadReading() {
    const d = state.doc;
    const p = d.owner;
    const n = state.blocs.filter((b) => !b.archived && !isSection(b)).length;
    const nr = (state.remarques || []).length;
    const vmax = maxDocumentVersion(state.blocs);
    return h('div', { class: 'trv-read-head', style: p && p.session_code ? sessionStyle(p.session_code, p.repo) : null },
      p ? h('span', { class: 'trv-av', 'aria-hidden': 'true', text: initials(authorName(p)) }) : null,
      h('span', { text: readingMeta(p ? authorName(p) : '', d.created_at ? when(d.created_at) : '', n) }),
      vmax > 1 ? h('span', { class: 'doc-sign ver', text: `v${vmax}`, title: tp('te.rev_tip', { v: vmax }) }) : null,
      nr ? h('span', { class: 'trv-read-n', text: remarksLabel(nr) }) : null,
      state.mode === 'mobile' ? mToggle : null);
  }

  /**
   * A block of the page: neither border nor background. Its remark is in the margin (visible
   * even without remark: no hover with a finger); its sheet (number, author, time, version)
   * shows on hover, focus, or when chosen.
   */
  function readingBlock(b) {
    const n = (b.remarks || []).length;
    const br = brs.a(b.id);
    const rq = h('button', { class: `trv-rq${n || br ? '' : ' vide'}`, type: 'button', title: tp('te.write_block_tip'), dataset: { f: `r${b.id}` },
      'aria-label': tp('te.write_block_aria', { id: b.id, rem: remarksLabel(n) }) + (br ? tp('te.a_draft_suffix') : '') },
    ic('bulle'), n ? String(n) : null, br ? h('i', { class: 'trv-rq-br', 'aria-hidden': 'true' }) : null);
    rq.addEventListener('click', () => {
      state.cible = b.id;
      state.sigCompo = '';
      state.feuilleVue = 'tout';
      choose(b.id, false);
      if (state.mode === 'mobile') openSheet(true); else focusInput();
    });
    const chosen = state.garde !== null && b.id === state.courant;
    const section = isSection(b);
    // a single-block document is commented by passage or as a whole (the margin foot)
    const alone = visible().cartes.length < 2;
    const el = h('section', { class: `trv-bl${section ? ' trv-bl-section' : ''}${chosen ? ' foc' : ''}${b.archived ? ' archive' : ''}`,
      dataset: { bloc: b.id, f: `c${b.id}` }, tabindex: '-1',
      'aria-label': (section ? tp('te.sec_aria', { titre: headerTitle(b) }) : tp('te.block_n', { id: b.id })) + (b.archived ? tp('te.archived_comma') : '') },
    alone ? null : h('div', { class: 'trv-margin' }, rq),
    previousVerdictAndDiff(b),
    blockBody(b),
    b.type === 'attachment' && b.caption ? h('div', { class: 'trv-leg' }, renderInline(b.caption)) : null,
    h('div', { class: 'trv-bl-meta' }, h('span', {}, `#${b.id} · ${authorName(b.author)} · ${when(b.modified_at || b.created_at)} · `, versionsButton(b),
      b.archived ? ` · ${tp('core.palier_archive')}` : ''), blockActions(b)),
    note(b));
    el.addEventListener('click', (ev) => {
      if (ev.target.closest('button, a, input, textarea, summary, th, .attachment-frame')) return;
      // a text selection stays: rendering would lose it
      const s = getSelection();
      if (s && !s.isCollapsed) return;
      choose(b.id, false);
    });
    el.addEventListener('focusin', () => {
      if (state.mode !== 'bureau' || b.id === state.courant) return;
      let keyboard = false;
      try { keyboard = el.matches(':focus-visible') || !!el.querySelector(':focus-visible'); } catch (e) { keyboard = false; }
      if (keyboard) choose(b.id, false);
    });
    return el;
  }

  // a rendering (reread every 8 s: agent reply, V2, added block) puts what was being read
  // back in sight, not the same number: content changing height above no longer pushes it.
  // Markers: blocks, highlighted passages, text elements (decks-pure).
  const MARKERS_SEL = '.trv-bl[data-bloc], .trv-card[data-bloc], .trv-part[data-bloc], mark.trv-pas[data-p], '
    + '.doc-body p, .doc-body li, .doc-body h1, .doc-body h2, .doc-body h3, .doc-body h4, .doc-body pre, .doc-body blockquote, .doc-body table, .doc-body img';
  function markerKey(el) {
    if (el.tagName === 'MARK') return `m${el.dataset.p}`;
    if (!el.closest('.doc-body')) return `b${el.dataset.bloc}`;
    const b = el.closest('[data-bloc]');
    return `t${b ? b.dataset.bloc : ''}|${el.tagName}|${el.tagName === 'IMG' ? el.getAttribute('src') : el.textContent.slice(0, 200)}`;
  }
  function measureMarkers(zone) {
    const base = zone.getBoundingClientRect().top;
    return [...zone.querySelectorAll(MARKERS_SEL)].filter((el) => el.getClientRects().length)
      .map((el) => ({ cle: markerKey(el), haut: el.getBoundingClientRect().top - base }));
  }
  /**
   * Before a rendering of `zone`: what is being read there (the commented passage first);
   * returns the function that, after rendering, puts it back.
   */
  function keepReading(zone) {
    const scroll = zone.scrollTop;
    const a = document.activeElement;
    const input = a && a.tagName === 'TEXTAREA' ? /** @type {HTMLElement|null} */ (a.closest('.trv-pc[data-p]')) : null;
    const markers = zone.clientHeight ? readingMarkers(measureMarkers(zone), zone.clientHeight, input ? `m${input.dataset.p}` : null) : [];
    return () => {
      zone.scrollTop = scroll;
      const d = markers.length ? readOffset(markers, measureMarkers(zone)) : null;
      if (d) zone.scrollTop = scroll + d;
    };
  }

  /**
   * The page in `zone` (the column on desktop, the pile on phones): the scroll stays where
   * it was, the rendered bodies are the same.
   */
  function drawPage(zone) {
    const putBack = keepReading(zone);
    const cards = visible().cartes;
    // neighboring images as a mosaic, PDFs or archives in pairs
    const page = h('div', { class: 'trv-page' }, inHeadReading(),
      cards.length ? readingGroups(cards).flatMap((g) => (g.genre === 'image'
        ? [h('div', { class: `trv-mos n${g.blocs.length}` }, g.blocs.map((b) => readingBlock(b)))]
        : g.blocs.map((b) => readingBlock(b))))
        : h('p', { class: 'faint trv-empty', text: tp('te.no_blocks_yet', { ce: words().Ce }) }));
    // no more add line under the page: the deck ⋯ menu
    if (zone === center) {
      clear(textCol).append(page);
      if (wasRead.parentNode !== center) clear(center).append(wasRead);
    } else clear(zone).append(page);
    hideFlow();
    state.fils = remarkThreads(state.remarques);
    paintPassages(zone);
    drawTitles(zone);
    if (zone === center) { drawMargin(); place(); }
    putBack();
    renderMermaid();
    setReading();
    // the marker only moves on scroll or choice: a rendering does not move it
    if (state.lu === null || !cards.some((b) => b.id === state.lu)) requestAnimationFrame(() => { state.lu = null; followReading(); });
  }

  // The block being read lights up in the contents, without redrawing. After a contents
  // choice, smooth scrolling goes through other blocks: the targeted block stays lit until
  // it stops.
  const readingZone = () => (state.mode === 'mobile' ? stack : center);
  function followReading() {
    if (state.demonte || !reading() || Date.now() < local.upToTargeted) return;
    const zone = readingZone();
    const top = zone.getBoundingClientRect().top;
    const boxes = [...zone.querySelectorAll('.trv-bl')].map((el) => ({ id: Number(el.dataset.bloc), haut: el.getBoundingClientRect().top - top }));
    const atEnd = zone.scrollTop > 0 && zone.scrollTop + zone.clientHeight >= zone.scrollHeight - 2;
    const line = readingLine(zone.clientHeight, zone.scrollTop, zone.scrollHeight - zone.clientHeight);
    light(readBlock(boxes, line, atEnd));
    if (state.titres.length >= 2) lightTitle(readBlock(state.titres.map((x, k) => ({ id: k, haut: x.getBoundingClientRect().top - top })), line, atEnd));
  }
  function light(id) {
    if (id === null) return;
    state.lu = id;
    for (const el of [...left.querySelectorAll('.trv-som-b[data-bloc]'), ...mSom.querySelectorAll('.trv-msum-b[data-bloc]')]) {
      const on = el.dataset.bloc === String(id);
      if (on === el.classList.contains('on')) continue;
      el.classList.toggle('on', on);
      if (on) el.setAttribute('aria-current', 'location'); else el.removeAttribute('aria-current');
    }
    // the lit chip stays in the strip, without scrolling the page
    const p = mSom.querySelector('.trv-msum-b[data-bloc].on');
    if (p && !mSom.hidden) {
      const g = p.offsetLeft - 12;
      const d = p.offsetLeft + p.offsetWidth + 12 - mSom.clientWidth;
      if (mSom.scrollLeft > g) mSom.scrollLeft = g;
      else if (mSom.scrollLeft < d) mSom.scrollLeft = d;
    }
  }
  function onScroll() {
    if (!local.tracking) local.tracking = requestAnimationFrame(() => { local.tracking = 0; followReading(); });
  }

  /**
   * The contents of a single-block document: the titles of its text, each with the number of
   * remarks of its section.
   */
  function drawTitles(zone) {
    const cards = visible().cartes;
    const body = cards.length === 1 ? zone.querySelector('.trv-bl .doc-body') : null;
    const all = body ? [...body.querySelectorAll('h1, h2, h3, h4')] : [];
    const tier = (x) => Number(x.tagName[1]);
    const min = Math.min(...all.map(tier));
    const tel = state.mode === 'mobile';
    let hs = all.filter((x) => tier(x) <= min + 1);
    // on phones, a strip of chips: the first-level titles, if there are at least two
    if (tel && hs.filter((x) => tier(x) === min).length >= 2) hs = hs.filter((x) => tier(x) === min);
    state.titres = hs.length >= 2 ? hs : [];
    if (cards.length >= 2) return;
    const alone = hs.length < 2;
    if (tel) mSom.hidden = alone;
    else {
      // the action is in the top bar; without titles, the page alone
      hostName.classList.toggle('read-alone', alone);
      left.hidden = alone;
    }
    const target = tel ? mSom : left;
    if (alone) {
      clear(target);
      return;
    }
    const m = textModel(body);
    const posT = hs.map((x) => { const i = m.noeuds.findIndex((n) => x.contains(n)); return i < 0 ? 0 : m.debuts[i]; });
    const n = remarksByTitle(posT, state.fils.filter((f) => f.bloc === cards[0].id && f.genre === 'passage' && f.pos != null)
      .map((f) => ({ pos: f.pos, n: f.remarques.length })));
    const name = (x) => x.textContent.replace(/\s+/g, ' ').trim();
    if (tel) {
      const scroll = mSom.scrollLeft;
      clear(mSom).append(...hs.map((x, k) => {
        const b = h('button', { class: `trv-msum-b${k === state.titreLu ? ' on' : ''}`, type: 'button', title: name(x), dataset: { t: k } },
          h('span', { class: 'n', text: name(x) }), n[k] ? h('span', { class: 't', 'aria-label': remarksLabel(n[k]), text: `· ${n[k]}` }) : null);
        b.addEventListener('click', () => goTitle(k));
        return b;
      }));
      mSom.scrollLeft = scroll;
      return;
    }
    const som = h('nav', { class: 'trv-som', 'aria-labelledby': `trv-som-t${docId}` },
      h('div', { class: 'trv-som-k', id: `trv-som-t${docId}`, text: tp('te.in_ce', { ce: words().ce }) }),
      hs.map((x, k) => {
        const b = h('button', { class: `trv-som-b trv-som-title${tier(x) > min ? ' under' : ''}${k === state.titreLu ? ' on' : ''}`, type: 'button',
          title: name(x), dataset: { t: k } },
        h('span', { class: 'n', text: name(x) }),
        n[k] ? h('span', { class: 't', 'aria-label': remarksLabel(n[k]) }, ic('bulle'), String(n[k])) : null);
        b.addEventListener('click', () => goTitle(k));
        return b;
      }));
    const footer = canWrite() ? h('div', { class: 'trv-som-footer' }, tp('te.select_to_comment'), h('kbd', { text: 'C' })) : null;
    const scroll = left.scrollTop;
    clear(left).append(...[som, footer].filter(Boolean));
    left.scrollTop = scroll;
  }
  function lightTitle(k) {
    if (k === null || k === undefined) return;
    state.titreLu = k;
    for (const el of [...left.querySelectorAll('.trv-som-title'), ...mSom.querySelectorAll('.trv-msum-b[data-t]')]) {
      const on = el.dataset.t === String(k);
      if (on === el.classList.contains('on')) continue;
      el.classList.toggle('on', on);
      if (on) el.setAttribute('aria-current', 'location'); else el.removeAttribute('aria-current');
    }
    const p = mSom.querySelector('.trv-msum-b[data-t].on');
    if (p && !mSom.hidden) {
      const g = p.offsetLeft - 12;
      const d = p.offsetLeft + p.offsetWidth + 12 - mSom.clientWidth;
      if (mSom.scrollLeft > g) mSom.scrollLeft = g;
      else if (mSom.scrollLeft < d) mSom.scrollLeft = d;
    }
  }
  function goTitle(k) {
    const x = state.titres[k];
    if (!x) return;
    local.upToTargeted = Date.now() + 1200;
    lightTitle(k);
    x.scrollIntoView({ block: 'start', behavior: 'smooth' });
  }

  /**
   * The person's selection, if it fits within the text of a single block that can receive a
   * remark: {bloc, ancre, debut, fin, range}.
   */
  function textSelection() {
    const s = getSelection();
    if (!s || s.isCollapsed || !s.rangeCount || !canWrite()) return null;
    const r = s.getRangeAt(0);
    const c = r.commonAncestorContainer;
    const el = /** @type {Element|null} */ (c.nodeType === 1 ? c : c.parentElement);
    const body = el && el.closest('.doc-body');
    const bl = /** @type {HTMLElement|null} */ (body && body.closest('.trv-bl[data-bloc]'));
    if (!bl || !readingZone().contains(bl)) return null;
    const directBody = body.parentElement && body.parentElement.parentElement === bl;
    const sectionDescBody = body.parentElement && body.parentElement.classList.contains('trv-sect-tx')
      && body.parentElement.parentElement && body.parentElement.parentElement.parentElement === bl;
    if (!directBody && !sectionDescBody) return null;
    const b = block(Number(bl.dataset.bloc));
    if (!b || b.archived || b.type === 'attachment') return null;
    const m = textModel(body);
    let start = /** @type {number|null} */ (null);
    let end = /** @type {number|null} */ (null);
    m.noeuds.forEach((n, i) => {
      if (!r.intersectsNode(n)) return;
      if (start === null) start = m.debuts[i] + (n === r.startContainer ? r.startOffset : 0);
      end = m.debuts[i] + (n === r.endContainer ? r.endOffset : n.data.length);
    });
    if (start === null || end === null || !(end > start)) return null;
    const anchor = anchorOf(m.texte, start, end);
    return anchor ? { bloc: b.id, ancre: anchor, debut: start, fin: end, range: r.cloneRange() } : null;
  }
  function hideFlow() { flow.hidden = true; if (state.mode === 'bureau') state.selection = null; }
  /** "Comment" above the first line of the selection. */
  function showFlow(sel) {
    const ls = [...sel.range.getClientRects()].filter((x) => x.width > 1);
    if (!ls.length) { hideFlow(); return; }
    state.selection = sel;
    flow.hidden = false;
    const base = wasRead.getBoundingClientRect();
    const l = ls[0];
    flow.style.left = `${Math.round(Math.max(8, l.left - base.left + l.width / 2 - flow.offsetWidth / 2))}px`;
    flow.style.top = `${Math.round(l.top - base.top - flow.offsetHeight - 10)}px`;
  }
  function updateSelection() {
    if (state.demonte || !reading() || state.mode !== 'bureau') return;
    const sel = textSelection();
    if (sel) showFlow(sel); else hideFlow();
  }

  /**
   * Opens the input on the selected passage: it is highlighted while waiting; on desktop,
   * the input stands in the margin, facing.
   */
  function openInput(sel) {
    if (!sel || !canWrite()) return;
    hideFlow();
    const s = getSelection();
    if (s) s.removeAllRanges();
    state.neuve = { bloc: sel.bloc, ancre: sel.ancre, debut: sel.debut, fin: sel.fin, texte: '', el: null };
    state.passage = null;
    state.reponse = null;
    repaint();
    const ta = state.mode === 'bureau' && state.neuve.el && state.neuve.el.querySelector('textarea');
    if (ta) ta.focus({ preventScroll: true });
  }
  function closeInput() {
    if (!state.neuve) return;
    state.neuve = null;
    repaint();
  }
  function repaint() {
    paintPassages(readingZone());
    if (state.mode === 'bureau') { drawMargin(); place(); }
  }

  return { keepReading, drawPage, readingZone, light, onScroll, textSelection, hideFlow, updateSelection, openInput, closeInput };
}
