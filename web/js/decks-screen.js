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

import { mountMargin } from './decks-margin.js';
import { abbreviate, ic, pageDrafts, shortName } from './decks-screen-shared.js';
import { createWorkState, createWorkGuards, buildWorkDom, bindReadingEvents, startWorkSession } from './decks-screen-work.js';
import { createUploadTray } from './decks-screen-upload.js';
import { createDeckDialogs } from './decks-screen-dialogs.js';
import { createCardPassages } from './decks-screen-card-passages.js';
import { createDeckGrid } from './decks-screen-grid.js';
import { createDeckMobile } from './decks-screen-mobile.js';
import { createDeckTop } from './decks-screen-top.js';
import { createDeckKeys } from './decks-screen-keys.js';
import { createDeckDecide } from './decks-screen-decide.js';
import { createDeckRemarks } from './decks-screen-remarks.js';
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
  const state = createWorkState();
  // the mutable locals shared by the functions below
  const local = { threadState: thread && thread.state ? thread.state : null, reviewGenInput: null, reviewMore: false, actionsSig: '', tracking: 0, upToTargeted: 0 };
  const { openThread, isPastRound, canWrite, readOnlyCauseFor, readOnlyReasonFor, canFile, canCorrect, decidable } = createWorkGuards(state, local);
  const brs = pageDrafts();

  const { backB, onTitle, title, segG, seg, bMenu, menu, help, SHORTCUTS, closeHelp, onClickHelp, onClickMenuBlock, onClickReviewMore, corner, docActions, toggle, mToggle, colsBar, sizeBar, bDiff } = createDeckTop({
    quit: () => quit(), state, drawMenu: () => drawMenu(), draw: (...a) => draw(...a), local, setReviewMore: (...a) => setReviewMore(...a), setView: (...a) => setView(...a), hostName,
  });
  const dom = buildWorkDom(hostName, state, withoutBack, bar, { backB, onTitle, title, sizeBar, bDiff, docActions, corner }, {
    onTogglePin: () => togglePin(), onCloseWindow: () => closeWindow(), onCloseBlockModal: () => closeBlockModal(),
  });
  const { onBackGesture, syncBack, back, afterBack, quit, closeLeave } = createDeckNav({
    state, openSheet: (...a) => openSheet(...a), setReviewMore: (...a) => setReviewMore(...a), local, leaveScreen, brs, docId, box: dom.box, withoutBack, backB,
  });
  const { visible, ids, aShow, drawBack, block, panelOf, isNatureReading, modeDoc, reading, laidOut, boardCols, words, choice, grid, updateHelp, setReading, setCurrent, signalDoc, read, readingNote, setBanner } = createDeckRead({
    state, backLine: dom.backLine, draw: (...a) => draw(...a), right: dom.right, sheet: dom.sheet, margin: dom.margin, mSom: dom.mSom, help, SHORTCUTS, stack: dom.stack, center: dom.center, tid, docId, onDocument, visitLine: dom.visitLine, hostName, lineState: dom.lineState, drawRoundTabs: () => drawRoundTabs(), drawActions: () => drawActions(), drawReviewBar: () => drawReviewBar(), readOnlyReasonFor, docBanner: dom.docBanner, local, reopenThread: (...a) => reopenThread(...a), archiveAction: (...a) => archiveAction(...a), listAction: (...a) => listAction(...a), detachAction: (...a) => detachAction(...a),
  });
  const { openWindow, closeWindow, sectionDialog, moveDialog, file, agentDialog, correctDialog, propositionDialog } = createDeckDialogs({
    state, tid, docId, win: dom.win, canWrite, canFile, canCorrect, block, words, reading, draw: (...a) => draw(...a), read, showBlock: (id) => showBlock(id), doSignal: (...a) => doSignal(...a),
  });
  const { chooseFiles, addFiles, closeRepo, canEscapeUpload, placeTray, stopUpload } = createUploadTray({
    state, tid, docId, hostName, frameCenter: dom.frameCenter, center: dom.center, box: dom.box, tray: dom.tray, veil: dom.veil, entry: dom.entry, canWrite, draw: (...a) => draw(...a), choose: (...a) => choose(...a), read,
  });
  const { drawRoundTabs, setReviewMore, reopenThread, drawReviewBar } = createDeckReview({
    state, roundTabsEl: dom.roundTabsEl, isPastRound, read, local, reviewBarEl: dom.reviewBarEl, syncBack, brs, docId, tid, thread, onThread, lineState: dom.lineState, setBanner, drawActions: () => drawActions(), draw: (...a) => draw(...a), actionError: (...a) => actionError(...a), canWrite, readOnlyReasonFor, openThread, archiveAction: (...a) => archiveAction(...a), listAction: (...a) => listAction(...a), choice, isNatureReading, words, exitPast: (...a) => exitPast(...a),
  });
  const { detachAction, actionError, archiveAction, togglePin, listAction, exitPast, reclassify, updateNext, goNext, confirmArchiver, drawActions } = createDeckActions({
    tid, docId, state, back, read, words, lineState: dom.lineState, setBanner, signalDoc, draw: (...a) => draw(...a), drawMenu: () => drawMenu(), local, brs, sendRemark: (...a) => sendRemark(...a), afterBack, box: dom.box, canWrite, pinB: dom.pinB, docActions,
  });
  const { syncLiveDrafts, renders, renderedText, draw, banner, draftBanner, drawMenu, pill } = createDeckDraw({
    local, isPastRound, state, modeDoc, boardCols, laidOut, choice, brs, left: dom.left, center: dom.center, stack: dom.stack, actionsM: dom.actionsM, mSom: dom.mSom, bModal: dom.bModal, hostName, composition: dom.composition, docId, signalDoc, drawActions, drawReviewBar, reading, grid, visible, drawBack, updateHelp, drawLeft: () => drawLeft(), drawCenter: (...a) => drawCenter(...a), drawMobile: (...a) => drawMobile(...a), paintCardPassages: (...a) => paintCardPassages(...a), drawRemarks: () => drawRemarks(), title, onTitle, words, thread, toggle, mToggle, colsBar, sizeBar, bDiff, isNatureReading, seg, aShow, segG, choose: (...a) => choose(...a), openSheet: (...a) => openSheet(...a), focusInput: () => focusInput(), bMenu, menu, read, canWrite, chooseFiles, detachAction, confirmArchiver, canFile, sectionDialog, openThread, togglePin, listAction, goNext, reclassify,
  });
  const { drawLeft } = createDeckLeft({
    reading, visible, hostName, left: dom.left, docId, words, state, brs, choose: (...a) => choose(...a), grid, choice, pill, showBlock: (...a) => showBlock(...a), canFile, file, doSignal: (...a) => doSignal(...a),
  });
  const { keepReading, drawPage, readingZone, light, onScroll, textSelection, hideFlow, updateSelection, openInput, closeInput } = createDeckPage({
    state, mToggle, brs, choose: (...a) => choose(...a), openSheet: (...a) => openSheet(...a), focusInput: () => focusInput(), visible, previousVerdictAndDiff: (...a) => previousVerdictAndDiff(...a), blockBody: (...a) => blockBody(...a), versionsButton: (...a) => versionsButton(...a), blockActions: (...a) => blockActions(...a), note: (...a) => note(...a), words, center: dom.center, textCol: dom.textCol, wasRead: dom.wasRead, paintPassages: (...a) => paintPassages(...a), drawMargin: () => drawMargin(), place: () => place(), setReading, stack: dom.stack, reading, local, left: dom.left, mSom: dom.mSom, hostName, textModel: (...a) => textModel(...a), docId, canWrite, block, flow: dom.flow,
  });
  // the highlighted passages and the margin cards: decks-margin.js
  const { modeleTexte: textModel, peindrePassages: paintPassages, ordonner: order, montrerRefus: showRefusal, envoyerRemarque: sendRemark, carteFil: threadCard, dessinerMarge: drawMargin, voirRemarqueEnvoyee: viewRemarkSent, placer: place, allumerPassage: lightPassage, choisirPassage: choosePassage, arreterMarge: stopMargin } = mountMargin({
    etat: state, tid, docId, hote: hostName, centre: dom.center, colTexte: dom.textCol, lu: dom.wasRead, margeTete: dom.headMargin, margeCartes: dom.cardsMargin, ic, abreger: abbreviate, nomCourt: shortName, bloc: block, lecture: reading, mots: words, peutEcrire: canWrite, visibles: visible, zoneLecture: readingZone, lire: read, dessiner: draw, dessinerRemarques: () => drawRemarks(), dialogueAgent: agentDialog, dialogueHistorique: (...a) => historyDialog(...a), fermerSaisie: closeInput, ouvrirVue: (...a) => openView(...a),
  });
  const { drawMobile, openSheet, blockChip, showBlock, blockLink } = createDeckMobile({
    state, center: dom.center, stack: dom.stack, sheet: dom.sheet, selBar: dom.selBar, mProg: dom.mProg, mSom: dom.mSom, mSec: dom.mSec, filterM: dom.filterM, actionsM: dom.actionsM, mToggle, brs, block, panelOf, choice, words, canWrite, reading, grid, drawPage, openView: (...a) => openView(...a), drawMobileGrid: (v) => drawMobileGrid(v), banner, draftBanner, readOnlyReasonFor, chooseHeader: (...a) => chooseHeader(...a), blockActions: (...a) => blockActions(...a), sectionAttachment: (...a) => sectionAttachment(...a), card: (...a) => card(...a), decide: (...a) => decide(...a), doLater: () => doLater(), readingNote, decidable, turnCard: (...a) => turnCard(...a), aShow, ids, visible, choose: (...a) => choose(...a), draw, closeInput, drawRemarks: () => drawRemarks(), focusInput: () => focusInput(), syncBack,
  });
  const { setView, openInList, gridGroups, viewsColumns, drawMobileGrid } = createDeckGrid({
    state, tid, center: dom.center, stack: dom.stack, mToggle, mProg: dom.mProg, mSom: dom.mSom, mSec: dom.mSec, filterM: dom.filterM, actionsM: dom.actionsM, brs, renders, choice, words, isNatureReading, modeDoc, setCurrent, choose: (...a) => choose(...a), draw, updateHelp, banner, draftBanner, header: (...a) => header(...a), pill, note: (...a) => note(...a), decision: (...a) => decision(...a), propositionsMark: (...a) => propositionsMark(...a), visible, aShow, openSheet,
  });
  const { commentPassage, commentCurrentCardSelection, openPassageDiscussion, passageQuote, pendingPassage, paintCardPassages, stopCardPassages } = createCardPassages({
    state, center: dom.center, stack: dom.stack, cardFlow: dom.cardFlow, selBar: dom.selBar, canWrite, block, readOnlyReasonFor, reading, textModel, openSheet, choose: (...a) => choose(...a), draw, openBlockModal: (...a) => openBlockModal(...a), showBar: (...a) => showBar(...a),
  });
  const { openView, showBar, closeBlockModal, renderBlockModal, openBlockModal } = createDeckBlockModal({
    state, stack: dom.stack, openSheet, actionsM: dom.actionsM, selBar: dom.selBar, selQ: dom.selQ, bModal: dom.bModal, block, visible, tid, blockBody: (...a) => blockBody(...a), passageQuote, canWrite, brs, sendRemark, draw, showRefusal, readOnlyReasonFor, readOnlyCauseFor, reopenThread, decision: (...a) => decision(...a), panelOf,
  });
  const { onPress, onSelection, clearSelTimer } = bindReadingEvents(dom, state, reading, {
    onScroll, local, lightPassage, choosePassage, updateSelection, openInput, hideFlow, openView, textSelection, showBar, commentPassage,
  });
  const { drawCenter, header, chooseHeader, sectionAttachment, sectionBody, blockActions, propositionsMark, previousVerdictAndDiff, versionsButton, historyDialog, videoWorkshop } = createDeckCardHead({
    boardCols, keepReading, center: dom.center, state, words, isNatureReading, seg, banner, draftBanner, laidOut, card: (...a) => card(...a), renderBlockModal, readOnlyReasonFor, brs, openBlockModal, focusInput: () => focusInput(), renderedText, draw, openSheet, renders, tid, reading, canFile, moveDialog, canCorrect, correctDialog, propositionDialog, block, openWindow, closeWindow, canWrite, panelOf, decide: (...a) => decide(...a), sendRemark,
  });
  const { blockBody, card, note, decision } = createDeckCard({
    sectionBody, reading, renderedText, tid, state, videoWorkshop, renders, isNatureReading, pill, previousVerdictAndDiff, versionsButton, blockActions, openPassageDiscussion, choose: (...a) => choose(...a), brs, passageQuote, openBlockModal, draw, canWrite, pendingPassage, sendRemark, showRefusal, readOnlyReasonFor, grid, center: dom.center, openSheet, focusInput: () => focusInput(), decide: (...a) => decide(...a),
  });
  const { drawRemarks, focusInput } = createDeckRemarks({
    state, sheet: dom.sheet, openSheet, headRem: dom.headRem, listRem: dom.listRem, composition: dom.composition, reading, footerMargin: dom.footerMargin, right: dom.right, block, canWrite, threadCard, words, order, blockLink, passageQuote, readingNote, blockChip, pendingPassage, brs, docId, draw, tid, viewRemarkSent, read, sendRemark, showRefusal,
  });
  const { doSignal, choose, go, turnCard, doLater, decide } = createDeckDecide({
    signal: dom.signal, setCurrent, panelOf, reading, light, local, draw, readingZone, state, center: dom.center, ids, stack: dom.stack, block, canWrite, syncLiveDrafts, tid, words, read,
  });
  const { takeKey, setMode, resize, announceVisit } = createDeckKeys({
    state, closeLeave, closeBlockModal, visible, openBlockModal, closeWindow, draw, hostName, drawMenu, local, setReviewMore, openSheet, flow: dom.flow, hideFlow, closeInput, reading, choosePassage, canEscapeUpload, closeRepo, closeHelp, quit, grid, gridGroups, viewsColumns, choose, openInList, block, isNatureReading, decide, doLater, go, setView, openInput, commentCurrentCardSelection, canWrite, drawRemarks, focusInput, bar, placeTray, showBar, tid, docId, signalDoc, drawActions, visitLine: dom.visitLine,
  });

  return startWorkSession(hostName, state, bar, {
    setMode, placeTray, resize, updateHelp, setBanner, read, announceVisit, updateNext, takeKey,
    onBackGesture, stopUpload, local, onClickHelp, onClickMenuBlock, onClickReviewMore,
    onPress, onSelection, stopCardPassages, clearSelTimer, stopMargin,
  });
}

