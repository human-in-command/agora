/*
 * Agora v2 — decks-screen-shared.js: shared constants, SVG icon helper, page-scoped
 * draft storage, block naming, and local FileReader helper extracted from decks-screen.js.
 */

import { authorName } from './messages.js';
import { tp } from './i18n-pure.js';
import { drafts, isSection, isLiveSection, headerTitle, readingTitle, cardTitle } from './decks-pure.js';

export const REREAD_MS = 8000;
export const BUREAU_WIDTH = 900;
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

export const abbreviate = (s, n) => (s.length > n ? `${s.slice(0, n - 1).trimEnd()}…` : s);

// Keyed by the status names blocks carry (documentChoices gives the choices those names).
export const STATUS_ICON = { kept: 'ok', to_redo: 'refaire', discarded: 'x' };

// Phones (the grammar of "For You as cards"): a row of round buttons, a single accent: Kept,
// on the right under the thumb.
export const MOBILE_BUTTONS = ['discarded', 'to_redo'];

/** The type of a human author in the identities of the new contract. */
export const IDENTITY_HUMAN = 'human';

/** The choices are the default ones, in order: the row of rounds on phones. */
export const byDefault = (choice) => choice.length === 3 && ['kept', 'to_redo', 'discarded'].every((s, i) => choice[i].cle === s);

export function ic(name, full = false) {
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
export function localStorage() { try { return globalThis.localStorage || null; } catch (e) { return null; } }

// Remark drafts live for the life of the page, not of the screen mount: closing then
// reopening the document finds them again, even when the browser refuses storage.
let pageDraftsValue = null;
export function pageDrafts() { return pageDraftsValue || (pageDraftsValue = drafts(localStorage())); }

/**
 * The short name of a block in the contents: its caption, else the start of its text;
 * `read`: of a document to read, its title if it has one.
 */
export function shortName(b, read = false) {
  const s = isSection(b) ? headerTitle(b) : b.type === 'attachment' ? (b.caption || (b.attachment && b.attachment.name) || 'fichier')
    : (read && readingTitle(b)) || cardTitle(b) || String(b.content || '').replace(/[#*_`>[\]]/g, '').replace(/\s+/g, ' ').trim();
  return s.length > 70 ? s.slice(0, 69) + '…' : s;
}

export const windowName = (b) => (isLiveSection(b) ? tp('trv.the_section', { nom: headerTitle(b) }) : `#${b.id} · ${shortName(b)}`);

export const nameIt = (a) => {
  try { return a ? String(authorName(a) || '').trim() : ''; } catch (e) { return ''; }
};

/**
 * The content of a local file as a `data:` URL (the page CSP admits `img-src data:`, not
 * `blob:`), for the tray thumbnail.
 */
export function readDataUrl(f) {
  return new Promise((ok, ko) => {
    const r = new FileReader();
    r.onload = () => ok(r.result);
    r.onerror = () => ko(r.error);
    r.readAsDataURL(f);
  });
}
