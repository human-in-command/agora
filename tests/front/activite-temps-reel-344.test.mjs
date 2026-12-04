// real-time activity, en_tour alignment and strict ground truth when an electron
// arrives.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { agentState, sessionActivityState, stateLine } from '../../sentinel_agora/v2/static/js/activity-pure.js';
import { createIgnition, ELECTRONS, IMPACT_LEAD_MS, recordDeliveryImpact, workingSynced } from '../../sentinel_agora/v2/static/js/network-pure.js';

test('etatSessionActivite et ligneEtat alignent Participants et Réseau sur en_tour quand activite est inconnu', () => {
  const sInconnueEnTour = { id: 42, in_turn: true, activity: { state: 'unknown' } };
  assert.equal(sessionActivityState(sInconnueEnTour), 'working');
  assert.deepEqual(stateLine(sInconnueEnTour, Date.now()), {
    etat: 'working',
    libelle: 'travaille',
    detail: 'tour en cours',
    depuisS: null,
  });
  assert.equal(agentState([sInconnueEnTour]), 'working');

  // But an explicit "inactif" state (e.g. background job) is never overwritten
  const sInactive = { id: 43, in_turn: false, activity: { state: 'idle', detail: 'job de fond' } };
  assert.equal(sessionActivityState(sInactive), 'idle');
});

test('vérité terrain stricte — jamais d’allumage si le modèle ne travaille pas réellement (ex. crédit épuisé)', () => {
  const allumage = createIgnition();
  const t0 = 10_000;
  recordDeliveryImpact(allumage, 's:nexus#sans-credit', t0, ELECTRONS.dureeMs, { dejaAuTravail: false });

  // Neither during the flight, nor at impact, nor after: as long as travailleServeur
  // is false, the column stays off!
  assert.equal(workingSynced(allumage, 's:nexus#sans-credit', false, t0 + 500), false);
  assert.equal(workingSynced(allumage, 's:nexus#sans-credit', false, t0 + ELECTRONS.dureeMs), false);
  assert.equal(workingSynced(allumage, 's:nexus#sans-credit', false, t0 + ELECTRONS.dureeMs + 1500), false);
});

test('si le modèle travaille réellement, la colonne attend la fin du vol de l’électron puis s’allume sur confirmation réelle', () => {
  const allumage = createIgnition();
  const t0 = 20_000;
  recordDeliveryImpact(allumage, 's:nexus#nx01', t0, ELECTRONS.dureeMs, { dejaAuTravail: false });

  // The connector confirms travaille=true as soon as t0 + 600 ms: held back until the
  // electron touches the column
  assert.equal(workingSynced(allumage, 's:nexus#nx01', true, t0 + 600), false);

  // At impact, travailleServeur === true: the column lights up and faithfully follows
  // the real state!
  const tImpact = t0 + ELECTRONS.dureeMs - IMPACT_LEAD_MS;
  assert.equal(workingSynced(allumage, 's:nexus#nx01', true, tImpact), true);
  assert.equal(workingSynced(allumage, 's:nexus#nx01', true, tImpact + 8000), true);
  assert.equal(workingSynced(allumage, 's:nexus#nx01', false, tImpact + 8100), false);

  // A session already working does not go off during the flight of a second electron
  recordDeliveryImpact(allumage, 's:nexus#active', t0, ELECTRONS.dureeMs, { dejaAuTravail: true });
  assert.equal(workingSynced(allumage, 's:nexus#active', true, t0 + 300), true);
});
