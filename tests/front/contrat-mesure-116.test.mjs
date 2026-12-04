// Pure unit tests: the measurement contract in the interface — the four states are
// never silent. A failed read shows with its reason (observed: nothing was
// displayed), a cumulative value is never compared to a window (observed: 2.25 M
// cumulated for a 1 M window), an old value is greyed, an unknown window is said
// (sessions-pure.js — no import, neither DOM nor network).
//
// COMMAND (from the repository root):
//   node tests/front/contrat-mesure-116.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';
import test from 'node:test';

import { measureState, contextText, contextTitle } from '../../sentinel_agora/v2/static/js/sessions-pure.js';

test('etatMesure : les quatre états, jamais muets', () => {
  assert.equal(measureState(null), null);
  assert.equal(measureState({}), 'non_mesuree');
  // The failure is said, even without any value (the observed case).
  assert.equal(measureState({ state: 'failed', reason: 'invalid uri authority' }), 'echec');
  // The observed cumulative value: 2,253,319 for a 1 M window — never a %.
  assert.equal(measureState({ context_used: 2253319, nature: 'cumulative' }), 'cumul');
  assert.equal(measureState({ context_used: 120000, percent: 12 }), 'mesuree');
  assert.equal(measureState({ context_used: 120000, percent: 12, value_stale: true }), 'perimee');
  assert.equal(measureState({ context_used: 120000, percent: null }), 'sans_fenetre');
  // A value beyond its window is never "225 %" (the observed case, before the
  // measurement nature per tool).
  assert.equal(measureState({ context_used: 2253319, percent: null,
    context_max: 1000000, nature: 'remplissage' }), 'depasse');
});

test('texteContexte : honnête dans chaque état', () => {
  assert.equal(contextText(null), '—');
  assert.equal(contextText({ state: 'failed', reason: 'x' }), 'échec');
  assert.equal(contextText({ context_used: 2253319, nature: 'cumulative' }), 'non mesurable');
  assert.equal(contextText({ context_used: 120000, percent: null }), '120 k');
  assert.equal(contextText({ context_used: 120000, percent: 12 }), '12 %');
  assert.equal(contextText({}), '—');
});

test('titreContexte : la raison, la nature, la fenêtre inconnue', () => {
  assert.ok(contextTitle({ state: 'failed', reason: 'lecture sqlite échouée' })
    .includes('mesure en échec : lecture sqlite échouée'));
  assert.ok(contextTitle({ context_used: 1, nature: 'cumulative' })
    .includes('Cursor ne dit pas le remplissage courant du contexte'));
  assert.ok(contextTitle({ context_used: 120000, percent: null })
    .includes('fenêtre inconnue'));
  assert.ok(contextTitle({ context_used: 1, percent: 1, context_max: 1000000 })
    .includes('de 1 M'));
  assert.ok(contextTitle({ context_used: 1, percent: 1, value_stale: true })
    .includes("plus d’une heure"));
});
