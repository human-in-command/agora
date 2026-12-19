// @ts-check
/*
 * Odea v2 — decks-proposals-pure.js: the proposals on a deck block (server v65): the correction of a block, the
 * diff of a proposal, the versions of a block.
 *
 * Pure logic: neither DOM nor network.
 */

import { tn, tp } from './i18n-pure.js';
import { WORDS } from './documents-pure.js';
import { DEFAULT_CHOICE, statusLabel } from './decks-choices-pure.js';
import { lines } from './decks-blocks-pure.js';
import { CAPTION_MAX } from './decks-attachments-pure.js';
import { SECTION_DESCRIPTION_MAX, SECTION_TITLE_MAX } from './decks-filing-pure.js';

/** The server bounds (domain/decks.CONTENU_MAX, domain/proposals.MOTIF_MAX). */
// -- proposals (server v65) -----------------------------------------
// The human corrects a block: their correction applies right away. An agent's proposal is
// read as a diff, then accepted or refused.

/** The server bounds (domain/decks.CONTENU_MAX, domain/proposals.MOTIF_MAX). */

export const CONTENT_MAX = 100000;


export const REASON_MAX = 500;


/** The server knows proposals: the block carries `open_proposals`. */
export function proposable(b) { return !!b && Array.isArray(b.open_proposals); }


/** The ids of the block's open proposals; [] without a v65 server. */
export function openOnesOf(b) { return proposable(b) ? b.open_proposals.filter(Number.isInteger) : []; }


/** The number of open proposals of a document (its view carries it, v65). */
export function documentProposals(doc) {
  return doc && Number.isInteger(doc.open_proposals) ? doc.open_proposals : 0;
}


export function proposalsLabel(n) { return tn('trv.proposals', n); }


export const correctPath = (tid, id) => `/api/v3/ui/threads/${tid}/blocks/${id}/proposals`;


export const proposalPath = (tid, p) => `/api/v3/threads/${tid}/proposals/${p}`;


/** `action`: accept | reject. */
export const decidePath = (tid, p, action) => `/api/v3/ui/threads/${tid}/proposals/${p}/${action}`;


export const versionsPath = (tid, id) => `/api/v3/threads/${tid}/blocks/${id}/versions`;


/** The field a correction changes: the caption of an attachment, the text otherwise. */
export function correctedField(b) { return b && b.type === 'attachment' ? 'caption' : 'content'; }

/** Whether a block's correction edits its caption (single-line input) rather than content. */
export function isCaptionCorrection(b) { return correctedField(b) === 'caption'; }


/** The starting text of a correction. */
export function textToCorrect(b) {
  if (!b) return '';
  return String((correctedField(b) === 'caption' ? b.caption : b.content) || '');
}


/**
 * What a section admits (domain/decks.valider_section): the title of the first line
 * without its `#`, the description below.
 */
function sectionRefusal(t) {
  const l = t.split('\n');
  const i = l.findIndex((x) => x.trim());
  const title = i < 0 ? '' : l[i].replace(/^\s{0,3}#{1,6}\s*/, '').replace(/\s+#+\s*$/, '').replace(/\s+/g, ' ').trim();
  const desc = i < 0 ? '' : l.slice(i + 1).join('\n').trim();
  if (!title) return tp('trv.sec_title_first_line');
  if (title.length > SECTION_TITLE_MAX) return tp('trv.sec_title_long', { n: title.length, max: SECTION_TITLE_MAX });
  if (desc.length > SECTION_DESCRIPTION_MAX) {
    return tp('trv.sec_desc_long', { n: desc.length, max: SECTION_DESCRIPTION_MAX });
  }
  return null;
}


/**
 * The body of `POST /api/v3/ui/…/blocks/{n}/proposals`: the version read, the corrected
 * field, the reason if said; `{ erreur }` if the server would refuse it, or if there is
 * nothing to send.
 */
export function correctionBody(b, text, reason) {
  const field = correctedField(b);
  const t = field === 'caption' ? String(text || '').trim() : String(text || '').replace(/\r\n?/g, '\n');
  const m = String(reason || '').trim();
  if (t.trim() === textToCorrect(b).replace(/\r\n?/g, '\n').trim()) return { erreur: tp('trv.corr_unchanged') };
  if (field === 'content' && !t.trim()) return { erreur: tp('trv.corr_empty') };
  if (field === 'content' && t.length > CONTENT_MAX) return { erreur: tp('trv.corr_text_long', { n: t.length, max: CONTENT_MAX }) };
  if (field === 'caption' && t.length > CAPTION_MAX) return { erreur: tp('trv.corr_caption_long', { n: t.length, max: CAPTION_MAX }) };
  if (b && b.type === 'section') {
    const r = sectionRefusal(t);
    if (r) return { erreur: r };
  }
  if (m.length > REASON_MAX) return { erreur: tp('trv.corr_reason_long', { n: m.length, max: REASON_MAX }) };
  return { corps: m ? { version: b.version, [field]: t, reason: m } : { version: b.version, [field]: t } };
}


/**
 * The server's unified diff as lines: `ajout`, `retrait`, `contexte`, and `saut` between two
 * hunks; file headers are removed.
 */
export function diffLines(diff) {
  const out = [];
  let chunkList = 0;
  for (const l of String(diff || '').replace(/\r\n?/g, '\n').split('\n')) {
    if (!l || l.startsWith('--- ') || l.startsWith('+++ ') || l.startsWith('\\')) continue;
    if (l.startsWith('@@')) {
      if (chunkList++) out.push({ genre: 'saut', texte: '' });
      continue;
    }
    const c = l[0];
    out.push({ genre: c === '+' ? 'ajout' : c === '-' ? 'retrait' : 'contexte', texte: l.slice(1) });
  }
  // a replaced line reads "− then +", like a unified diff
  const row = [];
  for (let i = 0; i <= out.length; i++) {
    const x = out[i];
    if (x && (x.genre === 'ajout' || x.genre === 'retrait')) continue;
    let j = i - 1;
    while (j >= 0 && (out[j].genre === 'ajout' || out[j].genre === 'retrait')) j--;
    const run = out.slice(j + 1, i);
    row.push(...run.filter((y) => y.genre === 'retrait'), ...run.filter((y) => y.genre === 'ajout'));
    if (x) row.push(x);
  }
  return row;
}


export function diffSummary(lines) {
  return { ajouts: lines.filter((l) => l.genre === 'ajout').length, retraits: lines.filter((l) => l.genre === 'retrait').length };
}


/**
 * Pure line-by-line diff between a previous block version and the current text.
 * Returns { ajouts, retraits, lines } using the same line genres ('ajout', 'retrait', 'contexte')
 * as server proposal diffs, capped to keep large blocks fast.
 */
export function blockLineDiff(oldText, newText) {
  const a = String(oldText || '').replace(/\r\n?/g, '\n').split('\n');
  const b = String(newText || '').replace(/\r\n?/g, '\n').split('\n');
  if (a.length === b.length && a.every((l, i) => l === b[i])) {
    return { ajouts: 0, retraits: 0, lines: [] };
  }
  const m = a.length;
  const n = b.length;
  // Fast fallback for very large blocks (> 200 lines each): trim shared prefix/suffix.
  if (m * n > 40000) {
    let p = 0;
    while (p < m && p < n && a[p] === b[p]) p++;
    let sa = m - 1;
    let sb = n - 1;
    while (sa >= p && sb >= p && a[sa] === b[sb]) { sa--; sb--; }
    const lines = [];
    for (let i = p; i <= sa; i++) lines.push({ genre: 'retrait', texte: a[i] });
    for (let j = p; j <= sb; j++) lines.push({ genre: 'ajout', texte: b[j] });
    return { ...diffSummary(lines), lines };
  }
  // Standard LCS DP table.
  const dp = Array.from({ length: m + 1 }, () => new Uint16Array(n + 1));
  for (let i = m - 1; i >= 0; i--) {
    for (let j = n - 1; j >= 0; j--) {
      dp[i][j] = a[i] === b[j] ? dp[i + 1][j + 1] + 1 : Math.max(dp[i + 1][j], dp[i][j + 1]);
    }
  }
  const raw = [];
  let i = 0;
  let j = 0;
  while (i < m && j < n) {
    if (a[i] === b[j]) { raw.push({ genre: 'contexte', texte: a[i] }); i++; j++; }
    else if (dp[i + 1][j] >= dp[i][j + 1]) { raw.push({ genre: 'retrait', texte: a[i] }); i++; }
    else { raw.push({ genre: 'ajout', texte: b[j] }); j++; }
  }
  while (i < m) raw.push({ genre: 'retrait', texte: a[i++] });
  while (j < n) raw.push({ genre: 'ajout', texte: b[j++] });
  // Keep only changed lines plus 1 line of surrounding context.
  const keep = new Set();
  for (let k = 0; k < raw.length; k++) {
    if (raw[k].genre !== 'contexte') {
      if (k > 0) keep.add(k - 1);
      keep.add(k);
      if (k + 1 < raw.length) keep.add(k + 1);
    }
  }
  const lines = [];
  let prevIdx = -1;
  for (let k = 0; k < raw.length; k++) {
    if (!keep.has(k)) continue;
    if (prevIdx !== -1 && k > prevIdx + 1) lines.push({ genre: 'saut', texte: '' });
    lines.push(raw[k]);
    prevIdx = k;
  }
  return { ...diffSummary(lines), lines };
}


/** "Nexus proposes a change"; `nommer(auteur)`: authorName. */
export function proposalTitle(p, nameIt) {
  let who = '';
  try { who = p && p.author && nameIt ? String(nameIt(p.author) || '').trim() : ''; } catch (x) { who = ''; }
  return tp(p && p.operation === 'archive' ? 'trv.prop_archive' : 'trv.prop_edit', { qui: who || tp('trv.someone_cap') });
}


/**
 * A proposal open on a block version that is no longer current: it can no longer be
 * accepted, only refused. null otherwise.
 */
export function staleNotice(p) {
  if (!p || !p.stale) return null;
  return tp('trv.prop_stale', { base: p.base_version, cur: p.block_version });
}


/** Open: still to be decided. */
export function decidableItem(p) { return !!p && p.state === 'open'; }


const CLOSED_STATES = { accepted: 'trv.prop_accepted', rejected: 'trv.prop_refused', withdrawn: 'trv.prop_withdrawn' };


/**
 * A refusal of a correction, an acceptance or a refusal, in plain words. `m`: the words of
 * what is written (`wordsOf`).
 */
export function proposalRefusal(e, m = WORDS.assemblage) {
  const b = (e && e.body) || {};
  if (e && e.status === 0) return tp('trv.err_no_reply');
  if (b.error === 'secret_refuse') return tp('trv.err_text_secret');
  if (b.error === 'proposal_closed') return tp('trv.err_prop_closed', { etat: tp(CLOSED_STATES[b.state] || 'trv.prop_decided'), le: m.le });
  if (b.error === 'stale_version' || b.error === 'proposal_stale') return tp('trv.err_block_changed');
  if (b.error === 'thread_closed') return tp('trv.err_closed_write', { le: m.le });
  if (b.error === 'document_archived') return tp('trv.err_archived_write', { ce: m.Ce });
  if (b.error === 'block_archived') return tp('trv.err_block_archived_edit');
  if (e && (e.status === 404 || e.status === 405) && (!b.error || b.error === 'not_found' || b.error === 'method_not_allowed')) {
    return tp('trv.err_no_props_srv');
  }
  return b.why || (e && e.message) || tp('trv.err_action_failed');
}


/**
 * The current block of a "stale" refusal (409 `stale_version` of a correction,
 * `proposal_stale` of an acceptance); null otherwise.
 */
export function staleState(e) {
  const b = e && e.body;
  if (!e || e.status !== 409 || !b || !b.block || !['stale_version', 'proposal_stale'].includes(b.error)) return null;
  return { bloc: b.block, version: Number.isInteger(b.current_version) ? b.current_version : b.block.version };
}


const VERSION_ACTIONS = { add: 'trv.ver_added', edit: 'trv.ver_edited', move: 'trv.ver_moved', archive: 'trv.ver_archived', restore: 'trv.ver_restored' };


/**
 * A version of a block's history: `quoi` ("Changed by Alice", "Kept by Alice") and, from a
 * proposal, `proposition`.
 */
export function versionLine(v, nameIt, choice = DEFAULT_CHOICE) {
  let who = '';
  try { who = v && v.by && nameIt ? String(nameIt(v.by) || '').trim() : ''; } catch (x) { who = ''; }
  let action = VERSION_ACTIONS[v.operation] ? tp(VERSION_ACTIONS[v.operation]) : v.operation;
  if (v.operation === 'status') action = v.status === 'to_review' ? tp('trv.ver_reset_to_see') : statusLabel(v.status, choice);
  return { quoi: who ? tp('trv.ver_by', { geste: action, qui: who }) : action,
    proposition: Number.isInteger(v.proposal) ? tp('trv.ver_from_prop', { n: v.proposal }) : null };
}


/** Versions, most recent first. */
export function recentVersions(versions) {
  return [...(versions || [])].sort((a, b) => b.version - a.version);
}
