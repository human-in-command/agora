// @ts-check
/*
 * Odea v2 — decks-blocks-pure.js: the structure of the blocks of a review deck: headers taken from Markdown
 * titles, cards, panels, sections, the filtered and phone views of a list.
 *
 * Pure logic: neither DOM nor network.
 */

import { isReading } from './documents-pure.js';
import { DEFAULT_CHOICE, filterId, filtersOf } from './decks-choices-pure.js';

export const HEADING = /^\s{0,3}#{1,6}\s+\S/;


/** The longest description of a section, in characters. */
export const HEADER_MAX = 400;


/**
 * A heading: a section, or a short titled text without choices, which the server marks
 * (`heading_only`). Any other text is a card, named by its title if it has one (`cardTitle`).
 */
export function isHeader(b) {
  return isSection(b) || !!(b && b.heading_only);
}


/**
 * The title of a text card that starts with a Markdown title (without being a heading): it
 * shows at the top of the card and names it in the summary; null otherwise.
 */
export function cardTitle(b) {
  if (!b || b.type !== 'text' || isHeader(b) || !HEADING.test(lines(b)[0] || '')) return null;
  return headerTitle(b) || null;
}


/**
 * The lines of the text, without the leading empty lines (an agent starting its block with a
 * line break keeps its heading).
 */
export function lines(b) {
  const l = String(b.content || '').replace(/\r\n?/g, '\n').split('\n');
  const i = l.findIndex((x) => x.trim());
  return i < 0 ? [] : l.slice(i);
}


/**
 * What follows the title of a heading (the description of the section; the one the server
 * returns for a section).
 */
export function headerBody(b) {
  if (isSection(b) && typeof b.description === 'string') return b.description.trim();
  return lines(b).slice(1).join('\n').trim();
}


const online = (s) => s.replace(/`([^`]*)`/g, '$1').replace(/(\*\*|__|\*|_)(\S(?:.*?\S)?)\1/g, '$2').trim();


/**
 * The title of a heading: its first line, without the hashes (the one the server returns for
 * a section).
 */
export function headerTitle(b) {
  if (isSection(b) && typeof b.heading === 'string' && b.heading.trim()) return online(b.heading.trim());
  return online((lines(b)[0] || '').trim().replace(/^#+\s*/, '').replace(/\s+#+\s*$/, ''));
}


/** A content of a panel that another block opens: that block's card shows it. */
export function isContent(b) { return !!b && b.panel != null; }


/**
 * The blocks, each one that opens a panel carrying the other contents of that panel, in
 * order (`contents`). A content whose opening block is missing is a panel of its own.
 */
export function withPanels(blocks) {
  const list = blocks || [];
  if (!list.some(isContent)) return list;
  const ids = new Set(list.map((b) => b.id));
  const alone = list.map((b) => (isContent(b) && !ids.has(b.panel) ? { ...b, panel: null } : b));
  return alone.map((b) => {
    const contents = alone.filter((x) => x.panel === b.id);
    return contents.length ? { ...b, contents } : b;
  });
}


/** Everything a panel holds: the block that opens it, then its other contents. */
export function panelContents(b) { return b ? [b, ...(b.contents || [])] : []; }


/** A card: a live block that is neither a heading nor a content of another card. */
export function isCard(b) { return !isHeader(b) && !isContent(b) && !b.archived; }


/**
 * A card that asks a decision: the server gives a status, set or still "to see", only to a
 * panel that has choices. The others count nowhere, and can only be commented on.
 */
export function asksDecision(b) { return isCard(b) && !!b.status; }


/**
 * A `section` block: a title and a description, without status, grouping the following
 * blocks up to the next live section.
 */
// -- sections and filing (server v65) -------------------------------

export function isSection(b) { return !!b && b.type === 'section'; }


/** An archived section cuts nothing: its blocks join the previous one. */
export function isLiveSection(b) { return isSection(b) && !b.archived; }


/**
 * The server can file: the document view carries `choices`. The `section` field of
 * blocks is not enough: it predates the interface routes ("Add a section", "Move").
 */
export function fileable(doc) {
  return !!doc && Array.isArray(doc.choices);
}


/**
 * What opens a group in a document to decide: a heading, except an archived section.
 */
const opensGroup = (b) => isHeader(b) && !(isSection(b) && b.archived);


/**
 * Blocks filed into sections, in order: each heading opens its own; blocks before the first
 * heading make an untitled section. `ouvre`: what opens a group (a document to read: only
 * its live sections, its Markdown titles stay text).
 */
export function sections(blocks, opens = opensGroup) {
  const out = [];
  let cur = null;
  for (const b of blocks || []) {
    if (isContent(b)) continue; // in the card of the block that opens its panel
    if (opens(b)) {
      cur = { entete: b, titre: headerTitle(b), blocs: [] };
      out.push(cur);
      continue;
    }
    if (!cur) { cur = { entete: null, titre: '', blocs: [] }; out.push(cur); }
    cur.blocs.push(b);
  }
  return out;
}


/**
 * The blocks `ids` (new or changed since the human's feedback), each under its section
 * heading; a section with nothing new disappears with its title.
 */
export function onlyNew(blocks, ids) {
  const guard = new Set(ids || []);
  // something new in a panel: the whole panel is
  for (const b of blocks || []) if (isContent(b) && guard.has(b.id)) guard.add(b.panel);
  return sections(blocks).flatMap((s) => {
    const fresh = s.blocs.filter((b) => guard.has(b.id));
    const head = s.entete && (fresh.length || guard.has(s.entete.id)) ? [s.entete] : [];
    return [...head, ...fresh.flatMap(panelContents)];
  });
}


/**
 * The author of a remark, whatever its shape: the document list (`author`) or the remark
 * carried by the block (`by`).
 */
export function remarkAuthor(r) {
  return (r && (r.author || r.by)) || null;
}


/**
 * A human left a remark on this block, or on a content of the panel it opens: it counts as
 * handled, even if it is still "to see".
 */
export function commentedByHuman(b) {
  return panelContents(b).some((x) => (x.remarks || []).some((r) => {
    const a = remarkAuthor(r);
    return !!(a && a.agent_type === 'human');
  }));
}


/** A card still to decide: live, "to see", and without a human remark. */
export function isToReview(b) {
  return isCard(b) && b.status === 'to_review' && !commentedByHuman(b);
}


const holdsFile = (b) => panelContents(b).some((x) => x.type === 'attachment' && (x === b || !x.archived));


export function guard(b, filter, choice) {
  if (filter === 'captures') return holdsFile(b);
  if (filter === 'to_review') return isToReview(b);
  const c = choice.find((x) => filterId(x.cle) === filter);
  if (c) return !b.archived && b.status === c.cle;
  return true;
}


/**
 * The sections and cards the filter shows. Except "all", a section without a kept card
 * disappears with its title. Archived blocks (present when shown) pass "all" and "captures"
 * only: they can no longer be decided. `choix`: those of the document.
 */
export function filteredView(blocks, filter, choice = DEFAULT_CHOICE) {
  const f = filtersOf(choice).some(([c]) => c === filter) ? filter : 'tout';
  const s = sections(blocks).map((x) => ({ ...x, blocs: x.blocs.filter((b) => guard(b, f, choice)) }))
    .filter((x) => f === 'tout' || x.blocs.length);
  return { filtre: f, sections: s, cartes: s.flatMap((x) => x.blocs) };
}


/**
 * The same view for the phone, one card per screen: a heading shows above the cards of its
 * section, so one without cards becomes a card itself (it would never be seen).
 */
export function phoneView(view) {
  const s = view.sections.map((x) => (x.entete && !x.blocs.length
    ? { ...x, entete: null, blocs: [x.entete] } : x));
  return { ...view, sections: s, cartes: s.flatMap((x) => x.blocs) };
}


/**
 * The number of live cards behind each filter (a counter per choice, under `filterId`). A
 * status outside the choices counts as decided.
 */
export function accounts(blocks, choice = DEFAULT_CHOICE) {
  const c = { tout: 0, to_review: 0, captures: 0 };
  for (const x of choice) c[filterId(x.cle)] = 0;
  const keys = new Set(choice.map((x) => x.cle));
  for (const b of blocks || []) {
    if (!isCard(b)) continue;
    c.tout++;
    // a human remark handles the block: it leaves "to see"
    if (b.status === 'to_review') { if (!commentedByHuman(b)) c.to_review++; }
    else if (keys.has(b.status)) c[filterId(b.status)]++;
    if (holdsFile(b)) c.captures++;
  }
  return c;
}


/**
 * What remains to see in the document, recounted on its blocks after a decision or a remark;
 * null if the server does not give `to_review` (older server: the sign stays today's).
 */
export function leftToReview(doc, blocks) {
  if (!doc || !Number.isInteger(doc.to_review)) return null;
  return accounts(blocks).to_review;
}


/**
 * "I'm done" is always available in a deck to decide (the user comments instead of deciding
 * and had no action left to say they were done). While blocks remain without a decision, it
 * is discreet (the secondary button, "N without decision" beside); once everything is
 * decided (a block commented by a human counts as handled, an archived block no longer holds
 * back), it takes the shape of the big button, as from the start for a document to read.
 */
export function doneForm(doc, blocks) {
  if (isReading(doc)) return { forme: 'grand', reste: 0 };
  const remainder = accounts(blocks).to_review;
  return { forme: remainder ? 'discret' : 'grand', reste: remainder };
}
