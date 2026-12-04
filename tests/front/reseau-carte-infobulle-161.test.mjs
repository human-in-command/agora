// the "facts" line of the open card (network-pure.js) and the wiring of the scene.
import assert from 'node:assert/strict';
import test from 'node:test';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const R = await import(fileURLToPath(new URL('../../sentinel_agora/v2/static/js/network-pure.js', import.meta.url)));
const scene = readFileSync(fileURLToPath(new URL('../../sentinel_agora/v2/static/js/network-scene.js', import.meta.url)), 'utf8');

test('faits : messages, récents, fils et geste', () => {
  const s = { messages: 12, recent: 4, threads: [1, 2], state: 'vivante' };
  assert.equal(R.sessionFactsText(s, '3 h', 10),
    '12 messages sur 3 h (4 en 10 min) · 2 fils · double-clic : un fil avec cette session');
});

test('faits : singulier, sans récents ; terminée sans geste', () => {
  assert.equal(R.sessionFactsText({ messages: 1, threads: [1], state: 'ended' }, '24 h', 10),
    '1 message sur 24 h · 1 fil');
});

test('câblage : la carte porte les détails, l’infobulle souris se tait pour une session', () => {
  assert.match(scene, /h\('span', \{ class: 'gl-more' \}, detailsSession\(s\)\)/);
  assert.match(scene, /if \(!inFinger\) \{ hideTip\(\); return; \}/);
  assert.match(scene, /showTipNode\(n, true\)/);
  // the card opens before being measured
  assert.ok(scene.indexOf("toggle('survol', p.key === survol)") < scene.indexOf('const w = p.el.offsetWidth'));
});
