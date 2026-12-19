/*
 * Odea v2 — the user's interface, decks-screen-decide.js:
 * the gestures on a block in the deck screen: the signal line, choosing a block, going to the next, turning a card, deciding and its buttons, and where the focus goes after a decision.
 *
 * Native ES module, no build tool; entry point and loading rules: decks-screen.js.
 */

import { api } from './core.js';
import { authorName } from './messages.js';
import { archivedDocumentMessage } from './documents-pure.js';
import { blockChoices, conflict, focusAfterDecision, mergeConflict, replaceBlock, mergeBlockUpdate, clickStatus, nextAfter, neighbor } from './decks-pure.js';
import { tp } from './i18n-pure.js';

/** the gestures on a block in the deck screen: the signal line, choosing a block, going to the next, turning a card, deciding and its buttons, and where the focus goes after a decision. */
export function createDeckDecide({
  signal, setCurrent, panelOf, reading, light, local, draw, readingZone, state, center, ids, stack, block, canWrite, syncLiveDrafts, tid, words, read,
}) {
  /**
   * A brief status line (a deposit refused in the contents); `ok`: a successful action
   * (correction applied, proposal decided).
   */
  let signalTimer = 0;
  function doSignal(m, tone = '') {
    clearTimeout(signalTimer);
    signal.classList.toggle('ok', tone === 'ok');
    signal.textContent = m;
    signal.hidden = false;
    signalTimer = setTimeout(() => { signal.hidden = true; }, 6000);
  }

  // -- actions
  function choose(id, scroll) {
    if (id === null || id === undefined) return;
    setCurrent(panelOf(id));
    // a document to read: the chosen block lights in the contents; chosen in contents, it
    // goes up to the top of the page and stays lit during smooth scrolling
    if (reading()) light(id);
    if (scroll && reading()) {
      local.upToTargeted = Date.now() + 1200;
      draw();
      const el = readingZone().querySelector(`.trv-bl[data-bloc="${id}"]`);
      if (el && el.scrollIntoView) el.scrollIntoView({ block: 'start', behavior: 'smooth' });
      return;
    }
    draw();
    if (scroll && state.mode === 'bureau') {
      const el = center.querySelector(`[data-bloc="${id}"]`);
      if (el && el.scrollIntoView) el.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
    }
  }

  function go(direction) {
    const v = neighbor(ids(), reading() && state.lu !== null ? state.lu : state.courant, direction);
    if (v !== null) { stack.dataset.sens = direction > 0 ? 'suivant' : 'precedent'; choose(v, true); }
  }

  /** Go to the next card; at the end, on phones, the end of the pile. */
  function nextOrEnd(id) {
    const v = neighbor(ids(), id, 1);
    if (v !== null) { stack.dataset.sens = 'suivant'; setCurrent(v); } else if (state.mode === 'mobile') state.fin = true;
  }

  /** Phones: turn to the next card (the end of the pile after the last) or the previous. */
  function turnCard(direction) {
    if (state.fin) { // swiping back from the end returns to the last card
      if (direction > 0) return;
      state.fin = false;
      stack.dataset.sens = 'precedent';
    } else if (direction < 0) { go(-1); return; } else if (state.courant !== null) nextOrEnd(state.courant);
    state.sig = '';
    draw();
  }

  function doLater() {
    if (state.courant === null) return;
    state.plusTard.add(state.courant);
    nextOrEnd(state.courant);
    state.sig = '';
    draw();
  }

  /**
   * Sets status `clique` on the block (the already set button puts back "to see").
   * `avancer`: then go to the next card (shortcut, phone). `souris`: focus follows without
   * scrolling.
   */
  async function decide(id, clicked, advance, mouse = false) {
    const b = block(id);
    if (!b || b.archived || !canWrite() || state.envoi.has(id)) return;
    const status = clickStatus(b.status, clicked);
    if (!status) return;
    const before = ids();
    syncLiveDrafts();
    state.envoi.add(id);
    state.notes.delete(id);
    draw();
    try {
      const r = await api('POST', `/api/v3/ui/threads/${tid}/blocks/${id}/status`, { status, version: b.version, silent: true });
      if (r && r.block) {
        state.blocs = replaceBlock(state.blocs, mergeBlockUpdate(block(id), r.block, { preserveProposals: true }));
      }
      state.passeChoix = (state.passeChoix || 0) + 1;
      state.plusTard.delete(id);
      state.envoi.delete(id);
      if (advance && status !== 'to_review') { // putting back to see keeps the card in sight
        const after = ids();
        const next = nextAfter(before, id, after);
        // at the end of the pile (nothing after): the end, on phones
        if (next === null || before.indexOf(next) < before.indexOf(id)) {
          if (state.mode === 'mobile') state.fin = true; else if (next !== null) setCurrent(next);
        } else if (next === id) nextOrEnd(id);
        else { setCurrent(next); stack.dataset.sens = 'suivant'; }
      }
      state.focus = focusDecision(before, id, clicked, advance);
      if (mouse && state.focus) state.focus.defiler = false;
    } catch (e) {
      state.envoi.delete(id);
      const c = conflict(e, authorName, blockChoices(e.body && e.body.block));
      let reread = false;
      if (c) {
        // the refusal brings no remarks: keep the known ones and reread right away
        state.blocs = replaceBlock(state.blocs, mergeConflict(block(id), c.bloc));
        state.notes.set(id, c.message);
        reread = true;
      } else {
        const light = archivedDocumentMessage(e, words());
        // an invalid verdict is explained in English, for agents: say it in the interface's words
        const invalid = e.body && e.body.error === 'invalid_field';
        state.notes.set(id, light || (invalid && tp('te.status_failed')) || (e.body && e.body.why) || e.message || tp('te.status_failed'));
        if (light) read();
      }
      state.focus = { ...decisionButton(id, clicked), defiler: !mouse };
      draw();
      if (reread) read();
      return;
    }
    draw();
  }

  /**
   * The decision button `clique` of the block (on the card on desktop, at the bottom of the
   * screen on phones), the card failing that.
   */
  function decisionButton(id, clicked) {
    return { f: state.mode === 'mobile' ? `o-st-${clicked}` : `s${id}-${clicked}`, repli: `c${id}` };
  }

  /**
   * Where focus goes after a successful decision: the next card; without a next, the button
   * itself (it used to fall back onto the page).
   */
  function focusDecision(before, id, clicked, advance) {
    if (state.fin) return { f: 'fin' };
    if (advance) return state.courant !== id ? { f: `c${state.courant}` } : decisionButton(id, clicked);
    const x = focusAfterDecision(before, id, ids(), clicked);
    if (!x) return null;
    return x.quoi === 'carte' ? { f: `c${x.bloc}` } : decisionButton(x.bloc, clicked);
  }

  return { doSignal, choose, go, turnCard, doLater, decide };
}
