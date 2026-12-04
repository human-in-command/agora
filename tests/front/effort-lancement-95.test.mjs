// the effort at spawn in the New session window — the pure logic of
// machines-pure.js: which field per tool (select for claude-code, free field for
// zcode, nothing for cursor), the options, the prefill with Agora's default, and
// what the body of POST …/lancer carries. Neither DOM nor network.
//
// COMMAND (from the repository root):
//   node tests/front/effort-lancement-95.test.mjs

import assert from 'node:assert/strict';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

const P = await import(fileURLToPath(new URL(
  '../../sentinel_agora/v2/static/js/machines-pure.js', import.meta.url)));

const CLAUDE = { tool: 'claude-code', efforts: ['low', 'medium', 'high', 'xhigh', 'max'],
  default_effort: 'medium' };
const ZCODE = { tool: 'zcode', efforts: null, default_effort: 'high' };
const CURSOR = { tool: 'cursor-agent', efforts: [], default_effort: null };

// -- champEffort: which field per tool --------------------------------------------------

test('champEffort : claude-code, un select des niveaux, le défaut d’Agora préposé', () => {
  const c = P.effortField(CLAUDE);
  assert.deepEqual(c, { genre: 'liste', options: ['low', 'medium', 'high', 'xhigh', 'max'],
    defaut: 'medium' });
});

test('champEffort : zcode, un champ libre prérempli du défaut', () => {
  assert.deepEqual(P.effortField(ZCODE), { genre: 'libre', defaut: 'high' });
});

test('champEffort : cursor (et un serveur d’avant), pas de champ', () => {
  assert.equal(P.effortField(CURSOR), null);
  assert.equal(P.effortField({}), null);
  assert.equal(P.effortField(null), null);
});

test('champEffort : sans défaut d’Agora, la valeur préposée reste le défaut de l’outil', () => {
  const c = P.effortField({ tool: 'claude-code',
    efforts: ['low', 'medium', 'high', 'xhigh', 'max'], default_effort: null });
  assert.equal(c.defaut, '');
  assert.deepEqual(P.effortField({ tool: 'zcode', efforts: null, default_effort: null }),
    { genre: 'libre', defaut: '' });
});

test('champEffort : un défaut hors des niveaux servis ne prépose rien', () => {
  const c = P.effortField({ tool: 'claude-code', efforts: ['low', 'high'],
    default_effort: '  medium ' });
  assert.deepEqual(c, { genre: 'liste', options: ['low', 'high'], defaut: '' });
});

test('champEffort : les niveaux et défauts mal formés sont écartés, pas servis', () => {
  // The server's form (`RE_RAISONNEMENT`): a "two words" level, empty or with a
  // character outside the dialect, offers nothing — no field.
  assert.equal(P.effortField({ tool: 'claude-code', efforts: ['deux mots', '', 'high!'],
    default_effort: 'high' }), null);
  const z = P.effortField({ tool: 'zcode', efforts: null, default_effort: ' pas bien ' });
  assert.deepEqual(z, { genre: 'libre', defaut: '' });
  assert.deepEqual(P.effortField({ tool: 'zcode', efforts: null, default_effort: 'high_2-x' }),
    { genre: 'libre', defaut: 'high_2-x' });
});

// -- effortCorps: what POST …/lancer carries ---------------------------------------------

test('effortCorps : la valeur posée part, vide ou blanc rien (le défaut s’applique)', () => {
  assert.deepEqual(P.bodyEffort('high'), { reasoning: 'high' });
  assert.deepEqual(P.bodyEffort('  xhigh '), { reasoning: 'xhigh' });
  assert.deepEqual(P.bodyEffort(''), {});
  assert.deepEqual(P.bodyEffort('   '), {});
  assert.deepEqual(P.bodyEffort(null), {});
  assert.deepEqual(P.bodyEffort(undefined), {});
});

test('effortCorps : une valeur mal formée part telle quelle — le serveur la refuse', () => {
  assert.deepEqual(P.bodyEffort('deux mots'), { reasoning: 'deux mots' });
});

test('effortCorps : rogné à la longueur que le serveur accepte (40)', () => {
  assert.deepEqual(P.bodyEffort('x'.repeat(41)), { reasoning: 'x'.repeat(40) });
  assert.deepEqual(P.bodyEffort('x'.repeat(40)), { reasoning: 'x'.repeat(40) });
  assert.equal(P.EFFORT_MAX, 40);
});
