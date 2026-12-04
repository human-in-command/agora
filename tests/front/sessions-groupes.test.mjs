// Pure unit tests: the Sessions screen — "Tout sélectionner" on the visible list and
// per group, grouping by machine, memory of the folded groups (sessions-pure.js — no
// import, neither DOM nor network).
//
// COMMAND (from the repository root):
//   node tests/front/sessions-groupes.test.mjs

import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const chemin = fileURLToPath(new URL(
  '../../sentinel_agora/v2/static/js/sessions-pure.js', import.meta.url));
let P;
try { P = await import(chemin); } catch (e) { console.error(`ÉCHEC : ${e.message}`); process.exit(1); }

let n = 0; let echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.error(`ÉCHEC : ${nom}\n  ${e.message}`); }
}

const s = (id, machine, extra) => ({ id, machine, ...extra });
const ids = (l) => l.map((x) => x.id);
const tout = () => true;

// -- grouping by machine ------------------------------------------------------------

cas('groupes par poste : ordre alphabétique des postes, ordre reçu gardé dans le groupe', () => {
  const r = P.groupByMachine([s(1, 'thinkpad'), s(2, 'alien'), s(3, 'thinkpad'), s(4, 'alien')]);
  assert.deepEqual(r.map((g) => g.titre), ['alien', 'thinkpad']);
  assert.deepEqual(ids(r[0].lignes), [2, 4]);
  assert.deepEqual(ids(r[1].lignes), [1, 3]);
});

cas('groupes : la clé est stable et préfixée, distincte du titre', () => {
  const r = P.groupByMachine([s(1, 'alien')]);
  assert.equal(r[0].cle, 'poste:alien');
});

cas('groupes : une session sans poste va dans « sans poste », en dernier', () => {
  const r = P.groupByMachine([s(1, null), s(2, 'zeta'), s(3, '')]);
  assert.deepEqual(r.map((g) => g.titre), ['zeta', 'sans poste']);
  assert.deepEqual(ids(r[1].lignes), [1, 3]);
});

cas('groupes : liste vide ou absente → aucun groupe', () => {
  assert.deepEqual(P.groupByMachine([]), []);
  assert.deepEqual(P.groupByMachine(null), []);
});

cas('regrouper seulement à plusieurs postes', () => {
  assert.equal(P.regroup([s(1, 'a'), s(2, 'a')]), false);
  assert.equal(P.regroup([s(1, 'a'), s(2, 'b')]), true);
  assert.equal(P.regroup([]), false);
});

cas('le poste d’une session en groupe : les compteurs de chaque groupe', () => {
  const r = P.groupByMachine([s(1, 'a'), s(2, 'a'), s(3, 'b')]);
  assert.deepEqual(r.map((g) => g.lignes.length), [2, 1]);
});

// -- selection -------------------------------------------------------------------------

const cochableImpair = (x) => x.id % 2 === 1;

cas('état de sélection : aucune / partielle / toutes, sur les seules cochables', () => {
  const l = [s(1, 'a'), s(2, 'a'), s(3, 'a'), s(5, 'a')];
  assert.deepEqual(P.selectionState(l, new Set(), cochableImpair),
    { cochables: 3, cochees: 0, etat: 'aucune' });
  assert.deepEqual(P.selectionState(l, new Set([1]), cochableImpair),
    { cochables: 3, cochees: 1, etat: 'partielle' });
  assert.deepEqual(P.selectionState(l, new Set([1, 3, 5]), cochableImpair),
    { cochables: 3, cochees: 3, etat: 'toutes' });
});

cas('état : une sélection hors de la liste visible ne compte pas', () => {
  const r = P.selectionState([s(1, 'a'), s(3, 'a')], new Set([1, 99]), tout);
  assert.equal(r.cochees, 1);
  assert.equal(r.etat, 'partielle');
});

cas('état : rien de cochable → aucune, case à désactiver', () => {
  const r = P.selectionState([s(2, 'a')], new Set(), cochableImpair);
  assert.deepEqual(r, { cochables: 0, cochees: 0, etat: 'aucune' });
});

cas('basculer : ni toutes cochées → on coche toutes les cochables visibles', () => {
  const r = P.toggleSelection([s(1, 'a'), s(2, 'a'), s(3, 'a')], new Set([7]), cochableImpair);
  assert.deepEqual([...r].sort(), [1, 3, 7]);
});

cas('basculer : toutes cochées → on décoche celles de la liste, pas les autres', () => {
  const r = P.toggleSelection([s(1, 'a'), s(3, 'a')], new Set([1, 3, 7]), cochableImpair);
  assert.deepEqual([...r], [7]);
});

cas('basculer : état partiel → on complète', () => {
  const r = P.toggleSelection([s(1, 'a'), s(3, 'a')], new Set([1]), tout);
  assert.deepEqual([...r].sort(), [1, 3]);
});

cas('basculer : ne modifie pas l’ensemble reçu', () => {
  const avant = new Set([1]);
  P.toggleSelection([s(1, 'a'), s(3, 'a')], avant, tout);
  assert.deepEqual([...avant], [1]);
});

cas('basculer : rien de cochable → sélection inchangée', () => {
  const r = P.toggleSelection([s(2, 'a')], new Set([7]), cochableImpair);
  assert.deepEqual([...r], [7]);
});

cas('basculer un groupe n’atteint pas les autres groupes', () => {
  const gs = P.groupByMachine([s(1, 'a'), s(3, 'b')]);
  const r = P.toggleSelection(gs[0].lignes, new Set(), tout);
  assert.deepEqual([...r], [1]);
});

// -- memory of the folded groups -------------------------------------------------------

cas('plis : lecture tolérante (vide, illisible, mauvais type)', () => {
  assert.deepEqual([...P.readFolds(null)], []);
  assert.deepEqual([...P.readFolds('')], []);
  assert.deepEqual([...P.readFolds('{pas du json')], []);
  assert.deepEqual([...P.readFolds('{"a":1}')], []);
  assert.deepEqual([...P.readFolds('["poste:a", 3, "poste:b"]')], ['poste:a', 'poste:b']);
});

cas('plis : écriture puis lecture rend le même ensemble, ordre stable', () => {
  const t = P.writtenFolds(new Set(['poste:b', 'poste:a']));
  assert.equal(t, '["poste:a","poste:b"]');
  assert.deepEqual([...P.readFolds(t)].sort(), ['poste:a', 'poste:b']);
});

cas('plis : replier ajoute, ouvrir retire, sur une copie', () => {
  const a = new Set(['poste:a']);
  const b = P.withFold(a, 'poste:b', false);
  assert.deepEqual([...b].sort(), ['poste:a', 'poste:b']);
  assert.deepEqual([...a], ['poste:a']);
  assert.deepEqual([...P.withFold(b, 'poste:a', true)], ['poste:b']);
});

cas('plis : un groupe est ouvert par défaut', () => {
  assert.equal(P.isOpen(new Set(), 'poste:a'), true);
  assert.equal(P.isOpen(new Set(['poste:a']), 'poste:a'), false);
});

console.log(`${n - echecs}/${n} cas passent`);
process.exit(echecs ? 1 : 0);
