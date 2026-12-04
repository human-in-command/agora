// the interface knows the `codex` tool everywhere a tool is hardcoded — label,
// family (reason of the effort), icon and account of the scene, provider of the
// plan tile.
import assert from 'node:assert/strict';
import { test } from 'node:test';

const base = '../../sentinel_agora/v2/static/js/';
const R = await import(new URL(`${base}network-pure.js`, import.meta.url));
const A = await import(new URL(`${base}activity-pure.js`, import.meta.url));
const G = await import(new URL(`${base}session-actions-pure.js`, import.meta.url));
const F = await import(new URL(`${base}plan-metering.js`, import.meta.url));

test('scène : codex a son icône et son compte OpenAI', () => {
  assert.equal(R.toolOf('codex'), 'codex');
  assert.equal(R.accountOf('codex', 'gpt-6.1-sol'), 'openai');
  assert.equal(R.accountOf('codex', null), 'openai');
  // a GLM model always wins (the existing rule)
  assert.equal(R.accountOf('codex', 'glm-5.3'), 'glm');
});

test('libellé : « Codex »', () => {
  assert.equal(A.shortTool('codex'), 'Codex');
});

test('effort à chaud : codex le pose au lancement, comme claude-code', () => {
  assert.equal(G.noHotEffortCause('codex'),
    'l’effort d’une session codex se pose à son lancement ; la relève le reprend tel quel');
  assert.equal(G.noHotEffortCause('claude-code'),
    'l’effort d’une session claude-code se pose à son lancement ; la relève le reprend tel quel');
  assert.equal(G.noHotEffortCause('cursor-agent'), 'le niveau tient au modèle choisi au lancement');
});

test('forfaits : les jetons de codex vont au fournisseur openai', () => {
  const t0 = '2026-11-12T10:00:00Z';
  const hist = { start: t0, step_min: 60, sessions: [
    { id: 1, tool: 'codex', slices: [{ start: t0, input: 40, output: 2 }] },
    { id: 2, tool: 'claude-code', slices: [{ start: t0, input: 1, output: 1 }] },
  ] };
  const conso = F.tokensByProvider(hist, 2);
  assert.deepEqual(conso.get('openai'), [42, 0]);
  assert.deepEqual(conso.get('anthropic'), [2, 0]);
});
