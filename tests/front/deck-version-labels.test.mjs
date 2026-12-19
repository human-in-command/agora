// Review decks: versions are labelled "Version N" (never "Tour"/"Round"), and the
// per-block diff is collapsed until the user turns it on.
import { deckScreenSource } from './decks-screen-source.mjs';
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));
const I = await import(STATIC + 'js/i18n-pure.js');
const read = (f) => readFileSync(STATIC + 'js/' + f, 'utf8');

test('version labels read "Version N" in both languages', () => {
  assert.equal(I.DICT.en['docs.round_n'], 'Version {n}');
  assert.equal(I.DICT.fr['docs.round_n'], 'Version {n}');
  for (const lang of ['en', 'fr']) {
    for (const k of ['te.rounds_aria', 'te.round_history_hint', 'te.round_past_ro']) {
      assert.doesNotMatch(I.DICT[lang][k], /\b(tours?|rounds?)\b/i, `${lang} ${k}`);
    }
  }
  assert.match(I.DICT.fr['te.round_past_ro'], /version \{n\}/);
  assert.match(I.DICT.en['te.round_past_ro'], /version \{n\}/);
});

test('diff is hidden by default and the toggle starts off', () => {
  const src = deckScreenSource() + read('decks-screen-work.js'); // the screen, its factories and its lifecycle module
  assert.match(src, /masquerDiff: true/);
  assert.doesNotMatch(src, /masquerDiff: false/);
  assert.match(src, /'trv-toggle-b trv-diff-btn'/);
});

test('document card shows a single version badge when a round is present', () => {
  const src = read('document-card.js');
  assert.match(src, /\(versionMax && !round\)/);
});
