// Network view: a hibernated session has no live context (#1039, point 8, follow-up of 0.5.4).
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { sceneSource } from './network-scene-source.mjs';
import { liveContextMetrics } from '../../web/js/warm-hibernate-pure.js';

const metrics = { percent: 92, model: 'm' };

test('a working session keeps its context measure', () => {
  assert.equal(liveContextMetrics({ state: 'working', metrics }), metrics);
});

test('a hibernated session has none, however it is flagged', () => {
  assert.equal(liveContextMetrics({ hibernated: true, metrics }), null);
  assert.equal(liveContextMetrics({ handoff: { state: 'hibernated' }, metrics }), null);
  assert.equal(liveContextMetrics({ state: 'hibernated', metrics }), null);
});

test('no measure and no session give none', () => {
  assert.equal(liveContextMetrics({ state: 'working' }), null);
  assert.equal(liveContextMetrics(null), null);
});

test('the network scene draws column height and label from that rule', () => {
  const src = sceneSource();   // the scene and the modules cut out of it
  assert.match(src, /function pctOf\(s\) \{\n  const m = liveContextMetrics\(s\);/);
  assert.match(src, /const cm = liveContextMetrics\(s\)/);
});
