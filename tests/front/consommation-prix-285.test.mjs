// the cache re-read apart and the API price equivalent (usage-pure.js, table
// api-prices.js). COMMAND: node --test tests/front/
import assert from 'node:assert/strict';
import test from 'node:test';
import * as P from '../../web/js/usage-pure.js';
import { API_PRICES, DATE_PRICES } from '../../web/js/api-prices.js';
import { currentAppLanguage, setAppLanguage } from '../../web/js/i18n-pure.js';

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

test('format des dollars', () => {
  assert.equal(P.fmtUsd(null), 'sans prix');
  assert.equal(P.fmtUsd(0), '0 $');
  assert.equal(P.fmtUsd(0.001), '< 0,01 $');
  assert.equal(P.fmtUsd(3.456), '3,46 $');
  assert.equal(P.fmtUsd(12.44), '12 $');
  assert.equal(P.fmtUsd(6012.3), '6 012 $');
});

test('GLM tariffs: glm-5.4 and glm-5.3-flash resolve directly, case-insensitively and with prefixes', () => {
  assert.deepEqual(API_PRICES['glm-5.4'], [1.40, 4.40, 1.40, 0.28]);
  assert.deepEqual(API_PRICES['glm-5.3-flash'], [0.15, 0.50, 0.15, 0.03]);
  assert.deepEqual(P.priceOf('glm-5.4'), API_PRICES['glm-5.4']);
  assert.deepEqual(P.priceOf('GLM-5.4'), API_PRICES['glm-5.4']);
  assert.deepEqual(P.priceOf('account:zai-individual-coding-plan/GLM-5.4'), API_PRICES['glm-5.4']);
  assert.deepEqual(P.priceOf('GLM-5.3-Flash'), API_PRICES['glm-5.3-flash']);
  assert.deepEqual(P.priceOf('account:zai-individual-coding-plan/GLM-5.3-Flash'), API_PRICES['glm-5.3-flash']);

  const cost54 = P.apiPrice({ model: 'glm-5.4', input: M, output: M, cache_write: M, cache_read: 10 * M });
  assert.ok(Math.abs(cost54 - (1.40 + 4.40 + 1.40 + 2.80)) < 1e-9);
  const costFlash = P.apiPrice({ model: 'glm-5.3-flash', input: 2 * M, output: M, cache_write: 0, cache_read: 10 * M });
  assert.ok(Math.abs(costFlash - (0.30 + 0.50 + 0.30)) < 1e-9);
});

test('no suffix parsing: `:free` identifiers stay unmatched, free/local tiers skip the badge', () => {
  // Zero `:free`/`-free` parsing: the suffix is part of the identifier and never stripped.
  assert.equal(P.priceOf('gemini-2.5-flash:free'), null);
  assert.equal(P.priceOf('openrouter/google/gemini-2.5-flash:free'), null);
  assert.equal(P.priceOf('glm-5.3-flash:free'), null);
  assert.equal(P.apiPrice({ model: 'openrouter/google/gemini-2.5-flash:free', input: M, output: M }), null);
  assert.equal(P.priceOf('openrouter/google/gemma-4-31b-it:free'), null);
  assert.equal(P.priceOf('openrouter/free'), null);
  assert.equal(P.apiPrice({ model: 'openrouter/free', input: M }), null);

  // Structurally free or local sessions never feed `sansPrix` nor flip `partial`.
  const freeTier = P.priceSummary([
    { model: 'glm-5.4', input: M },
    { model: 'openrouter/free', input: 3 * M, billing_tier: 'free' },
  ]);
  assert.equal(freeTier.pricedShare, 1);
  assert.equal(freeTier.partial, false);
  assert.deepEqual(freeTier.sansPrix, { jetons: 0, modeles: [] });

  const localTier = P.priceSummary([
    { model: 'glm-5.4', input: M },
    { model: 'local/ollama', input: 2 * M, billing_tier: 'local' },
  ]);
  assert.equal(localTier.partial, false);
  assert.deepEqual(localTier.sansPrix, { jetons: 0, modeles: [] });

  // A genuinely unpriced paid model still flips the partial badge.
  const paidUnknown = P.priceSummary([
    { model: 'glm-5.4', input: M },
    { model: 'unknown-model', input: M },
  ]);
  assert.equal(paidUnknown.partial, true);
  assert.equal(paidUnknown.sansPrix.jetons, M);
});

test('priced share and partial badge in FR and EN', () => {
  const full = P.priceSummary([{ model: 'glm-5.4', input: M }]);
  assert.equal(full.pricedShare, 1);
  assert.equal(full.partial, false);
  assert.equal(P.partialPriceBadge(full, 'fr'), null);
  assert.equal(P.partialPriceBadge(full, 'en'), null);

  const none = P.priceSummary([{ model: 'unknown-model', input: M }]);
  assert.equal(none.pricedShare, 0);
  assert.equal(none.partial, false);
  assert.equal(P.partialPriceBadge(none, 'fr'), null);

  const empty = P.priceSummary([]);
  assert.equal(empty.pricedShare, null);
  assert.equal(empty.partial, false);
  assert.equal(P.partialPriceBadge(empty, 'fr'), null);

  const quarter = P.priceSummary([
    { model: 'glm-5.4', input: M },
    { model: 'unknown-model', input: 3 * M },
  ]);
  assert.equal(quarter.pricedShare, 0.25);
  assert.equal(quarter.partial, true);
  assert.equal(P.partialPriceBadge(quarter, 'fr'), 'Partiel (25 %)');
  assert.equal(P.partialPriceBadge(quarter, 'en'), 'Partial (25%)');

  const tiny = P.priceSummary([
    { model: 'glm-5.4', input: 1000 },
    { model: 'unknown-model', input: M },
  ]);
  assert.equal(tiny.partial, true);
  assert.equal(P.partialPriceBadge(tiny, 'fr'), 'Partiel (< 1 %)');
  assert.equal(P.partialPriceBadge(tiny, 'en'), 'Partial (< 1%)');

  const almostAll = P.priceSummary([
    { model: 'glm-5.4', input: 999 * M },
    { model: 'unknown-model', input: M },
  ]);
  assert.equal(almostAll.partial, true);
  assert.equal(P.partialPriceBadge(almostAll, 'fr'), 'Partiel (99 %)');
  assert.equal(P.partialPriceBadge(almostAll, 'en'), 'Partial (99%)');

  const prev = currentAppLanguage();
  try {
    setAppLanguage('en');
    assert.equal(P.partialPriceBadge(quarter), 'Partial (25%)');
    setAppLanguage('fr');
    assert.equal(P.partialPriceBadge(quarter), 'Partiel (25 %)');
  } finally {
    setAppLanguage(prev);
  }
});
