// Pure unit tests: the tokens produced under the timeline — the step and history
// request according to the period, grouping by slot of the timeline (Paris days
// included), the title line (network-pure.js). No import in the tested module, neither
// DOM nor network.
//
// COMMAND (from the repository root):
//   node tests/front/reseau-tokens-661.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const js = (nom) => fileURLToPath(new URL(`../../sentinel_agora/v2/static/js/${nom}`, import.meta.url));
let R;
try { R = await import(js('network-pure.js')); } catch (e) {
  console.error(`ÉCHEC : ${e.message}`); process.exit(1);
}

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

const MIN = 60000;
const NOW = Date.parse('2026-10-12T17:30:20Z');
const iso = (ms) => new Date(ms).toISOString();
const minute = (ms) => iso(ms).slice(0, 16) + 'Z';
const fen = (h, bucket, buckets, since) => ({ h, bucket_min: bucket, buckets, since: iso(since) });
const hist = (pas, ...sessions) => ({ step_min: pas, sessions: sessions.map((tr, i) => ({ id: i + 1, slices: tr })) });
const tr = (debutMs, sortie, entree = 999) => ({ start: minute(debutMs), output: sortie, input: entree });

cas('le pas d\'historique divise la tranche sans dépasser 60 min', () => {
  assert.deepEqual([5, 30, 240, 1440, 7, 90, 1].map(R.historyStep), [5, 30, 60, 60, 7, 45, 1]);
});

cas('la requête suit la période : 3 h, 24 h, 7 j', () => {
  assert.deepEqual(R.queryTokens(fen(3, 5, 36, NOW - 180 * MIN), NOW), { since: 180, step: 5, tronquee: false });
  assert.deepEqual(R.queryTokens(fen(24, 30, 48, NOW - 1440 * MIN), NOW), { since: 1440, step: 30, tronquee: false });
  assert.deepEqual(R.queryTokens(fen(168, 240, 42, NOW - 10080 * MIN), NOW), { since: 10080, step: 60, tronquee: false });
});

cas('30 j et « depuis toujours » : bornés aux 7 jours gardés, tronqués au-delà', () => {
  const since30 = Date.parse('2026-09-12T22:00:00Z');
  assert.deepEqual(R.queryTokens(fen(720, 1440, 30, since30), NOW), { since: 10080, step: 60, tronquee: true });
  assert.deepEqual(R.queryTokens(fen(0, 1440, 1, NOW - 119.5 * MIN), NOW), { since: 120, step: 60, tronquee: false });
});

cas('sans période lisible, pas de requête', () => {
  assert.equal(R.queryTokens(null, NOW), null);
  assert.equal(R.queryTokens({ buckets: 0, bucket_min: 5, since: iso(NOW) }, NOW), null);
  // an unreadable `since` no longer condemns a period with slots — it is recomputed from
  // the grid (36 × 5 min → 180 min requested).
  assert.deepEqual(R.queryTokens({ buckets: 36, bucket_min: 5, since: 'x' }, NOW),
    { since: 180, step: 5, tronquee: false });
});

cas('3 h : une tranche compte à son milieu, malgré quelques secondes d\'écart', () => {
  const since = NOW - 180 * MIN;          // 14:30:20
  const d = since - 20000;                 // the history starts at 14:30:00
  const h = hist(5, [tr(d, 100), tr(d + 5 * MIN, 7), tr(d + 175 * MIN, 50)], [tr(d, 1)]);
  const out = R.tokensBySlice(h, fen(3, 5, 36, since));
  assert.equal(out.length, 36);
  assert.deepEqual([out[0], out[1], out[35]], [101, 7, 50]);
  assert.equal(out.reduce((a, b) => a + b, 0), 158);
});

cas('seule la sortie compte ; avant la période, ignoré ; après, ramené à maintenant', () => {
  const since = NOW - 180 * MIN;
  const h = hist(5, [tr(since - 10 * MIN, 40), tr(since + 200 * MIN, 9), { debut: 'x', output: 3 }, tr(since, 0, 500)]);
  const out = R.tokensBySlice(h, fen(3, 5, 36, since));
  assert.equal(out[35], 9);
  assert.equal(out.reduce((a, b) => a + b, 0), 9);
});

cas('7 j : quatre heures d\'historique font une tranche de 4 h', () => {
  const since = NOW - 10080 * MIN;
  const d = since - 20000;
  const h = hist(60, [tr(d, 1), tr(d + 60 * MIN, 2), tr(d + 120 * MIN, 3), tr(d + 180 * MIN, 4), tr(d + 240 * MIN, 10)]);
  const out = R.tokensBySlice(h, fen(168, 240, 42, since));
  assert.deepEqual([out[0], out[1]], [10, 10]);
});

cas('jours de Paris : minuit de Paris, et le jour de 25 h du changement d\'heure', () => {
  const since = Date.parse('2026-10-23T22:00:00Z');   // midnight, Saturday the 24th in Paris
  const w = fen(720, 1440, 3, since);
  const h = hist(60, [
    tr(Date.parse('2026-10-23T21:00:00Z'), 5),          // Friday evening: before
    tr(Date.parse('2026-10-23T22:10:00Z'), 1),          // Saturday 00:10
    tr(Date.parse('2026-10-25T22:10:00Z'), 2),          // Sunday 23:10 (winter time)
    tr(Date.parse('2026-10-25T23:10:00Z'), 4),          // Monday 00:10
  ]);
  assert.deepEqual(R.tokensBySlice(h, w), [1, 2, 4]);
});

cas('sans historique : des zéros, une tranche par tranche de la frise', () => {
  assert.deepEqual(R.tokensBySlice(null, fen(3, 5, 3, NOW)), [0, 0, 0]);
  assert.deepEqual(R.tokensBySlice({ step_min: 5 }, fen(3, 5, 2, NOW)), [0, 0]);
  assert.deepEqual(R.tokensBySlice(hist(5, []), null), []);
});

cas('le titre : rien sans tokens, le total, et la limite des 7 jours', () => {
  assert.equal(R.tokensTitle('', false), '');
  assert.equal(R.tokensTitle('412 k', false), 'Dessous, en vert : les tokens produits par tranche, 412 k sur la période.');
  assert.match(R.tokensTitle('1,2 M', true), /1,2 M sur la période — mesurés sur les 7 derniers jours seulement\.$/);
});

cas('le jour de Paris d\'un instant', () => {
  assert.equal(R.parisDay(Date.parse('2026-10-11T22:00:00Z')) - R.parisDay(Date.parse('2026-10-11T21:59:00Z')), 1);
  assert.equal(R.parisDay(Date.parse('2026-10-25T22:30:00Z')), R.parisDay(Date.parse('2026-10-25T00:30:00Z')));
});

console.log(`${n - echecs}/${n} cas`);
process.exit(echecs ? 1 : 0);
