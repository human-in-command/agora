// @ts-check
/*
 * Odea v2 — decks-merge-pure.js: the concurrent update of a deck: merging a block update, replacing a block,
 * the version conflict, and the rendering of a deck line in a thread.
 *
 * Pure logic: neither DOM nor network.
 */

import { tn, tp } from './i18n-pure.js';
import { DEFAULT_CHOICE, statusClass, statusLabel } from './decks-choices-pure.js';
import { commentedByHuman, withPanels } from './decks-blocks-pure.js';

/**
 * Merges a partial single-block server update onto the known block: single-block endpoints
 * (status change, edit, 409 refusal) often return an empty or missing `remarks` list and
 * omit `previous_verdict` or `open_proposals`. Known values are preserved unless the
 * incoming block carries non-empty replacements.
 */
export function mergeBlockUpdate(known, incoming, { preserveProposals = false } = {}) {
  if (!incoming) return known;
  if (!known || known.id !== incoming.id) return incoming;
  const incomingRemarks = Array.isArray(incoming.remarks) ? incoming.remarks : [];
  const knownRemarks = Array.isArray(known.remarks) ? known.remarks : [];
  const merged = { ...incoming };
  if (!incomingRemarks.length && knownRemarks.length) merged.remarks = knownRemarks;
  if (merged.previous_verdict == null && known.previous_verdict != null) {
    merged.previous_verdict = known.previous_verdict;
  }
  if (preserveProposals) {
    const incomingProps = Array.isArray(incoming.open_proposals) ? incoming.open_proposals : [];
    const knownProps = Array.isArray(known.open_proposals) ? known.open_proposals : [];
    if (!incomingProps.length && knownProps.length) merged.open_proposals = knownProps;
  }
  return merged;
}


/**
 * Updates a block after posting a remark: merges the returned block (if any) with the known
 * block and ensures the newly created remark is present in `remarks`.
 */
export function mergeBlockRemark(known, incomingBlock, remark) {
  const base = incomingBlock ? mergeBlockUpdate(known, incomingBlock, { preserveProposals: true }) : known;
  if (!base) return incomingBlock || null;
  if (!remark) return base;
  const rs = Array.isArray(base.remarks) ? base.remarks : [];
  if (remark.id != null && rs.some((r) => r && r.id === remark.id)) return base;
  return { ...base, remarks: [...rs, remark] };
}


/** The list with this block updated in place, preserving known remarks when omitted. */
export function replaceBlock(blocks, block) {
  if (!block) return blocks;
  return withPanels(blocks.map((b) => (b.id === block.id ? mergeBlockUpdate(b, block) : b)));
}


/**
 * A 409 `stale_version` refusal: the current block (the body carries it) and the sentence
 * to show; null for any other refusal. The sentence is the screen's, not the server's `why`
 * (written for agents: identifier, version numbers): who changed the block, by their
 * readable name (`nameIt(modified_by)`, authorName) if known, and its status.
 */
export function conflict(e, nameIt, choice = DEFAULT_CHOICE) {
  const c = e && e.body;
  if (!e || e.status !== 409 || !c || c.error !== 'stale_version' || !c.block) return null;
  const s = statusLabel(c.block.status || 'to_review', choice);
  let who = '';
  try { who = c.block.modified_by && nameIt ? String(nameIt(c.block.modified_by) || '').trim() : ''; } catch (x) { who = ''; }
  return { bloc: c.block,
    message: tp('trv.conflict_msg', { qui: who || tp('trv.someone_cap'), s: String(s).toLowerCase() }) };
}


/**
 * The block of the refusal to put in place of the known block: the refusal carries the
 * current state but not the remarks (empty or missing list); those known are then kept,
 * rather than showing "no remark" until the reread.
 */
export function mergeConflict(known, refusal) {
  return mergeBlockUpdate(known, refusal);
}


/**
 * The thread line "Review deck « … » opened by …"; also the grouped line "X added N files to
 * « … »" (it carries the document number and leads there likewise).
 */
export function isDeckLine(m) {
  return !!m && m.kind === 'system' && m.event === 'document'
    && !!(m.event_data && (m.event_data.travail || m.event_data.fichiers || m.event_data.action === 'ready'))
    && !m.event_data.archive_doc && !m.event_data.epingle_doc;
}


/**
 * Builds the list of round tabs for a multi-round document (`round > 1` or `rounds.length > 1`).
 * Returns `[]` for single-round documents.
 */
export function deckRoundTabs(doc, latestRoundOverride = null, roundsOverride = null) {
  const rawRounds = Array.isArray(roundsOverride) && roundsOverride.length
    ? roundsOverride
    : (doc && Array.isArray(doc.rounds) ? doc.rounds : []);
  const docRound = Number.isInteger(doc && doc.round) && doc.round > 0 ? doc.round : 1;
  const maxFromList = rawRounds.reduce((m, r) => Math.max(m, Number(r && r.n) || 0), 0);
  const latest = Math.max(docRound, maxFromList, Number(latestRoundOverride) || 1);
  if (latest <= 1 && rawRounds.length <= 1) return [];
  const byN = new Map();
  for (const r of rawRounds) {
    const n = Number(r && r.n);
    if (n > 0) byN.set(n, r);
  }
  const tabs = [];
  for (let n = 1; n <= latest; n += 1) {
    const info = byN.get(n) || {};
    tabs.push({
      n,
      current: n === latest,
      reviewed: !!info.reviewed_at || (n < latest) || (n === latest && doc && doc.state === 'reviewed'),
      ready: !!info.ready_at || (n === latest && doc && doc.state === 'ready'),
    });
  }
  return tabs;
}


/**
 * The number of the document this line opens: the one it carries; for an older line (without
 * number), the document with the same title opened at the same instant, else the last with
 * the same title; null if nothing matches.
 */
export function lineDocument(m, docList) {
  if (!isDeckLine(m)) return null;
  if (m.event_data.document) return m.event_data.document;
  const sameOnes = (docList || []).filter((d) => d.title === m.event_data.titre);
  const same = sameOnes.find((d) => d.created_at === m.created_at);
  if (same) return same.id;
  return sameOnes.length ? sameOnes[sameOnes.length - 1].id : null;
}


export function summaryLabel(b) { return `${b.tranches} / ${b.total}`; }


export function remarksLabel(n) {
  if (!n) return tp('trv.no_remark');
  return tn('docs.remarks', n);
}


/**
 * The sign shown in place of the status: "Commented" replaces "to see" as soon as a human
 * remarked on the block; a set status stays its own. null: still "to see", nothing to show.
 * `cle` is the color class (`neutre` for a choice set by the agent).
 */
export function blockSign(b, choice = DEFAULT_CHOICE) {
  if (!b || b.archived) return null;
  if (b.status === 'to_review' && commentedByHuman(b)) return { cle: 'commente', libelle: tp('trv.st_commented') };
  if (b.status && b.status !== 'to_review') return { cle: statusClass(b.status), libelle: statusLabel(b.status, choice) };
  return null;
}


/** The composer chip: "on block #N". Removing it goes back to the document. */
export function chipLabel(blockId) {
  return tp('trv.on_block', { id: blockId });
}


/** The link of a block remark in the discussion: "on block #N · title". */
export function onBlockLabel(id, title) {
  const t = String(title || '').trim();
  return t ? `${tp('trv.on_block', { id })} · ${t}` : tp('trv.on_block', { id });
}


/** Where a remark goes: the chosen block, else the document. */
export function remarkPath(tid, docId, blockId) {
  if (blockId) return `/api/v3/ui/threads/${tid}/blocks/${blockId}/remarks`;
  return `/api/v3/ui/threads/${tid}/decks/${docId}/remarks`;
}


/** The single list of the document, chronological. */
export function remarkListPath(tid, docId) {
  return `/api/v3/threads/${tid}/decks/${docId}/remarks`;
}


/**
 * A remark of the list, or the one a block send returns (`by` / `at` / `block_id`), in the
 * same shape. The targeted passage (`anchor`), the block version at placement and its state;
 * null without them.
 */
export function remarkList(r) {
  if (!r) return null;
  const block = r.block !== undefined && r.block !== null ? r.block
    : (r.block_id !== undefined && r.block_id !== null ? r.block_id : null);
  const anchor = r.anchor && typeof r.anchor.quote === 'string' ? r.anchor : null;
  return {
    id: r.id, block, body: r.body || '',
    author: r.author || r.by || null,
    created_at: r.created_at || r.at || null,
    ...(anchor ? { anchor, anchor_version: r.anchor_version ?? null, anchor_state: r.anchor_state || null } : {}),
    // "Resolved": without the field, the server cannot resolve
    ...('resolved_at' in r ? { resolved_at: r.resolved_at || null, resolved_by: r.resolved_by || null } : {}),
  };
}


/** "2 / 3": the place of the card among those shown. */
export function positionLabel(ids, id) {
  const i = ids.indexOf(id);
  return `${i < 0 ? '—' : i + 1} / ${ids.length}`;
}
