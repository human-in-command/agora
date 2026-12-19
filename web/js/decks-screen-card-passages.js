/*
 * Odea v2 — decks-screen-card-passages.js: text selection, floating "Comment"
 * action, passage quote helpers, and anchored passage highlights inside deck cards,
 * extracted from decks-screen.js.
 */

import { h } from './core.js';
import {
  isSection, remarksLabel, anchorOf, passageMarks, nodeSlice, selectionOffsets,
} from './decks-pure.js';
import { abbreviate } from './decks-screen-shared.js';

export function createCardPassages({
  state, center, stack, cardFlow, selBar, canWrite, block, readOnlyReasonFor,
  reading, textModel, openSheet, choose, draw, openBlockModal, showBar,
}) {
  /** The rendered text of a block card, where a passage can be selected. */
  const cardBody = (art) => art.querySelector(':scope > .trv-text > .msg-body');

  /** The selection, if it fits within the text of one block card that can receive a remark. */
  function cardSelection(zone) {
    const s = getSelection();
    if (!s || s.isCollapsed || !s.rangeCount || !canWrite()) return null;
    const r = s.getRangeAt(0);
    const c = r.commonAncestorContainer;
    const el = /** @type {Element|null} */ (c.nodeType === 1 ? c : c.parentElement);
    const body = el && el.closest('.msg-body');
    const art = /** @type {HTMLElement|null} */ (body && body.closest('.trv-part[data-bloc], .trv-card[data-bloc]'));
    if (!art || !zone.contains(art) || cardBody(art) !== body) return null;
    const b = block(Number(art.dataset.bloc));
    if (!b || b.archived || b.type === 'attachment' || isSection(b) || readOnlyReasonFor(b)) return null;
    const m = textModel(body);
    const off = selectionOffsets(m.noeuds.map((n, i) => ({
      debut: m.debuts[i], longueur: n.data.length, touche: r.intersectsNode(n),
      depart: n === r.startContainer ? r.startOffset : null, fin: n === r.endContainer ? r.endOffset : null,
    })));
    if (!off) return null;
    const anchor = anchorOf(m.texte, off.debut, off.fin);
    return anchor ? { bloc: b.id, ancre: anchor, range: r.cloneRange() } : null;
  }

  let cardSel = null;
  let cardSelTimer = null;
  function hideCardFlow() { cardFlow.hidden = true; cardSel = null; }

  /** Desktop: "Comment" above the first line of the selection. */
  function updateCardSelection() {
    if (state.demonte || reading() || state.mode !== 'bureau') return;
    const sel = cardSelection(center);
    const ls = sel ? [...sel.range.getClientRects()].filter((x) => x.width > 1) : [];
    if (!ls.length) { hideCardFlow(); return; }
    cardSel = sel;
    cardFlow.hidden = false;
    const l = ls[0];
    cardFlow.style.left = `${Math.round(Math.max(8, l.left + l.width / 2 - cardFlow.offsetWidth / 2))}px`;
    cardFlow.style.top = `${Math.round(Math.max(8, l.top - cardFlow.offsetHeight - 10))}px`;
  }

  center.addEventListener('mouseup', () => setTimeout(updateCardSelection, 0));
  center.addEventListener('keyup', (ev) => { if (ev.shiftKey) updateCardSelection(); });
  // the button is fixed to the screen: any scroll (the column or the page) puts it away
  const onCardScroll = () => { if (!cardFlow.hidden) hideCardFlow(); };
  document.addEventListener('scroll', onCardScroll, { capture: true, passive: true });
  cardFlow.addEventListener('mousedown', (ev) => ev.preventDefault());
  cardFlow.addEventListener('click', () => { if (cardSel) commentPassage(cardSel); });
  const onCardPress = (ev) => { if (!cardFlow.hidden && !(ev.target.closest && ev.target.closest('.trv-flow'))) hideCardFlow(); };
  document.addEventListener('mousedown', onCardPress);
  // phones: the selection shows the "Comment" bar
  const onCardSelection = () => {
    if (state.demonte || reading() || state.mode !== 'mobile' || state.feuille) return;
    clearTimeout(cardSelTimer);
    const sel = cardSelection(stack);
    if (sel) { showBar(sel); return; }
    if (!selBar.hidden) cardSelTimer = setTimeout(() => showBar(null), 400);
  };
  document.addEventListener('selectionchange', onCardSelection);

  /** Opens the input of the block on the selected passage, which it quotes. */
  function commentPassage(sel) {
    if (!sel || !canWrite()) return;
    hideCardFlow();
    const s = getSelection();
    if (s) s.removeAllRanges();
    state.passageCarte = { bloc: sel.bloc, ancre: sel.ancre };
    if (state.mode === 'mobile') {
      state.cible = sel.bloc;
      state.sigCompo = '';
      openSheet(true);
      return;
    }
    state.saisieCarte.add(sel.bloc);
    choose(sel.bloc, false);
    draw(true);
    const ta = center.querySelector(`.trv-inline-ta[data-bloc="${sel.bloc}"]`);
    if (ta) ta.focus({ preventScroll: true });
  }

  function commentCurrentCardSelection() {
    if (!cardSel || cardFlow.hidden) return false;
    commentPassage(cardSel);
    return true;
  }

  /** A highlighted passage opens the discussion of its block. */
  function openPassageDiscussion(id) {
    if (state.mode === 'bureau') { openBlockModal(id); return; }
    state.passageCarte = null;
    state.cible = id;
    state.sigCompo = '';
    openSheet(true);
  }

  /** The quote of a passage, above an input or a remark. */
  const passageQuote = (anchor, n, cls = 'trv-pc-quoted') => (anchor && anchor.quote
    ? h('div', { class: cls, text: `« ${abbreviate(anchor.quote, n)} »` }) : null);

  /** The passage awaiting its remark on block `id`, if any. */
  const pendingPassage = (id) => (state.passageCarte && state.passageCarte.bloc === id ? state.passageCarte : null);

  /**
   * Highlights, in each block card of `zone`, the passages its open remarks are anchored on
   * (decks-pure `passageMarks`); a rendering reuses the bodies, so the old marks go first.
   */
  function paintCardPassages(zone) {
    for (const art of zone.querySelectorAll('.trv-card[data-bloc], .trv-part[data-bloc]')) {
      const body = cardBody(art);
      if (!body) continue;
      const old = body.querySelectorAll('mark.trv-pas');
      if (old.length) {
        for (const mk of old) mk.replaceWith(...mk.childNodes);
        body.normalize();
      }
      const b = block(Number(art.dataset.bloc));
      if (!b || b.type === 'attachment' || isSection(b)) continue;
      const rs = (b.remarks || []).filter((r) => r && r.anchor && r.anchor.quote);
      if (!rs.length) continue;
      const m = textModel(body);
      const marks = passageMarks(m.texte, rs);
      // from the last passage to the first, and in each from its last node: a cut node keeps
      // its beginning, earlier offsets stay right
      for (let k = marks.length - 1; k >= 0; k--) {
        const p = marks[k];
        for (let i = m.noeuds.length - 1; i >= 0; i--) {
          const n = m.noeuds[i];
          const cut = nodeSlice(m.debuts[i], n.data.length, p.debut, p.fin);
          if (!cut || !/\S/.test(n.data.slice(cut.de, cut.a))) continue;
          if (cut.a < n.data.length) n.splitText(cut.a);
          const mid = cut.de > 0 ? n.splitText(cut.de) : n;
          const mk = h('mark', { class: 'trv-pas', title: remarksLabel(p.ids.length) });
          mid.parentNode.insertBefore(mk, mid);
          mk.appendChild(mid);
        }
      }
    }
  }

  function stopCardPassages() {
    clearTimeout(cardSelTimer);
    document.removeEventListener('mousedown', onCardPress);
    document.removeEventListener('scroll', onCardScroll, { capture: true });
    document.removeEventListener('selectionchange', onCardSelection);
  }

  return {
    commentPassage,
    commentCurrentCardSelection,
    openPassageDiscussion,
    passageQuote,
    pendingPassage,
    paintCardPassages,
    stopCardPassages,
  };
}
