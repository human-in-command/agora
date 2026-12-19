// The source text of the deck screen, split over several modules (lot B5): the screen itself
// plus the factories cut out of it, one per object. Source-reading tests use this union so
// their assertions keep following the code, wherever it lives.
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const JS = fileURLToPath(new URL('../../web/js/', import.meta.url));

export const DECK_SCREEN_MODULES = [
  'decks-screen.js',
  'decks-screen-nav.js',
  'decks-screen-read.js',
  'decks-screen-review.js',
  'decks-screen-actions.js',
  'decks-screen-top.js',
  'decks-screen-keys.js',
  'decks-screen-decide.js',
  'decks-screen-remarks.js',
  'decks-screen-card.js',
  'decks-screen-card-head.js',
  'decks-screen-block-modal.js',
  'decks-screen-page.js',
  'decks-screen-left.js',
  'decks-screen-draw.js',
];

export const moduleSource = (name) => readFileSync(JS + name, 'utf8');
export const deckScreenSource = () => DECK_SCREEN_MODULES.map(moduleSource).join('\n');
