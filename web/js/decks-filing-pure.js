// @ts-check
/*
 * Odea v2 — decks-filing-pure.js: the human's structural gestures on a deck: adding a section, moving a block,
 * and the refusals the server answers.
 *
 * Pure logic: neither DOM nor network.
 */

import { tp } from './i18n-pure.js';
import { swiped } from './decks-choices-pure.js';
import { HEADER_MAX, isContent, isLiveSection, isSection, sections } from './decks-blocks-pure.js';

/** The bounds of a section (domain/decks: TITLE_MAX, HEADER_MAX). */
// -- add a section, move (the human's actions) ----------------

export const SECTION_TITLE_MAX = 200;


export const SECTION_DESCRIPTION_MAX = HEADER_MAX;


/**
 * The `content` of a section typed by the human: title on the first line, description below;
 * `{ erreur }` if the server would refuse it (missing or too long title, too long
 * description).
 */
export function sectionContent(title, description) {
  const t = String(title || '').replace(/\s+/g, ' ').trim();
  const d = String(description || '').replace(/\r\n?/g, '\n').trim();
  if (!t) return { erreur: tp('trv.sec_title_missing') };
  if (t.length > SECTION_TITLE_MAX) return { erreur: tp('trv.sec_title_long', { n: t.length, max: SECTION_TITLE_MAX }) };
  if (d.length > SECTION_DESCRIPTION_MAX) {
    return { erreur: tp('trv.sec_desc_long', { n: d.length, max: SECTION_DESCRIPTION_MAX }) };
  }
  return { content: d ? `${t}\n${d}` : t };
}


/**
 * The `after` of a section starting at block `id`: the previous live block, 0 at the top;
 * `id` null or absent: at the end of the document.
 */
export function afterForSection(blocks, id) {
  const aliveList = (blocks || []).filter((b) => !b.archived).map((b) => b.id);
  const i = id == null ? -1 : aliveList.indexOf(id);
  if (i < 0) return aliveList.length ? aliveList[aliveList.length - 1] : 0;
  return i === 0 ? 0 : aliveList[i - 1];
}


/**
 * The blocks of a live section (without it), in order: up to the next live section.
 */
export function sectionBlocks(blocks, id) {
  const l = blocks || [];
  const i = l.findIndex((b) => b.id === id);
  if (i < 0 || !isLiveSection(l[i])) return [];
  const out = [];
  for (let k = i + 1; k < l.length && !isLiveSection(l[k]); k++) if (!isContent(l[k])) out.push(l[k]);
  return out;
}


/**
 * Where to move block `id`: `[{ after, libelle, actuelle }]`, `actuelle` for today's place
 * (nothing would move). `withBlocks`: a section leaves with its blocks, after another section
 * and its own, or at the top (0: before the first section). A content of a panel moves inside
 * it; a panel, after a whole panel. `nommer(b)`: the short name of a block.
 */
export function targetsList(blocks, id, withBlocks, nameIt = (b) => `#${b.id}`) {
  const aliveList = (blocks || []).filter((b) => !b.archived);
  if (withBlocks) {
    const secs = aliveList.filter(isSection);
    const i = secs.findIndex((s) => s.id === id);
    const out = [{ after: 0, libelle: tp('trv.move_top_sec'), actuelle: i === 0 }];
    secs.forEach((s, k) => {
      if (s.id !== id) out.push({ after: s.id, libelle: tp('trv.move_after_sec_blocks', { nom: nameIt(s) }), actuelle: k === i - 1 });
    });
    return out;
  }
  const { panel } = aliveList.find((b) => b.id === id) || {};
  const places = aliveList.filter((b) => (panel != null ? b.id === panel || b.panel === panel : !isContent(b)));
  const i = places.findIndex((b) => b.id === id);
  const out = panel != null ? [] : [{ after: 0, libelle: tp('trv.move_top_deck'), actuelle: i === 0 }];
  places.forEach((b, k) => {
    if (b.id === id) return;
    const name = isSection(b) ? tp('trv.the_section', { nom: nameIt(b) }) : `#${b.id} · ${nameIt(b)}`;
    out.push({ after: b.id, libelle: tp('trv.move_after', { nom: name }), actuelle: k === i - 1 });
  });
  return out;
}


/**
 * The move a drop in the summary is worth (desktop): a block dragged onto another files
 * after it (onto a section title: at the top of that section); a section dragged onto
 * another leaves with its blocks after it and its own. null: nothing to do. `glisse`,
 * `cible`: `{ id, section }`.
 */
export function depositMove(swiped, target) {
  if (!swiped || !target || swiped.id === target.id) return null;
  if (swiped.section) return target.section ? { after: target.id, with_blocks: true } : null;
  return { after: target.id };
}


/** The body of `POST …/blocks/{n}/move`. */
export function moveBody(b, after, withBlocks) {
  return withBlocks ? { version: b.version, after, with_blocks: true } : { version: b.version, after };
}


export const movePath = (tid, id) => `/api/v3/ui/threads/${tid}/blocks/${id}/move`;


export const sectionsPath = (tid, docId) => `/api/v3/ui/threads/${tid}/decks/${docId}/sections`;


/** A filing refusal (added section, moved block) in plain words. */
export function filingRefusal(e) {
  const b = (e && e.body) || {};
  if (e && e.status === 0) return tp('trv.err_no_reply');
  if (b.error === 'stale_version') return tp('trv.err_stale_reorder');
  if (b.error === 'secret_refuse') return tp('trv.err_sec_secret');
  if (b.error === 'thread_closed') return tp('trv.err_closed_reorder');
  if (b.error === 'document_archived') return tp('trv.err_archived_reorder');
  if (b.error === 'block_archived') return tp('trv.err_block_archived_move');
  if (e && (e.status === 404 || e.status === 405) && (!b.error || b.error === 'not_found' || b.error === 'method_not_allowed')) {
    return tp('trv.err_no_reorder_srv');
  }
  return b.why || (e && e.message) || tp('trv.err_action_failed');
}
