/*
 * Odea v2 — the user's interface, decks-screen-review.js:
 * the review rounds of the deck screen: the tabs of the rounds, the end-of-review bar (verdict, general remark, secondary menu), and the reopening of a closed thread.
 *
 * Native ES module, no build tool; entry point and loading rules: decks-screen.js.
 */

import { api, appendAll, clear, h } from './core.js';
import { summary, deckRoundTabs, isCard } from './decks-pure.js';
import { tn, tp } from './i18n-pure.js';
import { threadReopenPath, reviewBarLabels, reviewBarPrimaryLabel, reviewBarEndActions } from './decks-pure.js';

/** the review rounds of the deck screen: the tabs of the rounds, the end-of-review bar (verdict, general remark, secondary menu), and the reopening of a closed thread. */
export function createDeckReview({
  state, roundTabsEl, isPastRound, read, local, reviewBarEl, syncBack, brs, docId, tid, thread, onThread, lineState, setBanner, drawActions, draw, actionError, canWrite, readOnlyReasonFor, openThread, archiveAction, listAction, choice, isNatureReading, words, exitPast,
}) {
  /** The names set at mount, before the document is read. */
  function drawRoundTabs() {
    const tabs = deckRoundTabs(state.doc, state.latestRound, state.allRounds);
    roundTabsEl.hidden = tabs.length <= 1;
    if (roundTabsEl.hidden) { clear(roundTabsEl); return; }
    const activeN = state.selectedRound !== null ? state.selectedRound : state.latestRound;
    const liveBlocks = (state.blocs || []).filter(isCard);
    const liveCount = liveBlocks.length;
    const allImages = liveCount > 0 && liveBlocks.every((b) => b.type === 'attachment' && b.attachment && /^image\//.test(b.attachment.type || ''));
    const hintText = isPastRound()
      ? tp('te.round_past_ro', { n: state.selectedRound })
      : tp('te.round_history_hint', { n: 1 });
    clear(roundTabsEl).append(
      ...tabs.map((tab) => {
        const on = tab.n === activeN;
        const suffix = tab.reviewed
          ? tp('te.round_reviewed')
          : (tab.current ? tn(allImages ? 'docs.images_count' : 'docs.blocks', liveCount) : tp('te.round_open'));
        const btn = h('button', {
          class: `chip trv-round-tab${on ? ' on' : ''}`,
          type: 'button',
          role: 'tab',
          'aria-selected': String(on),
          dataset: { round: String(tab.n) },
          text: `${tp('docs.round_n', { n: tab.n })} · ${suffix}`,
        });
        btn.addEventListener('click', () => {
          const nextRound = tab.current ? null : tab.n;
          if (nextRound === state.selectedRound) return;
          state.selectedRound = nextRound;
          state.sig = '';
          read();
        });
        return btn;
      }),
      h('span', { class: 'trv-round-hint faint', text: hintText }),
    );
    // phones: the rounds scroll on one line, the shown one in sight
    const shownTab = roundTabsEl.querySelector('.trv-round-tab.on');
    if (state.mode === 'mobile' && shownTab) roundTabsEl.scrollLeft = Math.max(0, shownTab.offsetLeft - 12);
  }

  // secondary end-of-review menu (and general remark on phones), unfolded
  function setReviewMore(open) {
    local.reviewMore = open;
    reviewBarEl.classList.toggle('is-open', open);
    const b = reviewBarEl.querySelector('.trv-review-more');
    if (b) b.setAttribute('aria-expanded', String(open));
    const m = reviewBarEl.querySelector('.trv-review-menu');
    if (m) m.hidden = !open;
    syncBack();
  }
  function pendingFeedbackCount() {
    const genDraft = (local.reviewGenInput ? local.reviewGenInput.value : brs.lireDocument(docId)).trim() ? 1 : 0;
    return (state.passeChoix || 0) + (state.passeNotes || 0) + genDraft;
  }

  let reopeningThread = false;
  async function reopenThread(triggerBtn = null) {
    if (reopeningThread || local.threadState !== 'closed') return;
    reopeningThread = true;
    if (triggerBtn) triggerBtn.disabled = true;
    try {
      const updated = await api('POST', threadReopenPath(tid), { reason: tp('te.reopen_from_doc_reason') });
      if (state.demonte) return;
      local.threadState = (updated && updated.state) || 'open';
      if (thread) thread.state = local.threadState;
      if (onThread) {
        onThread(updated && updated.id ? updated : (thread ? { ...thread, state: local.threadState } : { id: tid, state: local.threadState }));
      }
      lineState.hidden = true;
      state.sig = '';
      local.actionsSig = '';
      state.sigCompo = '';
      setBanner();
      drawActions();
      drawReviewBar();
      draw(true);
    } catch (e) {
      if (triggerBtn && triggerBtn.isConnected) triggerBtn.disabled = false;
      actionError(e);
    } finally {
      reopeningThread = false;
    }
  }

  function drawReviewBar() {
    const d = state.doc;
    if (!d) {
      local.reviewMore = false;
      reviewBarEl.hidden = true;
      reviewBarEl.classList.remove('is-readonly', 'is-open');
      clear(reviewBarEl);
      local.reviewGenInput = null;
      return;
    }
    if (!canWrite()) {
      local.reviewMore = false;
      reviewBarEl.hidden = false;
      reviewBarEl.classList.add('is-readonly');
      reviewBarEl.classList.remove('is-open');
      local.reviewGenInput = null;
      const reason = readOnlyReasonFor(null);
      const filed = !!(state.humain && state.humain.state === 'filed');
      const roActions = [];
      if (local.threadState === 'closed') {
        const reopenBtn = h('button', {
          class: 'btn primary trv-review-reopen',
          type: 'button',
          text: tp('te.reopen_thread_short'),
          title: tp('te.reopen_to_comment'),
        });
        reopenBtn.addEventListener('click', () => reopenThread(reopenBtn));
        roActions.push(reopenBtn);
      }
      if (isPastRound()) {
        const latestBtn = h('button', {
          class: 'btn trv-review-latest',
          type: 'button',
          text: tp('te.review_back_latest'),
        });
        latestBtn.addEventListener('click', () => {
          state.selectedRound = null;
          state.sig = '';
          read();
        });
        roActions.push(latestBtn);
      }
      if (d.archived_at && openThread()) {
        const restoreBtn = h('button', {
          class: 'btn trv-review-restore',
          type: 'button',
          text: tp('de.restore'),
        });
        restoreBtn.addEventListener('click', () => archiveAction('restore'));
        roActions.push(restoreBtn);
      }
      if (!d.archived_at && !filed) {
        const dismissBtn = h('button', {
          class: 'btn trv-review-dismiss',
          type: 'button',
          text: tp('docs.dismiss'),
          title: tp('te.file_tip_short'),
        });
        dismissBtn.addEventListener('click', () => listAction('file'));
        roActions.push(dismissBtn);
      }
      appendAll(clear(reviewBarEl), [
        h('div', { class: 'trv-review-ro-reason', role: 'status', text: reason }),
        roActions.length ? h('div', { class: 'trv-review-actions' }, ...roActions) : null,
      ]);
      return;
    }
    reviewBarEl.hidden = false;
    reviewBarEl.classList.remove('is-readonly');
    const b = summary(state.blocs, choice());
    const remCount = (state.remarques && state.remarques.length)
      || (state.blocs || []).reduce((acc, x) => acc + ((x && x.remarks && x.remarks.length) || 0), 0);
    const isReadOnlyKindDoc = isNatureReading();
    const barLabels = reviewBarLabels(d);
    const countText = isReadOnlyKindDoc
      ? (remCount > 0 ? tn('docs.remarks', remCount) : words().Nom)
      : `${b.tranches} / ${b.total}`;
    const progBar = isReadOnlyKindDoc ? null : h('div', { class: 'trv-review-prog', role: 'img', 'aria-label': tp('te.decided_of', { n: b.tranches, m: b.total }) },
      b.parts.map((p) => h('i', { class: p.classe, style: `width:${p.pct}%` })));
    const prevVal = local.reviewGenInput ? local.reviewGenInput.value : brs.lireDocument(docId);
    const prevFocused = local.reviewGenInput && document.activeElement === local.reviewGenInput;
    const genInput = h('input', {
      class: 'trv-review-gen',
      type: 'text',
      value: prevVal,
      placeholder: barLabels.placeholder,
      'aria-label': barLabels.ariaLabel,
    });
    local.reviewGenInput = genInput;
    const pendingN = pendingFeedbackCount();
    const endBar = reviewBarEndActions(d, { pendingCount: pendingN, layout: state.mode });
    const finishBtn = h('button', {
      class: 'btn primary sends-agent trv-review-finish',
      type: 'button',
      text: endBar.primary.label,
      title: endBar.primary.title,
    });
    genInput.addEventListener('input', () => {
      brs.garderDocument(docId, genInput.value);
      finishBtn.textContent = reviewBarPrimaryLabel(endBar.primary.baseLabel, pendingFeedbackCount());
    });
    genInput.addEventListener('keydown', (ev) => {
      if (ev.key === 'Enter' && !ev.shiftKey) {
        ev.preventDefault();
        setReviewMore(false);
        exitPast(endBar.primary.action);
      }
    });
    finishBtn.addEventListener('click', () => {
      setReviewMore(false);
      exitPast(endBar.primary.action);
    });

    const secondaryBtns = endBar.secondaryMenu.items.map((item) => {
      const btn = h('button', {
        class: `btn sends-agent trv-review-menu-item ${item.className}`,
        type: 'button',
        role: 'menuitem',
        text: item.label,
        title: item.title,
      });
      btn.addEventListener('click', () => {
        setReviewMore(false);
        exitPast(item.action);
      });
      return btn;
    });
    const secondaryMenuEl = h('div', {
      class: 'trv-review-menu',
      role: 'menu',
      hidden: !local.reviewMore,
    }, ...secondaryBtns);

    // wide and phone: the line keeps the secondary menu trigger and the main "Send and file away" button
    const moreBtn = h('button', {
      class: 'btn trv-review-more',
      type: 'button',
      text: endBar.secondaryMenu.label,
      title: endBar.secondaryMenu.title,
      'aria-haspopup': 'menu',
      'aria-expanded': String(local.reviewMore),
    });
    moreBtn.addEventListener('click', (ev) => {
      ev.stopPropagation();
      setReviewMore(!local.reviewMore);
    });

    reviewBarEl.classList.toggle('is-open', local.reviewMore);
    clear(reviewBarEl).append(
      h('div', { class: 'trv-review-meta' },
        h('span', { class: 'trv-review-count', text: countText }),
        progBar),
      genInput,
      secondaryMenuEl,
      h('div', { class: 'trv-review-actions' }, moreBtn, finishBtn),
    );
    if (prevFocused) genInput.focus({ preventScroll: true });
  }

  return { drawRoundTabs, setReviewMore, reopenThread, drawReviewBar };
}
