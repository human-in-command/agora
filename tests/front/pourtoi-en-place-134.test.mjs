// Pure unit tests: "Pour toi" no longer flickers — a re-read updates in place: an
// unchanged card keeps its node, only a new question enters, ages do not count.
//
// COMMAND (from the repository root):
//   node tests/front/pourtoi-en-place-134.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const js = (f) => fileURLToPath(new URL(`../../sentinel_agora/v2/static/js/${f}`, import.meta.url));
let P;
try {
  P = await import(js('for-you-pure.js'));
} catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

const Q = { request_id: 7, content: 'Quel choix ?', options: ['A — x', 'B — y'], recommended: 0, late: false,
  created_at: '2026-10-30T09:00:00Z', thread_id: 3 };
const sig = (cle, s) => ({ cle, sig: s });

// -- signatures -------------------------------------------------------------------

cas('la signature d’une question ignore les âges', () => {
  assert.equal(P.questionSignature({ ...Q, age_min: 3 }, 'but'), P.questionSignature({ ...Q, age_min: 4 }, 'but'));
});

cas('la signature d’une question change avec son contenu, ses options, son retard ou le but du fil', () => {
  const a = P.questionSignature(Q, 'but');
  assert.notEqual(a, P.questionSignature({ ...Q, content: 'Autre ?' }, 'but'));
  assert.notEqual(a, P.questionSignature({ ...Q, options: ['A — x'] }, 'but'));
  assert.notEqual(a, P.questionSignature({ ...Q, late: true }, 'but'));
  assert.notEqual(a, P.questionSignature(Q, 'autre but'));
  assert.notEqual(a, P.questionSignature(Q, null));
});

cas('la signature d’un fil ignore les âges mais suit « nouveau » (état du navigateur)', () => {
  const f = { thread_id: 1, subject: 's', last_activity_at: 't', excerpts: [{ excerpt: 'x', age_min: 1 }] };
  const g = { ...f, excerpts: [{ excerpt: 'x', age_min: 2 }] };
  assert.equal(P.threadSignature(f, false), P.threadSignature(g, false));
  assert.notEqual(P.threadSignature(f, false), P.threadSignature(f, true));
  assert.notEqual(P.threadSignature(f, false), P.threadSignature({ ...f, excerpts: [{ excerpt: 'y' }] }, false));
});

// -- comparerCles: what stays, what changes ----------------------------------------

cas('rien n’a changé : tout reste, rien ne bouge d’ordre', () => {
  const d = P.compareKeys(new Map([[1, 'a'], [2, 'b']]), [sig(1, 'a'), sig(2, 'b')]);
  assert.deepEqual(d, { gardees: [1, 2], modifiees: [], nouvelles: [], parties: [], ordre: false });
});

cas('un fil nouveau s’ajoute, les autres gardent leur nœud', () => {
  const d = P.compareKeys(new Map([[1, 'a'], [2, 'b']]), [sig(3, 'c'), sig(1, 'a'), sig(2, 'b')]);
  assert.deepEqual(d.nouvelles, [3]);
  assert.deepEqual(d.gardees, [1, 2]);
  assert.equal(d.ordre, false);
});

cas('un fil parti se retire, les autres restent', () => {
  const d = P.compareKeys(new Map([[1, 'a'], [2, 'b'], [3, 'c']]), [sig(1, 'a'), sig(3, 'c')]);
  assert.deepEqual(d.parties, [2]);
  assert.deepEqual(d.gardees, [1, 3]);
  assert.deepEqual(d.nouvelles, []);
});

cas('un fil modifié est refait, sans toucher aux autres', () => {
  const d = P.compareKeys(new Map([[1, 'a'], [2, 'b']]), [sig(1, 'a'), sig(2, 'b2')]);
  assert.deepEqual(d.modifiees, [2]);
  assert.deepEqual(d.gardees, [1]);
});

cas('un fil qui remonte change l’ordre : les nœuds gardés se replacent', () => {
  const d = P.compareKeys(new Map([[1, 'a'], [2, 'b']]), [sig(2, 'b'), sig(1, 'a')]);
  assert.deepEqual(d.gardees, [2, 1]);
  assert.equal(d.ordre, true);
});

cas('un fil nouveau ou parti ne compte pas pour l’ordre des gardés', () => {
  const d = P.compareKeys(new Map([[1, 'a'], [2, 'b'], [3, 'c']]), [sig(4, 'd'), sig(1, 'a'), sig(3, 'c')]);
  assert.equal(d.ordre, false);
});

cas('rien de dessiné, ou rien à dessiner', () => {
  assert.deepEqual(P.compareKeys(new Map(), [sig(1, 'a')]).nouvelles, [1]);
  assert.deepEqual(P.compareKeys(null, [sig(1, 'a')]).nouvelles, [1]);
  assert.deepEqual(P.compareKeys(new Map([[1, 'a']]), []).parties, [1]);
  assert.equal(P.compareKeys(new Map(), []).ordre, false);
});

// -- actionCarte: the fate of the top card -----------------------------------------

cas('même question, rien de changé : la carte reste (nœud, saisie, formules)', () => {
  assert.equal(P.cardAction({ rid: 7, sig: 's' }, { rid: 7, sig: 's' }), 'garder');
});

cas('même question, un champ a changé : la carte est refaite, sans entrer de nouveau', () => {
  assert.equal(P.cardAction({ rid: 7, sig: 's' }, { rid: 7, sig: 's2' }), 'refaire');
});

cas('une autre question, ou la première : seule celle-ci entre', () => {
  assert.equal(P.cardAction({ rid: 7, sig: 's' }, { rid: 8, sig: 's' }), 'entrer');
  assert.equal(P.cardAction(null, { rid: 7, sig: 's' }), 'entrer');
});

cas('plus de carte', () => {
  assert.equal(P.cardAction({ rid: 7, sig: 's' }, null), 'rien');
  assert.equal(P.cardAction(null, null), 'rien');
});

cas('une question qui entre derrière la carte ne la touche pas (même carte, signature de la sienne)', () => {
  // The stack receives a more recent question: the top card is the previous one.
  const dessus = P.questionSignature(Q, 'but');
  assert.equal(P.cardAction({ rid: 7, sig: dessus }, { rid: 7, sig: P.questionSignature({ ...Q, age_min: 9 }, 'but') }), 'garder');
});

if (echecs) { console.error(`${echecs} échec(s) sur ${n}`); process.exit(1); }
console.log(`ok — ${n} cas`);
