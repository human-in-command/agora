/*
 * Odea v2 — the user's interface, decks-screen-remarks.js:
 * the discussion of a document in the deck screen: the list of remarks, the reading of a list, the composition of a remark on a card or a passage, and the focus of its input.
 *
 * Native ES module, no build tool; entry point and loading rules: decks-screen.js.
 */

import { api, clear, errorBox, h, when } from './core.js';
import { authorName, renderText } from './messages.js';
import { archivedDocumentMessage } from './documents-pure.js';
import { lengthWarning } from './composer.js';
import { ACK_MS, remarkPath, asksDecision, sendClears, followDraft, remarksLabel, remarkList, replaceBlock, mergeBlockRemark } from './decks-pure.js';
import { tp } from './i18n-pure.js';
import { quoteTooLong, messagesLabel, tooLongLabel, squeeze, remarkBody } from './decks-pure.js';
import { IDENTITY_HUMAN, abbreviate } from './decks-screen-shared.js';

/** the discussion of a document in the deck screen: the list of remarks, the reading of a list, the composition of a remark on a card or a passage, and the focus of its input. */
export function createDeckRemarks({
  state, sheet, openSheet, headRem, listRem, composition, reading, footerMargin, right, block, canWrite, threadCard, words, order, blockLink, passageQuote, readingNote, blockChip, pendingPassage, brs, docId, draw, tid, viewRemarkSent, read, sendRemark, showRefusal,
}) {
  // -- document discussion (right on desktop, sheet on phones)
  function drawRemarks() {
    if (state.mode === 'mobile') {
      if (!sheet.firstChild) {
        const closeF = h('button', { class: 'docv-b', type: 'button', 'aria-label': tp('te.close_disc'), text: '✕' });
        closeF.addEventListener('click', () => openSheet(false));
        sheet.append(h('div', { class: 'trv-sheet-h' }, headRem, closeF), listRem, composition);
      }
    } else if (reading()) {
      // the input on the whole document, at the foot of the margin
      if (composition.parentNode !== footerMargin) footerMargin.append(composition);
    } else if (headRem.parentNode !== right || composition.parentNode !== right) {
      right.append(headRem, listRem, composition);
    }
    const view = reading() && state.mode === 'mobile' ? `${state.feuilleVue}|${state.fils.map((f) => `${f.cle}:${f.etat}:${f.remarques.length}:${f.resolue ? 1 : 0}`).join(',')}` : '';
    const sigL = `${(state.remarques || []).map((r) => r.id).join(',')}|${state.remErreur ? 1 : 0}|${view}`;
    if (sigL !== state.sigRem) {
      state.sigRem = sigL;
      drawList();
    }
    const target = state.cible != null ? block(state.cible) : null;
    const sigC = `${state.cible}|${canWrite() ? 1 : 0}|${state.doc && state.doc.archived_at ? 1 : 0}|${target && target.archived ? 1 : 0}|${reading() && state.mode === 'mobile' ? state.feuilleVue : ''}`;
    if (sigC !== state.sigCompo) {
      state.sigCompo = sigC;
      drawComposition();
    }
  }

  /**
   * the sheet of a document to read, on phones: all cards in text order, that of a passage,
   * or the passage being commented.
   */
  function drawListReading() {
    const rs = state.remarques || [];
    const view = state.feuilleVue;
    if (view === 'neuve' && state.neuve) {
      headRem.append(h('span', { class: 'trv-kicker', text: tp('tm.on_passage') }));
      listRem.append(h('div', { class: 'trv-pc-quoted', text: `« ${abbreviate(state.neuve.ancre.citation, 300)} »` }));
      if (quoteTooLong(state.neuve.ancre)) listRem.append(h('p', { class: 'trv-pc-too-many', role: 'alert', text: tooLongLabel() }));
      return;
    }
    const f = view !== 'tout' ? state.fils.find((x) => x.cle === view) : null;
    if (f) {
      headRem.append(h('span', { class: 'trv-kicker', text: tp((f.etat === 'modified' || f.etat === 'modifie') ? 'trv.passage_mod' : 'tm.on_passage') }),
        h('span', { class: 'faint', text: messagesLabel(f.remarques.length) }));
      listRem.append(threadCard(f, true));
      listRem.scrollTop = 0;
      return;
    }
    headRem.append(h('span', { class: 'trv-kicker', text: tp('docs.remarks_title') }), h('span', { class: 'faint', text: remarksLabel(rs.length) }));
    if (state.remErreur && !rs.length) { listRem.appendChild(errorBox(state.remErreur)); return; }
    if (!rs.length) {
      listRem.appendChild(h('p', { class: 'faint trv-empty', text: tp('te.empty_sheet', { le: words().le }) }));
      return;
    }
    listRem.append(...order(state.fils).map((x) => threadCard(x, true)));
    listRem.scrollTop = 0;
  }

  function drawList() {
    const listScroll = listRem.scrollTop;
    const inBottom = !listRem.childElementCount || listScroll + listRem.clientHeight >= listRem.scrollHeight - 24;
    clear(headRem);
    clear(listRem);
    if (reading() && state.mode === 'mobile') { drawListReading(); return; }
    const rs = state.remarques || [];
    headRem.append(h('span', { class: 'trv-kicker', text: tp('te.discussion') }),
      h('span', { class: 'faint', text: remarksLabel(rs.length) }));
    if (state.remErreur && !rs.length) {
      listRem.appendChild(errorBox(state.remErreur));
      return;
    }
    if (!rs.length) {
      listRem.appendChild(h('p', { class: 'faint trv-empty', text: tp('te.empty_disc', { ce: words().ce }) }));
      return;
    }
    for (const r of rs) {
      const human = r.author && r.author.agent_type === IDENTITY_HUMAN;
      listRem.appendChild(h('div', { class: `trv-r${human ? ' humain' : ''}` },
        h('div', { class: 'trv-r-h' }, h('b', { text: authorName(r.author) }),
          h('span', { class: 'faint', text: when(r.created_at) })),
        r.block != null ? blockLink(r.block) : null,
        passageQuote(r.anchor, 300),
        h('div', { class: 'msg-body trv-r-b' }, renderText(r.body))));
    }
    // the discussion only follows the bottom if one was there, at first render or for one's
    // own remark
    // one's own: only when it has just arrived (the list grew), not at each redraw
    const grown = rs.length > state.nListe;
    state.nListe = rs.length;
    const mine = grown && rs[rs.length - 1].author && rs[rs.length - 1].author.agent_type === IDENTITY_HUMAN;
    listRem.scrollTop = inBottom || mine ? listRem.scrollHeight : listScroll;
  }

  function drawComposition() {
    clear(composition);
    const target = state.cible != null ? block(state.cible) : null;
    if (state.cible != null && !target) state.cible = null;
    const b = state.cible != null ? block(state.cible) : null;
    if (!canWrite()) {
      composition.appendChild(h('div', { class: 'faint trv-dec-note', text: readingNote() }));
      return;
    }
    const crossing = reading() && state.mode === 'mobile' ? sheetPassage() : null;
    if (crossing) { composition.appendChild(passageInput(crossing)); return; }
    if (b && b.archived) {
      composition.append(blockChip(b), h('div', { class: 'faint trv-dec-note', text: tp('te.block_arch_no_rem') }));
      return;
    }
    const onBlock = !!b;
    const passage = onBlock ? pendingPassage(b.id) : null;
    const ta = h('textarea', { class: 'cmp-text trv-composition-text', rows: '2',
      placeholder: onBlock ? tp('te.rem_block_ph', { id: b.id }) : tp('te.rem_doc_ph', { ce: words().ce }),
      'aria-label': onBlock ? tp('te.rem_block_aria', { id: b.id }) : tp('te.rem_doc_aria', { le: words().le }) });
    ta.value = onBlock ? brs.lire(b.id) : brs.lireDocument(docId);
    followDraft(ta, (text) => {
      if (onBlock) {
        const before = brs.a(b.id);
        brs.garder(b.id, text);
        if (before !== brs.a(b.id)) draw();
      } else brs.garderDocument(docId, text);
    });
    const warning = lengthWarning(ta);
    const error = h('div', { class: 'cmp-stat', role: 'alert' });
    const hint = h('span', { class: 'faint', text: tp('te.quiet_zero') });
    const ack = h('span', { class: 'doc-rem-ok trv-ack', role: 'status', hidden: true });
    let ackTimer = null;
    const showAck = (text) => {
      clearTimeout(ackTimer);
      ack.textContent = text;
      ack.hidden = !text;
      hint.hidden = !!text;
      if (text) ackTimer = setTimeout(() => showAck(''), ACK_MS);
    };
    const send = h('button', { class: 'btn primary', type: 'button', text: tp('te.note_btn') });
    send.addEventListener('click', async () => {
      const text = ta.value.trim();
      if (!text) { ta.focus(); return; }
      send.disabled = true;
      clear(error);
      showAck('');
      try {
        const r = await api('POST', remarkPath(tid, docId, onBlock ? b.id : null),
          remarkBody(text, passage ? passage.ancre : null, { silent: true, auto_resume: onBlock && asksDecision(b) }));
        if (passage && state.passageCarte === passage) state.passageCarte = null;
        if (onBlock) {
          if (sendClears(text, brs.lire(b.id))) {
            brs.garder(b.id, '');
            if (ta.isConnected) ta.value = '';
          }
          const x = block(b.id);
          const updated = mergeBlockRemark(x, r.block || null, r.remark);
          if (updated) state.blocs = replaceBlock(state.blocs, updated);
        } else if (sendClears(text, brs.lireDocument(docId))) {
          brs.garderDocument(docId, '');
          if (ta.isConnected) ta.value = '';
        }
        warning.maj();
        const freshOne = r.remark ? remarkList(r.remark) : null;
        if (freshOne) state.remarques = [...(state.remarques || []), freshOne];
        state.passeNotes = (state.passeNotes || 0) + 1;
        showAck(tp('te.noted_pass'));
        draw();
        // the card of the remark sent from here, visible wherever the reading is
        // (voirRemarqueEnvoyee).
        if (freshOne) viewRemarkSent(freshOne);
      } catch (e) {
        const light = archivedDocumentMessage(e, words());
        error.appendChild(light
          ? h('div', { class: 'error-line', role: 'alert', text: light }) : errorBox(e));
        if (light) read();
      } finally {
        send.disabled = false;
        if (ta.isConnected) ta.focus({ preventScroll: true });
      }
    });
    ta.addEventListener('keydown', (ev) => {
      if (ev.key === 'Enter' && (ev.ctrlKey || ev.metaKey)) { ev.preventDefault(); send.click(); }
    });
    composition.append(...[onBlock ? blockChip(b) : null, passageQuote(passage && passage.ancre, 300),
      h('div', { class: 'trv-composition-c' }, ta, warning,
        h('div', { class: 'trv-composition-b' }, hint, ack, send)), error].filter(Boolean));
  }

  /** the passage the sheet input targets (phones): the one being commented, or the one being
     read. */
  function sheetPassage() {
    if (state.feuilleVue === 'neuve') return state.neuve ? { bloc: state.neuve.bloc, ancre: state.neuve.ancre, neuve: state.neuve } : null;
    const f = state.fils.find((x) => x.cle === state.feuilleVue);
    return f && f.genre === 'passage' ? { bloc: f.bloc, ancre: f.ancre, cle: f.cle } : null;
  }
  /** The input of the sheet on a passage: the first remark, or a reply (same anchor). */
  function passageInput(p) {
    const tooMany = quoteTooLong(p.ancre);
    const ta = h('textarea', { class: 'cmp-text trv-composition-text', rows: '2', placeholder: tp(p.neuve ? 'tm.new_ph' : 'tm.reply_dots'),
      'aria-label': tp(p.neuve ? 'tm.new_aria' : 'tm.reply_aria') });
    ta.value = p.neuve ? p.neuve.texte : (state.reponses.get(p.cle) || '');
    ta.addEventListener('input', () => { if (p.neuve) p.neuve.texte = ta.value; else state.reponses.set(p.cle, ta.value); });
    const error = h('div', { class: 'cmp-stat', role: 'alert' });
    const send = h('button', { class: 'btn primary', type: 'button', text: tp(p.neuve ? 'tm.comment_btn' : 'tm.reply_btn'), disabled: tooMany });
    send.addEventListener('click', async () => {
      const text = ta.value.trim();
      if (!text || tooMany) { ta.focus(); return; }
      send.disabled = true;
      clear(error);
      try {
        await sendRemark(p.bloc, p.ancre, text);
        if (p.neuve) { if (state.neuve === p.neuve) state.neuve = null; } else state.reponses.delete(p.cle);
        state.feuilleVue = `p${p.bloc}|${squeeze(p.ancre.quote).t}`;
        state.sigRem = '';
        state.sigCompo = '';
        draw();
      } catch (e) {
        send.disabled = false;
        showRefusal(error, e);
      }
    });
    ta.addEventListener('keydown', (ev) => {
      if (ev.key === 'Enter' && (ev.ctrlKey || ev.metaKey)) { ev.preventDefault(); send.click(); }
    });
    return h('div', { class: 'trv-composition-p' }, h('div', { class: 'trv-composition-c' }, ta,
      h('div', { class: 'trv-composition-b' }, h('span', { class: tooMany ? 'trv-pc-too-many' : 'faint', text: tooMany ? tooLongLabel() : tp('te.wakes_author_only') }), send)),
    error);
  }

  function focusInput() {
    const ta = composition.querySelector('textarea');
    if (ta) ta.focus({ preventScroll: false });
  }

  return { drawRemarks, focusInput };
}
