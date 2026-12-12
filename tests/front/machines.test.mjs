// Pure unit tests: the Machines screen (formerly "Postes") — inventory folded when
// everything is confirmed, sessions summarized per repository instead of being
// listed, what sessions can do once per tool (machines-pure.js — no import, neither
// DOM nor network).
//
// COMMAND (from the repository root):
//   node tests/front/machines.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const chemin = fileURLToPath(new URL(
  '../../web/js/machines-pure.js', import.meta.url));
let P;
try { P = await import(chemin); } catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

// -- the accounts of the Subscriptions screen ---------------------------------------------

cas('abonnements : un compte nu au remplissage inconnu n’est pas montré, sauf s’il est seul', () => {
  const compte = (provider, filling_known) => ({ provider, filling_known });
  const vus = (...c) => P.shownAccounts(c).map((x) => x.provider);
  assert.deepEqual(vus(compte('anthropic', true), compte('openai', false)), ['anthropic']);
  assert.deepEqual(vus(compte('openai', false)), ['openai']);
  // A local account of a known provider stays: it is the one to attach.
  assert.deepEqual(vus(compte('anthropic', true), compte('anthropic', false), compte('xai', false)), ['anthropic', 'anthropic']);
});

// -- sessions per repository ------------------------------------------------------------

// -- removal ------------------------------------------------------------------------------

cas('retrait : compteur de raison, 1 à 300 caractères', () => {
  assert.equal(P.reasonCounter(''), '0 / 300');
  assert.equal(P.withdrawalCause('').ok, false);
  assert.equal(P.withdrawalCause('   ').ok, false);
  assert.equal(P.withdrawalCause('a').ok, true);
  assert.equal(P.reasonCounter('a'), '1 / 300');
  assert.equal(P.reasonCounter('  ab  '), '2 / 300');
  assert.equal(P.withdrawalCause('x'.repeat(300)).ok, true);
  assert.equal(P.reasonCounter('x'.repeat(300)), '300 / 300');
  assert.equal(P.withdrawalCause('x'.repeat(301)).ok, false);
});

cas('retrait : un libellé humain par refus du serveur', () => {
  const ops = P.refusalLabel('operator_not_removable');
  const deja = P.refusalLabel('already_removed');
  const inconnu = P.refusalLabel('not_found');
  const champ = P.refusalLabel('invalid_field');
  const autre = P.refusalLabel('autre');
  for (const lib of [ops, deja, inconnu, champ, autre]) assert.equal(typeof lib, 'string');
  assert.match(ops, /pas une machine/);
  assert.match(deja, /déjà retirée/);
  assert.match(inconnu, /inconnue/);
  assert.match(champ, /1 et 300/);
  assert.equal(new Set([ops, deja, inconnu, champ, autre]).size, 5);
});

cas('retrait : résumé du succès, pluriel compris', () => {
  assert.equal(P.withdrawalSummary('nomade', 0), 'nomade retirée · aucune session terminée');
  assert.equal(P.withdrawalSummary('nomade', 1), 'nomade retirée · 1 session terminée');
  assert.equal(P.withdrawalSummary('nomade', 3), 'nomade retirée · 3 sessions terminées');
});

cas('retrait : la page retired=true ne garde que les machines retirées', () => {
  const r = P.removedMachines([
    { name: 'alien', retired_at: null },
    { name: 'ancien', retired_at: '2026-10-10T09:00:00' },
    null,
  ]);
  assert.deepEqual(r.map((m) => m.name), ['ancien']);
  assert.deepEqual(P.removedMachines(null), []);
});

console.log(`${n - echecs}/${n} cas`);
process.exit(echecs ? 1 : 0);
