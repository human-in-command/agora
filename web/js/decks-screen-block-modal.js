// typecheck-ceiling: 1
/*
 * Odea v2 — the user's interface, decks-screen-block-modal.js:
 * the block opened over the deck screen on a phone or from a card: the view switch, the selection bar over a passage, and the block modal with its remarks, decision and sources.
 *
 * Native ES module, no build tool; entry point and loading rules: decks-screen.js.
 */

import { clear, h, when } from './core.js';
import { authorName, renderText, renderInline, renderMermaid } from './messages.js';
import { imageFrame } from './attachments.js';
import { asksDecision, remarkAuthor, sendClears, followDraft, panelContents, fileOf, classifyDeckAttachment } from './decks-pure.js';
import { tp } from './i18n-pure.js';
import { IDENTITY_HUMAN, abbreviate, shortName } from './decks-screen-shared.js';

/** the block opened over the deck screen on a phone or from a card: the view switch, the selection bar over a passage, and the block modal with its remarks, decision and sources. */
export function createDeckBlockModal({
  state, stack, openSheet, actionsM, selBar, selQ, bModal, block, visible, tid, blockBody, passageQuote, canWrite, brs, sendRemark, draw, showRefusal, readOnlyReasonFor, readOnlyCauseFor, reopenThread, decision, panelOf,
}) {
  // -- phones: touching a passage or its marker opens the sheet; a selection, the "Comment"
  // bar
  function openView(view) {
    state.feuilleVue = view;
    for (const x of stack.querySelectorAll('mark.trv-pas')) x.classList.toggle('actif', x.dataset.p === view);
    openSheet(true);
  }

  function showBar(sel) {
    state.selection = sel;
    // the single view redraws the phone actions: the bar comes back with a selection
    if (sel && !actionsM.contains(selBar)) actionsM.prepend(selBar);
    if (sel) selQ.textContent = `« ${abbreviate(sel.ancre.quote, 90)} »`;
    selBar.hidden = !sel;
    const d = actionsM.querySelector('.trv-m-disc');
    if (d) d.hidden = !!sel;
  }

  function closeBlockModal() {
    state.modalBloc = null;
    bModal.hidden = true;
    clear(bModal);
  }

  function renderBlockModal() {
    const id = state.modalBloc;
    if (id === null) { closeBlockModal(); return; }
    const b = block(id);
    if (!b) { closeBlockModal(); return; }
    const cards = (visible().cartes || []).flatMap(panelContents);
    const idx = cards.findIndex((x) => x.id === id);
    const prevId = idx > 0 ? cards[idx - 1].id : null;
    const nextId = idx >= 0 && idx < cards.length - 1 ? cards[idx + 1].id : null;

    const btnPrev = h('button', { class: 'btn small', type: 'button', disabled: prevId === null, title: 'Bloc précédent (←)', text: '←' });
    if (prevId !== null) btnPrev.addEventListener('click', () => openBlockModal(prevId));
    const btnNext = h('button', { class: 'btn small', type: 'button', disabled: nextId === null, title: 'Bloc suivant (→)', text: '→' });
    if (nextId !== null) btnNext.addEventListener('click', () => openBlockModal(nextId));
    const btnClose = h('button', { class: 'btn small', type: 'button', title: 'Fermer (Échap)', 'aria-label': 'Fermer', text: '✕' });
    btnClose.addEventListener('click', () => closeBlockModal());

    const capTitle = (b.caption || (b.attachment && b.attachment.name) || shortName(b) || `#${b.id}`).trim();
    const mHead = h('div', { class: 'trv-bmodal-head' },
      h('div', { class: 'trv-bmodal-title' },
        h('span', { class: 'trv-num', text: `#${b.id}` }),
        h('strong', { text: capTitle }),
        idx >= 0 ? h('span', { class: 'faint', text: `(${idx + 1} / ${cards.length})` }) : null),
      h('div', { class: 'trv-bmodal-nav' }, btnPrev, btnNext, btnClose));

    // Large block preview
    let mediaEl = null;
    if (b.type === 'attachment' && b.attachment && classifyDeckAttachment(b.attachment) === 'image') {
      const p = b.attachment;
      mediaEl = h('div', { class: 'trv-bmodal-img' },
        imageFrame(tid, fileOf(p), { taille: 'l' }));
    } else {
      mediaEl = h('div', { class: 'trv-bmodal-body' }, blockBody(b));
    }

    // Full discussion list
    const rs = b.remarks || [];
    const remList = h('div', { class: 'trv-bmodal-rs' },
      rs.length ? rs.map((r) => {
        const a = remarkAuthor(r);
        const human = !!a && a.agent_type === IDENTITY_HUMAN;
        const unsent = human && state.remarqueIdInitial !== null && r.id > state.remarqueIdInitial;
        return h('div', { class: `trv-bmodal-r${human ? ' humain' : ''}${unsent ? ' draft-unsent' : ''}` },
          h('div', { class: 'trv-rs-h' },
            h('b', { text: authorName(a) }),
            h('span', { class: 'faint', text: when(r.created_at || r.at) }),
            unsent ? h('span', { class: 'trv-draft-tag', text: 'brouillon · partira avec vos retours' }) : null),
          passageQuote(r.anchor, 300),
          h('div', { class: 'msg-body trv-rs-b' }, renderText(r.body || '')));
      }) : [h('p', { class: 'faint trv-bmodal-empty', text: 'Aucune remarque sur ce bloc.' })]);

    // Inline reply composer inside modal, or explicit read-only notice.
    let replyBox = null;
    if (canWrite() && !b.archived) {
      const ta = h('textarea', { class: 'trv-inline-ta', rows: '2', placeholder: tp('te.inline_ph', { id: b.id }),
        dataset: { bloc: String(b.id), f: `mta${b.id}` } });
      ta.value = brs.lire(b.id);
      followDraft(ta, (text) => brs.garder(b.id, text));
      const err = h('div', { class: 'cmp-stat', role: 'alert' });
      const ok = h('button', { class: 'btn small primary', type: 'button', text: tp('te.note_on_n', { id: b.id }) });
      ok.addEventListener('click', async () => {
        const text = ta.value.trim();
        if (!text) { ta.focus(); return; }
        ok.disabled = true;
        clear(err);
        try {
          await sendRemark(b.id, null, text, { auto_resume: asksDecision(b) });
          if (sendClears(text, brs.lire(b.id))) brs.garder(b.id, '');
          draw(true);
          renderBlockModal();
        } catch (e) {
          ok.disabled = false;
          showRefusal(err, e);
        }
      });
      ta.addEventListener('keydown', (ev) => {
        if (ev.key === 'Enter' && (ev.ctrlKey || ev.metaKey)) { ev.preventDefault(); ok.click(); }
      });
      replyBox = h('div', { class: 'trv-bmodal-reply' }, ta, h('div', { class: 'trv-inline-act' }, ok), err);
    } else {
      const roReason = readOnlyReasonFor(b);
      const roCause = readOnlyCauseFor(b);
      let reopenBtn = null;
      if (roCause === 'thread_closed') {
        reopenBtn = h('button', { class: 'btn small primary', type: 'button', text: tp('te.reopen_to_comment') });
        reopenBtn.addEventListener('click', () => reopenThread(reopenBtn));
      }
      replyBox = h('div', { class: 'trv-bmodal-ro', role: 'status' },
        h('span', { class: 'faint', text: roReason }),
        reopenBtn);
    }

    const panel = h('div', { class: 'trv-bmodal' },
      mHead,
      h('div', { class: 'trv-bmodal-grid' },
        h('div', { class: 'trv-bmodal-left' },
          mediaEl,
          b.type === 'attachment' && b.caption ? h('div', { class: 'trv-leg' }, renderInline(b.caption)) : null,
          decision(block(panelOf(id)) || b)),
        h('div', { class: 'trv-bmodal-right' },
          h('div', { class: 'trv-bmodal-rtitle', text: `Discussion (${rs.length})` }),
          remList,
          replyBox)));
    bModal.hidden = false;
    clear(bModal).append(panel);
    renderMermaid(panel);
  }

  function openBlockModal(id) {
    state.modalBloc = id;
    renderBlockModal();
  }

  return { openView, showBar, closeBlockModal, renderBlockModal, openBlockModal };
}
