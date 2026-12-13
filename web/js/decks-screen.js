/*
 * Agora v2 — the user's interface, decks-screen.js: a review deck with blocks in the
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
 * input). Pure rules: decks-pure.js. Colors: Halo theme variables (agora.css).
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

import { api, appendAll, clear, sendFile, errorBox, h, navigate, sessionStyle, when } from './core.js';
import { registerPoll } from './poll.js';
import { authorName, rememberRefs, renderText, renderInline, renderMermaid } from './messages.js';
import { initials } from './one-to-one-thread-pure.js';
import { wireRepo, imageFrame, fileCard, icon, thumbnail, videoReader, audioReader } from './attachments.js';
import { ACCEPT, fileKind, pasteName, rendered, readableSize, SIZE_MAX } from './attachments-pure.js';
import { pageCategory, archivePath, audiencePath, pinPath, detachPath, isAttachedDocument, originThreadInfo, attachedThreadsList, listPath, isReading, lineState as listState, archiveBannerLabel, filedBannerLabel,
  whatsNewLabel, archivedDocumentMessage, wordsOf, nextInList } from './documents-pure.js';
import { recordPinDocument, recordStateDocument, recordVisitDocument, setAffordanceScroll, downloadMarkdown } from './documents.js';
import { layerPath } from './documents-screen-pure.js';
import { lengthWarning } from './composer.js';
import { ACK_MS, afterForSection, filterBanner, summary, currentBlock, readBlock, sectionBlocks, drafts, hiddenDrafts,
  fileDepositPath, movePath, remarkListPath, remarkPath, sectionsPath, documentChoices, blockChoices, asksDecision, statusClass, attachmentKey,
  deckRoundTabs,
  remarkAuthor, textKey, accounts, conflict, sectionContent, moveBody, headerBody, depositMove, SECTION_DESCRIPTION_MAX, targetsList,
  sendClears, followDraft, isHeader, isCard, isContent, panelContents, withPanels, isSection, isLiveSection, isTouch, filtersOf, usefulFilters, stackBottom, doneForm, focusAfterDecision, mergeConflict,
  keptBeforeFilter, swiped, readingGroups, filterId, documentImages, CAPTION_MAX, addLabel, summaryLabel, accountLabel,
  positionLabel, chipLabel, remarksLabel, statusLabel, onBlockLabel, readingLine, readingMeta, progression, leaveQuestion,
  choiceShortcut, fileable, rows as rowList, laidOutRows, imageRank, refusalBeforeDeposit, depositRefusal, filingRefusal, remarkList, replaceBlock, mergeBlockUpdate, mergeBlockRemark, keptRenders,
  leftToReview, visitOnOpen, sections, blockSign, clickStatus, nextAfter, SECTION_TITLE_MAX, cardTitle, headerTitle, readingTitle, keyStroke,
  onlyNew, filteredView, phoneView, neighbor, fileOf, classifyDeckAttachment } from './decks-pure.js';
import { tn, tp } from './i18n-pure.js';
import { staleNotice, diffSummary, blockLineDiff, correctedField, correctPath, decidePath, proposalPath, versionsPath, correctionBody,
  decidableItem, staleState, proposalsLabel, versionLine, diffLines, REASON_MAX, openOnesOf, proposable, proposalRefusal,
  textToCorrect, proposalTitle, recentVersions } from './decks-pure.js';
import { textPreview, documentFeedbackPath, gridColumns, keptBoardColumns, keepBoardColumns, keepView, pastLabel, decideRestLabel, documentDisplayMode, maxDocumentVersion, gridNeighbor, keptView } from './decks-pure.js';
import { anchorOf, quoteTooLong, readOffset, remarkThreads, messagesLabel, readingMarkers,
  tooLongLabel, remarksByTitle, squeeze, agentView,
  threadReopenPath, isReadOnlyKind, readOnlyCause, readOnlyReason, threadBannerState,
  blockCommentButtonState, verdictButtonTitle, reviewBarLabels, reviewBarPrimaryLabel, reviewBarEndActions, passageMarks, nodeSlice, selectionOffsets, remarkBody } from './decks-pure.js';
import { mountMargin } from './decks-margin.js';

const REREAD_MS = 8000;
const BUREAU_WIDTH = 900;
const NS = 'http://www.w3.org/2000/svg';
// The paths of the small icons (viewBox 0 0 16 16, stroke 1.6).
const TRACES = {
  ok: ['M3 8.5l3.2 3L13 4.5'], x: ['M4 4l8 8', 'M12 4l-8 8'],
  refaire: ['M12.5 6.5A5 5 0 1 0 13 9', 'M13 3v3.5H9.5'],
  bulle: ['M3 3.5h10v7H7l-3 2.5v-2.5H3z'], tard: ['M8 14a5 5 0 1 0 0-10a5 5 0 1 0 0 10z', 'M8 6.5V9l1.6 1', 'M6.5 1.8h3'],
  retour: ['M10 3L5 8l5 5'], suivant: ['M6 3l5 5-5 5'], points: ['M3.5 8h.01', 'M8 8h.01', 'M12.5 8h.01'],
  ajout: ['M8 10.5V2.5', 'M4.8 5.7L8 2.5l3.2 3.2', 'M2.5 10.5v3h11v-3'],
  deplacer: ['M8 2.5v11', 'M5.2 5.2L8 2.5l2.8 2.7', 'M5.2 10.8L8 13.5l2.8-2.7'],
  pli: ['M5 6.5l3 3 3-3'], section: ['M3 4h10', 'M3 8h7', 'M3 12h7'],
  crayon: ['M10.5 2.8l2.7 2.7L6 12.7H3.3V10z', 'M9 4.3l2.7 2.7'], proposition: ['M5 2.5v6', 'M2 5.5h6', 'M8.5 12.5h5.5'],
  liste: ['M6 4h7.5', 'M6 8h7.5', 'M6 12h7.5', 'M2.6 4h.01', 'M2.6 8h.01', 'M2.6 12h.01'],
  grille: ['M2.5 2.5h4.3v4.3H2.5z', 'M9.2 2.5h4.3v4.3H9.2z', 'M2.5 9.2h4.3v4.3H2.5z', 'M9.2 9.2h4.3v4.3H9.2z'],
  commenter: ['M3 3.5h10v7H7l-3 2.5v-2.5H3z', 'M8 5.2v3.6', 'M6.2 7h3.6'],
  doc: ['M4.5 2h5l2.5 2.5V14h-7.5z', 'M9.5 2v2.5H12', 'M6.5 8h3.5', 'M6.5 10.5h3.5'],
  terminal: ['M2.5 3.5h11v9h-11z', 'M5 6.5l1.8 1.5L5 9.5', 'M8.5 10h2.5'],
  epingle: ['M10.2 1.6 14.4 5.8 12.9 6.4 10.6 8.7 10.9 11.6 9.9 12.6 7 9.7 3.1 13.6 2.4 12.9 6.3 9 3.4 6.1 4.4 5.1 7.3 5.4 9.6 3.1Z'],
};
// the rendered text of a block: the elements that make it a block (a space separates them),
// and what is not part of it
const abbreviate = (s, n) => (s.length > n ? `${s.slice(0, n - 1).trimEnd()}…` : s);
// keyed by the status names blocks carry (documentChoices gives the choices those names)
const STATUS_ICON = { kept: 'ok', to_redo: 'refaire', discarded: 'x' };
// Phones (the grammar of "For You as cards"): a row of round buttons, a single accent: Kept,
// on the right under the thumb.
const MOBILE_BUTTONS = ['discarded', 'to_redo'];
/** The type of a human author in the identities of the new contract. */
const IDENTITY_HUMAN = 'human';
/** The choices are the default ones, in order: the row of rounds on phones. */
const byDefault = (choice) => choice.length === 3 && ['kept', 'to_redo', 'discarded'].every((s, i) => choice[i].cle === s);

function ic(name, full = false) {
  const svg = document.createElementNS(NS, 'svg');
  for (const [k, v] of [['viewBox', '0 0 16 16'], ['aria-hidden', 'true'], ['class', 'trv-ic']]) svg.setAttribute(k, v);
  for (const d of TRACES[name]) {
    const p = document.createElementNS(NS, 'path');
    for (const [k, v] of [['d', d], ['fill', full ? 'currentColor' : 'none'], ['stroke', 'currentColor'],
      ['stroke-width', name === 'points' ? '2.6' : name === 'epingle' ? '1.3' : '1.6'],
      ['stroke-linejoin', 'round'], ['stroke-linecap', 'round']]) p.setAttribute(k, v);
    svg.appendChild(p);
  }
  return svg;
}

/** The browser storage, or null if refused (merely accessing it can raise). */
function localStorage() { try { return globalThis.localStorage || null; } catch (e) { return null; } }

// Remark drafts live for the life of the page, not of the screen mount: closing then
// reopening the document finds them again, even when the browser refuses storage.
let pageDraftsValue = null;
function pageDrafts() { return pageDraftsValue || (pageDraftsValue = drafts(localStorage())); }

/**
 * The short name of a block in the contents: its caption, else the start of its text;
 * `lire`: of a document to read, its title if it has one.
 */
function shortName(b, read = false) {
  const s = isSection(b) ? headerTitle(b) : b.type === 'attachment' ? (b.caption || (b.attachment && b.attachment.name) || 'fichier')
    : (read && readingTitle(b)) || cardTitle(b) || String(b.content || '').replace(/[#*_`>[\]]/g, '').replace(/\s+/g, ' ').trim();
  return s.length > 70 ? s.slice(0, 69) + '…' : s;
}

/**
 * The content of a local file as a `data:` URL (the page CSP admits `img-src data:`, not
 * `blob:`), for the tray thumbnail.
 */
function readDataUrl(f) {
  return new Promise((ok, ko) => {
    const r = new FileReader();
    r.onload = () => ok(r.result);
    r.onerror = () => ko(r.error);
    r.readAsDataURL(f);
  });
}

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
    modeForce: null, colsPlanche: null, imgSize: (() => { try { const s = localStorage()?.getItem('agora.deck.imgSize'); return (s === 's' || s === 'm' || s === 'l') ? s : 'm'; } catch (e) { return 'm'; } })(), masquerDiff: true, passeChoix: 0, passeNotes: 0, feedbackSent: false, remarqueIdInitial: null, saisieCarte: new Set(), modalBloc: null,
    // multi-round review tabs: null = latest round, integer < latestRound = read-only historical round
    selectedRound: null, latestRound: 1, allRounds: [] };
  let threadState = thread && thread.state ? thread.state : null;
  const openThread = () => threadState === 'open';
  const isPastRound = () => state.selectedRound !== null && state.latestRound > 1 && state.selectedRound < state.latestRound;
  // A wholly archived document or a historical round no longer receives writes.
  const canWrite = () => openThread() && !(state.doc && state.doc.archived_at) && !isPastRound();
  const readOnlyCauseFor = (b = null) => readOnlyCause({
    threadState: threadState || 'closed',
    doc: state.doc,
    isPastRound: isPastRound(),
    block: b,
  });
  const readOnlyReasonFor = (b = null) => readOnlyReason({
    threadState: threadState || 'closed',
    doc: state.doc,
    isPastRound: isPastRound(),
    block: b,
    selectedRound: state.selectedRound,
  });
  // add a section and move, only if the server can file (v65)
  const canFile = () => canWrite() && fileable(state.doc);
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
    if (!reviewMore) return;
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
        try { localStorage()?.setItem('agora.deck.imgSize', key); } catch (e) {}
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
    const open = state.mode === 'mobile' && (state.feuille || reviewMore);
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
    reviewMore = false;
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

  // -- data
  // A document to read is a text: no extracted section heading, no status filter. Each block
  // stays a card, rendered in Markdown.
  // The live sections of a document to read make its groups; its Markdown titles stay text.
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

  let reviewGenInput = null;
  let reviewMore = false; // secondary end-of-review menu (and general remark on phones), unfolded
  function setReviewMore(open) {
    reviewMore = open;
    reviewBarEl.classList.toggle('is-open', open);
    const b = reviewBarEl.querySelector('.trv-review-more');
    if (b) b.setAttribute('aria-expanded', String(open));
    const m = reviewBarEl.querySelector('.trv-review-menu');
    if (m) m.hidden = !open;
    syncBack();
  }
  function pendingFeedbackCount() {
    const genDraft = (reviewGenInput ? reviewGenInput.value : brs.lireDocument(docId)).trim() ? 1 : 0;
    return (state.passeChoix || 0) + (state.passeNotes || 0) + genDraft;
  }

  let reopeningThread = false;
  async function reopenThread(triggerBtn = null) {
    if (reopeningThread || threadState !== 'closed') return;
    reopeningThread = true;
    if (triggerBtn) triggerBtn.disabled = true;
    try {
      const updated = await api('POST', threadReopenPath(tid), { reason: tp('te.reopen_from_doc_reason') });
      if (state.demonte) return;
      threadState = (updated && updated.state) || 'open';
      if (thread) thread.state = threadState;
      if (onThread) {
        onThread(updated && updated.id ? updated : (thread ? { ...thread, state: threadState } : { id: tid, state: threadState }));
      }
      lineState.hidden = true;
      state.sig = '';
      actionsSig = '';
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
      reviewMore = false;
      reviewBarEl.hidden = true;
      reviewBarEl.classList.remove('is-readonly', 'is-open');
      clear(reviewBarEl);
      reviewGenInput = null;
      return;
    }
    if (!canWrite()) {
      reviewMore = false;
      reviewBarEl.hidden = false;
      reviewBarEl.classList.add('is-readonly');
      reviewBarEl.classList.remove('is-open');
      reviewGenInput = null;
      const reason = readOnlyReasonFor(null);
      const filed = !!(state.humain && state.humain.state === 'filed');
      const roActions = [];
      if (threadState === 'closed') {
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
    const prevVal = reviewGenInput ? reviewGenInput.value : brs.lireDocument(docId);
    const prevFocused = reviewGenInput && document.activeElement === reviewGenInput;
    const genInput = h('input', {
      class: 'trv-review-gen',
      type: 'text',
      value: prevVal,
      placeholder: barLabels.placeholder,
      'aria-label': barLabels.ariaLabel,
    });
    reviewGenInput = genInput;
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
      hidden: !reviewMore,
    }, ...secondaryBtns);

    // wide and phone: the line keeps the secondary menu trigger and the main "Send and file away" button
    const moreBtn = h('button', {
      class: 'btn trv-review-more',
      type: 'button',
      text: endBar.secondaryMenu.label,
      title: endBar.secondaryMenu.title,
      'aria-haspopup': 'menu',
      'aria-expanded': String(reviewMore),
    });
    moreBtn.addEventListener('click', (ev) => {
      ev.stopPropagation();
      setReviewMore(!reviewMore);
    });

    reviewBarEl.classList.toggle('is-open', reviewMore);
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
    const tb = threadBannerState(threadState ? { state: threadState } : null);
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
      const genText = (reviewGenInput ? reviewGenInput.value : brs.lireDocument(docId)).trim();
      if (genText) {
        await sendRemark(null, null, genText);
        brs.garderDocument(docId, '');
        if (reviewGenInput) reviewGenInput.value = '';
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
      try { sessionStorage.setItem(`agora.prefill.${tid}`, `À propos de « ${titleText} » : `); } catch (e) {}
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
  let actionsSig = '';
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
    if (sig === actionsSig) return;
    actionsSig = sig;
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

  function fingerprint() {
    return [threadState || '', isPastRound() ? 1 : 0, state.filtre, state.depuisRetour ? 1 : 0, modeDoc(), boardCols(), laidOut() ? 1 : 0, state.masquerDiff ? 1 : 0, [...state.saisieCarte].join('.'), choice().map((c) => c.cle).join(','), state.archives, state.doc && state.doc.archived_at ? 1 : 0, state.courant, state.garde, state.entete, state.cible, state.mode, state.fin, state.plusTard.size, state.menuBloc, [...state.remOuvertes].join('.'),
      (state.remarques || []).map((r) => `${r.id}${r.resolved_at ? 'r' : ''}`).join(','), state.remErreur ? 1 : 0, ...state.blocs.map((b) =>
      `${b.id}:${b.version}:${b.beside ? 1 : 0}:${b.status}:${b.previous_verdict ? b.previous_verdict.version : ''}:${b.archived ? 1 : 0}:${(b.remarks || []).length}:${state.notes.get(b.id) || ''}:${state.envoi.has(b.id) ? 1 : 0}:${brs.a(b.id) ? 1 : 0}:${openOnesOf(b).join('.')}`)].join('|');
  }

  // -- focus: each element a rendering recreates carries a key (`data-f`); the element that
  // had focus gets it back after rendering (it used to fall back onto the page).
  // `etat.focus`: the target wanted by an action.
  const renderedZones = [left, center, stack, actionsM, mSom, bModal];
  function focusKey() {
    const a = document.activeElement;
    if (!a || !renderedZones.some((z) => z.contains(a))) return null;
    const el = a.closest('[data-f]');
    if (!el) return null;
    const c = el.closest('.trv-card');
    const isText = el.tagName === 'TEXTAREA' || el.tagName === 'INPUT';
    return {
      f: el.dataset.f,
      repli: c && c !== el ? c.dataset.f : (state.courant !== null ? `c${state.courant}` : null),
      selStart: isText && typeof el.selectionStart === 'number' ? el.selectionStart : null,
      selEnd: isText && typeof el.selectionEnd === 'number' ? el.selectionEnd : null,
    };
  }
  // Focus never scrolls by itself (Chrome centers the element): at most "nearest", and not
  // for a mouse action.
  function setFocus(target, scroll) {
    if (!target) return;
    const found = (f) => (f ? hostName.querySelector(`[data-f="${f}"]`) : null);
    let el = found(target.f);
    if (!el || el.disabled || el.offsetParent === null) el = found(target.repli);
    if (!el || el === document.activeElement) return;
    el.focus({ preventScroll: true });
    if (target.selStart !== null && target.selStart !== undefined && typeof el.setSelectionRange === 'function') {
      try { el.setSelectionRange(target.selStart, target.selEnd ?? target.selStart); } catch (e) {}
    }
    if (scroll && target.defiler !== false && el.scrollIntoView) el.scrollIntoView({ block: 'nearest' });
  }

  /** Flush any modified block or document textarea values into drafts before a DOM re-render. */
  function syncLiveDrafts() {
    for (const ta of hostName.querySelectorAll('textarea[data-bloc]')) {
      const bid = Number(ta.dataset.bloc);
      if (Number.isFinite(bid) && ta.value !== ta._lastVal) {
        ta._lastVal = ta.value;
        brs.garder(bid, ta.value);
      }
    }
    const compTa = composition.querySelector('textarea.trv-composition-text');
    if (compTa && compTa.value !== compTa._lastVal) {
      compTa._lastVal = compTa.value;
      if (state.cible != null) brs.garder(state.cible, compTa.value);
      else brs.garderDocument(docId, compTa.value);
    }
  }

  // The heavy bodies of a block (loaded image, rendered Markdown and its diagrams) pass from
  // one rendering to the next: recreated, the scroll put back on the shortened column capped
  // out, then the browser's anchoring restarted it ("it goes up, it goes down").
  const renders = keptRenders();
  const renderedText = (id, text, cssClass) => renders.prendre(textKey(id, cssClass, text),
    () => h('div', { class: cssClass }, renderText(text)));

  /**
   * The breadcrumb sign follows each decision and remark, without rereading the document.
   */
  function updateRest() {
    const n = leftToReview(state.doc, state.blocs);
    if (n === null || n === state.doc.to_review) return;
    state.doc = { ...state.doc, to_review: n };
    signalDoc();
  }

  // -- rendering
  function draw(force) {
    syncLiveDrafts();
    updateRest();
    drawActions();
    drawReviewBar();
    hostName.classList.toggle('lire', reading());
    hostName.classList.toggle(tp('te.sc_grid'), grid());
    hostName.classList.toggle('board-multi', !reading() && !grid() && state.mode === 'bureau' && boardCols() > 1);
    const v = visible();
    const list = v.cartes.map((b) => b.id);
    state.courant = currentBlock(list, state.courant, state.garde);
    const sig = fingerprint();
    drawBack();
    drawTop();
    updateHelp();
    const wanted = state.focus;
    state.focus = null;
    if (!force && sig === state.sig) { setFocus(wanted, true); return; }
    const before = focusKey();
    state.sig = sig;
    renders.rendre(() => { if (state.mode === 'bureau') { drawLeft(); drawCenter(v); } else drawMobile(v); });
    if (!reading()) paintCardPassages(state.mode === 'bureau' ? center : stack);
    drawRemarks();
    setFocus(wanted || before, !!wanted);
  }

  function drawTop() {
    const d = state.doc;
    if (!d) return;
    title.textContent = d.title;
    title.title = d.title;
    const vmax = maxDocumentVersion(state.blocs);
    onTitle.textContent = [`${words().Nom} #${d.id}${vmax > 1 ? ` · v${vmax}` : ''}`, thread && thread.subject, d.owner && authorName(d.owner)]
      .filter(Boolean).join(' · ');
    for (const x of [toggle, mToggle, colsBar]) x.hidden = true;
    const hasImages = (state.blocs || []).some((b) => b && b.type === 'attachment');
    sizeBar.hidden = laidOut() || !hasImages || state.mode !== 'bureau';
    bDiff.hidden = !(vmax > 1);
    bDiff.classList.toggle('on', !state.masquerDiff);
    if (isNatureReading()) { seg.hidden = true; return; }
    seg.hidden = false;
    const c = accounts(aShow(), choice());
    const sigSeg = `${state.filtre}|${JSON.stringify(filtersOf(choice()))}|${JSON.stringify(c)}`;
    if (seg.dataset.sig === sigSeg) return;
    seg.dataset.sig = sigSeg;
    clear(segG).append(...filters(c, () => {}));
  }

  /** The buttons of the "Show" selector (header on desktop, menu on phones). */
  function filters(c, before) {
    return usefulFilters(filtersOf(choice()), c, state.filtre).map(([key, lib]) => {
      const b = h('button', { class: `trv-filter${state.filtre === key ? ' on' : ''}`, type: 'button',
        'aria-pressed': String(state.filtre === key), dataset: { filtre: key }, title: tp('te.show_filter_tip', { lib: lib.toLowerCase() }) },
      h('span', { text: lib }), h('b', { class: 'trv-chip-n', text: String(c[key]) }));
      b.addEventListener('click', () => { before(); setFilter(key); });
      return b;
    });
  }

  /** The banner of the set filter: what it shows, or why nothing, and "Show all". */
  function banner(v) {
    const x = filterBanner(state.filtre, v.cartes.length, accounts(aShow(), choice()).tout, filtersOf(choice()));
    if (!x) return null;
    const b = h('button', { class: 'btn trv-bandeau-b', type: 'button', text: x.action });
    b.addEventListener('click', () => setFilter('tout'));
    return h('div', { class: `trv-banner${x.vide ? ' vide' : ''}`, role: 'status' }, h('span', { text: x.texte }), b);
  }

  /**
   * The banner of a draft waiting on a block the filter hides: "Go back to it" removes the
   * filter and opens that block with its input.
   */
  function draftBanner(v) {
    const x = hiddenDrafts(state.filtre, v.cartes.flatMap(panelContents).map((b) => b.id), state.blocs.map((b) => b.id), brs.blocs());
    if (!x) return null;
    const b = h('button', { class: 'btn trv-bandeau-b', type: 'button', text: x.action, dataset: { f: 'revenir' },
      'aria-label': tp('te.back_block_aria', { id: x.id }) });
    b.addEventListener('click', () => returnValue(x.id));
    return h('div', { class: 'trv-banner trv-banner-br', role: 'status' }, h('span', { text: x.texte }), b);
  }

  function returnValue(id) {
    state.depuisRetour = false;
    state.filtre = 'tout';
    state.fin = false;
    choose(id, true);
    if (state.mode === 'mobile') openSheet(true); else focusInput();
  }

  function drawMenu() {
    bMenu.setAttribute('aria-expanded', String(state.menu));
    menu.hidden = !state.menu;
    if (!state.menu) return;
    const arch = h('button', { class: `chip trv-arch${state.archives ? ' on' : ''}`, type: 'button', 'aria-pressed': String(state.archives),
      text: state.archives ? tp('te.hide_archived') : tp('te.show_archived') });
    arch.addEventListener('click', () => { state.archives = !state.archives; state.menu = false; drawMenu(); read(); });
    const dl = reading() ? h('button', { class: 'chip trv-arch', type: 'button', text: tp('de.download_md'),
      title: tp('te.save_text_of', { du: words().du }) }) : null;
    if (dl) dl.addEventListener('click', () => {
      state.menu = false;
      drawMenu();
      const content = state.blocs.filter((b) => b.type !== 'attachment').map((b) => b.content || '').join('\n\n');
      downloadMarkdown({ content: content, title: state.doc && state.doc.title, id: docId });
    });
    const mFilters = state.mode === 'mobile' && !reading() ? h('div', { class: 'trv-menu-filters' },
      h('span', { class: 'trv-seg-l', text: tp('te.show') }),
      h('div', { class: 'trv-seg-g', role: 'group', 'aria-label': tp('te.show_blocks_aria') },
        filters(accounts(aShow(), choice()), () => { state.menu = false; drawMenu(); }))) : null;
    // add a file to the document (on phones, the only access)
    const addition = canWrite() ? h('button', { class: 'chip trv-arch trv-ajout-m', type: 'button', text: tp('te.add_file_dots'),
      title: tp('te.add_file_tip', { au: words().au, max: readableSize(SIZE_MAX) }) }) : null;
    if (addition) addition.addEventListener('click', () => { state.menu = false; drawMenu(); chooseFiles(); });
    // "Archive" becomes "Archive for everyone…", confirmed on the origin thread;
    // on an attached thread, replace it with "Detach from this thread".
    const attached = isAttachedDocument(state.doc);
    const archiver = attached
      ? h('button', { class: 'chip trv-arch', type: 'button', text: tp('docs.detach_from_thread'),
        title: tp('docs.detach_tip') })
      : (canWrite() ? h('button', { class: 'chip trv-arch', type: 'button', text: tp('dt.archive_all_dots'),
        title: tp('te.arch_all_tip', { le: words().Le }) }) : null);
    if (archiver) archiver.addEventListener('click', () => (attached ? detachAction(null) : confirmArchiver()));
    // add a section, where one is
    const section = canFile() ? h('button', { class: 'chip trv-arch', type: 'button', text: tp('te.add_section_dots'),
      title: tp('te.add_section_tip') }) : null;
    if (section) section.addEventListener('click', () => { state.menu = false; drawMenu(); sectionDialog(); });
    clear(menu).append(...[...menuActions(), mFilters, dl, section, addition, archiver, arch].filter(Boolean));
  }

  /**
   * the list actions in the ⋯ menu: those the phone bar does not show, Mark "new" again, Put
   * back in my list, It is a note / It is for me.
   */
  function menuActions() {
    const d = state.doc;
    if (!d || d.archived_at) return [];
    const cat = pageCategory(d);
    const filed = !!(state.humain && state.humain.state === 'filed');
    const tel = state.mode === 'mobile';
    const item = (text, help, run) => {
      const b = h('button', { class: 'chip trv-arch trv-liste-m', type: 'button', text: text, title: help });
      b.addEventListener('click', () => { state.menu = false; drawMenu(); run(); });
      return b;
    };
    const out = [];
    if (openThread()) {
      const ep = !!d.pinned_at;
      const bEp = item(ep ? tp('te.pinned_unpin') : tp('te.pin_in_thread'),
        ep ? tp('te.pin_on_touch_tip')
          : tp('de.pin_off_tip'),
        togglePin);
      bEp.classList.toggle('on', ep);
      bEp.setAttribute('aria-pressed', String(ep));
      out.push(bEp);
    }
    if (!filed) {
      out.push(item(tp('te.file_no_reply'), tp('te.file_no_reply_tip'), () => listAction('file')));
    }
    if (tel && cat === 'pour_toi' && !filed && state.suivant) {
      out.push(item(tp('te.next_btn'), tp('te.next_tip', { titre: state.suivant.title }), goNext));
    }
    if (filed) out.push(item(tp('dt.put_back'), tp('te.put_back_tip'), () => listAction('unfile')));
    if (cat !== 'trancher') {
      if (!filed && (!state.humain || state.humain.state !== 'new')) {
        out.push(item(tp('te.mark_new_quoted'), tp('te.mark_new_tip'), () => listAction('new')));
      }
      // a not-filed note already has "It's for me" in the bar
      if (cat !== 'note') out.push(item(tp('te.is_agent_note'), tp('te.is_agent_note_tip'), () => reclassify('agents')));
      else if (filed) out.push(item(tp('dt.is_for_me'), tp('te.for_me_tip'), () => reclassify('human')));
    }
    return out;
  }

  /**
   * Changing filter loses neither the chosen block nor its draft: the block comes back as
   * soon as a filter shows it; hidden, it stays on the right.
   */
  function setFilter(key) {
    state.garde = keptBeforeFilter(state.courant, state.garde);
    state.filtre = key;
    state.fin = false;
    state.courant = state.garde;
    draw();
  }

  function pill(status) {
    return h('span', { class: `trv-sd st-${status === 'none' ? 'none' : statusClass(status)}`, 'aria-hidden': 'true' });
  }

  function drawLeft() {
    if (reading()) {
      const cards = visible().cartes;
      // a single block, the contents follow the titles of its text (drawTitles, after
      // the page)
      if (cards.length < 2) return;
      hostName.classList.remove('read-alone');
      left.hidden = false;
      // a title saying what this menu lists, names without numbers, the block being read lit
      // up (followReading); the blocks of a section under its title, foldable
      const som = h('nav', { class: 'trv-som', 'aria-labelledby': `trv-som-t${docId}` },
        h('div', { class: 'trv-som-k', id: `trv-som-t${docId}`, text: tp('te.in_ce', { ce: words().ce }) }));
      const item = (x) => {
        const n = (x.remarks || []).length;
        const l = h('button', { class: `trv-som-b${x.id === state.lu ? ' on' : ''}${x.archived ? ' archive' : ''}`, type: 'button',
          'aria-current': x.id === state.lu ? 'location' : null, title: `#${x.id} · ${shortName(x, true)}`, dataset: { f: `m${x.id}`, bloc: x.id } },
        h('span', { class: 'n', text: shortName(x, true) }),
        brs.a(x.id) ? draftMark() : null,
        n ? h('span', { class: 't', 'aria-label': remarksLabel(n), text: String(n) }) : null);
        l.addEventListener('click', () => choose(x.id, true));
        wireSwipe(l, x);
        return l;
      };
      for (const s of visible().sections) {
        som.appendChild(s.entete ? tocGroup(s, s.blocs.map(item), s.entete.id === state.lu, 'location')
          : h('div', { class: 'trv-som-gl' }, s.blocs.map(item)));
      }
      const scroll = left.scrollTop;
      // the action (File) is in the top bar, no longer in this column
      clear(left).append(som);
      left.scrollTop = scroll;
      return;
    }
    hostName.classList.remove('read-alone');
    // in grid, the summary goes at the head of thumbnails and the grid serves as contents
    if (grid()) { clear(left); return; }
    left.hidden = false;
    const ch = choice();
    const b = summary(state.blocs, ch);
    const bar = h('div', { class: 'trv-prog', role: 'img', 'aria-label': tn('trv.blocks_decided_of', b.tranches, { total: b.total }) },
      b.parts.map((p) => h('i', { class: p.classe, style: `width:${p.pct}%` })));
    // counters, not buttons: filtering goes through "Show"
    // "N commented" next to the choices, before "to see"
    const counters = h('div', { class: 'trv-cpt' }, [...ch.map((c) => c.cle), 'commente', 'to_review'].map((s) =>
      h('span', { class: `trv-pill st-${statusClass(s)}` }, pill(s),
        accountLabel(s, b.par[s === 'to_review' || s === 'commente' ? s : filterId(s)], ch))));
    // "In this document", the cards under their section title, each group foldable
    const som = h('nav', { class: 'trv-som', 'aria-labelledby': `trv-som-t${docId}` },
      h('div', { class: 'trv-som-k', id: `trv-som-t${docId}`, text: tp('te.in_ce', { ce: words().ce }) }));
    const item = (x) => {
      const l = h('button', { class: `trv-som-b${x.id === state.courant && state.entete === null ? ' on' : ''}${x.archived ? ' archive' : ''}`,
        type: 'button', 'aria-current': x.id === state.courant && state.entete === null ? 'true' : null, title: shortName(x),
        dataset: { f: `m${x.id}`, bloc: x.id } },
      isSection(x) ? ic('section') : pill(x.archived ? 'archive' : ((blockSign(x, blockChoices(x)) || {}).cle || x.status || 'none')),
      h('span', { class: 'n', text: `#${x.id} · ${shortName(x)}` }),
      brs.a(x.id) ? draftMark() : null,
      openOnesOf(x).length && !x.archived ? h('span', { class: 'trv-som-p', title: proposalsLabel(openOnesOf(x).length),
        'aria-label': proposalsLabel(openOnesOf(x).length) }) : null);
      l.addEventListener('click', () => (isHeader(x) ? showBlock(x.id) : choose(x.id, true)));
      wireSwipe(l, x);
      return l;
    };
    for (const s of visible().sections) {
      som.appendChild(s.entete ? tocGroup(s, s.blocs.map(item), state.entete === s.entete.id, 'true')
        : h('div', { class: 'trv-som-gl' }, s.blocs.map(item)));
    }
    const scroll = left.scrollTop;
    const vis = visible();
    const showToc = (vis.cartes || []).length >= 2 || (vis.sections || []).length >= 2;
    left.hidden = !showToc;
    hostName.classList.toggle('no-toc', !showToc);
    if (!showToc) { clear(left); return; }
    // Single progress counter lives in the bottom bar: keep only the clean outline here.
    clear(left).append(som);
    left.scrollTop = scroll;
  }

  /** The sign of a remark typed and not yet sent. */
  function draftMark() {
    return h('span', { class: 'trv-draft', title: tp('te.unsent_remark_tip'), text: tp('te.draft_low') });
  }

  /**
   * A contents group: the section title (it shows it), the chevron that folds its blocks,
   * then its blocks. The fold lives for the life of the screen, without redrawing.
   */
  function tocGroup(s, items, isActive, current) {
    const id = s.entete.id;
    const folded = state.replies.has(id);
    const n = s.blocs.filter((b) => !isHeader(b)).length;
    const list = h('div', { class: 'trv-som-gl', id: `trv-som-g${docId}-${id}`, hidden: folded });
    list.append(...items);
    const fold = h('button', { class: 'trv-som-fold', type: 'button', 'aria-expanded': String(!folded), 'aria-controls': list.id,
      'aria-label': tp(folded ? 'te.expand_sec' : 'te.collapse_sec', { titre: s.titre }), title: tp(folded ? 'te.expand' : 'tm.collapse') }, ic('pli'));
    const bTitle = h('button', { class: `trv-som-b trv-som-st${isActive ? ' on' : ''}${s.entete.archived ? ' archive' : ''}`, type: 'button',
      'aria-current': isActive ? current : null, title: s.titre, dataset: { f: `m${id}`, bloc: id } },
    h('span', { class: 'n', text: s.titre }), n ? h('span', { class: 't', 'aria-label': tn('docs.blocks', n), text: String(n) }) : null);
    bTitle.addEventListener('click', () => (reading() ? choose(id, true) : showBlock(id)));
    wireSwipe(bTitle, s.entete);
    const g = h('div', { class: `trv-som-g${folded ? ' replie' : ''}` },
      h('div', { class: 'trv-som-gt' }, items.length ? fold : h('span', { class: 'trv-som-fold', 'aria-hidden': 'true' }), bTitle), list);
    fold.addEventListener('click', () => {
      const r = !state.replies.has(id);
      if (r) state.replies.add(id); else state.replies.delete(id);
      list.hidden = r;
      g.classList.toggle('replie', r);
      fold.setAttribute('aria-expanded', String(!r));
      fold.setAttribute('aria-label', tp(r ? 'te.expand_sec' : 'te.collapse_sec', { titre: s.titre }));
      fold.title = tp(r ? 'te.expand' : 'tm.collapse');
    });
    return g;
  }

  /**
   * Drag a contents line onto another (desktop, v65 server): a block files after the target;
   * a section leaves with its blocks after the targeted section.
   */
  function wireSwipe(el, b) {
    if (!canFile() || b.archived || state.mode !== 'bureau') return;
    const what = { id: b.id, section: isLiveSection(b) };
    el.draggable = true;
    el.addEventListener('dragstart', (ev) => {
      state.glisse = what;
      if (ev.dataTransfer) { ev.dataTransfer.effectAllowed = 'move'; ev.dataTransfer.setData('text/plain', `#${b.id}`); }
      el.classList.add('swipe');
    });
    el.addEventListener('dragend', () => {
      state.glisse = null;
      el.classList.remove('swipe');
      for (const x of left.querySelectorAll('.cible')) x.classList.remove('cible');
    });
    el.addEventListener('dragover', (ev) => {
      if (!depositMove(state.glisse, what)) return;
      ev.preventDefault();
      if (ev.dataTransfer) ev.dataTransfer.dropEffect = 'move';
      el.classList.add('cible');
    });
    el.addEventListener('dragleave', () => el.classList.remove('cible'));
    el.addEventListener('drop', (ev) => {
      el.classList.remove('cible');
      const d = depositMove(state.glisse, what);
      if (!d) return;
      ev.preventDefault();
      const id = state.glisse.id;
      state.glisse = null;
      file(id, d.after, !!d.with_blocks).then((refusal) => { if (refusal) doSignal(refusal); });
    });
  }

  // -- a document to read, a page
  /** The page header: the document's author, said once. */
  function inHeadReading() {
    const d = state.doc;
    const p = d.owner;
    const n = state.blocs.filter((b) => !b.archived && !isSection(b)).length;
    const nr = (state.remarques || []).length;
    const vmax = maxDocumentVersion(state.blocs);
    return h('div', { class: 'trv-read-head', style: p && p.session_code ? sessionStyle(p.session_code, p.repo) : null },
      p ? h('span', { class: 'trv-av', 'aria-hidden': 'true', text: initials(authorName(p)) }) : null,
      h('span', { text: readingMeta(p ? authorName(p) : '', d.created_at ? when(d.created_at) : '', n) }),
      vmax > 1 ? h('span', { class: 'doc-sign ver', text: `v${vmax}`, title: tp('te.rev_tip', { v: vmax }) }) : null,
      nr ? h('span', { class: 'trv-read-n', text: remarksLabel(nr) }) : null,
      state.mode === 'mobile' ? mToggle : null);
  }

  /**
   * A block of the page: neither border nor background. Its remark is in the margin (visible
   * even without remark: no hover with a finger); its sheet (number, author, time, version)
   * shows on hover, focus, or when chosen.
   */
  function readingBlock(b) {
    const n = (b.remarks || []).length;
    const br = brs.a(b.id);
    const rq = h('button', { class: `trv-rq${n || br ? '' : ' vide'}`, type: 'button', title: tp('te.write_block_tip'), dataset: { f: `r${b.id}` },
      'aria-label': tp('te.write_block_aria', { id: b.id, rem: remarksLabel(n) }) + (br ? tp('te.a_draft_suffix') : '') },
    ic('bulle'), n ? String(n) : null, br ? h('i', { class: 'trv-rq-br', 'aria-hidden': 'true' }) : null);
    rq.addEventListener('click', () => {
      state.cible = b.id;
      state.sigCompo = '';
      state.feuilleVue = 'tout';
      choose(b.id, false);
      if (state.mode === 'mobile') openSheet(true); else focusInput();
    });
    const chosen = state.garde !== null && b.id === state.courant;
    const section = isSection(b);
    // a single-block document is commented by passage or as a whole (the margin foot)
    const alone = visible().cartes.length < 2;
    const el = h('section', { class: `trv-bl${section ? ' trv-bl-section' : ''}${chosen ? ' foc' : ''}${b.archived ? ' archive' : ''}`,
      dataset: { bloc: b.id, f: `c${b.id}` }, tabindex: '-1',
      'aria-label': (section ? tp('te.sec_aria', { titre: headerTitle(b) }) : tp('te.block_n', { id: b.id })) + (b.archived ? tp('te.archived_comma') : '') },
    alone ? null : h('div', { class: 'trv-margin' }, rq),
    previousVerdictAndDiff(b),
    blockBody(b),
    b.type === 'attachment' && b.caption ? h('div', { class: 'trv-leg' }, renderInline(b.caption)) : null,
    h('div', { class: 'trv-bl-meta' }, h('span', {}, `#${b.id} · ${authorName(b.author)} · ${when(b.modified_at || b.created_at)} · `, versionsButton(b),
      b.archived ? ` · ${tp('core.palier_archive')}` : ''), blockActions(b)),
    note(b));
    el.addEventListener('click', (ev) => {
      if (ev.target.closest('button, a, input, textarea, summary, th, .attachment-frame')) return;
      // a text selection stays: rendering would lose it
      const s = getSelection();
      if (s && !s.isCollapsed) return;
      choose(b.id, false);
    });
    el.addEventListener('focusin', () => {
      if (state.mode !== 'bureau' || b.id === state.courant) return;
      let keyboard = false;
      try { keyboard = el.matches(':focus-visible') || !!el.querySelector(':focus-visible'); } catch (e) { keyboard = false; }
      if (keyboard) choose(b.id, false);
    });
    return el;
  }

  // a rendering (reread every 8 s: agent reply, V2, added block) puts what was being read
  // back in sight, not the same number: content changing height above no longer pushes it.
  // Markers: blocks, highlighted passages, text elements (decks-pure).
  const MARKERS_SEL = '.trv-bl[data-bloc], .trv-card[data-bloc], .trv-part[data-bloc], mark.trv-pas[data-p], '
    + '.doc-body p, .doc-body li, .doc-body h1, .doc-body h2, .doc-body h3, .doc-body h4, .doc-body pre, .doc-body blockquote, .doc-body table, .doc-body img';
  function markerKey(el) {
    if (el.tagName === 'MARK') return `m${el.dataset.p}`;
    if (!el.closest('.doc-body')) return `b${el.dataset.bloc}`;
    const b = el.closest('[data-bloc]');
    return `t${b ? b.dataset.bloc : ''}|${el.tagName}|${el.tagName === 'IMG' ? el.getAttribute('src') : el.textContent.slice(0, 200)}`;
  }
  function measureMarkers(zone) {
    const base = zone.getBoundingClientRect().top;
    return [...zone.querySelectorAll(MARKERS_SEL)].filter((el) => el.getClientRects().length)
      .map((el) => ({ cle: markerKey(el), haut: el.getBoundingClientRect().top - base }));
  }
  /**
   * Before a rendering of `zone`: what is being read there (the commented passage first);
   * returns the function that, after rendering, puts it back.
   */
  function keepReading(zone) {
    const scroll = zone.scrollTop;
    const a = document.activeElement;
    const input = a && a.tagName === 'TEXTAREA' ? a.closest('.trv-pc[data-p]') : null;
    const markers = zone.clientHeight ? readingMarkers(measureMarkers(zone), zone.clientHeight, input ? `m${input.dataset.p}` : null) : [];
    return () => {
      zone.scrollTop = scroll;
      const d = markers.length ? readOffset(markers, measureMarkers(zone)) : null;
      if (d) zone.scrollTop = scroll + d;
    };
  }

  /**
   * The page in `zone` (the column on desktop, the pile on phones): the scroll stays where
   * it was, the rendered bodies are the same.
   */
  function drawPage(zone) {
    const putBack = keepReading(zone);
    const cards = visible().cartes;
    // neighboring images as a mosaic, PDFs or archives in pairs
    const page = h('div', { class: 'trv-page' }, inHeadReading(),
      cards.length ? readingGroups(cards).flatMap((g) => (g.genre === 'image'
        ? [h('div', { class: `trv-mos n${g.blocs.length}` }, g.blocs.map((b) => readingBlock(b)))]
        : g.blocs.map((b) => readingBlock(b))))
        : h('p', { class: 'faint trv-empty', text: tp('te.no_blocks_yet', { ce: words().Ce }) }));
    // no more add line under the page: the deck ⋯ menu
    if (zone === center) {
      clear(textCol).append(page);
      if (wasRead.parentNode !== center) clear(center).append(wasRead);
    } else clear(zone).append(page);
    hideFlow();
    state.fils = remarkThreads(state.remarques);
    paintPassages(zone);
    drawTitles(zone);
    if (zone === center) { drawMargin(); place(); }
    putBack();
    renderMermaid();
    setReading();
    // the marker only moves on scroll or choice: a rendering does not move it
    if (state.lu === null || !cards.some((b) => b.id === state.lu)) requestAnimationFrame(() => { state.lu = null; followReading(); });
  }

  /** The phone: the contents chips, the page, the discussion behind a button. */
  function drawMobileReading() {
    mProg.hidden = true;
    filterM.hidden = true;
    mSec.hidden = true;
    clear(mSec);
    stack.dataset.bloc = '';
    const cards = visible().cartes;
    const scrollS = mSom.scrollLeft;
    clear(mSom);
    mSom.hidden = cards.length < 2;
    if (!mSom.hidden) {
      for (const x of cards) {
        const n = (x.remarks || []).length;
        const p = h('button', { class: `trv-msum-b${isSection(x) ? ' section' : ''}${x.id === state.lu ? ' on' : ''}`, type: 'button', title: shortName(x, true),
          'aria-current': x.id === state.lu ? 'location' : null, dataset: { f: `q${x.id}`, bloc: x.id } },
        h('span', { class: 'n', text: shortName(x, true) }), n ? h('span', { class: 't', 'aria-label': remarksLabel(n), text: `· ${n}` }) : null);
        p.addEventListener('click', () => choose(x.id, true));
        mSom.appendChild(p);
      }
      mSom.scrollLeft = scrollS;
    }
    drawPage(stack);
    const n = (state.remarques || []).length;
    // "Remarks · N" opens all remarks and the input on the whole document
    const bDisc = h('button', { class: 'btn trv-m-disc', type: 'button', dataset: { f: 'o-disc' }, hidden: !selBar.hidden,
      'aria-label': `${tp('te.remarks_of', { du: words().du })} : ${remarksLabel(n)}` },
    ic('bulle'), h('span', { text: n ? `${tp('docs.remarks_title')} · ${n}` : tp('docs.remarks_title') }));
    bDisc.addEventListener('click', () => { state.cible = null; openView('tout'); });
    clear(actionsM).append(bDisc, selBar);
  }

  // The block being read lights up in the contents, without redrawing. After a contents
  // choice, smooth scrolling goes through other blocks: the targeted block stays lit until
  // it stops.
  let tracking = 0;
  let upToTargeted = 0;
  const readingZone = () => (state.mode === 'mobile' ? stack : center);
  function followReading() {
    if (state.demonte || !reading() || Date.now() < upToTargeted) return;
    const zone = readingZone();
    const top = zone.getBoundingClientRect().top;
    const boxes = [...zone.querySelectorAll('.trv-bl')].map((el) => ({ id: Number(el.dataset.bloc), haut: el.getBoundingClientRect().top - top }));
    const atEnd = zone.scrollTop > 0 && zone.scrollTop + zone.clientHeight >= zone.scrollHeight - 2;
    const line = readingLine(zone.clientHeight, zone.scrollTop, zone.scrollHeight - zone.clientHeight);
    light(readBlock(boxes, line, atEnd));
    if (state.titres.length >= 2) lightTitle(readBlock(state.titres.map((x, k) => ({ id: k, haut: x.getBoundingClientRect().top - top })), line, atEnd));
  }
  function light(id) {
    if (id === null) return;
    state.lu = id;
    for (const el of [...left.querySelectorAll('.trv-som-b[data-bloc]'), ...mSom.querySelectorAll('.trv-msum-b[data-bloc]')]) {
      const on = el.dataset.bloc === String(id);
      if (on === el.classList.contains('on')) continue;
      el.classList.toggle('on', on);
      if (on) el.setAttribute('aria-current', 'location'); else el.removeAttribute('aria-current');
    }
    // the lit chip stays in the strip, without scrolling the page
    const p = mSom.querySelector('.trv-msum-b[data-bloc].on');
    if (p && !mSom.hidden) {
      const g = p.offsetLeft - 12;
      const d = p.offsetLeft + p.offsetWidth + 12 - mSom.clientWidth;
      if (mSom.scrollLeft > g) mSom.scrollLeft = g;
      else if (mSom.scrollLeft < d) mSom.scrollLeft = d;
    }
  }
  function onScroll() {
    if (!tracking) tracking = requestAnimationFrame(() => { tracking = 0; followReading(); });
  }
  for (const z of [center, stack]) {
    z.addEventListener('scroll', onScroll, { passive: true });
    z.addEventListener('scrollend', () => { upToTargeted = 0; });
  }

  // the highlighted passages and the margin cards: decks-margin.js
  const { modeleTexte: textModel, peindrePassages: paintPassages, ordonner: order, montrerRefus: showRefusal, envoyerRemarque: sendRemark, carteFil: threadCard, dessinerMarge: drawMargin, voirRemarqueEnvoyee: viewRemarkSent, placer: place, allumerPassage: lightPassage, choisirPassage: choosePassage, arreterMarge: stopMargin } = mountMargin({
    etat: state, tid, docId, hote: hostName, centre: center, colTexte: textCol, lu: wasRead, margeTete: headMargin, margeCartes: cardsMargin, ic, abreger: abbreviate, nomCourt: shortName, bloc: block, lecture: reading, mots: words, peutEcrire: canWrite, visibles: visible, zoneLecture: readingZone, lire: read, dessiner: draw, dessinerRemarques: drawRemarks, dialogueAgent: agentDialog, dialogueHistorique: historyDialog, fermerSaisie: closeInput, ouvrirVue: openView,
  });

  /**
   * The contents of a single-block document: the titles of its text, each with the number of
   * remarks of its section.
   */
  function drawTitles(zone) {
    const cards = visible().cartes;
    const body = cards.length === 1 ? zone.querySelector('.trv-bl .doc-body') : null;
    const all = body ? [...body.querySelectorAll('h1, h2, h3, h4')] : [];
    const tier = (x) => Number(x.tagName[1]);
    const min = Math.min(...all.map(tier));
    const tel = state.mode === 'mobile';
    let hs = all.filter((x) => tier(x) <= min + 1);
    // on phones, a strip of chips: the first-level titles, if there are at least two
    if (tel && hs.filter((x) => tier(x) === min).length >= 2) hs = hs.filter((x) => tier(x) === min);
    state.titres = hs.length >= 2 ? hs : [];
    if (cards.length >= 2) return;
    const alone = hs.length < 2;
    if (tel) mSom.hidden = alone;
    else {
      // the action is in the top bar; without titles, the page alone
      hostName.classList.toggle('read-alone', alone);
      left.hidden = alone;
    }
    const target = tel ? mSom : left;
    if (alone) {
      clear(target);
      return;
    }
    const m = textModel(body);
    const posT = hs.map((x) => { const i = m.noeuds.findIndex((n) => x.contains(n)); return i < 0 ? 0 : m.debuts[i]; });
    const n = remarksByTitle(posT, state.fils.filter((f) => f.bloc === cards[0].id && f.genre === 'passage' && f.pos != null)
      .map((f) => ({ pos: f.pos, n: f.remarques.length })));
    const name = (x) => x.textContent.replace(/\s+/g, ' ').trim();
    if (tel) {
      const scroll = mSom.scrollLeft;
      clear(mSom).append(...hs.map((x, k) => {
        const b = h('button', { class: `trv-msum-b${k === state.titreLu ? ' on' : ''}`, type: 'button', title: name(x), dataset: { t: k } },
          h('span', { class: 'n', text: name(x) }), n[k] ? h('span', { class: 't', 'aria-label': remarksLabel(n[k]), text: `· ${n[k]}` }) : null);
        b.addEventListener('click', () => goTitle(k));
        return b;
      }));
      mSom.scrollLeft = scroll;
      return;
    }
    const som = h('nav', { class: 'trv-som', 'aria-labelledby': `trv-som-t${docId}` },
      h('div', { class: 'trv-som-k', id: `trv-som-t${docId}`, text: tp('te.in_ce', { ce: words().ce }) }),
      hs.map((x, k) => {
        const b = h('button', { class: `trv-som-b trv-som-title${tier(x) > min ? ' under' : ''}${k === state.titreLu ? ' on' : ''}`, type: 'button',
          title: name(x), dataset: { t: k } },
        h('span', { class: 'n', text: name(x) }),
        n[k] ? h('span', { class: 't', 'aria-label': remarksLabel(n[k]) }, ic('bulle'), String(n[k])) : null);
        b.addEventListener('click', () => goTitle(k));
        return b;
      }));
    const footer = canWrite() ? h('div', { class: 'trv-som-footer' }, tp('te.select_to_comment'), h('kbd', { text: 'C' })) : null;
    const scroll = left.scrollTop;
    clear(left).append(...[som, footer].filter(Boolean));
    left.scrollTop = scroll;
  }
  function lightTitle(k) {
    if (k === null || k === undefined) return;
    state.titreLu = k;
    for (const el of [...left.querySelectorAll('.trv-som-title'), ...mSom.querySelectorAll('.trv-msum-b[data-t]')]) {
      const on = el.dataset.t === String(k);
      if (on === el.classList.contains('on')) continue;
      el.classList.toggle('on', on);
      if (on) el.setAttribute('aria-current', 'location'); else el.removeAttribute('aria-current');
    }
    const p = mSom.querySelector('.trv-msum-b[data-t].on');
    if (p && !mSom.hidden) {
      const g = p.offsetLeft - 12;
      const d = p.offsetLeft + p.offsetWidth + 12 - mSom.clientWidth;
      if (mSom.scrollLeft > g) mSom.scrollLeft = g;
      else if (mSom.scrollLeft < d) mSom.scrollLeft = d;
    }
  }
  function goTitle(k) {
    const x = state.titres[k];
    if (!x) return;
    upToTargeted = Date.now() + 1200;
    lightTitle(k);
    x.scrollIntoView({ block: 'start', behavior: 'smooth' });
  }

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

  /**
   * The person's selection, if it fits within the text of a single block that can receive a
   * remark: {bloc, ancre, debut, fin, range}.
   */
  function textSelection() {
    const s = getSelection();
    if (!s || s.isCollapsed || !s.rangeCount || !canWrite()) return null;
    const r = s.getRangeAt(0);
    const c = r.commonAncestorContainer;
    const el = c.nodeType === 1 ? c : c.parentElement;
    const body = el && el.closest('.doc-body');
    const bl = body && body.closest('.trv-bl[data-bloc]');
    if (!bl || !readingZone().contains(bl)) return null;
    const directBody = body.parentElement && body.parentElement.parentElement === bl;
    const sectionDescBody = body.parentElement && body.parentElement.classList.contains('trv-sect-tx')
      && body.parentElement.parentElement && body.parentElement.parentElement.parentElement === bl;
    if (!directBody && !sectionDescBody) return null;
    const b = block(Number(bl.dataset.bloc));
    if (!b || b.archived || b.type === 'attachment') return null;
    const m = textModel(body);
    let start = null;
    let end = null;
    m.noeuds.forEach((n, i) => {
      if (!r.intersectsNode(n)) return;
      if (start === null) start = m.debuts[i] + (n === r.startContainer ? r.startOffset : 0);
      end = m.debuts[i] + (n === r.endContainer ? r.endOffset : n.data.length);
    });
    if (start === null || !(end > start)) return null;
    const anchor = anchorOf(m.texte, start, end);
    return anchor ? { bloc: b.id, ancre: anchor, debut: start, fin: end, range: r.cloneRange() } : null;
  }
  function hideFlow() { flow.hidden = true; if (state.mode === 'bureau') state.selection = null; }
  /** "Comment" above the first line of the selection. */
  function showFlow(sel) {
    const ls = [...sel.range.getClientRects()].filter((x) => x.width > 1);
    if (!ls.length) { hideFlow(); return; }
    state.selection = sel;
    flow.hidden = false;
    const base = wasRead.getBoundingClientRect();
    const l = ls[0];
    flow.style.left = `${Math.round(Math.max(8, l.left - base.left + l.width / 2 - flow.offsetWidth / 2))}px`;
    flow.style.top = `${Math.round(l.top - base.top - flow.offsetHeight - 10)}px`;
  }
  function updateSelection() {
    if (state.demonte || !reading() || state.mode !== 'bureau') return;
    const sel = textSelection();
    if (sel) showFlow(sel); else hideFlow();
  }
  textCol.addEventListener('mouseup', () => setTimeout(updateSelection, 0));
  textCol.addEventListener('keyup', (ev) => { if (ev.shiftKey) updateSelection(); });
  flow.addEventListener('mousedown', (ev) => ev.preventDefault());
  flow.addEventListener('click', () => { if (state.selection) openInput(state.selection); });
  const onPress = (ev) => { if (!flow.hidden && !(ev.target.closest && ev.target.closest('.trv-flow'))) hideFlow(); };
  document.addEventListener('mousedown', onPress);

  /**
   * Opens the input on the selected passage: it is highlighted while waiting; on desktop,
   * the input stands in the margin, facing.
   */
  function openInput(sel) {
    if (!sel || !canWrite()) return;
    hideFlow();
    const s = getSelection();
    if (s) s.removeAllRanges();
    state.neuve = { bloc: sel.bloc, ancre: sel.ancre, debut: sel.debut, fin: sel.fin, texte: '', el: null };
    state.passage = null;
    state.reponse = null;
    repaint();
    const ta = state.mode === 'bureau' && state.neuve.el && state.neuve.el.querySelector('textarea');
    if (ta) ta.focus({ preventScroll: true });
  }
  function closeInput() {
    if (!state.neuve) return;
    state.neuve = null;
    repaint();
  }
  function repaint() {
    paintPassages(readingZone());
    if (state.mode === 'bureau') { drawMargin(); place(); }
  }

  /** What the agent receives: the remark as `agora travail lire` shows it to them. */
  function agentDialog(f) {
    const b0 = f.bloc != null ? block(f.bloc) : null;
    const who = b0 ? b0.author : state.doc && state.doc.owner;
    openWindow(tp('tm.agent_view'), (box) => {
      box.addEventListener('submit', (ev) => ev.preventDefault());
      const close = h('button', { class: 'btn', type: 'button', text: tp('common.close') });
      close.addEventListener('click', () => closeWindow());
      return [
        h('p', { class: 'faint trv-agent-p', text: tp('te.agent_view_desc', { auteur: f.bloc != null ? tp('te.block_author_cap') : tp('te.doc_author_cap', { du: words().du }), qui: who ? `, ${authorName(who)},` : '', le: words().le }) }),
        h('span', { class: 'trv-kicker', text: `agora assemblage lire ${tid} ${docId}` }),
        h('pre', { class: 'trv-fen-pre trv-agent', text: f.remarques.map((r) => agentView(r).join('\n')).join('\n\n') }),
        h('div', { class: 'trv-fen-a' }, close)];
    }, 'large');
  }

  // -- phones: touching a passage or its marker opens the sheet; a selection, the "Comment"
  // bar
  function openView(view) {
    state.feuilleVue = view;
    for (const x of stack.querySelectorAll('mark.trv-pas')) x.classList.toggle('actif', x.dataset.p === view);
    openSheet(true);
  }
  stack.addEventListener('click', (ev) => {
    if (!reading() || state.mode !== 'mobile') return;
    const s = getSelection();
    if (s && !s.isCollapsed) return;
    const t = ev.target.closest && ev.target.closest('mark.trv-pas[data-p], .trv-rpr[data-p]');
    if (t && t.dataset.p !== 'neuve') { state.cible = null; openView(t.dataset.p); }
  });
  let selTimer = null;
  function showBar(sel) {
    state.selection = sel;
    // the single view redraws the phone actions: the bar comes back with a selection
    if (sel && !actionsM.contains(selBar)) actionsM.prepend(selBar);
    if (sel) selQ.textContent = `« ${abbreviate(sel.ancre.quote, 90)} »`;
    selBar.hidden = !sel;
    const d = actionsM.querySelector('.trv-m-disc');
    if (d) d.hidden = !!sel;
  }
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

  // -- the single view (#127): a passage selected in a text block card is commented, the
  // remark leaves with its anchor and the passage stays highlighted in the card
  /** The rendered text of a block card, where a passage can be selected. */
  const cardBody = (art) => art.querySelector(':scope > .trv-text > .msg-body');
  /** The selection, if it fits within the text of one block card that can receive a remark. */
  function cardSelection(zone) {
    const s = getSelection();
    if (!s || s.isCollapsed || !s.rangeCount || !canWrite()) return null;
    const r = s.getRangeAt(0);
    const c = r.commonAncestorContainer;
    const el = c.nodeType === 1 ? c : c.parentElement;
    const body = el && el.closest('.msg-body');
    const art = body && body.closest('.trv-part[data-bloc], .trv-card[data-bloc]');
    if (!art || !zone.contains(art) || cardBody(art) !== body) return null;
    const b = block(Number(art.dataset.bloc));
    if (!b || b.archived || b.type === 'attachment' || isSection(b) || readOnlyReasonFor(b)) return null;
    const m = textModel(body);
    const off = selectionOffsets(m.noeuds.map((n, i) => ({
      debut: m.debuts[i], longueur: n.data.length, touche: r.intersectsNode(n),
      depart: n === r.startContainer ? r.startOffset : null, fin: n === r.endContainer ? r.endOffset : null,
    })));
    if (!off) return null;
    const anchor = anchorOf(m.texte, off.debut, off.fin);
    return anchor ? { bloc: b.id, ancre: anchor, range: r.cloneRange() } : null;
  }
  let cardSel = null;
  function hideCardFlow() { cardFlow.hidden = true; cardSel = null; }
  /** Desktop: "Comment" above the first line of the selection. */
  function updateCardSelection() {
    if (state.demonte || reading() || state.mode !== 'bureau') return;
    const sel = cardSelection(center);
    const ls = sel ? [...sel.range.getClientRects()].filter((x) => x.width > 1) : [];
    if (!ls.length) { hideCardFlow(); return; }
    cardSel = sel;
    cardFlow.hidden = false;
    const l = ls[0];
    cardFlow.style.left = `${Math.round(Math.max(8, l.left + l.width / 2 - cardFlow.offsetWidth / 2))}px`;
    cardFlow.style.top = `${Math.round(Math.max(8, l.top - cardFlow.offsetHeight - 10))}px`;
  }
  center.addEventListener('mouseup', () => setTimeout(updateCardSelection, 0));
  center.addEventListener('keyup', (ev) => { if (ev.shiftKey) updateCardSelection(); });
  // the button is fixed to the screen: any scroll (the column or the page) puts it away
  const onCardScroll = () => { if (!cardFlow.hidden) hideCardFlow(); };
  document.addEventListener('scroll', onCardScroll, { capture: true, passive: true });
  cardFlow.addEventListener('mousedown', (ev) => ev.preventDefault());
  cardFlow.addEventListener('click', () => { if (cardSel) commentPassage(cardSel); });
  const onCardPress = (ev) => { if (!cardFlow.hidden && !(ev.target.closest && ev.target.closest('.trv-flow'))) hideCardFlow(); };
  document.addEventListener('mousedown', onCardPress);
  // phones: the selection shows the "Comment" bar
  const onCardSelection = () => {
    if (state.demonte || reading() || state.mode !== 'mobile' || state.feuille) return;
    clearTimeout(selTimer);
    const sel = cardSelection(stack);
    if (sel) { showBar(sel); return; }
    if (!selBar.hidden) selTimer = setTimeout(() => showBar(null), 400);
  };
  document.addEventListener('selectionchange', onCardSelection);

  /** Opens the input of the block on the selected passage, which it quotes. */
  function commentPassage(sel) {
    if (!sel || !canWrite()) return;
    hideCardFlow();
    const s = getSelection();
    if (s) s.removeAllRanges();
    state.passageCarte = { bloc: sel.bloc, ancre: sel.ancre };
    if (state.mode === 'mobile') {
      state.cible = sel.bloc;
      state.sigCompo = '';
      openSheet(true);
      return;
    }
    state.saisieCarte.add(sel.bloc);
    choose(sel.bloc, false);
    draw(true);
    const ta = center.querySelector(`.trv-inline-ta[data-bloc="${sel.bloc}"]`);
    if (ta) ta.focus({ preventScroll: true });
  }
  /** A highlighted passage opens the discussion of its block. */
  function openPassageDiscussion(id) {
    if (state.mode === 'bureau') { openBlockModal(id); return; }
    state.passageCarte = null;
    state.cible = id;
    state.sigCompo = '';
    openSheet(true);
  }
  /** The quote of a passage, above an input or a remark. */
  const passageQuote = (anchor, n, cls = 'trv-pc-quoted') => (anchor && anchor.quote
    ? h('div', { class: cls, text: `« ${abbreviate(anchor.quote, n)} »` }) : null);
  /** The passage awaiting its remark on block `id`, if any. */
  const pendingPassage = (id) => (state.passageCarte && state.passageCarte.bloc === id ? state.passageCarte : null);

  /**
   * Highlights, in each block card of `zone`, the passages its open remarks are anchored on
   * (decks-pure `passageMarks`); a rendering reuses the bodies, so the old marks go first.
   */
  function paintCardPassages(zone) {
    for (const art of zone.querySelectorAll('.trv-card[data-bloc], .trv-part[data-bloc]')) {
      const body = cardBody(art);
      if (!body) continue;
      const old = body.querySelectorAll('mark.trv-pas');
      if (old.length) {
        for (const mk of old) mk.replaceWith(...mk.childNodes);
        body.normalize();
      }
      const b = block(Number(art.dataset.bloc));
      if (!b || b.type === 'attachment' || isSection(b)) continue;
      const rs = (b.remarks || []).filter((r) => r && r.anchor && r.anchor.quote);
      if (!rs.length) continue;
      const m = textModel(body);
      const marks = passageMarks(m.texte, rs);
      // from the last passage to the first, and in each from its last node: a cut node keeps
      // its beginning, earlier offsets stay right
      for (let k = marks.length - 1; k >= 0; k--) {
        const p = marks[k];
        for (let i = m.noeuds.length - 1; i >= 0; i--) {
          const n = m.noeuds[i];
          const cut = nodeSlice(m.debuts[i], n.data.length, p.debut, p.fin);
          if (!cut || !/\S/.test(n.data.slice(cut.de, cut.a))) continue;
          if (cut.a < n.data.length) n.splitText(cut.a);
          const mid = cut.de > 0 ? n.splitText(cut.de) : n;
          const mk = h('mark', { class: 'trv-pas', title: remarksLabel(p.ids.length) });
          mid.parentNode.insertBefore(mk, mid);
          mk.appendChild(mid);
        }
      }
    }
  }

  // -- the grid of a document to decide
  /**
   * Change view; `garder`: the person's choice (toggle, G), not opening a block in the list
   * from its thumbnail.
   */
  function setView(view, keep) {
    if (view === 'page') {
      state.modeForce = 'page';
    } else if (view === 'planche' || view === tp('te.sc_list')) {
      state.modeForce = 'planche';
      state.vue = tp('te.sc_list');
      if (keep) keepView(localStorage(), tp('te.sc_list'));
    } else if (view === tp('te.sc_grid') && !isNatureReading()) {
      state.modeForce = tp('te.sc_grid');
      state.vue = tp('te.sc_grid');
      if (keep) keepView(localStorage(), tp('te.sc_grid'));
    }
    if (modeDoc() === tp('te.sc_grid') && state.mode === 'mobile') state.filtre = 'tout';
    state.fin = false;
    updateHelp();
    draw(true);
    const id = state.courant;
    const el = id !== null ? (state.mode === 'mobile' ? stack : center).querySelector(`[data-bloc="${id}"]`) : null;
    if (el && el.scrollIntoView && state.mode === 'bureau') el.scrollIntoView({ block: 'nearest' });
  }

  /** Open a block in the list from its thumbnail (Enter, double click, tap). */
  function openInList(id) {
    setCurrent(id);
    setView(tp('te.sc_list'), false);
    choose(id, true);
  }

  /**
   * The summary at the head of the grid: decided / total, the bar, and what each choice
   * says.
   */
  function gridSummary() {
    const ch = choice();
    const b = summary(state.blocs, ch);
    const shares = [...ch.map((c) => accountLabel(c.cle, b.par[filterId(c.cle)], ch)), accountLabel('commente', b.par.commente, ch)];
    return h('div', { class: 'trv-g-summary' },
      h('b', { class: 'trv-g-summary-n' }, summaryLabel(b), h('small', { text: tp(b.total > 1 ? 'te.blocks_decided_many' : 'te.blocks_decided_one') })),
      h('div', { class: 'trv-prog', role: 'img', 'aria-label': tn('trv.blocks_decided_of', b.tranches, { total: b.total }) },
        b.parts.map((p) => h('i', { class: p.classe, style: `width:${p.pct}%` }))),
      h('span', { class: 'trv-g-summary-d' }, state.mode === 'mobile' ? null : `${shares.join(' · ')} · `,
        h('b', { text: accountLabel('to_review', b.par.to_review, ch) })),
      state.mode === 'mobile' ? mToggle : null);
  }

  /**
   * The face of a thumbnail: the image (m thumbnail), page 1 of a PDF, the start of a text;
   * its kind top left.
   */
  function thumbnailPreview(b) {
    const p = b.attachment || {};
    if (b.type !== 'attachment') {
      const a = textPreview(b);
      return h('div', { class: 'trv-v-ap md' }, h('span', { class: 'trv-v-genre', text: tp('te.kind_text') }),
        a.titre ? h('b', { text: a.titre }) : null, h('p', { text: a.extrait }));
    }
    return renders.prendre(`g${attachmentKey(b)}`, () => {
      const image = /^image\//.test(p.type || '') && !p.deleted;
      const pdf = p.type === 'application/pdf' && !p.deleted;
      // a video shows its server thumbnail and the play sign; a sound, its speaker; both
      // play with the block open
      const media = p.deleted ? null : rendered(fileOf(p));
      const video = media === 'video';
      const kind = p.deleted ? tp('docs.st_deleted') : image ? String(p.type).replace('image/', '').replace('jpeg', 'jpg') : pdf ? 'pdf'
        : video ? tp('te.kind_video') : media === 'audio' ? 'audio' : p.type === 'application/zip' ? 'zip' : tp('docs.file_noun');
      const ap = h('div', { class: `trv-v-ap ${image || pdf || video ? 'img' : 'file'}${video ? ' vid' : ''}` }, h('span', { class: 'trv-v-genre', text: kind }));
      if (image || pdf || video) {
        const img = h('img', { class: 'trv-v-img', alt: '', draggable: 'false' });
        ap.appendChild(img);
        if (video) ap.appendChild(h('span', { class: 'pfc-reading', 'aria-hidden': 'true' }, icon('lecture', '22')));
        thumbnail(tid, p.id, 'm', 1).then((u) => { img.src = u; ap.classList.add('pret'); }, () => {
          if (video) { img.remove(); return; }
          ap.classList.replace('img', 'file');
          img.remove();
          ap.appendChild(icon(pdf ? 'pdf' : 'fichier', '28'));
        });
      } else {
        ap.append(icon(kind === 'zip' ? 'archive' : kind === 'audio' ? 'audio' : 'fichier', '28'), h('span', { class: 'trv-v-name', text: p.name || 'fichier' }));
      }
      return ap;
    });
  }

  /**
   * A thumbnail: its status as a tag (choice color) and edge, discarded dimmed; the chosen
   * thumbnail carries the decision buttons of the list and the remark (desktop).
   */
  function blockThumbnail(b) {
    const ch = choice();
    const s = b.archived ? { cle: 'archive', libelle: tp('te.archived_cap') } : (blockSign(b, ch) || { cle: 'to_review', libelle: tp('trv.st_to_see') });
    const chosen = b.id === state.courant && state.entete === null;
    const n = (b.remarks || []).length;
    const np = openOnesOf(b).length;
    // a text carries its title at the head of the thumbnail; an attachment, its caption at
    // the foot
    const signs = [
      np && !b.archived ? h('span', { class: 'trv-v-prop', title: proposalsLabel(np), 'aria-label': proposalsLabel(np) }, ic('proposition'), String(np)) : null,
      n ? h('span', { class: 'trv-v-rq', 'aria-label': remarksLabel(n) }, ic('bulle'), String(n)) : null,
      brs.a(b.id) ? h('i', { class: 'trv-rq-br', title: tp('te.unsent_remark_tip') }) : null];
    const sig = h('span', { class: 'trv-v-s', text: `${authorName(b.author)} · ${when(b.modified_at || b.created_at)} · v${b.version}` });
    const art = h('article', { class: `trv-v st-${s.cle}${chosen ? ' foc' : ''}${b.status === 'discarded' && !b.archived ? ' ecarte' : ''}${b.archived ? ' archive' : ''}`,
      dataset: { bloc: b.id, f: `c${b.id}` }, tabindex: '-1', 'aria-label': `${tp('te.block_n', { id: b.id })}, ${s.libelle.toLowerCase()}` },
    h('div', { class: 'trv-v-frame' }, thumbnailPreview(b),
      h('span', { class: `trv-v-st st-${s.cle}` }, STATUS_ICON[s.cle] ? ic(STATUS_ICON[s.cle]) : pill(s.cle), h('span', { class: 'trv-v-st-l', text: s.libelle })),
      h('span', { class: 'trv-num trv-v-num', text: `#${b.id}` })),
    h('div', { class: 'trv-v-p' },
      b.type === 'attachment' ? [h('div', { class: 'trv-v-t' }, h('b', { text: shortName(b) }), signs), sig]
        : h('div', { class: 'trv-v-t' }, sig, signs),
      chosen && state.mode === 'bureau' ? [note(b), decision(b), np ? h('div', { class: 'trv-v-g' }, propositionsMark(b)) : null] : null));
    art.addEventListener('click', (ev) => {
      if (ev.target.closest('button, a')) return;
      if (state.mode === 'mobile') openInList(b.id); else choose(b.id, false);
    });
    art.addEventListener('dblclick', (ev) => {
      if (ev.target.closest('button, a') || state.mode !== 'bureau') return;
      openInList(b.id);
    });
    return art;
  }

  /**
   * The grid in `zone`: the summary, then sections as full-width intertitles and their
   * thumbnails.
   */
  function drawGrid(v, zone) {
    const scroll = zone.scrollTop;
    clear(zone);
    zone.appendChild(gridSummary());
    if (!state.blocs.length) {
      zone.appendChild(h('p', { class: 'faint trv-empty', text: tp('te.no_blocks_yet', { ce: words().Ce }) }));
      return;
    }
    for (const ban of [banner(v), draftBanner(v)]) if (ban) zone.appendChild(ban);
    const g = h('div', { class: 'trv-grid', style: `--cols:${gridColumns(state.mode)}` });
    for (const s of v.sections) {
      if (s.entete) g.appendChild(h('div', { class: 'trv-g-title' }, header(s.entete, s)));
      for (const b of s.blocs) g.appendChild(isSection(b) ? h('div', { class: 'trv-g-title' }, header(b)) : blockThumbnail(b));
    }
    zone.appendChild(g);
    zone.scrollTop = scroll;
    renderMermaid();
  }

  /** The thumbnail ids of each section, for the arrows. */
  const gridGroups = () => visible().sections.map((s) => s.blocs.filter((b) => !isSection(b)).map((b) => b.id));
  /** The columns the grid shows (fewer on a narrow desktop). */
  function viewsColumns() {
    const g = (state.mode === 'mobile' ? stack : center).querySelector('.trv-grid');
    const n = g ? getComputedStyle(g).gridTemplateColumns.split(' ').filter(Boolean).length : 0;
    return n || gridColumns(state.mode);
  }

  /**
   * The phone in grid: two columns, status as an icon; at the bottom, the discussion and
   * "Decide the N to see", which switches to cards.
   */
  function drawMobileGrid(v) {
    mProg.hidden = true;
    mSom.hidden = true;
    mSec.hidden = true;
    clear(mSec);
    const ban = [banner(v), draftBanner(v)].filter(Boolean);
    clear(filterM);
    filterM.hidden = true;
    stack.dataset.bloc = '';
    drawGrid({ ...v }, stack);
    if (ban.length) stack.insertBefore(h('div', { class: 'trv-g-ban' }, ban), stack.children[1] || null);
    const n = (state.remarques || []).length;
    const remainder = accounts(aShow(), choice()).to_review;
    const bDisc = h('button', { class: 'btn trv-m-disc', type: 'button', dataset: { f: 'o-disc' }, 'aria-label': `${tp('te.disc_of', { du: words().du })} : ${remarksLabel(n)}` },
      ic('bulle'), h('span', { text: n ? `${tp('te.discussion')} · ${n}` : tp('te.discussion') }));
    bDisc.addEventListener('click', () => { state.cible = null; state.sigCompo = ''; openSheet(true); });
    const bTr = h('button', { class: 'btn primary trv-m-decide', type: 'button', dataset: { f: 'o-trancher' } },
      h('span', { text: decideRestLabel(remainder) }));
    bTr.addEventListener('click', () => {
      state.filtre = remainder ? 'to_review' : 'tout';
      const first = filteredView(aShow(), state.filtre, choice()).cartes[0];
      state.garde = null;
      state.courant = first ? first.id : null;
      setView(tp('te.sc_list'), false);
    });
    clear(actionsM).append(h('div', { class: 'trv-g-footer' }, bDisc, bTr));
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

  function drawCenter(v) {
    const cols = boardCols();
    const putBack = keepReading(center);
    clear(center);
    if (!state.blocs.length) {
      center.appendChild(h('p', { class: 'faint trv-empty', text: tp('te.no_blocks_yet', { ce: words().Ce }) }));
      return;
    }
    // Filters sit right above the blocks.
    if (!isNatureReading() && !seg.hidden) {
      center.appendChild(h('div', { class: 'trv-filters-bar' }, seg));
    }
    for (const ban of [banner(v), draftBanner(v)]) if (ban) center.appendChild(ban);
    // a row of panels anywhere widens every chapter: their edges stay in line
    const rowsOf = new Map(laidOut() ? v.sections.map((s) => [s, laidOutRows(s.blocs, state.blocs)]) : []);
    const wide = [...rowsOf.values()].flat().some((r) => r.length > 1) ? 2 : cols;
    for (const s of v.sections) {
      const placed = rowsOf.get(s);
      const sec = h('section', { class: `trv-section${s.entete && isSection(s.entete) ? ' section' : ''}${wide > 1 ? ` cols-${wide}` : ''}` });
      if (s.entete) sec.appendChild(header(s.entete, s));
      const isImageBlock = (b) => !!(b && b.type === 'attachment' && b.attachment && classifyDeckAttachment(b.attachment) === 'image');
      const hasImages = (s.blocs || []).some(isImageBlock);
      if (cols > 1 && hasImages) {
        const tiles = h('div', { class: `trv-tiles cols-${cols} size-${state.imgSize}` },
          (s.blocs || []).map((b) => {
            if (isSection(b)) {
              const hdr = header(b);
              hdr.classList.add('trv-card-full');
              return hdr;
            }
            const img = isImageBlock(b);
            const c = card(b, img);
            if (!img) c.classList.add('trv-card-full');
            return c;
          }));
        sec.appendChild(tiles);
      } else {
        for (const r of placed || rowList(s.blocs, 1)) {
          sec.appendChild(h('div', { class: `trv-row${r.length > 1 ? ` side n${Math.min(r.length, 3)}` : ''}` },
            r.map((b) => (isSection(b) ? header(b) : card(b, r.length > 1)))));
        }
      }
      center.appendChild(sec);
    }
    putBack();
    renderMermaid();
    if (state.modalBloc !== null) renderBlockModal();
  }

  /**
   * A section heading: a click chooses it and shows its remarks on the right, without status
   * buttons. A real section reads as an intertitle (its title, description, number of
   * blocks) and can be moved. `s`: its group, if it opens the view.
   */
  function header(b, s = null) {
    const n = (b.remarks || []).length;
    const roReason = readOnlyReasonFor(b);
    const rqState = blockCommentButtonState({ readOnlyReason: roReason, remarkCount: n });
    const rq = h('button', { class: 'trv-rq', type: 'button', disabled: rqState.disabled,
      title: roReason ? rqState.title : tp('te.sec_remarks_tip'), dataset: { f: `r${b.id}` },
      'aria-label': tp('te.sec_rem_aria', { id: b.id, rem: remarksLabel(n) }) + (brs.a(b.id) ? tp('te.a_draft_suffix') : '') },
    ic('bulle'), n ? String(n) : null, brs.a(b.id) ? h('i', { class: 'trv-rq-br', 'aria-hidden': 'true' }) : null);
    rq.addEventListener('click', () => {
      if (rqState.mode === 'disabled') return;
      if (rqState.mode === 'modal_readonly') { openBlockModal(b.id); return; }
      state.cible = b.id;
      state.sigCompo = '';
      chooseHeader(b.id);
      if (state.mode !== 'mobile') focusInput();
    });
    const section = isSection(b);
    const count = section && s ? s.blocs.filter((x) => !isHeader(x) && !x.archived).length : null;
    const el = h('div', { class: `trv-header${section ? ' trv-section-block' : ''}${b.archived ? ' archive' : ''}${state.entete === b.id ? ' foc' : ''}`,
      dataset: { bloc: b.id, f: `e${b.id}` }, tabindex: '-1', 'aria-label': section ? tp('te.sec_aria', { titre: headerTitle(b) }) : null },
    section ? sectionBody(b) : renderedText(b.id, b.content, 'msg-body trv-md'),
    h('div', { class: 'trv-header-footer' },
      h('div', { class: 'trv-meta' }, [section ? (count !== null ? `${tn('docs.blocks', count)} · ` : 'section · ') : null,
        `#${b.id} · ${authorName(b.author)} · `, versionsButton(b), b.archived ? tp('te.archived_suffix') : null]),
      h('div', { class: 'trv-header-g' }, blockActions(b), rq)));
    el.addEventListener('click', (ev) => {
      if (ev.target.closest('button, a')) return;
      chooseHeader(b.id);
    });
    return el;
  }

  /** Choose a heading: its remarks on the right (on phones, the sheet). */
  function chooseHeader(id) {
    state.entete = id;
    draw();
    if (state.mode === 'mobile') openSheet(true);
  }

  /**
   * The title and description of a section; also the attachment it carries: the context
   * image, beside its text, caption below; a PDF or archive as a card under the text. The
   * frame passes from one rendering to the next (like blocks).
   */
  function sectionAttachment(b) {
    const p = b.attachment && !b.attachment.deleted ? fileOf(b.attachment) : null;
    if (!p) return null;
    return renders.prendre(`s${b.id}|${p.id}`, () => {
      const caption = b.caption ? h('div', { class: 'trv-leg' }, renderInline(b.caption)) : null;
      if (/^image\//.test(p.type || '')) {
        // the image of a section opens in the deck's sequence (it counts there, at its
        // place); the bar: the remark only, a section is not decided
        return h('div', { class: 'trv-section-img' },
          imageFrame(tid, p, { taille: 'm', visio: () => {
            const images = documentImages(state.blocs);
            return { liste: images, index: imageRank(images, b.id), repondre: false, assemblage: videoWorkshop(b) };
          } }), caption);
      }
      return h('div', { class: 'trv-section-file' },
        fileCard(tid, p,
          { fiche: () => h('div', { class: 'trv-img' },
            h('div', { class: 'trv-sheet-card faint', text: p.name || tp('pieces.kind_file') }),
            h('span', { class: 'trv-num', text: `#${b.id}` })), num: b.id, legende: b.caption }));
    });
  }

  function sectionBody(b) {
    const d = headerBody(b);
    const attachment = sectionAttachment(b);
    const image = attachment && attachment.classList.contains('trv-section-img');
    return h('div', { class: `trv-section-c${image ? ' with-image' : ''}` },
      h('div', { class: 'trv-sect-tx' }, h('h2', { class: 'trv-section-t', text: headerTitle(b) }),
        d ? renderedText(b.id, d, `msg-body trv-md trv-section-d${reading() ? ' doc-body' : ''}`) : null),
      attachment);
  }

  /**
   * "Move…" of a block or section: the places window (v65 server, open thread); nothing
   * otherwise.
   */
  function moveButton(b) {
    if (!canFile() || b.archived) return null;
    const x = h('button', { class: 'trv-exp', type: 'button', dataset: { f: `d${b.id}` }, title: tp('te.move_dots'),
      'aria-label': isLiveSection(b) ? tp('te.move_sec_aria', { titre: headerTitle(b) }) : tp('te.move_block_aria', { id: b.id }) },
    ic('deplacer'), h('span', { text: tp('te.move_btn') }));
    x.addEventListener('click', (ev) => { ev.stopPropagation(); moveDialog(b.id); });
    return x;
  }

  // -- proposals (v65 server)
  const canCorrect = (b) => canWrite() && proposable(b) && !b.archived;

  /**
   * The actions of a block, beside its signature: its open proposals, and, in a deck to
   * decide, the ⋯ menu holding Correct, Move and history: the card only shows the human
   * deciding and commenting. A document to read keeps its actions inline.
   */
  function blockActions(b) {
    const g = [propositionsMark(b), reading() ? correctButton(b) : blockMenuButton(b),
      ...(reading() ? [moveButton(b)] : [])].filter(Boolean);
    return g.length ? h('span', { class: 'trv-gb' }, g) : null;
  }

  /**
   * The ⋯ menu of the block: Correct the text, Move…, History (version N). Only one open at
   * a time (`etat.menuBloc`); it closes on click elsewhere and on Escape.
   */
  function blockMenuButton(b) {
    const items = [
      canCorrect(b) ? { cle: 'corriger', ic: 'crayon', texte: tp('te.edit_text'), note: tp('te.applies_now'),
        agir: () => correctDialog(b.id) } : null,
      canFile() && !b.archived ? { cle: 'deplacer', ic: 'deplacer', texte: tp('te.move_dots'),
        agir: () => moveDialog(b.id) } : null,
      { cle: 'historique', ic: 'doc', texte: tp('te.history_ver', { v: b.version }),
        agir: () => historyDialog(b.id) },
    ].filter(Boolean);
    const opened = state.menuBloc === b.id;
    const what = isLiveSection(b) ? tp('trv.the_section', { nom: headerTitle(b) }) : tp('te.the_block', { id: b.id });
    const x = h('button', { class: `trv-menu3-b${opened ? ' on' : ''}`, type: 'button', dataset: { f: `x${b.id}` },
      'aria-label': tp('te.more_actions_on', { quoi: what }), 'aria-haspopup': 'true', 'aria-expanded': String(opened),
      title: tp('te.more_actions') }, ic('points'));
    x.addEventListener('click', (ev) => {
      ev.stopPropagation();
      state.menuBloc = opened ? null : b.id;
      draw();
    });
    if (!opened) return x;
    const menu = h('div', { class: 'trv-menu3', role: 'menu', 'aria-label': tp('te.more_actions_on', { quoi: what }) },
      items.map((it) => {
        const y = h('button', { class: 'trv-menu3-i', type: 'button', role: 'menuitem',
          dataset: { f: `x${b.id}-${it.cle}` } },
        ic(it.ic), h('span', { class: 'trv-menu3-t' }, h('span', { text: it.texte }),
          it.note ? h('small', { class: 'trv-menu3-n', text: it.note }) : null));
        y.addEventListener('click', (ev) => {
          ev.stopPropagation();
          state.menuBloc = null;
          draw();
          it.agir();
        });
        return y;
      }));
    return h('span', { class: 'trv-menu3-frame' }, x, menu);
  }

  /** The discreet sign of a block carrying open proposals: it opens them. */
  function propositionsMark(b) {
    const n = openOnesOf(b).length;
    if (!n || b.archived) return null;
    const x = h('button', { class: 'trv-prop', type: 'button', dataset: { f: `p${b.id}` }, title: tp('te.read_decide'),
      'aria-label': tp('te.props_block_aria', { p: proposalsLabel(n), id: b.id }) }, ic('proposition'), h('span', { text: proposalsLabel(n) }));
    x.addEventListener('click', (ev) => { ev.stopPropagation(); propositionDialog(b.id); });
    return x;
  }

  function correctButton(b) {
    if (!canCorrect(b)) return null;
    const x = h('button', { class: 'trv-exp', type: 'button', dataset: { f: `k${b.id}` }, title: tp('te.edit_tip'),
      'aria-label': isSection(b) ? tp('te.edit_sec_aria', { titre: headerTitle(b) }) : tp('te.edit_block_aria', { id: b.id }) },
    ic('crayon'), h('span', { text: tp('te.edit_btn') }));
    x.addEventListener('click', (ev) => { ev.stopPropagation(); correctDialog(b.id); });
    return x;
  }

  /**
   * "version N" of the signature opens the block history; in a deck to decide, history lives
   * in the block ⋯: the text is no longer clickable.
   */
  /** Previous verdict badge + inline diff when a decided block was updated in place. */
  function previousVerdictAndDiff(b) {
    const pv = b && b.previous_verdict;
    const hasDiff = b && b.type !== 'attachment' && typeof b.previous_content === 'string'
      && b.previous_content !== (b.content || '') && !state.masquerDiff;
    if (!pv && !hasDiff) return null;
    const nodes = [];
    if (pv && pv.status) {
      const ch = blockChoices(b).find((c) => c.cle === pv.status);
      const stLabel = ch ? ch.libelle : pv.status;
      nodes.push(h('div', { class: 'trv-prev-verdict' },
        h('span', { class: 'trv-prev-verdict-badge', text: tp('te.prev_verdict', { v: pv.version, st: stLabel }) })));
    }
    if (hasDiff) {
      const d = blockLineDiff(b.previous_content, b.content || '');
      if (d.lines.length) {
        const signs = { ajout: '+', retrait: '−', contexte: ' ', saut: '…' };
        const prevV = (pv && pv.version) || Math.max(1, (b.version || 2) - 1);
        nodes.push(h('details', { class: 'trv-diff trv-ver-diff', open: !!pv },
          h('summary', { class: 'trv-diff-b' },
            h('span', { class: 'trv-ver-diff-t', text: tp('te.ver_diff_label', { v: prevV }) }),
            h('span', { class: 'add-act', text: `+${d.ajouts}` }),
            h('span', { class: 're', text: `−${d.retraits}` })),
          d.lines.map((l) => h('div', { class: `trv-diff-l ${l.genre}` },
            h('span', { class: 'trv-diff-s', 'aria-hidden': 'true', text: signs[l.genre] }),
            h('span', { class: 'trv-diff-t', text: l.genre === 'saut' ? '' : l.texte })))));
      }
    }
    return nodes.length ? h('div', { class: 'trv-ver-banner' }, ...nodes) : null;
  }

  function versionsButton(b) {
    if (!reading()) return h('span', { text: `version ${b.version}` });
    const x = h('button', { class: 'trv-to', type: 'button', dataset: { f: `v${b.id}` }, title: tp('te.block_history'),
      'aria-label': tp('te.ver_hist_aria', { v: b.version, id: b.id }), text: `version ${b.version}` });
    x.addEventListener('click', (ev) => { ev.stopPropagation(); historyDialog(b.id); });
    return x;
  }

  const windowName = (b) => (isLiveSection(b) ? tp('trv.the_section', { nom: headerTitle(b) }) : `#${b.id} · ${shortName(b)}`);
  const nameIt = (a) => {
    try { return a ? String(authorName(a) || '').trim() : ''; } catch (e) { return ''; }
  };

  /**
   * "Correct…": the text (the caption of an attachment) to rework, an optional reason; the
   * correction applies right away. A 409 keeps the typed text and shows the current text, to
   * start again.
   */
  function correctDialog(id) {
    const b0 = block(id);
    if (!b0 || !canCorrect(b0)) return;
    let base = b0;
    const caption = correctedField(b0) === 'legende';
    openWindow(tp('te.edit_dlg_title', { nom: windowName(b0) }), (box, say) => {
      const input = caption
        ? h('input', { type: 'text', maxlength: String(CAPTION_MAX), autocomplete: 'off', placeholder: tp('te.caption_ph') })
        : h('textarea', { rows: isSection(b0) ? '5' : '12', class: 'trv-fen-text' });
      input.value = textToCorrect(b0);
      const reason = h('input', { type: 'text', maxlength: String(REASON_MAX), autocomplete: 'off', placeholder: tp('te.reason_ph') });
      const author = nameIt(b0.owner || b0.author);
      const current = h('div', { class: 'trv-fen-current', hidden: true });
      const showCurrent = (b) => {
        const takeBack = h('button', { class: 'btn small', type: 'button', text: tp('te.reset_current') });
        takeBack.addEventListener('click', () => { input.value = textToCorrect(b); input.focus(); });
        clear(current).append(h('div', { class: 'trv-fen-current-h' }, h('span', { text: tp('te.current_text_v', { v: b.version }) }), takeBack),
          h('pre', { class: 'trv-fen-pre', text: textToCorrect(b) || tp('te.empty_paren') }));
        current.hidden = false;
      };
      const footer = windowFooter(box, tp('te.apply_edit'), async () => {
        const c = correctionBody(base, input.value, reason.value);
        if (c.erreur) { input.focus(); return c.erreur; }
        try {
          const r = await api('POST', correctPath(tid, id), c.corps);
          const after = r && r.block;
          if (after) state.blocs = replaceBlock(state.blocs, mergeConflict(block(id), after));
          closeWindow();
          const v = after ? tp('te.block_now_v', { id, v: after.version }) : '';
          doSignal(tp('te.edit_applied', { v }) + (r && r.woken ? ` ${tp('te.notified', { qui: author || tp('te.block_author_cap') })}` : ''), 'ok');
          draw(true);
          read();
          return null;
        } catch (e) {
          const p = staleState(e);
          if (p) {
            base = p.bloc;
            state.blocs = replaceBlock(state.blocs, mergeConflict(block(id), p.bloc));
            draw();
            showCurrent(p.bloc);
            return tp('te.edit_conflict', { qui: nameIt(p.bloc.modified_by) || tp('trv.someone_cap'), v: p.version });
          }
          if (archivedDocumentMessage(e)) read();
          return proposalRefusal(e, words());
        }
      }, say);
      return [h('p', { class: 'trv-fen-notice', text: tp('te.edit_notice', { qui: author || tp('te.block_author_low') }) }),
        h('label', { class: 'trv-fen-l' }, h('span', { text: caption ? tp('te.lbl_caption') : isSection(b0) ? tp('te.lbl_title_desc') : tp('te.lbl_text_md') }), input),
        current,
        h('label', { class: 'trv-fen-l' }, h('span', { text: tp('te.lbl_reason') }), reason), footer];
    }, 'large');
  }

  /** A proposal read: who, why, the diff; Accept, Refuse (optional reason). */
  function propositionCard(p, id) {
    const lines = diffLines(p.diff);
    const bd = diffSummary(lines);
    const signs = { ajout: '+', retrait: '−', contexte: '', saut: '⋯' };
    const stale = h('p', { class: 'trv-fen-err', role: 'status', hidden: !staleNotice(p), text: staleNotice(p) || '' });
    const body = p.operation === 'archive'
      ? h('p', { class: 'trv-prop-arch', text: tp('te.prop_arch_explain') })
      : lines.length ? h('div', { class: 'trv-diff', role: 'group', 'aria-label': `${tn('te.lines_added', bd.ajouts)}, ${tn('te.lines_removed', bd.retraits)}` },
        h('div', { class: 'trv-diff-b' }, h('span', { class: 'add-act', text: `+${bd.ajouts}` }), h('span', { class: 're', text: `−${bd.retraits}` }),
          h('span', { class: 'faint', text: p.caption != null && p.content == null ? tp('te.on_caption') : tp('te.lines_low') })),
        lines.map((l) => h('div', { class: `trv-diff-l ${l.genre}` }, h('span', { class: 'trv-diff-s', 'aria-hidden': 'true', text: signs[l.genre] }),
          h('span', { class: 'trv-diff-t', text: l.genre === 'saut' ? '' : l.texte }))))
        : h('p', { class: 'faint', text: tp('te.no_diff') });
    const cause = h('input', { type: 'text', maxlength: String(REASON_MAX), autocomplete: 'off', hidden: true,
      placeholder: tp('te.refuse_reason_ph'), 'aria-label': tp('te.refuse_reason_aria') });
    const refuse = h('button', { class: 'btn', type: 'button', text: tp('te.refuse') });
    const accept = h('button', { class: 'btn primary', type: 'button', text: tp('te.accept') });
    const err = h('p', { class: 'trv-fen-err', role: 'alert', hidden: true });
    const freeze = () => {
      const open = decidableItem(p) && canWrite();
      accept.disabled = !open || !!p.stale;
      refuse.disabled = !open;
    };
    freeze();
    const author = nameIt(p.author) || tp('te.its_author');
    async function decide(action) {
      accept.disabled = true;
      refuse.disabled = true;
      err.hidden = true;
      const r = cause.value.trim();
      try {
        const rep = await api('POST', decidePath(tid, p.id, action), action === 'reject' && r ? { reason: r } : {});
        const x = block(id);
        if (rep && rep.block) state.blocs = replaceBlock(state.blocs, mergeConflict(x, rep.block));
        else if (x) state.blocs = replaceBlock(state.blocs, { ...x, open_proposals: openOnesOf(x).filter((n) => n !== p.id) });
        closeWindow();
        const what = action === 'accept'
          ? tp('te.prop_accepted_msg', { pid: p.id, v: rep && rep.block ? tp('te.block_now_v', { id, v: rep.block.version }) : '' })
          : tp('te.prop_refused_msg', { pid: p.id });
        doSignal(what + (rep && rep.woken ? ` ${tp('te.notified', { qui: author[0].toUpperCase() + author.slice(1) })}` : ''), 'ok');
        draw(true);
        read();
      } catch (e) {
        const x = staleState(e);
        if (x) {
          state.blocs = replaceBlock(state.blocs, mergeConflict(block(id), x.bloc));
          p = { ...p, stale: true, block_version: x.version };
          stale.textContent = staleNotice(p);
          stale.hidden = false;
          draw();
        } else {
          if (e && e.body && e.body.error === 'proposal_closed') { p = { ...p, state: e.body.state || 'close' }; read(); }
          err.textContent = proposalRefusal(e, words());
          err.hidden = false;
          if (archivedDocumentMessage(e)) read();
        }
        freeze();
      }
    }
    accept.addEventListener('click', () => decide('accept'));
    refuse.addEventListener('click', () => {
      if (cause.hidden) {
        cause.hidden = false;
        refuse.textContent = tp('te.refuse_prop');
        cause.focus();
        return;
      }
      decide('reject');
    });
    cause.addEventListener('keydown', (ev) => { if (ev.key === 'Enter') { ev.preventDefault(); decide('reject'); } });
    return h('section', { class: 'trv-prop-c', 'aria-label': `Proposition ${p.id}` },
      h('div', { class: 'trv-prop-h' }, h('b', { text: proposalTitle(p, nameIt) }), h('span', { class: 'faint', text: `#${p.id} · ${when(p.at)}` })),
      p.reason ? h('p', { class: 'trv-prop-reason', text: p.reason }) : null,
      stale, body, cause, err,
      h('div', { class: 'trv-fen-a' }, refuse, accept));
  }

  /** The open proposals of a block, read one by one. */
  function propositionDialog(id) {
    const b0 = block(id);
    const ps = openOnesOf(b0);
    if (!b0 || !ps.length) return;
    openWindow(tp('te.props_dlg_title', { p: ps.length > 1 ? proposalsLabel(ps.length) : tp('te.one_proposal'), nom: windowName(b0) }), (box) => {
      box.addEventListener('submit', (ev) => ev.preventDefault());
      const list = h('div', { class: 'trv-props' }, h('p', { class: 'faint', text: tp('common.loading') }));
      const close = h('button', { class: 'btn', type: 'button', text: tp('common.close') });
      close.addEventListener('click', () => closeWindow());
      Promise.all(ps.map((p) => api('GET', proposalPath(tid, p)).catch((e) => ({ id: p, erreur: e })))).then((items) => {
        if (!state.fenetre || !list.isConnected) return;
        clear(list).append(...items.map((x) => (x.erreur
          ? h('p', { class: 'trv-fen-err', text: `Proposition #${x.id} : ${proposalRefusal(x.erreur, words())}` }) : propositionCard(x, id))));
        const first = list.querySelector('button:not(:disabled)');
        if (first) first.focus({ preventScroll: true });
      });
      return [list, h('div', { class: 'trv-fen-a' }, close)];
    }, 'large');
  }

  /**
   * The history of a block: its versions, most recent first; the one a proposal wrote says
   * so.
   */
  function historyDialog(id) {
    const b0 = block(id);
    if (!b0) return;
    openWindow(tp('te.hist_dlg_title', { nom: windowName(b0) }), (box) => {
      box.addEventListener('submit', (ev) => ev.preventDefault());
      const list = h('ol', { class: 'trv-hist' }, h('li', { class: 'faint', text: tp('common.loading') }));
      const close = h('button', { class: 'btn', type: 'button', text: tp('common.close') });
      close.addEventListener('click', () => closeWindow());
      api('GET', versionsPath(tid, id)).then((r) => {
        if (!list.isConnected) return;
        const versionItems = (r && (r.versions || r.items)) || [];
        clear(list).append(...recentVersions(versionItems).map((v) => {
          const l = versionLine(v, nameIt, blockChoices(b0));
          const hasAttachment = v.attachment != null || v.piece_id != null;
          const text = ['add', 'edit'].includes(v.operation) ? (hasAttachment ? v.caption : v.content) : null;
          return h('li', { class: `trv-hist-l${l.proposition ? ' prop' : ''}` },
            h('span', { class: 'trv-hist-v', text: `v${v.version}` }),
            h('div', { class: 'trv-hist-c' },
              h('div', { class: 'trv-hist-q' }, h('b', { text: l.quoi }), h('span', { class: 'faint', text: when(v.at) })),
              l.proposition ? h('span', { class: 'trv-hist-p' }, ic('proposition'), l.proposition) : null,
              text ? h('details', { class: 'trv-hist-d' }, h('summary', { text: hasAttachment ? tp('te.see_caption') : tp('te.see_text') }),
                h('pre', { class: 'trv-fen-pre', text: text })) : null));
        }));
      }, (e) => { if (list.isConnected) clear(list).append(h('li', {}, errorBox(e))); });
      return [list, h('div', { class: 'trv-fen-a' }, close)];
    }, 'large');
  }

  /**
   * The context the viewer places under the image of a block (a bar under the image): the
   * choices of the shown block with their shortcut and color (none for a section or a panel
   * without choices), the remark on the block, and the card actions: the
   * same POST as from the screen, the block state reread after each action. Without writing
   * (closed thread, archived document), no bar at all.
   */
  function videoWorkshop(b) {
    if (!canWrite()) return null;
    return {
      choix: (id) => blockChoices(block(panelOf(id))).map((c, i, all) => (
        { cle: c.cle, libelle: c.libelle, raccourci: choiceShortcut(c, i, all), classe: statusClass(c.cle) })),
      peutEcrire: canWrite(),
      libelleRemarques: remarksLabel,
      lire: (id) => { const x = block(id); const p = block(panelOf(id)); return { statut: p ? p.status : null, remarques: x ? (x.remarks || []).length : 0 }; },
      note: (id) => state.notes.get(panelOf(id)) || null,
      decider: (id, key) => decide(panelOf(id), key, false),
      remarquer: (id, t) => sendRemark(id, null, t),
      touche: (k, id) => keyStroke(k, blockChoices(block(panelOf(id)))),
      classeDe: statusClass,
      miniature: (id) => thumbnail(tid, id, 's'),
      contexte: () => ({
        blocs: state.blocs || [],
        remarques: state.remarques || [],
        round: state.selectedRound || state.latestRound || 1,
      }),
    };
  }

  function blockBody(b) {
    if (isSection(b)) return sectionBody(b);
    // a document to read renders the whole block, like Markdown reading (titles, tables,
    // code), without extracting its first title.
    if (reading() && b.type !== 'attachment') {
      return h('div', { class: 'trv-text' }, renderedText(b.id, b.content || '', 'msg-body doc-body'));
    }
    if (b.type === 'attachment') {
      const p = b.attachment || {};
      const kind = classifyDeckAttachment(p);
      const attachment = fileOf(p);
      const attUrl = p.id ? `/api/v3/threads/${tid}/attachments/${p.id}` : '';
      const sizeStr = p.size ? (p.size < 1024 ? `${p.size} B` : p.size < 1048576 ? `${(p.size / 1024).toFixed(1)} KB` : `${(p.size / 1048576).toFixed(1)} MB`) : '';
      const triggerDownload = (ev) => {
        ev.preventDefault();
        ev.stopPropagation();
        if (!attUrl) return;
        fetch(attUrl, { credentials: 'same-origin', headers: { 'X-Agora-Interface': '1' } })
          .then((r) => (r.ok ? r.blob() : Promise.reject(new Error(String(r.status)))))
          .then((blob) => {
            const u = URL.createObjectURL(blob);
            const a = h('a', { href: u, download: p.name || 'file' });
            document.body.appendChild(a);
            a.click();
            a.remove();
            setTimeout(() => URL.revokeObjectURL(u), 5000);
          })
          .catch(() => {});
      };
      const attHeader = (badge) => h('div', { class: 'trv-att-head' },
        h('span', { class: 'trv-num', text: `#${b.id}` }),
        h('span', { class: 'trv-att-name', text: p.name || 'File' }),
        badge ? h('span', { class: 'trv-att-badge', text: badge }) : null,
        sizeStr ? h('span', { class: 'trv-att-size', text: sizeStr }) : null,
        attUrl ? h('button', { class: 'trv-att-dl', type: 'button', title: p.name || 'Download', onclick: triggerDownload, text: '↓' }) : null);
      const sheet = () => (p.deleted || !attUrl
        ? h('div', { class: 'trv-sheet-card faint', text: p.deleted ? tp('te.file_deleted') : (p.name || 'Fichier') })
        : h('div', { class: 'trv-att-card' }, attHeader('')));
      const buildAttachmentNode = () => {
        if (kind === 'image') {
          // One click opens one thing: the image full screen, over the images of this document
          // only (with the remarks and the choices of the block beside it, `videoWorkshop`).
          const wrap = h('div', { class: 'trv-img' },
            imageFrame(tid, attachment, { taille: state.mode === 'bureau' ? 'l' : 'm', visio: () => {
              const images = documentImages(state.blocs);
              return { liste: images, index: imageRank(images, b.id), repondre: false, assemblage: videoWorkshop(b) };
            } }),
            h('span', { class: 'trv-num', text: `#${b.id}` }));
          return wrap;
        }
        if (kind === 'markdown' || kind === 'text' || kind === 'html') {
          const bodyBox = h('div', { class: 'trv-att-body faint', text: '…' });
          const card = h('div', { class: `trv-att-card trv-att-${kind}` },
            attHeader(kind === 'html' ? 'HTML' : kind === 'markdown' ? 'Markdown' : 'Text'),
            bodyBox);
          if (attUrl) {
            fetch(attUrl, { credentials: 'same-origin', headers: { 'X-Agora-Interface': '1' } })
              .then((r) => (r.ok ? r.text() : Promise.reject(new Error(String(r.status)))))
              .then((txt) => {
                bodyBox.classList.remove('faint');
                if (kind === 'markdown') {
                  clear(bodyBox).appendChild(renderedText(b.id, txt, 'msg-body trv-md'));
                  renderMermaid(bodyBox);
                } else if (kind === 'html') {
                  const iframe = h('iframe', {
                    class: 'trv-html-frame',
                    sandbox: 'allow-scripts',
                    referrerpolicy: 'no-referrer',
                    title: p.name || 'HTML preview',
                  });
                  iframe.srcdoc = txt;
                  clear(bodyBox).appendChild(iframe);
                } else {
                  const pre = h('pre', { class: 'trv-code-att' }, h('code', { text: txt.length > 60000 ? `${txt.slice(0, 60000)}\n…` : txt }));
                  clear(bodyBox).appendChild(pre);
                }
              })
              .catch(() => { bodyBox.textContent = p.name || 'Unable to load attachment'; });
          }
          return card;
        }
        if (kind === 'video' && attUrl) {
          return h('div', { class: 'trv-att-card trv-att-video' },
            attHeader('Video'),
            videoReader(tid, attachment));
        }
        if (kind === 'audio' && attUrl) {
          return h('div', { class: 'trv-att-card trv-att-audio' },
            attHeader('Audio'),
            audioReader(tid, attachment));
        }
        if (!p.deleted && rendered(attachment)) {
          return h('div', { class: 'trv-file' }, fileCard(tid, attachment, {
            fiche: () => h('div', { class: 'trv-img' }, sheet(), h('span', { class: 'trv-num', text: `#${b.id}` })),
            num: b.id, legende: b.caption,
          }));
        }
        return h('div', { class: 'trv-img' }, sheet(), h('span', { class: 'trv-num', text: `#${b.id}` }));
      };
      // the frame (and the error replacing it) stays; the status tag changes
      const frame = renders.prendre(attachmentKey(b), buildAttachmentNode);
      const st = frame.querySelector(':scope > .trv-st');
      if (st) st.remove();
      const tag = blockTag(b);
      if (tag) frame.appendChild(tag);
      return frame;
    }
    // a "## title" block followed by real content is titled
    const t = cardTitle(b);
    return h('div', { class: 'trv-text' },
      h('div', { class: 'trv-text-h' }, h('span', { class: 'trv-num', text: `#${b.id}` }),
        blockTag(b)),
      t ? h('h3', { class: 'trv-card-t', text: t }) : null,
      renderedText(b.id, t ? headerBody(b) : b.content, 'msg-body trv-md'));
  }

  /** The already set status, or "Commented" in place of "to see". */
  function blockTag(b) {
    if (reading() || isNatureReading()) return null;
    const s = blockSign(b, blockChoices(b));
    if (!s) return null;
    return h('span', { class: `trv-st st-${s.cle}` }, pill(s.cle), s.libelle);
  }

  function card(b, asTile = false) {
    const tileMode = asTile && b.type === 'attachment' && !b.contents && !reading() && !isNatureReading() && state.mode === 'bureau';
    const decided = b.status && b.status !== 'to_review';
    const art = h('article', {
      class: `trv-card st-${statusClass(b.status)}${tileMode ? ' is-tile' : ''}${decided ? ' is-decided' : ''}${b.id === state.courant && state.entete === null ? ' foc' : ''}${b.archived ? ' archive' : ''}`,
      dataset: { bloc: b.id, f: `c${b.id}` },
      tabindex: '-1',
      'aria-label': [tp('te.block_n', { id: b.id }), b.archived ? tp('core.palier_archive')
        : ((blockSign(b, blockChoices(b)) || {}).libelle || (asksDecision(b) ? tp('trv.st_to_see') : '')).toLowerCase()].filter(Boolean).join(', '),
    });
    if (tileMode) {
      const capText = (b.caption || (b.attachment && b.attachment.name) || `#${b.id}`).trim();
      const capRow = h('div', { class: 'trv-tile-cap' },
        h('span', { class: 'trv-tile-title', title: capText }, b.caption ? renderInline(b.caption) : capText),
        h('span', { class: 'trv-tile-ver', text: `v${b.version || 1}` }));
      art.append(...[
        previousVerdictAndDiff(b),
        blockBody(b),
        capRow,
        note(b),
        decision(b),
        underRemarks(b),
        inputUnderCard(b),
        h('div', { class: 'trv-meta trv-tile-meta' },
          h('span', {}, `${authorName(b.author)} · ${when(b.modified_at || b.created_at)} · `, versionsButton(b),
            b.archived ? ` · ${tp('core.palier_archive')}` : ''),
          blockActions(b)),
      ].filter(Boolean));
    } else {
      art.append(...[
        previousVerdictAndDiff(b),
        blockBody(b),
        b.type === 'attachment' && b.caption ? h('div', { class: 'trv-leg' }, renderInline(b.caption)) : null,
        underRemarks(b),
        ...(b.contents || []).map(part),
        h('div', { class: 'trv-meta' }, h('span', {}, `${authorName(b.author)} · ${when(b.modified_at || b.created_at)} · `, versionsButton(b),
          b.archived ? ` · ${tp('core.palier_archive')}` : ''), blockActions(b)),
        note(b), decision(b), inputUnderCard(b),
      ].filter(Boolean));
    }
    art.addEventListener('click', (ev) => {
      if (ev.target.closest('button, a, textarea, input, summary, th, .attachment-frame')) return;
      // a text selection stays: rendering would lose it (#127)
      const s = getSelection();
      if (s && !s.isCollapsed) return;
      if (ev.target.closest('mark.trv-pas')) { openPassageDiscussion(Number(ev.target.closest('[data-bloc]').dataset.bloc)); return; }
      choose(b.id, false);
    });
    // on the keyboard, the card taking focus becomes the current one (shortcuts and remarks
    // follow it); a focus set by script after a mouse click moves nothing
    art.addEventListener('focusin', () => {
      if (state.mode !== 'bureau' || b.id === state.courant) return;
      let keyboard = false;
      try { keyboard = art.matches(':focus-visible') || !!art.querySelector(':focus-visible'); } catch (e) { keyboard = false; }
      if (keyboard) choose(b.id, false);
    });
    return art;
  }

  /**
   * A further content of a panel, inside the card of the block that opens it: its own
   * remarks, no decision.
   */
  function part(b) {
    return h('div', { class: `trv-part${b.archived ? ' archive' : ''}`, dataset: { bloc: b.id } }, ...[
      previousVerdictAndDiff(b),
      blockBody(b),
      h('div', { class: 'trv-part-f' }, b.type === 'attachment' && b.caption ? h('div', { class: 'trv-leg' }, renderInline(b.caption)) : null,
        blockActions(b), decision(b)),
      underRemarks(b),
      inputUnderCard(b),
    ].filter(Boolean));
  }

  /**
   * Under each block on desktop: fixed-height remark area showing at most the last 2 remarks
   * (clamped to 2 lines each), plus "+ N autres" opening the block modal. Unsent human remarks
   * and local drafts carry a gold left border ("brouillon · partira avec vos retours").
   */
  function underRemarks(b) {
    if (state.mode !== 'bureau') return null;
    const rs = b.remarks || [];
    const hasDraft = brs.a(b.id) && !state.saisieCarte.has(b.id);
    if (!rs.length && !hasDraft) return null;
    const shown = rs.slice(-2);
    const hiddenCount = Math.max(0, rs.length - shown.length);
    const items = shown.map((r) => {
      const a = remarkAuthor(r);
      const human = !!a && a.agent_type === IDENTITY_HUMAN;
      const unsent = human && state.remarqueIdInitial !== null && r.id > state.remarqueIdInitial;
      const x = h('button', {
        class: `trv-rs-r${human ? ' humain' : ''}${unsent ? ' draft-unsent' : ''}`,
        type: 'button',
        role: 'listitem',
        title: 'Ouvrir la discussion complète',
        dataset: { f: `rs${r.id}` },
      },
      h('span', { class: 'trv-rs-h' },
        h('b', { text: authorName(a) }),
        h('span', { class: 'faint', text: when(r.created_at || r.at) }),
        unsent ? h('span', { class: 'trv-draft-tag', text: 'brouillon' }) : null),
      passageQuote(r.anchor, 80, 'trv-rs-q'),
      h('span', { class: 'trv-rs-c', text: String(r.body || '').replace(/\s+/g, ' ').trim() }));
      x.addEventListener('click', (ev) => {
        if (ev.target.closest('a')) return;
        ev.stopPropagation();
        openBlockModal(b.id);
      });
      return x;
    });
    if (hasDraft) {
      const d = h('button', { class: 'trv-rs-r humain draft-unsent', type: 'button', role: 'listitem' },
        h('span', { class: 'trv-rs-h' }, h('b', { text: 'Brouillon' }), h('span', { class: 'trv-draft-tag', text: 'partira avec vos retours' })),
        h('span', { class: 'trv-rs-c', text: brs.lire(b.id).replace(/\s+/g, ' ').trim() }));
      d.addEventListener('click', (ev) => { ev.stopPropagation(); state.saisieCarte.add(b.id); draw(true); });
      items.push(d);
    }
    if (hiddenCount > 0) {
      const more = h('button', { class: 'trv-rs-more', type: 'button', text: `+ ${hiddenCount} autre${hiddenCount > 1 ? 's' : ''}` });
      more.addEventListener('click', (ev) => { ev.stopPropagation(); openBlockModal(b.id); });
      items.push(more);
    }
    return h('div', { class: 'trv-rs', role: 'list', 'aria-label': tp('te.rem_on_block_aria', { id: b.id }) }, items);
  }

  function note(b) {
    const n = state.notes.get(b.id);
    return n ? h('div', { class: 'trv-note', role: 'alert', text: n }) : null;
  }

  /**
   * in Board mode on desktop, direct input of a remark right under the targeted card
   * (without a side drawer detour, without waking the agent before "Send my feedback to the
   * thread", and automatic switch to "To redo" if the card was still "To see").
   */
  function inputUnderCard(b) {
    if (reading() || state.mode !== 'bureau' || b.archived || !canWrite()) return null;
    const passage = pendingPassage(b.id);
    const open = state.saisieCarte.has(b.id) || brs.a(b.id) || !!passage;
    if (!open) return null;
    const ta = h('textarea', { class: 'trv-inline-ta', rows: '2',
      placeholder: tp('te.inline_ph', { id: b.id }),
      'aria-label': tp('te.inline_aria', { id: b.id }),
      dataset: { bloc: String(b.id), f: `ta${b.id}` } });
    ta.value = brs.lire(b.id);
    followDraft(ta, (text) => brs.garder(b.id, text));
    const err = h('div', { class: 'cmp-stat', role: 'alert' });
    const close = h('button', { class: 'btn small', type: 'button', text: tp('common.close') });
    const ok = h('button', { class: 'btn small primary', type: 'button', text: tp('te.note_on_n', { id: b.id }) });
    close.addEventListener('click', (ev) => {
      ev.stopPropagation();
      state.saisieCarte.delete(b.id);
      if (passage) state.passageCarte = null;
      draw(true);
    });
    ok.addEventListener('click', async (ev) => {
      ev.stopPropagation();
      const text = ta.value.trim();
      if (!text) { ta.focus(); return; }
      ok.disabled = true;
      clear(err);
      try {
        await sendRemark(b.id, passage ? passage.ancre : null, text, { auto_resume: asksDecision(b) });
        if (sendClears(text, brs.lire(b.id))) brs.garder(b.id, '');
        state.saisieCarte.delete(b.id);
        if (passage && state.passageCarte === passage) state.passageCarte = null;
        draw(true);
      } catch (e) {
        ok.disabled = false;
        showRefusal(err, e);
      }
    });
    ta.addEventListener('keydown', (ev) => {
      if (ev.key === 'Enter' && (ev.ctrlKey || ev.metaKey)) { ev.preventDefault(); ok.click(); }
      if (ev.key === 'Escape' && !ta.value.trim()) { ev.preventDefault(); ev.stopPropagation(); close.click(); }
    });
    const tooLong = passage && quoteTooLong(passage.ancre)
      ? h('p', { class: 'trv-pc-too-many', role: 'alert', text: tooLongLabel() }) : null;
    return h('div', { class: 'trv-inline-box' }, passageQuote(passage && passage.ancre, 300), tooLong, ta,
      h('div', { class: 'trv-inline-act' },
        h('span', { class: 'faint', text: asksDecision(b) ? tp('te.inline_quiet_redo') : tp('te.inline_quiet_read') }),
        close, ok),
      err);
  }

  function decision(b) {
    const n = (b.remarks || []).length;
    const roReason = readOnlyReasonFor(b);
    const rqState = blockCommentButtonState({ readOnlyReason: roReason, remarkCount: n });
    const rq = h('button', { class: 'trv-rq', type: 'button', disabled: rqState.disabled, title: rqState.title, dataset: { f: `r${b.id}` },
      'aria-label': tp('te.write_block_aria', { id: b.id, rem: remarksLabel(n) }) + (brs.a(b.id) ? tp('te.a_draft_suffix') : '') },
    ic('bulle'), n ? String(n) : null, brs.a(b.id) ? h('i', { class: 'trv-rq-br', 'aria-hidden': 'true' }) : null);
    rq.addEventListener('click', () => {
      if (rqState.mode === 'disabled') return;
      if (rqState.mode === 'modal_readonly') {
        openBlockModal(b.id);
        return;
      }
      if (pendingPassage(b.id)) state.passageCarte = null;
      if (state.mode === 'bureau' && !reading() && !grid()) {
        state.saisieCarte.add(b.id);
        choose(b.id, false);
        draw(true);
        const ta = center.querySelector(`.trv-inline-ta[data-bloc="${b.id}"]`);
        if (ta) ta.focus({ preventScroll: true });
        return;
      }
      state.cible = b.id;
      state.sigCompo = '';
      choose(b.id, false);
      if (state.mode === 'mobile') openSheet(true); else focusInput();
    });
    // a panel without choices asks no decision: it can still be commented on
    const ch = blockChoices(b);
    if (reading() || !ch.length) return h('div', { class: 'trv-dec lire' }, rq);
    if (b.archived) return h('div', { class: 'trv-dec' }, h('span', { class: 'faint trv-dec-note', text: tp('te.archived_no_decide') }), rq);
    // the buttons are the choices of the panel; an agent's choice, neutral, carries its
    // shortcut in place of the icon
    return h('div', { class: `trv-dec${ch.length > 3 ? ' many' : ''}`, style: `--n:${ch.length}` }, ch.map((c, i) => {
      const s = c.cle;
      const k = choiceShortcut(c, i, ch);
      const on = b.status === s;
      const x = h('button', { class: `st-${statusClass(s)}${on ? ' on' : ''}`, type: 'button', 'aria-pressed': String(on),
        disabled: !!roReason || state.envoi.has(b.id),
        title: verdictButtonTitle({ choiceLabel: c.libelle, shortcut: k, isActive: on, readOnlyReason: roReason }),
        dataset: { f: `s${b.id}-${s}` } },
      STATUS_ICON[s] ? ic(STATUS_ICON[s]) : h('kbd', { class: 'trv-dec-k', 'aria-hidden': 'true', text: k }), h('span', { text: c.libelle }));
      x.addEventListener('click', (ev) => { choose(b.id, false); decide(b.id, s, false, ev.detail > 0); });
      return x;
    }), rq);
  }

  // -- phones
  function drawMobile(v) {
    if (reading()) { drawMobileReading(); return; }
    if (grid()) { drawMobileGrid(v); return; }
    mSom.hidden = true;
    const list = v.cartes.map((b) => b.id);
    const b = block(state.courant);
    const ch = blockChoices(b);
    const bi = summary(state.blocs, choice());
    const later = stackBottom(state.blocs, state.plusTard, choice()).plusTard.length; // set aside and still to see
    const toDecide = bi.total > 0;
    clear(mProg);
    mProg.hidden = false;
    mProg.append(
      h('span', { text: b ? tp('te.block_pos', { pos: positionLabel(list, b.id) }) : tn('docs.blocks', list.length) }),
      ...(toDecide ? [h('div', { class: 'trv-prog', role: 'img', 'aria-label': tn('trv.blocks_decided_of', bi.tranches, { total: bi.total }) },
        bi.parts.map((p) => h('i', { class: p.classe, style: `width:${p.pct}%` }))),
      h('span', { text: later ? tp('te.n_later', { n: later }) : tp('te.bilan_decided', { b: summaryLabel(bi) }) })] : []), mToggle);
    const ban = banner(v);
    const banBr = draftBanner(v);
    clear(filterM);
    // empty: the banners take the card's place
    const filterTop = v.cartes.length ? [ban, banBr].filter(Boolean) : [];
    filterM.hidden = !filterTop.length;
    filterM.append(...filterTop);
    const s = b && v.sections.find((x) => x.blocs.includes(b));
    clear(mSec);
    mSec.hidden = !(s && s.entete);
    if (s && s.entete) {
      const remainder = headerBody(s.entete);
      const n = (s.entete.remarks || []).length;
      const secRo = readOnlyReasonFor(s.entete);
      const secRqState = blockCommentButtonState({ readOnlyReason: secRo, remarkCount: n });
      // the section title receives remarks too
      const rq = h('button', { class: 'trv-rq trv-m-sec-rq', type: 'button', disabled: secRqState.disabled,
        title: secRo ? secRqState.title : tp('te.sec_remarks_tip'),
        'aria-label': `${tp('te.sec_remarks_tip')} : ${remarksLabel(n)}` },
        ic('bulle'), n ? String(n) : null, brs.a(s.entete.id) ? h('i', { class: 'trv-rq-br', 'aria-hidden': 'true' }) : null);
      const id = s.entete.id;
      rq.addEventListener('click', () => {
        if (secRqState.mode === 'disabled') return;
        state.cible = id;
        state.sigCompo = '';
        chooseHeader(id);
      });
      // the section attachment (the context image) under its text
      mSec.append(...[h('div', { class: 'trv-m-sec-t' }, h('b', { text: s.titre }), blockActions(s.entete), rq),
        remainder ? h('div', { class: 'msg-body trv-md' }, renderText(remainder)) : null,
        sectionAttachment(s.entete)].filter(Boolean));
    }
    // the same card redrawn keeps the place where it was being read; another starts at its
    // top
    const pScroll = stack.scrollTop;
    const sameCard = !!b && !state.fin && stack.dataset.bloc === String(b.id);
    stack.dataset.bloc = b && !state.fin ? String(b.id) : '';
    clear(stack);
    if (state.fin) { drawEnd(); return; }
    if (!b) {
      if (state.blocs.length && ban) stack.append(...[ban, banBr].filter(Boolean));
      else stack.appendChild(h('p', { class: 'faint trv-empty', text: state.blocs.length
        ? tp('te.no_block_show') : tp('te.no_blocks_yet', { ce: words().Ce }) }));
      clear(actionsM);
      return;
    }
    const c = card(b);
    c.classList.add('trv-one');
    withdrawDecision(c);
    stack.appendChild(c);
    stack.scrollTop = sameCard ? pScroll : 0;
    setTimeout(() => { delete stack.dataset.sens; }, 250);
    const n = (b.remarks || []).length;
    const roReason = readOnlyReasonFor(b);
    const rqState = blockCommentButtonState({ readOnlyReason: roReason, remarkCount: n });
    const frozen = !!roReason || state.envoi.has(b.id);
    const circle = (cls, icon, label, what, extra = {}) => {
      const x = h('button', { class: `trv-circle ${cls}`, type: 'button', dataset: { f: `o-${cls.split(' ')[0]}` }, ...extra },
        h('span', { class: 'trv-circle-c' }, icon), h('span', { class: 'trv-circle-l', text: label }));
      x.addEventListener('click', what);
      return x;
    };
    const label = (st) => statusLabel(st, ch);
    const status = (st) => {
      const on = b.status === st;
      return circle(`st-${st}${on ? ' on' : ''}`, ic(STATUS_ICON[st]), label(st), () => decide(b.id, st, true),
        { 'aria-pressed': String(on), disabled: frozen,
          title: verdictButtonTitle({ choiceLabel: label(st), isActive: on, readOnlyReason: roReason }) });
    };
    const bLater = circle('tard', ic('tard'), tp('te.later_cap'), () => doLater(), { title: tp('te.later_tip') });
    // a short label under the round: "Draft" says a remark awaits sending
    const rqB = circle(`rq${brs.a(b.id) ? ' brouillon' : ''}`, ic('bulle'), brs.a(b.id) ? tp('te.draft_cap') : n ? `${tp('docs.remarks_title')} ${n}` : tp('docs.remark_title'),
      () => {
        if (rqState.mode === 'disabled') return;
        state.passageCarte = null;
        state.cible = b.id;
        state.sigCompo = '';
        openSheet(true);
      },
      { disabled: rqState.disabled, title: rqState.title,
        'aria-label': tp('te.write_block_aria', { id: b.id, rem: remarksLabel(n) }) + (brs.a(b.id) ? tp('te.a_draft_suffix') : '') });
    const note = canWrite() ? null : h('div', { class: 'faint trv-dec-note', text: readingNote(b) });
    // nothing to decide: a panel without choices, or a heading shown as a card
    if (!decidable(b)) {
      const bNext = circle('suivant', ic('suivant'), tp('te.next_cap'), () => turnCard(1));
      clear(actionsM).append(...[h('div', { class: 'trv-circles deux' }, bNext, rqB), note].filter(Boolean));
      return;
    }
    if (byDefault(ch)) {
      clear(actionsM).append(...[
        h('div', { class: 'trv-circles' }, bLater, MOBILE_BUTTONS.map(status), rqB, status('kept')),
        note].filter(Boolean));
      return;
    }
    // the choices set by the agent, written out (40 characters at most), above "Later" and
    // the remark
    const mChoice = h('div', { class: `trv-choice-m${ch.length > 4 ? ' n3' : ''}`, role: 'group', 'aria-label': tp('te.decide_aria') },
      ch.map((c, i) => {
        const on = b.status === c.cle;
        const x = h('button', { class: `trv-choice-b st-${statusClass(c.cle)}${on ? ' on' : ''}`, type: 'button', 'aria-pressed': String(on),
          disabled: frozen, title: verdictButtonTitle({ choiceLabel: c.libelle, isActive: on, readOnlyReason: roReason }), dataset: { f: `o-st-${c.cle}` } },
        h('kbd', { class: 'trv-dec-k', 'aria-hidden': 'true', text: choiceShortcut(c, i, ch) }), h('span', { text: c.libelle }));
        x.addEventListener('click', () => decide(b.id, c.cle, true));
        return x;
      }));
    // "Later" and the remark shrink to one low row, leaving the screen to the card
    clear(actionsM).append(...[mChoice, h('div', { class: 'trv-circles deux low' }, bLater, rqB), note].filter(Boolean));
  }

  /**
   * The end of the pile: "Everything is decided.", or what remains, and the blocks put later
   * to come back to.
   */
  function drawEnd() {
    const f = stackBottom(aShow(), state.plusTard, choice());
    mSec.hidden = true;
    const review = (id) => { state.fin = false; state.filtre = 'tout'; choose(id, false); };
    const takeBack = h('button', { class: 'btn trv-end-b', type: 'button', text: tp('te.review_start'), dataset: { f: 'fin' } });
    takeBack.addEventListener('click', () => { state.fin = false; const l = ids(); if (l.length) review(l[0]); else draw(true); });
    stack.appendChild(h('div', { class: 'trv-end' },
      h('span', { class: 'trv-end-ic', 'aria-hidden': 'true' }, ic('ok')),
      h('h3', { text: f.titre }),
      f.sousTitre ? h('p', { class: 'faint', text: f.sousTitre }) : null,
      f.plusTard.length ? h('div', { class: 'trv-end-l' },
        h('div', { class: 'trv-kicker', text: `${tp('te.later_cap')} · ${f.plusTard.length}` }),
        f.plusTard.map((x) => {
          const l = h('button', { class: 'trv-end-x', type: 'button' }, h('span', { class: 'trv-num', text: `#${x.id}` }), h('span', { text: shortName(x) }));
          l.addEventListener('click', () => review(x.id));
          return l;
        })) : null,
      takeBack));
    clear(actionsM);
  }

  /** A verdict can be set on this block. */
  const decidable = (b) => !!b && !isHeader(b) && blockChoices(b).length > 0;

  // On phones, the card buttons are at the bottom of the screen: the card keeps the rest.
  function withdrawDecision(c) { const d = c.querySelector(':scope > .trv-dec'); if (d) d.remove(); }

  function openSheet(open) {
    state.feuille = open;
    if (!open && state.mode === 'mobile') state.entete = null; // the sheet of a heading closes onto the card
    sheet.hidden = !open;
    state.sigRem = '';
    state.sigCompo = '';
    if (!open) {
      // the sheet of a passage closes onto the page; an unsent input is erased
      state.feuilleVue = 'tout';
      for (const x of stack.querySelectorAll('mark.trv-pas.actif')) x.classList.remove('actif');
      if (state.neuve && state.mode === 'mobile') closeInput();
    }
    if (open) {
      drawRemarks();
      // reading a passage does not open the keyboard; writing does
      if (!reading() || ['tout', 'neuve'].includes(state.feuilleVue)) focusInput();
    }
    syncBack();
  }

  function withdrawChip() {
    state.cible = null;
    state.sigCompo = '';
    drawRemarks();
    focusInput();
  }

  /** The "on block #N ✕" chip: removing it brings the input back to the document. */
  function blockChip(b) {
    const x = h('button', { class: 'trv-chip', type: 'button',
      'aria-label': tp('te.chip_remove_aria', { id: b.id }),
      title: tp('te.chip_remove_tip', { le: words().le }) },
    h('span', { text: chipLabel(b.id) }),
    h('span', { class: 'trv-chip-x', 'aria-hidden': 'true', text: '✕' }));
    x.addEventListener('click', () => withdrawChip());
    return x;
  }

  /** Scroll to the block and highlight it. The input does not change. */
  function showBlock(id) {
    const b = block(id);
    if (!b) return;
    state.fin = false;
    if (reading()) {
      if (state.mode === 'mobile') openSheet(false);
      choose(id, true);
      return;
    }
    const seen = ids().includes(panelOf(id))
      || (isHeader(b) && visible().sections.some((s) => s.entete && s.entete.id === id));
    // a block from before the feedback, targeted from the discussion: everything comes back
    if (!seen) { state.filtre = 'tout'; state.depuisRetour = false; }
    if (isHeader(b) && !(state.mode === 'mobile' && ids().includes(id))) {
      state.entete = id;
      draw();
      const el = center.querySelector(`[data-bloc="${id}"]`);
      if (el && el.scrollIntoView) el.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
    } else choose(id, true);
  }

  function blockLink(id) {
    const b = block(id);
    const btn = h('button', { class: 'trv-on', type: 'button', text: onBlockLabel(id, b ? shortName(b, reading()) : '') });
    btn.addEventListener('click', () => showBlock(id));
    return btn;
  }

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

  // -- add files to the document
  // Each file: { fichier, nom, legende, etat: attente | envoi | ok | refus, erreur, el };
  // `el`, its tray line, made once (the caption input keeps focus when another's state
  // changes).
  const repo = { liste: [], envoi: false, minuteur: null };

  // "Add a file…" and "Add a section…" no longer sit under the blocks: they live in the deck
  // ⋯ menu (drawMenu); dragging and pasting stay.

  // -- file the document (v65 server): add a section, move a block or a section with its
  // blocks
  let windowBack = null;

  /**
   * Opens the window `titre`; `corps` builds its content and receives `dire(message)` to
   * show a refusal there. `classe`: `large` for a text to read or rework.
   */
  function openWindow(title, body, cssClass = '') {
    windowBack = document.activeElement;
    state.fenetre = true;
    const t = h('h2', { id: `trv-fen-t${docId}`, text: title });
    const err = h('p', { class: 'trv-fen-err', role: 'alert', hidden: true });
    const say = (m) => { err.textContent = m || ''; err.hidden = !m; };
    const f = h('form', { class: `trv-fen-b${cssClass ? ` ${cssClass}` : ''}`, role: 'dialog', 'aria-modal': 'true', 'aria-labelledby': t.id }, t);
    f.append(...body(f, say));
    f.insertBefore(err, f.lastChild);
    clear(win).append(f);
    win.hidden = false;
    const first = f.querySelector('input, textarea, select, button');
    if (first) first.focus();
  }

  function closeWindow() {
    state.fenetre = false;
    win.hidden = true;
    clear(win);
    const r = windowBack;
    windowBack = null;
    if (r && r.isConnected && r.focus) r.focus({ preventScroll: true });
  }

  /** The footer buttons of a window; sending goes through the form. */
  function windowFooter(box, label, act, say) {
    const ok = h('button', { class: 'btn primary', type: 'submit', text: label });
    const no = h('button', { class: 'btn', type: 'button', text: tp('common.cancel') });
    no.addEventListener('click', () => closeWindow());
    box.addEventListener('submit', async (ev) => {
      ev.preventDefault();
      if (ok.disabled) return;
      ok.disabled = true;
      say('');
      const refusal = await act();
      if (refusal) { ok.disabled = false; say(refusal); }
    });
    return h('div', { class: 'trv-fen-a' }, no, ok);
  }

  /** The block one is at, to propose a nearby place. */
  const hereBlock = () => (reading() ? (state.garde === null && state.lu !== null ? state.lu : state.courant)
    : (state.entete !== null ? state.entete : state.courant));

  /**
   * "Add a section…": a title, a description, a place (before the block one is at, by
   * default).
   */
  function sectionDialog() {
    if (!canFile()) return;
    const aliveList = state.blocs.filter((b) => !b.archived);
    const here = hereBlock();
    openWindow(tp('te.add_sec_title'), (box, say) => {
      const title = h('input', { type: 'text', maxlength: String(SECTION_TITLE_MAX), required: true, autocomplete: 'off',
        placeholder: tp('te.sec_title_ph') });
      const desc = h('textarea', { rows: '3', maxlength: String(SECTION_DESCRIPTION_MAX),
        placeholder: tp('te.sec_desc_ph') });
      const or = h('select', {}, [...aliveList.map((b) => h('option', { value: String(b.id), text: tp('te.before_block', { id: b.id, nom: shortName(b) }) })),
        h('option', { value: '', text: tp('te.at_end_of', { du: words().du }) })]);
      or.value = aliveList.some((b) => b.id === here) ? String(here) : '';
      const footer = windowFooter(box, tp('te.add_btn'), async () => {
        const c = sectionContent(title.value, desc.value);
        if (c.erreur) { title.focus(); return c.erreur; }
        const after = afterForSection(state.blocs, or.value ? Number(or.value) : null);
        try {
          const r = await api('POST', sectionsPath(tid, docId), { content: c.content, after });
          closeWindow();
          await read();
          const id = r && (r.id || (r.block && r.block.id));
          if (id) showBlock(id);
          return null;
        } catch (e) {
          return filingRefusal(e) || tp('te.sec_add_failed');
        }
      }, say);
      return [h('label', { class: 'trv-fen-l' }, h('span', { text: tp('te.lbl_title') }), title),
        h('label', { class: 'trv-fen-l' }, h('span', { text: tp('te.lbl_desc') }), desc),
        h('label', { class: 'trv-fen-l' }, h('span', { text: tp('te.lbl_place') }), or), footer];
    });
  }

  /**
   * "Move…": the place to file the block; a section leaves with its blocks, or its title
   * alone.
   */
  function moveDialog(id) {
    const b = block(id);
    if (!b || !canFile() || b.archived) return;
    const section = isLiveSection(b);
    const count = section ? sectionBlocks(state.blocs, id).length : 0;
    openWindow(section ? tp('te.move_sec_title', { titre: headerTitle(b) }) : tp('te.move_block_title', { id, nom: shortName(b) }), (box, say) => {
      const or = h('select', {});
      const fill = (withIt) => {
        clear(or);
        const positioned = targetsList(state.blocs, id, withIt, (x) => shortName(x));
        for (const p of positioned) {
          or.appendChild(h('option', { value: String(p.after), disabled: p.actuelle,
            text: p.actuelle ? tp('te.current_place', { lib: p.libelle }) : p.libelle }));
        }
        const free = positioned.find((p) => !p.actuelle);
        if (free) or.value = String(free.after);
      };
      let withIt = section && count > 0;
      const withChoice = section && count > 0 ? h('fieldset', { class: 'trv-fen-r' }, h('legend', { text: tp('te.what_moves') }),
        ...[[true, tn('te.sec_with_blocks', count)], [false, tp('te.title_only')]].map(([v, lib]) => {
          const r = h('input', { type: 'radio', name: `trv-avec${docId}`, value: String(v), checked: v === withIt });
          r.addEventListener('change', () => { if (r.checked) { withIt = v; fill(withIt); } });
          return h('label', {}, r, h('span', { text: lib }));
        })) : null;
      fill(withIt);
      const footer = windowFooter(box, tp('te.move_btn'), async () => {
        if (!or.value || or.selectedOptions[0].disabled) return tp('te.pick_other_place');
        const refusal = await file(id, Number(or.value), withIt);
        if (!refusal) closeWindow();
        return refusal;
      }, say);
      return [withChoice, h('label', { class: 'trv-fen-l' }, h('span', { text: tp('docs.dismiss') }), or), footer].filter(Boolean);
    });
  }

  /** Sends the move; returns the readable refusal, or null. */
  async function file(id, after, withBlocks) {
    const b = block(id);
    if (!b || !canFile()) return null;
    try {
      await api('POST', movePath(tid, id), moveBody(b, after, withBlocks));
      await read();
      showBlock(id);
      return null;
    } catch (e) {
      if (e && e.body && e.body.error === 'stale_version') read();
      return filingRefusal(e) || tp('te.move_failed');
    }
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

  function chooseFiles() { if (canWrite()) entry.click(); }
  entry.addEventListener('change', () => { addFiles([...entry.files], false); entry.value = ''; });

  /**
   * Puts files in the tray; what is refused in advance (type, size, empty) is said there,
   * without leaving.
   */
  function addFiles(files, paste) {
    if (!canWrite() || !files.length) return;
    clearTimeout(repo.minuteur);
    // a finished, successful send gives way to new ones
    if (!repo.envoi && progression(repo.liste).fini) withdrawRepo((x) => x.etat !== 'attente');
    const date = new Date();
    for (const f of files) {
      const name = paste || !f.name ? pasteName(f, date) : f.name;
      const refusal = refusalBeforeDeposit({ name: name, type: f.type, size: f.size });
      // `avant`: refused before sending, outside the "n / N sent" count
      repo.liste.push({ fichier: f, nom: name, legende: '', etat: refusal ? 'refus' : 'attente', erreur: refusal, avant: !!refusal, el: null });
    }
    drawRepo();
    const firstOne = repo.liste.find((x) => x.etat === 'attente' && x.el);
    if (firstOne && state.mode === 'bureau') firstOne.el.leg.focus({ preventScroll: true });
  }

  function withdrawRepo(what) {
    for (const x of repo.liste.filter(what)) if (x.el) x.el.ligne.remove();
    repo.liste = repo.liste.filter((x) => !what(x));
  }

  function closeRepo() {
    if (repo.envoi) return;
    clearTimeout(repo.minuteur);
    withdrawRepo(() => true);
    drawRepo();
  }

  /**
   * The line of a tray file: thumbnail, name and size, caption, state (sending, added,
   * refusal in plain words), remove.
   */
  function repoLine(x) {
    const kind = fileKind(x.fichier);
    const thumbnail = kind === 'image' ? h('img', { class: 'trv-repo-img', alt: '' })
      : h('span', { class: 'trv-repo-ic', 'aria-hidden': 'true' }, kind === 'pdf' ? 'PDF' : icon(kind === 'archive' ? 'archive' : 'fichier', '20'));
    if (kind === 'image' && x.etat !== 'refus') readDataUrl(x.fichier).then((u) => { thumbnail.src = u; }, () => {});
    const leg = h('input', { class: 'trv-repo-leg', type: 'text', maxlength: String(CAPTION_MAX), placeholder: tp('te.caption_opt_ph'),
      'aria-label': tp('te.caption_aria', { nom: x.nom }), autocomplete: 'off' });
    leg.addEventListener('input', () => { x.legende = leg.value; });
    leg.addEventListener('keydown', (ev) => {
      if (ev.key === 'Enter') { ev.preventDefault(); sendRepo(); }
    });
    const withdraw = h('button', { class: 'cmp-attachment-x', type: 'button', text: '×', 'aria-label': tp('te.remove_file_aria', { nom: x.nom }), title: tp('disp.remove_btn') });
    withdraw.addEventListener('click', () => { withdrawRepo((y) => y === x); drawRepo(); });
    const status = h('div', { class: 'trv-repo-st' });
    const line = h('li', { class: 'trv-repo-l' }, thumbnail,
      h('div', { class: 'trv-repo-c' },
        h('div', { class: 'trv-repo-n' }, h('span', { class: 'trv-repo-name', text: x.nom, title: x.nom }),
          h('span', { class: 'faint', text: readableSize(x.fichier.size || 0) })),
        leg, status),
      withdraw);
    x.el = { ligne: line, leg, statut: status, retirer: withdraw };
    return line;
  }

  function updateLineRepo(x) {
    const { ligne: line, leg, statut: status, retirer: withdraw } = x.el;
    line.dataset.etat = x.etat;
    leg.hidden = x.etat === 'refus' && !leg.value;
    leg.disabled = x.etat !== 'attente' || repo.envoi;
    withdraw.hidden = x.etat === 'envoi' || x.etat === 'ok' || repo.envoi;
    clear(status);
    status.removeAttribute('role');
    if (x.etat === 'envoi') status.textContent = tp('te.uploading');
    else if (x.etat === 'ok') status.textContent = x.bloc ? tp('te.added_to_deck_block', { id: x.bloc }) : tp('te.added_to_deck');
    else if (x.etat === 'refus') { status.setAttribute('role', 'alert'); status.textContent = x.erreur; }
  }

  let headRepo = null;
  function drawRepo() {
    tray.hidden = !repo.liste.length;
    hostName.classList.toggle('trv-depot-ouvert', !!repo.liste.length);
    if (!repo.liste.length) { clear(tray); headRepo = null; return; }
    if (!headRepo) {
      const close = h('button', { class: 'btn small trv-depot-fermer', type: 'button' });
      close.addEventListener('click', () => closeRepo());
      const send = h('button', { class: 'btn small primary trv-depot-envoyer', type: 'button' });
      send.addEventListener('click', () => sendRepo());
      headRepo = { titre: h('b', { text: tp('te.tray_title') }), etatEl: h('span', { class: 'faint trv-repo-prog', role: 'status' }),
        liste: h('ul', { class: 'trv-repo-list' }), fermer: close, envoyer: send };
      clear(tray).append(h('div', { class: 'trv-repo-h' }, headRepo.titre, headRepo.etatEl), headRepo.liste,
        h('div', { class: 'trv-repo-b' }, close, send));
    }
    for (const x of repo.liste) {
      if (!x.el) headRepo.liste.appendChild(repoLine(x));
      updateLineRepo(x);
    }
    const p = progression(repo.liste);
    headRepo.etatEl.textContent = p.texte;
    headRepo.envoyer.textContent = repo.envoi ? tp('te.uploading') : addLabel(p.attente);
    headRepo.envoyer.hidden = !p.attente && !repo.envoi;
    headRepo.envoyer.disabled = repo.envoi || !p.attente;
    headRepo.fermer.textContent = tp(p.attente ? 'common.cancel' : 'common.close');
    headRepo.fermer.disabled = repo.envoi;
  }

  /**
   * An added block takes its place right away (the following reread restores the server
   * order).
   */
  function setBlock(b) {
    state.blocs = state.blocs.some((x) => x.id === b.id) ? replaceBlock(state.blocs, b) : withPanels([...state.blocs, b]);
    draw();
  }

  /**
   * Sends, one by one and in order, the waiting files. A closed thread, a vanished document
   * or an ended session stop the send: the following ones do not leave, and say so.
   */
  async function sendRepo() {
    if (repo.envoi || !canWrite()) return;
    const batch = repo.liste.filter((x) => x.etat === 'attente');
    if (!batch.length) return;
    repo.envoi = true;
    let first = null;
    let stop = null;
    for (const x of batch) {
      if (state.demonte) return;
      if (stop) { x.etat = 'refus'; x.erreur = depositRefusal(stop, x.nom); continue; }
      x.etat = 'envoi';
      drawRepo();
      try {
        const r = await sendFile(fileDepositPath(tid, docId, x.nom, x.legende), x.fichier);
        x.etat = 'ok';
        if (r && r.block) {
          x.bloc = r.block.id;
          if (first === null) first = r.block.id;
          if (!state.demonte) setBlock(r.block);
        }
      } catch (e) {
        x.etat = 'refus';
        x.erreur = depositRefusal(e, x.nom, x.fichier.size);
        if ([401, 404].includes(e.status) || (e.body && e.body.error === 'thread_closed')) stop = e;
      }
    }
    if (state.demonte) return;
    repo.envoi = false;
    drawRepo();
    if (first !== null) { choose(first, true); read(); }
    // all gone: the tray withdraws by itself, the count says the result
    if (progression(repo.liste).fini && !repo.liste.some((x) => x.etat === 'refus')) {
      repo.minuteur = setTimeout(() => { if (!state.demonte && !repo.envoi) closeRepo(); }, ACK_MS);
    }
  }

  /**
   * The tray: on desktop, at the head of the block column; on phones, a sheet at the bottom.
   */
  function placeTray() {
    if (state.mode === 'bureau') frameCenter.insertBefore(tray, center);
    else hostName.insertBefore(tray, box);
  }

  // drag and drop on the block column (desktop): the shared enlarged drop zone: the overlay
  // says where the file lands, and withdraws cleanly (leave, drop, Escape).
  wireRepo({
    hote: frameCenter,
    voile: veil,
    accepte: () => canWrite() || null,
    deposer: (_, files) => addFiles(files, false),
  });
  // paste an image (Ctrl+V), outside input: an input keeps its paste
  const onPaste = (ev) => {
    if (!canWrite() || state.demonte || !hostName.isConnected) return;
    const t = ev.target;
    // the caption of a tray file does not take images: the paste goes to the tray
    if (t && t.closest && t.closest('input, textarea, select, [contenteditable="true"]') && !tray.contains(t)) return;
    const files = [...((ev.clipboardData && ev.clipboardData.files) || [])];
    if (!files.length) return;
    ev.preventDefault();
    addFiles(files, true);
  };
  document.addEventListener('paste', onPaste);

  // -- actions
  function choose(id, scroll) {
    if (id === null || id === undefined) return;
    setCurrent(panelOf(id));
    // a document to read: the chosen block lights in the contents; chosen in contents, it
    // goes up to the top of the page and stays lit during smooth scrolling
    if (reading()) light(id);
    if (scroll && reading()) {
      upToTargeted = Date.now() + 1200;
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
    if (reviewMore && ev.key === 'Escape') { ev.preventDefault(); setReviewMore(false); return true; }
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
    if (repo.liste.length && !repo.envoi && ev.key === 'Escape') { ev.preventDefault(); closeRepo(); return true; }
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
      if (!reading() && state.mode === 'bureau' && cardSel && !cardFlow.hidden) { commentPassage(cardSel); return true; }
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

  // -- the finger (phones): the card follows the finger, then turns or comes back
  let departure = null;
  // a table or a code block wider than the card keeps the finger to scroll sideways
  const wide = (el) => {
    for (let x = el; x && x !== stack; x = x.parentElement) {
      if (x.scrollWidth > x.clientWidth + 1 && /auto|scroll/.test(getComputedStyle(x).overflowX)) return true;
    }
    return false;
  };
  stack.addEventListener('pointerdown', (ev) => {
    if (reading() || grid() || ev.pointerType === 'mouse' || state.mode !== 'mobile') return;
    // the image (viewer button) lets the gesture go: a simple tap enlarges it, a swipe
    // turns
    const blocked = ev.target.closest && ev.target.closest('button, a, textarea, input');
    if ((blocked && !blocked.classList.contains('attachment-frame')) || wide(ev.target)) { departure = null; return; }
    departure = { x: ev.clientX, y: ev.clientY, id: ev.pointerId, bouge: false };
  });
  stack.addEventListener('pointermove', (ev) => {
    if (!departure || departure.id !== ev.pointerId) return;
    const c = stack.querySelector('.trv-card');
    const dx = ev.clientX - departure.x;
    if (!isTouch(dx, ev.clientY - departure.y)) departure.bouge = true;
    if (c && Math.abs(dx) > 12) c.style.setProperty('transform', `translateX(${dx}px)`);
  });
  const fingerEnd = (ev) => {
    if (!departure || departure.id !== ev.pointerId) return;
    const g = ev.type === 'pointercancel' ? null : swiped(ev.clientX - departure.x, ev.clientY - departure.y);
    const moves = departure.bouge || !isTouch(ev.clientX - departure.x, ev.clientY - departure.y);
    departure = null;
    const c = stack.querySelector('.trv-card');
    if (c) c.style.removeProperty('transform');
    if (moves) { // a swipe, even too short to turn, does not open the viewer
      const swallowed = (e) => { e.stopPropagation(); e.preventDefault(); };
      stack.addEventListener('click', swallowed, { capture: true, once: true });
      setTimeout(() => stack.removeEventListener('click', swallowed, { capture: true }), 400);
    }
    if (g) turnCard(g);
  };
  stack.addEventListener('pointerup', fingerEnd);
  stack.addEventListener('pointercancel', fingerEnd);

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
      clearTimeout(repo.minuteur);
      cancelAnimationFrame(tracking);
      removeEventListener('resize', resize);
      document.removeEventListener('paste', onPaste);
      document.removeEventListener('click', onClickHelp);
      document.removeEventListener('click', onClickMenuBlock);
      document.removeEventListener('click', onClickReviewMore);
      document.removeEventListener('mousedown', onPress);
      document.removeEventListener('selectionchange', onSelection);
      document.removeEventListener('mousedown', onCardPress);
      document.removeEventListener('scroll', onCardScroll, { capture: true });
      document.removeEventListener('selectionchange', onCardSelection);
      clearTimeout(selTimer);
      stopMargin();
      if (bar) { bar.replaceChildren(); delete bar.dataset.mode; }
      hostName.remove();
    },
  };
}

