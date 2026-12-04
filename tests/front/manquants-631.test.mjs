// Pure unit tests: a ticked repository absent from disk — its box (greyed,
// untickable, the reason said), its place in the group, the summary and the label of
// the card, a server that does not say `manquant`, and the 409 `depot_manquant` said
// plainly (machines-pure.js: neither DOM nor network).
//
// COMMAND (from the repository root):
//   node --test tests/front/manquants-631.test.mjs

import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const P = await import(fileURLToPath(new URL(
  '../../sentinel_agora/v2/static/js/machines-pure.js', import.meta.url)));

const depot = (x) => ({ key: 'c:\\sources\\a', path: 'C:\\Sources\\a', name: 'a',
  tools: ['claude-code'], state: 'confirmed', checked: true, under_root: null, declared: true, ...x });
const manquant = (x) => depot({ tools: [], declared: false, missing: true, ...x });

test('case : un manquant reste cochée, décocher le retire, la raison dite', () => {
  const c = P.repoSlot(manquant({ key: 'c:\\sources\\trading', path: 'c:\\sources\\trading', name: 'trading' }), []);
  assert.equal(c.coche, true);
  assert.equal(c.vers, 'excluded');
  assert.equal(c.classe, 'manquant');
  assert.equal(c.etiquette, null);
  assert.equal(c.note, 'absent du disque à la dernière découverte — décocher le retire');
  assert.match(c.aide, /Agora refuse d’y lancer/);
  assert.match(c.aide, /il revient s’il réapparaît/);
});

test('case : sans `manquant` (serveur d’avant), l’affichage d’avant', () => {
  const c = P.repoSlot(depot({ tools: [], declared: false }), []);
  assert.equal(c.classe, 'exclu');
  assert.deepEqual(c.etiquette, ['plus déclaré', 'faint']);
  const f = P.repoSlot(manquant({ missing: false }), []);
  assert.equal(f.classe, 'exclu');
  assert.deepEqual(f.etiquette, ['plus déclaré', 'faint']);
});

test('groupe : un manquant garde sa place par nom, un plus déclaré reste en fin', () => {
  const racines = [{ path: 'C:\\Sources', state: 'confirmed' }];
  const g = P.repoGroups([
    depot({ key: 'c:\\sources\\zeta', name: 'zeta' }),
    manquant({ key: 'c:\\sources\\beta', path: 'c:\\sources\\beta', name: 'beta' }),
    depot({ key: 'c:\\sources\\alpha', name: 'alpha' }),
    depot({ key: 'c:\\sources\\gamma', name: 'gamma', tools: [], declared: false, state: 'excluded', checked: false }),
  ], racines);
  assert.equal(g.length, 1);
  assert.deepEqual(g[0].depots.map((d) => d.name), ['alpha', 'beta', 'zeta', 'gamma']);
});

test('carte : « 6 absents du disque », rien sans manquant ni champ', () => {
  assert.equal(P.missingTag(6), '6 absents du disque');
  assert.equal(P.missingTag(1), '1 absent du disque');
  assert.equal(P.missingTag(0), null);
  assert.equal(P.missingTag(undefined), null);
});

const err = (body, status = 409) => ({ status, body });
const WHY = 'Lancement refusé : le dépôt c:\\sources\\trading est coché sur alien mais absent de la dernière '
  + 'découverte du poste (effacé ou déplacé ?) : il n\'est plus offert au lancement. Sa case est gardée : '
  + 'il revient s\'il réapparaît.';

test('409 depot_manquant : par le dépôt choisi, en clair, sans point d’interrogation', () => {
  const t = P.missingRefusal(err({ error: 'depot_manquant', why: WHY }), { machine: 'alien', repository: 'trading' });
  assert.equal(t, 'Le projet « trading » n’est plus sur le disque de alien : choisir un autre projet. '
    + 'Sa case reste cochée dans Projets ; il reviendra s’il réapparaît.');
  assert.doesNotMatch(t, /\?/);
});

test('409 depot_manquant : par un dossier, sinon la clé du message, sinon « Ce dépôt »', () => {
  assert.match(P.missingRefusal(err({ error: 'depot_manquant', why: WHY }), { machine: 'alien', folder: 'C:\\Sources\\trading\\src' }),
    /^Le projet du dossier C:\\Sources\\trading\\src n’est plus sur le disque de alien : /);
  assert.match(P.missingRefusal(err({ error: 'depot_manquant', why: WHY }), null),
    /^Le projet c:\\sources\\trading n’est plus sur le disque : /);
  assert.match(P.missingRefusal(err({ error: 'depot_manquant' }), {}), /^Ce projet n’est plus sur le disque : /);
});

test('409 depot_manquant : tout autre refus rend null', () => {
  assert.equal(P.missingRefusal(err({ error: 'repository_needs_approval', machine: 'alien', key: 'x' }), {}), null);
  assert.equal(P.missingRefusal(err({ error: 'depot_manquant' }, 400), {}), null);
  assert.equal(P.missingRefusal(null, {}), null);
  assert.equal(P.missingRefusal({ status: 409 }, {}), null);
});
