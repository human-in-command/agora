/*
 * Odea v2 — decks-screen-work.js: the lifecycle of the document screen. Builds the screen
 * state, the write guards and the DOM skeleton, binds the reading events, and starts the
 * session (first read, polling, teardown). Wiring of the factories: decks-screen.js.
 */

import { clear, h } from './core.js';
import { registerPoll } from './poll.js';
import { ACCEPT, readableSize, SIZE_MAX } from './attachments-pure.js';
import { blockChoices, isHeader, fileable, proposable, keptView, readOnlyCause, readOnlyReason } from './decks-pure.js';
import { tp } from './i18n-pure.js';
import { REREAD_MS, BUREAU_WIDTH, ic, localStorage } from './decks-screen-shared.js';

export function createWorkState() {
  return {
    doc: null, blocs: [], filtre: 'tout', archives: false, courant: null, garde: null, plusTard: new Set(),
    notes: new Map(), envoi: new Set(), sig: '', mode: innerWidth >= BUREAU_WIDTH ? 'bureau' : 'mobile', entete: null,
    demonte: false, feuille: false, menu: false, sigRem: '', sigCompo: '', nListe: 0, fin: false, focus: null, quitter: false,
    cible: null, remarques: [], remErreur: null, aide: false, lu: null, replies: new Set(), fenetre: false, glisse: null,
    // the block whose ⋯ menu is open (its id, or null)
    menuBloc: null,
    // only show what is new since the sent feedback (null: not decided yet)
    depuisRetour: null,
    // the remarks unfolded under their block (their ids)
    remOuvertes: new Set(),
    vue: keptView(localStorage()),
    // the margin cards (threads), the chosen card (passage), the input of a new passage
    // (neuve), the current selection, what the phone sheet shows, replies
    fils: [], passage: null, neuve: null, selection: null, feuilleVue: 'tout',
    // the single view (#127): the passage selected in a block card, waiting for its remark
    passageCarte: null, reponse: null, reponses: new Map(), titres: [], titreLu: null, deplies: new Set(),
    // where the document is in the human's list (`listState`: etat, comment, range_le) and
    // the instant of their last action here; known "For me" (for "Next ›") and the next one;
    // an action in progress; the confirmation of "Archive for everyone…"
    humain: null, humainT: 0, liste: null, suivant: null, geste: false, archiverQ: false,
    // unified Document (single view + image size S/M/L, Diff, silent pass)
    modeForce: null, colsPlanche: null, imgSize: (() => { try { const s = localStorage()?.getItem('odea.deck.imgSize'); return (s === 's' || s === 'm' || s === 'l') ? s : 'm'; } catch (e) { return 'm'; } })(), masquerDiff: true, passeChoix: 0, passeNotes: 0, feedbackSent: false, remarqueIdInitial: null, saisieCarte: new Set(), modalBloc: null,
    // multi-round review tabs: null = latest round, integer < latestRound = read-only historical round
    selectedRound: null, latestRound: 1, allRounds: [],
  };
}

export function createWorkGuards(state, local) {
  const openThread = () => local.threadState === 'open';
  const isPastRound = () => state.selectedRound !== null && state.latestRound > 1 && state.selectedRound < state.latestRound;
  // A wholly archived document or a historical round no longer receives writes.
  const canWrite = () => openThread() && !(state.doc && state.doc.archived_at) && !isPastRound();
  const readOnlyCauseFor = (b = null) => readOnlyCause({
    threadState: local.threadState || 'closed', doc: state.doc, isPastRound: isPastRound(), block: b,
  });
  const readOnlyReasonFor = (b = null) => readOnlyReason({
    threadState: local.threadState || 'closed', doc: state.doc, isPastRound: isPastRound(), block: b, selectedRound: state.selectedRound,
  });
  const canFile = () => canWrite() && fileable(state.doc);
  const canCorrect = (b) => canWrite() && proposable(b) && !b.archived;
  /** A verdict can be set on this block. */
  const decidable = (b) => !!b && !isHeader(b) && blockChoices(b).length > 0;
  return { openThread, isPastRound, canWrite, readOnlyCauseFor, readOnlyReasonFor, canFile, canCorrect, decidable };
}

export function buildWorkDom(hostName, state, withoutBack, bar, topControls, domActions) {
  const { backB, onTitle, title, sizeBar, bDiff, docActions, corner } = topControls;
  const pinB = h('button', { class: 'trv-pin-b', type: 'button', hidden: true });
  pinB.addEventListener('click', () => domActions.onTogglePin());
  const top = (withoutBack && bar) ? null : h('div', { class: 'trv-top' }, withoutBack ? null : backB,
    h('div', { class: 'trv-top-t' }, onTitle, title), sizeBar, bDiff, docActions, corner);
  if (withoutBack && bar) {
    bar.replaceChildren(sizeBar, bDiff, docActions, corner);
    bar.dataset.mode = state.mode;
  }
  hostName.dataset.imgSize = state.imgSize;

  const left = h('aside', { class: 'trv-left', 'aria-label': tp('te.left_aria') });
  const center = h('main', { class: 'trv-center', 'aria-label': tp('te.blocks_aria') });
  const veil = h('div', { class: 'trv-veil', hidden: true, 'aria-hidden': 'true' },
    h('div', { class: 'trv-veil-c' }, ic('ajout'), h('b', { text: tp('te.drop_title') }),
      h('span', { text: tp('te.drop_sub', { max: readableSize(SIZE_MAX) }) })));
  const frameCenter = h('div', { class: 'trv-center-frame' }, center, veil);
  const entry = h('input', { type: 'file', accept: ACCEPT, multiple: true, hidden: true });
  const tray = h('section', { class: 'trv-repo', 'aria-label': tp('te.tray_aria'), hidden: true });
  const right = h('aside', { class: 'trv-right', 'aria-label': tp('te.disc_aria'), hidden: true });
  const headRem = h('div', { class: 'trv-rem-head' });
  const listRem = h('div', { class: 'trv-rem-list', 'aria-live': 'polite' });
  const composition = h('div', { class: 'trv-composition' });
  right.append(headRem, listRem, composition);
  const headMargin = h('div', { class: 'trv-mg-head' });
  const cardsMargin = h('div', { class: 'trv-mg-cards' });
  const footerMargin = h('div', { class: 'trv-mg-footer' });
  const margin = h('aside', { class: 'trv-mg', 'aria-label': tp('te.remarks_aria') }, headMargin, cardsMargin, footerMargin);
  const textCol = h('div', { class: 'trv-read-text' });
  const flow = h('button', { class: 'trv-flow', type: 'button', hidden: true, title: tp('te.comment_passage_tip') },
    ic('commenter'), h('span', { text: tp('tm.comment_btn') }), h('kbd', { text: 'C' }));
  const wasRead = h('div', { class: 'trv-read' }, textCol, margin, flow);
  const cardFlow = h('button', { class: 'trv-flow trv-flow-fixed', type: 'button', hidden: true, title: tp('te.comment_passage_tip') },
    ic('commenter'), h('span', { text: tp('tm.comment_btn') }), h('kbd', { text: 'C' }));
  const selQ = h('div', { class: 'trv-msel-q' });
  const bSel = h('button', { class: 'btn primary trv-msel-b', type: 'button' }, ic('commenter'), h('span', { text: tp('tm.comment_btn') }));
  const selBar = h('div', { class: 'trv-msel', hidden: true }, selQ, bSel);

  const mProg = h('div', { class: 'trv-m-prog' });
  const filterM = h('div', { class: 'trv-m-filter', hidden: true });
  const mSec = h('div', { class: 'trv-m-sec' });
  const mSom = h('nav', { class: 'trv-msum', 'aria-label': tp('te.in_this_doc'), hidden: true });
  const stack = h('div', { class: 'trv-stack' });
  const actionsM = h('div', { class: 'trv-actions' });
  const sheet = h('div', { class: 'trv-sheet', role: 'dialog', 'aria-label': tp('te.disc_aria'), hidden: true });
  const body = h('div', { class: 'trv-body' }, left, frameCenter, right);
  const mobile = h('div', { class: 'trv-mobile' }, mProg, filterM, mSom, mSec, stack, actionsM);
  const lineState = h('div', { class: 'trv-state faint', role: 'status' }, tp('common.loading'));
  const docBanner = h('div', { class: 'doc-archive-host' });
  const roundTabsEl = h('div', { class: 'trv-rounds', role: 'tablist', 'aria-label': tp('te.rounds_aria'), hidden: true });
  const reviewBarEl = h('div', { class: 'trv-review-bar', role: 'region', 'aria-label': tp('te.review_bar_aria'), hidden: true });
  const visitLine = h('p', { class: 'trv-whats-new', role: 'status', hidden: true });
  const backLine = h('div', { class: 'trv-since', role: 'status', hidden: true });
  const box = h('div', { class: 'trv-leave', hidden: true });
  const win = h('div', { class: 'trv-leave trv-fen', hidden: true });
  win.addEventListener('click', (ev) => { if (ev.target === win) domActions.onCloseWindow(); });
  const bModal = h('div', { class: 'trv-bmodal-backdrop', role: 'dialog', 'aria-modal': 'true', hidden: true });
  bModal.addEventListener('click', (ev) => { if (ev.target === bModal) domActions.onCloseBlockModal(); });
  const signal = h('div', { class: 'trv-signal', role: 'status', hidden: true });
  clear(hostName).append(...[top, visitLine, docBanner, roundTabsEl, lineState, signal, backLine, body, mobile, reviewBarEl, sheet, box, win, bModal, cardFlow, entry].filter(Boolean));
  hostName.classList.add('trv');

  return {
    pinB, left, center, veil, frameCenter, entry, tray, right, headRem, listRem, composition,
    headMargin, cardsMargin, footerMargin, margin, textCol, flow, wasRead, cardFlow, selQ, bSel, selBar,
    mProg, filterM, mSec, mSom, stack, actionsM, sheet, lineState, docBanner, roundTabsEl, reviewBarEl,
    visitLine, backLine, box, win, bModal, signal,
  };
}

export function bindReadingEvents(dom, state, reading, actions) {
  const { center, stack, wasRead, textCol, flow, bSel, selBar } = dom;
  const {
    onScroll, local, lightPassage, choosePassage, updateSelection, openInput, hideFlow,
    openView, textSelection, showBar, commentPassage,
  } = actions;
  for (const z of [center, stack]) {
    z.addEventListener('scroll', onScroll, { passive: true });
    z.addEventListener('scrollend', () => { local.upToTargeted = 0; });
  }
  const passageTargeted = (ev) => ev.target.closest && ev.target.closest('mark.trv-pas[data-p], .trv-pc[data-p]');
  wasRead.addEventListener('mouseover', (ev) => { const t = passageTargeted(ev); if (t && t.dataset.p !== 'neuve') lightPassage(t.dataset.p, true); });
  wasRead.addEventListener('mouseout', (ev) => {
    const t = passageTargeted(ev);
    if (t && !(ev.relatedTarget && t.contains(ev.relatedTarget))) lightPassage(t.dataset.p, false);
  });
  wasRead.addEventListener('click', (ev) => {
    const s = getSelection();
    if ((s && !s.isCollapsed) || ev.target.closest('button, a, textarea, input')) return;
    const t = passageTargeted(ev);
    if (t) { if (t.dataset.p !== 'neuve') choosePassage(t.dataset.p); return; }
    if (ev.target.closest('.trv-read-text')) choosePassage(null);
  });
  textCol.addEventListener('mouseup', () => setTimeout(updateSelection, 0));
  textCol.addEventListener('keyup', (ev) => { if (ev.shiftKey) updateSelection(); });
  flow.addEventListener('mousedown', (ev) => ev.preventDefault());
  flow.addEventListener('click', () => { if (state.selection) openInput(state.selection); });
  const onPress = (ev) => { if (!flow.hidden && !(ev.target.closest && ev.target.closest('.trv-flow'))) hideFlow(); };
  document.addEventListener('mousedown', onPress);

  stack.addEventListener('click', (ev) => {
    if (!reading() || state.mode !== 'mobile') return;
    const s = getSelection();
    if (s && !s.isCollapsed) return;
    const t = ev.target.closest && ev.target.closest('mark.trv-pas[data-p], .trv-rpr[data-p]');
    if (t && t.dataset.p !== 'neuve') { state.cible = null; openView(t.dataset.p); }
  });
  let selTimer = null;
  // the selection sometimes disappears when touching the button: the bar waits a little before leaving
  const onSelection = () => {
    if (state.demonte || !reading() || state.mode !== 'mobile' || state.feuille) return;
    clearTimeout(selTimer);
    const sel = textSelection();
    if (sel) { showBar(sel); return; }
    if (!selBar.hidden) selTimer = setTimeout(() => showBar(null), 400);
  };
  document.addEventListener('selectionchange', onSelection);
  bSel.addEventListener('mousedown', (ev) => ev.preventDefault());
  bSel.addEventListener('click', () => {
    const sel = state.selection;
    clearTimeout(selTimer);
    showBar(null);
    if (!sel) return;
    if (!reading()) { commentPassage(sel); return; }
    openInput(sel);
    state.cible = null;
    openView('neuve');
  });
  return { onPress, onSelection, clearSelTimer: () => clearTimeout(selTimer) };
}

export function startWorkSession(hostName, state, bar, deps) {
  const {
    setMode, placeTray, resize, updateHelp, setBanner, read, announceVisit, updateNext, takeKey,
    onBackGesture, stopUpload, local, onClickHelp, onClickMenuBlock, onClickReviewMore,
    onPress, onSelection, stopCardPassages, clearSelTimer, stopMargin,
  } = deps;
  setMode(state.mode);
  placeTray();
  addEventListener('resize', resize);
  updateHelp();
  setBanner();
  read().then(announceVisit).then(updateNext);
  // a passage being selected is not lost in a rendering: the reread waits
  const progressInSelection = () => {
    const s = getSelection();
    const n = s && !s.isCollapsed && s.anchorNode;
    const el = /** @type {Element|null} */ (n && (n.nodeType === 1 ? n : n.parentElement));
    return !!(el && el.closest('.doc-body') && hostName.contains(el));
  };
  // at most 5 rereads skipped in a row (40 s): a forgotten selection does not freeze the screen
  let skipped = 0;
  const stopPoll = registerPoll('decks', () => {
    if (state.envoi.size) return;
    if (progressInSelection() && skipped < 5) { skipped += 1; return; }
    skipped = 0;
    read();
  }, { intervalMs: REREAD_MS, sse: 'slow', respectHidden: true });

  return {
    touche: takeKey,
    demonter() {
      state.demonte = true;
      window.removeEventListener('popstate', onBackGesture, true);
      stopPoll();
      stopUpload();
      cancelAnimationFrame(local.tracking);
      removeEventListener('resize', resize);
      document.removeEventListener('click', onClickHelp);
      document.removeEventListener('click', onClickMenuBlock);
      document.removeEventListener('click', onClickReviewMore);
      document.removeEventListener('mousedown', onPress);
      document.removeEventListener('selectionchange', onSelection);
      stopCardPassages();
      clearSelTimer();
      stopMargin();
      if (bar) { bar.replaceChildren(); delete bar.dataset.mode; }
      hostName.remove();
    },
  };
}
