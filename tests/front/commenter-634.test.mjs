// Pure unit tests: commenting a document along the text — the anchor drawn from a
// selection (rendered text, context before and after), the passage found again in
// the rendered text, the remarks on the same passage gathered in one card, the
// margin without overlap, the number of remarks per heading and what the agent
// reads back.
//
// COMMAND (from the repository root):
//   node --test tests/front/commenter-634.test.mjs

import test from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const T = await import(fileURLToPath(new URL('../../sentinel_agora/v2/static/js/decks-pure.js', import.meta.url)));

test('le texte rendu : les segments bout à bout, une espace entre deux blocs qui se touchent', () => {
  const m = T.segmentsText([{ t: 'Titre', saut: true }, { t: 'Un ', saut: true }, { t: 'mot', saut: false }, { t: 'a', saut: true }, { t: 'b', saut: true }]);
  assert.equal(m.texte, 'Titre Un mot a b');
  assert.deepEqual(m.debuts, [0, 6, 9, 13, 15]);
  // a space already there is not doubled
  assert.equal(T.segmentsText([{ t: 'a\n', saut: true }, { t: 'b', saut: true }]).texte, 'a\nb');
});

test('l’ancre d’une sélection : la citation aux espaces resserrées, quelques mots autour', () => {
  const texte = 'Remesuré ce matin.  La base   d’Agora\nn’est copiée nulle part : c’est le seul point.';
  const d = texte.indexOf('La base');
  const f = texte.indexOf(' : c’est');
  const a = T.anchorOf(texte, d, f, 12);
  assert.equal(a.quote, 'La base d’Agora n’est copiée nulle part');
  assert.equal(a.before, 'é ce matin. ');
  assert.equal(a.after, ' : c’est le ');
  assert.ok(a.before.length <= 12 && a.after.length <= 12);
  assert.equal(T.anchorOf(texte, 3, 3), null);
  assert.equal(T.anchorOf('a    b', 1, 5), null, 'que des espaces : pas de citation');
});

test('le contexte suit le contrat : 120 caractères au plus de chaque côté', () => {
  const long = 'x'.repeat(400);
  const a = T.anchorOf(`${long}PASSAGE${long}`, 400, 407);
  assert.equal(a.quote, 'PASSAGE');
  assert.ok(a.before.length <= 120 && a.after.length <= 120);
  assert.equal(a.before.length, T.CONTEXT);
});

test('le passage retrouvé, espaces ignorées ; l’occurrence que le contexte désigne', () => {
  const texte = 'Aucune copie ici. Puis Agora :\n  Aucune   copie là-bas.';
  const p = T.situate(texte, { quote: 'Aucune copie', before: 'Puis Agora : ', after: ' là' });
  assert.equal(texte.slice(p.debut, p.fin), 'Aucune   copie');
  const q = T.situate(texte, { quote: 'Aucune copie', before: '', after: '' });
  assert.equal(q.debut, 0, 'sans contexte : la première');
  assert.equal(T.situate(texte, { quote: 'introuvable' }), null);
  assert.equal(T.situate(texte, null), null);
  assert.equal(T.situate(texte, { quote: '   ' }), null);
});

test('un passage modifié se repère par son contexte encore là, sinon rien', () => {
  const texte = 'Les services. Jellyfin : copié le dimanche. Forge locale.';
  const a = T.locate(texte, { quote: 'gardé sur le disque système', before: 'Les services. ', after: '' });
  assert.equal(a, texte.indexOf('Jellyfin'));
  const b = T.locate(texte, { quote: 'x', before: 'disparu depuis', after: 'Forge locale' });
  assert.equal(b, texte.indexOf('Forge'));
  assert.equal(T.locate(texte, { quote: 'x', before: 'rien', after: '' }), null, 'un contexte trop court ne repère pas');
  assert.equal(T.locate(texte, { quote: 'x', before: '', after: '' }), null);
});

const clara = { handle: 'clara@agora', name: 'clara', agent_type: 'human' };
const agent = { handle: 'sc@sentinel', name: 'sc', agent_type: 'claude-code', session_code: 'kibat', session_role: 'Lot 634' };
const R = (id, block, anchor, author = clara, etat = 'intact') => ({ id, block, body: `r${id}`, author, created_at: '2026-10-10T12:00:00Z',
  anchor, anchor_version: anchor ? 2 : null, anchor_state: anchor ? etat : null });

test('une remarque de la liste garde son ancre, son état et sa version (rien de plus sans ancre)', () => {
  const v = T.remarkList({ id: 5, block_id: 7, body: 't', by: clara, at: 'x', anchor: { quote: 'c', before: '', after: '' }, anchor_version: 3, anchor_state: 'modified' });
  assert.deepEqual([v.block, v.anchor.quote, v.anchor_version, v.anchor_state], [7, 'c', 3, 'modified']);
  const w = T.remarkList({ id: 6, block: null, body: 't', anchor: null, anchor_state: null });
  assert.equal('anchor' in w || 'anchor_state' in w || 'anchor_version' in w, false);
});

test('les remarques d’un même passage forment une carte ; globales et remarques de bloc, une chacune', () => {
  const fils = T.remarkThreads([
    R(1, null, null), R(2, 9, { quote: 'La base  d’Agora', before: 'x', after: 'y' }),
    R(3, 9, null), R(4, 9, { quote: 'La base d’Agora' }, agent), R(5, 8, { quote: 'La base d’Agora' }),
    R(6, null, null), R(7, 9, { quote: 'autre' }, clara, 'modified'),
  ]);
  assert.deepEqual(fils.map((f) => [f.genre, f.remarques.map((r) => r.id)]),
    [['global', [1]], ['passage', [2, 4]], ['bloc', [3]], ['passage', [5]], ['global', [6]], ['passage', [7]]]);
  const p = fils[1];
  assert.equal(p.bloc, 9);
  assert.deepEqual(p.ancre, { quote: 'La base  d’Agora', before: 'x', after: 'y' }, 'l’ancre de la première');
  assert.equal(p.etat, 'intact');
  assert.equal(fils[5].etat, 'modified');
  assert.notEqual(fils[1].cle, fils[3].cle, 'même citation, autre bloc : deux cartes');
});

test('un passage est modifié seulement si toutes ses remarques le disent', () => {
  const [f] = T.remarkThreads([R(1, 9, { quote: 'c' }, clara, 'modified'), R(2, 9, { quote: 'c' }, agent, 'found')]);
  assert.equal(f.etat, 'found');
  assert.equal(f.version, 2);
});

test('répondre sur un passage reprend son ancre ; une remarque sans ancre n’en porte pas', () => {
  assert.deepEqual(T.remarkBody('  ok  ', { quote: 'c', before: 'a', after: '' }), { body: 'ok', anchor: { quote: 'c', before: 'a', after: '' } });
  assert.deepEqual(T.remarkBody('ok', null), { body: 'ok' });
  assert.deepEqual(T.remarkBody('ok', { quote: 'c' }), { body: 'ok', anchor: { quote: 'c', before: '', after: '' } });
});

test('une citation de plus de 1 000 caractères se dit et ne part pas', () => {
  assert.equal(T.quoteTooLong({ quote: 'x'.repeat(1000) }), false);
  assert.equal(T.quoteTooLong({ quote: 'x'.repeat(1001) }), true);
  assert.match(T.tooLongLabel(), /1 000 caractères au plus/);
});

test('la marge : chaque carte en face de son passage, sans chevauchement, globales en tête', () => {
  const tops = T.placeMargin([
    { y: 300, h: 100 }, { y: 0, h: 80, glob: true }, { y: 320, h: 50 }, { y: 900, h: 40 },
  ], 50, 10);
  assert.deepEqual(tops, [300, 50, 410, 900]);
});

test('la carte choisie est exactement en face ; les autres montent au-dessus', () => {
  assert.deepEqual(T.placeMargin([{ y: 300, h: 100 }, { y: 350, h: 60 }, { y: 360, h: 50, actif: true }], 20, 10), [180, 290, 360]);
  // without room above the floor, the stack starts again from the floor and goes down
  assert.deepEqual(T.placeMargin([{ y: 100, h: 100 }, { y: 150, h: 60 }, { y: 160, h: 50, actif: true }], 20, 10), [20, 150, 220]);
  // an input opened in the chosen card, it stays opposite; only the top card is overlapped
  assert.deepEqual(T.placeMargin([{ y: 100, h: 100 }, { y: 150, h: 60 }, { y: 160, h: 50, actif: true }], 20, 10, true), [20, 90, 160]);
});

test('jamais au-dessus du plancher (l’en-tête collé de la marge)', () => {
  assert.deepEqual(T.placeMargin([{ y: -40, h: 30 }], 44, 10), [44]);
  assert.deepEqual(T.placeMargin([], 44, 10), []);
});

test('le nombre de remarques sous chaque titre du texte', () => {
  assert.deepEqual(T.remarksByTitle([0, 100, 250], [{ pos: 10, n: 2 }, { pos: 120, n: 1 }, { pos: 99, n: 1 }, { pos: 900, n: 3 }]), [3, 1, 3]);
  assert.deepEqual(T.remarksByTitle([50, 100], [{ pos: 5, n: 1 }]), [1, 0], 'avant le premier titre : sous le premier');
  assert.deepEqual(T.remarksByTitle([], [{ pos: 5, n: 1 }]), []);
});

test('ce que l’agent relit : la ligne de agora travail lire, la citation, le texte', () => {
  const maintenant = new Date('2026-10-10T15:00:00Z');
  const r = R(12, 9, { quote: 'La base d’Agora' }, clara);
  assert.deepEqual(T.agentView(r, maintenant), ['── remarque #12 · clara@agora · 14:00', 'sur « La base d’Agora »', 'r12']);
  const m = { ...R(13, 9, { quote: 'vieux' }, agent, 'modified'), created_at: '2026-10-09T08:05:00Z' };
  assert.deepEqual(T.agentView(m, maintenant), ['── remarque #13 · sc@sentinel « Lot 634 » · 09/10 10:05', 'sur « vieux » · passage modifié', 'r13']);
  assert.deepEqual(T.agentView(R(14, null, null), maintenant), ['── remarque #14 · clara@agora · 14:00', 'r14']);
});

test('l’en-tête d’une carte de passage modifié dit depuis quelle version', () => {
  assert.equal(T.modifiedLabel(3), 'depuis la version 3');
  assert.equal(T.modifiedLabel(null), '');
  assert.equal(T.messagesLabel(1), '1 message');
  assert.equal(T.messagesLabel(3), '3 messages');
});

test('« Résolue » : la liste garde resolue_le et resolue_par quand le serveur les donne (v67), rien sinon', () => {
  const v = T.remarkList({ id: 5, block: 7, body: 't', resolved_at: '2026-10-10T14:00:00Z', resolved_by: 'clara' });
  assert.deepEqual([v.resolved_at, v.resolved_by], ['2026-10-10T14:00:00Z', 'clara']);
  const o = T.remarkList({ id: 6, block: 7, body: 't', resolved_at: null, resolved_by: null });
  assert.deepEqual(['resolved_at' in o, o.resolved_at, o.resolved_by], [true, null, null]);
  assert.equal('resolved_at' in T.remarkList({ id: 7, block: 7, body: 't' }), false);
});

test('« Résolue » : une carte l’est quand toutes ses remarques le sont ; sans le champ, elle ne se résout pas', () => {
  const a = { ...R(1, 9, { quote: 'x' }, clara), resolved_at: '2026-10-10T10:00:00Z', resolved_by: 'clara' };
  const b = { ...R(2, 9, { quote: 'x' }, agent), resolved_at: null, resolved_by: null };
  const [f] = T.remarkThreads([a, b]);
  assert.deepEqual([f.resoluble, f.resolue], [true, false]);
  assert.deepEqual(T.toResolve(f.remarques, 'resolve'), [2], 'une à une, sans celles déjà résolues');
  assert.deepEqual(T.toResolve(f.remarques, 'reopen'), [1]);
  const b2 = { ...b, resolved_at: '2026-10-10T12:00:00Z', resolved_by: 'sc@sentinel' };
  const [g] = T.remarkThreads([a, b2]);
  assert.deepEqual([g.resolue, g.resolue_par, g.resolue_le], [true, 'sc@sentinel', '2026-10-10T12:00:00Z'], 'par qui : la plus récente');
  const [s] = T.remarkThreads([R(3, null, null)]);
  assert.deepEqual([s.resoluble, s.resolue], [false, false], 'un serveur sans v67 : pas de « Résoudre »');
  assert.deepEqual(T.toResolve(s.remarques, 'resolve'), []);
});

test('« Résolue » : le chemin du geste, la ligne repliée, ce que l’agent relit', () => {
  assert.equal(T.resolutionPath(98, 41, 'resolve'), '/api/v3/ui/threads/98/remarks/41/resolve');
  assert.equal(T.resolutionPath(98, 41, 'reopen'), '/api/v3/ui/threads/98/remarks/41/reopen');
  assert.equal(T.resolvedLabel('clara', 'il y a 2 min'), 'Résolue par clara · il y a 2 min');
  assert.equal(T.resolvedLabel(null, ''), 'Résolue');
  const r = { ...R(12, 9, { quote: 'La base d’Agora' }, clara), resolved_at: '2026-10-10T14:00:00Z' };
  assert.equal(T.agentView(r, new Date('2026-10-10T15:00:00Z'))[0], '── remarque #12 · clara@agora · 14:00 (résolue)');
});
