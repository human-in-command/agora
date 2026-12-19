/*
 * Odea v2 — the user's interface, decks-screen-read.js:
 * the document of the deck screen as it is read: what is visible, the blocks and panels, the reading mode, the names, the help line, and the read of the document from the server with its banners.
 *
 * Native ES module, no build tool; entry point and loading rules: decks-screen.js.
 */

import { api, clear, errorBox, h, when } from './core.js';
import { rememberRefs, renderMermaid } from './messages.js';
import { originThreadInfo, attachedThreadsList, lineState as listState, archiveBannerLabel, filedBannerLabel, wordsOf } from './documents-pure.js';
import { setAffordanceScroll } from './documents.js';
import { remarkListPath, documentChoices, blockChoices, accounts, isContent, withPanels, isLiveSection, remarkList, sections, onlyNew, filteredView, phoneView } from './decks-pure.js';
import { tn, tp } from './i18n-pure.js';
import { isReadOnlyKind, threadBannerState } from './decks-pure.js';

/** the document of the deck screen as it is read: what is visible, the blocks and panels, the reading mode, the names, the help line, and the read of the document from the server with its banners. */
export function createDeckRead({
  state, backLine, draw, right, sheet, margin, mSom, help, SHORTCUTS, stack, center, tid, docId, onDocument, visitLine, hostName, lineState, drawRoundTabs, drawActions, drawReviewBar, readOnlyReasonFor, docBanner, local, reopenThread, archiveAction, listAction, detachAction,
}) {
  const visible = () => {
    if (!reading()) {
      const v = filteredView(aShow(), state.filtre, choice());
      return state.mode === 'mobile' ? phoneView(v) : v;
    }
    const blocks = state.blocs || [];
    return { filtre: 'tout', sections: sections(blocks, isLiveSection), cartes: blocks };
  };
  const ids = () => visible().cartes.map((b) => b.id);
  // what is new since the human's last feedback (`doc.retour`, deck to decide); `aShow`:
  // the blocks the view and its filters apply to
  const fresh = () => {
    const r = state.doc && state.doc.feedback;
    return r && r.new.length ? onlyNew(state.blocs, r.new) : [];
  };
  const aShow = () => (state.depuisRetour && accounts(fresh(), choice()).tout ? fresh() : state.blocs);
  let backSig = '';
  function drawBack() {
    const n = reading() ? 0 : accounts(fresh(), choice()).tout;
    const total = accounts(state.blocs, choice()).tout;
    const sig = n ? `${n}|${total}|${state.depuisRetour}|${state.doc.feedback.at}` : '';
    if (sig === backSig) return;
    backSig = sig;
    backLine.hidden = !n;
    if (!n) { clear(backLine); return; }
    const alone = !!state.depuisRetour;
    const b = h('button', { class: 'btn small', type: 'button', dataset: { f: 'depuis' },
      text: alone ? tp('trv.depuis_tout', { n: total }) : tp('trv.depuis_seuls') });
    b.addEventListener('click', () => { showSinceBack(!state.depuisRetour); draw(true); });
    clear(backLine).append(h('span', { text: tn(alone ? 'trv.depuis_on' : 'trv.depuis_off', n, { quand: when(state.doc.feedback.at) }) }), b);
  }
  function showSinceBack(yes) {
    state.depuisRetour = yes;
    state.filtre = 'tout';
    state.fin = false;
    state.sig = '';
  }
  const block = (id) => state.blocs.find((b) => b.id === id) || null;
  /** The block that opens the panel of block `id`: its card, its choices, its verdict. */
  const panelOf = (id) => { const b = block(id); return isContent(b) ? b.panel : id; };
  const isNatureReading = () => isReadOnlyKind(state.doc);
  // Single unified view: no Page / Board / Grid switch on desktop.
  const modeDoc = () => 'planche';
  const reading = () => false;
  /** The agent placed the panels itself: nothing is arranged, no size to pick. */
  const laidOut = () => !!(state.doc && state.doc.laid_out);
  const boardCols = () => laidOut() ? 1 : (state.imgSize === 's' ? 3 : state.imgSize === 'l' ? 1 : 2);
  // "assemblage" or "document", and their articles
  const words = () => wordsOf(state.doc);

  /** The names set at mount, before the document is read. */
  function setNames() {
    const m = words();
    right.setAttribute('aria-label', tp('te.disc_of', { du: m.du }));
    sheet.setAttribute('aria-label', tp('te.disc_of', { du: m.du }));
    margin.setAttribute('aria-label', tp('te.remarks_of', { du: m.du }));
    mSom.setAttribute('aria-label', tp('te.in_ce', { ce: m.ce }));
  }
  // the choices set by the agent, the default ones otherwise
  const choice = () => documentChoices(state.doc);
  // the grid stays accessible, and every document can switch Page / Board
  const grid = () => false;
  let modeHelp = '';
  function updateHelp() {
    // those of the panel being read: without choices, nothing to decide from the keyboard
    const b = block(state.courant);
    const ch = b ? blockChoices(b) : choice();
    const mode = reading() || !ch.length ? 'lire' : 'trancher';
    const sig = `${mode}|${grid() ? 1 : 0}|${ch.map((c) => c.cle).join(',')}`;
    if (sig === modeHelp) return;
    modeHelp = sig;
    clear(help).append(...SHORTCUTS[mode](ch, grid()).map(([k, t]) => h('span', { class: k === tp('te.key_space') ? 'tard' : null },
      ...k.split(' ').map((x) => h('kbd', { text: x })), t)));
  }
  function setReading() {
    const zone = reading() ? (state.mode === 'mobile' ? stack : center) : null;
    if (!zone) return;
    setAffordanceScroll(zone);
    renderMermaid().then(() => { if (!state.demonte) setAffordanceScroll(zone); });
    if (document.fonts) document.fonts.ready.then(() => { if (!state.demonte) setAffordanceScroll(zone); });
  }
  /**
   * Show `id` by the person's choice (click, J / K, gesture); a chosen heading gives way.
   */
  const setCurrent = (id) => { state.courant = id; state.garde = id; state.entete = null; };

  async function readRemarks() {
    const items = [];
    let after = null;
    for (let i = 0; i < 20; i++) {
      const q = new URLSearchParams({ limit: '200' });
      if (after) q.set('after', after);
      const page = await api('GET', `${remarkListPath(tid, docId)}?${q}`);
      if (page) rememberRefs(page.refs, (page.items || []).map((r) => r && r.body).filter(Boolean));
      for (const r of (page && page.items) || []) {
        const v = remarkList(r);
        if (v) items.push(v);
      }
      if (!page || !page.has_more || !page.next_cursor) break;
      after = page.next_cursor;
    }
    return items;
  }

  /** The breadcrumb follows the document and its state in the list. */
  function signalDoc() {
    if (onDocument && state.doc) onDocument({ ...state.doc, human_state: state.humain });
  }


  async function read() {
    const gone = Date.now();
    try {
      const qs = new URLSearchParams();
      if (state.archives) qs.set('archived', 'true');
      if (state.selectedRound !== null) qs.set('round', String(state.selectedRound));
      const qStr = qs.toString();
      const d = await api('GET', `/api/v3/threads/${tid}/decks/${docId}${qStr ? `?${qStr}` : ''}`);
      if (state.demonte) return;
      const deckTexts = [];
      for (const b of (d && d.blocks) || []) {
        if (b && b.content) deckTexts.push(b.content);
        for (const rm of (b && b.remarks) || []) if (rm && rm.body) deckTexts.push(rm.body);
      }
      for (const rm of (d && d.global_remarks) || []) if (rm && rm.body) deckTexts.push(rm.body);
      rememberRefs(d && d.refs, deckTexts);
      if (Array.isArray(d.rounds) && d.rounds.length) {
        state.allRounds = d.rounds;
        state.latestRound = Math.max(state.latestRound, d.round || 1, ...d.rounds.map((r) => Number(r.n) || 1));
      } else if (state.selectedRound === null && Number.isInteger(d.round) && d.round > 0) {
        state.latestRound = Math.max(state.latestRound, d.round);
      }
      // GET …/decks/{d} does not carry `seen_at`: the visit of this opening gives it.
      state.doc = state.vuLe ? { ...d, seen_at: state.vuLe } : d;
      state.blocs = withPanels(d.blocks || []);
      // decided only at opening; what arrives afterwards does not change the view
      if (state.depuisRetour === null) {
        state.depuisRetour = accounts(fresh(), choice()).tout > 0;
        if (state.depuisRetour) visitLine.hidden = true;
      }
      // the state in the human's list; an action done here after this read started wins.
      if (state.humainT < gone && d.human_state) { state.humain = listState({ human_state: d.human_state }); state.humainT = 0; }
      hostName.classList.toggle('lire', reading());
      setNames();
      signalDoc();
      updateHelp();
      lineState.hidden = true;
      setBanner();
      drawRoundTabs();
      drawActions();
      drawReviewBar();
    } catch (e) {
      if (state.demonte) return;
      if (!state.doc) { clear(lineState).appendChild(errorBox(e)); lineState.hidden = false; }
      return;
    }
    try {
      state.remarques = await readRemarks();
      if (state.remarqueIdInitial === null) {
        state.remarqueIdInitial = state.remarques.reduce((m, r) => Math.max(m, r.id || 0), 0);
      }
      state.remErreur = null;
    } catch (e) {
      if (state.demonte) return;
      state.remErreur = e;
    }
    draw();
  }

  function readingNote(b = null) {
    return readOnlyReasonFor(b);
  }

  /**
   * The top banner: closed/archived parent thread (with 1-click reopen when closed),
   * archived document ("Restore"), or filed on the human's side ("Put back in my list").
   */
  function setBanner() {
    clear(docBanner);
    const d = state.doc;
    const filed = state.humain && state.humain.state === 'filed';
    const tb = threadBannerState(local.threadState ? { state: local.threadState } : null);
    const banners = [];
    if (tb) {
      const reopenBtn = tb.canReopen
        ? h('button', { class: 'btn small primary trv-reopen-btn', type: 'button', text: tb.reopenLabel })
        : null;
      if (reopenBtn) reopenBtn.addEventListener('click', () => reopenThread(reopenBtn));
      banners.push(h('div', { class: `doc-archive doc-thread-ro doc-thread-${tb.state}`, role: 'status' },
        h('span', { text: tb.text }),
        reopenBtn ? h('span', { class: 'doc-archive-sep', 'aria-hidden': 'true', text: '—' }) : null,
        reopenBtn));
    }
    if (d && (d.archived_at || filed)) {
      const b = d.archived_at ? h('button', { class: 'btn small', type: 'button', text: tp('de.restore') })
        : h('button', { class: 'btn small', type: 'button', text: tp('dt.put_back'),
          title: tp('te.put_back_tip') });
      b.addEventListener('click', () => (d.archived_at ? archiveAction('restore') : listAction('unfile')));
      banners.push(h('div', { class: `doc-archive${d.archived_at ? '' : ' doc-filed'}`, role: 'status' },
        h('span', { text: d.archived_at ? archiveBannerLabel(d.archived_by, when(d.archived_at))
          : filedBannerLabel(state.humain, state.humain.filed_at ? when(state.humain.filed_at) : '') }),
        h('span', { class: 'doc-archive-sep', 'aria-hidden': 'true', text: '—' }),
        b));
    }
    const origin = originThreadInfo(d);
    if (origin) {
      const originLink = h('a', { href: origin.href, text: origin.label });
      const detachBtn = h('button', { class: 'btn small', type: 'button', text: tp('docs.detach_btn'), title: tp('docs.detach_tip') });
      detachBtn.addEventListener('click', () => detachAction(null));
      banners.push(h('div', { class: 'doc-archive doc-origin-bar', role: 'status' },
        originLink,
        origin.readonly ? h('span', { class: 'doc-sign ro', text: tp('docs.attached_readonly') }) : null,
        h('span', { class: 'doc-archive-sep', 'aria-hidden': 'true', text: '—' }),
        detachBtn));
    } else if (d) {
      const shared = attachedThreadsList(d);
      if (shared.length) {
        const items = [];
        for (const link of shared) {
          const subj = link.thread_subject ? ` ${link.thread_subject}` : '';
          const ro = link.access_mode === 'read' ? ` (${tp('docs.attached_readonly')})` : '';
          const revokeBtn = h('button', {
            class: 'btn small',
            type: 'button',
            text: tp('docs.detach_btn'),
            title: tp('docs.detach_target_tip', { id: link.thread_id }),
          });
          revokeBtn.addEventListener('click', () => detachAction(link.thread_id));
          items.push(h('span', { class: 'doc-shared-item' },
            h('a', { href: `/threads/${link.thread_id}`, text: `#${link.thread_id}${subj}${ro}` }),
            ' ',
            revokeBtn));
        }
        banners.push(h('div', { class: 'doc-archive doc-shared-bar', role: 'status' },
          h('span', { text: tp('docs.shared_in_label') }),
          ' ',
          ...items));
      }
    }
    docBanner.hidden = !banners.length;
    if (banners.length) docBanner.append(...banners);
  }

  /** Detach this document from the current thread (or revoke another attached thread from origin). */

  return { visible, ids, aShow, drawBack, block, panelOf, isNatureReading, modeDoc, reading, laidOut, boardCols, words, choice, grid, updateHelp, setReading, setCurrent, signalDoc, read, readingNote, setBanner };
}
