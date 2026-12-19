/*
 * Odea v2 — the user's interface, decks-screen-keys.js:
 * the keyboard, the layout mode and the size of the deck screen, and the announcement of the visit when the document opens.
 *
 * Native ES module, no build tool; entry point and loading rules: decks-screen.js.
 */

import { api } from './core.js';
import { whatsNewLabel } from './documents-pure.js';
import { recordVisitDocument } from './documents.js';
import { blockChoices, visitOnOpen, keyStroke } from './decks-pure.js';
import { tp } from './i18n-pure.js';
import { gridNeighbor } from './decks-pure.js';
import { BUREAU_WIDTH } from './decks-screen-shared.js';

/** the keyboard, the layout mode and the size of the deck screen, and the announcement of the visit when the document opens. */
export function createDeckKeys({
  state, closeLeave, closeBlockModal, visible, openBlockModal, closeWindow, draw, hostName, drawMenu, local, setReviewMore, openSheet, flow, hideFlow, closeInput, reading, choosePassage, canEscapeUpload, closeRepo, closeHelp, quit, grid, gridGroups, viewsColumns, choose, openInList, block, isNatureReading, decide, doLater, go, setView, openInput, commentCurrentCardSelection, canWrite, drawRemarks, focusInput, bar, placeTray, showBar, tid, docId, signalDoc, drawActions, visitLine,
}) {
  // -- keyboard (desktop)
  function takeKey(ev) {
    if (state.quitter) { // the "leave anyway?" question is asked: Escape means stay
      if (ev.key === 'Escape') { ev.preventDefault(); closeLeave(); return true; }
      return false;
    }
    // Block modal: Escape closes; Left/Right navigate blocks without closing.
    if (state.modalBloc !== null) {
      const inInput = ev.target && ev.target.closest && ev.target.closest('input, textarea, select');
      if (ev.key === 'Escape') { ev.preventDefault(); closeBlockModal(); return true; }
      if (!inInput && (ev.key === 'ArrowLeft' || ev.key === 'ArrowRight')) {
        ev.preventDefault();
        const cards = (visible().cartes || []);
        const idx = cards.findIndex((x) => x.id === state.modalBloc);
        const nextIdx = ev.key === 'ArrowRight' ? idx + 1 : idx - 1;
        if (idx >= 0 && nextIdx >= 0 && nextIdx < cards.length) openBlockModal(cards[nextIdx].id);
        return true;
      }
      return false;
    }
    // an open filing window keeps the keyboard: Escape closes it
    if (state.fenetre) {
      if (ev.key === 'Escape') { ev.preventDefault(); closeWindow(); }
      return true;
    }
    // Escape closes a block's ⋯ menu
    if (state.menuBloc !== null && ev.key === 'Escape') {
      ev.preventDefault();
      state.menuBloc = null;
      draw();
      return true;
    }
    const input = ev.target && ev.target.closest && ev.target.closest('input, textarea, select');
    // Escape in an input leaves it, without closing the document
    if (ev.key === 'Escape' && input && hostName.contains(input)) { ev.preventDefault(); input.blur(); return true; }
    if (state.menu && ev.key === 'Escape') { ev.preventDefault(); state.menu = false; drawMenu(); return true; }
    if (local.reviewMore && ev.key === 'Escape') { ev.preventDefault(); setReviewMore(false); return true; }
    if (state.feuille && ev.key === 'Escape') { ev.preventDefault(); openSheet(false); return true; }
    // Escape removes "Comment", then the empty input of a passage, then the choice of a card
    if (ev.key === 'Escape' && !flow.hidden) {
      ev.preventDefault();
      hideFlow();
      const s = getSelection();
      if (s) s.removeAllRanges();
      return true;
    }
    if (ev.key === 'Escape' && state.neuve && state.mode === 'bureau' && !input) {
      ev.preventDefault();
      const ta = state.neuve.el && state.neuve.el.querySelector('textarea');
      if (!(state.neuve.texte || '').trim()) closeInput(); else if (ta) ta.focus({ preventScroll: true });
      return true;
    }
    if (ev.key === 'Escape' && state.passage && reading() && state.mode === 'bureau' && !input) { ev.preventDefault(); choosePassage(null); return true; }
    // Escape closes the file tray (not during sending) before leaving
    if (canEscapeUpload() && ev.key === 'Escape') { ev.preventDefault(); closeRepo(); return true; }
    if (state.aide && ev.key === 'Escape') { ev.preventDefault(); closeHelp(); return true; }
    if (ev.key === 'Escape') { ev.preventDefault(); quit(); return true; }
    if (ev.ctrlKey || ev.metaKey || ev.altKey) return false;
    if (input) return false;
    // in grid, arrows follow rows, Enter opens the block in the list
    if (grid() && /^Arrow(Left|Right|Up|Down)$/.test(ev.key)) {
      ev.preventDefault();
      const id = gridNeighbor(gridGroups(), state.courant, ev.key, viewsColumns());
      if (id !== null) { state.focus = { f: `c${id}` }; choose(id, true); }
      return true;
    }
    if (grid() && ev.key === 'Enter' && !(ev.target && ev.target.closest && ev.target.closest('button, a'))) {
      if (state.courant === null) return false;
      ev.preventDefault();
      openInList(state.courant);
      return true;
    }
    const g = keyStroke(ev.key, blockChoices(block(state.courant)));
    if (!g) return false;
    if (ev.key === ' ' && ev.target && ev.target.closest && ev.target.closest('button')) return false;
    ev.preventDefault();
    if ((reading() || isNatureReading()) && (g.statut || g.plusTard)) return true;
    if (g.statut && state.entete !== null) return true; // a section title has no status
    if (g.statut && state.courant !== null) decide(state.courant, g.statut, true);
    else if (g.plusTard) doLater();
    else if (g.aller) go(g.aller);
    else if (g.vue && !isNatureReading()) setView(grid() ? tp('te.sc_list') : tp('te.sc_grid'), true);
    else if (g.remarque) {
      // a selected passage is commented
      if (reading() && state.mode === 'bureau' && state.selection && !flow.hidden) { openInput(state.selection); return true; }
      if (!reading() && state.mode === 'bureau' && commentCurrentCardSelection()) return true;
      // a document to read: the chosen block, else the one being read
      const id = state.entete != null ? state.entete : (reading() && state.garde === null && state.lu !== null ? state.lu : state.courant);
      if (!canWrite()) {
        const b = id != null ? block(id) : null;
        if (b && (b.remarks || []).length > 0) openBlockModal(id);
        return true;
      }
      if (id != null) { state.cible = id; state.sigCompo = ''; }
      if (state.mode === 'mobile') openSheet(true);
      else { drawRemarks(); focusInput(); }
    }
    return true;
  }

  function setMode(mode) {
    state.mode = mode;
    hostName.dataset.mode = mode;
    if (bar) bar.dataset.mode = mode;
  }

  function resize() {
    const mode = innerWidth >= BUREAU_WIDTH ? 'bureau' : 'mobile';
    if (mode === state.mode) return;
    setMode(mode);
    placeTray();
    // the input of a passage and the selection do not pass from one mode to the other
    state.neuve = null;
    hideFlow();
    showBar(null);
    state.sigRem = '';
    openSheet(false);
    setReviewMore(false);
    drawMenu();
    draw(true);
  }

  /**
   * Once per opening: the visit marks the document, then the line says what was so before.
   * The body is empty.
   */
  async function announceVisit() {
    // every document; the visit marks "opened", it does not file.
    if (!visitOnOpen(state.doc)) return;
    let rep;
    try {
      rep = await api('POST', `/api/v3/ui/threads/${tid}/decks/${docId}/visit`);
    } catch (e) {
      return;
    }
    if (state.demonte) return;
    recordVisitDocument(tid, docId);
    state.vuLe = new Date().toISOString();
    // opened, if it was not filed (the visit does not file)
    if (!state.humain || state.humain.state !== 'filed') {
      state.humain = { ...(state.humain || {}), state: 'open', comment: null, filed_at: null };
      state.humainT = Date.now();
    }
    if (state.doc) {
      state.doc = { ...state.doc, seen_at: state.vuLe };
      signalDoc();
      drawActions();
    }
    const lib = whatsNewLabel(rep && rep.news);
    if (!lib || state.depuisRetour) return;
    visitLine.textContent = tp('te.since_visit', { lib });
    visitLine.hidden = false;
  }

  return { takeKey, setMode, resize, announceVisit };
}
