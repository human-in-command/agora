// Pure unit tests: approval per repository — the tick box of a repository (approved
// by its box or by its root, unticked, no longer declared), the "trust new
// repositories" option of a root, the repositories filed under their root, the
// folded summary, the 409 `depot_a_approuver` recognized, the folder chosen in the
// browser judged like the server does (machines-pure.js: neither DOM nor network).
//
// COMMAND (from the repository root):
//   node --test tests/front/depots-576.test.mjs

import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const P = await import(fileURLToPath(new URL(
  '../../web/js/machines-pure.js', import.meta.url)));

const depot = (x) => ({ key: '/home/u/src/a', path: '/home/u/src/a', name: 'a',
  tools: ['claude-code'], state: 'detected', checked: false, under_root: null, declared: true, ...x });

test('sous une racine : par composants, la plus profonde, sans casse sous Windows', () => {
  assert.equal(P.underRoot('/home/u/src/a', ['/home/u', '/home/u/src']), '/home/u/src');
  assert.equal(P.underRoot('/home/ab', ['/home/a']), null);
  assert.equal(P.underRoot('/home/a', ['/home/a/']), '/home/a/');
  assert.equal(P.underRoot('c:\\sources\\x', ['C:\\Sources']), 'C:\\Sources');
  assert.equal(P.underRoot('C:/Sources/x', ['c:\\sources']), 'c:\\sources');
  assert.equal(P.underRoot('', ['/']), null);
});

test('case : approuvé par la racine — cochée, la racine dite, décocher l’exclut', () => {
  const c = P.repoSlot(depot({ checked: true, under_root: '/home/u/src' }), ['/home/u/src']);
  assert.equal(c.coche, true);
  assert.equal(c.vers, 'excluded');
  assert.equal(c.etiquette, null);
  assert.equal(c.note, 'approuvé par la racine /home/u/src — décocher l’exclut');
  assert.match(c.aide, /la racine ne l’approuve plus/);
  assert.equal(c.classe, '');
});

test('case : cochée pour elle-même — pas de note, décocher la retire', () => {
  const c = P.repoSlot(depot({ state: 'confirmed', checked: true }), []);
  assert.deepEqual([c.coche, c.vers, c.note, c.etiquette], [true, 'excluded', null, null]);
});

test('case : à approuver — décochée, étiquette, ligne marquée', () => {
  const c = P.repoSlot(depot(), []);
  assert.deepEqual([c.coche, c.vers, c.classe], [false, 'confirmed', 'a-confirmer']);
  assert.deepEqual(c.etiquette, ['à approuver', 'nonoff']);
  assert.match(c.aide, /on te demandera/);
});

test('case : décochée sous une racine de confiance — l’exclusion dite', () => {
  const c = P.repoSlot(depot({ state: 'excluded' }), ['/home/u/src']);
  assert.deepEqual(c.etiquette, ['décoché', 'faint']);
  assert.equal(c.note, 'exclu de la confiance de la racine /home/u/src');
  assert.equal(c.classe, 'exclu');
  assert.equal(c.vers, 'confirmed');
  assert.equal(P.repoSlot(depot({ state: 'excluded' }), []).note, null);
});

test('case : plus déclaré — marqué, reste décochable', () => {
  const c = P.repoSlot(depot({ state: 'confirmed', checked: true, declared: false, tools: [] }), []);
  assert.deepEqual(c.etiquette, ['plus déclaré', 'faint']);
  assert.equal(c.vers, 'excluded');
  assert.equal(c.classe, 'exclu');
  assert.match(c.aide, /ne le déclare plus/);
});

test('racines de confiance et option : seulement une racine confirmée', () => {
  const rs = [{ path: '/a', state: 'confirmed', trust_new: true },
    { path: '/b', state: 'detected', trust_new: true },
    { path: '/c', state: 'confirmed', trust_new: false }];
  assert.deepEqual(P.trustedRoots(rs), ['/a']);
  assert.equal(P.rootOption(rs[1]), null);
  const o = P.rootOption(rs[0]);
  assert.deepEqual([o.coche, o.vers, o.libelle], [true, 'excluded', 'Faire confiance aux nouveaux projets']);
  assert.match(o.note, /décocher un projet l’exclut/);
  assert.deepEqual([P.rootOption(rs[2]).coche, P.rootOption(rs[2]).vers, P.rootOption(rs[2]).note],
    [false, 'confirmed', null]);
});

test('groupes : sous leur racine, déclarés d’abord puis par nom, hors racine à la fin', () => {
  const rs = [{ path: '/home/u', state: 'confirmed' }, { path: '/srv', state: 'detected' },
    { path: '/vide', state: 'confirmed' }, { path: '/rien', state: 'excluded' }];
  const ds = [depot({ key: '/home/u/zeta', name: 'zeta' }), depot({ key: '/home/u/Alpha', name: 'Alpha' }),
    depot({ key: '/home/u/beta', name: 'beta', declared: false }), depot({ key: '/opt/x', name: 'x' }),
    depot({ key: '/srv/y', name: 'y' })];
  const g = P.repoGroups(ds, rs);
  assert.deepEqual(g.map((x) => x.racine && x.racine.path), ['/home/u', '/srv', '/vide', null]);
  assert.deepEqual(g[0].depots.map((d) => d.name), ['Alpha', 'zeta', 'beta']);
  assert.deepEqual(g[2].depots, []);
  assert.deepEqual(g[3].depots.map((d) => d.name), ['x']);
});

test('409 depot_a_approuver reconnue ; tout autre refus, non', () => {
  const body = { error: 'repository_needs_approval', why: '…', what_to_do: '…', machine_id: 7, machine: 'poste-a',
    tool: 'claude-code', repository: 'a', key: '/home/u/src/a', path: '/home/u/src/a' };
  assert.deepEqual(P.approvalRequested({ status: 409, body }),
    { machine_id: 7, machine: 'poste-a', tool: 'claude-code', repository: 'a', key: '/home/u/src/a', path: '/home/u/src/a' });
  assert.equal(P.approvalRequested({ status: 403, body: { ...body, error: 'depot_non_approuve' } }), null);
  assert.equal(P.approvalRequested({ status: 409, body: { error: 'conflit' } }), null);
  assert.equal(P.approvalRequested({ status: 409, body: { error: 'repository_needs_approval' } }), null);
  assert.equal(P.approvalRequested(null), null);
  assert.deepEqual(P.approvalBody(P.approvalRequested({ status: 409, body })),
    { machine_id: 7, kind: 'repository', key: '/home/u/src/a', state: 'confirmed' });
});

test('dossier choisi : jugé par le dépôt déclaré qui le contient, sinon par le poste', () => {
  const details = [{ name: 'a', path: '/home/u/src/a', to_approve: false },
    { name: 'b', path: '/home/u/src/b', to_approve: true }];
  // A subfolder of an approved repository: nothing to ask, even if the machine says so.
  assert.equal(P.folderApproval('/home/u/src/a/docs', details, { to_approve: true, repository: false }), false);
  assert.equal(P.folderApproval('/home/u/src/b', details, { to_approve: false, repository: true }), true);
  assert.equal(P.folderApproval('/home/u/neuf', details, { to_approve: true, repository: true }), true);
  assert.equal(P.folderApproval('/home/u/notes', details, { to_approve: true, repository: false }), null);
});

test('sous une racine, les dépôts à approuver en tête, puis les approuvés (plus déclarés en fin)', () => {
  const rs = [{ path: '/home/u', state: 'confirmed' }];
  const ds = [depot({ key: '/home/u/a', name: 'a', checked: true }), depot({ key: '/home/u/z', name: 'z' }),
    depot({ key: '/home/u/b', name: 'b', checked: true, declared: false }), depot({ key: '/home/u/d', name: 'd' }),
    depot({ key: '/home/u/c', name: 'c', checked: true })];
  const [g] = P.repoGroups(ds, rs);
  assert.deepEqual(g.aApprouver.map((d) => d.name), ['d', 'z']);
  assert.deepEqual(g.approuves.map((d) => d.name), ['a', 'c', 'b']);
  assert.deepEqual(g.depots.map((d) => d.name), ['d', 'z', 'a', 'c', 'b']);
});

test('tout approuvé, rien en tête', () => {
  const [g] = P.repoGroups([depot({ key: '/s/a', name: 'a', checked: true })], [{ path: '/s', state: 'confirmed' }]);
  assert.deepEqual([g.aApprouver.length, g.approuves.length], [0, 1]);
});

test('ZDR toggle: required by default, toggles cleanly to excluded and back', () => {
  const def = P.repoZdrToggle(depot({ name: 'client-app' }));
  assert.equal(def.required, true);
  assert.equal(def.to, 'excluded');
  assert.equal(def.label, 'ZDR exigé');
  assert.equal(def.cssClass, 'dp-zdr required');
  assert.match(def.ariaLabel, /client-app/);

  const req = P.repoZdrToggle(depot({ name: 'client-app', zdr_required: true }));
  assert.equal(req.required, true);
  assert.equal(req.to, 'excluded');

  const exempt = P.repoZdrToggle(depot({ name: 'personal-app', zdr_required: false }));
  assert.equal(exempt.required, false);
  assert.equal(exempt.to, 'confirmed');
  assert.equal(exempt.label, 'ZDR non exigé');
  assert.equal(exempt.cssClass, 'dp-zdr exempt');
  assert.match(exempt.ariaLabel, /personal-app/);
});
