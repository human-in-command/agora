// @ts-check
/*
 * Odea v2 — decks-choices-pure.js: the vocabulary of a decision on a deck block: the choices (statuses and
 * their API names, filters, labels, shortcuts), the keyboard and finger gestures, and the
 * navigation between cards. It reads nothing of the other deck modules: layer 0.
 *
 * Pure logic: neither DOM nor network.
 */

import { tn, tp } from './i18n-pure.js';

// -- the choices of a document to decide ------------------------------------

export const LABELS = {
  get to_review() { return tp('trv.st_to_see'); },
  get kept() { return tp('trv.st_kept'); },
  get discarded() { return tp('trv.st_discarded'); },
  get to_redo() { return tp('trv.st_redo'); },
};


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
