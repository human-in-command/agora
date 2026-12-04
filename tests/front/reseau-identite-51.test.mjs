// the identity of a session in the scene — tool, account, machine, model.
import assert from 'node:assert/strict';

const R = await import(new URL('../../sentinel_agora/v2/static/js/network-pure.js', import.meta.url));

let n = 0, echecs = 0;
function cas(nom, f) {
  n += 1;
  try { f(); } catch (e) { echecs += 1; console.log(`# ÉCHEC : ${nom}\n#   ${e.message.split('\n')[0]}`); }
}

cas('l’outil : Claude Code, Cursor, ZCode, Codex, sinon autre', () => {
  assert.equal(R.toolOf('claude-code'), 'claude');
  assert.equal(R.toolOf('claude-desktop'), 'claude');
  assert.equal(R.toolOf('cursor-agent'), 'cursor');
  assert.equal(R.toolOf('cursor-ide'), 'cursor');
  assert.equal(R.toolOf('zcode'), 'zcode');
  assert.equal(R.toolOf('codex'), 'codex');
  assert.equal(R.toolOf('humain'), 'autre');
  assert.equal(R.toolOf(undefined), 'autre');
});

cas('le compte suit l’outil, un modèle GLM l’emporte', () => {
  assert.equal(R.accountOf('claude-code', 'claude-opus-5-5'), 'claude');
  assert.equal(R.accountOf('zcode', 'GLM-5.3-Flash'), 'glm');
  assert.equal(R.accountOf('claude-code', 'glm-5.3'), 'glm');
  assert.equal(R.accountOf('cursor-agent', 'claude-sonnet-5-5'), 'groupe');
  assert.equal(R.accountOf('autre', null), 'autre');
});

cas('la machine : après le dernier @ du handle', () => {
  assert.equal(R.machineOf('agora-claude@sentinel'), 'sentinel');
  assert.equal(R.machineOf('x@y@nomade'), 'nomade');
  assert.equal(R.machineOf('without-machine'), '');
  assert.equal(R.machineOf('fin@'), '');
});

cas('les tokens d’une carte : une tranche par 5 min, les omises à zéro', () => {
  const hist = { start: '2026-10-19T19:00:00Z', step_min: 5, sessions: [
    { id: 7, slices: [{ start: '2026-10-19T19:00:00Z', output: 100 }, { start: '2026-10-19T19:55:00Z', output: 40 },
      { start: '2026-10-19T20:05:00Z', output: 9 }] }] };
  const s = R.tokenSeries(hist, 12).get(7);
  assert.equal(s.length, 12);
  assert.deepEqual([s[0], s[1], s[11]], [100, 0, 40]);   // the slot outside the window is ignored
  assert.equal(R.tokenSeries(null).size, 0);
});

cas('le tracé de la courbe : à l’échelle de son maximum, rien sans donnée', () => {
  const t = R.curvePath([0, 5, 10], 40, 12);
  assert.equal(t.ligne, 'M0,11L20,6L40,1');
  assert.deepEqual(t.fin, [40, 1]);
  assert.equal(R.curvePath([0, 0, 0], 40, 12), null);
  assert.equal(R.curvePath([3], 40, 12), null);
});

console.log(`${n - echecs}/${n} cas verts`);
process.exit(echecs ? 1 : 0);
