// the cache re-read apart and the API price equivalent (usage-pure.js, table
// api-prices.js). COMMAND: node --test tests/front/
import assert from 'node:assert/strict';
import test from 'node:test';
import * as P from '../../sentinel_agora/v2/static/js/usage-pure.js';
import { API_PRICES, DATE_PRICES } from '../../sentinel_agora/v2/static/js/api-prices.js';

const M = 1e6;

test('la table est datée et chaque ligne a ses quatre prix', () => {
  assert.match(DATE_PRICES, /^\d\d\/\d\d\/\d{4}$/);
  for (const [id, t] of Object.entries(API_PRICES)) assert.equal(t.length, 4, id);
});

test('tarif : le suffixe d’effort retrouve son modèle, l’inconnu n’a pas de prix', () => {
  assert.deepEqual(P.priceOf('claude-haiku-5-5-medium'), API_PRICES['claude-haiku-5-5']);
  assert.deepEqual(P.priceOf('gemini-4-argon-high'), API_PRICES['gemini-4-argon']);
  assert.deepEqual(P.priceOf('gemini-4-neon-xhigh'), API_PRICES['gemini-4-neon']);
  assert.deepEqual(P.priceOf('gemini-4-hydrogen-low'), API_PRICES['gemini-4-hydrogen']);
  assert.deepEqual(P.priceOf('gemini-4-carbon-medium'), API_PRICES['gemini-4-carbon']);
  assert.deepEqual(P.priceOf('gemini-3.8-flash-high'), API_PRICES['gemini-3.8-flash']);
  assert.equal(P.priceOf('gemini-pro-orchestrator'), null);
  assert.equal(P.priceOf('modele-inconnu-9'), null);
  assert.equal(P.priceOf('grok-4.7'), null);
  assert.equal(P.priceOf(null), null);
});

test('prix : chaque compteur à son tarif', () => {
  // Opus 5.5: 4 / 20 / 8 (1 h cache) / 0.20 $ per million
  const s = { model: 'claude-opus-5-5', input: M, output: M, cache_write: M, cache_read: 10 * M };
  assert.ok(Math.abs(P.apiPrice(s) - (4 + 20 + 8 + 2)) < 1e-9);
  assert.equal(P.apiPrice({ model: 'modele-inconnu-9', input: M }), null);
});

test('cache : relu à part, hors cache = entrée + sortie + cache écrit, et l’écart', () => {
  assert.deepEqual(P.cachedShares({ input: 1, output: 2, cache_write: 3, cache_read: 100 }),
    { brut: 106, cacheLu: 100, horsCache: 6, ecart: 94 });
});

test('bilan : le sans-prix est dit, jamais compté à zéro en silence', () => {
  const b = P.priceSummary([
    { model: 'claude-sonnet-5-5', output: M },                 // 10 $
    { model: 'modele-inconnu-9', input: 2 * M, cache_read: M },
    { model: 'inconnu', input: 0 },                            // nothing consumed: nothing to say
  ]);
  assert.equal(b.usd, 10);
  assert.equal(b.jetonsPrices, M);
  assert.equal(b.moyenParM, 10);
  assert.deepEqual(b.sansPrix, { jetons: 3 * M, modeles: ['modele-inconnu-9'] });
  assert.equal(P.priceSummary([{ model: 'modele-inconnu-9', input: 5 }]).moyenParM, null);
});

test('par dépôt : un bilan par dépôt', () => {
  const m = P.priceByRepo([{ repository: 'a', model: 'claude-sonnet-5-5', output: M },
    { repository: 'a', model: 'claude-sonnet-5-5', output: M }, { repository: 'b', model: 'modele-inconnu-9', output: M }]);
  assert.equal(m.get('a').usd, 20);
  assert.equal(m.get('b').usd, 0);
  assert.equal(m.get('b').sansPrix.jetons, M);
});

test('format des dollars', () => {
  assert.equal(P.fmtUsd(null), 'sans prix');
  assert.equal(P.fmtUsd(0), '0 $');
  assert.equal(P.fmtUsd(0.001), '< 0,01 $');
  assert.equal(P.fmtUsd(3.456), '3,46 $');
  assert.equal(P.fmtUsd(12.44), '12 $');
  assert.equal(P.fmtUsd(6012.3), '6 012 $');
});
