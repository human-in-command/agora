// @ts-check
/*
 * Odea v2 — decks-pure.js: the ten modules of the review-deck rules, kept under one
 * name for their importers. Every symbol moved to the module that owns its concern,
 * none rewritten; this file only re-exports them. The dependency goes one way, bottom
 * to top: choices, blocks, merge, attachments, filing, proposals, anchors, remarks,
 * readonly, review (tests/front/travail.test.mjs, depot-585.test.mjs).
 */

export {
  DEFAULT_CHOICE, LABELS, STATUS_API_NAMES, blockChoices, choiceShortcut, clickStatus,
  defaultChoiceLabelKey, documentChoices, filterId, filtersOf, keyStroke, localizeChoiceLabel,
  neighbor, nextAfter, pastLabel, statusClass, statusLabel, swiped,
  usefulFilters
} from './decks-choices-pure.js';

export {
  HEADER_MAX, HEADING, accounts, asksDecision, cardTitle, commentedByHuman,
  doneForm, fileable, filteredView, guard, headerBody, headerTitle,
  isCard, isContent, isHeader, isLiveSection, isSection, isToReview,
  leftToReview, lines, onlyNew, panelContents, phoneView, remarkAuthor,
  sections, withPanels
} from './decks-blocks-pure.js';

export {
  blockSign, chipLabel, conflict, deckRoundTabs, isDeckLine, lineDocument,
  mergeBlockRemark, mergeBlockUpdate, mergeConflict, onBlockLabel, positionLabel, remarkList,
  remarkListPath, remarkPath, remarksLabel, replaceBlock, summaryLabel
} from './decks-merge-pure.js';

export {
  ACK_MS, CAPTION_MAX, MOSAIC_MAX, addLabel, attachmentKey, attachmentKind,
  classifyDeckAttachment, depositRefusal, documentImages, fileDepositPath, fileOf, files,
  imageRank, isFilesLine, keptRenders, linesToReread, progression, readBlock,
  readOffset, readingGroups, readingLine, readingMarkers, readingMeta, readingTitle,
  refusalBeforeDeposit, textKey
} from './decks-attachments-pure.js';

export {
  SECTION_DESCRIPTION_MAX, SECTION_TITLE_MAX, afterForSection, depositMove, filingRefusal, moveBody,
  movePath, sectionBlocks, sectionContent, sectionsPath, targetsList
} from './decks-filing-pure.js';

export {
  CONTENT_MAX, REASON_MAX, blockLineDiff, correctPath, correctedField, correctionBody,
  decidableItem, decidePath, diffLines, diffSummary, documentProposals, openOnesOf,
  proposable, proposalPath, proposalRefusal, proposalTitle, proposalsLabel, recentVersions,
  staleNotice, staleState, textToCorrect, versionLine, versionsPath
} from './decks-proposals-pure.js';

export {
  CITATION_MAX, CONTEXT, CUT, anchorOf, carry, compare,
  locate, modifiedInLabel, nodeSlice, passageMarks, referenceVersion, segmentsText,
  selectionOffsets, sentences, shorten, situate, splitYellow, squeeze,
  tighten, withdrawalLabel
} from './decks-anchors-pure.js';

export {
  agentView, messagesLabel, modifiedLabel, placeMargin, quoteTooLong, remarkBody,
  remarkThreads, remarksByTitle, resolutionPath, resolutionResult, resolvedLabel, toResolve,
  tooLongLabel
} from './decks-remarks-pure.js';

export {
  blockCommentButtonState, isReadOnlyKind, readOnlyCause, readOnlyReason, reviewBarEndActions, reviewBarLabels,
  reviewBarPrimaryLabel, threadBannerState, threadReopenPath, verdictButtonTitle
} from './decks-readonly-pure.js';

export {
  BOARD_COLUMNS_KEY, PREVIEW_MAX, VIEW_KEY, accountLabel, blockDraftKey, currentBlock,
  decideRestLabel, documentDisplayMode, documentDraftKey, documentFeedbackPath, drafts, filterBanner,
  focusAfterDecision, followDraft, gridColumns, gridNeighbor, hiddenDrafts, isTouch,
  keepBoardColumns, keepView, keptBeforeFilter, keptBoardColumns, keptView, laidOutRows,
  leaveQuestion, maxDocumentVersion, rows, sendClears, stackBottom, summary,
  textPreview, visitOnOpen
} from './decks-review-pure.js';
