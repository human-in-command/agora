/*
 * Odea v2 — the user's interface, decks-screen-nav.js:
 * the Back handling of the deck screen on phones: one history entry while something is open over the card (the remark sheet, the review menu), its removal, and the exits (Back, quit, close the leave question).
 *
 * Native ES module, no build tool; entry point and loading rules: decks-screen.js.
 */

import { clear, h } from './core.js';
import { leaveQuestion } from './decks-pure.js';
import { tp } from './i18n-pure.js';

/** the Back handling of the deck screen on phones: one history entry while something is open over the card (the remark sheet, the review menu), its removal, and the exits (Back, quit, close the leave question). */
export function createDeckNav({
  state, openSheet, setReviewMore, local, leaveScreen, brs, docId, box, withoutBack, backB,
}) {
  // -- phones: Back closes what is open over the card (the remark sheet, the other exits)
  // before leaving the deck. A history entry at the same address is set at opening; its
  // removal is handled here before the router (capture listening), like the viewer's.
  let backMark = null; // the mark of our entry, while it is in history
  let backPending = null; // what follows the removal of our entry, while it is under way
  const onBackGesture = (ev) => {
    if (backPending) {
      ev.stopImmediatePropagation();
      const then = backPending;
      backPending = null;
      then();
      syncBack();
      return;
    }
    // landing on our entry: what closes was opened above it (the viewer)
    if (!backMark || (ev.state && ev.state.deckOver === backMark)) return;
    ev.stopImmediatePropagation();
    backMark = null;
    if (state.feuille) openSheet(false); else setReviewMore(false);
    syncBack();
  };
  window.addEventListener('popstate', onBackGesture, true);
  function syncBack() {
    if (state.demonte || backPending) return;
    const open = state.mode === 'mobile' && (state.feuille || local.reviewMore);
    if (open && !backMark) {
      backMark = `${Date.now()}-${Math.random()}`;
      history.pushState({ ...(history.state || {}), deckOver: backMark }, '', location.href);
    } else if (!open && backMark) {
      backMark = null;
      backPending = () => {};
      history.back();
    }
  }
  /** Leaves the deck, our history entry removed first (leaving is a step back too). */
  function back() { afterBack(leaveScreen); }
  function afterBack(then) {
    state.feuille = false;
    local.reviewMore = false;
    syncBack();
    if (backPending) backPending = then; else then();
  }

  /**
   * Leave the document. A draft storage does not keep would be lost on page reload: ask on
   * screen (no browser confirm()); in all other cases, leave.
   */
  function quit() {
    const q = leaveQuestion(brs.persistant(), brs.blocs(), state.blocs.map((b) => b.id), brs.aDocument(docId));
    if (!q) { back(); return; }
    state.quitter = true;
    const stay = h('button', { class: 'btn primary', type: 'button', text: tp('te.stay') });
    const leave = h('button', { class: 'btn', type: 'button', text: tp('te.leave_anyway') });
    stay.addEventListener('click', () => closeLeave());
    leave.addEventListener('click', () => { closeLeave(); back(); });
    clear(box).append(h('div', { class: 'trv-leave-c', role: 'alertdialog', 'aria-modal': 'true',
      'aria-labelledby': 'trv-quitter-q', 'aria-describedby': 'trv-quitter-d' },
    h('p', { class: 'trv-leave-q', id: 'trv-quitter-q', text: q }),
    h('p', { class: 'faint', id: 'trv-quitter-d', text: tp('te.no_persist_warn') }),
    h('div', { class: 'trv-leave-b' }, leave, stay)));
    box.hidden = false;
    stay.focus();
  }

  function closeLeave() {
    state.quitter = false;
    box.hidden = true;
    clear(box);
    if (!state.demonte && !withoutBack) backB.focus();
  }

  return { onBackGesture, syncBack, back, afterBack, quit, closeLeave };
}
