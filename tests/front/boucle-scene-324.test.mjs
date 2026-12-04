// Pure unit tests: automatic suspension of the `requestAnimationFrame` loop outside
// the `/reseau` view or when the tab is hidden (`creerBoucleScene` in
// `network-pure.js`).

import test from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const dossier = '../../sentinel_agora/v2/static/js/';
const { createSceneLoop } = await import(
  fileURLToPath(new URL(dossier + 'network-pure.js', import.meta.url))
);

function horlogeEtRaf() {
  let now = 1000;
  let seq = 0;
  const file = new Map();
  const annules = [];
  return {
    avancer: (ms) => { now += ms; return now; },
    horlogeMs: () => now,
    planifier: (cb) => { const id = ++seq; file.set(id, cb); return id; },
    annuler: (id) => { annules.push(id); file.delete(id); },
    jouerSuivant: () => {
      const entree = file.entries().next();
      if (entree.done) return false;
      const [id, cb] = entree.value;
      file.delete(id);
      cb(now);
      return true;
    },
    enAttente: () => file.size,
    annules,
  };
}

test('creerBoucleScene : tourne sur /reseau, se coupe à 0 Hz ailleurs et repart proprement', () => {
  const h = horlogeEtRaf();
  let visible = true;
  const dts = [];
  const boucle = createSceneLoop({
    planifier: h.planifier,
    annuler: h.annuler,
    horlogeMs: h.horlogeMs,
    doitTourner: () => visible,
    pas: (_t, dt) => dts.push(dt),
  });

  assert.equal(boucle.reveiller(), true);
  // Idempotent as long as a frame is already scheduled
  assert.equal(boucle.reveiller(), false);
  assert.equal(h.enAttente(), 1);

  h.avancer(16);
  assert.equal(h.jouerSuivant(), true);
  assert.deepEqual(dts, [16]);
  assert.equal(h.enAttente(), 1);

  // Leaving `/reseau`: the next tick does nothing and no longer reschedules rAF
  visible = false;
  h.avancer(16);
  assert.equal(h.jouerSuivant(), true);
  assert.deepEqual(dts, [16]);
  assert.equal(h.enAttente(), 0);
  assert.equal(boucle.active, false);

  // Even after 10 seconds outside `/reseau`, the return resets `lastT` (no jump)
  h.avancer(10000);
  visible = true;
  assert.equal(boucle.reveiller(), true);
  h.avancer(20);
  assert.equal(h.jouerSuivant(), true);
  assert.deepEqual(dts, [16, 20]);
});

test('creerBoucleScene : arreter() annule immédiatement le frame en attente', () => {
  const h = horlogeEtRaf();
  const boucle = createSceneLoop({
    planifier: h.planifier,
    annuler: h.annuler,
    horlogeMs: h.horlogeMs,
    doitTourner: () => true,
    pas: () => {},
  });

  boucle.reveiller();
  assert.equal(h.enAttente(), 1);
  boucle.arreter();
  assert.equal(h.enAttente(), 0);
  assert.equal(h.annules.length, 1);
  assert.equal(boucle.active, false);
});
