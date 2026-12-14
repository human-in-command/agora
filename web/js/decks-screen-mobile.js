/*
 * Agora v2 — decks-screen-mobile.js: mobile single-card deck rendering, end-of-pile
 * screen, discussion bottom sheet, and block chip/navigation helpers extracted from
 * decks-screen.js.
 */

import { clear, h } from './core.js';
import { renderText } from './messages.js';
import { tn, tp } from './i18n-pure.js';
import {
  summary, blockChoices, statusClass, headerBody, isHeader, isSection, isTouch, swiped,
  stackBottom, summaryLabel, positionLabel, chipLabel, remarksLabel, statusLabel,
  onBlockLabel, choiceShortcut, blockCommentButtonState, verdictButtonTitle,
} from './decks-pure.js';
import { STATUS_ICON, MOBILE_BUTTONS, byDefault, ic, shortName } from './decks-screen-shared.js';

export function createDeckMobile({
  state, center, stack, sheet, selBar, mProg, mSom, mSec, filterM, actionsM, mToggle,
  brs, block, panelOf, choice, words, canWrite, reading, grid, drawPage, openView,
  drawMobileGrid, banner, draftBanner, readOnlyReasonFor, chooseHeader, blockActions,
  sectionAttachment, card, decide, doLater, readingNote, decidable, turnCard,
  aShow, ids, visible, choose, draw, closeInput, drawRemarks, focusInput, syncBack,
}) {
  // On phones, the card buttons are at the bottom of the screen: the card keeps the rest.
  function withdrawDecision(c) { const d = c.querySelector(':scope > .trv-dec'); if (d) d.remove(); }

  /** The phone: the contents chips, the page, the discussion behind a button. */
  function drawMobileReading() {
    mProg.hidden = true;
    filterM.hidden = true;
    mSec.hidden = true;
    clear(mSec);
    stack.dataset.bloc = '';
    const cards = visible().cartes;
    const scrollS = mSom.scrollLeft;
    clear(mSom);
    mSom.hidden = cards.length < 2;
    if (!mSom.hidden) {
      for (const x of cards) {
        const n = (x.remarks || []).length;
        const p = h('button', { class: `trv-msum-b${isSection(x) ? ' section' : ''}${x.id === state.lu ? ' on' : ''}`, type: 'button', title: shortName(x, true),
          'aria-current': x.id === state.lu ? 'location' : null, dataset: { f: `q${x.id}`, bloc: x.id } },
        h('span', { class: 'n', text: shortName(x, true) }), n ? h('span', { class: 't', 'aria-label': remarksLabel(n), text: `· ${n}` }) : null);
        p.addEventListener('click', () => choose(x.id, true));
        mSom.appendChild(p);
      }
      mSom.scrollLeft = scrollS;
    }
    drawPage(stack);
    const n = (state.remarques || []).length;
    // "Remarks · N" opens all remarks and the input on the whole document
    const bDisc = h('button', { class: 'btn trv-m-disc', type: 'button', dataset: { f: 'o-disc' }, hidden: !selBar.hidden,
      'aria-label': `${tp('te.remarks_of', { du: words().du })} : ${remarksLabel(n)}` },
    ic('bulle'), h('span', { text: n ? `${tp('docs.remarks_title')} · ${n}` : tp('docs.remarks_title') }));
    bDisc.addEventListener('click', () => { state.cible = null; openView('tout'); });
    clear(actionsM).append(bDisc, selBar);
  }

  // -- the finger (phones): the card follows the finger, then turns or comes back
  let departure = null;
  // a table or a code block wider than the card keeps the finger to scroll sideways
  const wide = (el) => {
    for (let x = el; x && x !== stack; x = x.parentElement) {
      if (x.scrollWidth > x.clientWidth + 1 && /auto|scroll/.test(getComputedStyle(x).overflowX)) return true;
    }
    return false;
  };
  stack.addEventListener('pointerdown', (ev) => {
    if (reading() || grid() || ev.pointerType === 'mouse' || state.mode !== 'mobile') return;
    // the image (viewer button) lets the gesture go: a simple tap enlarges it, a swipe
    // turns
    const blocked = ev.target.closest && ev.target.closest('button, a, textarea, input');
    if ((blocked && !blocked.classList.contains('attachment-frame')) || wide(ev.target)) { departure = null; return; }
    departure = { x: ev.clientX, y: ev.clientY, id: ev.pointerId, bouge: false };
  });
  stack.addEventListener('pointermove', (ev) => {
    if (!departure || departure.id !== ev.pointerId) return;
    const c = stack.querySelector('.trv-card');
    const dx = ev.clientX - departure.x;
    if (!isTouch(dx, ev.clientY - departure.y)) departure.bouge = true;
    if (c && Math.abs(dx) > 12) c.style.setProperty('transform', `translateX(${dx}px)`);
  });
  const fingerEnd = (ev) => {
    if (!departure || departure.id !== ev.pointerId) return;
    const g = ev.type === 'pointercancel' ? null : swiped(ev.clientX - departure.x, ev.clientY - departure.y);
    const moves = departure.bouge || !isTouch(ev.clientX - departure.x, ev.clientY - departure.y);
    departure = null;
    const c = stack.querySelector('.trv-card');
    if (c) c.style.removeProperty('transform');
    if (moves) { // a swipe, even too short to turn, does not open the viewer
      const swallowed = (e) => { e.stopPropagation(); e.preventDefault(); };
      stack.addEventListener('click', swallowed, { capture: true, once: true });
      setTimeout(() => stack.removeEventListener('click', swallowed, { capture: true }), 400);
    }
    if (g) turnCard(g);
  };
  stack.addEventListener('pointerup', fingerEnd);
  stack.addEventListener('pointercancel', fingerEnd);

  function drawMobile(v) {
    if (reading()) { drawMobileReading(); return; }
    if (grid()) { drawMobileGrid(v); return; }
    mSom.hidden = true;
    const list = v.cartes.map((b) => b.id);
    const b = block(state.courant);
    const ch = blockChoices(b);
    const bi = summary(state.blocs, choice());
    const later = stackBottom(state.blocs, state.plusTard, choice()).plusTard.length; // set aside and still to see
    const toDecide = bi.total > 0;
    clear(mProg);
    mProg.hidden = false;
    mProg.append(
      h('span', { text: b ? tp('te.block_pos', { pos: positionLabel(list, b.id) }) : tn('docs.blocks', list.length) }),
      ...(toDecide ? [h('div', { class: 'trv-prog', role: 'img', 'aria-label': tn('trv.blocks_decided_of', bi.tranches, { total: bi.total }) },
        bi.parts.map((p) => h('i', { class: p.classe, style: `width:${p.pct}%` }))),
      h('span', { text: later ? tp('te.n_later', { n: later }) : tp('te.bilan_decided', { b: summaryLabel(bi) }) })] : []), mToggle);
    const ban = banner(v);
    const banBr = draftBanner(v);
    clear(filterM);
    // empty: the banners take the card's place
    const filterTop = v.cartes.length ? [ban, banBr].filter(Boolean) : [];
    filterM.hidden = !filterTop.length;
    filterM.append(...filterTop);
    const s = b && v.sections.find((x) => x.blocs.includes(b));
    clear(mSec);
    mSec.hidden = !(s && s.entete);
    if (s && s.entete) {
      const remainder = headerBody(s.entete);
      const n = (s.entete.remarks || []).length;
      const secRo = readOnlyReasonFor(s.entete);
      const secRqState = blockCommentButtonState({ readOnlyReason: secRo, remarkCount: n });
      // the section title receives remarks too
      const rq = h('button', { class: 'trv-rq trv-m-sec-rq', type: 'button', disabled: secRqState.disabled,
        title: secRo ? secRqState.title : tp('te.sec_remarks_tip'),
        'aria-label': `${tp('te.sec_remarks_tip')} : ${remarksLabel(n)}` },
        ic('bulle'), n ? String(n) : null, brs.a(s.entete.id) ? h('i', { class: 'trv-rq-br', 'aria-hidden': 'true' }) : null);
      const id = s.entete.id;
      rq.addEventListener('click', () => {
        if (secRqState.mode === 'disabled') return;
        state.cible = id;
        state.sigCompo = '';
        chooseHeader(id);
      });
      // the section attachment (the context image) under its text
      mSec.append(...[h('div', { class: 'trv-m-sec-t' }, h('b', { text: s.titre }), blockActions(s.entete), rq),
        remainder ? h('div', { class: 'msg-body trv-md' }, renderText(remainder)) : null,
        sectionAttachment(s.entete)].filter(Boolean));
    }
    // the same card redrawn keeps the place where it was being read; another starts at its
    // top
    const pScroll = stack.scrollTop;
    const sameCard = !!b && !state.fin && stack.dataset.bloc === String(b.id);
    stack.dataset.bloc = b && !state.fin ? String(b.id) : '';
    clear(stack);
    if (state.fin) { drawEnd(); return; }
    if (!b) {
      if (state.blocs.length && ban) stack.append(...[ban, banBr].filter(Boolean));
      else stack.appendChild(h('p', { class: 'faint trv-empty', text: state.blocs.length
        ? tp('te.no_block_show') : tp('te.no_blocks_yet', { ce: words().Ce }) }));
      clear(actionsM);
      return;
    }
    const c = card(b);
    c.classList.add('trv-one');
    withdrawDecision(c);
    stack.appendChild(c);
    stack.scrollTop = sameCard ? pScroll : 0;
    setTimeout(() => { delete stack.dataset.sens; }, 250);
    const n = (b.remarks || []).length;
    const roReason = readOnlyReasonFor(b);
    const rqState = blockCommentButtonState({ readOnlyReason: roReason, remarkCount: n });
    const frozen = !!roReason || state.envoi.has(b.id);
    const circle = (cls, iconEl, label, what, extra = {}) => {
      const x = h('button', { class: `trv-circle ${cls}`, type: 'button', dataset: { f: `o-${cls.split(' ')[0]}` }, ...extra },
        h('span', { class: 'trv-circle-c' }, iconEl), h('span', { class: 'trv-circle-l', text: label }));
      x.addEventListener('click', what);
      return x;
    };
    const label = (st) => statusLabel(st, ch);
    const status = (st) => {
      const on = b.status === st;
      return circle(`st-${st}${on ? ' on' : ''}`, ic(STATUS_ICON[st]), label(st), () => decide(b.id, st, true),
        { 'aria-pressed': String(on), disabled: frozen,
          title: verdictButtonTitle({ choiceLabel: label(st), isActive: on, readOnlyReason: roReason }) });
    };
    const bLater = circle('tard', ic('tard'), tp('te.later_cap'), () => doLater(), { title: tp('te.later_tip') });
    // a short label under the round: "Draft" says a remark awaits sending
    const rqB = circle(`rq${brs.a(b.id) ? ' brouillon' : ''}`, ic('bulle'), brs.a(b.id) ? tp('te.draft_cap') : n ? `${tp('docs.remarks_title')} ${n}` : tp('docs.remark_title'),
      () => {
        if (rqState.mode === 'disabled') return;
        state.passageCarte = null;
        state.cible = b.id;
        state.sigCompo = '';
        openSheet(true);
      },
      { disabled: rqState.disabled, title: rqState.title,
        'aria-label': tp('te.write_block_aria', { id: b.id, rem: remarksLabel(n) }) + (brs.a(b.id) ? tp('te.a_draft_suffix') : '') });
    const note = canWrite() ? null : h('div', { class: 'faint trv-dec-note', text: readingNote(b) });
    // nothing to decide: a panel without choices, or a heading shown as a card
    if (!decidable(b)) {
      const bNext = circle('suivant', ic('suivant'), tp('te.next_cap'), () => turnCard(1));
      clear(actionsM).append(...[h('div', { class: 'trv-circles deux' }, bNext, rqB), note].filter(Boolean));
      return;
    }
    if (byDefault(ch)) {
      clear(actionsM).append(...[
        h('div', { class: 'trv-circles' }, bLater, MOBILE_BUTTONS.map(status), rqB, status('kept')),
        note].filter(Boolean));
      return;
    }
    // the choices set by the agent, written out (40 characters at most), above "Later" and
    // the remark
    const mChoice = h('div', { class: `trv-choice-m${ch.length > 4 ? ' n3' : ''}`, role: 'group', 'aria-label': tp('te.decide_aria') },
      ch.map((c, i) => {
        const on = b.status === c.cle;
        const x = h('button', { class: `trv-choice-b st-${statusClass(c.cle)}${on ? ' on' : ''}`, type: 'button', 'aria-pressed': String(on),
          disabled: frozen, title: verdictButtonTitle({ choiceLabel: c.libelle, isActive: on, readOnlyReason: roReason }), dataset: { f: `o-st-${c.cle}` } },
        h('kbd', { class: 'trv-dec-k', 'aria-hidden': 'true', text: choiceShortcut(c, i, ch) }), h('span', { text: c.libelle }));
        x.addEventListener('click', () => decide(b.id, c.cle, true));
        return x;
      }));
    // "Later" and the remark shrink to one low row, leaving the screen to the card
    clear(actionsM).append(...[mChoice, h('div', { class: 'trv-circles deux low' }, bLater, rqB), note].filter(Boolean));
  }

  /**
   * The end of the pile: "Everything is decided.", or what remains, and the blocks put later
   * to come back to.
   */
  function drawEnd() {
    const f = stackBottom(aShow(), state.plusTard, choice());
    mSec.hidden = true;
    const review = (id) => { state.fin = false; state.filtre = 'tout'; choose(id, false); };
    const takeBack = h('button', { class: 'btn trv-end-b', type: 'button', text: tp('te.review_start'), dataset: { f: 'fin' } });
    takeBack.addEventListener('click', () => { state.fin = false; const l = ids(); if (l.length) review(l[0]); else draw(true); });
    stack.appendChild(h('div', { class: 'trv-end' },
      h('span', { class: 'trv-end-ic', 'aria-hidden': 'true' }, ic('ok')),
      h('h3', { text: f.titre }),
      f.sousTitre ? h('p', { class: 'faint', text: f.sousTitre }) : null,
      f.plusTard.length ? h('div', { class: 'trv-end-l' },
        h('div', { class: 'trv-kicker', text: `${tp('te.later_cap')} · ${f.plusTard.length}` }),
        f.plusTard.map((x) => {
          const l = h('button', { class: 'trv-end-x', type: 'button' }, h('span', { class: 'trv-num', text: `#${x.id}` }), h('span', { text: shortName(x) }));
          l.addEventListener('click', () => review(x.id));
          return l;
        })) : null,
      takeBack));
    clear(actionsM);
  }

  function openSheet(open) {
    state.feuille = open;
    if (!open && state.mode === 'mobile') state.entete = null; // the sheet of a heading closes onto the card
    sheet.hidden = !open;
    state.sigRem = '';
    state.sigCompo = '';
    if (!open) {
      // the sheet of a passage closes onto the page; an unsent input is erased
      state.feuilleVue = 'tout';
      for (const x of stack.querySelectorAll('mark.trv-pas.actif')) x.classList.remove('actif');
      if (state.neuve && state.mode === 'mobile') closeInput();
    }
    if (open) {
      drawRemarks();
      // reading a passage does not open the keyboard; writing does
      if (!reading() || ['tout', 'neuve'].includes(state.feuilleVue)) focusInput();
    }
    syncBack();
  }

  function withdrawChip() {
    state.cible = null;
    state.sigCompo = '';
    drawRemarks();
    focusInput();
  }

  /** The "on block #N ✕" chip: removing it brings the input back to the document. */
  function blockChip(b) {
    const x = h('button', { class: 'trv-chip', type: 'button',
      'aria-label': tp('te.chip_remove_aria', { id: b.id }),
      title: tp('te.chip_remove_tip', { le: words().le }) },
    h('span', { text: chipLabel(b.id) }),
    h('span', { class: 'trv-chip-x', 'aria-hidden': 'true', text: '✕' }));
    x.addEventListener('click', () => withdrawChip());
    return x;
  }

  /** Scroll to the block and highlight it. The input does not change. */
  function showBlock(id) {
    const b = block(id);
    if (!b) return;
    state.fin = false;
    if (reading()) {
      if (state.mode === 'mobile') openSheet(false);
      choose(id, true);
      return;
    }
    const seen = ids().includes(panelOf(id))
      || (isHeader(b) && visible().sections.some((s) => s.entete && s.entete.id === id));
    // a block from before the feedback, targeted from the discussion: everything comes back
    if (!seen) { state.filtre = 'tout'; state.depuisRetour = false; }
    if (isHeader(b) && !(state.mode === 'mobile' && ids().includes(id))) {
      state.entete = id;
      draw();
      const el = center.querySelector(`[data-bloc="${id}"]`);
      if (el && el.scrollIntoView) el.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
    } else choose(id, true);
  }

  function blockLink(id) {
    const b = block(id);
    const btn = h('button', { class: 'trv-on', type: 'button', text: onBlockLabel(id, b ? shortName(b, reading()) : '') });
    btn.addEventListener('click', () => showBlock(id));
    return btn;
  }

  return { drawMobile, openSheet, blockChip, showBlock, blockLink };
}
