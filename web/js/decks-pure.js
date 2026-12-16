// @ts-check
/*
 * Odea v2 — decks-pure.js: the rules of the screen of a review deck with blocks: section
 * headings taken from Markdown titles, cards to decide, filter, summary, pairs of
 * attachments, keyboard and finger gestures, status in one action, version conflict, link
 * from the thread line. Neither DOM nor network: testable by node alone
 * (tests/front/travail.test.mjs).
 * A file deposited directly in the document (dragged, pasted or chosen): its route, what is
 * refused before sending, the server refusals said plainly, the progress of a send of
 * several files, and the grouped thread line (tests/front/depot-585.test.mjs).
 */

import { tn, tp } from './i18n-pure.js';
import { parisDayKey, parisParts } from './formats-pure.js';
import { GENERIC, refusalBeforeSend, readableSize, SIZE_MAX } from './attachments-pure.js';
import { isReading, WORDS } from './documents-pure.js';

export const LABELS = {
  get to_review() { return tp('trv.st_to_see'); },
  get kept() { return tp('trv.st_kept'); },
  get discarded() { return tp('trv.st_discarded'); },
  get to_redo() { return tp('trv.st_redo'); },
};

// -- the choices of a document to decide ------------------------------------

/** The choices of a document that set none (domain/decks.CHOIX_DEFAUT). */
export const DEFAULT_CHOICE = Object.freeze([
  { cle: 'kept', get libelle() { return tp('trv.st_kept'); }, reprise: false },
  { cle: 'to_redo', get libelle() { return tp('trv.st_redo'); }, reprise: true },
  { cle: 'discarded', get libelle() { return tp('trv.st_discarded'); }, reprise: false },
]);
/**
 * Stored block statuses and the names the API gives them (compat/names.json, domain
 * `blocs.statut`): blocks carry the API names.
 */
export const STATUS_API_NAMES = Object.freeze({ a_voir: 'to_review', retenu: 'kept', ecarte: 'discarded', a_refaire: 'to_redo' });
const LETTERS = { kept: 'R', to_redo: 'F', discarded: 'E' };
const PLURALS = { kept: 'trv.flt_kept', to_redo: 'trv.st_redo', discarded: 'trv.flt_discarded' };
const RESERVED = new Set(['tout', 'to_review', 'captures']);
/** The known color classes; a choice set by the agent is neutral. */
const COLORS = new Set(['kept', 'to_redo', 'discarded', 'to_review', 'commente', 'archive']);

const DEFAULT_CHOICE_I18N = {
  kept: { key: 'trv.st_kept', defaults: new Set(['kept', 'keep', 'retained', 'retenu', 'garder']) },
  to_redo: { key: 'trv.st_redo', defaults: new Set(['to_redo', 'to redo', 'redo', 'a_refaire', 'a refaire', 'reprendre']) },
  discarded: { key: 'trv.st_discarded', defaults: new Set(['discarded', 'discard', 'ecarte', 'ecarter']) },
};

function foldChoiceLabel(label) {
  return String(label || '').trim().toLowerCase().normalize('NFD').replace(/[\u0300-\u036f]/g, '');
}

/**
 * Returns the i18n key for a canonical verdict choice when its label is a default
 * English or French label (or empty); returns null for custom user-defined labels.
 */
export function defaultChoiceLabelKey(canonicalKey, rawLabel) {
  const entry = DEFAULT_CHOICE_I18N[canonicalKey];
  if (!entry) return null;
  const folded = foldChoiceLabel(rawLabel);
  return (!folded || entry.defaults.has(folded)) ? entry.key : null;
}

/**
 * Localizes a choice label when it matches a canonical default choice label,
 * preserving custom user-defined labels verbatim.
 */
export function localizeChoiceLabel(key, label) {
  const canonical = STATUS_API_NAMES[key] || key;
  const i18nKey = defaultChoiceLabelKey(canonical, label);
  return i18nKey ? tp(i18nKey) : String(label || canonical || '');
}

/**
 * The choices of the document: those its panels offer, all together, as the server gives
 * them; none for a document without any decision to take.
 */
export function documentChoices(doc) { return readChoices(doc); }

/** The choices of one panel: none when it asks no decision. */
export function blockChoices(b) { return readChoices(b); }

function readChoices(o) {
  const raw = o && Array.isArray(o.choices) ? o.choices : [];
  const seenOnes = new Set();
  const out = [];
  for (const c of raw) {
    // A choice key is free data and reaches the interface untranslated, while block
    // statuses come translated: a key that is also a stored status name takes the name
    // the blocks carry, otherwise a decided block matches no choice (no button lit, not
    // counted, default layout never recognized). The server translates it back on write.
    const given = c && typeof c.key === 'string' ? c.key : '';
    const key = STATUS_API_NAMES[given] || given;
    if (!key || key === 'to_review' || seenOnes.has(key)) continue;
    seenOnes.add(key);
    const i18nKey = defaultChoiceLabelKey(key, c.label);
    if (i18nKey) {
      out.push({ cle: key, get libelle() { return tp(i18nKey); }, reprise: !!c.resume });
    } else {
      out.push({ cle: key, libelle: String(c.label || key), reprise: !!c.resume });
    }
  }
  return out;
}

/**
 * The identifier of the filter (and counter) of a choice: its key, unless it takes the name
 * of a screen filter ("All" gives `tout`).
 */
export function filterId(key) { return RESERVED.has(key) ? `ch_${key}` : key; }

/** The view filters for these choices: All, To see, one per choice, Files. */
export function filtersOf(choice = DEFAULT_CHOICE) {
  return [['tout', tp('threads.all')], ['to_review', tp('trv.st_to_see')],
    ...choice.map((c) => [filterId(c.cle), PLURALS[c.cle] ? tp(PLURALS[c.cle]) : c.libelle]),
    ['captures', tp('trv.flt_files')]];
}

/**
 * The filters worth a button: a deck whose panels offer different choices has many, so past
 * one panel's worth of them (four) only those that find something, and the set one, stay.
 */
export function usefulFilters(filters, counts, current) {
  const fixed = ['tout', 'to_review', 'captures'];
  const many = filters.filter(([key]) => !fixed.includes(key)).length > 4;
  return filters.filter(([key]) => !many || fixed.includes(key) || key === current || counts[key] > 0);
}

/**
 * The color class of a status: the three default ones keep theirs, a choice set by the agent
 * is neutral.
 */
export function statusClass(key) { return COLORS.has(key) ? key : 'neutre'; }

/** The label of a status: that of the choice, else the former one. */
export function statusLabel(status, choice = DEFAULT_CHOICE) {
  if (status === 'to_review') return LABELS.to_review;
  const c = (choice || []).find((x) => x.cle === status);
  return c ? c.libelle : (LABELS[status] || status);
}

/**
 * The shortcut of the choice of rank `i`: R, F, E for the default ones, the digit of its
 * rank otherwise (1 to 6). `choice`: the whole set; a set mixing default and agent choices
 * keeps digits throughout, so that the keys read in order.
 */
export function choiceShortcut(c, i, choice = null) {
  const letters = !choice || choice.every((x) => LETTERS[x.cle]);
  return (letters && LETTERS[c.cle]) || String(i + 1);
}

const HEADING = /^\s{0,3}#{1,6}\s+\S/;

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
function lines(b) {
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

// -- sections and filing (server v65) -------------------------------

/**
 * A `section` block: a title and a description, without status, grouping the following
 * blocks up to the next live section.
 */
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

function guard(b, filter, choice) {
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

/**
 * Opening records the visit of any document: it marks it "opened" without taking it out of
 * the list; only "File" (or "I'm done") files it. Unknown document (failed read): no visit.
 */
export function visitOnOpen(doc) {
  return !!doc;
}

/**
 * "n / total decided", over the panels that ask a decision, and the parts of the bar (one
 * per choice, in order: kept, to redo, discarded by default), in rounded percentages. `classe`: the color of the part; an agent's
 * choice, neutral, is told apart from its neighbor by its rank (`ch-1` to `ch-6`).
 */
export function summary(blocks, choice = DEFAULT_CHOICE) {
  const c = accounts(blocks, choice);
  const asking = (blocks || []).filter(asksDecision);
  const commented = asking.filter((b) => b.status === 'to_review' && commentedByHuman(b)).length;
  const pct = (n) => (asking.length ? Math.round((100 * n) / asking.length) : 0);
  // a block commented without a decision has its counter, "N commented", and no longer
  // counts as decided; only the label changes: it remains handled for "I'm done" (doneForm)
  return {
    total: asking.length, tranches: asking.length - c.to_review - commented, par: { ...c, commente: commented },
    parts: [
      ...choice.map((x, i) => {
        const k = statusClass(x.cle);
        return { statut: x.cle, pct: pct(c[filterId(x.cle)]), classe: k === 'neutre' ? `st-neutre ch-${i + 1}` : `st-${k}` };
      }),
      { statut: 'commente', pct: pct(commented), classe: 'st-commente' },
    ],
  };
}

/**
 * The rows of a section: by default one block per row (1 column, contract `rangees(blocs)`
 * unchanged); in Board mode side by side (`colonnes` = 2 or 3), consecutive cards outside a
 * section group by `colonnes` to compare variants head on.
 */
export function rows(blocks, columns = 1) {
  const n = Number.isInteger(columns) && columns > 1 ? Math.min(columns, 3) : 1;
  if (n <= 1) return (blocks || []).map((b) => [b]);
  const out = [];
  let cur = [];
  const push = () => { if (cur.length) { out.push(cur); cur = []; } };
  for (const b of blocks || []) {
    if (isSection(b)) { push(); out.push([b]); }
    else {
      cur.push(b);
      if (cur.length >= n) push();
    }
  }
  push();
  return out;
}

/**
 * The rows of a deck its agent laid out: a panel goes below the one before it, or beside
 * it (`beside`). `blocks`, the shown ones of a section; `all`, every block of the deck: a
 * panel a filter hides still separates its neighbors.
 */
export function laidOutRows(blocks, all) {
  const row = new Map();
  let n = 0;
  let open = false; // a panel above, in this chapter, to stand beside
  for (const b of all || []) {
    if (b.archived || isContent(b)) continue;
    if (!b.beside || !open || isHeader(b)) n += 1;
    open = !isHeader(b);
    row.set(b.id, n);
  }
  const out = [];
  let last = null;
  for (const b of blocks || []) {
    const r = row.get(b.id);
    if (out.length && r !== undefined && r === last) out[out.length - 1].push(b);
    else out.push([b]);
    last = r;
  }
  return out;
}

/**
 * The greatest current version among the live blocks of the document (at least 1).
 */
export function maxDocumentVersion(blocks) {
  let max = 1;
  for (const b of blocks || []) {
    if (b && !b.archived && Number.isInteger(b.version) && b.version > max) max = b.version;
  }
  return max;
}

/**
 * The effective display mode of a unified Document (`page`, `planche` or `grille`). Any
 * document (old Markdown `lire` as well as `trancher` deck) can switch between Page mode and
 * Board mode! Without an explicit override (`forcedMode`), `lire` opens as `page`, and
 * `trancher` follows `vue` (`grille` or `planche`).
 */
export function documentDisplayMode(reading, view, forcedMode = null) {
  if (forcedMode === 'page' || forcedMode === 'planche') return forcedMode;
  if (forcedMode === 'grille' && !reading) return 'grille';
  if (reading) return 'page';
  return view === 'grille' ? 'grille' : 'planche';
}

export const BOARD_COLUMNS_KEY = 'odea.trv.cols';

export function keptBoardColumns(storage, blocks = null) {
  try {
    const v = storage && Number(storage.getItem(BOARD_COLUMNS_KEY));
    if (v === 1 || v === 2 || v === 3) return v;
  } catch (e) { /* storage refused */ }
  const nImages = (blocks || []).filter((b) => b && !b.archived && b.type === 'attachment').length;
  return nImages >= 3 ? 3 : nImages === 2 ? 2 : 1;
}

export function keepBoardColumns(storage, cols) {
  try {
    if (storage && (cols === 1 || cols === 2 || cols === 3)) storage.setItem(BOARD_COLUMNS_KEY, String(cols));
  } catch (e) { /* storage refused */ }
}

/** unified exit path (`send` to the thread / `validate` & file). */
export function documentFeedbackPath(tid, docId) {
  return `/api/v3/ui/threads/${tid}/decks/${docId}/feedback`;
}

/** short summary of the silent pass in progress ("My pass: 2 choices · 1 note"). */
export function pastLabel(choiceCount, noteCount) {
  const shares = [];
  if (choiceCount > 0) shares.push(tn('trv.pass_choices', choiceCount));
  if (noteCount > 0) shares.push(tn('trv.pass_notes', noteCount));
  return shares.length ? tp('trv.pass_prefix', { parts: shares.join(' · ') }) : '';
}

/**
 * The status to send when a button is touched: its own; the already set button puts the
 * block back to "to see"; null if there is nothing to change.
 */
export function clickStatus(current, clicked) {
  if (clicked === current) return clicked === 'to_review' ? null : 'to_review';
  return clicked;
}

/**
 * Desktop shortcuts: R keep, F redo, E discard, space later, J / K next / previous, C
 * remark. 1 to 6, the document choices in order; R, F, E only for those among these choices
 * that are the default ones.
 */
export function keyStroke(key, choice = DEFAULT_CHOICE) {
  const k = key && key.length === 1 ? key.toLowerCase() : key;
  const a = (key) => (choice.some((c) => c.cle === key) ? { statut: key } : null);
  if (/^[1-6]$/.test(k || '')) {
    const c = choice[Number(k) - 1];
    return c ? { statut: c.cle } : null;
  }
  switch (k) {
    case 'r': return a('kept');
    case 'f': return a('to_redo');
    case 'e': return a('discarded');
    case ' ': return { plusTard: true };
    case 'j': case 'ArrowDown': return { aller: 1 };
    case 'k': case 'ArrowUp': return { aller: -1 };
    case 'c': return { remarque: true };
    case 'g': return { vue: true };
    default: return null;
  }
}

/**
 * The finger gesture on the card (phones): to the left the next card (1), to the right the
 * previous one (-1); null if too short or slanted. It never decides: the buttons do.
 */
export function swiped(dx, dy, threshold = 80) {
  const ax = Math.abs(dx);
  if (ax < threshold || ax < 1.5 * Math.abs(dy)) return null;
  return dx < 0 ? 1 : -1;
}

/**
 * The neighboring id in order (sens +1 / -1), without looping; a missing id leads to the
 * first.
 */
export function neighbor(ids, id, direction) {
  if (!ids.length) return null;
  const i = ids.indexOf(id);
  if (i < 0) return ids[0];
  const j = i + direction;
  return j >= 0 && j < ids.length ? ids[j] : null;
}

/**
 * The card to show after an action that may have changed the list (a decided block leaves
 * the "to see" filter): the first that followed and remains, else the last before that
 * remains.
 */
export function nextAfter(before, id, after) {
  const remainder = new Set(after);
  const i = before.indexOf(id);
  for (let j = i + 1; j < before.length; j++) if (remainder.has(before[j])) return before[j];
  if (i >= 0 && remainder.has(id) && i === before.length - 1) return id;
  for (let j = i - 1; j >= 0; j--) if (remainder.has(before[j])) return before[j];
  return after.length ? after[0] : null;
}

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

/**
 * The end of the pile (phones, same grammar as "For You as cards"): the title, the summary
 * in one sentence, and the blocks put "later" that are still to see, in document order.
 */
export function stackBottom(blocks, later, choice = DEFAULT_CHOICE) {
  const b = summary(blocks, choice);
  const remainder = b.par.to_review;
  if (!b.total) return { titre: tp('trv.deck_end'), sousTitre: '', plusTard: [] };
  const slice = tn('trv.blocks_decided_of', b.tranches, { total: b.total });
  return {
    titre: remainder ? tp('trv.deck_end') : tp('trv.all_decided'),
    sousTitre: remainder ? tp('trv.deck_end_sub_rest', { tranche: slice, reste: remainder }) : `${slice}.`,
    plusTard: (blocks || []).filter((x) => isToReview(x) && later.has(x.id)),
  };
}

/*
 * -- Remark drafts and filters: a remark typed and not yet sent is never lost, neither by a
 * status, a block change, a filter leaving no block, the 8 s reread, a send refusal, nor a
 * browser refusing storage.
 */

/**
 * The key of a block draft in storage (the former one: a draft typed before this version is
 * read back).
 */
export const blockDraftKey = (id) => `odea.remb.${id}`;

/**
 * The key of the draft of the document's global remark: one draft per target, the document
 * apart from blocks.
 */
export const documentDraftKey = (id) => `odea.remd.${id}`;

/**
 * Remark drafts, one per block: in memory first, copied into `stockage` (localStorage) to
 * survive reload. A missing or raising storage (private browsing, blocked data) leaves
 * memory alone, without error. An empty draft erases it (after sending).
 */
export function drafts(storage) {
  const memory = new Map();
  const docMemory = new Map();
  let persisted = null;
  const attempt = (f, fallback) => {
    if (!storage) return fallback;
    try { return f(storage); } catch (e) { return fallback; }
  };
  const read = (id) => {
    if (!memory.has(id)) memory.set(id, attempt((s) => s.getItem(blockDraftKey(id)), null) || '');
    return memory.get(id);
  };
  const readDocument = (id) => {
    if (!docMemory.has(id)) docMemory.set(id, attempt((s) => s.getItem(documentDraftKey(id)), null) || '');
    return docMemory.get(id);
  };
  return {
    lire: read,
    garder(id, v) {
      const t = v === null || v === undefined ? '' : String(v);
      memory.set(id, t);
      attempt((s) => (t ? s.setItem(blockDraftKey(id), t) : s.removeItem(blockDraftKey(id))));
    },
    /** True if the block carries a draft that says something (the indicator). */
    a: (id) => read(id).trim() !== '',
    /** The draft of the document's global remark, same rules. */
    lireDocument: readDocument,
    garderDocument(id, v) {
      const t = v === null || v === undefined ? '' : String(v);
      docMemory.set(id, t);
      attempt((s) => (t ? s.setItem(documentDraftKey(id), t) : s.removeItem(documentDraftKey(id))));
    },
    aDocument: (id) => readDocument(id).trim() !== '',
    /** The blocks with a draft known by this page. */
    blocs: () => [...memory].filter(([, t]) => t.trim()).map(([id]) => id),
    /**
     * True if storage really keeps the drafts (writing then erasing a test key passes);
     * false if it is missing or refuses: the draft then only lives for the life of the page.
     */
    persistant() {
      if (persisted === null) {
        persisted = attempt((s) => { s.setItem(blockDraftKey('essai'), '1'); s.removeItem(blockDraftKey('essai')); return true; },
          false);
      }
      return persisted;
    },
  };
}

/**
 * The block to find again when the filter changes: the one the person chose (`garde`) wins
 * over the one the screen took by default; failing that, the current one. A filter leaving
 * no block (null current) does not forget it.
 */
export function keptBeforeFilter(current, guard) {
  return guard ?? current ?? null;
}

/**
 * The current block in the shown list: the current one if still there, else the kept block
 * if there, else the first; null if the list is empty.
 */
export function currentBlock(list, current, guard) {
  if (current !== null && current !== undefined && list.includes(current)) return current;
  if (guard !== null && guard !== undefined && list.includes(guard)) return guard;
  return list.length ? list[0] : null;
}

const NONE = { to_review: 'trv.none_to_see', kept: 'trv.none_kept', to_redo: 'trv.none_redo',
  discarded: 'trv.none_discarded', captures: 'trv.none_files' };

/**
 * The banner of a set filter: what it shows, or, if it leaves no block, why the view is
 * empty; with what removes it. null for "All". `montres`: the shown blocks; `total`: the
 * live blocks; `filtres`: those of the screen (`filtersOf`).
 */
export function filterBanner(filter, shown, total, filters = filtersOf()) {
  const f = filters.find(([c]) => c === filter);
  if (!f || filter === 'tout') return null;
  const name = tp('trv.the_filter', { f: f[1] });
  if (!shown) {
    const hidden = total > 1 ? tp('trv.hides_many', { n: total }) : total === 1 ? tp('trv.hides_one')
      : tp('trv.finds_nothing');
    const noneOf = NONE[filter] ? tp(NONE[filter]) : tp('trv.none_custom', { f: f[1] });
    return { vide: true, texte: `${noneOf} : ${name} ${hidden}.`, action: tp('trv.show_all') };
  }
  return { vide: false, texte: tp('trv.filter_shown', { f: f[1], blocs: tn('docs.blocks', shown), total: Math.max(total, shown) }),
    action: tp('trv.show_all') };
}

/**
 * "3 kept", "1 discarded", "2 to redo": a counter of the summary, which reads as a number
 * and not as a button. A choice set by the agent keeps its label: "2 Yes".
 */
export function accountLabel(status, n, choice = DEFAULT_CHOICE) {
  const keys = { kept: 'trv.cnt_kept', discarded: 'trv.cnt_discarded', to_redo: 'trv.cnt_redo',
    to_review: 'trv.cnt_to_see', commente: 'trv.cnt_commented' };
  return keys[status] ? tn(keys[status], n) : `${n} ${statusLabel(status, choice)}`;
}

/**
 * After a successful send of `envoye`, does the draft get erased? Yes if it still says the
 * same thing; no if the person typed again during the send (the rest stays a draft).
 */
export function sendClears(sent, draft) {
  return String(draft || '').trim() === String(sent || '').trim();
}

/**
 * Keeps as a draft what is typed in `ta`: `keep(text)`, only when the text differs from the
 * last one kept. A rendering that removes the focused input makes the browser fire `change`
 * with a text already kept: keeping it again would bring back the draft of a remark just
 * sent.
 */
export function followDraft(ta, keep) {
  ta._lastVal = ta.value;
  const sync = () => {
    if (ta.value === ta._lastVal) return;
    ta._lastVal = ta.value;
    keep(ta.value);
  };
  ta.addEventListener('input', sync);
  ta.addEventListener('change', sync);
}


/* -- Continuation (defects found by the end-to-end test). */

/**
 * The question to ask before leaving the document, or null: only if storage refuses drafts
 * (`persistant` false) and a block of the document (`docIds`) carries a non-empty draft
 * (`hasDraft`). With storage, the draft comes back: nothing to ask.
 */
export function leaveQuestion(persistent, hasDraft, docIds, documentDraft) {
  if (persistent) return null;
  const doc = new Set(docIds || []);
  let n = (hasDraft || []).filter((id) => doc.has(id)).length;
  if (documentDraft) n += 1;
  if (!n) return null;
  return n > 1 ? tp('trv.leave_unsent_many', { n })
    : tp('trv.leave_unsent_one');
}

/**
 * The banner of a draft waiting on a block the filter hides: `montres` (shown ids), `docIds`
 * (document blocks, in order), `hasDraft` (ids with a non-empty draft). null if the filter
 * is "All" or no draft is hidden. "Go back to it" leads to the first, in document order.
 */
export function hiddenDrafts(filter, shown, docIds, hasDraft) {
  if (!filter || filter === 'tout') return null;
  const seenOnes = new Set(shown || []);
  const br = new Set(hasDraft || []);
  const ids = (docIds || []).filter((id) => br.has(id) && !seenOnes.has(id));
  if (!ids.length) return null;
  const text = ids.length === 1 ? tp('trv.draft_hidden_one', { id: ids[0] })
    : tp('trv.draft_hidden_many', { ids: ids.map((x) => `#${x}`).join(', ') });
  return { id: ids[0], ids, texte: text, action: tp('trv.go_back_to_it') };
}

/**
 * Where focus goes after a decision on `id` (button `clique`): `avant` and `apres`, the ids
 * shown before and after. The next card still shown; without a next, the button itself if
 * the card is still there; else the previous card; null if nothing is shown any more.
 */
export function focusAfterDecision(before, id, after, clicked) {
  const remainder = new Set(after || []);
  const i = (before || []).indexOf(id);
  if (i >= 0) for (let j = i + 1; j < before.length; j++) if (remainder.has(before[j])) return { bloc: before[j], quoi: 'carte' };
  if (remainder.has(id)) return { bloc: id, quoi: `st-${clicked}` };
  if (i >= 0) for (let j = i - 1; j >= 0; j--) if (remainder.has(before[j])) return { bloc: before[j], quoi: 'carte' };
  return null;
}

/**
 * A tap, not a swipe: the finger did not move beyond the threshold (in pixels). On the image
 * of a card, a tap opens the viewer; beyond, it is a gesture (and the following click is
 * swallowed).
 */
export function isTouch(dx, dy, threshold = 10) {
  return Math.hypot(dx || 0, dy || 0) < threshold;
}

/** Display duration of the send acknowledgement (remark or deposit). */
export const ACK_MS = 4000;

// -- the viewer opened from a document ----------------------------

/**
 * The file of a block as the shared renderers (frames, cards, viewer) read it.
 */
export function fileOf(a) {
  return { id: a.id, name: a.name, type: a.type, size: a.size };
}

/**
 * Classifies a review-deck attachment block into its inline renderer kind:
 * 'deleted' | 'image' | 'video' | 'audio' | 'html' | 'markdown' | 'text' | 'file'.
 */
export function classifyDeckAttachment(a) {
  if (!a || a.deleted) return 'deleted';
  const type = String(a.type || '').toLowerCase().split(';')[0].trim();
  const name = String(a.name || '').toLowerCase().trim();
  if (type.startsWith('image/')) return 'image';
  if (type.startsWith('video/')) return 'video';
  if (type.startsWith('audio/')) return 'audio';
  if (type === 'text/html' || /\.(?:html|htm)$/.test(name)) return 'html';
  if (type === 'text/markdown' || /\.(?:md|markdown)$/.test(name)) return 'markdown';
  if (type.startsWith('text/') || type === 'application/json'
    || /\.(?:txt|json|ya?ml|csv|toml|xml|log|ini|conf|sh|py|js|ts|go|css)$/.test(name)) return 'text';
  return 'file';
}

/**
 * The images of a document, in the order of the given blocks, the deck order (passed whole,
 * the document blocks, not those of the active filter): one per live image block whose file
 * is not deleted (the same image filed in two blocks is there twice), and one per live
 * section carrying an image, at its place. Each carries its caption (`titre`, the viewer
 * title) and its block.
 */
export function documentImages(blocks) {
  const out = [];
  for (const b of blocks || []) {
    const p = b && (b.type === 'attachment' || isSection(b)) && !b.archived ? b.attachment : null;
    if (!p || p.deleted || !/^image\//.test(p.type || '')) continue;
    // the title shown is the caption, else the heading of a section, never the file name
    out.push({ ...fileOf(p), titre: b.caption || (isSection(b) ? headerTitle(b) || null : null),
      auteur: b.author, created_at: b.modified_at || b.created_at, bloc: b.id });
  }
  return out;
}

/**
 * The preview kind of a live attachment block: 'image', 'fichier' (PDF, archive, generic
 * file), null otherwise (text, section, archived, deleted).
 */
export function attachmentKind(b) {
  const p = b && b.type === 'attachment' && !b.archived ? b.attachment : null;
  if (!p || p.deleted) return null;
  if (/^image\//.test(p.type || '')) return 'image';
  return p.type === 'application/pdf' || p.type === 'application/zip' || p.type === GENERIC
    ? 'fichier' : null;
}

/** The largest mosaic: one large image and two small ones. */
export const MOSAIC_MAX = 3;

/**
 * The page of a document to read as groups: neighboring images as a mosaic (3 at most),
 * neighboring PDFs or archives in pairs; `{ genre, blocs }`, null genre for a lone block.
 */
export function readingGroups(blocks) {
  const out = [];
  for (const b of blocks || []) {
    const g = attachmentKind(b);
    const der = out[out.length - 1];
    if (g && der && der.genre === g && der.blocs.length < (g === 'image' ? MOSAIC_MAX : 2)) der.blocs.push(b);
    else out.push({ genre: g, blocs: [b] });
  }
  return out.map((x) => (x.blocs.length > 1 ? x : { genre: null, blocs: x.blocs }));
}

/** The rank of the image of block `blockId` in `documentImages`; 0 if not there. */
export function imageRank(images, blockId) {
  const i = (images || []).findIndex((x) => x.bloc === blockId);
  return i < 0 ? 0 : i;
}

// -- a file deposited in the document ------------------------------------

/** The caption of a block, at most (domain/decks, after folding spaces). */
export const CAPTION_MAX = 500;

/**
 * The interface route that deposits a file in document `docId`: the file as a raw body, its
 * name and caption (optional; empty, it is not sent: the file name stands in). The block is
 * filed at the end of the document.
 */
export function fileDepositPath(tid, docId, name, caption) {
  const leg = String(caption || '').replace(/\s+/g, ' ').trim();
  return `/api/v3/ui/threads/${tid}/decks/${docId}/files?name=${encodeURIComponent(name || '')}`
    + (leg ? `&caption=${encodeURIComponent(leg)}` : '');
}

/**
 * The text of a deposit refusal, by code (the server's, or the one the interface sees before
 * sending); `taille`: that of the file, when known.
 */
function refusalText(code, name, size) {
  switch (code) {
    case 'type_refuse':
      // A server that admitted only a list of types.
      return tp('trv.ref_type', { nom: name });
    case 'attachment_too_large':
      return size
        ? tp('trv.ref_too_big_sz', { nom: name, taille: readableSize(size), max: readableSize(SIZE_MAX) })
        : tp('trv.ref_too_big', { nom: name, max: readableSize(SIZE_MAX) });
    case 'empty_attachment':
      return tp('trv.ref_empty', { nom: name });
    default:
      return null;
  }
}

/**
 * null if the file can leave, else the refusal in plain words (same rules as an attachment:
 * empty, size; any type leaves; the server remains the judge).
 */
export function refusalBeforeDeposit(f) {
  const r = refusalBeforeSend(f);
  if (!r) return null;
  const name = (f && f.name) || tp('trv.this_file');
  if (!f || !f.size) return refusalText('empty_attachment', name);
  if (f.size > SIZE_MAX) return refusalText('attachment_too_large', name, f.size);
  return r;
}

/**
 * The server refusal for file `nom`, in plain words (`e`: the API error, `{status, body:
 * {error, why, fields}}`). `taille` is only said if it exceeds the known cap (otherwise "194
 * Ko: limited to 100 Mo" would contradict itself).
 */
export function depositRefusal(e, name, size) {
  const b = (e && e.body) || {};
  const code = b.error;
  const known = refusalText(code, name, size > SIZE_MAX ? size : null);
  if (known) return known;
  const fields = JSON.stringify(b.fields || '');
  if (code === 'invalid_field') {
    return /caption/.test(fields)
      ? tp('trv.ref_caption_long', { nom: name, max: CAPTION_MAX })
      : tp('trv.ref_bad_name', { nom: name });
  }
  if (code === 'secret_refuse') {
    return tp('trv.ref_secret', { nom: name });
  }
  if (code === 'thread_closed') return tp('trv.ref_thread_closed', { nom: name });
  if (code === 'document_archived') {
    return tp('trv.ref_archived', { nom: name });
  }
  if (e && e.status === 404) return tp('trv.ref_not_found', { nom: name });
  if (e && e.status === 0) return tp('trv.ref_offline', { nom: name });
  return tp('trv.ref_other', { nom: name, why: b.why || (e && e.message) || tp('trv.unexpected_err') });
}

function files(n) { return tn('trv.files_n', n); }

/**
 * Where the send stands: `liste`, the deposited files, each in a state ('attente', 'envoi',
 * 'ok', 'refus'; `nom`; `avant`: refused by the interface before sending, outside the "n / N
 * sent" count). Returns the text of the state line ("2 / 3 sent — sending c.png…", "3 files
 * added to the document", "2 files added to the document, 1 refused") and the counts;
 * `fini`: a send took place and nothing is waiting.
 */
export function progression(list) {
  const n = { attente: 0, envoi: 0, ok: 0, refus: 0 };
  let before = 0;
  for (const x of list || []) {
    if (x.avant) before++;
    else n[x.etat] = (n[x.etat] || 0) + 1;
  }
  const total = n.attente + n.envoi + n.ok + n.refus;
  const refusal = n.refus + before;
  const sentOnes = tn('trv.sent_of', n.ok, { total });
  const refused = (k) => tn('trv.refused_n', k);
  const inProgress = (list || []).find((x) => x.etat === 'envoi');
  const done = n.ok + n.refus;
  let text;
  if (inProgress) text = tp('trv.sending_file', { envoyes: sentOnes, nom: inProgress.nom });
  else if (!done) {
    text = [n.attente ? tp('trv.files_to_add', { f: files(n.attente) }) : null, before ? (n.attente ? refused(before)
      : tn('trv.files_refused', before)) : null].filter(Boolean).join(' · ') || tp('trv.no_file_dot');
  } else if (n.attente) text = `${sentOnes} · ${tp('trv.files_to_add', { f: files(n.attente) })}`;
  else {
    // the summary: what is in the document, then what is not
    const added = n.ok ? tn('trv.files_added', n.ok) : tp('trv.no_file_added');
    text = refusal ? `${added}, ${refused(refusal)}` : added;
  }
  return { texte: text, ...n, refus: refusal, total, fini: !n.attente && !n.envoi && done > 0 };
}

/** The label of the send button: "Add 3 files to the document". */
export function addLabel(n) { return tn('trv.add_to_deck', n); }

/** The grouped thread line ("X added N files to « T »"). */
export function isFilesLine(m) {
  return isDeckLine(m) && !!m.event_data.fichiers;
}

/**
 * The grouped lines an addition can still rewrite in place (the server extends them for
 * `windowSeconds` seconds after their last addition, `pieces.regroupement_s`): the open thread
 * rereads them. A one-minute margin covers clock drift. Returns their ids.
 */
export function linesToReread(messageList, now, windowSeconds = 300) {
  const out = [];
  for (const m of messageList || []) {
    if (!isFilesLine(m)) continue;
    const t = Date.parse(m.event_data.dernier || m.created_at || '');
    if (Number.isFinite(t) && now - t <= (windowSeconds + 60) * 1000) out.push(m.id);
  }
  return out;
}

/**
 * The rendered bodies of a document, kept from one rendering to the next: a recreated image
 * or diagram starts again at zero height while loading, and the scroll put back on the
 * shortened column jumps. `prendre(cle, faire)` returns the element kept under `cle`, else
 * makes it; `rendre(dessin)`: a full rendering, which forgets what it did not show.
 */
export function keptRenders() {
  const m = new Map();
  let seenOnes = null;
  return {
    prendre(key, run) {
      let x = m.get(key);
      if (x === undefined) { x = run(); m.set(key, x); }
      if (seenOnes) seenOnes.add(key);
      return x;
    },
    rendre(drawing) {
      seenOnes = new Set();
      try { drawing(); } finally {
        for (const c of [...m.keys()]) if (!seenOnes.has(c)) m.delete(c);
        seenOnes = null;
      }
    },
    get taille() { return m.size; },
  };
}

/**
 * The key of a rendered text: the block, how it is rendered and the text itself (a changed
 * text renders anew).
 */
export const textKey = (id, cssClass, text) => `t${id}|${cssClass}|${text == null ? '' : text}`;

/**
 * The key of an attachment frame: the block, the attachment, whether it shows as an image,
 * whether it is deleted.
 */
export function attachmentKey(b) {
  const p = (b && b.attachment) || {};
  const image = !!(p.type && String(p.type).startsWith('image/') && !p.deleted);
  // the card of a PDF or archive carries the caption
  const leg = attachmentKind(b) === 'fichier' ? `|${b.caption || ''}` : '';
  return `p${b && b.id}|${p.id}|${image ? 1 : 0}|${p.deleted ? 1 : 0}${leg}`;
}

/**
 * The block being read: the last whose top passed the reading line; before the first, the
 * first; at the end of scrolling, the last (a short block at the end of the page never
 * reaches the line). `boites`: [{ id, haut }] in page order, `haut` measured from the top of
 * the visible zone.
 */
export function readBlock(boxes, line, atEnd) {
  if (!boxes || !boxes.length) return null;
  if (atEnd) return boxes[boxes.length - 1].id;
  let wasRead = boxes[0].id;
  for (const b of boxes) {
    if (b.haut > line) break;
    wasRead = b.id;
  }
  return wasRead;
}

/**
 * The markers of what is being read before a rendering. `items`: [{ cle, haut }] in page
 * order, `haut` measured from the top of the visible zone of `hauteur` px; `prefere`: the
 * key of the passage being commented. Returns, in the order to try them: the commented
 * passage if on screen, then the elements starting on screen, from top to bottom (12 at
 * most); none starts on screen (a long paragraph): the last started above, the innermost.
 * Each keeps its rank.
 */
export function readingMarkers(items, height, preferred = null) {
  const all = (items || []).map((x, rank) => ({ cle: x.cle, haut: x.haut, rang: rank }));
  const seenOnes = all.filter((x) => x.haut >= 0 && x.haut < height);
  const p = preferred ? seenOnes.find((x) => x.cle === preferred) : null;
  const out = [...(p ? [p] : []), ...seenOnes.filter((x) => x !== p).slice(0, 12)];
  if (out.length) return out;
  const above = all.filter((x) => x.haut < 0);
  return above.length ? [above[above.length - 1]] : [];
}

/**
 * How much what was being read moved on screen after the rendering: the first marker found
 * again (same key, nearest rank) tells the gap; none found again (the read text changed):
 * null, the scroll stays.
 */
export function readOffset(markers, items) {
  const after = (items || []).map((x, rank) => ({ ...x, rang: rank }));
  for (const r of markers || []) {
    let better = null;
    for (const x of after) {
      if (x.cle !== r.cle) continue;
      if (!better || Math.abs(x.rang - r.rang) < Math.abs(better.rang - r.rang)) better = x;
    }
    if (better) return better.haut - r.haut;
  }
  return null;
}

/**
 * The name of a block to read in the summary: its Markdown title if it starts with one,
 * short or long; null otherwise.
 */
export function readingTitle(b) {
  if (isSection(b)) return headerTitle(b) || null;
  if (!b || b.type !== 'text' || !HEADING.test(lines(b)[0] || '')) return null;
  return headerTitle(b) || null;
}

/**
 * The reading line of a zone of `hauteur` px: a third, 160 px at most. On the last screen of
 * scrolling (`defil` over `max`), it moves down to the bottom of the zone: the blocks at the
 * end of the page, which never go up to it, each light in turn.
 */
export function readingLine(height, scroll = 0, max = 0) {
  const h = Math.max(0, height);
  const base = Math.min(160, Math.round(h * 0.3));
  if (!(max > 0) || !(h > 0)) return base;
  const end = Math.min(h, max);
  const p = Math.min(1, Math.max(0, (scroll - (max - end)) / end));
  return Math.round(base + (h - base) * p * p);
}

/** The header of a document to read, said once: "author · date · N blocks". */
export function readingMeta(name, whenAt, n) {
  return [name, whenAt, n > 0 ? tn('docs.blocks', n) : null].filter(Boolean).join(' · ');
}

// -- add a section, move (the human's actions) ----------------

/** The bounds of a section (domain/decks: TITLE_MAX, HEADER_MAX). */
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
 * A version of a block's history: `quoi` ("Changed by Clara", "Kept by Clara") and, from a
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

// -- the grid of a document to decide -------------

export const VIEW_KEY = 'odea.trv.vue';

/** The view chosen last time (List or Grid); list by default. */
export function keptView(storage) {
  try { return storage && storage.getItem(VIEW_KEY) === 'grille' ? 'grille' : 'liste'; } catch (e) { return 'liste'; }
}

export function keepView(storage, view) {
  try { if (storage) storage.setItem(VIEW_KEY, view === 'grille' ? 'grille' : 'liste'); } catch (e) { /* storage refused: the view lives for the life of the page */ }
}

export function gridColumns(mode) { return mode === 'mobile' ? 2 : 3; }

/**
 * The neighboring thumbnail of `id` by an arrow: left and right in order, up and down from
 * one row to another, same column (the last of a shorter row). `groupes`: the thumbnail ids
 * of each section, which starts a row. null at the edge.
 */
export function gridNeighbor(groups, id, keyStroke, columns) {
  const ranks = [];
  for (const g of groups || []) for (let i = 0; i < g.length; i += columns) ranks.push(g.slice(i, i + columns));
  const flat = ranks.flat();
  if (!flat.length || !['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown'].includes(keyStroke)) return null;
  const r = ranks.findIndex((x) => x.includes(id));
  if (r < 0) return flat[0];
  if (keyStroke === 'ArrowLeft' || keyStroke === 'ArrowRight') {
    const j = flat.indexOf(id) + (keyStroke === 'ArrowRight' ? 1 : -1);
    return j >= 0 && j < flat.length ? flat[j] : null;
  }
  const target = ranks[r + (keyStroke === 'ArrowDown' ? 1 : -1)];
  if (!target) return null;
  return target[Math.min(ranks[r].indexOf(id), target.length - 1)];
}

export const PREVIEW_MAX = 220;
const CODE = /^\s{0,3}(```|~~~)/;

/**
 * The preview of a text block on its thumbnail: its Markdown title (null without) and the
 * start of its text, without markup.
 */
export function textPreview(b) {
  const l = lines(b || {});
  const title = HEADING.test(l[0] || '') ? headerTitle(b) || null : null;
  const body = (title ? l.slice(1) : l).filter((x) => !CODE.test(x) && !/^\s*\|?\s*:?-{2,}/.test(x));
  let t = body.join(' ')
    .replace(/!?\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/[*`]/g, '')
    .replace(/\|/g, ' ')
    .replace(/(^|\s)(#{1,6}|>|[-+]|\d+\.)\s/g, '$1')
    .replace(/\s+/g, ' ')
    .trim();
  if (t.length > PREVIEW_MAX) t = `${t.slice(0, PREVIEW_MAX).trimEnd()}…`;
  return { titre: title, extrait: t };
}

/** The action of the grid footer on phones: switch to cards, on what remains to see. */
export function decideRestLabel(n) {
  if (!n) return tp('trv.grid_review_cards');
  return n === 1 ? tp('trv.grid_decide_one') : tp('trv.grid_decide_many', { n });
}

// -- commenting a document along the text. The anchor of a remark is the passage as
// displayed (rendered text, not Markdown): {citation 1 to 1,000, avant and apres 0 to 120}
// (contract v66).

export const CITATION_MAX = 1000;
/** The context characters kept on each side (120 at most). */
export const CONTEXT = 60;
/** The context of a modified passage is only searched from this length (without spaces). */
const MARKER_MIN = 6;

/**
 * The rendered text of a block: its text nodes end to end (`t`), a space where two block
 * elements touch (`saut`). `debuts[i]`: where segment i starts in `texte`.
 */
export function segmentsText(segmentList) {
  let text = '';
  const starts = [];
  // where each block element starts (a sentence stops there)
  const jumps = [];
  for (const s of segmentList || []) {
    const t = s.t || '';
    if (s.saut && text && !/\s$/.test(text) && t && !/^\s/.test(t)) text += ' ';
    if (s.saut && jumps[jumps.length - 1] !== text.length) jumps.push(text.length);
    starts.push(text.length);
    text += t;
  }
  return { texte: text, debuts: starts, sauts: jumps };
}

/**
 * The text without any space (`t`) and, for each of its characters, its place in the
 * original text (`carte`): compared like the server, spaces ignored.
 */
export function squeeze(text) {
  const s = String(text || '');
  const t = [];
  const card = [];
  for (let i = 0; i < s.length; i++) {
    if (/\s/.test(s[i])) continue;
    t.push(s[i]);
    card.push(i);
  }
  return { t: t.join(''), carte: card };
}

const tighten = (s) => s.replace(/\s+/g, ' ');

// A selection longer than CITATION_MAX (a whole section) is no longer refused afterwards:
// the quote keeps its beginning and end, joined by COUPE; `situer` and the server
// (`domain/anchors.etat`) find the passage again by its two ends.
export const CUT = ' […] ';
const BOUT = 450;
export function shorten(c) {
  if (c.length <= CITATION_MAX) return c;
  return c.slice(0, BOUT).trimEnd() + CUT + c.slice(-BOUT).trimStart();
}

/**
 * The anchor of passage [debut, fin) of the rendered text: the quote with spaces tightened,
 * and `n` characters on each side. null if the selection has only spaces.
 */
export function anchorOf(text, start, end, n = CONTEXT) {
  const quote = shorten(tighten(text.slice(start, end)).trim());
  if (!quote) return null;
  const k = Math.min(n, 120);
  const before = tighten(text.slice(Math.max(0, start - k * 4), start)).slice(-k);
  const after = tighten(text.slice(end, end + k * 4)).slice(0, k);
  return { quote, before, after };
}

function commonSuffix(t, end, s) {
  let n = 0;
  while (n < s.length && end - n - 1 >= 0 && t[end - n - 1] === s[s.length - n - 1]) n++;
  return n;
}
function commonPrefix(t, start, s) {
  let n = 0;
  while (n < s.length && start + n < t.length && t[start + n] === s[n]) n++;
  return n;
}

/**
 * The passage of the anchor in the rendered text, {debut, fin}; null if not there. Several
 * times the same quote: the one whose before and after context fits best, the first on a
 * tie. `serre`: serrer(texte), already computed.
 */
export function situate(text, anchor, tight = null) {
  if (!anchor || !anchor.quote) return null;
  if (anchor.quote.includes(CUT)) {
    // A shortened quote: its beginning (context `before`), then its end (context `after`)
    // further on; the passage goes from one to the other.
    const [a, b] = anchor.quote.split(CUT);
    const s = tight || squeeze(text);
    const p = situate(text, { quote: a, before: anchor.before, after: '' }, s);
    if (!p) return null;
    const cb = squeeze(b).t;
    const since = s.carte.findIndex((x) => x >= p.fin);
    const j = since < 0 ? -1 : s.t.indexOf(cb, since);
    if (!cb || j < 0) return null;
    return { debut: p.debut, fin: s.carte[j + cb.length - 1] + 1 };
  }
  const c = squeeze(anchor.quote).t;
  if (!c) return null;
  const s = tight || squeeze(text);
  const av = squeeze(anchor.before).t;
  const ap = squeeze(anchor.after).t;
  let best = -1;
  let score = -1;
  for (let i = s.t.indexOf(c); i >= 0; i = s.t.indexOf(c, i + 1)) {
    const x = commonSuffix(s.t, i, av) + commonPrefix(s.t, i + c.length, ap);
    if (x > score) { score = x; best = i; }
    if (x === av.length + ap.length) break;
  }
  if (best < 0) return null;
  return { debut: s.carte[best], fin: s.carte[best + c.length - 1] + 1 };
}

/**
 * The passages to highlight in a block card of the single view (#127): the open remarks
 * anchored on a passage still found in the rendered `text`, `[{debut, fin, ids}]` sorted and
 * without overlap (overlapping passages merge, their remarks together). Resolved remarks and
 * passages no longer found are left out.
 */
export function passageMarks(text, remarks) {
  const t = String(text || '');
  const tight = squeeze(t);
  const found = [];
  for (const r of remarks || []) {
    if (!r || r.resolved_at || !r.anchor || !r.anchor.quote) continue;
    const p = situate(t, r.anchor, tight);
    if (p && p.fin > p.debut) found.push({ debut: p.debut, fin: p.fin, ids: [r.id] });
  }
  found.sort((a, b) => (a.debut - b.debut) || (a.fin - b.fin));
  const out = [];
  for (const p of found) {
    const last = out[out.length - 1];
    if (last && p.debut < last.fin) {
      last.fin = Math.max(last.fin, p.fin);
      last.ids.push(...p.ids);
    } else out.push({ debut: p.debut, fin: p.fin, ids: [...p.ids] });
  }
  return out;
}

/**
 * The part of the node `[start, start + length)` of the rendered text a passage
 * `[debut, fin)` covers, in the node's own offsets; null when it does not touch it.
 */
export function nodeSlice(start, length, debut, fin) {
  const a = Math.max(debut, start);
  const b = Math.min(fin, start + length);
  return b > a ? { de: a - start, a: b - start } : null;
}

/**
 * The offsets in the rendered text of a selection, from the text nodes it crosses:
 * `nodes` lists, in order, `{debut, longueur, touche, depart, fin}` (`depart`/`fin`: the
 * selection's offset in that node when it starts or ends there, else null). `{debut, fin}`, or
 * null when the selection holds no text.
 */
export function selectionOffsets(nodes) {
  let start = null;
  let end = null;
  for (const n of nodes || []) {
    if (!n || !n.touche) continue;
    if (start === null) start = n.debut + (n.depart != null ? n.depart : 0);
    end = n.debut + (n.fin != null ? n.fin : n.longueur);
  }
  return start === null || !(end > start) ? null : { debut: start, fin: end };
}

/**
 * Where a modified passage stood: just after its `before` context if still readable, else at
 * the start of its `after` context; null otherwise (the card goes to the top of the block).
 */
export function locate(text, anchor, tight = null) {
  if (!anchor) return null;
  const s = tight || squeeze(text);
  const av = squeeze(anchor.before).t;
  if (av.length >= MARKER_MIN) {
    const i = s.t.indexOf(av);
    if (i >= 0) return i + av.length < s.carte.length ? s.carte[i + av.length] : text.length;
  }
  const ap = squeeze(anchor.after).t;
  if (ap.length >= MARKER_MIN) {
    const i = s.t.indexOf(ap);
    if (i >= 0) return s.carte[i];
  }
  return null;
}

// -- what a new version changed, sentence by sentence. The rendered text of two versions of
// a block is compared (what the person reads, not the Markdown): added or changed sentences
// are highlighted yellow, removed sentences counted in a pill.

/**
 * The version of a block to compare the current one with, or null (nothing to show): the
 * oldest among the anchors of the block's unresolved remarks; without them, the last version
 * whose text differs from the current (`versions`: the block history; null if not read yet,
 * and the answer is then 'precedente': it must be read to find it).
 */
export function referenceVersion(b, remarks, versions = null) {
  if (!b || b.type === 'attachment' || !(b.version > 1)) return null;
  const versus = (remarks || []).filter((r) => r && r.block === b.id && r.anchor && !r.resolved_at && Number.isInteger(r.anchor_version))
    .map((r) => r.anchor_version);
  if (versus.length) {
    const v = Math.min(...versus);
    return v < b.version ? v : null;
  }
  if (!versions) return 'precedente';
  const before = (versions || []).filter((v) => v.version < b.version && typeof v.content === 'string' && v.content !== b.content)
    .sort((x, y) => y.version - x.version)[0];
  return before ? before.version : null;
}

// the punctuation, closing quotation mark (« … ! ») and parenthesis that follow it
const SENTENCE_END = /[.!?…]+(?:[ \u00a0\u202f]?[»”])?[)"'’\]]*(?=\s)/g;

/**
 * The sentences of a rendered text, [{debut, fin, t}]: cut after final punctuation followed
 * by a space, and at the start of each block element (`sauts`: segmentsText); `t`, the
 * sentence without spaces (compared like `situer`). Bits without a letter or digit do not
 * count.
 */
export function sentences(text, jumps = []) {
  const s = String(text || '');
  const cuts = new Set([0, s.length, ...(jumps || []).filter((x) => x > 0 && x < s.length)]);
  for (const m of s.matchAll(SENTENCE_END)) cuts.add(m.index + m[0].length);
  const bounds = [...cuts].sort((a, b) => a - b);
  const out = [];
  for (let k = 0; k + 1 < bounds.length; k++) {
    let d = bounds[k];
    let f = bounds[k + 1];
    while (d < f && /\s/.test(s[d])) d++;
    while (f > d && /\s/.test(s[f - 1])) f--;
    if (f > d && /[\p{L}\p{N}]/u.test(s.slice(d, f))) out.push({ debut: d, fin: f, t: s.slice(d, f).replace(/\s+/g, '') });
  }
  return out;
}

/**
 * The gaps between two sentence lists (longest common subsequence): [{a0, a1, b0, b1}],
 * sentences a0..a1 of the old replaced by b0..b1 of the new (one of the two may be empty).
 */
function gaps(A, B) {
  const n = A.length;
  const m = B.length;
  const L = Array.from({ length: n + 1 }, () => new Uint32Array(m + 1));
  for (let i = n - 1; i >= 0; i--) for (let j = m - 1; j >= 0; j--) L[i][j] = A[i].t === B[j].t ? L[i + 1][j + 1] + 1 : Math.max(L[i + 1][j], L[i][j + 1]);
  const out = [];
  let i = 0;
  let j = 0;
  let cur = null;
  const close = () => { if (cur) { cur.a1 = i; cur.b1 = j; out.push(cur); cur = null; } };
  while (i < n || j < m) {
    if (i < n && j < m && A[i].t === B[j].t) { close(); i++; j++; continue; }
    if (!cur) cur = { a0: i, b0: j };
    if (j < m && (i >= n || L[i][j + 1] >= L[i + 1][j])) j++; else i++;
  }
  close();
  return out;
}

/**
 * What changed from `ancien` to `nouveau` (two rendered texts, each with its `sauts`):
 * `marques`, the added or changed sentences of the new text [{debut, fin, genre: 'ajout' |
 * 'change'}]; `retraits`, sentences gone without replacement [{pos, n, textes}] (`pos`: in
 * the new text, where to place the pill); `ecarts`, each gap with its sentences on both
 * sides (for `porter` and "See before").
 */
export function compare(previousOne, newItem) {
  const A = sentences(previousOne.texte, previousOne.sauts);
  const B = sentences(newItem.texte, newItem.sauts);
  const marks = [];
  const withdrawals = [];
  const es = gaps(A, B);
  for (const e of es) {
    const d = e.a1 - e.a0;
    const n = e.b1 - e.b0;
    for (let j = e.b0; j < e.b1; j++) marks.push({ debut: B[j].debut, fin: B[j].fin, genre: d ? 'change' : 'ajout' });
    if (d > n) {
      const pos = n ? B[e.b1 - 1].fin : (e.b0 > 0 ? B[e.b0 - 1].fin : (B[0] ? B[0].debut : 0));
      withdrawals.push({ pos, n: d - n, textes: A.slice(e.a0 + n, e.a1).map((p) => previousOne.texte.slice(p.debut, p.fin)) });
    }
  }
  return { marques: marks, retraits: withdrawals, ecarts: es, A, B };
}

/**
 * Passage [debut, fin) of the old text, carried into the new one: from the first to the last
 * sentence matching it (the same, or those that replaced it); null if the whole passage
 * disappeared. `avant`: the sentences of the old text touched by a gap within the passage.
 */
export function carry(cmp, start, end) {
  const { A, B, ecarts: es } = cmp;
  const inside = [];
  for (let i = 0; i < A.length; i++) if (A[i].fin > start && A[i].debut < end) inside.push(i);
  if (!inside.length) return null;
  const first = inside[0];
  const latest = inside[inside.length - 1];
  // the index in B of each common sentence of A, following the gaps
  const versB = new Map();
  const keyStroke = new Set();
  let i = 0;
  let j = 0;
  for (const e of [...es, { a0: A.length, a1: A.length, b0: B.length, b1: B.length }]) {
    for (; i < e.a0; i++, j++) versB.set(i, [j, j]);
    for (let k = e.a0; k < e.a1; k++) { versB.set(k, e.b1 > e.b0 ? [e.b0, e.b1 - 1] : null); keyStroke.add(k); }
    i = e.a1;
    j = e.b1;
  }
  let d = null;
  let f = null;
  for (let k = first; k <= latest; k++) {
    const x = versB.get(k);
    if (!x) continue;
    if (d === null || x[0] < d) d = x[0];
    if (f === null || x[1] > f) f = x[1];
  }
  const before = inside.filter((k) => keyStroke.has(k));
  return { debut: d === null ? null : B[d].debut, fin: f === null ? null : B[f].fin, avant: before, phrases: inside };
}

/**
 * The yellow in the text and the passage highlights, without overlap. `passages`: [{debut,
 * fin, cle}], the new input among them (cle 'neuve'); `marques`: added or changed sentences.
 * A yellow sentence takes the key of the passage covering it; the new input wins and cuts
 * the yellow at its edges: the selection stays highlighted, and its card facing, even when
 * it starts with a yellow sentence. `morceaux[i]`: what the yellow leaves of `passages[i]`.
 */
export function splitYellow(passes, marks) {
  const freshOne = passes.find((o) => o.cle === 'neuve');
  const yellows = [];
  for (const x of marks) {
    const ends = freshOne && freshOne.debut < x.fin && freshOne.fin > x.debut
      ? [[x.debut, freshOne.debut], [Math.max(x.debut, freshOne.debut), Math.min(x.fin, freshOne.fin)], [freshOne.fin, x.fin]].filter(([a, z]) => z > a)
      : [[x.debut, x.fin]];
    for (const [d, f] of ends) {
      const above = freshOne && d >= freshOne.debut && f <= freshOne.fin ? freshOne
        : passes.find((o) => o !== freshOne && o.debut < f && o.fin > d);
      yellows.push({ debut: d, fin: f, cle: above ? above.cle : null });
    }
  }
  const chunkList = passes.map((o) => {
    let m = [[o.debut, o.fin]];
    for (const x of marks) m = m.flatMap(([d, f]) => (x.fin <= d || x.debut >= f ? [[d, f]] : [[d, x.debut], [x.fin, f]].filter(([a, z]) => z > a)));
    return m;
  });
  return { jaunes: yellows, morceaux: chunkList };
}

/** The band of a modified passage: "Passage changed in v3". */
export const modifiedInLabel = (v) => (Number.isInteger(v) ? tp('trv.passage_mod_v', { v }) : tp('trv.passage_mod'));
/** The pill of removed sentences: "− 1 sentence removed". */
export const withdrawalLabel = (n) => tn('trv.sentences_removed', n);

/**
 * The margin cards, in list order (chronological): one per global remark (`global`), one per
 * block remark without passage (`bloc`), one per passage (`passage`): remarks of one block
 * with the same quote (spaces ignored) follow one another, the first on top, the others as
 * replies. The passage takes the anchor and version of the first; it is only changed if all
 * say so.
 */
export function remarkThreads(remarks) {
  const threads = [];
  const byKey = new Map();
  for (const r of remarks || []) {
    if (!r) continue;
    if (r.block == null) { threads.push({ cle: `g${r.id}`, genre: 'global', bloc: null, ancre: null, etat: null, version: null, remarques: [r] }); continue; }
    const c = r.anchor ? squeeze(r.anchor.quote).t : '';
    if (!c) { threads.push({ cle: `b${r.id}`, genre: 'bloc', bloc: r.block, ancre: null, etat: null, version: null, remarques: [r] }); continue; }
    const key = `p${r.block}|${c}`;
    let f = byKey.get(key);
    if (!f) {
      f = { cle: key, genre: 'passage', bloc: r.block, ancre: r.anchor, etat: null, version: r.anchor_version ?? null, remarques: [] };
      byKey.set(key, f);
      threads.push(f);
    }
    f.remarques.push(r);
  }
  for (const f of byKey.values()) {
    // The thread card is local to the margin; the anchor state it shows comes from the API.
    const alive = f.remarques.find((r) => r.anchor_state !== 'modified');
    f.etat = alive ? (alive.anchor_state || 'intact') : 'modified';
  }
  for (const f of threads) Object.assign(f, resolutionResult(f.remarques));
  return threads;
}

/**
 * "Resolved": `resoluble`, the server says the state of each remark (v67); `resolue`, all
 * are, by whom and when, the most recent.
 */
export function resolutionResult(remarks) {
  const rs = remarks || [];
  const resolvable = rs.length > 0 && rs.every((r) => r && 'resolved_at' in r);
  const resolved = resolvable && rs.every((r) => !!r.resolved_at);
  let der = null;
  if (resolved) for (const r of rs) if (!der || String(r.resolved_at) > String(der.resolved_at)) der = r;
  return { resoluble: resolvable, resolue: resolved, resolue_par: der ? der.resolved_by : null, resolue_le: der ? der.resolved_at : null };
}

/** The action of a card, remark by remark: those not already in the targeted state. */
export function toResolve(remarks, action) {
  return (remarks || []).filter((r) => r && 'resolved_at' in r && (action === 'resolve' ? !r.resolved_at : !!r.resolved_at)).map((r) => r.id);
}

export const resolutionPath = (tid, rid, action) => `/api/v3/ui/threads/${tid}/remarks/${rid}/${action === 'reopen' ? 'reopen' : 'resolve'}`;

/** The folded line of a resolved card; `quand`: the date already put into words. */
export const resolvedLabel = (par, whenAt) => (par ? tp('trv.resolved_by', { par }) : tp('trv.resolved')) + (whenAt ? ` · ${whenAt}` : '');

/**
 * The body of a remark: its text, and the anchor of the passage it targets if any. Optional
 * `opts` (`silent`, `auto_resume`) for the quiet pass.
 */
export function remarkBody(text, anchor, opts = null) {
  const body = { body: String(text || '').trim() };
  if (anchor && anchor.quote) body.anchor = { quote: anchor.quote, before: anchor.before || '', after: anchor.after || '' };
  if (opts && opts.silent) body.silent = true;
  if (opts && opts.auto_resume) body.auto_resume = true;
  return body;
}

export const quoteTooLong = (anchor) => !!anchor && String(anchor.quote || '').length > CITATION_MAX;
export const tooLongLabel = () => tp('trv.passage_too_long');
export const modifiedLabel = (v) => (v == null ? '' : tp('trv.since_version', { v }));
export const messagesLabel = (n) => tn('fl.msgs', n);

/**
 * The top of each margin card (same order as `items`): each facing its passage (`y`), global
 * ones on top, none above `plancher`, `ecart` between two. The `actif` card is exactly
 * facing; earlier ones go up above it, later ones go down. `garder` (an input open in the
 * active card): it no longer moves when the earlier ones do not fit; they go up in cascade
 * and only those hitting `plancher` overlap, far from the input.
 */
export function placeMargin(items, floorValue, gap = 10, keep = false) {
  const order = items.map((x, i) => ({ ...x, i, y: x.glob ? floorValue : Math.max(x.y, floorValue) }))
    .sort((a, b) => (a.glob !== b.glob ? (a.glob ? -1 : 1) : (a.y - b.y) || (a.i - b.i)));
  const tops = order.map((x) => x.y);
  const goDown = (de) => {
    for (let k = Math.max(1, de); k < order.length; k++) tops[k] = Math.max(order[k].y, tops[k - 1] + order[k - 1].h + gap);
  };
  const iAt = order.findIndex((x) => x.actif);
  if (iAt > 0) {
    goDown(iAt + 1);
    for (let k = iAt - 1; k >= 0; k--) tops[k] = Math.min(order[k].y, tops[k + 1] - order[k].h - gap);
    if (keep) { for (let k = 0; k < iAt && tops[k] < floorValue; k++) tops[k] = floorValue; } else if (tops[0] < floorValue) { tops[0] = floorValue; goDown(1); }
  } else goDown(1);
  const out = new Array(items.length);
  order.forEach((x, k) => { out[x.i] = tops[k]; });
  return out;
}

/**
 * The number of remarks under each title: `titres`, the place of each title in the text
 * (increasing); `places`, [{pos, n}]. Before the first title, under the first.
 */
export function remarksByTitle(titles, positioned) {
  const n = titles.map(() => 0);
  if (!titles.length) return n;
  for (const p of positioned || []) {
    let k = 0;
    while (k + 1 < titles.length && titles[k + 1] <= p.pos) k++;
    n[k] += p.n;
  }
  return n;
}

/**
 * What the agent rereads of a remark (`odea travail lire`, connector): "── remarque #id ·
 * who · HH:MM", the targeted passage ("· passage changed" if it cannot be found), the text.
 */
export function agentView(r, now = new Date()) {
  const a = r.author || {};
  const name = a.session_role || a.session_code;
  const who = `${a.handle || a.name || '?'}${name ? ` « ${name} »` : ''}`;
  const d = r.created_at ? new Date(r.created_at) : null;
  let hm = '?';
  if (d && !Number.isNaN(d.getTime())) {
    const p = parisParts(d);
    hm = `${p.hour}:${p.minute}`;
    if (parisDayKey(d) !== parisDayKey(now)) hm = `${p.day}/${p.month} ${hm}`;
  }
  const lines = [`── remarque #${r.id} · ${who} · ${hm}${r.resolved_at ? ' (résolue)' : ''}`];
  if (r.anchor && r.anchor.quote) lines.push(`sur « ${tighten(r.anchor.quote)} »${r.anchor_state === 'modified' ? ' · passage modifié' : ''}`);
  lines.push(r.body || '');
  return lines;
}

// -- read-only reasons, thread reopen banner, and document vs deck bar labels

/** Operator endpoint to reopen a closed thread without leaving the current document. */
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
