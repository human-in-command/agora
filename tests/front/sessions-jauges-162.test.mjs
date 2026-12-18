// two named gauges (work, context), a single threshold rule.
import test from 'node:test';
import assert from 'node:assert/strict';
import * as S from '../../web/js/sessions-pure.js';

test('une seule règle de seuils : 50 / 85', () => {
  assert.deepEqual({ ...S.GAUGE_THRESHOLD }, { haut: 85, moyen: 50 });
  assert.equal(S.ALERT_THRESHOLD, 85);
  assert.equal(S.ringLevel(49), 'bas');
  assert.equal(S.ringLevel(50), 'moyen');
  assert.equal(S.ringLevel(85), 'moyen');
  assert.equal(S.ringLevel(86), 'haut');
  assert.equal(S.ringLevel(null), 'inconnu');
});

test('jaugeTravail : minutes par heure, tiret sans mesure, zéro grisé', () => {
  const t = S.workGauge(0.7);
  assert.equal(t.texte, '42 min/h'); assert.equal(t.niveau, 'travail');
  const z = S.workGauge(0);
  assert.equal(z.texte, '0 min/h'); assert.equal(z.niveau, 'zero');
  const n = S.workGauge(null);
  assert.equal(n.texte, '—'); assert.equal(n.niveau, 'inconnu');
});

test('jaugeContexte : chiffre, niveau et états dits en toutes lettres', () => {
  const m = (o) => ({ context_used: 1000, context_max: 200000, percent: 78, ...o });
  const a = S.contextGauge(m());
  assert.equal(a.texte, '78 %'); assert.equal(a.niveau, 'moyen'); assert.equal(a.part, 0.78);
  assert.equal(S.contextGauge(m({ percent: 30 })).niveau, 'bas');
  assert.equal(S.contextGauge(m({ percent: 90 })).niveau, 'haut');
  assert.equal(S.contextGauge(null).texte, 'non mesuré');
  assert.equal(S.contextGauge(m(), true).texte, 'non mesuré');
  assert.equal(S.contextGauge({ state: 'failed', reason: 'x' }).texte, 'échec');
  assert.equal(S.contextGauge(m({ nature: 'cumulative' })).texte, 'non mesurable');
  assert.match(S.contextGauge(m({ percent: null, context_max: null })).texte, /sans fenêtre/);
});

test('contexteTropGros : au-delà de 85 %, session ouverte seulement', () => {
  const s = (p, o) => ({ metrics: { percent: p }, ...o });
  assert.equal(S.contextTooLarge(s(86)), true);
  assert.equal(S.contextTooLarge(s(85)), false);
  assert.equal(S.contextTooLarge(s(95, { ended_at: 'x' })), false);
  // Hibernated: the measure predates the sleep, never a live red mark (#1039).
  assert.equal(S.contextTooLarge(s(99, { hibernated: true })), false);
  assert.equal(S.contextTooLarge(s(99, { handoff: { state: 'hibernated' } })), false);
  assert.equal(S.contextTooLarge({}), false);
});
