// GH #955: the machine pill and the provider badge of a Network session become two name
// bands: the machine as a plinth below the head, the subscription as a lintel above it —
// always the subscription, never the model. Decisions and geometry here are measured, not
// read off a rendering.
// COMMAND: node --test tests/front/reseau-bandeaux-955.test.mjs
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';

const STATIC = fileURLToPath(new URL('../../web/', import.meta.url));
const {
  BANDS, bandsOf, bandTint, farProfile, fitName, linterProfile, plinthProfile, subscriptionOf,
} = await import(STATIC + 'js/network-bands-pure.js');

test('a single-vendor tool on its own subscription keeps no lintel', () => {
  for (const tool of ['claude-code', 'codex', 'gemini', 'zcode']) {
    assert.equal(subscriptionOf({}, tool), null, tool);
  }
  assert.equal(subscriptionOf({ provider: 'anthropic' }, 'claude-code'), null);
  assert.equal(subscriptionOf({ provider: 'openai' }, 'codex'), null);
  assert.equal(subscriptionOf({ provider: 'google' }, 'gemini'), null);
  assert.equal(subscriptionOf({ provider: 'zai' }, 'zcode'), null);
  assert.equal(subscriptionOf({ provider: 'cursor' }, 'cursor-ide'), null);
  assert.equal(subscriptionOf({}, 'cursor'), null, 'through its family, the plain id');
  assert.equal(subscriptionOf({}, 'claude-desktop'), null, 'the desktop app says it too');
});

test('the same subscription behind another tool keeps its band', () => {
  assert.deepEqual(subscriptionOf({ provider: 'anthropic' }, 'opencode'), { text: 'Claude', tint: 'depot-1' });
  assert.deepEqual(subscriptionOf({ provider: 'anthropic' }, 'vibe'), { text: 'Claude', tint: 'depot-1' });
});

test('always the subscription, never the model: Vibe on GLM says Mistral', () => {
  const mistral = { text: 'Mistral', tint: 'depot-10' };
  assert.deepEqual(subscriptionOf({ provider: 'mistral', model: 'zai-glm-5-3' }, 'vibe'), mistral);
  assert.deepEqual(subscriptionOf({ model: 'zai-glm-5-3' }, 'vibe'), mistral, 'no account: its own');
  assert.deepEqual(subscriptionOf({}, 'vibe'), mistral);
});

test('OpenCode: the account it runs on, "?" when none is known', () => {
  assert.deepEqual(subscriptionOf({ provider: 'openrouter' }, 'opencode'), { text: 'OpenRouter', tint: 'depot-4' });
  assert.deepEqual(subscriptionOf({ provider: 'kilo' }, 'opencode'), { text: 'Kilo Gateway', tint: 'depot-9' });
  assert.deepEqual(subscriptionOf({ provider: 'opencode' }, 'opencode'), { text: 'OpenCode Zen', tint: 'depot-2' });
  assert.deepEqual(subscriptionOf({ provider: 'zai' }, 'opencode'), { text: 'GLM', tint: 'depot-0' });
  assert.deepEqual(subscriptionOf({ provider: 'deepseek' }, 'opencode'), { text: 'DeepSeek', tint: 'depot-5' });
  assert.deepEqual(subscriptionOf({}, 'opencode'), { text: '?', tint: 'compte-autre' }, 'never a guess');
});

test('a local account says its name, an unknown subscription says "?"', () => {
  for (const [p, nom] of [['ollama', 'Ollama'], ['local', 'Local'], ['lm-studio', 'LM Studio'],
    ['vllm', 'vLLM'], ['llamacpp', 'llama.cpp']]) {
    assert.deepEqual(subscriptionOf({ provider: p }, 'opencode'), { text: nom, tint: 'depot-6' }, p);
  }
  assert.deepEqual(subscriptionOf({ provider: 'acme' }, 'opencode'), { text: '?', tint: 'compte-autre' });
  assert.deepEqual(subscriptionOf({ account_label: 'Mon gateway' }, 'opencode'),
    { text: 'Mon gateway', tint: 'compte-autre' }, 'the account label the server sends wins');
});

test('the plinth says the machine of the handle', () => {
  assert.deepEqual(bandsOf({ agent_handle: 'worker@sentinel' }, 'vibe').plinth, { text: 'sentinel' });
  assert.deepEqual(bandsOf({ agent_handle: 'worker@helios', provider: 'openrouter' }, 'opencode'),
    { lintel: { text: 'OpenRouter', tint: 'depot-4' }, plinth: { text: 'helios' } });
  assert.deepEqual(bandsOf({ agent_handle: 'nowhere' }, 'opencode').plinth, { text: '?' });
});

test('the tints read the scene palette', () => {
  const P = {
    depots: ['#a0', '#a1', '#a2', '#a3', '#a4', '#a5', '#a6', '#a7', '#a8', '#a9', '#aa', '#ab', '#ac', '#ad'],
    comptes: { autre: '#9aa0c4', openai: '#e07ad8' },
  };
  assert.equal(bandTint(P, 'depot-10'), '#aa', 'Mistral takes the free slot depot-10');
  assert.equal(bandTint(P, 'compte-openai'), '#e07ad8');
  assert.equal(bandTint(P, 'compte-autre'), '#9aa0c4');
  assert.equal(bandTint(P, 'autre chose'), '#9aa0c4');
});

test('the plates ride on the head: measured, not by eye', () => {
  const l = linterProfile(100);
  assert.equal(l.anchorY, BANDS.APEX, 'the lintel rides on the apex');
  assert.ok(l.points.some(([x, y]) => x === 0 && y === BANDS.APEX), 'its notch follows the roof');
  assert.ok(l.points.every(([x, y]) => l.points.some(([X, Y]) => X === -x && Y === y)),
    'the plate is centered on the head');
  const p = plinthProfile(100);
  assert.ok(p.anchorY > -BANDS.APEX && Math.min(...p.points.map(([, y]) => y)) < -BANDS.APEX,
    'the bottom point of the head is planted in the plinth');
  assert.ok(p.points.every(([x, y]) => p.points.some(([X, Y]) => X === -x && Y === y)),
    'the plinth is centered on the head');
  // both bands stay within their bound, whatever the name
  assert.equal(linterProfile(1e4).half, BANDS.LINTEL.max);
  assert.equal(plinthProfile(1e4).half, BANDS.PLINTH.max);
  assert.equal(linterProfile(0).half, BANDS.LINTEL.min);
  assert.equal(plinthProfile(0).half, BANDS.PLINTH.min);
});

test('a long name is bounded, never cut in its middle without a sign', () => {
  const w = (t) => t.length * 10;   // a measure in head units
  assert.equal(fitName('OpenRouter', 172, w), 'OpenRouter');
  assert.equal(fitName('abcdefghij', 50, w), 'abcd…');
  assert.equal(fitName('abc', 50, w), 'abc');
  assert.equal(fitName('', 50, w), '?');
});

test('from afar: the color above, a neutral line below', () => {
  const h = farProfile('lintel'), b = farProfile('plinth');
  assert.ok(h.anchorY > BANDS.APEX, 'the lintel bar sits above the apex');
  assert.equal(h.cyFrac, 1, 'its bottom edge rests against the anchor');
  assert.ok(b.anchorY < -BANDS.APEX, 'the plinth bar sits below the point');
  assert.equal(b.cyFrac, 0, 'its top edge rests against the anchor');
});

test('the pill and the badge are gone, the bands stand in their place', () => {
  const scene = readFileSync(STATIC + 'js/network-scene.js', 'utf8');
  const sw = readFileSync(STATIC + 'pwa/sw.js', 'utf8');
  const count = (src, needle) => src.split(needle).length - 1;
  assert.equal(count(scene, 'sessionBands(s,'), 2, 'the two session builders');
  assert.equal(count(scene, 'dressBands(v,'), 1, 'the bands follow the distance each frame');
  for (const gone of ['network-badge.js', 'provider-badge-pure.js', 'sessionMarks', 'drawBadge', 'drawMachine']) {
    assert.equal(count(scene, gone), 0, `${gone} left in the scene`);
    assert.equal(count(sw, gone), 0, `${gone} left in the service worker`);
  }
  for (const m of ["'network-bands.js'", "'network-bands-pure.js'"]) {
    assert.ok(sw.includes(m), `web/pwa/sw.js is missing ${m}`);
  }
  // one texture per distinct text and theme, kept: the scene cache keys carry text and palette
  const bands = readFileSync(STATIC + 'js/network-bands.js', 'utf8');
  assert.ok(bands.includes('${P.version}'), 'the texture keys follow the theme');
  assert.ok(bands.includes('renderOrder = 5'), 'the bands pass in front of the column lines');
});
