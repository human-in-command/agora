// Pure unit tests: the words of the local installation page
// (connector/internal/installation/page/texts.js), in French and in English.
import assert from 'node:assert/strict';
import { readFileSync, readdirSync } from 'node:fs';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const DIR = fileURLToPath(new URL('../../connector/internal/installation/', import.meta.url));
await import(DIR + 'page/texts.js');
const L = globalThis.AgoraTexts;

test('every text exists in both languages, with the same values to fill', () => {
  const holes = (t) => (t.match(/\{\w+\}/g) || []).sort();
  assert.deepEqual(Object.keys(L.words.fr).sort(), Object.keys(L.words.en).sort());
  for (const k of Object.keys(L.words.en)) assert.deepEqual(holes(L.words.fr[k]), holes(L.words.en[k]), k);
});

test('the page asks only for texts that exist', () => {
  const app = readFileSync(DIR + 'page/app.js', 'utf8');
  const html = readFileSync(DIR + 'page/index.html', 'utf8');
  const asked = [...app.matchAll(/\bT\('(\w+)'/g), ...html.matchAll(/data-texte="(\w+)"/g)].map((m) => m[1]);
  assert.ok(asked.length > 20);
  for (const k of asked) assert.ok(L.words.en[k], k);
});

test('the translated sentences are those of the binary', () => {
  const go = readdirSync(DIR).filter((f) => f.endsWith('.go') && !f.endsWith('_test.go'))
    .map((f) => readFileSync(DIR + f, 'utf8')).join('\n');
  for (const s of Object.keys(L.sentences)) assert.ok(go.includes(`"${s}"`), s);
});

test('the language is the first one of the browser', () => {
  assert.equal(L.language({ languages: ['fr-CA', 'en'], language: 'fr-CA' }), 'fr');
  assert.equal(L.language({ languages: ['en-GB', 'fr'], language: 'en-GB' }), 'en');
  assert.equal(L.language({ language: 'de' }), 'en');
});

test('what the binary says reads in French, and stays as is when unknown', () => {
  assert.equal(L.go('fr', '1 project(s): agora'), '1 projet : agora');
  assert.equal(L.go('fr', 'no git project found\n/home/me'), 'aucun projet trouvé\n/home/me');
  assert.match(L.go('fr', 'box already exists in Agora: if it is this machine, …'), /^box existe déjà/);
  assert.equal(L.go('en', 'no git project found'), 'no git project found');
  assert.equal(L.text('fr', 'time_left', { min: 9, s: '05' }), 'encore 9 min 05');
});
