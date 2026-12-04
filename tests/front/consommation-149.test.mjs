// the pure part of the Consumption screen (toggle of the Sessions view) — the
// filters, the pie slices (the human's choice), the geometry of the arcs and the
// formats.
//
// COMMAND (from the repository root):
//   node tests/front/consommation-149.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const chemin = fileURLToPath(new URL(
  '../../sentinel_agora/v2/static/js/usage-pure.js', import.meta.url));
let P;
try {
  P = await import(chemin);
} catch (e) {
  console.error(`usage-pure.js ne se charge pas : ${e.message}`);
  process.exit(1);
}

let ok = 0;
function cas(nom, f) {
  try { f(); ok += 1; }
  catch (e) { console.error(`✗ ${nom}\n  ${e.message}`); process.exitCode = 1; }
}

// -- filtrerConso: the server order is the contract, filters reduce -----------------------
cas('filtrer : sans filtres, les ouvertes (le défaut est le regard de Clara)', () => {
  const s = [{ repository: 'agora', model: 'GLM-5.3', open: true },
    { repository: 'lien', model: null, open: false }];
  assert.equal(P.filterUsage(s, {}).length, 1);
  assert.equal(P.filterUsage(s, null).length, 1);
  assert.equal(P.filterUsage(s, { ouvertes: false }).length, 2);
});

cas('filtrer : ouvertes par défaut — le regard de Clara d’abord', () => {
  const s = [{ repository: 'a', open: true }, { repository: 'a', open: false }];
  assert.equal(P.filterUsage(s, { ouvertes: true }).length, 1);
  assert.equal(P.filterUsage(s, {}).length, 1);
  assert.equal(P.filterUsage(s, { ouvertes: false }).length, 2);
});

cas('filtrer : dépôt et modèle, ensemble', () => {
  const s = [{ repository: 'agora', model: 'claude-opus-5-5', open: true },
    { repository: 'agora', model: 'GLM-5.3', open: true },
    { repository: 'lien', model: 'claude-opus-5-5', open: true }];
  assert.equal(P.filterUsage(s, { depot: 'agora' }).length, 2);
  assert.equal(P.filterUsage(s, { depot: 'agora', modele: 'GLM-5.3' }).length, 1);
  assert.equal(P.filterUsage(s, { modele: 'claude-opus-5-5' }).length, 2);
});

// -- partsCamembert: top N, "autres", the repository color wins --
cas('parts : somme à 1, la plus grosse d’abord', () => {
  const parts = P.pieShares([{ name: 'a', tokens: 600 }, { name: 'b', tokens: 300 },
    { name: 'c', tokens: 100 }]);
  assert.equal(parts.length, 3);
  assert.equal(parts[0].nom, 'a');
  assert.ok(Math.abs(parts.reduce((a, p) => a + p.part, 0) - 1) < 1e-9);
});

cas('parts : au-delà de n, le reste en « autres »', () => {
  const g = Array.from({ length: 9 }, (_, i) => ({ name: `d${i}`, tokens: 10 }));
  const parts = P.pieShares(g, 6);
  assert.equal(parts.length, 7);
  assert.equal(parts.at(-1).nom, 'autres');
  assert.equal(parts.at(-1).valeur, 30);
  assert.equal(parts.at(-1).n, null);
});

cas('parts : la case du serveur garde la couleur du dépôt, sinon le rang', () => {
  const parts = P.pieShares([{ name: 'a', tokens: 1, color: 9 }, { name: 'b', tokens: 1 }]);
  assert.equal(parts[0].couleur, 9);
  assert.equal(parts[1].couleur, 4);      // rank 1 → (1+3) % 14
});

cas('parts : sans jeton, rien — jamais un camembert vide inventé', () => {
  assert.deepEqual(P.pieShares([]), []);
  assert.deepEqual(P.pieShares([{ name: 'a', tokens: 0 }, { name: 'b' }]), []);
});

cas('parts : le sujet d’un fil le nomme (pas sa clé)', () => {
  const parts = P.pieShares([{ id: 7, subject: 'Cycle 10', tokens: 5 }]);
  assert.equal(parts[0].nom, 'Cycle 10');
});

// -- arcsCamembert: one path per slice, noon at the top --
cas('arcs : autant de chemins que de parts, départ à midi', () => {
  const parts = P.pieShares([{ name: 'a', tokens: 75 }, { name: 'b', tokens: 25 }]);
  const arcs = P.pieArcs(parts);
  assert.equal(arcs.length, 2);
  assert.ok(arcs[0].d.startsWith('M 21 5.08'), arcs[0].d);   // noon, on the circle
  assert.ok(arcs[0].d.includes(' 0 0 1 ') || arcs[0].d.includes(' 0 1 1 '), 'arc mineur ou majeur');
});

cas('arcs : une part seule fait son tour entier (deux demi-cercles)', () => {
  const arcs = P.pieArcs(P.pieShares([{ name: 'a', tokens: 10 }]));
  assert.equal(arcs.length, 1);
  assert.equal(arcs[0].d.match(/A /g).length, 2);
});

// -- fmtConso: short, in French --
cas('formats : 12, 352 k, 355 M, 2,48 Md', () => {
  assert.equal(P.fmtUsage(12), '12');
  assert.equal(P.fmtUsage(352_000), '352 k');
  assert.equal(P.fmtUsage(354_693_502), '355 M');
  assert.equal(P.fmtUsage(2_475_567_240), '2,48 Md');
  assert.equal(P.fmtUsage(13_000_000_000), '13 Md');
  assert.equal(P.fmtUsage(null), '—');
});

// -- caseModele: known, unknown --
cas('modèles : opus 1, sonnet 0, glm 2, inconnu 8', () => {
  assert.equal(P.modelSlot('claude-opus-5-5'), 1);
  assert.equal(P.modelSlot('claude-sonnet-5-5'), 0);
  assert.equal(P.modelSlot('GLM-5.3'), 2);
  assert.equal(P.modelSlot(null), 8);
});

// -- the method note: when said, it carries the cache and the blind spots --
cas('note : le cache lu et les hors connecteurs y sont', () => {
  assert.ok(P.USAGE_NOTE.includes('cache'));
  assert.ok(P.USAGE_NOTE.includes('hors connecteurs'));
  assert.ok(P.USAGE_NOTE.includes('pas une facture'));
});

// -- the true geometry, models without effort, distinct colors --
cas('arcs : les parts sont des % du tour — 75 % finit à 9 h, pas à 27°', () => {
  const arcs = P.pieArcs(P.pieShares([{ name: 'a', tokens: 75 }, { name: 'b', tokens: 25 }]));
  // first slice: from noon (21 5.08) to 9 o'clock (5.08 21), by the large arc
  assert.match(arcs[0].d, /^M 21 5\.08\d* A 15\.9155 15\.9155 0 1 1 5\.08\d* 21(\.0+)?$/, arcs[0].d);
  // second: from 9 o'clock to noon, small arc
  assert.match(arcs[1].d, /^M 5\.08\d* 21(\.0+)? A 15\.9155 15\.9155 0 0 1 21 5\.08/, arcs[1].d);
});

cas('arcs : le tour entier passe par 6 h (deux demi-cercles)', () => {
  const [a] = P.pieArcs(P.pieShares([{ name: 'a', tokens: 10 }]));
  assert.ok(a.d.includes('21 36.91'), a.d);
});

cas('modèles : l’effort n’est pas un autre modèle', () => {
  assert.equal(P.baseModel('claude-sonnet-5-5-medium'), 'claude-sonnet-5-5');
  assert.equal(P.baseModel('claude-opus-5-5-xhigh'), 'claude-opus-5-5');
  assert.equal(P.baseModel('claude-opus-5-5-fast'), 'claude-opus-5-5-fast');   // a real model
  assert.equal(P.baseModel('GLM-5.3'), 'GLM-5.3');
  const g = P.regroupModels([{ name: 'claude-sonnet-5-5', tokens: 10, sessions: 2 },
    { name: 'claude-opus-5-5', tokens: 30, sessions: 1 }, { name: 'claude-sonnet-5-5-medium', tokens: 25, sessions: 3 }]);
  assert.deepEqual(g.map((x) => [x.name, x.tokens, x.sessions]),
    [['claude-sonnet-5-5', 35, 5], ['claude-opus-5-5', 30, 1]]);
});

cas('modèles : filtrer par « Sonnet 5.5 » garde aussi les sessions « medium »', () => {
  const ss = [{ model: 'claude-sonnet-5-5', open: true }, { model: 'claude-sonnet-5-5-medium', open: true },
    { model: 'claude-opus-5-5', open: true }];
  assert.equal(P.filterUsage(ss, { modele: 'claude-sonnet-5-5', ouvertes: true }).length, 2);
});

cas('parts : jamais deux fois la même couleur dans un anneau', () => {
  const parts = P.pieShares([{ name: 'a', tokens: 9, color: 1 }, { name: 'b', tokens: 8, color: 1 },
    { name: 'c', tokens: 7, color: 1 }, { name: 'd', tokens: 6 }]);
  const cs = parts.map((p) => p.couleur);
  assert.equal(new Set(cs).size, cs.length, cs.join());
  assert.ok(!cs.includes(12), 'le gris des autres reste aux autres');
});

cas('parts : « < 1 % » pour une miette, jamais « 0 % » à côté d’une valeur', () => {
  assert.equal(P.fmtPart(0.004), '< 1 %');
  assert.equal(P.fmtPart(0.47), '47 %');
  assert.equal(P.fmtPart(0), '0 %');
});

console.log(`consumption-149 : ${ok} cas ok`);
