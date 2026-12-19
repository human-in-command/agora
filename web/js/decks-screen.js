/*
 * Odea v2 — the user's interface, decks-screen.js: a review deck with blocks in the
 * full-screen Documents view. The human decides block by block, in one action: Kept, To
 * redo, Discarded (the set button, touched again, puts back "to see"), and leaves a remark
 * that wakes the block's author alone.
 *
 * Desktop: on the left the summary (decided / total, counters) and the contents by section;
 * in the center the blocks, two neighboring attachments side by side; on the right the
 * document discussion and the composer. Shortcuts R, F, E, space (later), J / K, C, told by
 * the "?" button. Phones: one card per screen; a swipe turns to the next or previous one,
 * the buttons at the thumb decide.
 *
 * A text block starting with a Markdown title is a section heading, without buttons (until
 * sections exist). The status leaves with the version read: a 409 `version_perimee` rereads
 * the block and says why, without losing anything (the remark in progress stays in its
 * input). Pure rules: decks-pure.js. Colors: Halo theme variables (odea.css).
 *
 * A remark draft per block, kept until a successful send, whatever happens to the view
 * (status, filter leaving no block, other block, reread, refusal); the chosen block
 * (`garde`) is found again when the filter changes, and stays on the right, with its input,
 * when the filter hides it. Filters form a "Show" selector in the plural, distinct from
 * decision buttons; an empty filter says why and can be removed.
 *
 * Continuation (end-to-end test): drafts live for the life of the page, not of the mount;
 * Escape in an input leaves it without closing the document, and leaving with a draft
 * storage does not keep is confirmed on screen; a draft hidden by a filter is signaled ("Go
 * back to it"); the 409 keeps remarks and says so plainly; focus follows the decision (next
 * card) and stays in the input after sending; on phones, the gesture also starts from the
 * image (a tap enlarges it).
 *
 * A file is added directly to the document, without going through the thread: dragged onto
 * the block column (a drop zone shows on hover), pasted (Ctrl+V outside input) or chosen
 * through "Add a file…" ("…" menu, and the line at the bottom of blocks on desktop). Files
 * wait in a tray, each with its optional caption (the file name stands in: the interface
 * does not rework a block afterwards), then leave one by one; progress and each refusal are
 * said plainly, and each added block takes its place without reloading everything. Only on
 * an open thread.
 *
 * A "## title" block followed by real content is a titled card (decks-pure.isHeader); a
 * section heading is chosen with one click (on phones, the section title above the card) and
 * receives remarks, without status buttons: no document is left without a possible remark.
 *
 * Mounted in the thread layer (`sansRetour`, `barre`), the screen no longer places its
 * header. The title stays that of the breadcrumb; "Show", the filters and the "…" menu go
 * into `barre`.
 *
 * The right column is the document discussion (all remarks, chronological). The composer is
 * global; the "on block #N" chip attaches it to a block. A block commented by a human counts
 * as handled. The shortcut bar is no longer on screen: the keys remain, a "?" in the top bar
 * says them. An archived document is read, without input.
 *
 * On opening, a visit (POST, once). The response says what was new before; a line at the top
 * summarizes it. It does not designate blocks: none is marked "new". For every document; it
 * marks it "opened" without taking it out of the list; "I'm done" files it on the human's
 * side only.
 *
 * A click (block, status, bubble) no longer makes the scroll jump. Rendered images and
 * Markdown pass from one rendering to the next, and the focus following a mouse decision
 * does not scroll.
 *
 * "Page" layout: a document to read reads like a page: no inset frame or card around the
 * blocks, text over 760 px, the author said once at the top, a block's sheet on hover and
 * its remark in the right margin. The contents is titled "In this document" and lights up
 * the block being read on scrolling. On phones, the same page flows edge to edge, contents
 * as chips under the bar, discussion behind a button. A document to decide does not change.
 *
 * Decision buttons are the choices set by the agent (the document's `choix`, "Yes / No / I
 * don't know"…), Kept / To redo / Discarded without them. An agent's choice is neutral, with
 * its shortcut (1 to 6); the remark is always there. Filters, counters and bar follow the
 * same choices. On phones, they are written out above "Later" and the remark.
 *
 * A `section` block (title, description) reads as an intertitle and groups its blocks in "In
 * this document", foldable groups. A v65 server (the document carries `choix`) lets the
 * human file: "Add a section…", "Move…" a block or a section with its blocks, or drag a
 * contents line onto another (desktop).
 *
 * A PDF or archive shows as a preview card, an image as a thumbnail; a document to read puts
 * its neighboring images as a mosaic and neighboring files in pairs.
 *
 * On a v65 server (the block carries `propositions_ouvertes`), the human "Corrects…" a
 * block: the correction applies right away, signed by them, the author warned; a block
 * carrying an agent's proposal signals it, and opens it: its diff, "Accept", "Refuse".
 * "version N" opens the block history, which says the version from a proposal. Without v65,
 * none of these actions.
 *
 * A document to decide is seen as list or grid (toggle, key G, kept by the browser); a
 * document to read, as list only. In grid, the summary at the top, thumbnails with colored
 * status; the chosen thumbnail carries the choice buttons and the remark. Arrows follow
 * rows, Enter opens the block in the list. On phones: two columns, and "Decide the N to see"
 * switches to cards.
 *
 * A document to read is commented along the text. On desktop, the right column becomes the
 * margin: it scrolls with the page, each remark facing its passage (highlighted), remarks on
 * the whole document on top, their input at the bottom. A passage selected in a block shows
 * "Comment" (C); the remark leaves with its anchor (the quoted rendered text, a few words
 * around). Remarks on one passage follow in one card; a changed passage is no longer
 * highlighted, its card says so. A resolved card (v67, all its remarks) folds to one line,
 * without highlight, and can be reopened; without the field server side, neither "Resolve"
 * nor line. On phones: a marker after each passage, the bottom sheet, and "Comment" in a
 * bottom bar. A single-block document has its text titles as contents.
 */

import { api, clear, errorBox, h, when } from './core.js';
import { registerPoll } from './poll.js';
import { authorName, renderText } from './messages.js';
import { icon } from './attachments.js';
import { ACCEPT, readableSize, SIZE_MAX } from './attachments-pure.js';
import { whatsNewLabel, archivedDocumentMessage } from './documents-pure.js';
import { recordVisitDocument } from './documents.js';
import { lengthWarning } from './composer.js';
import { ACK_MS, remarkPath, blockChoices, asksDecision, conflict, sendClears, followDraft, isHeader, focusAfterDecision, mergeConflict, remarksLabel, choiceShortcut, fileable, remarkList, replaceBlock, mergeBlockUpdate, mergeBlockRemark, visitOnOpen, clickStatus, nextAfter, keyStroke, neighbor } from './decks-pure.js';
import { tp } from './i18n-pure.js';
import { proposable } from './decks-pure.js';
import { keepBoardColumns, gridNeighbor, keptView } from './decks-pure.js';
import { quoteTooLong, messagesLabel, tooLongLabel, squeeze, readOnlyCause, readOnlyReason, remarkBody } from './decks-pure.js';
import { mountMargin } from './decks-margin.js';
import { REREAD_MS, BUREAU_WIDTH, IDENTITY_HUMAN, abbreviate, ic, localStorage, pageDrafts, shortName } from './decks-screen-shared.js';
import { createUploadTray } from './decks-screen-upload.js';
import { createDeckDialogs } from './decks-screen-dialogs.js';
import { createCardPassages } from './decks-screen-card-passages.js';
import { createDeckGrid } from './decks-screen-grid.js';
import { createDeckMobile } from './decks-screen-mobile.js';
import { createDeckCard } from './decks-screen-card.js';
import { createDeckCardHead } from './decks-screen-card-head.js';
import { createDeckBlockModal } from './decks-screen-block-modal.js';
import { createDeckPage } from './decks-screen-page.js';
import { createDeckLeft } from './decks-screen-left.js';
import { createDeckDraw } from './decks-screen-draw.js';
import { createDeckActions } from './decks-screen-actions.js';
import { createDeckReview } from './decks-screen-review.js';
import { createDeckRead } from './decks-screen-read.js';
import { createDeckNav } from './decks-screen-nav.js';

/**
 * Mounts the screen of document `docId` of thread `tid` into `hote`. `fil`: the thread read
 * by the view (state, participants); `retour()` goes back to the document list.
 * `sansRetour`: mounted in the thread layer, the screen places neither its back button nor
 * its title: the layer's breadcrumb carries them. `barre`, if given, receives "Show", the
 * filters and the "…" menu. `surDocument(d)`: at each read, and when a decision changes
 * `a_voir`. `retour()` leads back to the thread (the unkept drafts question stays asked by
 * `quitter`). Returns { touche(ev) → true if the key is taken, demonter() }.
 */
export function mountWork(hostName, { tid, docId, fil: thread, retour: leaveScreen, sansRetour: withoutBack = false, barre: bar = null, surDocument: onDocument = null, surFil: onThread = null }) {
  // courant: the shown block; garde: the last chosen by the person (found again when the
  // filter changes, and stays on the right if hidden).
  const state = { doc: null, blocs: [], filtre: 'tout', archives: false, courant: null, garde: null, plusTard: new Set(),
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
    selectedRound: null, latestRound: 1, allRounds: [] };
  // the mutable locals shared by the functions below
  const local = { threadState: thread && thread.state ? thread.state : null, reviewGenInput: null, reviewMore: false, actionsSig: '', tracking: 0, upToTargeted: 0 };
  const openThread = () => local.threadState === 'open';
  const isPastRound = () => state.selectedRound !== null && state.latestRound > 1 && state.selectedRound < state.latestRound;
  // A wholly archived document or a historical round no longer receives writes.
  const canWrite = () => openThread() && !(state.doc && state.doc.archived_at) && !isPastRound();
  const readOnlyCauseFor = (b = null) => readOnlyCause({
    threadState: local.threadState || 'closed',
    doc: state.doc,
    isPastRound: isPastRound(),
    block: b,
  });
  const readOnlyReasonFor = (b = null) => readOnlyReason({
    threadState: local.threadState || 'closed',
    doc: state.doc,
    isPastRound: isPastRound(),
    block: b,
    selectedRound: state.selectedRound,
  });
  // add a section and move, only if the server can file (v65)
  const canFile = () => canWrite() && fileable(state.doc);
  const canCorrect = (b) => canWrite() && proposable(b) && !b.archived;
  /** A verdict can be set on this block. */
  const decidable = (b) => !!b && !isHeader(b) && blockChoices(b).length > 0;
  const brs = pageDrafts();

  // -- the top
  const backB = h('button', { class: 'docv-b trv-retour', type: 'button', 'aria-label': tp('te.back_list'),
    title: tp('te.back_list_esc') }, ic('retour'));
  backB.addEventListener('click', () => quit());
  const onTitle = h('small', { class: 'trv-overtitle' });
  const title = h('h2', { class: 'trv-title' });
  const segG = h('div', { class: 'trv-seg-g', role: 'group', 'aria-label': tp('te.show_blocks_aria') });
  const seg = h('div', { class: 'trv-seg' }, h('span', { class: 'trv-seg-l', 'aria-hidden': 'true', text: tp('te.show') }), segG);
  const bMenu = h('button', { class: 'docv-b trv-menu-b', type: 'button', 'aria-label': tp('de.more_options'), 'aria-expanded': 'false',
    title: tp('de.more_options') }, ic('points'));
  const menu = h('div', { class: 'trv-menu', hidden: true });
  bMenu.addEventListener('click', () => { state.menu = !state.menu; drawMenu(); });
  const helpB = h('button', { class: 'docv-b trv-help-b', type: 'button', 'aria-label': tp('te.shortcuts_aria'),
    'aria-expanded': 'false', title: tp('te.shortcuts'), text: '?' });
  const help = h('div', { class: 'trv-help', hidden: true, role: 'dialog', 'aria-label': tp('te.shortcuts') });
  // decision shortcuts follow the document choices
  const SHORTCUTS = {
    trancher: (ch, g) => [...ch.map((c, i) => [choiceShortcut(c, i, ch), c.libelle.toLowerCase()]),
      ...(g ? [['← → ↑ ↓', tp('te.sc_move')], ['⏎', tp('te.sc_open_list')]] : [[tp('te.key_space'), tp('te.sc_later')], ['J K', tp('te.sc_next_prev')]]),
      ['C', tp('te.sc_remark')], ['G', g ? tp('te.sc_list') : tp('te.sc_grid')]],
    lire: () => [['J K', tp('te.sc_next_prev')], ['C', tp('te.sc_remark')]],
  };
  function closeHelp() {
    state.aide = false;
    help.hidden = true;
    helpB.setAttribute('aria-expanded', 'false');
  }
  helpB.addEventListener('click', (ev) => {
    ev.stopPropagation();
    state.aide = !state.aide;
    help.hidden = !state.aide;
    helpB.setAttribute('aria-expanded', String(state.aide));
  });
  const onClickHelp = (ev) => {
    if (!state.aide) return;
    if (ev.target && ev.target.closest && ev.target.closest('.trv-help, .trv-help-b')) return;
    closeHelp();
  };
  document.addEventListener('click', onClickHelp);
  // the ⋯ menu of a block closes on click elsewhere
  const onClickMenuBlock = (ev) => {
    if (state.menuBloc === null) return;
    if (ev.target && ev.target.closest && ev.target.closest('.trv-menu3-frame')) return;
    state.menuBloc = null;
    draw();
  };
  document.addEventListener('click', onClickMenuBlock);
  const onClickReviewMore = (ev) => {
    if (!local.reviewMore) return;
    if (ev.target && ev.target.closest && ev.target.closest('.trv-review-bar')) return;
    setReviewMore(false);
  };
  document.addEventListener('click', onClickReviewMore);
  const corner = h('div', { class: 'trv-menu-corner' }, helpB, bMenu, menu, help);
  // the action expected of the human returns to the top bar, next to the menu: "✓ File" and
  // "Next ›" for a document for them, "I've decided — tell the author" and "File without
  // answering" for a deck to decide (the first large when everything is decided, discreet
  // while some remain), "It's for me" for a note. "I'm done" disappears (drawActions).
  const docActions = h('div', { class: 'trv-gdoc', role: 'group', 'aria-label': tp('te.actions_aria') });
  // unified toggle Page mode / Board mode (1, 2, 3 col.) / Grid + Diff button
  const viewB = (view, icon, label, keyKey = null) => {
    const b = h('button', { class: 'trv-toggle-b', type: 'button', dataset: { vue: view }, title: keyKey ? `${label} (${keyKey})` : label, 'aria-label': label },
      icon ? ic(icon) : null, h('span', { class: 'trv-toggle-l', text: label }), keyKey ? h('kbd', { text: keyKey }) : null);
    b.addEventListener('click', () => setView(view, true));
    return b;
  };
  const doToggle = (cssClass) => h('div', { class: `trv-toggle ${cssClass}`, role: 'group', 'aria-label': tp('te.mode_aria'), hidden: true },
    viewB('page', 'doc', tp('te.mode_page')),
    // the icon is a TRACES key ('liste', 'grille'), never a translated label: the French
    // words coincide, the English ones do not exist as icons.
    viewB('planche', 'liste', tp('te.mode_board')),
    viewB(tp('te.sc_grid'), 'grille', tp('te.mode_grid'), 'G'));
  const toggle = doToggle('barre');
  const mToggle = doToggle('mobile');
  const colsBar = h('div', { class: 'trv-toggle trv-cols-bar', role: 'group', 'aria-label': tp('te.cols_aria'), hidden: true },
    ...[1, 2, 3].map((n) => {
      const b = h('button', { class: 'trv-toggle-b trv-col-b', type: 'button', dataset: { cols: String(n) },
        title: n === 1 ? tp('te.cols_1_tip') : tp('te.cols_n_tip', { n }) }, h('span', { text: `${n} col.` }));
      b.addEventListener('click', () => {
        state.colsPlanche = n;
        keepBoardColumns(localStorage(), n);
        draw(true);
      });
      return b;
    }));
  const sizeBar = h('div', { class: 'trv-toggle trv-size-bar', role: 'group', 'aria-label': 'Taille des images' },
    ...[['s', 'S'], ['m', 'M'], ['l', 'L']].map(([key, label]) => {
      const b = h('button', { class: `trv-toggle-b trv-size-b${state.imgSize === key ? ' on' : ''}`, type: 'button', dataset: { size: key },
        'aria-pressed': String(state.imgSize === key), title: `Taille d'image ${label}` }, h('span', { text: label }));
      b.addEventListener('click', () => {
        state.imgSize = key;
        try { localStorage()?.setItem('odea.deck.imgSize', key); } catch (e) {}
        hostName.dataset.imgSize = key;
        for (const x of sizeBar.children) {
          const on = x.dataset.size === key;
          x.classList.toggle('on', on);
          x.setAttribute('aria-pressed', String(on));
        }
        draw(true);
      });
      return b;
    }));
  const bDiff = h('button', { class: 'trv-toggle-b trv-diff-btn', type: 'button', hidden: true,
    title: tp('te.diff_tip') }, h('span', { text: '± Diff' }));
  bDiff.addEventListener('click', () => {
    state.masquerDiff = !state.masquerDiff;
    bDiff.classList.toggle('on', !state.masquerDiff);
    draw(true);
  });
  const pinB = h('button', { class: 'trv-pin-b', type: 'button', hidden: true });
  pinB.addEventListener('click', () => togglePin());
  // Clean header: back link, title, image size (S/M/L), Diff (if v>1), and ⋯ menu only.
  const top = (withoutBack && bar) ? null : h('div', { class: 'trv-top' }, withoutBack ? null : backB,
    h('div', { class: 'trv-top-t' }, onTitle, title), sizeBar, bDiff, docActions, corner);
  if (withoutBack && bar) {
    bar.replaceChildren(sizeBar, bDiff, docActions, corner);
    bar.dataset.mode = state.mode;
  }
  hostName.dataset.imgSize = state.imgSize;

  // -- desktop: summary and contents, blocks, remarks
  const left = h('aside', { class: 'trv-left', 'aria-label': tp('te.left_aria') });
  const center = h('main', { class: 'trv-center', 'aria-label': tp('te.blocks_aria') });
  // the drop zone (hovering a dragged file) and the tray of files to add (on desktop, above
  // the blocks; on phones, as a sheet at the bottom)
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
  // a document to read on desktop: page and margin in the same scroll zone; the "Comment"
  // button of a selection
  const headMargin = h('div', { class: 'trv-mg-head' });
  const cardsMargin = h('div', { class: 'trv-mg-cards' });
  const footerMargin = h('div', { class: 'trv-mg-footer' });
  const margin = h('aside', { class: 'trv-mg', 'aria-label': tp('te.remarks_aria') }, headMargin, cardsMargin, footerMargin);
  const textCol = h('div', { class: 'trv-read-text' });
  const flow = h('button', { class: 'trv-flow', type: 'button', hidden: true, title: tp('te.comment_passage_tip') },
    ic('commenter'), h('span', { text: tp('tm.comment_btn') }), h('kbd', { text: 'C' }));
  const wasRead = h('div', { class: 'trv-read' }, textCol, margin, flow);
  // the same "Comment" over a passage selected in a block card of the single view (#127)
  const cardFlow = h('button', { class: 'trv-flow trv-flow-fixed', type: 'button', hidden: true, title: tp('te.comment_passage_tip') },
    ic('commenter'), h('span', { text: tp('tm.comment_btn') }), h('kbd', { text: 'C' }));
  // on phones, "Comment" goes in a bottom bar, where the phone menu does not sit
  const selQ = h('div', { class: 'trv-msel-q' });
  const bSel = h('button', { class: 'btn primary trv-msel-b', type: 'button' }, ic('commenter'), h('span', { text: tp('tm.comment_btn') }));
  const selBar = h('div', { class: 'trv-msel', hidden: true }, selQ, bSel);

  // -- phones: one card per screen
  const mProg = h('div', { class: 'trv-m-prog' });
  const filterM = h('div', { class: 'trv-m-filter', hidden: true });
  const mSec = h('div', { class: 'trv-m-sec' });
  // the contents of a document to read, as chips under the bar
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
  // What was new before this opening. Empty if nothing, or if the visit is refused: the
  // document is read anyway.
  const visitLine = h('p', { class: 'trv-whats-new', role: 'status', hidden: true });
  // just above the blocks it filters
  const backLine = h('div', { class: 'trv-since', role: 'status', hidden: true });
  const box = h('div', { class: 'trv-leave', hidden: true });
  // the window of a filing action (add a section, move)
  const win = h('div', { class: 'trv-leave trv-fen', hidden: true });
  win.addEventListener('click', (ev) => { if (ev.target === win) closeWindow(); });
  // Block modal: clicking an image or "+ N more" opens the block large with verdicts & full discussion.
  const bModal = h('div', { class: 'trv-bmodal-backdrop', role: 'dialog', 'aria-modal': 'true', hidden: true });
  bModal.addEventListener('click', (ev) => { if (ev.target === bModal) closeBlockModal(); });
  const signal = h('div', { class: 'trv-signal', role: 'status', hidden: true });
  clear(hostName).append(...[top, visitLine, docBanner, roundTabsEl, lineState, signal, backLine, body, mobile, reviewBarEl, sheet, box, win, bModal, cardFlow, entry].filter(Boolean));
  hostName.classList.add('trv');

  const {
    onBackGesture, syncBack, back, afterBack, quit, closeLeave,
  } = createDeckNav({
    state, openSheet: (...a) => openSheet(...a), setReviewMore: (...a) => setReviewMore(...a), local, leaveScreen, brs, docId, box, withoutBack, backB,
  });

  // -- data
  // A document to read is a text: no extracted section heading, no status filter. Each block
  // stays a card, rendered in Markdown.
  // The live sections of a document to read make its groups; its Markdown titles stay text.
  const {
    visible, ids, aShow, drawBack, block, panelOf, isNatureReading, modeDoc, reading, laidOut, boardCols, words, choice, grid, updateHelp, setReading, setCurrent, signalDoc, read, readingNote, setBanner,
  } = createDeckRead({
    state, backLine, draw: (...a) => draw(...a), right, sheet, margin, mSom, help, SHORTCUTS, stack, center, tid, docId, onDocument, visitLine, hostName, lineState, drawRoundTabs: (...a) => drawRoundTabs(...a), drawActions: (...a) => drawActions(...a), drawReviewBar: (...a) => drawReviewBar(...a), readOnlyReasonFor, docBanner, local, reopenThread: (...a) => reopenThread(...a), archiveAction: (...a) => archiveAction(...a), listAction: (...a) => listAction(...a), detachAction: (...a) => detachAction(...a),
  });
  const {
    openWindow, closeWindow, sectionDialog, moveDialog, file,
    agentDialog, correctDialog, propositionDialog,
  } = createDeckDialogs({
    state, tid, docId, win, canWrite, canFile, canCorrect, block, words, reading,
    draw: (...a) => draw(...a), read, showBlock: (id) => showBlock(id), doSignal,
  });
  const {
    chooseFiles, addFiles, closeRepo, canEscapeUpload, placeTray, stopUpload,
  } = createUploadTray({
    state, tid, docId, hostName, frameCenter, center, box, tray, veil, entry,
    canWrite, draw: (...a) => draw(...a), choose, read,
  });
  const {
    drawRoundTabs, setReviewMore, reopenThread, drawReviewBar,
  } = createDeckReview({
    state, roundTabsEl, isPastRound, read, local, reviewBarEl, syncBack, brs, docId, tid, thread, onThread, lineState, setBanner, drawActions: (...a) => drawActions(...a), draw: (...a) => draw(...a), actionError: (...a) => actionError(...a), canWrite, readOnlyReasonFor, openThread, archiveAction: (...a) => archiveAction(...a), listAction: (...a) => listAction(...a), choice, isNatureReading, words, exitPast: (...a) => exitPast(...a),
  });

  const {
    detachAction, actionError, archiveAction, togglePin, listAction, exitPast, reclassify, updateNext, goNext, confirmArchiver, drawActions,
  } = createDeckActions({
    tid, docId, state, back, read, words, lineState, setBanner, signalDoc, draw: (...a) => draw(...a), drawMenu: (...a) => drawMenu(...a), local, brs, sendRemark: (...a) => sendRemark(...a), afterBack, box, canWrite, pinB, docActions,
  });

  const {
    syncLiveDrafts, renders, renderedText, draw, banner, draftBanner, drawMenu, pill,
  } = createDeckDraw({
    local, isPastRound, state, modeDoc, boardCols, laidOut, choice, brs, left, center, stack, actionsM, mSom, bModal, hostName, composition, docId, signalDoc, drawActions, drawReviewBar, reading, grid, visible, drawBack, updateHelp, drawLeft: (...a) => drawLeft(...a), drawCenter: (...a) => drawCenter(...a), drawMobile: (...a) => drawMobile(...a), paintCardPassages: (...a) => paintCardPassages(...a), drawRemarks, title, onTitle, words, thread, toggle, mToggle, colsBar, sizeBar, bDiff, isNatureReading, seg, aShow, segG, choose, openSheet: (...a) => openSheet(...a), focusInput, bMenu, menu, read, canWrite, chooseFiles, detachAction, confirmArchiver, canFile, sectionDialog, openThread, togglePin, listAction, goNext, reclassify,
  });

  const {
    drawLeft,
  } = createDeckLeft({
    reading, visible, hostName, left, docId, words, state, brs, choose, grid, choice, pill, showBlock: (...a) => showBlock(...a), canFile, file, doSignal,
  });

  const {
    keepReading, drawPage, readingZone, light, onScroll, textSelection, hideFlow, updateSelection, openInput, closeInput,
  } = createDeckPage({
    state, mToggle, brs, choose, openSheet: (...a) => openSheet(...a), focusInput, visible, previousVerdictAndDiff: (...a) => previousVerdictAndDiff(...a), blockBody: (...a) => blockBody(...a), versionsButton: (...a) => versionsButton(...a), blockActions: (...a) => blockActions(...a), note: (...a) => note(...a), words, center, textCol, wasRead, paintPassages: (...a) => paintPassages(...a), drawMargin: (...a) => drawMargin(...a), place: (...a) => place(...a), setReading, stack, reading, local, left, mSom, hostName, textModel: (...a) => textModel(...a), docId, canWrite, block, flow,
  });
  for (const z of [center, stack]) {
    z.addEventListener('scroll', onScroll, { passive: true });
    z.addEventListener('scrollend', () => { local.upToTargeted = 0; });
  }

  // the highlighted passages and the margin cards: decks-margin.js
  const { modeleTexte: textModel, peindrePassages: paintPassages, ordonner: order, montrerRefus: showRefusal, envoyerRemarque: sendRemark, carteFil: threadCard, dessinerMarge: drawMargin, voirRemarqueEnvoyee: viewRemarkSent, placer: place, allumerPassage: lightPassage, choisirPassage: choosePassage, arreterMarge: stopMargin } = mountMargin({
    etat: state, tid, docId, hote: hostName, centre: center, colTexte: textCol, lu: wasRead, margeTete: headMargin, margeCartes: cardsMargin, ic, abreger: abbreviate, nomCourt: shortName, bloc: block, lecture: reading, mots: words, peutEcrire: canWrite, visibles: visible, zoneLecture: readingZone, lire: read, dessiner: draw, dessinerRemarques: drawRemarks, dialogueAgent: agentDialog, dialogueHistorique: (...a) => historyDialog(...a), fermerSaisie: closeInput, ouvrirVue: (...a) => openView(...a),
  });
  const {
    drawMobile, openSheet, blockChip, showBlock, blockLink,
  } = createDeckMobile({
    state, center, stack, sheet, selBar, mProg, mSom, mSec, filterM, actionsM, mToggle,
    brs, block, panelOf, choice, words, canWrite, reading, grid, drawPage, openView: (...a) => openView(...a),
    drawMobileGrid: (v) => drawMobileGrid(v), banner, draftBanner, readOnlyReasonFor,
    chooseHeader: (...a) => chooseHeader(...a), blockActions: (...a) => blockActions(...a), sectionAttachment: (...a) => sectionAttachment(...a), card: (...a) => card(...a), decide, doLater, readingNote,
    decidable, turnCard, aShow, ids, visible, choose, draw, closeInput, drawRemarks,
    focusInput, syncBack,
  });
  const {
    setView, openInList, gridGroups, viewsColumns, drawMobileGrid,
  } = createDeckGrid({
    state, tid, center, stack, mToggle, mProg, mSom, mSec, filterM, actionsM,
    brs, renders, choice, words, isNatureReading, modeDoc, setCurrent, choose,
    draw, updateHelp, banner, draftBanner, header: (...a) => header(...a), pill, note: (...a) => note(...a), decision: (...a) => decision(...a),
    propositionsMark: (...a) => propositionsMark(...a), visible, aShow, openSheet,
  });
  const {
    commentPassage, commentCurrentCardSelection, openPassageDiscussion,
    passageQuote, pendingPassage, paintCardPassages, stopCardPassages,
  } = createCardPassages({
    state, center, stack, cardFlow, selBar, canWrite, block, readOnlyReasonFor,
    reading, textModel, openSheet, choose, draw, openBlockModal: (...a) => openBlockModal(...a), showBar: (...a) => showBar(...a),
  });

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

  const {
    openView, showBar, closeBlockModal, renderBlockModal, openBlockModal,
  } = createDeckBlockModal({
    state, stack, openSheet, actionsM, selBar, selQ, bModal, block, visible, tid, blockBody: (...a) => blockBody(...a), passageQuote, canWrite, brs, sendRemark, draw, showRefusal, readOnlyReasonFor, readOnlyCauseFor, reopenThread, decision: (...a) => decision(...a), panelOf,
  });
  stack.addEventListener('click', (ev) => {
    if (!reading() || state.mode !== 'mobile') return;
    const s = getSelection();
    if (s && !s.isCollapsed) return;
    const t = ev.target.closest && ev.target.closest('mark.trv-pas[data-p], .trv-rpr[data-p]');
    if (t && t.dataset.p !== 'neuve') { state.cible = null; openView(t.dataset.p); }
  });
  let selTimer = null;
  // the selection sometimes disappears when touching the button: the bar waits a little
  // before leaving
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

  const {
    drawCenter, header, chooseHeader, sectionAttachment, sectionBody, blockActions, propositionsMark, previousVerdictAndDiff, versionsButton, historyDialog, videoWorkshop,
  } = createDeckCardHead({
    boardCols, keepReading, center, state, words, isNatureReading, seg, banner, draftBanner, laidOut, card: (...a) => card(...a), renderBlockModal, readOnlyReasonFor, brs, openBlockModal, focusInput, renderedText, draw, openSheet, renders, tid, reading, canFile, moveDialog, canCorrect, correctDialog, propositionDialog, block, openWindow, closeWindow, canWrite, panelOf, decide, sendRemark,
  });

  const {
    blockBody, card, note, decision,
  } = createDeckCard({
    sectionBody, reading, renderedText, tid, state, videoWorkshop, renders, isNatureReading, pill, previousVerdictAndDiff, versionsButton, blockActions, openPassageDiscussion, choose, brs, passageQuote, openBlockModal, draw, canWrite, pendingPassage, sendRemark, showRefusal, readOnlyReasonFor, grid, center, openSheet, focusInput, decide,
  });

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
    const el = n && (n.nodeType === 1 ? n : n.parentElement);
    return !!(el && el.closest('.doc-body') && hostName.contains(el));
  };
  // at most 5 rereads skipped in a row (40 s): a forgotten selection does not freeze the
  // screen
  let skipped = 0;
  const stopPoll = registerPoll('decks', () => {
    if (state.envoi.size) return;
    if (progressInSelection() && skipped < 5) { skipped += 1; return; }
    skipped = 0;
    read();
  }, {
    intervalMs: REREAD_MS,
    sse: 'slow',
    respectHidden: true,
  });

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
      clearTimeout(selTimer);
      stopMargin();
      if (bar) { bar.replaceChildren(); delete bar.dataset.mode; }
      hostName.remove();
    },
  };
}

