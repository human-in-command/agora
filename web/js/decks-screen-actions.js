/*
 * Odea v2 — the user's interface, decks-screen-actions.js:
 * the actions of a document in the deck screen: detach, archive, pin, the human's own list and what they do with it (past version, reclassify, next in the list), and the action bar.
 *
 * Native ES module, no build tool; entry point and loading rules: decks-screen.js.
 */

import { api, clear, errorBox, h, navigate } from './core.js';
import { pageCategory, archivePath, audiencePath, pinPath, detachPath, listPath, archivedDocumentMessage, nextInList } from './documents-pure.js';
import { recordPinDocument, recordStateDocument } from './documents.js';
import { layerPath } from './documents-screen-pure.js';
import { doneForm } from './decks-pure.js';
import { tp } from './i18n-pure.js';
import { documentFeedbackPath, pastLabel } from './decks-pure.js';
import { IDENTITY_HUMAN, ic } from './decks-screen-shared.js';

/** the actions of a document in the deck screen: detach, archive, pin, the human's own list and what they do with it (past version, reclassify, next in the list), and the action bar. */
export function createDeckActions({
  tid, docId, state, back, read, words, lineState, setBanner, signalDoc, draw, drawMenu, local, brs, sendRemark, afterBack, box, canWrite, pinB, docActions,
}) {
  async function detachAction(targetTid = null) {
    try {
      const body = targetTid ? { target_thread_id: targetTid } : {};
      await api('POST', detachPath(tid, docId), body);
      if (state.demonte) return;
      state.menu = false;
      if (!targetTid || targetTid === tid) {
        if (typeof back === 'function') back();
        else navigate(`/threads/${tid}`);
        return;
      }
      state.sig = '';
      read();
    } catch (e) {
      actionError(e);
    }
  }

  function actionError(e) {
    const light = archivedDocumentMessage(e, words());
    lineState.hidden = false;
    clear(lineState).appendChild(light
      ? h('div', { class: 'error-line', role: 'alert', text: light }) : errorBox(e));
  }

  /** Archive for everyone, or restore. */
  async function archiveAction(action) {
    try {
      const update = await api('POST', archivePath(tid, 'travail', docId, action));
      if (state.demonte) return;
      if (update && update.id) state.doc = { ...state.doc, ...update, blocks: (update.blocks && update.blocks.length) ? update.blocks : state.blocs };
      state.menu = false;
      state.sig = '';
      setBanner();
      signalDoc();
      drawActions();
      draw(true);
    } catch (e) {
      actionError(e);
    }
  }

  /**
   * pin or unpin this document/deck in 1 click (direct toggle according to the active
   * state).
   */
  async function togglePin() {
    if (state.geste || !state.doc || state.doc.archived_at) return;
    state.geste = true;
    const action = state.doc.pinned_at ? 'unpin' : 'pin';
    try {
      const update = await api('POST', pinPath(tid, 'travail', docId, action));
      state.geste = false;
      if (state.demonte) return;
      const pin = update && 'pinned_at' in update ? update.pinned_at : (action === 'pin' ? new Date().toISOString() : null);
      const byPin = update && 'pinned_by' in update ? update.pinned_by : null;
      state.doc = { ...state.doc, pinned_at: pin, pinned_by: byPin };
      recordPinDocument(tid, docId, pin, byPin);
      clear(lineState);
      lineState.hidden = true;
      signalDoc();
      drawActions();
      if (state.menu) drawMenu();
    } catch (e) {
      state.geste = false;
      if (!state.demonte) actionError(e);
    }
  }

  // -- what the human does with it
  // -----------------------------------------------------------

  /**
   * The document changes state in the human's list: the page, the breadcrumb and the thread
   * card show it right away.
   */
  function setHuman(change) {
    const le = change.state === 'filed' ? new Date().toISOString() : null;
    state.humain = { ...(state.humain || {}), comment: null, filed_at: le, ...change };
    state.humainT = Date.now();
    recordStateDocument(tid, docId, change);
    clear(lineState);
    lineState.hidden = true;
    setBanner();
    signalDoc();
    drawActions();
  }

  /**
   * An action on the human's list, for this document alone (POST /api/v3/ui/documents/…):
   * `file` (the author will learn "read": the page is open), `unfile` (Put back in my
   * list), `new`.
   */
  async function listAction(action) {
    if (state.geste) return;
    state.geste = true;
    try {
      await api('POST', listPath(action), { ids: [docId] });
    } catch (e) {
      state.geste = false;
      if (!state.demonte) actionError(e);
      return;
    }
    state.geste = false;
    if (state.demonte) return;
    state.menu = false;
    drawMenu();
    setHuman(action === 'file' ? { state: 'filed', comment: 'read' } : { state: action === 'new' ? 'new' : 'open' });
    if (action === 'file') updateNext();
  }

  /**
   * Unified bottom-bar exits:
   * - `send`: sends general draft (if any) + pending feedback, wakes agent once, closes deck
   *   and returns where the human came from (NOT filed: the agent's next round shows in it).
   * - `validate`: sends general draft (if any) + settled signal, files the deck, and returns.
   * - `discuss`: sends general draft/feedback if any (NOT filed either), and opens the thread
   *   with the composer prefilled "À propos de « <title> » : ".
   * Only `validate` ("I'm done, file it") files the deck (#123).
   */
  async function exitPast(action) {
    if (state.geste) return;
    state.geste = true;
    try {
      const genText = (local.reviewGenInput ? local.reviewGenInput.value : brs.lireDocument(docId)).trim();
      if (genText) {
        await sendRemark(null, null, genText);
        brs.garderDocument(docId, '');
        if (local.reviewGenInput) local.reviewGenInput.value = '';
      }
      const apiAction = action === 'discuss' ? 'send' : action;
      const hasPending = (state.passeChoix || 0) + (state.passeNotes || 0) > 0;
      if (apiAction !== 'send' || hasPending || action === 'send') {
        const body = { action: apiAction };
        if (state.remarqueIdInitial !== null) body.since_remark_id = state.remarqueIdInitial;
        await api('POST', documentFeedbackPath(tid, docId), body);
      }
    } catch (e) {
      state.geste = false;
      if (!state.demonte) actionError(e);
      return;
    }
    state.geste = false;
    if (state.demonte) return;
    const cat = pageCategory(state.doc);
    if (state.doc) {
      state.doc = { ...state.doc, state: 'reviewed', reviewed_at: new Date().toISOString() };
      signalDoc();
    }
    state.passeChoix = 0;
    state.passeNotes = 0;
    state.feedbackSent = true;
    const allIds = [
      ...(state.remarques || []).map((r) => r.id),
      ...(state.blocs || []).flatMap((b) => (b.remarks || []).map((r) => r.id)),
    ].filter((n) => Number.isFinite(n));
    if (allIds.length) state.remarqueIdInitial = Math.max(...allIds);

    if (action === 'discuss') {
      setHuman({ state: 'open' });
      const titleText = (state.doc && state.doc.title) ? state.doc.title : `#${docId}`;
      try { sessionStorage.setItem(`odea.prefill.${tid}`, `À propos de « ${titleText} » : `); } catch (e) {}
      afterBack(() => navigate(`/threads/${tid}`));
      return;
    }
    if (action === 'send') {
      // Close the deck and return to where the human came from (NOT filed).
      back();
      return;
    }
    // `validate`: file and return (or go to next).
    setHuman({ state: 'filed', comment: cat === 'trancher' ? 'decided' : 'read' });
    back();
  }

  /**
   * "It's for me" / "It's a note between agents": the author receives a one-line sign.
   */
  async function reclassify(audience) {
    if (state.geste) return;
    state.geste = true;
    try {
      await api('POST', audiencePath(tid, docId), { audience });
    } catch (e) {
      state.geste = false;
      if (!state.demonte) actionError(e);
      return;
    }
    state.geste = false;
    if (state.demonte) return;
    state.doc = { ...state.doc, audience };
    state.menu = false;
    drawMenu();
    recordStateDocument(tid, docId, { audience });
    signalDoc();
    drawActions();
    updateNext();
  }

  /** "For me" (GET /api/v3/ui/documents?view=for_me), for "Next ›". */
  function readForMe() {
    return api('GET', '/api/v3/ui/documents?view=for_me&limit=200').then((r) => (r && r.items) || [], () => null);
  }

  /**
   * The next one of "For me" after this document: the known list keeps order once the
   * document is filed (`suivantDeListe`).
   */
  async function updateNext() {
    if (pageCategory(state.doc) !== 'pour_toi') return;
    const after = await readForMe();
    if (state.demonte || !after) return;
    state.suivant = nextInList(state.liste || after, after, `${tid}:${docId}`);
    state.liste = after;
    drawActions();
  }

  function goNext() {
    const s = state.suivant;
    if (s) navigate(layerPath(s.thread_id, `t${s.id}`));
  }

  /**
   * "Archive for everyone…" is confirmed on screen: it leaves everyone's lists, agents
   * included.
   */
  function confirmArchiver() {
    state.menu = false;
    drawMenu();
    const yes = h('button', { class: 'btn danger', type: 'button', text: tp('docs.archive_all') });
    const no = h('button', { class: 'btn', type: 'button', text: tp('common.cancel') });
    const close = () => { box.hidden = true; clear(box); };
    no.addEventListener('click', close);
    yes.addEventListener('click', () => { close(); archiveAction('archive'); });
    clear(box).append(h('div', { class: 'trv-leave-c', role: 'alertdialog', 'aria-modal': 'true',
      'aria-labelledby': 'trv-arch-q' },
    h('p', { class: 'trv-leave-q', id: 'trv-arch-q', text: tp('te.arch_confirm_q', { ce: words().ce }) }),
    h('p', { class: 'faint', text: tp('te.arch_confirm_d') }),
    h('div', { class: 'trv-leave-b' }, no, yes)));
    box.hidden = false;
    no.focus();
  }

  /**
   * The action bar. On phones, the main action alone; the others go into the ⋯ menu. Redrawn
   * only if what it shows changes.
   */
  function drawActions() {
    const d = state.doc;
    const cat = pageCategory(d);
    const filed = !!(state.humain && state.humain.state === 'filed');
    const tel = state.mode === 'mobile';
    const f = d && cat === 'trancher' ? doneForm(d, state.blocs) : null;
    const s = state.suivant;
    const past = pastLabel(state.passeChoix, state.passeNotes);
    const aFeedback = (state.passeChoix + state.passeNotes) > 0
      || (state.blocs || []).some((b) => !b.archived && (b.status === 'to_redo' || ((b.remarks || []).some((r) => !r.resolved_at && r.by && r.by.agent_type === IDENTITY_HUMAN))));
    const sig = [d ? 1 : 0, d && d.archived_at ? 1 : 0, d && d.pinned_at ? 1 : 0, cat, filed ? 1 : 0, tel ? 1 : 0, f ? `${f.forme}${f.reste}` : '',
      s ? `${s.thread_id}:${s.id}` : '', canWrite() ? 1 : 0, past, aFeedback ? 1 : 0].join('|');
    if (sig === local.actionsSig) return;
    local.actionsSig = sig;
    const out = [];
    const button = (text, cssClass, help, run, icon) => {
      const b = h('button', { class: `btn${cssClass ? ` ${cssClass}` : ''}`, type: 'button', title: help },
        icon ? ic(icon) : null, h('span', { text: text }));
      b.addEventListener('click', run);
      return b;
    };
    // Clean header: no duplicate "Valider & Ranger" button, no "gardé au calme" pill,
    // and Pin lives in the ⋯ menu. Keep only "C'est pour moi" (agent notes), "Ranger"
    // when read-only, and "Suivant ›" when applicable.
    pinB.hidden = true;
    if (d && !d.archived_at) {
      if (cat === 'note' && !filed) {
        out.push(button(tp('dt.is_for_me'), '', tp('te.for_me_tip'),
          () => reclassify('human')));
      } else if (!canWrite() && !filed) {
        out.push(button(tp('docs.dismiss'), 'primary', tp('te.file_tip_short'), () => listAction('file'), 'ok'));
      }
    }
    if (s && cat === 'pour_toi' && (!tel || filed || (d && d.archived_at))) {
      out.push(button(tp('te.next_btn'), filed ? 'primary' : '', tp('te.next_tip', { titre: s.title }), goNext));
    }
    docActions.replaceChildren(...out);
    docActions.hidden = !out.length;
    if (state.menu) drawMenu();
  }

  return { detachAction, actionError, archiveAction, togglePin, listAction, exitPast, reclassify, updateNext, goNext, confirmArchiver, drawActions };
}
