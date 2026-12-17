// @ts-check
/*
 * Odea v2 — decks-readonly-pure.js: why a deck is read-only, the thread reopen banner, and the labels of the
 * document vs deck bar at the top of the screen.
 *
 * Pure logic: neither DOM nor network.
 */

import { tp } from './i18n-pure.js';
import { WORDS, isReading } from './documents-pure.js';
import { files } from './decks-attachments-pure.js';

/** Operator endpoint to reopen a closed thread without leaving the current document. */
// -- read-only reasons, thread reopen banner, and document vs deck bar labels

export const threadReopenPath = (tid) => `/api/v3/admin/threads/${tid}/reopen`;


/** True for read-only-kind documents (no block verdicts). */
export function isReadOnlyKind(doc) {
  return isReading(doc) || !!(doc && doc.kind === 'read');
}


/**
 * Returns the machine cause blocking writes on a document or block, or null when writable.
 * Causes: 'thread_archived', 'thread_closed', 'doc_archived', 'past_version', 'block_archived'.
 */
export function readOnlyCause({ threadState = 'open', doc = null, isPastRound = false, block = null } = {}) {
  if (threadState === 'archived') return 'thread_archived';
  if (threadState === 'closed') return 'thread_closed';
  if (doc && doc.archived_at) return 'doc_archived';
  if (isPastRound) return 'past_version';
  if (block && block.archived) return 'block_archived';
  if (threadState && threadState !== 'open') return 'thread_closed';
  return null;
}


/**
 * Returns a localized human-readable explanation whenever commenting or deciding is blocked,
 * or an empty string when writable.
 */
export function readOnlyReason({ threadState = 'open', doc = null, isPastRound = false, block = null, selectedRound = null } = {}) {
  const cause = readOnlyCause({ threadState, doc, isPastRound, block });
  if (!cause) return '';
  if (cause === 'thread_archived') return tp('te.thread_archived_ro');
  if (cause === 'thread_closed') return tp('te.thread_closed_ro');
  if (cause === 'doc_archived') {
    const w = isReadOnlyKind(doc) ? WORDS.document : WORDS.assemblage;
    return tp('te.archived_ro', { nom: w.Nom });
  }
  if (cause === 'past_version') {
    return selectedRound != null ? tp('te.round_past_ro', { n: selectedRound }) : tp('te.past_version_ro');
  }
  return tp('te.block_arch_no_rem');
}


/**
 * Computes the top read-only thread banner model for a closed or archived parent thread,
 * or null when the thread is open or unknown.
 */
export function threadBannerState(thread) {
  if (!thread || !thread.state || thread.state === 'open') return null;
  if (thread.state === 'archived') {
    return {
      state: 'archived',
      text: tp('te.thread_archived_ro'),
      canReopen: false,
      reopenLabel: '',
      reopenShortLabel: '',
    };
  }
  if (thread.state === 'closed') {
    return {
      state: 'closed',
      text: tp('te.thread_closed_ro'),
      canReopen: true,
      reopenLabel: tp('te.reopen_to_comment'),
      reopenShortLabel: tp('te.reopen_thread_short'),
    };
  }
  return null;
}


/**
 * Computes the disabled state, click behavior, and tooltip of a block comment button so
 * read-only mode never produces dead clicks or misleading write tooltips.
 */
export function blockCommentButtonState({ readOnlyReason: reason = '', remarkCount = 0 } = {}) {
  if (!reason) {
    return { disabled: false, mode: 'write', title: tp('te.write_block_tip') };
  }
  if (remarkCount > 0) {
    return { disabled: false, mode: 'modal_readonly', title: tp('te.view_remarks_ro_tip', { reason }) };
  }
  return { disabled: true, mode: 'disabled', title: reason };
}


/**
 * Computes the tooltip of a verdict button: shows the read-only reason when blocked,
 * otherwise the choice label (or reset label when active) with its keyboard shortcut.
 */
export function verdictButtonTitle({ choiceLabel = '', shortcut = '', isActive = false, readOnlyReason: reason = '' } = {}) {
  if (reason) return reason;
  const base = isActive ? tp('te.reset_review') : choiceLabel;
  return shortcut ? `${base} (${shortcut})` : base;
}


/**
 * Returns localized bottom review bar strings adapted to document kind: read-kind documents
 * avoid mentioning review decks or verdicts.
 */
export function reviewBarLabels(doc) {
  const isDoc = isReadOnlyKind(doc);
  return {
    placeholder: tp(isDoc ? 'te.review_gen_ph_doc' : 'te.review_gen_ph_deck'),
    ariaLabel: tp(isDoc ? 'te.review_gen_aria_doc' : 'te.review_gen_aria_deck'),
    sendLabel: tp('te.review_send_btn'),
    sendTip: tp(isDoc ? 'te.review_send_tip_doc' : 'te.review_send_tip_deck'),
    finishLabel: tp('te.review_finish_btn'),
    finishTip: tp(isDoc ? 'te.review_finish_tip_doc' : 'te.review_finish_tip_deck'),
    discussLabel: tp('te.review_discuss_btn'),
    discussTip: tp(isDoc ? 'te.review_discuss_tip_doc' : 'te.review_discuss_tip_deck'),
    moreLabel: tp('te.review_more_btn'),
    moreTip: tp('te.review_more_tip'),
  };
}


/**
 * Formats the primary end-of-review button label with the count of pending remarks/verdicts.
 */
export function reviewBarPrimaryLabel(baseLabel, pendingCount = 0) {
  const n = Number(pendingCount) > 0 ? Math.floor(Number(pendingCount)) : 0;
  return n > 0 ? `${baseLabel} · ${n}` : baseLabel;
}


/**
 * Pure layout and action model of the deck end-of-review bar, for both wide (desktop, >= 900 px)
 * and narrow (phone, < 900 px) layouts:
 * - Main button: "Send and file away" (`validate`), carrying the pending count.
 * - Secondary menu: "Send (wait for a round)" (`send`), then "Send and discuss" (`discuss`).
 * Only `validate` files the deck/document; both secondary ways keep it open.
 */
export function reviewBarEndActions(doc, { pendingCount = 0, layout = 'wide' } = {}) {
  const labels = reviewBarLabels(doc);
  const isNarrow = layout === 'narrow' || layout === 'mobile' || (typeof layout === 'number' && layout < 900);
  const primary = {
    action: 'validate',
    id: 'finish',
    className: 'trv-review-finish',
    baseLabel: labels.finishLabel,
    label: reviewBarPrimaryLabel(labels.finishLabel, pendingCount),
    title: labels.finishTip,
    files: true,
    staysOpen: false,
    sendsToAgent: true,
  };
  const secondaryItems = [
    {
      action: 'send',
      id: 'send',
      className: 'trv-review-send',
      label: labels.sendLabel,
      title: labels.sendTip,
      files: false,
      staysOpen: true,
      sendsToAgent: true,
    },
    {
      action: 'discuss',
      id: 'discuss',
      className: 'trv-review-discuss',
      label: labels.discussLabel,
      title: labels.discussTip,
      files: false,
      staysOpen: true,
      sendsToAgent: true,
    },
  ];
  return {
    layout: isNarrow ? 'narrow' : 'wide',
    primary,
    secondaryMenu: {
      label: labels.moreLabel,
      title: labels.moreTip,
      includesGeneralRemark: isNarrow,
      items: secondaryItems,
    },
    ways: [primary, ...secondaryItems],
    barControls: isNarrow ? ['more', 'primary'] : ['meta', 'general_remark', 'more', 'primary'],
  };
}
